package inventory

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// Grants is what one person holds, loaded once per request (server.go
// builds it from auth): role, permission mode, rights, group
// memberships and explicit permissions on resources.
type Grants struct {
	UserID      string
	Admin       bool
	Resources   bool
	Transparent bool
	Rights      map[string]bool
	// Groups are the IAM groups the person belongs to.
	Groups []string
	// Permit reports an explicit permission (read, execute or write) on a
	// resource, whatever the mode.
	Permit func(kind, id, level string) bool
}

// Rights the inventory consults.
const (
	RightInventory      = "inventory.manage"
	RightInfrastructure = "infrastructure.admin"
	RightBackup         = "backup.operate"
	RightDeployment     = "deployment.operate"
	RightIacRead        = "iac.read"
	RightIacManage      = "iac.manage"
)

// resourceKinds are permission kinds of resource mode; userListed ones
// any role may list outside it (their list routes are "user").
var (
	resourceKinds = []string{"server", "stack", "swarm", "registry", "backup-policy", "uptime-monitor", "status-page", "procedure", "repository", "build", "checkout", "database"}
	userListed    = map[string]bool{"server": true, "swarm": true, "uptime-monitor": true, "status-page": true}
)

// viewer decides what one person may read (§11.1).
type viewer struct {
	g          Grants
	workspaces map[string]bool
	sites      map[string]bool
	fleets     map[string]bool
	// kube limits Kubernetes objects to namespaces per cluster; a cluster
	// absent here is not limited.
	kube map[string][]string
	// hidden are the keys of workspace items in restricted folders the
	// person may not read (folderItems), whatever else would show them.
	hidden map[string]bool
	// iac are the IaC projects whose Access list shows them to the person
	// (or that have none), for the iac permission kind.
	iac map[string]bool
}

// folderItems are the inventory kinds that are workspace items, which a
// folder can restrict, with their tables (workspaces.Kinds).
var folderItems = []struct{ kind, table string }{
	{"action", "actions"}, {"flow", "flows"}, {"app", "apps"}, {"procedure", "procedures"},
	{"schedule", "schedules"}, {"connection-resource", "connection_resources"}, {"pipeline", "pipelines"},
}

