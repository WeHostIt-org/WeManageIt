package fail2ban

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

func ban(jail, addr string) Ban { return Ban{Jail: jail, Address: addr} }

// TestDiff finds new and gone bans and counts bans from the Total banned
// counter, through restarts, without counting the first read.
func TestDiff(t *testing.T) {
	st := agentprotocol.Fail2banStatus{State: "ok", Jails: []agentprotocol.Fail2banJail{
		{Name: "sshd", TotalBanned: 12, CurrentBanned: 2, Bans: []agentprotocol.Fail2banBan{{Address: "203.0.113.1"}, {Address: "203.0.113.2"}}},
		{Name: "nginx", TotalBanned: 3, CurrentBanned: 1, Bans: []agentprotocol.Fail2banBan{{Address: "198.51.100.1"}}},
	}}
	first := diff(map[Ban]bool{}, map[string]int64{}, st)
	if len(first.Banned) != 0 || len(first.Counts) != 0 {
		t.Fatalf("first read %+v", first)
	}
	c := diff(map[Ban]bool{ban("sshd", "203.0.113.1"): true, ban("sshd", "203.0.113.9"): true}, map[string]int64{"sshd": 9}, st)
	if len(c.Banned) != 2 || c.Banned[0] != ban("nginx", "198.51.100.1") || c.Banned[1] != ban("sshd", "203.0.113.2") {
		t.Fatalf("banned %+v", c.Banned)
	}
	if len(c.Gone) != 1 || c.Gone[0] != ban("sshd", "203.0.113.9") {
		t.Fatalf("gone %+v", c.Gone)
	}
	// sshd grew by 3; nginx is new, so its current bans count.
	if c.Counts["sshd"] != 3 || c.Counts["nginx"] != 1 {
		t.Fatalf("counts %+v", c.Counts)
	}
	restarted := diff(map[Ban]bool{}, map[string]int64{"sshd": 500, "nginx": 3}, st)
	if restarted.Counts["sshd"] != 12 || restarted.Counts["nginx"] != 0 {
		t.Fatalf("restart %+v", restarted.Counts)
	}
}

// TestSpike needs both the minimum and the factor over the median, and
// clears only after an hour below the threshold.
func TestSpike(t *testing.T) {
	s := defaultSettings()
	counts := make([]int, 2016)
	for i := range counts {
		counts[i] = 2 // 6 per 15 minutes usually
	}
	if sp := spike(counts, s); sp.Level != "" || sp.Baseline != 6 || !sp.Clear {
		t.Fatalf("quiet %+v", sp)
	}
	counts[0], counts[1], counts[2] = 10, 10, 9 // 29: above 20 but under 5×6
	if sp := spike(counts, s); sp.Level != "" || sp.Recent != 29 {
		t.Fatalf("under the factor %+v", sp)
	}
	counts[0] = 20 // 39 ≥ 30
	if sp := spike(counts, s); sp.Level != "warning" || sp.Clear {
		t.Fatalf("spike %+v", sp)
	}
	counts[0] = 200
	if sp := spike(counts, s); sp.Level != "critical" {
		t.Fatalf("critical %+v", sp)
	}
	// A spike 30 minutes ago does not clear yet; one over an hour ago does.
	quiet := make([]int, 2016)
	quiet[6] = 50
	if sp := spike(quiet, s); sp.Level != "" || sp.Clear {
		t.Fatalf("recent spike %+v", sp)
	}
	quiet[6], quiet[14] = 0, 50
	if sp := spike(quiet, s); !sp.Clear {
		t.Fatalf("old spike %+v", sp)
	}
}

