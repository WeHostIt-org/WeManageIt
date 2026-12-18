package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// Regression tests for the CS4 security review.

type ctxT = context.Context

func mustPrefix(t *testing.T, s string) netip.Prefix {
	t.Helper()
	p, err := netip.ParsePrefix(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *fixture) applyPlan(p Plan, extra map[string]any) *httptest.ResponseRecorder {
	f.t.Helper()
	body := map[string]any{"hash": p.Hash, "confirm": "web-1"}
	for k, v := range extra {
		body[k] = v
	}
	return f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/plans/"+p.ID+"/apply", body)
}

func (f *fixture) newTemplatePlan(name string) Plan {
	f.t.Helper()
	p, code, body := f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: "acquisition-journald", Name: name, Type: "syslog", Unit: "ssh.service"}})
	if code != 201 {
		f.t.Fatalf("plan %d %s", code, body)
	}
	return p
}

func (f *fixture) requestState(id string) (state, params string) {
	_ = f.db.QueryRow(f.ctx, `SELECT state,params::text FROM crowdsec_requests WHERE id=$1`, id).Scan(&state, &params)
	return
}

// Item 4: the configuration view is for administrators in a browser
// session only, and leaves out the hashes of credentials files.
func TestReviewConfigViewBrowserOnly(t *testing.T) {
	f, _ := newCS4(t)
	path := "/api/environments/" + f.env + "/crowdsec/config"
	w := f.call("admin", "GET", path, nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), fakeSecret) || strings.Contains(w.Body.String(), "local_api_credentials.yaml") {
		t.Fatalf("view %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "notifications/slack.yaml") || strings.Contains(w.Body.String(), "hooks.example") {
		t.Fatalf("notification file not keys only: %s", w.Body)
	}
	r := f.request("admin", "GET", path, nil)
	r.Header.Set("Authorization", "Bearer wmi_key")
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("API key %d", w.Code)
	}
	r = f.request("admin", "GET", path, nil)
	*r = *r.WithContext(platform.WithAIPrincipal(r.Context(), platform.AIPrincipal{}))
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("AI client %d", w.Code)
	}
	r = httptest.NewRequest("GET", path, nil)
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "user-admin", Username: "kim", Role: "admin"}))
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("no session %d", w.Code)
	}
	r = f.request("admin", "GET", path, nil)
	*r = *r.WithContext(platform.WithDelegation(r.Context(), platform.Delegation{Grant: "server:x:execute", Role: "operator"}))
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("delegated %d", w.Code)
	}
}

// Items 7, 12: a restore from a backup of another CrowdSec keeps the
// credentials and refuses the database; a database restore names the
// registrations that come back and can remove them again.
func TestReviewRestoreEngineAndReturning(t *testing.T) {
	f, c := newCS4(t)
	c.backupEngine = "container:" + strings.Repeat("a", 64)
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{})
	var other Backup
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &other) != nil || other.Engine != c.backupEngine {
		t.Fatalf("backup %d %s", w.Code, w.Body)
	}
	c.files["local_api_credentials.yaml"] = []byte("login: m\npassword: OTHER\n")
	c.files["profiles.yaml"] = []byte("name: changed\n")
	c.state = "state-2"
	if _, code, body := f.plan(PlanInput{Kind: "restore", BackupID: other.ID, Database: true}); code != 409 || !strings.Contains(body, "another CrowdSec") {
		t.Fatalf("database from another engine %d %s", code, body)
	}
	p, code, body := f.plan(PlanInput{Kind: "restore", BackupID: other.ID})
	if code != 201 {
		t.Fatalf("restore %d %s", code, body)
	}
	if w := f.applyPlan(p, nil); w.Code != 202 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	f.run()
	if len(c.applied) != 1 {
		t.Fatalf("applied %d", len(c.applied))
	}
	for _, x := range c.applied[0].Files {
		if class, _ := crowdsecconf.Class(x.Path); crowdsecconf.Sensitive(class) {
			t.Fatalf("restored %s from another engine", x.Path)
		}
	}
	if c.applied[0].ExpectEngine != "host" {
		t.Fatalf("engine not bound %q", c.applied[0].ExpectEngine)
	}
	// Changing the engine binding of a sealed backup makes it unreadable.
	_, _ = f.db.Exec(f.ctx, `UPDATE crowdsec_backups SET engine='host' WHERE id=$1`, other.ID)
	if _, err := f.m.openBackup(f.ctx, f.env, other.ID); err == nil {
		t.Fatal("opened a backup bound to another engine")
	}
	// Same engine: the bouncer fw was removed since the backup.
	c.backupEngine = ""
	w = f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{})
	var b Backup
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	c.state = "state-3"
	p, code, body = f.plan(PlanInput{Kind: "restore", BackupID: b.ID, Database: true})
	if code != 201 || strings.Join(p.Returning, ",") != "bouncer fw" || p.RemoveReturning || !strings.Contains(body, "old keys") {
		t.Fatalf("returning %d %s", code, body)
	}
	p, code, body = f.plan(PlanInput{Kind: "restore", BackupID: b.ID, Database: true, RemoveReturning: true})
	if code != 201 || !p.RemoveReturning {
		t.Fatalf("remove returning %d %s", code, body)
	}
	if w := f.applyPlan(p, nil); w.Code != 202 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	f.run()
	last := c.applied[len(c.applied)-1]
	if strings.Join(last.DeleteBouncers, ",") != "fw" || last.Database == nil {
		t.Fatalf("not removed again %+v", last.DeleteBouncers)
	}
}

