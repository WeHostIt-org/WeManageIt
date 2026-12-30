package fwrules

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Rule sets for firewalls that are not on a Server: appliances and cloud
// firewalls, written by Core through their APIs (internal/fwdevice).
// Incoming traffic is to the device itself, Container is traffic it passes
// on to what is behind it, and Local narrows either to some machines. As
// with the host engines, what no rule decides goes on to the device's own
// rules and default.
const (
	OPNsense     = "opnsense"
	PfSense      = "pfsense"
	MikroTik     = "mikrotik"
	OpenWrt      = "openwrt"
	Hetzner      = "hetzner"
	DigitalOcean = "digitalocean"
	OVH          = "ovh"
)

// DeviceEngines are the firewalls Core writes to.
var DeviceEngines = []string{OPNsense, PfSense, MikroTik, OpenWrt, Hetzner, DigitalOcean, OVH}

// DeviceName is a device engine as people know it, "" for any other engine.
func DeviceName(id string) string {
	return map[string]string{OPNsense: "OPNsense", PfSense: "pfSense", MikroTik: "MikroTik RouterOS", OpenWrt: "OpenWrt",
		Hetzner: "Hetzner Cloud", DigitalOcean: "DigitalOcean", OVH: "OVHcloud"}[id]
}

// maxOVHRules is how many rules OVHcloud keeps for an address.
const maxOVHRules = 20

// deviceTakes refuses a rule a device cannot say.
func deviceTakes(engine string, r Rule) error {
	name := DeviceName(engine)
	if engine == MikroTik || engine == OpenWrt {
		if r.Direction == Out && r.Interface != "" && strings.HasSuffix(r.Interface, "*") || engine == OpenWrt && strings.HasSuffix(r.Interface, "*") {
			return errors.New(name + " takes a whole name, without *")
		}
		if engine == OpenWrt && r.Log {
			return errors.New("OpenWrt logs per zone, not per rule")
		}
		return nil
	}
	switch {
	case r.Direction == Container:
		return errors.New(name + " has one kind of incoming rule; use incoming, with the addresses it is for")
	case strings.HasSuffix(r.Interface, "*"):
		return errors.New(name + " takes a whole interface name, without *")
	}
	if engine == OPNsense || engine == PfSense {
		return nil
	}
	switch {
	case r.Interface != "":
		return errors.New(name + "'s firewall has no interfaces")
	case len(r.Local) > 0:
		return errors.New(name + "'s firewall is for the machines it is attached to; leave this side's addresses out")
	case r.Log:
		return errors.New(name + " does not log rules")
	}
	if engine == OVH {
		for _, a := range r.Remote {
			if p, err := ParsePrefix(a); err == nil && p.Addr().Is6() {
				return errors.New("OVHcloud's Edge Network Firewall filters IPv4 only")
			}
		}
		for _, p := range r.Ports {
			if p.From != p.To {
				return errors.New("name single ports for OVHcloud")
			}
		}
		switch {
		case r.Direction != In:
			return errors.New("OVHcloud's Edge Network Firewall filters incoming traffic only")
		case r.Action == Reject:
			return errors.New("OVHcloud permits or denies; use drop")
		case r.Proto == ICMPv6:
			return errors.New("OVHcloud's Edge Network Firewall filters IPv4 only")
		}
		return nil
	}
	switch {
	case r.Action != Accept:
		return errors.New(name + "'s firewall only has rules that allow; everything else is refused already")
	case r.Proto == "":
		return errors.New(name + " needs a protocol: tcp, udp or icmp")
	case engine == DigitalOcean && r.Proto == ICMPv6:
		return errors.New("DigitalOcean has one icmp for both address families")
	case engine == Hetzner && r.Proto == ICMPv6:
		return errors.New("Hetzner Cloud has one icmp for both address families")
	}
	return nil
}

// CheckDevice refuses a rule set that is more than a device keeps.
func CheckDevice(rs Ruleset, place string) error {
	if DeviceName(rs.Engine) == "" {
		return errors.New("the rule set is not for an appliance or a cloud firewall")
	}
	n := len(DeviceRules(rs, place))
	if rs.Engine == OVH && n > maxOVHRules {
		return fmt.Errorf("OVHcloud keeps %d rules for an address; this rule set needs %d (one for each address and port, and one for replies)", maxOVHRules, n)
	}
	if n > 1000 {
		return errors.New("the rule set needs more than 1,000 rules on the device")
	}
	return nil
}

