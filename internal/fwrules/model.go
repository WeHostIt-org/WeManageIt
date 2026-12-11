// Package fwrules is the typed model of the host firewall rules
// WeManageIt manages (Firewall Management, phase FW5), shared by Core and
// the agent: validation of every token, rendering to an nftables script for
// the engine's atomic load (nft -f -), parsing the engine's JSON listing of
// WeManageIt's own table back into the model, a line diff for the preview,
// and the lock-out check that evaluates management paths against the
// resulting ruleset.
//
// Rules created here live only in their own table, inet wmi_managed, with
// an input and an output chain. Nothing here names, flushes or rewrites any
// other table or chain, so rules WeManageIt did not create are never
// touched, and Docker's and other engines' chains (forward, nat) are never
// part of it: the model has no forward, prerouting or postrouting chain.
//
// Nothing is ever interpolated from free text: addresses are parsed as IP
// prefixes and printed back in canonical form, ports are integers, and the
// few strings (rule IDs, interface names, comments) must match strict
// patterns that exclude quotes, backslashes, braces, semicolons and
// newlines.
package fwrules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Table is the nftables table WeManageIt's rules live in (family inet).
const Table = "wmi_managed"

// Directions, actions, protocols and policies.
const (
	In  = "in"
	Out = "out"

	Accept = "accept"
	Drop   = "drop"
	Reject = "reject"

	TCP    = "tcp"
	UDP    = "udp"
	ICMP   = "icmp"
	ICMPv6 = "icmpv6"
)

// Limits of one ruleset.
const (
	MaxRules      = 500
	MaxRemotes    = 64
	MaxPorts      = 32
	MaxCommentLen = 64
)

// Digests of a ruleset that is not there, and of a table that is there but
// was changed outside WeManageIt in a way the model cannot read.
const (
	DigestAbsent  = "absent"
	DigestForeign = "foreign"
)

// PortRange is a port or a range of ports (From == To for one port).
type PortRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// Rule is one rule. Remote is the other side: the source of incoming
// traffic, the destination of outgoing traffic. Ports are the destination
// ports (the local port for incoming traffic, the remote one for outgoing)
// and need TCP or UDP. Interface is the incoming (in) or outgoing (out)
// interface; a trailing * matches every interface starting with the rest.
type Rule struct {
	ID        string      `json:"id"`
	Direction string      `json:"direction"`
	Action    string      `json:"action"`
	Proto     string      `json:"proto,omitempty"`
	Remote    []string    `json:"remote,omitempty"`
	Ports     []PortRange `json:"ports,omitempty"`
	Interface string      `json:"interface,omitempty"`
	Log       bool        `json:"log,omitempty"`
	Comment   string      `json:"comment,omitempty"`
}

// Ruleset is the whole of WeManageIt's table on one Server. InputPolicy is
// what happens to incoming traffic no rule decides (accept or drop);
// outgoing traffic no rule decides is always accepted. Loopback and
// established connections are always accepted first, in both directions.
type Ruleset struct {
	InputPolicy string `json:"inputPolicy"`
	Rules       []Rule `json:"rules"`
}

var (
	idRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)
	ifaceRE   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}\*?$`)
	commentRE = regexp.MustCompile(`^[A-Za-z0-9 _.,:/()+@#-]*$`)
)

// Normalize checks every token of a ruleset and returns it in canonical
// form: lower-case keywords, addresses as canonical prefixes (a single
// address without its length), sorted and without duplicates, ports sorted.
// The error names the rule it is about.
func Normalize(rs Ruleset) (Ruleset, error) {
	out := Ruleset{InputPolicy: strings.ToLower(strings.TrimSpace(rs.InputPolicy)), Rules: []Rule{}}
	if out.InputPolicy == "" {
		out.InputPolicy = Accept
	}
	if out.InputPolicy != Accept && out.InputPolicy != Drop {
		return out, errors.New("The default for incoming traffic is accept or drop")
	}
	if len(rs.Rules) > MaxRules {
		return out, fmt.Errorf("At most %d rules", MaxRules)
	}
	ids := map[string]bool{}
	for i, r := range rs.Rules {
		n, err := normalizeRule(r)
		if err != nil {
			return out, fmt.Errorf("Rule %d: %s", i+1, err.Error())
		}
		if ids[n.ID] {
			return out, fmt.Errorf("Rule %d: the ID %s is used twice", i+1, n.ID)
		}
		ids[n.ID] = true
		out.Rules = append(out.Rules, n)
	}
	// Each direction is its own chain: incoming rules come first, each
	// direction keeping its order, which is the order they are evaluated in.
	sort.SliceStable(out.Rules, func(i, j int) bool { return out.Rules[i].Direction == In && out.Rules[j].Direction == Out })
	return out, nil
}

