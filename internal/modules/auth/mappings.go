package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Role mappings grant access from what a provider reports: the instance
// role, and automation workspace roles. A rule matches a group by its
// exact, stable identifier (never a name that resembles a role), and may
// add bounded claim conditions. Deny rules win over every allow rule.
// Users keep a role source: manual (set by an administrator), default (the
// viewer role new accounts start with) or provider:<id>; workspace
// memberships a mapping created are recorded in auth_grants. Mappings
// change only what they own, never lower a manual grant, never grant
// administrator without explicit confirmation and a second administrator's
// approval, and never exceed the provider's ceiling.
const identitySchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS role_source text NOT NULL DEFAULT 'manual';
UPDATE users SET role_source='plugin:wemanageit.pangolin:'||substr(role_source,10) WHERE role_source LIKE 'pangolin:%';
ALTER TABLE auth_identities ADD COLUMN IF NOT EXISTS groups text[] NOT NULL DEFAULT '{}';
ALTER TABLE auth_identities ADD COLUMN IF NOT EXISTS groups_at timestamptz;
ALTER TABLE auth_identities ADD COLUMN IF NOT EXISTS last_login timestamptz;
CREATE TABLE IF NOT EXISTS auth_role_mappings(id uuid PRIMARY KEY,provider_id uuid NOT NULL REFERENCES auth_providers(id) ON DELETE CASCADE,group_id text NOT NULL,
 role text NOT NULL CHECK(role IN ('admin','operator','viewer')),allow_admin boolean NOT NULL DEFAULT false,note text NOT NULL DEFAULT '',
 created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(provider_id,group_id),CHECK(role<>'admin' OR allow_admin));
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS id uuid NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS last_seen timestamptz NOT NULL DEFAULT now();
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS user_agent text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS address text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS method text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS sessions_id ON sessions(id);
ALTER TABLE auth_role_mappings ADD COLUMN IF NOT EXISTS target text NOT NULL DEFAULT 'instance';
ALTER TABLE auth_role_mappings ADD COLUMN IF NOT EXISTS effect text NOT NULL DEFAULT 'allow';
ALTER TABLE auth_role_mappings ADD COLUMN IF NOT EXISTS conditions jsonb NOT NULL DEFAULT '[]';
ALTER TABLE auth_role_mappings ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active';
ALTER TABLE auth_role_mappings ADD COLUMN IF NOT EXISTS approved_by text NOT NULL DEFAULT '';
ALTER TABLE auth_role_mappings DROP CONSTRAINT IF EXISTS auth_role_mappings_provider_id_group_id_key;
ALTER TABLE auth_role_mappings DROP CONSTRAINT IF EXISTS auth_role_mappings_check;
ALTER TABLE auth_role_mappings DROP CONSTRAINT IF EXISTS auth_role_mappings_admin;
ALTER TABLE auth_role_mappings ADD CONSTRAINT auth_role_mappings_admin CHECK(target<>'instance' OR role<>'admin' OR allow_admin);
CREATE UNIQUE INDEX IF NOT EXISTS auth_role_mappings_rule ON auth_role_mappings(provider_id,group_id,target,effect,md5(conditions::text));
CREATE TABLE IF NOT EXISTS auth_grants(user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,provider_id uuid NOT NULL REFERENCES auth_providers(id) ON DELETE CASCADE,
 workspace_id uuid NOT NULL,role text NOT NULL,granted_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(user_id,workspace_id));
CREATE TABLE IF NOT EXISTS auth_mapping_versions(id bigserial PRIMARY KEY,provider_id uuid NOT NULL REFERENCES auth_providers(id) ON DELETE CASCADE,
 rules jsonb NOT NULL,reason text NOT NULL,actor text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
`

// RoleMapping grants a role (or, with effect deny, refuses access) to
// subjects whose group and claims match.
type RoleMapping struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerId"`
	Provider   string `json:"provider"`
	Group      string `json:"group"`
	// Target is "instance", "workspace:<id>" or "group:<id>" (membership
	// of an instance group, which may carry an instance role).
	Target     string      `json:"target"`
	TargetName string      `json:"targetName"`
	Effect     string      `json:"effect"`
	Conditions []Condition `json:"conditions"`
	Role       string      `json:"role"`
	AllowAdmin bool        `json:"allowAdmin"`
	Note       string      `json:"note"`
	// Status is active, or pending until a second administrator approves
	// a rule that grants administrator.
	Status     string    `json:"status"`
	ApprovedBy string    `json:"approvedBy"`
	CreatedBy  string    `json:"createdBy"`
	CreatedAt  time.Time `json:"createdAt"`
}

// Condition is a bounded, declarative test of one claim: equals (a single
// value is one of Values), contains (a list holds one of Values) or
// present. There is no executable mapping code.
type Condition struct {
	Claim  string   `json:"claim"`
	Op     string   `json:"op"`
	Values []string `json:"values"`
}

// Subject is what a provider reported about someone: groups (complete or
// not) and, for OIDC, the verified claims.
type Subject struct {
	Groups   []string
	Claims   map[string]any
	Complete bool
}

// Evaluation is what a provider's rules give a subject.
type Evaluation struct {
	Matched []RoleMapping `json:"matched"`
	// Role is the highest instance role the matched allow rules grant,
	// within the ceiling; empty when none match or a deny rule matches.
	Role string `json:"role"`
	// Workspaces maps workspace IDs to the role granted there.
	Workspaces map[string]string `json:"workspaces"`
	// Groups are the instance groups the subject joins.
	Groups map[string]bool `json:"groups"`
	Denied bool            `json:"denied"`
	// Capped is set when the ceiling lowered a grant.
	Capped bool `json:"capped"`
	// Problems lists conditions that could not be evaluated, such as a
	// claim of the wrong type.
	Problems []string `json:"problems"`
}

// Evaluate matches groups against a provider's rules exactly.
func Evaluate(rules []RoleMapping, providerID string, groups []string) Evaluation {
	return EvaluateSubject(rules, providerID, Subject{Groups: groups, Complete: true}, "")
}

// EvaluateSubject applies a provider's active rules. Precedence is fixed:
// any matching deny rule wins; otherwise each target gets the highest
// role its matching allow rules grant, capped at the ceiling.
func EvaluateSubject(rules []RoleMapping, providerID string, s Subject, ceiling string) Evaluation {
	ev := Evaluation{Matched: []RoleMapping{}, Workspaces: map[string]string{}, Groups: map[string]bool{}, Problems: []string{}}
	for _, rule := range rules {
		if rule.ProviderID != providerID || rule.Status == "pending" {
			continue
		}
		if rule.Group != "" && !slices.Contains(s.Groups, rule.Group) {
			continue
		}
		ok, problem := matchConditions(rule.Conditions, s.Claims)
		if problem != "" {
			ev.Problems = append(ev.Problems, problem)
		}
		if !ok {
			continue
		}
		if rule.Effect == "deny" {
			ev.Denied = true
			ev.Matched = append(ev.Matched, rule)
			continue
		}
		role := rule.Role
		if rule.Target == "" || rule.Target == "instance" {
			if role == "admin" && !rule.AllowAdmin {
				continue
			}
			if ceiling != "" && roleRank(role) > roleRank(ceiling) {
				role, ev.Capped = ceiling, true
			}
			ev.Matched = append(ev.Matched, rule)
			if roleRank(role) > roleRank(ev.Role) {
				ev.Role = role
			}
			continue
		}
		if group, ok := strings.CutPrefix(rule.Target, "group:"); ok {
			ev.Matched = append(ev.Matched, rule)
			ev.Groups[group] = true
			continue
		}
		ws := strings.TrimPrefix(rule.Target, "workspace:")
		ev.Matched = append(ev.Matched, rule)
		if workspaceRank(role) > workspaceRank(ev.Workspaces[ws]) {
			ev.Workspaces[ws] = role
		}
	}
	if ev.Denied {
		ev.Role, ev.Workspaces, ev.Groups = "", map[string]string{}, map[string]bool{}
	}
	return ev
}

func workspaceRank(role string) int {
	switch role {
	case "admin":
		return 4
	case "developer":
		return 3
	case "operator":
		return 2
	case "viewer":
		return 1
	}
	return 0
}

