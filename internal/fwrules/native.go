package fwrules

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Rule sets written for another engine. WeManageIt's rules come before the
// engine's own, and traffic none of them decides goes on to those rules and
// the engine's default. Each engine has one place of its own for them:
//
//   - iptables: the chains WMI-INPUT, WMI-OUTPUT and WMI-DOCKER, jumped to
//     first from INPUT and OUTPUT, and from Docker's DOCKER-USER;
//   - csf and apf: the same chains, loaded again by the engine's own hook
//     script whenever it rebuilds its rules;
//   - ufw: marked lines in /etc/ufw/before.rules and before6.rules, the
//     files UFW keeps for rules like these;
//   - firewalld: two policies of its own, wmi-managed-in and -out;
//   - windows: rules of a group of their own (windows.go).
const (
	UFW       = "ufw"
	Firewalld = "firewalld"
	IPTables  = "iptables"
	CSF       = "csf"
	APF       = "apf"
)

// NativeEngines are the engines besides WeManageIt's own table.
var NativeEngines = []string{UFW, Firewalld, IPTables, CSF, APF, Windows}

// EngineName is an engine as people know it.
func EngineName(id string) string {
	if name := DeviceName(id); name != "" {
		return name
	}
	return map[string]string{"": "WeManageIt's own nftables table", UFW: "UFW", Firewalld: "firewalld", IPTables: "iptables", CSF: "CSF", APF: "APF", Windows: "Windows Firewall"}[id]
}

// KnownEngine reports whether a rule set may be written for an engine.
func KnownEngine(id string) bool { return EngineName(id) != "" }

// UsesChains reports whether an engine's rules live in WeManageIt's iptables
// chains.
func UsesChains(engine string) bool { return engine == IPTables || engine == CSF || engine == APF }

// engineTakes refuses a rule the engine cannot say.
func engineTakes(engine string, r Rule) error {
	if DeviceName(engine) != "" {
		return deviceTakes(engine, r)
	}
	switch {
	case len(r.Local) > 0:
		return errors.New("only appliances take addresses on this side; a Server's rules are about the Server itself")
	case r.Direction == Container && (r.Proto == ICMP || r.Proto == ICMPv6):
		return errors.New("Docker publishes tcp and udp ports only")
	case engine == Windows && r.Direction == Container:
		return errors.New("Windows Firewall has no rules for containers")
	case engine == Windows && r.Action == Reject:
		return errors.New("Windows Firewall blocks without an answer; use drop")
	case engine == Windows && r.Interface != "":
		return errors.New("Windows Firewall rules here are for every network; leave the interface out")
	case engine == Windows && r.Log:
		return errors.New("Windows logs what it blocks for a whole network profile, not for one rule; turn it on in Windows")
	case r.Direction == Container && (engine == UFW || engine == Firewalld):
		return fmt.Errorf("%s does not filter the ports Docker publishes; use WeManageIt's own table or iptables for them", EngineName(engine))
	case r.Interface != "" && engine == Firewalld:
		return errors.New("firewalld's policies name zones, not interfaces; leave the interface out")
	}
	return nil
}

// WeManageIt's iptables chains, and the chains they are jumped to from.
const (
	ChainIn     = "WMI-INPUT"
	ChainOut    = "WMI-OUTPUT"
	ChainDocker = "WMI-DOCKER"
	DockerUser  = "DOCKER-USER"
)

// Markers around WeManageIt's lines in a file that is not its own.
const (
	BlockBegin = "# BEGIN WeManageIt: rules managed at WeManageIt, replaced whole"
	BlockEnd   = "# END WeManageIt"
)

// Files of the engines, on the host.
const (
	UFWBefore      = "/etc/ufw/before.rules"
	UFWBefore6     = "/etc/ufw/before6.rules"
	FirewalldIn    = "/etc/firewalld/policies/wmi-managed-in.xml"
	FirewalldOut   = "/etc/firewalld/policies/wmi-managed-out.xml"
	ChainRulesDir  = "/etc/wemanageit-firewall"
	ChainRules4    = ChainRulesDir + "/rules.v4"
	ChainRules6    = ChainRulesDir + "/rules.v6"
	maxMultiPorts  = 15 // iptables' multiport takes 15 ports; a range counts twice
	firstPriority  = -32000
	policyPriority = -100
)