// Mark is what WeManageIt's rules on a device start their description
// with, where the device keeps one.
const Mark = commentPrefix

// DeviceRules is a rule set as a device keeps it: one JSON object for each
// of its rules, in order, with only the fields WeManageIt sets. place is
// the interface or zone of rules that name none. What is read back from the
// device is put in the same form, so the two compare as text.
func DeviceRules(rs Ruleset, place string) []string {
	out := []string{}
	add := func(v map[string]any) {
		b, _ := json.Marshal(v)
		out = append(out, string(b))
	}
	if rs.Engine == OVH && len(rs.Rules) > 0 {
		// The firewall keeps no state: replies to the machine's own
		// connections would meet the deny rules.
		add(map[string]any{"action": "permit", "protocol": "tcp", "source": "", "port": 0, "established": true})
	}
	for _, r := range rs.Rules {
		note := Mark + r.ID
		if r.Comment != "" {
			note += " " + r.Comment
		}
		where := r.Interface
		if where == "" {
			where = place
		}
		switch rs.Engine {
		case Hetzner:
			for _, port := range portsOr(r, "-") {
				add(map[string]any{"direction": r.Direction, "protocol": r.Proto, "port": port, "ips": anywhere(r.Remote), "description": note})
			}
		case DigitalOcean:
			for _, port := range portsOr(r, "-") {
				add(map[string]any{"direction": r.Direction, "protocol": r.Proto, "ports": port, "addresses": anywhere(r.Remote)})
			}
		case OVH:
			action := "deny"
			if r.Action == Accept {
				action = "permit"
			}
			proto := r.Proto
			if proto == "" {
				proto = "ipv4"
			}
			for _, a := range oneOr(r.Remote) {
				ports := r.Ports
				if len(ports) == 0 {
					ports = []PortRange{{}}
				}
				for _, p := range ports {
					add(map[string]any{"action": action, "protocol": proto, "source": a, "port": p.From, "established": false})
				}
			}
		default:
			eachFamily(r, func(v6 bool, remote, local string) {
				for _, v := range applianceRules(rs.Engine, r, where, note, v6, remote, local) {
					add(v)
				}
			})
		}
	}
	return out
}

func oneOr(list []string) []string {
	if len(list) == 0 {
		return []string{""}
	}
	return list
}

func anywhere(list []string) []string {
	if len(list) == 0 {
		return []string{"0.0.0.0/0", "::/0"}
	}
	out := []string{}
	for _, a := range list {
		if p, err := ParsePrefix(a); err == nil {
			out = append(out, p.String())
		}
	}
	return out
}

func portsOr(r Rule, sep string) []string {
	if len(r.Ports) == 0 {
		if r.Proto == ICMP {
			return []string{""}
		}
		return []string{"1" + sep + "65535"}
	}
	return portTexts(r.Ports, sep)
}

func portTexts(ports []PortRange, sep string) []string {
	out := []string{}
	for _, p := range ports {
		t := strconv.Itoa(p.From)
		if p.To != p.From {
			t += sep + strconv.Itoa(p.To)
		}
		out = append(out, t)
	}
	return out
}

// eachFamily calls f for every address family and pair of addresses a rule
// needs, since an appliance's rule has one source and one destination.
func eachFamily(r Rule, f func(v6 bool, remote, local string)) {
	of := func(list []string, v6 bool) []string {
		if len(list) == 0 {
			return []string{""}
		}
		out := []string{}
		for _, a := range list {
			if p, err := ParsePrefix(a); err == nil && p.Addr().Is6() == v6 {
				out = append(out, p.String())
			}
		}
		return out
	}
	for _, v6 := range []bool{false, true} {
		if v6 && r.Proto == ICMP || !v6 && r.Proto == ICMPv6 {
			continue
		}
		for _, remote := range of(r.Remote, v6) {
			for _, local := range of(r.Local, v6) {
				f(v6, remote, local)
			}
		}
	}
}

