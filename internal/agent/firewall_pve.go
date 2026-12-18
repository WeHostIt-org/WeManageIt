package agent

// The Proxmox VE firewall, read from its configuration files in the
// cluster file system: /etc/pve/firewall/cluster.fw (the datacenter),
// /etc/pve/nodes/<node>/host.fw (this node) and /etc/pve/firewall/<vmid>.fw
// (each guest). Nothing runs to read them. Security groups are resolved
// where a level uses them, IP sets and aliases are listed, and each rule
// keeps the level and section it came from.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// pveFirewall is what the files say.
type pveFirewall struct {
	// Levels are datacenter, node and guest <vmid>, each with its options.
	Levels   []pveLevel
	Rules    []agentprotocol.FirewallRule
	Policies []agentprotocol.FirewallPolicy
	// Enabled is the datacenter's switch; guests have their own.
	Enabled  bool
	LogLevel map[string]string
	Aliases  map[string]string
	IPSets   map[string][]string
	// Truncated says reading stopped at pveMaxRules rules.
	Truncated bool
}

// pveMaxRules is the most rules read, groups expanded included.
const pveMaxRules = 5000

type pveLevel struct {
	Scope   string
	Enabled bool
	// Set says whether the file said enable at all.
	Set bool
}

// pveFile is one parsed .fw file.
type pveFile struct {
	options map[string]string
	rules   []pveRule
	groups  map[string][]pveRule
	aliases map[string]string
	ipsets  map[string][]string
}

type pveRule struct {
	line     string
	section  string
	disabled bool
}

var pveSection = regexp.MustCompile(`^\[(OPTIONS|RULES|ALIASES|IPSET\s+[A-Za-z0-9_-]+|group\s+[A-Za-z0-9_-]+)\]`)

