// Package appcatalog installs self-hosted apps from catalogs and wires them
// into WeManageIt (docs/APP-CATALOG.md): the app runs as a Stack, and a
// domain, a monitor and a backup policy are made for it through the modules
// that own them. Every app definition is untrusted input: appmanifest
// checks it when it is read, and again after an install's values are in it.
package appcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// Entered values may be secrets: the audit trail's copy of a request never
// shows them.
var _ = platform.AuditSecrets("POST /api/app-catalog/apps/{source}/{app}/install", "values.*")
var _ = platform.AuditSecrets("POST /api/app-catalog/apps/{source}/{app}/review", "values.*")
var _ = platform.AuditSecrets("POST /api/app-catalog/installations/{id}/update", "values.*")
var _ = platform.AuditSecrets("POST /api/app-catalog/installations/{id}/update/review", "values.*")
var _ = platform.AuditSecrets("POST /api/tenant/apps/{source}/{app}/install", "values.*")

// A pasted definition of another tool can hold passwords, and is long.
var _ = platform.AuditSecrets("POST /api/app-catalog/import", "main", "compose")
var _ = platform.AuditSecrets("POST /api/app-catalog/check", "text")
var _ = platform.AuditSecrets("PUT /api/app-catalog/apps", "text")

// OfficialSource and ImportedSource are the catalogs every instance has:
// the one shipped with Core, and the manifests administrators added here.
const (
	OfficialSource = "official"
	ImportedSource = "imported"
)

// Router is a proxy connection that can send a host name to an app.
type Router struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Label string `json:"label"`
}

// Provider is an identity provider connection that can register apps.
type Provider Router

// Finding is a governance policy's objection to a Compose file.
type Finding struct{ Resource, Message string }

// Module serves the app catalog. The functions reach the modules that own
// what an app is wired to; a nil one leaves that wiring out.
type Module struct {
	DB     *pgxpool.Pool
	Vault  *platform.Vault
	Jobs   *jobs.Module
	Stacks *stacks.Module
	// API is Core's own API: monitors, backup policies and volumes are
	// made and removed through it as the person who asked, so each
	// module's rights, checks and audit trail apply.
	API http.Handler
	// StepUp asks for a fresh sign-in, answering itself when it is needed.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Containers lists an environment's containers as the engine has them
	// now.
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Policy checks a Compose file against the environment's governance
	// policies.
	Policy func(ctx context.Context, environmentID, definition string) ([]Finding, error)
	// Address is where browsers reach an environment's published ports.
	Address func(ctx context.Context, r *http.Request, environmentID string) string
	// Routers, Route and Unroute reach the proxy plugins.
	Routers func(ctx context.Context) ([]Router, error)
	Route   func(ctx context.Context, router, key, host, target string) (id, note string, err error)
	Unroute func(ctx context.Context, router, key, host, id string) error
	// Providers, SignOn and SignOff reach the identity provider plugins.
	Providers func(ctx context.Context) ([]Provider, error)
	SignOn    func(ctx context.Context, provider string, in SignOnRequest) (Client, error)
	SignOff   func(ctx context.Context, provider, key, id string) error
	// RunIn runs a command in the running container of a Compose project's
	// service, with extra environment settings.
	RunIn func(ctx context.Context, environmentID, project, service string, command, env []string, out io.Writer) error
	// HostUsed says what else Core knows of answers to a host name, or "".
	// fresh is an environment whose containers were read already.
	HostUsed func(ctx context.Context, host, fresh string) (string, error)
	// Backup prepares a backup policy's run.
	Backup func(ctx context.Context, policyID string) (jobs.Prepared, error)
	// GitFiles reads a directory of a saved Git repository that holds at
	// most so many files and bytes.
	GitFiles func(ctx context.Context, repositoryID, dir string, maxFiles int, maxBytes int64) (commit string, files map[string][]byte, err error)
	// Serves reports whether the edition has a module.
	Serves func(module string) bool
	// Compose replaces running Docker Compose in tests.
	Compose func(ctx context.Context, environmentID, name, action, definition string, out io.Writer) error
	// HTTP replaces the guarded client in tests.
	HTTP *http.Client
	// HealthWait and HealthPoll bound waiting for an app's containers.
	HealthWait, HealthPoll time.Duration
}

