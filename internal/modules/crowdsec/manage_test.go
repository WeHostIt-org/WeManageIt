package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// csFake is a Server's CrowdSec for the CS4 tests.
type csFake struct {
	state    string
	catalog  []agentprotocol.CrowdSecHubEntry
	files    map[string][]byte
	applied  []agentprotocol.CrowdSecApply
	applyErr string
	backups  int
	// engine is where CrowdSec runs; backupEngine overrides it for backups.
	engine       string
	backupEngine string
	applyFail    error
	applying     bool
	backupErr    error
	database     []byte
}

const fakeSecret = "SUPERSECRETPASSWORD0123456789"

func (c *csFake) config() agentprotocol.CrowdSecConfig {
	cfg := agentprotocol.CrowdSecConfig{State: "ok", StateHash: c.state, Engine: c.engine, Applying: c.applying, Catalog: c.catalog, FileHashes: map[string]string{}, Files: []agentprotocol.CrowdSecConfigFile{},
		Dependencies: map[string][]string{"collections:crowdsecurity/nginx": {"parsers:crowdsecurity/nginx-logs", "scenarios:crowdsecurity/http-probing"}}}
	for p, b := range c.files {
		cfg.FileHashes[p] = crowdsecconf.Sum(b)
		if class, _ := crowdsecconf.Class(p); crowdsecconf.Viewable(class) {
			masked, _, _ := crowdsecconf.MaskFile(class, b)
			cfg.Files = append(cfg.Files, agentprotocol.CrowdSecConfigFile{Path: p, Class: class, Content: masked})
		}
	}
	return cfg
}

func newCS4(t *testing.T) (*fixture, *csFake) {
	f := newFixture(t)
	f.setStatus("agent-1", okStatus())
	f.m.pollDue(f.ctx)
	c := &csFake{state: "state-1", engine: "host", catalog: []agentprotocol.CrowdSecHubEntry{
		{Kind: "collections", Name: "crowdsecurity/sshd", Installed: true, LocalVersion: "0.2", LatestVersion: "0.3"},
		{Kind: "collections", Name: "crowdsecurity/nginx", LatestVersion: "0.2", Description: "nginx"},
		{Kind: "parsers", Name: "crowdsecurity/nginx-logs"},
		{Kind: "scenarios", Name: "crowdsecurity/http-probing"},
		{Kind: "scenarios", Name: "crowdsecurity/ssh-bf", Installed: true, Tainted: true, LocalVersion: "0.1", LatestVersion: "0.2"},
		{Kind: "scenarios", Name: "mine", Installed: true, Local: true},
	}, files: map[string][]byte{
		"profiles.yaml":              []byte("name: default\n"),
		"local_api_credentials.yaml": []byte("login: m\npassword: " + fakeSecret + "\n"),
		"notifications/slack.yaml":   []byte("type: slack\nwebhook: https://hooks.example/" + fakeSecret + "\n"),
	}}
	f.m.Config = func(_ context.Context, agent string, in agentprotocol.CrowdSecConfigRequest) (agentprotocol.CrowdSecConfig, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return c.config(), nil
	}
	f.m.Apply = func(_ context.Context, agent string, in agentprotocol.CrowdSecApply) (agentprotocol.CrowdSecApplyResult, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		c.applied = append(c.applied, in)
		if c.applyFail != nil {
			return agentprotocol.CrowdSecApplyResult{}, c.applyFail
		}
		if c.applyErr != "" {
			return agentprotocol.CrowdSecApplyResult{Message: c.applyErr, RolledBack: true, Steps: []agentprotocol.CrowdSecApplyStep{}}, nil
		}
		if in.ExpectState != c.state {
			return agentprotocol.CrowdSecApplyResult{Stale: true, Message: "stale", Steps: []agentprotocol.CrowdSecApplyStep{}}, nil
		}
		c.state = "state-after"
		return agentprotocol.CrowdSecApplyResult{OK: true, Validated: true, Reloaded: true, Steps: []agentprotocol.CrowdSecApplyStep{{Name: "Reload CrowdSec", OK: true}}}, nil
	}
	f.m.Backup = func(_ context.Context, agent string, in agentprotocol.CrowdSecBackupRequest) (agentprotocol.CrowdSecBackup, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		c.backups++
		if c.backupErr != nil {
			return agentprotocol.CrowdSecBackup{}, c.backupErr
		}
		res := agentprotocol.CrowdSecBackup{OK: true, Engine: firstNonEmpty(c.backupEngine, c.engine), Hub: []string{"collections:crowdsecurity/sshd"}, Lists: map[string][]byte{"bouncers": []byte(`[{"name":"fw"}]`)}}
		for p, b := range c.files {
			res.Files = append(res.Files, agentprotocol.CrowdSecBackupFile{Path: p, Data: b})
		}
		if in.Database {
			res.Database = []byte("SQLite " + fakeSecret)
			if c.database != nil {
				res.Database = c.database
			}
		}
		return res, nil
	}
	return f, c
}

