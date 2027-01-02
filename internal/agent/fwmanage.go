package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/platform"
)

// Host firewall changes (Firewall Management FW5). The agent changes one
// thing only: WeManageIt's own nftables table (fwrules.Table), replaced
// whole through "nft -f -", which loads a script as one transaction, or
// WeManageIt's own part of another engine's rules (fwnative.go). Before it
// loads a change it:
//
//   - needs -firewall-manage (Core cannot turn it on), -host-root and the
//     host's network namespace;
//   - validates every token of the rule set and renders the script itself,
//     refusing when it differs from the one Core previewed;
//   - checks the management paths against the resulting rule set: the ones
//     Core sends (SSH from the management addresses and the person's
//     address) and its own (its connection to Core, DNS, loopback,
//     established connections, IPv6 neighbour discovery, SSH);
//   - saves the table it replaces to disk (0600 in a 0700 directory), and
//     runs "nft -c" (a dry run) first.
//
// After loading, it reads the table back, and restores the saved one by
// itself unless Core confirms within the window, through a task Core sends
// after the change (so it still reaches the agent). The window survives a
// restart: a saved change found at start is restored at once if its window
// passed, and otherwise when it does. A saved table is validated again
// before it is restored; one that fails its checks, or that nft refuses,
// makes the agent remove WeManageIt's table instead, which can only let
// through what the table dropped.

// nftEngine loads and lists WeManageIt's table; tests replace it.
type nftEngine interface {
	// Check runs the script as a dry run (nft -c -f -).
	Check(ctx context.Context, script string) error
	// Load runs the script (nft -f -), atomically.
	Load(ctx context.Context, script string) error
	// List returns nft's JSON listing of WeManageIt's table, and false when
	// there is no such table.
	List(ctx context.Context) ([]byte, bool, error)
}

// nftWriteCommands are the only commands a firewall change runs: fixed
// argument lists, without a shell, the script on standard input.
var nftWriteCommands = map[string][]string{
	"check":  {"nft", "-c", "-f", "-"},
	"load":   {"nft", "-f", "-"},
	"tables": {"nft", "-j", "list", "tables"},
	"table":  {"nft", "-j", "list", "table", "inet", fwrules.Table},
}

// execNft runs nft on the host, through chroot into the host root.
type execNft struct {
	root  string
	start func(ctx context.Context, name string, args ...string) *exec.Cmd
}

func (e execNft) run(ctx context.Context, name string, stdin string) ([]byte, error) {
	argv := nftWriteCommands[name]
	if len(argv) == 0 {
		return nil, fmt.Errorf("no nft command %q", name)
	}
	if e.root != "/" && e.root != "" {
		argv = append([]string{"chroot", e.root}, argv...)
	}
	start := e.start
	if start == nil {
		start = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, firewallCmdTimeout)
	defer cancel()
	cmd := start(ctx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, errOut := &capped{max: firewallMaxOutput}, &capped{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errOut.buf.String())
		return out.buf.Bytes(), fmt.Errorf("nft: %s", firstLine(printableAgent(msg+" "+err.Error(), 300)))
	}
	if out.cut {
		return nil, errors.New("nft: output too large")
	}
	return out.buf.Bytes(), nil
}

func (e execNft) Check(ctx context.Context, script string) error {
	_, err := e.run(ctx, "check", script)
	return err
}

func (e execNft) Load(ctx context.Context, script string) error {
	_, err := e.run(ctx, "load", script)
	return err
}

