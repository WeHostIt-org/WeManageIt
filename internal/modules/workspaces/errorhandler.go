package workspaces

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// schemaErrorHandlers (version 8) gives each workspace an optional error
// handler: an Action of the workspace that runs when one of its Actions
// or Flows fails. Each failure is handled once (workspace_error_runs),
// whichever Core sees it first.
const schemaErrorHandlers = `
CREATE TABLE workspace_error_handlers(workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
 action_id uuid NOT NULL REFERENCES actions(id) ON DELETE CASCADE,include_tests boolean NOT NULL DEFAULT false,skip text[] NOT NULL DEFAULT '{}',
 owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,owner text NOT NULL,since timestamptz NOT NULL DEFAULT now(),tests_since timestamptz NOT NULL DEFAULT now(),
 version integer NOT NULL DEFAULT 1);
CREATE TABLE workspace_error_runs(job_id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,kind text NOT NULL,
 item_id uuid NOT NULL,item text NOT NULL,handler_job uuid,problem text NOT NULL DEFAULT '',at timestamptz NOT NULL DEFAULT now());
CREATE INDEX workspace_error_runs_workspace ON workspace_error_runs(workspace_id,at DESC);
CREATE INDEX IF NOT EXISTS jobs_failed_finished ON jobs(finished_at) WHERE state='failed';
INSERT INTO module_migrations VALUES('workspaces',8);`

// ErrorHandler is a workspace's error handler and what it handled lately.
type ErrorHandler struct {
	// ActionID is the Action that runs on failures; "" is none.
	ActionID string `json:"actionId"`
	Action   string `json:"action"`
	// IncludeTests also handles failed test runs from the editors.
	IncludeTests bool `json:"includeTests"`
	// Skip lists items whose failures are not handled, as action:<id> or
	// flow:<id>.
	Skip []string `json:"skip"`
	// Owner is the administrator who set it; the handler runs as them.
	Owner   string           `json:"owner"`
	Since   *time.Time       `json:"since"`
	Version int              `json:"version"`
	Recent  []HandledFailure `json:"recent"`
}

// ErrorHandlerInput sets or clears (actionId "") the error handler.
type ErrorHandlerInput struct {
	ActionID     string   `json:"actionId"`
	IncludeTests bool     `json:"includeTests"`
	Skip         []string `json:"skip"`
	Version      int      `json:"version"`
}

// HandledFailure is one failed run and the handler run it started, or why
// none started.
type HandledFailure struct {
	JobID      string    `json:"jobId"`
	Kind       string    `json:"kind"`
	ItemID     string    `json:"itemId"`
	Item       string    `json:"item"`
	HandlerJob string    `json:"handlerJob,omitempty"`
	State      string    `json:"state,omitempty"`
	Problem    string    `json:"problem,omitempty"`
	At         time.Time `json:"at"`
}

// ErrorStarter starts a run of the handler Action with arguments inside
// tx, as u, and returns its execution.
type ErrorStarter func(ctx context.Context, tx pgx.Tx, u platform.User) (string, error)

func (m *Module) errorHandler(ctx context.Context, workspace string) (ErrorHandler, error) {
	h := ErrorHandler{Skip: []string{}, Recent: []HandledFailure{}}
	var since time.Time
	err := m.DB.QueryRow(ctx, `SELECT h.action_id::text,a.name,h.include_tests,h.skip,h.owner,h.since,h.version FROM workspace_error_handlers h JOIN actions a ON a.id=h.action_id
 WHERE h.workspace_id::text=$1`, workspace).Scan(&h.ActionID, &h.Action, &h.IncludeTests, &h.Skip, &h.Owner, &since, &h.Version)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return h, err
	default:
		h.Since = &since
	}
	rows, err := m.DB.Query(ctx, `SELECT e.job_id::text,e.kind,e.item_id::text,e.item,COALESCE(e.handler_job::text,''),COALESCE(j.state,''),e.problem,e.at
 FROM workspace_error_runs e LEFT JOIN jobs j ON j.id=e.handler_job WHERE e.workspace_id::text=$1 ORDER BY e.at DESC LIMIT 20`, workspace)
	if err != nil {
		return h, err
	}
	defer rows.Close()
	for rows.Next() {
		var f HandledFailure
		if err = rows.Scan(&f.JobID, &f.Kind, &f.ItemID, &f.Item, &f.HandlerJob, &f.State, &f.Problem, &f.At); err != nil {
			return h, err
		}
		h.Recent = append(h.Recent, f)
	}
	return h, rows.Err()
}

