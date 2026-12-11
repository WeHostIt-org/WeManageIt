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
	chainPriority      = 10
)

// Render returns the nftables script that replaces WeManageIt's table with
// rs. rs must be normalised (Normalize); Render panics on nothing but
// prints only validated tokens.
func Render(rs Ruleset) string {
	var b strings.Builder
	b.WriteString("add table inet " + Table + "\n")
	b.WriteString("delete table inet " + Table + "\n")
	b.WriteString("table inet " + Table + " {\n")
	for _, dir := range []string{In, Out} {
		chain, hook, policy, iface := "input", "input", rs.InputPolicy, "iif"
		if dir == Out {
			chain, hook, policy, iface = "output", "output", Accept, "oif"
		}
		if policy != Drop {
			policy = Accept
		}
		b.WriteString("\tchain " + chain + " {\n")
		b.WriteString("\t\ttype filter hook " + hook + " priority " + strconv.Itoa(chainPriority) + "; policy " + policy + ";\n")
		b.WriteString("\t\t" + iface + " \"lo\" accept comment \"" + commentLoopback + "\"\n")
		b.WriteString("\t\tct state established,related accept comment \"" + commentEstablished + "\"\n")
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
	return strings.TrimPrefix(Render(*rs), RenderRemove())
}

// RenderTarget renders rs, or the removal script when rs is nil.
func RenderTarget(rs *Ruleset) string {
	if rs == nil {
		return RenderRemove()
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
		if r.Proto != "" && len(r.Ports) > 0 {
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
	if r.Direction == Out {
		b.WriteString(" outgoing")
	} else {
		b.WriteString(" incoming")
	}
	if r.Proto != "" {
		b.WriteString(" " + r.Proto)
	}
	if len(r.Ports) > 0 {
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
	if r.Interface != "" {
		b.WriteString(" on " + r.Interface)
	}
	return b.String()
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
	return r.Direction == In && r.Action != Accept && anyAddress(r)
}
