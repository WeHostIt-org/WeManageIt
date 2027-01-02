package fwrules

import (
	"errors"
	"strings"
)

// TemplateInfo describes a rule template.
type TemplateInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// NeedsSources is set when the template needs the management addresses
	// from the firewall settings.
	NeedsSources bool `json:"needsSources"`
	// NeedsPorts is set when the template takes a port range.
	NeedsPorts bool `json:"needsPorts"`
}

// dockerNote is what a default deny does not cover: ports Docker publishes
// are forwarded to containers (DNAT in prerouting, then the forward hook),
// so they never pass this table's input chain.
const dockerNote = "Ports Docker publishes are forwarded to containers and are not filtered by these rules."

// Templates are the starting points offered for a new rule set.
var Templates = []TemplateInfo{
	{ID: "default-deny", Name: "Default Deny Inbound", Description: "Drop incoming traffic to the host no rule allows; allow SSH on port 22 (from the management addresses when set), ping, IPv6 neighbour discovery and containers reaching the host. " + dockerNote},
	{ID: "ssh-admin", Name: "SSH From Management Addresses", Description: "Allow SSH on port 22 from the management addresses and drop it from everywhere else; everything else is unchanged.", NeedsSources: true},
	{ID: "game-server", Name: "Game Server Ports", Description: "Default deny inbound to the host, with a TCP and UDP port range open to everyone, such as a game server's allocations. " + dockerNote, NeedsPorts: true},
	{ID: "pangolin-netbird", Name: "Pangolin and NetBird Ports", Description: "Default deny inbound to the host; allow web traffic (80 and 443), WireGuard (UDP 51820 and 21820), SSH on port 22 from the management addresses, ping and containers. " + dockerNote},
}

// Template builds a template's rule set. sources are the management
// addresses (may be empty unless the template needs them); ports is the
// port range for templates that take one.
func Template(id string, sources []string, ports PortRange) (Ruleset, error) {
	ssh := Rule{ID: "ssh", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{22, 22}}, Remote: sources, Comment: "SSH"}
	base := []Rule{
		ssh,
		{ID: "ping", Direction: In, Action: Accept, Proto: ICMP, Comment: "Ping"},
		{ID: "icmpv6", Direction: In, Action: Accept, Proto: ICMPv6, Comment: "IPv6 neighbour discovery and ping"},
		{ID: "containers", Direction: In, Action: Accept, Interface: "docker0", Comment: "Containers reaching the host"},
		{ID: "container-networks", Direction: In, Action: Accept, Interface: "br-*", Comment: "Compose networks reaching the host"},
	}
	var rs Ruleset
	switch id {
	case "default-deny":
		rs = Ruleset{InputPolicy: Drop, Rules: base}
	case "ssh-admin":
		if len(sources) == 0 {
			return rs, errors.New("Set the management addresses in the firewall settings first")
		}
		rs = Ruleset{InputPolicy: Accept, Rules: []Rule{ssh, {ID: "ssh-others", Direction: In, Action: Drop, Proto: TCP, Ports: []PortRange{{22, 22}}, Comment: "SSH from anywhere else"}}}
	case "game-server":
		if ports.From < 1 || ports.To < ports.From || ports.To > 65535 {
			return rs, errors.New("Give the port range, such as 27015 to 27030")
		}
		rs = Ruleset{InputPolicy: Drop, Rules: append(base,
			Rule{ID: "game-tcp", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{ports}, Comment: "Game server"},
			Rule{ID: "game-udp", Direction: In, Action: Accept, Proto: UDP, Ports: []PortRange{ports}, Comment: "Game server"})}
	case "pangolin-netbird":
		rs = Ruleset{InputPolicy: Drop, Rules: append(base,
			Rule{ID: "web", Direction: In, Action: Accept, Proto: TCP, Ports: []PortRange{{80, 80}, {443, 443}}, Comment: "Web through the proxy"},
			Rule{ID: "wireguard", Direction: In, Action: Accept, Proto: UDP, Ports: []PortRange{{21820, 21820}, {51820, 51820}}, Comment: "WireGuard tunnels"})}
	default:
		return rs, errors.New("Unknown template")
	}
	return Normalize(rs)
}

// ForWindows is a template's rule set for Windows Firewall: Remote Desktop
// in place of SSH, and no rules for Linux's container networks. Windows
// itself drops incoming traffic that nothing allows.
func ForWindows(rs Ruleset) (Ruleset, error) {
	out := Ruleset{Engine: Windows, InputPolicy: Accept}
	for _, r := range rs.Rules {
		if r.Interface != "" {
			continue
		}
		if len(r.Ports) == 1 && r.Ports[0] == (PortRange{22, 22}) {
			r.ID, r.Ports = strings.Replace(r.ID, "ssh", "rdp", 1), []PortRange{{3389, 3389}}
			r.Comment = strings.Replace(r.Comment, "SSH", "Remote Desktop", 1)
		}
		out.Rules = append(out.Rules, r)
	}
	return Normalize(out)
}
