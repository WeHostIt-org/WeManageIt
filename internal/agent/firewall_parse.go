package agent

// Parsers for host firewall output, into the normalised rule model
// (agentprotocol.FirewallRule). Each is a pure function of the text an
// engine wrote, so they are tested against recorded output and fuzzed:
//
//   - nftables: `nft -j list ruleset` (libnftables-json(5));
//   - iptables and ip6tables: `iptables-save -c` (iptables-save(8));
//   - UFW: /etc/ufw/ufw.conf, /etc/default/ufw and the "### tuple ###"
//     lines of /etc/ufw/user.rules and user6.rules;
//   - firewalld: `firewall-cmd --list-all-zones` (firewall-cmd(1));
//   - kernel netfilter LOG lines, as UFW and LOG rules write them.
//
// None of them executes anything.

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// maxNative is the most of a rule's native text kept.
const maxNative = 1000

func clipText(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// directionOf names a chain's direction from its hook or its name.
func directionOf(hookOrName string) string {
	s := strings.ToLower(hookOrName)
	switch {
	case strings.Contains(s, "input") || s == "in":
		return "in"
	case strings.Contains(s, "output") || s == "out":
		return "out"
	case strings.Contains(s, "forward") || strings.HasPrefix(s, "docker"):
		return "forward"
	case strings.Contains(s, "prerouting") || strings.Contains(s, "postrouting"):
		return "nat"
	}
	return ""
}

// actionOf maps a verdict or target to the normalised action.
func actionOf(target string) (action, jump string) {
	switch strings.ToUpper(target) {
	case "ACCEPT":
		return "accept", ""
	case "DROP":
		return "drop", ""
	case "REJECT":
		return "reject", ""
	case "RETURN":
		return "return", ""
	case "LOG", "NFLOG", "ULOG":
		return "log", ""
	case "MASQUERADE", "SNAT", "DNAT", "REDIRECT":
		return "nat", strings.ToLower(target)
	case "":
		return "none", ""
	}
	return "jump", target
}

// ---- nftables ------------------------------------------------------------

type nftDoc struct {
	Nftables []map[string]json.RawMessage `json:"nftables"`
}

type nftChain struct {
	Family, Table, Name, Type, Hook, Policy string
	Handle                                  int64
}

type nftRule struct {
	Family, Table, Chain, Comment string
	Handle                        int64
	Expr                          []map[string]json.RawMessage
}

type nftSet struct {
	Family, Table, Name string
	Elem                []json.RawMessage
}

// nftParsed is what an nftables ruleset holds.
type nftParsed struct {
	Version  string
	Tables   []string
	Policies []agentprotocol.FirewallPolicy
	Rules    []agentprotocol.FirewallRule
	// Chains are the chain names, for telling Docker's and UFW's apart.
	Chains []string
}

// parseNftJSON reads `nft -j list ruleset`.
func parseNftJSON(text string) (nftParsed, error) {
	var out nftParsed
	var doc nftDoc
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		return out, fmt.Errorf("nft answered in a form the agent does not read: %w", err)
	}
	hooks := map[string]string{}
	sets := map[string][]string{}
	var rules []nftRule
	for _, item := range doc.Nftables {
		for kind, raw := range item {
			switch kind {
			case "metainfo":
				var m struct {
					Version string `json:"version"`
				}
				if json.Unmarshal(raw, &m) == nil {
					out.Version = m.Version
				}
			case "table":
				var t struct{ Family, Name string }
				if json.Unmarshal(raw, &t) == nil {
					out.Tables = append(out.Tables, t.Family+" "+t.Name)
				}
			case "chain":
				var c nftChain
				if json.Unmarshal(raw, &c) != nil {
					continue
				}
				key := c.Family + "/" + c.Table + "/" + c.Name
				out.Chains = append(out.Chains, c.Name)
				if c.Hook != "" {
					hooks[key] = c.Hook
					if c.Policy != "" {
						out.Policies = append(out.Policies, agentprotocol.FirewallPolicy{Scope: c.Family + " " + c.Table + " " + c.Name, Direction: directionOf(c.Hook), Policy: c.Policy})
					}
				}
			case "rule":
				var r nftRule
				if json.Unmarshal(raw, &r) == nil {
					rules = append(rules, r)
				}
			case "set":
				var s nftSet
				if json.Unmarshal(raw, &s) != nil {
					continue
				}
				var members []string
				for _, e := range s.Elem {
					if v, ok := nftValue(e); ok && len(members) < agentprotocol.MaxSetMembers {
						members = append(members, v)
					}
				}
				sets[s.Family+"/"+s.Table+"/"+s.Name] = members
			}
		}
	}
	for _, r := range rules {
		key := r.Family + "/" + r.Table + "/" + r.Chain
		dir := directionOf(hooks[key])
		if dir == "" {
			dir = directionOf(r.Chain)
		}
		rule := nftRuleOf(r, dir)
		if rule.Set != "" && (rule.Action == "drop" || rule.Action == "reject") {
			rule.Members = sets[r.Family+"/"+r.Table+"/"+rule.Set]
		}
		out.Rules = append(out.Rules, rule)
	}
	return out, nil
}

