package work

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Permissions are what a person may do in a project. Browse is needed for
// everything else: without it the project and its issues do not exist for
// them.
var Permissions = []string{"browse", "create",
	"edit", "edit_fields", "schedule", "link", "attach", "log_work",
	"assign", "transition",
	"comment", "add_comments", "edit_own_comments", "delete_own_comments",
	"delete", "watchers", "sprints",
	"edit_all_comments", "delete_all_comments", "delete_all_files", "edit_all_work", "change_reporter", "components", "versions", "boards", "forms",
	"administer"}

// permissionParts are the narrower permissions a wide one includes. The wide
// ones came first and still mean all they did, so a rule that names them
// gives what it always gave; a rule can also give a part alone. Administer
// includes every permission.
var permissionParts = map[string][]string{
	"edit":    {"edit_fields", "schedule", "link", "attach", "log_work"},
	"comment": {"add_comments", "edit_own_comments", "delete_own_comments"},
}

// onIssues are the permissions a rule for an issue's reporter or assignee
// can give: those about the one issue. Seeing the project needs another
// rule.
var onIssues = []string{"edit", "edit_fields", "schedule", "link", "attach", "log_work", "assign", "transition",
	"comment", "add_comments", "edit_own_comments", "delete_own_comments", "delete", "watchers", "edit_all_comments", "delete_all_comments", "delete_all_files", "edit_all_work", "change_reporter"}

func knownPermission(p string) bool { return slices.Contains(Permissions, p) }

// Viewer is the person whose rights are decided.
type Viewer struct {
	UserID string
	Name   string
	// Admin is an instance administrator, who administers every project of
	// the tenant.
	Admin  bool
	Role   string
	Groups map[string]bool
	// Limited is an account confined to its own surface (a customer, a
	// Share User or a guest): it holds no project rights, only what the
	// service desk portal gives it.
	Limited bool
	// levels are the security levels that let the person in (sees).
	levels []string
}

// Rule is one entry of a project's rights: a principal (everyone signed
// in, a group, a person or a project role: Applies To) and the permissions
// it grants, or a deny, which removes every permission. A rule for the
// reporter or the assignee applies to them on their own issues (OnIssue).
type Rule struct {
	ID            string   `json:"id"`
	PrincipalKind string   `json:"principalKind"`
	PrincipalID   string   `json:"principalId"`
	PrincipalName string   `json:"principalName"`
	Permissions   []string `json:"permissions"`
	Deny          bool     `json:"deny"`
	// members hold a role in the project, for a role's rule.
	members []RoleMember
}

func (r Rule) matches(v Viewer) bool {
	switch r.PrincipalKind {
	case "everyone":
		return v.UserID != ""
	case "group":
		return v.Groups[r.PrincipalID]
	case "user":
		return r.PrincipalID != "" && r.PrincipalID == v.UserID
	case "role":
		return slices.ContainsFunc(r.members, func(x RoleMember) bool { return x.includes(v) })
	}
	return false
}

// Can is a set of permissions.
type Can map[string]bool

// List is the set in Permissions order, for answers.
func (c Can) List() []string {
	out := []string{}
	for _, p := range Permissions {
		if c[p] {
			out = append(out, p)
		}
	}
	return out
}

// Evaluate decides a person's permissions in a project:
//
//  1. Nobody signed in has none.
//  2. Instance administrators and the project's lead hold every one.
//  3. A deny that matches the person removes every one.
//  4. Otherwise the union of every matching rule's permissions; any
//     permission without browse is none (browse comes first).
func Evaluate(v Viewer, leadID string, rules []Rule) Can {
	can := Can{}
	if v.UserID == "" || v.Limited {
		return can
	}
	if v.Admin || (leadID != "" && leadID == v.UserID) {
		for _, p := range Permissions {
			can[p] = true
		}
		return can
	}
	for _, r := range rules {
		if !r.matches(v) {
			continue
		}
		if r.Deny {
			return Can{}
		}
		for _, p := range r.Permissions {
			can[p] = true
		}
	}
	if !can["browse"] {
		return Can{}
	}
	if can["administer"] {
		for _, p := range Permissions {
			can[p] = true
		}
	}
	can.fill()
	return can
}

