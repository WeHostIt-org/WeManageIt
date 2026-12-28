package ai

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The permission engine (docs/AI.md, "Permissions"): one place decides
// what AI may do where, for every AI entry point (MCP, the assistant, the
// floating button, error help and helpers in later phases). Nothing is on
// until someone turns it on.
//
// The tree is the product's own page registry (catalog.go): a category
// per workspace, then its pages, then (when registered) a page's tabs.
// Each node has capabilities, each switchable on its own. A rule allows or
// denies one capability at one node, for everyone (the instance layer), a
// group, or one person, and may name one item (a server, a container…).
//
// Evaluation, for a person, a node, a capability and optionally an item:
//
//  1. An unknown node or capability is denied. Secrets are never readable.
//  2. The kill switch, a missing Use AI right, and for act a missing Act
//     With AI right or the policy's act tier being off, deny.
//  3. A deny rule anywhere on the node's path (the category, the page, the
//     tab, and the item), at any layer that applies to the person (the
//     instance, any of their groups, themselves), denies. A deny anywhere
//     wins, so an item deny beats a category allow and a person cannot
//     widen what a group denied.
//  4. Otherwise an allow rule on the path at the instance layer or in one
//     of the person's groups allows. A person's own rules can only narrow:
//     their allows are never counted.
//  5. Otherwise it is denied: off by default.
//  6. A key or grant's tier (AI2) narrows what is left.

// Capabilities, in the order pages show them.
var Capabilities = []string{
	"available",
	"read.metrics", "read.config", "read.state", "read.audit", "read.personal",
	"logs", "explain", "error_help", "propose", "act",
}

// capSecrets is the data class AI never reads, whatever the rules say.
const capSecrets = "read.secrets"

// CapabilityTitles are how the pages name capabilities.
var CapabilityTitles = map[string]string{
	"available": "Available", "read.metrics": "Read Metrics", "read.config": "Read Configuration", "read.state": "Read State",
	"read.audit": "Read Audit", "read.personal": "Read Users and Personal Data", "logs": "Read Logs", "explain": "Explain",
	"error_help": "Error Help", "propose": "Propose Changes", "act": "Act with Approval",
}

// Tiers are what a key or grant's tier lets through (AI2 sets them).
var tiers = map[string][]string{
	"read":    {"available", "read.metrics", "read.config", "read.state", "read.audit", "read.personal", "logs", "explain", "error_help"},
	"propose": {"available", "read.metrics", "read.config", "read.state", "read.audit", "read.personal", "logs", "explain", "error_help", "propose"},
	"act":     {"available", "read.metrics", "read.config", "read.state", "read.audit", "read.personal", "logs", "explain", "error_help", "propose", "act"},
}

// Rule is one allow, deny or inherit (no rule) at one node.
type Rule struct {
	ID          string `json:"id"`
	Layer       string `json:"layer"`
	Subject     string `json:"subject"`
	SubjectName string `json:"subjectName,omitempty"`
	Node        string `json:"node"`
	Capability  string `json:"capability"`
	ItemKind    string `json:"itemKind,omitempty"`
	ItemID      string `json:"itemId,omitempty"`
	Effect      string `json:"effect"`
	Reason      string `json:"reason,omitempty"`
	UpdatedBy   string `json:"updatedBy,omitempty"`
}

// Question asks whether AI may use a capability at a node for a person.
type Question struct {
	UserID     string `json:"userId"`
	Node       string `json:"node"`
	Capability string `json:"capability"`
	ItemKind   string `json:"itemKind,omitempty"`
	ItemID     string `json:"itemId,omitempty"`
	// Tier is a key or grant's tier (read, propose, act); empty is none.
	Tier string `json:"tier,omitempty"`
}

// Decision is the engine's answer and what decided it.
type Decision struct {
	Allowed bool `json:"allowed"`
	// Layer is instance, group, user, item, policy, right, tier or default.
	Layer string `json:"layer"`
	// Rule is the deciding rule, when one did.
	Rule *Rule `json:"rule,omitempty"`
	// Reason says it in words.
	Reason string `json:"reason"`
}

// facts are what the engine needs to know besides the rules.
type facts struct {
	killSwitch, hasUse, hasAct, actEnabled bool
	// errorHelp and logs are the policy's switches for Error Help and for
	// logs (AI4): while off, no rule can allow them.
	errorHelp, logs bool
	groups          []string
}

// knownNode says a node is in the tree.
// KnownNode says a node is a category or page of the permission tree.
func KnownNode(node string) bool { return knownNode(node) }

