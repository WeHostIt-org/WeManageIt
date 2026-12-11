package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// fakeBanner stands in for the CrowdSec and Fail2ban modules' guarded ban
// paths; no real ban is made.
type fakeBanner struct {
	name string
	mu   sync.Mutex
	bans []string
	lift []string
	who  []string
	fail error
}

func (b *fakeBanner) Name() string { return b.name }

func (b *fakeBanner) Ban(_ context.Context, u platform.User, o BanOrder) (BanReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail != nil {
		return BanReceipt{}, b.fail
	}
	b.bans = append(b.bans, o.Address)
	b.who = append(b.who, u.Username)
	return BanReceipt{Request: platform.ID(), State: "queued", Places: len(o.Servers)}, nil
}

func (b *fakeBanner) Unban(_ context.Context, u platform.User, o BanOrder) (BanReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lift = append(b.lift, o.Address)
	b.who = append(b.who, u.Username)
	return BanReceipt{Request: platform.ID(), State: "done"}, nil
}

func (b *fakeBanner) State(context.Context, string) string { return "done" }

func (b *fakeBanner) calls() ([]string, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string{}, b.bans...), append([]string{}, b.lift...)
}

type responseFixture struct {
	*fixture
	cs, f2b  *fakeBanner
	raised   map[string]alerts.Event
	approval *approvals.Request
	gate     error
	stepUps  int
	active   bool
	right    bool
	operator platform.User
	viewer   platform.User
}

func newResponseFixture(t *testing.T) *responseFixture {
	f := &responseFixture{fixture: newFixture(t), cs: &fakeBanner{name: "crowdsec"}, f2b: &fakeBanner{name: "fail2ban"}, raised: map[string]alerts.Event{}, active: true, right: true,
		operator: platform.User{ID: platform.ID(), Username: "olga", Role: "operator"}, viewer: platform.User{ID: platform.ID(), Username: "vera", Role: "viewer"}}
	m := f.m
	m.AddBanner(f.cs)
	m.AddBanner(f.f2b)
	m.HasRight = func(_ context.Context, user, right string) bool {
		return right == ResponseRight && user == f.operator.ID && f.right
	}
	m.CanExecute = func(_ context.Context, user, _, _ string) bool { return user == f.operator.ID }
	m.CanRead = func(_ context.Context, user, _, _ string) bool { return true }
	m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		return f.operator, id == f.operator.ID && f.active
	}
	m.NeverBan = func(context.Context) ([]string, int) { return []string{"203.0.113.99"}, 1 }
	m.ChangeGate = func(context.Context, platform.User, string, string, []string) error { return f.gate }
	m.StepUp = func(http.ResponseWriter, *http.Request) bool { f.stepUps++; return true }
	m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		f.approval = &q
		return approvals.Approval{ID: "approval-1", State: "waiting"}, nil
	}
	m.CloseApproval = func(context.Context, string, string) {}
	m.Raise = func(_ context.Context, e alerts.Event) error { f.raised[e.Key] = e; return nil }
	m.Resolve = func(_ context.Context, key, _ string) error { delete(f.raised, key); return nil }
	return f
}

func (f *responseFixture) settings(mut func(*Settings)) {
	f.t.Helper()
	s, _ := f.m.readSettings(f.ctx, f.m.DB)
	mut(&s)
	raw, _ := json.Marshal(s)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO settings(key,value) VALUES('firewall',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
		f.t.Fatal(err)
	}
	f.m.forgetSettings()
}