const schema = `CREATE TABLE appcat_sources(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,kind text NOT NULL CHECK(kind IN ('git','url')),
 url text NOT NULL DEFAULT '',repository_id uuid,path text NOT NULL DEFAULT '',public_key text NOT NULL DEFAULT '',allow_private boolean NOT NULL DEFAULT false,
 enabled boolean NOT NULL DEFAULT true,synced_at timestamptz,checked_at timestamptz,sync_error text NOT NULL DEFAULT '',revision text NOT NULL DEFAULT '',
 skipped jsonb NOT NULL DEFAULT '[]',version integer NOT NULL DEFAULT 1,updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE appcat_apps(source text NOT NULL,app text NOT NULL,manifest text NOT NULL,signed boolean NOT NULL DEFAULT false,origin text NOT NULL DEFAULT '',
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(source,app));
CREATE TABLE appcat_installs(id uuid PRIMARY KEY,source text NOT NULL,app text NOT NULL,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 name text NOT NULL,state text NOT NULL CHECK(state IN ('installing','active','updating','failed','removing','removed')),
 manifest text NOT NULL,app_version text NOT NULL,revision integer NOT NULL,sealed text NOT NULL,options jsonb NOT NULL,url text NOT NULL DEFAULT '',
 steps jsonb NOT NULL DEFAULT '[]',message text NOT NULL DEFAULT '',next text NOT NULL DEFAULT '',job_id uuid,created_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_by_name text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX appcat_installs_name ON appcat_installs(environment_id,name) WHERE state<>'removed';
CREATE TABLE appcat_tenants(scope bigint PRIMARY KEY,mode text NOT NULL CHECK(mode IN ('none','listed','official')),apps text[] NOT NULL DEFAULT '{}',
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());`

// schema2 (security review): the serial and digest of the last index read
// from a catalog, and whether tenants may install apps nobody signed.
const schema2 = `ALTER TABLE appcat_sources ADD COLUMN serial bigint NOT NULL DEFAULT 0,ADD COLUMN index_sha text NOT NULL DEFAULT '',ADD COLUMN published_at timestamptz;
ALTER TABLE appcat_tenants ADD COLUMN unsigned boolean NOT NULL DEFAULT false;`

var migrations = []string{schema, schema2}

// New creates the catalog's tables and registers its executions.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, s *stacks.Module) (*Module, error) {
	if _, err := appmanifest.Official(); err != nil {
		return nil, err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.appcatalog.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='appcatalog' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, sql); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('appcatalog',$1)`, i+1); err != nil {
			return nil, err
		}
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Stacks: s, HealthWait: 5 * time.Minute, HealthPoll: 3 * time.Second}
	for kind, run := range map[string]func(context.Context, *run) error{
		"appcatalog.install": m.runInstall, "appcatalog.update": m.runUpdate, "appcatalog.repair": m.runRepair, "appcatalog.remove": m.runRemove,
	} {
		queue.HandleLong(kind, m.handler(run), 3*time.Hour)
	}
	return m, tx.Commit(ctx)
}

// Register adds the catalog's routes. All of them are for administrators:
// an install runs containers on a server.
func (m *Module) Register(mux *http.ServeMux) {
	admin := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if platform.RequireRole(w, r, "admin") {
				h(w, r)
			}
		}
	}
	mux.HandleFunc("GET /api/app-catalog", admin(m.list))
	mux.HandleFunc("GET /api/app-catalog/options", admin(m.options))
	mux.HandleFunc("POST /api/app-catalog/import", admin(m.importDefinition))
	mux.HandleFunc("POST /api/app-catalog/check", admin(m.check))
	mux.HandleFunc("PUT /api/app-catalog/apps", admin(m.saveApp))
	mux.HandleFunc("GET /api/app-catalog/apps/{source}/{app}", admin(m.get))
	mux.HandleFunc("DELETE /api/app-catalog/apps/{source}/{app}", admin(m.removeApp))
	mux.HandleFunc("POST /api/app-catalog/apps/{source}/{app}/review", admin(m.review))
	mux.HandleFunc("POST /api/app-catalog/apps/{source}/{app}/install", admin(m.install))
	mux.HandleFunc("GET /api/app-catalog/sources", admin(m.listSources))
	mux.HandleFunc("POST /api/app-catalog/sources", admin(m.saveSource))
	mux.HandleFunc("PUT /api/app-catalog/sources/{id}", admin(m.saveSource))
	mux.HandleFunc("DELETE /api/app-catalog/sources/{id}", admin(m.removeSource))
	mux.HandleFunc("POST /api/app-catalog/sources/{id}/sync", admin(m.syncNow))
	mux.HandleFunc("GET /api/app-catalog/installations", admin(m.listInstalls))
	mux.HandleFunc("GET /api/app-catalog/installations/{id}", admin(m.getInstall))
	mux.HandleFunc("GET /api/app-catalog/installations/{id}/export", admin(m.export))
	mux.HandleFunc("POST /api/app-catalog/installations/{id}/reveal", admin(m.reveal))
	mux.HandleFunc("POST /api/app-catalog/installations/{id}/repair", admin(m.repair))
	mux.HandleFunc("POST /api/app-catalog/installations/{id}/update/review", admin(m.updateReview))
	mux.HandleFunc("POST /api/app-catalog/installations/{id}/update", admin(m.update))
	mux.HandleFunc("POST /api/app-catalog/installations/{id}/uninstall/review", admin(m.uninstallReview))
	mux.HandleFunc("POST /api/app-catalog/installations/{id}/uninstall", admin(m.uninstall))
	mux.HandleFunc("GET /api/app-catalog/tenants", admin(m.getTenants))
	mux.HandleFunc("PUT /api/app-catalog/tenants", admin(m.putTenants))
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// found is an app of a catalog.
type found struct {
	source   string
	name     string // the catalog's name
	manifest *appmanifest.Manifest
	raw      string
	signed   bool
	origin   string
	updated  *time.Time
}

func (f found) key() string { return f.source + "/" + f.manifest.ID }

// catalog reads every enabled catalog's apps, or one of them.
func (m *Module) catalog(ctx context.Context, source, app string) ([]found, error) {
	out := []found{}
	if source == "" || source == OfficialSource {
		official, err := appmanifest.Official()
		if err != nil {
			return nil, err
		}
		for _, a := range official {
			if app == "" || a.Manifest.ID == app {
				out = append(out, found{source: OfficialSource, name: "Official", manifest: a.Manifest, raw: string(a.Raw), signed: true})
			}
		}
	}
	if source == OfficialSource {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT a.source,COALESCE(s.name,'Added Here'),a.manifest,a.signed,a.origin,a.updated_at FROM appcat_apps a LEFT JOIN appcat_sources s ON s.id::text=a.source
 WHERE (s.enabled OR a.source='imported') AND ($1='' OR a.source=$1) AND ($2='' OR a.app=$2) ORDER BY a.source,a.app`, source, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f found
		if err := rows.Scan(&f.source, &f.name, &f.raw, &f.signed, &f.origin, &f.updated); err != nil {
			return nil, err
		}
		// A stored manifest is checked again: this Core may refuse what an
		// older one accepted.
		if f.manifest, err = appmanifest.Parse([]byte(f.raw)); err == nil {
			out = append(out, f)
		}
	}
	return out, rows.Err()
}

