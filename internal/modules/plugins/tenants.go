package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/errsummary"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/secretref"
)

// Plugins inside tenants (API 24, docs/PLUGINS.md, "Plugins inside
// tenants"). A plugin's manifest says how tenants use it (tenancy.mode) and
// an administrator turns it on for one tenant at a time:
//
//   - without a mode it is the platform's only;
//   - instanced: the tenant's Owners and Admins keep connections of their
//     own, in tables of their own, so nothing on the platform (a page, a
//     Flow, a contribution, the inventory) ever finds one;
//   - scoped: the platform's connection answers, and every call carries one
//     of the scopes an administrator gave the tenant.
//
// A run for a tenant always knows its tenant (ctx.tenant). Its storage and
// secrets are the tenant's, its token acts inside the tenant only and as no
// more than an Operator there, it reaches public addresses the tenant may
// reach, and of the host functions it has those in tenantHost.

const tenantsSchema = `CREATE TABLE IF NOT EXISTS plugin_tenants(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,tenant_id bigint NOT NULL,
 enabled_by text NOT NULL,enabled_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(plugin,tenant_id));
CREATE TABLE IF NOT EXISTS plugin_tenant_connections(id uuid PRIMARY KEY,tenant_id bigint NOT NULL,plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,name text NOT NULL,
 connection text NOT NULL DEFAULT '',revision integer NOT NULL DEFAULT 1,tested_at timestamptz,test_ok boolean,test_error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(tenant_id,plugin,name));
CREATE TABLE IF NOT EXISTS plugin_tenant_scopes(plugin text NOT NULL,connection text NOT NULL,scope text NOT NULL,tenant_id bigint NOT NULL,
 PRIMARY KEY(plugin,connection,scope),UNIQUE(tenant_id,plugin,connection,scope),FOREIGN KEY(plugin,connection,scope) REFERENCES plugin_scopes(plugin,connection,scope) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS plugin_tenant_store(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,tenant_id bigint NOT NULL,key text NOT NULL,value jsonb NOT NULL,
 version bigint NOT NULL DEFAULT 1,size integer NOT NULL DEFAULT 0,updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(plugin,tenant_id,key));
CREATE TABLE IF NOT EXISTS plugin_tenant_secrets(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,tenant_id bigint NOT NULL,name text NOT NULL,value text NOT NULL,
 PRIMARY KEY(plugin,tenant_id,name));
ALTER TABLE plugin_tokens ADD COLUMN IF NOT EXISTS for_tenant bigint NOT NULL DEFAULT 1,ADD COLUMN IF NOT EXISTS for_role text NOT NULL DEFAULT '';`

// TenantHost is what plugins inside tenants need of the tenancy module.
// Without it no plugin runs for a tenant.
type TenantHost struct {
	// Name is a tenant's short name and name; its status is active,
	// suspended (read-only) or archived (nothing runs).
	Name func(ctx context.Context, id tenant.ID) (slug, name, status string, err error)
	// Egress are the outside hosts the tenant may reach, empty for every
	// public address.
	Egress func(ctx context.Context, id tenant.ID) ([]string, error)
	// Seal and Open keep a tenant's values with the tenant's own key.
	Seal func(ctx context.Context, id tenant.ID, purpose, row, plain string) (string, error)
	Open func(ctx context.Context, id tenant.ID, purpose, row, sealed string) (string, error)
	// Recheck fails once r's person no longer has the standing in their
	// tenant that r had; nil outside a tenant.
	Recheck func(r *http.Request) func(ctx context.Context) error
	// Audit writes an entry to the platform's trail and the tenant's own.
	Audit func(ctx context.Context, to tenant.ID, e platform.AuditEntry) error
}

const (
	tenantConnectionPurpose = "plugin connection"
	tenantSecretPurpose     = "plugin secret"
	// tenantStore is how much a plugin keeps for one tenant.
	tenantStore = 8 << 20
	// tenantRuns is how many handlers run at once for one tenant's people.
	tenantRuns = 4
)

// tenantHost are the host functions a run for a tenant has: its own
// storage, its log and its tenant's activity. The rest report to or change
// the platform.
var tenantHost = map[string]bool{"log": true, "store.get": true, "store.put": true, "store.delete": true, "store.list": true,
	"secrets.get": true, "secrets.put": true, "secrets.delete": true, "audit": true, "session.baseUrl": true}

// tenantRole is what the request's person is in their tenant, in the roles
// a manifest names.
func tenantRole(r *http.Request) string {
	switch {
	case tenant.Manages(r.Context(), ""):
		return "admin"
	case platform.CurrentUser(r).Role == "operator" || platform.CurrentUser(r).Role == "admin":
		return "operator"
	}
	return "viewer"
}

// forCore is ctx for Core's own reading of what is installed and for
// running a handler: the platform's work, with the tenant named in the
// invocation instead.
func forCore(ctx context.Context) context.Context { return tenant.AsPlatform(ctx) }

// TenantPlugin is a plugin as a tenant's list shows it.
type TenantPlugin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Icon    string `json:"icon"`
	Mode    string `json:"mode"`
	// Connections is how many of its own connections, or of the scopes it
	// was given, the tenant has.
	Connections int `json:"connections"`
	// Scopes is what a scoped plugin calls its scopes.
	Scopes string `json:"scopes,omitempty"`
}

// TenantScope is a scope of a platform connection an administrator may give
// a tenant.
type TenantScope struct {
	Connection     string `json:"connection"`
	ConnectionName string `json:"connectionName"`
	Scope          string `json:"scope"`
	Name           string `json:"name"`
	// Given says this tenant has it, and Taken that another tenant or a
	// workspace does.
	Given bool `json:"given"`
	Taken bool `json:"taken"`
}