// TestSettings validates ranges, the Never Ban list and the policy.
func TestSettings(t *testing.T) {
	s := defaultSettings()
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*Settings){
		func(s *Settings) { s.EventDays = 3 },
		func(s *Settings) { s.SpikeFactor = 0.5 },
		func(s *Settings) { s.Approval.Mode = "sometimes" },
		func(s *Settings) { s.Protected = []string{"10.0.0.0/8", "not-an-address"} },
	} {
		c := defaultSettings()
		bad(&c)
		if c.validate() == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
	ranges := []netip.Prefix{}
	for _, p := range []string{"10.0.0.0/8", "2001:db8::/32", "192.0.2.7"} {
		pr, err := parsePrefix(p)
		if err != nil {
			t.Fatal(err)
		}
		ranges = append(ranges, pr)
	}
	for addr, want := range map[string]bool{"10.1.2.3": true, "::ffff:10.1.2.3": true, "2001:db8::5": true, "192.0.2.7": true, "192.0.2.8": false} {
		if covers(ranges, netip.MustParseAddr(addr)) != want {
			t.Fatalf("covers %s", addr)
		}
	}
	if !needsApproval(Settings{Approval: ApprovalPolicy{Mode: "unban"}}, "unban") || needsApproval(Settings{Approval: ApprovalPolicy{Mode: "unban"}}, "ban") {
		t.Fatal("unban policy")
	}
}