// matchConditions reports whether every condition holds; a claim of the
// wrong type fails the rule and is reported, never coerced.
func matchConditions(conds []Condition, claims map[string]any) (bool, string) {
	for _, c := range conds {
		v := claimValue(claims, c.Claim)
		switch c.Op {
		case "present":
			if v == nil {
				return false, ""
			}
		case "equals":
			if v == nil {
				return false, ""
			}
			s, ok := scalar(v)
			if !ok {
				return false, fmt.Sprintf("Claim %s is a %s, not a single value", c.Claim, claimType(v))
			}
			if !slices.Contains(c.Values, s) {
				return false, ""
			}
		case "contains":
			if v == nil {
				return false, ""
			}
			list, ok := v.([]any)
			if !ok {
				return false, fmt.Sprintf("Claim %s is a %s, not a list", c.Claim, claimType(v))
			}
			found := false
			for _, e := range list {
				if s, ok := scalar(e); ok && slices.Contains(c.Values, s) {
					found = true
				}
			}
			if !found {
				return false, ""
			}
		default:
			return false, "Unknown condition " + c.Op
		}
	}
	return true, ""
}

func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return fmt.Sprint(x), true
	case float64:
		return fmt.Sprint(x), true
	case json.Number:
		return x.String(), true
	}
	return "", false
}

// Decision is a user's access after a provider's mappings are applied.
type Decision struct {
	Role    string `json:"role"`
	Source  string `json:"source"`
	Changed bool   `json:"changed"`
	Reason  string `json:"reason"`
	// Added and Removed describe workspace grants that changed.
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	// Denied is set when a deny rule matched; NoAccess when the provider
	// requires a matching rule and none matched. Either refuses sign-in.
	Denied   bool `json:"denied"`
	NoAccess bool `json:"noAccess"`
	// Stale is set when the evidence was incomplete and nothing changed.
	Stale bool `json:"stale"`
}

// Decide applies ownership: a mapping takes a role when it owns the
// current one or grants more, and gives back only a role it owns.
func Decide(role, source, providerID string, ev Evaluation) Decision {
	owner := "provider:" + providerID
	owned := source == owner
	d := Decision{Role: role, Source: source, Denied: ev.Denied, Added: []string{}, Removed: []string{}}
	switch {
	case ev.Denied && owned:
		d.Role, d.Source = "viewer", "default"
		d.Reason = "Denied by " + groupList(ev.Matched) + ", so the provider-granted " + role + " role was removed"
	case ev.Denied:
		d.Reason = "Denied by " + groupList(ev.Matched) + "; the " + sourceWord(source) + " " + role + " role is unchanged"
	case ev.Role != "" && (owned || roleRank(ev.Role) > roleRank(role)):
		d.Role, d.Source = ev.Role, owner
		d.Reason = "Granted " + ev.Role + " by " + groupList(instanceRules(ev.Matched))
		if ev.Capped {
			d.Reason += " (capped at the provider's ceiling)"
		}
	case ev.Role != "":
		d.Reason = fmt.Sprintf("Kept the %s %s role: the mapped %s is not higher", sourceWord(source), role, ev.Role)
	case owned:
		d.Role, d.Source = "viewer", "default"
		d.Reason = "No mapping matches any more, so the provider-granted " + role + " role was removed"
	default:
		d.Reason = "No mapping matches; the " + sourceWord(source) + " " + role + " role is unchanged"
	}
	d.Changed = d.Role != role || d.Source != source
	return d
}

func instanceRules(rules []RoleMapping) []RoleMapping {
	out := []RoleMapping{}
	for _, r := range rules {
		if r.Target == "" || r.Target == "instance" {
			out = append(out, r)
		}
	}
	return out
}

func groupList(rules []RoleMapping) string {
	groups := []string{}
	for _, r := range rules {
		label := r.Group
		if label == "" {
			label = "claim conditions"
		}
		if len(r.Conditions) > 0 && r.Group != "" {
			label += " with conditions"
		}
		groups = append(groups, label)
	}
	if len(groups) == 0 {
		return "a rule"
	}
	return "group " + strings.Join(groups, ", ")
}

func sourceWord(source string) string {
	switch {
	case source == "manual":
		return "manually set"
	case source == "default":
		return "default"
	case strings.HasPrefix(source, "provider:"):
		return "provider-granted"
	case strings.HasPrefix(source, "elevation:"):
		return "temporarily elevated"
	case strings.HasPrefix(source, "plugin:"):
		return "plugin-granted"
	}
	return source
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// mappings loads rules, all of them or one provider's.
func (m *Module) mappings(ctx context.Context, q querier, providerID string) ([]RoleMapping, error) {
	rows, err := q.Query(ctx, `SELECT r.id,r.provider_id,p.name,r.group_id,r.target,r.effect,r.conditions,r.role,r.allow_admin,r.note,r.status,r.approved_by,r.created_by,r.created_at FROM auth_role_mappings r JOIN auth_providers p ON p.id=r.provider_id
 WHERE $1='' OR r.provider_id::text=$1 ORDER BY p.name,r.effect DESC,r.target,r.group_id`, providerID)
	if err != nil {
		return nil, err
	}
	out := []RoleMapping{}
	for rows.Next() {
		var r RoleMapping
		if err = rows.Scan(&r.ID, &r.ProviderID, &r.Provider, &r.Group, &r.Target, &r.Effect, &r.Conditions, &r.Role, &r.AllowAdmin, &r.Note, &r.Status, &r.ApprovedBy, &r.CreatedBy, &r.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	names := workspaceNames(ctx, q)
	groups := map[string]string{}
	if rows, err := q.Query(ctx, `SELECT id::text,name FROM iam_groups`); err == nil {
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				groups[id] = name
			}
		}
		rows.Close()
	}
	for i := range out {
		group, isGroup := strings.CutPrefix(out[i].Target, "group:")
		switch {
		case out[i].Target == "instance":
			out[i].TargetName = "Instance role"
		case isGroup && groups[group] != "":
			out[i].TargetName = "Group " + groups[group]
		case isGroup:
			out[i].TargetName = "Missing group"
		case names[strings.TrimPrefix(out[i].Target, "workspace:")] != "":
			out[i].TargetName = "Workspace " + names[strings.TrimPrefix(out[i].Target, "workspace:")]
		default:
			out[i].TargetName = "Missing workspace"
		}
	}
	return out, nil
}

func workspaceNames(ctx context.Context, q querier) map[string]string {
	out := map[string]string{}
	if !hasTable(ctx, q, "workspaces") {
		return out
	}
	rows, err := q.Query(ctx, `SELECT id::text,name FROM workspaces`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = name
		}
	}
	return out
}

// providerPolicy reads a provider's policy inside a transaction.
func providerPolicy(ctx context.Context, q querier, providerID string) (ProviderPolicy, error) {
	var raw []byte
	var p ProviderPolicy
	if err := q.QueryRow(ctx, `SELECT policy FROM auth_providers WHERE id::text=$1`, providerID).Scan(&raw); err != nil {
		return p, err
	}
	return p, json.Unmarshal(raw, &p)
}

