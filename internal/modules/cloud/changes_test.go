package cloud

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var errFreeze = errors.New("A change freeze is on")

// change asks for a resize, stop or start as a user with the right.
func (c *changes) change(s Server, in ChangeInput) (int, Operation, string) {
	c.t.Helper()
	var o Operation
	code, body := c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/change", in)
	if code == 202 {
		c.decode(code, 202, body, &o)
	}
	return code, o, string(body)
}

func (c *changes) fakeOf(s Server) *fakeServer {
	c.t.Helper()
	x := c.fake.get(Hetzner, mustInt(c.t, s.ExternalID))
	if x == nil {
		c.t.Fatal("not at the provider:", s.ExternalID)
	}
	return x
}

// TestStopResizeStart stops a server WeManageIt created, resizes it while
// it is off, and starts it again, each once and with the typed name.
func TestStopResizeStart(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("rs-1")
	// A resize needs the server stopped, checked against the provider.
	if code, _, body := c.change(s, ChangeInput{Kind: "resize", Type: "cx32", Confirm: s.Name}); code != 409 || !strings.Contains(body, "Stop the server") {
		t.Fatal("resize of a running server:", code, body)
	}
	if code, _, _ := c.change(s, ChangeInput{Kind: "stop"}); code != 400 {
		t.Fatal("stop without the typed name:", code)
	}
	code, o, body := c.change(s, ChangeInput{Kind: "stop", Confirm: s.Name})
	if code != 202 || o.State != "queued" || o.Kind != "stop" {
		t.Fatal("stop:", code, body)
	}
	c.m.execute(c.ctx)
	c.m.execute(c.ctx)
	if n := c.fake.callCount("POST /hetzner/v1/servers/" + s.ExternalID + "/actions/shutdown"); n != 1 {
		t.Fatal("shutdowns sent:", n)
	}
	if o = c.op(o.ID); o.State != "done" || c.fakeOf(s).Status != "off" {
		t.Fatalf("after stop: %+v", o)
	}
	c.sync(c.conn.ID)
	// Larger than the connection allows: refused at the request.
	if code, _, body := c.change(s, ChangeInput{Kind: "resize", Type: "ccx63", Confirm: s.Name}); code != 409 {
		t.Fatal("resize past the rails:", code, body)
	}
	code, o, body = c.change(s, ChangeInput{Kind: "resize", Type: "cx32", Confirm: s.Name})
	if code != 202 || o.Request["from"] != "cx22" || o.Request["type"] != "cx32" {
		t.Fatal("resize:", code, body)
	}
	c.m.execute(c.ctx)
	if o = c.op(o.ID); o.State != "done" || c.fakeOf(s).Type != "cx32" {
		t.Fatalf("after resize: %+v", o)
	}
	after := c.serverOf(o)
	if after.Type != "cx32" || after.Monthly == s.Monthly {
		t.Fatal("the record was not resized:", after.Type, after.Monthly)
	}
	_, o, _ = c.change(after, ChangeInput{Kind: "start"})
	c.m.execute(c.ctx)
	if o = c.op(o.ID); o.State != "done" || c.fakeOf(s).Status != "running" {
		t.Fatalf("after start: %+v", o)
	}
	// Each was asked of the change calendar at the request and at the send.
	if len(c.gated) < 6 {
		t.Fatal("change calendar asks:", c.gated)
	}
}