// renderNative is everything the agent writes for a rule set, file by
// file, for the preview and the digest both sides compare.
func renderNative(rs Ruleset) string {
	var b strings.Builder
	part := func(name, text string) { b.WriteString("# " + name + "\n" + text) }
	if DeviceName(rs.Engine) != "" {
		for _, item := range DeviceRules(rs, "") {
			b.WriteString(item + "\n")
		}
		return b.String()
	}
	switch rs.Engine {
	case Windows:
		part("Windows Firewall, group "+WindowsGroup, windowsText(rs))
	case UFW:
		part(UFWBefore, UFWBlock(rs, false))
		part(UFWBefore6, UFWBlock(rs, true))
	case Firewalld:
		part(FirewalldIn, FirewalldPolicy(rs, In))
		part(FirewalldOut, FirewalldPolicy(rs, Out))
	default:
		part("iptables", ChainScript(rs, false))
		part("ip6tables", ChainScript(rs, true))
	}
	return b.String()
}

// usesDocker reports whether a rule set has rules about published ports.
func usesDocker(rs Ruleset) bool {
	for _, r := range rs.Rules {
		if r.Direction == Container {
			return true
		}
	}
	return false
}

// Jumps are the chains a rule set's own chains are jumped to from, as
// [from, to].
func Jumps(rs Ruleset) [][2]string {
	out := [][2]string{{"INPUT", ChainIn}, {"OUTPUT", ChainOut}}
	if usesDocker(rs) {
		out = append(out, [2]string{DockerUser, ChainDocker})
	}
	return out
}

// ChainLines are the rules of WeManageIt's chains exactly as iptables-save
// prints them, so what is live can be compared with what was written.
func ChainLines(rs Ruleset, v6 bool) []string {
	out := []string{}
	pre := func(chain, iface string) {
		if iface != "" {
			out = append(out, "-A "+chain+" "+iface+" lo -j RETURN")
		}
		out = append(out, "-A "+chain+" -m conntrack --ctstate RELATED,ESTABLISHED -j RETURN")
	}
	pre(ChainIn, "-i")
	out = append(out, iptRules(rs, In, ChainIn, v6)...)
	pre(ChainOut, "-o")
	out = append(out, iptRules(rs, Out, ChainOut, v6)...)
	if usesDocker(rs) {
		pre(ChainDocker, "")
		out = append(out, iptRules(rs, Container, ChainDocker, v6)...)
	}
	return out
}

// ChainScript is what "iptables-restore --noflush" loads: naming a chain
// empties it, so WeManageIt's are replaced whole in one commit and no other
// chain is touched.
func ChainScript(rs Ruleset, v6 bool) string {
	var b strings.Builder
	b.WriteString("*filter\n")
	for _, j := range Jumps(rs) {
		b.WriteString(":" + j[1] + " - [0:0]\n")
	}
	for _, l := range ChainLines(rs, v6) {
		b.WriteString(l + "\n")
	}
	b.WriteString("COMMIT\n")
	return b.String()
}

// UFWBlock is WeManageIt's marked lines in UFW's before.rules (before6.rules
// for IPv6), inside its *filter table.
func UFWBlock(rs Ruleset, v6 bool) string {
	in, out := "ufw-before-input", "ufw-before-output"
	if v6 {
		in, out = "ufw6-before-input", "ufw6-before-output"
	}
	lines := append([]string{BlockBegin}, iptRules(rs, In, in, v6)...)
	lines = append(append(lines, iptRules(rs, Out, out, v6)...), BlockEnd)
	return strings.Join(lines, "\n") + "\n"
}