// applyMappings records what a sign-in or sync reported and applies the
// provider's mappings. Incomplete evidence (a missing or overflowing groups
// claim) changes nothing: it is never taken as "no groups". It never
// removes the last active administrator.
func (m *Module) applyMappings(ctx context.Context, tx pgx.Tx, userID, providerID string, s Subject, read bool) (Decision, error) {
	if read {
		if !s.Complete {
			if _, err := tx.Exec(ctx, `UPDATE auth_identities SET groups_state='incomplete' WHERE user_id=$1 AND provider_id=$2`, userID, providerID); err != nil {
				return Decision{}, err
			}
		} else {
			if s.Groups == nil {
				s.Groups = []string{}
			}
			if _, err := tx.Exec(ctx, `UPDATE auth_identities SET groups=$3,groups_at=now(),groups_state='complete' WHERE user_id=$1 AND provider_id=$2`, userID, providerID, s.Groups); err != nil {
				return Decision{}, err
			}
		}
	}
	// Guests get nothing from role mappings; their groups are kept above
	// for the apps that admit them.
	var kind string
	if err := tx.QueryRow(ctx, `SELECT kind FROM users WHERE id=$1`, userID).Scan(&kind); err == nil && limitedKind(kind) {
		return Decision{Role: "viewer", Source: "default", Added: []string{}, Removed: []string{}, Reason: "Guest accounts and Share Users get no access from role mappings"}, nil
	}
	rules, err := m.mappings(ctx, tx, providerID)
	if err != nil {
		return Decision{}, err
	}
	policy, err := providerPolicy(ctx, tx, providerID)
	if err != nil {
		return Decision{}, err
	}
	var role, source string
	if err = tx.QueryRow(ctx, `SELECT role,role_source FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&role, &source); err != nil {
		return Decision{}, err
	}
	if read && !s.Complete {
		return Decision{Role: role, Source: source, Stale: true, Added: []string{}, Removed: []string{}, Reason: "The provider's group list was incomplete (missing or too many groups), so access was left unchanged"}, nil
	}
	// Without group data, rules cannot be evaluated: leave the role as is.
	if !read && len(rules) == 0 && source != "provider:"+providerID {
		var owned bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_grants WHERE user_id=$1 AND provider_id=$2)`, userID, providerID).Scan(&owned)
		if !owned {
			return Decision{Role: role, Source: source, Added: []string{}, Removed: []string{}, Reason: "No mappings for this provider", NoAccess: policy.RequireMapping}, nil
		}
	}
	ev := EvaluateSubject(rules, providerID, s, policy.MaxRole)
	d := Decide(role, source, providerID, ev)
	d.NoAccess = policy.RequireMapping && !ev.Denied && ev.Role == "" && len(ev.Workspaces) == 0
	if d.Changed && role == "admin" && d.Role != "admin" {
		var others bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active' AND id<>$1)`, userID).Scan(&others); err != nil {
			return Decision{}, err
		}
		if !others {
			d.Role, d.Source, d.Changed = role, source, false
			d.Reason = "Kept administrator: this is the last active administrator"
		}
	}
	if d.Changed {
		if _, err = tx.Exec(ctx, `UPDATE users SET role=$2,role_source=$3,privilege_epoch=privilege_epoch+1 WHERE id=$1`, userID, d.Role, d.Source); err != nil {
			return Decision{}, err
		}
		if err = capKeys(ctx, tx, userID, d.Role); err != nil {
			return Decision{}, err
		}
	}
	if d.Added, d.Removed, err = applyWorkspaceGrants(ctx, tx, userID, providerID, ev.Workspaces); err != nil {
		return Decision{}, err
	}
	added, removed, err := m.applyGroupGrants(ctx, tx, userID, providerID, ev.Groups)
	if err != nil {
		return Decision{}, err
	}
	d.Added, d.Removed = append(d.Added, added...), append(d.Removed, removed...)
	if len(added) > 0 || len(removed) > 0 {
		if err = m.recomputeGroupRole(ctx, tx, userID); err != nil && !errors.Is(err, errLastAdmin) {
			return Decision{}, err
		}
		if err = tx.QueryRow(ctx, `SELECT role,role_source FROM users WHERE id=$1`, userID).Scan(&d.Role, &d.Source); err != nil {
			return Decision{}, err
		}
	}
	if d.Changed || len(d.Added) > 0 || len(d.Removed) > 0 {
		d.Changed = true
		_, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('role-mapping','auth.mapping.apply',$1,$2)`, userID, decisionSummary(d))
	}
	return d, err
}

func decisionSummary(d Decision) string {
	out := d.Reason
	if len(d.Added) > 0 {
		out += "; added " + strings.Join(d.Added, ", ")
	}
	if len(d.Removed) > 0 {
		out += "; removed " + strings.Join(d.Removed, ", ")
	}
	return out
}

// capKeys lowers API keys above a role: they never exceed the account.
func capKeys(ctx context.Context, tx pgx.Tx, userID, role string) error {
	_, err := tx.Exec(ctx, `UPDATE auth_api_keys SET role=$2 WHERE user_id::text=$1 AND (CASE role WHEN 'admin' THEN 3 WHEN 'operator' THEN 2 ELSE 1 END)>$3`, userID, role, roleRank(role))
	return err
}

// applyGroupGrants brings the group memberships a provider owns in line
// with its rules. Memberships from people or SCIM are left alone.
func (m *Module) applyGroupGrants(ctx context.Context, tx pgx.Tx, userID, providerID string, want map[string]bool) (added, removed []string, err error) {
	added, removed = []string{}, []string{}
	source := "provider:" + providerID
	owned := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT m.group_id::text,g.name FROM iam_group_members m JOIN iam_groups g ON g.id=m.group_id WHERE m.user_id=$1 AND m.source=$2`, userID, source)
	if err != nil {
		return
	}
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			rows.Close()
			return
		}
		owned[id] = name
	}
	rows.Close()
	for id := range want {
		if _, ok := owned[id]; ok {
			continue
		}
		var name string
		if err = tx.QueryRow(ctx, `INSERT INTO iam_group_members(group_id,user_id,source,added_by) SELECT g.id,$2,$3,'role-mapping' FROM iam_groups g WHERE g.id::text=$1 AND NOT g.everyone
 ON CONFLICT DO NOTHING RETURNING (SELECT name FROM iam_groups WHERE id::text=$1)`, id, userID, source).Scan(&name); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				err = nil
				continue // a manual or SCIM membership exists, or the group is gone
			}
			return
		}
		added = append(added, "group "+name)
	}
	for id, name := range owned {
		if want[id] {
			continue
		}
		if _, err = tx.Exec(ctx, `DELETE FROM iam_group_members WHERE group_id::text=$1 AND user_id=$2 AND source=$3`, id, userID, source); err != nil {
			return
		}
		removed = append(removed, "group "+name)
	}
	sort.Strings(added)
	sort.Strings(removed)
	return
}