func knownNode(node string) bool {
	_, ok := nodeIndex[node]
	return ok
}

// peopleOnlyNodes are pages whose acts AI never proposes or takes, whatever
// the rules say: recovery runs and drills are started, approved and decided
// by people only.
var peopleOnlyNodes = []string{"backup-recovery/recovery-runs", "backup-recovery/recovery-drills"}

// peopleOnly says whether a node is, or is under, a people-only page.
func peopleOnly(node string) bool {
	for _, n := range peopleOnlyNodes {
		if node == n || strings.HasPrefix(node, n+"/") {
			return true
		}
	}
	return false
}

// pathOf is a node and its ancestors, most general first.
func pathOf(node string) []string {
	parts := strings.Split(node, "/")
	out := make([]string, 0, len(parts))
	for i := range parts {
		out = append(out, strings.Join(parts[:i+1], "/"))
	}
	return out
}

// decide is the engine, without the database: rules are the tenant's,
// facts the person's.
func decide(q Question, rules []Rule, f facts) Decision {
	if q.Capability == capSecrets {
		return Decision{Layer: "policy", Reason: "Secrets are never readable by AI, whatever the rules say"}
	}
	if !slices.Contains(Capabilities, q.Capability) {
		return Decision{Layer: "default", Reason: "Unknown capability: denied"}
	}
	if (q.Capability == "act" || q.Capability == "propose") && peopleOnly(q.Node) {
		return Decision{Layer: "policy", Reason: "Recovery runs and drills are started, approved and decided by people only, whatever the rules say"}
	}
	if !knownNode(q.Node) {
		return Decision{Layer: "default", Reason: "Unknown page: denied"}
	}
	if (q.ItemKind == "") != (q.ItemID == "") {
		return Decision{Layer: "default", Reason: "An item needs both its kind and its ID: denied"}
	}
	if f.killSwitch {
		return Decision{Layer: "policy", Reason: "The kill switch stops all AI"}
	}
	if !f.hasUse {
		return Decision{Layer: "right", Reason: "Needs the Use AI right"}
	}
	if q.Capability == "act" {
		if !f.actEnabled {
			return Decision{Layer: "policy", Reason: "The act tier is off in the AI policy"}
		}
		if !f.hasAct {
			return Decision{Layer: "right", Reason: "Needs the Act With AI right"}
		}
	}
	if q.Capability == "error_help" && !f.errorHelp {
		return Decision{Layer: "policy", Reason: "Error help is off in the AI policy"}
	}
	if q.Capability == "logs" && !f.logs {
		return Decision{Layer: "policy", Reason: "Logs for AI are off in the AI policy"}
	}
	path := pathOf(q.Node)
	applies := func(r Rule) bool {
		if r.Capability != q.Capability || !slices.Contains(path, r.Node) {
			return false
		}
		if r.ItemKind != "" && (r.ItemKind != q.ItemKind || r.ItemID != q.ItemID) {
			return false
		}
		switch r.Layer {
		case "instance":
			return r.Subject == ""
		case "group":
			return slices.Contains(f.groups, r.Subject)
		case "user":
			return r.Subject == q.UserID
		}
		return false
	}
	// Most specific first: items, then deeper nodes; instance before group
	// before user at equal depth, so the reported rule is the broadest
	// owner's.
	depth := func(r Rule) int {
		d := len(strings.Split(r.Node, "/")) * 2
		if r.ItemKind != "" {
			d++
		}
		return d
	}
	layerOrder := map[string]int{"instance": 0, "group": 1, "user": 2}
	var denies, allows []Rule
	for _, r := range rules {
		if !applies(r) {
			continue
		}
		switch r.Effect {
		case "deny":
			denies = append(denies, r)
		case "allow":
			if r.Layer != "user" {
				allows = append(allows, r)
			}
		}
	}
	order := func(a, b Rule) int {
		if d := depth(b) - depth(a); d != 0 {
			return d
		}
		return layerOrder[a.Layer] - layerOrder[b.Layer]
	}
	if len(denies) > 0 {
		slices.SortStableFunc(denies, order)
		r := denies[0]
		layer := r.Layer
		if r.ItemKind != "" {
			layer = "item"
		}
		return Decision{Layer: layer, Rule: &r, Reason: "Denied by a " + layerTitle(r.Layer) + " rule on " + r.Node + itemText(r)}
	}
	if len(allows) == 0 {
		return Decision{Layer: "default", Reason: "Off by default: no rule allows this"}
	}
	slices.SortStableFunc(allows, order)
	r := allows[0]
	if q.Tier != "" && !slices.Contains(tiers[q.Tier], q.Capability) {
		return Decision{Layer: "tier", Rule: &r, Reason: "The key's tier (" + q.Tier + ") does not allow this"}
	}
	layer := r.Layer
	if r.ItemKind != "" {
		layer = "item"
	}
	return Decision{Allowed: true, Layer: layer, Rule: &r, Reason: "Allowed by a " + layerTitle(r.Layer) + " rule on " + r.Node + itemText(r)}
}

