package cloud

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// changes sets the fixture up for creates: the Hetzner connection allows
// changes with rails, its catalog is read, approvals are off unless asked,
// and the hooks record what they are given.
type changes struct {
	*fixtureT
	conn      Connection
	mu        sync.Mutex
	keys      map[string]string
	revoked   []string
	approvals []approvals.Request
	gate      error
	gated     []bool
	// used are the onboarding keys an agent enrolled with.
	used map[string]bool
}

// enrol is the new server's agent enrolling with its key, under its name.
func (c *changes) enrol(s Server) {
	c.t.Helper()
	var key string
	_ = c.m.DB.QueryRow(c.ctx, `SELECT key_id FROM cloud_servers WHERE id::text=$1`, s.ID).Scan(&key)
	c.mu.Lock()
	c.used[key] = true
	c.mu.Unlock()
	if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'agent://x')`, platform.ID(), s.Name); err != nil {
		c.t.Fatal(err)
	}
}

func newChanges(t *testing.T, approve bool) *changes {
	f := newTest(t)
	c := &changes{fixtureT: f, keys: map[string]string{}, used: map[string]bool{}}
	f.m.KeyUsed = func(_ context.Context, id string) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.used[id]
	}
	c.conn = f.connect(Hetzner, true)
	f.sync(c.conn.ID)
	f.rights[ProvisionRight], f.rights[DestroyRight] = true, true
	s, _, _ := f.m.settings(f.ctx)
	s.ApproveCreate, s.ApproveDestroy, s.ApproveChange = approve, approve, approve
	code, body := f.call("admin", "PUT", "/api/cloud/settings", s)
	f.decode(code, 200, body, nil)
	f.m.Install = func(_ context.Context, keyName, serverName string, ttl time.Duration, auto bool) (MachineInstall, error) {
		if ttl != 20*time.Minute || !auto || !strings.HasPrefix(keyName, "Cloud: ") {
			t.Errorf("install %q %q %v %v", keyName, serverName, ttl, auto)
		}
		id := platform.ID()
		tok := "onboard_" + strings.ReplaceAll(platform.ID(), "-", "")
		c.mu.Lock()
		c.keys[id] = tok
		c.mu.Unlock()
		return MachineInstall{KeyID: id, Token: tok, Core: "https://core.example.org", ExpiresAt: f.m.now().Add(ttl)}, nil
	}
	f.m.RevokeKey = func(_ context.Context, id string) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.revoked = append(c.revoked, id)
		return nil
	}
	f.m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.approvals = append(c.approvals, q)
		return approvals.Approval{ID: platform.ID(), RunID: q.RunID, Kind: q.Kind}, nil
	}
	f.m.ChangeGate = func(_ context.Context, _ platform.User, kind, _ string, _ []string, automatic bool) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.gated = append(c.gated, automatic)
		return c.gate
	}
	return c
}

func (c *changes) create(name, typ string) (int, Operation) {
	c.t.Helper()
	var o Operation
	code, body := c.call("user", "POST", "/api/cloud/servers", CreateInput{Connection: c.conn.ID, Name: name, Type: typ, Location: "nbg1", Image: "ubuntu-24.04"})
	if code == 202 {
		c.decode(code, 202, body, &o)
	}
	return code, o
}

func (c *changes) op(id string) Operation {
	c.t.Helper()
	o, err := c.m.operation(c.ctx, id)
	if err != nil {
		c.t.Fatal(err)
	}
	return o
}

func (c *changes) serverOf(o Operation) Server {
	c.t.Helper()
	s, err := c.m.server(c.ctx, o.ServerID)
	if err != nil {
		c.t.Fatal(err)
	}
	return s
}

// TestCreateOnce creates a server: the create carries WeManageIt's tags and
// the enrolment user data, is sent once, and the server is recorded.
func TestCreateOnce(t *testing.T) {
	c := newChanges(t, false)
	code, o := c.create("web-7", "cx22")
	if code != 202 || o.State != "queued" {
		t.Fatal("create:", code, o.State)
	}
	c.m.execute(c.ctx)
	c.m.execute(c.ctx)
	if n := c.fake.callCount("POST /hetzner/v1/servers"); n != 1 {
		t.Fatal("creates sent:", n)
	}
	o = c.op(o.ID)
	s := c.serverOf(o)
	if o.State != "done" || s.State != "booting" || s.Kind != "managed" || s.ExternalID == "" || s.Monthly != "3.79" {
		t.Fatalf("after create: %+v %+v", o, s)
	}
	_, installation, _ := c.m.settings(c.ctx)
	x := c.fake.servers[Hetzner][mustInt(t, s.ExternalID)]
	if x.Labels[tagInstall] != installation || x.Labels[tagServer] != s.ID || x.Labels[tagOp] != o.ID {
		t.Fatal("tags:", x.Labels)
	}
	if !strings.HasPrefix(x.UserData, "#cloud-config\n") || !strings.Contains(x.UserData, "/agent/v1/install.sh") || !strings.Contains(x.UserData, "--name ''web-7''") {
		t.Fatal("user data:", x.UserData)
	}
	// Asked when the change is requested and again when it runs.
	if len(c.gated) != 2 || c.gated[0] || c.gated[1] {
		t.Fatal("the change calendar was not asked as a manual change:", c.gated)
	}
	// Linking: the agent enrols under the server's name.
	c.enrol(s)
	c.sync(c.conn.ID)
	if s = c.serverOf(o); s.State != "enrolled" || s.EnvironmentName != "web-7" {
		t.Fatal("not linked:", s.State, s.EnvironmentName)
	}
}

func mustInt(t *testing.T, s string) int64 {
	t.Helper()
	var n int64
	for _, r := range s {
		if r < '0' || r > '9' {
			t.Fatal("not a number:", s)
		}
		n = n*10 + int64(r-'0')
	}
	return n
}

// TestLostAnswerNeverCreatesTwice loses the provider's answer to a create:
// the server is found again by its wmi-op tag, and the create is never
// sent again, however often the executor runs.
func TestLostAnswerNeverCreatesTwice(t *testing.T) {
	c := newChanges(t, false)
	c.fake.createMode = "drop"
	_, o := c.create("web-8", "cx22")
	for i := 0; i < 3; i++ {
		c.m.execute(c.ctx)
	}
	if n := c.fake.callCount("POST /hetzner/v1/servers"); n != 1 {
		t.Fatal("creates sent:", n)
	}
	if c.fake.count(Hetzner) != 1 {
		t.Fatal("servers at the provider:", c.fake.count(Hetzner))
	}
	if o = c.op(o.ID); o.State != "done" || !strings.Contains(o.Answer, "by its tag") || c.serverOf(o).ExternalID == "" {
		t.Fatalf("not recovered: %+v", o)
	}
}

// TestCrashRecoveredByTag recovers from a crash (or a leader handover)
// between the provider creating the server and Core recording it: the
// operation is left as sending, the server exists with its tags, and the
// next leader finds it by tag without sending anything.
func TestCrashRecoveredByTag(t *testing.T) {
	c := newChanges(t, false)
	_, o := c.create("web-9", "cx22")
	_, installation, _ := c.m.settings(c.ctx)
	// The crash: the request went out and the provider created the server,
	// but Core recorded nothing after marking the operation as sending.
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_operations SET state='sending',sent_at=$2 WHERE id::text=$1`, o.ID, c.now); err != nil {
		t.Fatal(err)
	}
	c.fake.add(Hetzner, "web-9", map[string]string{tagInstall: installation, tagServer: o.ServerID, tagOp: o.ID})
	// A new leader starts.
	m2, err := New(c.ctx, c.m.DB, c.m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	m2.Client, m2.Now, m2.Raise, m2.Install = c.m.Client, c.m.Now, c.m.Raise, c.m.Install
	m2.execute(c.ctx)
	if n := c.fake.callCount("POST "); n != 0 {
		t.Fatal("the new leader sent a create:", n)
	}
	if o = c.op(o.ID); o.State != "done" || c.serverOf(o).Kind != "managed" {
		t.Fatalf("not recovered: %+v", o)
	}
}

