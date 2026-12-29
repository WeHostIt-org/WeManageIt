// Package errortracking is Errors (docs/ERROR-TRACKING.md): applications
// report their errors with the client libraries they may already have, and
// events of the same error become one issue.
//
// An event comes from outside, often from a visitor's browser, and may hold
// anything. Secrets and personal data are removed before any of it is kept
// (scrub.go), and what is kept is only ever shown as text.
//
// Every row belongs to a tenant. The module is open inside tenants
// (internal/tenancy/open.go), so every query names the tenant it reads.
package errortracking

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/go-sourcemap/sourcemap"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Projects are numbered from a sequence of their own, not an identity column,
// which database backups refuse.
const schema = `CREATE SEQUENCE IF NOT EXISTS error_project_number;
CREATE TABLE IF NOT EXISTS error_projects(id uuid PRIMARY KEY,number bigint NOT NULL DEFAULT nextval('error_project_number') UNIQUE,name text NOT NULL,platform text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT true,settings jsonb NOT NULL DEFAULT '{}',salt text NOT NULL,last_issue integer NOT NULL DEFAULT 0,refusal text NOT NULL DEFAULT '',refused_at timestamptz,
 revision integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS error_keys(id uuid PRIMARY KEY,project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,name text NOT NULL,digest text NOT NULL UNIQUE,key text NOT NULL,
 enabled boolean NOT NULL DEFAULT true,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS error_releases(id uuid PRIMARY KEY,project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,version text NOT NULL,commit text NOT NULL DEFAULT '',
 url text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),deployed_at timestamptz,environment text NOT NULL DEFAULT '',last_at timestamptz,events bigint NOT NULL DEFAULT 0,UNIQUE(project_id,version));
CREATE TABLE IF NOT EXISTS error_sourcemaps(id uuid PRIMARY KEY,project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,release text NOT NULL DEFAULT '',file text NOT NULL,
 debug_id text NOT NULL DEFAULT '',size integer NOT NULL,body bytea NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(project_id,release,file));
CREATE INDEX IF NOT EXISTS error_sourcemaps_debug ON error_sourcemaps(project_id,debug_id) WHERE debug_id<>'';
CREATE TABLE IF NOT EXISTS error_issues(id uuid PRIMARY KEY,project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,number integer NOT NULL,title text NOT NULL,culprit text NOT NULL DEFAULT '',
 platform text NOT NULL DEFAULT '',level text NOT NULL,status text NOT NULL DEFAULT 'unresolved' CHECK(status IN ('unresolved','resolved','ignored')),
 resolved_at timestamptz,resolved_in text NOT NULL DEFAULT '',next_release boolean NOT NULL DEFAULT false,
 ignored_until timestamptz,ignored_events bigint,assignee text NOT NULL DEFAULT '',first_at timestamptz NOT NULL,last_at timestamptz NOT NULL,events bigint NOT NULL DEFAULT 0,users bigint NOT NULL DEFAULT 0,
 first_release text NOT NULL DEFAULT '',last_release text NOT NULL DEFAULT '',regressed_at timestamptz,revision integer NOT NULL DEFAULT 1,UNIQUE(project_id,number));
CREATE INDEX IF NOT EXISTS error_issues_last ON error_issues(project_id,status,last_at DESC);
CREATE TABLE IF NOT EXISTS error_groups(project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,hash bytea NOT NULL,issue_id uuid NOT NULL REFERENCES error_issues(id) ON DELETE CASCADE,
 title text NOT NULL DEFAULT '',PRIMARY KEY(project_id,hash));
CREATE INDEX IF NOT EXISTS error_groups_issue ON error_groups(issue_id);
CREATE TABLE IF NOT EXISTS error_events(id uuid PRIMARY KEY,project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,issue_id uuid NOT NULL REFERENCES error_issues(id) ON DELETE CASCADE,
 hash bytea NOT NULL,event_id text NOT NULL,at timestamptz NOT NULL,environment text NOT NULL,release text NOT NULL DEFAULT '',trace_id text NOT NULL DEFAULT '',data jsonb NOT NULL,UNIQUE(project_id,event_id));
CREATE INDEX IF NOT EXISTS error_events_issue ON error_events(issue_id,at DESC);
CREATE INDEX IF NOT EXISTS error_events_at ON error_events(project_id,at);
CREATE TABLE IF NOT EXISTS error_hours(project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,issue_id uuid NOT NULL REFERENCES error_issues(id) ON DELETE CASCADE,
 hour timestamptz NOT NULL,environment text NOT NULL,events bigint NOT NULL DEFAULT 0,PRIMARY KEY(issue_id,hour,environment));
CREATE INDEX IF NOT EXISTS error_hours_project ON error_hours(project_id,hour);
CREATE TABLE IF NOT EXISTS error_people(issue_id uuid NOT NULL REFERENCES error_issues(id) ON DELETE CASCADE,person bytea NOT NULL,PRIMARY KEY(issue_id,person));
CREATE TABLE IF NOT EXISTS error_usage(project_id uuid NOT NULL REFERENCES error_projects(id) ON DELETE CASCADE,month date NOT NULL,events bigint NOT NULL DEFAULT 0,filtered bigint NOT NULL DEFAULT 0,refused bigint NOT NULL DEFAULT 0,PRIMARY KEY(project_id,month));`

