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
	"sync"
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
	// pveDigestPattern is Proxmox's configuration digest (SHA-1 hex).
	pveDigestPattern = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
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
	// Digest is of the options, rules, security groups, IP sets and
	// aliases: a change names it, and is refused when someone else changed
	// any of them meanwhile. pveDigest is Proxmox's own, passed with each
	// step.
	Digest    string `json:"digest"`
	pveDigest string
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
	optionsPath := base + "/options"
	if s.Kind == "group" {
		optionsPath = "/cluster/firewall/options" // a group lives in cluster.fw
	}
	var opts map[string]any
	if err := c.Get(ctx, optionsPath, &opts); err != nil {
		return out, err
	}
	if d, ok := opts["digest"].(string); ok && pveDigestPattern.MatchString(d) {
		out.pveDigest = d
	}
	if s.Kind != "group" {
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
	b, _ := json.Marshal([]any{out.Options, out.Rules, out.Groups, out.IPSets, out.Aliases})
	sum := sha256.Sum256(b)
	out.Digest = hex.EncodeToString(sum[:8])
	return out, nil
}

// guardServer is the node Server whose agent guards a change: the node's
// own for a node, else any online node's.
func (m *Module) guardServer(ctx context.Context, cluster string, inv Inventory, s FirewallScope) (node, server string) {
	set, _ := m.provisionSettings(ctx)
	if s.Kind == "node" {
		return s.Name, m.nodeServer(set, cluster, s.Name)
	}
	for _, n := range inv.Nodes {
		if n.Status == "online" && m.nodeServer(set, cluster, n.Name) != "" {
			return n.Name, m.nodeServer(set, cluster, n.Name)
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
		if _, server := m.guardServer(ctx, cluster, inv, s); server != "" {
			lvl.Guard = "agent"
		}
	}
	var p FirewallPendingChange
	if m.DB.QueryRow(ctx, `SELECT id::text,until FROM proxmox_firewall_changes WHERE integration_id::text=$1 AND scope=$2 AND status IN ('pending','rolling-back')
 ORDER BY until DESC LIMIT 1`, cluster, s.String()).Scan(&p.ID, &p.Until) == nil {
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
	// Iface is the interface the traffic comes in on, when known; a rule
	// bound to another interface does not count.
	Iface string `json:"iface,omitempty"`
}

// FirewallChangeInput is one change. Op is options, add-rule, update-rule,
// delete-rule, add-group, delete-group, add-ipset, delete-ipset,
// add-ipset-entry, delete-ipset-entry, add-alias, update-alias (a new
// address for an alias rules already name) or delete-alias.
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
	// File is what the agent saves and restores; Nodes and Required are
	// what Core checks with new connections after the change; DigestPath
	// and PVEDigest pass Proxmox's digest with each step.
	File       string      `json:"file,omitempty"`
	Nodes      []string    `json:"nodes,omitempty"`
	Required   []AllowRule `json:"required,omitempty"`
	DigestPath string      `json:"digestPath,omitempty"`
	PVEDigest  string      `json:"pveDigest,omitempty"`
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

// fwTouched is the file a guarded change writes: cluster.fw for the
// datacenter and its groups, IP sets and aliases, host.fw for a node.
func fwTouched(s FirewallScope) string {
	if s.Kind == "node" {
		return "/etc/pve/nodes/" + s.Name + "/host.fw"
	}
	return "/etc/pve/firewall/cluster.fw"
}

// fwDigestPath is where Proxmox reports the digest of the file a scope
// writes.
func fwDigestPath(base string, s FirewallScope) string {
	if s.Kind == "group" {
		return "/cluster/firewall/options"
	}
	return base + "/options"
}

// simulate applies a change's steps to the model, as Proxmox would.
func simulate(md *fwModel, s FirewallScope, in FirewallChangeInput, steps []fwStep) {
	for _, st := range steps {
		switch {
		case strings.HasSuffix(st.Path, "/options"):
			opts := md.DC.Options
			if s.Kind == "node" {
				opts = md.Nodes[s.Name].Options
			}
			for k := range st.Form {
				opts[k] = st.Form.Get(k)
			}
		case st.Method == "POST" && (strings.HasSuffix(st.Path, "/rules") || s.Kind == "group" && strings.HasSuffix(st.Path, "/groups/"+s.Name)):
			pos, _ := strconv.Atoi(st.Form.Get("pos"))
			target := s
			if strings.HasPrefix(st.Path, "/cluster/firewall/rules") {
				target = FirewallScope{Kind: "datacenter"}
			}
			md.setRules(target, insertRule(md.getRules(target), pos, ruleView(st.Form)))
		case st.Method == "PUT" && in.Op == "update-rule":
			list := slices.Clone(md.getRules(s))
			if i := slices.IndexFunc(list, func(x FirewallRuleView) bool { return x.Pos == in.Pos }); i >= 0 {
				v := ruleView(st.Form)
				v.Pos = in.Pos
				list[i] = v
			}
			md.setRules(s, list)
		case st.Method == "DELETE" && in.Op == "delete-rule":
			list := slices.DeleteFunc(slices.Clone(md.getRules(s)), func(x FirewallRuleView) bool { return x.Pos == in.Pos })
			md.setRules(s, renumber(list))
		case in.Op == "delete-group":
			delete(md.Groups, s.Name)
		case in.Op == "add-group":
			md.Groups[s.Name] = []FirewallRuleView{}
		case s.Kind == "datacenter" && strings.Contains(st.Path, "/ipset"):
			i := slices.IndexFunc(md.DC.IPSets, func(x FirewallIPSet) bool { return x.Name == in.Name })
			v := strings.TrimSpace(in.Value)
			switch in.Op {
			case "add-ipset":
				if i < 0 {
					md.DC.IPSets = append(md.DC.IPSets, FirewallIPSet{Name: in.Name, Entries: []string{}})
				}
			case "delete-ipset":
				if i >= 0 {
					md.DC.IPSets = slices.Delete(md.DC.IPSets, i, i+1)
				}
			case "add-ipset-entry":
				if i >= 0 {
					md.DC.IPSets[i].Entries = append(md.DC.IPSets[i].Entries, v)
				}
			case "delete-ipset-entry":
				if i >= 0 {
					md.DC.IPSets[i].Entries = slices.DeleteFunc(md.DC.IPSets[i].Entries, func(e string) bool { return strings.TrimPrefix(e, "!") == strings.TrimPrefix(v, "!") })
				}
			}
		case s.Kind == "datacenter" && strings.Contains(st.Path, "/aliases"):
			md.DC.Aliases = slices.DeleteFunc(md.DC.Aliases, func(a FirewallAlias) bool { return a.Name == in.Name })
			if in.Op == "add-alias" || in.Op == "update-alias" {
				md.DC.Aliases = append(md.DC.Aliases, FirewallAlias{Name: in.Name, CIDR: strings.TrimSpace(in.Value)})
			}
		}
	}
}

// firewallChange checks a change and queues it: guarded scopes through the
// agent's dead-man switch after the lockout guard, a guest's directly.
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
	if strings.TrimSpace(in.Digest) == "" {
		platform.Error(w, 400, "Reload the firewall and try again: a change names what it was made against")
		return
	}
	if !plainLine(in.Comment, 200) || !plainLine(in.Name, 64) || !plainLine(in.Value, 64) {
		platform.Error(w, 400, "Keep the name, value and comment to one line, without control characters")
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
	var lvl FirewallLevel
	if s.Kind == "group" && in.Op == "add-group" {
		// A new group is named against the datacenter it joins.
		lvl, err = c.readFirewall(ctx, "/cluster/firewall", FirewallScope{Kind: "datacenter"})
	} else {
		lvl, err = c.readFirewall(ctx, base, s)
	}
	if err != nil {
		platform.Error(w, 502, "Could not read the firewall: "+err.Error())
		return
	}
	if in.Digest != lvl.Digest {
		platform.Error(w, 409, "The firewall changed in Proxmox since you opened it; reload and try again")
		return
	}
	steps := []fwStep{}
	label, needsRecent := "", false
	rulesPath := base + "/rules"
	if s.Kind == "group" {
		rulesPath = base
	}
	enabling := false
	// wasThen and isNow are what an update changes, for its audit entry.
	var wasThen, isNow any
	switch in.Op {
	case "options":
		f, err := optionsForm(in.Options, s)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		enabling = f.Get("enable") == "1" && lvl.Options["enable"] != "1" && s.Kind != "guest"
		if enabling && len(in.Required) == 0 {
			platform.Error(w, 400, "Choose the allow rules that must exist before the firewall goes on, such as SSH and the web interface")
			return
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
		// An inbound DROP or REJECT can cut access: it needs the scope typed.
		blocking := f.Get("type") == "in" && (f.Get("action") == "DROP" || f.Get("action") == "REJECT")
		if in.Op == "add-rule" {
			if in.Pos > 0 {
				f.Set("pos", strconv.Itoa(in.Pos))
			}
			steps = append(steps, fwStep{"POST", rulesPath, f})
			label, needsRecent = "Add a firewall rule to "+s.String(), blocking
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
			wasThen, isNow = lvl.Rules[slices.IndexFunc(lvl.Rules, func(x FirewallRuleView) bool { return x.Pos == in.Pos })], in.Rule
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
			form := url.Values{"group": {s.Name}}
			if c := strings.TrimSpace(in.Comment); c != "" {
				form.Set("comment", c)
			}
			steps = append(steps, fwStep{"POST", "/cluster/firewall/groups", form})
			label = "Create security group " + s.Name
		} else {
			if len(lvl.Rules) > 0 {
				platform.Error(w, 409, "Remove the group's rules first")
				return
			}
			steps = append(steps, fwStep{"DELETE", base, nil})
			label, needsRecent = "Delete security group "+s.Name, true
		}
	case "add-ipset", "delete-ipset", "add-ipset-entry", "delete-ipset-entry", "add-alias", "update-alias", "delete-alias":
		if s.Kind != "datacenter" && s.Kind != "guest" {
			platform.Error(w, 400, "IP sets and aliases belong to the datacenter or a guest")
			return
		}
		if !fwSetName.MatchString(in.Name) {
			platform.Error(w, 400, "Name it with letters, digits, - and _")
			return
		}
		v := strings.TrimSpace(in.Value)
		withComment := func(f url.Values) url.Values {
			if c := strings.TrimSpace(in.Comment); c != "" {
				f.Set("comment", c)
			}
			return f
		}
		switch in.Op {
		case "add-ipset":
			steps = append(steps, fwStep{"POST", base + "/ipset", withComment(url.Values{"name": {in.Name}})})
		case "delete-ipset":
			steps = append(steps, fwStep{"DELETE", base + "/ipset/" + url.PathEscape(in.Name), nil})
			needsRecent = true
		case "add-ipset-entry", "delete-ipset-entry":
			if !fwCIDR.MatchString(v) {
				platform.Error(w, 400, "Give an address or network, such as 10.0.0.0/24")
				return
			}
			nomatch := strings.HasPrefix(v, "!")
			cidr := strings.TrimPrefix(v, "!")
			if in.Op == "add-ipset-entry" {
				form := withComment(url.Values{"cidr": {cidr}})
				if nomatch {
					// An exception takes an address out of every rule that
					// names the set, like removing an entry.
					form.Set("nomatch", "1")
					needsRecent = true
				}
				steps = append(steps, fwStep{"POST", base + "/ipset/" + url.PathEscape(in.Name), form})
			} else {
				steps = append(steps, fwStep{"DELETE", base + "/ipset/" + url.PathEscape(in.Name) + "/" + url.PathEscape(cidr), nil})
				needsRecent = true
			}
		case "add-alias", "update-alias":
			if !fwCIDR.MatchString(v) || strings.HasPrefix(v, "!") {
				platform.Error(w, 400, "Give an address or network, such as 10.0.0.0/24")
				return
			}
			if in.Op == "add-alias" {
				steps = append(steps, fwStep{"POST", base + "/aliases", withComment(url.Values{"name": {in.Name}, "cidr": {v}})})
				break
			}
			if !slices.ContainsFunc(lvl.Aliases, func(a FirewallAlias) bool { return a.Name == in.Name }) {
				platform.Error(w, 404, "Alias not found")
				return
			}
			// Rules that name the alias follow its new address at once, so
			// changing it is checked like a removal.
			steps = append(steps, fwStep{"PUT", base + "/aliases/" + url.PathEscape(in.Name), withComment(url.Values{"cidr": {v}})})
			needsRecent = true
			wasThen = lvl.Aliases[slices.IndexFunc(lvl.Aliases, func(a FirewallAlias) bool { return a.Name == in.Name })]
			isNow = FirewallAlias{Name: in.Name, CIDR: v, Comment: strings.TrimSpace(in.Comment)}
		case "delete-alias":
			steps = append(steps, fwStep{"DELETE", base + "/aliases/" + url.PathEscape(in.Name), nil})
			needsRecent = true
		}
		label = strings.ReplaceAll(in.Op, "-", " ") + " " + in.Name + " on " + s.String()
	default:
		platform.Error(w, 400, "Choose a firewall change")
		return
	}
	job := fwJob{Integration: cluster, Change: platform.ID(), Scope: s.String(), Label: label, DigestPath: fwDigestPath(base, s), PVEDigest: lvl.pveDigest}
	if s.guarded() {
		// The lockout guard: the change is simulated on the firewall as it
		// applies to the nodes' own traffic; a required allow that passes
		// now must still pass after it.
		required := defaultAllows
		if len(in.Required) > 0 {
			if required, err = normalizeAllows(in.Required); err != nil {
				platform.Error(w, 400, err.Error())
				return
			}
		}
		nodes := []string{}
		for _, n := range inv.Nodes {
			if n.Status == "online" && nodeName.MatchString(n.Name) && (s.Kind != "node" || n.Name == s.Name) {
				nodes = append(nodes, n.Name)
			}
		}
		before, err := c.loadModel(ctx, nodes)
		if err != nil {
			platform.Error(w, 502, "Could not read the firewall to check the change cuts no access: "+err.Error())
			return
		}
		if s.Kind == "group" && in.Op != "add-group" {
			if _, ok := before.Groups[s.Name]; !ok {
				platform.Error(w, 404, "Security group not found")
				return
			}
		}
		after := before.clone()
		simulate(&after, s, in, steps)
		blocks := newBlocks(before, after, nodes, required)
		if len(blocks) > 0 && in.AddMissing {
			// Allow rules for what would be blocked go first, at the top of
			// the scope's rules (the datacenter's for a group).
			target, path := s, rulesPath
			if s.Kind == "group" {
				target, path = FirewallScope{Kind: "datacenter"}, "/cluster/firewall/rules"
			}
			added := []fwStep{}
			for _, x := range required {
				if !slices.ContainsFunc(nodes, func(n string) bool { return after.blocked(n, x) != "" && before.blocked(n, x) == "" }) {
					continue
				}
				form := url.Values{"type": {"in"}, "action": {"ACCEPT"}, "proto": {x.Proto}, "dport": {strconv.Itoa(x.Port)}, "enable": {"1"}, "pos": {"0"},
					"comment": {clean("WeManageIt lockout guard: "+firstNonEmpty(x.Name, "required"), 200)}}
				if x.Source != "" {
					form.Set("source", x.Source)
				}
				if x.Iface != "" {
					form.Set("iface", x.Iface)
				}
				added = append(added, fwStep{"POST", path, form})
			}
			steps = append(added, steps...)
			after = before.clone()
			simulate(&after, target, FirewallChangeInput{Op: "add-rule"}, added)
			simulate(&after, s, in, steps[len(added):])
			blocks = newBlocks(before, after, nodes, required)
		}
		if len(blocks) > 0 {
			platform.Error(w, 409, "This change would block access WeManageIt and you need: "+strings.Join(blocks, "; ")+
				". Add allow rules first, or choose to add them with the change")
			return
		}
		job.Required, job.Nodes, job.File = required, nodes, fwTouched(s)
	}
	// Changes that can cut access need the scope typed and a recent
	// sign-in, which API keys and AI principals do not have. A guest's
	// too: Core, a proxy or a gateway may be that guest.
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
	job.Steps = steps
	if s.guarded() {
		var waiting bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_firewall_changes WHERE integration_id::text=$1 AND status IN ('pending','rolling-back'))`, cluster).Scan(&waiting)
		if waiting {
			platform.Error(w, 409, "Another firewall change on this cluster still waits for its confirmation or rollback; try again when it has settled")
			return
		}
		job.Node, job.Server = m.guardServer(ctx, cluster, inv, s)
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
		map[string]any{"change": job.Change, "steps": len(steps), "guarded": s.guarded(), "before": wasThen, "after": isNow}))
	jobs.Accepted(w, j, err)
}

// scopeConfirm is what a destructive change asks to type.
func scopeConfirm(s FirewallScope, cluster string) string {
	if s.Kind == "datacenter" {
		return cluster
	}
	return s.Name
}

var (
	fwChangeID = regexp.MustCompile(`^[0-9a-f-]{36}$`)
	fwFile     = regexp.MustCompile(`^/etc/pve/(firewall/cluster\.fw|nodes/[a-zA-Z0-9][a-zA-Z0-9.-]{0,62}/host\.fw)$`)
)

const fwStateDir = "/var/lib/wemanageit/pve-firewall/"

// armScript saves the one file a change writes and arms a systemd timer
// that puts it back after window seconds. Arming fails unless the copy is
// verified. restore.sh holds a lock shared with the confirmation, keeps
// the copy until the file is verified back, and re-arms itself to retry
// when restoring fails. It runs as root on the node.
func armScript(id, file string, window int) string {
	return fmt.Sprintf(`set -eu
d=%[1]s%[2]s
f=%[3]s
mkdir -p "$d"
chmod 700 "$d"
if [ -e "$f" ]; then
  if ! cp "$f" "$d/saved" || ! cmp -s "$f" "$d/saved"; then rm -rf "$d"; echo "could not save $f" >&2; exit 1; fi
else
  : > "$d/absent"
fi
cat > "$d/restore.sh" <<'WMI'
#!/bin/sh
d=%[1]s%[2]s
f=%[3]s
id=%[2]s
exec 9>>"$d.lock"
flock 9
[ -d "$d" ] || { echo already-restored; exit 0; }
fail=""
if [ -f "$d/absent" ]; then
  rm -f "$f" || fail=1
elif ! cp "$d/saved" "$f" || ! cmp -s "$d/saved" "$f"; then
  fail=1
fi
if [ -n "$fail" ]; then
  logger -t wemanageit "Could not restore $f for firewall change $id; retrying in 60 seconds"
  systemd-run --quiet --unit="wmi-pvefw-$id-retry-$(date +%%s)" --on-active=60s /bin/sh "$d/restore.sh" || true
  exit 1
fi
logger -t wemanageit "Restored $f: Core did not confirm firewall change $id"
echo restored > "%[1]s$id.outcome"
rm -rf "$d"
echo restored
WMI
systemd-run --quiet --unit=wmi-pvefw-%[2]s --on-active=%[4]ds /bin/sh "$d/restore.sh"
echo armed
`, fwStateDir, id, file, window)
}

// confirmScript keeps the change: only while the saved copy is there and
// the timer still waits, under the lock restore.sh takes.
func confirmScript(id string) string {
	return fmt.Sprintf(`d=%[1]s%[2]s
exec 9>>"$d.lock"
flock 9
if [ ! -d "$d" ]; then cat "%[1]s%[2]s.outcome" 2>/dev/null | grep -q restored && echo already-restored || echo unknown; exit 0; fi
if [ ! -f "$d/saved" ] && [ ! -f "$d/absent" ]; then echo unknown; exit 0; fi
if ! systemctl is-active --quiet wmi-pvefw-%[2]s.timer || systemctl is-active --quiet wmi-pvefw-%[2]s.service; then echo restoring; exit 0; fi
systemctl stop wmi-pvefw-%[2]s.timer
echo confirmed > "%[1]s%[2]s.outcome"
rm -rf "$d"
echo confirmed
`, fwStateDir, id)
}

// rollbackScript puts the file back now.
func rollbackScript(id string) string {
	return fmt.Sprintf(`systemctl stop wmi-pvefw-%[2]s.timer 2>/dev/null || true
if [ -f "%[1]s%[2]s/restore.sh" ]; then /bin/sh "%[1]s%[2]s/restore.sh"; else cat "%[1]s%[2]s.outcome" 2>/dev/null || echo unknown; fi
`, fwStateDir, id)
}

// outcomeScript reads how a change ended on the node.
func outcomeScript(id string) string {
	return fmt.Sprintf(`if [ -f "%[1]s%[2]s.outcome" ]; then cat "%[1]s%[2]s.outcome"; elif [ -d "%[1]s%[2]s" ]; then echo waiting; else echo unknown; fi
`, fwStateDir, id)
}

// runFirewallChange applies a change. A guarded one is armed first, then
// checked with new connections from Core; the file comes back (now when
// the agent answers, else when its timer fires) unless every check passes.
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
	var targets []probeTarget
	var notProved []string
	baseline := map[string]bool{}
	if guarded {
		if !nodeName.MatchString(j.Node) || m.HostRun == nil || !fwFile.MatchString(j.File) {
			return errors.New("No Server agent can guard this change")
		}
		// What Core reaches with new connections before the change is what
		// it must still reach after it.
		targets, notProved = c.probeTargets(ctx, j.Nodes, j.Required)
		baseline = m.probeAll(ctx, targets)
		exit, output, err := m.nodeRun(ctx, j.Server, armScript(j.Change, j.File, j.Window), 60)
		if err != nil || exit != 0 || !strings.Contains(output, "armed") {
			return fmt.Errorf("The agent could not arm the automatic rollback, so nothing changed: %s", firstNonEmpty(errString(err), tail(output)))
		}
		until := m.now().Add(time.Duration(j.Window) * time.Second)
		_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_firewall_changes(id,integration_id,scope,label,status,until,created_at,node,server) VALUES($1,$2,$3,$4,'pending',$5,$6,$7,$8)`,
			j.Change, j.Integration, j.Scope, j.Label, until, m.now(), j.Node, j.Server)
		note("The agent on %s saved %s; it comes back by itself at %s unless Core confirms.", j.Node, j.File, until.Format(time.RFC3339))
	}
	settle := func(status, evidence string) {
		_, _ = m.DB.Exec(done, `UPDATE proxmox_firewall_changes SET status=$2,evidence=$3,finished_at=$4 WHERE id::text=$1`, j.Change, status, clean(evidence, 2000), m.now())
	}
	rollback := func(why string) {
		exit, output, rerr := m.nodeRun(done, j.Server, rollbackScript(j.Change), 60)
		if rerr == nil && exit == 0 && (strings.Contains(output, "restored")) {
			note("Rolled back: %s.", why)
			settle("rolled-back", why)
			return
		}
		note("Could not roll back now (%s); the agent's timer puts the file back at the end of the window.", firstNonEmpty(errString(rerr), tail(output)))
		settle("rolling-back", why)
	}
	digest := j.PVEDigest
	for i, st := range j.Steps {
		form := url.Values{}
		for k, v := range st.Form {
			form[k] = v
		}
		// Proxmox's own digest refuses the step when the file changed
		// meanwhile.
		if digest != "" {
			form.Set("digest", digest)
		}
		var e error
		switch st.Method {
		case "POST":
			e = c.Post(ctx, st.Path, form, nil)
		case "PUT":
			e = c.Put(ctx, st.Path, form, nil)
		case "DELETE":
			p := st.Path
			if digest != "" {
				p += "?digest=" + url.QueryEscape(digest)
			}
			e = c.Delete(ctx, p, nil)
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
		if i < len(j.Steps)-1 && j.DigestPath != "" {
			var opts map[string]any
			if c.Get(ctx, j.DigestPath, &opts) == nil {
				if d, ok := opts["digest"].(string); ok && pveDigestPattern.MatchString(d) {
					digest = d
				}
			}
		}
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
	// Proof: a new TLS connection to the API, and new connections to every
	// node port Core reached before.
	fresh, err := m.freshClient(ctx, j.Integration)
	if err == nil {
		var v any
		err = fresh.Get(ctx, "/version", &v)
	}
	if err != nil {
		rollback("Core could not open a new connection to Proxmox's API after the change: " + err.Error())
		return errors.New("Core lost Proxmox's API after the change, so it was rolled back")
	}
	after := m.probeAll(ctx, targets)
	proved, lost := []string{}, []string{}
	for _, t := range targets {
		switch k := t.String(); {
		case baseline[k] && after[k]:
			proved = append(proved, k)
		case baseline[k]:
			lost = append(lost, k)
		default:
			notProved = append(notProved, k+" was not reachable from Core before the change")
		}
	}
	if len(lost) > 0 {
		rollback("Core could not open a new connection to " + strings.Join(lost, ", ") + " after the change")
		return errors.New("The change cut new connections to " + strings.Join(lost, ", ") + ", so it was rolled back")
	}
	evidence := "New connections after the change: Proxmox's API"
	if len(proved) > 0 {
		evidence += ", " + strings.Join(proved, ", ")
	}
	if len(notProved) > 0 {
		evidence += ". Not proved from Core: " + strings.Join(notProved, "; ")
	}
	exit, output, err := m.nodeRun(ctx, j.Server, confirmScript(j.Change), 60)
	switch {
	case err == nil && exit == 0 && strings.Contains(output, "confirmed"):
		settle("confirmed", evidence)
		note("Confirmed. %s.", evidence)
		m.repoll(j.Integration)
		return nil
	case err == nil && strings.Contains(output, "already-restored"):
		settle("rolled-back", "the agent's timer had already put the file back")
		return errors.New("The agent's timer put the file back before Core could confirm")
	default:
		settle("rolling-back", "the agent did not confirm: "+firstNonEmpty(errString(err), tail(output)))
		return errors.New("Core could not confirm through the agent; its timer puts the file back at the end of the window")
	}
}

// SettleFirewall settles a cluster's firewall changes whose window ended,
// as each full poll does.
func (m *Module) SettleFirewall(ctx context.Context, cluster string) {
	var name string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&name)
	m.settleFirewallChanges(ctx, cluster, name)
}

// settleFirewallChanges asks the agent how changes still pending or rolling
// back after their window ended, and keeps their real outcome.
func (m *Module) settleFirewallChanges(ctx context.Context, cluster, name string) {
	if m.HostRun == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,server,label FROM proxmox_firewall_changes WHERE integration_id::text=$1 AND status IN ('pending','rolling-back')
 AND until < $2 AND server<>'' ORDER BY created_at LIMIT 10`, cluster, m.now().Add(-90*time.Second))
	if err != nil {
		return
	}
	type row struct{ id, server, label string }
	list := []row{}
	for rows.Next() {
		var x row
		if rows.Scan(&x.id, &x.server, &x.label) == nil && fwChangeID.MatchString(x.id) {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		exit, output, err := m.nodeRun(ctx, x.server, outcomeScript(x.id), 30)
		if err != nil || exit != 0 {
			continue
		}
		status, evidence := "", ""
		switch strings.TrimSpace(output) {
		case "restored":
			status, evidence = "rolled-back", "the agent's timer put the file back"
		case "confirmed":
			status, evidence = "confirmed", "the agent kept the change"
		case "waiting":
			status, evidence = "rollback-failed", "the saved copy is still on the node after the window: the file may not have come back"
		default:
			status, evidence = "unknown", "the agent has no record of the change"
		}
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_firewall_changes SET status=$2,evidence=$3,finished_at=$4 WHERE id::text=$1`, x.id, status, evidence, m.now())
		m.alert(ctx, "proxmox-firewall:"+cluster+":rollback:"+x.id, cluster, name, "critical", "A firewall rollback on "+name+" may have failed",
			x.label+": "+evidence+". Check the node's firewall in Proxmox.", status == "rollback-failed")
	}
}

