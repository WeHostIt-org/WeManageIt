package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/pluginkit"
)

// Plugin API 8 (docs/PLUGINS.md, "Notifications"): installed plugins add
// event types to the catalog, kinds of source to Add Source, Channel
// providers to Add Channel and default templates. Core runs their
// handlers itself, acting for nobody, with the source's or Channel's
// settings; a handler reaches only the hosts in settings marked egress.

// Plugin is an installed plugin's Notifications contributions.
type Plugin struct {
	ID        string
	Name      string
	Publisher string
	Version   string
	Notify    pluginkit.Notify
	// Setup holds the Markdown files the plugin's sources name.
	Setup map[string]string
}

// PluginRun is one run of a plugin's Notifications handler. Hosts are the
// only hosts it may reach; Secrets are scrubbed from its errors.
type PluginRun struct {
	Plugin  string
	Handler string
	Args    map[string]any
	Hosts   []string
	Secrets []string
}

// Plugins lists and runs installed plugins (package plugins).
type Plugins interface {
	NotifyPlugins(ctx context.Context) ([]Plugin, error)
	RunNotify(ctx context.Context, run PluginRun) (json.RawMessage, error)
}

// schemaPlugins (version 6) records when a plugin's poll source last ran
// and where a template came from ("plugin:<id>" for a plugin's default).
const schemaPlugins = `ALTER TABLE notify_sources ADD COLUMN IF NOT EXISTS polled_at timestamptz;
ALTER TABLE notify_templates ADD COLUMN IF NOT EXISTS origin text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('notify',6);`

// settingsPurpose seals a plugin source's secret settings for its row.
const settingsPurpose = SecretPurpose + ".settings"

// pluginsFor is how long the list of plugins is reused.
const pluginsFor = 30 * time.Second

type pluginCache struct {
	mu   sync.Mutex
	list []Plugin
	at   time.Time
	// synced is the plugins the catalog was last brought up to date for.
	synced string
	// polling holds the sources being polled.
	polling sync.Map
}

// plugins lists the installed plugins that add to Notifications.
func (m *Module) plugins(ctx context.Context) []Plugin {
	if m.Plugins == nil {
		return nil
	}
	m.pcache.mu.Lock()
	defer m.pcache.mu.Unlock()
	if m.pcache.at.IsZero() || time.Since(m.pcache.at) > pluginsFor {
		list, err := m.Plugins.NotifyPlugins(ctx)
		if err != nil {
			slog.ErrorContext(ctx, "Notifications: listing plugins failed", "error", err)
		} else {
			m.pcache.list = list
		}
		m.pcache.at = time.Now()
	}
	return m.pcache.list
}

// ForgetPlugins makes the next use read the installed plugins again, after
// one is installed, updated or removed.
func (m *Module) ForgetPlugins() {
	m.pcache.mu.Lock()
	m.pcache.at = time.Time{}
	m.pcache.mu.Unlock()
}

// pluginPresets are the kinds of source installed plugins add.
func (m *Module) pluginPresets(ctx context.Context) []Preset {
	out := []Preset{}
	for _, p := range m.plugins(ctx) {
		types := map[string]pluginkit.NotifyEventType{}
		for _, t := range p.Notify.EventTypes {
			types[t.Key] = t
		}
		for _, s := range p.Notify.Sources {
			pr := Preset{Key: pluginkit.NotifyKind(p.ID, s.ID), Name: s.Label, Description: s.Description, Guide: []string{},
				Plugin: p.ID, PluginName: p.Name, PluginVersion: p.Version, Mode: s.Mode, Settings: s.Settings, Setup: p.Setup[s.Setup]}
			for _, k := range s.EventTypes {
				t := types[k]
				pr.EventTypes = append(pr.EventTypes, PresetType{Key: t.Key, Label: t.Label, Description: t.Description, DefaultSeverity: cmpOr(t.Severity, "info")})
			}
			switch {
			case s.Poll != nil:
				pr.handler, pr.interval = s.Poll.Handler, s.Poll.Interval()
				pr.IntervalSec = pr.interval
			case s.Webhook != nil:
				pr.handler = s.Webhook.Handler
				pr.Verification = Verification{Method: "hmac"}
				if len(s.Webhook.Verification) > 0 && s.Webhook.Decode(s.Webhook.Verification, &pr.Verification) != nil {
					pr.Problem = "The plugin's webhook verification cannot be read"
				}
				pr.Mapping = genericMapping()
				if len(s.Webhook.Mapping) > 0 && s.Webhook.Decode(s.Webhook.Mapping, &pr.Mapping) != nil {
					pr.Problem = "The plugin's webhook mapping cannot be read"
				}
				if err := pr.Verification.normalize(); err != nil && pr.Problem == "" {
					pr.Problem = "The plugin's webhook verification is not valid: " + err.Error()
				}
				if _, err := pr.Mapping.compile(); err != nil && pr.Problem == "" {
					pr.Problem = "The plugin's webhook mapping is not valid: " + err.Error()
				}
			}
			out = append(out, pr)
		}
	}
	return out
}

