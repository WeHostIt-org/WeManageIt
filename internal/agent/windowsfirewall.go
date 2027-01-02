package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/winps"
)

// Windows Defender Firewall in the forms of the host firewall
// (docs/FIREWALL.md): what it allows, WeManageIt's own group of rules, which
// goes through the same checks, confirmation and rollback as on Linux
// (fwmanage.go), and what listens.

// windowsRule is a rule as firewall.ps1 answers it.
type windowsRule struct {
	Name, Description, App, Service, LocalPorts, RemotePorts, Local, Remote, Interfaces, Group string
	Protocol, Profiles                                                                         int
	Incoming, Allow, Enabled                                                                   bool
}

type windowsFirewall struct {
	Running  bool
	Profiles []struct {
		Name, Inbound, Outbound, Log            string
		Enabled, LocalRules, LogBlocked, Active bool
	}
	Rules  []windowsRule
	Policy []string
}

func readWindowsFirewall(ctx context.Context, action string) (windowsFirewall, error) {
	var w windowsFirewall
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	err := winps.Run(ctx, "firewall", map[string]string{"action": action}, &w)
	return w, err
}

// why says what keeps rules made on the computer from counting, "" when
// nothing does.
func (w windowsFirewall) why() string {
	if !w.Running {
		return "Windows Firewall does not run on this computer"
	}
	for _, p := range w.Profiles {
		switch {
		case p.Active && !p.Enabled:
			return "Windows Firewall is off for the network this computer is in (" + p.Name + ")"
		case p.Active && !p.LocalRules:
			return "Group Policy leaves out the rules made on this computer; change its firewall there"
		}
	}
	return ""
}

// windowsFirewallLook keeps whether rules count for a minute, since every
// answer asks for it several times.
type windowsFirewallLook struct {
	mu        sync.Mutex
	why       string
	at        time.Time
	listening windowsListening
	heard     time.Time
}

func (c *Client) windowsFirewallWhy() string {
	l := &c.winLook
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.at) > time.Minute {
		w, err := readWindowsFirewall(context.Background(), "profiles")
		if l.why, l.at = w.why(), time.Now(); err != nil {
			l.why = "Windows Firewall could not be read: " + err.Error()
		}
	}
	return l.why
}

// windowsListening is the answer of listening.ps1.
type windowsListening struct {
	Sockets []agentprotocol.ListeningSocket
	Desktop int
	DNS     []string
}

// windowsListens reads what listens, at most once in ten seconds.
func (c *Client) windowsListens(ctx context.Context) (windowsListening, error) {
	l := &c.winLook
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.heard) < 10*time.Second {
		return l.listening, nil
	}
	var w windowsListening
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := winps.Run(ctx, "listening", nil, &w); err != nil {
		return w, err
	}
	l.listening, l.heard = w, time.Now()
	return w, nil
}

// windowsExposure is exposureListen on Windows.
func (c *Client) windowsExposure(ctx context.Context, most int) agentprotocol.ExposureListen {
	start := time.Now()
	w, err := c.windowsListens(ctx)
	if err != nil {
		return emptyListen(agentprotocol.ExposureError, err.Error())
	}
	if most <= 0 || most > agentprotocol.MaxListenSockets {
		most = agentprotocol.MaxListenSockets
	}
	res := emptyListen(agentprotocol.ExposureOK, "")
	seen := map[string]bool{}
	for _, s := range w.Sockets {
		key := s.Proto + "|" + s.Address + "|" + strconv.Itoa(s.Port)
		if _, err := netip.ParseAddr(s.Address); err != nil || seen[key] || s.Port <= 0 {
			continue
		}
		seen[key] = true
		if len(res.Sockets) >= most {
			res.Truncated = true
			break
		}
		res.Sockets = append(res.Sockets, s)
	}
	slices.SortStableFunc(res.Sockets, func(a, b agentprotocol.ListeningSocket) int { return a.Port - b.Port })
	var cut bool
	res.Addresses, cut = interfaceAddresses(net.Interfaces, func(i net.Interface) ([]net.Addr, error) { return i.Addrs() })
	res.Truncated = res.Truncated || cut
	res.TookMillis = time.Since(start).Milliseconds()
	return res
}

