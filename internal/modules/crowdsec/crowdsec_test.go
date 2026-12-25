package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/crowdsec/lapitest"
	"wemanageit/internal/modules/fail2ban"
	"wemanageit/internal/platform"
)

// TestSpike needs both the minimum and the factor over the median.
func TestSpike(t *testing.T) {
	s := defaultSettings()
	counts := make([]int, 2016)
	for i := range counts {
		counts[i] = 2
	}
	if sp := spike(counts, s); sp.Level != "" || sp.Baseline != 6 || !sp.Clear {
		t.Fatalf("quiet %+v", sp)
	}
	counts[0] = 30
	if sp := spike(counts, s); sp.Level != "warning" || sp.Clear {
		t.Fatalf("spike %+v", sp)
	}
	counts[0] = 200
	if sp := spike(counts, s); sp.Level != "critical" {
		t.Fatalf("critical %+v", sp)
	}
}

// TestNormalize checks Ban and Unban input and Local API addresses.
func TestNormalize(t *testing.T) {
	in := ActionInput{Value: "203.0.113.7", Confirm: "203.0.113.7"}
	if err := normalizeAction("ban", &in); err != nil || in.Scope != "ip" || in.Duration != "4h0m0s" || in.Type != "ban" {
		t.Fatalf("defaults %+v %v", in, err)
	}
	in = ActionInput{Value: "203.0.113.9/24", Confirm: "203.0.113.9/24", Duration: "7d", Type: "captcha"}
	if err := normalizeAction("ban", &in); err != nil || in.Scope != "range" || in.Value != "203.0.113.0/24" || in.Duration != "168h0m0s" {
		t.Fatalf("range %+v %v", in, err)
	}
	for _, bad := range []ActionInput{
		{Value: "203.0.113.7", Confirm: "203.0.113.8"},
		{Value: "203.0.113.7"},
		{Value: "example.com", Confirm: "example.com"},
		{Value: "10.0.0.0/4", Confirm: "10.0.0.0/4"},
		{Value: "203.0.113.7", Confirm: "203.0.113.7", Duration: "30s"},
		{Value: "203.0.113.7", Confirm: "203.0.113.7", Type: "drop"},
		{Value: "203.0.113.7", Confirm: "203.0.113.7", Reason: "--all"},
		{Value: "203.0.113.7", Confirm: "203.0.113.7", Scope: "country"},
	} {
		if err := normalizeAction("ban", &bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	for raw, want := range map[string]string{"https://lapi.example.com:8080/": "https://lapi.example.com:8080", "http://10.0.0.5:8080/v1": "http://10.0.0.5:8080"} {
		if got, err := normalizeURL(raw); err != nil || got != want {
			t.Fatalf("%s: %s %v", raw, got, err)
		}
	}
	for _, bad := range []string{"ftp://x", "https://user:pw@x", "https://x/?a=1", "x"} {
		if _, err := normalizeURL(bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

type fixture struct {
	t         *testing.T
	ctx       context.Context
	db        *pgxpool.Pool
	m         *Module
	f2b       *fail2ban.Module
	mux       *http.ServeMux
	env, env2 string
	mu        sync.Mutex
	status    map[string]agentprotocol.CrowdSecStatus
	acted     []agentprotocol.CrowdSecAction
	failOn    string
	raised    map[string]alerts.Event
	resolved  map[string]bool
	approval  *approvals.Request
	launched  []string
	stepUps   int
	rights    map[string]bool
	now       time.Time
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
	schema := "crowdsec_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
CREATE TABLE IF NOT EXISTS host_management(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,enabled boolean NOT NULL DEFAULT false,updated_at timestamptz NOT NULL DEFAULT now());`); err != nil {
		t.Fatal(err)
	}
	vault, err := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, vault); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f2b, err := fail2ban.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: ctx, db: db, m: m, f2b: f2b, mux: http.NewServeMux(), env: platform.ID(), env2: platform.ID(), status: map[string]agentprotocol.CrowdSecStatus{},
		raised: map[string]alerts.Event{}, resolved: map[string]bool{}, rights: map[string]bool{}, now: time.Now().UTC().Truncate(time.Minute)}
	for i, env := range []string{f.env, f.env2} {
		name, agent := []string{"web-1", "web-2"}[i], []string{"agent-1", "agent-2"}[i]
		if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, env, name, "agent://"+agent); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, env); err != nil {
			t.Fatal(err)
		}
	}
	m.Launch = func(id string) { f.mu.Lock(); f.launched = append(f.launched, id); f.mu.Unlock() }
	m.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	m.Status = func(_ context.Context, agent string) (agentprotocol.CrowdSecStatus, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		st, ok := f.status[agent]
		if !ok {
			return agentprotocol.CrowdSecStatus{State: agentprotocol.CrowdSecNotInstalled}, nil
		}
		return st, nil
	}
	m.Act = func(_ context.Context, agent string, in agentprotocol.CrowdSecAction) (agentprotocol.CrowdSecActionResult, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.acted = append(f.acted, in)
		if agent == f.failOn {
			return agentprotocol.CrowdSecActionResult{}, errors.New("cscli failed")
		}
		if in.Op == agentprotocol.CrowdSecBouncerAdd {
			return agentprotocol.CrowdSecActionResult{OK: true, Secret: "bouncer-key-abcdef0123456789"}, nil
		}
		st := f.status[agent]
		kept := []agentprotocol.CrowdSecDecision{}
		for _, d := range st.Decisions {
			if d.Value != in.Value {
				kept = append(kept, d)
			}
		}
		if in.Op == "ban" {
			kept = append(kept, agentprotocol.CrowdSecDecision{ID: int64(9000 + len(f.acted)), Origin: "cscli", Type: in.Type, Scope: "Ip", Value: in.Value, Scenario: in.Reason})
		}
		st.Decisions = kept
		f.status[agent] = st
		return agentprotocol.CrowdSecActionResult{OK: true}, nil
	}
	m.Raise = func(_ context.Context, e alerts.Event) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.raised[e.Key] = e
		delete(f.resolved, e.Key)
		return nil
	}
	m.Resolve = func(_ context.Context, key, _ string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, open := f.raised[key]; open {
			f.resolved[key] = true
			delete(f.raised, key)
		}
		return nil
	}
	m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		f.approval = &q
		return approvals.Approval{ID: "approval-1", State: "waiting"}, nil
	}
	m.HasRight = func(_ context.Context, userID, right string) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return right == Right && f.rights[userID]
	}
	m.StepUp = func(w http.ResponseWriter, r *http.Request) bool {
		f.mu.Lock()
		f.stepUps++
		f.mu.Unlock()
		return true
	}
	m.PublicURL = func(context.Context) string { return "https://198.51.100.10" }
	m.NeverBan, m.SaveNeverBan, m.Fail2ban = f2b.NeverBan, f2b.SaveNeverBan, true
	m.Client = func(bool) *http.Client { return http.DefaultClient }
	m.Register(f.mux)
	return f
}

func (f *fixture) setStatus(agent string, st agentprotocol.CrowdSecStatus) {
	f.mu.Lock()
	f.status[agent] = st
	f.mu.Unlock()
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

// call sends a request as a person with the role; userID is kept so a
// right can be granted.
func (f *fixture) call(role, method, path string, body any) *httptest.ResponseRecorder {
	return f.callAs(platform.User{ID: "user-" + role, Username: "kim", Role: role}, method, path, body)
}

func (f *fixture) callAs(u platform.User, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.RemoteAddr = "192.0.2.50:4000"
	// A browser session, as people make the calls that need one.
	r.AddCookie(&http.Cookie{Name: platform.SessionCookie, Value: "session"})
	r = r.WithContext(platform.WithUser(r.Context(), u))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}

func (f *fixture) run() {
	f.t.Helper()
	f.mu.Lock()
	ids := f.launched
	f.launched = nil
	f.mu.Unlock()
	for _, id := range ids {
		_ = f.m.execute(f.ctx, id)
	}
}

func decision(id int64, value, scenario string) agentprotocol.CrowdSecDecision {
	until := time.Now().Add(4 * time.Hour)
	return agentprotocol.CrowdSecDecision{ID: id, Origin: "crowdsec", Type: "ban", Scope: "Ip", Value: value, Scenario: scenario, Until: &until}
}

func okStatus(decisions ...agentprotocol.CrowdSecDecision) agentprotocol.CrowdSecStatus {
	return agentprotocol.CrowdSecStatus{State: "ok", Version: "v1.6.8", Mode: "host", LAPI: true, Decisions: decisions}
}

// TestPollHistoryAndAlerts keeps decisions, records new and ended ones
// after the first read, and raises and resolves the Server alerts.
func TestPollHistoryAndAlerts(t *testing.T) {
	f := newFixture(t)
	old := f.now.Add(-3 * time.Hour)
	st := okStatus(decision(1, "203.0.113.1", "crowdsecurity/ssh-bf"))
	st.Bouncers = []agentprotocol.CrowdSecBouncer{{Name: "nginx", IPAddress: "127.0.0.1", Valid: true, LastPull: &old}}
	st.Machines = []agentprotocol.CrowdSecMachine{{MachineID: "web-1", IPAddress: "127.0.0.1", Validated: true, LastHeartbeat: &f.now}}
	st.Hub = []agentprotocol.CrowdSecHubItem{{Kind: "collections", Name: "crowdsecurity/linux", UpdateAvailable: true}}
	st.Alerts = []agentprotocol.CrowdSecAlert{{ID: 10, Scenario: "crowdsecurity/ssh-bf", SourceScope: "Ip", SourceValue: "203.0.113.1", Country: "NL", CreatedAt: &f.now}}
	f.setStatus("agent-1", st)
	f.m.pollDue(f.ctx)
	var v ServerView
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/crowdsec", nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("view %d %s", w.Code, w.Body)
	}
	if v.State != "ok" || len(v.Decisions) != 1 || len(v.Bouncers) != 1 || !v.Bouncers[0].Stale || len(v.Alerts) != 1 || len(v.Hub) != 1 {
		t.Fatalf("view %+v", v)
	}
	if _, ok := f.raised["crowdsec:bouncers:"+f.env]; !ok {
		t.Fatalf("stale bouncer not raised: %v", f.raised)
	}
	if e, ok := f.raised["crowdsec:hub:"+f.env]; !ok || e.Level != "info" {
		t.Fatalf("hub not raised: %v", f.raised)
	}
	var events []Event
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/crowdsec/events", nil); json.Unmarshal(w.Body.Bytes(), &events) != nil || len(events) != 0 {
		t.Fatalf("first read recorded history %s", w.Body)
	}
	// 25 new decisions: history and a spike; one decision ended.
	var many []agentprotocol.CrowdSecDecision
	for i := 0; i < 25; i++ {
		many = append(many, decision(int64(100+i), "198.51.100."+strconv.Itoa(i+20), "crowdsecurity/http-probing"))
	}
	f.setStatus("agent-1", okStatus(many...))
	f.advance(5 * time.Minute)
	f.m.pollDue(f.ctx)
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/crowdsec/events", nil); json.Unmarshal(w.Body.Bytes(), &events) != nil || len(events) != 26 {
		t.Fatalf("events %s", w.Body)
	}
	if e, ok := f.raised["crowdsec:spike:env:"+f.env]; !ok || e.Type != alerts.CrowdSecDecisionSpike || e.Details["decisions"] != "25" {
		t.Fatalf("spike %+v", f.raised)
	}
	if !f.resolved["crowdsec:bouncers:"+f.env] {
		t.Fatal("bouncers alert not resolved when the bouncer list emptied")
	}
	// A decision on a protected address: a critical alert.
	f.setStatus("agent-1", okStatus(decision(500, "198.51.100.10", "crowdsecurity/http-bad-user-agent")))
	f.advance(5 * time.Minute)
	f.m.pollDue(f.ctx)
	if e, ok := f.raised["crowdsec:protected:env:"+f.env]; !ok || e.Level != "critical" || e.Type != alerts.CrowdSecProtectedBanned {
		t.Fatalf("protected %+v", f.raised)
	}
	// CrowdSec stops: an alert; what was read stays shown.
	f.setStatus("agent-1", agentprotocol.CrowdSecStatus{State: "not_running", Message: "CrowdSec is not running"})
	f.advance(5 * time.Minute)
	f.m.pollDue(f.ctx)
	if _, ok := f.raised["crowdsec:down:"+f.env]; !ok {
		t.Fatalf("down not raised %+v", f.raised)
	}
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/crowdsec", nil); !strings.Contains(w.Body.String(), "198.51.100.10") {
		t.Fatalf("stopped view %s", w.Body)
	}
	// The fleet page and metrics see it.
	var fleet Fleet
	if w := f.call("viewer", "GET", "/api/crowdsec", nil); json.Unmarshal(w.Body.Bytes(), &fleet) != nil || len(fleet.Servers) != 1 || fleet.Decisions != 1 || len(fleet.Hourly) != 168 {
		t.Fatalf("fleet %s", w.Body)
	}
	found := false
	for _, s := range f.m.Samples(f.ctx) {
		found = found || s.Name == "wmi_crowdsec_active_decisions"
	}
	if !found {
		t.Fatal("no active decision metric")
	}
	b, err := f.m.InventorySource().Collect(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = b
}

// TestBanGuards: a right, a named confirmation, and never a protected
// address; requests are audited, run and re-read.
func TestBanGuards(t *testing.T) {
	f := newFixture(t)
	f.setStatus("agent-1", okStatus())
	f.m.pollDue(f.ctx)
	path := "/api/environments/" + f.env + "/crowdsec/ban"
	body := func(v string) map[string]any { return map[string]any{"value": v, "confirm": v, "duration": "1h"} }
	if w := f.call("viewer", "POST", path, body("203.0.113.5")); w.Code != 403 {
		t.Fatalf("viewer %d", w.Code)
	}
	if w := f.call("operator", "POST", path, body("203.0.113.5")); w.Code != 403 {
		t.Fatalf("operator without the right %d", w.Code)
	}
	f.rights["user-operator"] = true
	if w := f.call("operator", "POST", path, map[string]any{"value": "203.0.113.5", "confirm": "203.0.113.6"}); w.Code != 400 {
		t.Fatalf("wrong confirmation %d", w.Code)
	}
	// The requester's own address and WeManageIt's are refused, as are
	// ranges holding them and the Never Ban list.
	if _, err := f.f2b.SaveNeverBan(f.ctx, httptest.NewRequest("PUT", "/", nil).WithContext(platform.WithUser(f.ctx, platform.User{Username: "admin", Role: "admin"})), []string{"10.0.0.0/8"}, 0); err != nil {
		t.Fatal(err)
	}
	for _, protected := range []string{"192.0.2.50", "198.51.100.10", "198.51.100.0/24", "10.2.3.4"} {
		if w := f.call("operator", "POST", path, body(protected)); w.Code != 400 || !strings.Contains(w.Body.String(), "protected") {
			t.Fatalf("protected %s: %d %s", protected, w.Code, w.Body)
		}
	}
	w := f.call("operator", "POST", path, body("203.0.113.5"))
	if w.Code != 202 {
		t.Fatalf("ban %d %s", w.Code, w.Body)
	}
	if w := f.call("operator", "POST", path, body("203.0.113.5")); w.Code != 409 {
		t.Fatalf("duplicate %d", w.Code)
	}
	f.run()
	if len(f.acted) != 1 || f.acted[0].Op != "ban" || f.acted[0].Value != "203.0.113.5" || f.acted[0].Duration != "1h0m0s" {
		t.Fatalf("acted %+v", f.acted)
	}
	var v ServerView
	_ = json.Unmarshal(f.call("viewer", "GET", "/api/environments/"+f.env+"/crowdsec", nil).Body.Bytes(), &v)
	if len(v.Decisions) != 1 || len(v.Requests) != 1 || v.Requests[0].State != "done" {
		t.Fatalf("after ban %+v", v)
	}
	var n int
	_ = f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('crowdsec.ban','crowdsec.ban.run') AND outcome='success'`).Scan(&n)
	if n != 2 {
		t.Fatalf("audit rows %d", n)
	}
	_ = f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='crowdsec.ban' AND outcome='denied'`).Scan(&n)
	if n != 4 {
		t.Fatalf("denied audit rows %d", n)
	}
	// Unban behind an approval.
	settings, _ := f.m.Settings(f.ctx)
	settings.Approval.Mode = "unban"
	if w := f.call("admin", "PUT", "/api/crowdsec/settings", settings); w.Code != 200 {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	var req Request
	w = f.call("operator", "POST", "/api/environments/"+f.env+"/crowdsec/unban", map[string]any{"value": "203.0.113.5", "confirm": "203.0.113.5"})
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || req.State != "approval" || f.approval == nil {
		t.Fatalf("unban %d %s", w.Code, w.Body)
	}
	f.m.ApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: req.ID, State: "approved"})
	f.run()
	if len(f.acted) != 2 || f.acted[1].Op != "unban" {
		t.Fatalf("acted %+v", f.acted)
	}
}

// TestFleetPartialAndStepUp bans on two Servers, one failing, after a
// recent sign-in.
func TestFleetPartialAndStepUp(t *testing.T) {
	f := newFixture(t)
	f.setStatus("agent-1", okStatus())
	f.setStatus("agent-2", okStatus())
	f.m.pollDue(f.ctx)
	f.failOn = "agent-2"
	var req Request
	w := f.call("admin", "POST", "/api/crowdsec/ban", map[string]any{"value": "203.0.113.0/24", "confirm": "203.0.113.0/24", "servers": []string{f.env, f.env2}})
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || len(req.Steps) != 2 || f.stepUps != 1 {
		t.Fatalf("fleet ban %d %s (step-ups %d)", w.Code, w.Body, f.stepUps)
	}
	f.run()
	var list []Request
	_ = json.Unmarshal(f.call("admin", "GET", "/api/crowdsec/requests", nil).Body.Bytes(), &list)
	if len(list) != 1 || list[0].State != "partial" || list[0].Steps[1].State != "failed" && list[0].Steps[0].State != "failed" {
		t.Fatalf("requests %+v", list)
	}
	// The Go interface goes through the same checks.
	if _, err := f.m.AddDecision(f.ctx, platform.User{ID: "x", Role: "viewer"}, "", ActionInput{Value: "203.0.113.9", Confirm: "203.0.113.9", Servers: []string{f.env}}); err == nil {
		t.Fatal("viewer added a decision")
	}
	if _, err := f.m.AddDecision(f.ctx, platform.User{ID: "x", Username: "flow", Role: "admin"}, "203.0.113.9", ActionInput{Value: "203.0.113.9", Confirm: "203.0.113.9", Servers: []string{f.env}}); err == nil {
		t.Fatal("banned the requester's own address")
	}
	f.failOn = ""
	if _, err := f.m.AddDecision(f.ctx, platform.User{ID: "x", Username: "flow", Role: "admin"}, "", ActionInput{Value: "203.0.113.9", Confirm: "203.0.113.9", Servers: []string{f.env}}); err != nil {
		t.Fatal(err)
	}
	f.run()
	list2, err := f.m.ActiveDecisions(f.ctx, nil, DecisionFilter{Q: "203.0.113.0/24"})
	if err != nil || len(list2) == 0 {
		t.Fatalf("active %v %v", list2, err)
	}
	if _, err := f.m.RemoveDecision(f.ctx, platform.User{ID: "x", Username: "flow", Role: "admin"}, "", ActionInput{Value: "203.0.113.9", Confirm: "203.0.113.9"}); err != nil {
		t.Fatal(err)
	}
}

// TestLocalAPI reads decisions and alerts from a fake Local API with a
// bouncer key and a machine login, bans and unbans through the machine,
// and never returns, audits or logs either credential.
func TestLocalAPI(t *testing.T) {
	f := newFixture(t)
	const key, password = "bouncer-key-0123456789abcdef", "machine-password-fedcba9876543210"
	l := lapitest.New(key, "wmi", password)
	defer l.Close()
	l.Add(lapitest.Alert{Scenario: "crowdsecurity/ssh-bf", Source: &lapitest.Source{Scope: "Ip", Value: "203.0.113.20", CN: "DE"}, EventsCount: 6,
		Decisions: []lapitest.Decision{{Origin: "crowdsec", Type: "ban", Scope: "Ip", Value: "203.0.113.20", Duration: "4h", Scenario: "crowdsecurity/ssh-bf"}}})
	var logs bytes.Buffer
	var conns []Connection
	for _, in := range []ConnectionInput{
		{Name: "Edge bouncer", URL: l.URL + "/v1", Auth: "bouncer", Secret: key},
		{Name: "Edge machine", URL: l.URL, Auth: "machine", MachineID: "wmi", Secret: password},
	} {
		if w := f.call("operator", "POST", "/api/crowdsec/connections", in); w.Code != 403 {
			t.Fatalf("operator created a connection %d", w.Code)
		}
		w := f.call("admin", "POST", "/api/crowdsec/connections", in)
		var c Connection
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &c) != nil || !c.HasSecret {
			t.Fatalf("create %d %s", w.Code, w.Body)
		}
		logs.Write(w.Body.Bytes())
		conns = append(conns, c)
	}
	f.m.pollLAPIs(f.ctx, true)
	for _, c := range conns {
		w := f.call("admin", "POST", "/api/crowdsec/connections/"+c.ID+"/test", nil)
		logs.Write(w.Body.Bytes())
		if !strings.Contains(w.Body.String(), `"ok":true`) {
			t.Fatalf("test %s", w.Body)
		}
	}
	w := f.call("viewer", "GET", "/api/crowdsec", nil)
	logs.Write(w.Body.Bytes())
	var fleet Fleet
	if json.Unmarshal(w.Body.Bytes(), &fleet) != nil || len(fleet.Connections) != 2 || fleet.Decisions != 2 || fleet.Alerts24h != 1 {
		t.Fatalf("fleet %s", w.Body)
	}
	// Ban through the machine; a bouncer connection cannot.
	f.rights["user-operator"] = true
	w = f.call("operator", "POST", "/api/crowdsec/ban", map[string]any{"value": "203.0.113.30", "confirm": "203.0.113.30", "connections": []string{conns[0].ID, conns[1].ID}})
	var req Request
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || len(req.Steps) != 1 || req.Steps[0].ID != conns[1].ID {
		t.Fatalf("lapi ban %d %s", w.Code, w.Body)
	}
	f.run()
	if active := l.Active(); len(active) != 2 || active[1].Value != "203.0.113.30" || active[1].Origin != "cscli" {
		t.Fatalf("lapi decisions %+v", active)
	}
	w = f.call("operator", "POST", "/api/crowdsec/unban", map[string]any{"value": "203.0.113.30", "confirm": "203.0.113.30"})
	if w.Code != 202 {
		t.Fatalf("lapi unban %d %s", w.Code, w.Body)
	}
	f.run()
	if active := l.Active(); len(active) != 1 {
		t.Fatalf("after unban %+v", active)
	}
	// The Local API going away raises an alert.
	l.Down = true
	f.m.pollLAPIs(f.ctx, true)
	if e, ok := f.raised["crowdsec:lapi:"+conns[0].ID]; !ok || e.Type != alerts.CrowdSecLAPIUnreachable {
		t.Fatalf("unreachable %+v", f.raised)
	}
	logs.WriteString(f.raised["crowdsec:lapi:"+conns[0].ID].Message)
	// Updating without the credential keeps it; changing the address needs it.
	upd := ConnectionInput{Name: "Edge bouncer 2", URL: l.URL, Auth: "bouncer", Revision: 1}
	if w := f.call("admin", "PUT", "/api/crowdsec/connections/"+conns[0].ID, upd); w.Code != 200 {
		t.Fatalf("update %d %s", w.Code, w.Body)
	}
	upd.URL, upd.Revision = "https://other.example.com", 2
	if w := f.call("admin", "PUT", "/api/crowdsec/connections/"+conns[0].ID, upd); w.Code != 400 {
		t.Fatalf("moved the credential %d", w.Code)
	}
	// Secret-leak check: responses, audit rows, alerts, stored rows.
	var audit string
	_ = f.db.QueryRow(f.ctx, `SELECT COALESCE(string_agg(action||resource||COALESCE(details::text,''),' '),'') FROM audit`).Scan(&audit)
	var stored string
	_ = f.db.QueryRow(f.ctx, `SELECT string_agg(secret||message,' ') FROM crowdsec_lapis`).Scan(&stored)
	for _, secret := range []string{key, password} {
		for name, text := range map[string]string{"responses": logs.String(), "audit": audit, "stored": stored} {
			if strings.Contains(text, secret) {
				t.Fatalf("%s holds a credential", name)
			}
		}
	}
	if !strings.Contains(audit, "crowdsec.connection.create") {
		t.Fatal("connection not audited")
	}
	// The key went as X-Api-Key and the password only to the login.
	for _, r := range l.Requests {
		if strings.Contains(r.Path, key) || strings.Contains(r.Path, password) || (r.APIKey != "" && r.Bearer != "") {
			t.Fatalf("request %+v", r)
		}
	}
	// A new bouncer's key is shown once, never kept or audited.
	f.setStatus("agent-1", okStatus())
	f.m.pollDue(f.ctx)
	w = f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/bouncers", map[string]string{"name": "traefik"})
	if w.Code != 201 || !strings.Contains(w.Body.String(), "bouncer-key-abcdef0123456789") {
		t.Fatalf("add bouncer %d %s", w.Code, w.Body)
	}
	_ = f.db.QueryRow(f.ctx, `SELECT COALESCE(string_agg(resource||COALESCE(details::text,''),' '),'') FROM audit`).Scan(&audit)
	if strings.Contains(audit, "bouncer-key-abcdef0123456789") || !strings.Contains(audit, "traefik") {
		t.Fatal("bouncer key audited, or the bouncer not audited")
	}
}

// TestPrivacyTruncation keeps full addresses for 30 days, then their
// network, in history, alerts and finished requests; active decisions
// keep theirs.
func TestPrivacyTruncation(t *testing.T) {
	f := newFixture(t)
	f.setStatus("agent-1", okStatus(decision(1, "203.0.113.77", "x")))
	f.m.pollDue(f.ctx)
	old := f.now.Add(-31 * 24 * time.Hour)
	if _, err := f.db.Exec(f.ctx, `INSERT INTO crowdsec_events(source,environment_id,kind,value,at) VALUES($1,$2,'decision','203.0.113.77',$3),($1,$2,'decision','2001:db8:1:2::9',$4)`,
		"env:"+f.env, f.env, old, f.now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `INSERT INTO crowdsec_alerts(source,environment_id,alert_id,source_value,created_at) VALUES($1,$2,1,'203.0.113.77',$3)`, "env:"+f.env, f.env, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `INSERT INTO crowdsec_requests(id,op,value,targets,state,created_at) VALUES($1,'ban','198.51.100.99','[]','done',$2)`, platform.ID(), old); err != nil {
		t.Fatal(err)
	}
	if err := f.m.prune(f.ctx); err != nil {
		t.Fatal(err)
	}
	var values []string
	rows, _ := f.db.Query(f.ctx, `SELECT value||':'||truncated FROM crowdsec_events UNION ALL SELECT source_value||':'||truncated FROM crowdsec_alerts UNION ALL SELECT value||':'||truncated FROM crowdsec_requests UNION ALL SELECT value FROM crowdsec_decisions ORDER BY 1`)
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		values = append(values, s)
	}
	rows.Close()
	want := "198.51.100.0/24:true,2001:db8:1:2::9:false,203.0.113.0/24:true,203.0.113.0/24:true,203.0.113.77"
	if strings.Join(values, ",") != want {
		t.Fatalf("got %v", values)
	}
}

// TestIntrusionOverview combines Fail2ban and CrowdSec and edits the
// shared Never Ban list.
func TestIntrusionOverview(t *testing.T) {
	f := newFixture(t)
	f.setStatus("agent-1", okStatus(decision(1, "203.0.113.1", "crowdsecurity/ssh-bf"), decision(2, "203.0.113.2", "crowdsecurity/ssh-bf")))
	f.m.pollDue(f.ctx)
	if _, err := f.db.Exec(f.ctx, `INSERT INTO fail2ban_bans(environment_id,jail,address,first_seen) VALUES($1,'sshd','203.0.113.1',now()),($1,'sshd','203.0.113.3',now())`, f.env); err != nil {
		t.Fatal(err)
	}
	var o Overview
	if w := f.call("viewer", "GET", "/api/intrusion", nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &o) != nil {
		t.Fatalf("overview %d %s", w.Code, w.Body)
	}
	if len(o.Blocked) != 3 || o.Blocked[0].Value != "203.0.113.1" || len(o.Blocked[0].Engines) != 2 || o.Both != 1 || o.CrowdSecBlocked != 2 || o.Fail2banBlocked != 2 {
		t.Fatalf("overview %+v", o)
	}
	if w := f.call("operator", "PUT", "/api/intrusion/never-ban", map[string]any{"neverBan": []string{"10.0.0.0/8"}, "version": o.NeverBanVersion}); w.Code != 403 {
		t.Fatalf("operator saved the list %d", w.Code)
	}
	if w := f.call("admin", "PUT", "/api/intrusion/never-ban", map[string]any{"neverBan": []string{"10.0.0.0/8", "bad"}, "version": o.NeverBanVersion}); w.Code != 400 {
		t.Fatalf("bad entry %d", w.Code)
	}
	if w := f.call("admin", "PUT", "/api/intrusion/never-ban", map[string]any{"neverBan": []string{"10.0.0.0/8"}, "version": o.NeverBanVersion}); w.Code != 200 {
		t.Fatalf("save %d %s", w.Code, w.Body)
	}
	if w := f.call("admin", "PUT", "/api/intrusion/never-ban", map[string]any{"neverBan": []string{"10.0.0.0/8"}, "version": o.NeverBanVersion}); w.Code != 409 {
		t.Fatalf("stale save %d", w.Code)
	}
	if list, _ := f.f2b.NeverBan(f.ctx); len(list) != 1 || list[0] != "10.0.0.0/8" {
		t.Fatalf("shared list %v", list)
	}
}

// TestFlowBan: a check answers what a ban would do and records nothing; a
// Flow's approved step may ban in several places without a recent sign-in,
// but only exactly what was approved and only by someone who may ban.
func TestFlowBan(t *testing.T) {
	f := newFixture(t)
	f.setStatus("agent-1", okStatus())
	f.setStatus("agent-2", okStatus())
	f.m.pollDue(f.ctx)
	f.m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		platform.Error(w, 403, "sign in again")
		return false
	}
	f.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		return platform.User{ID: id, Role: map[string]string{"boss": "admin", "helper": "operator"}[id]}, id != "gone"
	}
	body := map[string]any{"value": "203.0.113.7", "confirm": "203.0.113.7", "duration": "1d", "reason": "alert", "servers": []string{f.env2, f.env}}
	check := map[string]any{"check": true}
	for k, v := range body {
		check[k] = v
	}
	var plan Request
	if w := f.call("admin", "POST", "/api/crowdsec/ban", check); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &plan) != nil || plan.State != "checked" || len(plan.Steps) != 2 ||
		plan.Params["duration"] != "24h0m0s" || len(plan.Fingerprint) != 64 {
		t.Fatalf("check %d %s", w.Code, w.Body)
	}
	var n int
	if f.db.QueryRow(f.ctx, `SELECT count(*) FROM crowdsec_requests`).Scan(&n); n != 0 {
		t.Fatalf("a check recorded %d requests", n)
	}
	if w := f.call("viewer", "POST", "/api/crowdsec/ban", check); w.Code != 403 {
		t.Fatalf("a viewer's check %d", w.Code)
	}
	ban := func(by, print string, body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/api/crowdsec/ban", bytes.NewReader(raw))
		ctx := platform.WithFlowRun(platform.WithUser(r.Context(), platform.User{ID: "runner", Username: "runner", Role: "admin"}), "flow-1")
		if by != "" {
			ctx = platform.WithApprovedStep(ctx, platform.ApprovedStepInfo{By: by, ByID: by, Fingerprint: print})
		}
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r.WithContext(ctx))
		return w
	}
	other := map[string]any{}
	for k, v := range body {
		other[k] = v
	}
	other["duration"] = "7d"
	for name, tc := range map[string]struct {
		w    *httptest.ResponseRecorder
		code int
	}{
		"no approval":                 {ban("", "", body), 403},
		"approved something else":     {ban("boss", plan.Fingerprint, other), 409},
		"approver who may not ban":    {ban("helper", plan.Fingerprint, body), 403},
		"approver who is not active":  {ban("gone", plan.Fingerprint, body), 403},
		"approved by someone who may": {ban("boss", plan.Fingerprint, body), 202},
	} {
		if tc.w.Code != tc.code {
			t.Errorf("%s: %d %s", name, tc.w.Code, tc.w.Body)
		}
	}
	f.run()
	if len(f.acted) != 2 || f.acted[0].Value != "203.0.113.7" || f.acted[0].Reason != "alert" {
		t.Fatalf("acted %+v", f.acted)
	}
}