// applyWorkspaceGrants brings the workspace memberships a provider owns in
// line with what its rules grant. Memberships it did not create (manual
// or invited) are left alone, and so are workspaces that no longer exist.
func applyWorkspaceGrants(ctx context.Context, tx pgx.Tx, userID, providerID string, want map[string]string) (added, removed []string, err error) {
	added, removed = []string{}, []string{}
	if !hasTable(ctx, tx, "workspace_members") {
		return
	}
	names := workspaceNames(ctx, tx)
	owned := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT workspace_id::text,role FROM auth_grants WHERE user_id=$1 AND provider_id=$2`, userID, providerID)
	if err != nil {
		return
	}
	for rows.Next() {
		var ws, role string
		if err = rows.Scan(&ws, &role); err != nil {
			rows.Close()
			return
		}
		owned[ws] = role
	}
	rows.Close()
	for ws, role := range want {
		if names[ws] == "" {
			continue
		}
		label := "workspace " + names[ws] + " " + role
		if have, ok := owned[ws]; ok {
			if have != role {
				if _, err = tx.Exec(ctx, `UPDATE workspace_members SET role=$3 WHERE workspace_id::text=$1 AND user_id=$2`, ws, userID, role); err != nil {
					return
				}
				if _, err = tx.Exec(ctx, `UPDATE auth_grants SET role=$3,granted_at=now() WHERE workspace_id::text=$1 AND user_id=$2`, ws, userID, role); err != nil {
					return
				}
				added = append(added, label)
			}
			continue
		}
		var tag interface{ RowsAffected() int64 }
		if tag, err = tx.Exec(ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1::uuid,$2,$3,'role-mapping') ON CONFLICT DO NOTHING`, ws, userID, role); err != nil {
			return
		}
		if tag.RowsAffected() == 0 {
			continue // a manual membership exists: it stays as it is
		}
		if _, err = tx.Exec(ctx, `INSERT INTO auth_grants(user_id,provider_id,workspace_id,role) VALUES($1,$2,$3::uuid,$4) ON CONFLICT(user_id,workspace_id) DO UPDATE SET provider_id=$2,role=$4,granted_at=now()`, userID, providerID, ws, role); err != nil {
			return
		}
		added = append(added, label)
	}
	for ws, role := range owned {
		if _, keep := want[ws]; keep {
			continue
		}
		if _, err = tx.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id::text=$1 AND user_id=$2`, ws, userID); err != nil {
			return
		}
		if _, err = tx.Exec(ctx, `DELETE FROM auth_grants WHERE workspace_id::text=$1 AND user_id=$2`, ws, userID); err != nil {
			return
		}
		name := names[ws]
		if name == "" {
			name = ws
		}
		removed = append(removed, "workspace "+name+" "+role)
	}
	sort.Strings(added)
	sort.Strings(removed)
	return
}

func (m *Module) listMappings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rules, err := m.mappings(r.Context(), m.DB, r.URL.Query().Get("provider"))
	if err != nil {
		platform.Error(w, 500, "Could not load role mappings")
		return
	}
	platform.JSON(w, 200, rules)
}

// MappingInput is a new rule.
type MappingInput struct {
	ProviderID string      `json:"providerId"`
	Group      string      `json:"group"`
	Target     string      `json:"target"`
	Effect     string      `json:"effect"`
	Conditions []Condition `json:"conditions"`
	Role       string      `json:"role"`
	AllowAdmin bool        `json:"allowAdmin"`
	Note       string      `json:"note"`
}

func (in *MappingInput) validate() error {
	in.Group = strings.TrimSpace(in.Group)
	if in.Target == "" {
		in.Target = "instance"
	}
	if in.Effect == "" {
		in.Effect = "allow"
	}
	if in.Conditions == nil {
		in.Conditions = []Condition{}
	}
	workspace := strings.HasPrefix(in.Target, "workspace:")
	group := strings.HasPrefix(in.Target, "group:")
	if group {
		// Membership has no role of its own; the group's role applies.
		in.Role = "viewer"
	}
	switch {
	case in.Group == "" && len(in.Conditions) == 0:
		return errors.New("Enter the group's exact identifier (1–512 characters), or add a claim condition")
	case len(in.Group) > 512:
		return errors.New("Enter the group's exact identifier (1–512 characters)")
	case in.Target != "instance" && !(workspace && uuidText.MatchString(strings.TrimPrefix(in.Target, "workspace:"))) && !(group && uuidText.MatchString(strings.TrimPrefix(in.Target, "group:"))):
		return errors.New("Map to the instance role, a workspace or a group")
	case in.Effect != "allow" && in.Effect != "deny":
		return errors.New("A rule allows or denies")
	case in.Effect == "deny":
		in.Role, in.AllowAdmin = "viewer", false
	case !workspace && roleRank(in.Role) == 0:
		return errors.New("Choose viewer, operator or admin")
	case workspace && workspaceRank(in.Role) == 0:
		return errors.New("Choose workspace viewer, operator, developer or admin")
	case !workspace && !group && in.Role == "admin" && !in.AllowAdmin:
		return errors.New("Granting administrator needs explicit confirmation (allowAdmin)")
	}
	if len(in.Note) > 500 {
		return errors.New("Keep the note to 500 characters")
	}
	if len(in.Conditions) > 5 {
		return errors.New("Use at most 5 conditions")
	}
	for i := range in.Conditions {
		c := &in.Conditions[i]
		c.Claim = strings.TrimSpace(c.Claim)
		if !claimPath.MatchString(c.Claim) {
			return fmt.Errorf("Condition %d: name the claim, with dots for nested fields (at most 5 levels)", i+1)
		}
		values := []string{}
		for _, v := range c.Values {
			if v = strings.TrimSpace(v); v != "" && len(v) <= 512 {
				values = append(values, v)
			}
		}
		c.Values = values
		switch {
		case c.Op == "present":
			c.Values = []string{}
		case c.Op != "equals" && c.Op != "contains":
			return fmt.Errorf("Condition %d: use equals, contains or present", i+1)
		case len(c.Values) == 0 || len(c.Values) > 50:
			return fmt.Errorf("Condition %d: give 1–50 values", i+1)
		}
	}
	switch {
	case workspace || in.Effect == "deny":
		in.AllowAdmin = false
	case group:
		// Kept: joining a group that grants administrator needs it.
	default:
		in.AllowAdmin = in.AllowAdmin && in.Role == "admin"
	}
	return nil
}

// snapshot records a provider's rules after a change, for history and
// rollback.
func snapshot(ctx context.Context, tx pgx.Tx, m *Module, providerID, reason, actor string) error {
	rules, err := m.mappings(ctx, tx, providerID)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(rules)
	_, err = tx.Exec(ctx, `INSERT INTO auth_mapping_versions(provider_id,rules,reason,actor) VALUES($1,$2,$3,$4)`, providerID, raw, reason, actor)
	return err
}

func (m *Module) saveMapping(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardMappingProvider(w, r, `SELECT $1::text`, bodyField(r, "providerId")) {
		return
	}
	var in MappingInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	p, _, err := m.provider(r.Context(), in.ProviderID)
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	if in.Group != "" && p.Directory.Groups == "" {
		platform.Error(w, 409, "Set the provider's group claim or attribute first, so sign-ins report groups")
		return
	}
	if len(in.Conditions) > 0 && p.Kind != "oidc" && p.Kind != "google" && p.Kind != "saml" {
		platform.Error(w, 400, "Claim conditions need an OIDC, Google or SAML provider")
		return
	}
	if in.Target == "instance" && in.Effect == "allow" && p.Policy.MaxRole != "" && roleRank(in.Role) > roleRank(p.Policy.MaxRole) {
		platform.Error(w, 400, fmt.Sprintf("%s may grant at most %s; raise its ceiling first", p.Name, p.Policy.MaxRole))
		return
	}
	if strings.HasPrefix(in.Target, "workspace:") && workspaceNames(r.Context(), m.DB)[strings.TrimPrefix(in.Target, "workspace:")] == "" {
		platform.Error(w, 400, "Workspace not found")
		return
	}
	// Administrator grants wait for a second administrator, including
	// membership of a group that grants administrator.
	status := "active"
	if in.Target == "instance" && in.Effect == "allow" && in.Role == "admin" {
		status = "pending"
	}
	if group, ok := strings.CutPrefix(in.Target, "group:"); ok {
		var groupRole string
		var everyone bool
		if err := m.DB.QueryRow(r.Context(), `SELECT role,everyone FROM iam_groups WHERE id::text=$1`, group).Scan(&groupRole, &everyone); err != nil || everyone {
			platform.Error(w, 400, "Group not found")
			return
		}
		if in.Effect == "allow" && groupRole != "" && p.Policy.MaxRole != "" && roleRank(groupRole) > roleRank(p.Policy.MaxRole) {
			platform.Error(w, 400, fmt.Sprintf("%s may grant at most %s; that group grants %s", p.Name, p.Policy.MaxRole, groupRole))
			return
		}
		if in.Effect == "allow" && groupRole == "admin" {
			if !in.AllowAdmin {
				platform.Error(w, 400, "That group grants administrator: confirm it (allowAdmin)")
				return
			}
			status = "pending"
		}
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	defer tx.Rollback(r.Context())
	id := platform.ID()
	if _, err = tx.Exec(r.Context(), `INSERT INTO auth_role_mappings(id,provider_id,group_id,target,effect,conditions,role,allow_admin,note,status,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, p.ID, in.Group, in.Target, in.Effect, in.Conditions, in.Role, in.AllowAdmin, in.Note, status, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 409, "This provider already maps that group to that target")
		return
	}
	if err = snapshot(r.Context(), tx, m, p.ID, "Added a rule for "+ruleLabel(in.Group, in.Conditions), platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	platform.Audit(m.DB, r, "auth.mapping.save", id, fmt.Sprintf("%s %s %s → %s %s (%s)", p.Name, in.Effect, ruleLabel(in.Group, in.Conditions), in.Target, in.Role, status))
	platform.JSON(w, 200, map[string]string{"id": id, "status": status})
}

func ruleLabel(group string, conds []Condition) string {
	if group == "" {
		return "claim conditions"
	}
	if len(conds) > 0 {
		return group + " with conditions"
	}
	return group
}

