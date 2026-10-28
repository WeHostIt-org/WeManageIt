package vulnerabilities

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// archiveSchema is the twelfth schema version: archived plans.
const archiveSchema = `ALTER TABLE vuln_plans ADD COLUMN archived_at timestamptz,ADD COLUMN archived_by text NOT NULL DEFAULT '';
CREATE INDEX vuln_plans_archived ON vuln_plans(archived_at) WHERE archived_at IS NOT NULL;`

// busyPlan is true for a plan (p) waiting in Approvals or with a run
// scheduled, queued or running: those are not archived or deleted.
const busyPlan = `(p.status='pending' OR EXISTS(SELECT 1 FROM vuln_runs r WHERE r.plan_id=p.id AND r.status IN ('scheduled','queued','running')))`

// PlanSelection names the plans to archive or restore.
type PlanSelection struct {
	IDs []string `json:"ids"`
}

// PlanBatch says which plans were archived or restored, and why the
// others were not.
type PlanBatch struct {
	Done    []string      `json:"done"`
	Skipped []PlanSkipped `json:"skipped"`
}

// PlanSkipped is a plan a batch left as it was.
type PlanSkipped struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// planActive answers 409 for an archived plan, which does not change or
// run until it is restored.
func planActive(w http.ResponseWriter, p Plan) bool {
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The plan is archived; restore it first")
		return false
	}
	return true
}

func (m *Module) archivePlans(w http.ResponseWriter, r *http.Request) { m.batchPlans(w, r, true) }

func (m *Module) restorePlans(w http.ResponseWriter, r *http.Request) { m.batchPlans(w, r, false) }

// batchPlans archives or restores the selected plans, skipping (with a
// reason) those it cannot, and records each in the audit log.
func (m *Module) batchPlans(w http.ResponseWriter, r *http.Request, archive bool) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PlanSelection
	if !platform.Decode(w, r, &in) {
		return
	}
	slices.Sort(in.IDs)
	ids := slices.Compact(in.IDs)
	switch {
	case len(ids) == 0:
		platform.Error(w, 400, "Select at least one plan")
		return
	case len(ids) > 500:
		platform.Error(w, 400, "Select up to 500 plans at a time")
		return
	}
	action := "vulnerability.plan.restore"
	if archive {
		action = "vulnerability.plan.archive"
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the plans")
		return
	}
	defer tx.Rollback(ctx)
	u := platform.CurrentUser(r)
	out := PlanBatch{Done: []string{}, Skipped: []PlanSkipped{}}
	for _, id := range ids {
		var name, status string
		var archivedAt *time.Time
		var busy bool
		err := tx.QueryRow(ctx, `SELECT p.name,p.status,p.archived_at,`+busyPlan+` FROM vuln_plans p WHERE p.id::text=$1 FOR UPDATE`, id).Scan(&name, &status, &archivedAt, &busy)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 500, "Could not change the plans")
			return
		}
		reason := ""
		switch {
		case err != nil:
			reason = "Plan not found"
		case archive && archivedAt != nil:
			reason = "Archived already"
		case !archive && archivedAt == nil:
			reason = "Not archived"
		case archive && status == "pending":
			reason = "Waiting in Approvals; cancel the approval first"
		case archive && busy:
			reason = "A run is scheduled, queued or running; cancel it or let it finish first"
		}
		if reason != "" {
			out.Skipped = append(out.Skipped, PlanSkipped{ID: id, Name: name, Reason: reason})
			if err == nil {
				if err = platform.WriteAudit(ctx, tx, platform.Entry(r, action, id, "refused", map[string]string{"name": name, "reason": reason})); err != nil {
					platform.Error(w, 500, "Could not change the plans")
					return
				}
			}
			continue
		}
		if archive {
			_, err = tx.Exec(ctx, `UPDATE vuln_plans SET archived_at=now(),archived_by=$2 WHERE id::text=$1`, id, u.Username)
		} else {
			_, err = tx.Exec(ctx, `UPDATE vuln_plans SET archived_at=NULL,archived_by='' WHERE id::text=$1`, id)
		}
		if err == nil {
			err = platform.WriteAudit(ctx, tx, platform.Entry(r, action, id, "success", map[string]string{"name": name, "status": status}))
		}
		if err != nil {
			platform.Error(w, 500, "Could not change the plans")
			return
		}
		out.Done = append(out.Done, id)
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not change the plans")
		return
	}
	platform.JSON(w, 200, out)
}