// loadHidden finds the workspace items in restricted folders the person
// may not read, as workspaces.ItemLevel decides one at a time: a folder's
// owners and the workspace's administrators read them, and so does a
// member with a permission on the item or its folder; nobody else does.
func (m *Module) loadHidden(ctx context.Context, userID string, into map[string]bool) {
	var tables []string
	rows, err := m.DB.Query(ctx, `SELECT table_name::text FROM information_schema.columns WHERE table_schema=current_schema() AND column_name='folder_id' AND table_name::text=ANY($1)`,
		func() []string {
			out := make([]string, 0, len(folderItems))
			for _, k := range folderItems {
				out = append(out, k.table)
			}
			return out
		}())
	if err != nil {
		return
	}
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			tables = append(tables, t)
		}
	}
	rows.Close()
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT to_regclass('workspace_folders') IS NOT NULL AND to_regclass('workspace_permissions') IS NOT NULL AND to_regclass('workspace_groups') IS NOT NULL`).Scan(&ok)
	if !ok {
		return
	}
	for _, k := range folderItems {
		if !slices.Contains(tables, k.table) {
			continue
		}
		rows, err := m.DB.Query(ctx, `SELECT i.id::text FROM `+k.table+` i JOIN workspace_folders f ON f.id=i.folder_id AND f.restricted
 LEFT JOIN workspace_members wm ON wm.workspace_id=i.workspace_id AND wm.user_id::text=$1
 WHERE NOT $1=ANY(f.owners::text[]) AND COALESCE(wm.role,'')<>'admin'
  AND (wm.role IS NULL OR NOT EXISTS(SELECT 1 FROM workspace_permissions p WHERE (p.target_id=i.id OR p.target_id=i.folder_id)
   AND (p.principal='user:'||$1 OR p.principal IN (SELECT 'group:'||g.id::text FROM workspace_groups g WHERE g.workspace_id=i.workspace_id AND $1=ANY(g.members::text[])))))`, userID)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				into[k.kind+":"+id] = true
			}
		}
		rows.Close()
	}
}

func (m *Module) viewerFor(r *http.Request) *viewer {
	return m.viewerOf(r.Context(), platform.CurrentUser(r))
}

func (m *Module) viewerOf(ctx context.Context, u platform.User) *viewer {
	v := &viewer{workspaces: map[string]bool{}, sites: map[string]bool{}, fleets: map[string]bool{}, kube: map[string][]string{}, hidden: map[string]bool{}, iac: map[string]bool{}}
	if m.GrantsFor != nil {
		v.g = m.GrantsFor(ctx, u)
	} else {
		v.g = Grants{UserID: u.ID, Admin: u.Role == "admin"}
	}
	if v.g.Rights == nil {
		v.g.Rights = map[string]bool{}
	}
	if v.g.Admin || u.ID == "" {
		return v
	}
	load := func(query string, into map[string]bool, args ...any) {
		rows, err := m.DB.Query(ctx, query, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				into[id] = true
			}
		}
	}
	load(`SELECT workspace_id::text FROM workspace_members WHERE user_id::text=$1`, v.workspaces, u.ID)
	load(`SELECT site_id::text FROM website_members WHERE user_id::text=$1`, v.sites, u.ID)
	load(`SELECT group_id::text FROM fleet_group_access WHERE user_id::text=$1`, v.fleets, u.ID)
	m.loadHidden(ctx, u.ID, v.hidden)
	principals := []string{"user:" + u.ID}
	for _, g := range v.g.Groups {
		principals = append(principals, "group:"+g)
	}
	if v.g.Rights[RightIacRead] || v.g.Rights[RightIacManage] {
		// Editions without IaC have no such table: nothing is shown.
		load(`SELECT id::text FROM iac_projects WHERE cardinality(access)=0 OR access && $1::text[]`, v.iac, principals)
	}
	if rows, err := m.DB.Query(ctx, `SELECT environment_id::text,namespaces FROM kube_access WHERE principal=ANY($1) AND (expires_at IS NULL OR expires_at>now())`, principals); err == nil {
		for rows.Next() {
			var env string
			var ns []string
			if rows.Scan(&env, &ns) == nil {
				if len(ns) == 0 {
					v.kube[env] = nil
					continue
				}
				if old, ok := v.kube[env]; !ok || old != nil {
					v.kube[env] = append(v.kube[env], ns...)
				}
			}
		}
		rows.Close()
	}
	return v
}

func (v *viewer) admin() bool { return v.g.Admin }

func (v *viewer) right(name string) bool { return v.g.Admin || v.g.Rights[name] }

// resource decides a resource-mode kind: in resource mode, the person's
// permissions (or transparency); outside it, the kinds every role lists,
// and the rest only with a permission or a right covering them.
func (v *viewer) resource(kind, id string) bool {
	if v.g.Admin {
		return true
	}
	if v.g.Resources {
		if v.g.Transparent {
			return true
		}
	} else if userListed[kind] {
		return true
	}
	switch kind {
	case "server", "swarm", "registry":
		if v.g.Rights[RightInfrastructure] {
			return true
		}
	case "backup-policy":
		if v.g.Rights[RightBackup] {
			return true
		}
	case "stack", "build", "checkout", "repository", "procedure":
		if v.g.Rights[RightDeployment] {
			return true
		}
	}
	return v.g.Permit != nil && v.g.Permit(kind, id, "read")
}

// row is what visibility needs of an asset.
type row struct {
	id, key, kind, permKind, permID, workspace string
	namespace                                  string
}

// can reports whether the person may read one asset. Derived assets
// (domains, endpoints, certificates) are decided by their neighbours.
func (v *viewer) can(a row) bool {
	if v.g.Admin {
		return true
	}
	// A workspace item in a restricted folder the person may not read
	// stays hidden, whatever its permission kind (procedures use theirs).
	if v.hidden[a.key] {
		return false
	}
	switch {
	case slices.Contains(resourceKinds, a.permKind):
		if !v.resource(a.permKind, a.permID) {
			return false
		}
		if a.kind == "k8s-object" || a.kind == "k8s-namespace" {
			if ns, limited := v.kube[a.permID]; limited && ns != nil && a.namespace != "" && !slices.Contains(ns, a.namespace) {
				return false
			}
		}
		return true
	case a.permKind == "website":
		return v.sites[a.permID]
	case a.permKind == "fleet":
		return v.fleets[a.permID] || v.right(RightInfrastructure)
	case a.permKind == "workspace":
		return v.workspaces[a.permID]
	case a.permKind == "infrastructure":
		return v.right(RightInfrastructure)
	case a.permKind == "iac":
		// Infrastructure as code: Read infrastructure as code, and the
		// project's Access list (permID is the project).
		return v.right(RightIacRead) && v.iac[a.permID]
	case a.permKind == "backup":
		return v.right(RightBackup)
	case a.permKind == "plugin":
		return v.right(RightInfrastructure)
	case a.permKind == "manual":
		if a.kind == "hardware" {
			return v.right(RightInventory) || v.right(RightInfrastructure)
		}
		return true
	case strings.HasPrefix(a.permKind, "bound:"):
		// A plugin asset bound to a Core asset is readable with it (§9.4);
		// permID is the bound resource kind's ID.
		return v.right(RightInfrastructure) || v.resource(strings.TrimPrefix(a.permKind, "bound:"), a.permID)
	}
	return false
}

// visibility is the set of asset IDs one person may read, nil meaning
// every asset. It is computed once per request (§11.1).
type visibility struct {
	all bool
	ids map[string]bool
}

func (s *visibility) has(id string) bool { return s.all || s.ids[id] }

// list returns the IDs, or nil for all.
func (s *visibility) list() []string {
	if s.all {
		return nil
	}
	out := make([]string, 0, len(s.ids))
	for id := range s.ids {
		out = append(out, id)
	}
	return out
}

// visible computes what the person may read among assets that are not
// removed (or every one with removed).
func (m *Module) visible(ctx context.Context, v *viewer) (*visibility, error) {
	if v.admin() {
		return &visibility{all: true}, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,key,kind,perm_kind,perm_id,COALESCE(workspace_id::text,''),COALESCE(facts->>'namespace','') FROM inventory_assets`)
	if err != nil {
		return nil, err
	}
	out := &visibility{ids: map[string]bool{}}
	var derived []string
	for rows.Next() {
		var a row
		if err := rows.Scan(&a.id, &a.key, &a.kind, &a.permKind, &a.permID, &a.workspace, &a.namespace); err != nil {
			rows.Close()
			return nil, err
		}
		if a.permKind == "workspace" && a.workspace != "" {
			a.permID = a.workspace
		}
		if a.permKind == "derived" {
			derived = append(derived, a.id)
			continue
		}
		if v.can(a) {
			out.ids[a.id] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(derived) == 0 {
		return out, nil
	}
	// Derived assets follow their neighbours, through derived chains too
	// (endpoint → domain → website).
	type pair struct{ a, b string }
	var links []pair
	er, err := m.DB.Query(ctx, `SELECT from_id::text,to_id::text FROM inventory_edges WHERE state='active' AND (from_id=ANY($1) OR to_id=ANY($1))`, derived)
	if err != nil {
		return nil, err
	}
	for er.Next() {
		var p pair
		if er.Scan(&p.a, &p.b) == nil {
			links = append(links, p)
		}
	}
	er.Close()
	isDerived := map[string]bool{}
	for _, id := range derived {
		isDerived[id] = true
	}
	for changed := true; changed; {
		changed = false
		for _, p := range links {
			for _, x := range [][2]string{{p.a, p.b}, {p.b, p.a}} {
				if isDerived[x[0]] && !out.ids[x[0]] && out.ids[x[1]] {
					out.ids[x[0]] = true
					changed = true
				}
			}
		}
	}
	return out, nil
}

// canWrite reports whether the person may change an asset's attributes,
// notes and edges (§11.2): administrators (and requests the Inventory
// management right raised), write permission on its resource, the right
// for its area, or a manager of the group that owns it (for criticality
// and stage, ownerOnly).
func (m *Module) canWrite(ctx context.Context, v *viewer, a row, ownerGroup string) bool {
	if v.g.Admin {
		return true
	}
	if a.permKind == "iac" {
		// Only with Manage infrastructure as code and the project's Access
		// list; the Inventory right does not reach IaC's assets.
		return v.g.Rights[RightIacManage] && v.iac[a.permID]
	}
	if v.g.Rights[RightInventory] {
		return true
	}
	if slices.Contains(resourceKinds, a.permKind) && v.g.Permit != nil && v.g.Permit(a.permKind, a.permID, "write") {
		return true
	}
	switch a.permKind {
	case "server", "swarm", "registry", "infrastructure", "fleet", "plugin":
		if v.g.Rights[RightInfrastructure] {
			return true
		}
	case "backup-policy", "backup":
		if v.g.Rights[RightBackup] {
			return true
		}
	case "workspace":
		var role string
		_ = m.DB.QueryRow(ctx, `SELECT role FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, a.permID, v.g.UserID).Scan(&role)
		if role == "admin" || role == "developer" {
			return true
		}
	}
	return ownerGroup != "" && m.managesGroup(ctx, v.g.UserID, ownerGroup)
}

// managesGroup reports whether the person is one of a group's managers.
func (m *Module) managesGroup(ctx context.Context, userID, groupID string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1 AND $2=ANY(managers))`, groupID, userID).Scan(&ok)
	return ok
}

// Readable reports which of the asset IDs a person may read, as the
// inventory's own lists decide; Search re-checks its hits with it.
func (m *Module) Readable(ctx context.Context, u platform.User, ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	vis, err := m.visible(ctx, m.viewerOf(ctx, u))
	if err != nil {
		return out
	}
	for _, id := range ids {
		if vis.has(id) {
			out[id] = true
		}
	}
	return out
}
