package server

import (
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// personalFixture is an approved device with an agent that runs scripts,
// and an Action placed on it.
func personalFixture(t *testing.T) (f *incidentFixture, device, action string) {
	f = newIncidentFixture(t)
	t.Cleanup(f.app.Terminals.Shutdown)
	device = platform.ID()
	db := f.app.Changes.DB
	if _, err := db.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'laptop-07','agent://'||$1::text,'{}')`, device); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(f.ctx, `INSERT INTO agents(id,approved,options,last_seen) VALUES($1::uuid,true,'{host-scripts}',now()+interval '1 hour')`, device); err != nil {
		t.Fatal(err)
	}
	action = idFrom(f.call(f.admin, "POST", "/api/actions", map[string]any{"name": "Fix Printer", "runtime": "bash", "script": "echo fixed",
		"settings": map[string]any{"placement": "host", "host": map[string]any{"targets": map[string]any{"servers": []string{device}, "tags": []string{}, "fleets": []string{}}}}}, 200))
	return f, device, action
}

// TestPersonalDeviceCancelsWork: when a device becomes personal, a script
// that waits for its approval and a scheduled package update of it are
// cancelled, and new ones are refused.
func TestPersonalDeviceCancelsWork(t *testing.T) {
	f, device, action := personalFixture(t)
	db := f.app.Changes.DB
	run := func(want int) (id, state string) {
		t.Helper()
		var out struct{ ID, State string }
		f.decode(f.call(f.admin, "POST", "/api/actions/"+action+"/run", map[string]any{"version": 1}, want), &out)
		return out.ID, out.State
	}
	waiting, state := run(202)
	if state != "waiting" {
		t.Fatalf("the run is %s", state)
	}
	plan, scheduled := platform.ID(), platform.ID()
	if _, err := db.Exec(f.ctx, `INSERT INTO host_package_plans(id,environment_id,packages,family,manager,checked_at,reboot,procedure_id,digest,created_by,created_at) VALUES($1,$2,'[]','debian','apt',now(),'never','','d','inc-admin',now())`, plan, device); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(f.ctx, `INSERT INTO host_package_runs(id,plan_id,environment_id,status,requested_by,scheduled_for,created_at) VALUES($1,$2,$3,'scheduled','inc-admin',now()+interval '1 day',now())`, scheduled, plan, device); err != nil {
		t.Fatal(err)
	}
	f.call(f.admin, "PUT", "/api/devices/"+device, map[string]any{"ownership": "personal", "userId": "", "location": "", "version": 0}, 200)
	for what, q := range map[string][2]string{
		"the script":         {`SELECT state FROM action_host_runs WHERE id::text=$1`, waiting},
		"its approval":       {`SELECT state FROM approvals WHERE id::text=(SELECT approval_id::text FROM action_host_runs WHERE id::text=$1)`, waiting},
		"the package update": {`SELECT status FROM host_package_runs WHERE id::text=$1`, scheduled},
	} {
		if err := db.QueryRow(f.ctx, q[0], q[1]).Scan(&state); err != nil || state != "cancelled" {
			t.Errorf("%s is %s: %v", what, state, err)
		}
	}
	if _, state = run(202); state != "failed" {
		t.Errorf("a new script run is %s", state)
	}
	if status, body := f.try(f.admin, "POST", "/api/terminals", map[string]any{"environmentId": device, "target": "server"}); status < 400 {
		t.Errorf("a terminal opened: %s", body)
	}
}

// TestRejectedCatchUpIsNotAskedAgain: a script policy asks once to run its
// Action on a device that missed it. Rejected, it does not ask for this
// version again; a new version it does.
func TestRejectedCatchUpIsNotAskedAgain(t *testing.T) {
	f, device, action := personalFixture(t)
	db := f.app.Changes.DB
	group := idFrom(f.call(f.admin, "POST", "/api/fleets/groups", map[string]any{"name": "Pilot", "purpose": "", "description": "", "environmentIds": []string{device}, "matchTags": []string{}, "matchMode": "all", "variables": map[string]string{}}, 200))
	f.call(f.admin, "POST", "/api/devices/policies", map[string]any{"name": "Printer", "kind": "script", "groupIds": []string{group}, "spec": map[string]any{"actionId": action, "catchUp": true}, "enabled": true}, 200)
	// missed is a run of the deployed version that found the device away.
	missed := func() {
		t.Helper()
		var version int
		if err := db.QueryRow(f.ctx, `SELECT version FROM actions WHERE id::text=$1`, action).Scan(&version); err != nil {
			t.Fatal(err)
		}
		var out struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/actions/"+action+"/run", map[string]any{"version": version}, 202), &out)
		for _, q := range []string{`UPDATE action_host_runs SET state='failed',approval_id=NULL,created_at=now()-interval '1 hour' WHERE id::text=$1`,
			`UPDATE action_host_targets SET status='offline',reason='Server Offline',finished_at=now()-interval '1 hour' WHERE run_id::text=$1`,
			`UPDATE approvals SET state='approved' WHERE run_id=$1`} {
			if _, err := db.Exec(f.ctx, q, out.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	runs := func() (n int, waiting string) {
		t.Helper()
		if err := db.QueryRow(f.ctx, `SELECT count(*),COALESCE(max(approval_id::text) FILTER (WHERE state='waiting'),'') FROM action_host_runs`).Scan(&n, &waiting); err != nil {
			t.Fatal(err)
		}
		return n, waiting
	}
	catchUp := func() {
		t.Helper()
		if err := f.app.Devices.CatchUp(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	missed()
	catchUp()
	n, approval := runs()
	if n != 2 || approval == "" {
		t.Fatalf("%d runs, waiting %q", n, approval)
	}
	// Whoever started it cannot answer it: another administrator does.
	if _, err := db.Exec(f.ctx, `UPDATE users SET role='admin' WHERE username='inc-operator'`); err != nil {
		t.Fatal(err)
	}
	f.call(f.operator, "POST", "/api/approvals/"+approval+"/reject", map[string]any{"message": "Not now"}, 200)
	for end := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		var state string
		if err := db.QueryRow(f.ctx, `SELECT state FROM action_host_runs WHERE approval_id::text=$1`, approval).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state == "rejected" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the run is", state)
		}
	}
	catchUp()
	if n, _ = runs(); n != 2 {
		t.Fatalf("it asked again: %d runs", n)
	}
	if _, err := db.Exec(f.ctx, `UPDATE actions SET version=version+1 WHERE id::text=$1`, action); err != nil {
		t.Fatal(err)
	}
	missed()
	catchUp()
	if n, approval = runs(); n != 4 || approval == "" {
		t.Fatalf("the new version was not asked for: %d runs", n)
	}
}
