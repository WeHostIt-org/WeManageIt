package runbooks

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE runbooks(id uuid PRIMARY KEY,workspace_id uuid NOT NULL,folder_id uuid,name text NOT NULL,description text NOT NULL DEFAULT '',
 owner_id uuid NOT NULL REFERENCES users(id),draft jsonb,draft_by text NOT NULL DEFAULT '',draft_at timestamptz,published_version integer NOT NULL DEFAULT 0,
 version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),deleted_at timestamptz,deleted_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX runbooks_name ON runbooks(workspace_id,lower(name)) WHERE deleted_at IS NULL;
CREATE TABLE runbook_versions(runbook_id uuid NOT NULL REFERENCES runbooks(id),version integer NOT NULL,definition jsonb NOT NULL,
 change_note text NOT NULL DEFAULT '',published_by text NOT NULL DEFAULT '',published_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(runbook_id,version));
CREATE TABLE runbook_links(runbook_id uuid NOT NULL REFERENCES runbooks(id),kind text NOT NULL,ref text NOT NULL,PRIMARY KEY(runbook_id,kind,ref));
CREATE INDEX runbook_links_ref ON runbook_links(kind,ref);
CREATE TABLE runbook_runs(id uuid PRIMARY KEY,number bigint GENERATED ALWAYS AS IDENTITY UNIQUE,runbook_id uuid NOT NULL REFERENCES runbooks(id),version integer NOT NULL,
 definition jsonb NOT NULL,test boolean NOT NULL DEFAULT false,workspace_id uuid NOT NULL,title text NOT NULL,subject_kind text NOT NULL DEFAULT '',subject_id text NOT NULL DEFAULT '',
 subject_name text NOT NULL DEFAULT '',subject_server text NOT NULL DEFAULT '',incident_id uuid,incident_number bigint,
 state text NOT NULL DEFAULT 'running' CHECK(state IN ('running','completed','failed','abandoned')),inputs jsonb NOT NULL DEFAULT '{}',
 started_by uuid NOT NULL REFERENCES users(id),started_by_name text NOT NULL,started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz,
 finished_by text NOT NULL DEFAULT '',finish_note text NOT NULL DEFAULT '',rev integer NOT NULL DEFAULT 1);
CREATE INDEX runbook_runs_runbook ON runbook_runs(runbook_id,started_at DESC);
CREATE INDEX runbook_runs_incident ON runbook_runs(incident_id) WHERE incident_id IS NOT NULL;
CREATE INDEX runbook_runs_subject ON runbook_runs(subject_kind,subject_id);
CREATE TABLE runbook_run_steps(run_id uuid NOT NULL REFERENCES runbook_runs(id),step_id text NOT NULL,position integer NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','running','waiting','done','skipped','failed')),
 claimed_by text NOT NULL DEFAULT '',actor text NOT NULL DEFAULT '',answer jsonb,note text NOT NULL DEFAULT '',job_id uuid,ref text NOT NULL DEFAULT '',
 approval_id uuid,attempt integer NOT NULL DEFAULT 0,output text NOT NULL DEFAULT '',result jsonb,message text NOT NULL DEFAULT '',
 started_at timestamptz,finished_at timestamptz,PRIMARY KEY(run_id,step_id));
CREATE INDEX runbook_run_steps_running ON runbook_run_steps(state) WHERE state='running';
CREATE TABLE runbook_run_attempts(run_id uuid NOT NULL REFERENCES runbook_runs(id),step_id text NOT NULL,attempt integer NOT NULL,state text NOT NULL,
 actor text NOT NULL DEFAULT '',answer jsonb,note text NOT NULL DEFAULT '',job_id uuid,output text NOT NULL DEFAULT '',result jsonb,message text NOT NULL DEFAULT '',
 started_at timestamptz,finished_at timestamptz,PRIMARY KEY(run_id,step_id,attempt));
INSERT INTO module_migrations VALUES('runbooks',1);`

// numbering numbers runs from a sequence, as incidents are, instead of an
// identity column, which database backups refuse.
const numbering = `CREATE SEQUENCE runbook_run_number;
SELECT setval('runbook_run_number',COALESCE(max(number),0)+1,false) FROM runbook_runs;
ALTER TABLE runbook_runs ALTER COLUMN number DROP IDENTITY,ALTER COLUMN number SET DEFAULT nextval('runbook_run_number');
INSERT INTO module_migrations VALUES('runbooks',2);`

// splitUsage (version 3) links Runbooks for the usage alerts to each of their
// types, CPU, memory and disk.
const splitUsage = `INSERT INTO runbook_links(runbook_id,kind,ref) SELECT l.runbook_id,l.kind,t FROM runbook_links l,unnest(ARRAY['server_usage_cpu','server_usage_memory','server_usage_disk']) t
 WHERE l.kind='alert-type' AND l.ref='server_usage' ON CONFLICT DO NOTHING;
