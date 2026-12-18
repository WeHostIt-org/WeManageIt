package proxmox

// The Proxmox VE firewall (Phase 4), managed from the Proxmox tab: the
// datacenter, node and guest levels (options, rules, security groups, IP
// sets and aliases) through Proxmox's API. Two guards keep a change from
// locking everyone out:
//
//   - the lockout guard: turning the datacenter or a node firewall on needs
//     the allow rules the operator picks (SSH, the web interface, a mesh
//     VPN, the proxy path) to exist first, or to be added with the change;
//   - the dead-man switch: a change at the datacenter, a node or a security
//     group runs only with a node Server's agent, which first saves the
//     firewall files and arms a timer that puts them back. Core then
//     confirms only once it still reaches Proxmox and the agent; otherwise
//     the files come back by themselves when the timer fires.
//
// Firewall Management reads the same files through the agent as the
// proxmox-firewall engine; writes stay here.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func (m *Module) registerFirewall(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/firewall", m.firewallView)
	mux.HandleFunc("POST /api/proxmox/{id}/firewall/change", m.firewallChange)
	m.Jobs.Handle("proxmox.firewall-change", m.runFirewallChange)
}

// FirewallScope is where a firewall setting lives: datacenter, node:<node>,
// guest:<vmid> or group:<name> (a security group, kept at the datacenter).
type FirewallScope struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

var (
	fwGroupName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,17}$`)
	fwSetName     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
	fwMacro       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,31}$`)
	fwProto       = regexp.MustCompile(`^[a-z0-9-]{1,16}$`)
	fwPorts       = regexp.MustCompile(`^[0-9]{1,5}([:,][0-9]{1,5}){0,15}$`)
	fwAddress     = regexp.MustCompile(`^[+!]?[A-Za-z0-9_.:/,-]{1,256}$`)
	fwIface       = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,20}$`)
	fwCIDR        = regexp.MustCompile(`^!?[0-9A-Fa-f.:/]{2,64}$`)
	fwMacroAction = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,31})\((ACCEPT|DROP|REJECT)\)$`)
	fwLogLevels   = []string{"", "nolog", "emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}
)

// parseScope reads "datacenter", "node:pve1", "guest:100" or "group:web".
func parseScope(s string) (FirewallScope, error) {
	kind, name, _ := strings.Cut(s, ":")
	sc := FirewallScope{Kind: kind, Name: name}
	switch {
	case kind == "datacenter" && name == "":
	case kind == "node" && nodeName.MatchString(name):
	case kind == "guest":
		if n, err := strconv.Atoi(name); err != nil || n < 100 || n > 999999999 {
			return sc, errors.New("Choose a guest")
		}
	case kind == "group" && fwGroupName.MatchString(name):
	default:
		return sc, errors.New("Choose the datacenter, a node, a guest or a security group")
	}
	return sc, nil
}

func (s FirewallScope) String() string {
	if s.Name == "" {
		return s.Kind
	}
	return s.Kind + ":" + s.Name
}

// guarded scopes can cut the management path: their changes go through
// the dead-man switch.
func (s FirewallScope) guarded() bool { return s.Kind != "guest" }

// base is the scope's API path; the guest's comes from the inventory.
func (m *Module) fwBase(inv Inventory, s FirewallScope) (string, error) {
	switch s.Kind {
	case "datacenter":
		return "/cluster/firewall", nil
	case "group":
		return "/cluster/firewall/groups/" + url.PathEscape(s.Name), nil
	case "node":
		if !slices.ContainsFunc(inv.Nodes, func(n Node) bool { return n.Name == s.Name }) {
			return "", errors.New("Node not found")
		}
		return "/nodes/" + url.PathEscape(s.Name) + "/firewall", nil
	}
	id, _ := strconv.Atoi(s.Name)
	i := slices.IndexFunc(inv.Guests, func(g Guest) bool { return g.VMID == id })
	if i < 0 {
		return "", errors.New("Guest not found")
	}
	return guestPath(inv.Guests[i]) + "/firewall", nil
}

// FirewallRuleView is one rule as Proxmox has it, at its position.
type FirewallRuleView struct {
	Pos     int    `json:"pos"`
	Type    string `json:"type"`
	Action  string `json:"action"`
	Macro   string `json:"macro,omitempty"`
	Proto   string `json:"proto,omitempty"`
	Source  string `json:"source,omitempty"`
	Dest    string `json:"dest,omitempty"`
	Sport   string `json:"sport,omitempty"`
	Dport   string `json:"dport,omitempty"`
	Iface   string `json:"iface,omitempty"`
	Log     string `json:"log,omitempty"`
	Comment string `json:"comment,omitempty"`
	Enable  bool   `json:"enable"`
}

// FirewallLevel is a scope's options and rules; at the datacenter also its
// security groups, IP sets and aliases (a guest has IP sets and aliases of
// its own).
type FirewallLevel struct {
	Scope   string             `json:"scope"`
	Options map[string]string  `json:"options"`
	Rules   []FirewallRuleView `json:"rules"`
	Groups  []string           `json:"groups"`
	IPSets  []FirewallIPSet    `json:"ipsets"`
	Aliases []FirewallAlias    `json:"aliases"`
	// Digest is of the options and rules: a change names it, and is refused
	// when someone else changed them meanwhile.
	Digest string `json:"digest"`
	// Managed says a node Server's agent can guard changes here.
	Guard   string                 `json:"guard"`
	Pending *FirewallPendingChange `json:"pending,omitempty"`
}

