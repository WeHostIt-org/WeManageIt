package auth

import (
	"context"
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

// Role mappings grant instance roles from the groups a provider reports.
// A group matches only by its exact, stable identifier: never by a name
// that resembles a role. A rule grants administrator only when it says so
// explicitly. Users keep a role source: manual (set by an administrator),
// default (the viewer role new accounts start with) or provider:<id>.
// Mappings change only roles they own, and never lower a manual one.
const identitySchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS role_source text NOT NULL DEFAULT 'manual';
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
`

// RoleMapping grants a role to members of one provider group.
type RoleMapping struct {
	ID         string    `json:"id"`
	ProviderID string    `json:"providerId"`
	Provider   string    `json:"provider"`
	Group      string    `json:"group"`
	Role       string    `json:"role"`
	AllowAdmin bool      `json:"allowAdmin"`
	Note       string    `json:"note"`
	CreatedBy  string    `json:"createdBy"`
	CreatedAt  time.Time `json:"createdAt"`
}

// Evaluation is what a provider's rules give a set of groups.
type Evaluation struct {
	Matched []RoleMapping `json:"matched"`
	// Role is the highest role the matched rules grant; empty when none
	// match.
	Role string `json:"role"`
}

// Evaluate matches groups against a provider's rules exactly.
func Evaluate(rules []RoleMapping, providerID string, groups []string) Evaluation {
	ev := Evaluation{Matched: []RoleMapping{}}
	for _, rule := range rules {
		if rule.ProviderID != providerID || !slices.Contains(groups, rule.Group) {
			continue
		}
		if rule.Role == "admin" && !rule.AllowAdmin {
			continue
		}
		ev.Matched = append(ev.Matched, rule)
		if roleRank(rule.Role) > roleRank(ev.Role) {
			ev.Role = rule.Role
		}
	}
	return ev
}

// Decision is a user's role after a provider's mappings are applied.
type Decision struct {
	Role    string `json:"role"`
	Source  string `json:"source"`
	Changed bool   `json:"changed"`
	Reason  string `json:"reason"`
}

// Decide applies ownership: a mapping takes a role when it owns the
// current one or grants more, and gives back only a role it owns.
func Decide(role, source, providerID string, ev Evaluation) Decision {
	owner := "provider:" + providerID
	owned := source == owner
	d := Decision{Role: role, Source: source}
	switch {
	case ev.Role != "" && (owned || roleRank(ev.Role) > roleRank(role)):
		d.Role, d.Source = ev.Role, owner
		d.Reason = "Granted " + ev.Role + " by " + groupList(ev.Matched)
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

func groupList(rules []RoleMapping) string {
	groups := []string{}
	for _, r := range rules {
		groups = append(groups, r.Group)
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
	}
	return source
}

// mappings loads rules, all of them or one provider's.
func (m *Module) mappings(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, providerID string) ([]RoleMapping, error) {
	rows, err := q.Query(ctx, `SELECT r.id,r.provider_id,p.name,r.group_id,r.role,r.allow_admin,r.note,r.created_by,r.created_at FROM auth_role_mappings r JOIN auth_providers p ON p.id=r.provider_id
 WHERE $1='' OR r.provider_id::text=$1 ORDER BY p.name,r.group_id`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleMapping{}
	for rows.Next() {
		var r RoleMapping
		if err = rows.Scan(&r.ID, &r.ProviderID, &r.Provider, &r.Group, &r.Role, &r.AllowAdmin, &r.Note, &r.CreatedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// applyMappings records the groups a sign-in or sync reported and applies
// the provider's mappings. It never removes the last active administrator.
func (m *Module) applyMappings(ctx context.Context, tx pgx.Tx, userID, providerID string, groups []string, read bool) (Decision, error) {
	if read {
		if groups == nil {
			groups = []string{}
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_identities SET groups=$3,groups_at=now() WHERE user_id=$1 AND provider_id=$2`, userID, providerID, groups); err != nil {
			return Decision{}, err
		}
	}
	rules, err := m.mappings(ctx, tx, providerID)
	if err != nil {
		return Decision{}, err
	}
	var role, source string
	if err = tx.QueryRow(ctx, `SELECT role,role_source FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&role, &source); err != nil {
		return Decision{}, err
	}
	// Without group data, rules cannot be evaluated: leave the role as is.
	if !read && len(rules) == 0 && source != "provider:"+providerID {
		return Decision{Role: role, Source: source, Reason: "No mappings for this provider"}, nil
	}
	d := Decide(role, source, providerID, Evaluate(rules, providerID, groups))
	if !d.Changed {
		return d, nil
	}
	if role == "admin" && d.Role != "admin" {
		var others bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active' AND id<>$1)`, userID).Scan(&others); err != nil {
			return Decision{}, err
		}
		if !others {
			return Decision{Role: role, Source: source, Reason: "Kept administrator: this is the last active administrator"}, nil
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET role=$2,role_source=$3 WHERE id=$1`, userID, d.Role, d.Source); err != nil {
		return Decision{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('role-mapping','auth.mapping.apply',$1,$2)`, userID, d.Reason)
	return d, err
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
	ProviderID string `json:"providerId"`
	Group      string `json:"group"`
	Role       string `json:"role"`
	AllowAdmin bool   `json:"allowAdmin"`
	Note       string `json:"note"`
}

