package secanalytics

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
)

type fixture struct {
	t        *testing.T
	ctx      context.Context
	m        *Module
	fw       *firewall.Module
	mux      *http.ServeMux
	envA     string
	envB     string
	mu       sync.Mutex
	now      time.Time
	raised   []alerts.Event
	resolved []string
	rights   map[string]bool
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "secanalytics_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version));
CREATE TABLE IF NOT EXISTS host_management(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,enabled boolean NOT NULL DEFAULT false,updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS agents(id text PRIMARY KEY,last_seen timestamptz NOT NULL DEFAULT now(),revoked boolean NOT NULL DEFAULT false);`); err != nil {
		t.Fatal(err)
	}
	fw, err := firewall.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f := &fixture{t: t, ctx: ctx, m: m, fw: fw, mux: http.NewServeMux(), envA: platform.ID(), envB: platform.ID(),
		now: time.Now().UTC().Truncate(time.Minute), rights: map[string]bool{}}
	for i, env := range []string{f.envA, f.envB} {
		if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'agent://x')`, env, []string{"web-1", "db-1"}[i]); err != nil {
			t.Fatal(err)
		}
	}
	clock := func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	m.Now, fw.Now = clock, clock
	m.Firewall = fw
	if m.Vault, err = platform.NewVault(bytes.Repeat([]byte{7}, 32)); err != nil {
		t.Fatal(err)
	}
	// Readers named reader-a read web-1 only.
	m.CanRead = func(_ context.Context, user, kind, id string) bool {
		return kind == "server" && id == f.envA && strings.HasPrefix(user, "reader-a")
	}
	// Operators (op-*) may change every Server; nobody else but
	// administrators may change any.
	m.CanWrite = func(_ context.Context, user, kind, id string) bool {
		return kind == "server" && strings.HasPrefix(user, "op-")
	}
	m.HasRight = func(_ context.Context, user, right string) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return (right == ManageRight && f.rights[user]) || f.rights[user+"|"+right]
	}
	m.Raise = func(_ context.Context, e alerts.Event) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.raised = append(f.raised, e)
		return nil
	}
	m.Resolve = func(_ context.Context, key, _ string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.resolved = append(f.resolved, key)
		return nil
	}
	m.Register(f.mux)
	return f
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
	f.m.forgetSettings()
}

