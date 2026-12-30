package fwrules

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// Probe is a management path that must stay open: SSH from an
// administrator's address, the agent's connection to Core, DNS, loopback,
// replies on established connections. Remote is an address or range (the
// source of incoming, the destination of outgoing traffic); a range must
// be allowed as a whole. Port 0 is any port. Interface "" is unknown.
type Probe struct {
	Name        string `json:"name"`
	Direction   string `json:"direction"`
	Proto       string `json:"proto"`
	Remote      string `json:"remote"`
	Port        int    `json:"port,omitempty"`
	Interface   string `json:"interface,omitempty"`
	Established bool   `json:"established,omitempty"`
}

// MaxProbes is the most probes one check takes: room for SSH on every
// port Core keeps open from each of the most management networks the
// settings allow.
const MaxProbes = 512

// Validate checks a probe's tokens; Name is free text and only kept
// printable.
func (p Probe) Validate() error {
	if p.Direction != In && p.Direction != Out {
		return errors.New("a probe's direction is in or out")
	}
	if p.Proto != TCP && p.Proto != UDP && p.Proto != ICMP && p.Proto != ICMPv6 {
		return errors.New("a probe's protocol is tcp, udp, icmp or icmpv6")
	}
	if _, err := ParsePrefix(p.Remote); err != nil {
		return err
	}
	if p.Port < 0 || p.Port > 65535 {
		return errors.New("a probe's port is 0 to 65535")
	}
	if p.Interface != "" && (!ifaceRE.MatchString(p.Interface) || strings.HasSuffix(p.Interface, "*")) {
		return errors.New("a probe's interface is a plain interface name")
	}
	if len(p.Name) > 200 {
		return errors.New("a probe's name is too long")
	}
	return nil
}

// Blocked is a probe the ruleset may block, and the rule that would.
type Blocked struct {
	Probe Probe  `json:"probe"`
	Rule  string `json:"rule"`
}

// tri is a match that is certain, possible or impossible.
type tri int

const (
	no tri = iota
	maybe
	yes
)

// Check evaluates every probe against the ruleset as the kernel would walk
// WeManageIt's table: loopback and established first, then the chain's
// rules in order, then its policy. It is conservative: an accept counts
// only when it certainly matches, a drop or reject as soon as it may
// match. A probe that is not certainly accepted is returned.
func Check(rs Ruleset, probes []Probe) []Blocked {
	var out []Blocked
	for _, p := range probes {
		verdict, why := Evaluate(rs, p)
		if verdict != Accept {
			out = append(out, Blocked{Probe: p, Rule: why})
		}
	}
	return out
}

// Evaluate returns accept when the probe is certainly accepted, and
// otherwise drop with what may drop it.
func Evaluate(rs Ruleset, p Probe) (string, string) {
	remote, err := ParsePrefix(p.Remote)
	if err != nil {
		return Drop, "an unreadable probe"
	}
	if p.Interface == "lo" {
		return Accept, "loopback"
	}
	if p.Established {
		return Accept, "established connections"
	}
	for _, r := range rs.Rules {
		if r.Direction != p.Direction {
			continue
		}
		m := matches(r, p, remote)
		switch {
		case r.Action == Accept && m == yes:
			return Accept, "rule " + r.ID
		case r.Action != Accept && m != no:
			return r.Action, fmt.Sprintf("rule %s (%s)", r.ID, Describe(r))
		}
	}
	if p.Direction == In && rs.InputPolicy == Drop {
		return Drop, "the default for incoming traffic, drop"
	}
	return Accept, "the default"
}

func matches(r Rule, p Probe, remote netip.Prefix) tri {
	result := yes
	and := func(t tri) {
		if t < result {
			result = t
		}
	}
	// Protocol.
	switch {
	case r.Proto == "":
	case r.Proto == p.Proto:
	default:
		return no
	}
	// Ports, when the rule names them.
	if len(r.Ports) > 0 {
		if p.Port == 0 {
			and(maybe)
		} else {
			in := false
			for _, rg := range r.Ports {
				in = in || (p.Port >= rg.From && p.Port <= rg.To)
			}
			if !in {
				return no
			}
		}
	}
	if len(r.Local) > 0 {
		and(maybe) // a probe does not say which machine it is to
	}
	// Remote addresses: an accept must cover the probe's whole range, a
	// drop may touch any of it.
	if len(r.Remote) > 0 {
		best := no
		for _, a := range r.Remote {
			rp, err := ParsePrefix(a)
			if err != nil || rp.Addr().Is4() != remote.Addr().Is4() {
				continue
			}
			switch {
			case rp.Bits() <= remote.Bits() && rp.Contains(remote.Addr()):
				best = yes
			case rp.Overlaps(remote) && best == no:
				best = maybe
			}
		}
		if best == no {
			return no
		}
		and(best)
	}
	// Interface.
	if r.Interface != "" {
		switch {
		case p.Interface == "":
			and(maybe)
		case strings.HasSuffix(r.Interface, "*") && strings.HasPrefix(p.Interface, strings.TrimSuffix(r.Interface, "*")):
		case r.Interface == p.Interface:
		default:
			return no
		}
	}
	return result
}

// ValidateProbes checks a list of probes from Core.
func ValidateProbes(list []Probe) error {
	if len(list) > MaxProbes {
		return fmt.Errorf("at most %d management paths", MaxProbes)
	}
	for _, p := range list {
		if err := p.Validate(); err != nil {
			return err
		}
	}
	return nil
}
