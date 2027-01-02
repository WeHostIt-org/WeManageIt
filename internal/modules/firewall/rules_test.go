package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// fakeAgent is a Server's agent for rule changes: it keeps WeManageIt's
// table as a rule set and answers apply, confirm and rollback the way the
// real agent does, without any host.
type fakeAgent struct {
	mu        sync.Mutex
	writable  bool
	predates  bool
	table     *fwrules.Ruleset
	foreign   bool
	pending   *agentprotocol.ManagedPending
	previous  *fwrules.Ruleset
	confirmed string
	rollback  *agentprotocol.ManagedRollback
	applied   []agentprotocol.FirewallApplyRequest
	cutOff    bool // confirmations do not reach the agent
	confirms  int
}

func (a *fakeAgent) managed() *agentprotocol.ManagedState {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.predates {
		return nil
	}
	st := &agentprotocol.ManagedState{Writable: a.writable, Pending: a.pending, Confirmed: a.confirmed, LastRollback: a.rollback}
	if !a.writable {
		st.Message = "Restart the agent with -firewall-manage to let WeManageIt change this Server's firewall"
	}
	switch {
	case a.foreign:
		st.Present, st.Digest = true, fwrules.DigestForeign
	case a.table == nil:
		st.Readable, st.Digest = true, fwrules.DigestAbsent
	default:
		rs := *a.table
		st.Present, st.Readable, st.Ruleset, st.Digest = true, true, &rs, fwrules.Digest(&rs)
	}
	return st
}

func (a *fakeAgent) apply(in agentprotocol.FirewallApplyRequest, now time.Time) agentprotocol.FirewallApplyResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.applied = append(a.applied, in)
	if fwrules.ScriptDigest(fwrules.RenderTarget(in.Ruleset)) != in.ScriptDigest {
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyRefused, Message: "The script differs"}
	}
	if in.Ruleset != nil {
		if blocked := fwrules.Check(*in.Ruleset, in.Probes); len(blocked) > 0 {
			return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyRefused, Message: "The change would block a management path", Blocked: blocked}
		}
	}
	if fwrules.Digest(a.table) == fwrules.Digest(in.Ruleset) {
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyUnchanged}
	}
	until := now.Add(time.Duration(in.WindowSeconds) * time.Second)
	a.previous, a.table, a.foreign = a.table, in.Ruleset, false
	a.pending = &agentprotocol.ManagedPending{ChangeID: in.ChangeID, Until: until}
	return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyApplied, Until: &until}
}

// expire is the agent's own timer: the window ended unconfirmed.
func (a *fakeAgent) expire(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		return
	}
	a.table = a.previous
	a.rollback = &agentprotocol.ManagedRollback{ChangeID: a.pending.ChangeID, At: now, Reason: "Core did not confirm within 120 seconds", OK: true}
	a.pending = nil
}

type rulesFixture struct {
	*fixture
	agent    *fakeAgent
	raised   map[string]alerts.Event
	resolved map[string]bool
	approval *approvals.Request
	closed   []string
	gate     error
	launched []string
	stepUps  int
	approved bool
	operator platform.User // has the right and execute access
	outsider platform.User // has the right, no execute access
	viewer   platform.User
}