// nftValue reads an expression's value as text: a string, number,
// prefix, range, set literal or set element.
func nftValue(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String(), true
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		parts := []string{}
		for _, x := range list {
			v, ok := nftValue(x)
			if !ok {
				return "", false
			}
			parts = append(parts, v)
		}
		return strings.Join(parts, ","), true
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || len(obj) != 1 {
		return "", false
	}
	for k, v := range obj {
		switch k {
		case "prefix":
			var p struct {
				Addr json.RawMessage `json:"addr"`
				Len  int             `json:"len"`
			}
			if json.Unmarshal(v, &p) != nil {
				return "", false
			}
			a, ok := nftValue(p.Addr)
			return a + "/" + strconv.Itoa(p.Len), ok
		case "range":
			var r []json.RawMessage
			if json.Unmarshal(v, &r) != nil || len(r) != 2 {
				return "", false
			}
			a, ok1 := nftValue(r[0])
			b, ok2 := nftValue(r[1])
			return a + "-" + b, ok1 && ok2
		case "set":
			return nftValue(v)
		case "elem":
			var e struct {
				Val json.RawMessage `json:"val"`
			}
			if json.Unmarshal(v, &e) != nil {
				return "", false
			}
			return nftValue(e.Val)
		}
	}
	return "", false
}

// nftRuleOf normalises one nftables rule.
func nftRuleOf(r nftRule, dir string) agentprotocol.FirewallRule {
	rule := agentprotocol.FirewallRule{Engine: agentprotocol.EngineNftables, Family: r.Family, Table: r.Table, Chain: r.Chain, Direction: dir,
		Comment: r.Comment, NativeID: strconv.FormatInt(r.Handle, 10), Expressed: true, Action: "none"}
	native, _ := json.Marshal(r.Expr)
	rule.Native = clipText(string(native), maxNative)
	negated := false
	for _, stmt := range r.Expr {
		for kind, raw := range stmt {
			switch kind {
			case "match":
				var m struct {
					Op    string                     `json:"op"`
					Left  map[string]json.RawMessage `json:"left"`
					Right json.RawMessage            `json:"right"`
				}
				if json.Unmarshal(raw, &m) != nil {
					rule.Expressed = false
					continue
				}
				if m.Op == "!=" {
					negated = true
				}
				right, ok := nftValue(m.Right)
				if !ok {
					rule.Expressed = false
					continue
				}
				setRef := ""
				if strings.HasPrefix(right, "@") {
					setRef = strings.TrimPrefix(right, "@")
				}
				if !nftMatch(&rule, m.Left, right, setRef) {
					rule.Expressed = false
				}
			case "counter":
				var c struct {
					Packets uint64 `json:"packets"`
					Bytes   uint64 `json:"bytes"`
				}
				if json.Unmarshal(raw, &c) == nil {
					rule.Packets, rule.Bytes = c.Packets, c.Bytes
				}
			case "accept", "drop", "return", "continue", "queue":
				rule.Action = kind
				if kind == "continue" || kind == "queue" {
					rule.Action, rule.Target = "jump", kind
				}
			case "reject":
				rule.Action = "reject"
			case "jump", "goto":
				var t struct {
					Target string `json:"target"`
				}
				_ = json.Unmarshal(raw, &t)
				rule.Action, rule.Target = "jump", t.Target
			case "log":
				rule.Log = true
				if rule.Action == "none" {
					rule.Action = "log"
				}
			case "masquerade", "snat", "dnat", "redirect":
				rule.Action, rule.Target = "nat", kind
			case "comment":
			default:
				rule.Expressed = false
			}
		}
	}
	if negated {
		rule.Expressed = false
	}
	return rule
}