type fixture struct {
	t        *testing.T
	ctx      context.Context
	m        *Module
	mux      *http.ServeMux
	env      string
	status   agentprotocol.Fail2banStatus
	mu       sync.Mutex
	acted    []agentprotocol.Fail2banAction
	raised   map[string]alerts.Event
	resolved map[string]bool
	approval *approvals.Request
	launched []string
	now      time.Time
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
	schema := "fail2ban_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f := &fixture{t: t, ctx: ctx, m: m, mux: http.NewServeMux(), env: platform.ID(), raised: map[string]alerts.Event{}, resolved: map[string]bool{},
		now: time.Date(2026, 11, 2, 12, 1, 0, 0, time.UTC)}
	if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'web-1','agent://agent-1')`, f.env); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, f.env); err != nil {
		t.Fatal(err)
	}
	m.Launch = func(id string) { f.mu.Lock(); f.launched = append(f.launched, id); f.mu.Unlock() }
	m.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	m.Status = func(_ context.Context, agent string) (agentprotocol.Fail2banStatus, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if agent != "agent-1" {
			t.Errorf("agent %q", agent)
		}
		return f.status, nil
	}
	m.Act = func(_ context.Context, agent string, in agentprotocol.Fail2banAction) (agentprotocol.Fail2banActionResult, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.acted = append(f.acted, in)
		// Fail2ban answers the next read with the change made.
		for i, j := range f.status.Jails {
			if j.Name != in.Jail {
				continue
			}
			kept := []agentprotocol.Fail2banBan{}
			for _, b := range j.Bans {
				if b.Address != in.Address {
					kept = append(kept, b)
				}
			}
			if in.Op == "ban" {
				kept = append(kept, agentprotocol.Fail2banBan{Address: in.Address})
				f.status.Jails[i].TotalBanned++
			}
			f.status.Jails[i].Bans, f.status.Jails[i].CurrentBanned = kept, len(kept)
		}
		return agentprotocol.Fail2banActionResult{OK: true, Output: "1"}, nil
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
	m.Register(f.mux)
	return f
}

func (f *fixture) setStatus(st agentprotocol.Fail2banStatus) {
	f.mu.Lock()
	f.status = st
	f.mu.Unlock()
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fixture) call(role, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.RemoteAddr = "192.0.2.50:4000"
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: platform.ID(), Username: "kim", Role: role}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}

func jail(name string, total int64, addrs ...string) agentprotocol.Fail2banJail {
	j := agentprotocol.Fail2banJail{Name: name, TotalBanned: total, CurrentBanned: len(addrs), Bans: []agentprotocol.Fail2banBan{}}
	for _, a := range addrs {
		j.Bans = append(j.Bans, agentprotocol.Fail2banBan{Address: a})
	}
	return j
}

// TestPollHistoryAndAlerts keeps jails and bans, records new and gone bans
// and counts, raises a ban spike and Fail2ban stopping, and resolves them.
func TestPollHistoryAndAlerts(t *testing.T) {
	f := newFixture(t)
	f.setStatus(agentprotocol.Fail2banStatus{State: "ok", Version: "1.0.2", Mode: "host", Jails: []agentprotocol.Fail2banJail{jail("sshd", 40, "203.0.113.1")}})
	f.m.pollDue(f.ctx)
	var v ServerView
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/fail2ban", nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("view %d %s", w.Code, w.Body)
	}
	if v.State != "ok" || v.Version != "1.0.2" || len(v.Jails) != 1 || len(v.Bans) != 1 || !v.HostManagement || len(v.Hourly) != 168 {
		t.Fatalf("view %+v", v)
	}
	// Not due again for 5 minutes.
	f.setStatus(agentprotocol.Fail2banStatus{State: "ok", Jails: []agentprotocol.Fail2banJail{jail("sshd", 70, "203.0.113.2", "203.0.113.3")}})
	f.m.pollDue(f.ctx)
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/fail2ban", nil); !strings.Contains(w.Body.String(), "203.0.113.1") {
		t.Fatal("polled before it was due")
	}
	f.advance(5 * time.Minute)
	f.m.pollDue(f.ctx)
	var events []Event
	w := f.call("viewer", "GET", "/api/environments/"+f.env+"/fail2ban/events", nil)
	if json.Unmarshal(w.Body.Bytes(), &events) != nil || len(events) != 3 {
		t.Fatalf("events %s", w.Body)
	}
	kinds := map[string]string{}
	for _, e := range events {
		kinds[e.Address] = e.Kind
	}
	if kinds["203.0.113.1"] != "gone" || kinds["203.0.113.2"] != "ban" || kinds["203.0.113.3"] != "ban" {
		t.Fatalf("event kinds %v", kinds)
	}
	// 30 bans in 15 minutes against a baseline of 0: a spike.
	spikeKey := "fail2ban:spike:" + f.env + ":sshd"
	if e, ok := f.raised[spikeKey]; !ok || e.Type != alerts.Fail2ban || e.Level != "warning" || e.Details["bans"] != "30" || strings.Contains(e.Title, "203.0.113") {
		t.Fatalf("spike %+v", f.raised)
	}
	var fleet Fleet
	if w := f.call("viewer", "GET", "/api/fail2ban", nil); json.Unmarshal(w.Body.Bytes(), &fleet) != nil || len(fleet.Servers) != 1 || fleet.Banned != 2 || fleet.Spiking != 1 || fleet.Bans24h != 30 {
		t.Fatalf("fleet %s", w.Body)
	}
	// Quiet for over an hour: the spike resolves.
	for i := 0; i < 14; i++ {
		f.advance(5 * time.Minute)
		f.m.pollDue(f.ctx)
	}
	if !f.resolved[spikeKey] {
		t.Fatalf("spike not resolved: %+v", f.raised)
	}
	// Fail2ban stops: an alert; the bans last read stay shown.
	f.setStatus(agentprotocol.Fail2banStatus{State: "not_running", Message: "Fail2ban is not running"})
	f.advance(5 * time.Minute)
	f.m.pollDue(f.ctx)
	if _, ok := f.raised["fail2ban:down:"+f.env]; !ok {
		t.Fatalf("down not raised: %+v", f.raised)
	}
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/fail2ban", nil); !strings.Contains(w.Body.String(), "203.0.113.2") || !strings.Contains(w.Body.String(), `"state":"not_running"`) {
		t.Fatalf("stopped view %s", w.Body)
	}
	f.setStatus(agentprotocol.Fail2banStatus{State: "ok", Jails: []agentprotocol.Fail2banJail{jail("sshd", 70, "203.0.113.2", "203.0.113.3")}})
	f.advance(5 * time.Minute)
	f.m.pollDue(f.ctx)
	if !f.resolved["fail2ban:down:"+f.env] {
		t.Fatal("down not resolved")
	}
	// A protected address Fail2ban banned is critical.
	if w := f.call("admin", "GET", "/api/fail2ban/settings", nil); w.Code != 200 {
		t.Fatalf("settings %d", w.Code)
	}
	s := defaultSettings()
	s.Protected = []string{"203.0.113.0/30"}
	if w := f.call("admin", "PUT", "/api/fail2ban/settings", s); w.Code != 200 {
		t.Fatalf("save settings %d %s", w.Code, w.Body)
	}
	if w := f.call("admin", "PUT", "/api/fail2ban/settings", s); w.Code != 409 {
		t.Fatalf("stale settings saved: %d", w.Code)
	}
	if w := f.call("operator", "PUT", "/api/fail2ban/settings", s); w.Code != 403 {
		t.Fatalf("operator saved settings: %d", w.Code)
	}
	f.advance(5 * time.Minute)
	f.m.pollDue(f.ctx)
	if e, ok := f.raised["fail2ban:protected:"+f.env]; !ok || e.Level != "critical" {
		t.Fatalf("protected %+v", f.raised)
	}
	// History beyond its retention is pruned.
	f.advance(31 * 24 * time.Hour)
	if err := f.m.prune(f.ctx); err != nil {
		t.Fatal(err)
	}
	if w := f.call("viewer", "GET", "/api/environments/"+f.env+"/fail2ban/events", nil); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("not pruned %s", w.Body)
	}
}

// TestBanUnban refuses protected addresses and unknown jails, runs a ban
// as an execution recorded in history and the audit log, and holds an
// unban for an approval when the policy asks.
func TestBanUnban(t *testing.T) {
	f := newFixture(t)
	f.setStatus(agentprotocol.Fail2banStatus{State: "ok", Jails: []agentprotocol.Fail2banJail{jail("sshd", 1, "198.51.100.4")}})
	f.m.pollDue(f.ctx)
	path := "/api/environments/" + f.env + "/fail2ban/"
	for _, c := range []struct {
		role string
		in   ActionInput
		code int
		want string
	}{
		{"viewer", ActionInput{Address: "198.51.100.9", Jail: "sshd"}, 403, ""},
		{"operator", ActionInput{Address: "198.51.100.0/24", Jail: "sshd"}, 400, "one IPv4"},
		{"operator", ActionInput{Address: "198.51.100.9"}, 400, "Choose the jail"},
		{"operator", ActionInput{Address: "192.0.2.50", Jail: "sshd"}, 400, "protected"},
		{"operator", ActionInput{Address: "198.51.100.9", Jail: "postfix"}, 400, "has a jail"},
	} {
		if w := f.call(c.role, "POST", path+"ban", c.in); w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Fatalf("%+v: %d %s", c, w.Code, w.Body)
		}
	}
	w := f.call("operator", "POST", path+"ban", ActionInput{Address: " 198.51.100.9 ", Jail: "sshd"})
	var req Request
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || req.State != "queued" || len(f.launched) != 1 || f.launched[0] != req.ID || len(req.Steps) != 1 {
		t.Fatalf("ban %d %s", w.Code, w.Body)
	}
	if err := f.m.execute(f.ctx, req.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.acted) != 1 || f.acted[0] != (agentprotocol.Fail2banAction{Op: "ban", Jail: "sshd", Address: "198.51.100.9"}) {
		t.Fatalf("acted %+v", f.acted)
	}
	var audited int
	_ = f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fail2ban.ban','fail2ban.ban.run') AND resource='198.51.100.9'`).Scan(&audited)
	if audited != 2 {
		t.Fatalf("audited %d", audited)
	}
	var source string
	_ = f.m.DB.QueryRow(f.ctx, `SELECT source FROM fail2ban_events WHERE host(address)='198.51.100.9' AND kind='ban'`).Scan(&source)
	if source != "wemanageit" {
		t.Fatalf("event source %q", source)
	}
	// Unbanning waits for an approval under the unban policy.
	s, _ := f.m.Settings(f.ctx)
	s.Approval.Mode, s.Approval.NoSelfApproval = "unban", true
	if w := f.call("admin", "PUT", "/api/fail2ban/settings", s); w.Code != 200 {
		t.Fatalf("settings %s", w.Body)
	}
	f.advance(time.Second)
	w = f.call("operator", "POST", path+"unban", ActionInput{Address: "198.51.100.4"})
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || req.State != "approval" || req.ApprovalID != "approval-1" {
		t.Fatalf("unban %d %s", w.Code, w.Body)
	}
	if f.approval == nil || f.approval.Kind != ApprovalKind || !f.approval.DisallowSelf || f.approval.RunID != req.ID {
		t.Fatalf("approval %+v", f.approval)
	}
	f.m.ApprovalResolved(f.ctx, approvals.Approval{Kind: ApprovalKind, RunID: req.ID, State: "approved"})
	var list []Request
	w = f.call("viewer", "GET", "/api/fail2ban/requests?environment="+f.env, nil)
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) != 2 || list[0].State != "queued" || len(f.launched) != 2 || list[1].State != "done" {
		t.Fatalf("requests %s", w.Body)
	}
	if err := f.m.execute(f.ctx, req.ID); err != nil {
		t.Fatal(err)
	}
	if last := f.acted[len(f.acted)-1]; last.Op != "unban" || last.Address != "198.51.100.4" || last.Jail != "sshd" {
		t.Fatalf("unban acted %+v", last)
	}
	// A rejected request never runs.
	w = f.call("operator", "POST", "/api/fail2ban/unban", ActionInput{Address: "198.51.100.9", Servers: []string{f.env}})
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || req.State != "approval" {
		t.Fatalf("fleet unban %d %s", w.Code, w.Body)
	}
	f.m.ApprovalResolved(f.ctx, approvals.Approval{Kind: ApprovalKind, RunID: req.ID, State: "rejected", Responder: "lee"})
	var state string
	_ = f.m.DB.QueryRow(f.ctx, `SELECT state FROM fail2ban_requests WHERE id::text=$1`, req.ID).Scan(&state)
	if state != "rejected" {
		t.Fatalf("rejected request is %s", state)
	}
	// The fleet address list groups an address's bans.
	var addrs []Address
	if w := f.call("viewer", "GET", "/api/fail2ban/addresses?q=198.51.100.0/24", nil); json.Unmarshal(w.Body.Bytes(), &addrs) != nil || len(addrs) != 1 || addrs[0].Address != "198.51.100.9" || addrs[0].Servers != 1 {
		t.Fatalf("addresses %v", addrs)
	}
}