func (m *Module) getErrorHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Manage); !ok {
		return
	}
	h, err := m.errorHandler(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the error handler")
		return
	}
	platform.JSON(w, 200, h)
}

// putErrorHandler sets the handler. The handler runs as whoever sets it,
// with administrator authority, so setting it stays with administrators,
// as Schedules do.
func (m *Module) putErrorHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Items); !ok {
		return
	}
	var in ErrorHandlerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id, u := r.PathValue("id"), platform.CurrentUser(r)
	ctx := r.Context()
	skip := []string{}
	for _, s := range in.Skip {
		kind, item, ok := strings.Cut(s, ":")
		if !ok || (kind != "action" && kind != "flow") || len(item) != 36 {
			platform.Error(w, 400, "Skip items as action:<id> or flow:<id>")
			return
		}
		if !slices.Contains(skip, s) {
			skip = append(skip, s)
		}
	}
	if len(skip) > 500 {
		platform.Error(w, 400, "Skip at most 500 items")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var current int
	if err = tx.QueryRow(ctx, `SELECT version FROM workspace_error_handlers WHERE workspace_id::text=$1 FOR UPDATE`, id).Scan(&current); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 500, "Could not load the error handler")
		return
	}
	if current != in.Version {
		platform.Error(w, 409, "The error handler changed since you opened it. Reload it before saving.")
		return
	}
	action := "workspace.error_handler.set"
	if in.ActionID == "" {
		action = "workspace.error_handler.clear"
		_, err = tx.Exec(ctx, `DELETE FROM workspace_error_handlers WHERE workspace_id::text=$1`, id)
	} else {
		var same bool
		if tx.QueryRow(ctx, `SELECT workspace_id::text=$2 FROM actions WHERE id::text=$1`, in.ActionID, id).Scan(&same) != nil || !same {
			platform.Error(w, 400, "Choose an Action of this workspace")
			return
		}
		_, err = tx.Exec(ctx, `INSERT INTO workspace_error_handlers(workspace_id,action_id,include_tests,skip,owner_id,owner) VALUES($1::uuid,$2::uuid,$3,$4,$5::uuid,$6)
 ON CONFLICT(workspace_id) DO UPDATE SET action_id=$2::uuid,include_tests=$3,skip=$4,owner_id=$5::uuid,owner=$6,
 since=CASE WHEN workspace_error_handlers.action_id=$2::uuid THEN workspace_error_handlers.since ELSE now() END,
 tests_since=CASE WHEN $3 AND NOT workspace_error_handlers.include_tests THEN now() ELSE workspace_error_handlers.tests_since END,version=workspace_error_handlers.version+1`,
			id, in.ActionID, in.IncludeTests, skip, u.ID, u.Username)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the error handler")
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, action, id, "success", map[string]any{"actionId": in.ActionID, "skipped": len(skip)})); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the error handler")
		return
	}
	m.getErrorHandler(w, r)
}

// failed is a failed run a handler may take.
type failed struct {
	job, kind, item, name, workspace, workspaceName, handler, owner, actor string
	started, finished                                                      time.Time
	output                                                                 string
}

