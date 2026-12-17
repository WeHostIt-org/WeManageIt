package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/notify"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// recoveryRunSources are what recovery plan runs (RO3) use: every step
// runs through the code that already does that work, never a second
// implementation of it.
type recoveryRunSources struct {
	db        *pgxpool.Pool
	auth      *auth.Module
	queue     *jobs.Module
	items     runbookSources
	policies  *backuppolicies.Module
	agents    *agents.Module
	approvals *approvals.Module
	notify    *notify.Module
	changes   *changes.Module
	runbooks  *runbooks.Module
	has       func(string) bool
}

// recoveryRestoreRoot is where a restore next to the original puts its
// files on the Server: one directory per run, step and attempt.
const recoveryRestoreRoot = "/var/lib/wemanageit/recovery"

func (s recoveryRunSources) wire(m *recovery.Module) {
	m.UserNow = func(ctx context.Context, id string) (platform.User, bool) {
		u := platform.User{ID: id}
		err := s.db.QueryRow(ctx, `SELECT username,role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, id).Scan(&u.Username, &u.Role)
		return u, err == nil
	}
	m.StepUp = s.auth.Recent
	if s.notify != nil && s.has("notify") {
		m.Notify = func(ctx context.Context, n recovery.Notice) {
			// Notifications name no plan, step or service: whoever reads them
			// may not see those; the run's page shows what they may.
			sev := "info"
			switch n.Type {
			case "recovery.run.attention":
				sev = "critical"
			case "recovery.run.started", "recovery.step.waiting":
				sev = "warning"
			}
			fields := map[string]string{"run": n.RunID}
			if n.Owner != "" {
				fields["owner"] = n.Owner
			}
			s.notify.RecordInternal(ctx, notify.Mapped{Type: n.Type, Severity: sev, Title: n.Title, Body: n.Body, Fields: fields,
				Subject: notify.Subject{Kind: "recovery-run", ID: n.RunID}, Link: s.notify.Link(ctx, "#Recovery%20runs?run="+n.RunID)})
		}
	}
	if s.changes != nil && s.has("changes") {
		m.Freeze = func(ctx context.Context, u platform.User, servers []string) (bool, string, error) {
			d, err := s.changes.Check(ctx, changes.Request{Kind: "recovery.run", Resource: "recovery-run", Label: "Recovery run", Servers: servers, Actor: u, Origin: platform.OriginManual})
			if err != nil {
				return false, "", err
			}
			return !d.Allowed(), d.Reason, nil
		}
	}
	if s.approvals != nil && s.has("approvals") {
		m.OpenRunApproval = func(ctx context.Context, q recovery.RunApprovalRequest) (string, error) {
			a, err := s.approvals.Open(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: "recovery-run", RunID: q.RunID, Key: "start-" + q.RunID,
				Title: "Start recovery run of " + q.PlanName, Description: "Reason: " + q.Reason, RequireAuth: true, DisallowSelf: true, Groups: q.Groups, StartedBy: q.StartedBy})
			return a.ID, err
		}
		m.CancelRunApproval = func(ctx context.Context, runID string) {
			s.approvals.Close(ctx, "recovery-run", runID)
		}
		kind := approvals.Kind{StepUp: true,
			Permit: func(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
				run, _, _ := strings.Cut(a.RunID, "/")
				return m.PermitRunApproval(ctx, run, u)
			},
			Resolved: func(context.Context, approvals.Approval) { m.Wake() }}
		s.approvals.RegisterKind("recovery-run", kind)
		s.approvals.RegisterKind("recovery-step", kind)
	}
	m.Executors = map[string]recovery.Executor{}
	for _, t := range []string{recovery.StepAction, recovery.StepProcedure, recovery.StepFlow} {
		if s.has(planItems[t].module) {
			m.Executors[t] = itemExecutor{s: s, kind: t}
		}
	}
	if s.runbooks != nil && s.has("runbooks") {
		mux := http.NewServeMux()
		s.runbooks.Register(mux)
		m.Executors[recovery.StepRunbook] = runbookExecutor{s: s, mux: mux}
	}
	if s.policies != nil && s.has("backuppolicies") {
		m.Executors[recovery.StepRestore] = restoreExecutor{s: s}
	}
	if s.agents != nil {
		m.Executors[recovery.StepCheck] = checkExecutor{s: s}
	}
	if s.approvals != nil && s.has("approvals") {
		m.Executors[recovery.StepApproval] = approvalExecutor{s: s}
	}
	if s.notify != nil && s.has("notify") {
		m.Executors[recovery.StepNotify] = notifyExecutor{s: s}
	}
}

func jobLink(id string) string { return "#Executions?job=" + id }

// follow reads an execution's outcome as recovery reports it.
func (s recoveryRunSources) follow(ctx context.Context, ref string) recovery.Outcome {
	state, message := followRun(ctx, s.queue, s.items.actions, s.items.flows, ref)
	switch state {
	case "":
		return recovery.Outcome{State: "running"}
	case "succeeded":
		return recovery.Outcome{State: "succeeded", Message: "The execution finished"}
	}
	if message == "" {
		message = "The execution failed"
	}
	return recovery.Outcome{State: "failed", Message: message}
}

// cancelJob stops an execution the run started, as the person who runs it
// (only administrators cancel executions: a step another person started
// keeps running and says so).
func (s recoveryRunSources) cancelJob(ctx context.Context, u platform.User, ref string) {
	kind, id, _ := strings.Cut(ref, ":")
	if kind != "job" && kind != "flow" {
		return
	}
	if _, err := s.queue.Cancel(ctx, u, id); err != nil && !errors.Is(err, jobs.ErrFinished) {
		slog.WarnContext(ctx, "Recovery: could not stop an execution", "job", id, "error", err)
	}
}

func stringArgs(in map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

// itemExecutor runs an Action, Procedure or Flow through the path a
// Runbook's Run step uses: its own scheduled run, as the runner, with a
// delegation the worker checks again.
type itemExecutor struct {
	s    recoveryRunSources
	kind string
}

func (e itemExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	start, err := e.s.items.prepare(ctx, e.kind, w.Step.Item, stringArgs(w.Step.Arguments))
	if err != nil {
		return recovery.Outcome{}, err
	}
	tx, err := e.s.db.Begin(ctx)
	if err != nil {
		return recovery.Outcome{}, err
	}
	defer tx.Rollback(ctx)
	ctx = platform.WithChangeOrigin(ctx, platform.OriginManual)
	id, ref, err := start(ctx, tx, w.User)
	if err != nil {
		return recovery.Outcome{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return recovery.Outcome{}, err
	}
	return recovery.Outcome{State: "running", Ref: ref, Link: jobLink(id), Message: "Execution queued"}, nil
}

func (e itemExecutor) Poll(ctx context.Context, _ recovery.Work, ref string) (recovery.Outcome, error) {
	return e.s.follow(ctx, ref), nil
}

func (e itemExecutor) Cancel(ctx context.Context, w recovery.Work, ref string) {
	e.s.cancelJob(ctx, w.User, ref)
}

// runbookExecutor starts a Runbook run through the Runbooks API as the
// runner; people work through it there, and the step ends with it.
type runbookExecutor struct {
	s   recoveryRunSources
	mux *http.ServeMux
}

func (e runbookExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	body, _ := json.Marshal(runbooks.StartInput{Title: w.Step.Title})
	r := httptest.NewRequestWithContext(platform.WithUser(ctx, w.User), "POST", "/api/runbooks/"+w.Step.Item+"/runs", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, r)
	var out struct {
		ID     string `json:"id"`
		Number int64  `json:"number"`
		Error  string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code >= 300 || out.ID == "" {
		if out.Error == "" {
			out.Error = fmt.Sprintf("The Runbook run did not start (%d)", rec.Code)
		}
		return recovery.Outcome{}, errors.New(out.Error)
	}
	return recovery.Outcome{State: "running", Ref: out.ID, Link: "#runbook-run/" + out.ID, Message: fmt.Sprintf("Runbook run %d started: work through it in Runbooks", out.Number)}, nil
}

func (e runbookExecutor) Poll(ctx context.Context, _ recovery.Work, ref string) (recovery.Outcome, error) {
	var state, note string
	if err := e.s.db.QueryRow(ctx, `SELECT state,COALESCE(finish_note,'') FROM runbook_runs WHERE id::text=$1`, ref).Scan(&state, &note); err != nil {
		return recovery.Outcome{State: "failed", Message: "The Runbook run is missing"}, nil
	}
	switch state {
	case "completed":
		return recovery.Outcome{State: "succeeded", Message: "The Runbook run was completed"}, nil
	case "failed", "abandoned":
		return recovery.Outcome{State: "failed", Message: "The Runbook run was " + map[string]string{"failed": "marked failed", "abandoned": "abandoned"}[state]}, nil
	}
	return recovery.Outcome{State: "running"}, nil
}

// Cancel leaves a Runbook run to its people: they abandon it in Runbooks.
func (runbookExecutor) Cancel(context.Context, recovery.Work, string) {}

// restoreRef is where a restore step stands: the snapshot it restores
// (chosen when it starts, before any safety backup), and its executions.
type restoreRef struct {
	Phase    string `json:"phase"` // restore, safety, queue
	Snapshot string `json:"snapshot"`
	Job      string `json:"job"`
	Safety   string `json:"safety,omitempty"`
	Key      string `json:"key,omitempty"`
}

// restoreExecutor restores a backup policy's newest snapshot through the
// Backups restore code. Alongside (the default) restores into a new
// directory next to the original; replace takes a safety backup with the
// policy first, then restores over the original location through a
// reviewed restore plan.
type restoreExecutor struct{ s recoveryRunSources }

func (e restoreExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	if w.Server == "" {
		return recovery.Outcome{}, errors.New("Choose the Server to restore on: the step's target, or a service with a Server")
	}
	var snapID, snapshot, repo string
	err := e.s.db.QueryRow(ctx, `SELECT id::text,snapshot,repository_id::text FROM backup_snapshots WHERE policy_id::text=$1 AND repository_id IS NOT NULL ORDER BY time DESC LIMIT 1`,
		w.Step.Backup).Scan(&snapID, &snapshot, &repo)
	if err != nil {
		return recovery.Outcome{}, errors.New("The backup policy has no snapshot to restore")
	}
	ctx = platform.WithChangeOrigin(ctx, platform.OriginManual)
	short := snapshot[:min(8, len(snapshot))]
	if w.Step.RestoreMode != recovery.RestoreReplace {
		target := fmt.Sprintf("%s/%s/%s-%d", recoveryRestoreRoot, w.RunID, w.StepID, w.Attempt)
		p, err := e.s.policies.PrepareRestore(ctx, repo, backuppolicies.RestoreInput{EnvironmentID: w.Server, Snapshot: snapshot, Target: target})
		if err != nil {
			return recovery.Outcome{}, err
		}
		j, err := e.s.queue.Enqueue(ctx, w.User, p.Kind, p.Resource, p.Label, p.Payload)
		if err != nil {
			return recovery.Outcome{}, err
		}
		ref, _ := json.Marshal(restoreRef{Phase: "restore", Snapshot: snapID, Job: j.ID})
		return recovery.Outcome{State: "running", Ref: string(ref), Link: jobLink(j.ID), Message: "Restoring snapshot " + short + " next to the original, into " + target,
			Evidence: []recovery.Evidence{{Kind: "restore", Text: "Snapshot " + short + " restores into " + target + "; the original is not touched", Link: jobLink(j.ID)}}}, nil
	}
	// Over the original: a safety backup first, with the policy's own run.
	p, err := e.s.policies.Prepare(ctx, w.Step.Backup, "recovery")
	if err != nil {
		return recovery.Outcome{}, err
	}
	j, err := e.s.queue.Enqueue(ctx, w.User, p.Kind, p.Resource, p.Label, p.Payload)
	if err != nil {
		return recovery.Outcome{}, err
	}
	ref, _ := json.Marshal(restoreRef{Phase: "safety", Snapshot: snapID, Safety: j.ID})
	return recovery.Outcome{State: "running", Ref: string(ref), Link: jobLink(j.ID), Message: "Taking a safety backup before restoring snapshot " + short + " over the original",
		Evidence: []recovery.Evidence{{Kind: "safety-backup", Text: "Safety backup before the restore", Link: jobLink(j.ID)}}}, nil
}

func (e restoreExecutor) Poll(ctx context.Context, w recovery.Work, raw string) (recovery.Outcome, error) {
	var ref restoreRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil {
		return recovery.Outcome{State: "failed", Message: "The restore's record is not readable"}, nil
	}
	switch ref.Phase {
	case "safety":
		out := e.s.follow(ctx, "job:"+ref.Safety)
		switch out.State {
		case "running":
			return out, nil
		case "failed":
			return recovery.Outcome{State: "failed", Message: "The safety backup failed, so nothing was restored: " + out.Message}, nil
		}
		// The next pass queues the restore: the key written now finds it
		// again if Core stops in between, so it is never queued twice.
		ref.Phase, ref.Key = "queue", fmt.Sprintf("recovery run %s step %s attempt %d", w.RunID, w.StepID, w.Attempt)
		next, _ := json.Marshal(ref)
		return recovery.Outcome{State: "running", Ref: string(next), Message: "Safety backup done; restoring over the original next",
			Evidence: []recovery.Evidence{{Kind: "safety-backup", Text: "Safety backup finished", Link: jobLink(ref.Safety)}}}, nil
	case "queue":
		job, err := e.queueReplace(ctx, w, ref)
		if err != nil {
			return recovery.Outcome{State: "failed", Message: err.Error()}, nil
		}
		ref.Phase, ref.Job = "restore", job
		next, _ := json.Marshal(ref)
		return recovery.Outcome{State: "running", Ref: string(next), Link: jobLink(job), Message: "Restoring over the original",
			Evidence: []recovery.Evidence{{Kind: "restore", Text: "Restore over the original location queued", Link: jobLink(job)}}}, nil
	}
	out := e.s.follow(ctx, "job:"+ref.Job)
	if out.State == "succeeded" {
		out.Message = "The restore finished"
	}
	out.Link = jobLink(ref.Job)
	return out, nil
}

// queueReplace plans and queues the restore over the original location
// once: a plan made for this step's attempt is found again by its key.
func (e restoreExecutor) queueReplace(ctx context.Context, w recovery.Work, ref restoreRef) (string, error) {
	by := w.User.Username + " (" + ref.Key + ")"
	var id, status, digest string
	var job *string
	err := e.s.db.QueryRow(ctx, `SELECT id::text,status,digest,job_id::text FROM backup_restore_plans WHERE created_by=$1 ORDER BY expires_at DESC LIMIT 1`, by).Scan(&id, &status, &digest, &job)
	if err == nil && status != "planned" {
		if job == nil {
			return "", errors.New("The restore plan for this step already ran; check Executions")
		}
		return *job, nil
	}
	ctx = platform.WithChangeOrigin(ctx, platform.OriginManual)
	if err != nil {
		p, _, err := e.s.policies.PlanRestore(ctx, backuppolicies.RestorePlanInput{SnapshotID: ref.Snapshot, Destination: "original", Overwrite: "always",
			EnvironmentID: w.Server, ConfirmServer: ""}, by)
		if err != nil {
			return "", err
		}
		id, digest = p.ID, p.Digest
	}
	// The person typed the plan's name and signed in again to start a run
	// with this destructive step: that stands for the restore's own
	// confirmation.
	p, err := e.s.policies.LoadPlan(ctx, id)
	if err != nil {
		return "", err
	}
	j, code, err := e.s.policies.QueuePlan(ctx, w.User, id, digest, p.Confirm)
	if err != nil {
		if code == 0 {
			return "", fmt.Errorf("Could not queue the restore: %w", err)
		}
		return "", err
	}
	return j.ID, nil
}

func (e restoreExecutor) Cancel(ctx context.Context, w recovery.Work, raw string) {
	var ref restoreRef
	if json.Unmarshal([]byte(raw), &ref) != nil {
		return
	}
	for _, j := range []string{ref.Safety, ref.Job} {
		if j != "" {
			e.s.cancelJob(ctx, w.User, "job:"+j)
		}
	}
}

// checkExecutor checks that the step's Server answers through its agent.
type checkExecutor struct{ s recoveryRunSources }

func (e checkExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	if w.Server == "" {
		return recovery.Outcome{State: "succeeded", Message: "Nothing to check: the step names no Server"}, nil
	}
	if !e.s.agents.Online(ctx, w.Server) {
		return recovery.Outcome{State: "failed", Message: "The Server's agent does not answer"}, nil
	}
	return recovery.Outcome{State: "succeeded", Message: "The Server's agent answers",
		Evidence: []recovery.Evidence{{Kind: "check", Text: "Agent connected"}}}, nil
}

func (e checkExecutor) Poll(ctx context.Context, w recovery.Work, _ string) (recovery.Outcome, error) {
	return e.Start(ctx, w)
}

func (checkExecutor) Cancel(context.Context, recovery.Work, string) {}

// approvalExecutor asks Approvals and waits for the answer.
type approvalExecutor struct{ s recoveryRunSources }

func (e approvalExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	a, err := e.s.approvals.Open(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: "recovery-step", RunID: w.RunID + "/" + w.StepID,
		Key: fmt.Sprintf("step-%s-%s-%d", w.RunID, w.StepID, w.Attempt), Title: w.Step.Title, Description: w.Step.Instructions, RequireAuth: true,
		DisallowSelf: true, Groups: w.Groups, StartedBy: w.User})
	if err != nil {
		return recovery.Outcome{}, err
	}
	return recovery.Outcome{State: "running", Ref: a.ID, Link: "#Approvals", Message: "Waiting for the Approval"}, nil
}

func (e approvalExecutor) Poll(ctx context.Context, _ recovery.Work, ref string) (recovery.Outcome, error) {
	a, err := e.s.approvals.ByID(ctx, ref)
	if err != nil {
		return recovery.Outcome{}, err
	}
	switch a.State {
	case "approved":
		return recovery.Outcome{State: "succeeded", Message: "Approved by " + a.Responder}, nil
	case "rejected":
		return recovery.Outcome{State: "failed", Message: "Rejected by " + a.Responder}, nil
	case "cancelled":
		return recovery.Outcome{State: "failed", Message: "The Approval was cancelled"}, nil
	}
	return recovery.Outcome{State: "running"}, nil
}

func (e approvalExecutor) Cancel(ctx context.Context, w recovery.Work, _ string) {
	e.s.approvals.Close(ctx, "recovery-step", w.RunID+"/"+w.StepID)
}

// notifyExecutor sends the step's message as a Recovery Plan Message
// event, which notification routes deliver.
type notifyExecutor struct{ s recoveryRunSources }

func (e notifyExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	e.s.notify.RecordInternal(ctx, notify.Mapped{Type: "recovery.notify", Severity: "info", Title: w.Step.Title, Body: w.Step.Instructions,
		Fields: map[string]string{"run": w.RunID, "step": w.StepID}, Subject: notify.Subject{Kind: "recovery-run", ID: w.RunID},
		Link: e.s.notify.Link(ctx, "#Recovery%20runs?run="+w.RunID)})
	return recovery.Outcome{State: "succeeded", Message: "Message sent to the notification routes"}, nil
}

func (e notifyExecutor) Poll(context.Context, recovery.Work, string) (recovery.Outcome, error) {
	return recovery.Outcome{State: "succeeded"}, nil
}

func (notifyExecutor) Cancel(context.Context, recovery.Work, string) {}