func genericMapping() Mapping {
	if p, ok := presetByKey("generic"); ok {
		return p.Mapping
	}
	return Mapping{Type: "webhook.received"}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// preset finds a built-in or plugin preset.
func (m *Module) preset(ctx context.Context, key string) (Preset, bool) {
	if p, ok := presetByKey(key); ok {
		p.Mode = "webhook"
		return p, true
	}
	if !strings.HasPrefix(key, "plugin:") {
		return Preset{}, false
	}
	for _, p := range m.pluginPresets(ctx) {
		if p.Key == key {
			return p, true
		}
	}
	return Preset{}, false
}

// pollConfig is a plugin source's saved settings: the plain ones, and
// the names of the secret ones (sealed in poll_secret).
type pollConfig struct {
	Settings map[string]string `json:"settings,omitempty"`
	Secrets  []string          `json:"secrets,omitempty"`
}

// settingsFor checks a plugin source's settings against its kind's. A
// secret left empty keeps the saved one.
func settingsFor(list []pluginkit.NotifySetting, in, saved map[string]string) (plain, secret map[string]string, err error) {
	plain, secret = map[string]string{}, map[string]string{}
	for k := range in {
		if !slices.ContainsFunc(list, func(s pluginkit.NotifySetting) bool { return s.Name == k }) {
			return nil, nil, inputError("This kind of source has no setting " + strconv.Quote(k))
		}
	}
	for _, s := range list {
		v := strings.TrimSpace(in[s.Name])
		if s.Type == "secret" {
			v = in[s.Name]
			if v == "" {
				v = saved[s.Name]
			}
		}
		if v == "" {
			v = s.Default
		}
		if err := settingProblem(s, v); err != nil {
			return nil, nil, err
		}
		if v == "" {
			continue
		}
		if s.Type == "secret" {
			secret[s.Name] = v
		} else {
			plain[s.Name] = v
		}
	}
	return plain, secret, nil
}

// settingProblem checks one setting's value.
func settingProblem(s pluginkit.NotifySetting, v string) error {
	switch {
	case v == "" && s.Required:
		return inputError(s.Label + " is required")
	case v == "":
		return nil
	case len(v) > 4000:
		return inputError(s.Label + " must be under 4000 characters")
	case s.Type != "textarea" && strings.ContainsAny(v, "\r\n"):
		return inputError(s.Label + " must be one line")
	}
	switch s.Type {
	case "url":
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return inputError(s.Label + " must be an http(s) address")
		}
	case "number":
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return inputError(s.Label + " must be a number")
		}
	case "boolean":
		if v != "true" && v != "false" {
			return inputError(s.Label + " must be true or false")
		}
	case "select":
		if !slices.Contains(s.Options, v) {
			return inputError(s.Label + " must be one of " + strings.Join(s.Options, ", "))
		}
	}
	if s.Egress && strings.ContainsAny(v, " *,") {
		return inputError(s.Label + " must name one host")
	}
	return nil
}

// typedSettings gives a handler numbers and booleans as such.
func typedSettings(list []pluginkit.NotifySetting, values map[string]string) map[string]any {
	out := map[string]any{}
	for _, s := range list {
		v, ok := values[s.Name]
		if !ok {
			continue
		}
		switch s.Type {
		case "number":
			n, _ := strconv.ParseFloat(v, 64)
			out[s.Name] = n
		case "boolean":
			out[s.Name] = v == "true"
		default:
			out[s.Name] = v
		}
	}
	return out
}