// TenantPluginAccess is how one tenant uses an installed plugin.
type TenantPluginAccess struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Mode is instanced, scoped or "" for the platform only.
	Mode        string        `json:"mode"`
	On          bool          `json:"on"`
	Connections int           `json:"connections"`
	ScopeLabel  string        `json:"scopeLabel,omitempty"`
	Scopes      []TenantScope `json:"scopes"`
}

// TenantPluginInput turns a plugin on or off for a tenant, and says which
// scopes of a scoped one it has.
type TenantPluginInput struct {
	On     bool             `json:"on"`
	Scopes []TenantScopeRef `json:"scopes,omitempty"`
}

// TenantScopeRef names a scope of a connection.
type TenantScopeRef struct {
	Connection string `json:"connection"`
	Scope      string `json:"scope"`
}

func (m *Module) registerTenants(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tenants/{id}/plugins", m.tenantAccess)
	mux.HandleFunc("PUT /api/tenants/{id}/plugins/{plugin}", m.setTenantAccess)
	mux.HandleFunc("GET /api/tenant/plugins", m.tenantList)
	mux.HandleFunc("GET /api/tenant/plugins/{id}", m.tenantGet)
	mux.HandleFunc("GET /api/tenant/plugins/{id}/icons/{path...}", m.tenantIcon)
	mux.HandleFunc("GET /api/tenant/plugins/{id}/connections", m.tenantConnections)
	mux.HandleFunc("POST /api/tenant/plugins/{id}/connections", m.saveTenantConnection)
	mux.HandleFunc("PUT /api/tenant/plugins/{id}/connections/{conn}", m.saveTenantConnection)
	mux.HandleFunc("DELETE /api/tenant/plugins/{id}/connections/{conn}", m.removeTenantConnection)
	mux.HandleFunc("POST /api/tenant/plugins/{id}/connections/{conn}/test", m.testTenantConnection)
	mux.HandleFunc("POST /api/tenant/plugins/{id}/call/{handler}", m.tenantCall)
	mux.HandleFunc("POST /api/tenant/plugins/{id}/consoles/{console}/tickets", m.tenantConsoleTicket)
	mux.HandleFunc("GET /api/tenant/plugins/{id}/consoles/{console}/socket/{ticket}", m.consoleSocket)
}

// --- The platform's side ------------------------------------------------------

// tenantAccess lists every installed plugin with how one tenant uses it.
func (m *Module) tenantAccess(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	id, ok := m.namedTenant(w, r)
	if !ok {
		return
	}
	out, err := m.tenantAccessOf(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the plugins")
		return
	}
	platform.JSON(w, 200, out)
}

// namedTenant is the tenant a platform route names.
func (m *Module) namedTenant(w http.ResponseWriter, r *http.Request) (tenant.ID, bool) {
	n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	id := tenant.ID(n)
	if err == nil && id > tenant.Platform && m.Tenants.Name != nil {
		if _, _, _, err = m.Tenants.Name(r.Context(), id); err == nil {
			return id, true
		}
	}
	platform.Error(w, 404, "There is no such tenant")
	return 0, false
}

func (m *Module) tenantAccessOf(ctx context.Context, id tenant.ID) ([]TenantPluginAccess, error) {
	list, err := m.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	out := []TenantPluginAccess{}
	for i := range list {
		p := &list[i]
		a := TenantPluginAccess{ID: p.ID, Name: p.Manifest.Name, Mode: p.Manifest.TenantMode(), Scopes: []TenantScope{}}
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plugin_tenants WHERE plugin=$1 AND tenant_id=$2),(SELECT count(*) FROM plugin_tenant_connections WHERE plugin=$1 AND tenant_id=$2)`, p.ID, int64(id)).Scan(&a.On, &a.Connections); err != nil {
			return nil, err
		}
		a.On = a.On && a.Mode != ""
		if a.Mode == pluginkit.TenantScoped {
			a.ScopeLabel = p.Manifest.Connection.Scopes.Label
			rows, err := m.DB.Query(ctx, `SELECT s.connection,c.name,s.scope,s.name,COALESCE(t.tenant_id=$2,false),COALESCE(t.tenant_id<>$2,false) OR s.workspace_id IS NOT NULL
 FROM plugin_scopes s JOIN plugin_connections c ON c.plugin=s.plugin AND c.id::text=s.connection AND c.workspace_id IS NULL
 LEFT JOIN plugin_tenant_scopes t ON t.plugin=s.plugin AND t.connection=s.connection AND t.scope=s.scope WHERE s.plugin=$1 ORDER BY lower(c.name),lower(s.name),s.scope`, p.ID, int64(id))
			if err != nil {
				return nil, err
			}
			if a.Scopes, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (s TenantScope, err error) {
				err = row.Scan(&s.Connection, &s.ConnectionName, &s.Scope, &s.Name, &s.Given, &s.Taken)
				return s, err
			}); err != nil {
				return nil, err
			}
			a.Connections = 0
			for _, s := range a.Scopes {
				if s.Given {
					a.Connections++
				}
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// setTenantAccess turns a plugin on or off for a tenant. Off keeps what the
// tenant set up, and nothing of it runs.
func (m *Module) setTenantAccess(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	id, ok := m.namedTenant(w, r)
	if !ok {
		return
	}
	var in TenantPluginInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, _, err := m.Plugin(ctx, r.PathValue("plugin"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	mode := p.Manifest.TenantMode()
	if in.On && mode == "" {
		platform.Error(w, 400, p.Manifest.Name+" is for the platform only: its publisher has not made it for tenants")
		return
	}
	if len(in.Scopes) > 0 && (!in.On || mode != pluginkit.TenantScoped) {
		platform.Error(w, 400, "Only a plugin with shared connections, while it is on, gives a tenant scopes")
		return
	}
	if m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM plugin_tenant_scopes WHERE plugin=$1 AND tenant_id=$2`, p.ID, int64(id)); err != nil {
			return err
		}
		if !in.On {
			_, err := tx.Exec(ctx, `DELETE FROM plugin_tenants WHERE plugin=$1 AND tenant_id=$2`, p.ID, int64(id))
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO plugin_tenants(plugin,tenant_id,enabled_by) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.ID, int64(id), platform.CurrentUser(r).Username); err != nil {
			return err
		}
		for _, s := range in.Scopes {
			// A scope is one tenant's or one workspace's, never both.
			tag, err := tx.Exec(ctx, `INSERT INTO plugin_tenant_scopes(plugin,connection,scope,tenant_id) SELECT s.plugin,s.connection,s.scope,$4 FROM plugin_scopes s
 JOIN plugin_connections c ON c.plugin=s.plugin AND c.id::text=s.connection AND c.workspace_id IS NULL WHERE s.plugin=$1 AND s.connection=$2 AND s.scope=$3 AND s.workspace_id IS NULL ON CONFLICT DO NOTHING`, p.ID, s.Connection, s.Scope, int64(id))
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(409, "%q is gone, or another tenant or a workspace has it; reload and choose again", clip(s.Scope, 80))
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, err, "Could not save how the tenant uses the plugin")
		return
	}
	outcome := "off"
	if in.On {
		outcome = "on"
		if mode == pluginkit.TenantScoped {
			outcome += fmt.Sprintf("; %d scopes", len(in.Scopes))
		}
	}
	platform.Audit(m.DB, r, "plugin.tenant", p.ID+"/tenant "+id.String(), "success; "+outcome)
	out, err := m.tenantAccessOf(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the plugins")
		return
	}
	platform.JSON(w, 200, out)
}