// iptRules renders one direction's rules for one address family.
func iptRules(rs Ruleset, dir, chain string, v6 bool) []string {
	out := []string{}
	for _, r := range rs.Rules {
		if r.Direction != dir || r.Proto == ICMP && v6 || r.Proto == ICMPv6 && !v6 {
			continue
		}
		remotes := []string{""}
		if len(r.Remote) > 0 {
			remotes = nil
			for _, a := range r.Remote {
				if p, err := ParsePrefix(a); err == nil && p.Addr().Is6() == v6 {
					remotes = append(remotes, p.String())
				}
			}
		}
		comment := commentPrefix + r.ID
		if r.Comment != "" {
			comment += " " + r.Comment
		}
		for _, remote := range remotes {
			for _, ports := range iptPorts(r) {
				l := "-A " + chain
				addr, iface := " -s ", " -i "
				if dir == Out {
					addr, iface = " -d ", " -o "
				}
				// Every address is what iptables-save leaves out.
				if remote != "" && remote != "0.0.0.0/0" && remote != "::/0" {
					l += addr + remote
				}
				if r.Interface != "" {
					l += iface + strings.Replace(r.Interface, "*", "+", 1)
				}
				if r.Proto != "" {
					l += " -p " + l4Name(r.Proto)
				}
				l += ports + ` -m comment --comment "` + comment + `"`
				if r.Log {
					out = append(out, l+` -j LOG --log-prefix "`+commentPrefix+r.ID+` "`)
				}
				switch r.Action {
				case Accept:
					l += " -j ACCEPT"
				case Reject:
					l += " -j REJECT --reject-with icmp-port-unreachable"
					if v6 {
						l = strings.Replace(l, "icmp-port", "icmp6-port", 1)
					}
				default:
					l += " -j DROP"
				}
				out = append(out, l)
			}
		}
	}
	return out
}

// iptPorts are a rule's port matches, one for each iptables rule it needs.
func iptPorts(r Rule) []string {
	text := func(p PortRange) string {
		if p.From == p.To {
			return strconv.Itoa(p.From)
		}
		return strconv.Itoa(p.From) + ":" + strconv.Itoa(p.To)
	}
	if r.Direction == Container {
		// Connection tracking matches one port or range at a time.
		if len(r.Ports) == 0 {
			return []string{" -m conntrack --ctstate DNAT"}
		}
		var out []string
		for _, p := range r.Ports {
			out = append(out, " -m conntrack --ctstate DNAT --ctorigdstport "+text(p))
		}
		return out
	}
	switch len(r.Ports) {
	case 0:
		return []string{""}
	case 1:
		return []string{" -m " + r.Proto + " --dport " + text(r.Ports[0])}
	}
	var out, group []string
	used := 0
	flush := func() {
		if len(group) > 0 {
			out = append(out, " -m multiport --dports "+strings.Join(group, ","))
		}
		group, used = nil, 0
	}
	for _, p := range r.Ports {
		size := 1
		if p.From != p.To {
			size = 2
		}
		if used+size > maxMultiPorts {
			flush()
		}
		group, used = append(group, text(p)), used+size
	}
	flush()
	return out
}