// reach is what a handler with these settings may reach, and which values
// are secret.
func reach(list []pluginkit.NotifySetting, values map[string]string) (hosts, secrets []string) {
	for _, s := range list {
		v := values[s.Name]
		if v == "" {
			continue
		}
		if s.Egress {
			hosts = append(hosts, v)
		}
		if s.Type == "secret" {
			secrets = append(secrets, v)
		}
	}
	return hosts, secrets
}

// sourceSecrets opens a plugin source's secret settings.
func (m *Module) sourceSecrets(ctx context.Context, q queryer, id string) (map[string]string, error) {
	var sealed []byte
	if err := q.QueryRow(ctx, `SELECT poll_secret FROM notify_sources WHERE id::text=$1`, id).Scan(&sealed); err != nil {
		return nil, err
	}
	out := map[string]string{}
	if len(sealed) == 0 || m.Vault == nil {
		return out, nil
	}
	plain, _, err := m.Vault.OpenFor(settingsPurpose, id, string(sealed))
	if err != nil {
		return nil, errors.New("The source's secret settings cannot be opened")
	}
	return out, json.Unmarshal([]byte(plain), &out)
}

// sealSettings is what a plugin source's settings are saved as.
func (m *Module) sealSettings(id string, plain, secret map[string]string) (pollConfig, []byte, error) {
	conf := pollConfig{Settings: plain, Secrets: []string{}}
	if len(secret) == 0 {
		return conf, nil, nil
	}
	for k := range secret {
		conf.Secrets = append(conf.Secrets, k)
	}
	slices.Sort(conf.Secrets)
	raw, err := json.Marshal(secret)
	if err != nil {
		return conf, nil, err
	}
	return conf, []byte(m.Vault.SealFor(settingsPurpose, id, string(raw))), nil
}

// pluginEvent is an event a plugin's handler returns.
type pluginEvent struct {
	Type     string         `json:"type"`
	Title    string         `json:"title"`
	Body     string         `json:"body"`
	Severity string         `json:"severity"`
	Link     string         `json:"link"`
	Subject  Subject        `json:"subject"`
	Fields   map[string]any `json:"fields"`
	DedupKey string         `json:"dedupKey"`
	Resolve  bool           `json:"resolve"`
}

// mapped checks and trims a plugin's event as a mapping's output is.
func (p pluginEvent) mapped() (Mapped, error) {
	e := Mapped{Type: strings.ToLower(strings.TrimSpace(p.Type)), Severity: severityOf(p.Severity), Title: p.Title, Body: p.Body,
		Link: p.Link, Subject: p.Subject, DedupKey: p.DedupKey, Resolve: p.Resolve, Fields: map[string]string{}}
	if !eventTypeKey.MatchString(e.Type) || strings.HasPrefix(e.Type, "alert.") {
		return e, fmt.Errorf("event type %q is not a valid key", p.Type)
	}
	if len(p.Fields) > 50 {
		return e, errors.New("an event has up to 50 fields")
	}
	for k, v := range p.Fields {
		if !fieldName.MatchString(k) {
			return e, fmt.Errorf("field %q is not a valid name", k)
		}
		s, ok := v.(string)
		if !ok {
			raw, _ := json.Marshal(v)
			s = string(raw)
		}
		e.Fields[k] = clip(s, 2000)
	}
	if e.Title == "" {
		e.Title = e.Type
	}
	e.Title = clip(strings.Join(strings.Fields(e.Title), " "), 200)
	e.Body = clip(e.Body, 10000)
	if u, err := url.Parse(e.Link); e.Link != "" && (err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "") {
		e.Link = ""
	}
	e.Link = clip(e.Link, 2000)
	e.Subject.Kind, e.Subject.ID, e.Subject.Name = clip(e.Subject.Kind, 64), clip(e.Subject.ID, 200), clip(e.Subject.Name, 200)
	e.Subject.EnvironmentID = ""
	e.DedupKey = clip(e.DedupKey, 400)
	return e, nil
}