// nftMatch puts a match's value into the rule; false when it is not one
// the model holds.
func nftMatch(rule *agentprotocol.FirewallRule, left map[string]json.RawMessage, right, setRef string) bool {
	if raw, ok := left["payload"]; ok {
		var p struct{ Protocol, Field string }
		if json.Unmarshal(raw, &p) != nil {
			return false
		}
		switch {
		case p.Field == "saddr" && (p.Protocol == "ip" || p.Protocol == "ip6"):
			if setRef != "" {
				rule.Set = setRef
				return true
			}
			rule.Source = right
		case p.Field == "daddr" && (p.Protocol == "ip" || p.Protocol == "ip6"):
			if setRef != "" {
				rule.Set = setRef
				return true
			}
			rule.Destination = right
		case p.Field == "dport" && setRef == "":
			rule.Proto, rule.Ports = p.Protocol, right
		case p.Field == "sport" && setRef == "":
			rule.Proto, rule.SourcePorts = p.Protocol, right
		default:
			return false
		}
		return true
	}
	if raw, ok := left["meta"]; ok {
		var m struct{ Key string }
		if json.Unmarshal(raw, &m) != nil {
			return false
		}
		switch m.Key {
		case "l4proto", "protocol":
			rule.Proto = right
		case "iifname", "iif":
			rule.InInterface = right
		case "oifname", "oif":
			rule.OutIface = right
		case "nfproto":
			rule.Family = right
		default:
			return false
		}
		return true
	}
	if raw, ok := left["ct"]; ok {
		var c struct{ Key string }
		if json.Unmarshal(raw, &c) != nil || c.Key != "state" {
			return false
		}
		rule.State = right
		return true
	}
	return false
}

// ---- iptables-save -------------------------------------------------------

var iptablesVersion = regexp.MustCompile(`iptables-save v(\d+(?:\.\d+)*)(?: \((nf_tables|legacy)\))?`)

// iptParsed is what iptables-save wrote.
type iptParsed struct {
	Version, Backend string
	Policies         []agentprotocol.FirewallPolicy
	Rules            []agentprotocol.FirewallRule
	Chains           []string
}

// splitArgs splits an iptables-save rule line into its words, keeping
// double-quoted strings (comments) whole.
func splitArgs(line string) []string {
	var out []string
	var b strings.Builder
	quoted, escaped, any := false, false, false
	for _, r := range line {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
			any = true
		case (r == ' ' || r == '\t') && !quoted:
			if b.Len() > 0 || any {
				out = append(out, b.String())
				b.Reset()
				any = false
			}
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() > 0 || any {
		out = append(out, b.String())
	}
	return out
}

// parseIptablesSave reads `iptables-save -c` (or without -c); engine is
// iptables or ip6tables.
func parseIptablesSave(text, engine string) iptParsed {
	var out iptParsed
	family := "ip"
	if engine == agentprotocol.EngineIp6tables {
		family = "ip6"
	}
	table := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#"):
			if m := iptablesVersion.FindStringSubmatch(line); m != nil && out.Version == "" {
				out.Version, out.Backend = m[1], m[2]
			}
		case strings.HasPrefix(line, "*"):
			table = strings.TrimPrefix(line, "*")
		case line == "COMMIT":
			table = ""
		case strings.HasPrefix(line, ":"):
			f := strings.Fields(line[1:])
			if len(f) >= 2 {
				out.Chains = append(out.Chains, f[0])
				if f[1] != "-" {
					out.Policies = append(out.Policies, agentprotocol.FirewallPolicy{Scope: family + " " + table + " " + f[0], Direction: directionOf(f[0]), Policy: strings.ToLower(f[1])})
				}
			}
		default:
			if r, ok := iptablesRule(line, engine, family, table); ok {
				out.Rules = append(out.Rules, r)
			}
		}
	}
	return out
}

