package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Presets fill the tree for a starting point the administrator then
// adjusts. Each lists the capabilities it allows on the nodes it is
// applied to; every other capability there is set back to inherit (off).
var Presets = []Preset{
	{ID: "off", Title: "Off", Capabilities: []string{}},
	{ID: "explain", Title: "Explain Only", Capabilities: []string{"available", "explain"}},
	{ID: "read", Title: "Read-Only Helper", Capabilities: []string{"available", "read.metrics", "read.config", "read.state", "explain"}},
	{ID: "troubleshoot", Title: "Troubleshooter", Capabilities: []string{"available", "read.metrics", "read.config", "read.state", "logs", "explain", "error_help"}},
	{ID: "operator", Title: "Operator with Approvals", Capabilities: []string{"available", "read.metrics", "read.config", "read.state", "logs", "explain", "error_help", "propose", "act"}},
}

// Preset is a starting point for the rules.
type Preset struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Capabilities []string `json:"capabilities"`
}

// Tree is the permission tree for the pages.
type Tree struct {
	Categories   []TreeCategory   `json:"categories"`
	Capabilities []CapabilityInfo `json:"capabilities"`
	Presets      []Preset         `json:"presets"`
	Groups       []GroupInfo      `json:"groups"`
	CanInstance  bool             `json:"canInstance"`
	CanGroups    bool             `json:"canGroups"`
	Layers       []string         `json:"layers"`
}

// TreePage is a page and the tabs rules may name on their own.
type TreePage struct {
	Node
	Tabs []Node `json:"tabs"`
}

// TreeCategory is a workspace and its pages.
type TreeCategory struct {
	Node
	Pages []TreePage `json:"pages"`
}

// CapabilityInfo names a capability.
type CapabilityInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// GroupInfo names a group.
type GroupInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func capabilityInfos() []CapabilityInfo {
	out := make([]CapabilityInfo, 0, len(Capabilities))
	for _, c := range Capabilities {
		out = append(out, CapabilityInfo{ID: c, Title: CapabilityTitles[c]})
	}
	return out
}

func treeCategories() []TreeCategory {
	out := make([]TreeCategory, 0, len(categories))
	for _, c := range categories {
		tc := TreeCategory{Node: c, Pages: []TreePage{}}
		for _, p := range pages {
			if strings.HasPrefix(p.Key, c.Key+"/") {
				tc.Pages = append(tc.Pages, TreePage{Node: p, Tabs: tabsOf(p.Key)})
			}
		}
		out = append(out, tc)
	}
	return out
}

func (m *Module) groups(ctx context.Context) []GroupInfo {
	out := []GroupInfo{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM iam_groups WHERE tenant_id=$1 ORDER BY lower(name)`, tid(ctx))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var g GroupInfo
		if rows.Scan(&g.ID, &g.Name) == nil {
			out = append(out, g)
		}
	}
	return out
}

func (m *Module) permissionTree(w http.ResponseWriter, r *http.Request) {
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	t := Tree{Categories: treeCategories(), Capabilities: capabilityInfos(), Presets: Presets, Groups: []GroupInfo{},
		CanInstance: u.Role == "admin", CanGroups: m.manager(r), Layers: []string{"user"}}
	if t.CanGroups {
		t.Groups = m.groups(r.Context())
		t.Layers = []string{"group", "user"}
	}
	if t.CanInstance {
		t.Layers = []string{"instance", "group", "user"}
	}
	platform.JSON(w, 200, t)
}

// mayEdit says whether the caller may read and change a layer's rules:
// administrators the instance's, administrators and Manage AI holders a
// group's, and each person only their own.
func (m *Module) mayEdit(r *http.Request, layer, subject string) error {
	u := platform.CurrentUser(r)
	switch layer {
	case "instance":
		if subject != "" {
			return errors.New("The instance layer names no subject")
		}
		if u.Role != "admin" {
			return errForbidden
		}
	case "group":
		if !m.manager(r) {
			return errForbidden
		}
		var exists bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1 AND tenant_id=$2)`, subject, tid(r.Context())).Scan(&exists) != nil || !exists {
			return errors.New("Choose a group that exists")
		}
	case "user":
		if subject != u.ID {
			// Each person narrows only their own.
			return errForbidden
		}
	default:
		return errors.New("The layer is instance, group or user")
	}
	return nil
}

