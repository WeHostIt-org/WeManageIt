package cloud

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// round is one round of the active Core, after a minute and with the
// provider's resources read again.
func (c *changes) turn(d time.Duration) {
	c.t.Helper()
	c.advance(d)
	_, _ = c.m.DB.Exec(c.ctx, `UPDATE cloud_providers SET resources_at=NULL`)
	c.sync(c.conn.ID)
	c.m.afterSync(c.ctx)
}

func (c *changes) answer(state string) {
	c.t.Helper()
	c.mu.Lock()
	q := c.approvals[len(c.approvals)-1]
	c.mu.Unlock()
	var id string
	_ = c.m.DB.QueryRow(c.ctx, `SELECT approval_id FROM cloud_operations WHERE id::text=$1 UNION ALL SELECT approval_id FROM cloud_resource_operations WHERE id::text=$1`, q.RunID).Scan(&id)
	c.m.ApprovalResolved(c.ctx, approvals.Approval{ID: id, Kind: ApprovalKind, RunID: q.RunID, State: state, Responder: "lee"})
}

// up creates a server and enrols it.
func (c *changes) up(in CreateInput) Server {
	c.t.Helper()
	var o Operation
	in.Connection, in.Location, in.Image = c.conn.ID, "nbg1", "ubuntu-24.04"
	in.Type = firstNonEmpty(in.Type, "cx22")
	code, body := c.call("admin", "POST", "/api/cloud/servers", in)
	c.decode(code, 202, body, &o)
	c.m.execute(c.ctx)
	c.enrol(c.serverOf(o))
	c.fake.mu.Lock()
	for _, x := range c.fake.servers[Hetzner] {
		x.Status = "running"
	}
	c.fake.mu.Unlock()
	c.sync(c.conn.ID)
	s := c.serverOf(o)
	if s.State != "enrolled" {
		c.t.Fatalf("not enrolled: %+v", s)
	}
	return s
}

func (c *changes) list(kind string) []ResourceView {
	c.t.Helper()
	var out struct {
		Resources []ResourceView `json:"resources"`
	}
	code, body := c.call("admin", "GET", "/api/cloud/resources?kind="+kind, nil)
	c.decode(code, 200, body, &out)
	return out.Resources
}

