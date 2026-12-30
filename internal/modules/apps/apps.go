// Package apps stores full-code apps (a React, Svelte or plain TypeScript
// frontend with backend scripts and data tables), builds them, and serves
// them in a sandbox where only the page around them talks to Core.
package apps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/appbuild"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE apps(id uuid PRIMARY KEY,workspace_id uuid NOT NULL DEFAULT '` + workspaces.DefaultID + `',folder_id uuid,name text NOT NULL,
 description text NOT NULL DEFAULT '',path text NOT NULL,framework text NOT NULL,source text NOT NULL,version integer NOT NULL DEFAULT 1,
 access text NOT NULL DEFAULT 'members' CHECK(access IN ('members','anonymous')),run_as text NOT NULL DEFAULT 'publisher' CHECK(run_as IN ('publisher','viewer')),
 settings jsonb NOT NULL DEFAULT '{}',tables jsonb NOT NULL DEFAULT '[]',deployed_build uuid,publisher_id uuid,
 updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX apps_workspace_name ON apps(workspace_id,name);
CREATE UNIQUE INDEX apps_path ON apps(lower(path));
CREATE INDEX apps_folder ON apps(folder_id) WHERE folder_id IS NOT NULL;
CREATE TABLE app_builds(id uuid PRIMARY KEY,app_id uuid NOT NULL,version integer NOT NULL,preview boolean NOT NULL DEFAULT false,
 state text NOT NULL DEFAULT 'building',job_id uuid,backends text NOT NULL DEFAULT '',backend_names text[] NOT NULL DEFAULT '{}',types text NOT NULL DEFAULT '',
 error text NOT NULL DEFAULT '',created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz);
CREATE INDEX app_builds_app ON app_builds(app_id,created_at DESC);
CREATE TABLE app_build_files(build_id uuid NOT NULL REFERENCES app_builds(id) ON DELETE CASCADE,path text NOT NULL,content_type text NOT NULL,data bytea NOT NULL,PRIMARY KEY(build_id,path));
INSERT INTO settings(key,value) VALUES('apps','{"anonymous":false}') ON CONFLICT DO NOTHING;
INSERT INTO module_migrations VALUES('apps',1);`

// schemaGuests (version 2) lets apps admit guests from identity
// providers.
const schemaGuests = `
ALTER TABLE apps DROP CONSTRAINT IF EXISTS apps_access_check;
ALTER TABLE apps ADD CONSTRAINT apps_access_check CHECK(access IN ('members','anonymous','guests'));
INSERT INTO module_migrations VALUES('apps',2);`

// Table is a database table an app may use, through a connection in a
// shared secret.
type Table struct {
	// Name is how the app names it: table("orders").
	Name       string `json:"name"`
	Connection string `json:"connection"`
	// Dialect is postgresql or mysql.
	Dialect string `json:"dialect"`
	// Table is the table's name in the database, optionally schema.table.
	Table string `json:"table"`
	// Operations are select, insert, update and delete.
	Operations []string `json:"operations"`
	// Columns limits the columns the app reads and writes; empty for all.
	Columns []string `json:"columns"`
}

// Settings are an app's runtime settings.
type Settings struct {
	// EnvironmentID is the Docker server for backends in container
	// runtimes (Python).
	EnvironmentID string `json:"environmentId,omitempty"`
	// TimeoutSeconds bounds each backend call (default 60, at most 300).
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// GuestProviders are the identity providers whose guests a guests app
	// admits; GuestGroups, when set, admits only members of these groups
	// (exact values the provider reports).
	GuestProviders []string `json:"guestProviders,omitempty"`
	GuestGroups    []string `json:"guestGroups,omitempty"`
}

// App is a full-code app.
type App struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	FolderID    *string `json:"folderId"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	// Path is where the app is served: /apps/<path>.
	Path      string `json:"path"`
	Framework string `json:"framework"`
	Version   int    `json:"version"`
	// Access is members (signed-in workspace members), anonymous (anyone,
	// when anonymous apps are allowed) or guests (members, and guests
	// signed in through the providers in Settings.GuestProviders).
	Access string `json:"access"`
	// RunAs is publisher (backends run as whoever deployed the app) or
	// viewer (as the person using it, who must be an administrator).
	RunAs     string   `json:"runAs"`
	Settings  Settings `json:"settings"`
	Tables    []Table  `json:"tables"`
	Deployed  *Build   `json:"deployed,omitempty"`
	Publisher string   `json:"publisher"`
	// Draft is an app nobody saved yet: an AI Session's, which only its
	// previews use. It is in no list until it is saved.
	Draft bool `json:"draft,omitempty"`
	// Default is the app its workspace opens with.
	Default   bool      `json:"default,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
	Files     Files     `json:"files,omitempty"`
	Backends  []Backend `json:"backends,omitempty"`
	Builds    []Build   `json:"builds,omitempty"`
	deployed  *string
	publisher *string
}

// Files are an app's source files by path.
type Files map[string]string

// Backend is one of an app's backend scripts, with its inputs.
type Backend struct {
	Name    string          `json:"name"`
	File    string          `json:"file"`
	Runtime string          `json:"runtime"`
	Schema  *actions.Schema `json:"schema"`
}

// Build is a build of an app: deployed, or a preview.
type Build struct {
	ID         string     `json:"id"`
	Version    int        `json:"version"`
	Preview    bool       `json:"preview"`
	State      string     `json:"state"`
	JobID      *string    `json:"jobId"`
	Backends   []string   `json:"backends"`
	Error      string     `json:"error,omitempty"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