var errForbidden = errors.New("You may not change these rules")

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.user(w, r); !ok {
		return
	}
	layer, subject := r.URL.Query().Get("layer"), r.URL.Query().Get("subject")
	if layer == "user" && subject == "" {
		subject = platform.CurrentUser(r).ID
	}
	if err := m.mayEdit(r, layer, subject); err != nil {
		code := 400
		if errors.Is(err, errForbidden) {
			code = 403
		}
		platform.Error(w, code, err.Error())
		return
	}
	rules, err := m.rulesOf(r.Context(), layer, subject)
	if err != nil {
		platform.Error(w, 500, "Could not read the rules")
		return
	}
	version, err := m.rulesVersion(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the rules")
		return
	}
	platform.JSON(w, 200, RuleList{Rules: rules, Version: version})
}

// RuleList is one layer's rules and the version of the tenant's rules,
// which every change must name (optimistic versioning).
type RuleList struct {
	Rules   []Rule `json:"rules"`
	Version int64  `json:"version"`
}

// rulesVersion is the tenant's rules version; 1 before any rule is saved.
func (m *Module) rulesVersion(ctx context.Context) (int64, error) {
	var v int64
	err := m.DB.QueryRow(ctx, `SELECT rules_version FROM ai_policy WHERE tenant_id=$1`, tid(ctx)).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 1, nil
	}
	return v, err
}

// errRulesChanged is a change against rules someone else changed since.
var errRulesChanged = errors.New("The rules changed since you opened them; reload and try again")

// widens refuses a non-administrator's change that would let AI do more
// for a group they belong to: an allow, or removing a deny. Denies stay
// allowed, so Manage AI holders can always narrow.
func (m *Module) widens(ctx context.Context, r *http.Request, in RulesInput) error {
	u := platform.CurrentUser(r)
	if realAdmin(r) || in.Layer != "group" {
		return nil
	}
	var member bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_group_members WHERE user_id::text=$1 AND group_id::text=$2 AND tenant_id=$3)`,
		u.ID, in.Subject, tid(ctx)).Scan(&member); err != nil {
		return err
	}
	if !member {
		return nil
	}
	current, err := m.rulesOf(ctx, in.Layer, in.Subject)
	if err != nil {
		return err
	}
	for _, d := range diff(current, in.Changes) {
		if d.Effect == "allow" || d.Before == "deny" {
			return errOwnGroup
		}
	}
	return nil
}

var errOwnGroup = errors.New("You may only narrow what AI may do for a group you belong to; an administrator can allow more")

// rulesOf lists one layer's live rules.
func (m *Module) rulesOf(ctx context.Context, layer, subject string) ([]Rule, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,layer,subject,node,capability,item_kind,item_id,effect,reason,updated_by FROM ai_rules
 WHERE tenant_id=$1 AND layer=$2 AND subject=$3 AND effect<>'inherit' ORDER BY node,capability,item_kind,item_id`, tid(ctx), layer, subject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var x Rule
		if err := rows.Scan(&x.ID, &x.Layer, &x.Subject, &x.Node, &x.Capability, &x.ItemKind, &x.ItemID, &x.Effect, &x.Reason, &x.UpdatedBy); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// RuleChange sets one capability at one node (and item) to allow, deny or
// inherit.
type RuleChange struct {
	Node       string `json:"node"`
	Capability string `json:"capability"`
	ItemKind   string `json:"itemKind,omitempty"`
	ItemID     string `json:"itemId,omitempty"`
	Effect     string `json:"effect"`
}

// RulesInput changes rules of one layer, with a reason for the audit
// trail.
type RulesInput struct {
	Layer   string       `json:"layer"`
	Subject string       `json:"subject"`
	Changes []RuleChange `json:"changes"`
	Reason  string       `json:"reason"`
	// Version is the rules version the change was made against (from the
	// rules list); a stale one is refused (409). Previews ignore it.
	Version int64 `json:"version"`
}

var itemKindPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// checkChanges validates changes for a layer.
func checkChanges(layer string, changes []RuleChange) error {
	if len(changes) == 0 {
		return errors.New("Change at least one rule")
	}
	if len(changes) > 5000 {
		return errors.New("Change at most 5,000 rules at once")
	}
	for i := range changes {
		c := &changes[i]
		if c.Capability == capSecrets {
			return errors.New("Secrets are never readable by AI; no rule can allow it")
		}
		if !slices.Contains(Capabilities, c.Capability) {
			return fmt.Errorf("Unknown capability %q", c.Capability)
		}
		if !knownNode(c.Node) {
			return fmt.Errorf("Unknown page %q", c.Node)
		}
		if c.Effect != "allow" && c.Effect != "deny" && c.Effect != "inherit" {
			return errors.New("A rule is allow, deny or inherit")
		}
		if (c.ItemKind == "") != (c.ItemID == "") {
			return errors.New("An item needs its kind and its ID")
		}
		if c.ItemKind != "" && (!itemKindPattern.MatchString(c.ItemKind) || len(c.ItemID) > 200 || strings.TrimSpace(c.ItemID) == "") {
			return errors.New("Name an item by its kind (server, container…) and ID")
		}
		if layer == "user" && c.Effect == "allow" {
			return errors.New("You can only narrow what AI may do for you: deny or inherit")
		}
	}
	return nil
}

// RuleDiff is one change a write would make, and the child nodes that keep
// rules of their own under it.
type RuleDiff struct {
	RuleChange
	Before string `json:"before"`
	// Overridden lists the nodes below with their own rule for the same
	// capability, which keep deciding for themselves.
	Overridden []string `json:"overridden"`
}

// diff compares changes with a layer's current rules.
func diff(current []Rule, changes []RuleChange) []RuleDiff {
	out := []RuleDiff{}
	for _, c := range changes {
		d := RuleDiff{RuleChange: c, Before: "inherit", Overridden: []string{}}
		for _, r := range current {
			if r.Capability != c.Capability {
				continue
			}
			if r.Node == c.Node && r.ItemKind == c.ItemKind && r.ItemID == c.ItemID {
				d.Before = r.Effect
			} else if strings.HasPrefix(r.Node, c.Node+"/") || (r.Node == c.Node && c.ItemKind == "" && r.ItemKind != "") {
				label := r.Node
				if r.ItemKind != "" {
					label += " (" + r.ItemKind + " " + r.ItemID + ")"
				}
				d.Overridden = append(d.Overridden, label+": "+r.Effect)
			}
		}
		if d.Before != c.Effect {
			out = append(out, d)
		}
	}
	return out
}

func (m *Module) decodeChanges(w http.ResponseWriter, r *http.Request) (RulesInput, bool) {
	if _, ok := m.user(w, r); !ok {
		return RulesInput{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	var in RulesInput
	if !platform.Decode(w, r, &in) {
		return in, false
	}
	if in.Layer == "user" && in.Subject == "" {
		in.Subject = platform.CurrentUser(r).ID
	}
	if err := m.mayEdit(r, in.Layer, in.Subject); err != nil {
		code := 400
		if errors.Is(err, errForbidden) {
			code = 403
		}
		platform.Error(w, code, err.Error())
		return in, false
	}
	if err := checkChanges(in.Layer, in.Changes); err != nil {
		platform.Error(w, 400, err.Error())
		return in, false
	}
	in.Reason = clip(strings.TrimSpace(in.Reason), 500)
	return in, true
}

// previewRules shows what a bulk edit would change before it is applied.
func (m *Module) previewRules(w http.ResponseWriter, r *http.Request) {
	in, ok := m.decodeChanges(w, r)
	if !ok {
		return
	}
	if err := m.widens(r.Context(), r, in); err != nil {
		// Said at review, before anyone confirms.
		m.ruleError(w, err)
		return
	}
	current, err := m.rulesOf(r.Context(), in.Layer, in.Subject)
	if err != nil {
		platform.Error(w, 500, "Could not read the rules")
		return
	}
	platform.JSON(w, 200, diff(current, in.Changes))
}

func (m *Module) putRules(w http.ResponseWriter, r *http.Request) {
	in, ok := m.decodeChanges(w, r)
	if !ok {
		return
	}
	if err := m.widens(r.Context(), r, in); err != nil {
		m.ruleError(w, err)
		return
	}
	n, err := m.writeRules(r.Context(), r, in.Version, []RulesInput{in})
	if err != nil {
		m.ruleError(w, err)
		return
	}
	platform.JSON(w, 200, map[string]any{"changed": n})
}

// ruleError answers a failed rule change.
func (m *Module) ruleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errRulesChanged):
		platform.Error(w, 409, err.Error())
	case errors.Is(err, errOwnGroup):
		platform.Error(w, 403, err.Error())
	default:
		platform.Error(w, 500, "Could not save the rules")
	}
}