// refusals writes n refusals from addr, split across sources, a minute ago.
func (f *responseFixture) refusals(addr string, n int, sources ...string) {
	f.t.Helper()
	for i := 0; i < n; i++ {
		src := sources[i%len(sources)]
		if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO sec_events(at,source,action,src_ip,environment_id) VALUES($1,$2,'block',$3::inet,$4::uuid)`,
			f.m.now().Add(-time.Minute), src, addr, f.env); err != nil {
			f.t.Fatal(err)
		}
	}
}

// as calls the API as a given person.
func (f *fixture) as(u platform.User, method, path string, body any) (int, []byte) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	if body == nil {
		b = nil
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req = req.WithContext(platform.WithUser(f.ctx, u))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func (f *responseFixture) states() map[string]string {
	f.t.Helper()
	out := map[string]string{}
	rows, err := f.m.DB.Query(f.ctx, `SELECT host(address),state FROM fw_active_responses`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, s string
		_ = rows.Scan(&a, &s)
		out[a] = s
	}
	return out
}

func (f *responseFixture) rule(id string) ResponseRule {
	f.t.Helper()
	list, err := f.m.rules(f.ctx, platform.User{Role: "admin"}, id)
	if err != nil || len(list) != 1 {
		f.t.Fatalf("rule %v %d", err, len(list))
	}
	return list[0]
}

// TestActiveResponse: rules start in Dry Run and ban nothing; enforcing
// needs the kill switch on, the preview's digest, the typed name, a recent
// sign-in, the Change Calendar and an approval; bans go only through the
// engines' guarded paths as the rule's owner, never on the Never Ban list,
// at most the hourly cap; they end with their duration or an undo; a rule
// whose owner loses the right pauses itself.
func TestActiveResponse(t *testing.T) {
	f := newResponseFixture(t)
	m := f.m
	in := ResponseRuleInput{Name: "SSH Brute Force", Spec: ResponseSpec{Threshold: 20, WindowMinutes: 10, MinSources: 2, Engines: []string{"crowdsec", "fail2ban"},
		Servers: []string{f.env}, Jail: "sshd", DurationMinutes: 240, MaxPerHour: 1}}
	if code, _ := f.as(f.viewer, "POST", "/api/firewall/response/rules", in); code != 403 {
		t.Fatalf("viewer made a rule: %d", code)
	}
	cf := in
	cf.Spec.Engines = []string{"cloudflare"}
	cf.Spec.Zones = []string{platform.ID() + "/0123456789abcdef0123456789abcdef"}
	if code, body := f.as(f.operator, "POST", "/api/firewall/response/rules", cf); code != 403 {
		t.Fatalf("operator made a Cloudflare rule: %d %s", code, body)
	}
	bad := in
	bad.Spec.Actions = []string{"allow"}
	if code, _ := f.as(f.operator, "POST", "/api/firewall/response/rules", bad); code != 400 {
		t.Fatalf("a rule counting allowed traffic: %d", code)
	}
	code, body := f.as(f.operator, "POST", "/api/firewall/response/rules", in)
	if code != 201 {
		t.Fatalf("create %d %s", code, body)
	}
	var rule ResponseRule
	_ = json.Unmarshal(body, &rule)
	if rule.Mode != "dry_run" || !strings.Contains(rule.Text, "ban for 4 hours") {
		t.Fatalf("rule %+v", rule)
	}

	// Dry run: whom it would ban, and whom it spares, without a ban.
	f.refusals("203.0.113.10", 24, "traefik", "fail2ban")
	f.refusals("203.0.113.99", 30, "traefik", "fail2ban")
	f.refusals("198.51.100.7", 40, "traefik") // one source only
	m.runResponses(f.ctx, true)
	m.runResponses(f.ctx, true)
	if st := f.states(); st["203.0.113.10"] != "dry_run" || st["203.0.113.99"] != "protected" || len(st) != 2 {
		t.Fatalf("dry run %v", st)
	}
	if bans, _ := f.cs.calls(); len(bans) != 0 {
		t.Fatalf("a dry run banned %v", bans)
	}

	// Enforcing: kill switch, digest, name, step-up, approval.
	code, body = f.as(f.operator, "POST", "/api/firewall/response/rules/"+rule.ID+"/preview", nil)
	var p RulePreview
	_ = json.Unmarshal(body, &p)
	if code != 200 || p.Digest == "" || p.ConfirmName != rule.Name || len(p.Candidates) != 2 || !p.Candidates[1].Protected && !p.Candidates[0].Protected {
		t.Fatalf("preview %d %s", code, body)
	}
	if !strings.Contains(strings.Join(p.Warnings, " "), "DOCKER-USER") {
		t.Fatalf("no container warning: %v", p.Warnings)
	}
	enforce := func(digest, name string) (int, []byte) {
		return f.as(f.operator, "POST", "/api/firewall/response/rules/"+rule.ID+"/enforce", EnforceInput{Digest: digest, ConfirmName: name})
	}
	if code, _ := enforce(p.Digest, rule.Name); code != 409 {
		t.Fatalf("enforced with active response off: %d", code)
	}
	f.settings(func(s *Settings) { s.ActiveResponse = true })
	if code, _ := enforce("0000", rule.Name); code != 409 {
		t.Fatalf("stale digest %d", code)
	}
	if code, _ := enforce(p.Digest, "ssh brute force"); code != 400 {
		t.Fatalf("wrong name %d", code)
	}
	f.gate = errors.New("A change freeze is on")
	if code, _ := enforce(p.Digest, rule.Name); code != 409 {
		t.Fatalf("enforced during a freeze: %d", code)
	}
	f.gate = nil
	if code, body := enforce(p.Digest, rule.Name); code != 202 {
		t.Fatalf("enforce %d %s", code, body)
	}
	if f.stepUps < 2 || f.approval == nil || !f.approval.DisallowSelf || f.rule(rule.ID).Mode != "approval" {
		t.Fatalf("enforcing did not wait for approval: %d %+v", f.stepUps, f.approval)
	}
	if code, _ := f.as(f.operator, "PUT", "/api/firewall/response/rules/"+rule.ID, in); code != 409 {
		t.Fatalf("changed a rule waiting for approval: %d", code)
	}
	m.ResponseApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: rule.ID, State: "approved", Responder: "ann"})
	if got := f.rule(rule.ID); got.Mode != "enforce" || got.OwnerName != "olga" {
		t.Fatalf("approved rule %+v", got)
	}

	// Bans, through both engines, as the owner, at most the cap.
	f.refusals("203.0.113.11", 30, "traefik", "fail2ban")
	f.refusals("203.0.113.13", 22, "traefik", "fail2ban")
	m.runResponses(f.ctx, true)
	bans, _ := f.cs.calls()
	fb, _ := f.f2b.calls()
	if len(bans) != 1 || bans[0] != "203.0.113.11" || len(fb) != 1 || f.cs.who[0] != "olga" {
		t.Fatalf("bans %v %v %v", bans, fb, f.cs.who)
	}
	if _, ok := f.raised["firewall-response:"+rule.ID]; !ok {
		t.Fatal("no alert at the cap")
	}
	if st := f.states(); st["203.0.113.11"] != "active" || st["203.0.113.13"] != "" || st["203.0.113.99"] != "protected" {
		t.Fatalf("states %v", st)
	}

	// The Change Calendar holds a ban.
	f.advance(61 * time.Minute)
	f.gate = errors.New("A change freeze is on")
	f.refusals("203.0.113.12", 25, "traefik", "fail2ban")
	m.runResponses(f.ctx, true)
	if st := f.states(); st["203.0.113.12"] != "held" {
		t.Fatalf("not held %v", st)
	}
	if bans, _ := f.cs.calls(); len(bans) != 1 {
		t.Fatalf("banned during a freeze: %v", bans)
	}
	f.gate = nil

	// Undo needs the address typed back.
	f.advance(61 * time.Minute)
	f.refusals("203.0.113.14", 25, "traefik", "fail2ban")
	m.runResponses(f.ctx, true)
	var undoID string
	_ = m.DB.QueryRow(f.ctx, `SELECT id::text FROM fw_active_responses WHERE address='203.0.113.14'`).Scan(&undoID)
	if code, _ := f.as(f.operator, "POST", "/api/firewall/response/"+undoID+"/undo", UndoInput{Confirm: "203.0.113.1"}); code != 400 {
		t.Fatalf("undo without the address %d", code)
	}
	if code, body := f.as(f.operator, "POST", "/api/firewall/response/"+undoID+"/undo", UndoInput{Confirm: "203.0.113.14"}); code != 200 {
		t.Fatalf("undo %d %s", code, body)
	}
	if _, lift := f.cs.calls(); len(lift) != 1 || lift[0] != "203.0.113.14" {
		t.Fatalf("CrowdSec not lifted %v", lift)
	}

	// Expiry: Fail2ban bans are lifted; CrowdSec decisions end by themselves.
	f.advance(200 * time.Minute)
	m.runResponses(f.ctx, true)
	if st := f.states(); st["203.0.113.11"] != "expired" || st["203.0.113.14"] != "undone" {
		t.Fatalf("after expiry %v", st)
	}
	if _, lift := f.f2b.calls(); len(lift) != 2 || lift[1] != "203.0.113.11" {
		t.Fatalf("Fail2ban lifts %v", lift)
	}
	if _, lift := f.cs.calls(); len(lift) != 1 {
		t.Fatalf("CrowdSec lifted an expiring decision: %v", lift)
	}

	// The kill switch stops bans; the owner losing the right pauses the rule.
	f.settings(func(s *Settings) { s.ActiveResponse = false })
	f.refusals("203.0.113.20", 25, "traefik", "fail2ban")
	m.runResponses(f.ctx, true)
	if bans, _ := f.cs.calls(); len(bans) != 2 {
		t.Fatalf("banned with the kill switch off: %v", bans)
	}
	f.settings(func(s *Settings) { s.ActiveResponse = true })
	f.right = false
	m.runResponses(f.ctx, true)
	if got := f.rule(rule.ID); got.Mode != "paused" || !strings.Contains(got.Message, "no longer has") {
		t.Fatalf("not paused %+v", got)
	}
	if bans, _ := f.cs.calls(); len(bans) != 2 {
		t.Fatalf("banned for an owner without the right: %v", bans)
	}

	// Viewers see responses only on Servers they read; lists are not null.
	code, body = f.as(f.viewer, "GET", "/api/firewall/response", nil)
	var v ActiveResponseView
	_ = json.Unmarshal(body, &v)
	if code != 200 || v.MayManage || len(v.Responses) == 0 || v.Rules == nil {
		t.Fatalf("viewer %d %s", code, body)
	}
	var audits int
	_ = m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'firewall.response%'`).Scan(&audits)
	if audits < 8 {
		t.Fatalf("audits %d", audits)
	}
}