// --- The tenant's side --------------------------------------------------------

// tenantOn says whether a plugin is on for a tenant.
func (m *Module) tenantOn(ctx context.Context, plugin string, id tenant.ID) (on bool, err error) {
	err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plugin_tenants WHERE plugin=$1 AND tenant_id=$2)`, plugin, int64(id)).Scan(&on)
	return on, err
}

const notForTenant = "Your tenant has no such plugin"

// tenantPlugin loads the plugin a tenant's route names, when it is on for
// the tenant. What is installed otherwise is not said.
func (m *Module) tenantPlugin(w http.ResponseWriter, r *http.Request) (Installed, tenant.ID, bool) {
	id := tenant.Of(r.Context())
	if id == tenant.Platform || m.Tenants.Name == nil {
		platform.Error(w, 404, notForTenant)
		return Installed{}, id, false
	}
	on, err := m.tenantOn(r.Context(), r.PathValue("id"), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the plugin")
		return Installed{}, id, false
	}
	if on {
		if p, _, err := m.Plugin(forCore(r.Context()), r.PathValue("id")); err == nil && p.Manifest.TenantMode() != "" {
			return p, id, true
		}
	}
	platform.Error(w, 404, notForTenant)
	return Installed{}, id, false
}

func (m *Module) tenantList(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), tenant.Of(r.Context())
	if id == tenant.Platform {
		platform.Error(w, 404, "Not found")
		return
	}
	counts := map[string][2]int{}
	var plugin string
	var own, scopes int
	rows, err := m.DB.Query(ctx, `SELECT t.plugin,(SELECT count(*) FROM plugin_tenant_connections c WHERE c.plugin=t.plugin AND c.tenant_id=$1),
 (SELECT count(*) FROM plugin_tenant_scopes s WHERE s.plugin=t.plugin AND s.tenant_id=$1) FROM plugin_tenants t WHERE t.tenant_id=$1`, int64(id))
	if err == nil {
		_, err = pgx.ForEachRow(rows, []any{&plugin, &own, &scopes}, func() error { counts[plugin] = [2]int{own, scopes}; return nil })
	}
	var list []Installed
	if err == nil {
		list, err = m.Plugins(forCore(ctx))
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the plugins")
		return
	}
	out := []TenantPlugin{}
	for _, p := range list {
		n, on := counts[p.ID]
		mode := p.Manifest.TenantMode()
		if !on || mode == "" {
			continue
		}
		t := TenantPlugin{ID: p.ID, Name: p.Manifest.Name, Summary: p.Manifest.Summary, Icon: p.Manifest.Icon, Mode: mode, Connections: n[0]}
		if mode == pluginkit.TenantScoped {
			t.Connections, t.Scopes = n[1], p.Manifest.Connection.Scopes.Label
		}
		out = append(out, t)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) tenantGet(w http.ResponseWriter, r *http.Request) {
	p, _, ok := m.tenantPlugin(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, Installed{ID: p.ID, Version: p.Version, Tier: p.Tier, Manifest: p.Manifest.ForTenant(tenantRole(r)), InstalledAt: p.InstalledAt, UpdatedAt: p.UpdatedAt,
		Configured: true, Values: map[string]string{}, Saved: []string{}, Reads: []HandlerRead{}, Operations: []Operation{}})
}

func (m *Module) tenantIcon(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := m.tenantPlugin(w, r); ok {
		m.icon(w, r.WithContext(forCore(r.Context())))
	}
}

// scopeSep parts the connection and the scope in what a tenant's page
// calls a scoped plugin's connection.
const scopeSep = "~"

// tenantConnections lists what a tenant's people choose from: their own
// connections, or the scopes the tenant was given.
func (m *Module) tenantConnections(w http.ResponseWriter, r *http.Request) {
	p, id, ok := m.tenantPlugin(w, r)
	if !ok {
		return
	}
	out, err := m.tenantConnectionList(r.Context(), &p, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the connections")
		return
	}
	if tenantRole(r) != "admin" {
		for i := range out {
			out[i].Values, out[i].Saved = map[string]string{}, []string{}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) tenantConnectionList(ctx context.Context, p *Installed, id tenant.ID) ([]NamedConnection, error) {
	if p.Manifest.TenantMode() == pluginkit.TenantScoped {
		// The scope's name is copied with the platform's own rights: the
		// tenant's reach no table of the platform's connections.
		rows, err := m.DB.Query(forCore(ctx), `SELECT t.connection,t.scope,s.name FROM plugin_tenant_scopes t JOIN plugin_scopes s ON s.plugin=t.plugin AND s.connection=t.connection AND s.scope=t.scope
 WHERE t.plugin=$1 AND t.tenant_id=$2 ORDER BY lower(s.name),t.scope`, p.ID, int64(id))
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(row pgx.CollectableRow) (NamedConnection, error) {
			c := NamedConnection{Configured: true, Values: map[string]string{}, Saved: []string{}, Reads: []HandlerRead{}}
			var conn, scope string
			err := row.Scan(&conn, &scope, &c.Name)
			c.ID = conn + scopeSep + scope
			return c, err
		})
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,connection,revision,tested_at,test_ok,test_error FROM plugin_tenant_connections WHERE plugin=$1 AND tenant_id=$2 ORDER BY lower(name),id`, p.ID, int64(id))
	if err != nil {
		return nil, err
	}
	sealed := []string{}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (NamedConnection, error) {
		c := NamedConnection{Reads: []HandlerRead{}}
		var s string
		err := row.Scan(&c.ID, &c.Name, &s, &c.Revision, &c.TestedAt, &c.TestOK, &c.TestError)
		sealed = append(sealed, s)
		return c, err
	})
	for i := range out {
		values, oerr := m.openTenantValues(ctx, id, out[i].ID, sealed[i])
		if oerr != nil {
			return nil, oerr
		}
		out[i].TestExplained = errsummary.Explain(out[i].TestError)
		out[i].Values, out[i].Saved, out[i].Configured = shownValues(p, values)
	}
	return out, err
}

