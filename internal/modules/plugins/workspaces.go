package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Workspace-owned connections and scopes (API 6, items 1 and 2). An
// instance administrator enables a plugin for a workspace; that
// workspace's administrators then keep their own connections of it, and
// its members call them by their own role there (security 15: never the
// role a request was raised to). A connection's scopes, such as UniFi
// sites, can each be bound to a workspace, so one instance connection
// serves several customers. Records a plugin reports carry the
// connection's or scope's workspace.

const api6Schema = `ALTER TABLE plugin_connections ADD COLUMN IF NOT EXISTS workspace_id uuid;
ALTER TABLE plugin_tokens ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE plugin_tokens ADD COLUMN IF NOT EXISTS connection text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS plugin_workspaces(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,workspace_id uuid NOT NULL,
 private_networks boolean NOT NULL DEFAULT false,enabled_by text NOT NULL,enabled_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(plugin,workspace_id));
CREATE TABLE IF NOT EXISTS plugin_scopes(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,scope text NOT NULL,
 name text NOT NULL,workspace_id uuid,seen_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(plugin,connection,scope));`

// workspaceRank orders workspace roles; instance administrators are owners.
var workspaceRank = map[string]int{"viewer": 1, "operator": 2, "developer": 3, "admin": 4, "owner": 5}

// ownAdmin says whether the request's user is an instance administrator
// acting as themselves, not through a role a request was raised to.
func ownAdmin(ctx context.Context) bool { return workspaces.Caller(ctx).Role == "admin" }

// neededRole is the least workspace role that may call a handler on a
// workspace's connection: operator for reads, admin for writes and jobs,
// and admin for anything behind step-up or approval; workspaceRole moves a
// read up or a write down to operator.
func neededRole(h pluginkit.Handler) string {
	switch {
	case h.StepUp || h.Approval != nil:
		return "admin"
	case h.WorkspaceRole != "":
		return h.WorkspaceRole
	case h.Mode == "read":
		return "operator"
	}
	return "admin"
}

// Scope is a part of a connection, such as a UniFi site, as a handler
// sees it in ctx.scope.
type Scope struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Workspace is the workspace it is bound to, if any.
	Workspace string `json:"workspace,omitempty"`
}

// connGrant is what a caller may do with one connection and scope.
type connGrant struct {
	// Admin is an instance administrator acting as themselves.
	Admin bool
	// Workspace is the workspace the call is for: the scope's, else the
	// connection's; "" for the instance.
	Workspace string
	// Owner is the connection's own workspace; "" for an instance one.
	Owner string
	// Role is the caller's own role in Workspace.
	Role  string
	Scope *Scope
	// Private says the connection's own hosts may be on private networks:
	// always for an instance connection, and for a workspace's only when
	// an administrator allowed it when enabling the plugin there.
	Private bool
}

// errForbidden carries an HTTP status with its message.
type statusError struct {
	status int
	msg    string
}

func (e statusError) Error() string { return e.msg }

func refuse(status int, format string, a ...any) error {
	return statusError{status, fmt.Sprintf(format, a...)}
}

// writeErr answers a statusError with its status, anything else with 500.
func writeErr(w http.ResponseWriter, err error, fallback string) {
	var s statusError
	if errors.As(err, &s) {
		platform.Error(w, s.status, s.msg)
		return
	}
	platform.Error(w, 500, fallback)
}