func newRulesFixture(t *testing.T) *rulesFixture {
	f := &rulesFixture{fixture: newFixture(t), agent: &fakeAgent{writable: true}, raised: map[string]alerts.Event{}, resolved: map[string]bool{}, approved: true,
		operator: platform.User{ID: platform.ID(), Username: "olga", Role: "operator"},
		outsider: platform.User{ID: platform.ID(), Username: "otto", Role: "operator"},
		viewer:   platform.User{ID: platform.ID(), Username: "vera", Role: "viewer"}}
	m := f.m
	f.state = baseState()
	base := m.State
	m.State = func(ctx context.Context, agent string, in agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error) {
		st, err := base(ctx, agent, in)
		st.Managed = f.agent.managed()
		return st, err
	}
	m.HasRight = func(_ context.Context, user, right string) bool {
		return right == RulesRight && (user == f.operator.ID || user == f.outsider.ID)
	}
	m.CanExecute = func(_ context.Context, user, _, _ string) bool { return user == f.operator.ID }
	m.CanRead = func(_ context.Context, user, _, _ string) bool { return user != f.outsider.ID }
	m.Apply = func(_ context.Context, agent string, in agentprotocol.FirewallApplyRequest) (agentprotocol.FirewallApplyResult, error) {
		return f.agent.apply(in, m.now()), nil
	}
	m.Confirm = func(_ context.Context, _ string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
		a := f.agent
		a.mu.Lock()
		defer a.mu.Unlock()
		a.confirms++
		if a.cutOff {
			return agentprotocol.FirewallChangeResult{}, errors.New("Server offline")
		}
		if a.pending == nil || a.pending.ChangeID != in.ChangeID {
			if a.rollback != nil && a.rollback.ChangeID == in.ChangeID {
				return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: a.rollback.Reason}, nil
			}
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeUnknown}, nil
		}
		a.pending, a.confirmed = nil, in.ChangeID
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeConfirmed}, nil
	}
	m.Rollback = func(_ context.Context, _ string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
		a := f.agent
		a.mu.Lock()
		p := a.pending
		a.mu.Unlock()
		if p == nil || p.ChangeID != in.ChangeID {
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeUnknown}, nil
		}
		a.expire(m.now())
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack}, nil
	}
	m.AgentApproved = func(context.Context, string) bool { return f.approved }
	m.Raise = func(_ context.Context, e alerts.Event) error {
		f.raised[e.Key] = e
		delete(f.resolved, e.Key)
		return nil
	}
	m.Resolve = func(_ context.Context, key, _ string) error { f.resolved[key] = true; return nil }
	m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		f.approval = &q
		return approvals.Approval{ID: "approval-1", State: "waiting"}, nil
	}
	m.CloseApproval = func(_ context.Context, _, run string) { f.closed = append(f.closed, run) }
	m.ChangeGate = func(context.Context, platform.User, string, string, []string) error { return f.gate }
	m.StepUp = func(http.ResponseWriter, *http.Request) bool { f.stepUps++; return true }
	changeHook = func(_ *Module, id string) { f.launched = append(f.launched, id) }
	confirmDelay = 0
	t.Cleanup(func() { changeHook = nil; confirmDelay = 3 * time.Second })
	return f
}

// as calls the API as a given person, from 192.0.2.50.
func (f *rulesFixture) as(u platform.User, method, path string, body any) (int, []byte) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	if body == nil {
		b = nil
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.RemoteAddr = "192.0.2.50:40000"
	req = req.WithContext(platform.WithUser(f.ctx, u))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func (f *rulesFixture) setSettings(mut func(*Settings)) {
	f.t.Helper()
	s, _ := f.m.readSettings(f.ctx, f.m.DB)
	mut(&s)
	raw, _ := json.Marshal(s)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO settings(key,value) VALUES('firewall',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
		f.t.Fatal(err)
	}
	f.m.forgetSettings()
}

func (f *rulesFixture) enable() {
	f.setSettings(func(s *Settings) {
		s.RuleChanges = true
		s.ManagementSources = []string{"198.51.100.0/24"}
	})
}

func (f *rulesFixture) createSet(name string, rs fwrules.Ruleset) RuleSet {
	f.t.Helper()
	code, body := f.as(f.operator, "POST", "/api/firewall/rulesets", RuleSetInput{Name: name, Ruleset: rs, Servers: []string{f.env}})
	if code != 201 {
		f.t.Fatalf("create %d %s", code, body)
	}
	var s RuleSet
	_ = json.Unmarshal(body, &s)
	return s
}

func (f *rulesFixture) preview(in ChangeInput) (int, ChangePreview, []byte) {
	f.t.Helper()
	code, body := f.as(f.operator, "POST", "/api/environments/"+f.env+"/firewall/changes/preview", in)
	var p ChangePreview
	_ = json.Unmarshal(body, &p)
	return code, p, body
}

func (f *rulesFixture) request(p ChangePreview) (int, Change, []byte) {
	f.t.Helper()
	in := ChangeInput{Kind: p.Kind, ConfirmMode: p.ConfirmMode, WindowSeconds: p.WindowSeconds, Digest: p.Digest, ConfirmServer: p.ConfirmServer, ConfirmRuleSet: p.ConfirmRuleSet}
	code, body := f.as(f.operator, "POST", "/api/environments/"+f.env+"/firewall/changes", in)
	var c Change
	_ = json.Unmarshal(body, &c)
	return code, c, body
}

func (f *rulesFixture) audits(prefix string) []string {
	f.t.Helper()
	rows, err := f.m.DB.Query(f.ctx, `SELECT action||':'||outcome FROM audit WHERE action LIKE $1 ORDER BY id`, prefix+"%")
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		out = append(out, a)
	}
	return out
}

