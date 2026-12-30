// Package datatables gives each automation workspace data tables: a
// PostgreSQL database, one of the workspace's connection resources, that
// a workspace admin chooses together with its schemas (the search path).
// Runs query it with parameterized SQL through wmi.datatable, and Database
// Studio explores and edits its schemas, tables and rows. Core records
// which runs and people read and wrote each table, so tables are tracked
// as assets.
//
// Developers and workspace admins use Database Studio and the query API;
// runs use it as their user (operators and above); workspace admins choose
// the database. Queries run with a statement timeout and return at most
// 1000 rows. See docs/AUTOMATION-DATA-TABLES.md.
package datatables

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE workspace_datatables(workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
 resource_id uuid NOT NULL REFERENCES connection_resources(id) ON DELETE CASCADE,search_path text[] NOT NULL DEFAULT '{public}',
 configured_by uuid NOT NULL,configured_by_name text NOT NULL,configured_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE datatable_assets(workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,name text NOT NULL,
 reads integer NOT NULL DEFAULT 0,writes integer NOT NULL DEFAULT 0,last_read_at timestamptz,last_read_job uuid,last_read_by text NOT NULL DEFAULT '',
 last_write_at timestamptz,last_write_job uuid,last_write_by text NOT NULL DEFAULT '',PRIMARY KEY(workspace_id,name));
INSERT INTO module_migrations VALUES('datatables',1);`

// Limits of one request.
const (
	maxRows      = 1000
	queryTimeout = 30 * time.Second
	maxSQL       = 256 << 10
)

// Config is a workspace's data tables database.
type Config struct {
	Configured bool   `json:"configured"`
	ResourceID string `json:"resourceId"`
	Resource   string `json:"resource"`
	// SearchPath is the schemas unqualified names resolve in, first first.
	SearchPath   []string   `json:"searchPath"`
	ConfiguredBy string     `json:"configuredBy"`
	ConfiguredAt *time.Time `json:"configuredAt"`
	// Error says why the database cannot be used now.
	Error string `json:"error,omitempty"`
}

// ConfigInput chooses the database and its schemas.
type ConfigInput struct {
	ResourceID string   `json:"resourceId"`
	SearchPath []string `json:"searchPath"`
}

type Module struct {
	DB        *pgxpool.Pool
	Resources *connresources.Module
	Jobs      *jobs.Module
	// Written is told which tables a query or Database Studio wrote, so
	// pipelines that read them can refresh.
	Written func(ctx context.Context, workspace string, tables []string)
}

func New(ctx context.Context, db *pgxpool.Pool, resources *connresources.Module, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.datatables.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='datatables' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Resources: resources, Jobs: queue}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces/{id}/datatables", m.config)
	mux.HandleFunc("PUT /api/workspaces/{id}/datatables", m.configure)
	mux.HandleFunc("DELETE /api/workspaces/{id}/datatables", m.unconfigure)
	mux.HandleFunc("POST /api/workspaces/{id}/datatables/query", m.query)
	mux.HandleFunc("GET /api/workspaces/{id}/datatables/schema", m.introspect)
	mux.HandleFunc("GET /api/workspaces/{id}/datatables/rows", m.rows)
	mux.HandleFunc("POST /api/workspaces/{id}/datatables/rows", m.editRow)
	mux.HandleFunc("PUT /api/workspaces/{id}/datatables/rows", m.editRow)
	mux.HandleFunc("DELETE /api/workspaces/{id}/datatables/rows", m.editRow)
	mux.HandleFunc("POST /api/workspaces/{id}/datatables/change", m.change)
	mux.HandleFunc("GET /api/workspaces/{id}/datatables/assets", m.assets)
}

func rank(role string) int {
	return map[string]int{"viewer": 1, "operator": 2, "developer": 3, "admin": 4, "owner": 5}[role]
}

// caller resolves the caller's own role, 404 when they have none, and 403
// below need.
func (m *Module) caller(w http.ResponseWriter, r *http.Request, need string) (string, bool) {
	ws := r.PathValue("id")
	if !workspaces.Exists(r.Context(), m.DB, ws) {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	role := workspaces.Role(r.Context(), m.DB, ws, workspaces.Caller(r.Context()))
	if role == "" {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	if rank(role) < rank(need) {
		platform.Error(w, 403, "You do not have permission for this operation")
		return "", false
	}
	return role, true
}

func (m *Module) load(ctx context.Context, workspace string) (Config, string, error) {
	var c Config
	var at time.Time
	var userID string
	err := m.DB.QueryRow(ctx, `SELECT d.resource_id::text,r.name,d.search_path,d.configured_by_name,d.configured_at,d.configured_by::text
 FROM workspace_datatables d JOIN connection_resources r ON r.id=d.resource_id WHERE d.workspace_id::text=$1`, workspace).
		Scan(&c.ResourceID, &c.Resource, &c.SearchPath, &c.ConfiguredBy, &at, &userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{SearchPath: []string{}}, "", nil
	}
	c.Configured, c.ConfiguredAt = err == nil, &at
	return c, userID, err
}

// Connect opens a workspace's data tables database for another module,
// such as pipelines, as whoever configured it.
func (m *Module) Connect(ctx context.Context, workspace, job string) (*pgx.Conn, Config, error) {
	return m.connect(ctx, workspace, job)
}

// connect opens the workspace's database as whoever configured it, with
// its search path and a statement timeout.
func (m *Module) connect(ctx context.Context, workspace, job string) (*pgx.Conn, Config, error) {
	if err := netguard.Refused(); err != nil {
		return nil, Config{}, err
	}
	dsn, c, value, err := m.open(ctx, workspace, job)
	if err != nil {
		return nil, c, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, c, errors.New("The data tables resource is not a valid connection")
	}
	cfg.RuntimeParams["search_path"] = searchPath(c.SearchPath)
	cfg.RuntimeParams["statement_timeout"] = fmt.Sprint(queryTimeout.Milliseconds())
	cfg.RuntimeParams["application_name"] = "wemanageit-datatables"
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(cctx, cfg)
	if err != nil {
		return nil, c, fmt.Errorf("Could not connect to the data tables database: %s", scrub(err.Error(), value))
	}
	return conn, c, nil
}

// DSN is the connection of a workspace's data tables, as whoever
// configured it, for runs that attach the database (DuckDB).
func (m *Module) DSN(ctx context.Context, workspace, job string) (string, Config, error) {
	dsn, c, _, err := m.open(ctx, workspace, job)
	return dsn, c, err
}

func (m *Module) open(ctx context.Context, workspace, job string) (string, Config, map[string]any, error) {
	c, userID, err := m.load(ctx, workspace)
	if err != nil {
		return "", c, nil, errors.New("Could not load the workspace's data tables")
	}
	if !c.Configured {
		return "", c, nil, errors.New("This workspace has no data tables yet; a workspace admin chooses a PostgreSQL resource under Data tables")
	}
	value, kind, err := m.Resources.ResolveAs(ctx, workspace, userID, job, c.ResourceID)
	if err != nil {
		return "", c, nil, fmt.Errorf("The data tables resource %s cannot be used: %w", c.Resource, err)
	}
	if kind != "postgresql" {
		return "", c, nil, errors.New("Data tables are PostgreSQL databases")
	}
	opened, err := m.Resources.Open(ctx, kind, value)
	if err != nil {
		return "", c, nil, err
	}
	if m.Jobs != nil && job != "" {
		m.Jobs.Mask(ctx, job, opened.DSN)
	}
	if err := netguard.Refused(); err != nil {
		return "", c, nil, err
	}
	return opened.DSN, c, value, nil
}

// scrub removes a resource's secret-looking values from a message.
func scrub(message string, value map[string]any) string {
	if pw, ok := value["password"].(string); ok && len(pw) >= 4 {
		message = strings.ReplaceAll(message, pw, "[REDACTED]")
	}
	return message
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]{0,62}$`)

