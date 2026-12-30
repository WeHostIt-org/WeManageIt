package alerts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"wemanageit/internal/platform"
)

// KindField is one setting of a registered Alerter kind, kept in
// Destination.Fields under Key.
type KindField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Type is text, url, secret, textarea, select, number, bool or
	// chat-channel (a channel of a ChatOps connection).
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Options  []string `json:"options,omitempty"`
	Hint     string   `json:"hint,omitempty"`
	// Placeholder is an example value.
	Placeholder string `json:"placeholder,omitempty"`
	// Default fills an empty value.
	Default string `json:"default,omitempty"`
	// Multiline lets a secret span lines (headers).
	Multiline bool `json:"multiline,omitempty"`
	// Egress marks the field naming the one host a plugin's provider may
	// reach (plugin API 8).
	Egress bool `json:"egress,omitempty"`
}

// Kind describes a destination: its settings and how it sends.
type Kind struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Group sorts kinds in the form: chat, incident, push, sms, email,
	// automation or other.
	Group  string      `json:"group"`
	Fields []KindField `json:"fields"`
	// Docs links the provider's own setup page.
	Docs string `json:"docs,omitempty"`
	// Builtin kinds keep their own Destination fields and form.
	Builtin bool `json:"builtin,omitempty"`
	// Preset is set for template webhook presets.
	Preset bool `json:"preset,omitempty"`
	// Validate checks fields beyond required ones and their types.
	Validate func(f map[string]string) error `json:"-"`
	// Send delivers one notification.
	Send func(ctx context.Context, m *Module, f map[string]string, n Notification) error `json:"-"`
	// Format is the message format Notifications renders for the kind
	// when its group does not say (a plugin provider's first format).
	Format string `json:"format,omitempty"`
	// Plugin names the plugin that provides the kind (plugin API 8).
	Plugin string `json:"plugin,omitempty"`
	// PluginVersion is that plugin's version.
	PluginVersion string `json:"pluginVersion,omitempty"`
}

// dynamicKinds lists kinds that come and go while Core runs: the
// providers of installed plugins (plugin API 8). The server sets it.
var dynamicKinds func() []*Kind

// SetDynamicKinds sets where plugin provider kinds come from.
func SetDynamicKinds(list func() []*Kind) {
	kindsMu.Lock()
	defer kindsMu.Unlock()
	dynamicKinds = list
}

// dynamic lists the dynamic kinds; a name already registered or built in
// is never replaced.
func dynamic() []*Kind {
	kindsMu.RLock()
	list := dynamicKinds
	kindsMu.RUnlock()
	if list == nil {
		return nil
	}
	return list()
}

// KindFormat is a registered kind's own message format, or "".
func KindFormat(kind string) string {
	if k := kindOf(kind); k != nil {
		return k.Format
	}
	return ""
}

var (
	kindsMu  sync.RWMutex
	registry = map[string]*Kind{}
)

// RegisterKind adds a destination kind. Kinds register from init.
func RegisterKind(k *Kind) {
	kindsMu.Lock()
	defer kindsMu.Unlock()
	if _, ok := registry[k.Name]; ok || slices.Contains(builtinKinds, k.Name) {
		panic("alerts: kind " + k.Name + " registered twice")
	}
	registry[k.Name] = k
}

func kindOf(name string) *Kind {
	kindsMu.RLock()
	k := registry[name]
	kindsMu.RUnlock()
	if k != nil || !strings.HasPrefix(name, "plugin:") {
		return k
	}
	for _, d := range dynamic() {
		if d.Name == name {
			return d
		}
	}
	return nil
}

// knownKind says whether an Alerter may use kind.
func knownKind(kind string) bool {
	return slices.Contains(builtinKinds, kind) || kindOf(kind) != nil
}

var fieldKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,40}$`)

// kindSecrets lists the secret fields of a registered kind as
// "fields.<key>".
func kindSecrets(kind string) []string {
	k := kindOf(kind)
	if k == nil {
		return nil
	}
	out := []string{}
	for _, f := range k.Fields {
		if f.Type == "secret" {
			out = append(out, "fields."+f.Key)
		}
	}
	return out
}

// validateFields checks a registered kind's fields: known keys, required
// ones present, URLs, numbers and options well formed.
func validateFields(k *Kind, f map[string]string) error {
	for key := range f {
		if !slices.ContainsFunc(k.Fields, func(x KindField) bool { return x.Key == key }) {
			return fmt.Errorf("%s has no setting %q", k.Label, key)
		}
	}
	total := 0
	for _, x := range k.Fields {
		v := f[x.Key]
		total += len(v)
		if v == "" && x.Default != "" {
			f[x.Key] = x.Default
			v = x.Default
		}
		if v == "" {
			if x.Required {
				return fmt.Errorf("%s needs %s", k.Label, strings.ToLower(x.Label))
			}
			continue
		}
		if x.Type != "textarea" && !x.Multiline && strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("%s must be one line", x.Label)
		}
		switch x.Type {
		case "url":
			if err := checkURL(v, x.Label, true); err != nil {
				return err
			}
		case "select":
			if !slices.Contains(x.Options, v) {
				return fmt.Errorf("%s must be one of %s", x.Label, strings.Join(x.Options, ", "))
			}
		case "bool":
			if v != "true" && v != "false" {
				return fmt.Errorf("%s must be true or false", x.Label)
			}
		case "number":
			for _, c := range v {
				if c < '0' || c > '9' {
					return fmt.Errorf("%s must be a whole number", x.Label)
				}
			}
		}
	}
	if total > 65536 {
		return errors.New("The destination is too large")
	}
	if k.Validate != nil {
		return k.Validate(f)
	}
	return nil
}

// Kinds lists every destination kind with its settings, for the form.
func (m *Module) kinds(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := Kinds()
	for _, k := range dynamic() {
		if strings.HasPrefix(k.Name, "plugin:") {
			c := *k
			if c.Fields == nil {
				c.Fields = []KindField{}
			}
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Kind) int { return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)) })
	platform.JSON(w, 200, out)
}

// Kinds lists the destination kinds this release has, by label, without
// plugins' own.
func Kinds() []Kind {
	out := []Kind{}
	for _, name := range builtinKinds {
		out = append(out, Kind{Name: name, Label: builtinLabels[name], Group: builtinGroups[name], Fields: []KindField{}, Builtin: true})
	}
	kindsMu.RLock()
	for _, k := range registry {
		c := *k
		if c.Fields == nil {
			c.Fields = []KindField{}
		}
		out = append(out, c)
	}
	kindsMu.RUnlock()
	slices.SortFunc(out, func(a, b Kind) int { return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)) })
	return out
}

var builtinLabels = map[string]string{"slack": "Slack or Mattermost", "discord": "Discord", "telegram": "Telegram", "ntfy": "ntfy", "gotify": "Gotify",
	"apprise": "Apprise", "email": "Email (SMTP)", "webhook": "Custom webhook"}

var builtinGroups = map[string]string{"slack": "chat", "discord": "chat", "telegram": "chat", "ntfy": "push", "gotify": "push",
	"apprise": "automation", "email": "email", "webhook": "automation"}

// KindNames lists every destination kind: the built-in ones, then the
// registered ones by name.
func KindNames() []string {
	out := slices.Clone(builtinKinds)
	kindsMu.RLock()
	extra := make([]string, 0, len(registry))
	for name := range registry {
		extra = append(extra, name)
	}
	kindsMu.RUnlock()
	for _, k := range dynamic() {
		if strings.HasPrefix(k.Name, "plugin:") {
			extra = append(extra, k.Name)
		}
	}
	slices.Sort(extra)
	return append(out, extra...)
}