// handlerOutput is what a poll or webhook handler returns.
type handlerOutput struct {
	Events []pluginEvent   `json:"events"`
	State  json.RawMessage `json:"state"`
}

// runSourceHandler runs a plugin source's poll or webhook handler with
// its settings and extra arguments.
func (m *Module) runSourceHandler(ctx context.Context, s Source, p Preset, args map[string]any) (handlerOutput, []Mapped, error) {
	var out handlerOutput
	secrets, err := m.sourceSecrets(ctx, m.DB, s.ID)
	if err != nil {
		return out, nil, err
	}
	values := map[string]string{}
	for k, v := range s.Settings {
		values[k] = v
	}
	for k, v := range secrets {
		values[k] = v
	}
	hosts, hidden := reach(p.Settings, values)
	args["settings"] = typedSettings(p.Settings, values)
	args["source"] = map[string]any{"id": s.ID, "slug": s.Slug, "name": s.Name}
	raw, err := m.Plugins.RunNotify(ctx, PluginRun{Plugin: p.Plugin, Handler: p.handler, Args: args, Hosts: hosts, Secrets: hidden})
	if err != nil {
		return out, nil, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, nil, errors.New("The plugin's handler must return {events}")
	}
	if len(out.Events) > 100 {
		return out, nil, errors.New("The plugin's handler returned more than 100 events")
	}
	list := make([]Mapped, 0, len(out.Events))
	for i, pe := range out.Events {
		e, err := pe.mapped()
		if err != nil {
			return out, nil, fmt.Errorf("event %d: %v", i+1, err)
		}
		list = append(list, e)
	}
	return out, list, nil
}