func (in *MappingInput) validate() error {
	in.Group = strings.TrimSpace(in.Group)
	switch {
	case in.Group == "" || len(in.Group) > 512:
		return errors.New("Enter the group's exact identifier (1–512 characters)")
	case roleRank(in.Role) == 0:
		return errors.New("Choose viewer, operator or admin")
	case in.Role == "admin" && !in.AllowAdmin:
		return errors.New("Granting administrator needs explicit confirmation (allowAdmin)")
	case len(in.Note) > 500:
		return errors.New("Keep the note to 500 characters")
	}
	return nil
}

func (m *Module) saveMapping(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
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
	if p.Directory.Groups == "" {
		platform.Error(w, 409, "Set the provider's group claim or attribute first, so sign-ins report groups")
		return
	}
	id := platform.ID()
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO auth_role_mappings(id,provider_id,group_id,role,allow_admin,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, p.ID, in.Group, in.Role, in.AllowAdmin && in.Role == "admin", in.Note, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 409, "This provider already maps that group")
		return
	}
	platform.Audit(m.DB, r, "auth.mapping.save", id, fmt.Sprintf("%s %s → %s", p.Name, in.Group, in.Role))
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeMapping(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM auth_role_mappings WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Mapping not found")
		return
	}
	platform.Audit(m.DB, r, "auth.mapping.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// SimulateInput tests rules: the saved ones, or a draft set, against a
// test subject (groups) and every identity's recorded groups.
type SimulateInput struct {
	ProviderID string          `json:"providerId"`
	Groups     []string        `json:"groups"`
	Rules      *[]MappingInput `json:"rules,omitempty"`
}

// Simulation is the outcome for the test subject and the users whose role
// would change.
type Simulation struct {
	Subject  Evaluation `json:"subject"`
	Affected []Affected `json:"affected"`
	// Unread counts this provider's identities without recorded groups:
	// they are evaluated at their next sign-in.
	Unread int `json:"unread"`
}

// Affected is a user whose role a rule set would change.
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
	if _, _, err := m.provider(r.Context(), in.ProviderID); err != nil {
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
		for i, x := range *in.Rules {
			if err := x.validate(); err != nil {
				platform.Error(w, 400, fmt.Sprintf("Rule %d: %s", i+1, err))
				return
			}
			rules = append(rules, RoleMapping{ID: fmt.Sprint("draft-", i+1), ProviderID: in.ProviderID, Group: x.Group, Role: x.Role, AllowAdmin: x.AllowAdmin})
		}
	}
	sim, err := m.simulate(r.Context(), in.ProviderID, rules, in.Groups)
	if err != nil {
		platform.Error(w, 500, "Could not simulate role mappings")
		return
	}
	platform.JSON(w, 200, sim)
}

func (m *Module) simulate(ctx context.Context, providerID string, rules []RoleMapping, groups []string) (Simulation, error) {
	sim := Simulation{Subject: Evaluate(rules, providerID, groups), Affected: []Affected{}}
	rows, err := m.DB.Query(ctx, `SELECT u.id,u.username,u.role,u.role_source,i.groups,i.groups_at IS NOT NULL FROM auth_identities i JOIN users u ON u.id=i.user_id
 WHERE i.provider_id::text=$1 ORDER BY u.username`, providerID)
	if err != nil {
		return sim, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Affected
		var source string
		var read bool
		if err = rows.Scan(&a.UserID, &a.Username, &a.Before, &source, &a.Groups, &read); err != nil {
			return sim, err
		}
		if !read {
			sim.Unread++
			continue
		}
		a.Decision = Decide(a.Before, source, providerID, Evaluate(rules, providerID, a.Groups))
		if a.Decision.Changed {
			sim.Affected = append(sim.Affected, a)
		}
	}
	return sim, rows.Err()
}