func (f *rulesFixture) change(id string) Change {
	f.t.Helper()
	c, err := scanChange(f.m.DB.QueryRow(f.ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE id::text=$1`, id))
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func defaultDeny(t *testing.T) fwrules.Ruleset {
	rs, err := fwrules.Template("default-deny", []string{"198.51.100.0/24", "192.0.2.0/24"}, fwrules.PortRange{})
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestRuleChangesOffByDefault: nothing can be previewed or applied until
// an administrator turns rule changes on; lists are empty, not null.
func TestRuleChangesOffByDefault(t *testing.T) {
	f := newRulesFixture(t)
	for _, path := range []string{"/api/firewall/rulesets", "/api/firewall/changes", "/api/firewall/rule-templates"} {
		code, body := f.as(f.operator, "GET", path, nil)
		if code != 200 || !strings.HasPrefix(string(body), "[") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
	if code, body := f.as(f.operator, "GET", "/api/firewall/changes", nil); string(bytes.TrimSpace(body)) != "[]" {
		t.Fatalf("%d %s", code, body)
	}
	f.createSet("Web", defaultDeny(t))
	if code, _, body := f.preview(ChangeInput{}); code != 409 || !strings.Contains(string(body), "off") {
		t.Fatalf("%d %s", code, body)
	}
	if len(f.agent.applied) != 0 {
		t.Fatal("applied while off")
	}
}

// TestRuleChangeFlow: a broad change is previewed with its exact diff and
// checks, needs the names typed back, a matching digest, a recent sign-in
// and an approval by someone with execute access; once approved the agent
// applies it and Core confirms it; every step is audited with the diff.
func TestRuleChangeFlow(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	// Only holders of the right with execute access manage rule sets.
	if code, _ := f.as(f.viewer, "POST", "/api/firewall/rulesets", RuleSetInput{Name: "X", Ruleset: defaultDeny(t), Servers: []string{f.env}}); code != 403 {
		t.Fatalf("viewer %d", code)
	}
	if code, _ := f.as(f.outsider, "POST", "/api/firewall/rulesets", RuleSetInput{Name: "X", Ruleset: defaultDeny(t), Servers: []string{f.env}}); code != 403 {
		t.Fatalf("no execute access %d", code)
	}
	bad := defaultDeny(t)
	bad.Rules[0].Comment = `SSH"; flush ruleset; "`
	if code, _ := f.as(f.operator, "POST", "/api/firewall/rulesets", RuleSetInput{Name: "X", Ruleset: bad, Servers: []string{f.env}}); code != 400 {
		t.Fatalf("injection %d", code)
	}
	set := f.createSet("Web Servers", defaultDeny(t))
	if len(set.Servers) != 1 || set.Servers[0].Name != "web-1" {
		t.Fatalf("%+v", set.Servers)
	}
	// Rule sets show only Servers the caller may read.
	code, body := f.as(f.outsider, "GET", "/api/firewall/rulesets", nil)
	var sets []RuleSet
	_ = json.Unmarshal(body, &sets)
	if code != 200 || len(sets) != 1 || len(sets[0].Servers) != 0 {
		t.Fatalf("outsider sees %s", body)
	}

	code, p, body := f.preview(ChangeInput{})
	if code != 200 {
		t.Fatalf("preview %d %s", code, body)
	}
	if p.PreviousDigest != fwrules.DigestAbsent || p.NextDigest != set.Digest || p.Added == 0 || p.Removed != 0 || p.Blocked || !p.Broad || !p.NeedsApproval || p.ConfirmServer != "web-1" || p.ConfirmRuleSet != "Web Servers" {
		t.Fatalf("%+v", p)
	}
	if !strings.Contains(p.Script, "table inet wmi_managed") || len(p.Checks) == 0 {
		t.Fatalf("%+v", p)
	}
	for _, c := range p.Checks {
		if !c.OK {
			t.Fatalf("check %+v", c)
		}
	}
	// Names typed back and digest.
	wrong := p
	wrong.ConfirmRuleSet = "Web"
	if code, _, _ := f.request(wrong); code != 400 {
		t.Fatalf("wrong name %d", code)
	}
	wrong = p
	wrong.Digest = strings.Repeat("0", 32)
	if code, _, _ := f.request(wrong); code != 409 {
		t.Fatalf("wrong digest %d", code)
	}
	code, c, body := f.request(p)
	if code != 202 || c.State != "approval" || f.stepUps == 0 || f.approval == nil || !f.approval.DisallowSelf || len(c.Diff) == 0 {
		t.Fatalf("request %d %s", code, body)
	}
	// One change at a time.
	if code, _, _ := f.preview(ChangeInput{}); code != 409 {
		t.Fatalf("second change %d", code)
	}
	// The approver needs execute access to the Server.
	a := approvals.Approval{ID: "approval-1", RunID: c.ID, State: "approved", Responder: "admin"}
	if ok, _ := f.m.ChangeApprovalPermit(f.ctx, a, f.outsider); ok {
		t.Fatal("an approver without execute access was let in")
	}
	if ok, _ := f.m.ChangeApprovalPermit(f.ctx, a, f.operator); !ok {
		t.Fatal("operator refused")
	}
	f.m.ChangeApprovalResolved(f.ctx, a)
	if len(f.launched) != 1 || f.launched[0] != c.ID {
		t.Fatalf("launched %v", f.launched)
	}
	if err := f.m.runChange(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.change(c.ID); got.State != "confirmed" {
		t.Fatalf("%+v", got)
	}
	if len(f.agent.applied) != 1 || f.agent.applied[0].WindowSeconds != 120 || f.agent.applied[0].PreviousDigest != fwrules.DigestAbsent || len(f.agent.applied[0].Probes) == 0 {
		t.Fatalf("%+v", f.agent.applied)
	}
	// Drift is in sync once the agent reports the table.
	f.advance(time.Minute)
	if err := f.m.read(f.ctx, target{ID: f.env, Name: "web-1", Agent: "agent-1"}); err != nil {
		t.Fatal(err)
	}
	code, body = f.as(f.operator, "GET", "/api/environments/"+f.env+"/firewall/managed", nil)
	var v ManagedView
	_ = json.Unmarshal(body, &v)
	if code != 200 || v.Drift != DriftInSync || !v.MayChange || len(v.History) != 1 || v.Open != nil {
		t.Fatalf("managed %d %s", code, body)
	}
	// A wrong name or digest is answered before anything is asked or
	// audited; the request, approval, apply and confirm are audited.
	got := strings.Join(f.audits("firewall.rules.change"), ",")
	want := "firewall.rules.change.request:success,firewall.rules.change.approved:success,firewall.rules.change.apply:success,firewall.rules.change.confirm:success"
	if got != want {
		t.Fatalf("audit %s", got)
	}
	var withDiff int
	_ = f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('firewall.rules.change.apply','firewall.rules.change.confirm') AND details::text LIKE '%wmi_managed%'`).Scan(&withDiff)
	if withDiff != 2 {
		t.Fatalf("diff in %d audit entries", withDiff)
	}
	// Applying again is idempotent: unchanged, no window.
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	_, p, _ = f.preview(ChangeInput{})
	if !p.Unchanged {
		t.Fatalf("%+v", p)
	}
	code, c, _ = f.request(p)
	if code != 202 || c.State != "queued" {
		t.Fatalf("%d %+v", code, c)
	}
	_ = f.m.runChange(f.ctx, c.ID)
	if got := f.change(c.ID); got.State != "unchanged" {
		t.Fatalf("%+v", got)
	}
}

// TestRuleChangeLockout: a change that would block SSH from the management
// networks or from the person asking is refused by Core (and audited),
// and the agent refuses it again on its own.
func TestRuleChangeLockout(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	rs, _ := fwrules.Template("default-deny", []string{"203.0.113.0/24"}, fwrules.PortRange{})
	f.createSet("Elsewhere", rs)
	code, p, body := f.preview(ChangeInput{})
	if code != 200 || !p.Blocked {
		t.Fatalf("%d %s", code, body)
	}
	blocked := 0
	for _, c := range p.Checks {
		if !c.OK {
			blocked++
			if c.Rule == "" {
				t.Fatalf("no reason: %+v", c)
			}
		}
	}
	if blocked < 2 { // SSH from the management network and from the person
		t.Fatalf("%+v", p.Checks)
	}
	if code, _, _ := f.request(p); code != 409 {
		t.Fatalf("request %d", code)
	}
	if a := f.audits("firewall.rules.change.request"); len(a) != 1 || a[0] != "firewall.rules.change.request:denied" {
		t.Fatalf("%v", a)
	}
	if len(f.agent.applied) != 0 {
		t.Fatal("sent to the agent")
	}
	// The agent checks again: Core's probes are sent with the change.
	res := f.agent.apply(agentprotocol.FirewallApplyRequest{ChangeID: platform.ID(), Ruleset: &rs, ScriptDigest: fwrules.ScriptDigest(fwrules.Render(rs)), WindowSeconds: 60, Probes: p.probesFor(f)}, f.now)
	if res.State != agentprotocol.ApplyRefused {
		t.Fatalf("%+v", res)
	}
}

// TestRuleChangeDockerWarning: on a Server running Docker, every preview
// that applies rules says that ports Docker publishes are not filtered by
// them, since a default deny would otherwise promise more than it keeps.
func TestRuleChangeDockerWarning(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.createSet("Web", defaultDeny(t))
	_, p, _ := f.preview(ChangeInput{})
	for _, w := range p.Warnings {
		if strings.Contains(w, "publishes") {
			t.Fatalf("Docker warning without Docker: %v", p.Warnings)
		}
	}
	f.state.Engines = append(f.state.Engines, agentprotocol.FirewallEngine{ID: agentprotocol.EngineDocker, State: agentprotocol.FirewallOK})
	f.advance(time.Minute)
	_, p, body := f.preview(ChangeInput{})
	found := false
	for _, w := range p.Warnings {
		found = found || strings.Contains(w, "ports it publishes are forwarded to containers and do not pass the incoming rules")
	}
	if !found {
		t.Fatalf("no Docker warning: %s", body)
	}
}

// TestRuleChangeTooManyPaths: management paths are never cut short; a
// change with more than one check takes is refused, and the settings'
// largest list fits.
func TestRuleChangeTooManyPaths(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.setSettings(func(s *Settings) {
		s.RuleApproval = "never"
		s.SSHPorts = []int{22, 2201, 2202, 2203, 2204, 2205, 2206, 2207}
		s.ManagementSources = nil
		for i := 0; i < 32; i++ {
			s.ManagementSources = append(s.ManagementSources, fmt.Sprintf("10.%d.0.0/16", i))
		}
	})
	f.createSet("Open", fwrules.Ruleset{InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{}})
	if code, p, body := f.preview(ChangeInput{}); code != 200 || len(p.Checks) != 33*8+3 {
		t.Fatalf("the largest settings: %d %d %s", code, len(p.Checks), body)
	}
	var socks []agentprotocol.ListeningSocket
	for port := 3000; port < 3010; port++ {
		socks = append(socks, agentprotocol.ListeningSocket{Proto: "tcp", Port: port, Process: "sshd"})
	}
	raw, _ := json.Marshal(socks)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO fw_exposure_hosts(environment_id,state,sockets,checked_at) VALUES($1::uuid,'ok',$2,now())
 ON CONFLICT(environment_id) DO UPDATE SET sockets=EXCLUDED.sockets`, f.env, raw); err != nil {
		t.Fatal(err)
	}
	if code, _, body := f.preview(ChangeInput{}); code != 409 || !strings.Contains(string(body), "management paths") {
		t.Fatalf("cut short instead of refused: %d %s", code, body)
	}
}

// probesFor are the probes a preview sent (kept unexported in the preview).
func (p ChangePreview) probesFor(f *rulesFixture) []fwrules.Probe {
	s, _ := f.m.Settings(f.ctx)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "192.0.2.50:40000"
	return f.m.managementProbes(f.ctx, req, f.env, s)
}

// Windows is checked for Remote Desktop, and for SSH only where it listens.
func TestManagementProbesWindows(t *testing.T) {
	f := newRulesFixture(t)
	if _, err := f.m.DB.Exec(f.ctx, `ALTER TABLE agents ADD COLUMN IF NOT EXISTS install text NOT NULL DEFAULT '';
UPDATE agents SET install='windows' WHERE id::text=(SELECT substr(endpoint,9) FROM environments WHERE id='`+f.env+`')`); err != nil {
		t.Fatal(err)
	}
	names := func() string {
		out := ""
		for _, p := range (ChangePreview{}).probesFor(f) {
			out += p.Name + "\n"
		}
		return out
	}
	if n := names(); !strings.Contains(n, "Remote Desktop on port 3389") || strings.Contains(n, "SSH") {
		t.Fatal(n)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO fw_exposure_hosts(environment_id,state,sockets,checked_at) VALUES($1::uuid,'ok','[{"proto":"tcp","port":22,"process":"sshd"}]',now())
 ON CONFLICT(environment_id) DO UPDATE SET sockets=EXCLUDED.sockets`, f.env); err != nil {
		t.Fatal(err)
	}
	if n := names(); !strings.Contains(n, "SSH on port 22") || !strings.Contains(n, "Remote Desktop on port 3389") {
		t.Fatal(n)
	}
}