// connectionOwner is a named connection's workspace ("" for an instance
// connection).
func (m *Module) connectionOwner(ctx context.Context, plugin, conn string) (string, error) {
	if conn == "" {
		return "", nil
	}
	var ws string
	err := m.DB.QueryRow(ctx, `SELECT COALESCE(workspace_id::text,'') FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, plugin, conn).Scan(&ws)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", refuse(404, "There is no such connection")
	}
	return ws, err
}

// enabled reports whether a plugin is enabled for a workspace, and whether
// its connections there may name private networks.
func (m *Module) enabled(ctx context.Context, plugin, ws string) (bool, bool) {
	var private bool
	err := m.DB.QueryRow(ctx, `SELECT private_networks FROM plugin_workspaces WHERE plugin=$1 AND workspace_id::text=$2`, plugin, ws).Scan(&private)
	return err == nil, private
}

// workspaceRole is the caller's own role in a workspace.
func (m *Module) workspaceRole(ctx context.Context, ws string) string {
	if m.Host.WorkspaceRole != nil {
		return m.Host.WorkspaceRole(ctx, ws)
	}
	return workspaces.CallerRole(ctx, m.DB, ws)
}

// authorize decides whether the caller may use a connection (and scope)
// of p with a handler needing role need ("" to only see it).
func (m *Module) authorize(ctx context.Context, p *Installed, conn, scope, need string) (connGrant, error) {
	g := connGrant{Admin: ownAdmin(ctx), Private: true}
	owner, err := m.connectionOwner(ctx, p.ID, conn)
	if err != nil {
		return g, err
	}
	g.Owner, g.Workspace = owner, owner
	if scope != "" {
		if p.Manifest.Connection.Scopes == nil || p.Manifest.API < 6 {
			return g, refuse(400, "%s has no scopes", p.Manifest.Name)
		}
		s := Scope{ID: scope}
		err := m.DB.QueryRow(ctx, `SELECT name,COALESCE(workspace_id::text,'') FROM plugin_scopes WHERE plugin=$1 AND connection=$2 AND scope=$3`, p.ID, conn, scope).Scan(&s.Name, &s.Workspace)
		if errors.Is(err, pgx.ErrNoRows) {
			return g, refuse(404, "The connection has no %s %q; refresh its list", strings.ToLower(p.Manifest.Connection.Scopes.Label), scope)
		}
		if err != nil {
			return g, err
		}
		g.Scope = &s
		if owner == "" && s.Workspace != "" {
			g.Workspace = s.Workspace
		}
	}
	if owner != "" {
		_, g.Private = m.enabled(ctx, p.ID, owner)
	}
	if g.Admin {
		return g, nil
	}
	if p.Manifest.API < 6 || g.Workspace == "" {
		return g, refuse(403, "Only administrators may use this connection")
	}
	if p.Manifest.Connection.Scopes != nil && g.Scope == nil && owner == "" {
		return g, refuse(403, "Choose a %s", strings.ToLower(p.Manifest.Connection.Scopes.Label))
	}
	if on, _ := m.enabled(ctx, p.ID, g.Workspace); !on {
		return g, refuse(403, "%s is not enabled for this workspace", p.Manifest.Name)
	}
	g.Role = m.workspaceRole(ctx, g.Workspace)
	if workspaceRank[g.Role] < workspaceRank[stronger(need, "viewer")] || g.Role == "" {
		if g.Role == "" {
			return g, refuse(403, "You are not a member of this connection's workspace")
		}
		return g, refuse(403, "This needs the %s role in the connection's workspace", need)
	}
	return g, nil
}

// stronger picks the stronger of two roles.
func stronger(a, b string) string {
	if workspaceRank[a] >= workspaceRank[b] {
		return a
	}
	return b
}

// memberPlugins lists the plugins enabled for workspaces the caller
// belongs to, for callers who are not administrators.
func (m *Module) memberPlugins(ctx context.Context) (map[string][]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT plugin,workspace_id::text FROM plugin_workspaces`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	type pair struct{ plugin, ws string }
	var all []pair
	for rows.Next() {
		var p pair
		if rows.Scan(&p.plugin, &p.ws) == nil {
			all = append(all, p)
		}
	}
	rows.Close()
	for _, p := range all {
		if m.workspaceRole(ctx, p.ws) != "" {
			out[p.plugin] = append(out[p.plugin], p.ws)
		}
	}
	return out, nil
}

// forMember is an installed plugin as a workspace member sees it: no
// instance connection values.
func forMember(p Installed) Installed {
	p.Values, p.Saved = map[string]string{}, []string{}
	return p
}

// checkWorkspaceHosts refuses, for a workspace's connection without
// private networks, addresses on private networks or this machine; with
// them, still this machine. Names are checked again by Deno's --deny-net
// and Core's guard when they resolve.
func checkWorkspaceHosts(mf *pluginkit.Manifest, values map[string]string, private bool) error {
	for _, raw := range mf.NamedURLs(values) {
		host := pluginkit.URLHost(raw)
		name := host
		if h, _, err := net.SplitHostPort(host); err == nil {
			name = h
		}
		name = strings.Trim(name, "[]")
		if strings.EqualFold(name, "localhost") || strings.HasSuffix(strings.ToLower(name), ".localhost") {
			return fmt.Errorf("%s is this machine, which a workspace's connection cannot reach", host)
		}
		ip, err := netip.ParseAddr(name)
		if err != nil {
			continue
		}
		ip = ip.Unmap()
		switch {
		case ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast():
			return fmt.Errorf("%s is this machine or link-local, which a workspace's connection cannot reach", host)
		case !private && (ip.IsPrivate() || sharedSpace.Contains(net.IP(ip.AsSlice()))):
			return fmt.Errorf("%s is on a private network; an administrator allows private networks when enabling %s for the workspace", host, mf.Name)
		}
	}
	return nil
}

// WorkspaceEnable is a workspace a plugin is enabled for.
type WorkspaceEnable struct {
	Workspace       string    `json:"workspace"`
	PrivateNetworks bool      `json:"privateNetworks"`
	EnabledBy       string    `json:"enabledBy"`
	EnabledAt       time.Time `json:"enabledAt"`
	Connections     int       `json:"connections"`
}

// WorkspaceEnableInput enables a plugin for a workspace.
type WorkspaceEnableInput struct {
	PrivateNetworks bool `json:"privateNetworks"`
}

func (m *Module) registerWorkspaces(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/{id}/approvals", m.listApprovals)
	mux.HandleFunc("GET /api/plugins/shared-connections", m.listShared)
	mux.HandleFunc("GET /api/plugins/{id}/workspaces", m.listEnabled)
	mux.HandleFunc("PUT /api/plugins/{id}/workspaces/{ws}", m.enable)
	mux.HandleFunc("DELETE /api/plugins/{id}/workspaces/{ws}", m.disable)
	mux.HandleFunc("GET /api/plugins/{id}/connections/{conn}/scopes", m.listScopes)
	mux.HandleFunc("POST /api/plugins/{id}/connections/{conn}/scopes/refresh", m.refreshScopes)
	mux.HandleFunc("PUT /api/plugins/{id}/connections/{conn}/scopes", m.bindScopes)
}

// instanceAdmin answers 403 unless the caller is an instance administrator
// acting as themselves.
func instanceAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !platform.RequireRole(w, r, "admin") {
		return false
	}
	if !ownAdmin(r.Context()) {
		platform.Error(w, 403, "Only instance administrators acting as themselves may do this")
		return false
	}
	return true
}