// FirewallIPSet is an IP set with its entries.
type FirewallIPSet struct {
	Name    string   `json:"name"`
	Comment string   `json:"comment,omitempty"`
	Entries []string `json:"entries"`
}

// FirewallAlias names an address.
type FirewallAlias struct {
	Name    string `json:"name"`
	CIDR    string `json:"cidr"`
	Comment string `json:"comment,omitempty"`
}

// FirewallPendingChange is a guarded change waiting for Core to confirm.
type FirewallPendingChange struct {
	ID    string    `json:"id"`
	Until time.Time `json:"until"`
}

var fwOptionKeys = []string{"enable", "policy_in", "policy_out", "policy_forward", "log_level_in", "log_level_out", "ebtables", "nosmurfs", "tcpflags", "ndp", "dhcp",
	"macfilter", "ipfilter", "radv", "log_ratelimit"}

func (c *Client) readFirewall(ctx context.Context, base string, s FirewallScope) (FirewallLevel, error) {
	out := FirewallLevel{Scope: s.String(), Options: map[string]string{}, Rules: []FirewallRuleView{}, Groups: []string{}, IPSets: []FirewallIPSet{}, Aliases: []FirewallAlias{}}
	if s.Kind != "group" {
		var opts map[string]any
		if err := c.Get(ctx, base+"/options", &opts); err != nil {
			return out, err
		}
		for _, k := range fwOptionKeys {
			if v, ok := opts[k]; ok && v != nil {
				out.Options[k] = clean(fmt.Sprint(v), 40)
			}
		}
	}
	rulesPath := base + "/rules"
	if s.Kind == "group" {
		rulesPath = base
	}
	var rules []struct {
		Pos     number `json:"pos"`
		Type    string `json:"type"`
		Action  string `json:"action"`
		Macro   string `json:"macro"`
		Proto   string `json:"proto"`
		Source  string `json:"source"`
		Dest    string `json:"dest"`
		Sport   any    `json:"sport"`
		Dport   any    `json:"dport"`
		Iface   string `json:"iface"`
		Log     string `json:"log"`
		Comment string `json:"comment"`
		Enable  number `json:"enable"`
	}
	if err := c.Get(ctx, rulesPath, &rules); err != nil {
		return out, err
	}
	str := func(v any) string {
		if v == nil {
			return ""
		}
		return clean(fmt.Sprint(v), 64)
	}
	for _, r := range rules {
		if len(out.Rules) >= 2000 {
			break
		}
		// The configuration file form, MACRO(ACTION), is read as both.
		if m := fwMacroAction.FindStringSubmatch(r.Action); m != nil {
			r.Macro, r.Action = firstNonEmpty(r.Macro, m[1]), m[2]
		}
		out.Rules = append(out.Rules, FirewallRuleView{Pos: int(r.Pos), Type: clean(r.Type, 10), Action: clean(r.Action, 40), Macro: clean(r.Macro, 40), Proto: clean(r.Proto, 16),
			Source: clean(r.Source, 256), Dest: clean(r.Dest, 256), Sport: str(r.Sport), Dport: str(r.Dport), Iface: clean(r.Iface, 20), Log: clean(r.Log, 10),
			Comment: clean(r.Comment, 200), Enable: r.Enable == 1})
	}
	if s.Kind == "datacenter" {
		var groups []struct {
			Group string `json:"group"`
		}
		if c.Get(ctx, base+"/groups", &groups) == nil {
			for _, g := range groups {
				out.Groups = append(out.Groups, clean(g.Group, 32))
			}
		}
	}
	if s.Kind == "datacenter" || s.Kind == "guest" {
		var sets []struct {
			Name    string `json:"name"`
			Comment string `json:"comment"`
		}
		if c.Get(ctx, base+"/ipset", &sets) == nil {
			for _, st := range sets {
				if len(out.IPSets) >= 200 || !fwSetName.MatchString(st.Name) {
					continue
				}
				set := FirewallIPSet{Name: st.Name, Comment: clean(st.Comment, 200), Entries: []string{}}
				var entries []struct {
					CIDR    string `json:"cidr"`
					NoMatch number `json:"nomatch"`
				}
				if c.Get(ctx, base+"/ipset/"+url.PathEscape(st.Name), &entries) == nil {
					for _, e := range entries {
						if len(set.Entries) < 1000 {
							set.Entries = append(set.Entries, map[bool]string{true: "!"}[e.NoMatch == 1]+clean(e.CIDR, 64))
						}
					}
				}
				out.IPSets = append(out.IPSets, set)
			}
		}
		var aliases []struct {
			Name    string `json:"name"`
			CIDR    string `json:"cidr"`
			Comment string `json:"comment"`
		}
		if c.Get(ctx, base+"/aliases", &aliases) == nil {
			for _, a := range aliases {
				if len(out.Aliases) < 500 {
					out.Aliases = append(out.Aliases, FirewallAlias{Name: clean(a.Name, 64), CIDR: clean(a.CIDR, 64), Comment: clean(a.Comment, 200)})
				}
			}
		}
	}
	b, _ := json.Marshal([]any{out.Options, out.Rules})
	sum := sha256.Sum256(b)
	out.Digest = hex.EncodeToString(sum[:8])
	return out, nil
}