// pollPlugins starts the plugin poll sources that are due.
func (m *Module) pollPlugins(ctx context.Context) {
	if m.Plugins == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,last_error FROM notify_sources WHERE mode='poll' AND enabled AND deleted_at IS NULL`)
	if err != nil {
		slog.ErrorContext(ctx, "Notifications: listing poll sources failed", "error", err)
		return
	}
	type due struct{ id, kind, lastError string }
	list := []due{}
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.kind, &d.lastError) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	if len(list) == 0 {
		return
	}
	now := m.now()
	for _, d := range list {
		p, ok := m.preset(ctx, d.kind)
		if !ok || p.Mode != "poll" {
			const gone = "The plugin that provides this source is not installed"
			if d.lastError != gone {
				_, _ = m.DB.Exec(ctx, `UPDATE notify_sources SET last_error=$2 WHERE id::text=$1`, d.id, gone)
			}
			continue
		}
		if _, busy := m.pcache.polling.Load(d.id); busy {
			continue
		}
		tag, err := m.DB.Exec(ctx, `UPDATE notify_sources SET polled_at=$2 WHERE id::text=$1 AND (polled_at IS NULL OR polled_at <= $3)`,
			d.id, now, now.Add(-time.Duration(p.interval)*time.Second))
		if err != nil || tag.RowsAffected() == 0 {
			continue
		}
		m.pcache.polling.Store(d.id, true)
		go func(id string, p Preset) {
			defer m.pcache.polling.Delete(id)
			m.poll(context.WithoutCancel(ctx), id, p)
		}(d.id, p)
	}
}

// poll runs one plugin source's poll handler and records its events.
func (m *Module) poll(ctx context.Context, id string, p Preset) {
	s, err := m.source(ctx, id)
	if err != nil {
		return
	}
	var state json.RawMessage
	_ = m.DB.QueryRow(ctx, `SELECT poll_state FROM notify_sources WHERE id::text=$1`, id).Scan(&state)
	out, list, err := m.runSourceHandler(ctx, s, p, map[string]any{"state": state})
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE notify_sources SET last_error=$2 WHERE id::text=$1`, id, clip(err.Error(), 500))
		return
	}
	recorded := 0
	err = m.tx(ctx, func(tx pgx.Tx) error {
		now := m.now()
		for _, e := range list {
			if _, err := m.record(ctx, tx, s, e, now, nil); err != nil {
				return err
			}
			recorded++
		}
		if len(out.State) > 0 && len(out.State) <= 64<<10 && json.Valid(out.State) {
			if _, err := tx.Exec(ctx, `UPDATE notify_sources SET poll_state=$2 WHERE id::text=$1`, id, out.State); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE notify_sources SET last_error='' WHERE id::text=$1`, id)
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "Notifications: polling a source failed", "source", s.Slug, "error", err)
		return
	}
	if recorded > 0 {
		m.signal()
	}
}

// syncPlugins brings the catalog up to date with the installed plugins:
// their event types, and their default templates once (a template someone
// trashed stays in Trash).
func (m *Module) syncPlugins(ctx context.Context) error {
	list := m.plugins(ctx)
	sig := ""
	for _, p := range list {
		sig += p.ID + "@" + p.Version + ";"
	}
	m.pcache.mu.Lock()
	same := sig == m.pcache.synced
	m.pcache.mu.Unlock()
	if same {
		return nil
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		for _, p := range list {
			for _, t := range p.Notify.EventTypes {
				desc := cmpOr(t.Description, p.Name+": "+t.Label+".")
				if _, err := tx.Exec(ctx, `INSERT INTO notify_event_types(key,label,description,origin,default_severity,confirmed) VALUES($1,$2,$3,'plugin',$4,true)
 ON CONFLICT(key) DO UPDATE SET label=EXCLUDED.label,description=EXCLUDED.description,default_severity=EXCLUDED.default_severity,origin='plugin',confirmed=true
 WHERE notify_event_types.origin IN ('plugin','learned')`, t.Key, t.Label, desc, cmpOr(t.Severity, "info")); err != nil {
					return err
				}
			}
			origin := "plugin:" + p.ID
			for _, t := range p.Notify.Templates {
				if _, err := tx.Exec(ctx, `INSERT INTO notify_templates(id,event_type,format,subject,body,origin)
 SELECT gen_random_uuid(),$1,$2,$3,$4,$5 WHERE NOT EXISTS(SELECT 1 FROM notify_templates WHERE event_type=$1 AND format=$2 AND (deleted_at IS NULL OR origin=$5))`,
					t.EventType, t.Format, t.Subject, t.Body, origin); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err == nil {
		m.pcache.mu.Lock()
		m.pcache.synced = sig
		m.pcache.mu.Unlock()
	}
	return err
}

// PluginKinds are installed plugins' providers as Channel kinds, so the
// delivery worker, retries and the log treat them as built-in kinds.
func (m *Module) PluginKinds() []*alerts.Kind {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := []*alerts.Kind{}
	for _, p := range m.plugins(ctx) {
		for _, prov := range p.Notify.Providers {
			k := &alerts.Kind{Name: pluginkit.NotifyKind(p.ID, prov.ID), Label: prov.Label, Group: prov.Group, Docs: prov.Docs, Plugin: p.Name, PluginVersion: p.Version}
			if len(prov.Formats) > 0 {
				k.Format = prov.Formats[0]
			}
			for _, f := range prov.Fields {
				typ := f.Type
				if typ == "boolean" {
					typ = "bool"
				}
				k.Fields = append(k.Fields, alerts.KindField{Key: f.Name, Label: f.Label, Type: typ, Required: f.Required, Options: f.Options,
					Hint: f.Hint, Placeholder: f.Placeholder, Default: f.Default, Egress: f.Egress})
			}
			plugin, prov, format := p.ID, prov, k.Format
			k.Validate = func(f map[string]string) error {
				for _, s := range prov.Fields {
					if err := settingProblem(s, f[s.Name]); err != nil {
						return err
					}
				}
				return nil
			}
			k.Send = func(ctx context.Context, _ *alerts.Module, f map[string]string, n alerts.Notification) error {
				title, body := alerts.Preview(n)
				hosts, secrets := reach(prov.Fields, f)
				_, err := m.Plugins.RunNotify(ctx, PluginRun{Plugin: plugin, Handler: prov.Send, Hosts: hosts, Secrets: secrets, Args: map[string]any{
					"message": map[string]any{"title": title, "body": body, "format": format, "severity": n.Alert.Level, "event": n.Event,
						"key": n.ProviderKey(), "links": n.Links},
					"fields": typedSettings(prov.Fields, f),
				}})
				return err
			}
			out = append(out, k)
		}
	}
	return out
}