// TestBanService: other modules (Firewall's active response) ban only
// through the same checks as the HTTP API: role, protected addresses, the
// jail, approvals and the audit log. It asks for no step-up itself.
func TestBanService(t *testing.T) {
	f := newFixture(t)
	f.setStatus(agentprotocol.Fail2banStatus{State: "ok", Jails: []agentprotocol.Fail2banJail{jail("sshd", 0)}})
	f.m.pollDue(f.ctx)
	stepUps := 0
	f.m.StepUp = func(http.ResponseWriter, *http.Request) bool { stepUps++; return false }
	var svc BanService = f.m
	viewer := platform.User{ID: platform.ID(), Username: "vera", Role: "viewer"}
	operator := platform.User{ID: platform.ID(), Username: "olga", Role: "operator"}
	if _, err := svc.AddBan(f.ctx, viewer, "", ActionInput{Address: "198.51.100.9", Jail: "sshd", Servers: []string{f.env}}); err == nil {
		t.Fatal("a viewer banned")
	}
	s, _ := f.m.Settings(f.ctx)
	s.Protected = []string{"203.0.113.0/30"}
	if w := f.call("admin", "PUT", "/api/fail2ban/settings", s); w.Code != 200 {
		t.Fatalf("settings %s", w.Body)
	}
	f.advance(time.Second)
	if _, err := svc.AddBan(f.ctx, operator, "", ActionInput{Address: "203.0.113.1", Jail: "sshd", Servers: []string{f.env}}); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatalf("protected address banned: %v", err)
	}
	req, err := svc.AddBan(f.ctx, operator, "", ActionInput{Address: "198.51.100.9", Jail: "sshd", Servers: []string{f.env}})
	if err != nil || req.State != "queued" || len(f.launched) != 1 || stepUps != 0 {
		t.Fatalf("ban %+v %v %d", req, err, stepUps)
	}
	if _, err := svc.RemoveBan(f.ctx, operator, "", ActionInput{Address: "198.51.100.9", Jail: "sshd", Servers: []string{f.env}}); err != nil {
		t.Fatal(err)
	}
	var audited int
	_ = f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fail2ban.ban','fail2ban.unban') AND resource IN ('198.51.100.9','203.0.113.1')`).Scan(&audited)
	if audited < 3 {
		t.Fatalf("audited %d", audited)
	}
}
