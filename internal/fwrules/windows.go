package fwrules

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Windows is Windows Defender Firewall, whose rules have no order: a rule
// that blocks wins over every one that allows, and then the default of the
// network's profile decides. A rule set does have one, so what an earlier
// rule accepts is taken out of each later rule that blocks. What is written
// then means the same.
const Windows = "windows"

// WindowsGroup is the group WeManageIt's rules are in. Only rules of it are
// ever changed.
const WindowsGroup = "WeManageIt"

// WinRule is a rule as Windows has it. Protocol is IANA's number, or WinAny.
// Remote are ranges (first-last) and Ports such ranges or single ports, the
// local ones of incoming traffic and the remote ones of outgoing; empty is
// every address or port.
type WinRule struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Direction   string `json:"direction"`
	Allow       bool   `json:"allow"`
	Protocol    int    `json:"protocol"`
	Remote      string `json:"remote"`
	Ports       string `json:"ports"`
}

// WinAny is every protocol.
const WinAny = 256

// winProtocols are the protocols a rule about any of them is split into when
// not all of them are left: the ones a rule can name, then the others that
// computers use (IGMP, IPv4 and IPv6 inside IP, GRE, ESP, AH, PIM, VRRP,
// L2TP and SCTP).
var winProtocols = []int{6, 17, 1, 58, 2, 4, 41, 47, 50, 51, 103, 112, 115, 132}

var winNumbers = map[string]int{TCP: 6, UDP: 17, ICMP: 1, ICMPv6: 58}

// span is a range of addresses, both ends in it.
type span struct{ from, to netip.Addr }

var (
	all4 = span{netip.MustParseAddr("0.0.0.0"), netip.MustParseAddr("255.255.255.255")}
	all6 = span{netip.MustParseAddr("::"), netip.MustParseAddr("ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff")}
	// anyPort holds every port; 0 is none that a program can use.
	anyPort = []PortRange{{1, 65535}}
)

func prefixSpan(p netip.Prefix) span {
	b := p.Masked().Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	last, _ := netip.AddrFromSlice(b)
	return span{p.Masked().Addr(), last}
}