// Items 3, 19: a run Core lost holds the one-plan lock until the agent
// says no change runs; a pending plan can be cancelled by its requester,
// and stops blocking once it expires.
func TestReviewUnsettledAndCancel(t *testing.T) {
	f, c := newCS4(t)
	c.applyFail = errors.New("connection reset")
	p := f.newTemplatePlan("a")
	w := f.applyPlan(p, nil)
	var req Request
	_ = json.Unmarshal(w.Body.Bytes(), &req)
	f.run()
	state, params := f.requestState(req.ID)
	if state != "failed" || !strings.Contains(params, `"unsettled": true`) {
		t.Fatalf("lost run %s %s", state, params)
	}
	c.applyFail = nil
	c.applying = true
	c.state = "state-2"
	p = f.newTemplatePlan("b")
	if w := f.applyPlan(p, nil); w.Code != 409 {
		t.Fatalf("second plan while unsettled %d %s", w.Code, w.Body)
	}
	_, _ = f.db.Exec(f.ctx, `UPDATE crowdsec_plans SET state='open',request_id=NULL WHERE id=$1`, p.ID)
	c.applying = false
	if w := f.call("admin", "GET", "/api/environments/"+f.env+"/crowdsec/config", nil); w.Code != 200 {
		t.Fatalf("config %d", w.Code)
	}
	if _, params := f.requestState(req.ID); strings.Contains(params, "unsettled") {
		t.Fatalf("still unsettled %s", params)
	}
	// Waiting for an approval blocks other plans until cancelled.
	s, _ := f.m.Settings(f.ctx)
	s.ConfigApproval = true
	f.call("admin", "PUT", "/api/crowdsec/settings", s)
	w = f.applyPlan(p, nil)
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || req.State != "approval" {
		t.Fatalf("approval %d %s", w.Code, w.Body)
	}
	q := f.newTemplatePlan("c")
	if w := f.applyPlan(q, nil); w.Code != 409 {
		t.Fatalf("second plan while one waits %d", w.Code)
	}
	cancel := "/api/environments/" + f.env + "/crowdsec/plans/" + p.ID + "/cancel"
	if w := f.call("operator", "POST", cancel, nil); w.Code != 403 {
		t.Fatalf("operator cancelled another's plan %d", w.Code)
	}
	if w := f.call("admin", "POST", cancel, nil); w.Code != 204 {
		t.Fatalf("cancel %d %s", w.Code, w.Body)
	}
	if state, _ := f.requestState(req.ID); state != "rejected" {
		t.Fatalf("request after cancel %s", state)
	}
	if w := f.applyPlan(q, nil); w.Code != 202 {
		t.Fatalf("plan after cancel %d %s", w.Code, w.Body)
	}
	// An expired plan waiting for approval no longer blocks.
	f.advance(5 * time.Hour)
	c.state = "state-3"
	r := f.newTemplatePlan("d")
	if w := f.applyPlan(r, nil); w.Code != 202 {
		t.Fatalf("plan after expiry %d %s", w.Code, w.Body)
	}
}

