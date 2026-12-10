package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
)

// fakeNft stands in for nft: it keeps WeManageIt's table as the JSON nft
// would list, loads only scripts that fwrules renders for a rule set the
// test registered (or the removal script), and never touches a real host.
type fakeNft struct {
	mu        sync.Mutex
	live      *fwrules.Ruleset
	foreign   []byte
	known     []fwrules.Ruleset
	loads     []string
	checks    int
	failLoad  func(script string) error
	failCheck func(script string) error
}

func (f *fakeNft) register(rs ...fwrules.Ruleset) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.known = append(f.known, rs...)
}

func (f *fakeNft) Check(_ context.Context, script string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	if f.failCheck != nil {
		if err := f.failCheck(script); err != nil {
			return err
		}
	}
	if _, err := f.parse(script); err != nil {
		return err
	}
	return nil
}

func (f *fakeNft) parse(script string) (*fwrules.Ruleset, error) {
	if script == fwrules.RenderRemove() {
		return nil, nil
	}
	for _, rs := range f.known {
		if fwrules.Render(rs) == script {
			rs := rs
			return &rs, nil
		}
	}
	return nil, errors.New("Error: syntax error, unexpected script")
}

func (f *fakeNft) Load(_ context.Context, script string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failLoad != nil {
		if err := f.failLoad(script); err != nil {
			return err
		}
	}
	rs, err := f.parse(script)
	if err != nil {
		return err
	}
	f.loads = append(f.loads, script)
	f.live, f.foreign = rs, nil
	return nil
}

func (f *fakeNft) List(context.Context) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.foreign != nil {
		return f.foreign, true, nil
	}
	if f.live == nil {
		return nil, false, nil
	}
	return fwrules.JSON(*f.live), true, nil
}

func (f *fakeNft) current() *fwrules.Ruleset {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live
}

// fakeClock drives the rollback timer.
type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
	fired   bool
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *fakeClock) after(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{at: c.t.Add(d), f: f}
	c.timers = append(c.timers, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !t.stopped && !t.fired
		t.stopped = true
		return was
	}
}

// advance moves the clock and fires the timers that come due.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	var due []*fakeTimer
	for _, t := range c.timers {
		if !t.stopped && !t.fired && !t.at.After(c.t) {
			t.fired = true
			due = append(due, t)
		}
	}
	c.mu.Unlock()
	for _, t := range due {
		t.f()
	}
}

// coreAt is where Core is in these tests; agentProbes are the agent's own
// management paths for it.
const coreAt = "203.0.113.10"

var agentProbes = []fwrules.Probe{
	{Name: "Loopback", Direction: fwrules.In, Proto: fwrules.TCP, Remote: "127.0.0.1", Interface: "lo"},
	{Name: "The agent's connection to Core", Direction: fwrules.Out, Proto: fwrules.TCP, Remote: coreAt, Port: 443},
	{Name: "IPv6 neighbour discovery", Direction: fwrules.In, Proto: fwrules.ICMPv6, Remote: "fe80::/10"},
}

func newFwManager(t *testing.T, eng *fakeNft, clk *fakeClock, dir string) *fwManager {
	t.Helper()
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "firewall")
	}
	return &fwManager{dir: dir, eng: eng, now: clk.now, after: clk.after,
		writable: func() (bool, string) { return true, "" },
		probes:   func(context.Context) []fwrules.Probe { return agentProbes }}
}

