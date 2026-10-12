package actions

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func (m *Module) registerWorkflows(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/actions/{id}/workflow-runs", m.workflowRuns)
	mux.HandleFunc("GET /api/workflow-runs/{id}", m.getWorkflowRun)
	mux.HandleFunc("POST /api/workflow-runs/{id}/cancel", m.cancelWorkflowRun)
}

// startOrQueue runs an Action: a durable workflow starts a workflow run
// (answering with its first replay, and its run in Location), anything
// else queues an ordinary run.
func (m *Module) startOrQueue(w http.ResponseWriter, r *http.Request, workspaceID string, p payload, label string) {
	u := platform.CurrentUser(r)
	if IsWorkflow(p.Runtime, p.Script) {
		run, j, err := m.startWorkflow(r.Context(), u, workspaceID, p)
		if err != nil && !errors.Is(err, jobs.ErrBusy) {
			platform.Error(w, 400, err.Error())
			return
		}
		if err == nil {
			w.Header().Set("X-WMI-Workflow-Run", run.ID)
			platform.Audit(m.DB, r, "action.workflow.start", run.ID, "success")
		}
		jobs.Accepted(w, j, err)
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), u, "action.run", "action:"+p.ActionID, label, p)
	jobs.Accepted(w, j, err)
}

func (m *Module) workflowRuns(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id FROM workflow_runs WHERE action_id::text=$1 ORDER BY created_at DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load workflow runs")
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []WorkflowRun{}
	for _, id := range ids {
		if run, err := m.workflowRun(r.Context(), id, false); err == nil {
			out = append(out, run)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getWorkflowRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	run, err := m.workflowRun(r.Context(), r.PathValue("id"), true)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Workflow run not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the workflow run")
		return
	}
	platform.JSON(w, 200, run)
}

// cancelWorkflowRun stops a run: its replay and running calls are
// cancelled and it does not resume.
func (m *Module) cancelWorkflowRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Workflow storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var replay *string
	tag, err := tx.Exec(r.Context(), `UPDATE workflow_runs SET state='cancelled',error='Cancelled by '||$2,finished_at=now(),updated_at=now() WHERE id::text=$1 AND state IN ('replaying','waiting')`, id, platform.CurrentUser(r).Username)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The workflow run is not running")
		return
	}
	_ = tx.QueryRow(r.Context(), `SELECT replay_job::text FROM workflow_runs WHERE id::text=$1`, id).Scan(&replay)
	rows, err := tx.Query(r.Context(), `SELECT job_id::text FROM workflow_tasks WHERE run_id::text=$1 AND state='running' AND job_id IS NOT NULL`, id)
	var running []string
	if err == nil {
		for rows.Next() {
			var j string
			if rows.Scan(&j) == nil {
				running = append(running, j)
			}
		}
		rows.Close()
	}
	if _, err = tx.Exec(r.Context(), `UPDATE workflow_tasks SET state='cancelled',finished_at=now() WHERE run_id::text=$1 AND state IN ('running','sleeping')`, id); err != nil {
		platform.Error(w, 500, "Could not cancel the workflow run")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not cancel the workflow run")
		return
	}
	if replay != nil {
		running = append(running, *replay)
	}
	if m.Approvals != nil {
		m.Approvals.Close(r.Context(), "workflow", id)
	}
	u := platform.CurrentUser(r)
	for _, j := range running {
		_, _ = m.Jobs.Cancel(r.Context(), u, j)
	}
	platform.Audit(m.DB, r, "action.workflow.cancel", id, "success")
	run, _ := m.workflowRun(r.Context(), id, true)
	platform.JSON(w, 200, run)
}

// waitWorkflow waits for a run to end, for the call endpoint.
func (m *Module) waitWorkflow(ctx context.Context, id string) (WorkflowRun, bool) {
	for {
		run, err := m.workflowRun(ctx, id, false)
		if err == nil && run.State != "replaying" && run.State != "waiting" {
			return run, true
		}
		select {
		case <-ctx.Done():
			return run, false
		case <-time.After(250 * time.Millisecond):
		}
	}
}