// Items 8, 15: the plan's expiry, the Change Calendar and the stored
// plan's hash are checked again when the plan runs.
func TestReviewRunRechecks(t *testing.T) {
	f, c := newCS4(t)
	s, _ := f.m.Settings(f.ctx)
	s.ConfigApproval = true
	f.call("admin", "PUT", "/api/crowdsec/settings", s)
	approve := func(p Plan) string {
		var req Request
		w := f.applyPlan(p, nil)
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil {
			t.Fatalf("apply %d %s", w.Code, w.Body)
		}
		return req.ID
	}
	// Approved after the plan expired.
	id := approve(f.newTemplatePlan("a"))
	f.advance(5 * time.Hour)
	f.m.ApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: id, State: "approved"})
	f.run()
	if state, params := f.requestState(id); state != "failed" || len(c.applied) != 0 {
		t.Fatalf("expired plan ran %s %s", state, params)
	}
	// The calendar closed while it waited.
	id = approve(f.newTemplatePlan("b"))
	f.m.ChangeGate = func(_ ctxT, _ platform.User, kind, _ string, _ []string) error {
		return errors.New("Frozen")
	}
	f.m.ApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: id, State: "approved"})
	f.run()
	if state, _ := f.requestState(id); state != "failed" || len(c.applied) != 0 {
		t.Fatalf("ran in a freeze %s", state)
	}
	f.m.ChangeGate = nil
	// A stored body changed after review.
	p := f.newTemplatePlan("c")
	_, _ = f.db.Exec(f.ctx, `UPDATE crowdsec_plans SET body=jsonb_set(body,'{files,0,path}','"acquis.d/wmi-other.yaml"') WHERE id=$1`, p.ID)
	if w := f.applyPlan(p, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "changed after") {
		t.Fatalf("tampered plan %d %s", w.Code, w.Body)
	}
}

// Items 9, 14, 18: holds expire and are renewed, block what depends on
// them, raise an information alert while held items have updates; a
// locally changed dependency is shown and forced on its own; hub upgrades
// alone are Updates.
func TestReviewHoldsTaintAndClasses(t *testing.T) {
	f, c := newCS4(t)
	holds := "/api/environments/" + f.env + "/crowdsec/hub/holds"
	r := f.request("admin", "PUT", holds, map[string]any{"kind": "scenarios", "name": "crowdsecurity/ssh-bf", "hold": true})
	r.Header.Set("Authorization", "Bearer wmi_key")
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("hold with an API key %d", w.Code)
	}
	if w := f.call("admin", "PUT", holds, map[string]any{"kind": "scenarios", "name": "crowdsecurity/ssh-bf", "hold": true}); w.Code != 200 {
		t.Fatalf("hold %d %s", w.Code, w.Body)
	}
	var exp time.Time
	_ = f.db.QueryRow(f.ctx, `SELECT expires_at FROM crowdsec_hub_holds`).Scan(&exp)
	if d := exp.Sub(f.m.now()); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("hold expiry %v", d)
	}
	// The collection that includes the held scenario is not upgraded.
	c.catalog = append(c.catalog, agentprotocol.CrowdSecHubEntry{Kind: "collections", Name: "crowdsecurity/linux", Installed: true, LocalVersion: "0.1", LatestVersion: "0.2"})
	prev := f.m.Config
	f.m.Config = func(ctx ctxT, agent string, in agentprotocol.CrowdSecConfigRequest) (agentprotocol.CrowdSecConfig, error) {
		cfg, err := prev(ctx, agent, in)
		cfg.Dependencies["collections:crowdsecurity/linux"] = []string{"scenarios:crowdsecurity/ssh-bf"}
		cfg.Dependencies["collections:crowdsecurity/sshd"] = []string{"scenarios:crowdsecurity/ssh-bf"}
		return cfg, err
	}
	if _, code, body := f.plan(PlanInput{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "upgrade", Kind: "collections", Name: "crowdsecurity/linux"}}}); code != 409 || !strings.Contains(body, "held") {
		t.Fatalf("held dependency %d %s", code, body)
	}
	// Expired, the hold no longer applies; the tainted dependency is shown
	// and forced on its own, with its collection.
	f.advance(31 * 24 * time.Hour)
	p, code, body := f.plan(PlanInput{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "upgrade", Kind: "collections", Name: "crowdsecurity/sshd"}}})
	if code != 201 || strings.Join(p.Tainted, ",") != "crowdsecurity/ssh-bf" || p.ChangeKind != "crowdsec.hub.upgrade" {
		t.Fatalf("tainted dependency %d %s", code, body)
	}
	if w := f.applyPlan(p, nil); w.Code != 400 {
		t.Fatalf("tainted dependency without confirmation %d", w.Code)
	}
	if w := f.applyPlan(p, map[string]any{"forceTainted": true}); w.Code != 202 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	f.run()
	if len(c.applied) != 1 || strings.Join(c.applied[0].ForceItems, ",") != "collections:crowdsecurity/sshd,scenarios:crowdsecurity/ssh-bf" {
		t.Fatalf("forced %+v", c.applied)
	}
	if p, _, _ := f.plan(PlanInput{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "crowdsecurity/nginx"}}}); p.ChangeKind != "crowdsec.hub.change" {
		t.Fatalf("install class %s", p.ChangeKind)
	}
	// Held items with updates raise an information alert.
	f.call("admin", "PUT", holds, map[string]any{"kind": "collections", "name": "crowdsecurity/sshd", "hold": true})
	st := okStatus()
	st.Hub = []agentprotocol.CrowdSecHubItem{{Kind: "collections", Name: "crowdsecurity/sshd", UpdateAvailable: true}}
	f.setStatus("agent-1", st)
	f.advance(10 * time.Minute)
	f.m.pollDue(f.ctx)
	if e, ok := f.raised["crowdsec:held:"+f.env]; !ok || e.Level != "info" || e.Type != alerts.CrowdSecHeldUpdates {
		t.Fatalf("held updates %+v", f.raised)
	}
}

