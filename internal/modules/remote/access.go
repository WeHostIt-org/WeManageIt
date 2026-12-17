package remote

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Access is a Connect grant (remote.connect): a principal may launch one
// connection, or every connection in a folder and the folders below it.
// It never grants more than the person already has: a launch also needs
// the Terminal permission on the connection's server.
type Access struct {
	ID    string `json:"id"`
	Scope string `json:"scope"`
	// ScopeID is the connection's or folder's ID (servers is the Servers
	// folder).
	ScopeID   string `json:"scopeId"`
	ScopeName string `json:"scopeName"`
	Principal string `json:"principal"`
	// Right is connect (open the connections) or watch (watch their live
	// sessions and recordings).
	Right     string    `json:"right"`
	Name      string    `json:"name"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// AccessInput grants Connect access: scope connection or folder, and the
// principal it applies to (user:<id> or group:<id>, the Everyone group
// included).
type AccessInput struct {
	Scope     string `json:"scope"`
	ScopeID   string `json:"scopeId"`
	Principal string `json:"principal"`
	// Right is connect (the default) or watch: a right of its own, which
	// Connect access does not give.
	Right string `json:"right"`
}

// person is the person making r with their own role: a request a right or
// permission raised to administrator does not count as an administrator's
// here.
func person(r *http.Request) platform.User {
	return personOf(r.Context())
}

func personOf(ctx context.Context) platform.User {
	u := platform.ContextUser(ctx)
	if d, ok := platform.DelegationFrom(ctx); ok {
		u.Role = d.Role
	}
	return u
}

// grants are the scopes the person's principals hold Connect access on,
// as "connection:<id>" and "folder:<id>".
func (m *Module) grants(ctx context.Context, u platform.User) (map[string]bool, error) {
	return m.grantsFor(ctx, u, "connect")
}

// grantsFor are the scopes the person's principals hold a right on.
func (m *Module) grantsFor(ctx context.Context, u platform.User, right string) (map[string]bool, error) {
	out := map[string]bool{}
	principals, err := m.principalsOf(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT scope,scope_id FROM remote_connection_access WHERE principal=ANY($1) AND tenant_id=$2 AND access=$3`, principals, int64(tenant.Of(ctx)), right)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var scope, id string
		if err = rows.Scan(&scope, &id); err != nil {
			return nil, err
		}
		out[scope+":"+id] = true
	}
	return out, rows.Err()
}

// granted reports whether grants cover c: the connection itself, its
// folder or a folder above it.
func granted(grants map[string]bool, folders map[string]Folder, c Connection) bool {
	if grants["connection:"+c.ID] {
		return true
	}
	if c.FolderID == ServersFolder {
		return grants["folder:"+ServersFolder]
	}
	for _, f := range ancestors(folders, c.FolderID) {
		if grants["folder:"+f] {
			return true
		}
	}
	return false
}

// reaches reports whether the person could open a Server terminal on the
// server anyway: administrators, and others with the Terminal permission
// there. The catalogue never shows a non-administrator a connection to a
// server they cannot already reach.
func (m *Module) reaches(ctx context.Context, u platform.User, envID string) bool {
	if u.Role == "admin" {
		return true
	}
	return m.Permits != nil && m.Permits(ctx, u.ID, "server:"+envID+":execute:terminal")
}

// mayConnect is the whole launch check for a non-administrator.
func (m *Module) mayConnect(ctx context.Context, u platform.User, c Connection, grants map[string]bool, folders map[string]Folder) bool {
	if u.Role == "admin" {
		return true
	}
	return granted(grants, folders, c) && m.reaches(ctx, u, c.EnvironmentID)
}

// checkPrincipal checks a principal exists in the tenant: user:<id> or
// group:<id>.
func (m *Module) checkPrincipal(ctx context.Context, p string) (string, error) {
	kind, id, ok := strings.Cut(strings.TrimSpace(p), ":")
	if !ok || !anyUUID.MatchString(id) || kind != "user" && kind != "group" {
		return "", errors.New("Choose a person or group")
	}
	id = strings.ToLower(id)
	var name string
	var err error
	if kind == "user" {
		err = m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`+m.usersHere(ctx, "users.id", 2), id, int64(tenant.Of(ctx))).Scan(&name)
	} else {
		err = m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE id::text=$1`+m.ownedBy(ctx, "iam_groups", "", 2), id, int64(tenant.Of(ctx))).Scan(&name)
	}
	if err != nil {
		return "", errors.New("Choose a person or group that exists")
	}
	return kind + ":" + id, nil
}

