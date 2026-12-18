package remote

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// TestPolicyHours: a window on listed days, one past midnight, the whole
// day, and an unreadable zone, which is closed rather than open.
func TestPolicyHours(t *testing.T) {
	week := Policy{Days: []int{1, 2, 3, 4, 5}, Start: "09:00", End: "17:00", TimeZone: "Europe/Amsterdam"}
	night := Policy{Days: []int{5}, Start: "22:00", End: "02:00", TimeZone: "UTC"}
	all := Policy{Days: []int{0}, Start: "00:00", End: "00:00", TimeZone: "UTC"}
	cases := []struct {
		p    Policy
		at   string
		want bool
	}{
		{week, "2026-12-14T08:30:00Z", true},  // Monday 09:30 in Amsterdam
		{week, "2026-12-14T07:30:00Z", false}, // 08:30 there
		{week, "2026-12-14T16:00:00Z", false}, // 17:00 there: the end is not in it
		{week, "2026-12-13T12:00:00Z", false}, // Sunday
		{night, "2026-12-18T23:00:00Z", true}, // Friday night
		{night, "2026-12-19T01:30:00Z", true}, // into Saturday
		{night, "2026-12-19T02:00:00Z", false},
		{night, "2026-12-17T23:00:00Z", false}, // Thursday
		{all, "2026-12-13T23:59:00Z", true},
		{all, "2026-12-14T00:01:00Z", false},
		{Policy{}, "2026-12-14T00:01:00Z", true},
		{Policy{Days: []int{1}, Start: "00:00", End: "00:00", TimeZone: "Nowhere/Gone"}, "2026-12-14T12:00:00Z", false},
	}
	for i, c := range cases {
		if got := c.p.open(at(c.at)); got != c.want {
			t.Errorf("case %d (%s): open %v, want %v", i, c.at, got, c.want)
		}
	}
}

// TestPolicyMatrix: which policies apply (who and what), and that the
// strictest value of each control wins.
func TestPolicyMatrix(t *testing.T) {
	folders := map[string]Folder{"f1": {ID: "f1"}, "f2": {ID: "f2", ParentID: "f1"}}
	conn := Connection{ID: "c1", FolderID: "f2", Protocol: "ssh", Tags: []string{"prod"}}
	auto := Connection{ID: "server:e1", FolderID: ServersFolder, Protocol: "ssh"}
	now := at("2026-12-14T10:00:00Z")
	me := []string{"user:u1", "group:ops"}
	list := []Policy{
		{Name: "Ops prod", Enabled: true, Principals: []string{"group:ops"}, Tags: []string{"PROD"}, MaxMinutes: 60, IdleMinutes: 30, Clipboard: true, ClipboardKB: 64},
		{Name: "Folder", Enabled: true, Principals: []string{"user:u1"}, Folders: []string{"f1"}, MaxMinutes: 120, RecordingRequired: true, Clipboard: true, ClipboardKB: 16, FileTransfer: true, TransferMB: 5},
		{Name: "Off", Enabled: false, Principals: []string{"user:u1"}, ApprovalRequired: true},
		{Name: "Others", Enabled: true, Principals: []string{"user:u2"}, ApprovalRequired: true},
		{Name: "Servers", Enabled: true, Principals: []string{"user:u1"}, Folders: []string{ServersFolder}, Protocols: []string{"rdp"}, BreakGlass: true},
	}
	c := combine(list, me, conn, folders, now)
	if len(c.Policies) != 2 || c.ApprovalRequired || !c.RecordingRequired || c.MaxMinutes != 60 || c.IdleMinutes != 30 {
		t.Fatalf("controls %+v", c)
	}
	// Both allow the clipboard: the smaller limit wins. Only one allows
	// file transfer, so it is off.
	if !c.Clipboard || c.ClipboardKB != 16 || c.FileTransfer || c.TransferMB != 0 {
		t.Fatalf("clipboard and files %+v", c)
	}
	if !c.ProtocolAllowed || !c.InHours {
		t.Fatalf("protocol or hours %+v", c)
	}
	a := combine(list, me, auto, folders, now)
	if a.ProtocolAllowed || !a.BreakGlass || len(a.Policies) != 1 {
		t.Fatalf("server connection %+v", a)
	}
	// Nobody named: nothing applies, and nothing is allowed that is off by
	// default.
	n := combine(list, []string{"user:u9"}, conn, folders, now)
	if len(n.Policies) != 0 || n.Clipboard || n.FileTransfer || n.ApprovalRequired || !n.InHours {
		t.Fatalf("no policy %+v", n)
	}
}

