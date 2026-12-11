package search

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sections"
)

// Scope is what the person making a request may see. It is computed for
// every request from live permissions, never stored in the index: the
// index stores only what each document needs (ACL keys), so revoking
// access takes effect on the next query (§9.1–9.2).
//
// ACL keys:
//
//	public                    everyone signed in
//	role/<role>               at least that instance role
//	user/<id>                 that person
//	item/<kind>/<id>          a workspace item they can read (workspaces.ItemLevel > 0)
//	site/<id>                 a website they are a member of
//	workspace/<id>            a workspace they are a member of
//	<permission kind>/<id>    a resource they reach (platform.Reach, resource mode)
type Scope struct {
	// User has the caller's own role, never one a request was raised to.
	User platform.User
	// All is set for administrators: nothing is filtered.
	All bool
	// Restricted is set in resource mode, where grants narrow what the
	// role sees and also stand in for it on grantable types.
	Restricted bool
	reach      platform.Reach
	// req is the request the scope was built for, to ask the authorizer
	// about one operation (container logs).
	req *http.Request
	// reachAt builds the Reach at another level (write, execute) for
	// level-suffixed keys.
	reachAt    func(level string) platform.Reach
	levels     map[string]platform.Reach
	items      map[string]bool
	sites      map[string]bool
	workspaces map[string]bool
	allowed    []string
	// kinds are permission kinds the caller reaches wholly (outside
	// resource mode).
	kinds []string
	m     *Module
	// view is the person's sections, read for requests; a scope built
	// outside one (ScopeFor) hides nothing.
	view sections.Effective
	// tenant is the tenant the search acts in (tenant.Of of the request or
	// of ScopeFor's context), or 0 on the platform. Inside a tenant every
	// query is limited to that tenant's documents, whatever else the scope
	// allows; the platform searches every document, as Core's own reads do.
	tenant int64
}

// Tenant is the tenant the scope is limited to, 0 on the platform.
func (s *Scope) Tenant() int64 { return s.tenant }

// InTenant reports a scope inside a tenant other than the platform, where
// only sources that filter by tenant may answer.
func (s *Scope) InTenant() bool { return s.tenant > 1 }

func scopeTenant(ctx context.Context) int64 {
	if t := tenant.Of(ctx); t != tenant.Platform {
		return int64(t)
	}
	return 0
}

// typeShown says whether the person sees results of a type: its section
// is not hidden for them (sections.ForSearchType).
func (s *Scope) typeShown(name string) bool {
	return s.view.Visible(sections.ForSearchType(name))
}

// hiddenTypes are the registered types whose results the person does not
// see, for the entity query.
func (s *Scope) hiddenTypes() []string {
	if !s.view.Hides() {
		return nil
	}
	var out []string
	for _, t := range s.m.types.all() {
		if !s.typeShown(t.Name) {
			out = append(out, t.Name)
		}
	}
	return out
}

var roleRanks = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

func roleRank(r string) int { return roleRanks[r] }

// scope builds the caller's scope. Search handlers run as the caller (they
// are not list routes, so authorize never raises them), and use the real
// role through workspaces.Caller in case one ever is.
func (m *Module) scope(r *http.Request) (*Scope, error) {
	u := workspaces.Caller(r.Context())
	s := &Scope{User: u, m: m, req: r, tenant: scopeTenant(r.Context())}
	if m.DB != nil {
		if e, err := sections.ForUser(r.Context(), m.DB, u.ID); err == nil {
			s.view = e
		}
	}
	if u.Role == "admin" && !s.InTenant() {
		s.All = true
		return s, nil
	}
	s.reach = platform.Reaching(r, "read")
	s.reachAt = func(level string) platform.Reach { return platform.Reaching(r, level) }
	s.Restricted = !platform.Everything(s.reach)
	if err := s.load(r.Context()); err != nil {
		return nil, err
	}
	return s, nil
}

// ScopeFor builds a scope outside a request, from a user and a Reach (for
// in-process callers such as dashboards and tests).
func (m *Module) ScopeFor(ctx context.Context, u platform.User, reach platform.Reach) (*Scope, error) {
	s := &Scope{User: u, m: m, tenant: scopeTenant(ctx)}
	if u.Role == "admin" && !s.InTenant() {
		s.All = true
		return s, nil
	}
	if reach == nil {
		reach = func(string, string) bool { return true }
	}
	s.reach = reach
	s.Restricted = !platform.Everything(reach)
	return s, s.load(ctx)
}