func (f *fixture) call(user, role, method, path string, body any) (int, []byte) {
	f.t.Helper()
	var b []byte
	switch x := body.(type) {
	case nil:
	case []byte:
		b = x
	default:
		b, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req = req.WithContext(platform.WithUser(f.ctx, platform.User{ID: user, Username: user, Role: role}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func (f *fixture) admin(method, path string, body any, out any) int {
	f.t.Helper()
	code, b := f.call("admin-1", "admin", method, path, body)
	if out != nil && code < 300 {
		if err := json.Unmarshal(b, out); err != nil {
			f.t.Fatalf("%s %s: %v %s", method, path, err, b)
		}
	}
	if code >= 300 && out != nil {
		f.t.Fatalf("%s %s: %d %s", method, path, code, b)
	}
	return code
}

func (f *fixture) ingest(source string, events ...firewall.Event) {
	f.t.Helper()
	if _, err := f.fw.Ingest(f.ctx, source, events); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) run() {
	f.t.Helper()
	if err := f.m.RunOnce(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) failure(env, ip string, ago time.Duration) firewall.Event {
	return firewall.Event{At: f.now.Add(-ago), Action: "auth_failed", SrcIP: ip, EnvironmentID: env, Proto: "tcp", Port: 443, Ref: platform.ID()}
}

func (f *fixture) hits(user, role, query string) []Detection {
	f.t.Helper()
	code, b := f.call(user, role, "GET", "/api/detections/hits"+query, nil)
	if code != 200 {
		f.t.Fatalf("hits %d %s", code, b)
	}
	var out []Detection
	if err := json.Unmarshal(b, &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) rule(in RuleInput) Rule {
	f.t.Helper()
	var r Rule
	f.admin("POST", "/api/detections/rules", in, &r)
	return r
}

// TestStarterPack installs the starter rules once, as drafts.
func TestStarterPack(t *testing.T) {
	f := newFixture(t)
	var rules []Rule
	f.admin("GET", "/api/detections/rules", nil, &rules)
	if len(rules) != len(Starter) {
		t.Fatalf("%d rules, want %d", len(rules), len(Starter))
	}
	for _, r := range rules {
		if r.Status != "draft" || r.Origin != "starter" || r.Version != 1 {
			t.Errorf("%s: %s %s v%d", r.Name, r.Status, r.Origin, r.Version)
		}
	}
	// An edited starter rule survives a restart.
	r := rules[0]
	r.RuleInput.Description = "Tuned here"
	f.admin("PUT", "/api/detections/rules/"+r.ID, r.RuleInput, &r)
	if _, err := New(f.ctx, f.m.DB); err != nil {
		t.Fatal(err)
	}
	var again Rule
	f.admin("GET", "/api/detections/rules/"+r.ID, nil, &again)
	if again.Description != "Tuned here" || again.Version != 2 {
		t.Fatalf("starter rule overwritten: %+v", again)
	}
}

// TestThresholdDetections runs a threshold rule: a hit per Server and
// address, updated while it keeps matching, seen only by readers of its
// Server, closed with its alert after its window.
func TestThresholdDetections(t *testing.T) {
	f := newFixture(t)
	r := f.rule(RuleInput{Name: "Pangolin Failures", Severity: "high", Status: "enabled", Alert: true, Tags: []string{"attack.t1110"},
		Definition: Definition{Source: "events", Kind: "threshold", Where: `source = "pangolin" and action = "auth_failed"`, GroupBy: []string{"srcIp"},
			WindowMinutes: 10, Thresholds: []Threshold{{Min: 5}}}})
	if r.State != "enabled" {
		t.Fatalf("state %s", r.State)
	}
	f.run() // starts the cursor
	var evs []firewall.Event
	for i := 0; i < 6; i++ {
		evs = append(evs, f.failure(f.envA, "203.0.113.9", time.Duration(i)*time.Second))
	}
	evs = append(evs, f.failure(f.envB, "203.0.113.9", 0), f.failure(f.envB, "203.0.113.9", 0), f.failure(f.envA, "198.51.100.4", 0))
	f.ingest("pangolin", evs...)
	f.run()
	all := f.hits("admin-1", "admin", "")
	if len(all) != 1 || all[0].EnvironmentID != f.envA || all[0].Count != 6 || all[0].Group["srcIp"] != "203.0.113.9" || all[0].Severity != "high" {
		t.Fatalf("hits %+v", all)
	}
	if len(f.raised) != 1 || f.raised[0].Level != "critical" || f.raised[0].Type != alerts.SecurityDetection || f.raised[0].EnvironmentID != f.envA || f.raised[0].Details["mitre"] != "T1110" {
		t.Fatalf("alerts %+v", f.raised)
	}
	// Readers see hits of Servers they read; others see none.
	if got := f.hits("reader-a", "viewer", ""); len(got) != 1 {
		t.Fatalf("reader of web-1 sees %d", len(got))
	}
	if got := f.hits("reader-b", "viewer", ""); len(got) != 0 {
		t.Fatalf("reader of nothing sees %d", len(got))
	}
	if code, _ := f.call("reader-b", "viewer", "GET", "/api/detections/hits/"+itoa(all[0].ID), nil); code != 404 {
		t.Fatalf("hit outside scope: %d", code)
	}
	// More failures update the open hit; no second alert.
	f.advance(time.Minute)
	f.ingest("pangolin", f.failure(f.envA, "203.0.113.9", 0), f.failure(f.envA, "203.0.113.9", 0))
	f.run()
	all = f.hits("admin-1", "admin", "")
	if len(all) != 1 || all[0].Count != 8 || len(f.raised) != 1 {
		t.Fatalf("update %+v / %d alerts", all, len(f.raised))
	}
	// Quiet for the window: the hit closes and its alert resolves.
	f.advance(11 * time.Minute)
	f.run()
	if open := f.hits("admin-1", "admin", "?status=open"); len(open) != 0 {
		t.Fatalf("still open %+v", open)
	}
	if len(f.resolved) != 1 || f.resolved[0] != f.raised[0].Key {
		t.Fatalf("resolved %v", f.resolved)
	}
	// The rule's counts follow scope.
	code, b := f.call("reader-b", "viewer", "GET", "/api/detections/rules/"+r.ID, nil)
	var one Rule
	if code != 200 || json.Unmarshal(b, &one) != nil {
		t.Fatalf("rule %d %s", code, b)
	}
	if one.Hits24h != 0 {
		t.Fatalf("reader-b counts %d hits", one.Hits24h)
	}
	f.admin("GET", "/api/detections/rules/"+r.ID, nil, &one)
	if one.Hits24h != 1 || one.LastRunAt == nil || one.LastError != "" {
		t.Fatalf("admin rule %+v", one)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// TestUnattachedEvents keeps hits of events tied to no Server for
// administrators.
func TestUnattachedEvents(t *testing.T) {
	f := newFixture(t)
	f.rule(RuleInput{Name: "Cloudflare Blocks", Severity: "low", Status: "enabled", Alert: true,
		Definition: Definition{Source: "events", Where: `source = "cloudflare" and action = "block"`, GroupBy: []string{"host"}}})
	f.run()
	f.ingest("cloudflare", firewall.Event{At: f.now, Action: "block", SrcIP: "203.0.113.50", Host: "shop.example.com", Path: "/wp-login.php", Ref: "cf-1"})
	f.run()
	if got := f.hits("admin-1", "admin", ""); len(got) != 1 || got[0].EnvironmentID != "" || got[0].Group["host"] != "shop.example.com" {
		t.Fatalf("admin %+v", got)
	}
	if got := f.hits("reader-a", "viewer", ""); len(got) != 0 {
		t.Fatalf("a reader sees %d unattached hits", len(got))
	}
	if f.raised[0].Level != "info" || f.raised[0].ResourceKind != "" {
		t.Fatalf("alert %+v", f.raised[0])
	}
}

// TestSuppressionsAndFalsePositives keeps suppressed records out, counts
// them, and marks hits.
func TestSuppressionsAndFalsePositives(t *testing.T) {
	f := newFixture(t)
	r := f.rule(RuleInput{Name: "Any Failure", Severity: "medium", Status: "enabled", Alert: true,
		Definition: Definition{Source: "events", Where: `action = "auth_failed"`, GroupBy: []string{"srcIp"}}})
	var s Suppression
	if code := f.admin("POST", "/api/detections/rules/"+r.ID+"/suppressions", SuppressionInput{Condition: `srcIp in (203.0.113.0/24)`, Reason: "Our scanner", Hours: 24}, &s); code != 201 {
		t.Fatal(code)
	}
	f.admin("GET", "/api/detections/rules/"+r.ID, nil, &r)
	if r.State != "tuned" || r.Suppressions != 1 {
		t.Fatalf("state %s, %d suppressions", r.State, r.Suppressions)
	}
	f.run()
	f.ingest("pangolin", f.failure(f.envA, "203.0.113.20", 0), f.failure(f.envA, "203.0.113.21", 0), f.failure(f.envA, "198.51.100.1", 0))
	f.run()
	got := f.hits("admin-1", "admin", "")
	if len(got) != 1 || got[0].Group["srcIp"] != "198.51.100.1" {
		t.Fatalf("hits %+v", got)
	}
	var sups []Suppression
	f.admin("GET", "/api/detections/rules/"+r.ID+"/suppressions", nil, &sups)
	if len(sups) != 1 || sups[0].Hits != 2 {
		t.Fatalf("suppressions %+v", sups)
	}
	// Bad conditions are refused with the parser's reason.
	if code, b := f.call("admin-1", "admin", "POST", "/api/detections/rules/"+r.ID+"/suppressions", SuppressionInput{Condition: `srcIp = "x'; DROP TABLE x"`, Reason: "x", Hours: 1}); code != 400 {
		t.Fatalf("bad condition %d %s", code, b)
	}
	// False positive, by someone with the right; not by a plain reader.
	if code, _ := f.call("reader-a", "viewer", "POST", "/api/detections/hits/"+itoa(got[0].ID)+"/false-positive", FalsePositiveInput{FalsePositive: true}); code != 403 {
		t.Fatalf("reader marked: %d", code)
	}
	f.rights["reader-a-analyst"] = true
	if code, b := f.call("reader-a-analyst", "operator", "POST", "/api/detections/hits/"+itoa(got[0].ID)+"/false-positive", FalsePositiveInput{FalsePositive: true, Note: "Known partner"}); code != 200 {
		t.Fatalf("analyst could not mark: %d %s", code, b)
	}
	if fp := f.hits("admin-1", "admin", "?status=false_positive"); len(fp) != 1 || fp[0].FPNote != "Known partner" || fp[0].FPBy != "reader-a-analyst" {
		t.Fatalf("false positives %+v", fp)
	}
	// Ending a suppression lets matches through again.
	if code, _ := f.call("admin-1", "admin", "POST", "/api/detections/suppressions/"+s.ID+"/end", nil); code != 204 {
		t.Fatal(code)
	}
	f.ingest("pangolin", f.failure(f.envA, "203.0.113.22", 0))
	f.run()
	if got := f.hits("admin-1", "admin", "?status=open"); len(got) != 1 || got[0].Group["srcIp"] != "203.0.113.22" {
		t.Fatalf("after ending %+v", got)
	}
}

// TestNewValues learns the baseline on the first run and reports only
// values not in it.
func TestNewValues(t *testing.T) {
	f := newFixture(t)
	f.ingest("pangolin", f.failure(f.envA, "203.0.113.1", 48*time.Hour), f.failure(f.envA, "203.0.113.2", time.Hour))
	f.rule(RuleInput{Name: "New Address", Severity: "low", Status: "enabled", Alert: false,
		Definition: Definition{Source: "events", Kind: "new_value", NewFields: []string{"srcIp"}, BaselineDays: 7}})
	f.run()
	f.ingest("pangolin", f.failure(f.envA, "203.0.113.1", 0), f.failure(f.envA, "198.51.100.9", 0), f.failure(f.envA, "198.51.100.9", 0))
	f.run()
	got := f.hits("admin-1", "admin", "")
	if len(got) != 1 || got[0].Group["srcIp"] != "198.51.100.9" {
		t.Fatalf("new values %+v", got)
	}
	if len(f.raised) != 0 {
		t.Fatal("a rule with alerts off raised one")
	}
}

// TestRetention truncates addresses after the full-address period and
// removes closed hits after the event period.
func TestRetention(t *testing.T) {
	f := newFixture(t)
	f.rule(RuleInput{Name: "Any Failure", Severity: "medium", Status: "enabled",
		Definition: Definition{Source: "events", Where: `action = "auth_failed"`, GroupBy: []string{"srcIp"}}})
	f.run()
	f.ingest("pangolin", f.failure(f.envA, "203.0.113.77", 0))
	f.run()
	d := f.hits("admin-1", "admin", "")[0]
	if d.Group["srcIp"] != "203.0.113.77" || d.Truncated {
		t.Fatalf("fresh %+v", d)
	}
	f.advance(31 * 24 * time.Hour)
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	code, b := f.call("admin-1", "admin", "GET", "/api/detections/hits/"+itoa(d.ID), nil)
	if code != 200 || strings.Contains(string(b), "203.0.113.77") || !strings.Contains(string(b), "203.0.113.0/24") {
		t.Fatalf("after 31 days %d %s", code, b)
	}
	f.run() // closes it
	f.advance(91 * 24 * time.Hour)
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.hits("admin-1", "admin", ""); len(got) != 0 {
		t.Fatalf("kept past retention %+v", got)
	}
}

// TestRuleAPI checks rights, bounds, versions and the test endpoint.
func TestRuleAPI(t *testing.T) {
	f := newFixture(t)
	in := RuleInput{Name: "Blocked Telnet", Severity: "low", Definition: Definition{Source: "events", Where: `action = "block" and port = 23`}}
	if code, _ := f.call("reader-a", "viewer", "POST", "/api/detections/rules", in); code != 403 {
		t.Fatalf("viewer created a rule: %d", code)
	}
	f.rights["op-1"] = true
	code, b := f.call("op-1", "operator", "POST", "/api/detections/rules", in)
	if code != 201 {
		t.Fatalf("right holder: %d %s", code, b)
	}
	var r Rule
	_ = json.Unmarshal(b, &r)
	// Audit rules are for administrators.
	audit := RuleInput{Name: "Logins", Definition: Definition{Source: "audit", Where: `action = "auth.login"`}}
	if code, _ := f.call("op-1", "operator", "POST", "/api/detections/rules", audit); code != 403 {
		t.Fatalf("operator wrote an audit rule: %d", code)
	}
	if code, _ := f.call("op-1", "operator", "POST", "/api/detections/test", TestInput{Definition: audit.Definition}); code != 403 {
		t.Fatalf("operator tested an audit rule: %d", code)
	}
	// Bounds.
	for name, body := range map[string]any{
		"too large": []byte(`{"name":"` + strings.Repeat("a", 200<<10) + `"}`),
		"bad where": RuleInput{Name: "x", Definition: Definition{Source: "events", Where: `nope = 1`}},
		"no name":   RuleInput{Definition: Definition{Source: "events"}},
	} {
		if code, _ := f.call("admin-1", "admin", "POST", "/api/detections/rules", body); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// A stale version is refused.
	r.RuleInput.Version = r.Version
	r.RuleInput.Severity = "high"
	f.admin("PUT", "/api/detections/rules/"+r.ID, r.RuleInput, &r)
	stale := r.RuleInput
	stale.Version = 1
	if code, _ := f.call("admin-1", "admin", "PUT", "/api/detections/rules/"+r.ID, stale); code != 409 {
		t.Fatalf("stale save %d", code)
	}
	var versions []RuleVersion
	f.admin("GET", "/api/detections/rules/"+r.ID+"/versions", nil, &versions)
	if len(versions) != 2 || versions[0].Version != 2 || versions[0].Rule.Severity != "high" {
		t.Fatalf("versions %+v", versions)
	}
	// Enable through status.
	if code := f.admin("POST", "/api/detections/rules/"+r.ID+"/status", StatusInput{Status: "enabled", Version: r.Version}, &r); code != 200 || r.Status != "enabled" || r.Version != 3 {
		t.Fatalf("enable %d %+v", code, r)
	}
	// Test over the last hours, in the reader's scope.
	f.ingest("host_fw", firewall.Event{At: f.now.Add(-time.Hour), Action: "block", SrcIP: "203.0.113.5", Port: 23, Proto: "tcp", EnvironmentID: f.envA, Ref: "1"},
		firewall.Event{At: f.now.Add(-time.Hour), Action: "block", SrcIP: "203.0.113.6", Port: 23, Proto: "tcp", EnvironmentID: f.envB, Ref: "2"})
	var res TestResult
	f.admin("POST", "/api/detections/test", TestInput{Definition: r.Definition, Hours: 24}, &res)
	if res.Scanned != 2 || res.TotalHits != 2 || len(res.Hits) != 2 {
		t.Fatalf("admin test %+v", res)
	}
	code, b = f.call("reader-a", "viewer", "POST", "/api/detections/test", TestInput{Definition: r.Definition, Hours: 24})
	_ = json.Unmarshal(b, &res)
	if code != 200 || res.TotalHits != 1 || res.Hits[0].EnvironmentID != f.envA {
		t.Fatalf("reader test %d %+v", code, res)
	}
	if code, _ := f.call("admin-1", "admin", "POST", "/api/detections/test", TestInput{Definition: r.Definition, Hours: 500}); code != 400 {
		t.Fatalf("hours bound %d", code)
	}
	// Logs without Observe are reported, not failed silently.
	if code, _ := f.call("admin-1", "admin", "POST", "/api/detections/test", TestInput{Definition: Definition{Source: "logs", Where: `body contains "x"`}}); code != 400 {
		t.Fatalf("logs without Observe %d", code)
	}
	// Empty lists are [] and the overview answers a reader.
	for _, p := range []string{"/api/detections/hits", "/api/detections/rules/" + r.ID + "/suppressions"} {
		code, b := f.call("reader-b", "viewer", "GET", p, nil)
		if code != 200 || strings.TrimSpace(string(b)) != "[]" {
			t.Errorf("%s: %d %s", p, code, b)
		}
	}
	var o Overview
	code, b = f.call("reader-b", "viewer", "GET", "/api/detections", nil)
	if code != 200 || json.Unmarshal(b, &o) != nil || len(o.Hourly) != 24 || o.Recent == nil {
		t.Fatalf("overview %d %s", code, b)
	}
	// Sigma conversion needs the right; settings need an administrator.
	if code, _ := f.call("reader-a", "viewer", "POST", "/api/detections/sigma", SigmaInput{YAML: "title: x"}); code != 403 {
		t.Fatalf("sigma by viewer %d", code)
	}
	var s Settings
	f.admin("GET", "/api/detections/settings", nil, &s)
	s.IntervalSeconds = 120
	f.admin("PUT", "/api/detections/settings", s, &s)
	if s.Version != 1 || s.IntervalSeconds != 120 {
		t.Fatalf("settings %+v", s)
	}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/detections/settings", s); code != 403 {
		t.Fatalf("operator settings %d", code)
	}
	if code, _ := f.call("admin-1", "admin", "PUT", "/api/detections/settings", Settings{Enabled: true, IntervalSeconds: 60, MaxHitsPerRun: 100, Version: 0}); code != 409 {
		t.Fatalf("stale settings %d", code)
	}
}

// TestAuditRules runs a rule over the audit trail.
func TestAuditRules(t *testing.T) {
	f := newFixture(t)
	f.rule(RuleInput{Name: "API Keys", Severity: "low", Status: "enabled", Alert: true,
		Definition: Definition{Source: "audit", Where: `action = "auth.api-key.create" and outcome startswith "success"`, GroupBy: []string{"actor"}}})
	f.run()
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO audit(actor,action,resource,outcome,address,created_at) VALUES('sam','auth.api-key.create','key-1','success','203.0.113.4',$1),('sam','auth.login','','success','203.0.113.4',$1)`, f.now); err != nil {
		t.Fatal(err)
	}
	f.run()
	got := f.hits("admin-1", "admin", "")
	if len(got) != 1 || got[0].Group["actor"] != "sam" || got[0].EnvironmentID != "" {
		t.Fatalf("audit hits %+v", got)
	}
	if got := f.hits("reader-a", "viewer", ""); len(got) != 0 {
		t.Fatal("a reader sees audit hits")
	}
}