// TestResources adds and deletes an account's other resources: a create is
// sent once and never again after a lost answer; a delete always waits for
// an approval, needs the Destroy right and the typed name, and is refused
// when the resource came into use since.
func TestResources(t *testing.T) {
	c := newChanges(t, false)
	add := func(role string, in ResourceInput, want int) ResourceOperation {
		t.Helper()
		in.Connection = c.conn.ID
		var o ResourceOperation
		code, body := c.call(role, "POST", "/api/cloud/resources", in)
		if want != 202 {
			c.decode(code, want, body, nil)
			return o
		}
		c.decode(code, 202, body, &o)
		return o
	}
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA kim@laptop"
	add("admin", ResourceInput{Kind: "ssh-key", Name: "kim", PublicKey: "-----BEGIN OPENSSH PRIVATE KEY-----"}, 400)
	add("admin", ResourceInput{Kind: "network", Name: "lan", Range: "8.8.0.0/16"}, 400)
	add("admin", ResourceInput{Kind: "ip", Name: "one"}, 400)
	c.rights[ProvisionRight] = false
	add("user", ResourceInput{Kind: "ssh-key", Name: "kim", PublicKey: key}, 403)
	c.rights[ProvisionRight] = true
	add("user", ResourceInput{Kind: "ssh-key", Name: "kim", PublicKey: key}, 202)
	add("user", ResourceInput{Kind: "network", Name: "lan", Range: "10.0.0.0/16"}, 202)
	c.turn(time.Minute)
	keys := c.list("ssh-key")
	if len(keys) != 1 || keys[0].Origin != "created" || len(c.list("network")) != 1 {
		t.Fatalf("not created: %+v", keys)
	}
	if b := c.fake.of(Hetzner, "ssh-key")[0].Body["public_key"].(string); strings.Contains(b, "laptop") {
		t.Fatal("the key's comment was sent:", b)
	}
	// A lost answer: found by its name, sent once.
	c.fake.thingMode = "drop"
	add("user", ResourceInput{Kind: "volume", Name: "data", Location: "nbg1", SizeGB: 100}, 202)
	c.turn(time.Minute)
	c.fake.thingMode = ""
	c.turn(time.Minute)
	vol := c.list("volume")
	if len(vol) != 1 || vol[0].Origin != "created" || vol[0].Monthly != "4.40" || c.fake.callCount("POST /hetzner/v1/volumes") != 1 {
		t.Fatalf("after a lost answer: %+v, sent %d", vol, c.fake.callCount("POST /hetzner/v1/volumes"))
	}
	// It counts in the rail: 30 less 4.40 leaves too little for 600 GB.
	add("user", ResourceInput{Kind: "volume", Name: "big", Location: "nbg1", SizeGB: 600}, 409)
	// Deleting one.
	del := func(role string, x ResourceView, confirm string, want int) {
		t.Helper()
		code, body := c.call(role, "POST", "/api/cloud/resources/"+x.ID+"/delete", map[string]string{"confirm": confirm})
		c.decode(code, want, body, nil)
	}
	del("admin", vol[0], "wrong", 400)
	c.rights[DestroyRight] = false
	del("user", vol[0], "data", 403)
	c.rights[DestroyRight] = true
	del("admin", vol[0], "data", 202)
	del("admin", vol[0], "data", 409)
	c.turn(time.Minute)
	if len(c.fake.of(Hetzner, "volume")) != 1 {
		t.Fatal("deleted without an approval, though settings ask for none")
	}
	// It came into use while the approval waited.
	c.fake.of(Hetzner, "volume")[0].Server = "77"
	c.answer("approved")
	c.advance(time.Minute)
	c.m.executeResources(c.ctx)
	var o []ResourceOperation
	code, body := c.call("admin", "GET", "/api/cloud/resource-operations", nil)
	c.decode(code, 200, body, &o)
	if len(c.fake.of(Hetzner, "volume")) != 1 || o[0].State != "failed" || !strings.Contains(o[0].Message, "in use") {
		t.Fatalf("a volume in use was deleted: %+v", o[0])
	}
	c.fake.of(Hetzner, "volume")[0].Server = ""
	c.turn(time.Minute)
	del("admin", c.list("volume")[0], "data", 202)
	c.answer("approved")
	c.turn(time.Minute)
	if len(c.fake.of(Hetzner, "volume")) != 0 || len(c.list("volume")) != 0 {
		t.Fatal("not deleted")
	}
	// A person who is not an administrator sees only what belongs to the
	// Servers they may read.
	c.rights[ReadRight] = true
	var seen struct {
		Resources  []ResourceView `json:"resources"`
		Restricted bool           `json:"restricted"`
	}
	code, body = c.call("user", "GET", "/api/cloud/resources", nil)
	c.decode(code, 200, body, &seen)
	if len(seen.Resources) != 0 || !seen.Restricted {
		t.Fatalf("a reader sees the account: %+v", seen)
	}
	c.noSecret(testToken)
}