// removePlan deletes an archived plan with its runs; the audit log keeps
// what happened to it.
func (m *Module) removePlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not delete the plan")
		return
	}
	defer tx.Rollback(ctx)
	var name string
	var archivedAt *time.Time
	var busy bool
	var runs int
	err = tx.QueryRow(ctx, `SELECT p.name,p.archived_at,`+busyPlan+`,(SELECT count(*) FROM vuln_runs r WHERE r.plan_id=p.id) FROM vuln_plans p WHERE p.id::text=$1 FOR UPDATE`,
		r.PathValue("id")).Scan(&name, &archivedAt, &busy, &runs)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Plan not found")
		return
	case err != nil:
		platform.Error(w, 500, "Could not delete the plan")
		return
	case archivedAt == nil:
		platform.Error(w, 409, "Archive the plan before deleting it")
		return
	case busy:
		platform.Error(w, 409, "The plan is waiting in Approvals or has a run in progress")
		return
	}
	if _, err = tx.Exec(ctx, `DELETE FROM vuln_plans WHERE id::text=$1`, r.PathValue("id")); err == nil {
		err = platform.WriteAudit(ctx, tx, platform.Entry(r, "vulnerability.plan.delete", r.PathValue("id"), "success", map[string]any{"name": name, "runs": runs}))
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not delete the plan")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// cleanPlans applies plan retention: it archives plans with nothing
// happening for PlanArchiveDays (their latest run finished, or drafts,
// rejected and stale plans left alone; reviewed plans that never ran wait
// to run) and deletes plans archived for PlanDeleteDays with their runs.
func (m *Module) cleanPlans(ctx context.Context, r Retention) error {
	steps := []struct {
		days   int
		action string
		sql    string
	}{
		{r.PlanArchiveDays, "vulnerability.plan.archive", `UPDATE vuln_plans p SET archived_at=now(),archived_by='system' WHERE p.archived_at IS NULL AND NOT ` + busyPlan + `
 AND (p.status<>'reviewed' OR EXISTS(SELECT 1 FROM vuln_runs r WHERE r.plan_id=p.id))
 AND GREATEST(p.created_at,COALESCE(p.reviewed_at,p.created_at),COALESCE((SELECT max(COALESCE(r.finished_at,r.created_at)) FROM vuln_runs r WHERE r.plan_id=p.id),p.created_at))<$1
 RETURNING p.id::text,p.name`},
		{r.PlanDeleteDays, "vulnerability.plan.delete", `DELETE FROM vuln_plans p WHERE p.archived_at<$1 AND NOT ` + busyPlan + ` RETURNING p.id::text,p.name`},
	}
	for _, s := range steps {
		if s.days <= 0 {
			continue
		}
		if err := m.cleanStep(ctx, s.action, s.sql, m.now().AddDate(0, 0, -s.days)); err != nil {
			return err
		}
	}
	return nil
}

// cleanStep runs one retention statement and records each plan it
// changed, in one transaction.
func (m *Module) cleanStep(ctx context.Context, action, sql string, before time.Time) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, sql, before)
	if err != nil {
		return err
	}
	type plan struct{ id, name string }
	var changed []plan
	for rows.Next() {
		var p plan
		if err = rows.Scan(&p.id, &p.name); err != nil {
			rows.Close()
			return err
		}
		changed = append(changed, p)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, p := range changed {
		if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "system", Action: action, Resource: p.id, Outcome: "success",
			Details: map[string]string{"name": p.name, "reason": "retention"}}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
