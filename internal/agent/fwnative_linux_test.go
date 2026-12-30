package agent

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
)

// The real programs run in a network namespace of their own, so nothing
// these tests load reaches the machine they run on, and the files are in a
// folder of the test's.
const inNamespace = "WMI_TEST_FIREWALL_NS"

func inNetworkNamespace(t *testing.T, need ...string) bool {
	t.Helper()
	if os.Getenv(inNamespace) == t.Name() {
		return true
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root for a network namespace")
	}
	for _, n := range append(need, "unshare") {
		if _, err := exec.LookPath(n); err != nil {
			t.Skip(n + " is not installed")
		}
	}
	if exec.Command("unshare", "-n", "true").Run() != nil {
		t.Skip("no network namespaces here")
	}
	cmd := exec.Command("unshare", "-n", os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), inNamespace+"="+t.Name())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(string(out), "--- SKIP") {
		t.Skip(string(out))
	}
	return false
}

// onHost runs a command as it is, but against the test's folder: what a
// chroot would do.
func onHost(t *testing.T, root string) func(context.Context, string, ...string) *exec.Cmd {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if name == "chroot" {
			if args[0] != root {
				t.Errorf("chroot into %s", args[0])
			}
			name, args = args[1], args[2:]
		}
		if name == "ufw" {
			args = append([]string{"--rootdir=" + root, "--datadir=" + root}, args...)
		}
		return exec.CommandContext(ctx, name, args...)
	}
}

func nativeManager(t *testing.T, root string) *fwManager {
	c := &Client{config: Config{HostRoot: root}, osCommand: onHost(t, root)}
	return &fwManager{dir: filepath.Join(t.TempDir(), "firewall"), eng: &fakeNft{}, now: time.Now,
		after:    func(time.Duration, func()) func() bool { return func() bool { return true } },
		native:   c.firewallNative,
		engines:  func() []string { return append([]string{""}, fwrules.NativeEngines...) },
		writable: func() (bool, string) { return true, "" },
		probes:   func(context.Context) []fwrules.Probe { return agentProbes },
	}
}

func webRules(t *testing.T, engine string, port int, docker bool) *fwrules.Ruleset {
	rs := fwrules.Ruleset{Engine: engine, Rules: []fwrules.Rule{
		{ID: "ssh", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 22, To: 22}}, Comment: "SSH, from anywhere"},
		{ID: "web", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 80, To: 80}, {From: port, To: port + 5}}, Remote: []string{"198.51.100.0/24", "2001:db8::/32"}},
		{ID: "rest", Direction: fwrules.In, Action: fwrules.Drop, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: port, To: port + 5}}, Log: true},
		{ID: "smtp", Direction: fwrules.Out, Action: fwrules.Reject, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 25, To: 25}}},
	}}
	if docker {
		rs.Rules = append(rs.Rules, fwrules.Rule{ID: "db", Direction: fwrules.Container, Action: fwrules.Drop, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 5432, To: 5432}}})
	}
	n := mustRS(t, rs)
	return &n
}