// TestFirewallTemplates: a template becomes one firewall per version at
// the provider, covers new servers from their first boot, and one of the
// same name that WeManageIt did not make is never used.
func TestFirewallTemplates(t *testing.T) {
	c := newChanges(t, false)
	var tpl FirewallTemplate
	in := TemplateInput{Name: "Game Nodes", Rules: []FirewallRule{{Protocol: "tcp", Ports: "2022"}, {Protocol: "udp", Ports: "27000-27100", Sources: []string{"203.0.113.9/24", "2001:db8::1"}}}}
	for _, bad := range []TemplateInput{{Name: "x"}, {Name: "x", Rules: []FirewallRule{{Protocol: "tcp", Ports: "70000"}}}, {Name: "x", Rules: []FirewallRule{{Protocol: "tcp", Ports: "1", Sources: []string{"example.org"}}}}, {Name: "x", Rules: []FirewallRule{{Protocol: "gre"}}}} {
		if code, _ := c.call("admin", "POST", "/api/cloud/firewall-templates", bad); code != 400 {
			t.Fatalf("accepted %+v: %d", bad, code)
		}
	}
	if code, _ := c.call("user", "POST", "/api/cloud/firewall-templates", in); code != 403 {
		t.Fatal("a person who is not an administrator added a template")
	}
	code, body := c.call("admin", "POST", "/api/cloud/firewall-templates", in)
	c.decode(code, 201, body, &tpl)
	if got := tpl.Rules[1].Sources; got[0] != "203.0.113.0/24" || got[1] != "2001:db8::1/128" {
		t.Fatal("sources:", got)
	}
	s := c.up(CreateInput{Name: "node-1", Extras: Extras{FirewallTemplate: tpl.ID, Tags: map[string]string{"team": "ops"}, Role: "game node", Customer: "Acme"}})
	if s.Role != "game node" || s.Customer != "Acme" || s.Tags["team"] != "ops" {
		t.Fatalf("labels: %+v", s)
	}
	fw := c.fake.of(Hetzner, "firewall")
	if len(fw) != 1 || !strings.Contains(fw[0].Name, "game-nodes") {
		t.Fatal("firewalls:", len(fw))
	}
	sent := ""
	for i, x := range c.fake.calls {
		if strings.HasPrefix(x, "POST /hetzner/v1/servers?") {
			sent = c.fake.bodies[i]
		}
	}
	if !strings.Contains(sent, `"firewalls":[{"firewall":`+fw[0].ID+`}]`) || strings.Contains(sent, "Acme") || !strings.Contains(sent, "to any port 2022") {
		t.Fatal("the create:", sent)
	}
	c.up(CreateInput{Name: "node-2", Extras: Extras{FirewallTemplate: tpl.ID}})
	if len(c.fake.of(Hetzner, "firewall")) != 1 {
		t.Fatal("a second firewall was made for the same template")
	}
	// A changed template is a new firewall; the old one stays.
	in.Version, in.Rules = tpl.Version, in.Rules[:1]
	code, body = c.call("admin", "PUT", "/api/cloud/firewall-templates/"+tpl.ID, in)
	c.decode(code, 200, body, &tpl)
	c.fake.thing(Hetzner, fakeThing{Kind: "firewall", Name: firewallName(tpl)})
	var o Operation
	code, body = c.call("admin", "POST", "/api/cloud/servers", CreateInput{Connection: c.conn.ID, Name: "node-3", Type: "cx22", Location: "nbg1", Image: "ubuntu-24.04", Extras: Extras{FirewallTemplate: tpl.ID}})
	c.decode(code, 202, body, &o)
	c.m.execute(c.ctx)
	if o = c.op(o.ID); o.State != "failed" || !strings.Contains(o.Message, "no record") || c.fake.count(Hetzner) != 2 {
		t.Fatalf("a firewall WeManageIt did not make was used: %+v", o)
	}
}

// TestServerActions reboots, rescues, rebuilds and snapshots a server; each
// is sent once, a rebuild needs the Destroy right and puts the agent back
// as the same Server.
func TestServerActions(t *testing.T) {
	c := newChanges(t, false)
	s := c.up(CreateInput{Name: "web-1"})
	env := s.EnvironmentID
	reinstalled := ""
	c.m.Reinstall = func(_ context.Context, _, server string, ttl time.Duration) (MachineInstall, error) {
		reinstalled = server
		return MachineInstall{KeyID: "again", Token: "onboard_" + strings.Repeat("b", 32), Core: "https://core.example.org", ExpiresAt: c.m.now().Add(ttl)}, nil
	}
	c.fake.thing(Hetzner, fakeThing{Kind: "ssh-key", Name: "kim"})
	c.turn(time.Minute)
	x := c.fake.servers[Hetzner][mustInt(t, s.ExternalID)]
	ask := func(in ChangeInput, want int) Operation {
		t.Helper()
		var o Operation
		code, body := c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/change", in)
		if want == 202 {
			c.decode(code, 202, body, &o)
			c.m.execute(c.ctx)
			return c.op(o.ID)
		}
		c.decode(code, want, body, nil)
		return o
	}
	ask(ChangeInput{Kind: "reboot"}, 400)
	if o := ask(ChangeInput{Kind: "reboot", Confirm: "web-1"}, 202); o.State != "done" || x.Boots != 1 {
		t.Fatalf("reboot: %+v %d", o, x.Boots)
	}
	ask(ChangeInput{Kind: "rescue", Confirm: "web-1"}, 400)
	if o := ask(ChangeInput{Kind: "rescue", Confirm: "web-1", SSHKeys: []string{c.list("ssh-key")[0].ID}}, 202); o.State != "done" || !x.Rescued || !c.serverOf(o).Rescue {
		t.Fatalf("rescue: %+v", o)
	}
	ask(ChangeInput{Kind: "rebuild", Confirm: "web-1", Image: "ubuntu-24.04"}, 409)
	if o := ask(ChangeInput{Kind: "unrescue", Confirm: "web-1"}, 202); o.State != "done" || x.Rescued || c.serverOf(o).Rescue {
		t.Fatalf("unrescue: %+v", o)
	}
	// A lost answer to a snapshot: found by its operation, taken once.
	c.fake.actionMode = "drop"
	o := ask(ChangeInput{Kind: "snapshot", Name: "Before upgrade"}, 202)
	c.fake.actionMode = ""
	if o.State != "sent" {
		t.Fatalf("snapshot: %+v", o)
	}
	c.turn(3 * time.Minute)
	if o = c.op(o.ID); o.State != "done" || len(c.fake.of(Hetzner, "snapshot")) != 1 {
		t.Fatalf("snapshot after a lost answer: %+v", o)
	}
	c.turn(time.Minute)
	snaps := c.list("snapshot")
	if len(snaps) != 1 || snaps[0].Purpose != "manual" || snaps[0].ServerID != s.ID || snaps[0].Monthly != "0.11" {
		t.Fatalf("snapshots: %+v", snaps)
	}
	c.rights[DestroyRight] = false
	ask(ChangeInput{Kind: "rebuild", Confirm: "web-1", SnapshotID: snaps[0].ID}, 403)
	c.rights[DestroyRight] = true
	if o = ask(ChangeInput{Kind: "rebuild", Confirm: "web-1", SnapshotID: snaps[0].ID}, 202); o.State != "done" || x.Rebuilt != 1 || reinstalled != env || !strings.Contains(x.UserData, strings.Repeat("b", 32)) {
		t.Fatalf("rebuild: %+v", o)
	}
	if got := c.serverOf(o); got.State != "booting" || got.EnvironmentID != env {
		t.Fatalf("after a rebuild: %+v", got)
	}
	c.used["again"] = true
	c.turn(time.Minute)
	if got := c.serverOf(o); got.State != "enrolled" {
		t.Fatal("the agent is back, the server is", got.State)
	}
	c.noSecret(testToken, strings.Repeat("b", 32))
}

