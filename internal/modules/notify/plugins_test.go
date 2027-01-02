package notify

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/pluginkit"
)

// fakePlugins is one installed plugin with Notifications contributions,
// whose handlers answer reply.
type fakePlugins struct {
	mu    sync.Mutex
	list  []Plugin
	runs  []PluginRun
	reply func(PluginRun) (json.RawMessage, error)
}

func (f *fakePlugins) NotifyPlugins(context.Context) ([]Plugin, error) { return f.list, nil }

func (f *fakePlugins) RunNotify(_ context.Context, run PluginRun) (json.RawMessage, error) {
	f.mu.Lock()
	f.runs = append(f.runs, run)
	reply := f.reply
	f.mu.Unlock()
	return reply(run)
}

func (f *fakePlugins) last() PluginRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[len(f.runs)-1]
}

func (f *fakePlugins) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.runs)
}

func examplePlugin(t *testing.T) Plugin {
	t.Helper()
	raw, err := os.ReadFile("../../pluginkit/testdata/notify/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	mf, err := pluginkit.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return Plugin{ID: mf.ID, Name: mf.Name, Version: mf.Version, Notify: *mf.Contributes.Notify, Setup: map[string]string{"docs/setup.md": "1. Create an API key."}}
}

// waitPolls waits for the polls pollPlugins started.
func waitPolls(t *testing.T, m *Module) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		busy := false
		m.pcache.polling.Range(func(any, any) bool { busy = true; return false })
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("polls did not finish")
}