type Input struct {
	WorkspaceID string   `json:"workspaceId"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Path        string   `json:"path"`
	Framework   string   `json:"framework"`
	Files       Files    `json:"files"`
	Access      string   `json:"access"`
	RunAs       string   `json:"runAs"`
	Settings    Settings `json:"settings"`
	Tables      []Table  `json:"tables"`
	Version     int      `json:"version"`
	// Draft keeps a new app out of every list until it is saved without it.
	Draft bool `json:"draft,omitempty"`
}

type Module struct {
	DB      *pgxpool.Pool
	Vault   *platform.Vault
	Jobs    *jobs.Module
	Actions *actions.Module
	// Dir holds builds while they run.
	Dir string
	// Protect authenticates a signed-in user or API key.
	Protect func(http.Handler) http.Handler
	// Trash snapshots an item into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
	// Guests answers whether a guest account may use an app admitting
	// these providers' guests (and groups); IsGuest whether an account is
	// a guest; GuestProviders names the providers for sign-in buttons.
	Guests         func(ctx context.Context, userID string, providers, groups []string) bool
	IsGuest        func(ctx context.Context, userID string) bool
	GuestProviders func(ctx context.Context, ids []string) any
	// Permits checks a grant such as server:<id>:execute for someone
	// editing through a workspace role; nil refuses them Docker servers.
	Permits func(ctx context.Context, userID, grant string) bool
	// PrepareScript and PrepareFlow prepare runs of saved scripts and
	// Flows for the queries of drag-and-drop apps; Outcome follows one by
	// its reference.
	PrepareScript, PrepareFlow func(ctx context.Context, id string, args map[string]any, loose bool) (Starter, int, error)
	Outcome                    func(ctx context.Context, ref string) (state, message string, result json.RawMessage)
	// Draw has the Renderer add-on draw a page of Core; Send gives a drawn
	// report to Alerters.
	Draw     func(ctx context.Context, d Drawing) ([]byte, error)
	Send     func(ctx context.Context, f ReportFile) error
	drawings drawings
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, a *actions.Module, dir string) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.apps.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='apps' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='apps' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaGuests); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='apps' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaBuildAccess); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='apps' AND version=4)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaVisual); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, `ALTER TABLE apps ADD COLUMN IF NOT EXISTS draft boolean NOT NULL DEFAULT false`); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Actions: a, Dir: dir}
	queue.Handle("app.build", m.build)
	return m, nil
}

func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/apps", m.list)
	private.HandleFunc("POST /api/apps", m.save)
	private.HandleFunc("GET /api/apps/settings", m.settings)
	private.HandleFunc("PUT /api/apps/settings", m.settings)
	private.HandleFunc("GET /api/apps/templates", m.templates)
	private.HandleFunc("POST /api/apps/types", m.typesFor)
	private.HandleFunc("GET /api/apps/components", m.components)
	private.HandleFunc("GET /api/apps/recipients", m.recipients)
	private.HandleFunc("GET /api/apps/default", m.defaultApp)
	private.HandleFunc("GET /api/apps/{id}", m.get)
	private.HandleFunc("PUT /api/apps/{id}/default", m.setDefault)
	private.HandleFunc("POST /api/apps/{id}/query", m.tryQuery)
	private.HandleFunc("GET /api/apps/{id}/reports", m.reports)
	private.HandleFunc("POST /api/apps/{id}/reports", m.saveReport)
	private.HandleFunc("PUT /api/apps/{id}/reports/{report}", m.saveReport)
	private.HandleFunc("DELETE /api/apps/{id}/reports/{report}", m.deleteReport)
	private.HandleFunc("POST /api/apps/{id}/reports/{report}/send", m.sendReport)
	private.HandleFunc("PUT /api/apps/{id}", m.save)
	private.HandleFunc("DELETE /api/apps/{id}", m.remove)
	private.HandleFunc("POST /api/apps/{id}/deploy", m.deploy)
	private.HandleFunc("POST /api/apps/{id}/preview", m.preview)
	private.HandleFunc("GET /api/apps/{id}/builds", m.builds)
	private.HandleFunc("POST /api/apps/{id}/backends/{name}/test", m.testBackend)
	public.HandleFunc("GET /app-api/{path}/info", m.optional(m.info))
	public.HandleFunc("POST /app-api/{path}/backends/{name}", m.optional(m.callBackend))
	public.HandleFunc("POST /app-api/{path}/tables/{table}", m.optional(m.callTable))
	public.HandleFunc("POST /app-api/{path}/queries/{name}", m.optional(m.callQuery))
	public.HandleFunc("GET /render/apps/{id}", m.reportPage)
	public.HandleFunc("POST /render/apps/{id}/call", m.reportCall)
	public.HandleFunc("GET /app-files/{path}/{build}/{file...}", m.file)
}

const columns = `a.id,a.workspace_id,a.folder_id,a.name,a.description,a.path,a.framework,a.version,a.access,a.run_as,a.settings,a.tables,
 a.deployed_build::text,COALESCE(u.username,''),a.updated_at,a.updated_by,a.publisher_id::text,a.draft,a.is_default`

func scan(row pgx.Row) (App, error) {
	var a App
	var settings, tables []byte
	err := row.Scan(&a.ID, &a.WorkspaceID, &a.FolderID, &a.Name, &a.Description, &a.Path, &a.Framework, &a.Version, &a.Access, &a.RunAs, &settings, &tables,
		&a.deployed, &a.Publisher, &a.UpdatedAt, &a.UpdatedBy, &a.publisher, &a.Draft, &a.Default)
	_ = json.Unmarshal(settings, &a.Settings)
	_ = json.Unmarshal(tables, &a.Tables)
	if a.Tables == nil {
		a.Tables = []Table{}
	}
	return a, err
}

const from = ` FROM apps a LEFT JOIN users u ON u.id=a.publisher_id`

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+from+` WHERE ($1='' OR a.workspace_id::text=$1) AND NOT a.draft ORDER BY a.name`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load apps")
		return
	}
	out := []App{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read apps")
			return
		}
		out = append(out, a)
	}
	rows.Close()
	for i := range out {
		out[i].Deployed = m.buildOf(r.Context(), out[i].deployed)
	}
	platform.JSON(w, 200, out)
}

// load reads an app with its source.
func (m *Module) load(ctx context.Context, id string) (App, error) {
	var sealed string
	a, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+from+` WHERE a.id::text=$1`, id))
	if err != nil {
		return a, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT source FROM apps WHERE id::text=$1`, id).Scan(&sealed); err != nil {
		return a, err
	}
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &a.Files)
	}
	return a, err
}