func (f *fixture) plan(body any) (Plan, int, string) {
	f.t.Helper()
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/plans", body)
	var p Plan
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	return p, w.Code, w.Body.String()
}

// TestHubPlanBoundAndApplied: a hub plan lists dependencies and effects,
// is applied only with its hash, the server's name and a recent sign-in,
// keeps a backup first and runs against the planned state.
func TestHubPlanBoundAndApplied(t *testing.T) {
	f, c := newCS4(t)
	p, code, body := f.plan(PlanInput{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "crowdsecurity/nginx"}}})
	if code != 201 || len(p.Items) != 3 || p.Hash == "" || p.StateHash != "state-1" || p.Reload != "reload" || len(p.Effects) == 0 {
		t.Fatalf("plan %d %s", code, body)
	}
	apply := "/api/environments/" + f.env + "/crowdsec/plans/" + p.ID + "/apply"
	// Viewers and operators cannot apply; a wrong hash or name is refused.
	if w := f.call("operator", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-1"}); w.Code != 403 {
		t.Fatalf("operator %d", w.Code)
	}
	if w := f.call("admin", "POST", apply, map[string]any{"hash": "x", "confirm": "web-1"}); w.Code != 409 {
		t.Fatalf("wrong hash %d", w.Code)
	}
	if w := f.call("admin", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-2"}); w.Code != 400 {
		t.Fatalf("wrong name %d", w.Code)
	}
	before := f.stepUps
	w := f.call("admin", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-1"})
	if w.Code != 202 || f.stepUps != before+1 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	// A plan is used once.
	if w := f.call("admin", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-1"}); w.Code != 409 {
		t.Fatalf("reused %d", w.Code)
	}
	f.run()
	if len(c.applied) != 1 || c.applied[0].ExpectState != "state-1" || len(c.applied[0].Hub) != 1 || c.backups != 1 {
		t.Fatalf("applied %+v backups %d", c.applied, c.backups)
	}
	var reason string
	_ = f.db.QueryRow(f.ctx, `SELECT reason FROM crowdsec_backups`).Scan(&reason)
	if reason != "before-change" {
		t.Fatalf("backup reason %q", reason)
	}
	var list []Request
	_ = json.Unmarshal(f.call("admin", "GET", "/api/crowdsec/requests", nil).Body.Bytes(), &list)
	if len(list) != 1 || list[0].State != "done" || list[0].Op != "plan-apply" {
		t.Fatalf("requests %+v", list)
	}
}