func normalizeRule(r Rule) (Rule, error) {
	n := Rule{ID: strings.TrimSpace(r.ID), Direction: strings.ToLower(strings.TrimSpace(r.Direction)), Action: strings.ToLower(strings.TrimSpace(r.Action)),
		Proto: strings.ToLower(strings.TrimSpace(r.Proto)), Interface: strings.TrimSpace(r.Interface), Log: r.Log, Comment: strings.TrimSpace(r.Comment)}
	if !idRE.MatchString(n.ID) {
		return n, errors.New("the ID is 1 to 24 lower-case letters, digits and dashes")
	}
	if n.Direction != In && n.Direction != Out {
		return n, errors.New("the direction is in or out")
	}
	if n.Action != Accept && n.Action != Drop && n.Action != Reject {
		return n, errors.New("the action is accept, drop or reject")
	}
	switch n.Proto {
	case "", TCP, UDP, ICMP, ICMPv6:
	default:
		return n, errors.New("the protocol is tcp, udp, icmp, icmpv6 or any")
	}
	if n.Interface != "" && (!ifaceRE.MatchString(n.Interface) || n.Interface == "*") {
		return n, errors.New("the interface name is 1 to 15 letters, digits, dots, dashes or underscores, optionally ending in *")
	}
	if len(n.Comment) > MaxCommentLen || !commentRE.MatchString(n.Comment) {
		return n, fmt.Errorf("the comment is up to %d letters, digits, spaces and . , : / ( ) + @ # - _", MaxCommentLen)
	}
	if len(r.Remote) > MaxRemotes {
		return n, fmt.Errorf("at most %d addresses or ranges", MaxRemotes)
	}
	seen := map[netip.Prefix]bool{}
	var prefixes []netip.Prefix
	v4, v6 := false, false
	for _, a := range r.Remote {
		p, err := ParsePrefix(a)
		if err != nil {
			return n, err
		}
		if !seen[p] {
			seen[p] = true
			prefixes = append(prefixes, p)
		}
		v4, v6 = v4 || p.Addr().Is4(), v6 || p.Addr().Is6()
	}
	sort.Slice(prefixes, func(i, j int) bool {
		if prefixes[i].Addr().Is4() != prefixes[j].Addr().Is4() {
			return prefixes[i].Addr().Is4()
		}
		if c := prefixes[i].Addr().Compare(prefixes[j].Addr()); c != 0 {
			return c < 0
		}
		return prefixes[i].Bits() < prefixes[j].Bits()
	})
	for _, p := range prefixes {
		n.Remote = append(n.Remote, PrefixString(p))
	}
	if n.Proto == ICMP && v6 || n.Proto == ICMPv6 && v4 {
		return n, errors.New("icmp goes with IPv4 addresses and icmpv6 with IPv6 ones")
	}
	if len(r.Ports) > 0 && n.Proto != TCP && n.Proto != UDP {
		return n, errors.New("ports need tcp or udp")
	}
	if len(r.Ports) > MaxPorts {
		return n, fmt.Errorf("at most %d ports or ranges", MaxPorts)
	}
	ports := append([]PortRange(nil), r.Ports...)
	for _, p := range ports {
		if p.From < 1 || p.From > 65535 || p.To < p.From || p.To > 65535 {
			return n, errors.New("ports are 1 to 65535, and a range runs from low to high")
		}
	}
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].From != ports[j].From {
			return ports[i].From < ports[j].From
		}
		return ports[i].To < ports[j].To
	})
	for i, p := range ports {
		if i > 0 && p.From <= ports[i-1].To {
			return n, errors.New("ports and ranges overlap")
		}
	}
	n.Ports = ports
	return n, nil
}

// ParsePrefix reads an IPv4 or IPv6 address or range (CIDR) without a zone
// and returns it masked; an IPv4-mapped IPv6 address becomes IPv4.
func ParsePrefix(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil || p.Addr().Zone() != "" {
			return netip.Prefix{}, fmt.Errorf("%q is not an address or range", clipText(s))
		}
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("%q is not an address or range", clipText(s))
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// PrefixString prints a single address without its length.
func PrefixString(p netip.Prefix) string {
	if p.Bits() == p.Addr().BitLen() {
		return p.Addr().String()
	}
	return p.String()
}

func clipText(s string) string {
	if len(s) > 60 {
		s = s[:60]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// Digest identifies a ruleset: the first 32 hex characters of the SHA-256
// of its canonical JSON. Call it on a normalised ruleset; nil is absent.
func Digest(rs *Ruleset) string {
	if rs == nil {
		return DigestAbsent
	}
	c := *rs
	if c.Rules == nil {
		c.Rules = []Rule{}
	}
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// ScriptDigest identifies the exact script sent to the engine.
func ScriptDigest(script string) string {
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

// Equal reports whether two normalised rulesets are the same.
func Equal(a, b *Ruleset) bool { return Digest(a) == Digest(b) }