func mustRS(t *testing.T, rs fwrules.Ruleset) fwrules.Ruleset {
	t.Helper()
	n, err := fwrules.Normalize(rs)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// office allows SSH from the office and drops everything else incoming.
func office(t *testing.T) fwrules.Ruleset {
	rs, err := fwrules.Template("default-deny", []string{"198.51.100.0/24"}, fwrules.PortRange{})
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// sshProbe is Core's: SSH from the office.
var sshProbe = fwrules.Probe{Name: "SSH from 198.51.100.0/24", Direction: fwrules.In, Proto: fwrules.TCP, Remote: "198.51.100.0/24", Port: 22}

func request(id string, rs *fwrules.Ruleset, previous string) agentprotocol.FirewallApplyRequest {
	return agentprotocol.FirewallApplyRequest{ChangeID: id, Ruleset: rs, ScriptDigest: fwrules.ScriptDigest(fwrules.RenderTarget(rs)), PreviousDigest: previous,
		WindowSeconds: 60, Probes: []fwrules.Probe{sshProbe}}
}

func setup(t *testing.T) (*fwManager, *fakeNft, *fakeClock, fwrules.Ruleset, fwrules.Ruleset) {
	t.Helper()
	old := mustRS(t, fwrules.Ruleset{InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{{ID: "web", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 443, To: 443}}}}})
	next := office(t)
	eng := &fakeNft{}
	eng.register(old, next)
	eng.live = &old
	clk := &fakeClock{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	return newFwManager(t, eng, clk, ""), eng, clk, old, next
}

// TestFirewallApplyAndConfirm: a change is saved, dry-run, loaded, read
// back and kept once Core confirms; the timer then does nothing.
func TestFirewallApplyAndConfirm(t *testing.T) {
	m, eng, clk, old, next := setup(t)
	res := m.apply(context.Background(), request("c1", &next, fwrules.Digest(&old)), []int{22})
	if res.State != agentprotocol.ApplyApplied || res.Until == nil || !res.Until.Equal(clk.now().Add(time.Minute)) || res.PreviousDigest != fwrules.Digest(&old) {
		t.Fatalf("%+v", res)
	}
	if eng.checks == 0 || len(eng.loads) != 1 || !fwrules.Equal(eng.current(), &next) {
		t.Fatal("not dry-run and loaded")
	}
	if p, err := m.loadPending(); err != nil || p == nil || !fwrules.Equal(p.Previous, &old) {
		t.Fatalf("saved %+v %v", p, err)
	}
	if st := m.state(context.Background()); st.Pending == nil || st.Pending.ChangeID != "c1" || !st.Readable || st.Digest != fwrules.Digest(&next) {
		t.Fatalf("state %+v", st)
	}
	clk.advance(30 * time.Second)
	if c := m.confirm(context.Background(), "c1"); c.State != agentprotocol.ChangeConfirmed {
		t.Fatalf("%+v", c)
	}
	clk.advance(time.Hour)
	if !fwrules.Equal(eng.current(), &next) {
		t.Fatal("rolled back after confirmation")
	}
	if c := m.confirm(context.Background(), "c1"); c.State != agentprotocol.ChangeConfirmed {
		t.Fatalf("confirming again: %+v", c)
	}
	if st := m.state(context.Background()); st.Pending != nil || st.Confirmed != "c1" {
		t.Fatalf("state %+v", st)
	}
}

// link is the agent's path to Core in these tests: it works while the
// live table accepts the agent's connection to where Core really is.
type link struct {
	eng   *fakeNft
	probe fwrules.Probe
}

func (l link) up() bool {
	rs := l.eng.current()
	if rs == nil {
		return true
	}
	v, _ := fwrules.Evaluate(*rs, l.probe)
	return v == fwrules.Accept
}

// TestFirewallRollbackWhenCutOff: a change that cuts the agent off from
// Core in a way no check could see (Core moved behind an address the agent
// does not know) is restored by the agent alone when the window ends, as
// Core's confirmation never arrives; a late one finds it rolled back.
func TestFirewallRollbackWhenCutOff(t *testing.T) {
	m, eng, clk, old, _ := setup(t)
	moved := fwrules.Probe{Name: "Core, really", Direction: fwrules.Out, Proto: fwrules.TCP, Remote: "192.0.2.80", Port: 443}
	cut := mustRS(t, fwrules.Ruleset{InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{{ID: "no-192", Direction: fwrules.Out, Action: fwrules.Drop, Remote: []string{"192.0.2.0/24"}}}})
	eng.register(cut)
	l := link{eng, moved}
	if res := m.apply(context.Background(), request("c2", &cut, ""), []int{22}); res.State != agentprotocol.ApplyApplied {
		t.Fatalf("%+v", res)
	}
	if l.up() {
		t.Fatal("the fake link should be cut")
	}
	// Core tries to confirm every few seconds; nothing gets through.
	for i := 0; i < 20; i++ {
		clk.advance(3 * time.Second)
		if l.up() {
			m.confirm(context.Background(), "c2")
		}
	}
	if !fwrules.Equal(eng.current(), &old) || !l.up() {
		t.Fatalf("not restored: %+v", eng.current())
	}
	var rb agentprotocol.ManagedRollback
	if err := m.readJSON(fwRollbackFile, &rb); err != nil || rb.ChangeID != "c2" || !rb.OK || !strings.Contains(rb.Reason, "did not confirm") {
		t.Fatalf("%+v %v", rb, err)
	}
	if c := m.confirm(context.Background(), "c2"); c.State != agentprotocol.ChangeRolledBack {
		t.Fatalf("late confirmation: %+v", c)
	}
	if _, err := os.Stat(m.path(fwPendingFile)); !os.IsNotExist(err) {
		t.Fatal("the pending change was kept")
	}
}

// TestFirewallRestartMidWindow: an agent that restarts during the window
// keeps the deadline from disk and restores when it passes, without Core;
// one that starts after the deadline restores at once.
func TestFirewallRestartMidWindow(t *testing.T) {
	m, eng, clk, old, next := setup(t)
	if res := m.apply(context.Background(), request("c3", &next, ""), []int{22}); res.State != agentprotocol.ApplyApplied {
		t.Fatalf("%+v", res)
	}
	// The process stops: its timer is gone with it.
	for _, tm := range clk.timers {
		tm.stopped = true
	}
	clk.advance(20 * time.Second)
	restarted := newFwManager(t, eng, clk, m.dir)
	restarted.recover(context.Background())
	if !fwrules.Equal(eng.current(), &next) {
		t.Fatal("restored before the window ended")
	}
	clk.advance(39 * time.Second)
	if !fwrules.Equal(eng.current(), &next) {
		t.Fatal("restored early")
	}
	clk.advance(2 * time.Second)
	if !fwrules.Equal(eng.current(), &old) {
		t.Fatal("not restored when the window ended after a restart")
	}

	// Stopped across the whole window: restored at start.
	m2, eng2, clk2, old2, next2 := setup(t)
	m2.apply(context.Background(), request("c4", &next2, ""), []int{22})
	for _, tm := range clk2.timers {
		tm.stopped = true
	}
	clk2.advance(10 * time.Minute)
	newFwManager(t, eng2, clk2, m2.dir).recover(context.Background())
	if !fwrules.Equal(eng2.current(), &old2) {
		t.Fatal("not restored at start after the window")
	}
}

// TestFirewallCoreNeverAnswers: with no answer at all, the window ends and
// the table is restored; Rollback Now does the same at once.
func TestFirewallCoreNeverAnswers(t *testing.T) {
	m, eng, clk, old, next := setup(t)
	m.apply(context.Background(), request("c5", &next, ""), []int{22})
	clk.advance(61 * time.Second)
	if !fwrules.Equal(eng.current(), &old) {
		t.Fatal("not restored")
	}
	m.apply(context.Background(), request("c6", &next, ""), []int{22})
	if r := m.rollbackNow(context.Background(), "c6"); r.State != agentprotocol.ChangeRolledBack || !fwrules.Equal(eng.current(), &old) {
		t.Fatalf("rollback now: %+v", r)
	}
	if r := m.rollbackNow(context.Background(), "nope"); r.State != agentprotocol.ChangeUnknown {
		t.Fatalf("%+v", r)
	}
}

// TestFirewallRefusesLockout: the agent checks management paths against
// the resulting rule set itself, whatever Core decided, and loads nothing.
func TestFirewallRefusesLockout(t *testing.T) {
	m, eng, _, _, _ := setup(t)
	cases := map[string]fwrules.Ruleset{
		"default drop without SSH":  {InputPolicy: fwrules.Drop, Rules: []fwrules.Rule{{ID: "icmpv6", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.ICMPv6}}},
		"agent cut off from Core":   {InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{{ID: "no-out", Direction: fwrules.Out, Action: fwrules.Drop, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 443, To: 443}}}}},
		"neighbour discovery":       {InputPolicy: fwrules.Drop, Rules: []fwrules.Rule{{ID: "ssh", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 22, To: 22}}}}},
		"SSH on its other port":     {InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{{ID: "no-2222", Direction: fwrules.In, Action: fwrules.Drop, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 2222, To: 2222}}}}},
		"office drop before accept": {InputPolicy: fwrules.Accept, Rules: []fwrules.Rule{{ID: "no-office", Direction: fwrules.In, Action: fwrules.Reject, Remote: []string{"198.51.100.128/25"}}}},
	}
	for name, rs := range cases {
		n := mustRS(t, rs)
		eng.register(n)
		res := m.apply(context.Background(), request("x-"+strings.ReplaceAll(name, " ", "-"), &n, ""), []int{22, 2222})
		if res.State != agentprotocol.ApplyRefused || len(res.Blocked) == 0 {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if len(eng.loads) != 0 {
		t.Fatalf("loaded %d scripts", len(eng.loads))
	}
	// Without any SSH probe from Core, SSH stays open from everywhere.
	n := office(t)
	req := request("y", &n, "")
	req.Probes = nil
	if res := m.apply(context.Background(), req, []int{22}); res.State != agentprotocol.ApplyRefused {
		t.Fatalf("SSH only from the office, with no management path from Core: %+v", res)
	}
}

// TestFirewallChecksRequest: a script that differs from the preview, a
// table changed since the preview, an invalid rule set or window, another
// change waiting, and an agent without -firewall-manage are all refused.
func TestFirewallChecksRequest(t *testing.T) {
	m, eng, _, old, next := setup(t)
	bad := request("c7", &next, "")
	bad.ScriptDigest = fwrules.ScriptDigest("flush ruleset")
	if r := m.apply(context.Background(), bad, []int{22}); r.State != agentprotocol.ApplyRefused || !strings.Contains(r.Message, "differs") {
		t.Fatalf("%+v", r)
	}
	if r := m.apply(context.Background(), request("c7", &next, "0123"), []int{22}); r.State != agentprotocol.ApplyRefused || !strings.Contains(r.Message, "changed since") {
		t.Fatalf("%+v", r)
	}
	evil := next
	evil.Rules = append([]fwrules.Rule{}, next.Rules...)
	evil.Rules[0].Comment = `x" ; flush ruleset ; "`
	if r := m.apply(context.Background(), request("c7", &evil, ""), []int{22}); r.State != agentprotocol.ApplyRefused {
		t.Fatalf("%+v", r)
	}
	w := request("c7", &next, "")
	w.WindowSeconds = 3600
	if r := m.apply(context.Background(), w, []int{22}); r.State != agentprotocol.ApplyRefused {
		t.Fatalf("window %+v", r)
	}
	if r := m.apply(context.Background(), request("c7", &next, fwrules.Digest(&old)), []int{22}); r.State != agentprotocol.ApplyApplied {
		t.Fatalf("%+v", r)
	}
	// The same change again: the same answer, nothing loaded twice.
	if r := m.apply(context.Background(), request("c7", &next, ""), []int{22}); r.State != agentprotocol.ApplyApplied || len(eng.loads) != 1 {
		t.Fatalf("again %+v (%d loads)", r, len(eng.loads))
	}
	if r := m.apply(context.Background(), request("c8", &old, ""), []int{22}); r.State != agentprotocol.ApplyBusy {
		t.Fatalf("busy %+v", r)
	}
	m.confirm(context.Background(), "c7")
	// What is already there: unchanged, no load, no window.
	if r := m.apply(context.Background(), request("c9", &next, ""), []int{22}); r.State != agentprotocol.ApplyUnchanged || len(eng.loads) != 1 {
		t.Fatalf("unchanged %+v", r)
	}
	m.writable = func() (bool, string) { return false, "Restart the agent with -firewall-manage" }
	if r := m.apply(context.Background(), request("c10", &old, ""), []int{22}); r.State != agentprotocol.ApplyUnavailable || !strings.Contains(r.Message, "-firewall-manage") {
		t.Fatalf("%+v", r)
	}
}

// TestFirewallLoadFailure: when nft refuses the script, nothing changed
// and nothing waits.
func TestFirewallLoadFailure(t *testing.T) {
	m, eng, _, old, next := setup(t)
	eng.failLoad = func(string) error { return errors.New("Error: Could not process rule: No such file or directory") }
	if r := m.apply(context.Background(), request("c11", &next, ""), []int{22}); r.State != agentprotocol.ApplyFailed {
		t.Fatalf("%+v", r)
	}
	if p, _ := m.loadPending(); p != nil || !fwrules.Equal(eng.current(), &old) {
		t.Fatal("a failed load left a change waiting")
	}
	eng.failLoad = nil
	eng.failCheck = func(string) error { return errors.New("dry run failed") }
	if r := m.apply(context.Background(), request("c12", &next, ""), []int{22}); r.State != agentprotocol.ApplyFailed || len(eng.loads) != 0 {
		t.Fatalf("dry run %+v", r)
	}
}

// TestFirewallSavedTableValidated: the saved table is checked before it is
// restored. A damaged file, a table that fails validation or that nft
// refuses, and (on Unix) a file others may write all make the agent remove
// WeManageIt's table instead, which can only open.
func TestFirewallSavedTableValidated(t *testing.T) {
	t.Run("damaged", func(t *testing.T) {
		m, eng, clk, _, next := setup(t)
		m.apply(context.Background(), request("d1", &next, ""), []int{22})
		raw, _ := os.ReadFile(m.path(fwPendingFile))
		os.WriteFile(m.path(fwPendingFile), []byte(strings.Replace(string(raw), `"web"`, `"wob"`, 1)), 0o600)
		clk.advance(61 * time.Second)
		if eng.current() != nil {
			t.Fatalf("restored a damaged table: %+v", eng.current())
		}
	})
	t.Run("invalid", func(t *testing.T) {
		m, eng, clk, _, next := setup(t)
		m.apply(context.Background(), request("d2", &next, ""), []int{22})
		p, _ := m.loadPending()
		p.Previous.Rules[0].Comment = `"; flush ruleset; "`
		if err := m.savePending(p); err != nil {
			t.Fatal(err)
		}
		clk.advance(61 * time.Second)
		var rb agentprotocol.ManagedRollback
		m.readJSON(fwRollbackFile, &rb)
		if eng.current() != nil || rb.OK || !strings.Contains(rb.Reason, "removed instead") {
			t.Fatalf("%+v %+v", eng.current(), rb)
		}
	})
	t.Run("refused by nft", func(t *testing.T) {
		m, eng, clk, old, next := setup(t)
		m.apply(context.Background(), request("d3", &next, ""), []int{22})
		eng.failCheck = func(s string) error {
			if s == fwrules.Render(old) {
				return errors.New("dry run failed")
			}
			return nil
		}
		clk.advance(61 * time.Second)
		if eng.current() != nil {
			t.Fatal("not removed when the saved table could not load")
		}
	})
	t.Run("foreign before", func(t *testing.T) {
		m, eng, clk, _, next := setup(t)
		eng.foreign = []byte(`{"nftables":[{"table":{"family":"inet","name":"wmi_managed"}},{"chain":{"family":"inet","table":"wmi_managed","name":"input","type":"filter","hook":"input","prio":0,"policy":"drop"}}]}`)
		if r := m.apply(context.Background(), request("d4", &next, fwrules.DigestForeign), []int{22}); r.State != agentprotocol.ApplyApplied || r.PreviousDigest != fwrules.DigestForeign {
			t.Fatalf("%+v", r)
		}
		clk.advance(61 * time.Second)
		if eng.current() != nil {
			t.Fatal("a table changed by hand cannot be restored; it is removed")
		}
	})
	t.Run("permissions", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Unix permissions")
		}
		m, eng, clk, _, next := setup(t)
		m.apply(context.Background(), request("d5", &next, ""), []int{22})
		if fi, err := os.Stat(m.path(fwPendingFile)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("saved as %v", fi.Mode())
		}
		if di, err := os.Stat(m.dir); err != nil || di.Mode().Perm() != 0o700 {
			t.Fatalf("directory %v", di.Mode())
		}
		os.Chmod(m.path(fwPendingFile), 0o666)
		for _, tm := range clk.timers {
			tm.stopped = true
		}
		newFwManager(t, eng, clk, m.dir).recover(context.Background())
		if eng.current() != nil {
			t.Fatal("trusted a file others may write")
		}
	})
}