// TestRuleChangeRollbackWhenCutOff: the change cuts the agent off, so Core's
// confirmations never arrive; the agent restores the previous table by
// itself when the window ends, and Core finds that out and records it.
func TestRuleChangeRollbackWhenCutOff(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	f.createSet("Web", defaultDeny(t))
	_, p, _ := f.preview(ChangeInput{})
	_, c, _ := f.request(p)
	f.agent.cutOff = true
	ctx, cancel := context.WithTimeout(f.ctx, 2*time.Second)
	defer cancel()
	_ = f.m.runChange(ctx, c.ID)
	if got := f.change(c.ID); got.State != "confirming" || got.Until == nil {
		t.Fatalf("%+v", got)
	}
	if f.agent.confirms == 0 {
		t.Fatal("Core never tried to confirm")
	}
	// The window ends on the agent.
	f.advance(3 * time.Minute)
	f.agent.expire(f.now)
	f.agent.cutOff = false
	f.m.settleChanges(f.ctx)
	got := f.change(c.ID)
	if got.State != "rolled_back" || !strings.Contains(got.Message, "did not confirm") {
		t.Fatalf("%+v", got)
	}
	if a := f.audits("firewall.rules.change.rollback"); len(a) != 1 || a[0] != "firewall.rules.change.rollback:success" {
		t.Fatalf("%v", a)
	}
	// Core never hearing again: after 10 minutes past the window it says so.
	f.createSet("Second", fwrules.Ruleset{InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{}})
	_, p, _ = f.preview(ChangeInput{})
	_, c, body := f.request(p)
	if c.ID == "" {
		t.Fatalf("%s", body)
	}
	f.agent.cutOff = true
	ctx2, cancel2 := context.WithTimeout(f.ctx, time.Second)
	defer cancel2()
	_ = f.m.runChange(ctx2, c.ID)
	f.advance(15 * time.Minute)
	f.m.State = func(context.Context, string, agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error) {
		return agentprotocol.FirewallState{}, errors.New("offline")
	}
	f.m.settleChanges(f.ctx)
	if got := f.change(c.ID); got.State != "failed" || !strings.Contains(got.Message, "restores") {
		t.Fatalf("%+v", got)
	}
}