// TestChangeRefusals: found servers, a pool's servers, people without the
// right, a missing sign-in, the kill switch and a freeze are refused
// before anything is asked of the provider.
func TestChangeRefusals(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("rf-1")
	stop := ChangeInput{Kind: "stop", Confirm: s.Name}
	posts := func() int { return c.fake.callCount("POST /hetzner/v1/servers/") }

	// A server found in the account, not created by WeManageIt.
	c.fake.add(Hetzner, "found-1", nil)
	c.sync(c.conn.ID)
	var found Server
	if err := c.m.DB.QueryRow(c.ctx, `SELECT id::text FROM cloud_servers WHERE name='found-1'`).Scan(&found.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, body := c.change(found, ChangeInput{Kind: "stop", Confirm: "found-1"}); code != 409 || !strings.Contains(body, "created itself") {
		t.Fatal("found server:", code, body)
	}
	// No right.
	c.rights[ProvisionRight] = false
	if code, _, _ := c.change(s, stop); code != 403 {
		t.Fatal("without the right:", code)
	}
	c.rights[ProvisionRight] = true
	// No recent sign-in.
	c.stepUp = false
	if code, _, _ := c.change(s, stop); code == 202 {
		t.Fatal("stopped without a recent sign-in")
	}
	c.stepUp = true
	// A freeze.
	c.gate = errFreeze
	if code, _, _ := c.change(s, stop); code != 409 {
		t.Fatal("during a freeze:", code)
	}
	c.gate = nil
	// The kill switch.
	st, _, _ := c.m.settings(c.ctx)
	st.Paused = true
	code, body := c.call("admin", "PUT", "/api/cloud/settings", st)
	c.decode(code, 200, body, &st)
	if code, _, _ := c.change(s, stop); code != 409 {
		t.Fatal("with the kill switch on:", code)
	}
	st.Paused = false
	code, body = c.call("admin", "PUT", "/api/cloud/settings", st)
	c.decode(code, 200, body, nil)
	// A pool's server.
	pool := c.addPool(c.poolInput("rf-pool", 1))
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_servers SET pool_id=$2::uuid WHERE id::text=$1`, s.ID, pool.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, body := c.change(s, stop); code != 409 || !strings.Contains(body, "pool") {
		t.Fatal("a pool's server:", code, body)
	}
	if n := posts(); n != 0 {
		t.Fatal("actions sent:", n)
	}
}

// TestChangeRecheckedAtSend: an approved change is checked again just
// before it is sent. Tags that no longer prove the server, a server
// started at the provider meanwhile, a rail lowered and a freeze each stop
// it; nothing is sent.
func TestChangeRecheckedAtSend(t *testing.T) {
	cases := []struct {
		name   string
		resize bool
		after  func(c *changes, s Server)
		want   string
	}{
		{"tags", false, func(c *changes, s Server) {
			c.fakeOf(s).Labels[tagInstall] = "someone-else"
		}, "do not prove"},
		{"started meanwhile", true, func(c *changes, s Server) {
			c.fakeOf(s).Status = "running"
		}, "Stop the server"},
		{"rail lowered", true, func(c *changes, s Server) {
			if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_providers SET max_vcpus=2 WHERE id::text=$1`, c.conn.ID); err != nil {
				c.t.Fatal(err)
			}
		}, "larger than"},
		{"freeze", false, func(c *changes, _ Server) { c.gate = errFreeze }, "change calendar"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newChanges(t, true)
			c.fake.createMode = ""
			_, co := c.create("rc-1", "cx22")
			c.approve(co, "approved")
			c.m.execute(c.ctx)
			s := c.serverOf(c.op(co.ID))
			in := ChangeInput{Kind: "stop", Confirm: s.Name}
			if tc.resize {
				c.fakeOf(s).Status = "off"
				c.sync(c.conn.ID)
				s = c.serverOf(c.op(co.ID))
				in = ChangeInput{Kind: "resize", Type: "cx32", Confirm: s.Name}
			}
			code, o, body := c.change(s, in)
			if code != 202 || o.State != "approval" {
				t.Fatal("ask:", code, body)
			}
			tc.after(c, s)
			c.approve(o, "approved")
			before := c.fake.callCount("POST /hetzner/v1/servers/")
			c.m.execute(c.ctx)
			if o = c.op(o.ID); o.State != "failed" || !strings.Contains(o.Message, tc.want) || !strings.Contains(o.Message, "nothing was sent") {
				t.Fatalf("%s: %s %q", tc.name, o.State, o.Message)
			}
			if n := c.fake.callCount("POST /hetzner/v1/servers/"); n != before {
				t.Fatal("an action was sent:", n-before)
			}
		})
	}
}