var counterPrefix = regexp.MustCompile(`^\[(\d+):(\d+)\]\s+`)

// iptablesRule normalises one "-A CHAIN …" line.
func iptablesRule(line, engine, family, table string) (agentprotocol.FirewallRule, bool) {
	rule := agentprotocol.FirewallRule{Engine: engine, Family: family, Table: table, Expressed: true, Action: "none"}
	if m := counterPrefix.FindStringSubmatch(line); m != nil {
		rule.Packets, _ = strconv.ParseUint(m[1], 10, 64)
		rule.Bytes, _ = strconv.ParseUint(m[2], 10, 64)
		line = line[len(m[0]):]
	}
	rule.Native = clipText(line, maxNative)
	args := splitArgs(line)
	if len(args) < 2 || args[0] != "-A" {
		return rule, false
	}
	rule.Chain = args[1]
	rule.Direction = directionOf(rule.Chain)
	value := func(i int) string {
		if i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	for i := 2; i < len(args); i++ {
		a := args[i]
		switch a {
		case "!":
			rule.Expressed = false
		case "-s", "--source":
			rule.Source = value(i)
			i++
		case "-d", "--destination":
			rule.Destination = value(i)
			i++
		case "-p", "--protocol":
			rule.Proto = value(i)
			i++
		case "-i", "--in-interface":
			rule.InInterface = value(i)
			i++
		case "-o", "--out-interface":
			rule.OutIface = value(i)
			i++
		case "--dport", "--dports", "--destination-port", "--destination-ports":
			rule.Ports = strings.ReplaceAll(value(i), ":", "-")
			i++
		case "--sport", "--sports", "--source-port", "--source-ports":
			rule.SourcePorts = strings.ReplaceAll(value(i), ":", "-")
			i++
		case "--ctstate", "--state":
			rule.State = strings.ToLower(value(i))
			i++
		case "--comment":
			rule.Comment = value(i)
			i++
		case "--match-set":
			rule.Set = value(i)
			i += 2
		case "-m", "--match":
			i++
		case "-j", "--jump", "-g", "--goto":
			rule.Action, rule.Target = actionOf(value(i))
			if rule.Action == "log" {
				rule.Log = true
			}
			i++
		case "--log-prefix", "--log-level", "--reject-with", "--to-destination", "--to-source", "--to-ports", "--nflog-group", "--nflog-prefix":
			i++
		default:
			if strings.HasPrefix(a, "-") {
				rule.Expressed = false
				// The option's value, if any, follows.
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
				}
			}
		}
	}
	if strings.HasSuffix(rule.Source, "/32") || strings.HasSuffix(rule.Source, "/128") {
		rule.Source = strings.Split(rule.Source, "/")[0]
	}
	if strings.HasSuffix(rule.Destination, "/32") || strings.HasSuffix(rule.Destination, "/128") {
		rule.Destination = strings.Split(rule.Destination, "/")[0]
	}
	return rule, true
}

// ---- UFW -----------------------------------------------------------------

// ufwParsed is what UFW's files say.
type ufwParsed struct {
	Enabled  bool
	LogLevel string
	Policies []agentprotocol.FirewallPolicy
	Rules    []agentprotocol.FirewallRule
}