func layerTitle(l string) string {
	switch l {
	case "instance":
		return "instance"
	case "group":
		return "group"
	}
	return "personal"
}

func itemText(r Rule) string {
	if r.ItemKind == "" {
		return ""
	}
	return " for " + r.ItemKind + " " + r.ItemID
}

// Decide answers a question for the request's tenant. It fails closed:
// rules or facts that cannot be read deny. Every AI entry point calls it.
func (m *Module) Decide(ctx context.Context, q Question) Decision {
	p, err := m.policy(ctx, nil)
	if err != nil {
		return Decision{Layer: "policy", Reason: "The AI policy could not be read: denied"}
	}
	rules, err := m.loadRules(ctx)
	if err != nil {
		return Decision{Layer: "policy", Reason: "The AI rules could not be read: denied"}
	}
	groups, err := m.groupsOf(ctx, q.UserID)
	if err != nil {
		return Decision{Layer: "policy", Reason: "The person's groups could not be read: denied"}
	}
	f := facts{killSwitch: p.KillSwitch, actEnabled: p.ActEnabled, errorHelp: p.ErrorHelp, logs: p.ContainerLogs, groups: groups}
	if m.HasRight != nil && q.UserID != "" {
		f.hasUse = m.HasRight(ctx, q.UserID, RightUse)
		f.hasAct = m.HasRight(ctx, q.UserID, RightAct)
	}
	return decide(q, rules, f)
}

// DecideFor reads the policy, rules and the person's groups and rights once
// and returns a decider for many questions about that person (an MCP tool
// list). A read that fails denies every question.
func (m *Module) DecideFor(ctx context.Context, userID string) func(Question) Decision {
	p, err := m.policy(ctx, nil)
	if err != nil {
		return func(Question) Decision {
			return Decision{Layer: "policy", Reason: "The AI policy could not be read: denied"}
		}
	}
	rules, err := m.loadRules(ctx)
	if err != nil {
		return func(Question) Decision {
			return Decision{Layer: "policy", Reason: "The AI rules could not be read: denied"}
		}
	}
	groups, err := m.groupsOf(ctx, userID)
	if err != nil {
		return func(Question) Decision {
			return Decision{Layer: "policy", Reason: "The person's groups could not be read: denied"}
		}
	}
	f := facts{killSwitch: p.KillSwitch, actEnabled: p.ActEnabled, errorHelp: p.ErrorHelp, logs: p.ContainerLogs, groups: groups}
	if m.HasRight != nil && userID != "" {
		f.hasUse = m.HasRight(ctx, userID, RightUse)
		f.hasAct = m.HasRight(ctx, userID, RightAct)
	}
	return func(q Question) Decision {
		q.UserID = userID
		return decide(q, rules, f)
	}
}

// Allowed is Decide's answer alone.
func (m *Module) Allowed(ctx context.Context, q Question) bool { return m.Decide(ctx, q).Allowed }

// loadRules reads the tenant's live rules (not inherit), cached until the
// rules' version changes.
func (m *Module) loadRules(ctx context.Context) ([]Rule, error) {
	t := tid(ctx)
	var version int64
	if err := m.DB.QueryRow(ctx, `SELECT rules_version FROM ai_policy WHERE tenant_id=$1`, t).Scan(&version); errors.Is(err, pgx.ErrNoRows) {
		// No policy row yet: no rules were ever written.
		return []Rule{}, nil
	} else if err != nil {
		return nil, err
	}
	m.rules.mu.Lock()
	c, ok := m.rules.by[t]
	m.rules.mu.Unlock()
	if ok && c.version == version {
		return c.rules, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,layer,subject,node,capability,item_kind,item_id,effect,reason,updated_by FROM ai_rules WHERE tenant_id=$1 AND effect<>'inherit'`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var r Rule
		if err := rows.Scan(&r.ID, &r.Layer, &r.Subject, &r.Node, &r.Capability, &r.ItemKind, &r.ItemID, &r.Effect, &r.Reason, &r.UpdatedBy); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	m.rules.mu.Lock()
	m.rules.by[t] = cachedRules{version: version, rules: out}
	m.rules.mu.Unlock()
	return out, nil
}