// TestFirewallClockSetBack: the wall clock set back during the window (by
// an administrator, NTP stepping, a wrong RTC) does not stretch it: the
// timer runs on the monotonic clock, and the change is restored when it
// fires.
func TestFirewallClockSetBack(t *testing.T) {
	m, eng, clk, old, next := setup(t)
	if res := m.apply(context.Background(), request("k1", &next, ""), []int{22}); res.State != agentprotocol.ApplyApplied {
		t.Fatalf("%+v", res)
	}
	m.now = func() time.Time { return clk.now().Add(-24 * time.Hour) }
	clk.advance(61 * time.Second)
	if !fwrules.Equal(eng.current(), &old) {
		t.Fatal("a clock set back kept the change past its window")
	}
}

// TestFirewallReplayedApply: an apply that arrives again after its change
// was rolled back or confirmed does not load the rules again.
func TestFirewallReplayedApply(t *testing.T) {
	m, eng, _, old, next := setup(t)
	req := request("r1", &next, fwrules.Digest(&old))
	if res := m.apply(context.Background(), req, []int{22}); res.State != agentprotocol.ApplyApplied {
		t.Fatalf("%+v", res)
	}
	if r := m.rollbackNow(context.Background(), "r1"); r.State != agentprotocol.ChangeRolledBack {
		t.Fatalf("%+v", r)
	}
	if res := m.apply(context.Background(), req, []int{22}); res.State != agentprotocol.ApplyRefused || !strings.Contains(res.Message, "already ran") {
		t.Fatalf("replayed after rollback: %+v", res)
	}
	if !fwrules.Equal(eng.current(), &old) || len(eng.loads) != 2 {
		t.Fatalf("loaded again: %d loads", len(eng.loads))
	}
	req2 := request("r2", &next, fwrules.Digest(&old))
	m.apply(context.Background(), req2, []int{22})
	m.confirm(context.Background(), "r2")
	if res := m.apply(context.Background(), req2, []int{22}); res.State != agentprotocol.ApplyRefused {
		t.Fatalf("replayed after confirmation: %+v", res)
	}
}