// writeRules applies batches of changes in one transaction against the
// rules version the caller saw, bumps the version once (so every Core's
// engine reads them again) and audits old and new values, who and why.
func (m *Module) writeRules(ctx context.Context, r *http.Request, version int64, batches []RulesInput) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if err = ensurePolicy(ctx, tx); err != nil {
		return 0, err
	}
	// Serialize writers of one tenant's rules, and refuse stale changes.
	var current int64
	if err = tx.QueryRow(ctx, `SELECT rules_version FROM ai_policy WHERE tenant_id=$1 FOR UPDATE`, tid(ctx)).Scan(&current); err != nil {
		return 0, err
	}
	if version != current {
		return 0, errRulesChanged
	}
	total := 0
	for _, in := range batches {
		n, err := m.writeBatch(ctx, tx, r, in)
		if err != nil {
			return 0, err
		}
		total += n
	}
	if total > 0 {
		if _, err = tx.Exec(ctx, `UPDATE ai_policy SET rules_version=rules_version+1 WHERE tenant_id=$1`, tid(ctx)); err != nil {
			return 0, err
		}
	}
	return total, tx.Commit(ctx)
}

// writeBatch writes one layer's changes inside writeRules' transaction.
func (m *Module) writeBatch(ctx context.Context, tx pgx.Tx, r *http.Request, in RulesInput) (int, error) {
	u := platform.CurrentUser(r)
	current, err := rulesIn(ctx, tx, in.Layer, in.Subject)
	if err != nil {
		return 0, err
	}
	changes := diff(current, in.Changes)
	if len(changes) == 0 {
		return 0, nil
	}
	type change struct {
		Node       string `json:"node"`
		Capability string `json:"capability"`
		Item       string `json:"item,omitempty"`
		Before     string `json:"before"`
		After      string `json:"after"`
	}
	logged := []change{}
	for _, c := range changes {
		if _, err = tx.Exec(ctx, `INSERT INTO ai_rules(id,tenant_id,layer,subject,node,capability,item_kind,item_id,effect,reason,updated_by) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 ON CONFLICT(tenant_id,layer,subject,node,capability,item_kind,item_id) DO UPDATE SET effect=EXCLUDED.effect,reason=EXCLUDED.reason,updated_by=EXCLUDED.updated_by,updated_at=now()`,
			newID(), tid(ctx), in.Layer, in.Subject, c.Node, c.Capability, c.ItemKind, c.ItemID, c.Effect, in.Reason, u.Username); err != nil {
			return 0, err
		}
		item := ""
		if c.ItemKind != "" {
			item = c.ItemKind + ":" + c.ItemID
		}
		if len(logged) < 500 {
			logged = append(logged, change{c.Node, c.Capability, item, c.Before, c.Effect})
		}
	}
	resource := "ai/permissions/" + in.Layer
	if in.Subject != "" {
		resource += "/" + in.Subject
	}
	if err = platform.AuditTx(ctx, tx, r, "ai.permissions.update", resource, "success", nil,
		map[string]any{"layer": in.Layer, "subject": in.Subject, "reason": in.Reason, "changes": logged, "count": len(changes)}); err != nil {
		return 0, err
	}
	return len(changes), nil
}