// Items 1, 5, 6, 16, 20: backups stream a large database through the
// vault and back; scheduled backups take the oldest attempt first, alert
// after repeated failures and report an old agent once; before-change
// backups are capped.
func TestReviewBackups(t *testing.T) {
	f, c := newCS4(t)
	big := append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte("0123456789abcdef"), 11<<16)...)
	c.database = big
	b, err := f.m.takeBackup(f.ctx, f.env, "web-1", "agent-1", "manual", "kim", "")
	if err != nil || !b.Includes["database"].(bool) {
		t.Fatalf("large backup %v", err)
	}
	a, err := f.m.openBackup(f.ctx, f.env, b.ID)
	if err != nil || !bytes.Equal(a.Database, big) || a.Engine != "host" {
		t.Fatalf("large backup round trip %v %d", err, len(a.Database))
	}
	// Scheduled: failures counted, an alert after three.
	_, _ = f.db.Exec(f.ctx, `DELETE FROM crowdsec_backups`)
	c.backupErr = errors.New("disk full")
	for i := 0; i < 3; i++ {
		f.advance(2 * time.Hour)
		f.m.backupsDue(f.ctx)
	}
	var failures int
	_ = f.db.QueryRow(f.ctx, `SELECT backup_failures FROM crowdsec_servers WHERE environment_id=$1`, f.env).Scan(&failures)
	if failures != 3 {
		t.Fatalf("failures %d", failures)
	}
	if e, ok := f.raised["crowdsec:backup:"+f.env]; !ok || e.Type != alerts.CrowdSecBackupFailed {
		t.Fatalf("no alert %+v", f.raised)
	}
	// Retried no sooner than an hour after the last attempt.
	before := c.backups
	f.m.backupsDue(f.ctx)
	if c.backups != before {
		t.Fatal("retried at once")
	}
	// An agent too old is reported once and then left out.
	c.backupErr = errors.New("This server's agent predates CrowdSec configuration management; upgrade it")
	delete(f.raised, "crowdsec:backup:"+f.env)
	f.advance(2 * time.Hour)
	f.m.backupsDue(f.ctx)
	if _, ok := f.raised["crowdsec:backup:"+f.env]; !ok {
		t.Fatal("old agent not reported")
	}
	before = c.backups
	f.advance(2 * time.Hour)
	f.m.backupsDue(f.ctx)
	if c.backups != before {
		t.Fatal("old agent asked again")
	}
	// Success resolves the alert and resets the count.
	c.backupErr = nil
	_, _ = f.db.Exec(f.ctx, `UPDATE crowdsec_servers SET backup_old_agent=false`)
	f.advance(2 * time.Hour)
	f.m.backupsDue(f.ctx)
	_ = f.db.QueryRow(f.ctx, `SELECT backup_failures FROM crowdsec_servers WHERE environment_id=$1`, f.env).Scan(&failures)
	if failures != 0 || !f.resolved["crowdsec:backup:"+f.env] {
		t.Fatalf("not reset %d %v", failures, f.resolved)
	}
	// Before-change backups are capped.
	s, _ := f.m.Settings(f.ctx)
	s.BeforeChangeKeep = 2
	f.call("admin", "PUT", "/api/crowdsec/settings", s)
	for i := 0; i < 4; i++ {
		f.advance(time.Minute)
		if _, err := f.m.takeBackup(f.ctx, f.env, "web-1", "agent-1", "before-change", "kim", ""); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = f.db.QueryRow(f.ctx, `SELECT count(*) FROM crowdsec_backups WHERE reason='before-change'`).Scan(&n)
	if n != 2 {
		t.Fatalf("before-change backups kept %d", n)
	}
}