// TestRuleChangeManualAndRollbackNow: by hand, Keep Rules confirms within
// the window and Roll Back Now restores at once.
func TestRuleChangeManualAndRollbackNow(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	f.createSet("Web", defaultDeny(t))
	_, p, _ := f.preview(ChangeInput{ConfirmMode: "manual"})
	_, c, _ := f.request(p)
	_ = f.m.runChange(f.ctx, c.ID)
	if got := f.change(c.ID); got.State != "confirming" {
		t.Fatalf("%+v", got)
	}
	if code, _ := f.as(f.outsider, "POST", "/api/firewall/changes/"+c.ID+"/keep", nil); code != 404 {
		t.Fatalf("outsider %d", code)
	}
	code, body := f.as(f.operator, "POST", "/api/firewall/changes/"+c.ID+"/rollback", nil)
	if code != 200 || f.change(c.ID).State != "rolled_back" || f.agent.table != nil {
		t.Fatalf("%d %s", code, body)
	}
	_, p, _ = f.preview(ChangeInput{ConfirmMode: "manual"})
	_, c, _ = f.request(p)
	_ = f.m.runChange(f.ctx, c.ID)
	if code, body := f.as(f.operator, "POST", "/api/firewall/changes/"+c.ID+"/keep", nil); code != 200 || f.change(c.ID).State != "confirmed" {
		t.Fatalf("%d %s", code, body)
	}
}

