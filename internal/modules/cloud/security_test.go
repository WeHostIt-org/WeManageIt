package cloud

import (
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// Regression tests from the security review of creates and destroys.

func (c *changes) destroy(s Server) Operation {
	c.t.Helper()
	var o Operation
	code, body := c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/destroy", DestroyInput{Confirm: s.Name})
	c.decode(code, 202, body, &o)
	return o
}

// approve answers an operation's approval as Approvals would.
func (c *changes) approve(o Operation, state string) {
	c.t.Helper()
	var id string
	_ = c.m.DB.QueryRow(c.ctx, `SELECT approval_id FROM cloud_operations WHERE id::text=$1`, o.ID).Scan(&id)
	c.m.ApprovalResolved(c.ctx, approvals.Approval{ID: id, Kind: ApprovalKind, RunID: o.ID, State: state, Responder: "lee"})
}

// TestDestroyRetryChecksAgain: a destroy whose answer was lost is sent
// again only after every check passes again. Protect turned on, or the
// kill switch, stops the second DELETE.
func TestDestroyRetryChecksAgain(t *testing.T) {
	c := newChanges(t, false)
	a, b := c.managed("rt-1"), c.managed("rt-2")
	c.fake.deleteMode = "fail"
	oa, ob := c.destroy(a), c.destroy(b)
	c.m.execute(c.ctx)
	if n := c.fake.callCount("DELETE "); n != 2 || c.op(oa.ID).State != "sent" || c.op(ob.ID).State != "sent" {
		t.Fatal("deletes sent:", n, c.op(oa.ID).State)
	}
	c.fake.deleteMode = ""
	// Protect a in WeManageIt; then the kill switch for both.
	cur := c.serverOf(oa)
	code, body := c.call("user", "POST", "/api/cloud/servers/"+a.ID+"/protect", ProtectInput{Protected: true, Version: cur.Version})
	c.decode(code, 200, body, nil)
	c.m.execute(c.ctx)
	if n := c.fake.callCount("DELETE "); n != 3 {
		t.Fatal("deletes after protecting a:", n)
	}
	if got := c.op(oa.ID); got.State != "failed" || !strings.Contains(got.Message, "protected") {
		t.Fatalf("a protected server was deleted again: %+v", got)
	}
	if got := c.serverOf(oa); got.State != "booting" {
		t.Fatal("the server was not put back:", got.State)
	}
	if c.fake.get(Hetzner, mustInt(t, a.ExternalID)) == nil {
		t.Fatal("the protected server is gone")
	}

	d := c.managed("rt-3")
	c.fake.deleteMode = "fail"
	od := c.destroy(d)
	c.m.execute(c.ctx)
	c.fake.deleteMode = ""
	s, _, _ := c.m.settings(c.ctx)
	s.Paused = true
	code, body = c.call("admin", "PUT", "/api/cloud/settings", s)
	c.decode(code, 200, body, nil)
	before := c.fake.callCount("DELETE ")
	c.m.execute(c.ctx)
	if n := c.fake.callCount("DELETE "); n != before {
		t.Fatal("a DELETE was sent with the kill switch on")
	}
	if got := c.op(od.ID); got.State != "failed" || c.fake.get(Hetzner, mustInt(t, d.ExternalID)) == nil {
		t.Fatalf("after the kill switch: %+v", got)
	}
}

// TestDestroyCapWhenRun: the hourly cap counts destroys sent, when they
// run, not only when they were asked for (approvals that arrive together
// would pass it otherwise).
func TestDestroyCapWhenRun(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("cap-1")
	for i := 0; i < destroyCap; i++ {
		// Asked for two hours ago, sent ten minutes ago.
		_, _ = c.m.DB.Exec(c.ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,state,created_at,sent_at) VALUES($1,$2,$3,'destroy','done',$4,$5)`,
			platform.ID(), c.conn.ID, s.ID, c.now.Add(-2*time.Hour), c.now.Add(-10*time.Minute))
	}
	o := c.destroy(s)
	c.m.execute(c.ctx)
	if n := c.fake.callCount("DELETE "); n != 0 {
		t.Fatal("the cap was passed when the destroy ran:", n)
	}
	if got := c.op(o.ID); got.State != "failed" || !strings.Contains(got.Message, "in an hour") {
		t.Fatalf("%+v", got)
	}
}

// TestDestroyBoundToItsServer: a destroy deletes only the provider server
// it was asked (and approved) for, even when WeManageIt's record is pointed
// at another server carrying copied tags.
func TestDestroyBoundToItsServer(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("bind-1")
	_, installation, _ := c.m.settings(c.ctx)
	victim := c.fake.add(Hetzner, "victim", map[string]string{tagInstall: installation, tagServer: s.ID})
	o := c.destroy(s)
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_servers SET external_id=$2 WHERE id::text=$1`, s.ID, itoa(int(victim))); err != nil {
		t.Fatal(err)
	}
	c.m.execute(c.ctx)
	if c.fake.callCount("DELETE ") != 0 || c.fake.get(Hetzner, victim) == nil {
		t.Fatal("another server was deleted")
	}
	if got := c.op(o.ID); got.State != "failed" {
		t.Fatal(got.State)
	}
}

// TestCopiedTagsNeverBind: while a create's answer is lost, someone with
// access to the provider's console copies its tags (and name) onto a
// server that already existed. Neither the executor's lookup nor the
// periodic read binds it, so it can never be destroyed through WeManageIt.
func TestCopiedTagsNeverBind(t *testing.T) {
	c := newChanges(t, false)
	_, installation, _ := c.m.settings(c.ctx)
	c.fake.createMode = "fail"
	_, o := c.create("copy-1", "cx22")
	c.m.execute(c.ctx)
	if c.op(o.ID).State != "sent" {
		t.Fatal(c.op(o.ID).State)
	}
	old := c.fake.add(Hetzner, "copy-1", map[string]string{tagInstall: installation, tagServer: o.ServerID, tagOp: o.ID})
	c.fake.get(Hetzner, old).Created = c.now.Add(-30 * 24 * time.Hour)
	c.m.execute(c.ctx)
	c.sync(c.conn.ID)
	if got := c.serverOf(o); got.ExternalID != "" || c.op(o.ID).State != "sent" {
		t.Fatalf("a server tagged by hand was bound: %+v", got)
	}
	c.advance(16 * time.Minute)
	c.m.execute(c.ctx)
	c.sync(c.conn.ID)
	if got := c.serverOf(o); got.ExternalID != "" || got.State != "lost" {
		t.Fatalf("a server tagged by hand was adopted: %+v", got)
	}
	var id, kind string
	_ = c.m.DB.QueryRow(c.ctx, `SELECT id::text,origin FROM cloud_servers WHERE external_id=$1`, itoa(int(old))).Scan(&id, &kind)
	if kind != "found" {
		t.Fatal("the copied server is not kept as found:", kind)
	}
	c.fake.createMode = ""
	if code, _ := c.call("user", "POST", "/api/cloud/servers/"+id+"/destroy", DestroyInput{Confirm: "copy-1"}); code != 409 {
		t.Fatal("the copied server was accepted for destroy:", code)
	}
	if c.fake.callCount("DELETE ") != 0 {
		t.Fatal("a DELETE was sent")
	}
}

// TestApprovalBoundToItsChange: an answer counts only from the approval
// opened for that change, and a closed change never changes again.
func TestApprovalBoundToItsChange(t *testing.T) {
	c := newChanges(t, true)
	_, o := c.create("bound-1", "cx22")
	for _, a := range []approvals.Approval{
		{RunID: o.ID, Kind: ApprovalKind, State: "approved", Responder: "lee"},
		{ID: platform.ID(), RunID: o.ID, Kind: ApprovalKind, State: "approved", Responder: "lee"},
	} {
		c.m.ApprovalResolved(c.ctx, a)
		if c.op(o.ID).State != "approval" {
			t.Fatal("another approval's answer queued the change")
		}
	}
	code, body := c.call("user", "POST", "/api/cloud/operations/"+o.ID+"/cancel", nil)
	c.decode(code, 200, body, nil)
	c.approve(o, "approved")
	var row opRow
	row.id, row.server, row.kind, row.request = o.ID, o.ServerID, "create", map[string]string{"name": "bound-1"}
	c.m.finish(c.ctx, row, "done", "booting", "", "")
	var audits int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'cloud.server.create.%'`).Scan(&audits)
	if got := c.op(o.ID); got.State != "cancelled" || audits != 0 || c.serverOf(o).State != "failed" {
		t.Fatal("a cancelled change moved on:", got.State, audits, c.serverOf(o).State)
	}
}

// TestEchoedKeyStaysOut: a provider that repeats the request, user data and
// enrolment key included, in its refusal never puts the key in the
// change's record, the audit or an alert; the key is revoked.
func TestEchoedKeyStaysOut(t *testing.T) {
	c := newChanges(t, false)
	c.fake.createMode = "echo"
	_, o := c.create("echo-1", "cx22")
	c.m.execute(c.ctx)
	if got := c.op(o.ID); got.State != "failed" || len(c.revoked) != 1 {
		t.Fatalf("%+v %v", got, c.revoked)
	}
	for _, k := range c.keys {
		c.noSecret(k, k[:12])
		var n int
		_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM cloud_operations x WHERE x::text LIKE '%' || $1 || '%'`, k[:12]).Scan(&n)
		if n > 0 {
			t.Fatal("the key is in the change's record")
		}
		for _, e := range c.raised {
			if strings.Contains(e.Message+e.Title, k[:12]) {
				t.Fatal("the key is in an alert")
			}
		}
	}
}