func (s *Scope) load(ctx context.Context) error {
	var err error
	if s.items, err = visibleItems(ctx, s.m, s.User); err != nil {
		return err
	}
	s.workspaces = map[string]bool{}
	if hasTable(ctx, s.m.DB, "workspace_members") {
		rows, err := s.m.read.Query(ctx, `SELECT workspace_id::text FROM workspace_members WHERE user_id::text=$1`, s.User.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				s.workspaces[id] = true
			}
		}
		rows.Close()
	}
	s.sites = map[string]bool{}
	if hasTable(ctx, s.m.DB, "website_members") {
		rows, err := s.m.read.Query(ctx, `SELECT site_id::text FROM website_members WHERE user_id::text=$1`, s.User.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				s.sites[id] = true
			}
		}
		rows.Close()
	}
	// The caller's own keys are short lists.
	s.allowed = []string{"public", "user/" + s.User.ID}
	for r := range roleRanks {
		if roleRank(s.User.Role) >= roleRank(r) {
			s.allowed = append(s.allowed, "role/"+r)
		}
	}
	for id := range s.items {
		s.allowed = append(s.allowed, "item/"+id)
	}
	for id := range s.sites {
		s.allowed = append(s.allowed, "site/"+id)
	}
	for id := range s.workspaces {
		s.allowed = append(s.allowed, "workspace/"+id)
	}
	if !s.Restricted {
		// Outside resource mode the role decides: every resource of a
		// permission kind is reachable, so the kind stands for its keys.
		s.kinds = permissionKinds()
		return nil
	}
	// In resource mode the caller reaches what their grants allow: the
	// keys documents use are kept when Reach allows them.
	s.kinds = []string{}
	rows, err := s.m.read.Query(ctx, `SELECT DISTINCT k FROM (SELECT unnest(acl_any||acl_all) k FROM search_docs UNION ALL SELECT unnest(acl_any||acl_all) FROM search_blind) x
 WHERE split_part(k,'/',1)=ANY($1)`, permissionKinds())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && s.Allows(k) {
			s.allowed = append(s.allowed, k)
		}
	}
	return rows.Err()
}

// permissionKinds are the resource-mode permission kinds ACL keys use.
func permissionKinds() []string {
	return []string{"server", "stack", "repository", "checkout", "build", "registry", "swarm", "uptime-monitor", "status-page", "backup-policy"}
}

// Allows reports whether the caller holds one ACL key.
func (s *Scope) Allows(key string) bool {
	if s.All {
		return true
	}
	kind, id, ok := strings.Cut(key, "/")
	if !ok {
		return key == "public"
	}
	switch kind {
	case "role":
		return roleRank(s.User.Role) >= roleRank(id)
	case "user":
		return id != "" && id == s.User.ID
	case "item":
		return s.items[id]
	case "site":
		return s.sites[id]
	case "workspace":
		// Membership, never Reach: workspaces are not a resource-mode kind.
		return s.workspaces[id]
	}
	// A permission kind, optionally with a level suffix (stack/<id>:write).
	id, level, _ := strings.Cut(id, ":")
	if level != "" && level != "read" {
		if s.reachAt == nil {
			return !s.Restricted
		}
		if s.levels == nil {
			s.levels = map[string]platform.Reach{}
		}
		at, ok := s.levels[level]
		if !ok {
			at = s.reachAt(level)
			s.levels[level] = at
		}
		return at(kind, id)
	}
	return s.reach == nil || s.reach(kind, id)
}

// Sees reports whether the caller may see a document with these keys, the
// way the SQL predicate decides.
func (s *Scope) Sees(any, all []string, minRole string, grantable bool) bool {
	if s.All {
		return true
	}
	if roleRank(s.User.Role) < roleRank(minRole) && !(grantable && s.Restricted) {
		return false
	}
	for _, k := range all {
		if !s.Allows(k) {
			return false
		}
	}
	for _, k := range any {
		if s.Allows(k) {
			return true
		}
	}
	return false
}