func (m *Module) openTenantValues(ctx context.Context, id tenant.ID, conn, sealed string) (map[string]string, error) {
	values := map[string]string{}
	if sealed == "" {
		return values, nil
	}
	if m.Tenants.Open == nil {
		return nil, errors.New("The connection could not be decrypted")
	}
	plain, err := m.Tenants.Open(ctx, id, tenantConnectionPurpose, conn, sealed)
	if err != nil {
		return nil, errors.New("The connection could not be decrypted")
	}
	return values, json.Unmarshal([]byte(plain), &values)
}

// tenantValues reads one of a tenant's own connections.
func (m *Module) tenantValues(ctx context.Context, p *Installed, id tenant.ID, conn string) (map[string]string, bool, error) {
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT connection FROM plugin_tenant_connections WHERE plugin=$1 AND tenant_id=$2 AND id::text=$3`, p.ID, int64(id), conn).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, refuse(404, "There is no such connection")
	}
	if err != nil {
		return nil, false, err
	}
	values, err := m.openTenantValues(ctx, id, conn, sealed)
	if err != nil {
		return nil, false, err
	}
	_, _, configured := shownValues(p, values)
	return values, configured, nil
}

// ownsConnections checks a route that manages a tenant's own connections.
func (m *Module) ownsConnections(w http.ResponseWriter, r *http.Request) (Installed, tenant.ID, bool) {
	p, id, ok := m.tenantPlugin(w, r)
	if !ok {
		return p, id, false
	}
	if tenantRole(r) != "admin" {
		platform.Error(w, 403, "Only the tenant's Owners and Admins manage its connections")
		return p, id, false
	}
	if p.Manifest.TenantMode() != pluginkit.TenantInstanced {
		platform.Error(w, 400, p.Manifest.Name+" uses your provider's connection; there is nothing to set up here")
		return p, id, false
	}
	return p, id, true
}

// checkTenantValues checks what a tenant typed: nothing of the platform's
// may be named, and only addresses the tenant may reach.
func (m *Module) checkTenantValues(ctx context.Context, p *Installed, id tenant.ID, in, old map[string]string) (map[string]string, error) {
	fields := p.Manifest.Connection.Fields
	for _, f := range fields {
		if platformValue(in[f.ID]) {
			return nil, fmt.Errorf("%s: type the value itself; references are for the platform's connections", f.Label)
		}
	}
	if err := secretsFollowAddress(fields, in, old); err != nil {
		return nil, err
	}
	values, err := checkValues(fields, in, old)
	if err != nil {
		return nil, err
	}
	if err := checkRoutes(&p.Manifest, values); err != nil {
		return nil, err
	}
	return values, m.checkTenantHosts(ctx, &p.Manifest, id, values)
}

func platformValue(v string) bool { return secretref.Is(strings.TrimSpace(v)) }

// checkTenantHosts holds every address a tenant's connection reaches to
// public ones and to the tenant's list.
func (m *Module) checkTenantHosts(ctx context.Context, mf *pluginkit.Manifest, id tenant.ID, values map[string]string) error {
	if err := checkWorkspaceHosts(mf, values, false); err != nil {
		return errors.New("That address is on a private network or this machine; your connections reach public addresses only")
	}
	if m.Tenants.Egress == nil {
		return errors.New("What your tenant may reach is unknown")
	}
	hosts, err := m.Tenants.Egress(ctx, id)
	if err != nil {
		return errors.New("What your tenant may reach could not be read")
	}
	for _, route := range mf.Routes(values) {
		host := strings.TrimPrefix(route.Host, "*.")
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !netguard.HostAllowed(hosts, strings.Trim(host, "[]")) {
			return fmt.Errorf("Your tenant may not reach %s. Ask your provider to allow it", host)
		}
	}
	return nil
}

func (m *Module) saveTenantConnection(w http.ResponseWriter, r *http.Request) {
	p, id, ok := m.ownsConnections(w, r)
	if !ok {
		return
	}
	var in NamedConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		platform.Error(w, 400, "Name the connection, up to 80 characters")
		return
	}
	if m.Tenants.Seal == nil {
		platform.Error(w, 503, "Connections are unavailable")
		return
	}
	ctx, conn, old := r.Context(), r.PathValue("conn"), map[string]string{}
	added := conn == ""
	if added {
		conn = platform.ID()
	} else {
		var err error
		if old, _, err = m.tenantValues(ctx, &p, id, conn); err != nil {
			writeErr(w, err, "Could not load the connection")
			return
		}
	}
	values, err := m.checkTenantValues(ctx, &p, id, in.Values, old)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(values)
	sealed, err := m.Tenants.Seal(ctx, id, tenantConnectionPurpose, conn, string(raw))
	if err != nil {
		platform.Error(w, 500, "Could not protect the connection")
		return
	}
	revision := 1
	if added {
		_, err = m.DB.Exec(ctx, `INSERT INTO plugin_tenant_connections(id,tenant_id,plugin,name,connection) VALUES($1,$2,$3,$4,$5)`, conn, int64(id), p.ID, in.Name, sealed)
	} else {
		err = m.DB.QueryRow(ctx, `UPDATE plugin_tenant_connections SET name=$5,connection=$6,revision=revision+1,tested_at=NULL,test_ok=NULL,test_error=''
 WHERE plugin=$1 AND tenant_id=$2 AND id::text=$3 AND revision=$4 RETURNING revision`, p.ID, int64(id), conn, in.Revision, in.Name, sealed).Scan(&revision)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "The connection changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "plugin_tenant_connections_tenant_id_plugin_name_key") {
			platform.Error(w, 409, "Another connection already uses this name")
			return
		}
		if hit, over := platform.QuotaError(err); over {
			platform.Error(w, 409, hit.Message)
			return
		}
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	m.dropSessions(forCore(context.WithoutCancel(ctx)), p.ID, conn)
	m.auditIn(r, id, "plugin.connection", p.ID+"/"+conn, "success")
	platform.JSON(w, 200, map[string]any{"id": conn, "revision": revision})
}

func (m *Module) removeTenantConnection(w http.ResponseWriter, r *http.Request) {
	p, id, ok := m.ownsConnections(w, r)
	if !ok {
		return
	}
	ctx, conn := r.Context(), r.PathValue("conn")
	tag, err := m.DB.Exec(ctx, `DELETE FROM plugin_tenant_connections WHERE plugin=$1 AND tenant_id=$2 AND id::text=$3`, p.ID, int64(id), conn)
	if err != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "There is no such connection")
		return
	}
	wide := forCore(context.WithoutCancel(ctx))
	m.dropSessions(wide, p.ID, conn)
	_, _ = m.DB.Exec(wide, `DELETE FROM plugin_schedule_runs WHERE plugin=$1 AND connection=$2`, p.ID, conn)
	m.auditIn(r, id, "plugin.connection.delete", p.ID+"/"+conn, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) testTenantConnection(w http.ResponseWriter, r *http.Request) {
	p, id, ok := m.ownsConnections(w, r)
	if !ok {
		return
	}
	ctx, conn := r.Context(), r.PathValue("conn")
	_, configured, err := m.tenantValues(ctx, &p, id, conn)
	if err != nil {
		writeErr(w, err, "Could not load the connection")
		return
	}
	t := TestResult{At: time.Now()}
	switch {
	case p.Manifest.Connection.Test == "" || !configured:
		if t.OK = configured; !configured {
			t.Error = "Fill in the required settings"
		}
	default:
		res, err := m.runTenant(r, &p, id, conn, nil, "admin", p.Manifest.Connection.Test, nil)
		switch {
		case err != nil:
			t.Error = err.Error()
		case res.Error != "":
			t.Error = res.Error
		default:
			t.OK, t.Result = true, res.Result
		}
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_tenant_connections SET tested_at=$4,test_ok=$5,test_error=$6 WHERE plugin=$1 AND tenant_id=$2 AND id::text=$3`, p.ID, int64(id), conn, t.At, t.OK, t.Error)
	platform.JSON(w, 200, t)
}

