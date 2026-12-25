package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/platform"
)

// incidentFixture is a Core on its own schema with an administrator, an
// operator and a viewer signed in.
type incidentFixture struct {
	t                       *testing.T
	ctx                     context.Context
	app                     *App
	srv                     *httptest.Server
	admin, operator, viewer *http.Client
	ids                     map[string]string
	env                     string
}

func newIncidentFixture(t *testing.T) *incidentFixture { return newIncidentFixtureWith(t, nil) }

// incidentFixtureFor bounds what a test does with its fixture. Making the
// fixture is not counted: on a busy shared database preparing every module's
// tables alone took these minutes, and the test's first request failed.
var incidentFixtureFor = 4 * time.Minute

// newIncidentFixtureWith runs before on the App before its background
// work starts: the place to set module hooks that work reads.
func newIncidentFixtureWith(t *testing.T, before func(*App)) *incidentFixture {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	// A plain pool: OpenDatabase would prepare the shared public schema too,
	// and wait for every other test package that does.
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "incidents_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{4}, 32))
	// The background work starts after before has set any module hooks,
	// so it never reads a hook while the test writes it.
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{HighAvailability: true})
	if err != nil {
		t.Fatal(err)
	}
	if before != nil {
		before(app)
	}
	leaderCtx, stopLeader := context.WithCancel(context.Background())
	t.Cleanup(stopLeader)
	if err := app.StartLeader(leaderCtx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	f := &incidentFixture{t: t, ctx: ctx, app: app, srv: srv, admin: client(), operator: client(), viewer: client(), ids: map[string]string{}}
	f.call(f.admin, "POST", "/api/auth/setup", map[string]string{"username": "inc-admin", "password": "inc-admin-password", "setupToken": "setup"}, 200)
	for name, c := range map[string]*http.Client{"inc-operator": f.operator, "inc-viewer": f.viewer} {
		var user struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": strings.TrimPrefix(name, "inc-")}, 201), &user)
		f.ids[name] = user.ID
		f.call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
	}
	var env struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "prod", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200), &env)
	f.env = env.ID
	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(ctx, incidentFixtureFor)
	t.Cleanup(cancel)
	return f
}

func (f *incidentFixture) call(c *http.Client, method, path string, body any, want int) []byte {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		f.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	return data
}

func (f *incidentFixture) decode(b []byte, v any) {
	f.t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		f.t.Fatalf("decode %s: %v", b, err)
	}
}