// reconcileMappings applies a provider's saved rules now to every identity
// with recorded groups, and reports what changed.
func (m *Module) reconcileMappings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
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
	rows, err := tx.Query(r.Context(), `SELECT u.id,u.username,u.role,i.groups FROM auth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider_id::text=$1 AND i.groups_at IS NOT NULL ORDER BY u.username`, providerID)
	if err != nil {
		platform.Error(w, 500, "Could not apply role mappings")
		return
	}
	type target struct {
		id, name, role string
		groups         []string
	}
	targets := []target{}
	for rows.Next() {
		var t target
		if err = rows.Scan(&t.id, &t.name, &t.role, &t.groups); err != nil {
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
		d, err := m.applyMappings(r.Context(), tx, t.id, providerID, t.groups, false)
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
	if _, err = tx.Exec(r.Context(), `UPDATE users SET role=$2,role_source='manual' WHERE id::text=$1`, id, in.Role); err != nil {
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
	ID          string            `json:"id"`
	Username    string            `json:"username"`
	Role        string            `json:"role"`
	RoleSource  string            `json:"roleSource"`
	Status      string            `json:"status"`
	Explanation []string          `json:"explanation"`
	Identities  []IdentityInfo    `json:"identities"`
	Workspaces  []WorkspaceAccess `json:"workspaces"`
	Sessions    []SessionInfo     `json:"sessions"`
	APIKeys     []KeyInfo         `json:"apiKeys"`
	TOTP        bool              `json:"totp"`
	Passkeys    int               `json:"passkeys"`
	Allowed     int               `json:"allowed"`
	// Denied lists operations the role may not call, administrator-only
	// ones first.
	Denied []Operation `json:"denied"`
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
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var a Access
	if err := m.DB.QueryRow(ctx, `SELECT id,username,role,role_source,status FROM users WHERE id::text=$1`, id).Scan(&a.ID, &a.Username, &a.Role, &a.RoleSource, &a.Status); err != nil {
		platform.Error(w, 404, "User not found")
		return
	}
	rules, err := m.mappings(ctx, m.DB, "")
	if err != nil {
		platform.Error(w, 500, "Could not load role mappings")
		return
	}
	a.Identities = []IdentityInfo{}
	rows, err := m.DB.Query(ctx, `SELECT p.id,p.name,p.kind,i.groups,i.groups_at,i.last_login FROM auth_identities i JOIN auth_providers p ON p.id=i.provider_id WHERE i.user_id=$1 ORDER BY p.name`, a.ID)
	if err == nil {
		for rows.Next() {
			var x IdentityInfo
			if rows.Scan(&x.ProviderID, &x.Provider, &x.Kind, &x.Groups, &x.GroupsAt, &x.LastLogin) == nil {
				x.Matched = []string{}
				for _, rule := range Evaluate(rules, x.ProviderID, x.Groups).Matched {
					x.Matched = append(x.Matched, rule.Group+" → "+rule.Role)
				}
				a.Identities = append(a.Identities, x)
			}
		}
		rows.Close()
	}
	a.Explanation = explain(a)
	a.Workspaces = []WorkspaceAccess{}
	if rows, err := m.DB.Query(ctx, `SELECT w.id,w.name,m.role,'direct membership' FROM workspace_members m JOIN workspaces w ON w.id=m.workspace_id WHERE m.user_id=$1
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
	case a.Status != "active":
		out = append(out, "The account is "+a.Status+": it cannot sign in or use API keys, whatever its role.")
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
	}
	return out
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
}

func (m *Module) sessionList(ctx context.Context, userID, current string) ([]SessionInfo, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,created_at,last_seen,expires_at,user_agent,address,method,token_hash=$2 FROM sessions WHERE user_id::text=$1 AND expires_at>now() ORDER BY last_seen DESC`, userID, current)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionInfo{}
	for rows.Next() {
		var s SessionInfo
		if err = rows.Scan(&s.ID, &s.CreatedAt, &s.LastSeen, &s.ExpiresAt, &s.UserAgent, &s.Address, &s.Method, &s.Current); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) mySessions(w http.ResponseWriter, r *http.Request) {
	list, err := m.sessionList(r.Context(), platform.CurrentUser(r).ID, digest(cookieValue(r, "wmi_session")))
	if err != nil {
		platform.Error(w, 500, "Could not load sessions")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) revokeMySession(w http.ResponseWriter, r *http.Request) {
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM sessions WHERE id::text=$1 AND user_id=$2`, r.PathValue("id"), platform.CurrentUser(r).ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Session not found")
		return
	}
	platform.Audit(m.DB, r, "auth.session.revoke", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// revokeUserSessions signs a user out everywhere.
func (m *Module) revokeUserSessions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM sessions WHERE user_id::text=$1 AND token_hash<>$2`, id, digest(cookieValue(r, "wmi_session")))
	if err != nil {
		platform.Error(w, 500, "Could not revoke sessions")
		return
	}
	platform.Audit(m.DB, r, "auth.session.revoke-all", id, fmt.Sprintf("%d sessions", tag.RowsAffected()))
	platform.JSON(w, 200, map[string]int64{"revoked": tag.RowsAffected()})
}

// claimGroups reads a groups claim: a list of strings or one string.
func claimGroups(claims map[string]any, name string) []string {
	out := []string{}
	switch v := claims[name].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" && len(s) <= 512 {
				out = append(out, s)
			}
		}
	case string:
		if v != "" && len(v) <= 512 {
			out = append(out, v)
		}
	}
	if len(out) > 1000 {
		out = out[:1000]
	}
	return out
}