// Item 13: IPv4-mapped IPv6 ranges are checked as IPv4.
func TestReviewMappedRanges(t *testing.T) {
	f, _ := newCS4(t)
	path := "/api/environments/" + f.env + "/crowdsec/changes"
	if w := f.call("admin", "POST", path, map[string]any{"op": "allowlist-add", "name": "office", "value": "::ffff:10.0.0.0/104", "confirm": "::ffff:10.0.0.0/104", "comment": "all"}); w.Code != 400 || !strings.Contains(w.Body.String(), "broad") {
		t.Fatalf("mapped broad range %d %s", w.Code, w.Body)
	}
	if w := f.call("admin", "POST", path, map[string]any{"op": "allowlist-add", "name": "office", "value": "::ffff:0.0.0.0/80", "confirm": "::ffff:0.0.0.0/80", "comment": "all"}); w.Code != 400 {
		t.Fatalf("mapped range wider than IPv4 %d", w.Code)
	}
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{{"::ffff:192.0.2.0/120", "192.0.2.0/24", true}, {"::ffff:0.0.0.0/90", "", false}, {"2001:db8::/32", "2001:db8::/32", true}} {
		p, ok := unmapPrefix(mustPrefix(t, c.in))
		if ok != c.ok || (ok && p.String() != c.want) {
			t.Fatalf("%s: %v %v", c.in, p, ok)
		}
	}
}

// Item 21: the second administrator's approval is decided by the
// approvals module; CrowdSec asks it for administrators only, never the
// requester.
func TestReviewApprovalRequest(t *testing.T) {
	f, _ := newCS4(t)
	s, _ := f.m.Settings(f.ctx)
	s.ConfigApproval = true
	f.call("admin", "PUT", "/api/crowdsec/settings", s)
	if w := f.applyPlan(f.newTemplatePlan("a"), nil); w.Code != 202 {
		t.Fatalf("apply %d", w.Code)
	}
	if f.approval == nil || !f.approval.DisallowSelf || strings.Join(f.approval.Roles, ",") != "admin" {
		t.Fatalf("approval %+v", f.approval)
	}
	u := platform.User{ID: "user-other", Username: "lee", Role: "admin"}
	if ok, _ := f.m.ApprovalPermit(f.ctx, approvals.Approval{}, u); !ok {
		t.Fatal("refused an administrator")
	}
	if ok, _ := f.m.ApprovalPermit(platform.WithAIPrincipal(f.ctx, platform.AIPrincipal{}), approvals.Approval{}, u); ok {
		t.Fatal("an AI client answered")
	}
	if ok, _ := f.m.ApprovalPermit(platform.WithDelegation(f.ctx, platform.Delegation{Grant: "server:x:execute", Role: "operator"}), approvals.Approval{}, u); ok {
		t.Fatal("a delegated role answered")
	}
	_ = http.StatusOK
}