// shellValue reads KEY=value and KEY="value" lines.
func shellValues(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return out
}

// parseUFW reads ufw.conf, /etc/default/ufw and the user rules files (IPv4
// then IPv6).
func parseUFW(conf, defaults string, rulesFiles ...string) ufwParsed {
	c, d := shellValues(conf), shellValues(defaults)
	out := ufwParsed{Enabled: strings.EqualFold(c["ENABLED"], "yes"), LogLevel: c["LOGLEVEL"]}
	for _, p := range []struct{ key, dir string }{{"DEFAULT_INPUT_POLICY", "in"}, {"DEFAULT_OUTPUT_POLICY", "out"}, {"DEFAULT_FORWARD_POLICY", "forward"}} {
		if v := d[p.key]; v != "" {
			out.Policies = append(out.Policies, agentprotocol.FirewallPolicy{Scope: "ufw", Direction: p.dir, Policy: strings.ToLower(v)})
		}
	}
	for i, text := range rulesFiles {
		family := "ip"
		if i > 0 {
			family = "ip6"
		}
		n := 0
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "### tuple ###") {
				continue
			}
			n++
			if r, ok := ufwTuple(strings.TrimSpace(strings.TrimPrefix(line, "### tuple ###")), family, n); ok {
				out.Rules = append(out.Rules, r)
			}
		}
	}
	return out
}

// ufwTuple reads a tuple: action proto dport dst sport src [dapp sapp]
// direction[_iface][!out_iface] [comment=<hex>]. The action may carry
// route: and _log or _log-all.
func ufwTuple(t, family string, n int) (agentprotocol.FirewallRule, bool) {
	rule := agentprotocol.FirewallRule{Engine: agentprotocol.EngineUFW, Family: family, Table: "ufw", Native: clipText("### tuple ### "+t, maxNative), NativeID: strconv.Itoa(n), Expressed: true}
	f := strings.Fields(t)
	if len(f) > 0 && strings.HasPrefix(f[len(f)-1], "comment=") {
		if b, err := hex.DecodeString(strings.TrimPrefix(f[len(f)-1], "comment=")); err == nil {
			rule.Comment = string(b)
		}
		f = f[:len(f)-1]
	}
	if len(f) != 7 && len(f) != 9 {
		return rule, false
	}
	action := f[0]
	route := strings.HasPrefix(action, "route:")
	action = strings.TrimPrefix(action, "route:")
	if base, _, found := strings.Cut(action, "_log"); found {
		rule.Log, action = true, base
	}
	switch action {
	case "allow":
		rule.Action = "accept"
	case "deny":
		rule.Action = "drop"
	case "reject":
		rule.Action = "reject"
	case "limit":
		rule.Action, rule.Target = "accept", "limit"
	default:
		return rule, false
	}
	any := func(s string) string {
		if s == "any" || s == "0.0.0.0/0" || s == "::/0" {
			return ""
		}
		return s
	}
	rule.Proto, rule.Ports, rule.Destination, rule.SourcePorts, rule.Source = any(f[1]), any(f[2]), any(f[3]), any(f[4]), any(f[5])
	rule.Ports = strings.ReplaceAll(rule.Ports, ":", "-")
	dir := f[len(f)-1]
	if len(f) == 9 {
		for _, app := range f[6:8] {
			if app != "-" {
				rule.Target = strings.ReplaceAll(app, "%20", " ")
			}
		}
	}
	in, out, _ := strings.Cut(dir, "!")
	switch {
	case strings.HasPrefix(in, "in"):
		rule.Direction = "in"
		rule.InInterface = strings.TrimPrefix(strings.TrimPrefix(in, "in"), "_")
	case strings.HasPrefix(in, "out"):
		rule.Direction = "out"
		rule.OutIface = strings.TrimPrefix(strings.TrimPrefix(in, "out"), "_")
	default:
		return rule, false
	}
	if out != "" {
		rule.OutIface = strings.TrimPrefix(strings.TrimPrefix(out, "out"), "_")
	}
	if route {
		rule.Direction = "forward"
	}
	rule.Chain = "ufw-user-" + map[string]string{"in": "input", "out": "output", "forward": "forward"}[rule.Direction]
	return rule, true
}