// TestRuleChangeRefusals: old agents, agents without -firewall-manage and
// unapproved Servers are refused with a clear message.
func TestRuleChangeRefusals(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.createSet("Web", defaultDeny(t))
	f.agent.predates = true
	if code, _, body := f.preview(ChangeInput{}); code != 409 || !strings.Contains(string(body), "upgrade") {
		t.Fatalf("%d %s", code, body)
	}
	f.agent.predates, f.agent.writable = false, false
	if code, _, body := f.preview(ChangeInput{}); code != 409 || !strings.Contains(string(body), "-firewall-manage") {
		t.Fatalf("%d %s", code, body)
	}
	f.agent.writable, f.approved = true, false
	if code, _, body := f.preview(ChangeInput{}); code != 409 || !strings.Contains(string(body), "approval") {
		t.Fatalf("%d %s", code, body)
	}
	f.approved = true
	f.gate = errors.New("A change freeze is on")
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	_, p, _ := f.preview(ChangeInput{})
	if code, _, body := f.request(p); code != 409 || !strings.Contains(string(body), "freeze") {
		t.Fatalf("%d %s", code, body)
	}
}

// TestRuleChangeKillSwitch: turning rule changes off cancels changes
// waiting for approval and rolls back changes in their window.
func TestRuleChangeKillSwitch(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.createSet("Web", defaultDeny(t))
	_, p, _ := f.preview(ChangeInput{})
	_, c, _ := f.request(p)
	if c.State != "approval" {
		t.Fatalf("%+v", c)
	}
	f.m.stopAllChanges(f.ctx, "admin")
	if got := f.change(c.ID); got.State != "cancelled" || len(f.closed) != 1 {
		t.Fatalf("%+v %v", got, f.closed)
	}
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	_, p, _ = f.preview(ChangeInput{ConfirmMode: "manual"})
	_, c, _ = f.request(p)
	_ = f.m.runChange(f.ctx, c.ID)
	f.m.stopAllChanges(f.ctx, "admin")
	if got := f.change(c.ID); got.State != "rolled_back" || f.agent.table != nil {
		t.Fatalf("%+v", got)
	}
	// A queued change found after the switch went off does not run.
	f.setSettings(func(s *Settings) { s.RuleChanges = true })
	_, p, _ = f.preview(ChangeInput{})
	_, c, _ = f.request(p)
	f.setSettings(func(s *Settings) { s.RuleChanges = false })
	if err := f.m.runChange(f.ctx, c.ID); err == nil || f.change(c.ID).State != "failed" {
		t.Fatalf("%v %+v", err, f.change(c.ID))
	}
	// The switch went off while a change was in its window, and its rollback
	// did not reach it (a race with the apply, or the agent offline then):
	// neither Keep Rules nor the automatic mode keeps it afterwards.
	for _, byHand := range []bool{true, false} {
		f.setSettings(func(s *Settings) { s.RuleChanges = true })
		_, p, _ = f.preview(ChangeInput{ConfirmMode: "manual"})
		_, c, _ = f.request(p)
		_ = f.m.runChange(f.ctx, c.ID)
		if got := f.change(c.ID); got.State != "confirming" {
			t.Fatalf("%+v", got)
		}
		f.setSettings(func(s *Settings) { s.RuleChanges = false })
		if byHand {
			if code, body := f.as(f.operator, "POST", "/api/firewall/changes/"+c.ID+"/keep", nil); code != 409 || !strings.Contains(string(body), "turned off") {
				t.Fatalf("keep after the switch: %d %s", code, body)
			}
		} else if _, err := f.m.confirmChange(f.ctx, c.ID, ""); !errors.Is(err, errRulesOff) {
			t.Fatalf("automatic confirmation after the switch: %v", err)
		}
		if got := f.change(c.ID); got.State != "rolled_back" || f.agent.confirmed == c.ID || f.agent.table != nil {
			t.Fatalf("kept after the switch went off: %+v", got)
		}
	}
}