func (m *Module) buildOf(ctx context.Context, id *string) *Build {
	if id == nil {
		return nil
	}
	b, err := scanBuild(m.DB.QueryRow(ctx, `SELECT `+buildColumns+` FROM app_builds WHERE id::text=$1`, *id))
	if err != nil {
		return nil
	}
	return &b
}

const buildColumns = `id,version,preview,state,job_id::text,backend_names,error,created_by,created_at,finished_at`

func scanBuild(row pgx.Row) (Build, error) {
	var b Build
	err := row.Scan(&b.ID, &b.Version, &b.Preview, &b.State, &b.JobID, &b.Backends, &b.Error, &b.CreatedBy, &b.CreatedAt, &b.FinishedAt)
	return b, err
}

// backends lists an app's backends with their inputs.
func backends(files Files) []Backend {
	out := []Backend{}
	for _, b := range appbuild.Backends(files) {
		out = append(out, Backend{Name: b.Name, File: b.File, Runtime: b.Runtime, Schema: actions.InferSchema(b.Runtime, b.Script, nil)})
	}
	return out
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	a, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "App not found")
		return
	}
	a.Deployed = m.buildOf(r.Context(), a.deployed)
	a.Backends = backends(a.Files)
	platform.JSON(w, 200, a)
}

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	appPath     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)
	identifier  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	tableName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}(\.[A-Za-z_][A-Za-z0-9_]{0,62})?$`)
	operations  = []string{"select", "insert", "update", "delete"}
)

func (in *Input) validate() error {
	in.Name, in.Description, in.Path = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.ToLower(strings.TrimSpace(in.Path))
	if in.Access == "" {
		in.Access = "members"
	}
	if in.RunAs == "" {
		in.RunAs = "publisher"
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || strings.Contains(in.Name, "/"):
		return errors.New("Use a name of 1–80 characters without a slash")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("Use a description of up to 500 characters")
	case !appPath.MatchString(in.Path):
		return errors.New("Use a path of lowercase letters, digits and dashes, such as sales-dashboard")
	case !slices.Contains(appbuild.Frameworks, in.Framework):
		return errors.New("Choose drag and drop, React, Svelte or vanilla")
	case in.Access != "members" && in.Access != "anonymous" && in.Access != "guests":
		return errors.New("Access is members, anonymous or guests")
	case in.Access == "guests" && (len(in.Settings.GuestProviders) == 0 || len(in.Settings.GuestProviders) > 10):
		return errors.New("Choose 1–10 identity providers whose guests may use the app")
	case in.Access == "guests" && in.RunAs == "viewer":
		return errors.New("Apps that admit guests run their backends as the publisher")
	case len(in.Settings.GuestGroups) > 50:
		return errors.New("Admit at most 50 guest groups")
	case in.RunAs != "publisher" && in.RunAs != "viewer":
		return errors.New("Backends run as the publisher or the viewer")
	case in.Access == "anonymous" && in.RunAs == "viewer":
		return errors.New("Anonymous apps run their backends as the publisher")
	case in.Settings.TimeoutSeconds < 0 || in.Settings.TimeoutSeconds > 300:
		return errors.New("Wait at most 300 seconds for a backend")
	case len(in.Tables) > 50:
		return errors.New("An app uses at most 50 tables")
	}
	if in.Access != "guests" {
		in.Settings.GuestProviders, in.Settings.GuestGroups = nil, nil
	}
	for _, id := range in.Settings.GuestProviders {
		if !uuidPattern.MatchString(id) {
			return errors.New("Guest providers are provider IDs")
		}
	}
	for _, g := range in.Settings.GuestGroups {
		if g == "" || len(g) > 512 {
			return errors.New("Name guest groups by their exact values, up to 512 characters")
		}
	}
	names := map[string]bool{}
	for i := range in.Tables {
		t := &in.Tables[i]
		if !identifier.MatchString(t.Name) || names[t.Name] {
			return errors.New("Give each table a unique name like a variable")
		}
		names[t.Name] = true
		if t.Dialect == "" {
			t.Dialect = "postgresql"
		}
		if t.Dialect != "postgresql" && t.Dialect != "mysql" {
			return errors.New("Tables are in PostgreSQL or MySQL")
		}
		if !tableName.MatchString(t.Table) || t.Connection == "" {
			return errors.New("Give table " + t.Name + " a connection and a table name such as public.orders")
		}
		if len(t.Operations) == 0 {
			t.Operations = []string{"select"}
		}
		for _, op := range t.Operations {
			if !slices.Contains(operations, op) {
				return errors.New("Operations are select, insert, update and delete")
			}
		}
		for _, c := range t.Columns {
			if !identifier.MatchString(c) {
				return errors.New("Column names are letters, digits and underscores")
			}
		}
	}
	if in.Files != nil {
		if err := validFiles(in.Framework, in.Files); err != nil {
			return err
		}
	}
	return nil
}

// validFiles checks an app's source, and a drag-and-drop app's screen.
func validFiles(framework string, files Files) error {
	if err := appbuild.Validate(files); err != nil {
		return err
	}
	if framework == "visual" {
		return appbuild.ValidateVisual(files)
	}
	return nil
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	r.Body = http.MaxBytesReader(w, r.Body, appbuild.MaxSource*2)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return
	}
	id := r.PathValue("id")
	if id != "" && in.Framework == "" {
		_ = m.DB.QueryRow(r.Context(), `SELECT framework FROM apps WHERE id::text=$1`, id).Scan(&in.Framework)
	}
	if id == "" && in.Files == nil {
		files, err := appbuild.Template(in.Framework, in.Name)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		in.Files = files
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	if id == "" && !workspaces.Exists(r.Context(), m.DB, in.WorkspaceID) {
		platform.Error(w, 400, "Workspace not found")
		return
	}
	if status, err := m.mayChange(r.Context(), id, &in); err != nil {
		platform.Error(w, status, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	settings, _ := json.Marshal(in.Settings)
	tables, _ := json.Marshal(in.Tables)
	var sealed any
	if in.Files != nil {
		raw, _ := json.Marshal(in.Files)
		sealed = m.Vault.Seal(string(raw))
	}
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO apps(id,workspace_id,name,description,path,framework,source,access,run_as,settings,tables,updated_by,draft)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, in.WorkspaceID, in.Name, in.Description, in.Path, in.Framework, sealed, in.Access, in.RunAs, settings, tables, u.Username, in.Draft)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE apps SET name=$2,description=$3,path=$4,source=COALESCE($5,source),access=$6,run_as=$7,settings=$8,tables=$9,
 version=version+1,updated_at=now(),updated_by=$10,draft=draft AND $12 WHERE id::text=$1 AND version=$11`, id, in.Name, in.Description, in.Path, sealed, in.Access, in.RunAs, settings, tables, u.Username, in.Version, in.Draft)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This app changed since you opened it. Reload it before saving.")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Another app already has this name in the workspace, or this path")
		return
	}
	platform.Audit(m.DB, r, "app.save", id, "success")
	a, err := m.load(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the app")
		return
	}
	a.Deployed = m.buildOf(r.Context(), a.deployed)
	a.Backends = backends(a.Files)
	platform.JSON(w, 200, a)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "App storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	id := r.PathValue("id")
	var draft bool
	_ = tx.QueryRow(r.Context(), `SELECT draft FROM apps WHERE id::text=$1`, id).Scan(&draft)
	// A restored app is not the workspace's default: another may be by then.
	_, _ = tx.Exec(r.Context(), `UPDATE apps SET is_default=false WHERE id::text=$1 AND is_default`, id)
	if m.Trash != nil && !draft {
		if err = m.Trash(r.Context(), tx, "app", id, platform.CurrentUser(r).Username); err != nil {
			platform.Error(w, 409, "The app changed or was deleted; reload first")
			return
		}
	}
	tag, err := tx.Exec(r.Context(), `DELETE FROM apps WHERE id::text=$1 AND version=$2`, id, in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The app changed or was deleted; reload first")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete the app")
		return
	}
	platform.Audit(m.DB, r, "app.delete", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) builds(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+buildColumns+` FROM app_builds WHERE app_id::text=$1 ORDER BY created_at DESC LIMIT 30`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load builds")
		return
	}
	defer rows.Close()
	out := []Build{}
	for rows.Next() {
		if b, err := scanBuild(rows); err == nil {
			out = append(out, b)
		}
	}
	platform.JSON(w, 200, out)
}