// ---- firewalld -----------------------------------------------------------

// fwdZone is one zone of firewall-cmd --list-all-zones.
type fwdZone struct {
	Name            string
	Active, Default bool
	Fields          map[string]string
	Rich            []string
}

var zoneHeader = regexp.MustCompile(`^([A-Za-z0-9_.-]+)(?: \(([^)]*)\))?\s*$`)

// parseFirewalldZones reads firewall-cmd --list-all-zones.
func parseFirewalldZones(text string) []fwdZone {
	var zones []fwdZone
	var cur *fwdZone
	inRich := false
	for _, raw := range strings.Split(text, "\n") {
		if strings.TrimSpace(raw) == "" {
			inRich = false
			continue
		}
		if raw[0] != ' ' && raw[0] != '\t' {
			m := zoneHeader.FindStringSubmatch(strings.TrimSpace(raw))
			if m == nil {
				cur = nil
				continue
			}
			zones = append(zones, fwdZone{Name: m[1], Fields: map[string]string{}})
			cur = &zones[len(zones)-1]
			for _, flag := range strings.Split(m[2], ",") {
				switch strings.TrimSpace(flag) {
				case "active":
					cur.Active = true
				case "default":
					cur.Default = true
				}
			}
			inRich = false
			continue
		}
		if cur == nil {
			continue
		}
		line := strings.TrimSpace(raw)
		if inRich && strings.HasPrefix(line, "rule") {
			cur.Rich = append(cur.Rich, line)
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			if inRich {
				cur.Rich = append(cur.Rich, line)
			}
			continue
		}
		k = strings.TrimSpace(k)
		cur.Fields[k] = strings.TrimSpace(v)
		inRich = k == "rich rules"
		if inRich && strings.TrimSpace(v) != "" {
			cur.Rich = append(cur.Rich, strings.TrimSpace(v))
		}
	}
	return zones
}

var richAttr = regexp.MustCompile(`(\w[\w-]*)="([^"]*)"`)

// firewalldRules normalises the active and default zones: their target,
// services, ports, source bindings and rich rules.
func firewalldRules(zones []fwdZone) ([]agentprotocol.FirewallPolicy, []agentprotocol.FirewallRule) {
	var policies []agentprotocol.FirewallPolicy
	var rules []agentprotocol.FirewallRule
	for _, z := range zones {
		if !z.Active && !z.Default {
			continue
		}
		target := z.Fields["target"]
		if target != "" {
			policies = append(policies, agentprotocol.FirewallPolicy{Scope: "zone " + z.Name, Direction: "in", Policy: strings.ToLower(target)})
		}
		base := agentprotocol.FirewallRule{Engine: agentprotocol.EngineFirewalld, Table: "firewalld", Chain: z.Name, Direction: "in", Action: "accept", Expressed: true,
			InInterface: strings.Join(strings.Fields(z.Fields["interfaces"]), ",")}
		for _, svc := range strings.Fields(z.Fields["services"]) {
			r := base
			r.Target, r.Native = "service "+svc, "service: "+svc
			rules = append(rules, r)
		}
		for _, p := range strings.Fields(z.Fields["ports"]) {
			r := base
			port, proto, _ := strings.Cut(p, "/")
			r.Ports, r.Proto, r.Native = port, proto, "port: "+p
			rules = append(rules, r)
		}
		for _, src := range strings.Fields(z.Fields["sources"]) {
			r := base
			r.Source, r.Action, r.Native = src, "jump", "source: "+src
			r.Target = "zone " + z.Name
			rules = append(rules, r)
		}
		for _, rich := range z.Rich {
			rules = append(rules, firewalldRich(base, rich))
		}
	}
	return policies, rules
}

