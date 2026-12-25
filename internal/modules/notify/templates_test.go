package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// templateHarness has Channels that post to a local server, keyed by name.
type templateHarness struct {
	*sourceHarness
	mu  sync.Mutex
	got map[string][]string
	srv *httptest.Server
}

func newTemplateHarness(t *testing.T) *templateHarness {
	h := &templateHarness{sourceHarness: newSourceHarness(t), got: map[string][]string{}}
	h.now = time.Now().UTC().Truncate(time.Second)
	h.nm.Channels = h.am
	h.am.Now = func() time.Time { return h.now }
	h.am.Register(h.mux)
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.got[strings.Trim(r.URL.Path, "/")] = append(h.got[strings.Trim(r.URL.Path, "/")], string(b))
		h.mu.Unlock()
	}))
	t.Cleanup(h.srv.Close)
	return h
}

// channel adds a Channel of a kind; its Direct Rules take the alert types.
func (h *templateHarness) channel(name, kind string, types ...string) string {
	h.t.Helper()
	id := platform.ID()
	dest, _ := json.Marshal(alerts.Destination{URL: h.srv.URL + "/" + name})
	if types == nil {
		types = []string{alerts.AIUsage}
	}
	if _, err := h.nm.DB.Exec(context.Background(), `INSERT INTO alerters(id,name,kind,enabled,destination,types,min_level,allow,block,send_resolved) VALUES($1,$2,$3,true,$4,$5,'info','[]','[]',true)`,
		id, name, kind, h.am.Vault.SealFor(alerts.DestinationPurpose, id, string(dest)), types); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *templateHarness) work() {
	h.t.Helper()
	ctx := context.Background()
	if err := h.nm.work(ctx); err != nil {
		h.t.Fatal(err)
	}
	if err := h.am.Deliver(ctx); err != nil {
		h.t.Fatal(err)
	}
}

func (h *templateHarness) bodies(name string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.got[name]...)
}