// guardServer is the node Server whose agent guards a change: the node's
// own for a node, else any online node's.
func (m *Module) guardServer(ctx context.Context, inv Inventory, s FirewallScope) (node, server string) {
	set, _ := m.provisionSettings(ctx)
	if s.Kind == "node" {
		return s.Name, set.NodeServers[s.Name]
	}
	for _, n := range inv.Nodes {
		if n.Status == "online" && set.NodeServers[n.Name] != "" {
			return n.Name, set.NodeServers[n.Name]
		}
	}
	return "", ""
}

func (m *Module) firewallView(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	s, err := parseScope(firstNonEmpty(r.URL.Query().Get("scope"), "datacenter"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	base, err := m.fwBase(inv, s)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	lvl, err := c.readFirewall(ctx, base, s)
	if err != nil {
		platform.Error(w, 502, "Could not read the firewall: "+err.Error())
		return
	}
	if s.guarded() {
		if _, server := m.guardServer(ctx, inv, s); server != "" {
			lvl.Guard = "agent"
		}
	}
	var p FirewallPendingChange
	if m.DB.QueryRow(ctx, `SELECT id::text,until FROM proxmox_firewall_changes WHERE integration_id::text=$1 AND status='pending' ORDER BY until DESC LIMIT 1`, cluster).Scan(&p.ID, &p.Until) == nil {
		lvl.Pending = &p
	}
	platform.JSON(w, 200, lvl)
}

// FirewallRuleInput is a rule to add or the new values of one.
type FirewallRuleInput struct {
	Type    string `json:"type"`
	Action  string `json:"action"`
	Macro   string `json:"macro"`
	Proto   string `json:"proto"`
	Source  string `json:"source"`
	Dest    string `json:"dest"`
	Sport   string `json:"sport"`
	Dport   string `json:"dport"`
	Iface   string `json:"iface"`
	Log     string `json:"log"`
	Comment string `json:"comment"`
	Enable  bool   `json:"enable"`
}

// AllowRule is an allow rule the lockout guard needs before a firewall is
// turned on: Proto and Port, from Source when given.
type AllowRule struct {
	Name   string `json:"name"`
	Proto  string `json:"proto"`
	Port   int    `json:"port"`
	Source string `json:"source"`
}

// FirewallChangeInput is one change. Op is options, add-rule, update-rule,
// delete-rule, add-group, delete-group, add-ipset, delete-ipset,
// add-ipset-entry, delete-ipset-entry, add-alias or delete-alias.
type FirewallChangeInput struct {
	Scope   string            `json:"scope"`
	Op      string            `json:"op"`
	Digest  string            `json:"digest"`
	Options map[string]string `json:"options"`
	Pos     int               `json:"pos"`
	Rule    FirewallRuleInput `json:"rule"`
	// Name is a group, IP set or alias; Value an IP set entry or an
	// alias's address.
	Name    string `json:"name"`
	Value   string `json:"value"`
	Comment string `json:"comment"`
	// Required are the allow rules the lockout guard checks when a
	// firewall is turned on; AddMissing adds those missing first.
	Required   []AllowRule `json:"required"`
	AddMissing bool        `json:"addMissing"`
	// WindowSeconds is how long the agent waits for Core's confirmation
	// before it puts the files back (30 to 600, default 120).
	WindowSeconds int    `json:"windowSeconds"`
	Confirm       string `json:"confirm"`
}

// fwStep is one API call of a change.
type fwStep struct {
	Method string     `json:"method"`
	Path   string     `json:"path"`
	Form   url.Values `json:"form,omitempty"`
}

type fwJob struct {
	Integration string   `json:"integration"`
	Change      string   `json:"change"`
	Scope       string   `json:"scope"`
	Node        string   `json:"node"`
	Server      string   `json:"server"`
	Window      int      `json:"window"`
	Steps       []fwStep `json:"steps"`
	Label       string   `json:"label"`
}

// ruleForm checks a rule and builds Proxmox's form for it.
func ruleForm(in FirewallRuleInput, scope FirewallScope) (url.Values, error) {
	f := url.Values{}
	in.Type = strings.ToLower(strings.TrimSpace(in.Type))
	switch in.Type {
	case "in", "out":
	case "forward":
		if scope.Kind == "guest" {
			return nil, errors.New("Guests have no forward rules")
		}
	case "group":
		if scope.Kind == "group" || !fwGroupName.MatchString(in.Action) {
			return nil, errors.New("Choose a security group to use")
		}
	default:
		return nil, errors.New("Choose in, out, forward or a security group")
	}
	f.Set("type", in.Type)
	if in.Type != "group" {
		in.Action = strings.ToUpper(strings.TrimSpace(in.Action))
		if !slices.Contains([]string{"ACCEPT", "DROP", "REJECT"}, in.Action) {
			return nil, errors.New("Choose ACCEPT, DROP or REJECT")
		}
	}
	f.Set("action", in.Action)
	set := func(key, v string, ok *regexp.Regexp, msg string) error {
		v = strings.TrimSpace(v)
		if v == "" {
			return nil
		}
		if !ok.MatchString(v) {
			return errors.New(msg)
		}
		f.Set(key, v)
		return nil
	}
	for _, e := range []error{
		set("macro", in.Macro, fwMacro, "Give a Proxmox macro name, such as SSH"),
		set("proto", strings.ToLower(in.Proto), fwProto, "Give a protocol such as tcp, udp or icmp"),
		set("source", in.Source, fwAddress, "Give the source as an address, range, +ipset or alias"),
		set("dest", in.Dest, fwAddress, "Give the destination as an address, range, +ipset or alias"),
		set("sport", in.Sport, fwPorts, "Give source ports as numbers, ranges (a:b) or lists"),
		set("dport", in.Dport, fwPorts, "Give destination ports as numbers, ranges (a:b) or lists"),
		set("iface", in.Iface, fwIface, "Give an interface name such as net0 or vmbr0"),
	} {
		if e != nil {
			return nil, e
		}
	}
	if (in.Sport != "" || in.Dport != "") && in.Proto == "" && in.Macro == "" {
		return nil, errors.New("Ports need a protocol")
	}
	if !slices.Contains(fwLogLevels, in.Log) {
		return nil, errors.New("Choose a log level")
	}
	if in.Log != "" {
		f.Set("log", in.Log)
	}
	if strings.ContainsAny(in.Comment, "\r\n\x00") || len(in.Comment) > 200 {
		return nil, errors.New("Keep the comment to one line of 200 characters")
	}
	if c := strings.TrimSpace(in.Comment); c != "" {
		f.Set("comment", c)
	}
	f.Set("enable", map[bool]string{true: "1", false: "0"}[in.Enable])
	return f, nil
}

// optionsForm checks option changes.
func optionsForm(in map[string]string, scope FirewallScope) (url.Values, error) {
	f := url.Values{}
	if scope.Kind == "group" {
		return nil, errors.New("Security groups have no options")
	}
	for k, v := range in {
		v = strings.TrimSpace(v)
		switch {
		case !slices.Contains(fwOptionKeys, k):
			return nil, fmt.Errorf("%s cannot be changed here", k)
		case strings.HasPrefix(k, "policy_"):
			if v = strings.ToUpper(v); !slices.Contains([]string{"ACCEPT", "DROP", "REJECT"}, v) {
				return nil, fmt.Errorf("%s: choose ACCEPT, DROP or REJECT", k)
			}
		case strings.HasPrefix(k, "log_level"):
			if !slices.Contains(fwLogLevels, v) {
				return nil, fmt.Errorf("%s: choose a log level", k)
			}
		case k == "log_ratelimit":
			if !regexp.MustCompile(`^[a-z0-9=,/]{0,64}$`).MatchString(v) {
				return nil, errors.New("log_ratelimit: give enable=1,rate=1/second,burst=5")
			}
		default:
			if v != "0" && v != "1" {
				return nil, fmt.Errorf("%s: give 0 or 1", k)
			}
		}
		f.Set(k, v)
	}
	if len(f) == 0 {
		return nil, errors.New("Change at least one option")
	}
	return f, nil
}

// portIn says a rule's port list or range covers port.
func portIn(spec string, port int) bool {
	for _, part := range strings.Split(spec, ",") {
		lo, hi, isRange := strings.Cut(part, ":")
		a, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(hi); err != nil {
				continue
			}
		}
		if port >= a && port <= b {
			return true
		}
	}
	return false
}

// macroPorts are the ports of the macros the guard recognises.
var macroPorts = map[string][2]any{"SSH": {"tcp", 22}, "HTTPS": {"tcp", 443}, "HTTP": {"tcp", 80}, "Wireguard": {"udp", 51820}}

// allowedBy says an enabled inbound ACCEPT rule lets r through.
func allowedBy(rules []FirewallRuleView, r AllowRule) bool {
	for _, x := range rules {
		if !x.Enable || x.Type != "in" || x.Action != "ACCEPT" {
			continue
		}
		if r.Source != "" && x.Source != "" && x.Source != r.Source {
			continue
		}
		if mp, ok := macroPorts[x.Macro]; ok && mp[0] == r.Proto && mp[1] == r.Port {
			return true
		}
		if x.Macro == "" && x.Proto == r.Proto && portIn(x.Dport, r.Port) {
			return true
		}
	}
	return false
}

// missingAllows are the required allow rules not yet in rules.
func missingAllows(rules []FirewallRuleView, required []AllowRule) ([]AllowRule, error) {
	out := []AllowRule{}
	for _, r := range required {
		r.Proto = strings.ToLower(r.Proto)
		if r.Proto != "tcp" && r.Proto != "udp" || r.Port < 1 || r.Port > 65535 || r.Source != "" && !fwAddress.MatchString(r.Source) || len(r.Name) > 64 {
			return nil, errors.New("Each required rule needs tcp or udp, a port and, optionally, a source")
		}
		if !allowedBy(rules, r) {
			out = append(out, r)
		}
	}
	return out, nil
}

// firewallChange checks a change and queues it: guarded scopes through the
// agent's dead-man switch, a guest's directly.
func (m *Module) firewallChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in FirewallChangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	s, err := parseScope(in.Scope)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	base, err := m.fwBase(inv, s)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	c, name, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	lvl, err := c.readFirewall(ctx, base, s)
	if s.Kind == "group" && in.Op == "add-group" {
		lvl, err = FirewallLevel{Options: map[string]string{}}, nil
	}
	if err != nil {
		platform.Error(w, 502, "Could not read the firewall: "+err.Error())
		return
	}
	if in.Digest != "" && in.Digest != lvl.Digest && in.Op != "add-group" {
		platform.Error(w, 409, "The firewall changed in Proxmox since you opened it; reload and try again")
		return
	}
	steps := []fwStep{}
	label, needsRecent := "", false
	rulesPath := base + "/rules"
	if s.Kind == "group" {
		rulesPath = base
	}
	switch in.Op {
	case "options":
		f, err := optionsForm(in.Options, s)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		// The lockout guard: turning a datacenter or node firewall on
		// needs the chosen allow rules first.
		if f.Get("enable") == "1" && lvl.Options["enable"] != "1" && s.Kind != "guest" {
			if len(in.Required) == 0 {
				platform.Error(w, 400, "Choose the allow rules that must exist before the firewall goes on, such as SSH and the web interface")
				return
			}
			rules := lvl.Rules
			if s.Kind == "node" {
				// Datacenter rules apply to nodes too.
				if dc, err := c.readFirewall(ctx, "/cluster/firewall", FirewallScope{Kind: "datacenter"}); err == nil {
					rules = append(slices.Clone(rules), dc.Rules...)
				}
			}
			missing, err := missingAllows(rules, in.Required)
			if err != nil {
				platform.Error(w, 400, err.Error())
				return
			}
			if len(missing) > 0 && !in.AddMissing {
				names := []string{}
				for _, x := range missing {
					names = append(names, fmt.Sprintf("%s (%s %d)", firstNonEmpty(x.Name, "rule"), x.Proto, x.Port))
				}
				platform.Error(w, 409, "Add these allow rules first, or choose to add them with the change: "+strings.Join(names, ", "))
				return
			}
			for _, x := range missing {
				form := url.Values{"type": {"in"}, "action": {"ACCEPT"}, "proto": {x.Proto}, "dport": {strconv.Itoa(x.Port)}, "enable": {"1"}, "pos": {"0"},
					"comment": {clean("WeManageIt lockout guard: "+firstNonEmpty(x.Name, "required"), 200)}}
				if x.Source != "" {
					form.Set("source", x.Source)
				}
				steps = append(steps, fwStep{"POST", rulesPath, form})
			}
		}
		needsRecent = f.Has("enable") || f.Has("policy_in") || f.Has("policy_out") || f.Has("policy_forward")
		steps = append(steps, fwStep{"PUT", base + "/options", f})
		label = "Change firewall options of " + s.String()
	case "add-rule", "update-rule":
		f, err := ruleForm(in.Rule, s)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if in.Op == "add-rule" {
			if in.Pos > 0 {
				f.Set("pos", strconv.Itoa(in.Pos))
			}
			steps = append(steps, fwStep{"POST", rulesPath, f})
			label = "Add a firewall rule to " + s.String()
		} else {
			if !slices.ContainsFunc(lvl.Rules, func(x FirewallRuleView) bool { return x.Pos == in.Pos }) {
				platform.Error(w, 404, "Rule not found")
				return
			}
			for _, k := range []string{"macro", "proto", "source", "dest", "sport", "dport", "iface", "log", "comment"} {
				if !f.Has(k) {
					f.Add("delete", k)
				}
			}
			if dl := f["delete"]; len(dl) > 0 {
				f["delete"] = []string{strings.Join(dl, ",")}
			}
			steps = append(steps, fwStep{"PUT", rulesPath + "/" + strconv.Itoa(in.Pos), f})
			label = fmt.Sprintf("Change firewall rule %d of %s", in.Pos, s)
			needsRecent = true
		}
	case "delete-rule":
		if !slices.ContainsFunc(lvl.Rules, func(x FirewallRuleView) bool { return x.Pos == in.Pos }) {
			platform.Error(w, 404, "Rule not found")
			return
		}
		steps = append(steps, fwStep{"DELETE", rulesPath + "/" + strconv.Itoa(in.Pos), nil})
		label, needsRecent = fmt.Sprintf("Delete firewall rule %d of %s", in.Pos, s), true
	case "add-group", "delete-group":
		if s.Kind != "group" {
			platform.Error(w, 400, "Choose a security group")
			return
		}
		if in.Op == "add-group" {
			steps = append(steps, fwStep{"POST", "/cluster/firewall/groups", url.Values{"group": {s.Name}, "comment": {clean(in.Comment, 200)}}})
			label = "Create security group " + s.Name
		} else {
			if len(lvl.Rules) > 0 {
				platform.Error(w, 409, "Remove the group's rules first")
				return
			}
			steps = append(steps, fwStep{"DELETE", base, nil})
			label, needsRecent = "Delete security group "+s.Name, true
		}
	case "add-ipset", "delete-ipset", "add-ipset-entry", "delete-ipset-entry", "add-alias", "delete-alias":
		if s.Kind != "datacenter" && s.Kind != "guest" {
			platform.Error(w, 400, "IP sets and aliases belong to the datacenter or a guest")
			return
		}
		if !fwSetName.MatchString(in.Name) {
			platform.Error(w, 400, "Name it with letters, digits, - and _")
			return
		}
		v := strings.TrimSpace(in.Value)
		switch in.Op {
		case "add-ipset":
			steps = append(steps, fwStep{"POST", base + "/ipset", url.Values{"name": {in.Name}, "comment": {clean(in.Comment, 200)}}})
		case "delete-ipset":
			steps = append(steps, fwStep{"DELETE", base + "/ipset/" + url.PathEscape(in.Name), nil})
			needsRecent = true
		case "add-ipset-entry", "delete-ipset-entry":
			if !fwCIDR.MatchString(v) {
				platform.Error(w, 400, "Give an address or network, such as 10.0.0.0/24")
				return
			}
			nomatch := strings.HasPrefix(v, "!")
			v = strings.TrimPrefix(v, "!")
			if in.Op == "add-ipset-entry" {
				form := url.Values{"cidr": {v}}
				if nomatch {
					form.Set("nomatch", "1")
				}
				steps = append(steps, fwStep{"POST", base + "/ipset/" + url.PathEscape(in.Name), form})
			} else {
				steps = append(steps, fwStep{"DELETE", base + "/ipset/" + url.PathEscape(in.Name) + "/" + url.PathEscape(v), nil})
			}
		case "add-alias":
			if !fwCIDR.MatchString(v) || strings.HasPrefix(v, "!") {
				platform.Error(w, 400, "Give an address or network, such as 10.0.0.0/24")
				return
			}
			steps = append(steps, fwStep{"POST", base + "/aliases", url.Values{"name": {in.Name}, "cidr": {v}, "comment": {clean(in.Comment, 200)}}})
		case "delete-alias":
			steps = append(steps, fwStep{"DELETE", base + "/aliases/" + url.PathEscape(in.Name), nil})
			needsRecent = true
		}
		label = strings.ReplaceAll(in.Op, "-", " ") + " " + in.Name + " on " + s.String()
	default:
		platform.Error(w, 400, "Choose a firewall change")
		return
	}
	// Changes that open or close everything need the scope typed.
	if needsRecent && strings.TrimSpace(in.Confirm) != scopeConfirm(s, name) {
		platform.Error(w, 400, "Type "+scopeConfirm(s, name)+" to confirm")
		return
	}
	if needsRecent && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "proxmox.firewall.change", label); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	job := fwJob{Integration: cluster, Change: platform.ID(), Scope: s.String(), Steps: steps, Label: label}
	if s.guarded() {
		job.Node, job.Server = m.guardServer(ctx, inv, s)
		if job.Server == "" || m.HostRun == nil {
			platform.Error(w, 409, "Set a Server agent for a node in the provisioning settings: changes here run only with the agent's automatic rollback")
			return
		}
		job.Window = in.WindowSeconds
		if job.Window == 0 {
			job.Window = 120
		}
		if job.Window < 30 || job.Window > 600 {
			platform.Error(w, 400, "Wait 30 to 600 seconds for the confirmation")
			return
		}
	}
	j, err := m.Jobs.Enqueue(platform.WithChangeChecked(ctx), u, "proxmox.firewall-change", "proxmox-firewall:"+cluster, label, job)
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.firewall."+in.Op, cluster+"/"+s.String(), map[bool]string{true: "success", false: "failure"}[err == nil],
		map[string]any{"change": job.Change, "steps": len(steps), "guarded": s.guarded()}))
	jobs.Accepted(w, j, err)
}