// tenantCall runs a handler for a tenant's page.
func (m *Module) tenantCall(w http.ResponseWriter, r *http.Request) {
	p, id, ok := m.tenantPlugin(w, r)
	if !ok {
		return
	}
	var in CallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, handler, role := r.Context(), r.PathValue("handler"), tenantRole(r)
	h := p.Manifest.Handlers[handler]
	if !p.Manifest.TenantAllows(handler, "admin") {
		platform.Error(w, 404, fmt.Sprintf("%s offers tenants no %q", p.Manifest.Name, clip(handler, 80)))
		return
	}
	if !p.Manifest.TenantAllows(handler, role) {
		platform.Error(w, 403, "Your role in this tenant does not allow this")
		return
	}
	conn, scope := in.Connection, (*Scope)(nil)
	if p.Manifest.TenantMode() == pluginkit.TenantScoped {
		var err error
		if conn, scope, err = m.tenantScope(ctx, p.ID, id, in.Connection); err != nil {
			writeErr(w, err, "Could not check the connection")
			return
		}
	}
	if err := checkCallFields(&p.Manifest, handler, in.Args); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := p.Manifest.CheckConfirmed(handler, in.Args, in.Confirmed); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if h.Mode != "read" {
		// The gate lets a suspended tenant's calls through for its pages,
		// which read with this route too.
		if _, _, status, err := m.Tenants.Name(ctx, id); err != nil || status != "active" {
			platform.Error(w, 403, "This tenant is suspended, so it is read-only")
			return
		}
	}
	if h.StepUp && m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return
	}
	res, err := m.runTenant(r, &p, id, conn, scope, role, handler, in.Args)
	if err != nil {
		var s statusError
		if errors.As(err, &s) {
			platform.Error(w, s.status, s.msg)
			return
		}
		platform.Error(w, 409, err.Error())
		return
	}
	// The handler's logs are for whoever runs the platform.
	res.Logs = ""
	if h.Mode == "write" || res.File != nil || res.Secret != "" {
		outcome := "success"
		if res.Error != "" {
			outcome = clip("failure: "+res.Error, 300)
		}
		m.auditIn(r, id, "plugin.call", auditResource(p.ID, handler, h, in.Args), outcome)
	}
	platform.JSON(w, 200, res)
}