// TestStandardTextUnchanged: without templates, a route sends a Channel
// exactly what the alert's own Direct Rules send it.
func TestStandardTextUnchanged(t *testing.T) {
	h := newTemplateHarness(t)
	ctx := context.Background()
	env := platform.ID()
	if _, err := h.nm.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'prod','unix:///var/run/docker.sock')`, env); err != nil {
		t.Fatal(err)
	}
	kinds := []string{"slack", "discord", "webhook"}
	routed := []string{}
	for _, k := range kinds {
		h.channel("direct-"+k, k, alerts.BackupRun)
		routed = append(routed, h.channel("routed-"+k, k))
	}
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Backups", Match: Match{Types: []string{"alert.backup_run"}}, Steps: []Step{{Kind: "send", Channels: routed}}}, 201, nil)

	e := alerts.Event{Key: "backup:nightly", Type: alerts.BackupRun, Level: "warning", EnvironmentID: env, ResourceKind: "environment", ResourceID: env, ResourceName: "prod",
		Title: "Backup partly saved: nightly", Message: "1 of 2 repositories", Details: map[string]string{"Policy": "nightly", "Repository": "offsite"}}
	if err := h.am.Raise(ctx, e); err != nil {
		t.Fatal(err)
	}
	h.work()
	h.now = h.now.Add(time.Minute)
	if err := h.am.Resolve(ctx, e.Key, "Saved on retry"); err != nil {
		t.Fatal(err)
	}
	h.work()
	for _, k := range kinds {
		direct, route := h.bodies("direct-"+k), h.bodies("routed-"+k)
		if len(direct) != 2 || len(route) != 2 {
			t.Fatalf("%s: direct %d, routed %d", k, len(direct), len(route))
		}
		for i := range direct {
			if direct[i] != route[i] {
				t.Errorf("%s %d:\ndirect %s\nrouted %s", k, i, direct[i], route[i])
			}
		}
	}
	if !strings.Contains(h.bodies("direct-slack")[0], "Environment: prod") {
		t.Fatalf("slack %s", h.bodies("direct-slack")[0])
	}
}

func TestTemplates(t *testing.T) {
	h := newTemplateHarness(t)
	ctx := context.Background()
	slack, discord, hook, mail := h.channel("slack", "slack"), h.channel("discord", "discord"), h.channel("hook", "webhook"), h.channel("ntfy", "ntfy")

	save := func(in TemplateInput, want int) Template {
		t.Helper()
		var out Template
		if want >= 300 {
			h.api("POST", "/api/notify/templates", in, want, nil)
			return out
		}
		h.api("POST", "/api/notify/templates", in, want, &out)
		return out
	}
	glob := save(TemplateInput{EventType: "alert.*", Format: "slack", Subject: "{{severityIcon .severity}} {{.title}}", Body: "{{markdownEscape .body}}\n{{table .fields}}"}, 201)
	save(TemplateInput{EventType: "alert.backup_run", Format: "text", Body: "Backup {{.fields.Policy}}: {{.body}}"}, 201)
	all := save(TemplateInput{EventType: "*", Format: "text", Subject: "Any {{.type}}", Body: "{{.title}}"}, 201)
	// One per event type and format; bad input and bad templates are refused.
	save(TemplateInput{EventType: "alert.*", Format: "slack", Body: "again"}, 409)
	save(TemplateInput{EventType: "alert.*", Format: "pager", Body: "x"}, 400)
	save(TemplateInput{EventType: "alert.*", Format: "text"}, 400)
	save(TemplateInput{EventType: "a b", Format: "text", Body: "x"}, 400)
	save(TemplateInput{EventType: "x.*", Format: "text", Body: "{{define \"x\"}}{{end}}"}, 400)
	broken := save(TemplateInput{EventType: "alert.backup_run", Format: "webhook", Body: "{{len 3}}"}, 201)

	route := Route{}
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Everything", Steps: []Step{{Kind: "send", Channels: []string{slack, discord, hook, mail}}}}, 201, &route)
	e := alerts.Event{Key: "backup:nightly", Type: alerts.BackupRun, Level: "critical", Title: "Backup failed: nightly", Message: "disk *full*", Details: map[string]string{"Policy": "nightly"}}
	if err := h.am.Raise(ctx, e); err != nil {
		t.Fatal(err)
	}
	h.work()
	var sl struct{ Text string }
	_ = json.Unmarshal([]byte(h.bodies("slack")[0]), &sl)
	if sl.Text != "*🔴 Backup failed: nightly*\ndisk \\*full\\*\nPolicy: nightly" {
		t.Fatalf("slack %q", sl.Text)
	}
	// Discord has no template, so it falls back to the exact text one.
	var dc struct{ Content string }
	_ = json.Unmarshal([]byte(h.bodies("discord")[0]), &dc)
	if !strings.HasSuffix(dc.Content, "\nBackup nightly: disk *full*") || !strings.HasPrefix(dc.Content, "**🔴 CRITICAL: Backup failed: nightly**") {
		t.Fatalf("discord %q", dc.Content)
	}
	// The broken webhook template sends the standard text and says so.
	var wh struct{ Title, Body string }
	_ = json.Unmarshal([]byte(h.bodies("hook")[0]), &wh)
	if wh.Title != "🔴 CRITICAL: Backup failed: nightly" || !strings.HasPrefix(wh.Body, "disk *full*") {
		t.Fatalf("webhook %+v", wh)
	}
	var page EventPage
	h.api("GET", "/api/notify/events", nil, 200, &page)
	var d EventDetail
	h.api("GET", "/api/notify/events/"+strconv.FormatInt(page.Events[0].ID, 10), nil, 200, &d)
	if got := decisions(d.Runs[0]); got != "matched,templated,sent,templated,sent,template-failed,sent,templated,sent" || d.Runs[0].Trace[1].Detail != "Used the alert.* slack template for slack" {
		t.Fatalf("trace %s: %+v", got, d.Runs[0].Trace)
	}

	// A Send step's own text wins over templates.
	var changed Route
	h.api("PUT", "/api/notify/routes/"+route.ID, RouteInput{Name: "Everything", Priority: route.Priority, Version: route.Version,
		Steps: []Step{{Kind: "send", Channels: []string{slack}, Subject: "Step {{.type}}", Body: "From the step"}}}, 200, &changed)
	h.now = h.now.Add(time.Minute)
	if err := h.am.Resolve(ctx, e.Key, "Saved on retry"); err != nil {
		t.Fatal(err)
	}
	h.work()
	_ = json.Unmarshal([]byte(h.bodies("slack")[1]), &sl)
	if sl.Text != "*Step alert.backup_run*\nFrom the step" {
		t.Fatalf("step text %q", sl.Text)
	}

	// Preview: a recorded event, a made-up one, the template being edited.
	preview := func(in TemplatePreviewInput) TemplatePreview {
		t.Helper()
		var out TemplatePreview
		h.api("POST", "/api/notify/templates/preview", in, 200, &out)
		return out
	}
	p := preview(TemplatePreviewInput{Format: "slack", EventID: page.Events[0].ID})
	if p.Source != "template" || p.TemplateID != glob.ID || p.Title != "🔴 Backup failed: nightly" || p.Error != "" {
		t.Fatalf("preview %+v", p)
	}
	p = preview(TemplatePreviewInput{Format: "inbox", Event: &Event{Type: "shop.order", Title: "Order 7"}})
	if p.Source != "template" || p.TemplateID != all.ID || p.Title != "Any shop.order" || p.Body != "Order 7" {
		t.Fatalf("made-up preview %+v", p)
	}
	p = preview(TemplatePreviewInput{Format: "webhook", EventID: page.Events[0].ID})
	if p.TemplateID != broken.ID || p.Error == "" {
		t.Fatalf("broken preview %+v", p)
	}
	p = preview(TemplatePreviewInput{Format: "discord", Event: &Event{Type: "x"}, Body: strings.Repeat("é", 2100)})
	if p.Source != "input" || p.SMSSegments != 32 || len(p.Warnings) != 1 {
		t.Fatalf("long preview %+v", p)
	}
	h.api("POST", "/api/notify/templates/preview", TemplatePreviewInput{Format: "slack"}, 400, nil)
	h.api("POST", "/api/notify/templates/preview", TemplatePreviewInput{Format: "slack", EventID: 999999}, 404, nil)

	// Change, Trash and restore, with versions checked.
	var up Template
	h.api("PUT", "/api/notify/templates/"+all.ID, TemplateInput{EventType: "*", Format: "text", Body: "v2", Version: all.Version}, 200, &up)
	h.api("PUT", "/api/notify/templates/"+all.ID, TemplateInput{EventType: "*", Format: "text", Body: "v3", Version: all.Version}, 409, nil)
	h.api("DELETE", "/api/notify/templates/"+all.ID, nil, 200, nil)
	var list []Template
	h.api("GET", "/api/notify/templates?trash=true", nil, 200, &list)
	if len(list) != 1 || list[0].ID != all.ID {
		t.Fatalf("trash %+v", list)
	}
	save(TemplateInput{EventType: "*", Format: "text", Body: "replacement"}, 201)
	h.api("POST", "/api/notify/templates/"+all.ID+"/restore", nil, 409, nil)
	h.api("GET", "/api/notify/templates", nil, 200, &list)
	if len(list) != 4 {
		t.Fatalf("templates %+v", list)
	}

	// Each format names the Channels that receive it.
	var uses []FormatUse
	h.api("GET", "/api/notify/templates/formats", nil, 200, &uses)
	got := map[string][]string{}
	for _, u := range uses {
		for _, c := range u.Channels {
			got[u.Format] = append(got[u.Format], c.Name)
		}
	}
	if len(uses) != len(Formats) || strings.Join(got["slack"], ",") != "slack" || strings.Join(got["discord"], ",") != "discord" ||
		strings.Join(got["webhook"], ",") != "hook" || strings.Join(got["text"], ",") != "ntfy" || len(got["html"]) != 0 {
		t.Fatalf("formats %+v", uses)
	}
}

func decisions(r Run) string {
	out := []string{}
	for _, e := range r.Trace {
		out = append(out, e.Decision)
	}
	return strings.Join(out, ",")
}

func TestPickTemplate(t *testing.T) {
	list := []Template{{ID: "any", EventType: "*", Format: "text"}, {ID: "alerts", EventType: "alert.*", Format: "text"}, {ID: "backup", EventType: "alert.backup_*", Format: "text"},
		{ID: "exact", EventType: "alert.backup_run", Format: "slack"}, {ID: "shop", EventType: "shop.*", Format: "slack"}}
	for _, c := range []struct{ typ, format, want string }{
		{"alert.backup_run", "slack", "exact"}, {"alert.backup_run", "discord", "backup"}, {"alert.disk", "html", "alerts"},
		{"shop.order", "slack", "shop"}, {"shop.order", "markdown", "any"}, {"web.form", "text", "any"},
	} {
		got := ""
		if p := pick(list, c.typ, c.format); p != nil {
			got = p.ID
		}
		if got != c.want {
			t.Errorf("%s %s: %q, want %q", c.typ, c.format, got, c.want)
		}
	}
	if pick(list[3:], "web.form", "text") != nil {
		t.Error("no template should apply")
	}
	if formatOf("email") != "html" || formatOf("discord") != "discord" || formatOf("telegram") != "markdown" || formatOf("ntfy") == "" {
		t.Errorf("formats %s %s", formatOf("telegram"), formatOf("ntfy"))
	}
}

func TestTemplateFunctions(t *testing.T) {
	e := Event{Type: "shop.order", Severity: "warning", Title: "Order *7*", ReceivedAt: time.Now().Add(-3 * time.Hour), Fields: map[string]string{"b": "2", "a": "1"}}
	out, err := render("{{severityIcon .severity}} {{markdownEscape .title}}", "{{ago .receivedAt}}|{{range list \"x\" \"y\"}}{{.}}{{end}}|{{table .fields}}|{{range $k, $v := .fields}}{{$k}}={{$v}};{{end}}", e)
	if err != nil || out.Subject != `⚠️ Order \*7\*` || out.Body != "3h|xy|a: 1\nb: 2|a=1;b=2;" {
		t.Fatalf("%q %q %v", out.Subject, out.Body, err)
	}
}
