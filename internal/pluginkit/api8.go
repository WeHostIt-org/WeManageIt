package pluginkit

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Plugin API 8 adds Notifications contributions (docs/PLUGINS.md,
// "Notifications"): event types for the catalog, sources Core polls or
// receives webhooks for, providers Channels send through, and default
// templates for the plugin's event types.

// Notify is the contributes.notify block.
type Notify struct {
	EventTypes []NotifyEventType `json:"eventTypes,omitempty"`
	Sources    []NotifySource    `json:"sources,omitempty"`
	Providers  []NotifyProvider  `json:"providers,omitempty"`
	Templates  []NotifyTemplate  `json:"templates,omitempty"`
}

// NotifyEventType is an event type the plugin's sources send. Fields name
// the event's fields for whoever writes a route filter or a template;
// Example is a sample event for previews.
type NotifyEventType struct {
	Key         string             `json:"key"`
	Label       string             `json:"label"`
	Description string             `json:"description,omitempty"`
	Severity    string             `json:"severity,omitempty"`
	Fields      []NotifyEventField `json:"fields,omitempty"`
	Example     map[string]any     `json:"example,omitempty"`
}

// NotifyEventField is one field of an event type.
type NotifyEventField struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// NotifySetting is one setting of a source or a provider. Secret values
// reach only the plugin's handler. Egress marks a url (or host) setting
// whose host the handler may reach: a provider's handler reaches no other.
type NotifySetting struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
	Default     string   `json:"default,omitempty"`
	Egress      bool     `json:"egress,omitempty"`
}

// NotifySource is a kind of source someone can add under Notifications ›
// Sources: poll (Core runs Poll.Handler every IntervalSec with the
// source's settings and the state it returned last) or webhook (Core
// verifies requests as Verification says, then maps them with Mapping, or
// runs Handler when given).
type NotifySource struct {
	ID          string          `json:"id"`
	Label       string          `json:"label"`
	Description string          `json:"description,omitempty"`
	Mode        string          `json:"mode"`
	Settings    []NotifySetting `json:"settings,omitempty"`
	Poll        *NotifyPoll     `json:"poll,omitempty"`
	Webhook     *NotifyWebhook  `json:"webhook,omitempty"`
	// Setup is a Markdown file in the plugin with the steps that connect
	// the service, shown on the source's Setup tab.
	Setup string `json:"setup,omitempty"`
	// EventTypes are the keys of the plugin's event types this source
	// sends.
	EventTypes []string `json:"eventTypes,omitempty"`
}

// NotifyPoll runs a read handler on a schedule. It gets {settings, state}
// and returns {events, state}.
type NotifyPoll struct {
	Handler     string `json:"handler"`
	IntervalSec int    `json:"intervalSec,omitempty"`
}

// NotifyWebhook is how Core checks and maps a webhook source's requests.
// Verification and Mapping are Notifications' own (docs/NOTIFICATIONS.md);
// Core checks them when the plugin is installed. They are maps, not raw
// JSON, so the manifest's digest survives being stored as jsonb (which
// reorders keys).
type NotifyWebhook struct {
	Verification map[string]any `json:"verification,omitempty"`
	Mapping      map[string]any `json:"mapping,omitempty"`
	Handler      string         `json:"handler,omitempty"`
}

