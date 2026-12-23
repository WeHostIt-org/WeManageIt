package server

import (
	"testing"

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