// firewalldRich normalises a rich rule (firewalld.richlanguage(5)).
func firewalldRich(base agentprotocol.FirewallRule, text string) agentprotocol.FirewallRule {
	r := base
	r.Native = clipText(text, maxNative)
	r.Action = "none"
	words := strings.Fields(text)
	for _, w := range words {
		switch w {
		case "accept":
			r.Action = "accept"
		case "drop":
			r.Action = "drop"
		case "reject":
			r.Action = "reject"
		case "log":
			r.Log = true
		case "audit", "mark", "masquerade", "forward-port", "icmp-block", "icmp-type", "source-port", "tcp-mss-clamp":
			r.Expressed = false
		}
	}
	if strings.Contains(text, "not=") || strings.Contains(text, " NOT") || strings.Contains(text, " not ") {
		r.Expressed = false
	}
	// Attributes belong to the element before them.
	element := ""
	for _, part := range strings.Fields(text) {
		if m := richAttr.FindStringSubmatch(part); m != nil {
			switch element + "." + m[1] {
			case "rule.family":
				r.Family = map[string]string{"ipv4": "ip", "ipv6": "ip6"}[m[2]]
			case "source.address":
				r.Source = m[2]
			case "source.ipset":
				r.Set = m[2]
			case "destination.address":
				r.Destination = m[2]
			case "port.port":
				r.Ports = m[2]
			case "port.protocol", "protocol.value":
				r.Proto = m[2]
			case "service.name":
				r.Target = "service " + m[2]
			}
			continue
		}
		element = part
	}
	return r
}

// ---- kernel log ----------------------------------------------------------

var (
	syslogStamp = regexp.MustCompile(`^([A-Z][a-z]{2} [ \d]\d \d\d:\d\d:\d\d) `)
	kernelStamp = regexp.MustCompile(`^\[\s*\d+\.\d+\]\s*`)
	logPrefix   = regexp.MustCompile(`\[([A-Z][A-Za-z0-9 _-]{0,40})\]\s*$`)
)

// parseFirewallLogLine reads a netfilter LOG line ("[UFW BLOCK] IN=eth0 OUT=
// … SRC=… DST=… PROTO=TCP SPT=… DPT=22 …") with its syslog or RFC 3339
// time stamp. year and loc complete syslog times, which have neither.
// pveLogHead is the part of a Proxmox VE firewall log line before IN=.
var pveLogHead = regexp.MustCompile(`^\s*\d+\s+\d+\s+(\S+)\s+(\d{2}/[A-Z][a-z]{2}/\d{4}:\d{2}:\d{2}:\d{2} [+-]\d{4})\s+(.*)$`)

