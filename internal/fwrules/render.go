package fwrules

import (
	"strconv"
	"strings"
)

// The script follows nft(8): "add table" makes sure the table exists so
// that "delete table" cannot fail, and the table is then declared whole.
// nft -f loads a script as one transaction, so the old table is replaced
// by the new one atomically, or nothing changes when any line fails.
// Base chains hook input and output at priority 10, after the usual
// filter chains (priority 0) of other tables; a packet must be accepted by
// every base chain on a hook, so this table can only narrow what other
// firewalls allow, never open what they drop.

// Preamble comments mark the rules every chain starts with.
const (
	commentLoopback    = "wmi:loopback"
	commentEstablished = "wmi:established"
	commentPrefix      = "wmi:"
	// publishedStatus marks a rule about published ports: only connections
	// whose destination was rewritten (Docker's port publishing) match.
	publishedStatus = "ct status dnat "
	chainPriority   = 10
)

// Render returns the nftables script that replaces WeManageIt's table with
// rs. rs must be normalised (Normalize); Render panics on nothing but
// prints only validated tokens.
func Render(rs Ruleset) string {
	var b strings.Builder
	b.WriteString("add table inet " + Table + "\n")
	b.WriteString("delete table inet " + Table + "\n")
	b.WriteString("table inet " + Table + " {\n")
	for _, dir := range chainDirs(rs) {
		chain, policy, iface := "input", rs.InputPolicy, "iif"
		switch dir {
		case Out:
			chain, policy, iface = "output", Accept, "oif"
		case Container:
			chain, policy = "forward", rs.ForwardPolicy
		}
		if policy != Drop {
			policy = Accept
		}
		b.WriteString("\tchain " + chain + " {\n")
		b.WriteString("\t\ttype filter hook " + chain + " priority " + strconv.Itoa(chainPriority) + "; policy " + policy + ";\n")
		if dir == Container {
			b.WriteString("\t\tct state established,related accept comment \"" + commentEstablished + "\"\n")
		} else {
			b.WriteString("\t\t" + iface + " \"lo\" accept comment \"" + commentLoopback + "\"\n")
			b.WriteString("\t\tct state established,related accept comment \"" + commentEstablished + "\"\n")
		}
		for _, r := range rs.Rules {
			if r.Direction != dir {
				continue
			}
			for _, line := range ruleLines(r) {
				b.WriteString("\t\t" + line + "\n")
			}
		}
		b.WriteString("\t}\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// chainDirs are the directions a rule set has a chain for: the forward
// chain is there only when a rule or its default needs it.
func chainDirs(rs Ruleset) []string {
	if rs.ForwardPolicy == Drop {
		return []string{In, Out, Container}
	}
	for _, r := range rs.Rules {
		if r.Direction == Container {
			return []string{In, Out, Container}
		}
	}
	return []string{In, Out}
}

// RenderRemove returns the script that removes WeManageIt's table, and
// nothing else. Removing it can only let through what it dropped.
func RenderRemove() string {
	return "add table inet " + Table + "\ndelete table inet " + Table + "\n"
}

// Listing is the table as it will stand after rs is loaded, without the
// lines that replace it, for the preview's diff; "" for no table.
func Listing(rs *Ruleset) string {
	if rs == nil {
		return ""
	}
	if rs.Engine != "" {
		return renderNative(*rs)
	}
	return strings.TrimPrefix(Render(*rs), RenderRemove())
}

// RenderTarget renders rs, or the removal script when rs is nil. For
// another engine it is what the agent writes there, file by file.
func RenderTarget(rs *Ruleset) string {
	if rs == nil {
		return RenderRemove()
	}
	if rs.Engine != "" {
		return renderNative(*rs)
	}
	return Render(*rs)
}

// ruleLines renders one rule: one statement per address family when its
// remote addresses mix IPv4 and IPv6.
func ruleLines(r Rule) []string {
	var v4, v6 []string
	for _, a := range r.Remote {
		if p, err := ParsePrefix(a); err == nil {
			if p.Addr().Is4() {
				v4 = append(v4, PrefixString(p))
			} else {
				v6 = append(v6, PrefixString(p))
			}
		}
	}
	addrKey := "saddr"
	ifaceKey := "iifname"
	if r.Direction == Out {
		addrKey, ifaceKey = "daddr", "oifname"
	}
	tail := func() string {
		var t []string
		if r.Direction == Container && len(r.Ports) > 0 {
			t = append(t, "meta l4proto "+l4Name(r.Proto)+" ct original proto-dst "+portSet(r.Ports))
		} else if r.Proto != "" && len(r.Ports) > 0 {
			t = append(t, r.Proto+" dport "+portSet(r.Ports))
		} else if r.Proto != "" {
			t = append(t, "meta l4proto "+l4Name(r.Proto))
		}
		t = append(t, "counter")
		if r.Log {
			t = append(t, "log prefix \""+commentPrefix+r.ID+" \"")
		}
		t = append(t, r.Action)
		c := commentPrefix + r.ID
		if r.Comment != "" {
			c += " " + r.Comment
		}
		t = append(t, "comment \""+c+"\"")
		return strings.Join(t, " ")
	}
	head := ""
	if r.Interface != "" {
		head = ifaceKey + " \"" + r.Interface + "\" "
	}
	if r.Direction == Container {
		head += publishedStatus
	}
	var out []string
	if len(v4) > 0 {
		out = append(out, head+"ip "+addrKey+" "+set(v4)+" "+tail())
	}
	if len(v6) > 0 {
		out = append(out, head+"ip6 "+addrKey+" "+set(v6)+" "+tail())
	}
	if len(out) == 0 {
		out = append(out, head+tail())
	}
	return out
}

func l4Name(proto string) string {
	if proto == ICMPv6 {
		return "ipv6-icmp"
	}
	return proto
}

func set(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return "{ " + strings.Join(items, ", ") + " }"
}

func portSet(ports []PortRange) string {
	items := make([]string, 0, len(ports))
	for _, p := range ports {
		if p.From == p.To {
			items = append(items, strconv.Itoa(p.From))
		} else {
			items = append(items, strconv.Itoa(p.From)+"-"+strconv.Itoa(p.To))
		}
	}
	return set(items)
}

// Describe is a rule in words, for the audit trail and the web.
func Describe(r Rule) string {
	var b strings.Builder
	b.WriteString(map[string]string{Accept: "Allow", Drop: "Drop", Reject: "Reject"}[r.Action])
	switch r.Direction {
	case Out:
		b.WriteString(" outgoing")
	case Container:
		b.WriteString(" incoming (to containers)")
	default:
		b.WriteString(" incoming")
	}
	if r.Proto != "" {
		b.WriteString(" " + r.Proto)
	}
	if len(r.Ports) > 0 {
		if r.Direction == Container {
			b.WriteString(" published")
		}
		b.WriteString(" port " + strings.Trim(portSet(r.Ports), "{ }"))
	}
	if len(r.Remote) > 0 {
		if r.Direction == Out {
			b.WriteString(" to ")
		} else {
			b.WriteString(" from ")
		}
		b.WriteString(strings.Join(r.Remote, ", "))
	}
	if len(r.Local) > 0 {
		b.WriteString(" for " + strings.Join(r.Local, ", "))
	}
	if r.Interface != "" {
		b.WriteString(" on " + r.Interface)
	}
	return b.String()
}

// DescribeFor is Describe in the words of the rule set's engine.
func DescribeFor(engine string, r Rule) string {
	s := Describe(r)
	if DeviceName(engine) != "" && r.Direction == Container {
		s = strings.Replace(strings.Replace(s, "incoming (to containers)", "traffic passed on,", 1), " published port", " port", 1)
	}
	return s
}

// anyAddress reports whether a rule matches every remote address.
func anyAddress(r Rule) bool {
	if len(r.Remote) == 0 {
		return true
	}
	for _, a := range r.Remote {
		if p, err := ParsePrefix(a); err == nil && p.Bits() == 0 {
			return true
		}
	}
	return false
}

// Broad reports whether a rule drops or rejects incoming traffic from
// every address (on any port it names).
func Broad(r Rule) bool {
	return r.Direction != Out && r.Action != Accept && anyAddress(r)
}