// TestStaleCatalogRefuses: a price read more than a day ago is not used.
func TestStaleCatalogRefuses(t *testing.T) {
	c := newChanges(t, false)
	c.advance(25 * time.Hour)
	if code, _ := c.create("stale-1", "cx22"); code != 409 {
		t.Fatal("a create priced from a stale catalog was accepted:", code)
	}
	if err := c.m.syncConnection(c.ctx, c.conn.ID, true); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.create("stale-1", "cx22"); code != 202 {
		t.Fatal("a fresh catalog was refused:", code)
	}
}

// TestLinkNeedsTheKey: a Server someone else adds with a new server's name
// while it boots is not taken for it; only the agent that enrolled with
// the server's own key is.
func TestLinkNeedsTheKey(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("link-1")
	other := platform.ID()
	_, _ = c.m.DB.Exec(c.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'link-1','agent://other')`, other)
	c.sync(c.conn.ID)
	if got := c.serverOf(Operation{ServerID: s.ID}); got.EnvironmentID != "" || got.State != "booting" {
		t.Fatal("linked to a Server its key did not enrol:", got.EnvironmentID, got.State)
	}
	_, _ = c.m.DB.Exec(c.ctx, `DELETE FROM environments WHERE id=$1`, other)
	c.enrol(s)
	c.sync(c.conn.ID)
	if got := c.serverOf(Operation{ServerID: s.ID}); got.EnvironmentID == "" || got.State != "enrolled" {
		t.Fatal("not linked after enrolling:", got.State)
	}
}

// TestCalendarWhenRun: a freeze that begins while a change waits for its
// approval stops it when it runs; nothing is sent.
func TestCalendarWhenRun(t *testing.T) {
	c := newChanges(t, true)
	_, o := c.create("cal-1", "cx22")
	c.gate = errors.New("A change freeze is on")
	c.approve(o, "approved")
	c.m.execute(c.ctx)
	if c.fake.callCount("POST ") != 0 {
		t.Fatal("a create ran in a freeze")
	}
	if got := c.op(o.ID); got.State != "failed" || !strings.Contains(got.Message, "calendar") {
		t.Fatalf("%+v", got)
	}
	c.gate = nil
	_, o = c.create("cal-2", "cx22")
	c.approve(o, "approved")
	c.m.execute(c.ctx)
	s := c.serverOf(c.op(o.ID))
	d := c.destroy(s)
	c.gate = errors.New("A change freeze is on")
	c.approve(d, "approved")
	c.m.execute(c.ctx)
	if c.fake.callCount("DELETE ") != 0 || c.op(d.ID).State != "failed" {
		t.Fatal("a destroy ran in a freeze")
	}
}