func (m *Module) listEnabled(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT w.workspace_id::text,w.private_networks,w.enabled_by,w.enabled_at,
 (SELECT count(*) FROM plugin_connections c WHERE c.plugin=w.plugin AND c.workspace_id=w.workspace_id) FROM plugin_workspaces w WHERE w.plugin=$1 ORDER BY w.enabled_at`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the workspaces")
		return
	}
	defer rows.Close()
	out := []WorkspaceEnable{}
	for rows.Next() {
		var e WorkspaceEnable
		if rows.Scan(&e.Workspace, &e.PrivateNetworks, &e.EnabledBy, &e.EnabledAt, &e.Connections) == nil {
			out = append(out, e)
		}
	}
	platform.JSON(w, 200, out)
}

// enable lets a workspace's administrators keep connections of a plugin.
// It needs step-up: it widens who reaches the plugin.
func (m *Module) enable(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	var in WorkspaceEnableInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if p.Manifest.API < 6 || !p.Manifest.Connection.Multiple {
		platform.Error(w, 400, p.Manifest.Name+" does not support workspace connections: that needs plugin API 6 and several connections")
		return
	}
	ws := r.PathValue("ws")
	if m.Host.WorkspaceExists != nil && !m.Host.WorkspaceExists(r.Context(), ws) {
		platform.Error(w, 404, "There is no such workspace")
		return
	}
	if m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO plugin_workspaces(plugin,workspace_id,private_networks,enabled_by) VALUES($1,$2,$3,$4)
 ON CONFLICT (plugin,workspace_id) DO UPDATE SET private_networks=EXCLUDED.private_networks`, p.ID, ws, in.PrivateNetworks, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 400, "Could not enable the plugin for that workspace")
		return
	}
	outcome := "success"
	if in.PrivateNetworks {
		outcome = "success; private networks allowed"
	}
	platform.Audit(m.DB, r, "plugin.workspace.enable", p.ID+"/"+ws, outcome)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// disable hides a workspace's connections from everyone but instance