// approveMapping activates a pending administrator rule. The approver
// must be a different administrator from its author.
func (m *Module) approveMapping(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	// Only rules that grant administrator wait for approval.
	if !m.guardAdministrators(w, r, "", true) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not approve the rule")
		return
	}
	defer tx.Rollback(r.Context())
	var provider, author, status, group string
	if err = tx.QueryRow(r.Context(), `SELECT provider_id,created_by,status,group_id FROM auth_role_mappings WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")).Scan(&provider, &author, &status, &group); err != nil {
		platform.Error(w, 404, "Mapping not found")
		return
	}
	me := platform.CurrentUser(r).Username
	switch {
	case status != "pending":
		platform.Error(w, 409, "This rule is already active")
		return
	case author == me:
		platform.Error(w, 403, "Another administrator must approve a rule you wrote")
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE auth_role_mappings SET status='active',approved_by=$2 WHERE id::text=$1`, r.PathValue("id"), me); err != nil {
		platform.Error(w, 500, "Could not approve the rule")
		return
	}
	if err = snapshot(r.Context(), tx, m, provider, "Approved the administrator rule for "+group, me); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not approve the rule")
		return
	}
	platform.Audit(m.DB, r, "auth.mapping.approve", r.PathValue("id"), "approved; written by "+author)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeMapping(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardMappingProvider(w, r, `SELECT provider_id::text FROM auth_role_mappings WHERE id::text=$1`, r.PathValue("id")) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not remove the rule")
		return
	}
	defer tx.Rollback(r.Context())
	var provider, group string
	if err = tx.QueryRow(r.Context(), `DELETE FROM auth_role_mappings WHERE id::text=$1 RETURNING provider_id,group_id`, r.PathValue("id")).Scan(&provider, &group); err != nil {
		platform.Error(w, 404, "Mapping not found")
		return
	}
	if err = snapshot(r.Context(), tx, m, provider, "Removed the rule for "+ruleLabel(group, nil), platform.CurrentUser(r).Username); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not remove the rule")
		return
	}
	platform.Audit(m.DB, r, "auth.mapping.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// MappingVersion is a provider's rules after one change.
type MappingVersion struct {
	ID        int64         `json:"id"`
	Reason    string        `json:"reason"`
	Actor     string        `json:"actor"`
	CreatedAt time.Time     `json:"createdAt"`
	Rules     []RoleMapping `json:"rules"`
}

func (m *Module) mappingVersions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,reason,actor,created_at,rules FROM auth_mapping_versions WHERE provider_id::text=$1 ORDER BY id DESC LIMIT 50`, r.URL.Query().Get("provider"))
	if err != nil {
		platform.Error(w, 500, "Could not load mapping history")
		return
	}
	defer rows.Close()
	out := []MappingVersion{}
	for rows.Next() {
		var v MappingVersion
		var raw []byte
		if rows.Scan(&v.ID, &v.Reason, &v.Actor, &v.CreatedAt, &raw) == nil {
			_ = json.Unmarshal(raw, &v.Rules)
			out = append(out, v)
		}
	}
	platform.JSON(w, 200, out)
}

// restoreMappings replaces a provider's rules with an earlier version.
// Restored administrator rules need approval again; nothing is applied
// until the next sign-in, sync or reconcile.
func (m *Module) restoreMappings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardMappingProvider(w, r, `SELECT provider_id::text FROM auth_mapping_versions WHERE id::text=$1`, r.PathValue("id")) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not restore")
		return
	}
	defer tx.Rollback(r.Context())
	var provider string
	var raw []byte
	var at time.Time
	if err = tx.QueryRow(r.Context(), `SELECT provider_id,rules,created_at FROM auth_mapping_versions WHERE id::text=$1`, r.PathValue("id")).Scan(&provider, &raw, &at); err != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	var rules []RoleMapping
	if err = json.Unmarshal(raw, &rules); err != nil {
		platform.Error(w, 500, "Could not read the version")
		return
	}
	adminGroups := map[string]bool{}
	if rows, err := tx.Query(r.Context(), `SELECT id::text FROM iam_groups WHERE role='admin'`); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				adminGroups[id] = true
			}
		}
		rows.Close()
	}
	if _, err = tx.Exec(r.Context(), `DELETE FROM auth_role_mappings WHERE provider_id=$1`, provider); err != nil {
		platform.Error(w, 500, "Could not restore")
		return
	}
	me := platform.CurrentUser(r).Username
	pending := 0
	for _, rule := range rules {
		status := rule.Status
		// Rules granting administrator, directly or through a group that
		// grants it, need approval again.
		if rule.Effect == "allow" && ((rule.Target == "instance" && rule.Role == "admin") || adminGroups[strings.TrimPrefix(rule.Target, "group:")]) {
			status = "pending"
			pending++
		}
		if rule.Conditions == nil {
			rule.Conditions = []Condition{}
		}
		if _, err = tx.Exec(r.Context(), `INSERT INTO auth_role_mappings(id,provider_id,group_id,target,effect,conditions,role,allow_admin,note,status,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			platform.ID(), provider, rule.Group, rule.Target, rule.Effect, rule.Conditions, rule.Role, rule.AllowAdmin, rule.Note, status, me); err != nil {
			platform.Error(w, 409, "Could not restore that version")
			return
		}
	}
	if err = snapshot(r.Context(), tx, m, provider, "Restored the rules from "+at.Format("2006-01-02 15:04"), me); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not restore")
		return
	}
	platform.Audit(m.DB, r, "auth.mapping.restore", provider, fmt.Sprintf("version %s; %d rules, %d awaiting approval", r.PathValue("id"), len(rules), pending))
	platform.JSON(w, 200, map[string]int{"rules": len(rules), "pending": pending})
}

// SimulateInput tests rules: the saved ones, or a draft set, against a
// test subject (groups and claims, or a user's recorded sign-in) and every
// identity's recorded evidence.
type SimulateInput struct {
	ProviderID string          `json:"providerId"`
	Groups     []string        `json:"groups"`
	Claims     map[string]any  `json:"claims,omitempty"`
	UserID     string          `json:"userId,omitempty"`
	Rules      *[]MappingInput `json:"rules,omitempty"`
}

// Simulation is the outcome for the test subject and the users whose
// access would change.
type Simulation struct {
	Subject  Evaluation `json:"subject"`
	Affected []Affected `json:"affected"`
	// Unread counts this provider's identities without recorded groups:
	// they are evaluated at their next sign-in. Incomplete counts those
	// whose last group list was incomplete.
	Unread     int `json:"unread"`
	Incomplete int `json:"incomplete"`
	// Missing lists rules whose workspace no longer exists.
	Missing []string `json:"missing"`
	// SubjectClaims are the test subject's claims, redacted, when a user's
	// recorded sign-in was used.
	SubjectClaims []ClaimInfo `json:"subjectClaims"`
}

// Affected is a user whose access a rule set would change.
type Affected struct {
	UserID   string   `json:"userId"`
	Username string   `json:"username"`
	Groups   []string `json:"groups"`
	Decision Decision `json:"decision"`
	Before   string   `json:"before"`
}

func (m *Module) simulateMappings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SimulateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.provider(r.Context(), in.ProviderID)
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	rules, err := m.mappings(r.Context(), m.DB, in.ProviderID)
	if err != nil {
		platform.Error(w, 500, "Could not load role mappings")
		return
	}
	if in.Rules != nil {
		rules = []RoleMapping{}
		names := workspaceNames(r.Context(), m.DB)
		for i, x := range *in.Rules {
			if err := x.validate(); err != nil {
				platform.Error(w, 400, fmt.Sprintf("Rule %d: %s", i+1, err))
				return
			}
			name := "Instance role"
			if ws := strings.TrimPrefix(x.Target, "workspace:"); ws != x.Target {
				name = "Missing workspace"
				if names[ws] != "" {
					name = "Workspace " + names[ws]
				}
			}
			rules = append(rules, RoleMapping{ID: fmt.Sprint("draft-", i+1), ProviderID: in.ProviderID, Group: x.Group, Target: x.Target, TargetName: name, Effect: x.Effect, Conditions: x.Conditions, Role: x.Role, AllowAdmin: x.AllowAdmin, Status: "active"})
		}
	}
	subject := Subject{Groups: in.Groups, Claims: in.Claims, Complete: true}
	var shown []ClaimInfo
	if in.UserID != "" {
		var sealed string
		if err := m.DB.QueryRow(r.Context(), `SELECT groups,claims FROM auth_identities WHERE user_id::text=$1 AND provider_id=$2`, in.UserID, p.ID).Scan(&subject.Groups, &sealed); err != nil {
			platform.Error(w, 404, "That user has no identity at this provider")
			return
		}
		subject.Claims = m.openClaims(sealed)
		shown = redactClaims(subject.Claims, p.Directory.Groups, p.Policy.TenantClaim)
	}
	sim, err := m.simulate(r.Context(), p, rules, subject)
	if err != nil {
		platform.Error(w, 500, "Could not simulate role mappings")
		return
	}
	sim.SubjectClaims = shown
	platform.JSON(w, 200, sim)
}

// openClaims reads claims stored at sign-in; unreadable claims are empty.
func (m *Module) openClaims(sealed string) map[string]any {
	out := map[string]any{}
	if sealed == "" {
		return out
	}
	if plain, err := m.Vault.Open(sealed); err == nil {
		_ = json.Unmarshal([]byte(plain), &out)
	}
	return out
}

func (m *Module) simulate(ctx context.Context, p Provider, rules []RoleMapping, s Subject) (Simulation, error) {
	defer m.accessChanged(ctx)
	sim := Simulation{Subject: EvaluateSubject(rules, p.ID, s, p.Policy.MaxRole), Affected: []Affected{}, Missing: []string{}}
	for _, rule := range rules {
		if rule.TargetName == "Missing workspace" {
			sim.Missing = append(sim.Missing, ruleLabel(rule.Group, rule.Conditions))
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return sim, err
	}
	// Each user's outcome is computed by applying the rules and rolling
	// back, so the simulation and the real apply cannot disagree.
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT u.id,u.username,u.role,i.groups,i.claims,i.groups_at IS NOT NULL,i.groups_state FROM auth_identities i JOIN users u ON u.id=i.user_id
 WHERE i.provider_id::text=$1 ORDER BY u.username`, p.ID)
	if err != nil {
		return sim, err
	}
	type target struct {
		a      Affected
		claims string
	}
	targets := []target{}
	for rows.Next() {
		var t target
		var read bool
		var state string
		if err = rows.Scan(&t.a.UserID, &t.a.Username, &t.a.Before, &t.a.Groups, &t.claims, &read, &state); err != nil {
			rows.Close()
			return sim, err
		}
		if state == "incomplete" {
			sim.Incomplete++
		}
		if !read {
			sim.Unread++
			continue
		}
		targets = append(targets, t)
	}
	rows.Close()
	for _, t := range targets {
		if _, err = tx.Exec(ctx, `SAVEPOINT sim`); err != nil {
			return sim, err
		}
		d, err := m.applyWith(ctx, tx, t.a.UserID, p, rules, Subject{Groups: t.a.Groups, Claims: m.openClaims(t.claims), Complete: true})
		if err != nil {
			return sim, err
		}
		if _, err = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT sim`); err != nil {
			return sim, err
		}
		if d.Changed {
			t.a.Decision = d
			sim.Affected = append(sim.Affected, t.a)
		}
	}
	return sim, nil
}