// Decode reads a webhook's verification or mapping into v.
func (w NotifyWebhook) Decode(part map[string]any, v any) error {
	b, err := json.Marshal(part)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// NotifyProvider is a kind of Channel: Send, a write handler, gets the
// rendered message and the Channel's settings, and reaches only the hosts
// in settings marked egress.
type NotifyProvider struct {
	ID          string          `json:"id"`
	Label       string          `json:"label"`
	Description string          `json:"description,omitempty"`
	Group       string          `json:"group"`
	Formats     []string        `json:"formats"`
	Fields      []NotifySetting `json:"fields"`
	Send        string          `json:"send"`
	Docs        string          `json:"docs,omitempty"`
}

// NotifyTemplate is a default template for one of the plugin's event
// types in one format.
type NotifyTemplate struct {
	EventType string `json:"eventType"`
	Format    string `json:"format"`
	Subject   string `json:"subject,omitempty"`
	Body      string `json:"body"`
}

// NotifyFormats are the formats a provider or template may name.
var NotifyFormats = []string{"text", "markdown", "html", "slack", "discord", "webhook"}

// NotifyGroups are the groups providers sort under in Add Channel.
var NotifyGroups = []string{"chat", "incident", "push", "sms", "email", "automation", "other"}

// NotifySettingTypes are the types a setting may take.
var NotifySettingTypes = []string{"text", "url", "secret", "number", "select", "boolean", "textarea"}

// NotifyVerifyMethods are the webhook verification methods Notifications
// knows.
var NotifyVerifyMethods = []string{"hmac", "token", "bearer", "basic", "path"}

var (
	notifyEventKey = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}(\.[a-z0-9][a-z0-9_-]{0,40}){1,5}$`)
	notifyIDKey    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
)

// NotifyKind is the Channel kind or source kind of a plugin's provider or
// source: plugin:<plugin>:<id>.
func NotifyKind(plugin, id string) string { return "plugin:" + plugin + ":" + id }

// ParseNotifyKind splits a plugin provider or source kind.
func ParseNotifyKind(kind string) (plugin, id string, ok bool) {
	rest, found := strings.CutPrefix(kind, "plugin:")
	if !found {
		return "", "", false
	}
	i := strings.LastIndex(rest, ":")
	if i <= 0 || i == len(rest)-1 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// NotifySourceByID finds one of the plugin's sources.
func (m *Manifest) NotifySourceByID(id string) (NotifySource, bool) {
	if m.Contributes == nil || m.Contributes.Notify == nil {
		return NotifySource{}, false
	}
	for _, s := range m.Contributes.Notify.Sources {
		if s.ID == id {
			return s, true
		}
	}
	return NotifySource{}, false
}

// NotifyProviderByID finds one of the plugin's providers.
func (m *Manifest) NotifyProviderByID(id string) (NotifyProvider, bool) {
	if m.Contributes == nil || m.Contributes.Notify == nil {
		return NotifyProvider{}, false
	}
	for _, p := range m.Contributes.Notify.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return NotifyProvider{}, false
}

// Interval is how often a poll runs: 60 seconds unless set, at least 30.
func (p NotifyPoll) Interval() int {
	if p.IntervalSec == 0 {
		return 60
	}
	return max(p.IntervalSec, 30)
}

// api8Problems checks the notify block.
func (m *Manifest) api8Problems(files map[string]bool, handler func(where, name, mode string), bad func(string, ...any)) {
	if m.Contributes == nil || m.Contributes.Notify == nil {
		return
	}
	n := m.Contributes.Notify
	if m.API < 8 {
		bad("contributes.notify needs api 8")
		return
	}
	file := func(w, path string) {
		if strings.Contains(path, "\\") || strings.HasPrefix(path, "/") || strings.Contains(path, "..") || !strings.HasSuffix(path, ".md") {
			bad("%s: a .md file inside the plugin", w)
		} else if files != nil && !files[path] {
			bad("%s: %s is not in the plugin", w, path)
		}
	}
	if len(n.EventTypes) > 100 {
		bad("notify.eventTypes: up to 100")
	}
	types := map[string]bool{}
	for _, t := range n.EventTypes {
		w := "notify event type " + strconv.Quote(t.Key)
		if !notifyEventKey.MatchString(t.Key) || types[t.Key] {
			bad("%s: keys are unique, lowercase and dotted, such as pterodactyl.server.offline", w)
		}
		if strings.HasPrefix(t.Key, "alert.") || strings.HasPrefix(t.Key, "wemanageit.") {
			bad("%s: alert. and wemanageit. keys are WeManageIt's own", w)
		}
		types[t.Key] = true
		if strings.TrimSpace(t.Label) == "" || len(t.Label) > 60 {
			bad("%s: label is required, up to 60 characters", w)
		}
		if t.Severity != "" && t.Severity != "info" && t.Severity != "warning" && t.Severity != "critical" {
			bad("%s: severity is info, warning or critical", w)
		}
		seen := map[string]bool{}
		for _, f := range t.Fields {
			if !namePattern.MatchString(f.Name) || seen[f.Name] || strings.TrimSpace(f.Label) == "" {
				bad("%s field %q: unique names of letters, digits and _, with a label", w, f.Name)
			}
			seen[f.Name] = true
		}
	}
	if len(n.Sources) > 20 {
		bad("notify.sources: up to 20")
	}
	ids := map[string]bool{}
	for _, s := range n.Sources {
		w := "notify source " + strconv.Quote(s.ID)
		if !notifyIDKey.MatchString(s.ID) || ids[s.ID] {
			bad("%s: ids are unique, start with a lowercase letter and use letters, digits and hyphens", w)
		}
		ids[s.ID] = true
		if strings.TrimSpace(s.Label) == "" || len(s.Label) > 60 {
			bad("%s: label is required, up to 60 characters", w)
		}
		m.notifySettings(w, s.Settings, bad)
		switch s.Mode {
		case "poll":
			if s.Poll == nil || s.Webhook != nil {
				bad("%s: a poll source has poll and no webhook", w)
				break
			}
			handler(w+" poll", s.Poll.Handler, "read")
			if s.Poll.IntervalSec != 0 && (s.Poll.IntervalSec < 30 || s.Poll.IntervalSec > 86400) {
				bad("%s: poll.intervalSec is 30 to 86400", w)
			}
		case "webhook":
			if s.Webhook == nil || s.Poll != nil {
				bad("%s: a webhook source has webhook and no poll", w)
				break
			}
			if s.Webhook.Handler != "" {
				handler(w+" webhook", s.Webhook.Handler, "read")
			} else if len(s.Webhook.Mapping) == 0 {
				bad("%s: a webhook source needs a mapping or a handler", w)
			}
			if len(s.Webhook.Verification) > 0 {
				var v struct {
					Method string `json:"method"`
				}
				if s.Webhook.Decode(s.Webhook.Verification, &v) != nil || !slices.Contains(NotifyVerifyMethods, v.Method) {
					bad("%s: webhook.verification.method is one of %s", w, strings.Join(NotifyVerifyMethods, ", "))
				}
			}
		default:
			bad("%s: mode is poll or webhook", w)
		}
		if s.Setup != "" {
			file(w+" setup", s.Setup)
		}
		for _, k := range s.EventTypes {
			if !types[k] {
				bad("%s: event type %q is not in notify.eventTypes", w, k)
			}
		}
	}
	if len(n.Providers) > 20 {
		bad("notify.providers: up to 20")
	}
	ids = map[string]bool{}
	for _, p := range n.Providers {
		w := "notify provider " + strconv.Quote(p.ID)
		if !notifyIDKey.MatchString(p.ID) || ids[p.ID] {
			bad("%s: ids are unique, start with a lowercase letter and use letters, digits and hyphens", w)
		}
		ids[p.ID] = true
		if strings.TrimSpace(p.Label) == "" || len(p.Label) > 60 {
			bad("%s: label is required, up to 60 characters", w)
		}
		if !slices.Contains(NotifyGroups, p.Group) {
			bad("%s: group is one of %s", w, strings.Join(NotifyGroups, ", "))
		}
		if len(p.Formats) == 0 {
			bad("%s: name at least one format", w)
		}
		for _, f := range p.Formats {
			if !slices.Contains(NotifyFormats, f) {
				bad("%s: format %q is not one of %s", w, f, strings.Join(NotifyFormats, ", "))
			}
		}
		m.notifySettings(w, p.Fields, bad)
		if !slices.ContainsFunc(p.Fields, func(f NotifySetting) bool { return f.Egress }) {
			bad("%s: mark the setting holding the address to send to egress", w)
		}
		handler(w+" send", p.Send, "write")
	}
	if len(n.Templates) > 200 {
		bad("notify.templates: up to 200")
	}
	pairs := map[string]bool{}
	for i, t := range n.Templates {
		w := "notify template " + strconv.Itoa(i+1)
		if !types[t.EventType] {
			bad("%s: event type %q is not in notify.eventTypes", w, t.EventType)
		}
		if !slices.Contains(NotifyFormats, t.Format) {
			bad("%s: format is one of %s", w, strings.Join(NotifyFormats, ", "))
		}
		if pairs[t.EventType+"/"+t.Format] {
			bad("%s: one template per event type and format", w)
		}
		pairs[t.EventType+"/"+t.Format] = true
		if strings.TrimSpace(t.Body) == "" || len(t.Body) > 20000 || len(t.Subject) > 500 {
			bad("%s: body is required, up to 20000 characters; subject up to 500", w)
		}
	}
}

// notifySettings checks a source's or provider's settings.
func (m *Manifest) notifySettings(w string, list []NotifySetting, bad func(string, ...any)) {
	if len(list) > 30 {
		bad("%s: up to 30 settings", w)
	}
	seen := map[string]bool{}
	for _, f := range list {
		fw := w + " setting " + strconv.Quote(f.Name)
		if !namePattern.MatchString(f.Name) || len(f.Name) > 40 || seen[f.Name] {
			bad("%s: names are unique, start with a letter and use letters and digits", fw)
		}
		seen[f.Name] = true
		if strings.TrimSpace(f.Label) == "" || len(f.Label) > 60 {
			bad("%s: label is required, up to 60 characters", fw)
		}
		if !slices.Contains(NotifySettingTypes, f.Type) {
			bad("%s: type is one of %s", fw, strings.Join(NotifySettingTypes, ", "))
		}
		if f.Type == "select" && len(f.Options) == 0 {
			bad("%s: a select lists its options", fw)
		}
		if f.Egress && f.Type != "url" && f.Type != "text" {
			bad("%s: only url and text settings may be egress", fw)
		}
		if f.Egress && !f.Required {
			bad("%s: an egress setting is required", fw)
		}
		if f.Type == "secret" && f.Default != "" {
			bad("%s: a secret has no default", fw)
		}
	}
}

// notifyHandlers are the handlers the notify block names, which Core runs
// itself.
func (m *Manifest) notifyHandlers() map[string]bool {
	out := map[string]bool{}
	if m.Contributes == nil || m.Contributes.Notify == nil {
		return out
	}
	for _, s := range m.Contributes.Notify.Sources {
		if s.Poll != nil {
			out[s.Poll.Handler] = true
		}
		if s.Webhook != nil && s.Webhook.Handler != "" {
			out[s.Webhook.Handler] = true
		}
	}
	for _, p := range m.Contributes.Notify.Providers {
		out[p.Send] = true
	}
	return out
}