// process runs the background signal work once.
func (f *incidentFixture) process() {
	f.t.Helper()
	if err := f.app.Incidents.ProcessSignals(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *incidentFixture) raise(key, level, title string, details map[string]string) {
	f.t.Helper()
	if err := f.app.Alerts.Raise(f.ctx, alerts.Event{Key: key, Type: alerts.ContainerState, Level: level, EnvironmentID: f.env, ResourceKind: "container", ResourceID: f.env + "/" + key, ResourceName: key, Title: title, Details: details}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *incidentFixture) incidents(c *http.Client, query string) []incidents.Incident {
	f.t.Helper()
	var page incidents.IncidentPage
	f.decode(f.call(c, "GET", "/api/incidents"+query, nil, 200), &page)
	out := []incidents.Incident{}
	for _, i := range page.Items {
		out = append(out, *i)
	}
	return out
}

// TestIncidentsCore covers phase A: rules turn alerts into incidents, with
// dedup, auto-resolve and reopen; the state machine and who may change it;
// notes, merge and the timeline; and visibility in resource mode.
func TestIncidentsCore(t *testing.T) {
	f := newIncidentFixture(t)
	// No time-window grouping: this test covers dedup and rules. All its
	// containers share the server prod, and whether inventory has filed
	// that server as an asset by the time the alerts arrive depends on
	// timing; once it has, grouping folds every alert into one incident.
	var incidentSettings incidents.Settings
	f.decode(f.call(f.admin, "GET", "/api/incidents/settings", nil, 200), &incidentSettings)
	incidentSettings.GroupMinutes = 0
	f.call(f.admin, "PUT", "/api/incidents/settings", incidentSettings, 200)

	// The built-in rule ships off: alerts make no incidents.
	f.raise("web-1", "critical", "web-1 stopped", nil)
	f.process()
	if list := f.incidents(f.admin, ""); len(list) != 0 {
		t.Fatalf("incident with the default rule off: %+v", list)
	}
	var rules []incidents.Rule
	f.decode(f.call(f.admin, "GET", "/api/incident-rules", nil, 200), &rules)
	f.call(f.operator, "GET", "/api/incident-rules", nil, 403)
	if len(rules) != 1 || rules[0].Builtin != "critical-alerts" || rules[0].Enabled {
		t.Fatalf("rules %+v", rules)
	}
	// A label rule ahead of it: SEV1 for the shop team, grouped by team.
	for _, bad := range []map[string]any{
		{"name": "x", "source": "alert", "action": "incident", "conditions": map[string]any{"labelMatchers": []map[string]string{{"label": "team", "op": "=~", "value": "("}}}},
		{"name": "x", "source": "alert", "action": "incident", "conditions": map[string]any{"labelMatchers": []map[string]string{{"label": "team", "op": "~", "value": "a"}}}},
		{"name": "x", "source": "weather", "action": "incident"},
		{"name": "x", "source": "alert", "action": "incident", "title": "{{if .Level}}x{{end}}"},
	} {
		f.call(f.admin, "POST", "/api/incident-rules", bad, 400)
	}
	var shop incidents.Rule
	f.decode(f.call(f.admin, "POST", "/api/incident-rules", map[string]any{"name": "Shop team", "enabled": true, "source": "alert", "action": "incident", "severity": 1, "stop": true, "autoResolve": true,
		"title": "Shop: {{.Title}}", "groupKey": "team-{{.Details.team}}", "conditions": map[string]any{"labelMatchers": []map[string]string{{"label": "team", "op": "=~", "value": "sh.p"}}}}, 201), &shop)
	ids := []string{shop.ID}
	for _, r := range rules {
		ids = append(ids, r.ID)
	}
	f.call(f.admin, "POST", "/api/incident-rules/reorder", map[string]any{"ids": ids}, 200)
	rules[0].Enabled = true
	f.call(f.admin, "PUT", "/api/incident-rules/"+rules[0].ID, rules[0], 200)
	f.call(f.admin, "PUT", "/api/incident-rules/"+rules[0].ID, rules[0], 409)

	var test incidents.RuleTestResult
	f.decode(f.call(f.admin, "POST", "/api/incident-rules/test", map[string]any{"type": "container_state", "level": "warning", "title": "x", "details": map[string]string{"team": "shop"}}, 200), &test)
	if test.Matched == nil || test.Matched.Name != "Shop team" || test.Title != "Shop: x" || test.DedupKey != "alert:team-shop" {
		t.Fatalf("rule test %+v", test)
	}

	f.raise("db-1", "critical", "db-1 stopped", nil)
	f.raise("cart-1", "warning", "cart-1 unhealthy", map[string]string{"team": "shop"})
	f.raise("cart-2", "warning", "cart-2 unhealthy", map[string]string{"team": "shop"})
	f.raise("db-1", "warning", "db-1 recovering", nil) // a level change, not a second incident
	f.process()
	list := f.incidents(f.admin, "")
	if len(list) != 2 {
		t.Fatalf("want 2 incidents, got %+v", list)
	}
	var cart, db incidents.Incident
	for _, i := range list {
		switch {
		case strings.HasPrefix(i.Title, "Shop:"):
			cart = i
		case strings.HasPrefix(i.Title, "db-1"):
			db = i
		}
	}
	if cart.Severity != 1 || cart.Urgency != "high" || cart.SignalCount != 2 || db.Severity != 2 || db.Source != "alert" || db.State != "triggered" {
		t.Fatalf("cart %+v db %+v", cart, db)
	}
	server := false
	for _, r := range db.Resources {
		server = server || (r.Kind == "server" && r.ID == f.env)
	}
	if !server {
		t.Fatalf("resources %+v", db.Resources)
	}

	// The viewer reads but may not act; the operator acknowledges.
	num := "/api/incidents/" + incNum(db.Number)
	f.call(f.viewer, "GET", num, nil, 200)
	f.call(f.viewer, "POST", num+"/acknowledge", nil, 403)
	f.call(f.viewer, "POST", "/api/incidents", map[string]any{"title": "x", "severity": 3}, 403)
	var acked incidents.Incident
	f.decode(f.call(f.operator, "POST", num+"/acknowledge", map[string]string{"message": "looking"}, 200), &acked)
	if acked.State != "acknowledged" || acked.AcknowledgedBy != "inc-operator" || acked.AcknowledgedAt == nil {
		t.Fatalf("acknowledged %+v", acked)
	}
	var note incidents.Event
	f.decode(f.call(f.operator, "POST", num+"/notes", map[string]any{"body": "Disk full on **prod**", "pinned": true}, 201), &note)
	f.call(f.admin, "PATCH", num+"/notes/"+incNum(note.ID), map[string]string{"body": "not mine"}, 403)
	f.call(f.operator, "PATCH", num+"/notes/"+incNum(note.ID), map[string]string{"body": "Disk full on prod-db"}, 200)
	var patched incidents.Incident
	f.decode(f.call(f.operator, "PATCH", num, map[string]any{"severity": 3, "version": acked.Version}, 200), &patched)
	f.call(f.operator, "PATCH", num, map[string]any{"severity": 1, "version": acked.Version}, 409)
	if patched.Severity != 3 || patched.Urgency != "low" {
		t.Fatalf("patched %+v", patched)
	}

	// Resolving the alert resolves the incident (auto-resolve), and a new
	// alert for the same condition within the window reopens it.
	if err := f.app.Alerts.Resolve(f.ctx, "db-1", "ok"); err != nil {
		t.Fatal(err)
	}
	f.process()
	var resolved incidents.Incident
	f.decode(f.call(f.admin, "GET", num, nil, 200), &resolved)
	if resolved.State != "resolved" || resolved.ResolveReason != "signals" {
		t.Fatalf("resolved %+v", resolved)
	}
	f.call(f.operator, "POST", num+"/acknowledge", nil, 409)
	f.raise("db-1", "critical", "db-1 stopped again", nil)
	f.process()
	var reopened incidents.Incident
	f.decode(f.call(f.admin, "GET", num, nil, 200), &reopened)
	if reopened.State != "triggered" || reopened.ResolvedAt != nil || reopened.SignalCount != 2 {
		t.Fatalf("reopened %+v", reopened)
	}
	if n := len(f.incidents(f.admin, "?state=all")); n != 2 {
		t.Fatalf("reopen made a new incident: %d", n)
	}

	// Manual incidents, merge and the timeline.
	var manual incidents.Incident
	f.decode(f.call(f.operator, "POST", "/api/incidents", map[string]any{"title": "Checkout slow", "severity": 2, "resources": []map[string]string{{"kind": "server", "id": f.env}}}, 201), &manual)
	if manual.Source != "manual" || manual.CreatedBy != "inc-operator" || manual.SignalCount != 0 {
		t.Fatalf("manual %+v", manual)
	}
	f.call(f.viewer, "POST", "/api/incidents/"+manual.ID+"/merge", map[string]string{"into": cart.ID}, 403)
	f.call(f.operator, "POST", "/api/incidents/"+manual.ID+"/merge", map[string]string{"into": manual.ID}, 409)
	f.call(f.operator, "POST", "/api/incidents/"+manual.ID+"/merge", map[string]string{"into": cart.ID}, 200)
	var merged incidents.Incident
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+manual.ID, nil, 200), &merged)
	if merged.State != "resolved" || merged.ResolveReason != "merged" || merged.MergedInto != cart.ID {
		t.Fatalf("merged %+v", merged)
	}
	var tl incidents.TimelinePage
	f.decode(f.call(f.viewer, "GET", num+"/timeline", nil, 200), &tl)
	kinds := map[string]bool{}
	for _, item := range tl.Items {
		kinds[item.Source+":"+item.Kind] = true
	}
	for _, want := range []string{"incident:state", "incident:note", "incident:severity", "alert:opened", "alert:resolved"} {
		if !kinds[want] {
			t.Fatalf("timeline lacks %s: %+v", want, kinds)
		}
	}

	// Resource mode: the viewer sees nothing without a permission, cannot
	// be added as a responder, and once they may read the server, can be
	// added and then acknowledge their incident.
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	if list := f.incidents(f.viewer, "?state=all"); len(list) != 0 {
		t.Fatalf("viewer sees %d incidents in resource mode", len(list))
	}
	f.call(f.viewer, "GET", num, nil, 404)
	f.call(f.admin, "POST", num+"/responders", map[string]string{"userId": f.ids["inc-viewer"]}, 422)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + f.ids["inc-viewer"], "kind": "server", "target": f.env, "level": "read"}, 200)
	f.call(f.admin, "POST", num+"/responders", map[string]string{"userId": f.ids["inc-viewer"], "role": "commander"}, 200)
	var mine []incidents.Incident = f.incidents(f.viewer, "?mine=true")
	if len(mine) != 1 || mine[0].Commander != "inc-viewer" {
		t.Fatalf("viewer's incidents %+v", mine)
	}
	f.call(f.viewer, "POST", num+"/acknowledge", nil, 200)
	f.call(f.viewer, "POST", num+"/resolve", map[string]string{"message": "fixed"}, 200)
}

func incNum(n int64) string { return strconv.FormatInt(n, 10) }