// scopeConfirm is what a destructive change asks to type.
func scopeConfirm(s FirewallScope, cluster string) string {
	if s.Kind == "datacenter" {
		return cluster
	}
	return s.Name
}

var fwChangeID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// armScript saves the firewall files and arms a systemd timer that puts
// them back after window seconds. It runs as root on the node.
func armScript(id, node string, window int) string {
	d := "/var/lib/wemanageit/pve-firewall/" + id
	return fmt.Sprintf(`set -eu
d=%[1]s
mkdir -p "$d/firewall"
chmod 700 "$d"
cp -a /etc/pve/firewall/. "$d/firewall/" 2>/dev/null || true
if [ -f /etc/pve/nodes/%[2]s/host.fw ]; then cp /etc/pve/nodes/%[2]s/host.fw "$d/host.fw"; fi
cat > "$d/restore.sh" <<'WMI'
#!/bin/sh
d=%[1]s
[ -d "$d" ] || exit 0
for f in /etc/pve/firewall/*.fw; do [ -e "$f" ] && rm -f "$f"; done
cp -a "$d/firewall/." /etc/pve/firewall/
if [ -f "$d/host.fw" ]; then cp "$d/host.fw" /etc/pve/nodes/%[2]s/host.fw; else rm -f /etc/pve/nodes/%[2]s/host.fw; fi
logger -t wemanageit "Restored the Proxmox firewall: Core did not confirm change %[4]s"
rm -rf "$d"
WMI
systemd-run --quiet --unit=wmi-pvefw-%[4]s --on-active=%[3]ds /bin/sh "$d/restore.sh"
echo armed
`, d, node, window, id)
}

