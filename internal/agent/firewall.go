package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/platform"
)

// Limits on a firewall read.
const (
	firewallMaxOutput  = 16 << 20
	firewallLogRead    = 1 << 20
	firewallMaxEvents  = 500
	firewallCmdTimeout = 15 * time.Second
)

// firewallCommands are the only commands a firewall read runs, by name.
// Each is an argument list run without a shell, through chroot into the
// host root; nothing from Core's request becomes part of one. All of them
// only read.
var firewallCommands = map[string][]string{
	"nft":               {"nft", "-j", "list", "ruleset"},
	"iptables-save":     {"iptables-save", "-c"},
	"ip6tables-save":    {"ip6tables-save", "-c"},
	"firewalld-state":   {"firewall-cmd", "--state"},
	"firewalld-version": {"firewall-cmd", "--version"},
	"firewalld-zones":   {"firewall-cmd", "--list-all-zones"},
	"nft-version":       {"nft", "--version"},
	"fail2ban-version":  {"fail2ban-client", "version"},
	// Which Proxmox firewall runs: the nftables-based one or pve-firewall.
	"proxmox-firewall-active": {"systemctl", "is-active", "proxmox-firewall"},
}

// fwRun runs a command from firewallCommands by name and returns its
// standard output; err is set when it could not run or failed.
type fwRun func(ctx context.Context, name string) (string, error)

// firewallRunner runs firewallCommands on the host.
func (c *Client) firewallRunner() fwRun {
	root := c.config.HostRoot
	return func(ctx context.Context, name string) (string, error) {
		argv := firewallCommands[name]
		if len(argv) == 0 {
			return "", fmt.Errorf("no firewall command %q", name)
		}
		if root != "/" {
			argv = append([]string{"chroot", root}, argv...)
		}
		start := c.osCommand
		if start == nil {
			start = exec.CommandContext
		}
		ctx, cancel := context.WithTimeout(ctx, firewallCmdTimeout)
		defer cancel()
		cmd := start(ctx, argv[0], argv[1:]...)
		platform.IsolateCommand(cmd)
		base := cmd.Env
		if base == nil {
			base = os.Environ()
		}
		cmd.Env = append(base, "LANG=C", "LC_ALL=C")
		out := &capped{max: firewallMaxOutput}
		cmd.Stdout = out
		cmd.WaitDelay = 5 * time.Second
		err := cmd.Run()
		if out.cut {
			return out.buf.String(), errors.New("output too large")
		}
		return out.buf.String(), err
	}
}

// hostFile reads a file below the host root, at most max bytes.
func (c *Client) hostFile(rel string, max int64) (string, bool) {
	f, err := os.Open(filepath.Join(c.config.HostRoot, filepath.FromSlash(rel)))
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max))
	return string(b), err == nil
}

// sameNetns reports whether the agent shares the host's network namespace,
// comparing its own with that of the host's first process. ok is false
// when neither could be read.
func (c *Client) sameNetns() (same, ok bool) {
	self, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		return false, false
	}
	for _, p := range []string{filepath.Join(c.procRoot, "proc", "1", "ns", "net"), filepath.Join(c.config.HostRoot, "proc", "1", "ns", "net")} {
		if host, err := os.Readlink(p); err == nil {
			return host == self, true
		}
	}
	return false, false
}

