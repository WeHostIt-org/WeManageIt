package devices

import (
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// TestUpdatesByGroup: a group's choice reaches its Windows devices once, is
// tried again later when a device refuses, and is taken back with the group's
// choice or when the device becomes personal.
func TestUpdatesByGroup(t *testing.T) {
	f := setup(t)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO devices(environment_id,os_family) VALUES($1,'windows'),($2,'linux')`, one, two); err != nil {
		t.Fatal(err)
	}
	var told []string
	refuse := true
	f.reply = func(device, command string, args any) (any, error) {
		if command == agentprotocol.DeviceUpdatesRead {
			return agentprotocol.WindowsUpdates{Policy: agentprotocol.WindowsUpdatePolicy{Decides: "core"}, History: []agentprotocol.WindowsUpdateHistory{{Title: "KB1\u202e", State: "odd", At: "no time"}}}, nil
		}
		told = append(told, device+" "+args.(agentprotocol.WindowsUpdatePolicy).Decides)
		if refuse {
			return nil, errors.New("WSUS already decides when this computer updates")
		}
		return args, nil
	}
	step := func(want ...string) {
		t.Helper()
		told = nil
		if err := f.m.decideUpdates(f.ctx); err != nil {
			t.Fatal(err)
		}
		if len(told) != len(want) || len(want) > 0 && told[0] != want[0] {
			t.Fatalf("told %v, not %v", told, want)
		}
	}
	step()
	f.call("PUT", "/api/devices/groups/"+alpha, GroupInput{UpdatesBy: "me"}, 400, nil)
	f.call("PUT", "/api/devices/groups/"+alpha, GroupInput{UpdatesBy: "core"}, 200, nil)
	// An older client that does not know the choice keeps it.
	f.call("PUT", "/api/devices/groups/"+alpha, GroupInput{Version: 1}, 200, nil)
	step(one + " core")
	step() // not again at once
	var v UpdatesView
	f.call("GET", "/api/devices/windows/"+one+"/updates", nil, 200, &v)
	if v.Wanted != "core" || v.Problem == "" || v.History[0].Title != "KB1" || v.History[0].State != "failed" || v.History[0].At != "" {
		t.Fatalf("%+v", v)
	}
	f.call("GET", "/api/devices/windows/"+two+"/updates", nil, 400, nil)
	refuse, f.now = false, f.now.Add(time.Hour)
	step(one + " core")
	step()
	if f.call("GET", "/api/devices/windows/"+one+"/updates", nil, 200, &v); v.Problem != "" || f.audited("device.updates.policy") != 1 {
		t.Fatalf("%+v", v)
	}
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE devices SET ownership='personal' WHERE environment_id=$1`, one); err != nil {
		t.Fatal(err)
	}
	step(one + " windows")
}

// TestLive: what runs on a Windows device is asked for, bounded and changed
// only in the ways that exist, and never on a personal device.
func TestLive(t *testing.T) {
	f := setup(t)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO devices(environment_id,os_family) VALUES($1,'windows'),($2,'linux')`, one, two); err != nil {
		t.Fatal(err)
	}
	var asked any
	f.reply = func(device, command string, args any) (any, error) {
		asked = args
		if command == agentprotocol.DeviceLiveWrite {
			if args.(agentprotocol.LiveChange).Name == "stuck" {
				return nil, errors.New("The service did not stop within a minute")
			}
			return struct{}{}, nil
		}
		return agentprotocol.Live{Events: []agentprotocol.LiveEvent{{Record: 5, Level: "odd", Text: "a\nb", At: "no time"}}, Logs: []string{"System\u202e"}}, nil
	}
	live := "/api/devices/windows/" + one + "/live/"
	var out agentprotocol.Live
	f.call("GET", live+"events?log=Application&levels=error,odd,error&hours=24&before=9&text=disk", nil, 200, &out)
	q := asked.(agentprotocol.LiveQuery)
	if q.Log != "Application" || len(q.Levels) != 1 || q.Hours != 24 || q.Before != 9 || q.Text != "disk" || out.Events[0].Level != "information" || out.Events[0].Text != "a\nb" || out.Logs[0] != "System" {
		t.Fatalf("%+v %+v", q, out)
	}
	f.call("GET", live+"events?hours=-1", nil, 400, nil)
	f.call("GET", live+"registry", nil, 404, nil)
	f.call("GET", "/api/devices/windows/"+two+"/live/services", nil, 400, nil)
	f.call("POST", live+"services", LiveChangeInput{Name: "Spooler", Action: "delete"}, 400, nil)
	f.call("POST", live+"services", LiveChangeInput{Name: "Spooler", Action: "restart"}, 200, nil)
	f.call("POST", live+"services", LiveChangeInput{Name: "stuck", Action: "restart"}, 502, nil)
	if n := f.audited("device.services.restart"); n != 2 {
		t.Fatalf("audited %d", n)
	}
	// Accounts and the domain are for administrators, and a password reaches
	// the device but not the audit trail.
	f.call("GET", live+"users", nil, 200, nil)
	f.call("POST", live+"users", LiveChangeInput{Name: "ada", Action: "password"}, 400, nil)
	f.call("POST", live+"users", LiveChangeInput{Name: "ada", Action: "join"}, 400, nil)
	f.call("POST", live+"users", LiveChangeInput{Name: "ada\n", Action: "enable"}, 400, nil)
	f.call("POST", live+"users", LiveChangeInput{Name: "ada", Action: "password", Secret: "s3cret-word"}, 200, nil)
	if c := asked.(agentprotocol.LiveChange); c.Secret != "s3cret-word" {
		t.Fatalf("%+v", c)
	}
	var kept int
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit a WHERE a::text LIKE '%s3cret-word%'`).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("the password is in %d audit rows, %v", kept, err)
	}
	for what, change := range map[string]bool{"ad": false, "users": true, "roles": true, "sql": true, "iis": false} {
		r := httptest.NewRequest("GET", "/", nil)
		r = r.WithContext(platform.WithUser(f.ctx, platform.User{ID: one, Role: "operator"}))
		if err := refuseLive(r, what, change); (err == nil) != (what == "iis") {
			t.Errorf("an operator and %s: %v", what, err)
		}
	}
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE devices SET ownership='personal' WHERE environment_id=$1`, one); err != nil {
		t.Fatal(err)
	}
	f.call("GET", live+"services", nil, 409, nil)
}