// AppSettings are the instance's app settings.
type AppSettings struct {
	// Anonymous lets apps be published to anyone, without signing in.
	Anonymous bool `json:"anonymous"`
}

func (m *Module) appSettings(ctx context.Context) AppSettings {
	var s AppSettings
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='apps'`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func (m *Module) settings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if r.Method == "PUT" {
		var in AppSettings
		if !platform.Decode(w, r, &in) {
			return
		}
		raw, _ := json.Marshal(in)
		if _, err := m.DB.Exec(r.Context(), `INSERT INTO settings(key,value) VALUES('apps',$1) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
			platform.Error(w, 500, "Could not save the settings")
			return
		}
		platform.Audit(m.DB, r, "app.settings", "apps", "success")
	}
	platform.JSON(w, 200, m.appSettings(r.Context()))
}

func (m *Module) templates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := map[string]Files{}
	for _, f := range appbuild.Frameworks {
		files, _ := appbuild.Template(f, "My app")
		out[f] = files
	}
	platform.JSON(w, 200, out)
}

// TypesInput asks for the "wmi" module's declarations for an app's files.
type TypesInput struct {
	Files  Files    `json:"files"`
	Tables []string `json:"tables"`
}

// Types are wmi.d.ts.
type Types struct {
	Types string `json:"types"`
}