// tenantScope is the platform connection and scope a tenant's call names.
// The tenant's own row is what gives it: a call can name nothing else of
// the platform's connection.
func (m *Module) tenantScope(ctx context.Context, plugin string, id tenant.ID, named string) (string, *Scope, error) {
	c, s, _ := strings.Cut(named, scopeSep)
	conn, given := "", Scope{}
	err := m.DB.QueryRow(forCore(ctx), `SELECT t.connection,t.scope,s.name FROM plugin_tenant_scopes t JOIN plugin_scopes s ON s.plugin=t.plugin AND s.connection=t.connection AND s.scope=t.scope
 WHERE t.plugin=$1 AND t.tenant_id=$2 AND t.connection=$3 AND t.scope=$4`, plugin, int64(id), c, s).Scan(&conn, &given.ID, &given.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, refuse(404, "There is no such connection")
	}
	return conn, &given, err
}

// tenantConsoleTicket asks to watch a scoped plugin's console from inside a
// tenant. Nothing is ever typed there.
func (m *Module) tenantConsoleTicket(w http.ResponseWriter, r *http.Request) {
	p, id, ok := m.tenantPlugin(w, r)
	if !ok {
		return
	}
	var in ConsoleTicketInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := consoleArgs(in.Args); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The platform's own rules say whether a way in must be recorded.
	if m.mustRecord(w, r.WithContext(forCore(r.Context())), "") {
		return
	}
	t := consoleTicket{user: platform.CurrentUser(r).ID, session: m.sessionOf(r), plugin: p.ID, digest: p.Digest, console: r.PathValue("console"),
		conn: in.Connection, args: in.Args, expires: time.Now().Add(consoleTicketTTL), tenant: id, role: tenantRole(r)}
	c, err := m.tenantWatch(r.Context(), t)
	if err != nil {
		writeErr(w, err, "Could not check the console")
		return
	}
	m.giveTicket(w, t, "/api/tenant/plugins/", c.console.ID, false)
}

// tenantWatch checks that a tenant's person may watch the console now: the
// plugin is on, their tenant works and has the scope, their role is enough,
// and the connection's switch for the console is on.
func (m *Module) tenantWatch(ctx context.Context, t consoleTicket) (watching, error) {
	var out watching
	wide := forCore(ctx)
	p, own, err := m.Plugin(wide, t.plugin)
	if err != nil {
		return out, refuse(404, "%s", notForTenant)
	}
	if on, err := m.tenantOn(wide, p.ID, t.tenant); err != nil || !on || m.Tenants.Name == nil {
		return out, refuse(404, "%s", notForTenant)
	}
	c, ok := p.Manifest.ConsoleOf(t.console)
	if !ok || !p.Manifest.TenantWatches(c, "admin") {
		return out, refuse(404, "%s offers tenants no console %q", p.Manifest.Name, clip(t.console, 80))
	}
	if !p.Manifest.TenantWatches(c, t.role) {
		return out, refuse(403, "Your role in this tenant does not allow this")
	}
	if _, _, status, err := m.Tenants.Name(ctx, t.tenant); err != nil || status != "active" {
		return out, refuse(403, "This tenant is suspended, so its consoles are closed")
	}
	conn, scope, err := m.tenantScope(ctx, p.ID, t.tenant, t.conn)
	if err != nil {
		return out, err
	}
	// The switch alone: a plugin right is for the platform's people.
	if err := m.guard(wide, &p, "console:"+c.ID, pluginkit.Handler{Label: c.Label, EnabledBy: c.EnabledBy}, conn, own, nil, platform.User{}); err != nil {
		return out, refuse(403, "%s is turned off for tenants", c.Label)
	}
	c.Input = nil
	return watching{plugin: &p, own: own, console: c, conn: conn, tenantScope: scope}, nil
}

// auditIn records what a tenant's person did, in the platform's trail and in
// the tenant's own Activity.
func (m *Module) auditIn(r *http.Request, id tenant.ID, action, resource, outcome string) {
	if id <= tenant.Platform || m.Tenants.Audit == nil {
		platform.Audit(m.DB, r, action, resource, outcome)
		return
	}
	ctx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer stop()
	if err := m.Tenants.Audit(ctx, id, platform.Entry(r, action, resource, outcome, nil)); err != nil {
		slog.ErrorContext(ctx, "Audit: a tenant's entry could not be written", "action", action, "resource", resource, "error", err)
	}
}

// tenantSlots bounds what one tenant's people run at once, so they cannot
// take the memory every other handler needs.
var tenantSlots sync.Map