DELETE FROM runbook_links WHERE kind='alert-type' AND ref='server_usage';
INSERT INTO module_migrations VALUES('runbooks',3);`

// Starter starts a prepared run of an item inside a transaction, as u,
// and returns its execution and the reference to follow it by.
type Starter func(ctx context.Context, tx pgx.Tx, u platform.User) (job, ref string, err error)

// ChangeRequest asks whether a change may happen now (the change
// calendar's freeze windows).
type ChangeRequest struct {
	Kind        string
	WorkspaceID string
	RunbookID   string
	RunID       string
	StepID      string
	SubjectKind string
	SubjectID   string
	IncidentID  string
	Actor       platform.User
	// Manual is a step done by hand (no execution): the change calendar
	// records it as the change; Run steps are recorded by their execution.
	Manual bool
	// Title names the step, for the change calendar.
	Title string
}

// Decision is a change gate's answer: Allow, or Reason why not.
type Decision struct {
	Allow  bool
	Reason string
}

// IncidentRef is an incident a run is attached to.
type IncidentRef struct {
	ID     string
	Number int64
	Title  string
	// Resources are kind:id pairs (server, stack, …), EnvironmentIDs the
	// Servers they are on, Assets the inventory assets and AlertTypes the
	// types of the signals that opened it.
	Resources      [][2]string
	EnvironmentIDs []string
	Assets         []string
	AlertTypes     []string
}

// Module stores Runbooks and their runs.
type Module struct {
	DB *pgxpool.Pool
	// Prepare prepares a Run step's execution: kind action, procedure or
	// flow.
	Prepare func(ctx context.Context, kind, id string, args map[string]any) (Starter, error)
	// CanRun reports whether u may run an item (run level).
	CanRun func(ctx context.Context, u platform.User, kind, id string) bool
	// Outcome reports how a run ended: state "" while it runs, otherwise
	// succeeded or failed, with a message and the result.
	Outcome func(ctx context.Context, ref string) (state, message string, result json.RawMessage)
	// Output is an execution's masked output.
	Output func(ctx context.Context, job string) string
	// Cancel asks a running execution to stop.
	Cancel func(ctx context.Context, job string) error
	// CanRead reports whether a person may read a resource (server, stack).
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// Incident reads an incident the person making r may read.
	Incident func(r *http.Request, ref string) (IncidentRef, bool)
	// IncidentByID reads an incident without a permission check.
	IncidentByID func(ctx context.Context, id string) (IncidentRef, bool)
	// Responder reports whether someone is a responder on an incident.
	Responder func(ctx context.Context, incidentID, userID string) bool
	// IncidentEvent adds an entry to an incident's timeline.
	IncidentEvent func(ctx context.Context, tx pgx.Tx, incidentID, kind string, u platform.User, body string, data map[string]any) error
	// Approvals opens and closes Approval steps' approvals.
	Approvals *approvals.Module
	// Changes asks the change calendar whether a change may happen; nil
	// allows everything.
	Changes func(ctx context.Context, c ChangeRequest) (Decision, error)
	// Compile checks a pass-when expression; Truthy evaluates one.
	Compile func(expr string) error
	Truthy  func(expr string, vars map[string]any) (bool, error)
	// Ended is told when a run finishes or is abandoned, for WeManageIt
	// Event triggers.
	Ended func(ctx context.Context, run Run)
	// Interval is how often running steps are checked.
	Interval time.Duration
}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.runbooks.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='runbooks' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='runbooks' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, numbering); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='runbooks' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, splitUsage); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Interval: 2 * time.Second}, nil
}

// Register adds the API.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/runbooks", m.list)
	mux.HandleFunc("POST /api/runbooks", m.create)
	mux.HandleFunc("GET /api/runbooks/suggest", m.suggest)
	mux.HandleFunc("GET /api/runbooks/{id}", m.get)
	mux.HandleFunc("PUT /api/runbooks/{id}", m.save)
	mux.HandleFunc("DELETE /api/runbooks/{id}", m.trash)
	mux.HandleFunc("POST /api/runbooks/{id}/restore", m.restore)
	mux.HandleFunc("DELETE /api/runbooks/{id}/draft", m.discard)
	mux.HandleFunc("POST /api/runbooks/{id}/publish", m.publish)
	mux.HandleFunc("GET /api/runbooks/{id}/versions", m.versions)
	mux.HandleFunc("GET /api/runbooks/{id}/versions/{version}", m.version)
	mux.HandleFunc("PUT /api/runbooks/{id}/links", m.saveLinks)
	mux.HandleFunc("POST /api/runbooks/{id}/runs", m.start)
	mux.HandleFunc("GET /api/runbook-runs", m.runs)
	mux.HandleFunc("GET /api/runbook-runs/{id}", m.getRun)
	mux.HandleFunc("GET /api/runbook-runs/{id}/steps/{step}/output", m.output)
	mux.HandleFunc("POST /api/runbook-runs/{id}/steps/{step}/{action}", m.stepAction)
	mux.HandleFunc("POST /api/runbook-runs/{id}/finish", m.finish)
	mux.HandleFunc("POST /api/runbook-runs/{id}/abandon", m.abandon)
}

// httpError is an error with its status.
type httpError struct {
	status  int
	message string
}

func (e httpError) Error() string { return e.message }

func writeErr(w http.ResponseWriter, err error) {
	if h, ok := err.(httpError); ok {
		platform.Error(w, h.status, h.message)
		return
	}
	platform.Error(w, 500, "Runbook storage unavailable")
}

func (m *Module) tx(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
