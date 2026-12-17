// Package remote is Remote Access's connection catalogue and launcher
// (docs/REMOTE-ACCESS.md). A connection is a target (an agent-managed
// server, or a host reached through one as its bastion), a protocol and a
// Credential reference; Core never stores or shows a secret here.
//
// Every agent-managed server has an automatic SSH connection in the
// Servers folder. Saved connections live in folders, carry tags, and can
// be starred per person. Launching one opens a Server terminal through
// the terminals module, so the Terminal permission, the server's
// restrictions, terminal settings, step-up and the terminal.create audit
// all apply as they do for any terminal; Connect access (remote.connect,
// granted here per connection or folder) is checked on top, and every
// launch is audited as remote.connection.launch.
//
// Every table is tenant-owned (internal/tenancy/registry.go) and queries
// filter by the request's tenant. Remote Access is closed inside tenants,
// like Terminals.
package remote

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// The protocols a connection may use. RA1 launches SSH; the others are
// catalogued now and launch in later phases (RA4 and RA5).
var protocols = map[string]int{"ssh": 22, "sftp": 22, "rdp": 3389, "vnc": 5900, "telnet": 23}

// Launchable reports whether this version can launch a protocol.
func Launchable(protocol string) bool { return protocol == "ssh" }

// ServersFolder is the automatic folder of every agent-managed server's
// SSH connection. Connect access granted on it covers all of them.
const ServersFolder = "servers"

// inventoryPrefix starts the ID of a server's automatic connection.
const inventoryPrefix = "server:"

// Module serves the catalogue.
type Module struct {
	DB *pgxpool.Pool
	// Principals are a person's principal names (user:<id>, the Everyone
	// group and their groups): auth.Module.Principals.
	Principals func(ctx context.Context, userID string) []string
	// Permits re-checks a resource grant such as
	// server:<id>:execute:terminal: auth.Module.Permits.
	Permits func(ctx context.Context, userID, grant string) bool
	// Jump connects through a server's agent to a host on its network:
	// agents.Module.Jump.
	Jump func(ctx context.Context, agentID, host string, port int) (net.Conn, error)
	// Resources and Service read a connection's Credential as the person
	// launching it, and record the use: the connresources module.
	Resources credentials.Resources
	Service   credentials.Service
	// Now is the clock; tests replace it.
	Now func() time.Time
	// tenantCols remembers other modules' tables that have tenant_id.
	tenantCols sync.Map
}

// The module's tables, all tenant-owned.
var tables = []string{"remote_connection_folders", "remote_connections", "remote_connection_access", "remote_favourites"}

const schema = `
CREATE TABLE IF NOT EXISTS remote_connection_folders(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,
 parent_id uuid REFERENCES remote_connection_folders(id) ON DELETE RESTRICT,created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS remote_connections(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,
 folder_id uuid REFERENCES remote_connection_folders(id) ON DELETE RESTRICT,
 protocol text NOT NULL CHECK(protocol IN ('ssh','sftp','rdp','vnc','telnet')),
 environment_id text NOT NULL,host text NOT NULL DEFAULT '',port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),
 login text NOT NULL DEFAULT '',workspace_id text NOT NULL DEFAULT '',credential_id text NOT NULL DEFAULT '',
 tags text[] NOT NULL DEFAULT '{}',description text NOT NULL DEFAULT '',created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS remote_connections_environment ON remote_connections(environment_id);
CREATE TABLE IF NOT EXISTS remote_connection_access(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 scope text NOT NULL CHECK(scope IN ('connection','folder')),scope_id text NOT NULL,principal text NOT NULL,
 created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS remote_favourites(user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 connection_id text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
`

// keys are the unique keys, made once tenant_id is there: a grant or a
// favourite is unique within its tenant.
const keys = `
CREATE UNIQUE INDEX IF NOT EXISTS remote_connection_access_key ON remote_connection_access(tenant_id,scope,scope_id,principal);
CREATE UNIQUE INDEX IF NOT EXISTS remote_favourites_key ON remote_favourites(tenant_id,user_id,connection_id);
`

// New creates the tables on first start and makes them tenant-owned.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.remote.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	// The module filters every query by tenant_id, so it needs the column
	// from the first start.
	for _, t := range tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, keys); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Now: time.Now}, nil
}

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/remote/connections", m.list)
	mux.HandleFunc("POST /api/remote/connections", m.create)
	mux.HandleFunc("GET /api/remote/connections/{id}", m.get)
	mux.HandleFunc("PUT /api/remote/connections/{id}", m.update)
	mux.HandleFunc("DELETE /api/remote/connections/{id}", m.remove)
	mux.HandleFunc("PUT /api/remote/connections/{id}/favourite", m.star)
	mux.HandleFunc("DELETE /api/remote/connections/{id}/favourite", m.unstar)
	mux.HandleFunc("POST /api/remote/folders", m.createFolder)
	mux.HandleFunc("PUT /api/remote/folders/{id}", m.updateFolder)
	mux.HandleFunc("DELETE /api/remote/folders/{id}", m.removeFolder)
	mux.HandleFunc("GET /api/remote/access", m.listAccess)
	mux.HandleFunc("POST /api/remote/access", m.grant)
	mux.HandleFunc("DELETE /api/remote/access/{id}", m.revoke)
}

var _ terminals.RemoteConnections = (*Module)(nil)

// usersHere is the filter for users of the caller's tenant: every user
// on the platform, members (not removed) in a tenant. col names the user
// ID column, arg the tenant's argument.
func (m *Module) usersHere(ctx context.Context, col string, arg int) string {
	a := "$" + strconv.Itoa(arg) + "::bigint"
	if v, ok := m.tenantCols.Load("tenant_members"); !ok || !v.(bool) {
		var has bool
		_ = m.DB.QueryRow(ctx, `SELECT to_regclass('tenant_members') IS NOT NULL`).Scan(&has)
		if !has {
			return " AND " + a + " IS NOT NULL"
		}
		m.tenantCols.Store("tenant_members", true)
	}
	return " AND (" + a + "=" + tenant.Platform.String() + " OR " + col + " IN (SELECT x.user_id FROM tenant_members x WHERE x.tenant_id=" + a + " AND x.removed_at IS NULL))"
}

// ownedBy is the tenant filter for another module's table, " AND
// <alias>.tenant_id=$<arg>", or "" while that table has no tenant_id yet
// (tenancy adopts it when Core starts, after this module's migration).
// Its own tables always have the column.
func (m *Module) ownedBy(ctx context.Context, table, alias string, arg int) string {
	if v, ok := m.tenantCols.Load(table); !ok || !v.(bool) {
		var has bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name='tenant_id' AND data_type='bigint')`, table).Scan(&has)
		if !has {
			// Asked again next time: adoption may add it meanwhile. The
			// argument is still used, so the query's parameters match.
			return " AND $" + strconv.Itoa(arg) + "::bigint IS NOT NULL"
		}
		m.tenantCols.Store(table, true)
	}
	if alias != "" {
		alias += "."
	}
	return " AND " + alias + "tenant_id=$" + strconv.Itoa(arg)
}