// parsePVEFile reads one .fw file. Anything it does not know is skipped.
func parsePVEFile(text string) pveFile {
	f := pveFile{options: map[string]string{}, groups: map[string][]pveRule{}, aliases: map[string]string{}, ipsets: map[string][]string{}}
	section := ""
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := pveSection.FindStringSubmatch(line); m != nil {
			section = strings.Join(strings.Fields(m[1]), " ")
			continue
		}
		switch {
		case section == "OPTIONS":
			if k, v, ok := strings.Cut(line, ":"); ok {
				f.options[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		case section == "ALIASES":
			if fs := strings.Fields(line); len(fs) >= 2 {
				f.aliases[strings.ToLower(fs[0])] = fs[1]
			}
		case strings.HasPrefix(section, "IPSET "):
			name := strings.ToLower(strings.TrimPrefix(section, "IPSET "))
			if fs := strings.Fields(line); len(fs) >= 1 && len(f.ipsets[name]) < agentprotocol.MaxSetMembers {
				f.ipsets[name] = append(f.ipsets[name], fs[0])
			}
		case section == "RULES" || strings.HasPrefix(section, "group "):
			r := pveRule{line: line, section: section}
			if strings.HasPrefix(line, "|") {
				r.disabled, r.line = true, strings.TrimPrefix(line, "|")
			}
			if section == "RULES" {
				f.rules = append(f.rules, r)
			} else {
				g := strings.ToLower(strings.TrimPrefix(section, "group "))
				f.groups[g] = append(f.groups[g], r)
			}
		}
	}
	return f
}

// pveRuleOf normalises one rule line, such as
// "IN SSH(ACCEPT) -i vmbr0 -source +trusted -log nolog # admins".
func pveRuleOf(r pveRule, scope, chain string) agentprotocol.FirewallRule {
	out := agentprotocol.FirewallRule{Engine: agentprotocol.EngineProxmox, Table: scope, Chain: chain, Native: r.line, Expressed: true}
	line := r.line
	if i := strings.Index(line, "#"); i >= 0 {
		out.Comment = strings.TrimSpace(line[i+1:])
		line = line[:i]
	}
	fs := strings.Fields(line)
	if len(fs) < 2 {
		out.Action, out.Expressed = "unknown", false
		return out
	}
	switch strings.ToUpper(fs[0]) {
	case "IN":
		out.Direction = "in"
	case "OUT":
		out.Direction = "out"
	case "FORWARD":
		out.Direction = "forward"
	case "GROUP":
		out.Action, out.Target = "group", fs[1]
		if r.disabled {
			out.State, out.Expressed = "disabled", false
		}
		return out
	default:
		out.Action, out.Expressed = "unknown", false
		return out
	}
	action := fs[1]
	if i := strings.Index(action, "("); i > 0 && strings.HasSuffix(action, ")") {
		// A macro such as SSH(ACCEPT): its ports are Proxmox's.
		out.Target = action[:i]
		action = action[i+1 : len(action)-1]
		out.Expressed = false
	}
	switch strings.ToUpper(action) {
	case "ACCEPT":
		out.Action = "allow"
	case "DROP":
		out.Action = "drop"
	case "REJECT":
		out.Action = "reject"
	default:
		out.Action, out.Expressed = strings.ToLower(action), false
	}
	for i := 2; i < len(fs); i++ {
		v := ""
		if i+1 < len(fs) {
			v = fs[i+1]
		}
		switch fs[i] {
		case "-p":
			out.Proto, i = strings.ToLower(v), i+1
		case "-dport":
			out.Ports, i = v, i+1
		case "-sport":
			out.SourcePorts, i = v, i+1
		case "-source":
			out.Source, i = v, i+1
		case "-dest":
			out.Destination, i = v, i+1
		case "-i", "-iface":
			out.InInterface, i = v, i+1
		case "-log":
			out.Log, i = v != "" && v != "nolog", i+1
		case "-icmp-type", "-icmpv6-type":
			i++
		default:
			out.Expressed = false
		}
	}
	if strings.HasPrefix(out.Source, "+") {
		out.Set = strings.TrimPrefix(out.Source, "+")
	} else if strings.HasPrefix(out.Destination, "+") {
		out.Set = strings.TrimPrefix(out.Destination, "+")
	}
	if r.disabled {
		out.State, out.Expressed = "disabled", false
	}
	return out
}

// parsePVEFirewall reads the datacenter's file, this node's and the
// guests' (vmid to text), in that order. Groups and IP sets live in the
// datacenter's file; a level's GROUP rule is replaced by the group's rules.
func parsePVEFirewall(cluster, host string, guests map[int]string) pveFirewall {
	dc := parsePVEFile(cluster)
	res := pveFirewall{Aliases: dc.aliases, IPSets: dc.ipsets, LogLevel: map[string]string{}}
	res.Enabled = dc.options["enable"] == "1"
	add := func(scope string, f pveFile, defaults bool) {
		_, set := f.options["enable"]
		res.Levels = append(res.Levels, pveLevel{Scope: scope, Enabled: f.options["enable"] == "1", Set: set})
		for _, dir := range []string{"in", "out"} {
			if p := f.options["policy_"+dir]; p != "" {
				res.Policies = append(res.Policies, agentprotocol.FirewallPolicy{Scope: scope, Direction: dir, Policy: strings.ToLower(p)})
			} else if defaults {
				// Proxmox's defaults when the file says nothing.
				res.Policies = append(res.Policies, agentprotocol.FirewallPolicy{Scope: scope, Direction: dir, Policy: map[string]string{"in": "drop", "out": "accept"}[dir]})
			}
		}
		if l := f.options["log_level_in"]; l != "" {
			res.LogLevel[scope] = l
		}
		for _, r := range f.rules {
			if len(res.Rules) >= pveMaxRules {
				res.Truncated = true
				return
			}
			nr := pveRuleOf(r, scope, "RULES")
			if nr.Action == "group" && !r.disabled {
				g := strings.ToLower(nr.Target)
				for _, gr := range dc.groups[g] {
					if len(res.Rules) >= pveMaxRules {
						res.Truncated = true
						return
					}
					res.Rules = append(res.Rules, pveRuleOf(gr, scope, "group "+g))
				}
				continue
			}
			// A disabled group reference stays one rule, marked disabled.
			res.Rules = append(res.Rules, nr)
		}
	}
	add("datacenter", dc, true)
	if host != "" {
		add("node", parsePVEFile(host), false)
	}
	ids := make([]int, 0, len(guests))
	for id := range guests {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		add("guest "+strconv.Itoa(id), parsePVEFile(guests[id]), true)
	}
	return res
}

var pveGuestFile = regexp.MustCompile(`^([0-9]{3,9})\.fw$`)

// hostDir lists the names in a directory below the host root.
func (c *Client) hostDir(rel string) []string {
	entries, err := os.ReadDir(filepath.Join(c.config.HostRoot, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Type().IsRegular() {
			out = append(out, e.Name())
		}
	}
	return out
}

// readPVEFirewall adds the Proxmox VE firewall when this is a Proxmox host,
// and returns how many rules it read.
func readPVEFirewall(ctx context.Context, h hostSources, res *agentprotocol.FirewallState, add func(agentprotocol.FirewallEngine)) int {
	e := agentprotocol.FirewallEngine{ID: agentprotocol.EngineProxmox, State: agentprotocol.FirewallNotInstalled, Capabilities: []string{agentprotocol.CapDetect}}
	cluster, ok := h.file("etc/pve/firewall/cluster.fw", 4<<20)
	if !ok && !h.binary("pve-firewall") && !h.binary("proxmox-firewall") {
		add(e)
		return 0
	}
	e.Capabilities = append(e.Capabilities, agentprotocol.CapReadState, agentprotocol.CapReadLogs)
	e.Backend = "pve-firewall"
	if h.binary("proxmox-firewall") {
		if out, err := h.run(ctx, "proxmox-firewall-active"); err == nil && strings.TrimSpace(out) == "active" {
			e.Backend = "proxmox-firewall (nftables)"
		}
	}
	host := ""
	if name, ok := h.file("etc/hostname", 256); ok {
		// Proxmox names the node by the host name's first label.
		if n, _, _ := strings.Cut(strings.TrimSpace(name), "."); hostLabel.MatchString(n) {
			host, _ = h.file("etc/pve/nodes/"+n+"/host.fw", 4<<20)
		}
	}
	guests := map[int]string{}
	if h.dir != nil {
		for _, f := range h.dir("etc/pve/firewall") {
			if m := pveGuestFile.FindStringSubmatch(f); m != nil && len(guests) < 2000 {
				id, _ := strconv.Atoi(m[1])
				if text, ok := h.file("etc/pve/firewall/"+f, 4<<20); ok {
					guests[id] = text
				}
			}
		}
	}
	p := parsePVEFirewall(cluster, host, guests)
	e.Policies, e.Rules = p.Policies, len(p.Rules)
	e.State = agentprotocol.FirewallOK
	if !p.Enabled {
		e.State, e.Message = agentprotocol.FirewallInactive, "The Proxmox VE firewall is off at the datacenter level"
	} else if p.Truncated {
		e.Message = "Only the first 5000 rules were read"
	} else if len(p.LogLevel) == 0 {
		e.Message = "Logging is off: set log_level_in (for example info) on a level to see dropped traffic"
	}
	res.Rules = append(res.Rules, p.Rules...)
	add(e)
	return len(p.Rules)
}

// hostLabel is a host name as /etc/hostname holds it.
var hostLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)