// applyWith applies a given rule set (saved or draft) to one user inside
// tx; the caller decides whether to keep the result.
func (m *Module) applyWith(ctx context.Context, tx pgx.Tx, userID string, p Provider, rules []RoleMapping, s Subject) (Decision, error) {
	var role, source string
	if err := tx.QueryRow(ctx, `SELECT role,role_source FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&role, &source); err != nil {
		return Decision{}, err
	}
	ev := EvaluateSubject(rules, p.ID, s, p.Policy.MaxRole)
	d := Decide(role, source, p.ID, ev)
	if d.Changed && role == "admin" && d.Role != "admin" {
		var others bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active' AND id<>$1)`, userID).Scan(&others); err != nil {
			return Decision{}, err
		}
		if !others {
			d.Role, d.Source, d.Changed = role, source, false
			d.Reason = "Kept administrator: this is the last active administrator"
		}
	}
	if d.Changed {
		if _, err := tx.Exec(ctx, `UPDATE users SET role=$2,role_source=$3 WHERE id=$1`, userID, d.Role, d.Source); err != nil {
			return Decision{}, err
		}
	}
	var err error
	if d.Added, d.Removed, err = applyWorkspaceGrants(ctx, tx, userID, p.ID, ev.Workspaces); err != nil {
		return Decision{}, err
	}
	d.Changed = d.Changed || len(d.Added) > 0 || len(d.Removed) > 0
	return d, nil
}

// reconcileMappings applies a provider's saved rules now to every identity
// with recorded, complete groups, and reports what changed.
func (m *Module) reconcileMappings(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardProvider(w, r, r.PathValue("id")) {
		return
	}
	providerID := r.PathValue("id")
	if _, _, err := m.provider(r.Context(), providerID); err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not apply role mappings")
		return
	}
	defer tx.Rollback(r.Context())
	rows, err := tx.Query(r.Context(), `SELECT u.id,u.username,u.role,i.groups,i.claims FROM auth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider_id::text=$1 AND i.groups_at IS NOT NULL ORDER BY u.username`, providerID)
	if err != nil {
		platform.Error(w, 500, "Could not apply role mappings")
		return
	}
	type target struct {
		id, name, role, claims string
		groups                 []string
	}
	targets := []target{}
	for rows.Next() {
		var t target
		if err = rows.Scan(&t.id, &t.name, &t.role, &t.groups, &t.claims); err != nil {
			break
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err != nil {
		platform.Error(w, 500, "Could not apply role mappings")
		return
	}
	out := []Affected{}
	for _, t := range targets {
		d, err := m.applyMappings(r.Context(), tx, t.id, providerID, Subject{Groups: t.groups, Claims: m.openClaims(t.claims), Complete: true}, false)
		if err != nil {
			platform.Error(w, 500, "Could not apply role mappings; nothing changed")
			return
		}
		if d.Changed || strings.HasPrefix(d.Reason, "Kept administrator") {
			out = append(out, Affected{UserID: t.id, Username: t.name, Groups: t.groups, Before: t.role, Decision: d})
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not apply role mappings; nothing changed")
		return
	}
	platform.Audit(m.DB, r, "auth.mapping.reconcile", providerID, fmt.Sprintf("%d users changed", len(out)))
	platform.JSON(w, 200, out)
}

// expireEntitlements withdraws provider-granted access whose group
// evidence is older than the provider allows, so privilege granted by an
// unreachable or silent provider cannot last indefinitely. Stale evidence
// is recorded as stale, not as a verified removal.
func (m *Module) expireEntitlements(ctx context.Context) (int, error) {
	defer m.accessChanged(ctx)
	rows, err := m.DB.Query(ctx, `SELECT p.id,p.name,p.policy FROM auth_providers p WHERE EXISTS(SELECT 1 FROM users u WHERE u.role_source='provider:'||p.id::text) OR EXISTS(SELECT 1 FROM auth_grants g WHERE g.provider_id=p.id)`)
	if err != nil {
		return 0, err
	}
	type prov struct {
		id, name string
		age      time.Duration
	}
	provs := []prov{}
	for rows.Next() {
		var p prov
		var raw []byte
		var pol ProviderPolicy
		if rows.Scan(&p.id, &p.name, &raw) == nil && json.Unmarshal(raw, &pol) == nil {
			p.age = pol.entitlementAge()
			provs = append(provs, p)
		}
	}
	rows.Close()
	expired := 0
	for _, p := range provs {
		tx, err := m.DB.Begin(ctx)
		if err != nil {
			return expired, err
		}
		users := []string{}
		rows, err := tx.Query(ctx, `SELECT DISTINCT u.id FROM users u LEFT JOIN auth_identities i ON i.user_id=u.id AND i.provider_id::text=$1
 WHERE (u.role_source='provider:'||$1 OR EXISTS(SELECT 1 FROM auth_grants g WHERE g.user_id=u.id AND g.provider_id::text=$1))
 AND (i.groups_at IS NULL OR i.groups_at<now()-make_interval(secs=>$2))`, p.id, p.age.Seconds())
		if err == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					users = append(users, id)
				}
			}
			rows.Close()
		}
		for _, id := range users {
			d, err := m.applyWith(ctx, tx, id, Provider{ID: p.id}, nil, Subject{Complete: true})
			if err != nil {
				tx.Rollback(ctx)
				return expired, err
			}
			if d.Changed {
				expired++
				reason := fmt.Sprintf("Group evidence from %s is older than %s, so its grants were withdrawn until the next sign-in or sync (stale, not a verified removal)", p.name, p.age)
				if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('role-mapping','auth.mapping.stale',$1,$2)`, id, reason); err != nil {
					tx.Rollback(ctx)
					return expired, err
				}
			}
		}
		if err = tx.Commit(ctx); err != nil {
			return expired, err
		}
	}
	return expired, nil
}

// setRole sets a role by hand. The role becomes manual: mappings never
// lower it.
func (m *Module) setRole(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if roleRank(in.Role) == 0 {
		platform.Error(w, 400, "Choose viewer, operator or admin")
		return
	}
	id := r.PathValue("id")
	if !m.guardAdministrators(w, r, id, in.Role == "admin") {
		return
	}
	if m.IsGuest(r.Context(), id) {
		platform.Error(w, 400, "Guests keep the viewer role")
		return
	}
	if m.IsShareUser(r.Context(), id) {
		platform.Error(w, 400, "Share Users have no role: they reach only the shares granted to them")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not change the role")
		return
	}
	defer tx.Rollback(r.Context())
	var role string
	if err = tx.QueryRow(r.Context(), `SELECT role FROM users WHERE id::text=$1 FOR UPDATE`, id).Scan(&role); err != nil {
		platform.Error(w, 404, "User not found")
		return
	}
	if role == "admin" && in.Role != "admin" {
		var others bool
		_ = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active' AND id::text<>$1)`, id).Scan(&others)
		if !others {
			platform.Error(w, 409, "Keep at least one active administrator")
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `UPDATE users SET role=$2,role_source='manual',privilege_epoch=privilege_epoch+1 WHERE id::text=$1`, id, in.Role); err != nil {
		platform.Error(w, 500, "Could not change the role")
		return
	}
	// API keys never exceed the account's role.
	if _, err = tx.Exec(r.Context(), `UPDATE auth_api_keys SET role=$2 WHERE user_id::text=$1 AND (CASE role WHEN 'admin' THEN 3 WHEN 'operator' THEN 2 ELSE 1 END)>$3`, id, in.Role, roleRank(in.Role)); err != nil {
		platform.Error(w, 500, "Could not change the role")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not change the role")
		return
	}
	platform.Audit(m.DB, r, "auth.role.set", id, role+" → "+in.Role)
	m.history(r, "role", id, map[string]string{"role": role}, map[string]string{"role": in.Role, "source": "manual"})
	m.notifyUser(r.Context(), id, "warning", "Role changed for {user}", fmt.Sprintf("%s changed the role from %s to %s.", platform.CurrentUser(r).Username, role, in.Role))
	platform.JSON(w, 200, map[string]string{"role": in.Role, "source": "manual"})
}

// Operation is an API operation and the access it needs, for explaining
// what a role can do.
type Operation struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Title  string `json:"title"`
	Access string `json:"access"`
}