func TestPluginSources(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	fp := &fakePlugins{list: []Plugin{examplePlugin(t)}}
	h.nm.Plugins = fp
	const key = "plugin:dev.example.panel:panel"

	// The plugin's sources are presets in Add Source.
	var presets []Preset
	h.api("GET", "/api/notify/source-presets", nil, 200, &presets)
	i := slices.IndexFunc(presets, func(p Preset) bool { return p.Key == key })
	if i < 0 || presets[i].Mode != "poll" || presets[i].PluginName != "Example Panel" || len(presets[i].Settings) != 2 ||
		presets[i].Setup == "" || len(presets[i].EventTypes) != 2 {
		t.Fatalf("plugin preset: %+v", presets)
	}
	if j := slices.IndexFunc(presets, func(p Preset) bool { return p.Key == "generic" }); j < 0 || presets[j].Mode != "webhook" {
		t.Fatal("built-in presets are webhooks")
	}

	// Settings are checked; secrets are sealed and never returned.
	h.api("POST", "/api/notify/sources", map[string]any{"name": "Game Panel", "preset": key, "settings": map[string]string{"url": "https://panel.example"}}, 400, nil)
	h.api("POST", "/api/notify/sources", map[string]any{"name": "Game Panel", "preset": key, "settings": map[string]string{"url": "ftp://panel.example", "apiKey": "x"}}, 400, nil)
	const apiKey = "ptlc_very-secret-1234"
	var created SourceSecret
	h.api("POST", "/api/notify/sources", map[string]any{"name": "Game Panel", "preset": key,
		"settings": map[string]string{"url": "https://panel.example", "apiKey": apiKey}}, 201, &created)
	s := created.Source
	if s.Mode != "poll" || s.Kind != key || s.HasSecret || created.Secret != "" || s.Endpoint != "" ||
		s.Settings["url"] != "https://panel.example" || !slices.Equal(s.SecretSettings, []string{"apiKey"}) {
		t.Fatalf("source: %+v", created)
	}
	raw, _ := json.Marshal(created)
	if strings.Contains(string(raw), apiKey) {
		t.Fatal("a secret setting was returned")
	}

	// The plugin's event types and default templates join the catalog.
	if err := h.nm.syncPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	var origin, severity string
	if err := h.nm.DB.QueryRow(ctx, `SELECT origin,default_severity FROM notify_event_types WHERE key='panel.server.offline'`).Scan(&origin, &severity); err != nil || origin != "plugin" || severity != "critical" {
		t.Fatalf("event type: %s %s %v", origin, severity, err)
	}
	var templates int
	h.nm.DB.QueryRow(ctx, `SELECT count(*) FROM notify_templates WHERE event_type='panel.server.offline' AND format='markdown' AND origin='plugin:dev.example.panel' AND deleted_at IS NULL`).Scan(&templates)
	if templates != 1 {
		t.Fatalf("templates: %d", templates)
	}

	// A poll gets the settings and its last state, and its events are
	// recorded; it runs again only when due.
	fp.reply = func(run PluginRun) (json.RawMessage, error) {
		return json.RawMessage(`{"events":[{"type":"panel.server.offline","title":"mc-1 is offline","fields":{"server":"mc-1","players":3},"dedupKey":"mc-1"}],"state":{"seen":1}}`), nil
	}
	h.nm.pollPlugins(ctx)
	waitPolls(t, h.nm)
	run := fp.last()
	settings := run.Args["settings"].(map[string]any)
	if run.Handler != "poll" || run.Plugin != "dev.example.panel" || !slices.Equal(run.Hosts, []string{"https://panel.example"}) ||
		!slices.Equal(run.Secrets, []string{apiKey}) || settings["apiKey"] != apiKey {
		t.Fatalf("poll run: %+v", run)
	}
	var e struct {
		Severity, Action string
		Fields           map[string]string
	}
	if err := h.nm.DB.QueryRow(ctx, `SELECT severity,action,fields FROM notify_events WHERE source_id=$1`, s.ID).Scan(&e.Severity, &e.Action, &e.Fields); err != nil ||
		e.Severity != "critical" || e.Action != "open" || e.Fields["players"] != "3" {
		t.Fatalf("event: %+v %v", e, err)
	}
	h.nm.pollPlugins(ctx)
	waitPolls(t, h.nm)
	if fp.count() != 1 {
		t.Fatal("a poll ran before it was due")
	}
	h.now = h.now.Add(61 * time.Second)
	fp.reply = func(PluginRun) (json.RawMessage, error) {
		return json.RawMessage(`{"events":[{"type":"Not A Key"}]}`), nil
	}
	h.nm.pollPlugins(ctx)
	waitPolls(t, h.nm)
	if state, _ := json.Marshal(fp.last().Args["state"]); string(state) != `{"seen":1}` {
		t.Fatalf("state: %s", state)
	}
	h.api("GET", "/api/notify/sources/"+s.ID, nil, 200, &s)
	if !strings.Contains(s.LastError, "is not a valid key") {
		t.Fatalf("a bad event is the source's error: %q", s.LastError)
	}
	if s.PolledAt == nil || s.PluginMissing {
		t.Fatalf("poll fields: %+v", s)
	}

	// The Add-Ons tab counts what the plugin adds and what is in use.
	h.nm.AddOnState = func(_ context.Context, addon string) string {
		if addon == "apprise" {
			return "running"
		}
		return "not-installed"
	}
	var addOns AddOns
	h.api("GET", "/api/notify/add-ons", nil, 200, &addOns)
	if len(addOns.Plugins) != 1 || addOns.Plugins[0].Sources != 2 || addOns.Plugins[0].Providers != 1 || addOns.Plugins[0].SourcesInUse != 1 ||
		addOns.Plugins[0].EventTypes != 2 || len(addOns.Core) != 2 || addOns.Core[0].State != "running" || addOns.Core[1].State != "not-installed" {
		t.Fatalf("add-ons: %+v", addOns)
	}

	// A secret left empty keeps the saved one.
	h.api("PUT", "/api/notify/sources/"+s.ID, map[string]any{"name": "Game Panel", "version": s.Version,
		"settings": map[string]string{"url": "https://panel2.example", "apiKey": ""}}, 200, &s)
	saved, err := h.nm.sourceSecrets(ctx, h.nm.DB, s.ID)
	if err != nil || saved["apiKey"] != apiKey || s.Settings["url"] != "https://panel2.example" {
		t.Fatalf("update: %+v %v %v", s, saved, err)
	}

	// A template someone trashed is not brought back.
	h.nm.DB.Exec(ctx, `UPDATE notify_templates SET deleted_at=now() WHERE origin='plugin:dev.example.panel'`)
	h.nm.pcache.synced = ""
	if err := h.nm.syncPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	h.nm.DB.QueryRow(ctx, `SELECT count(*) FROM notify_templates WHERE event_type='panel.server.offline' AND deleted_at IS NULL`).Scan(&templates)
	if templates != 0 {
		t.Fatal("a trashed plugin template came back")
	}

	// Providers are Channel kinds: Send reaches only the egress setting's
	// host and gets the rendered message.
	kinds := h.nm.PluginKinds()
	if len(kinds) != 1 || kinds[0].Name != "plugin:dev.example.panel:relay" || kinds[0].Format != "markdown" || len(kinds[0].Fields) != 2 || kinds[0].Group != "chat" {
		t.Fatalf("kinds: %+v", kinds)
	}
	if err := kinds[0].Validate(map[string]string{"url": "relay.example"}); err == nil {
		t.Fatal("the relay address must be an http(s) address")
	}
	fp.reply = func(PluginRun) (json.RawMessage, error) { return json.RawMessage(`{"sent":true}`), nil }
	n := alerts.Notification{Event: "open", Title: "mc-1 is offline", Body: "**mc-1** is offline.", Alert: alerts.Alert{Level: "critical"}}
	if err := kinds[0].Send(ctx, nil, map[string]string{"url": "https://relay.example/hook", "token": "tok-secret-99"}, n); err != nil {
		t.Fatal(err)
	}
	run = fp.last()
	msg := run.Args["message"].(map[string]any)
	if run.Handler != "send" || !slices.Equal(run.Hosts, []string{"https://relay.example/hook"}) || !slices.Equal(run.Secrets, []string{"tok-secret-99"}) ||
		msg["title"] != "mc-1 is offline" || msg["format"] != "markdown" || msg["severity"] != "critical" {
		t.Fatalf("send run: %+v", run)
	}

	// A plugin's webhook source takes its verification and mapping.
	h.api("POST", "/api/notify/sources", map[string]any{"name": "Panel Hooks", "preset": "plugin:dev.example.panel:hooks"}, 201, &created)
	if created.Source.Mode != "webhook" || created.Source.Verification.Method != "hmac" || created.Secret == "" ||
		!strings.Contains(created.Source.Mapping.Type, ".body.state") {
		t.Fatalf("webhook source: %+v", created.Source)
	}

	// Without the plugin, its poll sources say so.
	fp.list = nil
	h.nm.ForgetPlugins()
	h.nm.pollPlugins(ctx)
	h.api("GET", "/api/notify/sources/"+s.ID, nil, 200, &s)
	if !strings.Contains(s.LastError, "not installed") || !s.PluginMissing {
		t.Fatalf("missing plugin: %q", s.LastError)
	}
}

// TestPluginChannelKey: a plugin's Channel gets an alert's own key also when
// the alert reaches it by the Channel's rules, without a route.
func TestPluginChannelKey(t *testing.T) {
	f := &fakePlugins{list: []Plugin{examplePlugin(t)}, reply: func(PluginRun) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }}
	kinds := (&Module{Plugins: f}).PluginKinds()
	if len(kinds) == 0 {
		t.Fatal("no kinds")
	}
	for want, n := range map[string]alerts.Notification{
		"wmi-7":       {Event: "open", Alert: alerts.Alert{ID: 7, Title: "Disk full"}},
		"wmi-8":       {Event: "open", Alert: alerts.Alert{ID: 8, Title: "Disk full"}},
		"wmi-event-3": {Event: "open", Alert: alerts.Alert{ID: 3, Title: "Disk full"}, Key: "wmi-event-3"},
		"":            {Event: "test", Alert: alerts.Alert{Title: "Test"}},
	} {
		if err := kinds[0].Send(context.Background(), nil, map[string]string{}, n); err != nil {
			t.Fatal(err)
		}
		if got := f.last().Args["message"].(map[string]any)["key"]; got != want {
			t.Errorf("key %q, want %q", got, want)
		}
	}
}