func rulesIn(ctx context.Context, tx pgx.Tx, layer, subject string) ([]Rule, error) {
	rows, err := tx.Query(ctx, `SELECT id::text,layer,subject,node,capability,item_kind,item_id,effect FROM ai_rules WHERE tenant_id=$1 AND layer=$2 AND subject=$3`, tid(ctx), layer, subject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var x Rule
		if err := rows.Scan(&x.ID, &x.Layer, &x.Subject, &x.Node, &x.Capability, &x.ItemKind, &x.ItemID, &x.Effect); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// PresetInput applies a preset to nodes of one layer.
type PresetInput struct {
	Layer   string `json:"layer"`
	Subject string `json:"subject"`
	Preset  string `json:"preset"`
	// Nodes are categories or pages; empty is every category.
	Nodes  []string `json:"nodes"`
	Apply  bool     `json:"apply"`
	Reason string   `json:"reason"`
	// Version is the rules version, required to apply (409 when stale).
	Version int64 `json:"version"`
}

// presetChanges are the changes a preset makes on nodes.
func presetChanges(p Preset, nodes []string) []RuleChange {
	out := []RuleChange{}
	for _, n := range nodes {
		for _, c := range Capabilities {
			effect := "inherit"
			if slices.Contains(p.Capabilities, c) {
				effect = "allow"
			}
			out = append(out, RuleChange{Node: n, Capability: c, Effect: effect})
		}
	}
	return out
}

func (m *Module) applyPreset(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.user(w, r); !ok {
		return
	}
	var in PresetInput
	if !platform.Decode(w, r, &in) {
		return
	}
	i := slices.IndexFunc(Presets, func(p Preset) bool { return p.ID == in.Preset })
	if i < 0 {
		platform.Error(w, 400, "Choose a preset: off, explain, read, troubleshoot or operator")
		return
	}
	if in.Layer == "user" {
		platform.Error(w, 400, "Presets are for the instance and groups; narrow your own with deny rules")
		return
	}
	if err := m.mayEdit(r, in.Layer, in.Subject); err != nil {
		code := 400
		if errors.Is(err, errForbidden) {
			code = 403
		}
		platform.Error(w, code, err.Error())
		return
	}
	nodes := in.Nodes
	if len(nodes) == 0 {
		for _, c := range categories {
			nodes = append(nodes, c.Key)
		}
	}
	changes := presetChanges(Presets[i], nodes)
	if err := checkChanges(in.Layer, changes); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !in.Apply {
		current, err := m.rulesOf(r.Context(), in.Layer, in.Subject)
		if err != nil {
			platform.Error(w, 500, "Could not read the rules")
			return
		}
		platform.JSON(w, 200, map[string]any{"changes": diff(current, changes), "applied": false})
		return
	}
	reason := clip(strings.TrimSpace(in.Reason), 400)
	if reason == "" {
		reason = "Preset " + Presets[i].Title
	}
	batch := RulesInput{Layer: in.Layer, Subject: in.Subject, Changes: changes, Reason: reason}
	if err := m.widens(r.Context(), r, batch); err != nil {
		m.ruleError(w, err)
		return
	}
	n, err := m.writeRules(r.Context(), r, in.Version, []RulesInput{batch})
	if err != nil {
		m.ruleError(w, err)
		return
	}
	platform.JSON(w, 200, map[string]any{"changed": n, "applied": true})
}

// Effective is the decisions for one person on one node, every capability.
type Effective struct {
	UserID    string              `json:"userId"`
	Username  string              `json:"username"`
	Node      string              `json:"node"`
	Decisions map[string]Decision `json:"decisions"`
	// Summary is the one line pages show ("Can read, cannot change here").
	Summary string `json:"summary"`
}

func summary(d map[string]Decision) string {
	read := d["read.state"].Allowed || d["read.config"].Allowed || d["read.metrics"].Allowed
	change := d["propose"].Allowed || d["act"].Allowed
	switch {
	case !d["available"].Allowed:
		return "AI is not available here"
	case read && change:
		return "Can read and propose changes here"
	case read:
		return "Can read, cannot change here"
	case d["explain"].Allowed:
		return "Can explain, cannot read data here"
	}
	return "Available, but cannot read or change anything here"
}

// effective answers "what may AI do here for this person": for anyone
// themselves; for another person (test as user) administrators and Manage
// AI holders only.
func (m *Module) effective(w http.ResponseWriter, r *http.Request) {
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	who := q.Get("userId")
	if who == "" {
		who = u.ID
	}
	manager := m.manager(r)
	if who != u.ID && !manager {
		platform.Error(w, 403, "Only administrators and Manage AI holders test as another person")
		return
	}
	var username string
	if m.DB.QueryRow(r.Context(), `SELECT username FROM users WHERE id::text=$1`, who).Scan(&username) != nil {
		platform.Error(w, 404, "Person not found")
		return
	}
	node := q.Get("node")
	out := Effective{UserID: who, Username: username, Node: node, Decisions: map[string]Decision{}}
	caps := Capabilities
	if c := q.Get("capability"); c != "" {
		caps = []string{c}
	}
	for _, c := range caps {
		d := m.Decide(r.Context(), Question{UserID: who, Node: node, Capability: c, ItemKind: q.Get("itemKind"), ItemID: q.Get("itemId"), Tier: q.Get("tier")})
		if !manager {
			// People see why, not who wrote the rule or their reason.
			d = withoutAuthor(d)
		}
		out.Decisions[c] = d
	}
	if len(caps) == len(Capabilities) {
		out.Summary = summary(out.Decisions)
	}
	platform.JSON(w, 200, out)
}

// withoutAuthor drops who wrote a decision's rule and why.
func withoutAuthor(d Decision) Decision {
	if d.Rule != nil {
		r := *d.Rule
		r.UpdatedBy, r.Reason = "", ""
		d.Rule = &r
	}
	return d
}

// Definition is the rules as a portable definition, for export, import
// and keeping in Git.
type Definition struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Rules   []Rule `json:"rules"`
}

func (m *Module) exportRules(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT r.layer,r.subject,COALESCE(g.name,''),r.node,r.capability,r.item_kind,r.item_id,r.effect,r.reason FROM ai_rules r
 LEFT JOIN iam_groups g ON r.layer='group' AND g.id::text=r.subject
 WHERE r.tenant_id=$1 AND r.effect<>'inherit' AND r.layer IN ('instance','group') ORDER BY r.layer,g.name,r.node,r.capability`, tid(r.Context()))
	if err != nil {
		platform.Error(w, 500, "Could not read the rules")
		return
	}
	defer rows.Close()
	def := Definition{Kind: "AIPermissions", Version: 1, Rules: []Rule{}}
	for rows.Next() {
		var x Rule
		if rows.Scan(&x.Layer, &x.Subject, &x.SubjectName, &x.Node, &x.Capability, &x.ItemKind, &x.ItemID, &x.Effect, &x.Reason) == nil {
			def.Rules = append(def.Rules, x)
		}
	}
	platform.JSON(w, 200, def)
}

// ImportInput brings rules in from a definition. Groups are matched by
// name, then ID. Replace sets every rule of the instance and the named
// groups that the definition leaves out back to inherit.
type ImportInput struct {
	Definition Definition `json:"definition"`
	Replace    bool       `json:"replace"`
	Reason     string     `json:"reason"`
	// Version is the rules version (409 when stale); the whole import is
	// one transaction.
	Version int64 `json:"version"`
}

func (m *Module) importRules(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Definition.Kind != "AIPermissions" || in.Definition.Version != 1 {
		platform.Error(w, 400, "This is not an AI permissions definition (kind AIPermissions, version 1)")
		return
	}
	ctx := r.Context()
	groups := m.groups(ctx)
	bySubject := map[string][]RuleChange{}
	for _, x := range in.Definition.Rules {
		subject := ""
		switch x.Layer {
		case "instance":
		case "group":
			i := slices.IndexFunc(groups, func(g GroupInfo) bool { return x.SubjectName != "" && strings.EqualFold(g.Name, x.SubjectName) })
			if i < 0 {
				i = slices.IndexFunc(groups, func(g GroupInfo) bool { return g.ID == x.Subject })
			}
			if i < 0 {
				platform.Error(w, 400, fmt.Sprintf("The definition names a group that does not exist here: %s", orName(x.SubjectName, x.Subject)))
				return
			}
			subject = groups[i].ID
		default:
			platform.Error(w, 400, "A definition holds instance and group rules only")
			return
		}
		key := x.Layer + "\x00" + subject
		bySubject[key] = append(bySubject[key], RuleChange{Node: x.Node, Capability: x.Capability, ItemKind: x.ItemKind, ItemID: x.ItemID, Effect: x.Effect})
	}
	batches := []RulesInput{}
	for key, changes := range bySubject {
		layer, subject, _ := strings.Cut(key, "\x00")
		if err := checkChanges(layer, changes); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if in.Replace {
			current, err := m.rulesOf(ctx, layer, subject)
			if err != nil {
				platform.Error(w, 500, "Could not read the rules")
				return
			}
			for _, c := range current {
				if !slices.ContainsFunc(changes, func(x RuleChange) bool {
					return x.Node == c.Node && x.Capability == c.Capability && x.ItemKind == c.ItemKind && x.ItemID == c.ItemID
				}) {
					changes = append(changes, RuleChange{Node: c.Node, Capability: c.Capability, ItemKind: c.ItemKind, ItemID: c.ItemID, Effect: "inherit"})
				}
			}
		}
		batches = append(batches, RulesInput{Layer: layer, Subject: subject, Changes: changes, Reason: orName(clip(in.Reason, 400), "Imported definition")})
	}
	total, err := m.writeRules(ctx, r, in.Version, batches)
	if err != nil {
		m.ruleError(w, err)
		return
	}
	platform.JSON(w, 200, map[string]any{"changed": total})
}

func orName(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