// runTenant runs a handler for the request's person in their tenant.
func (m *Module) runTenant(r *http.Request, p *Installed, id tenant.ID, conn string, scope *Scope, role, handler string, args map[string]any) (Result, error) {
	v, _ := tenantSlots.LoadOrStore(id, make(chan struct{}, tenantRuns))
	slots := v.(chan struct{})
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-r.Context().Done():
		return Result{}, r.Context().Err()
	case <-time.After(10 * time.Second):
		return Result{}, refuse(429, "Your tenant's plugins are busy; try again shortly")
	}
	c := callerOf(r)
	c.Role = "operator"
	if role == "viewer" {
		c.Role = "viewer"
	}
	inv := invocation{Connection: conn, Scope: scope, Caller: c, Tenant: id, WorkspaceRole: role, Uncounted: true}
	return m.Run(withInvocation(forCore(r.Context()), inv), p.ID, handler, args)
}

// tokenRole is the most a run's token does in its tenant.
func (inv invocation) tokenRole() string {
	switch {
	case inv.Tenant <= tenant.Platform:
		return ""
	case inv.Mode == "write" && inv.WorkspaceRole != "viewer":
		return "operator"
	}
	return "viewer"
}

// placeTenant fills in a run for a tenant: its tenant, and whose connection
// it uses. It runs only while the plugin is on for the tenant.
func (m *Module) placeTenant(ctx context.Context, p *Installed, inv *invocation) error {
	if on, err := m.tenantOn(ctx, p.ID, inv.Tenant); err != nil || !on || p.Manifest.TenantMode() == "" || m.Tenants.Name == nil {
		return errors.New(notForTenant)
	}
	slug, name, status, err := m.Tenants.Name(ctx, inv.Tenant)
	if err != nil || status == "archived" {
		return errors.New("Could not read the tenant")
	}
	inv.TenantInfo = map[string]string{"id": inv.Tenant.String(), "slug": slug, "name": name, "role": inv.WorkspaceRole}
	inv.TenantOwned = p.Manifest.TenantMode() == pluginkit.TenantInstanced
	if !inv.TenantOwned && inv.Scope == nil && !inv.ServesAll {
		return errors.New("A call for a tenant names one of its scopes")
	}
	inv.Private = !inv.TenantOwned
	return nil
}

// TokenTenant is the tenant a running handler's token acts in and the most
// it may do there, 0 for the platform (docs/TENANCY.md): a read handler
// reads, a write handler does what an Operator may, and neither more than
// the person it runs for.
func (m *Module) TokenTenant(ctx context.Context, token string) (tenant.ID, string) {
	var id int64
	var role string
	if m.DB.QueryRow(forCore(ctx), `SELECT for_tenant,for_role FROM plugin_tokens WHERE digest=$1 AND expires_at>now()`, tokenDigest(token)).Scan(&id, &role) != nil || tenant.ID(id) == tenant.Platform {
		return 0, ""
	}
	return tenant.ID(id), role
}

// tenantBackground starts the schedules of the tenants' own connections of
// p. They act for nobody, so ctx.wmi is empty.
func (m *Module) tenantBackground(ctx context.Context, running *sync.Map, p *Installed) {
	if p.Manifest.TenantMode() != pluginkit.TenantInstanced || m.Tenants.Name == nil {
		return
	}
	var wanted []*pluginkit.Schedule
	for i := range p.Manifest.Schedules {
		if s := &p.Manifest.Schedules[i]; p.Manifest.TenantAllows(s.Handler, "admin") {
			wanted = append(wanted, s)
		}
	}
	if len(wanted) == 0 {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.tenant_id FROM plugin_tenant_connections c JOIN plugin_tenants t ON t.plugin=c.plugin AND t.tenant_id=c.tenant_id WHERE c.plugin=$1`, p.ID)
	if err != nil {
		return
	}
	type own struct {
		conn string
		id   int64
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (o own, err error) { err = row.Scan(&o.conn, &o.id); return o, err })
	if err != nil {
		return
	}
	for _, o := range list {
		if _, _, status, err := m.Tenants.Name(ctx, tenant.ID(o.id)); err != nil || status == "archived" {
			continue
		}
		if _, configured, err := m.tenantValues(ctx, p, tenant.ID(o.id), o.conn); err != nil || !configured {
			continue
		}
		for _, s := range wanted {
			m.backgroundRun(ctx, running, p, invocation{Connection: o.conn, Tenant: tenant.ID(o.id), Nobody: true, Uncounted: true, Background: "schedule"}, s.Handler, s)
		}
	}
}

// --- A tenant's storage -------------------------------------------------------

func (m *Module) tenantStoreGet(ctx context.Context, plugin string, id tenant.ID, key string) (*Item, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	it := Item{Key: key}
	err := m.DB.QueryRow(ctx, `SELECT value,version FROM plugin_tenant_store WHERE plugin=$1 AND tenant_id=$2 AND key=$3`, plugin, int64(id), key).Scan(&it.Value, &it.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &it, err
}

// tenantStorePut is StorePut for a tenant's part of the storage.
func (m *Module) tenantStorePut(ctx context.Context, plugin string, id tenant.ID, key string, value json.RawMessage, version *int64) (next int64, err error) {
	if err := checkKey(key); err != nil {
		return 0, err
	}
	if !json.Valid(value) {
		return 0, errors.New("Store values must be JSON")
	}
	if len(value) > maxValue {
		return 0, errors.New("Store values are up to 1 MiB")
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var used int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size),0) FROM plugin_tenant_store WHERE plugin=$1 AND tenant_id=$2 AND key<>$3`, plugin, int64(id), key).Scan(&used); err != nil {
			return err
		}
		if used+int64(len(value)) > tenantStore {
			return errors.New("The plugin's storage for this tenant is full (8 MiB)")
		}
		args := []any{plugin, int64(id), key, value, len(value)}
		q := `INSERT INTO plugin_tenant_store(plugin,tenant_id,key,value,size) VALUES($1,$2,$3,$4,$5) ON CONFLICT(plugin,tenant_id,key) DO UPDATE SET value=$4,size=$5,version=plugin_tenant_store.version+1,updated_at=now() RETURNING version`
		switch {
		case version != nil && *version == 0:
			q = `INSERT INTO plugin_tenant_store(plugin,tenant_id,key,value,size) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING version`
		case version != nil:
			q, args = `UPDATE plugin_tenant_store SET value=$4,size=$5,version=version+1,updated_at=now() WHERE plugin=$1 AND tenant_id=$2 AND key=$3 AND version=$6 RETURNING version`, append(args, *version)
		}
		err := tx.QueryRow(ctx, q, args...).Scan(&next)
		if errors.Is(err, pgx.ErrNoRows) {
			return errStale
		}
		return err
	})
	return next, err
}

