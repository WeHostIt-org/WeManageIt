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
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/cloud"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/notify"
	"wemanageit/internal/modules/proxmox"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/modules/uptime"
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
	proxmox   *proxmox.Module
	cloud     *cloud.Module
	uptime    *uptime.Module
	checks    *monitorChecks
	has       func(string) bool
}

// recoveryRestoreRoot is where a restore next to the original puts its
// files on the Server: one directory per run, step and attempt.
const recoveryRestoreRoot = "/var/lib/wemanageit/recovery"

func (s recoveryRunSources) wire(m *recovery.Module) {
	s.checks = &monitorChecks{running: map[string]*monitorCheck{}}
	m.UserNow = func(ctx context.Context, id string) (platform.User, bool) {
		u := platform.User{ID: id}
		err := s.db.QueryRow(ctx, `SELECT username,role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, id).Scan(&u.Username, &u.Role)
		return u, err == nil
	}
	m.StepUp = s.auth.Recent
	if s.policies != nil && s.has("backuppolicies") {
		m.Snapshot = s.recoverySnapshot
	}
	if s.notify != nil && s.has("notify") {
		m.Notify = func(ctx context.Context, n recovery.Notice) {
			// Notifications name no plan, step or service: whoever reads them
			// may not see those; the run's page shows what they may.
			sev := "info"
			switch n.Type {
			case "recovery.run.attention":
				sev = "critical"
			case "recovery.run.started", "recovery.step.waiting", "recovery.drill.failed", "recovery.drill.leftovers", "recovery.drill.paused":
				sev = "warning"
			}
			fields := map[string]string{"run": n.RunID}
			if n.Owner != "" {
				fields["owner"] = n.Owner
			}
			subject, link := notify.Subject{Kind: "recovery-run", ID: n.RunID}, "#Recovery%20runs?run="+n.RunID
			if n.RunID == "" {
				// A paused drill schedule has no run: it links to the drills page.
				subject, link = notify.Subject{Kind: "recovery-drills"}, "#Recovery%20drills"
				delete(fields, "run")
			}
			s.notify.RecordInternal(ctx, notify.Mapped{Type: n.Type, Severity: sev, Title: n.Title, Body: n.Body, Fields: fields,
				Subject: subject, Link: s.notify.Link(ctx, link)})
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
				Title: recovery.RunApprovalTitle, Description: recovery.ApprovalDescription(q.RunID), RequireAuth: true, DisallowSelf: true, Groups: q.Groups, StartedBy: q.StartedBy})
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
	if s.policies != nil && s.has("backuppolicies") || s.proxmox != nil && s.has("proxmox") {
		m.Executors[recovery.StepVerify] = verifyExecutor{s: s}
	}
	s.wireDrills(m)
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
	// An execution that ended interrupted (Core restarted under it, or its
	// Server dropped and the agent's outcome is unknown) did not fail: it
	// may have done its work. Recovery hands it to a person instead of
	// trying it again on its own.
	if kind, id, _ := strings.Cut(ref, ":"); kind == "job" {
		if j, err := s.queue.Get(ctx, id); err == nil && j.Interrupted {
			return recovery.Outcome{State: recovery.StUnknown, Message: message}
		}
	}
	return recovery.Outcome{State: "failed", Message: message}
}

// cancelJob stops an execution the run started, under the delegation that
// queued it (as the person the run runs as), and says honestly whether it
// stopped: a running execution only ends at its next safe point, so until
// it does it counts as not stopped.
func (s recoveryRunSources) cancelJob(ctx context.Context, u platform.User, ref string) recovery.Stop {
	kind, id, _ := strings.Cut(ref, ":")
	if kind != "job" && kind != "flow" {
		return recovery.Stop{Stopped: true}
	}
	j, err := s.queue.CancelStarted(ctx, u, id)
	switch {
	case errors.Is(err, jobs.ErrFinished):
		return recovery.Stop{Stopped: true, Message: "it had already finished"}
	case err != nil:
		slog.WarnContext(ctx, "Recovery: could not stop an execution", "job", id, "error", err)
		return recovery.Stop{Message: "the stop request failed: " + err.Error()}
	case j.State == "cancelled":
		return recovery.Stop{Stopped: true}
	}
	return recovery.Stop{Message: "a stop was requested; the execution ends at its next safe point"}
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

func (e itemExecutor) Cancel(ctx context.Context, w recovery.Work, ref string) recovery.Stop {
	return e.s.cancelJob(ctx, w.User, ref)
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
// It says so, and the run keeps the Runbook run in view until it ends.
func (runbookExecutor) Cancel(context.Context, recovery.Work, string) recovery.Stop {
	return recovery.Stop{Message: "a Runbook run is left to its people: abandon it in Runbooks"}
}

// restoreRef is where a restore step stands: the snapshot it restores
// (chosen when the run started, the same for every attempt), and its
// executions.
type restoreRef struct {
	Phase    string `json:"phase"` // restore, safety, queue
	Snapshot string `json:"snapshot"`
	Job      string `json:"job"`
	Safety   string `json:"safety,omitempty"`
}

// recoverySnapshot chooses the snapshot a restore step restores: the
// policy's newest one that no safety backup of a recovery run made.
func (s recoveryRunSources) recoverySnapshot(ctx context.Context, _ platform.User, policyID string) (string, string, error) {
	var id, snap string
	var at time.Time
	err := s.db.QueryRow(ctx, `SELECT s.id::text,s.snapshot,s.time FROM backup_snapshots s
 WHERE s.policy_id::text=$1 AND s.repository_id IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM backup_runs b WHERE b.trigger='recovery' AND (b.id=s.run_id OR b.job_id IS NOT NULL AND b.job_id=s.job_id))
 ORDER BY s.time DESC LIMIT 1`, policyID).Scan(&id, &snap, &at)
	if err != nil {
		return "", "", err
	}
	return id, snap[:min(8, len(snap))] + " of " + at.UTC().Format("2006-01-02 15:04 UTC"), nil
}

// restoreExecutor restores the snapshot chosen when the run started
// through the Backups restore code. Alongside (the default) restores into
// a new directory next to the original; replace takes a safety backup with
// the policy first, then restores over the original location through a
// reviewed restore plan.
type restoreExecutor struct{ s recoveryRunSources }

func (e restoreExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	if w.Server == "" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("Choose the Server to restore on: the step's target, or a service with a Server"))
	}
	if w.Snapshot == "" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("No backup was chosen for this restore when the run started"))
	}
	var snapshot, repo string
	if err := e.s.db.QueryRow(ctx, `SELECT snapshot,repository_id::text FROM backup_snapshots WHERE id::text=$1 AND policy_id::text=$2 AND repository_id IS NOT NULL`,
		w.Snapshot, w.Step.Backup).Scan(&snapshot, &repo); err != nil {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("The backup chosen when the run started is no longer in the catalog"))
	}
	ctx = platform.WithChangeOrigin(ctx, platform.OriginManual)
	short := snapshot[:min(8, len(snapshot))]
	if w.Step.RestoreMode != recovery.RestoreReplace {
		target := fmt.Sprintf("%s/%s/%s-%d", recoveryRestoreRoot, w.RunID, w.StepID, w.Attempt)
		p, err := e.s.policies.PrepareRestore(ctx, repo, backuppolicies.RestoreInput{EnvironmentID: w.Server, Snapshot: snapshot, Target: target})
		if err != nil {
			return recovery.Outcome{}, recovery.NotStarted(err)
		}
		j, err := e.s.queue.Enqueue(ctx, w.User, p.Kind, p.Resource, p.Label, p.Payload)
		if err != nil {
			return recovery.Outcome{}, err
		}
		ref, _ := json.Marshal(restoreRef{Phase: "restore", Snapshot: w.Snapshot, Job: j.ID})
		return recovery.Outcome{State: "running", Ref: string(ref), Link: jobLink(j.ID), Message: "Restoring snapshot " + short + " next to the original, into " + target,
			Evidence: []recovery.Evidence{{Kind: "restore", Text: "Snapshot " + short + " restores into " + target + "; the original is not touched", Link: jobLink(j.ID)}}}, nil
	}
	// Over the original: a safety backup first, with the policy's own run.
	p, err := e.s.policies.Prepare(ctx, w.Step.Backup, "recovery")
	if err != nil {
		return recovery.Outcome{}, recovery.NotStarted(err)
	}
	j, err := e.s.queue.Enqueue(ctx, w.User, p.Kind, p.Resource, p.Label, p.Payload)
	if err != nil {
		return recovery.Outcome{}, err
	}
	ref, _ := json.Marshal(restoreRef{Phase: "safety", Snapshot: w.Snapshot, Safety: j.ID})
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
		case recovery.StUnknown:
			// Without a finished safety backup the restore never starts, so
			// nothing was restored and the step may simply run again.
			return recovery.Outcome{State: "failed", Message: "The safety backup was interrupted, so nothing was restored: " + out.Message}, nil
		}
		// The restore over the original is a new start: the engine checks
		// the run, the runner and its claim again, takes the start's unique
		// key and then calls Continue.
		ref.Phase = "queue"
		next, _ := json.Marshal(ref)
		return recovery.Outcome{State: "continue", Ref: string(next), Message: "Safety backup done; restoring over the original next",
			Evidence: []recovery.Evidence{{Kind: "safety-backup", Text: "Safety backup finished", Link: jobLink(ref.Safety)}}}, nil
	case "queue":
		// Core stopped between the safety backup and the restore: the
		// engine's start key says whether the restore may have started.
		return recovery.Outcome{State: "continue", Ref: raw}, nil
	}
	out := e.s.follow(ctx, "job:"+ref.Job)
	if out.State == "succeeded" {
		out.Message = "The restore finished"
	}
	out.Link = jobLink(ref.Job)
	return out, nil
}

// Continue queues the restore over the original location, once: the
// engine took this start's unique key first.
func (e restoreExecutor) Continue(ctx context.Context, w recovery.Work, raw string) (recovery.Outcome, error) {
	var ref restoreRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil || ref.Phase != "queue" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("The restore's record is not readable"))
	}
	if ref.Snapshot != w.Snapshot || w.Snapshot == "" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("The backup to restore is not the one chosen when the run started"))
	}
	ctx = platform.WithChangeOrigin(ctx, platform.OriginManual)
	by := fmt.Sprintf("%s (recovery run %s step %s attempt %d)", w.User.Username, w.RunID, w.StepID, w.Attempt)
	p, _, err := e.s.policies.PlanRestore(ctx, backuppolicies.RestorePlanInput{SnapshotID: ref.Snapshot, Destination: "original", Overwrite: "always",
		EnvironmentID: w.Server, ConfirmServer: ""}, by)
	if err != nil {
		return recovery.Outcome{}, recovery.NotStarted(err)
	}
	// The person typed the plan's name and signed in again to start a run
	// with this destructive step, and saw the backup it restores: that
	// stands for the restore's own confirmation.
	loaded, err := e.s.policies.LoadPlan(ctx, p.ID)
	if err != nil {
		return recovery.Outcome{}, recovery.NotStarted(err)
	}
	j, code, err := e.s.policies.QueuePlan(ctx, w.User, p.ID, p.Digest, loaded.Confirm)
	if err != nil {
		if code != 0 {
			return recovery.Outcome{}, recovery.NotStarted(err)
		}
		return recovery.Outcome{}, fmt.Errorf("Could not queue the restore: %w", err)
	}
	ref.Phase, ref.Job = "restore", j.ID
	next, _ := json.Marshal(ref)
	return recovery.Outcome{State: "running", Ref: string(next), Link: jobLink(j.ID), Message: "Restoring over the original",
		Evidence: []recovery.Evidence{{Kind: "restore", Text: "Restore over the original location queued", Link: jobLink(j.ID)}}}, nil
}

func (e restoreExecutor) Cancel(ctx context.Context, w recovery.Work, raw string) recovery.Stop {
	var ref restoreRef
	if json.Unmarshal([]byte(raw), &ref) != nil {
		return recovery.Stop{Message: "the restore's record is not readable"}
	}
	out := recovery.Stop{Stopped: true}
	for _, j := range []string{ref.Safety, ref.Job} {
		if j == "" {
			continue
		}
		if st := e.s.cancelJob(ctx, w.User, "job:"+j); !st.Stopped {
			out = st
		}
	}
	return out
}

// checkExecutor checks that the step's Server answers through its agent,
// and that its uptime monitor's check passes (monitorChecks). A check with
// nothing to check fails.
type checkExecutor struct{ s recoveryRunSources }

func (e checkExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	if w.Server == "" && w.Step.Monitor == "" {
		return recovery.Outcome{State: "failed", Message: "Nothing to check: the step names no Server"}, nil
	}
	evidence := []recovery.Evidence{}
	if w.Server != "" {
		if !e.s.agents.Online(ctx, w.Server) {
			return recovery.Outcome{State: "failed", Message: "The Server's agent does not answer"}, nil
		}
		evidence = append(evidence, recovery.Evidence{Kind: "check", Text: "Agent connected"})
	}
	if w.Step.Monitor == "" {
		return recovery.Outcome{State: "succeeded", Message: "The Server's agent answers", Evidence: evidence}, nil
	}
	if e.s.uptime == nil || !e.s.has("uptime") {
		return recovery.Outcome{State: "failed", Message: "This edition has no uptime monitors to check"}, nil
	}
	ref := platform.ID()
	e.s.checks.start(ctx, ref, w.Step.Monitor, e.s.uptime.Probe)
	return recovery.Outcome{State: "running", Ref: ref, Message: "The monitor's check is running", Evidence: evidence}, nil
}

// Poll reads a monitor's check. Another Core, or this one after a restart,
// knows nothing of it and checks again: a check changes nothing.
func (e checkExecutor) Poll(ctx context.Context, w recovery.Work, ref string) (recovery.Outcome, error) {
	if w.Step.Monitor == "" || e.s.uptime == nil {
		return e.Start(ctx, w)
	}
	res, err, done := e.s.checks.read(ref)
	if !done {
		e.s.checks.start(ctx, ref, w.Step.Monitor, e.s.uptime.Probe)
		return recovery.Outcome{State: "running", Ref: ref}, nil
	}
	return monitorOutcome(w, res, err), nil
}

func (e checkExecutor) Cancel(_ context.Context, _ recovery.Work, ref string) recovery.Stop {
	e.s.checks.stop(ref)
	return recovery.Stop{Stopped: true}
}

// approvalExecutor asks Approvals and waits for the answer.
type approvalExecutor struct{ s recoveryRunSources }

// Start asks for a new Approval for each attempt; its title and
// description name nothing from the plan.
func (e approvalExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	a, err := e.s.approvals.Open(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: "recovery-step", RunID: w.RunID + "/" + w.StepID,
		Key: fmt.Sprintf("step-%s-%s-%d", w.RunID, w.StepID, w.Attempt), Title: recovery.StepApprovalTitle, Description: recovery.ApprovalDescription(w.RunID), RequireAuth: true,
		DisallowSelf: true, Groups: w.Groups, StartedBy: w.User})
	if err != nil {
		return recovery.Outcome{}, recovery.NotStarted(err)
	}
	return recovery.Outcome{State: "running", Ref: a.ID, Link: "#Approvals", Message: "Waiting for the Approval"}, nil
}

func (e approvalExecutor) Poll(ctx context.Context, _ recovery.Work, ref string) (recovery.Outcome, error) {
	a, err := e.s.approvals.ByID(ctx, ref)
	if err != nil {
		return recovery.Outcome{}, err
	}
	return recovery.ApprovalOutcome(a.State, a.Responder), nil
}

func (e approvalExecutor) Cancel(ctx context.Context, w recovery.Work, _ string) recovery.Stop {
	e.s.approvals.Close(ctx, "recovery-step", w.RunID+"/"+w.StepID)
	return recovery.Stop{Stopped: true}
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

func (notifyExecutor) Cancel(context.Context, recovery.Work, string) recovery.Stop {
	return recovery.Stop{Stopped: true}
}
