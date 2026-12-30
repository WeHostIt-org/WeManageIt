package fwrules

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Isolation is the rule set that cuts a Server off: only the paths in keep
// stay open (signing in from the management addresses, the agent's
// connection to Core, DNS), with what the network itself needs. Everything
// else is dropped, in and out, and with WeManageIt's own table also what
// containers send and receive. docker is set when Docker publishes ports
// on a Server whose rules live in iptables chains.
func Isolation(engine string, keep []Probe, docker bool) (Ruleset, error) {
	rs := Ruleset{Engine: engine, InputPolicy: Accept}
	type key struct {
		dir, proto string
		port       int
	}
	at := map[key]int{}
	for _, p := range keep {
		if p.Interface == "lo" || p.Established {
			continue // always let through
		}
		if p.Interface != "" {
			return rs, errors.New("a path on one interface cannot be kept open")
		}
		if (p.Proto == TCP || p.Proto == UDP) && p.Port == 0 {
			return rs, errors.New("a path without a port cannot be kept open")
		}
		k := key{p.Direction, p.Proto, p.Port}
		i, ok := at[k]
		if !ok || len(rs.Rules[i].Remote) >= MaxRemotes {
			i = len(rs.Rules)
			at[k] = i
			r := Rule{ID: fmt.Sprintf("keep-%d", i+1), Direction: p.Direction, Action: Accept, Proto: p.Proto, Comment: keepName(p)}
			if p.Port > 0 {
				r.Ports = []PortRange{{p.Port, p.Port}}
			}
			rs.Rules = append(rs.Rules, r)
		}
		if !slices.Contains(rs.Rules[i].Remote, p.Remote) {
			rs.Rules[i].Remote = append(rs.Rules[i].Remote, p.Remote)
		}
	}
	rs.Rules = append(rs.Rules,
		// Without these the Server loses its address after a while, and with
		// it the way back.
		Rule{ID: "dhcp-in", Direction: In, Action: Accept, Proto: UDP, Ports: []PortRange{{68, 68}, {546, 546}}, Comment: "Address from DHCP"},
		Rule{ID: "dhcp-out", Direction: Out, Action: Accept, Proto: UDP, Ports: []PortRange{{67, 67}, {547, 547}}, Comment: "Address from DHCP"},
		Rule{ID: "neighbours-in", Direction: In, Action: Accept, Proto: ICMPv6, Remote: []string{"fe80::/10"}, Comment: "IPv6 neighbour discovery"},
		Rule{ID: "neighbours-out", Direction: Out, Action: Accept, Proto: ICMPv6, Comment: "IPv6 neighbour discovery"},
		Rule{ID: "isolated-out", Direction: Out, Action: Drop, Comment: "Isolated"})
	switch {
	case engine == "":
		rs.InputPolicy, rs.ForwardPolicy = Drop, Drop
	default:
		rs.Rules = append(rs.Rules, Rule{ID: "isolated-in", Direction: In, Action: Drop, Comment: "Isolated"})
		if docker && UsesChains(engine) {
			rs.Rules = append(rs.Rules, Rule{ID: "isolated-containers", Direction: Container, Action: Drop, Comment: "Isolated"})
		}
	}
	n, err := Normalize(rs)
	if err != nil {
		return n, err
	}
	if blocked := Check(n, keep); len(blocked) > 0 {
		return n, fmt.Errorf("%s could not be kept open", blocked[0].Probe.Name)
	}
	return n, nil
}

// keepName is a path's kind as a rule's comment.
func keepName(p Probe) string {
	name, _, _ := strings.Cut(p.Name, " from ")
	name, _, _ = strings.Cut(name, " to ")
	switch {
	case p.Direction == Out && p.Port == 53:
		name = "DNS"
	case p.Direction == Out && p.Proto == TCP:
		name = "The agent to Core"
	}
	if len(name) > MaxCommentLen || !commentRE.MatchString(name) {
		return "Management"
	}
	return name
}