// TestUnknownOutcome gives up looking after the recovery window: the
// operation is unknown, the record counts against the rails, an alert is
// raised, and nothing is created again. When the server turns up later
// with its tags, the periodic read adopts it.
func TestUnknownOutcome(t *testing.T) {
	c := newChanges(t, false)
	c.fake.createMode = "fail"
	_, o := c.create("web-10", "cx22")
	c.m.execute(c.ctx)
	if o = c.op(o.ID); o.State != "sent" {
		t.Fatal("state after a 503:", o.State)
	}
	c.advance(16 * time.Minute)
	c.m.execute(c.ctx)
	o = c.op(o.ID)
	s := c.serverOf(o)
	if o.State != "unknown" || s.State != "lost" || len(c.raised) == 0 || c.raised[len(c.raised)-1].Level != "critical" {
		t.Fatalf("after the window: %s %s %v", o.State, s.State, c.raised)
	}
	if n := c.fake.callCount("POST /hetzner/v1/servers"); n != 1 {
		t.Fatal("creates sent:", n)
	}
	if len(c.revoked) != 1 {
		t.Fatal("the enrolment key was not revoked")
	}
	// It still counts: three rails' worth of servers allows two more.
	count, _, _ := usage(c.ctx, c.m.DB, c.conn.ID, "")
	if count != 1 {
		t.Fatal("a lost server does not count:", count)
	}
	// It turns up after all.
	_, installation, _ := c.m.settings(c.ctx)
	c.fake.add(Hetzner, "web-10", map[string]string{tagInstall: installation, tagServer: o.ServerID, tagOp: o.ID})
	c.sync(c.conn.ID)
	if s = c.serverOf(o); s.Kind != "managed" || s.State != "booting" {
		t.Fatal("not adopted by its tags:", s.Kind, s.State)
	}
}