// TestRuleDriftAndAdopt: a table changed outside WeManageIt raises a drift
// alert; adopting what is there makes it the declared rule set.
func TestRuleDriftAndAdopt(t *testing.T) {
	f := newRulesFixture(t)
	f.enable()
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	f.createSet("Web", defaultDeny(t))
	_, p, _ := f.preview(ChangeInput{})
	_, c, _ := f.request(p)
	_ = f.m.runChange(f.ctx, c.ID)
	// Someone edits the table by hand, in a form WeManageIt can read.
	edited := defaultDeny(t)
	edited.Rules = append(edited.Rules, fwrules.Rule{ID: "web", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 443, To: 443}}})
	edited, _ = fwrules.Normalize(edited)
	f.agent.table = &edited
	f.advance(time.Minute)
	_ = f.m.read(f.ctx, target{ID: f.env, Name: "web-1", Agent: "agent-1"})
	key := "firewall-drift:" + f.env
	if e, ok := f.raised[key]; !ok || e.Type != alerts.FirewallDrift {
		t.Fatalf("no drift alert: %v", f.raised)
	}
	code, body := f.as(f.operator, "POST", "/api/environments/"+f.env+"/firewall/adopt", nil)
	if code != 200 {
		t.Fatalf("adopt %d %s", code, body)
	}
	var set RuleSet
	_ = json.Unmarshal(body, &set)
	if set.Name != "Web" || set.Digest != fwrules.Digest(&edited) {
		t.Fatalf("%+v", set)
	}
	if !f.resolved[key] {
		t.Fatal("drift not resolved")
	}
	// Gone: missing.
	f.agent.table = nil
	f.advance(time.Minute)
	delete(f.raised, key)
	_ = f.m.read(f.ctx, target{ID: f.env, Name: "web-1", Agent: "agent-1"})
	if f.raised[key].Details["drift"] != DriftMissing {
		t.Fatalf("%+v", f.raised[key])
	}
}