// Allows reports whether a role may call an operation of this access.
func Allows(role, access string) bool {
	switch access {
	case "public", "user", "session":
		return true
	case "operator":
		return role == "operator" || role == "admin"
	case "admin", "session-admin":
		return role == "admin"
	}
	return false
}

// Access explains why a user has the access they have.
type Access struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	RoleSource string `json:"roleSource"`
	// RoleSourceName names the group a group-owned role comes from.
	RoleSourceName string            `json:"roleSourceName"`
	Status         string            `json:"status"`
	Explanation    []string          `json:"explanation"`
	Identities     []IdentityInfo    `json:"identities"`
	Workspaces     []WorkspaceAccess `json:"workspaces"`
	Sessions       []SessionInfo     `json:"sessions"`
	APIKeys        []KeyInfo         `json:"apiKeys"`
	TOTP           bool              `json:"totp"`
	Passkeys       int               `json:"passkeys"`
	Allowed        int               `json:"allowed"`
	// Denied lists operations the role may not call, administrator-only
	// ones first.
	Denied []Operation `json:"denied"`
	// Lifecycle facts: why the account is in its state, who is
	// accountable for it, when it expires and was last active.
	StatusReason string         `json:"statusReason"`
	Email        string         `json:"email"`
	Owner        string         `json:"owner"`
	OwnerID      string         `json:"ownerId"`
	CreatedAt    time.Time      `json:"createdAt"`
	LastSeen     *time.Time     `json:"lastSeen"`
	ExpiresAt    *time.Time     `json:"expiresAt"`
	Offboarded   *time.Time     `json:"offboarded"`
	Emergency    bool           `json:"emergency"`
	History      []HistoryEntry `json:"history"`
	Reviews      []ReviewItem   `json:"reviews"`
	// Scope is "admin" for administrators and "owner" for the account's
	// owner, who sees it but changes nothing.
	Scope string `json:"scope"`
}

// HistoryEntry is an audit record about, or by, the account.
type HistoryEntry struct {
	At       time.Time `json:"at"`
	Actor    string    `json:"actor"`
	Action   string    `json:"action"`
	Resource string    `json:"resource"`
	Outcome  string    `json:"outcome"`
}

// IdentityInfo is a linked sign-in and the groups it last reported.
type IdentityInfo struct {
	ProviderID string     `json:"providerId"`
	Provider   string     `json:"provider"`
	Kind       string     `json:"kind"`
	Groups     []string   `json:"groups"`
	GroupsAt   *time.Time `json:"groupsAt"`
	LastLogin  *time.Time `json:"lastLogin"`
	Matched    []string   `json:"matched"`
	// GroupsState is complete, incomplete (the last list could not be
	// trusted) or unknown; Stale is set when the evidence is older than
	// the provider allows, so its grants have been or will be withdrawn.
	GroupsState string `json:"groupsState"`
	Stale       bool   `json:"stale"`
	Denied      bool   `json:"denied"`
	// Subject is the provider's ID for the person, shown to administrators
	// only (releasing the sign-in asks them to type it).
	Subject string `json:"subject,omitempty"`
	// Releasable is set when the account is deleted, offboarded or
	// disabled, so an administrator can release this sign-in.
	Releasable bool `json:"releasable"`
}

// WorkspaceAccess is an automation workspace membership and its source.
type WorkspaceAccess struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
	Via  string `json:"via"`
}

// KeyInfo is an API key, without its secret.
type KeyInfo struct {
	Name      string     `json:"name"`
	Role      string     `json:"role"`
	ExpiresAt time.Time  `json:"expiresAt"`
	LastUsed  *time.Time `json:"lastUsed"`
}

func (m *Module) userAccess(w http.ResponseWriter, r *http.Request) {
	ctx, id, me := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	var a Access
	if err := m.DB.QueryRow(ctx, `SELECT u.id,u.username,u.role,u.role_source,u.status,u.status_reason,u.email,COALESCE(o.username,''),COALESCE(u.owner_id::text,''),u.created_at,u.last_seen_at,u.expires_at,u.offboarded_at,u.emergency
 FROM users u LEFT JOIN users o ON o.id=u.owner_id WHERE u.id::text=$1`, id).Scan(&a.ID, &a.Username, &a.Role, &a.RoleSource, &a.Status, &a.StatusReason, &a.Email, &a.Owner, &a.OwnerID, &a.CreatedAt, &a.LastSeen, &a.ExpiresAt, &a.Offboarded, &a.Emergency); err != nil || (me.Role != "admin" && a.OwnerID != me.ID) {
		// Owners see the accounts they are accountable for; nobody else
		// learns whether an account exists.
		if me.Role != "admin" && err == nil {
			platform.Error(w, 403, "You do not have permission for this operation")
			return
		}
		platform.Error(w, 404, "User not found")
		return
	}
	a.Scope = "admin"
	if me.Role != "admin" {
		a.Scope = "owner"
	}
	rules, err := m.mappings(ctx, m.DB, "")
	if err != nil {
		platform.Error(w, 500, "Could not load role mappings")
		return
	}
	a.Identities = []IdentityInfo{}
	rows, err := m.DB.Query(ctx, `SELECT p.id,p.name,p.kind,p.policy,i.groups,i.groups_at,i.last_login,i.groups_state,i.claims,i.subject FROM auth_identities i JOIN auth_providers p ON p.id=i.provider_id WHERE i.user_id=$1 ORDER BY p.name`, a.ID)
	if err == nil {
		for rows.Next() {
			var x IdentityInfo
			var raw []byte
			var sealed string
			if rows.Scan(&x.ProviderID, &x.Provider, &x.Kind, &raw, &x.Groups, &x.GroupsAt, &x.LastLogin, &x.GroupsState, &sealed, &x.Subject) == nil {
				if a.Scope != "admin" {
					x.Subject = ""
				}
				x.Releasable = a.Scope == "admin" && heldBy(a.Status, a.Offboarded)
				var pol ProviderPolicy
				_ = json.Unmarshal(raw, &pol)
				x.Matched = []string{}
				ev := EvaluateSubject(rules, x.ProviderID, Subject{Groups: x.Groups, Claims: m.openClaims(sealed), Complete: true}, pol.MaxRole)
				for _, rule := range ev.Matched {
					label := ruleLabel(rule.Group, rule.Conditions) + " → "
					if rule.Effect == "deny" {
						label += "deny"
					} else {
						label += strings.ToLower(rule.TargetName) + " " + rule.Role
					}
					x.Matched = append(x.Matched, label)
				}
				x.Denied = ev.Denied
				x.Stale = x.GroupsAt == nil || time.Since(*x.GroupsAt) > pol.entitlementAge()
				a.Identities = append(a.Identities, x)
			}
		}
		rows.Close()
	}
	if group, ok := strings.CutPrefix(a.RoleSource, "group:"); ok {
		_ = m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE id::text=$1`, group).Scan(&a.RoleSourceName)
	}
	a.Explanation = explain(a)
	a.Workspaces = []WorkspaceAccess{}
	if rows, err := m.DB.Query(ctx, `SELECT w.id,w.name,m.role,CASE WHEN g.provider_id IS NULL THEN 'direct membership' ELSE 'role mapping of '||COALESCE(p.name,'a removed provider') END
 FROM workspace_members m JOIN workspaces w ON w.id=m.workspace_id LEFT JOIN auth_grants g ON g.user_id=m.user_id AND g.workspace_id=m.workspace_id LEFT JOIN auth_providers p ON p.id=g.provider_id WHERE m.user_id=$1
 UNION ALL SELECT w.id,w.name,'member','group '||g.name FROM workspace_groups g JOIN workspaces w ON w.id=g.workspace_id WHERE $1=ANY(g.members) ORDER BY 2,4`, a.ID); err == nil {
		for rows.Next() {
			var x WorkspaceAccess
			if rows.Scan(&x.ID, &x.Name, &x.Role, &x.Via) == nil {
				a.Workspaces = append(a.Workspaces, x)
			}
		}
		rows.Close()
	}
	if a.Sessions, err = m.sessionList(ctx, a.ID, ""); err != nil {
		platform.Error(w, 500, "Could not load sessions")
		return
	}
	a.APIKeys = []KeyInfo{}
	if rows, err := m.DB.Query(ctx, `SELECT name,role,expires_at,last_used FROM auth_api_keys WHERE user_id=$1 AND expires_at>now() ORDER BY name`, a.ID); err == nil {
		for rows.Next() {
			var k KeyInfo
			if rows.Scan(&k.Name, &k.Role, &k.ExpiresAt, &k.LastUsed) == nil {
				a.APIKeys = append(a.APIKeys, k)
			}
		}
		rows.Close()
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1),(SELECT count(*) FROM auth_passkeys WHERE user_id=$1)`, a.ID).Scan(&a.TOTP, &a.Passkeys)
	a.History = []HistoryEntry{}
	if rows, err := m.DB.Query(ctx, `SELECT created_at,actor,action,resource,outcome FROM audit WHERE resource=$1 OR actor=$2 OR actor_id=$1 ORDER BY id DESC LIMIT 50`, a.ID, a.Username); err == nil {
		for rows.Next() {
			var h HistoryEntry
			if rows.Scan(&h.At, &h.Actor, &h.Action, &h.Resource, &h.Outcome) == nil {
				a.History = append(a.History, h)
			}
		}
		rows.Close()
	}
	if a.Reviews, err = m.reviewItems(ctx, `i.user_id::text=$1`, a.ID); err != nil {
		a.Reviews = []ReviewItem{}
	}
	if len(a.Reviews) > 5 {
		a.Reviews = a.Reviews[:5]
	}
	a.Denied = []Operation{}
	if m.Operations != nil {
		for _, op := range m.Operations() {
			if a.Status == "active" && Allows(a.Role, op.Access) {
				a.Allowed++
			} else {
				a.Denied = append(a.Denied, op)
			}
		}
		sort.SliceStable(a.Denied, func(i, j int) bool { return a.Denied[i].Access < a.Denied[j].Access })
	}
	platform.JSON(w, 200, a)
}