func (m *Module) find(ctx context.Context, source, app string) (found, error) {
	if source == "" || app == "" {
		return found{}, pgx.ErrNoRows
	}
	list, err := m.catalog(ctx, source, app)
	if err != nil {
		return found{}, err
	}
	if len(list) == 0 {
		return found{}, pgx.ErrNoRows
	}
	return list[0], nil
}

// Card is an app as the catalog's list shows it.
type Card struct {
	Source     string `json:"source"`
	Catalog    string `json:"catalog"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Version    string `json:"version"`
	Summary    string `json:"summary"`
	Icon       string `json:"icon"`
	Licence    string `json:"licence"`
	Maintainer string `json:"maintainer"`
	Signed     bool   `json:"signed"`
	// Warnings counts what an administrator has to accept.
	Warnings   int      `json:"warnings"`
	Installed  int      `json:"installed"`
	Categories []string `json:"categories"`
}

func card(f found, installed int) Card {
	a := f.manifest
	c := Card{Source: f.source, Catalog: f.name, ID: a.ID, Name: a.Name, Version: a.Version, Summary: a.Summary, Icon: a.Icon, Licence: a.Licence, Maintainer: a.Maintainer, Signed: f.signed, Installed: installed, Categories: a.Categories}
	if in, err := a.Preview(); err == nil {
		c.Warnings = len(in.Dangers())
	}
	return c
}

// Listing is the whole catalog.
type Listing struct {
	Apps       []Card               `json:"apps"`
	Categories []string             `json:"categories"`
	Formats    []appmanifest.Format `json:"formats"`
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	apps, err := m.catalog(r.Context(), "", "")
	if err != nil {
		platform.Error(w, 500, "Could not load the app catalog")
		return
	}
	counts := map[string]int{}
	rows, err := m.DB.Query(r.Context(), `SELECT source||'/'||app,count(*) FROM appcat_installs WHERE state<>'removed' GROUP BY 1`)
	if err == nil {
		var k string
		var n int
		_, err = pgx.ForEachRow(rows, []any{&k, &n}, func() error { counts[k] = n; return nil })
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the installed apps")
		return
	}
	out := Listing{[]Card{}, appmanifest.Categories, appmanifest.Formats}
	for _, a := range apps {
		out.Apps = append(out.Apps, card(a, counts[a.key()]))
	}
	platform.JSON(w, 200, out)
}

// Detail is one app with everything its page and install form show.
type Detail struct {
	Card
	Manifest   *appmanifest.Manifest  `json:"manifest"`
	Inspection appmanifest.Inspection `json:"inspection"`
	Origin     string                 `json:"origin"`
	SHA256     string                 `json:"sha256"`
	// Text is the manifest's YAML, for apps added here.
	Text string `json:"text"`
}

func (m *Module) app(w http.ResponseWriter, r *http.Request) (found, bool) {
	f, err := m.find(r.Context(), r.PathValue("source"), r.PathValue("app"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "App not found")
		return f, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the app")
		return f, false
	}
	return f, true
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	f, ok := m.app(w, r)
	if !ok {
		return
	}
	var n int
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM appcat_installs WHERE source=$1 AND app=$2 AND state<>'removed'`, f.source, f.manifest.ID).Scan(&n)
	in, err := f.manifest.Preview()
	if err != nil {
		platform.Error(w, 500, "Could not read the app")
		return
	}
	d := Detail{Card: card(f, n), Manifest: f.manifest, Inspection: in, Origin: f.origin, SHA256: appmanifest.Digest([]byte(f.raw))}
	if f.source == ImportedSource {
		d.Text = f.raw
	}
	platform.JSON(w, 200, d)
}