// TestSnapshotSchedule takes a snapshot when one is due and keeps the
// number asked for, deleting only its own older ones.
func TestSnapshotSchedule(t *testing.T) {
	c := newChanges(t, true)
	c.m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		return approvals.Approval{ID: platform.ID(), RunID: q.RunID}, nil
	}
	st, _, _ := c.m.settings(c.ctx)
	st.ApproveCreate = false
	code, body := c.call("admin", "PUT", "/api/cloud/settings", st)
	c.decode(code, 200, body, nil)
	s := c.up(CreateInput{Name: "db-1"})
	found := c.fake.thing(Hetzner, fakeThing{Kind: "snapshot", Name: "by hand", Server: s.ExternalID, Size: 5, Created: c.m.now().Add(-400 * 24 * time.Hour)})
	code, body = c.call("user", "PUT", "/api/cloud/servers/"+s.ID+"/details", LabelInput{Game: "Rust", TTLHours: -1, SnapshotHours: 24, SnapshotKeep: 2, Version: s.Version})
	c.decode(code, 200, body, &s)
	if s.Game != "Rust" || s.SnapshotNext == nil || s.ExpiresAt != nil {
		t.Fatalf("details: %+v", s)
	}
	for i := 0; i < 5; i++ {
		c.turn(24*time.Hour + time.Minute)
		c.turn(time.Minute)
		c.turn(time.Minute)
	}
	c.turn(time.Minute)
	var own int
	for _, x := range c.fake.of(Hetzner, "snapshot") {
		if x.ID != found.ID {
			own++
		}
	}
	if own != 2 || len(c.fake.of(Hetzner, "snapshot")) != 3 {
		t.Fatalf("kept %d of its own, %d in all", own, len(c.fake.of(Hetzner, "snapshot")))
	}
	var auditN int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM audit WHERE action='cloud.resource.delete.done' AND actor='cloud schedule'`).Scan(&auditN)
	if auditN != 3 {
		t.Fatal("audited deletes:", auditN)
	}
}

// TestDestroyWithSnapshot: nothing is destroyed until the last snapshot is
// finished, and a snapshot over the cap is refused.
func TestDestroyWithSnapshot(t *testing.T) {
	c := newChanges(t, false)
	s := c.up(CreateInput{Name: "web-1"})
	st, _, _ := c.m.settings(c.ctx)
	st.FinalSnapshotMax = "0.10"
	code, body := c.call("admin", "PUT", "/api/cloud/settings", st)
	c.decode(code, 200, body, nil)
	ask := func() (int, []byte) {
		return c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/destroy", DestroyInput{Confirm: "web-1", Snapshot: true})
	}
	if code, body = ask(); code != 409 || !strings.Contains(string(body), "0.44") {
		t.Fatal("over the cap:", code, string(body))
	}
	st, _, _ = c.m.settings(c.ctx)
	st.FinalSnapshotMax = "5"
	c.call("admin", "PUT", "/api/cloud/settings", st)
	c.fake.slowSnapshots = true
	var o Operation
	code, body = ask()
	c.decode(code, 202, body, &o)
	for i := 0; i < 5; i++ {
		c.turn(time.Minute)
	}
	if n := len(c.fake.of(Hetzner, "snapshot")); n != 1 || c.fake.count(Hetzner) != 1 {
		t.Fatalf("%d snapshots, %d servers, while the snapshot is written: %+v", n, c.fake.count(Hetzner), c.op(o.ID))
	}
	c.fake.of(Hetzner, "snapshot")[0].Pending = false
	c.turn(time.Minute)
	c.turn(time.Minute)
	c.turn(time.Minute)
	if o = c.op(o.ID); o.State != "done" || c.fake.count(Hetzner) != 0 {
		t.Fatalf("not destroyed after its snapshot: %+v", o)
	}
	if x := c.list("snapshot"); len(x) != 1 || x[0].Purpose != "final" || x[0].ServerName != "web-1" {
		t.Fatalf("the last snapshot: %+v", x)
	}
}

// TestTimeToLive destroys a server when its time ends, and cleans up one
// that never enrolled as Settings say.
func TestTimeToLive(t *testing.T) {
	c := newChanges(t, false)
	c.rights[DestroyRight] = false
	if code, _ := c.call("user", "POST", "/api/cloud/servers", CreateInput{Connection: c.conn.ID, Name: "ci-1", Type: "cx22", Location: "nbg1", Image: "ubuntu-24.04", TTLHours: 2}); code != 403 {
		t.Fatal("a time to live without the Destroy right:", code)
	}
	c.rights[DestroyRight] = true
	s := c.up(CreateInput{Name: "ci-1", TTLHours: 2})
	if s.ExpiresAt == nil || s.ExpiresAt.Sub(c.m.now()) > 2*time.Hour {
		t.Fatalf("expires: %v", s.ExpiresAt)
	}
	c.turn(119 * time.Minute)
	if c.fake.count(Hetzner) != 1 {
		t.Fatal("destroyed early")
	}
	c.turn(2 * time.Minute)
	c.turn(time.Minute)
	if c.fake.count(Hetzner) != 0 {
		t.Fatal("not destroyed when its time ended")
	}
	// One whose agent never comes.
	st, _, _ := c.m.settings(c.ctx)
	st.EnrolCleanup = "destroy"
	code, body := c.call("admin", "PUT", "/api/cloud/settings", st)
	c.decode(code, 200, body, nil)
	c.create("dead-1", "cx22")
	c.turn(time.Minute)
	if c.fake.count(Hetzner) != 1 {
		t.Fatal("not created")
	}
	for i := 0; i < 4; i++ {
		c.turn(10 * time.Minute)
	}
	if c.fake.count(Hetzner) != 0 {
		t.Fatal("a server that never enrolled is still there")
	}
}

// TestCreateSeveral creates numbered servers with one approval.
func TestCreateSeveral(t *testing.T) {
	c := newChanges(t, true)
	ask := func(n int) int {
		code, _ := c.call("user", "POST", "/api/cloud/servers", CreateInput{Connection: c.conn.ID, Name: "web", Type: "cx22", Location: "nbg1", Image: "ubuntu-24.04", Count: n})
		return code
	}
	if ask(4) != 409 || ask(11) != 400 {
		t.Fatal("more than the rails allow was accepted")
	}
	if ask(3) != 202 || len(c.approvals) != 1 {
		t.Fatal("approvals:", len(c.approvals))
	}
	c.answer("approved")
	c.turn(time.Minute)
	names := map[string]bool{}
	for _, x := range c.fake.servers[Hetzner] {
		names[x.Name] = true
	}
	for i := 1; i <= 3; i++ {
		if !names["web-"+strconv.Itoa(i)] {
			t.Fatal("created:", names)
		}
	}
}

// flows is the Flow hooks of a test: each run stays running until the
// test ends it.
type flows struct {
	runs  []map[string]any
	state map[string]string
	start error
}

func (c *changes) flows() *flows {
	f := &flows{state: map[string]string{}}
	c.m.Flows = FlowHooks{
		May: func(_ context.Context, user, flow string) (string, error) {
			if flow != "finish" {
				return "", errors.New("There is no such Flow")
			}
			return "Finish A Server", nil
		},
		Start: func(_ context.Context, user, flow string, input map[string]any) (string, error) {
			if f.start != nil {
				return "", f.start
			}
			input["user"] = user
			f.runs = append(f.runs, input)
			id := "run-" + strconv.Itoa(len(f.runs))
			f.state[id] = "running"
			return id, nil
		},
		State: func(_ context.Context, run string) (string, string) { return f.state[run], "the panel said no" },
	}
	return f
}

func (f *flows) last() (string, string) {
	if len(f.runs) == 0 {
		return "", ""
	}
	e, _ := f.runs[len(f.runs)-1]["event"].(string)
	return e, "run-" + strconv.Itoa(len(f.runs))
}

// TestServerFlow: a server's Flow is run once its agent enrolled and again
// before it is destroyed; a run that fails keeps the server, and puts it
// back into use.
func TestServerFlow(t *testing.T) {
	c := newChanges(t, false)
	f := c.flows()
	if code, _ := c.call("user", "POST", "/api/cloud/servers", CreateInput{Connection: c.conn.ID, Name: "x", Type: "cx22", Location: "nbg1", Image: "ubuntu-24.04", Extras: Extras{FlowID: "other"}}); code != 400 {
		t.Fatal("a Flow the person may not run was accepted")
	}
	s := c.up(CreateInput{Name: "node-1", Extras: Extras{FlowID: "finish", Game: "Rust"}})
	c.turn(time.Minute)
	c.turn(time.Minute)
	if e, _ := f.last(); len(f.runs) != 1 || e != "ready" || f.runs[0]["user"] != "u-admin" {
		t.Fatalf("runs: %+v", f.runs)
	}
	if in := f.runs[0]["server"].(map[string]any); in["name"] != "node-1" || in["serverId"] != s.EnvironmentID || in["ipv4"] == "" || in["game"] != "Rust" {
		t.Fatalf("input: %+v", in)
	}
	now := func() Server { x, _ := c.m.server(c.ctx, s.ID); return x }
	f.state["run-1"] = "failed"
	c.turn(time.Minute)
	if x := now(); x.Setup != "failed" || !strings.Contains(x.SetupMessage, "the panel said no") {
		t.Fatalf("after a failed run: %+v", x)
	}
	code, body := c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/setup", nil)
	c.decode(code, 200, body, nil)
	f.state["run-2"] = "done"
	c.turn(time.Minute)
	if now().Setup != "done" {
		t.Fatal("setup:", now().Setup)
	}
	var o Operation
	destroy := func() {
		t.Helper()
		code, body = c.call("user", "POST", "/api/cloud/servers/"+s.ID+"/destroy", DestroyInput{Confirm: "node-1"})
		c.decode(code, 202, body, &o)
		c.turn(time.Minute)
		c.turn(time.Minute)
	}
	destroy()
	e, run := f.last()
	if e != "leave" || c.fake.count(Hetzner) != 1 {
		t.Fatal("destroyed before its Flow finished:", e)
	}
	f.state[run] = "failed"
	c.turn(time.Minute)
	c.turn(time.Minute)
	if o = c.op(o.ID); o.State != "failed" || c.fake.count(Hetzner) != 1 {
		t.Fatalf("a failed leave: %+v", o)
	}
	c.turn(time.Minute)
	if e, run = f.last(); e != "undrain" {
		t.Fatal("not put back into use:", e)
	}
	f.state[run] = "done"
	c.turn(time.Minute)
	destroy()
	if e, run = f.last(); e != "leave" {
		t.Fatal("asked again:", e)
	}
	f.state[run] = "done"
	for i := 0; i < 4; i++ {
		c.turn(time.Minute)
	}
	if o = c.op(o.ID); o.State != "done" || c.fake.count(Hetzner) != 0 {
		t.Fatalf("not destroyed after its Flow: %+v", o)
	}
}