// fill adds the parts of the wide permissions the set holds.
func (c Can) fill() {
	for wide, parts := range permissionParts {
		if c[wide] {
			for _, p := range parts {
				c[p] = true
			}
		}
	}
}

// onIssue says whether a rule is about people's own issues.
func onIssue(kind string) bool { return kind == "reporter" || kind == "assignee" }

// OnIssue adds to a person's permissions in a project what its rules give
// the reporter and the assignee of an issue. It gives nothing to someone who
// may not browse the project.
func (c Can) OnIssue(v Viewer, rules []Rule, reporterID, assigneeID string) Can {
	if !c["browse"] || v.UserID == "" || v.Limited {
		return c
	}
	out := c
	for _, r := range rules {
		if r.PrincipalKind == "reporter" && reporterID == v.UserID || r.PrincipalKind == "assignee" && assigneeID == v.UserID {
			if len(out) == len(c) {
				out = maps.Clone(c)
			}
			for _, p := range r.Permissions {
				if slices.Contains(onIssues, p) {
					out[p] = true
				}
			}
			out.fill()
		}
	}
	return out
}

// viewer loads the caller's groups.
func (m *Module) viewer(r *http.Request) Viewer {
	return m.viewerOf(r.Context(), platform.CurrentUser(r))
}

func (m *Module) viewerOf(ctx context.Context, u platform.User) Viewer {
	v := Viewer{UserID: u.ID, Name: u.Username, Admin: u.Role == "admin", Role: u.Role, Groups: map[string]bool{}}
	if a := platform.Automation(ctx); a != "" {
		// History and comments name the automation next to the person.
		v.Name += " via " + a
	}
	if u.ID == "" {
		return v
	}
	var kind string
	if m.DB.QueryRow(ctx, `SELECT COALESCE(to_jsonb(u)->>'kind','person') FROM users u WHERE u.id::text=$1`, u.ID).Scan(&kind) != nil || kind == "customer" || kind == "share" || kind == "guest" {
		v.Limited, v.Admin = true, false
		return v
	}
	rows, err := m.DB.Query(ctx, `SELECT group_id::text FROM iam_group_members WHERE tenant_id=$1 AND user_id::text=$2`, tenantOf(ctx), u.ID)
	if err != nil {
		return v
	}
	defer rows.Close()
	for rows.Next() {
		var g string
		if rows.Scan(&g) == nil {
			v.Groups[g] = true
		}
	}
	rows.Close()
	if !v.Admin {
		v.levels = m.levelsOf(ctx, v)
	}
	return v
}

// projectRow is a project with the rights that decide access to it.
type projectRow struct {
	Project
	rules []Rule
}

const projectColumns = `p.id::text,p.key,p.name,p.description,p.template,p.category,p.icon,p.lead_id,p.lead_name,
 COALESCE((SELECT array_agg(x::text) FROM unnest(p.issue_type_ids) x),'{}'),p.version,p.created_at,p.updated_at,p.archived_at,COALESCE(p.desk->>'enabled'='true',false),p.free_moves,p.view,p.workspaces`

func scanProject(row pgx.Row) (projectRow, error) {
	var p projectRow
	err := row.Scan(&p.ID, &p.Key, &p.Name, &p.Description, &p.Template, &p.Category, &p.Icon, &p.LeadID, &p.LeadName,
		&p.IssueTypeIDs, &p.Version, &p.CreatedAt, &p.UpdatedAt, &p.ArchivedAt, &p.Desk, &p.FreeMoves, &p.View, &p.Workspaces)
	p.View, p.TemplateName = cmp.Or(p.View, firstView(p.Template)), templateName(p.Template)
	return p, err
}

