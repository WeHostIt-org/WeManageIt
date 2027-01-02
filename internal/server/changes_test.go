package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/platform"
)

// TestChangeCalendar covers freeze windows end to end through the API: a
// deploy refused with 423 and the decision, reads and validations passing,
// automatic-only freezes, approvals through change requests (used once),
// emergency overrides and revoking them, archiving, the ledger and the
// calendar, the change origin of Schedules and automation, coordinator
// children, and Runbook steps.
func TestChangeCalendar(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB
	ctx := f.ctx

	// Every execution kind is classified, so no new kind slips past freezes.
	for _, kind := range f.app.Jobs.Kinds() {
		if !changes.Classified(kind) {
			t.Errorf("execution kind %s is not classified for the change calendar", kind)
		}
	}

	// A second administrator approves change requests (requesters may not).
	approver := &http.Client{}
	approver.Jar, _ = cookiejar.New(nil)
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": "inc-approver", "password": "inc-approver-password", "role": "admin"}, 201)
	f.call(approver, "POST", "/api/auth/login", map[string]string{"username": "inc-approver", "password": "inc-approver-password"}, 200)

	var stack struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "shop", "definition": "services: {}\n"}, 200), &stack)
	clear := func() {
		t.Helper()
		if _, err := db.Exec(ctx, `UPDATE jobs SET state='cancelled',finished_at=now() WHERE state IN ('pending','running')`); err != nil {
			t.Fatal(err)
		}
	}
	deploy := func(c *http.Client, want int) map[string]any {
		t.Helper()
		clear()
		var out map[string]any
		f.decode(f.call(c, "POST", "/api/stacks/"+stack.ID+"/deploy", map[string]any{}, want), &out)
		return out
	}
	deploy(f.admin, 202)

	now := time.Now().UTC()
	freeze := map[string]any{"title": "Black Friday", "schedule": map[string]any{"strategy": "single", "active": true, "starts": now.Add(-time.Hour), "ends": now.Add(2 * time.Hour)},
		"scope": map[string]any{"servers": []string{f.env}}, "mode": "block"}
	f.call(f.operator, "POST", "/api/changes/freezes", freeze, 403)
	f.call(f.admin, "POST", "/api/changes/freezes", map[string]any{"title": "x", "schedule": map[string]any{"strategy": "single"}, "scope": map[string]any{"everything": true}}, 400)
	f.call(f.admin, "POST", "/api/changes/freezes", map[string]any{"title": "x", "schedule": map[string]any{"strategy": "manual", "active": true}, "scope": map[string]any{}}, 400)
	var fr changes.Freeze
	f.decode(f.call(f.admin, "POST", "/api/changes/freezes", freeze, 201), &fr)
	if !fr.On || fr.Current == nil || fr.Mode != "block" || has(fr.Classes, changes.Restores) || !fr.Override.Allowed || fr.Approval.PassMinutes != 60 {
		t.Fatalf("freeze %+v", fr)
	}

	// A deploy of a Stack on the frozen Server is refused, with why.
	var check changes.Decision
	f.decode(f.call(f.operator, "POST", "/api/changes/check", map[string]any{"kind": "compose.deploy", "stacks": []string{stack.ID}}, 200), &check)
	if check.Outcome != changes.Block || len(check.Freezes) != 1 || check.Until == nil || check.CanOverride {
		t.Fatalf("operator check %+v", check)
	}
	f.decode(f.call(f.admin, "POST", "/api/changes/check", map[string]any{"kind": "compose.deploy", "stacks": []string{stack.ID}}, 200), &check)
	if !check.CanOverride {
		t.Fatal("administrators may override")
	}
	refused := deploy(f.admin, 423)
	if refused["code"] != "frozen" || !strings.Contains(refused["error"].(string), "Black Friday") || refused["decision"] == nil {
		t.Fatalf("refusal %+v", refused)
	}
	// Reads and validations are not changes; Restores are left out.
	clear()
	f.call(f.admin, "POST", "/api/stacks/"+stack.ID+"/validate", map[string]any{}, 202)
	f.decode(f.call(f.admin, "POST", "/api/changes/check", map[string]any{"class": "restores", "servers": []string{f.env}}, 200), &check)
	if check.Outcome != changes.Allow {
		t.Fatalf("restore %+v", check)
	}

	// Automatic changes only: people may deploy; a Schedule waits.
	fr = saveFreeze(f, fr, map[string]any{"appliesTo": "automatic"})
	deploy(f.admin, 202)
	clear()
	admin := platform.User{Username: "inc-admin", Role: "admin"}
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&admin.ID); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"StackID": stack.ID, "Environment": map[string]any{"id": f.env}}
	_, err := f.app.Jobs.Enqueue(platform.WithChangeOrigin(ctx, platform.OriginSchedule), admin, "compose.deploy", "compose:test:shop", "shop · prod", payload)
	if deferral, until, ok := platform.FrozenChange(err); !ok || deferral != "wait" || until == nil {
		t.Fatalf("scheduled deploy: %v", err)
	}
	// Executions already checked (a coordinator's children) pass.
	if _, err = f.app.Jobs.Enqueue(platform.WithChangeChecked(platform.WithChangeOrigin(ctx, platform.OriginSchedule)), admin, "compose.deploy", "compose:test:shop", "shop · prod", payload); err != nil {
		t.Fatalf("checked child: %v", err)
	}
	clear()
	fr = saveFreeze(f, fr, map[string]any{"deferred": "skip"})
	_, err = f.app.Jobs.Enqueue(platform.WithChangeOrigin(ctx, platform.OriginAutomation), admin, "compose.deploy", "compose:test:shop", "shop · prod", payload)
	if deferral, _, ok := platform.FrozenChange(err); !ok || deferral != "skip" {
		t.Fatalf("skipped deploy: %v", err)
	}

	// Approval: the refusal describes the change; a request, once approved,
	// lets the same change through once.
	fr = saveFreeze(f, fr, map[string]any{"appliesTo": "all", "mode": "approval"})
	held := deploy(f.admin, 409)
	if held["code"] != "approval-required" {
		t.Fatalf("approval refusal %+v", held)
	}
	change := held["decision"].(map[string]any)["change"].(map[string]any)
	change["reason"] = "short"
	f.call(f.admin, "POST", "/api/changes/requests", change, 400)
	change["reason"] = "The checkout fix cannot wait until Monday"
	var req changes.ChangeRequest
	f.decode(f.call(f.admin, "POST", "/api/changes/requests", change, 201), &req)
	if req.State != "waiting" || req.ApprovalID == "" || req.Number == 0 || len(req.Freezes) != 1 {
		t.Fatalf("request %+v", req)
	}
	f.call(f.admin, "POST", "/api/approvals/"+req.ApprovalID+"/approve", map[string]any{}, 403)
	f.call(approver, "POST", "/api/approvals/"+req.ApprovalID+"/approve", map[string]any{}, 200)
	var reqs []changes.ChangeRequest
	f.decode(f.call(f.admin, "GET", "/api/changes/requests", nil, 200), &reqs)
	if len(reqs) != 1 || reqs[0].State != "approved" || reqs[0].PassUntil == nil {
		t.Fatalf("approved %+v", reqs)
	}
	deploy(f.admin, 202)
	deploy(f.admin, 409)
	f.decode(f.call(f.admin, "GET", "/api/changes/requests", nil, 200), &reqs)
	if reqs[0].State != "used" || reqs[0].JobID == "" {
		t.Fatalf("used %+v", reqs[0])
	}
	f.decode(f.call(f.viewer, "GET", "/api/changes/requests", nil, 200), &reqs)

	// Override: lifts the freeze for its scope until revoked.
	fr = saveFreeze(f, fr, map[string]any{"mode": "block"})
	f.call(f.operator, "POST", "/api/changes/overrides", map[string]any{"reason": "Payments are down", "scope": map[string]any{"everything": true}}, 403)
	f.call(f.admin, "POST", "/api/changes/overrides", map[string]any{"reason": "short", "scope": map[string]any{"everything": true}}, 400)
	f.call(f.admin, "POST", "/api/changes/overrides", map[string]any{"reason": "Payments are down", "scope": map[string]any{"everything": true}, "minutes": 100000}, 400)
	var o changes.Override
	f.decode(f.call(f.admin, "POST", "/api/changes/overrides", map[string]any{"reason": "Payments are down, password=hunter2hunter2", "scope": map[string]any{"servers": []string{f.env}}, "minutes": 30}, 201), &o)
	if !o.Active || o.Number == 0 || len(o.FreezeIDs) != 1 || strings.Contains(o.Reason, "hunter2") {
		t.Fatalf("override %+v", o)
	}
	deploy(f.admin, 202)
	f.call(f.admin, "POST", "/api/changes/overrides/"+o.ID+"/revoke", nil, 200)
	f.call(f.admin, "POST", "/api/changes/overrides/"+o.ID+"/revoke", nil, 409)
	deploy(f.admin, 423)
	fr = saveFreeze(f, fr, map[string]any{"override": map[string]any{"allowed": false}})
	f.call(f.admin, "POST", "/api/changes/overrides", map[string]any{"reason": "Payments are down", "scope": map[string]any{"everything": true}}, 409)

	// Warn: allowed, recorded as warned.
	fr = saveFreeze(f, fr, map[string]any{"mode": "warn"})
	deploy(f.admin, 202)

	// Runbook steps by hand that change something ask too.
	fr = saveFreeze(f, fr, map[string]any{"mode": "block", "scope": map[string]any{"everything": true}})
	d, err := f.app.Runbooks.Changes(ctx, runbooks.ChangeRequest{Kind: "runbook.step", RunID: platform.ID(), StepID: "restart", Actor: admin, Manual: true, Title: "Restart the router"})
	if err != nil || d.Allow || !strings.Contains(d.Reason, "Black Friday") {
		t.Fatalf("runbook step %+v %v", d, err)
	}
	if d, err = f.app.Runbooks.Changes(ctx, runbooks.ChangeRequest{Kind: "runbook.step", RunID: platform.ID(), StepID: "run", Actor: admin}); err != nil || !d.Allow {
		t.Fatalf("run steps are checked by their execution: %+v %v", d, err)
	}

	// The ledger and the calendar.
	var events []changes.Event
	f.decode(f.call(f.admin, "GET", "/api/changes/events?limit=100", nil, 200), &events)
	seen := map[string]int{}
	for _, e := range events {
		seen[e.Decision]++
	}
	for _, want := range []string{"allowed", "blocked", "approved", "overridden", "warned", "deferred", "skipped"} {
		if seen[want] == 0 {
			t.Errorf("no %s change in the ledger: %v", want, seen)
		}
	}
	var cal changes.Calendar
	f.decode(f.call(f.admin, "GET", "/api/changes/calendar?from="+now.Add(-24*time.Hour).Format(time.RFC3339)+"&to="+now.Add(24*time.Hour).Format(time.RFC3339), nil, 200), &cal)
	if len(cal.Freezes) != 1 || len(cal.Events) == 0 || len(cal.Requests) != 1 || len(cal.Overrides) != 1 {
		t.Fatalf("calendar: %d freezes, %d events, %d requests, %d overrides", len(cal.Freezes), len(cal.Events), len(cal.Requests), len(cal.Overrides))
	}
	f.call(f.admin, "GET", "/api/changes/calendar?from=2026-01-01&to=2026-12-31", nil, 400)

	// The ticker raises an alert while the freeze is on.
	if err = f.app.Changes.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var open bool
	if err = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM alerts WHERE key=$1 AND resolved_at IS NULL)`, "change-freeze:"+fr.ID).Scan(&open); err != nil || !open {
		t.Fatalf("freeze alert: %v %v", open, err)
	}

	// Archiving lifts it; freezes are never deleted.
	f.call(f.admin, "POST", "/api/changes/freezes/"+fr.ID+"/archive", nil, 200)
	f.call(f.admin, "POST", "/api/changes/freezes/"+fr.ID+"/archive", nil, 409)
	deploy(f.admin, 202)
	var archived []changes.Freeze
	f.decode(f.call(f.admin, "GET", "/api/changes/freezes?archived=true", nil, 200), &archived)
	if len(archived) != 1 {
		t.Fatalf("archived %+v", archived)
	}
	f.call(f.admin, "POST", "/api/changes/freezes/"+fr.ID+"/restore", nil, 200)
	if err = f.app.Changes.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func has(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// saveFreeze changes some of a freeze's fields.
func saveFreeze(f *incidentFixture, fr changes.Freeze, change map[string]any) changes.Freeze {
	f.t.Helper()
	raw, _ := json.Marshal(fr)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	for k, v := range change {
		body[k] = v
	}
	var out changes.Freeze
	f.decode(f.call(f.admin, "PUT", "/api/changes/freezes/"+fr.ID, body, 200), &out)
	return out
}

// TestQuietTimes: what a plugin asks for becomes freeze windows on the
// Servers an administrator chose, which follow its answers and nobody edits.
func TestQuietTimes(t *testing.T) {
	f := newIncidentFixture(t)
	m, ctx := f.app.Changes, f.ctx
	now := time.Now().UTC().Truncate(time.Second)
	day := func(id, title string, from, to time.Duration, on bool) map[string]any {
		return map[string]any{"id": id, "title": title, "from": now.Add(from), "to": now.Add(to), "now": on}
	}
	answer, failure := []any{day("wr27", "Winter Relay", time.Hour, 5*time.Hour, false)}, error(nil)
	sources := []changes.QuietSource{{Plugin: "dev.example.events", Name: "Events"}}
	m.QuietSources = func(context.Context) ([]changes.QuietSource, error) { return sources, nil }
	m.QuietTimes = func(_ context.Context, plugin, connection string) (json.RawMessage, error) {
		raw, _ := json.Marshal(answer)
		return raw, failure
	}
	again := func() {
		t.Helper()
		if _, err := m.DB.Exec(ctx, `UPDATE change_quiet_rules SET tried_at=NULL`); err != nil {
			t.Fatal(err)
		}
		if err := m.SyncQuiet(ctx); err != nil {
			t.Fatal(err)
		}
	}
	read := func() (out changes.QuietState) {
		t.Helper()
		f.decode(f.call(f.admin, "GET", "/api/changes/quiet?plugin=dev.example.events&connection=", nil, 200), &out)
		return out
	}
	frozen := func() bool {
		t.Helper()
		var check changes.Decision
		f.decode(f.call(f.admin, "POST", "/api/changes/check", map[string]any{"class": "updates", "servers": []string{f.env}}, 200), &check)
		return check.Outcome == changes.Block
	}

	// Nothing is held back until an administrator says so.
	f.call(f.admin, "GET", "/api/changes/quiet?plugin=dev.example.other&connection=", nil, 404)
	again()
	s := read()
	if s.Rule.Enabled || s.Rule.Version != 0 || len(s.Times) != 0 || !s.CanChange || frozen() {
		t.Fatalf("%+v", s)
	}
	rule := s.Rule
	rule.Enabled = true
	f.call(f.admin, "PUT", "/api/changes/quiet", rule, 400)
	rule.Servers = []string{f.env}
	f.call(f.operator, "PUT", "/api/changes/quiet", rule, 403)
	f.decode(f.call(f.admin, "PUT", "/api/changes/quiet", rule, 200), &s)
	// It starts two hours before, so it is on.
	if len(s.Times) != 1 || !s.Times[0].On || s.Times[0].Quiet == nil || s.ReadAt == nil || !frozen() {
		t.Fatalf("%+v", s)
	}
	id := s.Times[0].ID
	f.call(f.admin, "PUT", "/api/changes/quiet", rule, 409)

	// Nobody edits or archives it by hand.
	f.call(f.admin, "PUT", "/api/changes/freezes/"+id, s.Times[0], 409)
	f.call(f.admin, "POST", "/api/changes/freezes/"+id+"/archive", nil, 409)

	// It follows the plugin: a new time keeps the window, and a failure or a
	// wrong answer changes nothing.
	answer = []any{day("wr27", "Winter Relay 2027", 6*time.Hour, 9*time.Hour, false)}
	again()
	if s = read(); len(s.Times) != 1 || s.Times[0].ID != id || s.Times[0].On || s.Times[0].Title != "Winter Relay 2027" || frozen() {
		t.Fatalf("%+v", s.Times)
	}
	version := s.Times[0].Version
	again()
	if s = read(); s.Times[0].Version != version {
		t.Fatal("the same answer changed the window")
	}
	failure = errors.New("no route to the service")
	again()
	if s = read(); len(s.Times) != 1 || s.Problem != "no route to the service" {
		t.Fatalf("%+v", s)
	}
	failure, answer = nil, []any{day("", "No Name", 0, time.Hour, true)}
	again()
	if s = read(); len(s.Times) != 1 || s.Problem == "" {
		t.Fatalf("%+v", s)
	}
	// An event that runs late, then one that is over.
	answer = []any{day("wr27", "Winter Relay 2027", -9*time.Hour, -time.Hour, true)}
	again()
	if s = read(); len(s.Times) != 1 || !s.Times[0].On || s.Problem != "" || !frozen() {
		t.Fatalf("%+v", s)
	}
	answer = []any{}
	again()
	if s = read(); len(s.Times) != 0 || frozen() {
		t.Fatalf("%+v", s.Times)
	}
	// The same id comes back as the same window; without its plugin it ends.
	answer = []any{day("wr27", "Winter Relay", -time.Hour, time.Hour, false)}
	again()
	if s = read(); len(s.Times) != 1 || s.Times[0].ID != id || !frozen() {
		t.Fatalf("%+v", s.Times)
	}
	sources = nil
	again()
	if frozen() {
		t.Fatal("a quiet time outlives its plugin")
	}
	// Turned off, it holds nothing back.
	sources = []changes.QuietSource{{Plugin: "dev.example.events", Name: "Events"}}
	again()
	if s = read(); !frozen() {
		t.Fatal("not back")
	}

	// What the plugin may be told of the chosen Server, and of no other.
	other := platform.ID()
	for _, q := range []string{
		`INSERT INTO environments(id,name,endpoint) VALUES('` + other + `','other','unix:///none')`,
		`INSERT INTO host_metrics(environment_id,at,cpu,memory_used,memory_total,disk_used,disk_total) SELECT id,now()-interval '1 minute',41,58,100,30,90 FROM environments`,
		`INSERT INTO alerts(key,type,level,environment_id,title) SELECT 'q1-'||id,'server_usage_disk','warning',id,'Disk usage is high' FROM environments`,
		`INSERT INTO alerts(key,type,level,environment_id,title) SELECT 'q2-'||id,'server_usage_cpu','info',id,'Processor' FROM environments`,
		`INSERT INTO alerts(key,type,level,environment_id,title) SELECT 'q3-'||id,'security_detection','critical',id,'Detection: a shell in a container' FROM environments`,
		`INSERT INTO alerts(key,type,level,environment_id,title) SELECT 'q4-'||id,'container_state','critical',id,'Container shop stopped' FROM environments`,
	} {
		if _, err := m.DB.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	copied := now.Add(-time.Hour)
	told, err := quietServers(ctx, m.DB, m, "dev.example.events", "", func(_ context.Context, ids []string) (backuppolicies.PluginCoverage, error) {
		return backuppolicies.PluginCoverage{Servers: []backuppolicies.PluginServerCoverage{{ID: ids[0], Resources: []backuppolicies.PluginCoveredResource{
			{Kind: "container", Status: "stale"}, {Kind: "host", Status: "protected", LastCopy: &copied}}}}}, nil
	})
	if err != nil || len(told) != 1 || told[0].ID != f.env || told[0].At == nil || told[0].CPU != 41 || told[0].DiskTotal != 90 || len(told[0].Alerts) != 1 ||
		told[0].Alerts[0].Title != "Disk usage is high" || told[0].Backup == nil || told[0].Backup.Status != "protected" || told[0].Quiet == nil || told[0].Quiet.Title != "Winter Relay" {
		t.Fatalf("%+v %v", told, err)
	}
	failed := func(context.Context, []string) (backuppolicies.PluginCoverage, error) {
		return backuppolicies.PluginCoverage{}, errors.New("no")
	}
	if told, err = quietServers(ctx, m.DB, m, "dev.example.events", "", failed); err != nil || len(told) != 1 || told[0].Backup != nil {
		t.Fatalf("%+v %v", told, err)
	}
	if told, err = quietServers(ctx, m.DB, m, "dev.example.other", "", failed); err != nil || len(told) != 0 {
		t.Fatalf("%+v %v", told, err)
	}
	s.Rule.Enabled = false
	f.call(f.admin, "PUT", "/api/changes/quiet", s.Rule, 200)
	if frozen() {
		t.Fatal("turned off, it still holds changes back")
	}

	// Uninstalled, it leaves neither a quiet time nor its Servers behind.
	s = read()
	s.Rule.Enabled = true
	f.call(f.admin, "PUT", "/api/changes/quiet", s.Rule, 200)
	if !frozen() {
		t.Fatal("not on again")
	}
	if err := f.app.Plugins.Host.DropQuietTimes(ctx, "dev.example.events"); err != nil {
		t.Fatal(err)
	}
	if s = read(); frozen() || s.Rule.Enabled || len(s.Rule.Servers) != 0 || len(s.Times) != 0 {
		t.Fatalf("%+v", s)
	}
}

// TestQuietTimesWithoutAnAnswer: what an administrator changes counts at once,
// also while the service is down or hangs and the administrator leaves.
func TestQuietTimesWithoutAnAnswer(t *testing.T) {
	f := newIncidentFixture(t)
	m, ctx := f.app.Changes, f.ctx
	now := time.Now().UTC()
	hang, failure := false, error(nil)
	m.QuietSources = func(context.Context) ([]changes.QuietSource, error) {
		return []changes.QuietSource{{Plugin: "dev.example.events", Name: "Events"}}, nil
	}
	m.QuietTimes = func(c context.Context, _, _ string) (json.RawMessage, error) {
		if hang {
			<-c.Done()
			return nil, c.Err()
		}
		raw, _ := json.Marshal([]any{map[string]any{"id": "a", "title": "Relay", "from": now.Add(-time.Hour), "to": now.Add(700 * time.Hour), "now": true}})
		return raw, failure
	}
	const q = "/api/changes/quiet?plugin=dev.example.events&connection="
	read := func() (s changes.QuietState) { f.decode(f.call(f.admin, "GET", q, nil, 200), &s); return }
	check := func() (d changes.Decision) {
		f.decode(f.call(f.admin, "POST", "/api/changes/check", map[string]any{"kind": "compose.restart", "servers": []string{f.env}}, 200), &d)
		return
	}
	r := read().Rule
	r.Enabled, r.Servers, r.AllowOverride = true, []string{f.env}, false
	var s changes.QuietState
	f.decode(f.call(f.admin, "PUT", "/api/changes/quiet", r, 200), &s)
	if d := check(); d.Outcome != "block" || d.CanOverride {
		t.Fatalf("%+v", d)
	}

	// 1. The service is down; the administrator loosens the rule.
	failure = errors.New("service down")
	r = s.Rule
	r.AllowOverride, r.AppliesTo = true, "automatic"
	f.decode(f.call(f.admin, "PUT", "/api/changes/quiet", r, 200), &s)
	if d := check(); d.Outcome == "block" || len(s.Times) != 1 || s.Times[0].AppliesTo != "automatic" || !s.Times[0].Override.Allowed {
		t.Fatalf("%+v %+v", d, s)
	}

	// 2. The service hangs; the administrator turns it off and leaves.
	hang = true
	r = s.Rule
	r.Enabled = false
	body, _ := json.Marshal(r)
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(c, "PUT", f.srv.URL+"/api/changes/quiet", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	if resp, err := f.admin.Do(req); err == nil {
		resp.Body.Close()
	}
	if s = read(); s.Rule.Enabled || len(s.Times) != 0 || check().Outcome == "block" {
		t.Fatalf("%+v", s)
	}
	// A window left behind while the rule is off is ended by the ticker.
	if _, err := m.DB.Exec(ctx, `UPDATE change_freezes SET archived_at=NULL WHERE quiet_plugin<>''`); err != nil {
		t.Fatal(err)
	}
	if err := m.SyncQuiet(ctx); err != nil {
		t.Fatal(err)
	}
	if s = read(); len(s.Times) != 0 {
		t.Fatalf("%+v", s)
	}
}