// joined sorts spans and joins the ones that touch.
func joined(list []span) []span {
	list = slices.Clone(list)
	slices.SortFunc(list, func(a, b span) int { return a.from.Compare(b.from) })
	out := []span{}
	for _, s := range list {
		if n := len(out); n > 0 && out[n-1].to.Is4() == s.from.Is4() && (s.from.Compare(out[n-1].to) <= 0 || out[n-1].to.Next() == s.from) {
			if s.to.Compare(out[n-1].to) > 0 {
				out[n-1].to = s.to
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// without is a less b, and common what both have.
func without(a, b []span) []span {
	out := slices.Clone(a)
	for _, c := range b {
		var next []span
		for _, s := range out {
			if s.from.Is4() != c.from.Is4() || c.to.Less(s.from) || s.to.Less(c.from) {
				next = append(next, s)
				continue
			}
			if s.from.Less(c.from) {
				next = append(next, span{s.from, c.from.Prev()})
			}
			if c.to.Less(s.to) {
				next = append(next, span{c.to.Next(), s.to})
			}
		}
		out = next
	}
	return joined(out)
}

func common(a, b []span) []span {
	var out []span
	for _, x := range a {
		for _, y := range b {
			if x.from.Is4() != y.from.Is4() {
				continue
			}
			from, to := x.from, x.to
			if from.Less(y.from) {
				from = y.from
			}
			if y.to.Less(to) {
				to = y.to
			}
			if from.Compare(to) <= 0 {
				out = append(out, span{from, to})
			}
		}
	}
	return joined(out)
}

func portsWithout(a, b []PortRange) []PortRange {
	out := slices.Clone(a)
	for _, c := range b {
		var next []PortRange
		for _, p := range out {
			if c.To < p.From || c.From > p.To {
				next = append(next, p)
				continue
			}
			if p.From < c.From {
				next = append(next, PortRange{p.From, c.From - 1})
			}
			if c.To < p.To {
				next = append(next, PortRange{c.To + 1, p.To})
			}
		}
		out = next
	}
	return out
}

// winBox is traffic: from or to these addresses, on these ports.
type winBox struct {
	remote []span
	ports  []PortRange
}

func (b winBox) key() string { return spanText(b.remote) + "|" + portText(b.ports) }

// winRemote are a rule's addresses, every one when it names none.
func winRemote(r Rule) []span {
	if len(r.Remote) == 0 {
		return []span{all4, all6}
	}
	var out []span
	for _, a := range r.Remote {
		if p, err := ParsePrefix(a); err == nil {
			out = append(out, prefixSpan(p))
		}
	}
	return joined(out)
}

// winCovers is the traffic of one protocol that a rule is about.
func winCovers(r Rule, protocol int) (winBox, bool) {
	if r.Proto != "" && winNumbers[r.Proto] != protocol {
		return winBox{}, false
	}
	b := winBox{remote: winRemote(r), ports: anyPort}
	if len(r.Ports) > 0 {
		b.ports = r.Ports
	}
	return b, true
}

// WindowsRules are the rules Windows gets for a rule set.
func WindowsRules(rs Ruleset) []WinRule {
	out := []WinRule{}
	var tag string
	add := func(r Rule, protocol int, b winBox) {
		w := WinRule{Name: fmt.Sprintf("%s %s %03d %s", WindowsGroup, tag, len(out)+1, r.ID), Description: strings.TrimSpace(Describe(r) + ". " + r.Comment),
			Direction: r.Direction, Allow: r.Action == Accept, Protocol: protocol, Remote: spanText(b.remote), Ports: portText(b.ports)}
		out = append(out, w)
	}
	// The names say which rule set they are of, so a new one can be written
	// beside the old one before that goes.
	tag = Digest(&rs)[:8]
	for i, r := range rs.Rules {
		if r.Action == Accept {
			protocol := WinAny
			if r.Proto != "" {
				protocol = winNumbers[r.Proto]
			}
			b, _ := winCovers(Rule{Remote: r.Remote, Ports: r.Ports}, 0)
			add(r, protocol, b)
			continue
		}
		left := map[int][]winBox{}
		same, whole := true, ""
		for _, protocol := range winProtocols {
			b, ok := winCovers(r, protocol)
			if !ok {
				continue
			}
			boxes := []winBox{b}
			for _, earlier := range rs.Rules[:i] {
				if earlier.Action != Accept || earlier.Direction != r.Direction {
					continue
				}
				if open, ok := winCovers(earlier, protocol); ok {
					boxes = boxesWithout(boxes, open)
				}
			}
			left[protocol] = boxes
			key := ""
			for _, b := range boxes {
				key += b.key() + "\n"
			}
			if protocol == winProtocols[0] {
				whole = key
			}
			same = same && key == whole
		}
		if r.Proto == "" && same {
			for _, b := range left[winProtocols[0]] {
				if slices.Equal(b.ports, anyPort) {
					add(r, WinAny, b)
				}
			}
			continue
		}
		for _, protocol := range winProtocols {
			for _, b := range left[protocol] {
				add(r, protocol, b)
			}
		}
	}
	return out
}

func boxesWithout(boxes []winBox, open winBox) []winBox {
	var out []winBox
	for _, b := range boxes {
		both := common(b.remote, open.remote)
		ports := portsWithout(b.ports, open.ports)
		if len(both) == 0 || slices.Equal(ports, b.ports) {
			out = append(out, b)
			continue
		}
		if rest := without(b.remote, open.remote); len(rest) > 0 {
			out = append(out, winBox{rest, b.ports})
		}
		if len(ports) > 0 {
			out = append(out, winBox{both, ports})
		}
	}
	return out
}

func spanText(list []span) string {
	if slices.Equal(list, []span{all4, all6}) {
		return ""
	}
	var out []string
	for _, s := range list {
		out = append(out, s.from.String()+"-"+s.to.String())
	}
	return strings.Join(out, ",")
}

func portText(ports []PortRange) string {
	if slices.Equal(ports, anyPort) {
		return ""
	}
	var out []string
	for _, p := range ports {
		if p.From == p.To {
			out = append(out, strconv.Itoa(p.From))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", p.From, p.To))
		}
	}
	return strings.Join(out, ",")
}

// WindowsAddresses puts addresses as Windows prints them (an address with a
// mask or a length, a range, or *) in the form of WinRule.Remote; ok is
// false for words of its own, such as LocalSubnet.
func WindowsAddresses(s string) (out string, ok bool) {
	var list []span
	for a := range strings.SplitSeq(s, ",") {
		a = strings.TrimSpace(a)
		if a == "" || a == "*" {
			return "", true
		}
		if from, to, is := strings.Cut(a, "-"); is {
			f, err1 := netip.ParseAddr(from)
			t, err2 := netip.ParseAddr(to)
			if err1 != nil || err2 != nil || f.Is4() != t.Is4() {
				return s, false
			}
			list = append(list, span{f, t})
			continue
		}
		if at, mask, is := strings.Cut(a, "/"); is {
			if m, err := netip.ParseAddr(mask); err == nil && m.Is4() {
				bits := 0
				for _, b := range m.AsSlice() {
					for ; b&0x80 != 0; b <<= 1 {
						bits++
					}
				}
				a = at + "/" + strconv.Itoa(bits)
			}
		}
		p, err := ParsePrefix(a)
		if err != nil {
			return s, false
		}
		list = append(list, prefixSpan(p))
	}
	return spanText(joined(list)), true
}

// windowsText is the rules as the preview shows them.
func windowsText(rs Ruleset) string {
	var b strings.Builder
	for _, r := range WindowsRules(rs) {
		action, protocol := "block", "any protocol"
		if r.Allow {
			action = "allow"
		}
		if r.Protocol != WinAny {
			protocol = "protocol " + strconv.Itoa(r.Protocol)
			for name, n := range winNumbers {
				if n == r.Protocol {
					protocol = name
				}
			}
		}
		// The tag in the name changes with every rule set; the preview's
		// diff is about the rules.
		name := strings.Join(strings.Fields(r.Name)[3:], " ")
		fmt.Fprintf(&b, "%s: %s %s %s", name, r.Direction, action, protocol)
		if r.Ports != "" {
			b.WriteString(" ports " + r.Ports)
		}
		if r.Remote != "" {
			b.WriteString(" addresses " + r.Remote)
		}
		b.WriteString("\n")
	}
	return b.String()
}