func mustRun(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

// walk takes an engine through a first change, a second one that is rolled
// back, a change by hand, and the removal.
func walk(t *testing.T, m *fwManager, first, second *fwrules.Ruleset, tamper, untamper func()) {
	t.Helper()
	ctx := context.Background()
	apply := func(id string, rs *fwrules.Ruleset, want string) {
		t.Helper()
		got := m.apply(ctx, request(id, rs, ""), []int{22})
		if got.State != want {
			t.Fatalf("%s: %+v", id, got)
		}
	}
	digest := func(want string) {
		t.Helper()
		if _, got, err := m.readTable(ctx); err != nil || got != want {
			t.Fatalf("digest %q (%v), want %q", got, err, want)
		}
	}
	digest(fwrules.DigestAbsent)
	apply("one", first, agentprotocol.ApplyApplied)
	digest(fwrules.Digest(first))
	if r := m.confirm(ctx, "one"); r.State != agentprotocol.ChangeConfirmed {
		t.Fatalf("confirm: %+v", r)
	}
	if st := m.state(ctx); st.Engine != first.Engine || !st.Readable || !st.Present || st.Ruleset == nil {
		t.Fatalf("state: %+v", st)
	}
	apply("same", first, agentprotocol.ApplyUnchanged)
	apply("two", second, agentprotocol.ApplyApplied)
	digest(fwrules.Digest(second))
	if r := m.rollbackNow(ctx, "two"); r.State != agentprotocol.ChangeRolledBack {
		t.Fatalf("rollback: %+v", r)
	}
	digest(fwrules.Digest(first))
	other := *first
	other.Engine = ""
	if got := m.apply(ctx, request("other", &other, ""), []int{22}); got.State != agentprotocol.ApplyRefused || !strings.Contains(got.Message, "remove them there") {
		t.Fatalf("another engine: %+v", got)
	}
	tamper()
	digest(fwrules.DigestForeign)
	untamper()
	digest(fwrules.Digest(first))
	apply("gone", nil, agentprotocol.ApplyApplied)
	digest(fwrules.DigestAbsent)
	if r := m.confirm(ctx, "gone"); r.State != agentprotocol.ChangeConfirmed {
		t.Fatalf("confirm removal: %+v", r)
	}
	// A first change that is rolled back leaves nothing.
	apply("three", second, agentprotocol.ApplyApplied)
	if r := m.rollbackNow(ctx, "three"); r.State != agentprotocol.ChangeRolledBack {
		t.Fatalf("rollback: %+v", r)
	}
	digest(fwrules.DigestAbsent)
	if st := m.state(ctx); st.Engine != "" || st.Present {
		t.Fatalf("after: %+v", st)
	}
}

// TestRealIPTables loads rule sets with the real iptables, Docker's chain
// included, and leaves every other rule as it was.
func TestRealIPTables(t *testing.T) {
	if !inNetworkNamespace(t, "iptables-restore", "ip6tables-restore") {
		return
	}
	mustRun(t, "iptables", "-A", "INPUT", "-p", "tcp", "--dport", "9", "-j", "ACCEPT")
	before := rules(t)
	root := t.TempDir()
	m := nativeManager(t, root)
	// Without Docker its chain is missing, and the change is refused whole.
	if got := m.apply(context.Background(), request("nodocker", webRules(t, fwrules.IPTables, 8080, true), ""), []int{22}); got.State != agentprotocol.ApplyFailed || !strings.Contains(got.Message, "DOCKER-USER") {
		t.Fatalf("without Docker: %+v", got)
	}
	if after := rules(t); after != before {
		t.Fatalf("a refused change left rules:\n%s", after)
	}
	mustRun(t, "iptables", "-N", "DOCKER-USER")
	before = rules(t)
	walk(t, m, webRules(t, fwrules.IPTables, 8080, true), webRules(t, fwrules.IPTables, 9090, false),
		func() { mustRun(t, "iptables", "-I", fwrules.ChainIn, "1", "-j", "ACCEPT") },
		func() { mustRun(t, "iptables", "-D", fwrules.ChainIn, "1") })
	if after := rules(t); after != before {
		t.Fatalf("other rules changed:\n%s\nbefore:\n%s", after, before)
	}
}

func rules(t *testing.T) string {
	t.Helper()
	return mustRun(t, "iptables", "-S") + mustRun(t, "ip6tables", "-S")
}

// TestRealChainHooks: CSF and APF load the chains again from their own
// hook after they cleared every rule.
func TestRealChainHooks(t *testing.T) {
	if !inNetworkNamespace(t, "iptables-restore", "ip6tables-restore") {
		return
	}
	for _, c := range []struct{ engine, hook, text string }{
		{fwrules.CSF, "/etc/csf/csfpost.sh", ""},
		{fwrules.CSF, "/usr/local/csf/bin/csfpost.sh", "#!/bin/sh\n/usr/bin/true mine\n"},
		{fwrules.APF, "/etc/apf/postroute.rules", "# mine\n"},
		{fwrules.APF, "/etc/apf/hook_post.sh", "#!/bin/bash\n# only comments\n"},
	} {
		t.Run(c.engine+strings.ReplaceAll(c.hook, "/", "_"), func(t *testing.T) {
			root := t.TempDir()
			file := root + c.hook
			if c.text != "" {
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(c.text), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			m := nativeManager(t, root)
			first, second := webRules(t, c.engine, 8080, false), webRules(t, c.engine, 9090, false)
			walk(t, m, first, second,
				func() {
					// What a restart of the engine does before its hook.
					for _, n := range []string{"iptables", "ip6tables"} {
						mustRun(t, n, "-F")
						mustRun(t, n, "-X")
					}
				},
				func() {
					st, err := os.Stat(file)
					if err != nil || st.Mode()&0o100 == 0 {
						t.Fatalf("the hook is not executable: %v %v", st, err)
					}
					text, _ := os.ReadFile(file)
					// The hook names the files as the host sees them.
					script := strings.ReplaceAll(string(text), fwrules.ChainRulesDir, root+fwrules.ChainRulesDir)
					cmd := exec.Command("sh")
					cmd.Stdin = strings.NewReader(script)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("hook: %v\n%s", err, out)
					}
				})
			text, err := os.ReadFile(file)
			if c.text == "" && !os.IsNotExist(err) && string(text) != "#!/bin/sh\n" || c.text != "" && string(text) != c.text {
				t.Fatalf("the hook after removal: %q", text)
			}
			if _, err := os.Stat(root + fwrules.ChainRules4); !os.IsNotExist(err) {
				t.Fatal("the saved rules are still there")
			}
		})
	}
	// A hook that is switched off with someone's commands in it stays off.
	root := t.TempDir()
	_ = os.MkdirAll(root+"/etc/apf", 0o755)
	_ = os.WriteFile(root+"/etc/apf/hook_post.sh", []byte("#!/bin/sh\niptables -F\n"), 0o640)
	got := nativeManager(t, root).apply(context.Background(), request("off", webRules(t, fwrules.APF, 8080, false), ""), []int{22})
	if got.State != agentprotocol.ApplyFailed || !strings.Contains(got.Message, "switched off") {
		t.Fatalf("a hook that is off: %+v", got)
	}
}

// TestRealUFW writes to UFW's own files and has the real UFW load them.
func TestRealUFW(t *testing.T) {
	if !inNetworkNamespace(t, "ufw", "iptables-restore") {
		return
	}
	root := t.TempDir()
	for from, to := range map[string]string{"/etc/ufw": "/etc", "/etc/default/ufw": "/etc/default", "/usr/share/ufw": "/usr/share", "/lib/ufw": "/lib"} {
		if _, err := os.Stat(from); err != nil {
			continue
		}
		_ = os.MkdirAll(root+to, 0o755)
		mustRun(t, "cp", "-a", from, root+to+"/")
	}
	host := onHost(t, root)
	ufw := func(args ...string) string {
		t.Helper()
		out, err := host(context.Background(), "ufw", args...).CombinedOutput()
		if err != nil {
			t.Skipf("UFW does not run here: %v %s", err, out)
		}
		return string(out)
	}
	ufw("--force", "enable")
	ufw("allow", "9/tcp")
	mustRun(t, "iptables", "-S", "ufw-before-input")
	c := &Client{config: Config{HostRoot: root}}
	conf, _ := c.hostFile("etc/ufw/ufw.conf", 1<<16)
	if !ufwEnabled(conf) {
		t.Fatalf("UFW is on, ufw.conf says %q", conf)
	}
	before := root + fwrules.UFWBefore
	was, _ := os.ReadFile(before)
	st, _ := os.Stat(before)
	walk(t, nativeManager(t, root), webRules(t, fwrules.UFW, 8080, false), webRules(t, fwrules.UFW, 9090, false),
		func() { mustRun(t, "sed", "-i", "s/--dport 22 /--dport 23 /", before) },
		func() { mustRun(t, "sed", "-i", "s/--dport 23 /--dport 22 /", before) })
	if now, _ := os.ReadFile(before); string(now) != string(was) {
		t.Fatal("before.rules is not as it was")
	}
	if now, _ := os.Stat(before); now.Mode() != st.Mode() {
		t.Fatalf("mode %v, was %v", now.Mode(), st.Mode())
	}
	if out := ufw("status"); !strings.Contains(out, "9/tcp") {
		t.Fatalf("UFW's own rule is gone: %s", out)
	}
}

// TestRealFirewalld needs a running firewalld, so it runs only when asked,
// in a container of its own: WMI_TEST_FIREWALLD=1.
func TestRealFirewalld(t *testing.T) {
	if os.Getenv("WMI_TEST_FIREWALLD") == "" {
		t.Skip("set WMI_TEST_FIREWALLD=1 where firewalld may be changed")
	}
	m := nativeManager(t, "/")
	c := &Client{config: Config{HostRoot: "/"}}
	if !slices.Contains(c.firewallEngines(), fwrules.Firewalld) {
		t.Fatalf("firewalld was not found: %q", c.firewallEngines())
	}
	services := mustRun(t, "firewall-cmd", "--list-services")
	walk(t, m, webRules(t, fwrules.Firewalld, 8080, false), webRules(t, fwrules.Firewalld, 9090, false),
		func() { mustRun(t, "sed", "-i", `s/port="22"/port="23"/`, fwrules.FirewalldIn) },
		func() { mustRun(t, "sed", "-i", `s/port="23"/port="22"/`, fwrules.FirewalldIn) })
	if now := mustRun(t, "firewall-cmd", "--list-services"); now != services {
		t.Fatalf("firewalld's own services changed: %s", now)
	}
}

// TestRealRulesetWatch: the kernel tells of a change of the ruleset within
// a moment, whichever program makes it.
func TestRealRulesetWatch(t *testing.T) {
	if !inNetworkNamespace(t, "nft") {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	changed := make(chan struct{}, 1)
	ended := make(chan struct{})
	go func() { watchRuleset(ctx, changed); close(ended) }()
	time.Sleep(200 * time.Millisecond)
	select {
	case _, ok := <-changed:
		t.Fatal("told of a change without one; open:", ok)
	default:
	}
	programs := [][]string{{"nft", "add table inet wmi_test"}}
	if _, err := exec.LookPath("iptables-nft"); err == nil {
		programs = append(programs, []string{"iptables-nft", "-A", "INPUT", "-p", "tcp", "--dport", "81", "-j", "DROP"})
	}
	for _, p := range programs {
		if out, err := exec.Command(p[0], p[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", p, err, out)
		}
		select {
		case _, ok := <-changed:
			if !ok {
				t.Fatal("the kernel does not say")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("not told of %v", p)
		}
		time.Sleep(100 * time.Millisecond)
		select {
		case <-changed:
		default:
		}
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("it goes on listening")
	}
}

// TestRealForgetConnections ends a connection that was open before the
// rules that forbid it, and leaves one they allow.
func TestRealForgetConnections(t *testing.T) {
	if !inNetworkNamespace(t, "nft", "ip") {
		return
	}
	mustRun(t, "ip", "link", "set", "lo", "up")
	echo := func(addr string) (net.Conn, func() bool) {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			if c, err := l.Accept(); err == nil {
				_, _ = io.Copy(c, c)
			}
		}()
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c, func() bool {
			_ = c.SetDeadline(time.Now().Add(time.Second))
			if _, err := c.Write([]byte("x")); err != nil {
				return false
			}
			_, err := c.Read(make([]byte, 1))
			return err == nil
		}
	}
	// Track connections from the start, then open both.
	mustRun(t, "nft", "add table inet t; add chain inet t in { type filter hook input priority 0; policy accept; }; add rule inet t in ct state established,related accept; "+
		"add chain inet t out { type filter hook output priority 0; policy accept; }; add rule inet t out ct state established,related accept")
	_, kept := echo("127.0.0.1:8101")
	_, cut := echo("127.0.0.1:8102")
	if !kept() || !cut() {
		t.Fatal("not connected")
	}
	// Both ways, as isolating does: a packet let through either way would
	// open the connection again.
	mustRun(t, "nft", "add rule inet t out tcp dport 8102 drop; add rule inet t out tcp sport 8102 drop")
	if !cut() {
		t.Fatal("an open connection already ended")
	}
	if err := forgetConnections(); err != nil {
		t.Fatal(err)
	}
	if cut() {
		t.Fatal("the connection goes on")
	}
	if !kept() {
		t.Fatal("an allowed connection ended")
	}
}
