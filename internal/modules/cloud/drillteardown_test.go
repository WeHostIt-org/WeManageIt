package cloud

import (
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestDrillTeardownExempt: a recovery drill destroying the server it made
// for itself is not refused by a change freeze, the hourly destroy cap or
// a pause (it waits for Cloud to resume), and the exemption is audited; any
// other server keeps every check (security review, stage 8).
func TestDrillTeardownExempt(t *testing.T) {
	c := newChanges(t, false)
	run := "0f1e2d3c-4b5a-4968-8776-655443322110"
	s := c.managed(drillServerName(run))
	other := c.managed("app-9")
	for i := 0; i < destroyCap; i++ {
		_, _ = c.m.DB.Exec(c.ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,state,created_at,sent_at) VALUES($1,$2,$3,'destroy','done',$4,$4)`, platform.ID(), c.conn.ID, other.ID, c.now)
	}
	c.gate = errors.New("A change freeze is on")
	u := platform.User{ID: "user", Username: "user", Role: "operator"}
	if _, err := c.m.RemoveDrillServer(c.ctx, u, other.ID, run); err == nil {
		t.Fatal("a server not made for the drill was destroyed past the freeze and the cap")
	}
	s2, _, _ := c.m.settings(c.ctx)
	s2.Paused = true
	code, body := c.call("admin", "PUT", "/api/cloud/settings", s2)
	c.decode(code, 200, body, nil)
	if gone, err := c.m.RemoveDrillServer(c.ctx, u, s.ID, run); err != nil || gone {
		t.Fatalf("teardown refused: %v %v", gone, err)
	}
	c.m.execute(c.ctx)
	if c.fake.callCount("DELETE ") != 0 {
		t.Fatal("a DELETE was sent while Cloud was paused")
	}
	s2, _, _ = c.m.settings(c.ctx)
	s2.Paused = false
	code, body = c.call("admin", "PUT", "/api/cloud/settings", s2)
	c.decode(code, 200, body, nil)
	c.m.execute(c.ctx)
	if c.fake.callCount("DELETE ") != 1 {
		t.Fatal("the drill's server was not destroyed past the freeze and the hourly cap")
	}
	var exemption string
	_ = c.m.DB.QueryRow(c.ctx, `SELECT details->>'exemption' FROM audit WHERE action='cloud.server.destroy' AND resource=$1`, s.ID).Scan(&exemption)
	if !strings.Contains(exemption, "automatic") {
		t.Fatalf("exemption not audited: %q", exemption)
	}
}