func parseFirewallLogLine(line string, year int, loc *time.Location) (agentprotocol.FirewallEvent, bool) {
	var ev agentprotocol.FirewallEvent
	in := strings.Index(line, "IN=")
	if in < 0 || !strings.Contains(line, " SRC=") {
		return ev, false
	}
	head, body := line[:in], line[in:]
	if f := strings.Fields(head); len(f) > 0 {
		if t, err := time.Parse(time.RFC3339Nano, f[0]); err == nil {
			ev.At = t.UTC()
		}
	}
	if ev.At.IsZero() {
		if m := syslogStamp.FindStringSubmatch(head); m != nil {
			if t, err := time.ParseInLocation("2006 Jan _2 15:04:05", strconv.Itoa(year)+" "+m[1], loc); err == nil {
				ev.At = t.UTC()
			}
		}
	}
	// The log prefix sits just before IN=, after "kernel:" and the kernel's
	// own time stamp.
	if i := strings.LastIndex(head, "kernel:"); i >= 0 {
		head = head[i+len("kernel:"):]
	}
	head = strings.TrimSpace(kernelStamp.ReplaceAllString(strings.TrimSpace(head), ""))
	if m := logPrefix.FindStringSubmatch(head); m != nil {
		ev.Rule = m[1]
	} else if head != "" && len(head) <= 64 {
		ev.Rule = head
	}
	// The Proxmox VE firewall's log: "<vmid> <level> <chain> <time> <rule>:".
	if m := pveLogHead.FindStringSubmatch(line[:in]); m != nil {
		if t, err := time.Parse("02/Jan/2006:15:04:05 -0700", m[2]); err == nil {
			ev.At = t.UTC()
		}
		ev.Rule = strings.TrimSpace(m[1] + " " + strings.TrimSuffix(strings.TrimSpace(m[3]), ":"))
		if len(ev.Rule) > 120 {
			ev.Rule = ev.Rule[:120]
		}
	}
	upper := strings.ToUpper(ev.Rule)
	switch {
	case strings.Contains(upper, "BLOCK") || strings.Contains(upper, "DROP") || strings.Contains(upper, "DENY") || strings.Contains(upper, "REJECT"):
		ev.Action = "block"
	case strings.Contains(upper, "ALLOW") || strings.Contains(upper, "ACCEPT"):
		ev.Action = "allow"
	default:
		ev.Action = "log"
	}
	for _, kv := range strings.Fields(body) {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "IN":
			ev.InInterface = v
		case "SRC":
			if a, err := netip.ParseAddr(v); err == nil {
				ev.Source = a.Unmap().String()
			}
		case "DST":
			if a, err := netip.ParseAddr(v); err == nil {
				ev.Destination = a.Unmap().String()
			}
		case "PROTO":
			ev.Proto = strings.ToLower(v)
		case "DPT":
			ev.Port, _ = strconv.Atoi(v)
		}
	}
	if ev.Source == "" {
		return ev, false
	}
	return ev, true
}

// ---- engines together ----------------------------------------------------

// stackOf decides which engine manages the rules and what conflicts:
// UFW and firewalld write nftables or iptables rules themselves, so either
// is the controlling engine over them; several managers at once, or
// Docker's published ports under UFW or firewalld, are warned about.
func stackOf(engines map[string]agentprotocol.FirewallEngine, published []agentprotocol.PublishedPort, iptBackend string, nftRules, iptRules int) (string, []string) {
	ok := func(id string) bool { return engines[id].State == agentprotocol.FirewallOK }
	conflicts := []string{}
	controlling := ""
	switch {
	case ok(agentprotocol.EngineUFW) && ok(agentprotocol.EngineFirewalld):
		controlling = agentprotocol.EngineUFW
		conflicts = append(conflicts, "UFW and firewalld are both active; they overwrite each other's rules. Keep one.")
	case ok(agentprotocol.EngineUFW):
		controlling = agentprotocol.EngineUFW
	case ok(agentprotocol.EngineFirewalld):
		controlling = agentprotocol.EngineFirewalld
	case ok(agentprotocol.EngineNftables) && nftRules > 0:
		controlling = agentprotocol.EngineNftables
	case ok(agentprotocol.EngineIptables) && iptRules > 0:
		controlling = agentprotocol.EngineIptables
	}
	if (controlling == agentprotocol.EngineUFW || controlling == agentprotocol.EngineFirewalld) && len(published) > 0 {
		names := map[string]bool{}
		for _, p := range published {
			names[p.Container] = true
		}
		list := make([]string, 0, len(names))
		for n := range names {
			list = append(list, n)
		}
		sort.Strings(list)
		if len(list) > 5 {
			list = append(list[:5], fmt.Sprintf("%d more", len(names)-5))
		}
		label := "UFW"
		if controlling == agentprotocol.EngineFirewalld {
			label = "firewalld"
		}
		conflicts = append(conflicts, fmt.Sprintf("Docker publishes %d port(s) that bypass %s's rules (containers %s). Filter them in the DOCKER-USER chain.", len(published), label, strings.Join(list, ", ")))
	}
	if iptBackend == "legacy" && ok(agentprotocol.EngineNftables) && nftRules > 0 && iptRules > 0 {
		conflicts = append(conflicts, "Rules exist in both iptables-legacy and nftables; both filter packets, and nft does not show the legacy rules.")
	}
	return controlling, conflicts
}