// administrators and stops their schedules; they are kept.
func (m *Module) disable(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM plugin_workspaces WHERE plugin=$1 AND workspace_id::text=$2`, r.PathValue("id"), r.PathValue("ws"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "The plugin is not enabled for that workspace")
		return
	}
	m.unregisterWorkspace(r.Context(), r.PathValue("id"), r.PathValue("ws"))
	platform.Audit(m.DB, r, "plugin.workspace.disable", r.PathValue("id")+"/"+r.PathValue("ws"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ScopeBindings binds scopes of an instance connection to workspaces
// (scope ID to workspace ID; "" unbinds).
type ScopeBindings struct {
	Bindings map[string]string `json:"bindings"`
}

// Scopes lists a connection's scopes.
func (m *Module) Scopes(ctx context.Context, plugin, conn string) ([]Scope, error) {
	rows, err := m.DB.Query(ctx, `SELECT scope,name,COALESCE(workspace_id::text,'') FROM plugin_scopes WHERE plugin=$1 AND connection=$2 ORDER BY lower(name),scope`, plugin, conn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Scope{}
	for rows.Next() {
		var s Scope
		if rows.Scan(&s.ID, &s.Name, &s.Workspace) == nil {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}

// scoped loads the plugin and checks it has scopes.
func (m *Module) scoped(w http.ResponseWriter, r *http.Request) (Installed, bool) {
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return p, false
	}
	if p.Manifest.API < 6 || p.Manifest.Connection.Scopes == nil {
		platform.Error(w, 404, p.Manifest.Name+" has no scopes")
		return p, false
	}
	return p, true
}

// listScopes lists the scopes the caller may use: all of them for
// instance administrators and the members of the connection's workspace,
// otherwise those bound to workspaces the caller belongs to.
func (m *Module) listScopes(w http.ResponseWriter, r *http.Request) {
	p, ok := m.scoped(w, r)
	if !ok {
		return
	}
	conn := r.PathValue("conn")
	g, err := m.authorize(r.Context(), &p, conn, "", "")
	whole := err == nil
	if !whole && !errors.As(err, new(statusError)) {
		writeErr(w, err, "Could not check the connection")
		return
	}
	list, err := m.Scopes(r.Context(), p.ID, conn)
	if err != nil {
		platform.Error(w, 500, "Could not load the scopes")
		return
	}
	if whole && (g.Admin || g.Owner != "") {
		platform.JSON(w, 200, list)
		return
	}
	out := []Scope{}
	for _, s := range list {
		if _, err := m.authorize(r.Context(), &p, conn, s.ID, "operator"); err == nil {
			out = append(out, s)
		}
	}
	if len(out) == 0 && !whole {
		writeErr(w, refuse(403, "Only administrators may use this connection"), "")
		return
	}
	platform.JSON(w, 200, out)
}

// refreshScopes reads the connection's scopes from its source handler.
func (m *Module) refreshScopes(w http.ResponseWriter, r *http.Request) {
	p, ok := m.scoped(w, r)
	if !ok {
		return
	}
	conn := r.PathValue("conn")
	g, err := m.authorize(r.Context(), &p, conn, "", "admin")
	if err != nil {
		writeErr(w, err, "Could not check the connection")
		return
	}
	if !g.Admin && g.Owner == "" {
		platform.Error(w, 403, "Only instance administrators refresh an instance connection's scopes")
		return
	}
	list, err := m.RefreshScopes(withInvocation(r.Context(), invocation{Connection: conn, Caller: callerOf(r), Workspace: g.Workspace, WorkspaceRole: g.Role, Owner: g.Owner, Private: g.Private}), &p, conn)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, list)
}

// RefreshScopes runs a connection's scope source and keeps what it lists;
// scopes it no longer lists go, with their bindings.
func (m *Module) RefreshScopes(ctx context.Context, p *Installed, conn string) ([]Scope, error) {
	inv, _ := invocationFrom(ctx)
	inv.Connection, inv.ForCore = conn, true
	res, err := m.Run(withInvocation(ctx, inv), p.ID, p.Manifest.Connection.Scopes.Source, nil)
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	var listed []struct {
		ID   any    `json:"id"`
		Name string `json:"name"`
	}
	if json.Unmarshal(res.Result, &listed) != nil {
		return nil, errors.New("The scope source must return [{id, name}]")
	}
	if len(listed) > 1000 {
		return nil, errors.New("A connection has at most 1000 scopes")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	keep := []string{}
	for _, s := range listed {
		id := strings.TrimSpace(fmt.Sprint(s.ID))
		name := strings.TrimSpace(s.Name)
		if s.ID == nil || id == "" || len(id) > 200 || len(name) > 200 {
			return nil, errors.New("Each scope needs an id and a name of up to 200 characters")
		}
		if name == "" {
			name = id
		}
		keep = append(keep, id)
		if _, err := tx.Exec(ctx, `INSERT INTO plugin_scopes(plugin,connection,scope,name) VALUES($1,$2,$3,$4)
 ON CONFLICT (plugin,connection,scope) DO UPDATE SET name=EXCLUDED.name,seen_at=now()`, p.ID, conn, id, name); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM plugin_scopes WHERE plugin=$1 AND connection=$2 AND NOT (scope=ANY($3))`, p.ID, conn, keep); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return m.Scopes(ctx, p.ID, conn)
}