// firewallState answers a FirewallStateTask.
func (c *Client) firewallState(ctx context.Context, task agentprotocol.Task) agentprotocol.FirewallState {
	start := time.Now()
	var in agentprotocol.FirewallStateRequest
	if len(task.Body) > 0 && (len(task.Body) > 4096 || json.Unmarshal(task.Body, &in) != nil) {
		return agentprotocol.FirewallState{State: agentprotocol.FirewallError, Message: "Invalid request", Engines: []agentprotocol.FirewallEngine{}, Rules: []agentprotocol.FirewallRule{}, Conflicts: []string{}, Published: []agentprotocol.PublishedPort{}, Events: []agentprotocol.FirewallEvent{}, CheckedAt: time.Now().UTC()}
	}
	unavailable := func(msg string) agentprotocol.FirewallState {
		return agentprotocol.FirewallState{State: agentprotocol.FirewallUnavailable, Message: msg, Engines: []agentprotocol.FirewallEngine{}, Rules: []agentprotocol.FirewallRule{}, Conflicts: []string{}, Published: []agentprotocol.PublishedPort{}, Events: []agentprotocol.FirewallEvent{}, CheckedAt: time.Now().UTC(),
			Managed: &agentprotocol.ManagedState{Message: msg}}
	}
	if c.config.HostRoot == "" {
		return unavailable("Start the agent with -host-root to read the host firewall")
	}
	if c.windows() {
		return c.windowsFirewallState(ctx, in)
	}
	same, known := c.sameNetns()
	if known && !same {
		// Reading here would show the agent container's own firewall.
		return unavailable("The agent does not share the host's network namespace; run it with network_mode: host (and pid: host) or as the native agent to read the host firewall")
	}
	h := hostSources{run: c.firewallRunner(), file: c.hostFile, binary: func(n string) bool { return hostBinary(c.config.HostRoot, n) }, dir: c.hostDir}
	if c.docker != nil {
		h.published = func(ctx context.Context) []agentprotocol.PublishedPort { return c.publishedPorts(ctx) }
	}
	res := readFirewall(ctx, h)
	if !known {
		res.Conflicts = append(res.Conflicts, "The agent could not confirm that it shares the host's network namespace; if it runs in a container without network_mode: host, these are the container's rules.")
	}
	// WeManageIt's own table (FW5), and whether this agent may change it.
	res.Managed = c.managedState(ctx)
	addEngineWrites(&res)
	if in.Logs {
		max := in.MaxEvents
		if max <= 0 || max > firewallMaxEvents {
			max = firewallMaxEvents
		}
		res.Events, res.LogCursor, res.LogSource, res.Dropped = c.firewallLogs(in.LogCursor, max)
	}
	res.TookMillis = time.Since(start).Milliseconds()
	return res
}

// addEngineWrites adds what the agent can write to the engines it read. CSF
// and APF keep their rules in iptables, which is where they are read, so
// they are listed only here.
func addEngineWrites(res *agentprotocol.FirewallState) {
	ids := slices.Clone(res.Managed.Engines)
	if !res.Managed.Writable {
		ids = nil
	}
	for _, id := range ids {
		caps := []string{agentprotocol.CapDiff, agentprotocol.CapApply, agentprotocol.CapRollback}
		switch id {
		case "", fwrules.IPTables, fwrules.CSF, fwrules.APF:
			caps = append(caps, agentprotocol.CapValidate)
		}
		if id == "" {
			id = agentprotocol.EngineNftables
		}
		at := slices.IndexFunc(res.Engines, func(e agentprotocol.FirewallEngine) bool { return e.ID == id })
		if at < 0 {
			res.Engines = append(res.Engines, agentprotocol.FirewallEngine{ID: id, State: agentprotocol.FirewallOK, Capabilities: []string{agentprotocol.CapDetect}, Policies: []agentprotocol.FirewallPolicy{}})
			at = len(res.Engines) - 1
		}
		res.Engines[at].Capabilities = append(res.Engines[at].Capabilities, caps...)
	}
}

// hostSources is how readFirewall reaches the host; tests replace it.
type hostSources struct {
	run       fwRun
	file      func(rel string, max int64) (string, bool)
	binary    func(name string) bool
	published func(ctx context.Context) []agentprotocol.PublishedPort
	// dir lists a directory below the host root (file names only).
	dir func(rel string) []string
}