// TestChangeLostAnswer: a stop whose answer was lost is found done by
// reading the server, never sent twice; one the provider did not take is
// asked again only after a pause and after every check, at most three
// times, then raised.
func TestChangeLostAnswer(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("la-1")
	shutdowns := func() int { return c.fake.callCount("POST /hetzner/v1/servers/" + s.ExternalID + "/actions/shutdown") }
	c.fake.actionMode = "drop"
	_, o, _ := c.change(s, ChangeInput{Kind: "stop", Confirm: s.Name})
	c.m.execute(c.ctx)
	if o = c.op(o.ID); o.State != "sent" {
		t.Fatal("after a lost answer:", o.State)
	}
	c.m.execute(c.ctx)
	if o = c.op(o.ID); o.State != "done" || shutdowns() != 1 {
		t.Fatal("not found done:", o.State, shutdowns())
	}

	// The provider fails to take it (503): it is not changed.
	c.fake.mu.Lock()
	c.fake.actionMode = "fail"
	c.fake.mu.Unlock()
	c.fakeOf(s).Status = "running"
	c.sync(c.conn.ID)
	_, o, body := c.change(c.serverOf(o), ChangeInput{Kind: "stop", Confirm: s.Name})
	if o.ID == "" {
		t.Fatal("second stop:", body)
	}
	c.m.execute(c.ctx)
	c.m.execute(c.ctx)
	if n := shutdowns(); n != 2 {
		t.Fatal("sent again within the pause:", n)
	}
	for i := 0; i < 5; i++ {
		c.advance(3 * time.Minute)
		c.m.execute(c.ctx)
	}
	if n := shutdowns(); n != 4 {
		t.Fatal("tries:", n)
	}
	if o = c.op(o.ID); o.State != "failed" || len(c.raised) == 0 {
		t.Fatal("not given up:", o.State, o.Message)
	}
}

// TestResizeReservesRails: a resize waiting for approval counts at its new
// price, so a create meanwhile cannot take the headroom it needs.
func TestResizeReservesRails(t *testing.T) {
	c := newChanges(t, true)
	_, co := c.create("rr-1", "cx22")
	c.approve(co, "approved")
	c.m.execute(c.ctx)
	s := c.serverOf(c.op(co.ID))
	c.fakeOf(s).Status = "off"
	c.sync(c.conn.ID)
	s = c.serverOf(c.op(co.ID))
	if code, o, body := c.change(s, ChangeInput{Kind: "resize", Type: "cx32", Confirm: s.Name}); code != 202 || o.State != "approval" {
		t.Fatal("resize:", code, body)
	}
	big, _, _, _ := c.m.priceOf(c.ctx, c.m.DB, c.conn.ID, "cx32", "nbg1")
	small, _, _, _ := c.m.priceOf(c.ctx, c.m.DB, c.conn.ID, "cx22", "nbg1")
	if big <= small {
		t.Fatal("prices:", big, small)
	}
	// Room for one more cx22 at the old price, not at the new one.
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_providers SET max_monthly=$2 WHERE id::text=$1`, c.conn.ID, small*2+(big-small)/2); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.create("rr-2", "cx22"); code != 409 {
		t.Fatal("a create took the headroom of a waiting resize:", code)
	}
}

// TestApproveChangeSetting: a client that does not know approveChange
// leaves it on; turning it off asks for a recent sign-in.
func TestApproveChangeSetting(t *testing.T) {
	c := newChanges(t, true)
	st, _, _ := c.m.settings(c.ctx)
	if !st.ApproveChange {
		t.Fatal("approvals for changes are off by default")
	}
	old := map[string]any{"paused": false, "approveCreate": false, "approveDestroy": false, "selfApproval": false, "approvalGroups": []string{}, "enrolMinutes": 20, "version": st.Version}
	code, body := c.call("admin", "PUT", "/api/cloud/settings", old)
	c.decode(code, 200, body, &st)
	if !st.ApproveChange {
		t.Fatal("an older client turned approvals for changes off")
	}
	c.stepUp = false
	st.ApproveChange = false
	if code, _ := c.call("admin", "PUT", "/api/cloud/settings", st); code == 200 {
		t.Fatal("turned off without a recent sign-in")
	}
}