func applianceRules(engine string, r Rule, where, note string, v6 bool, remote, local string) []map[string]any {
	src, dst := remote, local
	if r.Direction == Out {
		src, dst = local, remote
	}
	orAny := func(s string) string {
		if s == "" || s == "0.0.0.0/0" || s == "::/0" {
			return "any"
		}
		return s
	}
	family := "inet"
	if v6 {
		family = "inet6"
	}
	pfAction := map[string]string{Accept: "pass", Drop: "block", Reject: "reject"}[r.Action]
	dir := "in"
	if r.Direction == Out {
		dir = "out"
	}
	var out []map[string]any
	switch engine {
	case OPNsense:
		proto := map[string]string{"": "any", TCP: "TCP", UDP: "UDP", ICMP: "ICMP", ICMPv6: "IPV6-ICMP"}[r.Proto]
		for _, port := range oneOr(portTexts(r.Ports, "-")) {
			out = append(out, map[string]any{"action": pfAction, "interface": where, "direction": dir, "ipprotocol": family, "protocol": proto,
				"source_net": orAny(src), "destination_net": orAny(dst), "destination_port": port, "log": bit(r.Log), "description": note})
		}
	case PfSense:
		var proto any
		switch r.Proto {
		case "":
		case ICMPv6:
			proto = "icmp" // with the inet6 family
		default:
			proto = r.Proto
		}
		for _, port := range oneOr(portTexts(r.Ports, ":")) {
			var p any
			if port != "" {
				p = port
			}
			out = append(out, map[string]any{"type": pfAction, "interface": where, "direction": dir, "ipprotocol": family, "protocol": proto,
				"source": orAny(src), "destination": orAny(dst), "destination_port": p, "log": r.Log, "descr": note})
		}
	case MikroTik:
		// The filter takes 15 ports in one rule, a range counting twice.
		for _, ports := range portGroups(r.Ports) {
			v := map[string]any{"family": family, "chain": map[string]string{In: "input", Out: "output", Container: "forward"}[r.Direction], "action": r.Action, "comment": note}
			set := func(k, s string) {
				if s != "" && s != "any" {
					v[k] = s
				}
			}
			set("src-address", strings.TrimSuffix(strings.TrimSuffix(noAny(src), "/32"), "/128"))
			set("dst-address", strings.TrimSuffix(strings.TrimSuffix(noAny(dst), "/32"), "/128"))
			set("dst-port", ports)
			proto := r.Proto
			if proto == ICMPv6 {
				proto = "icmpv6"
			}
			set("protocol", proto)
			if r.Direction == Out {
				set("out-interface", r.Interface)
			} else {
				set("in-interface", r.Interface)
			}
			if r.Log {
				v["log"], v["log-prefix"] = "true", Mark+r.ID
			}
			out = append(out, v)
		}
	case OpenWrt:
		v := map[string]any{"name": note, "family": map[bool]string{false: "ipv4", true: "ipv6"}[v6], "proto": map[string]string{"": "all", TCP: "tcp", UDP: "udp", ICMP: "icmp", ICMPv6: "icmp"}[r.Proto],
			"target": map[string]string{Accept: "ACCEPT", Drop: "DROP", Reject: "REJECT"}[r.Action]}
		switch r.Direction {
		case In:
			v["src"] = where
		case Out:
			v["dest"] = where
		case Container:
			v["src"], v["dest"] = where, "*"
		}
		if s := noAny(src); s != "" {
			v["src_ip"] = s
		}
		if s := noAny(dst); s != "" {
			v["dest_ip"] = s
		}
		if len(r.Ports) > 0 {
			v["dest_port"] = strings.Join(portTexts(r.Ports, "-"), " ")
		}
		out = append(out, v)
	}
	return out
}

func noAny(s string) string {
	if s == "0.0.0.0/0" || s == "::/0" {
		return ""
	}
	return s
}

func bit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func portGroups(ports []PortRange) []string {
	if len(ports) == 0 {
		return []string{""}
	}
	var out, group []string
	used := 0
	for _, p := range ports {
		size, text := 1, strconv.Itoa(p.From)
		if p.To != p.From {
			size, text = 2, text+"-"+strconv.Itoa(p.To)
		}
		if used+size > maxMultiPorts {
			out, group, used = append(out, strings.Join(group, ",")), nil, 0
		}
		group, used = append(group, text), used+size
	}
	return append(out, strings.Join(group, ","))
}