// readFirewall detects the engines and reads their state, read-only.
func readFirewall(ctx context.Context, h hostSources) agentprotocol.FirewallState {
	res := agentprotocol.FirewallState{State: agentprotocol.FirewallOK, Engines: []agentprotocol.FirewallEngine{}, Rules: []agentprotocol.FirewallRule{}, Conflicts: []string{},
		Published: []agentprotocol.PublishedPort{}, Events: []agentprotocol.FirewallEvent{}, CheckedAt: time.Now().UTC()}
	engines := map[string]agentprotocol.FirewallEngine{}
	add := func(e agentprotocol.FirewallEngine) {
		if e.Capabilities == nil {
			e.Capabilities = []string{}
		}
		if e.Policies == nil {
			e.Policies = []agentprotocol.FirewallPolicy{}
		}
		engines[e.ID] = e
		res.Engines = append(res.Engines, e)
	}
	var chains []string
	// nftables, the ground truth on current kernels.
	nftRules := 0
	nft := agentprotocol.FirewallEngine{ID: agentprotocol.EngineNftables, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
	if h.binary("nft") {
		nft.Capabilities = append(nft.Capabilities, agentprotocol.CapReadState)
		if out, err := h.run(ctx, "nft"); err != nil {
			nft.State, nft.Message = agentprotocol.FirewallError, "nft list ruleset failed: "+firstLine(err.Error()+" "+out)
		} else if p, err := parseNftJSON(out); err != nil {
			nft.State, nft.Message = agentprotocol.FirewallError, err.Error()
		} else {
			nft.State, nft.Version, nft.Policies, nft.Rules = agentprotocol.FirewallOK, p.Version, p.Policies, len(p.Rules)
			if len(p.Tables) == 0 {
				nft.State, nft.Message = agentprotocol.FirewallInactive, "No nftables tables"
			}
			nftRules = len(p.Rules)
			res.Rules = append(res.Rules, p.Rules...)
			chains = append(chains, p.Chains...)
		}
		if nft.Version == "" {
			// "nftables v1.0.6 (Lester Gooch #5)".
			if out, err := h.run(ctx, "nft-version"); err == nil {
				if f := strings.Fields(out); len(f) > 1 {
					nft.Version = strings.TrimPrefix(f[1], "v")
				}
			}
		}
	}
	add(nft)
	// iptables and ip6tables.
	iptRules, backend := 0, ""
	for _, id := range []string{agentprotocol.EngineIptables, agentprotocol.EngineIp6tables} {
		e := agentprotocol.FirewallEngine{ID: id, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
		bin, cmd := "iptables-save", "iptables-save"
		if id == agentprotocol.EngineIp6tables {
			bin, cmd = "ip6tables-save", "ip6tables-save"
		}
		if h.binary(bin) {
			e.Capabilities = append(e.Capabilities, agentprotocol.CapReadState)
			if out, err := h.run(ctx, cmd); err != nil {
				e.State, e.Message = agentprotocol.FirewallError, cmd+" failed: "+firstLine(err.Error()+" "+out)
			} else {
				p := parseIptablesSave(out, id)
				e.State, e.Version, e.Backend, e.Policies, e.Rules = agentprotocol.FirewallOK, p.Version, p.Backend, p.Policies, len(p.Rules)
				if len(p.Rules) == 0 && len(p.Policies) == 0 {
					e.State = agentprotocol.FirewallInactive
				}
				if backend == "" {
					backend = p.Backend
				}
				iptRules += len(p.Rules)
				// With the nf_tables backend nft already shows these rules,
				// in its own words; both are listed so each can be compared.
				res.Rules = append(res.Rules, p.Rules...)
				chains = append(chains, p.Chains...)
			}
		}
		add(e)
	}
	// UFW, read from its files: no command, no privilege beyond reading.
	ufw := agentprotocol.FirewallEngine{ID: agentprotocol.EngineUFW, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
	if conf, ok := h.file("etc/ufw/ufw.conf", 64<<10); ok {
		ufw.Capabilities = append(ufw.Capabilities, agentprotocol.CapReadState, agentprotocol.CapReadLogs)
		defaults, _ := h.file("etc/default/ufw", 64<<10)
		v4, _ := h.file("etc/ufw/user.rules", 4<<20)
		v6, _ := h.file("etc/ufw/user6.rules", 4<<20)
		p := parseUFW(conf, defaults, v4, v6)
		ufw.State, ufw.Policies, ufw.Rules = agentprotocol.FirewallInactive, p.Policies, len(p.Rules)
		if p.Enabled {
			ufw.State = agentprotocol.FirewallOK
		}
		if p.LogLevel == "off" {
			ufw.Message = "UFW logging is off; turn it on (ufw logging low) to see blocked connections"
		}
		res.Rules = append(res.Rules, p.Rules...)
	}
	add(ufw)
	// firewalld, through firewall-cmd, which reads the running daemon.
	fwd := agentprotocol.FirewallEngine{ID: agentprotocol.EngineFirewalld, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
	if h.binary("firewall-cmd") {
		fwd.Capabilities = append(fwd.Capabilities, agentprotocol.CapReadState)
		state, _ := h.run(ctx, "firewalld-state")
		if strings.TrimSpace(state) != "running" {
			fwd.State = agentprotocol.FirewallInactive
		} else if out, err := h.run(ctx, "firewalld-zones"); err != nil {
			fwd.State, fwd.Message = agentprotocol.FirewallError, "firewall-cmd --list-all-zones failed: "+firstLine(err.Error())
		} else {
			pol, rules := firewalldRules(parseFirewalldZones(out))
			fwd.State, fwd.Policies, fwd.Rules = agentprotocol.FirewallOK, pol, len(rules)
			res.Rules = append(res.Rules, rules...)
		}
		if out, err := h.run(ctx, "firewalld-version"); err == nil {
			fwd.Version = strings.TrimSpace(out)
		}
	}
	add(fwd)
	// Docker's chains and published ports.
	dockerChains := 0
	for _, ch := range chains {
		if ch == "DOCKER" || ch == "DOCKER-USER" || strings.HasPrefix(ch, "DOCKER-") {
			dockerChains++
		}
	}
	if h.published != nil {
		res.Published = h.published(ctx)
	}
	docker := agentprotocol.FirewallEngine{ID: agentprotocol.EngineDocker, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
	if dockerChains > 0 || len(res.Published) > 0 {
		docker.State, docker.Capabilities = agentprotocol.FirewallOK, append(docker.Capabilities, agentprotocol.CapReadState)
		for _, r := range res.Rules {
			if strings.HasPrefix(r.Chain, "DOCKER") {
				docker.Rules++
			}
		}
		if dockerChains == 0 {
			docker.Message = "Docker publishes ports but its chains were not found"
		}
	}
	add(docker)
	// Fail2ban and CrowdSec: detected here; their bans are read by Core's
	// Fail2ban module and CrowdSec integration, not by this task.
	f2b := agentprotocol.FirewallEngine{ID: agentprotocol.EngineFail2ban, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
	if h.binary("fail2ban-client") {
		f2b.State, f2b.Capabilities = agentprotocol.FirewallOK, append(f2b.Capabilities, agentprotocol.CapReadBans)
		if out, err := h.run(ctx, "fail2ban-version"); err == nil {
			f2b.Version = parseFail2banVersion(out)
		}
	}
	add(f2b)
	cs := agentprotocol.FirewallEngine{ID: agentprotocol.EngineCrowdSec, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
	if h.binary("cscli") || h.binary("crowdsec") || h.binary("crowdsec-firewall-bouncer") {
		cs.State, cs.Capabilities = agentprotocol.FirewallOK, append(cs.Capabilities, agentprotocol.CapReadBans)
		if !h.binary("crowdsec-firewall-bouncer") {
			cs.Message = "No CrowdSec firewall bouncer found on the host"
		}
	}
	add(cs)
	readPVEFirewall(ctx, h, &res, add)
	if len(res.Rules) > agentprotocol.MaxFirewallRules {
		res.Rules, res.Truncated = res.Rules[:agentprotocol.MaxFirewallRules], true
	}
	res.Controlling, res.Conflicts = stackOf(engines, res.Published, backend, nftRules, iptRules)
	if pve, ok := engines[agentprotocol.EngineProxmox]; ok && pve.State == agentprotocol.FirewallOK {
		// The Proxmox firewall writes the host's chains itself.
		if slices.Contains([]string{"", agentprotocol.EngineNftables, agentprotocol.EngineIptables, agentprotocol.EngineIp6tables, agentprotocol.EngineUFW}, res.Controlling) {
			res.Controlling = agentprotocol.EngineProxmox
		}
		if u := engines[agentprotocol.EngineUFW]; u.State != agentprotocol.FirewallNotInstalled {
			res.Conflicts = append(res.Conflicts, "UFW is installed beside the Proxmox VE firewall: both write the host's rules, and either can undo the other. Remove UFW from Proxmox hosts.")
		}
	}
	res.Digest = firewallDigest(res)
	return res
}

// firewallDigest hashes engines and rules without their counters.
func firewallDigest(res agentprotocol.FirewallState) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, e := range res.Engines {
		_ = enc.Encode(e)
	}
	for _, r := range res.Rules {
		r.Packets, r.Bytes = 0, 0
		_ = enc.Encode(r)
	}
	_ = enc.Encode(res.Published)
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// publishedPorts lists the ports Docker publishes on the host.
func (c *Client) publishedPorts(ctx context.Context) []agentprotocol.PublishedPort {
	out := []agentprotocol.PublishedPort{}
	var list []struct {
		Names []string
		Ports []struct {
			IP          string
			PrivatePort int
			PublicPort  int
			Type        string
		}
	}
	if err := c.dockerJSON(ctx, "GET", "/containers/json", nil, &list); err != nil {
		return out
	}
	for _, ct := range list {
		name := ""
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		for _, p := range ct.Ports {
			if p.PublicPort > 0 {
				out = append(out, agentprotocol.PublishedPort{Container: name, HostIP: p.IP, HostPort: p.PublicPort, Port: p.PrivatePort, Proto: p.Type})
			}
		}
	}
	return out
}

// firewallLogFiles are where firewall log lines are looked for, in order.
// journald's binary journal is not read.
var firewallLogFiles = []string{"var/log/pve-firewall.log", "var/log/ufw.log", "var/log/kern.log", "var/log/messages", "var/log/syslog"}

// firewallLogs reads firewall log lines written since cursor ("file|inode|
// offset"), at most firewallLogRead bytes, and keeps at most max events,
// spread evenly over what it read; dropped counts the rest. An empty
// cursor starts at the end of the file, so nothing old is read.
func (c *Client) firewallLogs(cursor string, max int) (events []agentprotocol.FirewallEvent, next, source string, dropped int) {
	events = []agentprotocol.FirewallEvent{}
	file := ""
	files := firewallLogFiles
	if c.windows() {
		files = windowsLogFiles
	}
	for _, f := range files {
		if st, err := os.Stat(filepath.Join(c.config.HostRoot, filepath.FromSlash(f))); err == nil && st.Mode().IsRegular() {
			file = f
			break
		}
	}
	if file == "" {
		return events, "", "", 0
	}
	path := filepath.Join(c.config.HostRoot, filepath.FromSlash(file))
	f, err := os.Open(path)
	if err != nil {
		return events, cursor, file, 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return events, cursor, file, 0
	}
	ino, _ := fileInode(st)
	inode := strconv.FormatUint(ino, 10)
	size := st.Size()
	offset := size
	if parts := strings.Split(cursor, "|"); len(parts) == 3 && parts[0] == file && parts[1] == inode {
		if n, err := strconv.ParseInt(parts[2], 10, 64); err == nil && n <= size {
			offset = n
		}
	} else if len(parts) == 3 && parts[0] == file {
		// The file was rotated: read the new one from its start.
		offset = 0
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return events, cursor, file, 0
	}
	buf, _ := io.ReadAll(io.LimitReader(f, firewallLogRead))
	// Only whole lines; the rest is read next time.
	if i := strings.LastIndexByte(string(buf), '\n'); i >= 0 {
		buf = buf[:i+1]
	} else {
		buf = nil
	}
	next = file + "|" + inode + "|" + strconv.FormatInt(offset+int64(len(buf)), 10)
	loc := c.fail2banLocation("host")
	year := time.Now().In(loc).Year()
	var all []agentprotocol.FirewallEvent
	sc := bufio.NewScanner(strings.NewReader(string(buf)))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		ev, ok := parseFirewallLogLine(sc.Text(), year, loc)
		if c.windows() {
			ev, ok = parseWindowsFirewallLine(sc.Text(), time.Local)
		}
		if ok {
			if ev.At.IsZero() {
				ev.At = time.Now().UTC()
			}
			all = append(all, ev)
		}
	}
	events, dropped = sampleEvents(all, max)
	return events, next, file, dropped
}

// sampleEvents keeps at most max of events, evenly spread, and says how
// many it left out.
func sampleEvents(all []agentprotocol.FirewallEvent, max int) ([]agentprotocol.FirewallEvent, int) {
	if len(all) <= max {
		if all == nil {
			all = []agentprotocol.FirewallEvent{}
		}
		return all, 0
	}
	out := make([]agentprotocol.FirewallEvent, 0, max)
	step := float64(len(all)) / float64(max)
	for i := 0; i < max; i++ {
		out = append(out, all[int(float64(i)*step)])
	}
	return out, len(all) - max
}
