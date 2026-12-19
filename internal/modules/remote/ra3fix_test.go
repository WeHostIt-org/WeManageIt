package remote

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
)

// TestApproverSetsEach: policies asking different approvers each need an
// answer; a policy without groups asks administrators, and the same set
// named twice is asked once (security review, item 3).
func TestApproverSetsEach(t *testing.T) {
	c := Connection{ID: "c1", FolderID: "f1", Protocol: "ssh"}
	list := []Policy{
		{Name: "DBA", Enabled: true, Principals: []string{"user:u1"}, ApprovalRequired: true, ApproverGroups: []string{"g-dba"}},
		{Name: "Admins", Enabled: true, Principals: []string{"user:u1"}, ApprovalRequired: true},
		{Name: "Security", Enabled: true, Principals: []string{"user:u1"}, ApprovalRequired: true, ApproverGroups: []string{"g-sec"}},
		{Name: "DBA again", Enabled: true, Principals: []string{"user:u1"}, ApprovalRequired: true, ApproverGroups: []string{"g-dba", "g-dba"}},
	}
	ctl := combine(list, []string{"user:u1"}, c, map[string]Folder{"f1": {ID: "f1"}}, time.Now())
	if len(ctl.approvals) != 3 {
		t.Fatalf("approver sets %v, want three", ctl.approvals)
	}
	if !slices.ContainsFunc(ctl.approvals, func(s []string) bool { return len(s) == 0 }) {
		t.Fatalf("the administrators' set is missing from %v", ctl.approvals)
	}
}

// TestRequestableExplicit: only a policy that names the person (not
// Everyone) and chooses what it covers lets them see and ask for a
// connection, or break glass on it (items 8 and 1).
func TestRequestableExplicit(t *testing.T) {
	folders := map[string]Folder{"f1": {ID: "f1"}}
	c := Connection{ID: "c1", FolderID: "f1", Protocol: "ssh"}
	me := []string{"user:u1", everyonePrincipal}
	cases := []struct {
		name  string
		p     Policy
		ask   bool
		glass bool
	}{
		{"named with a folder", Policy{Principals: []string{"user:u1"}, Folders: []string{"f1"}, ApprovalRequired: true, BreakGlass: true}, true, true},
		{"everyone", Policy{Principals: []string{everyonePrincipal}, Folders: []string{"f1"}, ApprovalRequired: true, BreakGlass: true}, false, false},
		{"no scope", Policy{Principals: []string{"user:u1"}, ApprovalRequired: true, BreakGlass: true}, false, false},
	}
	for _, x := range cases {
		x.p.Name, x.p.Enabled = x.name, true
		ctl := combine([]Policy{x.p}, me, c, folders, time.Now())
		if ctl.Requestable != x.ask || ctl.BreakGlass != x.glass || !ctl.ApprovalRequired {
			t.Errorf("%s: %+v", x.name, ctl)
		}
	}
	// Without standing access, a policy for Everyone does not show the
	// connection to someone who may reach its server.
	m := &Module{Now: time.Now}
	g := &gate{u: platform.User{ID: "u1", Role: "operator"}, principals: me, folders: folders, standing: map[string]bool{},
		grants: map[string]AccessRequest{}, reach: map[string]bool{"": true}, now: time.Now(),
		policies: []Policy{{Name: "All", Enabled: true, Principals: []string{everyonePrincipal}, Folders: []string{"f1"}, ApprovalRequired: true, BreakGlass: true}}}
	if v := g.judge(context.Background(), m, c); v.Visible {
		t.Fatalf("a policy for Everyone showed a connection %+v", v)
	}
}

// TestGrantFingerprint: approved access counts only for what was approved
// and only while a policy still asks for it (item 5).
func TestGrantFingerprint(t *testing.T) {
	m := &Module{Now: time.Now}
	conn := Connection{ID: "c1", FolderID: "f1", Protocol: "ssh", EnvironmentID: "e1", Host: "db.example.com", Port: 22, Login: "ops", Workspace: "w1", Credential: "k1"}
	g := &gate{u: platform.User{ID: "a1", Role: "admin"}, principals: []string{"user:a1"}, folders: map[string]Folder{"f1": {ID: "f1"}},
		reach: map[string]bool{}, now: time.Now(),
		policies: []Policy{{Name: "JIT", Enabled: true, Principals: []string{"user:a1"}, Folders: []string{"f1"}, ApprovalRequired: true}},
		grants:   map[string]AccessRequest{"c1": {ID: "r1", ConnectionID: "c1", Minutes: 30, Fingerprint: fingerprint(conn, 30)}}}
	ctx := context.Background()
	if v := g.judge(ctx, m, conn); !v.Open {
		t.Fatalf("approved access %+v", v)
	}
	for name, change := range map[string]func(c *Connection){
		"host":       func(c *Connection) { c.Host = "other.example.com" },
		"port":       func(c *Connection) { c.Port = 2222 },
		"login":      func(c *Connection) { c.Login = "root" },
		"credential": func(c *Connection) { c.Credential = "k2" },
		"server":     func(c *Connection) { c.EnvironmentID = "e2" },
		"protocol":   func(c *Connection) { c.Protocol = "telnet" },
	} {
		moved := conn
		change(&moved)
		if v := g.judge(ctx, m, moved); v.Open {
			t.Errorf("a changed %s still opened %+v", name, v)
		}
	}
	// The policy that asked for approval is withdrawn: the grant no longer
	// counts (here the administrator still opens it on their own access,
	// but not through the request).
	g.policies = nil
	if v := g.judge(ctx, m, conn); v.Grant != nil {
		t.Fatalf("a grant counted without a policy asking for approval %+v", v)
	}
	// An old grant without a fingerprint never counts.
	g.policies = []Policy{{Name: "JIT", Enabled: true, Principals: []string{"user:a1"}, Folders: []string{"f1"}, ApprovalRequired: true}}
	g.grants["c1"] = AccessRequest{ID: "r0", ConnectionID: "c1", Minutes: 30}
	if v := g.judge(ctx, m, conn); v.Open {
		t.Fatalf("a grant without a fingerprint opened %+v", v)
	}
}