// numbering moves a table made with an identity column to the sequence. It
// carries on where the identity was, so a deleted project's number, which an
// application may still send to, is never given to another.
const numbering = `SELECT setval('error_project_number',nextval(pg_get_serial_sequence('error_projects','number')),false);
ALTER TABLE error_projects ALTER COLUMN number DROP IDENTITY,ALTER COLUMN number SET DEFAULT nextval('error_project_number');`

// Tables are the module's tables, all tenant-owned.
var Tables = []string{"error_projects", "error_keys", "error_releases", "error_sourcemaps", "error_issues", "error_groups", "error_events", "error_hours", "error_people", "error_usage"}

// ReadRight lets someone who may not read everything see the errors of
// every project; ManageRight lets them change projects and issues as well.
const (
	ReadRight   = "errors.read"
	ManageRight = "errors.manage"
)

// Alert is something about an issue that people may want to know at once.
type Alert struct {
	Project, IssueID     string
	Kind                 string // new, regression, volume or spike
	Level, Title, Detail string
	Environment, Release string
}

// Change is an issue that is new or came back, for Flows. It is sent
// whatever a project's alerts are set to.
type Change struct {
	Kind                        string // new or returned
	Project, ProjectID, IssueID string
	Number                      int
	Title, Culprit, Level       string
	Environment, Release        string
}

// Module is Errors' server side.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// HoldsRight reports whether the person making r holds a right, with
	// their role inside a tenant.
	HoldsRight func(r *http.Request, right string) bool
	// TenantOpen says whether a tenant's work runs (it is not suspended or
	// archived), and Limit how many events a month it may send; nil is no
	// limit.
	TenantOpen func(ctx context.Context, id tenant.ID) bool
	Limit      func(ctx context.Context, id tenant.ID) *int64
	// CanReadStack says whether a person may see a Stack, and StackRun reads
	// what a Stack runs.
	CanReadStack func(ctx context.Context, userID, id string) bool
	StackRun     func(ctx context.Context, id string) (StackRun, error)
	// Notify sends an alert about a platform project's issue.
	Notify func(ctx context.Context, a Alert) error
	// Changed is told of a platform project's new and returning issues.
	Changed func(ctx context.Context, c Change)

	// Limits are the platform's own (limits.go), and MapLimit the bytes of
	// source maps a tenant's plan allows; nil leaves it to Limits.
	Limits   intake.Settings[Limits]
	MapLimit func(ctx context.Context, id tenant.ID) *int64

	now      func() time.Time
	rate     intake.Rates
	taking   intake.Gate // requests being read and kept
	parsing  intake.Gate // source maps being read
	uploads  intake.Gate // source maps being uploaded
	projects sync.Map    // key digest -> cached
	busy     sync.Map    // project -> load
	refusals sync.Map    // project -> how many refusals are not written yet
	mapsMu   sync.Mutex
	maps     []parsedMap // the latest used first
}

type parsedMap struct {
	id      string
	tenant  tenant.ID
	content *sourcemap.Consumer
	size    int
}

// New prepares the tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.errortracking.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	var identity bool
	if err = tx.QueryRow(ctx, `SELECT attidentity<>'' FROM pg_attribute WHERE attrelid='error_projects'::regclass AND attname='number'`).Scan(&identity); err != nil {
		return nil, err
	}
	if identity {
		if _, err = tx.Exec(ctx, numbering); err != nil {
			return nil, err
		}
	}
	// The role a tenant's work runs as may use the sequences that belong to
	// the tables it adds to (internal/tenancy), so this one belongs to its
	// table.
	var owned bool
	if err = tx.QueryRow(ctx, `SELECT pg_get_serial_sequence('error_projects','number') IS NOT NULL`).Scan(&owned); err != nil {
		return nil, err
	}
	if !owned {
		if _, err = tx.Exec(ctx, `ALTER SEQUENCE error_project_number OWNED BY error_projects.number`); err != nil {
			return nil, err
		}
	}
	for _, t := range Tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, `CREATE INDEX IF NOT EXISTS error_projects_tenant ON error_projects(tenant_id)`); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, now: time.Now, Limits: intake.Settings[Limits]{DB: db, Key: "errors", Action: "errors.settings", Default: defaultLimits, Check: (*Limits).check}}, nil
}