// TestPlanStaleAndRefusals: a plan made before CrowdSec changed is not
// applied; local, held, tainted and unknown items are refused or need
// confirmation; API keys and delegated roles never apply plans.
func TestPlanStaleAndRefusals(t *testing.T) {
	f, c := newCS4(t)
	for _, bad := range []PlanInput{
		{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "remove", Kind: "scenarios", Name: "mine"}}},
		{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "crowdsecurity/sshd"}}},
		{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "crowdsecurity/none"}}},
		{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "x/y; reboot"}}},
		{Kind: "template", Template: &crowdsecconf.Template{Kind: "acquisition-file", Name: "x", Type: "nginx", Paths: []string{"/etc/shadow"}}},
		{Kind: "shell"},
	} {
		if _, code, body := f.plan(bad); code == 201 {
			t.Fatalf("accepted %+v: %s", bad, body)
		}
	}
	// Held items are not upgraded.
	if w := f.call("admin", "PUT", "/api/environments/"+f.env+"/crowdsec/hub/holds", map[string]any{"kind": "collections", "name": "crowdsecurity/sshd", "hold": true, "reason": "pinned"}); w.Code != 200 {
		t.Fatalf("hold %d %s", w.Code, w.Body)
	}
	if _, code, _ := f.plan(PlanInput{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "upgrade", Kind: "collections", Name: "crowdsecurity/sshd"}}}); code != 409 {
		t.Fatalf("upgraded a held item %d", code)
	}
	// The hub update leaves the held item out, and only that one.
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/changes", map[string]any{"op": "hub-upgrade", "confirm": "web-1"})
	var hubReq Request
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &hubReq) != nil {
		t.Fatalf("bulk upgrade with holds %d %s", w.Code, w.Body)
	}
	if hubReq.State == "approval" {
		f.m.ApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: hubReq.ID, State: "approved"})
	}
	f.run()
	if n := len(f.acted); n == 0 || f.acted[n-1].Op != "hub-upgrade" || strings.Join(f.acted[n-1].Except, ",") != "collections:crowdsecurity/sshd" {
		t.Fatalf("hub upgrade %+v", f.acted)
	}
	// Tainted items need explicit confirmation.
	p, code, _ := f.plan(PlanInput{Kind: "hub", Hub: []agentprotocol.CrowdSecHubOp{{Action: "upgrade", Kind: "scenarios", Name: "crowdsecurity/ssh-bf"}}})
	if code != 201 || len(p.Tainted) != 1 {
		t.Fatalf("tainted plan %+v", p)
	}
	apply := "/api/environments/" + f.env + "/crowdsec/plans/" + p.ID + "/apply"
	if w := f.call("admin", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-1"}); w.Code != 400 {
		t.Fatalf("tainted without confirmation %d", w.Code)
	}
	// API keys and AI clients are refused.
	r := f.request("admin", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-1", "forceTainted": true})
	r.Header.Set("Authorization", "Bearer wmi_key")
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("API key %d", w.Code)
	}
	// A role raised by delegation does not change the configuration.
	r = f.request("admin", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-1", "forceTainted": true})
	*r = *r.WithContext(platform.WithDelegation(r.Context(), platform.Delegation{Grant: "server:x:execute", Role: "operator"}))
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("delegated %d", w.Code)
	}
	// CrowdSec changed: the plan is stale.
	c.state = "state-2"
	if w := f.call("admin", "POST", apply, map[string]any{"hash": p.Hash, "confirm": "web-1", "forceTainted": true}); w.Code != 409 || !strings.Contains(w.Body.String(), "changed") {
		t.Fatalf("stale %d %s", w.Code, w.Body)
	}
	var state string
	_ = f.db.QueryRow(f.ctx, `SELECT state FROM crowdsec_plans WHERE id=$1`, p.ID).Scan(&state)
	if state != "stale" || len(c.applied) != 0 {
		t.Fatalf("plan %s applied %d", state, len(c.applied))
	}
}

// TestPlanSecondApproverAndChangeCalendar: the second approver is another
// administrator when the setting asks; the Change Calendar can refuse.
func TestPlanSecondApproverAndChangeCalendar(t *testing.T) {
	f, c := newCS4(t)
	s, _ := f.m.Settings(f.ctx)
	if s.ConfigApproval || !s.BackupDatabase || !s.BackupLists || !s.BackupSchedule {
		t.Fatalf("defaults %+v", s)
	}
	s.ConfigApproval = true
	if w := f.call("admin", "PUT", "/api/crowdsec/settings", s); w.Code != 200 {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	tpl := &crowdsecconf.Template{Kind: "acquisition-journald", Name: "ssh", Type: "syslog", Unit: "ssh.service"}
	p, code, body := f.plan(PlanInput{Kind: "template", Template: tpl})
	if code != 201 || len(p.Files) != 1 || p.Files[0].Change != "add" || !p.Approval {
		t.Fatalf("template plan %d %s", code, body)
	}
	var req Request
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/plans/"+p.ID+"/apply", map[string]any{"hash": p.Hash, "confirm": "web-1"})
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &req) != nil || req.State != "approval" || f.approval == nil || !f.approval.DisallowSelf || f.approval.Roles[0] != "admin" {
		t.Fatalf("approval %d %s %+v", w.Code, w.Body, f.approval)
	}
	f.m.ApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: req.ID, State: "approved"})
	f.run()
	if len(c.applied) != 1 || len(c.applied[0].Files) != 1 || c.applied[0].Files[0].Path != "acquis.d/wmi-ssh.yaml" {
		t.Fatalf("applied %+v", c.applied)
	}
	// The Change Calendar refuses.
	f.m.ChangeGate = func(context.Context, platform.User, string, string, []string) error {
		return errors.New("Frozen for the release")
	}
	c.state = "state-3"
	p, _, _ = f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: "acquisition-docker", Name: "web", Type: "nginx", Containers: []string{"web"}}})
	if w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/plans/"+p.ID+"/apply", map[string]any{"hash": p.Hash, "confirm": "web-1"}); w.Code != 409 || !strings.Contains(w.Body.String(), "Frozen") {
		t.Fatalf("calendar %d %s", w.Code, w.Body)
	}
}