// predicate is the SQL condition for documents (alias a) in scope, with
// its arguments numbered from next.
// Inside a tenant it also requires the document's tenant_id to be the
// scope's tenant, so no other tenant's or platform document can match.
func (s *Scope) predicate(a string, next int) (string, []any) {
	cond, args := s.aclPredicate(a, next)
	if s.InTenant() {
		cond = fmt.Sprintf("(%s AND %s.tenant_id=$%d)", cond, a, next+len(args))
		args = append(args, s.tenant)
	}
	return cond, args
}

func (s *Scope) aclPredicate(a string, next int) (string, []any) {
	if s.All {
		return "true", nil
	}
	// A key is held when its permission kind is wholly reachable (s.kinds)
	// or it is one of the caller's keys; documents have one or two keys.
	held := `(split_part(k,'/',1)=ANY($%[3]d::text[]) OR k=ANY($%[2]d::text[]))`
	return fmt.Sprintf(`(EXISTS(SELECT 1 FROM unnest(%[1]s.acl_any) k WHERE `+held+`) AND NOT EXISTS(SELECT 1 FROM unnest(%[1]s.acl_all) k WHERE NOT `+held+`)
 AND ((CASE %[1]s.min_role WHEN 'admin' THEN 3 WHEN 'operator' THEN 2 ELSE 1 END)<=$%[4]d OR (%[1]s.grantable AND $%[5]d)))`, a, next, next+1, next+2, next+3),
		[]any{s.allowed, s.kinds, roleRank(s.User.Role), s.Restricted}
}

// visibleItems lists the workspace items u may read ("kind/id"), as
// workspaces.ItemLevel decides one at a time: members get their role's
// level, folder owners write, restricted folders drop non-admins to their
// permissions, and folder or item permissions raise the level.
func visibleItems(ctx context.Context, m *Module, u platform.User) (map[string]bool, error) {
	out := map[string]bool{}
	if u.ID == "" || !hasTable(ctx, m.DB, "workspace_members") {
		return out, nil
	}
	groups := hasTable(ctx, m.DB, "workspace_groups")
	perms := hasTable(ctx, m.DB, "workspace_permissions")
	for _, k := range itemKinds {
		if !hasTable(ctx, m.DB, k.table) {
			continue
		}
		granted := "0"
		if perms {
			principal := `p.principal='user:'||$1`
			if groups {
				principal += ` OR p.principal IN (SELECT 'group:'||g.id::text FROM workspace_groups g WHERE g.workspace_id=i.workspace_id AND $1::uuid=ANY(g.members))`
			}
			granted = `COALESCE((SELECT max(CASE p.level WHEN 'write' THEN 3 WHEN 'run' THEN 2 ELSE 1 END) FROM workspace_permissions p
 WHERE (p.target_id=i.id OR p.target_id=i.folder_id) AND (` + principal + `)),0)`
		}
		rows, err := m.read.Query(ctx, `SELECT i.id::text FROM `+k.table+` i JOIN workspace_members wm ON wm.workspace_id=i.workspace_id AND wm.user_id::text=$1
 LEFT JOIN workspace_folders f ON f.id=i.folder_id
 WHERE GREATEST(CASE WHEN f.id IS NOT NULL AND $1::uuid=ANY(f.owners) THEN 3 WHEN f.id IS NOT NULL AND f.restricted AND wm.role<>'admin' THEN 0
  ELSE CASE wm.role WHEN 'admin' THEN 3 WHEN 'developer' THEN 3 WHEN 'operator' THEN 2 WHEN 'viewer' THEN 1 ELSE 0 END END,`+granted+`)>0`, u.ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				out[k.kind+"/"+id] = true
			}
		}
		rows.Close()
		if rows.Err() != nil {
			return nil, rows.Err()
		}
	}
	return out, nil
}

// itemKinds are the workspace item kinds and their tables (workspaces.Kinds).
var itemKinds = []struct{ kind, table string }{
	{"action", "actions"}, {"flow", "flows"}, {"app", "apps"}, {"procedure", "procedures"},
	{"schedule", "schedules"}, {"resource", "connection_resources"}, {"pipeline", "pipelines"},
}

func hasTable(ctx context.Context, db *pgxpool.Pool, name string) bool {
	var ok bool
	_ = db.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&ok)
	return ok
}