// explain says, in words, where a user's role comes from.
func explain(a Access) []string {
	out := []string{}
	switch {
	case a.Status == "suspended":
		out = append(out, "The account is suspended: it cannot sign in or use API keys until it is reactivated, but it keeps its role, memberships and keys.")
	case a.Status == "deleted":
		out = append(out, "The account was deleted. Its username, linked identities and history are kept so the same sign-in can never create a new account.")
	case a.Offboarded != nil:
		out = append(out, "The account was offboarded: it cannot sign in, and reactivating it is a deliberate step.")
	case a.Status != "active":
		out = append(out, "The account is "+a.Status+": it cannot sign in or use API keys, whatever its role.")
	case a.ExpiresAt != nil:
		out = append(out, "The account expires on "+a.ExpiresAt.Format("2 January 2006")+".")
	}
	switch {
	case a.RoleSource == "manual":
		out = append(out, "The "+a.Role+" role was set by an administrator. Role mappings never lower it.")
	case a.RoleSource == "default":
		out = append(out, "The "+a.Role+" role is the default for new accounts; no mapping grants more.")
	case strings.HasPrefix(a.RoleSource, "provider:"):
		pid := strings.TrimPrefix(a.RoleSource, "provider:")
		name, matched := pid, []string{}
		for _, i := range a.Identities {
			if i.ProviderID == pid {
				name, matched = i.Provider, i.Matched
			}
		}
		line := "The " + a.Role + " role comes from " + name + " role mappings"
		if len(matched) > 0 {
			line += " (" + strings.Join(matched, "; ") + ")"
		}
		out = append(out, line+". It is re-evaluated at each sign-in and directory sync, and removed when no mapping matches.")
	case strings.HasPrefix(a.RoleSource, "group:"):
		out = append(out, "The "+a.Role+" role comes from membership of the group "+orDefault(a.RoleSourceName, "(removed)")+". It falls back when the membership ends; groups never lower a role set by hand or by a provider.")
	case strings.HasPrefix(a.RoleSource, "plugin:"):
		out = append(out, "The "+a.Role+" role was granted by the "+pluginOf(a.RoleSource)+" plugin. Plugins never grant administrator, and only the grant's owner removes it.")
	}
	return out
}

// pluginOf names the plugin of a plugin:<plugin>:<owner> role source.
func pluginOf(source string) string {
	id, _, _ := strings.Cut(strings.TrimPrefix(source, "plugin:"), ":")
	return id
}

// SessionInfo is a signed-in browser session, without its token.
type SessionInfo struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	LastSeen  time.Time `json:"lastSeen"`
	ExpiresAt time.Time `json:"expiresAt"`
	UserAgent string    `json:"userAgent"`
	Address   string    `json:"address"`
	Method    string    `json:"method"`
	Current   bool      `json:"current"`
	// AMR lists how the session was proven; Assurance summarizes it as
	// single, mfa or phishing-resistant.
	AMR       []string `json:"amr"`
	Assurance string   `json:"assurance"`
	// Client is "desktop" for a WeManageIt Desktop session and empty for
	// a browser; Device is the computer name the app gave.
	Client string `json:"client"`
	Device string `json:"device"`
}

func (m *Module) sessionList(ctx context.Context, userID, current string) ([]SessionInfo, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,created_at,last_seen,expires_at,user_agent,address,method,id::text=$2,amr,client,device FROM sessions WHERE user_id::text=$1 AND expires_at>now() ORDER BY last_seen DESC`, userID, current)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionInfo{}
	for rows.Next() {
		var s SessionInfo
		if err = rows.Scan(&s.ID, &s.CreatedAt, &s.LastSeen, &s.ExpiresAt, &s.UserAgent, &s.Address, &s.Method, &s.Current, &s.AMR, &s.Client, &s.Device); err != nil {
			return nil, err
		}
		s.Assurance = Assurance(s.AMR)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) mySessions(w http.ResponseWriter, r *http.Request) {
	current, _ := r.Context().Value(sessionKey{}).(string)
	list, err := m.sessionList(r.Context(), platform.CurrentUser(r).ID, current)
	if err != nil {
		platform.Error(w, 500, "Could not load sessions")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) revokeMySession(w http.ResponseWriter, r *http.Request) {
	n, err := m.endSessions(r.Context(), `id::text=$1 AND user_id=$2`, r.PathValue("id"), platform.CurrentUser(r).ID)
	if err != nil || n == 0 {
		platform.Error(w, 404, "Session not found")
		return
	}
	platform.Audit(m.DB, r, "auth.session.revoke", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// revokeUserSessions signs a user out everywhere.
func (m *Module) revokeUserSessions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) || !m.guardAdministrators(w, r, r.PathValue("id"), false) {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM sessions WHERE user_id::text=$1 AND token_hash<>$2`, id, digest(cookieValue(r, "wmi_session")))
	if err != nil {
		platform.Error(w, 500, "Could not revoke sessions")
		return
	}
	// A new epoch ends sign-ins under way, and what browsers whose session
	// ran out earlier still get (push notifications).
	if _, err = m.DB.Exec(r.Context(), `UPDATE users SET auth_epoch=auth_epoch+1 WHERE id::text=$1`, id); err != nil {
		platform.Error(w, 500, "Could not revoke sessions")
		return
	}
	// Signing someone out everywhere ends their personal API keys too: a
	// key minted from a stolen session would otherwise outlive it.
	keys, err := m.DB.Exec(r.Context(), revokeKeysSQL, id)
	if err != nil {
		platform.Error(w, 500, "Could not revoke API keys")
		return
	}
	platform.Audit(m.DB, r, "auth.session.revoke-all", id, fmt.Sprintf("%d sessions, %d API keys", tag.RowsAffected(), keys.RowsAffected()))
	platform.JSON(w, 200, map[string]int64{"revoked": tag.RowsAffected(), "apiKeys": keys.RowsAffected()})
}

// claimGroups reads a groups claim: a list of strings or one string.
func claimGroups(claims map[string]any, name string) []string {
	out, _ := claimGroupsChecked(claims, name)
	return out
}

// claimGroupsChecked also says whether the list is complete: a missing
// claim, a value of another type, or more than 1000 groups is not.
func claimGroupsChecked(claims map[string]any, name string) ([]string, bool) {
	out := []string{}
	complete := true
	switch v := claimValue(claims, name).(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" && len(s) <= 512 {
				out = append(out, s)
			} else {
				complete = false
			}
		}
	case string:
		if v != "" && len(v) <= 512 {
			out = append(out, v)
		}
	default:
		complete = false
	}
	if len(out) > 1000 {
		out, complete = out[:1000], false
	}
	return out, complete
}
