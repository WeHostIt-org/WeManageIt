package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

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