func confirmScript(id string) string {
	return "systemctl stop wmi-pvefw-" + id + ".timer 2>/dev/null || true\nrm -rf /var/lib/wemanageit/pve-firewall/" + id + "\necho confirmed\n"
}

func rollbackScript(id string) string {
	return "systemctl stop wmi-pvefw-" + id + ".timer 2>/dev/null || true\n/bin/sh /var/lib/wemanageit/pve-firewall/" + id + "/restore.sh\necho restored\n"
}

// runFirewallChange applies a change. A guarded one is armed first, then
// checked: Core must still reach Proxmox's API and the agent, or the files
// come back (now when the agent answers, else when its timer fires).
func (m *Module) runFirewallChange(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j fwJob
	if json.Unmarshal(raw, &j) != nil || !fwChangeID.MatchString(j.Change) {
		return errors.New("Invalid firewall change")
	}
	note := func(format string, args ...any) { fmt.Fprintln(out, fmt.Sprintf(format, args...)) }
	c, _, err := m.Connect(ctx, j.Integration)
	if err != nil {
		return err
	}
	guarded := j.Server != ""
	done := context.WithoutCancel(ctx)
	if guarded {
		if !nodeName.MatchString(j.Node) || m.HostRun == nil {
			return errors.New("No Server agent can guard this change")
		}
		exit, output, err := m.HostRun(ctx, j.Server, armScript(j.Change, j.Node, j.Window), 60)
		if err != nil || exit != 0 || !strings.Contains(output, "armed") {
			return fmt.Errorf("The agent could not arm the automatic rollback, so nothing changed: %s", firstNonEmpty(errString(err), tail(output)))
		}
		until := m.now().Add(time.Duration(j.Window) * time.Second)
		_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_firewall_changes(id,integration_id,scope,label,status,until,created_at) VALUES($1,$2,$3,$4,'pending',$5,$6)`,
			j.Change, j.Integration, j.Scope, j.Label, until, m.now())
		note("The agent on %s saved the firewall files; they come back by themselves at %s unless Core confirms.", j.Node, until.Format(time.RFC3339))
	}
	settle := func(status, evidence string) {
		_, _ = m.DB.Exec(done, `UPDATE proxmox_firewall_changes SET status=$2,evidence=$3,finished_at=$4 WHERE id::text=$1`, j.Change, status, clean(evidence, 2000), m.now())
	}
	rollback := func(why string) {
		exit, output, rerr := m.HostRun(done, j.Server, rollbackScript(j.Change), 60)
		if rerr == nil && exit == 0 && strings.Contains(output, "restored") {
			note("Rolled back: %s.", why)
			settle("rolled-back", why)
			return
		}
		note("Could not roll back now (%s); the agent's timer puts the files back at the end of the window.", firstNonEmpty(errString(rerr), tail(output)))
		settle("rolling-back", why)
	}
	for i, st := range j.Steps {
		var e error
		switch st.Method {
		case "POST":
			e = c.Post(ctx, st.Path, st.Form, nil)
		case "PUT":
			e = c.Put(ctx, st.Path, st.Form, nil)
		case "DELETE":
			e = c.Delete(ctx, st.Path, nil)
		default:
			e = errors.New("unknown step")
		}
		if e != nil {
			if guarded {
				rollback(fmt.Sprintf("step %d failed: %s", i+1, e.Error()))
			}
			return fmt.Errorf("Proxmox refused step %d: %s", i+1, e.Error())
		}
		note("Step %d of %d done.", i+1, len(j.Steps))
	}
	if !guarded {
		return nil
	}
	// pve-firewall applies changes within about ten seconds.
	wait := 12 * time.Second
	if m.Poll > 0 && m.Poll < time.Second {
		wait = m.Poll
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
	}
	var v any
	if err := c.Get(ctx, "/version", &v); err != nil {
		rollback("Core could not reach Proxmox's API after the change: " + err.Error())
		return errors.New("Core lost Proxmox's API after the change, so it was rolled back")
	}
	exit, output, err := m.HostRun(ctx, j.Server, confirmScript(j.Change), 60)
	if err != nil || exit != 0 || !strings.Contains(output, "confirmed") {
		settle("rolling-back", "the agent did not confirm")
		return errors.New("Core could not reach the agent after the change; its timer puts the files back at the end of the window")
	}
	settle("confirmed", "Core reached Proxmox and the agent after the change")
	note("Confirmed: Core still reaches Proxmox's API and the agent on %s.", j.Node)
	m.repoll(j.Integration)
	return nil
}

const firewallSchema = `CREATE TABLE IF NOT EXISTS proxmox_firewall_changes(id uuid PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 scope text NOT NULL,label text NOT NULL DEFAULT '',status text NOT NULL,evidence text NOT NULL DEFAULT '',until timestamptz NOT NULL,created_at timestamptz NOT NULL,finished_at timestamptz);
CREATE INDEX IF NOT EXISTS proxmox_firewall_changes_recent ON proxmox_firewall_changes(integration_id,created_at DESC);
CREATE TABLE IF NOT EXISTS proxmox_firewall_state(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 scope text NOT NULL,enabled boolean NOT NULL,policy_in text NOT NULL DEFAULT '',digest text NOT NULL DEFAULT '',checked_at timestamptz NOT NULL,UNIQUE(integration_id,scope));`

// firewallAlerts runs with each full poll. Every alert is raised once its
// condition holds and resolved once it no longer does:
//
//   - the datacenter or a node firewall turned off where it was on;
//   - the inbound default policy changed to ACCEPT;
//   - the datacenter's options or rules changed outside WeManageIt;
//   - logging off while the firewall is on;
//   - a guest's firewall off while the datacenter's is on;
//   - a network card with the firewall flag off while its guest's firewall
//     is on;
//   - a node's running firewall differing from its configuration (read
//     through the node Server's agent, when one is set).
func (m *Module) firewallAlerts(ctx context.Context, c *Client, cluster, name string, inv Inventory) {
	if m.Alert == nil {
		return
	}
	alert := func(key, level, title, msg string, raise bool) {
		_ = m.Alert(ctx, "proxmox-firewall:"+cluster+":"+key, cluster, name, level, title, msg, raise)
	}
	scopes := []FirewallScope{{Kind: "datacenter"}}
	for _, n := range inv.Nodes {
		if n.Status == "online" && nodeName.MatchString(n.Name) {
			scopes = append(scopes, FirewallScope{Kind: "node", Name: n.Name})
		}
	}
	dcOn := false
	for _, s := range scopes {
		base, err := m.fwBase(inv, s)
		if err != nil {
			continue
		}
		lvl, err := c.readFirewall(ctx, base, s)
		if err != nil {
			continue
		}
		on := lvl.Options["enable"] == "1"
		if s.Kind == "node" && lvl.Options["enable"] == "" {
			on = true // a node's firewall follows the datacenter's unless turned off
		}
		if s.Kind == "datacenter" {
			dcOn = on
		} else {
			on = on && dcOn
		}
		policy := strings.ToUpper(lvl.Options["policy_in"])
		var prevOn bool
		var prevPolicy, prevDigest string
		var checked time.Time
		known := m.DB.QueryRow(ctx, `SELECT enabled,policy_in,digest,checked_at FROM proxmox_firewall_state WHERE integration_id::text=$1 AND scope=$2`, cluster, s.String()).
			Scan(&prevOn, &prevPolicy, &prevDigest, &checked) == nil
		label := map[bool]string{true: "The datacenter firewall", false: "The firewall of node " + s.Name}[s.Kind == "datacenter"]
		if known {
			if prevOn && !on {
				alert(s.String()+":off", "warning", label+" on "+name+" was turned off", "It was on at the last check. Turn it on again under Proxmox, Firewall, if this was not planned.", true)
			} else if on {
				alert(s.String()+":off", "warning", "", "", false)
			}
			if s.Kind == "datacenter" && lvl.Digest != prevDigest {
				var ours bool
				_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_firewall_changes WHERE integration_id::text=$1 AND created_at >= $2)`, cluster, checked).Scan(&ours)
				alert("datacenter:outside", "info", "The datacenter firewall on "+name+" changed outside WeManageIt", "Its options or rules changed since the last check, with no change made here.", !ours)
			}
		}
		if s.Kind == "datacenter" {
			alert("datacenter:accept", "warning", "The datacenter firewall on "+name+" accepts inbound traffic by default",
				"Its inbound default policy is ACCEPT, so only DROP and REJECT rules block anything.", on && policy == "ACCEPT")
			level := lvl.Options["log_level_in"]
			alert("datacenter:nolog", "info", "Firewall logging is off on "+name, "Set an inbound log level (for example info) to see dropped traffic in Firewall Management.",
				on && (level == "" || level == "nolog"))
		}
		_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_firewall_state(integration_id,scope,enabled,policy_in,digest,checked_at) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT (integration_id,scope) DO UPDATE SET enabled=EXCLUDED.enabled,policy_in=EXCLUDED.policy_in,digest=EXCLUDED.digest,checked_at=EXCLUDED.checked_at`,
			cluster, s.String(), on, policy, lvl.Digest, m.now())
		// What runs, against what is configured.
		if s.Kind == "node" && m.HostRun != nil {
			if set, _ := m.provisionSettings(ctx); set.NodeServers[s.Name] != "" {
				exit, output, err := m.HostRun(ctx, set.NodeServers[s.Name], "pve-firewall status 2>&1 || true\n", 30)
				if err == nil && exit == 0 {
					running := strings.Contains(output, "enabled/running")
					alert(s.String()+":active", "warning", "The firewall running on "+s.Name+" differs from its configuration",
						fmt.Sprintf("Configured %s, but pve-firewall says: %s", map[bool]string{true: "on", false: "off"}[on], clean(strings.TrimSpace(output), 200)), running != on)
				}
			}
		}
	}
	// Guests: their firewall, and their network cards' firewall flag.
	off, flags := []string{}, []string{}
	n := 0
	for _, g := range inv.Guests {
		if g.Template || n >= 200 {
			continue
		}
		n++
		var opts map[string]any
		if c.Get(ctx, guestPath(g)+"/firewall/options", &opts) != nil {
			continue
		}
		on := fmt.Sprint(opts["enable"]) == "1"
		if !on {
			off = append(off, fmt.Sprintf("%s (%d)", guestName(g), g.VMID))
			continue
		}
		var cfg map[string]any
		if c.Get(ctx, guestPath(g)+"/config", &cfg) != nil {
			continue
		}
		for k, v := range cfg {
			if s, ok := v.(string); ok && regexp.MustCompile(`^net\d+$`).MatchString(k) {
				if f, _ := netOption(s, "firewall"); f != "1" {
					flags = append(flags, fmt.Sprintf("%s (%d) %s", guestName(g), g.VMID, k))
				}
			}
		}
	}
	slices.Sort(off)
	slices.Sort(flags)
	alert("guests:off", "info", fmt.Sprintf("%d guests on %s have their firewall off", len(off), name), summarize(off), dcOn && len(off) > 0)
	alert("guests:nic", "warning", fmt.Sprintf("%d network cards on %s bypass their guest's firewall", len(flags), name),
		"Their firewall flag is off while the guest's firewall is on: "+summarize(flags), len(flags) > 0)
}
