package runbooks

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// approvalRequest is an Approval step's approval: approved by its groups
// or roles, never by whoever asked.
func approvalRequest(run Run, def Step, attempt int, note string, u platform.User) approvals.Request {
	description := def.Body
	if note != "" {
		description = strings.TrimSpace(description + "\n\n" + u.Username + ": " + note)
	}
	if run.Incident != nil {
		description = strings.TrimSpace(description + "\n\nFor INC-" + strconv.FormatInt(run.Incident.Number, 10) + ".")
	}
	hours := def.Hours
	if hours == 0 {
		hours = defaultHours
	}
	return approvals.Request{WorkspaceID: run.WorkspaceID, Kind: "runbook", RunID: approvalRun(run.ID, def.ID), Key: "attempt-" + strconv.Itoa(attempt),
		SourceID: run.RunbookID, SourceName: run.RunbookName + " (RUN-" + strconv.FormatInt(run.Number, 10) + ")", Title: def.Title, Description: description,
		RequireAuth: true, DisallowSelf: true, Groups: def.Groups, Roles: def.Roles, Timeout: time.Duration(hours) * time.Hour, StartedBy: u}
}

// ApprovalResolved is told when an Approval step's approval is answered.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	runID, stepID, ok := strings.Cut(a.RunID, ":")
	if !ok {
		return
	}
	state, message := "done", ""
	if a.State != "approved" {
		state, message = "failed", a.Failure()
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var number int64
		var incident string
		var test bool
		var title string
		if err := tx.QueryRow(ctx, `SELECT number,COALESCE(incident_id::text,''),test,title FROM runbook_runs WHERE id::text=$1 FOR UPDATE`, runID).Scan(&number, &incident, &test, &title); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE runbook_run_steps SET state=$4,actor=$5,message=$6,note=CASE WHEN $7<>'' THEN $7 ELSE note END,finished_at=now()
 WHERE run_id::text=$1 AND step_id=$2 AND approval_id::text=$3 AND state='waiting'`, runID, stepID, a.ID, state, a.Responder, message, a.Message)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE runbook_runs SET rev=rev+1 WHERE id::text=$1`, runID); err != nil {
			return err
		}
		if incident != "" && !test && m.IncidentEvent != nil {
			body := "Approved by " + a.Responder + ": " + a.Title
			if state != "done" {
				body = message + ": " + a.Title
			}
			if err = m.IncidentEvent(ctx, tx, incident, "runbook.step", platform.User{Username: a.Responder}, body, map[string]any{"runId": runID, "runNumber": number, "stepId": stepID, "link": "#runbook-run/" + strconv.FormatInt(number, 10)}); err != nil {
				return err
			}
		}
		publishRun(ctx, tx, runID, number)
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "Runbooks: recording an approval failed", "approval_id", a.ID, "error", err)
	}
}

// Start checks running steps until ctx ends.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(m.Interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.Reconcile(ctx)
			}
		}
	}()
}

// Reconcile finishes Run steps whose executions have ended: it keeps the
// masked output's last 64 KiB and the result, and checks pass-when.
func (m *Module) Reconcile(ctx context.Context) {
	if m.Outcome == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT run_id::text,step_id,ref FROM runbook_run_steps WHERE state='running' LIMIT 200`)
	if err != nil {
		return
	}
	type item struct{ run, step, ref string }
	list := []item{}
	for rows.Next() {
		var i item
		if rows.Scan(&i.run, &i.step, &i.ref) == nil {
			list = append(list, i)
		}
	}
	rows.Close()
	for _, i := range list {
		state, message, result := m.Outcome(ctx, i.ref)
		if state == "" {
			continue
		}
		if err := m.finishStep(ctx, i.run, i.step, i.ref, state, message, result); err != nil {
			slog.ErrorContext(ctx, "Runbooks: finishing a step failed", "step_id", i.step, "run_id", i.run, "error", err)
		}
	}
}

func (m *Module) finishStep(ctx context.Context, runID, stepID, ref, state, message string, result json.RawMessage) error {
	return m.tx(ctx, func(tx pgx.Tx) error {
		var number int64
		var incident string
		var test bool
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT number,COALESCE(incident_id::text,''),test,definition FROM runbook_runs WHERE id::text=$1 FOR UPDATE SKIP LOCKED`, runID).Scan(&number, &incident, &test, &raw); err != nil {
			// Another Core has it, or a person is acting on it right now.
			return nil
		}
		var job string
		var asked string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(job_id::text,''),message FROM runbook_run_steps WHERE run_id::text=$1 AND step_id=$2 AND state='running' AND ref=$3`, runID, stepID, ref).Scan(&job, &asked); err != nil {
			return nil
		}
		var def Definition
		_ = json.Unmarshal(raw, &def)
		var step Step
		for _, s := range def.Steps {
			if s.ID == stepID {
				step = s
			}
		}
		next := "done"
		if state != "succeeded" {
			next = "failed"
			if message == "" {
				message = "The execution " + state
			}
			if asked != "" && strings.Contains(strings.ToLower(message), "cancel") {
				message = "Cancelled"
			}
		} else if step.PassWhen != "" && m.Truthy != nil {
			var v any
			_ = json.Unmarshal(result, &v)
			ok, err := m.Truthy(step.PassWhen, map[string]any{"result": v})
			switch {
			case err != nil:
				next, message = "failed", "Pass when could not be checked: "+err.Error()
			case !ok:
				next, message = "failed", "The result does not pass: "+step.PassWhen
			default:
				message = "Passed: " + step.PassWhen
			}
		}
		output := ""
		if m.Output != nil && job != "" {
			output = tail(m.Output(ctx, job))
		}
		if len(result) > 64<<10 || !json.Valid(result) {
			result = nil
		}
		if _, err := tx.Exec(ctx, `UPDATE runbook_run_steps SET state=$3,message=$4,output=$5,result=$6,finished_at=now() WHERE run_id::text=$1 AND step_id=$2`,
			runID, stepID, next, message, output, result); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE runbook_runs SET rev=rev+1 WHERE id::text=$1`, runID); err != nil {
			return err
		}
		if incident != "" && !test && m.IncidentEvent != nil {
			body := step.Title + " succeeded"
			if next != "done" {
				body = step.Title + " failed: " + message
			}
			if err := m.IncidentEvent(ctx, tx, incident, "runbook.step", platform.User{Username: "WeManageIt"}, body, map[string]any{"runId": runID, "runNumber": number, "stepId": stepID, "jobId": job, "link": "#runbook-run/" + strconv.FormatInt(number, 10)}); err != nil {
				return err
			}
		}
		publishRun(ctx, tx, runID, number)
		return nil
	})
}