const firewallSchema = `CREATE TABLE IF NOT EXISTS proxmox_firewall_changes(id uuid PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 scope text NOT NULL,label text NOT NULL DEFAULT '',status text NOT NULL,evidence text NOT NULL DEFAULT '',until timestamptz NOT NULL,created_at timestamptz NOT NULL,finished_at timestamptz);
CREATE INDEX IF NOT EXISTS proxmox_firewall_changes_recent ON proxmox_firewall_changes(integration_id,created_at DESC);
ALTER TABLE proxmox_firewall_changes ADD COLUMN IF NOT EXISTS node text NOT NULL DEFAULT '';
ALTER TABLE proxmox_firewall_changes ADD COLUMN IF NOT EXISTS server text NOT NULL DEFAULT '';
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
	m.settleFirewallChanges(ctx, cluster, name)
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
		}
		policy := strings.ToUpper(lvl.Options["policy_in"])
		var prevOn bool
		var prevPolicy, prevDigest string
		var checked time.Time
		known := m.DB.QueryRow(ctx, `SELECT enabled,policy_in,digest,checked_at FROM proxmox_firewall_state WHERE integration_id::text=$1 AND scope=$2`, cluster, s.String()).
			Scan(&prevOn, &prevPolicy, &prevDigest, &checked) == nil
		label := map[bool]string{true: "The datacenter firewall", false: "The firewall of node " + s.Name}[s.Kind == "datacenter"]
		if known {
			// A node's own switch is judged only while the datacenter's is
			// on: turning the datacenter off is its own alert.
			switch {
			case s.Kind == "node" && !dcOn:
				alert(s.String()+":off", "warning", "", "", false)
			case prevOn && !on:
				alert(s.String()+":off", "warning", label+" on "+name+" was turned off", "It was on at the last check. Turn it on again under Proxmox, Firewall, if this was not planned.", true)
			case on:
				alert(s.String()+":off", "warning", "", "", false)
			}
			if s.Kind == "datacenter" && lvl.Digest != prevDigest {
				// Only a change made here to the datacenter or a security
				// group (both in cluster.fw) explains it.
				var ours bool
				_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_firewall_changes WHERE integration_id::text=$1 AND created_at >= $2
 AND (scope='datacenter' OR scope LIKE 'group:%'))`, cluster, checked).Scan(&ours)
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
			if set, _ := m.provisionSettings(ctx); m.nodeServer(set, cluster, s.Name) != "" {
				exit, output, err := m.nodeRun(ctx, m.nodeServer(set, cluster, s.Name), "pve-firewall status 2>&1 || true\n", 30)
				if err == nil && exit == 0 {
					running := strings.Contains(output, "enabled/running")
					alert(s.String()+":active", "warning", "The firewall running on "+s.Name+" differs from its configuration",
						fmt.Sprintf("Configured %s, but pve-firewall says: %s", map[bool]string{true: "on", false: "off"}[on], clean(strings.TrimSpace(output), 200)), running != on)
				}
			}
		}
	}
	// Guests: their firewall, and their network cards' firewall flag. Each
	// poll reads at most guestFirewallBatch guests, in turn, and judges all
	// from what the last reads found.
	off, flags := m.guestFirewalls(ctx, c, cluster, inv)
	slices.Sort(off)
	slices.Sort(flags)
	alert("guests:off", "info", fmt.Sprintf("%d guests on %s have their firewall off", len(off), name), summarize(off), dcOn && len(off) > 0)
	alert("guests:nic", "warning", fmt.Sprintf("%d network cards on %s bypass their guest's firewall", len(flags), name),
		"Their firewall flag is off while the guest's firewall is on: "+summarize(flags), len(flags) > 0)
}