// typesFor returns wmi.d.ts for source files, for the editor and the CLI.
func (m *Module) typesFor(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TypesInput
	r.Body = http.MaxBytesReader(w, r.Body, appbuild.MaxSource*2)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return
	}
	platform.JSON(w, 200, Types{Types: types(in.Files, in.Tables)})
}

// types are the "wmi" module's declarations.
func types(files Files, tables []string) string {
	var typed []appbuild.Typed
	for _, b := range backends(files) {
		t := appbuild.Typed{Name: b.Name}
		if b.Schema != nil {
			required := map[string]bool{}
			for _, n := range b.Schema.Required {
				required[n] = true
			}
			for _, n := range b.Schema.Names() {
				t.Params = append(t.Params, appbuild.Param{Name: n, Type: tsType(b.Schema.Properties[n]), Optional: !required[n]})
			}
		}
		typed = append(typed, t)
	}
	return appbuild.Types(typed, tables)
}

func tsType(s *actions.Schema) string {
	if s == nil {
		return "unknown"
	}
	if len(s.Enum) > 0 {
		parts := []string{}
		for _, v := range s.Enum {
			raw, _ := json.Marshal(v)
			parts = append(parts, string(raw))
		}
		return strings.Join(parts, " | ")
	}
	switch s.Type {
	case "string":
		return "string"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "array":
		return tsType(s.Items) + "[]"
	case "object":
		return "Record<string, unknown>"
	}
	return "unknown"
}

func tableNames(tables []Table) []string {
	out := []string{}
	for _, t := range tables {
		out = append(out, t.Name)
	}
	return out
}

// CheckFiles checks an app's framework and source, as saving it does.
func CheckFiles(framework string, files Files) error {
	if !slices.Contains(appbuild.Frameworks, framework) {
		return errors.New("Choose drag and drop, React, Svelte or vanilla")
	}
	return validFiles(framework, files)
}