// projects loads every project of the tenant with its rules.
func (m *Module) projects(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]projectRow, error) {
	t := tenantOf(ctx)
	rows, err := q.Query(ctx, `SELECT `+projectColumns+` FROM work_projects p WHERE p.tenant_id=$1 ORDER BY p.name`, t)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (projectRow, error) { return scanProject(row) })
	if err != nil {
		return nil, err
	}
	rules, err := m.rules(ctx, q, "")
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].rules = rules[list[i].ID]
	}
	return list, nil
}

// rules loads the rules of one project, or of every project.
func (m *Module) rules(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, projectID string) (map[string][]Rule, error) {
	rows, err := q.Query(ctx, `SELECT project_id::text,id::text,principal_kind,principal_id,principal_name,permissions,deny
 FROM work_project_rules WHERE tenant_id=$1 AND ($2='' OR project_id::text=$2) ORDER BY principal_kind,principal_name,id`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, roles := map[string][]Rule{}, false
	for rows.Next() {
		var pid string
		var r Rule
		if err := rows.Scan(&pid, &r.ID, &r.PrincipalKind, &r.PrincipalID, &r.PrincipalName, &r.Permissions, &r.Deny); err != nil {
			return nil, err
		}
		out[pid] = append(out[pid], r)
		roles = roles || r.PrincipalKind == "role"
	}
	if err := rows.Err(); err != nil || !roles {
		return out, err
	}
	members, err := m.roleMembers(ctx, q, projectID)
	if err != nil {
		return nil, err
	}
	for pid, list := range out {
		for i, r := range list {
			if r.PrincipalKind == "role" {
				list[i].members = members[pid][r.PrincipalID]
			}
		}
	}
	return out, nil
}

// project loads one project by ID or key and decides the caller's
// permissions; a project they may not browse is not found.
func (m *Module) project(ctx context.Context, v Viewer, ref string) (projectRow, Can, error) {
	t := tenantOf(ctx)
	ref = strings.TrimSpace(ref)
	var p projectRow
	var err error
	switch {
	case uuidPattern.MatchString(ref):
		p, err = scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+` FROM work_projects p WHERE p.tenant_id=$1 AND p.id=$2`, t, ref))
	case projectKeyPat.MatchString(strings.ToUpper(ref)):
		p, err = scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+` FROM work_projects p WHERE p.tenant_id=$1 AND p.key=$2`, t, strings.ToUpper(ref)))
	default:
		return p, nil, errNotFound
	}
	if err != nil {
		return p, nil, errNotFound
	}
	rules, err := m.rules(ctx, m.DB, p.ID)
	if err != nil {
		return p, nil, err
	}
	p.rules = rules[p.ID]
	can := Evaluate(v, p.LeadID, p.rules)
	if !can["browse"] {
		return p, nil, errNotFound
	}
	return p, can, nil
}

// browsable lists the projects the caller may browse, with their
// permissions; queries over issues name these projects, so issues of other
// projects are never read for them.
func (m *Module) browsable(ctx context.Context, v Viewer) (map[string]Can, []projectRow, error) {
	list, err := m.projects(ctx, m.DB)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]Can{}
	var seen []projectRow
	for _, p := range list {
		if can := Evaluate(v, p.LeadID, p.rules); can["browse"] {
			out[p.ID] = can
			seen = append(seen, p)
		}
	}
	return out, seen, nil
}

// fingerprint names a set of rules, so a change made from a stale copy is
// refused rather than overwriting someone else's.
func fingerprint(rules []Rule) string {
	keys := make([]string, 0, len(rules))
	for _, r := range rules {
		perms := slices.Clone(r.Permissions)
		sort.Strings(perms)
		keys = append(keys, r.PrincipalKind+"\x00"+r.PrincipalID+"\x00"+strings.Join(perms, ",")+"\x00"+boolString(r.Deny))
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:8])
}

func boolString(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// mayCreateProjects says whether a person's role may create projects.
func mayCreateProjects(v Viewer, createRole string) bool {
	return v.Admin || roleRank(v.Role) >= roleRank(createRole)
}

func roleRank(role string) int {
	switch role {
	case "admin":
		return 3
	case "operator":
		return 2
	case "viewer":
		return 1
	}
	return 0
}