// principalNames names principals for the access list.
func (m *Module) principalNames(ctx context.Context, principals []string) map[string]string {
	out := map[string]string{}
	var users, groups []string
	for _, p := range principals {
		if id, ok := strings.CutPrefix(p, "user:"); ok {
			users = append(users, id)
		} else if id, ok := strings.CutPrefix(p, "group:"); ok {
			groups = append(groups, id)
		}
	}
	t := int64(tenant.Of(ctx))
	if rows, err := m.DB.Query(ctx, `SELECT 'user:'||id::text,username FROM users WHERE id::text=ANY($1)`+m.usersHere(ctx, "users.id", 3)+
		` UNION ALL SELECT 'group:'||id::text,name FROM iam_groups WHERE id::text=ANY($2)`+m.ownedBy(ctx, "iam_groups", "", 3), users, groups, t); err == nil {
		for rows.Next() {
			var p, n string
			if rows.Scan(&p, &n) == nil {
				out[p] = n
			}
		}
		rows.Close()
	}
	return out
}

func (m *Module) listAccess(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.scope,a.scope_id,a.principal,a.access,a.created_by,a.created_at,
 CASE WHEN a.scope='folder' AND a.scope_id='servers' THEN 'Servers'
  WHEN a.scope='folder' THEN COALESCE((SELECT f.name FROM remote_connection_folders f WHERE f.id::text=a.scope_id),'')
  ELSE COALESCE((SELECT c.name FROM remote_connections c WHERE c.id::text=a.scope_id),'') END
 FROM remote_connection_access a WHERE a.tenant_id=$1 ORDER BY a.created_at`, int64(tenant.Of(ctx)))
	if err != nil {
		platform.Error(w, 500, "Could not load Connect access")
		return
	}
	defer rows.Close()
	out := []Access{}
	principals := []string{}
	for rows.Next() {
		var a Access
		if err = rows.Scan(&a.ID, &a.Scope, &a.ScopeID, &a.Principal, &a.Right, &a.CreatedBy, &a.CreatedAt, &a.ScopeName); err != nil {
			platform.Error(w, 500, "Could not load Connect access")
			return
		}
		out = append(out, a)
		principals = append(principals, a.Principal)
	}
	rows.Close()
	names := m.principalNames(ctx, principals)
	servers, _, _ := m.agentServers(ctx)
	for i := range out {
		out[i].Name = names[out[i].Principal]
		if envID, ok := strings.CutPrefix(out[i].ScopeID, inventoryPrefix); ok && out[i].Scope == "connection" {
			out[i].ScopeName = servers[envID].Name
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) grant(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AccessInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.ScopeID = strings.TrimSpace(in.ScopeID)
	switch in.Scope {
	case "folder":
		if in.ScopeID != ServersFolder && (!anyUUID.MatchString(in.ScopeID) || !m.folderExists(ctx, in.ScopeID)) {
			platform.Error(w, 400, "Choose a folder that exists")
			return
		}
	case "connection":
		if _, err := m.one(ctx, in.ScopeID); err != nil {
			platform.Error(w, 400, "Choose a connection that exists")
			return
		}
	default:
		platform.Error(w, 400, "Grant access to a connection or a folder")
		return
	}
	if in.Right == "" {
		in.Right = "connect"
	}
	if in.Right != "connect" && in.Right != "watch" {
		platform.Error(w, 400, "Grant Connect or Watch access")
		return
	}
	principal, err := m.checkPrincipal(ctx, in.Principal)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.Principal = principal
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save Connect access")
		return
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO remote_connection_access(scope,scope_id,principal,created_by,tenant_id,access) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id,scope,scope_id,principal,access) DO UPDATE SET scope=EXCLUDED.scope RETURNING id::text`, in.Scope, in.ScopeID, in.Principal, platform.CurrentUser(r).Username, int64(tenant.Of(ctx)), in.Right).Scan(&id)
	if err != nil {
		platform.Error(w, 500, "Could not save Connect access")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.access.grant", "remote-access:"+id, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save Connect access")
		return
	}
	m.forgetGates()
	platform.JSON(w, 201, map[string]string{"id": id})
}

func (m *Module) revoke(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove Connect access")
		return
	}
	defer tx.Rollback(ctx)
	var before AccessInput
	err = tx.QueryRow(ctx, `DELETE FROM remote_connection_access WHERE id::text=$1 AND tenant_id=$2 RETURNING scope,scope_id,principal,access`, id, int64(tenant.Of(ctx))).Scan(&before.Scope, &before.ScopeID, &before.Principal, &before.Right)
	if err != nil {
		platform.Error(w, 404, "Access not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.access.revoke", "remote-access:"+id, "success", before, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove Connect access")
		return
	}
	m.forgetGates()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// sortConnections orders by name.
func sortConnections(list []Connection) {
	slices.SortStableFunc(list, func(a, b Connection) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
}

// principalsOf are a person's principals: user:<id>, Everyone and their
// groups, or an error when the groups could not be read.
func (m *Module) principalsOf(ctx context.Context, userID string) ([]string, error) {
	if m.Principals == nil {
		return []string{"user:" + userID}, nil
	}
	return m.Principals(ctx, userID)
}