// TestFirewallConfirmNeedsNewConnection: a confirmation arrives over a
// connection opened before the change, which established-connection rules
// always let through; the change is kept only when a new connection to
// Core gets through as well, and otherwise rolled back when the window ends.
func TestFirewallConfirmNeedsNewConnection(t *testing.T) {
	m, eng, clk, old, next := setup(t)
	cut := true
	m.reach = func(context.Context) error {
		if cut {
			return errors.New("connect: connection timed out")
		}
		return nil
	}
	m.apply(context.Background(), request("n1", &next, ""), []int{22})
	if c := m.confirm(context.Background(), "n1"); c.State != agentprotocol.ChangeFailed || !strings.Contains(c.Message, "new connection") {
		t.Fatalf("%+v", c)
	}
	clk.advance(61 * time.Second)
	if !fwrules.Equal(eng.current(), &old) {
		t.Fatal("kept a change after which the agent could not connect to Core")
	}
	cut = false
	m.apply(context.Background(), request("n2", &next, ""), []int{22})
	if c := m.confirm(context.Background(), "n2"); c.State != agentprotocol.ChangeConfirmed {
		t.Fatalf("%+v", c)
	}
}

func TestCoreEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"https://core.example.com":         "core.example.com:443",
		"http://core.example.com":          "core.example.com:80",
		"https://core.example.com:8443/x":  "core.example.com:8443",
		"http://[2001:db8::1]:8080":        "2001:db8::1:8080",
		"HTTP://core.example.com/agent/ws": "core.example.com:80",
	} {
		h, p := coreEndpoint(in)
		if got := h + ":" + strconv.Itoa(p); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// TestFirewallRecoverWithoutFlag: an agent restarted without
// -firewall-manage still rolls back a change nobody confirmed.
func TestFirewallRecoverWithoutFlag(t *testing.T) {
	m, eng, clk, old, next := setup(t)
	m.apply(context.Background(), request("f1", &next, ""), []int{22})
	for _, tm := range clk.timers {
		tm.stopped = true
	}
	clk.advance(2 * time.Minute)
	c := &Client{config: Config{StateFile: filepath.Join(filepath.Dir(m.dir), "identity.json"), HostRoot: "/host"}}
	restarted := newFwManager(t, eng, clk, m.dir)
	c.fwOnce.Do(func() { c.fw = restarted })
	c.recoverFirewall()
	if !fwrules.Equal(eng.current(), &old) {
		t.Fatal("a change was kept because the flag was dropped")
	}
	// Nothing saved and no flag: nothing to do, and no manager made.
	idle := &Client{config: Config{StateFile: filepath.Join(t.TempDir(), "identity.json")}}
	idle.recoverFirewall()
	if idle.fw != nil {
		t.Fatal("made a firewall manager for an agent that never changed a firewall")
	}
}

func TestWithSSH(t *testing.T) {
	p := withSSH([]fwrules.Probe{sshProbe}, []int{22, 2222})
	if len(p) != 3 || p[1].Port != 2222 || p[2].Remote != "::/0" {
		t.Fatalf("%+v", p)
	}
}

// TestFirewallTaskEnvelope: the tasks read their bodies through the
// client, which refuses without -firewall-manage.
func TestFirewallTaskEnvelope(t *testing.T) {
	c := &Client{config: Config{StateFile: filepath.Join(t.TempDir(), "identity.json")}}
	body, _ := json.Marshal(request("e1", nil, ""))
	r := c.firewallApply(context.Background(), agentprotocol.Task{Kind: agentprotocol.FirewallApplyTask, Body: body})
	if r.State != agentprotocol.ApplyUnavailable || !strings.Contains(r.Message, "-firewall-manage") || r.Blocked == nil {
		t.Fatalf("%+v", r)
	}
	if r := c.firewallChange(context.Background(), agentprotocol.Task{Kind: agentprotocol.FirewallConfirmTask, Body: []byte(`{}`)}); r.State != agentprotocol.ChangeFailed {
		t.Fatalf("%+v", r)
	}
	if got := (Config{FirewallManage: true}).Options(); !strings.Contains(strings.Join(got, ","), "firewall-manage") {
		t.Fatal(got)
	}
}