// bindScopes binds an instance connection's scopes to workspaces the
// plugin is enabled for.
func (m *Module) bindScopes(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	p, ok := m.scoped(w, r)
	if !ok {
		return
	}
	var in ScopeBindings
	if !platform.Decode(w, r, &in) {
		return
	}
	conn := r.PathValue("conn")
	owner, err := m.connectionOwner(r.Context(), p.ID, conn)
	if err != nil {
		writeErr(w, err, "Could not load the connection")
		return
	}
	if owner != "" {
		platform.Error(w, 400, "A workspace's connection keeps its scopes in that workspace")
		return
	}
	known := map[string]bool{}
	list, err := m.Scopes(r.Context(), p.ID, conn)
	if err != nil {
		platform.Error(w, 500, "Could not load the scopes")
		return
	}
	for _, s := range list {
		known[s.ID] = true
	}
	for scope, ws := range in.Bindings {
		if !known[scope] {
			platform.Error(w, 400, fmt.Sprintf("The connection has no scope %q; refresh its list", scope))
			return
		}
		if ws != "" {
			if on, _ := m.enabled(r.Context(), p.ID, ws); !on {
				platform.Error(w, 400, p.Manifest.Name+" is not enabled for workspace "+ws)
				return
			}
			var taken bool
			if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM plugin_tenant_scopes WHERE plugin=$1 AND connection=$2 AND scope=$3)`, p.ID, conn, scope).Scan(&taken); err != nil || taken {
				platform.Error(w, 409, fmt.Sprintf("A tenant has scope %q; take it back from the tenant first", scope))
				return
			}
		}
	}
	for scope, ws := range in.Bindings {
		var bound any
		if ws != "" {
			bound = ws
		}
		if _, err := m.DB.Exec(r.Context(), `UPDATE plugin_scopes SET workspace_id=$4 WHERE plugin=$1 AND connection=$2 AND scope=$3`, p.ID, conn, scope, bound); err != nil {
			platform.Error(w, 500, "Could not bind the scope")
			return
		}
		target := ws
		if target == "" {
			target = "the instance"
		}
		platform.Audit(m.DB, r, "plugin.scope.bind", p.ID+"/"+conn+"/"+scope, "success; "+target)
	}
	list, _ = m.Scopes(r.Context(), p.ID, conn)
	platform.JSON(w, 200, list)
}

// placeRun fills in where a run belongs (API 6): its connection's
// workspace, whether that connection's hosts may be on private networks,
// and the workspace the run is for. A workspace's connection runs only
// while the plugin is enabled there, except for an instance
// administrator's own call.
func (m *Module) placeRun(ctx context.Context, p *Installed, inv *invocation) error {
	inv.Private = true
	if p.Manifest.API < 6 || !p.Manifest.Connection.Multiple || inv.Connection == "" || inv.Install {
		return nil
	}
	owner, err := m.connectionOwner(ctx, p.ID, inv.Connection)
	if err != nil {
		return err
	}
	inv.Owner = owner
	if owner != "" {
		on, private := m.enabled(ctx, p.ID, owner)
		if !on && (inv.Caller == nil || inv.Caller.Role != "admin") {
			return fmt.Errorf("%s is not enabled for this connection's workspace", p.Manifest.Name)
		}
		inv.Private = private
	}
	if inv.Workspace == "" {
		inv.Workspace = owner
		if owner == "" && inv.Scope != nil {
			inv.Workspace = inv.Scope.Workspace
		}
	}
	return nil
}

// callerOf is the request's user as handlers see them, with their own
// role (security 15).
func callerOf(r *http.Request) *Caller {
	u := workspaces.Caller(r.Context())
	return &Caller{ID: u.ID, Username: u.Username, Role: u.Role, IP: platform.ClientAddress(r)}
}

// recordWorkspace is the workspace a record of a connection and scope
// belongs to: the scope's binding, else the connection's.
func (m *Module) recordWorkspace(ctx context.Context, plugin, conn, scope string) string {
	ws, _ := m.connectionOwner(ctx, plugin, conn)
	if ws == "" && scope != "" {
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(workspace_id::text,'') FROM plugin_scopes WHERE plugin=$1 AND connection=$2 AND scope=$3`, plugin, conn, scope).Scan(&ws)
	}
	return ws
}