// TestJudge: how standing access, policies and approved requests decide
// what an administrator may see and open (administrators need no Terminal
// permission check, so no database is needed).
func TestJudge(t *testing.T) {
	m := &Module{Now: time.Now}
	conn := Connection{ID: "c1", FolderID: "f1", Protocol: "ssh"}
	base := func() *gate {
		return &gate{u: platform.User{ID: "a1", Role: "admin"}, principals: []string{"user:a1"}, folders: map[string]Folder{"f1": {ID: "f1"}},
			grants: map[string]AccessRequest{}, reach: map[string]bool{}, now: at("2026-12-14T10:00:00Z")}
	}
	ctx := context.Background()
	g := base()
	if v := g.judge(ctx, m, conn); !v.Visible || !v.Open {
		t.Fatalf("no policy %+v", v)
	}
	g.policies = []Policy{{Name: "JIT", Enabled: true, Principals: []string{"user:a1"}, Folders: []string{"f1"}, ApprovalRequired: true}}
	v := g.judge(ctx, m, conn)
	if !v.Visible || v.Open || !v.Request || v.Why == "" {
		t.Fatalf("approval required %+v", v)
	}
	g.grants["c1"] = AccessRequest{ID: "r1", ConnectionID: "c1", Minutes: 30, Fingerprint: fingerprint(conn, 30)}
	if v := g.judge(ctx, m, conn); !v.Open || v.Grant == nil {
		t.Fatalf("approved request %+v", v)
	}
	// Outside the hours an approved request does not open it; break-glass
	// does.
	g.policies[0].Days, g.policies[0].Start, g.policies[0].End, g.policies[0].TimeZone = []int{0}, "09:00", "10:00", "UTC"
	if v := g.judge(ctx, m, conn); v.Open {
		t.Fatalf("approved outside hours %+v", v)
	}
	g.policies[0].BreakGlass = true
	g.grants["c1"] = AccessRequest{ID: "r2", ConnectionID: "c1", BreakGlass: true, Minutes: 30, Fingerprint: fingerprint(conn, 30)}
	if v := g.judge(ctx, m, conn); !v.Open {
		t.Fatalf("break-glass outside hours %+v", v)
	}
	// A protocol a policy does not allow is never opened.
	g.policies[0].Protocols = []string{"rdp"}
	if v := g.judge(ctx, m, conn); v.Open {
		t.Fatalf("protocol not allowed %+v", v)
	}
	// A non-administrator without standing access, a request or a policy
	// letting them ask sees nothing.
	o := base()
	o.u = platform.User{ID: "u1", Role: "operator"}
	o.principals = []string{"user:u1"}
	o.standing = map[string]bool{}
	if v := o.judge(ctx, m, conn); v.Visible {
		t.Fatalf("hidden connection shows %+v", v)
	}
	// Covered by a policy, but without the Terminal permission on the
	// server (no Permits): still hidden.
	o.policies = []Policy{{Name: "JIT", Enabled: true, Principals: []string{"user:u1"}, ApprovalRequired: true}}
	if v := o.judge(ctx, m, conn); v.Visible {
		t.Fatalf("a connection on a server they cannot reach shows %+v", v)
	}
}

// TestPolicyLimits: the session limits that follow from a verdict.
func TestMinSet(t *testing.T) {
	for _, c := range [][3]int{{0, 0, 0}, {0, 5, 5}, {5, 0, 5}, {5, 3, 3}} {
		if got := minSet(c[0], c[1]); got != c[2] {
			t.Fatalf("minSet(%d,%d)=%d", c[0], c[1], got)
		}
	}
}

// TestSessionLimits: the longest length counts on the monotonic clock
// from the start, the end of an access request on the wall clock, and
// idle time from the last input; changed limits apply to an open session.
func TestSessionLimits(t *testing.T) {
	start := time.Now()
	r := &recording{startMono: start, lastInput: start, done: make(chan struct{})}
	defer close(r.done)
	if why := r.limitReason(start.Add(24 * time.Hour)); why != "" {
		t.Fatalf("no limits ended it: %s", why)
	}
	r.setLimits(time.Hour, 15*time.Minute, time.Time{})
	if why := r.limitReason(start.Add(10 * time.Minute)); why != "" {
		t.Fatalf("ended early: %s", why)
	}
	if why := r.limitReason(start.Add(16 * time.Minute)); why == "" {
		t.Fatal("idle timeout did not end the session")
	}
	r.lastInput = start.Add(59 * time.Minute)
	if why := r.limitReason(start.Add(time.Hour)); why == "" {
		t.Fatal("the longest length did not end the session")
	}
	// A wall-clock jump does not move the longest length: a time without
	// a monotonic reading (as after a clock change) is compared on the
	// wall clock, but the start keeps its monotonic reading.
	r.lastInput = start.Add(10 * time.Minute)
	if why := r.limitReason(start.Add(11 * time.Minute).Round(0)); why != "" {
		t.Fatalf("ended early on a wall-clock time: %s", why)
	}
	// The end of an access request ends it, whichever comes first.
	r.setLimits(time.Hour, 0, start.Add(5*time.Minute))
	if why := r.limitReason(start.Add(6 * time.Minute)); why == "" {
		t.Fatal("the end of the access request did not end the session")
	}
	// A policy changed to a shorter length applies to the open session.
	r.setLimits(2*time.Minute, 0, time.Time{})
	if why := r.limitReason(start.Add(3 * time.Minute)); why == "" {
		t.Fatal("a shorter longest length did not apply")
	}
	if !r.limitsOn {
		t.Fatal("the limits are not being checked")
	}
}