// Wiring is what an app can be wired to.
type Wiring struct {
	Routers []Router `json:"routers"`
	// Providers are identity providers that can register an app.
	Providers []Provider `json:"providers"`
	// Databases are installed servers an app's database can be on.
	Databases []DatabaseServer `json:"databases"`
	// Address is where browsers reach the server's ports, when known.
	Address  string `json:"address"`
	Monitors bool   `json:"monitors"`
	Backups  bool   `json:"backups"`
}

func (m *Module) options(w http.ResponseWriter, r *http.Request) {
	out := Wiring{Routers: []Router{}, Providers: []Provider{}, Databases: []DatabaseServer{}, Monitors: m.serves("uptime"), Backups: m.serves("backuppolicies")}
	if m.Routers != nil {
		if l, err := m.Routers(r.Context()); err == nil && l != nil {
			out.Routers = l
		}
	}
	if m.Providers != nil {
		if l, err := m.Providers(r.Context()); err == nil && l != nil {
			out.Providers = l
		}
	}
	if id := r.URL.Query().Get("environmentId"); uuidPattern.MatchString(id) {
		if m.Address != nil {
			out.Address = m.Address(r.Context(), r, id)
		}
		if l, err := m.databaseServers(r.Context(), id); err == nil {
			out.Databases = l
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serves(module string) bool { return m.Serves == nil || m.Serves(module) }

// actor is the person whose request a running execution carries out.
func (m *Module) actor(ctx context.Context) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM jobs j JOIN users u ON u.id=j.actor_id WHERE j.id::text=$1 AND u.status='active'`, jobs.ExecutionID(ctx)).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil || u.Role != "admin" {
		return u, errors.New("The person who asked for this is no longer an active administrator")
	}
	return u, nil
}

func printable(s string, limit int) bool {
	return len(s) <= limit && strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

type payload struct {
	InstallID     string `json:"installId"`
	EnvironmentID string `json:"environmentId"`
	StackID       string `json:"stackId,omitempty"`
	// Steps are the ones a repair makes again.
	Steps []string `json:"steps,omitempty"`
	// BackupFirst runs the backup policy before an update.
	BackupFirst bool    `json:"backupFirst,omitempty"`
	Remove      *Remove `json:"remove,omitempty"`
}

// run is one execution on an installation.
type run struct {
	in   payload
	i    *install
	user platform.User
	out  io.Writer
}

func (m *Module) handler(do func(context.Context, *run) error) jobs.Handler {
	return func(ctx context.Context, raw json.RawMessage, out io.Writer) error {
		var in payload
		if json.Unmarshal(raw, &in) != nil || in.InstallID == "" {
			return errors.New("Invalid app execution")
		}
		u, err := m.actor(ctx)
		if err != nil {
			return err
		}
		i, err := m.load(ctx, in.InstallID)
		if err != nil {
			return errors.New("The app is no longer installed")
		}
		m.Jobs.Mask(ctx, jobs.ExecutionID(ctx), i.secrets()...)
		return do(ctx, &run{in: in, i: i, user: u, out: out})
	}
}