func (m *Module) tenantStoreDelete(ctx context.Context, plugin string, id tenant.ID, key string, version *int64) error {
	if err := checkKey(key); err != nil {
		return err
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM plugin_tenant_store WHERE plugin=$1 AND tenant_id=$2 AND key=$3 AND ($4::bigint IS NULL OR version=$4)`, plugin, int64(id), key, version)
	if err == nil && version != nil && tag.RowsAffected() == 0 {
		return errStale
	}
	return err
}

func (m *Module) tenantStoreList(ctx context.Context, plugin string, id tenant.ID, prefix, after string, limit int) ([]Item, error) {
	if limit <= 0 || limit > maxListResult {
		limit = maxListResult
	}
	rows, err := m.DB.Query(ctx, `SELECT key,value,version FROM plugin_tenant_store WHERE plugin=$1 AND tenant_id=$2 AND starts_with(key,$3) AND key>$4 ORDER BY key LIMIT $5`, plugin, int64(id), prefix, after, limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (it Item, err error) {
		err = row.Scan(&it.Key, &it.Value, &it.Version)
		return it, err
	})
	if out == nil {
		out = []Item{}
	}
	return out, err
}

func (m *Module) tenantSecretGet(ctx context.Context, plugin string, id tenant.ID, name string) (string, error) {
	if err := checkKey(name); err != nil {
		return "", err
	}
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT value FROM plugin_tenant_secrets WHERE plugin=$1 AND tenant_id=$2 AND name=$3`, plugin, int64(id), name).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return m.Tenants.Open(ctx, id, tenantSecretPurpose, plugin+"/"+name, sealed)
}

func (m *Module) tenantSecretPut(ctx context.Context, plugin string, id tenant.ID, name, value string) error {
	if err := checkKey(name); err != nil {
		return err
	}
	if len(value) > 64<<10 {
		return errors.New("Secrets are up to 64 KiB")
	}
	if value == "" {
		_, err := m.DB.Exec(ctx, `DELETE FROM plugin_tenant_secrets WHERE plugin=$1 AND tenant_id=$2 AND name=$3`, plugin, int64(id), name)
		return err
	}
	var many int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM plugin_tenant_secrets WHERE plugin=$1 AND tenant_id=$2 AND name<>$3`, plugin, int64(id), name).Scan(&many); err != nil {
		return err
	}
	if many >= 200 {
		return errors.New("A plugin keeps up to 200 secrets for a tenant")
	}
	sealed, err := m.Tenants.Seal(ctx, id, tenantSecretPurpose, plugin+"/"+name, value)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO plugin_tenant_secrets(plugin,tenant_id,name,value) VALUES($1,$2,$3,$4) ON CONFLICT(plugin,tenant_id,name) DO UPDATE SET value=$4`, plugin, int64(id), name, sealed)
	return err
}

// tenantHostCall answers the host functions of a run for a tenant
// (tenantHost), which all keep to that tenant.
func (m *Module) tenantHostCall(ctx context.Context, inv invocation, c hostCall) (any, bool, error) {
	version := func(i int) *int64 {
		var v *int64
		_ = c.arg(i, &v)
		return v
	}
	plugin, id := inv.Plugin.ID, inv.Tenant
	switch c.Fn {
	case "store.get":
		v, err := m.tenantStoreGet(ctx, plugin, id, c.str(0))
		return v, true, err
	case "store.put":
		var raw json.RawMessage
		if len(c.Args) > 1 {
			raw = c.Args[1]
		}
		v, err := m.tenantStorePut(ctx, plugin, id, c.str(0), raw, version(2))
		return map[string]int64{"version": v}, true, err
	case "store.delete":
		return nil, true, m.tenantStoreDelete(ctx, plugin, id, c.str(0), version(1))
	case "store.list":
		var limit int
		_ = c.arg(2, &limit)
		v, err := m.tenantStoreList(ctx, plugin, id, c.str(0), c.str(1), limit)
		return v, true, err
	case "secrets.get":
		v, err := m.tenantSecretGet(ctx, plugin, id, c.str(0))
		return v, true, err
	case "secrets.put":
		return nil, true, m.tenantSecretPut(ctx, plugin, id, c.str(0), c.str(1))
	case "secrets.delete":
		return nil, true, m.tenantSecretPut(ctx, plugin, id, c.str(0), "")
	}
	if !slices.Contains([]string{"log", "audit", "session.baseUrl"}, c.Fn) {
		return nil, true, fmt.Errorf("%s is not available in a tenant", c.Fn)
	}
	return nil, false, nil
}