// TestBackupSealedAndRestore: a backup is sealed for its Server and
// tenant; listing and restoring never show credentials or the database;
// a failed apply is reported as rolled back.
func TestBackupSealedAndRestore(t *testing.T) {
	f, c := newCS4(t)
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{"note": "before upgrade"})
	if w.Code != 201 || strings.Contains(w.Body.String(), fakeSecret) {
		t.Fatalf("backup %d %s", w.Code, w.Body)
	}
	var b Backup
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	var sealed string
	_ = f.db.QueryRow(f.ctx, `SELECT sealed FROM crowdsec_backups WHERE id=$1`, b.ID).Scan(&sealed)
	if strings.Contains(sealed, fakeSecret) || !strings.HasPrefix(sealed, "v2:") {
		t.Fatal("backup not sealed")
	}
	if w := f.call("admin", "GET", "/api/environments/"+f.env+"/crowdsec/backups", nil); w.Code != 200 || strings.Contains(w.Body.String(), fakeSecret) || !strings.Contains(w.Body.String(), "local_api_credentials.yaml") {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	// Moved to another Server, it no longer opens.
	if _, err := f.m.openBackup(f.ctx, f.env2, b.ID); err == nil {
		t.Fatal("opened for another Server")
	}
	_, _ = f.db.Exec(f.ctx, `UPDATE crowdsec_backups SET environment_id=$2 WHERE id=$1`, b.ID, f.env2)
	if _, err := f.m.openBackup(f.ctx, f.env2, b.ID); err == nil {
		t.Fatal("opened a backup moved to another Server")
	}
	_, _ = f.db.Exec(f.ctx, `UPDATE crowdsec_backups SET environment_id=$2 WHERE id=$1`, b.ID, f.env)
	// Change the configuration, then plan a restore.
	c.files["local_api_credentials.yaml"] = []byte("login: m\npassword: OTHER\n")
	c.files["notifications/slack.yaml"] = []byte("type: slack\nwebhook: https://hooks.example/NEWTOKEN0123456789\n")
	c.state = "state-changed"
	p, code, body := f.plan(PlanInput{Kind: "restore", BackupID: b.ID, Database: true})
	if code != 201 || strings.Contains(body, fakeSecret) || strings.Contains(body, "OTHER") || strings.Contains(body, "NEWTOKEN") || !p.Database || p.Reload != "restart" {
		t.Fatalf("restore plan %d %s", code, body)
	}
	var creds *PlanFile
	for i := range p.Files {
		if p.Files[i].Path == "local_api_credentials.yaml" {
			creds = &p.Files[i]
		}
	}
	if creds == nil || !creds.Sensitive || creds.Diff != nil {
		t.Fatalf("credentials shown %+v", creds)
	}
	c.applyErr = "CrowdSec did not come back after the change, so it was put back"
	if w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/plans/"+p.ID+"/apply", map[string]any{"hash": p.Hash, "confirm": "web-1"}); w.Code != 202 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	f.run()
	if len(c.applied) != 1 || string(c.applied[0].Database) != "SQLite "+fakeSecret || len(c.applied[0].Files) != 3 {
		t.Fatalf("restore sent %d", len(c.applied))
	}
	var state, params string
	_ = f.db.QueryRow(f.ctx, `SELECT state,params::text FROM crowdsec_requests WHERE op='plan-apply'`).Scan(&state, &params)
	if state != "failed" || !strings.Contains(params, "rolledBack") || strings.Contains(params, fakeSecret) {
		t.Fatalf("request %s %s", state, params)
	}
	var leaked int
	_ = f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE details::text LIKE '%'||$1||'%'`, fakeSecret).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("secret in the audit trail")
	}
}

// TestAllowlistBroadAndRegistrations: allowing a broad range needs
// confirmation and a reason; machines are registered again after a recent
// sign-in and their credentials come back once.
func TestAllowlistBroadAndRegistrations(t *testing.T) {
	f, _ := newCS4(t)
	path := "/api/environments/" + f.env + "/crowdsec/changes"
	if w := f.call("admin", "POST", path, map[string]any{"op": "allowlist-add", "name": "office", "value": "10.0.0.0/8", "confirm": "10.0.0.0/8", "comment": "all"}); w.Code != 400 || !strings.Contains(w.Body.String(), "broad") {
		t.Fatalf("broad %d %s", w.Code, w.Body)
	}
	if w := f.call("admin", "POST", path, map[string]any{"op": "allowlist-add", "name": "office", "value": "192.0.2.0/24", "confirm": "192.0.2.0/24"}); w.Code != 400 {
		t.Fatalf("no reason %d", w.Code)
	}
	if w := f.call("admin", "POST", path, map[string]any{"op": "allowlist-add", "name": "office", "value": "10.0.0.0/8", "confirm": "10.0.0.0/8", "comment": "all", "acknowledgeBroad": true}); w.Code != 202 {
		t.Fatalf("acknowledged %d %s", w.Code, w.Body)
	}
	st := okStatus()
	st.Machines = []agentprotocol.CrowdSecMachine{{MachineID: "m1"}}
	st.Bouncers = []agentprotocol.CrowdSecBouncer{{Name: "fw"}}
	f.setStatus("agent-1", st)
	f.advance(10 * time.Minute)
	f.m.pollDue(f.ctx)
	f.setStatus("agent-1", okStatus())
	f.advance(10 * time.Minute)
	f.m.pollDue(f.ctx)
	var regs []Registration
	_ = json.Unmarshal(f.call("admin", "GET", "/api/environments/"+f.env+"/crowdsec/registrations", nil).Body.Bytes(), &regs)
	if len(regs) != 2 || regs[0].Present || regs[1].Present {
		t.Fatalf("registrations %+v", regs)
	}
	prev := f.m.Act
	f.m.Act = func(ctx context.Context, agent string, in agentprotocol.CrowdSecAction) (agentprotocol.CrowdSecActionResult, error) {
		if in.Op == agentprotocol.CrowdSecMachineAdd {
			return agentprotocol.CrowdSecActionResult{OK: true, Secret: "login: m1\npassword: " + fakeSecret + "\n"}, nil
		}
		return prev(ctx, agent, in)
	}
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/machines", map[string]any{"name": "m1"})
	if w.Code != 201 || !strings.Contains(w.Body.String(), fakeSecret) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("machine %d %s", w.Code, w.Body)
	}
	var leaked int
	_ = f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE details::text LIKE '%'||$1||'%'`, fakeSecret).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("credentials in the audit trail")
	}
}

// TestFindings reports captcha and AppSec gaps, never acting on them.
func TestFindings(t *testing.T) {
	cfg := agentprotocol.CrowdSecConfig{Remediation: agentprotocol.CrowdSecRemediation{ProfilesCaptcha: true, Bouncers: []agentprotocol.CrowdSecBouncerSupport{{Name: "fw", Captcha: "no"}}},
		AppSec: agentprotocol.CrowdSecAppSec{Listening: []string{"127.0.0.1:7422"}}, Health: agentprotocol.CrowdSecHealth{LAPI: "ok", CAPI: "failed"}}
	got := findings(cfg)
	if len(got) != 3 || got[0].Level != "warning" {
		t.Fatalf("%+v", got)
	}
}

// request and serve let a test set headers and context.
func (f *fixture) request(role, method, path string, body any) *http.Request {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.RemoteAddr = "192.0.2.50:4000"
	r.AddCookie(&http.Cookie{Name: platform.SessionCookie, Value: "session"})
	return r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "user-" + role, Username: "kim", Role: role}))
}

func (f *fixture) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}