// FirewalldPolicy is one of WeManageIt's two firewalld policies: from every
// zone to the host, or from the host to every zone. Its negative priority
// puts it before the zones, and its rules keep their order by priority.
func FirewalldPolicy(rs Ruleset, dir string) string {
	type address struct {
		Address string `xml:"address,attr"`
	}
	type port struct {
		Port     string `xml:"port,attr"`
		Protocol string `xml:"protocol,attr"`
	}
	type value struct {
		Value string `xml:"value,attr"`
	}
	type prefix struct {
		Prefix string `xml:"prefix,attr"`
	}
	type empty struct{}
	type rule struct {
		Priority    int      `xml:"priority,attr"`
		Family      string   `xml:"family,attr,omitempty"`
		Source      *address `xml:"source"`
		Destination *address `xml:"destination"`
		Port        *port    `xml:"port"`
		Protocol    *value   `xml:"protocol"`
		Log         *prefix  `xml:"log"`
		Accept      *empty   `xml:"accept"`
		Reject      *empty   `xml:"reject"`
		Drop        *empty   `xml:"drop"`
	}
	type zone struct {
		Name string `xml:"name,attr"`
	}
	type policy struct {
		XMLName     xml.Name `xml:"policy"`
		Priority    int      `xml:"priority,attr"`
		Target      string   `xml:"target,attr"`
		Short       string   `xml:"short"`
		Description string   `xml:"description"`
		Ingress     zone     `xml:"ingress-zone"`
		Egress      zone     `xml:"egress-zone"`
		Rules       []rule   `xml:"rule"`
	}
	p := policy{Priority: policyPriority, Target: "CONTINUE", Short: "WeManageIt, Incoming", Description: "Rules managed at WeManageIt. Changes made here are replaced.", Ingress: zone{"ANY"}, Egress: zone{"HOST"}}
	if dir == Out {
		p.Short, p.Ingress, p.Egress = "WeManageIt, Outgoing", zone{"HOST"}, zone{"ANY"}
	}
	priority := firstPriority
	for _, r := range rs.Rules {
		if r.Direction != dir {
			continue
		}
		priority++
		base := rule{Priority: priority}
		switch r.Action {
		case Accept:
			base.Accept = &empty{}
		case Reject:
			base.Reject = &empty{}
		default:
			base.Drop = &empty{}
		}
		if r.Log {
			base.Log = &prefix{commentPrefix + r.ID + " "}
		}
		remotes := r.Remote
		if len(remotes) == 0 {
			remotes = []string{""}
		}
		for _, a := range remotes {
			one := base
			if a != "" {
				pfx, _ := ParsePrefix(a)
				one.Family = "ipv4"
				if pfx.Addr().Is6() {
					one.Family = "ipv6"
				}
				if dir == Out {
					one.Destination = &address{a}
				} else {
					one.Source = &address{a}
				}
			}
			switch {
			case len(r.Ports) > 0:
				for _, pr := range r.Ports {
					x := one
					text := strconv.Itoa(pr.From)
					if pr.To != pr.From {
						text += "-" + strconv.Itoa(pr.To)
					}
					x.Port = &port{text, r.Proto}
					p.Rules = append(p.Rules, x)
				}
				continue
			case r.Proto != "":
				one.Protocol = &value{l4Name(r.Proto)}
			}
			p.Rules = append(p.Rules, one)
		}
	}
	raw, _ := xml.MarshalIndent(p, "", "  ")
	return xml.Header + string(raw) + "\n"
}

// ReplaceBlock puts block (with its markers) into a file's text in place of
// the one there, or removes it when block is empty. Without one there, it
// goes where before says: a function that returns the offset to insert at.
// A file with half a block is refused.
func ReplaceBlock(text, block string, at func(text string) (int, error)) (string, error) {
	i, j := strings.Index(text, BlockBegin), strings.Index(text, BlockEnd)
	if strings.Count(text, BlockBegin) > 1 || strings.Count(text, BlockEnd) > 1 || (i < 0) != (j < 0) || i > j {
		return "", errors.New("WeManageIt's marked lines in the file were changed; restore or remove them by hand")
	}
	if i >= 0 {
		j += len(BlockEnd)
		if j < len(text) && text[j] == '\n' {
			j++
		}
		return text[:i] + block + text[j:], nil
	}
	if block == "" {
		return text, nil
	}
	k, err := at(text)
	if err != nil {
		return "", err
	}
	if k > 0 && text[k-1] != '\n' {
		block = "\n" + block
	}
	return text[:k] + block + text[k:], nil
}

// Block is WeManageIt's marked lines in a file, "" when there are none.
func Block(text string) string {
	i, j := strings.Index(text, BlockBegin), strings.Index(text, BlockEnd)
	if i < 0 || j < i {
		return ""
	}
	return text[i:j] + BlockEnd + "\n"
}

// UFWInsertAt finds the end of the *filter table in before.rules, just
// before its COMMIT: after UFW's own first rules, before the user's.
func UFWInsertAt(text string) (int, error) {
	table, at := "", 0
	for _, l := range strings.SplitAfter(text, "\n") {
		switch t := strings.TrimSpace(l); {
		case strings.HasPrefix(t, "*"):
			table = t
		case t == "COMMIT" && table == "*filter":
			return at, nil
		}
		at += len(l)
	}
	return 0, errors.New("the file has no filter table that ends in COMMIT")
}

// Opened names the rule that certainly accepts a probe, "" when none does
// (the engine's own rules and default then decide). It says which
// management paths a change could close by taking a rule away.
func Opened(rs *Ruleset, p Probe) string {
	if rs == nil || p.Established || p.Interface == "lo" {
		return ""
	}
	if v, why := Evaluate(*rs, p); v == Accept && strings.HasPrefix(why, "rule ") {
		return strings.TrimPrefix(why, "rule ")
	}
	return ""
}