// windowsWaysIn are the ports people sign in through: Remote Desktop when it
// is on, and OpenSSH when it listens.
func (c *Client) windowsWaysIn(ctx context.Context) []int {
	w, err := c.windowsListens(ctx)
	if err != nil {
		return []int{3389}
	}
	var out []int
	if w.Desktop > 0 && w.Desktop <= 65535 {
		out = append(out, w.Desktop)
	}
	for _, s := range w.Sockets {
		if s.Proto == "tcp" && s.Process == "sshd" && !slices.Contains(out, s.Port) {
			out = append(out, s.Port)
		}
	}
	return out
}

var windowsProtocols = map[int]string{1: "icmp", 2: "igmp", 6: "tcp", 17: "udp", 47: "gre", 50: "esp", 51: "ah", 58: "icmpv6", 256: ""}

func windowsProfiles(mask int) string {
	if mask&7 == 7 {
		return "Every network"
	}
	var out []string
	for i, name := range []string{"Domain", "Private", "Public"} {
		if mask&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return strings.Join(out, ", ")
}

func star(s string) string {
	if s == "*" {
		return ""
	}
	return s
}

// shown is a rule in the normalised model.
func (r windowsRule) shown() agentprotocol.FirewallRule {
	protocol, known := windowsProtocols[r.Protocol]
	if !known {
		protocol = strconv.Itoa(r.Protocol)
	}
	out := agentprotocol.FirewallRule{Engine: fwrules.Windows, Table: printableAgent(r.Group, 100), Chain: windowsProfiles(r.Profiles), Direction: "in", Action: "drop", Proto: protocol, Comment: printableAgent(r.Name, 200),
		NativeID: printableAgent(r.Name, 200), Expressed: r.App == "" && r.Service == "" && (r.Interfaces == "" || r.Interfaces == "All")}
	if r.Allow {
		out.Action = "accept"
	}
	out.Source, out.Destination, out.Ports, out.SourcePorts = star(r.Remote), star(r.Local), star(r.LocalPorts), star(r.RemotePorts)
	if !r.Incoming {
		out.Direction, out.Source, out.Destination, out.Ports, out.SourcePorts = "out", star(r.Local), star(r.Remote), star(r.RemotePorts), star(r.LocalPorts)
	}
	native := []string{r.Name}
	for _, x := range [][2]string{{"program", r.App}, {"service", r.Service}, {"interfaces", star(strings.Replace(r.Interfaces, "All", "*", 1))}} {
		if x[1] != "" {
			native = append(native, x[0]+" "+x[1])
		}
	}
	out.Native = printableAgent(strings.Join(native, "; "), 400)
	return out
}

// policyRule reads a rule of Group Policy, kept as
// "v2.31|Action=Block|Active=TRUE|Dir=In|Protocol=6|LPort=445|Name=SMB|".
func policyRule(s string) (r windowsRule, ok bool) {
	r.Protocol, r.Profiles = 256, 7
	profiles := 0
	join := func(to *string, v string) {
		if *to != "" {
			*to += ","
		}
		*to += v
	}
	active := false
	for f := range strings.SplitSeq(s, "|") {
		k, v, _ := strings.Cut(f, "=")
		switch k {
		case "Action":
			r.Allow = v == "Allow"
		case "Active":
			active = strings.EqualFold(v, "TRUE")
		case "Dir":
			r.Incoming, ok = v == "In", true
		case "Protocol":
			r.Protocol, _ = strconv.Atoi(v)
		case "Profile":
			profiles |= map[string]int{"Domain": 1, "Private": 2, "Public": 4}[v]
		case "LPort", "LPort2_10":
			join(&r.LocalPorts, v)
		case "RPort", "RPort2_10":
			join(&r.RemotePorts, v)
		case "LA4", "LA6":
			join(&r.Local, v)
		case "RA4", "RA6", "RA42", "RA62":
			join(&r.Remote, v)
		case "App":
			r.App = v
		case "Svc":
			r.Service = v
		case "Name":
			r.Name = v
		}
	}
	if profiles != 0 {
		r.Profiles = profiles
	}
	r.Group = "Group Policy"
	return r, ok && active
}

// windowsFirewallState is firewallState on Windows.
func (c *Client) windowsFirewallState(ctx context.Context, in agentprotocol.FirewallStateRequest) agentprotocol.FirewallState {
	start := time.Now()
	res := agentprotocol.FirewallState{State: agentprotocol.FirewallOK, Engines: []agentprotocol.FirewallEngine{}, Rules: []agentprotocol.FirewallRule{}, Conflicts: []string{}, Published: []agentprotocol.PublishedPort{},
		Events: []agentprotocol.FirewallEvent{}, Controlling: fwrules.Windows, CheckedAt: start.UTC()}
	w, err := readWindowsFirewall(ctx, "read")
	if err != nil {
		res.State, res.Message, res.Managed = agentprotocol.FirewallError, err.Error(), &agentprotocol.ManagedState{Message: err.Error()}
		return res
	}
	e := agentprotocol.FirewallEngine{ID: fwrules.Windows, State: agentprotocol.FirewallOK, Capabilities: []string{agentprotocol.CapDetect, agentprotocol.CapReadState, agentprotocol.CapReadLogs}, Policies: []agentprotocol.FirewallPolicy{}}
	logged := false
	for _, p := range w.Profiles {
		logged = logged || p.Active && p.LogBlocked
		for _, d := range [][2]string{{"in", p.Inbound}, {"out", p.Outbound}} {
			policy := "accept"
			if p.Enabled && d[1] == "Block" {
				policy = "drop"
			}
			e.Policies = append(e.Policies, agentprotocol.FirewallPolicy{Scope: p.Name, Direction: d[0], Policy: policy})
		}
		if p.Enabled && !p.LocalRules {
			res.Conflicts = append(res.Conflicts, "Group Policy leaves out the rules made on this computer while it is in a "+p.Name+" network.")
		}
	}
	if e.Message = w.why(); e.Message != "" {
		e.State = agentprotocol.FirewallInactive
	} else if !logged {
		e.Message = "Windows does not log what it blocks; turn on logging of dropped packets for the network profile to see it here"
	}
	for _, s := range w.Policy {
		if r, ok := policyRule(s); ok {
			w.Rules = append(w.Rules, r)
		}
	}
	e.Rules = len(w.Rules)
	for _, r := range w.Rules {
		if len(res.Rules) >= agentprotocol.MaxFirewallRules {
			res.Truncated = true
			break
		}
		res.Rules = append(res.Rules, r.shown())
	}
	res.Engines = append(res.Engines, e)
	res.Managed = c.managedState(ctx)
	addEngineWrites(&res)
	raw, _ := json.Marshal([]any{res.Engines, res.Rules})
	sum := sha256.Sum256(raw)
	res.Digest = hex.EncodeToString(sum[:])
	if in.Logs {
		most := in.MaxEvents
		if most <= 0 || most > firewallMaxEvents {
			most = firewallMaxEvents
		}
		res.Events, res.LogCursor, res.LogSource, res.Dropped = c.firewallLogs(in.LogCursor, most)
	}
	res.TookMillis = time.Since(start).Milliseconds()
	return res
}

// windowsLogFiles are where Windows Firewall logs: its default, and the
// names that security baselines give one for each network.
var windowsLogFiles = []string{"Windows/System32/LogFiles/Firewall/pfirewall.log", "Windows/System32/LogFiles/Firewall/publicfw.log", "Windows/System32/LogFiles/Firewall/domainfw.log", "Windows/System32/LogFiles/Firewall/privatefw.log"}

// parseWindowsFirewallLine reads "2027-01-02 10:11:12 DROP TCP 203.0.113.5
// 10.0.0.4 51234 445 ...", with the computer's own time.
func parseWindowsFirewallLine(line string, loc *time.Location) (agentprotocol.FirewallEvent, bool) {
	f := strings.Fields(line)
	if len(f) < 8 || f[2] != "DROP" {
		return agentprotocol.FirewallEvent{}, false
	}
	at, err := time.ParseInLocation("2006-01-02 15:04:05", f[0]+" "+f[1], loc)
	source, err1 := netip.ParseAddr(f[4])
	to, err2 := netip.ParseAddr(f[5])
	if err != nil || err1 != nil || err2 != nil {
		return agentprotocol.FirewallEvent{}, false
	}
	port, _ := strconv.Atoi(f[7])
	return agentprotocol.FirewallEvent{At: at.UTC(), Action: "drop", Source: source.String(), Destination: to.String(), Port: port, Proto: strings.ToLower(f[3])}, true
}

// windowsEngine writes rule sets to WeManageIt's group of rules.
type windowsEngine struct{}

func (windowsEngine) Load(ctx context.Context, rs *fwrules.Ruleset) error {
	rules := []fwrules.WinRule{}
	if rs != nil {
		rules = fwrules.WindowsRules(*rs)
		// Loading what is there again would put each rule beside itself.
		if live, err := (windowsEngine{}).Live(ctx, rs); err == nil && live == fwrules.Digest(rs) {
			return nil
		}
		if live, err := readWindowsFirewall(ctx, "own"); err == nil && slices.ContainsFunc(live.Rules, func(r windowsRule) bool {
			return len(rules) > 0 && strings.HasPrefix(r.Name, rules[0].Name[:len(fwrules.WindowsGroup)+9])
		}) {
			// The same rule set, changed by hand: take it out first.
			if err := loadWindowsRules(ctx, nil); err != nil {
				return err
			}
		}
	}
	return loadWindowsRules(ctx, rules)
}

func loadWindowsRules(ctx context.Context, rules []fwrules.WinRule) error {
	if rules == nil {
		rules = []fwrules.WinRule{}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var ok struct{ OK bool }
	if err := winps.Run(ctx, "firewall", map[string]any{"action": "load", "rules": rules}, &ok); err != nil {
		return err
	}
	if !ok.OK {
		return errors.New("Windows did not say that it took the rules")
	}
	return nil
}

func (windowsEngine) Live(ctx context.Context, rs *fwrules.Ruleset) (string, error) {
	w, err := readWindowsFirewall(ctx, "own")
	if err != nil {
		return "", err
	}
	if len(w.Rules) == 0 {
		// A rule set without rules is there when nothing else is.
		if rs != nil && len(rs.Rules) == 0 {
			return fwrules.Digest(rs), nil
		}
		return fwrules.DigestAbsent, nil
	}
	if rs == nil {
		return fwrules.DigestForeign, nil
	}
	have := map[string]windowsRule{}
	for _, r := range w.Rules {
		have[r.Name] = r
	}
	want := fwrules.WindowsRules(*rs)
	if len(want) != len(w.Rules) || len(have) != len(want) {
		return fwrules.DigestForeign, nil
	}
	for _, x := range want {
		if r, ok := have[x.Name]; !ok || !r.is(x) {
			return fwrules.DigestForeign, nil
		}
	}
	return fwrules.Digest(rs), nil
}

// is says whether a rule is still the one that was written.
func (r windowsRule) is(x fwrules.WinRule) bool {
	remote, ok := fwrules.WindowsAddresses(r.Remote)
	local, localOK := fwrules.WindowsAddresses(r.Local)
	ports, other := star(r.LocalPorts), star(r.RemotePorts)
	if !r.Incoming {
		ports, other = other, ports
	}
	return ok && localOK && local == "" && remote == x.Remote && ports == x.Ports && other == "" && r.Protocol == x.Protocol && r.Allow == x.Allow && r.Incoming == (x.Direction == fwrules.In) &&
		r.Enabled && r.App == "" && r.Service == "" && r.Profiles&7 == 7 && (r.Interfaces == "" || r.Interfaces == "All")
}

// windowsProbes are the DNS servers Windows asks.
func (c *Client) windowsProbes(ctx context.Context) []fwrules.Probe {
	var out []fwrules.Probe
	w, _ := c.windowsListens(ctx)
	for _, s := range w.DNS {
		// Windows lists the site-local addresses that nobody has used for
		// twenty years.
		a, err := netip.ParseAddr(s)
		if err != nil || a.IsLoopback() || strings.HasPrefix(a.String(), "fec0:") || len(out) >= 8 {
			continue
		}
		a = a.Unmap().WithZone("")
		for _, proto := range []string{fwrules.UDP, fwrules.TCP} {
			out = append(out, fwrules.Probe{Name: fmt.Sprintf("DNS to %s", a), Direction: fwrules.Out, Proto: proto, Remote: a.String(), Port: 53})
		}
	}
	return out
}