// HandleFailures starts the error handler of each workspace for runs of
// its Actions and Flows that failed since the handler was set (within the
// last hour), once per run. Child runs (Flow steps, Procedure stages) are
// handled through the run that started them; the handler's own failures
// never start it again.
func (m *Module) HandleFailures(ctx context.Context) (int, error) {
	if m.PrepareErrorHandler == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT j.id::text,'action',a.id::text,a.name,w.id::text,w.name,h.action_id::text,h.owner_id::text,j.actor,COALESCE(j.started_at,j.created_at),j.finished_at,j.output
 FROM workspace_error_handlers h JOIN workspaces w ON w.id=h.workspace_id JOIN actions a ON a.workspace_id=h.workspace_id
 JOIN action_results r ON r.action_id=a.id JOIN jobs j ON j.id=r.job_id
 WHERE j.state='failed' AND j.finished_at>GREATEST(h.since,now()-interval '1 hour') AND j.parent_id IS NULL AND a.id<>h.action_id
 AND (NOT r.test OR (h.include_tests AND j.finished_at>h.tests_since)) AND NOT ('action:'||a.id::text=ANY(h.skip)) AND NOT EXISTS(SELECT 1 FROM workspace_error_runs e WHERE e.job_id=j.id)
UNION ALL
SELECT j.id::text,'flow',f.id::text,f.name,w.id::text,w.name,h.action_id::text,h.owner_id::text,j.actor,COALESCE(j.started_at,j.created_at),j.finished_at,j.output
 FROM workspace_error_handlers h JOIN workspaces w ON w.id=h.workspace_id JOIN flows f ON f.workspace_id=h.workspace_id
 JOIN flow_runs r ON r.flow_id=f.id JOIN jobs j ON j.id=r.job_id
 WHERE j.state='failed' AND j.finished_at>GREATEST(h.since,now()-interval '1 hour') AND j.parent_id IS NULL
 AND (NOT r.test OR (h.include_tests AND j.finished_at>h.tests_since)) AND NOT ('flow:'||f.id::text=ANY(h.skip)) AND NOT EXISTS(SELECT 1 FROM workspace_error_runs e WHERE e.job_id=j.id)
ORDER BY 11 LIMIT 100`)
	if err != nil {
		return 0, err
	}
	var list []failed
	for rows.Next() {
		var f failed
		if err = rows.Scan(&f.job, &f.kind, &f.item, &f.name, &f.workspace, &f.workspaceName, &f.handler, &f.owner, &f.actor, &f.started, &f.finished, &f.output); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, f)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	started := 0
	for _, f := range list {
		ok, err := m.handle(ctx, f)
		if err != nil {
			return started, err
		}
		if ok {
			started++
		}
	}
	return started, nil
}

// errorTail is the end of a failed run's output, where its error is.
func (m *Module) errorTail(sealed string) string {
	text, err := m.Vault.Open(sealed)
	if err != nil || text == "" {
		return ""
	}
	text = strings.TrimSpace(text)
	if len(text) > 4000 {
		text = "…" + text[len(text)-4000:]
	}
	return text
}

// handle claims one failure and starts the handler for it, in one
// transaction: another Core that claims it first wins.
func (m *Module) handle(ctx context.Context, f failed) (bool, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO workspace_error_runs(job_id,workspace_id,kind,item_id,item) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`,
		f.job, f.workspace, f.kind, f.item, f.name)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	problem := ""
	var job string
	var u platform.User
	if err = tx.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND role='admin' AND status='active'`, f.owner).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		problem = "The administrator who set the error handler can no longer run Actions; set it again"
	} else {
		args := map[string]any{"workspace": f.workspaceName, "workspaceId": f.workspace, "kind": f.kind, "itemId": f.item, "item": f.name,
			"job": f.job, "startedBy": f.actor, "startedAt": f.started, "finishedAt": f.finished, "error": m.errorTail(f.output)}
		var start ErrorStarter
		if start, err = m.PrepareErrorHandler(ctx, f.handler, args); err == nil {
			job, err = start(ctx, tx, u)
		}
		if err != nil {
			problem = "The error handler could not start: " + err.Error()
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_error_runs SET handler_job=NULLIF($2,'')::uuid,problem=$3 WHERE job_id=$1`, f.job, job, problem); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	if problem != "" {
		slog.WarnContext(ctx, "Workspace error handler did not run", "workspace", f.workspaceName, "kind", f.kind, "item", f.name, "problem", problem)
	}
	return job != "", nil
}

// RunErrorHandlers handles failures every few seconds and forgets handled
// failures after 30 days, until ctx ends.
func (m *Module) RunErrorHandlers(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for n := 0; ; n++ {
		if _, err := m.HandleFailures(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Workspace error handlers failed", "error", err)
		}
		if n%720 == 0 {
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			_, _ = m.DB.Exec(c, `DELETE FROM workspace_error_runs WHERE at<now()-interval '30 days'`)
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
