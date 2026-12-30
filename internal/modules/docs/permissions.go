package docs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// RuleInput is one rule to set.
type RuleInput struct {
	PrincipalKind string `json:"principalKind"`
	PrincipalID   string `json:"principalId"`
	Access        string `json:"access"`
}

// RulesInput replaces the rules of a space or a page. fingerprint is the
// one the rules were read with: when someone changed them since, nothing
// is saved.
type RulesInput struct {
	Rules       []RuleInput `json:"rules"`
	Fingerprint string      `json:"fingerprint"`
}

// RuleView is a rule as the editor shows it.
type RuleView struct {
	Rule
	// From names where an inherited rule is set: "space" or a page title.
	From      string `json:"from,omitempty"`
	FromPath  string `json:"fromPath,omitempty"`
	Inherited bool   `json:"inherited"`
}

// Rules are the rules set on a space or a page and those it inherits.
type Rules struct {
	Rules       []RuleView `json:"rules"`
	Inherited   []RuleView `json:"inherited"`
	Visibility  string     `json:"visibility"`
	OwnerName   string     `json:"ownerName"`
	Fingerprint string     `json:"fingerprint"`
}

// fingerprint identifies a set of rules, to refuse a change made from an
// older copy of them.
func fingerprint(rules []Rule) string {
	parts := make([]string, 0, len(rules))
	for _, r := range rules {
		parts = append(parts, r.PrincipalKind+":"+r.PrincipalID+":"+r.Access)
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// rulesOn are the rules set exactly on a page ("" for the space).
func (w *world) rulesOn(page string) []Rule {
	return append([]Rule{}, w.byPage[page]...)
}

func (w *world) describe(page string) Rules {
	out := Rules{Rules: []RuleView{}, Inherited: []RuleView{}, Visibility: w.space.Visibility, OwnerName: w.space.OwnerName}
	own := w.rulesOn(page)
	for _, r := range own {
		out.Rules = append(out.Rules, RuleView{Rule: r})
	}
	out.Fingerprint = fingerprint(own)
	if page == "" {
		return out
	}
	for _, r := range w.rulesOn("") {
		out.Inherited = append(out.Inherited, RuleView{Rule: r, From: "space", Inherited: true})
	}
	chain := w.chain(page)
	for _, id := range chain[:len(chain)-1] {
		for _, r := range w.rulesOn(id) {
			from := "a page above"
			path := ""
			if w.level(id) >= View {
				from, path = w.nodes[id].Title, w.shownPath(id)
			}
			out.Inherited = append(out.Inherited, RuleView{Rule: r, From: from, FromPath: path, Inherited: true})
		}
	}
	return out
}

func (m *Module) spacePermissions(w http.ResponseWriter, r *http.Request) {
	wd, err := m.loadWorld(r.Context(), m.viewer(r), r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	if wd.spaceLevel() < Admin {
		platform.Error(w, 403, "Only the space's administrators see its rights")
		return
	}
	platform.JSON(w, 200, wd.describe(""))
}

func (m *Module) pagePermissions(w http.ResponseWriter, r *http.Request) {
	wd, p, err := m.pageWorld(r.Context(), m.viewer(r), r.PathValue("id"), Admin)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.JSON(w, 200, wd.describe(p.ID))
}

func (m *Module) putSpacePermissions(w http.ResponseWriter, r *http.Request) {
	wd, err := m.loadWorld(r.Context(), m.viewer(r), r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	if wd.spaceLevel() < Admin {
		platform.Error(w, 403, "Only the space's administrators change its rights")
		return
	}
	m.replaceRules(w, r, wd, "")
}

func (m *Module) putPagePermissions(w http.ResponseWriter, r *http.Request) {
	wd, p, err := m.pageWorld(r.Context(), m.viewer(r), r.PathValue("id"), Admin)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash; restore it first")
		return
	}
	m.replaceRules(w, r, wd, p.ID)
}

// principalName checks that a rule's principal exists and returns its
// name, kept with the rule so the list reads well after renames.
func (m *Module) principalName(ctx context.Context, kind, id string) (string, error) {
	var name string
	switch kind {
	case "everyone":
		if id != "" {
			return "", refuse(400, "Everyone takes no principalId")
		}
		return "Everyone", nil
	case "group":
		if !uuidPattern.MatchString(id) {
			return "", refuse(400, "Choose a group")
		}
		if err := m.DB.QueryRow(ctx, `SELECT name FROM `+groups+` WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&name); err != nil {
			return "", refuse(400, "No such group")
		}
	case "user":
		if !uuidPattern.MatchString(id) {
			return "", refuse(400, "Choose a person")
		}
		if err := m.DB.QueryRow(ctx, `SELECT username FROM users u WHERE id::text=$2 AND `+memberOf, tenantOf(ctx), id).Scan(&name); err != nil {
			return "", refuse(400, "No such person")
		}
	default:
		return "", refuse(400, "principalKind is everyone, group or user")
	}
	return name, nil
}

func (m *Module) replaceRules(w http.ResponseWriter, r *http.Request, wd *world, page string) {
	ctx := r.Context()
	var in RulesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Fingerprint != fingerprint(wd.rulesOn(page)) {
		platform.Error(w, 409, "Someone else changed these rights; reload and try again")
		return
	}
	if len(in.Rules) > 200 {
		platform.Error(w, 400, "Set at most 200 rules here")
		return
	}
	seen := map[string]bool{}
	names := make([]string, len(in.Rules))
	for i, rule := range in.Rules {
		if levelOf(rule.Access) == None && rule.Access != "deny" {
			platform.Error(w, 400, "access is view, edit, admin or deny")
			return
		}
		key := rule.PrincipalKind + ":" + rule.PrincipalID
		if seen[key] {
			platform.Error(w, 400, "Give each group or person one rule here")
			return
		}
		seen[key] = true
		name, err := m.principalName(ctx, rule.PrincipalKind, rule.PrincipalID)
		if err != nil {
			fail(w, err, "Rule")
			return
		}
		names[i] = name
	}
	t := tenantOf(ctx)
	u := platform.CurrentUser(r)
	var pageArg any
	if page != "" {
		pageArg = page
	}
	changed := map[string]any{"page": page, "before": wd.rulesOn(page), "after": in.Rules}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// Rights rows are settings, not documents: replaced, with the old
		// and new sets in the audit trail.
		if _, err := tx.Exec(ctx, `DELETE FROM docs_permissions WHERE tenant_id=$1 AND space_id=$2 AND page_id IS NOT DISTINCT FROM $3::uuid`, t, wd.space.ID, pageArg); err != nil {
			return err
		}
		for i, rule := range in.Rules {
			if _, err := tx.Exec(ctx, `INSERT INTO docs_permissions(id,tenant_id,space_id,page_id,principal_kind,principal_id,principal_name,access,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				platform.ID(), t, wd.space.ID, pageArg, rule.PrincipalKind, rule.PrincipalID, names[i], rule.Access, u.Username); err != nil {
				return err
			}
		}
		if t != int64(tenant.Platform) {
			return nil
		}
		return platform.WriteAudit(ctx, tx, platform.Entry(r, "docs.permissions.update", wd.space.ID, "success", changed))
	})
	if err != nil {
		fail(w, err, "Rights")
		return
	}
	if t != int64(tenant.Platform) {
		m.audit(r, "docs.permissions.update", wd.space.ID, changed)
	}
	nw, err := m.loadWorld(ctx, wd.v, wd.space.ID, false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	platform.JSON(w, 200, nw.describe(page))
}