// Register adds the routes for signed-in people.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/errors/settings", m.Limits.Read)
	mux.HandleFunc("PUT /api/errors/settings", m.Limits.Save)
	mux.HandleFunc("GET /api/errors/projects", m.listProjects)
	mux.HandleFunc("POST /api/errors/projects", m.createProject)
	mux.HandleFunc("PUT /api/errors/projects/{id}", m.updateProject)
	mux.HandleFunc("DELETE /api/errors/projects/{id}", m.deleteProject)
	mux.HandleFunc("GET /api/errors/projects/{id}/keys", m.listKeys)
	mux.HandleFunc("POST /api/errors/projects/{id}/keys", m.createKey)
	mux.HandleFunc("DELETE /api/errors/projects/{id}/keys/{key}", m.deleteKey)
	mux.HandleFunc("GET /api/errors/projects/{id}/releases", m.listReleases)
	mux.HandleFunc("POST /api/errors/projects/{id}/releases", m.saveRelease)
	mux.HandleFunc("GET /api/errors/projects/{id}/sourcemaps", m.listMaps)
	mux.HandleFunc("POST /api/errors/projects/{id}/sourcemaps", m.uploadMap)
	mux.HandleFunc("DELETE /api/errors/projects/{id}/sourcemaps/{map}", m.deleteMap)
	mux.HandleFunc("GET /api/errors/issues", m.listIssues)
	mux.HandleFunc("GET /api/errors/issues/{id}", m.getIssue)
	mux.HandleFunc("PUT /api/errors/issues/{id}", m.updateIssue)
	mux.HandleFunc("DELETE /api/errors/issues/{id}", m.deleteIssue)
	mux.HandleFunc("GET /api/errors/issues/{id}/events", m.listEvents)
	mux.HandleFunc("GET /api/errors/issues/{id}/events/{event}", m.getEvent)
	mux.HandleFunc("POST /api/errors/issues/{id}/merge", m.mergeIssue)
	mux.HandleFunc("POST /api/errors/issues/{id}/split", m.splitIssue)
}

// RegisterPublic adds what applications send to. It is outside /api, whose
// browser protection refuses requests from other sites, which is what these
// are. A client library adds /api/<project>/<endpoint>/ to its address.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	for _, end := range []string{"envelope", "store"} {
		mux.HandleFunc("POST /hooks/errors/api/{project}/"+end+"/", m.ingest(end))
		mux.HandleFunc("OPTIONS /hooks/errors/api/{project}/"+end+"/", preflight)
	}
}

// Start runs the leader's work until ctx ends.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			if err := m.step(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Errors: a round of work failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// step wakes ignored issues whose time is up and forgets what is past each
// project's retention, a part at a time. It works for every tenant.
func (m *Module) step(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(ctx), 5*time.Minute)
	defer cancel()
	now := m.now().UTC()
	m.rate.Sweep(now)
	_, err := m.DB.Exec(ctx, `UPDATE error_issues SET status='unresolved',ignored_until=NULL,ignored_events=NULL,revision=revision+1 WHERE status='ignored' AND ignored_until<=$1`, now)
	list, err2 := m.list(ctx, `true`)
	if err = errors.Join(err, err2); err != nil {
		return err
	}
	for _, p := range list {
		before := now.AddDate(0, 0, -p.KeepDays)
		for _, sql := range []string{
			`DELETE FROM error_events WHERE id IN (SELECT id FROM error_events WHERE project_id=$1 AND at<$2 LIMIT 20000)`,
			`DELETE FROM error_hours WHERE project_id=$1 AND hour<$2`,
			`DELETE FROM error_issues WHERE id IN (SELECT id FROM error_issues WHERE project_id=$1 AND last_at<$2 AND status<>'ignored' LIMIT 2000)`,
			// A release stays while its source maps or events are of use.
			`DELETE FROM error_sourcemaps WHERE project_id=$1 AND created_at<$2 AND NOT EXISTS (SELECT 1 FROM error_releases r WHERE r.project_id=$1 AND r.version=error_sourcemaps.release AND r.last_at>=$2)`,
			`DELETE FROM error_releases WHERE project_id=$1 AND created_at<$2 AND COALESCE(last_at,created_at)<$2`,
		} {
			if _, err = m.DB.Exec(ctx, sql, p.ID, before); err != nil {
				return err
			}
		}
	}
	return nil
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}