// guestFirewallBatch is how many guests' firewalls one poll reads.
const guestFirewallBatch = 25

type guestFW struct {
	label string
	off   bool
	nics  []string
}

var guestFWState = struct {
	sync.Mutex
	byCluster map[string]*guestFWCluster
}{byCluster: map[string]*guestFWCluster{}}

type guestFWCluster struct {
	next   int
	guests map[int]guestFW
}

// guestFirewalls reads the next batch of guests and returns, over every
// guest read so far, those with their firewall off and the network cards
// that bypass it.
func (m *Module) guestFirewalls(ctx context.Context, c *Client, cluster string, inv Inventory) (off, flags []string) {
	list := []Guest{}
	for _, g := range inv.Guests {
		if !g.Template {
			list = append(list, g)
		}
	}
	slices.SortFunc(list, func(a, b Guest) int { return a.VMID - b.VMID })
	guestFWState.Lock()
	st := guestFWState.byCluster[cluster]
	if st == nil {
		st = &guestFWCluster{guests: map[int]guestFW{}}
		guestFWState.byCluster[cluster] = st
	}
	start := st.next
	guestFWState.Unlock()
	if start >= len(list) {
		start = 0
	}
	read := map[int]guestFW{}
	for i := 0; i < guestFirewallBatch && i < len(list); i++ {
		g := list[(start+i)%len(list)]
		var opts map[string]any
		if c.Get(ctx, guestPath(g)+"/firewall/options", &opts) != nil {
			continue
		}
		r := guestFW{label: fmt.Sprintf("%s (%d)", guestName(g), g.VMID), off: fmt.Sprint(opts["enable"]) != "1"}
		if !r.off {
			var cfg map[string]any
			if c.Get(ctx, guestPath(g)+"/config", &cfg) == nil {
				for k, v := range cfg {
					if s, ok := v.(string); ok && netKey.MatchString(k) {
						if f, _ := netOption(s, "firewall"); f != "1" {
							r.nics = append(r.nics, r.label+" "+k)
						}
					}
				}
			}
		}
		read[g.VMID] = r
	}
	guestFWState.Lock()
	defer guestFWState.Unlock()
	if len(list) > 0 {
		st.next = (start + guestFirewallBatch) % len(list)
	}
	for id, r := range read {
		st.guests[id] = r
	}
	present := map[int]bool{}
	for _, g := range list {
		present[g.VMID] = true
	}
	off, flags = []string{}, []string{}
	for id, r := range st.guests {
		if !present[id] {
			delete(st.guests, id)
			continue
		}
		if r.off {
			off = append(off, r.label)
		}
		flags = append(flags, r.nics...)
	}
	return off, flags
}

var netKey = regexp.MustCompile(`^net\d+$`)