// TestOneLeaderActs runs two executors at once on one queued create: only
// one claims it, and the provider sees one request.
func TestOneLeaderActs(t *testing.T) {
	c := newChanges(t, false)
	_, o := c.create("web-11", "cx22")
	m2, err := New(c.ctx, c.m.DB, c.m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	m2.Client, m2.Now, m2.Install, m2.RevokeKey = c.m.Client, c.m.Now, c.m.Install, c.m.RevokeKey
	var wg sync.WaitGroup
	for _, m := range []*Module{c.m, m2} {
		wg.Add(1)
		go func(m *Module) { defer wg.Done(); m.execute(c.ctx) }(m)
	}
	wg.Wait()
	if n := c.fake.callCount("POST /hetzner/v1/servers"); n != 1 || c.op(o.ID).State != "done" {
		t.Fatal("creates sent:", n)
	}
}

// TestRails refuses what the rails do not allow, at request time and again
// when the change runs.
func TestRails(t *testing.T) {
	c := newChanges(t, false)
	if code, _ := c.create("big", "ccx63"); code != 409 {
		t.Fatal("a size beyond the rails was accepted:", code)
	}
	if code, _ := c.create("x1", "nope"); code != 409 {
		t.Fatal("a type with no known price was accepted:", code)
	}
	// Monthly: 30 allows seven cx32 (6.80) by cost, but three by count.
	for i, want := range []int{202, 202, 202, 409} {
		if code, _ := c.create("cx-"+string(rune('a'+i)), "cx32"); code != want {
			t.Fatalf("create %d: %d, want %d", i, code, want)
		}
	}
	// Lower the monthly rail below what is already queued: the queued
	// changes are refused when they run, and nothing is sent.
	conn, _ := c.m.connection(c.ctx, c.conn.ID)
	in := ConnectionInput{Name: conn.Name, Sync: true, Actions: true, Destroy: true, MaxServers: 3, MaxVCPUs: 4, MaxMemoryGB: 8, MaxMonthly: "10", Revision: conn.Revision}
	code, body := c.call("admin", "PUT", "/api/cloud/providers/"+c.conn.ID, in)
	c.decode(code, 200, body, nil)
	c.m.execute(c.ctx)
	if n := c.fake.callCount("POST /hetzner/v1/servers"); n != 1 {
		t.Fatal("creates sent past the monthly rail:", n)
	}
	var failed int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM cloud_operations WHERE state='failed' AND message LIKE '%nothing was sent%'`).Scan(&failed)
	if failed != 2 {
		t.Fatal("refused when run:", failed)
	}
}

// TestOffByDefault: a connection without changes, a person without the
// right, the kill switch, and the change calendar all refuse a create;
// destroy needs its own separated right even for administrators.
func TestOffByDefault(t *testing.T) {
	c := newChanges(t, false)
	ro := c.connect(DigitalOcean, false)
	if code, _ := c.call("user", "POST", "/api/cloud/servers", CreateInput{Connection: ro.ID, Name: "d1", Type: "s-1vcpu-1gb", Location: "fra1", Image: "ubuntu-24-04-x64"}); code != 409 {
		t.Fatal("a read-only connection created:", code)
	}
	c.rights[ProvisionRight] = false
	if code, _ := c.create("w1", "cx22"); code != 403 {
		t.Fatal("a person without the right created:", code)
	}
	c.rights[ProvisionRight] = true
	c.gate = errors.New("A change freeze is on")
	if code, _ := c.create("w1", "cx22"); code != 409 {
		t.Fatal("a freeze did not stop a create:", code)
	}
	c.gate = nil
	_, o := c.create("w1", "cx22")
	// The kill switch goes on after the request: the queued create waits.
	s, _, _ := c.m.settings(c.ctx)
	s.Paused = true
	code, body := c.call("admin", "PUT", "/api/cloud/settings", s)
	c.decode(code, 200, body, nil)
	c.m.execute(c.ctx)
	if c.fake.callCount("POST ") != 0 || c.op(o.ID).State != "queued" {
		t.Fatal("a create ran with the kill switch on")
	}
	if code, _ := c.create("w2", "cx22"); code != 409 {
		t.Fatal("a create was accepted with the kill switch on:", code)
	}
	c.rights[DestroyRight] = false
	if code, body := c.call("admin", "POST", "/api/cloud/servers/"+o.ServerID+"/destroy", DestroyInput{Confirm: "w1"}); code != 403 {
		t.Fatal("an administrator without the destroy right destroyed:", code, string(body))
	}
}

// managed creates and records one server.
func (c *changes) managed(name string) Server {
	c.t.Helper()
	_, o := c.create(name, "cx22")
	c.m.execute(c.ctx)
	s := c.serverOf(c.op(o.ID))
	if s.Kind != "managed" {
		c.t.Fatal("not managed:", s.Kind)
	}
	return s
}

// TestDestroyOwnership destroys only a server WeManageIt created whose
// provider tags agree with its record: never another server, a protected
// one, one with volumes, or one whose tags changed.
func TestDestroyOwnership(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("app-1")
	destroy := func(id, confirm string) int {
		code, _ := c.call("user", "POST", "/api/cloud/servers/"+id+"/destroy", DestroyInput{Confirm: confirm})
		return code
	}
	// Servers found in the account are never destroyed.
	_, installation, _ := c.m.settings(c.ctx)
	c.fake.add(Hetzner, "theirs", nil)
	c.fake.add(Hetzner, "orphan", map[string]string{tagInstall: installation, tagServer: s.ID})
	c.sync(c.conn.ID)
	for _, name := range []string{"theirs", "orphan"} {
		var id string
		_ = c.m.DB.QueryRow(c.ctx, `SELECT id::text FROM cloud_servers WHERE name=$1`, name).Scan(&id)
		if code := destroy(id, name); code != 409 {
			t.Fatalf("%s was accepted for destroy: %d", name, code)
		}
	}
	if code := destroy(s.ID, "app-2"); code != 400 {
		t.Fatal("a wrong name confirmed a destroy:", code)
	}
	// Tags changed at the provider: refused before anything is sent.
	x := c.fake.get(Hetzner, mustInt(t, s.ExternalID))
	x.Labels[tagServer] = platform.ID()
	if code := destroy(s.ID, "app-1"); code != 409 {
		t.Fatal("a server whose tags disagree was accepted:", code)
	}
	x.Labels[tagServer] = s.ID
	// Provider protection and volumes.
	x.Protected = true
	if code := destroy(s.ID, "app-1"); code != 409 {
		t.Fatal("a protected server was accepted:", code)
	}
	x.Protected, x.Volumes = false, 1
	if code := destroy(s.ID, "app-1"); code != 409 {
		t.Fatal("a server with volumes was accepted:", code)
	}
	x.Volumes = 0
	// Accepted, then the tags change before it runs: nothing is deleted.
	if code := destroy(s.ID, "app-1"); code != 202 {
		t.Fatal("destroy:", code)
	}
	x.Labels[tagInstall] = "someone-else"
	c.m.execute(c.ctx)
	if c.fake.callCount("DELETE ") != 0 || c.fake.get(Hetzner, x.ID) == nil {
		t.Fatal("a server whose tags changed was deleted")
	}
	if last := c.raised[len(c.raised)-1]; last.Level != "critical" {
		t.Fatal("no critical alert:", last)
	}
	if got := c.serverOf(Operation{ServerID: s.ID}); got.Kind != "unknown" {
		t.Fatal("the server is still treated as WeManageIt's:", got.Kind)
	}
}

// TestDestroy destroys a managed server with its name typed, once, and
// keeps destroys under the hourly cap.
func TestDestroy(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("app-3")
	c.stepUp = false
	if code, _ := c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/destroy", DestroyInput{Confirm: "app-3"}); code != 403 {
		t.Fatal("a destroy went without a recent sign-in:", code)
	}
	c.stepUp = true
	code, body := c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/destroy", DestroyInput{Confirm: "app-3"})
	var o Operation
	c.decode(code, 202, body, &o)
	if code, _ := c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/destroy", DestroyInput{Confirm: "app-3"}); code != 409 {
		t.Fatal("a second destroy of the same server was accepted:", code)
	}
	c.m.execute(c.ctx)
	if c.fake.callCount("DELETE ") != 1 || c.fake.count(Hetzner) != 0 || c.op(o.ID).State != "done" {
		t.Fatal("not destroyed")
	}
	c.sync(c.conn.ID)
	if got := c.serverOf(o); got.State != "destroyed" {
		t.Fatal("state:", got.State)
	}
	var audits int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM audit WHERE action='cloud.server.destroy.done' AND details->>'provider' LIKE 'Deleted server%'`).Scan(&audits)
	if audits != 1 {
		t.Fatal("the destroy and the provider's answer were not audited")
	}
	// The cap: five destroys an hour per connection.
	for i := 0; i < destroyCap; i++ {
		_, _ = c.m.DB.Exec(c.ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,state,created_at) VALUES($1,$2,$3,'destroy','done',$4)`, platform.ID(), c.conn.ID, s.ID, c.now)
	}
	s2 := c.managed("app-4")
	if code, _ := c.call("user", "POST", "/api/cloud/servers/"+s2.ID+"/destroy", DestroyInput{Confirm: "app-4"}); code != 429 {
		t.Fatal("the hourly destroy cap was passed:", code)
	}
}

// TestApprovals sends creates and destroys to Approvals when the settings
// ask, runs them only once approved, and closes rejected ones.
func TestApprovals(t *testing.T) {
	c := newChanges(t, true)
	_, o := c.create("ap-1", "cx22")
	if o.State != "approval" || len(c.approvals) != 1 || c.approvals[0].Kind != ApprovalKind || !c.approvals[0].DisallowSelf || !c.approvals[0].RequireAuth {
		t.Fatalf("approval: %+v %+v", o, c.approvals)
	}
	c.m.execute(c.ctx)
	if c.fake.callCount("POST ") != 0 {
		t.Fatal("a create ran before approval")
	}
	c.approve(o, "approved")
	c.m.execute(c.ctx)
	if c.op(o.ID).State != "done" {
		t.Fatal("not run after approval")
	}
	_, o2 := c.create("ap-2", "cx22")
	c.approve(o2, "rejected")
	if c.op(o2.ID).State != "rejected" || c.serverOf(o2).State != "failed" {
		t.Fatal("rejection not recorded")
	}
	if ok, _ := c.m.ApprovalPermit(c.ctx, approvals.Approval{}, platform.User{Role: "operator"}); ok {
		t.Fatal("a non-administrator may answer")
	}
}

// TestSecretsStayOut keeps the enrolment key out of everything but the
// user data: not in tags, records, audit entries, alerts or logs, and the
// provider token out as well.
func TestSecretsStayOut(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	c := newChanges(t, false)
	c.fake.createMode = "refuse"
	_, failed := c.create("sec-1", "cx22")
	c.m.execute(c.ctx)
	c.fake.createMode = ""
	_, o := c.create("sec-2", "cx22")
	c.m.execute(c.ctx)
	s := c.serverOf(c.op(o.ID))
	var secrets []string
	for _, k := range c.keys {
		secrets = append(secrets, k)
	}
	secrets = append(secrets, testToken)
	c.noSecret(secrets...)
	x := c.fake.get(Hetzner, mustInt(t, s.ExternalID))
	for _, k := range c.keys {
		for tk, tv := range x.Labels {
			if strings.Contains(tk+tv, k) {
				t.Fatal("a key is in the provider tags")
			}
		}
		if strings.Contains(logs.String(), k) {
			t.Fatal("a key is in the logs")
		}
		for _, e := range c.raised {
			if strings.Contains(e.Message+e.Title, k) {
				t.Fatal("a key is in an alert")
			}
		}
	}
	if strings.Contains(logs.String(), testToken) {
		t.Fatal("the token is in the logs")
	}
	if c.op(failed.ID).State != "failed" || len(c.revoked) != 1 {
		t.Fatal("a refused create kept its key:", c.op(failed.ID).State, c.revoked)
	}
	// The user data holds the one key and no other secret.
	if strings.Contains(x.UserData, testToken) || strings.Count(x.UserData, "onboard_") != 1 {
		t.Fatal("user data:", x.UserData)
	}
}

// TestEnrolmentDeadline gives up on a server that did not enrol in time:
// its key is revoked and an alert raised; the server is left alone.
func TestEnrolmentDeadline(t *testing.T) {
	c := newChanges(t, false)
	s := c.managed("late-1")
	c.advance(21 * time.Minute)
	c.m.execute(c.ctx)
	if got := c.serverOf(Operation{ServerID: s.ID}); got.State != "enrol_failed" {
		t.Fatal("state:", got.State)
	}
	if len(c.revoked) != 1 || c.fake.callCount("DELETE ") != 0 {
		t.Fatal("key not revoked, or the server was destroyed")
	}
}

// TestUserData builds the cloud-config: the key written to a root-only
// file, Core's authority pinned when given, and anything odd refused.
func TestUserData(t *testing.T) {
	in := MachineInstall{Token: "abcdefghijklmnopqrstuvwxyz012345", Core: "https://core.example.org", CASHA256: strings.Repeat("a", 64)}
	ud, err := userData(in, "web-1", nil)
	if err != nil || !strings.Contains(ud, "permissions: '0600'") || !strings.Contains(ud, "--ca-sha256 "+in.CASHA256) || strings.Count(ud, in.Token) != 1 {
		t.Fatal(ud, err)
	}
	for _, bad := range []MachineInstall{
		{Token: in.Token, Core: "http://core.example.org"},
		{Token: in.Token, Core: "https://core.example.org/'; rm -rf /"},
		{Token: "short", Core: in.Core},
		{Token: in.Token, Core: in.Core, CASHA256: "xyz"},
	} {
		if _, err := userData(bad, "web-1", nil); err == nil {
			t.Fatal("accepted:", bad.Core, bad.CASHA256)
		}
	}
	if _, err := userData(in, "Web_1", nil); err == nil {
		t.Fatal("a name that is not a host name was accepted")
	}
}