func (e execNft) List(ctx context.Context) ([]byte, bool, error) {
	raw, err := e.run(ctx, "tables", "")
	if err != nil {
		return nil, false, err
	}
	var doc struct {
		Nftables []struct {
			Table *struct{ Family, Name string } `json:"table"`
		} `json:"nftables"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil, false, errors.New("nft: unreadable list of tables")
	}
	found := false
	for _, o := range doc.Nftables {
		found = found || (o.Table != nil && o.Table.Family == "inet" && o.Table.Name == fwrules.Table)
	}
	if !found {
		return nil, false, nil
	}
	raw, err = e.run(ctx, "table", "")
	return raw, err == nil, err
}

// fwManager keeps the change waiting for confirmation and its timer.
type fwManager struct {
	mu  sync.Mutex
	dir string
	eng nftEngine
	// native writes to the other engines, and engines names the ones that
	// can be written now ("" is WeManageIt's own table); nil is only the
	// table (tests).
	native  func(engine string) nativeEngine
	engines func() []string
	now     func() time.Time
	// after arms the rollback timer; tests replace it.
	after func(d time.Duration, f func()) (stop func() bool)
	stop  func() bool
	// writable says whether changes are allowed at all, and why not.
	writable func() (bool, string)
	// probes are the agent's own management paths.
	probes func(ctx context.Context) []fwrules.Probe
	// listable says whether the table can be read at all (host root, nft,
	// the host's network namespace); nil is yes.
	listable func() bool
	// reach opens a new connection to Core before a change is kept; nil
	// skips it (tests).
	reach func(ctx context.Context) error
	// cut makes the kernel forget every open connection.
	cut func() error
}

// fwPending is a change waiting for confirmation, as saved on disk.
type fwPending struct {
	ChangeID string `json:"changeId"`
	// Engine is the engine the change is in, and Previous was in.
	Engine string `json:"engine,omitempty"`
	// Previous is the table the change replaced; nil when there was none,
	// or when it was not WeManageIt's (Foreign): restoring then removes the
	// table.
	Previous       *fwrules.Ruleset `json:"previous"`
	Foreign        bool             `json:"foreign,omitempty"`
	PreviousDigest string           `json:"previousDigest"`
	Applied        *fwrules.Ruleset `json:"applied"`
	Digest         string           `json:"digest"`
	Window         int              `json:"window"`
	Until          time.Time        `json:"until"`
	Created        time.Time        `json:"created"`
	Sum            string           `json:"sum"`
}

// fwConfirmed is the last confirmed change.
type fwConfirmed struct {
	ChangeID string    `json:"changeId"`
	Digest   string    `json:"digest"`
	At       time.Time `json:"at"`
}

const (
	fwPendingFile   = "pending.json"
	fwConfirmedFile = "confirmed.json"
	fwRollbackFile  = "last-rollback.json"
	// fwRetry is how soon a failed restore is tried again.
	fwRetry = 10 * time.Second
)

func (p fwPending) sum() string {
	p.Sum = ""
	b, _ := json.Marshal(p)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// firewallManager returns the agent's manager, creating it once.
func (c *Client) firewallManager() *fwManager {
	c.fwOnce.Do(func() {
		c.fw = &fwManager{
			dir:     filepath.Join(filepath.Dir(c.config.StateFile), "firewall"),
			eng:     execNft{root: c.config.HostRoot, start: c.osCommand},
			native:  c.firewallNative,
			engines: c.firewallEngines,
			now:     time.Now,
			after: func(d time.Duration, f func()) func() bool {
				return time.AfterFunc(d, f).Stop
			},
			writable: c.firewallWritable,
			probes:   c.firewallProbes,
			reach:    c.firewallReachCore,
			cut:      forgetConnections,
			listable: func() bool {
				if c.windows() {
					return true
				}
				same, known := c.sameNetns()
				return len(c.firewallEngines()) > 0 && (same || !known)
			},
		}
		if c.windows() {
			// Windows checks open connections against changed rules itself.
			c.fw.cut = nil
		}
	})
	return c.fw
}

// recoverFirewall runs at start. A change saved as waiting for confirmation
// is rolled back on time even when the agent was restarted without
// -firewall-manage: dropping the flag must not keep rules nobody confirmed.
// It needs -host-root to reach the host's nft; without it the agent says
// so and leaves the saved change for a start that has it.
func (c *Client) recoverFirewall() {
	if !c.config.FirewallManage && !c.firewallPendingSaved() {
		return
	}
	if c.config.HostRoot == "" {
		slog.Error("Firewall: a change waits for confirmation or rollback, but the agent has no -host-root to restore the previous rules; start it with -host-root")
		return
	}
	c.firewallManager().recover(context.Background())
}

// firewallPendingSaved reports whether a change waiting for confirmation is
// saved on disk.
func (c *Client) firewallPendingSaved() bool {
	if c.config.StateFile == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(filepath.Dir(c.config.StateFile), "firewall", fwPendingFile))
	return err == nil
}

// firewallWritable says whether this agent may change the host firewall.
func (c *Client) firewallWritable() (bool, string) {
	switch {
	case !c.config.FirewallManage:
		if c.windows() {
			return false, "Turn on the agent option Firewall Rules to let WeManageIt change this computer's firewall"
		}
		return false, "Restart the agent with -firewall-manage to let WeManageIt change this Server's firewall"
	case c.config.HostRoot == "":
		return false, "Start the agent with -host-root to change the host firewall"
	case c.windows():
		why := c.windowsFirewallWhy()
		return why == "", why
	case len(c.firewallEngines()) == 0:
		return false, "Neither nftables (nft) nor another firewall WeManageIt can write to is installed on the host"
	}
	if same, known := c.sameNetns(); !known || !same {
		return false, "The agent must share the host's network namespace to change its firewall; run it with network_mode: host and pid: host, or as the native agent"
	}
	return true, ""
}

// firewallProbes are the management paths the agent protects whatever
// Core sends: its connection to Core, DNS, loopback, established
// connections, IPv6 neighbour discovery and SSH.
func (c *Client) firewallProbes(ctx context.Context) []fwrules.Probe {
	probes := []fwrules.Probe{
		{Name: "Loopback", Direction: fwrules.In, Proto: fwrules.TCP, Remote: "127.0.0.1", Interface: "lo"},
		{Name: "IPv6 neighbour discovery", Direction: fwrules.In, Proto: fwrules.ICMPv6, Remote: "fe80::/10"},
	}
	// The agent's connection to Core: new outgoing connections (it
	// reconnects) and replies on established ones.
	host, port := coreEndpoint(c.config.Core)
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, a.Unmap())
	} else if host != "" {
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		list, _ := net.DefaultResolver.LookupNetIP(rctx, "ip", host)
		cancel()
		for _, a := range list {
			if len(addrs) < 8 {
				addrs = append(addrs, a.Unmap())
			}
		}
	}
	if len(addrs) == 0 {
		// Not resolved: no outgoing rule may touch Core's port anywhere.
		addrs = []netip.Addr{netip.IPv4Unspecified(), netip.IPv6Unspecified()}
	}
	for _, a := range addrs {
		remote := a.String()
		if a.IsUnspecified() {
			remote = netip.PrefixFrom(a, 0).String()
		}
		probes = append(probes,
			fwrules.Probe{Name: "The agent's connection to Core (" + remote + ")", Direction: fwrules.Out, Proto: fwrules.TCP, Remote: remote, Port: port},
			fwrules.Probe{Name: "Replies from Core (" + remote + ")", Direction: fwrules.In, Proto: fwrules.TCP, Remote: remote, Established: true})
	}
	// DNS, which the agent needs to find Core.
	if c.windows() {
		return append(probes, c.windowsProbes(ctx)...)
	}
	if conf, ok := c.hostFile("etc/resolv.conf", 64<<10); ok {
		n := 0
		sc := bufio.NewScanner(strings.NewReader(conf))
		for sc.Scan() && n < 3 {
			f := strings.Fields(sc.Text())
			if len(f) < 2 || f[0] != "nameserver" {
				continue
			}
			a, err := netip.ParseAddr(f[1])
			if err != nil || a.IsLoopback() {
				continue
			}
			n++
			for _, proto := range []string{fwrules.UDP, fwrules.TCP} {
				probes = append(probes, fwrules.Probe{Name: "DNS to " + a.Unmap().String(), Direction: fwrules.Out, Proto: proto, Remote: a.Unmap().WithZone("").String(), Port: 53})
			}
		}
	}
	return probes
}

// coreEndpoint is the host and TCP port the agent connects to for Core: the
// URL's port, or the scheme's (80 for http, 443 otherwise). The agent uses
// no proxy for Core, so this is where its connections really go.
func coreEndpoint(core string) (string, int) {
	u, err := url.Parse(core)
	if err != nil {
		return "", 443
	}
	if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 && p <= 65535 {
		return u.Hostname(), p
	}
	if strings.EqualFold(u.Scheme, "http") {
		return u.Hostname(), 80
	}
	return u.Hostname(), 443
}

// firewallReachCore opens a new TCP connection to Core and closes it. A
// confirmation travels over a connection that was open before the change,
// which the table always lets through (established connections come
// first), so it alone does not prove the agent could connect again; this
// does: a new connection passes the output chain as a new one.
func (c *Client) firewallReachCore(ctx context.Context) error {
	host, port := coreEndpoint(c.config.Core)
	if host == "" {
		return errors.New("no Core address")
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return conn.Close()
}

// sshPorts are the TCP ports sshd listens on, or 22 when none is seen.
func (c *Client) sshPorts(ctx context.Context) []int {
	if c.windows() {
		return c.windowsWaysIn(ctx)
	}
	l := c.exposureListen(ctx, agentprotocol.Task{})
	seen := map[int]bool{}
	var out []int
	for _, s := range l.Sockets {
		if s.Proto == "tcp" && s.Process == "sshd" && !seen[s.Port] {
			seen[s.Port] = true
			out = append(out, s.Port)
		}
	}
	if len(out) == 0 {
		out = []int{22}
	}
	return out
}

// withSSH adds SSH from anywhere on every port sshd listens on that Core's
// probes do not cover: without management addresses to keep SSH open
// from, it must stay open from everywhere.
func withSSH(probes []fwrules.Probe, ports []int) []fwrules.Probe {
	for _, port := range ports {
		covered := false
		for _, p := range probes {
			covered = covered || (p.Direction == fwrules.In && p.Proto == fwrules.TCP && p.Port == port && !p.Established && p.Interface == "")
		}
		if !covered {
			name := "SSH"
			if port == 3389 {
				name = "Remote Desktop"
			}
			probes = append(probes,
				fwrules.Probe{Name: name + " on port " + strconv.Itoa(port) + " from anywhere (IPv4)", Direction: fwrules.In, Proto: fwrules.TCP, Remote: "0.0.0.0/0", Port: port},
				fwrules.Probe{Name: name + " on port " + strconv.Itoa(port) + " from anywhere (IPv6)", Direction: fwrules.In, Proto: fwrules.TCP, Remote: "::/0", Port: port})
		}
	}
	return probes
}

// firewallApply answers a FirewallApplyTask.
func (c *Client) firewallApply(ctx context.Context, task agentprotocol.Task) agentprotocol.FirewallApplyResult {
	var in agentprotocol.FirewallApplyRequest
	if len(task.Body) > 4<<20 || json.Unmarshal(task.Body, &in) != nil {
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyRefused, Message: "Invalid request", Blocked: []fwrules.Blocked{}}
	}
	m := c.firewallManager()
	var ssh []int
	if ok, _ := m.writable(); ok {
		ssh = c.sshPorts(ctx)
	}
	return m.apply(ctx, in, ssh)
}

// firewallChange answers a confirm or rollback task.
func (c *Client) firewallChange(ctx context.Context, task agentprotocol.Task) agentprotocol.FirewallChangeResult {
	var in agentprotocol.FirewallChangeRequest
	if len(task.Body) > 4096 || json.Unmarshal(task.Body, &in) != nil || in.ChangeID == "" || len(in.ChangeID) > 64 {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Invalid request"}
	}
	m := c.firewallManager()
	if task.Kind == agentprotocol.FirewallConfirmTask {
		return m.confirm(ctx, in.ChangeID)
	}
	return m.rollbackNow(ctx, in.ChangeID)
}

// managedState is WeManageIt's table for a FirewallState.
func (c *Client) managedState(ctx context.Context) *agentprotocol.ManagedState {
	m := c.firewallManager()
	st := m.state(ctx)
	if st.Writable {
		st.Keep = m.probes(ctx)
	}
	return st
}

func refused(msg string, blocked []fwrules.Blocked) agentprotocol.FirewallApplyResult {
	if blocked == nil {
		blocked = []fwrules.Blocked{}
	}
	return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyRefused, Message: msg, Blocked: blocked}
}

// canWrite reports whether an engine can be written on this host now.
func (m *fwManager) canWrite(engine string) bool {
	if m.engines == nil {
		return engine == ""
	}
	return slices.Contains(m.engines(), engine)
}

// readTable reads WeManageIt's live rules, in its own table or in the
// engine they were written to: nil when absent; foreign when they are not
// exactly what WeManageIt writes.
func (m *fwManager) readTable(ctx context.Context) (rs *fwrules.Ruleset, digest string, err error) {
	if now := m.engineNow(); now.Engine != "" {
		digest, err = m.native(now.Engine).Live(ctx, now.Ruleset)
		if err != nil || digest == fwrules.DigestAbsent || digest == fwrules.DigestForeign {
			return nil, digest, err
		}
		return now.Ruleset, digest, nil
	}
	if !m.canWrite("") {
		return nil, fwrules.DigestAbsent, nil
	}
	raw, present, err := m.eng.List(ctx)
	if err != nil {
		return nil, "", err
	}
	if !present {
		return nil, fwrules.DigestAbsent, nil
	}
	parsed, ok, perr := fwrules.Parse(raw)
	if perr != nil || !ok {
		return nil, fwrules.DigestForeign, nil
	}
	return &parsed, fwrules.Digest(&parsed), nil
}

func (m *fwManager) apply(ctx context.Context, in agentprotocol.FirewallApplyRequest, ssh []int) agentprotocol.FirewallApplyResult {
	if ok, why := m.writable(); !ok {
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyUnavailable, Message: why, Blocked: []fwrules.Blocked{}}
	}
	if in.ChangeID == "" || len(in.ChangeID) > 64 || strings.ContainsAny(in.ChangeID, "/\\") {
		return refused("Invalid change", nil)
	}
	if in.WindowSeconds < agentprotocol.MinConfirmSeconds || in.WindowSeconds > agentprotocol.MaxConfirmSeconds {
		return refused(fmt.Sprintf("The confirmation window is %d to %d seconds", agentprotocol.MinConfirmSeconds, agentprotocol.MaxConfirmSeconds), nil)
	}
	var next *fwrules.Ruleset
	if in.Ruleset != nil {
		n, err := fwrules.Normalize(*in.Ruleset)
		if err != nil {
			return refused("The rule set is not valid: "+err.Error(), nil)
		}
		next = &n
	}
	script := fwrules.RenderTarget(next)
	if fwrules.ScriptDigest(script) != in.ScriptDigest {
		return refused("The script differs from the one previewed (Core and the agent render differently); upgrade the agent or preview again", nil)
	}
	if err := fwrules.ValidateProbes(in.Probes); err != nil {
		return refused("Invalid management paths: "+err.Error(), nil)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, _ := m.loadPending(); p != nil {
		if p.ChangeID == in.ChangeID {
			until := p.Until
			return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyApplied, Until: &until, Blocked: []fwrules.Blocked{}, PreviousDigest: p.PreviousDigest, Digest: p.Digest}
		}
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyBusy, Message: "Another change is waiting for confirmation on this Server", Blocked: []fwrules.Blocked{}}
	}
	// A change ID runs once: an apply that arrives again after its change
	// was confirmed or rolled back (a replay, or Core retrying late) must not
	// load the rules a second time.
	if s := m.settled(in.ChangeID); s.State != agentprotocol.ChangeUnknown {
		return refused("This change already ran on this Server ("+s.State+"); preview it again", nil)
	}
	// The management paths, against the resulting rule set. Removing the
	// table can only open, never close.
	if next != nil {
		probes := withSSH(append(append([]fwrules.Probe{}, in.Probes...), m.probes(ctx)...), ssh)
		if blocked := fwrules.Check(*next, probes); len(blocked) > 0 {
			return refused("The change would block a management path", blocked)
		}
	}
	prev, prevDigest, err := m.readTable(ctx)
	if err != nil {
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyFailed, Message: "Could not read the current table: " + err.Error(), Blocked: []fwrules.Blocked{}}
	}
	if in.PreviousDigest != "" && in.PreviousDigest != prevDigest {
		return refused("WeManageIt's table on this Server changed since the preview; preview again", nil)
	}
	engine := m.engineNow().Engine
	if next != nil {
		if prevDigest != fwrules.DigestAbsent && next.Engine != engine {
			return refused("WeManageIt's rules on this Server are in "+fwrules.EngineName(engine)+"; remove them there before writing them to "+fwrules.EngineName(next.Engine), nil)
		}
		engine = next.Engine
		if !m.canWrite(engine) {
			return refused(fwrules.EngineName(engine)+" is not in use on this Server, or this agent cannot change it", nil)
		}
	}
	digest := fwrules.Digest(next)
	if prevDigest == digest {
		if err := m.saveConfirmed(fwConfirmed{ChangeID: in.ChangeID, Digest: digest, At: m.now().UTC()}); err != nil {
			slog.Warn("Firewall: could not note the confirmed table", "error", err)
		}
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyUnchanged, PreviousDigest: prevDigest, Digest: digest, Blocked: []fwrules.Blocked{}}
	}
	if err := m.check(ctx, engine, next); err != nil {
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyFailed, Message: "The firewall refused the change in a dry run: " + err.Error(), Blocked: []fwrules.Blocked{}}
	}
	now := m.now().UTC()
	p := &fwPending{ChangeID: in.ChangeID, Engine: engine, Previous: prev, Foreign: prevDigest == fwrules.DigestForeign, PreviousDigest: prevDigest, Applied: next, Digest: digest,
		Window: in.WindowSeconds, Until: now.Add(time.Duration(in.WindowSeconds) * time.Second), Created: now}
	// Saved before loading: an agent that stops between the two restores
	// the saved table when it starts.
	if err := m.savePending(p); err != nil {
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyFailed, Message: "Could not save the current table before the change: " + err.Error(), Blocked: []fwrules.Blocked{}}
	}
	if err := m.load(ctx, engine, next); err != nil {
		if engine != "" {
			// Only nft loads everything or nothing: put back what was there.
			m.restoreLocked(ctx, p, "The change could not be loaded")
			return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyFailed, Message: fwrules.EngineName(engine) + " refused the change; the previous rules were restored: " + err.Error(), Blocked: []fwrules.Blocked{}}
		}
		_ = m.removeFile(fwPendingFile)
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyFailed, Message: "nft refused the change; nothing changed: " + err.Error(), Blocked: []fwrules.Blocked{}}
	}
	if _, got, err := m.readTable(ctx); err != nil || got != digest {
		m.restoreLocked(ctx, p, "The table did not read back as loaded")
		return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyFailed, Message: "The table did not read back as loaded; the previous one was restored", Blocked: []fwrules.Blocked{}}
	}
	m.armLocked(p.ChangeID, p.Until.Sub(m.now()))
	message := ""
	if in.Cut && next != nil && m.cut != nil {
		if err := m.cut(); err != nil {
			message = "The rules are in place, but connections that were open could not be ended: " + err.Error()
			slog.Warn("Firewall: open connections were not ended", "change", p.ChangeID, "error", err)
		}
	}
	until := p.Until
	slog.Info("Firewall: applied a change; it is rolled back unless Core confirms it", "change", p.ChangeID, "until", until)
	return agentprotocol.FirewallApplyResult{State: agentprotocol.ApplyApplied, Message: message, Until: &until, PreviousDigest: prevDigest, Digest: digest, Blocked: []fwrules.Blocked{}}
}

// armLocked starts the rollback timer for a change.
func (m *fwManager) armLocked(id string, d time.Duration) {
	if m.stop != nil {
		m.stop()
	}
	if d < 0 {
		d = 0
	}
	m.stop = m.after(d, func() { m.timeout(id) })
}

// timeout rolls a change back when its window passes unconfirmed.
func (m *fwManager) timeout(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadPending()
	if p == nil || p.ChangeID != id {
		if err != nil {
			m.restoreLocked(context.Background(), nil, "The saved table could not be trusted: "+err.Error())
		}
		return
	}
	// The timer runs on the monotonic clock, so the window has passed when
	// it fires, whatever the wall clock says: a clock set back during the
	// window must not stretch it (Until is wall-clock time, kept only for a
	// restart, which recover bounds).
	m.restoreLocked(context.Background(), p, "Core did not confirm within "+strconv.Itoa(p.Window)+" seconds")
}

// confirm keeps the change waiting for confirmation.
func (m *fwManager) confirm(ctx context.Context, id string) agentprotocol.FirewallChangeResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, _ := m.loadPending()
	if p == nil || p.ChangeID != id {
		return m.settled(id)
	}
	if !m.now().Before(p.Until) {
		m.restoreLocked(ctx, p, "Confirmed after the window ended")
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: "The window had ended; the previous table was restored"}
	}
	// The table must still be the one loaded.
	if _, got, err := m.readTable(ctx); err != nil || got != p.Digest {
		m.restoreLocked(ctx, p, "The table changed during the window")
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: "The table changed during the window; the previous one was restored"}
	}
	// The confirmation came over a connection that was open before the
	// change; keep the change only if a new one to Core gets through too.
	if m.reach != nil {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := m.reach(rctx)
		cancel()
		if err != nil {
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: printableAgent("The agent could not open a new connection to Core ("+err.Error()+"); the change is not kept and is rolled back when the window ends unless a later confirmation gets through", 300)}
		}
		if !m.now().Before(p.Until) {
			m.restoreLocked(ctx, p, "Confirmed after the window ended")
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: "The window had ended; the previous table was restored"}
		}
	}
	if err := m.saveConfirmed(fwConfirmed{ChangeID: id, Digest: p.Digest, At: m.now().UTC()}); err != nil {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Could not note the confirmation; the change is still waiting: " + err.Error()}
	}
	if err := m.removeFile(fwPendingFile); err != nil {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Could not keep the change: " + err.Error()}
	}
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	slog.Info("Firewall: Core confirmed a change", "change", id)
	return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeConfirmed}
}

// settled answers for a change no longer waiting: confirmed, rolled back
// or unknown.
func (m *fwManager) settled(id string) agentprotocol.FirewallChangeResult {
	var rb agentprotocol.ManagedRollback
	if m.readJSON(fwRollbackFile, &rb) == nil && rb.ChangeID == id {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: rb.Reason}
	}
	var c fwConfirmed
	if m.readJSON(fwConfirmedFile, &c) == nil && c.ChangeID == id {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeConfirmed}
	}
	return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeUnknown, Message: "No such change is waiting on this Server"}
}

// rollbackNow restores the saved table at once.
func (m *fwManager) rollbackNow(ctx context.Context, id string) agentprotocol.FirewallChangeResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, _ := m.loadPending()
	if p == nil || p.ChangeID != id {
		return m.settled(id)
	}
	if m.restoreLocked(ctx, p, "Rolled back on request") {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack}
	}
	return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Restoring failed; the agent tries again in 10 seconds"}
}

// restoreLocked puts the saved table back: validated, dry-run, loaded and
// read back. When the saved table fails any of that (or p is nil: nothing
// trustworthy was saved), it removes WeManageIt's table instead. It keeps
// the pending file and tries again later when even that fails.
func (m *fwManager) restoreLocked(ctx context.Context, p *fwPending, reason string) bool {
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	id := ""
	var target *fwrules.Ruleset
	ok := true
	if p != nil {
		id = p.ChangeID
		if p.Previous != nil {
			n, err := fwrules.Normalize(*p.Previous)
			if err != nil || p.Foreign {
				ok = false
			} else {
				target = &n
			}
		}
	} else {
		ok = false
	}
	engine := m.engineNow().Engine
	if p != nil {
		engine = p.Engine
	}
	if target != nil && target.Engine != engine {
		ok, target = false, nil
	}
	try := func(rs *fwrules.Ruleset) error {
		if err := m.check(ctx, engine, rs); err != nil {
			return err
		}
		if err := m.load(ctx, engine, rs); err != nil {
			return err
		}
		if _, got, err := m.readTable(ctx); err != nil || got != fwrules.Digest(rs) {
			return errors.New("the restored table did not read back")
		}
		return nil
	}
	err := try(target)
	if err != nil && target != nil {
		slog.Error("Firewall: restoring the saved table failed; removing WeManageIt's table instead", "change", id, "error", err)
		ok = false
		target = nil
		err = try(nil)
	}
	if err != nil {
		slog.Error("Firewall: rolling back failed; trying again", "change", id, "error", err)
		m.stop = m.after(fwRetry, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			q, _ := m.loadPending()
			m.restoreLocked(context.Background(), q, reason)
		})
		return false
	}
	if !ok && p != nil && p.Previous != nil && !p.Foreign {
		reason += "; the saved table failed its checks, so WeManageIt's table was removed instead"
	}
	_ = m.writeJSON(fwRollbackFile, agentprotocol.ManagedRollback{ChangeID: id, At: m.now().UTC(), Reason: printableAgent(reason, 300), OK: ok})
	_ = m.removeFile(fwPendingFile)
	if target != nil {
		_ = m.saveConfirmed(fwConfirmed{ChangeID: "", Digest: fwrules.Digest(target), At: m.now().UTC()})
	} else {
		_ = m.removeFile(fwConfirmedFile)
	}
	slog.Warn("Firewall: rolled back a change", "change", id, "reason", reason)
	return true
}

// recover runs when the agent starts: a change saved as waiting is
// restored at once when its window passed (or the file cannot be
// trusted), and otherwise when the window ends.
func (m *fwManager) recover(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadPending()
	if err != nil {
		m.restoreLocked(ctx, nil, "At start, the saved table could not be trusted: "+err.Error())
		return
	}
	if p == nil {
		return
	}
	left := p.Until.Sub(m.now())
	// A window longer than any allowed means the clock or the file is wrong.
	if left <= 0 || left > agentprotocol.MaxConfirmSeconds*time.Second {
		m.restoreLocked(ctx, p, "The agent restarted and the window had ended unconfirmed")
		return
	}
	slog.Info("Firewall: a change waits for confirmation from before a restart", "change", p.ChangeID, "until", p.Until)
	m.armLocked(p.ChangeID, left)
}

// state is WeManageIt's table as it stands, for Core.
func (m *fwManager) state(ctx context.Context) *agentprotocol.ManagedState {
	st := &agentprotocol.ManagedState{}
	st.Writable, st.Message = m.writable()
	if m.engines != nil {
		st.Engines = m.engines()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st.Engine = m.engineNow().Engine
	if p, err := m.loadPending(); p != nil {
		st.Pending = &agentprotocol.ManagedPending{ChangeID: p.ChangeID, Until: p.Until}
	} else if err != nil {
		st.Message = strings.TrimSpace(st.Message + " The saved table could not be trusted; it was or will be removed.")
	}
	var c fwConfirmed
	if m.readJSON(fwConfirmedFile, &c) == nil {
		st.Confirmed = c.ChangeID
	}
	var rb agentprotocol.ManagedRollback
	if m.readJSON(fwRollbackFile, &rb) == nil && rb.ChangeID != "" {
		st.LastRollback = &rb
	}
	if m.listable != nil && !m.listable() {
		return st
	}
	rs, digest, err := m.readTable(ctx)
	if err != nil {
		st.Digest = ""
		if st.Message == "" {
			st.Message = "Could not list WeManageIt's table: " + err.Error()
		}
		return st
	}
	st.Digest = digest
	st.Present = digest != fwrules.DigestAbsent
	st.Readable = digest != fwrules.DigestForeign
	st.Ruleset = rs
	return st
}

// Files: a 0700 directory beside the agent's identity, 0600 files written
// to a temporary file, synced and renamed into place, and read back only
// when still private to the agent.

func (m *fwManager) path(name string) string { return filepath.Join(m.dir, name) }

func (m *fwManager) writeJSON(name string, v any) error {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(m.dir, 0o700)
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(m.dir, "."+name+"-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err = f.Chmod(0o600); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	ok = true
	if err = os.Rename(tmp, m.path(name)); err != nil {
		os.Remove(tmp)
		return err
	}
	if d, err := os.Open(m.dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// readJSON reads a file the agent wrote; it refuses one that others could
// write or read, or that is not a plain file.
func (m *fwManager) readJSON(name string, v any) error {
	fi, err := os.Lstat(m.path(name))
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || !privateFile(fi) || fi.Size() > 8<<20 {
		return errors.New(name + " is not a private file of the agent")
	}
	if di, err := os.Lstat(m.dir); err != nil || !di.IsDir() || !privateFile(di) {
		return errors.New("the firewall directory is not private to the agent")
	}
	b, err := os.ReadFile(m.path(name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (m *fwManager) removeFile(name string) error {
	err := os.Remove(m.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (m *fwManager) savePending(p *fwPending) error {
	p.Sum = p.sum()
	return m.writeJSON(fwPendingFile, p)
}

// loadPending returns the change waiting for confirmation, nil when there
// is none, and an error when there is a file that cannot be trusted.
func (m *fwManager) loadPending() (*fwPending, error) {
	if _, err := os.Lstat(m.path(fwPendingFile)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p fwPending
	if err := m.readJSON(fwPendingFile, &p); err != nil {
		return nil, err
	}
	if p.Sum == "" || p.Sum != p.sum() || p.ChangeID == "" {
		return nil, errors.New("the saved change is damaged")
	}
	return &p, nil
}

func (m *fwManager) saveConfirmed(c fwConfirmed) error { return m.writeJSON(fwConfirmedFile, c) }

// printableAgent keeps text from a command safe to send: printable, at
// most n bytes.
func printableAgent(s string, n int) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "?") {
		if r == '\n' || r == '\t' || r == '\r' {
			r = ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			continue
		}
		if b.Len()+len(string(r)) > n {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