// TestAuditDiff: the audit trail keeps only changed lines, clipped and
// bounded, with a count of the rest; the largest rule set fits.
func TestAuditDiff(t *testing.T) {
	var rules []fwrules.Rule
	var remotes []string
	for i := 0; i < fwrules.MaxRemotes; i++ {
		remotes = append(remotes, fmt.Sprintf("2001:db8:%x::/48", i))
	}
	for i := 0; i < fwrules.MaxRules; i++ {
		rules = append(rules, fwrules.Rule{ID: fmt.Sprintf("r%d", i), Direction: fwrules.In, Action: fwrules.Drop, Remote: remotes})
	}
	big, err := fwrules.Normalize(fwrules.Ruleset{InputPolicy: fwrules.Accept, Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	d := fwrules.Diff("", fwrules.Listing(&big))
	got := auditDiff(d)
	if len(got) != auditDiffLines+1 || got[auditDiffLines].Op != "..." || !strings.Contains(got[auditDiffLines].Text, "more changed lines") {
		t.Fatalf("%d lines, last %+v", len(got), got[len(got)-1])
	}
	for _, l := range got[:auditDiffLines] {
		if l.Op != "+" || len(l.Text) > 400 {
			t.Fatalf("%+v", l)
		}
	}
	if raw, _ := json.Marshal(got); len(raw) > 128<<10 {
		t.Fatalf("audit diff of %d bytes", len(raw))
	}
	small := auditDiff(fwrules.Diff("a\nb\n", "a\nc\n"))
	if len(small) != 2 || small[0].Op != "-" || small[1].Op != "+" {
		t.Fatalf("%+v", small)
	}
}

// TestCleanManaged: what an agent says is bounded and checked before it is
// stored: a rule set that is not valid, or whose digest does not match, is
// taken as a table changed outside WeManageIt.
func TestCleanManaged(t *testing.T) {
	rs := fwrules.Ruleset{InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{{ID: "x", Direction: fwrules.In, Action: fwrules.Drop, Comment: `"; flush ruleset`}}}
	got := cleanManaged(&agentprotocol.ManagedState{Digest: strings.Repeat("a", 32), Ruleset: &rs, Message: "a\x1b[31mb", Pending: &agentprotocol.ManagedPending{ChangeID: "../x"}})
	if got.Digest != fwrules.DigestForeign || got.Ruleset != nil || got.Pending != nil || strings.ContainsRune(got.Message, 0x1b) {
		t.Fatalf("%+v", got)
	}
	if cleanManaged(nil) != nil {
		t.Fatal("nil")
	}
}