// TestJudgeServer: a terminal opened on a Server without a connection is
// judged as the Server's own connection, with every control (item 1).
func TestJudgeServer(t *testing.T) {
	c := Connection{ID: inventoryPrefix + "e1", FolderID: ServersFolder, EnvironmentID: "e1", Protocol: "ssh", Port: 22}
	g := &gate{u: platform.User{ID: "u1", Role: "operator"}, principals: []string{"user:u1"}, folders: map[string]Folder{},
		grants: map[string]AccessRequest{}, reach: map[string]bool{}, now: at("2026-12-14T10:00:00Z")}
	if v := g.judgeServer(context.Background(), nil, c); !v.Open || len(v.Controls.Policies) != 0 {
		t.Fatalf("no policy %+v", v)
	}
	g.policies = []Policy{{Name: "Servers", Enabled: true, Principals: []string{"user:u1"}, Folders: []string{ServersFolder}, ApprovalRequired: true, BreakGlass: true}}
	v := g.judgeServer(context.Background(), nil, c)
	if v.Open || !v.Request || v.Why == "" {
		t.Fatalf("approval required on the Servers folder %+v", v)
	}
	g.grants[c.ID] = AccessRequest{ID: "r1", ConnectionID: c.ID, Minutes: 30, Fingerprint: fingerprint(c, 30)}
	if v := g.judgeServer(context.Background(), nil, c); !v.Open || v.Grant == nil {
		t.Fatalf("approved access to the Server %+v", v)
	}
	// Hours and protocols close it as they close a launch.
	g.policies[0].Days, g.policies[0].Start, g.policies[0].End, g.policies[0].TimeZone = []int{0}, "09:00", "10:00", "UTC"
	if v := g.judgeServer(context.Background(), nil, c); v.Open {
		t.Fatalf("outside the hours %+v", v)
	}
	g.policies[0].Days = nil
	g.policies[0].Protocols = []string{"rdp"}
	if v := g.judgeServer(context.Background(), nil, c); v.Open {
		t.Fatalf("protocol not allowed %+v", v)
	}
	// Limits, recording and a recent sign-in come with the verdict.
	g.policies[0].Protocols = nil
	g.policies[0].ApprovalRequired, g.policies[0].RecordingRequired, g.policies[0].StepUp, g.policies[0].MaxMinutes, g.policies[0].IdleMinutes = false, true, true, 60, 10
	v = g.judgeServer(context.Background(), nil, c)
	if !v.Open || !v.Controls.RecordingRequired || !v.Controls.StepUp || v.Controls.MaxMinutes != 60 || v.Controls.IdleMinutes != 10 {
		t.Fatalf("controls %+v", v)
	}
	if !keepsOnlyTerminals(g.policies, g.principals, c, g.folders) {
		t.Fatal("a one-off command was allowed under controls only a terminal keeps")
	}
}

// TestPrincipalsFailClosed: when the person's groups cannot be read, no
// launch is allowed and the live check reports an unavailable check, not
// access (item 4).
func TestPrincipalsFailClosed(t *testing.T) {
	boom := errors.New("database gone")
	m := &Module{Now: time.Now, Principals: func(context.Context, string) ([]string, error) { return nil, boom }}
	if _, err := m.principalsOf(context.Background(), "u1"); !errors.Is(err, boom) {
		t.Fatalf("principalsOf hid the error: %v", err)
	}
	err := errUnavailable("could not check Connect access", boom)
	if !errors.Is(err, platform.ErrCheckUnavailable) {
		t.Fatalf("not an unavailable check: %v", err)
	}
	var re *terminals.RemoteError
	if errors.As(err, &re) {
		t.Fatal("an unavailable check looks like a refusal")
	}
}

// TestZoneOnce: a policy's time zone is read once (item 9).
func TestZoneOnce(t *testing.T) {
	a, b := zone("Europe/Amsterdam"), zone("Europe/Amsterdam")
	if a == nil || a != b {
		t.Fatalf("zones %p %p", a, b)
	}
	if zone("Nowhere/Gone") != nil {
		t.Fatal("an unknown zone was read")
	}
	allocs := testing.AllocsPerRun(100, func() {
		Policy{Days: []int{1}, Start: "09:00", End: "17:00", TimeZone: "Europe/Amsterdam"}.open(time.Now())
	})
	if allocs > 2 {
		t.Fatalf("open allocates %v times a call", allocs)
	}
}