func searchPath(schemas []string) string {
	quoted := make([]string, 0, len(schemas))
	for _, s := range schemas {
		quoted = append(quoted, pgx.Identifier{s}.Sanitize())
	}
	return strings.Join(quoted, ",")
}

func (m *Module) config(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "viewer"); !ok {
		return
	}
	c, userID, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the workspace's data tables")
		return
	}
	if c.Configured {
		if _, _, err := m.Resources.ResolveAs(r.Context(), r.PathValue("id"), userID, "", c.ResourceID); err != nil {
			c.Error = err.Error()
		}
	}
	platform.JSON(w, 200, c)
}

func (m *Module) configure(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "admin"); !ok {
		return
	}
	var in ConfigInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.SearchPath) == 0 {
		in.SearchPath = []string{"public"}
	}
	if len(in.SearchPath) > 8 {
		platform.Error(w, 400, "Use at most 8 schemas")
		return
	}
	for _, s := range in.SearchPath {
		if !identifier.MatchString(s) {
			platform.Error(w, 400, "Schema names are letters, digits and underscores")
			return
		}
	}
	ctx := r.Context()
	ws := r.PathValue("id")
	u := workspaces.Caller(ctx)
	_, kind, err := m.Resources.ResolveAs(ctx, ws, u.ID, "", in.ResourceID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if kind != "postgresql" {
		platform.Error(w, 400, "Choose a PostgreSQL resource")
		return
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO workspace_datatables(workspace_id,resource_id,search_path,configured_by,configured_by_name) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(workspace_id) DO UPDATE SET resource_id=$2,search_path=$3,configured_by=$4,configured_by_name=$5,configured_at=now()`, ws, in.ResourceID, in.SearchPath, u.ID, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the data tables")
		return
	}
	platform.Audit(m.DB, r, "workspace.datatables.configure", ws, "success")
	m.config(w, r)
}

func (m *Module) unconfigure(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.caller(w, r, "admin"); !ok {
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM workspace_datatables WHERE workspace_id::text=$1`, r.PathValue("id"))
	platform.Audit(m.DB, r, "workspace.datatables.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, Config{SearchPath: []string{}})
}
