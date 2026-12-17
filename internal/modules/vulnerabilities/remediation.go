package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// remediationSchema is the third schema version: mitigations, remediation
// runs, AI drafts and report deliveries.
const remediationSchema = `ALTER TABLE vuln_exceptions DROP CONSTRAINT vuln_exceptions_kind_check;
ALTER TABLE vuln_exceptions ADD CONSTRAINT vuln_exceptions_kind_check CHECK(kind IN ('accept','suppress','gate','mitigate')),
 ADD COLUMN mitigation text NOT NULL DEFAULT '',ADD COLUMN residual_risk text NOT NULL DEFAULT '';
ALTER TABLE vuln_settings ADD COLUMN ai_key text NOT NULL DEFAULT '',ADD COLUMN report_sent timestamptz,ADD COLUMN ai_weekly timestamptz,ADD COLUMN pruned_at timestamptz;
CREATE TABLE vuln_runs(id uuid PRIMARY KEY,plan_id uuid NOT NULL REFERENCES vuln_plans(id) ON DELETE CASCADE,job_id uuid,
 status text NOT NULL CHECK(status IN ('scheduled','queued','running','succeeded','partial','failed','cancelled')),
 requested_by text NOT NULL,requested_by_id uuid,override text NOT NULL DEFAULT '',scheduled_for timestamptz,started_at timestamptz,finished_at timestamptz,
 procedures jsonb NOT NULL DEFAULT '{}',steps jsonb NOT NULL DEFAULT '[]',created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX vuln_runs_plan ON vuln_runs(plan_id,created_at DESC);
CREATE TABLE vuln_drafts(id uuid PRIMARY KEY,kind text NOT NULL,subject text NOT NULL DEFAULT '',title text NOT NULL,content text NOT NULL DEFAULT '',model text NOT NULL DEFAULT '',
 evidence jsonb NOT NULL DEFAULT '{}',status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','draft','reviewed','rejected','failed')),error text NOT NULL DEFAULT '',
 created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),reviewed_by text NOT NULL DEFAULT '',reviewed_at timestamptz,note text NOT NULL DEFAULT '');
CREATE TABLE vuln_reports(id uuid PRIMARY KEY,kind text NOT NULL,format text NOT NULL,channel text NOT NULL,actor text NOT NULL,at timestamptz NOT NULL DEFAULT now(),summary text NOT NULL DEFAULT '');`

// Target is a workload a remediation step redeploys: a container, or
// services of a saved Compose stack.
type Target struct {
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	StackID  string   `json:"stackId,omitempty"`
	Services []string `json:"services,omitempty"`
	// Containers are the step's containers of a stack, to check before it
	// is redeployed whether a pull changes anything.
	Containers []string `json:"-"`
}

// BackupEvidence is the backup a step relied on.
type BackupEvidence struct {
	PolicyID   string    `json:"policyId"`
	Policy     string    `json:"policy"`
	RunID      string    `json:"runId"`
	FinishedAt time.Time `json:"finishedAt"`
	Ran        bool      `json:"ran"`
}

// ContainerState is a container before or after a step.
type ContainerState struct {
	// ID is the container's own, to find it again once a recreate renamed
	// it.
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	ImageID string `json:"imageId"`
	Running bool   `json:"running"`
	Health  string `json:"health"`
}

// StepResult is what a remediation step did. Status is succeeded (healthy
// and the findings no longer reported, so they are verified), failed,
// skipped, rolled-back (unhealthy, previous images restored),
// rollback-failed, stopped (not run: too many failures, or the run was
// cancelled), stale, excluded (the plan excludes it), unchanged (it changed
// nothing, as when a build produced the image that already runs),
// waiting-upstream (no newer image or package with the fix is published:
// planned so, or the step found it so), no-fix (no fixed version exists),
// restart-needed (installed; the server runs the fix once it restarts,
// which the policy left to a person or a later window, and Pending are the
// findings waiting for it), manual (all or part of it is done by hand:
// Compose projects WeManageIt does not manage, excluded places, kernel
// packages whose fix ships under a new name without an installed kernel
// metapackage, or the removal of an old kernel; Manual lists them),
// interrupted (Core stopped while it ran, or it stalled and was stopped:
// check the server), unverified (it changed something and is healthy, but
// the rescan could not read what it changed, so its findings are neither
// verified nor still reported), pending (not started yet) or running
// (started; Core records the outcome).
// Failed, rolled-back, rollback-failed and stale count towards the failure
// limit; the others do not.
type StepResult struct {
	Manual []string `json:"manual,omitempty"`
	// Pending are the findings that wait for the server to restart.
	Pending []string `json:"pending,omitempty"`
	// Workloads says, for a server's packages, how the containers on it
	// that did not change fared; Before and After list only those whose
	// health changed or that are unhealthy or stopped afterwards.
	Workloads string `json:"workloads,omitempty"`
	// ran is set once the step changed something, which makes it a canary.
	ran         bool
	Index       int               `json:"index"`
	Action      string            `json:"action"`
	Target      string            `json:"target"`
	Environment string            `json:"environment"`
	Status      string            `json:"status"`
	Detail      string            `json:"detail"`
	Backup      *BackupEvidence   `json:"backup,omitempty"`
	Before      []ContainerState  `json:"before"`
	After       []ContainerState  `json:"after"`
	Findings    []PlanFinding     `json:"findings"`
	Resolved    []string          `json:"resolved"`
	Remaining   []string          `json:"remaining"`
	Rollback    RollbackResult    `json:"rollback"`
	Batch       int               `json:"batch"`
	StartedAt   *time.Time        `json:"startedAt"`
	FinishedAt  *time.Time        `json:"finishedAt"`
	Procedure   string            `json:"procedure,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`
	// Host is what a host step restarted.
	Host *HostSteps `json:"host,omitempty"`
}

// RollbackResult states a step's rollback condition and what happened.
type RollbackResult struct {
	Condition string `json:"condition"`
	Attempted bool   `json:"attempted"`
	Result    string `json:"result"`
}

// Run is an execution of a reviewed remediation plan.
type Run struct {
	ID           string            `json:"id"`
	PlanID       string            `json:"planId"`
	Plan         string            `json:"plan"`
	JobID        string            `json:"jobId"`
	Status       string            `json:"status"`
	RequestedBy  string            `json:"requestedBy"`
	Override     string            `json:"override"`
	ScheduledFor *time.Time        `json:"scheduledFor"`
	StartedAt    *time.Time        `json:"startedAt"`
	FinishedAt   *time.Time        `json:"finishedAt"`
	Procedures   map[string]string `json:"procedures"`
	Steps        []StepResult      `json:"steps"`
	CreatedAt    time.Time         `json:"createdAt"`
	// Summary is worked out from the steps, for runs of any age.
	Summary RunSummary `json:"summary"`
}

// RunRequest starts a plan now or in the next maintenance window. Override
// and Procedures are the plan's (set with its amendment and approved with
// it): a run outside the required windows uses the plan's override, and a
// request that gives others is refused. Procedures maps step numbers (from
// 0) to a Procedure run instead of the step's own action.
type RunRequest struct {
	When       string            `json:"when"`
	Override   string            `json:"override"`
	Procedures map[string]string `json:"procedures"`
}

type gateBypass struct{}

// WithoutGate marks a context whose deployments skip the vulnerability
// gate: rollbacks to the images that ran before.
func WithoutGate(ctx context.Context) context.Context {
	return context.WithValue(ctx, gateBypass{}, true)
}

type stepLimit struct{}

// detached is the context of a rollback: past the gate, and with its own
// time (the step's limit, kept on ctx), since a step that timed out or
// was cancelled has none left.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	d, _ := ctx.Value(stepLimit{}).(time.Duration)
	if d <= 0 {
		d = 30 * time.Minute
	}
	return context.WithTimeout(WithoutGate(context.WithoutCancel(ctx)), d)
}

func bypassed(ctx context.Context) bool { return ctx.Value(gateBypass{}) != nil }

// window reports whether now is in a maintenance window and when the next
// one starts.
func window(windows []Window, now time.Time) (bool, *time.Time) {
	return maintenance.Open(windows, now)
}

const runColumns = `r.id::text,r.plan_id::text,p.name,COALESCE(r.job_id::text,''),r.status,r.requested_by,r.override,r.scheduled_for,r.started_at,r.finished_at,r.procedures,r.steps,r.created_at
 FROM vuln_runs r JOIN vuln_plans p ON p.id=r.plan_id`

func scanRun(row pgx.Row) (Run, error) {
	var run Run
	var procedures, steps []byte
	err := row.Scan(&run.ID, &run.PlanID, &run.Plan, &run.JobID, &run.Status, &run.RequestedBy, &run.Override, &run.ScheduledFor, &run.StartedAt, &run.FinishedAt, &procedures, &steps, &run.CreatedAt)
	run.Procedures, run.Steps = map[string]string{}, []StepResult{}
	_ = json.Unmarshal(procedures, &run.Procedures)
	_ = json.Unmarshal(steps, &run.Steps)
	run.Summary = summarizeRun(run.Steps)
	return run, err
}

func (m *Module) runs(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	_ = m.reconcileRuns(r.Context(), false)
	rows, err := m.DB.Query(r.Context(), `SELECT `+runColumns+` WHERE ($1='' OR r.plan_id::text=$1) AND ($2 OR p.filter->>'environment'=ANY($3)) ORDER BY r.created_at DESC LIMIT 100`, r.URL.Query().Get("plan"), sc.all, sc.envs)
	if err != nil {
		platform.Error(w, 500, "Could not load remediation runs")
		return
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load remediation runs")
			return
		}
		out = append(out, run)
	}
	platform.JSON(w, 200, out)
}

// unfinished is what a run records for steps its execution never finished.
const unfinished = "Not finished: the run's execution ended before recording this step (Core restarted, or the execution was stopped). Check the Server before running it again"

// interruptedStep is what a run records for the step Core stopped in the
// middle of: what it changed is unknown.
const interruptedStep = "Core stopped while this step ran, so what it changed is not known: check the Server"

// resumable says whether a run's steps were recorded by a Core that marks
// each step before it runs it (pending, then running), so the step in
// flight when the execution ended is known. Runs from before that are not
// resumed: the step in flight could be any not recorded.
func resumable(steps []StepResult) bool {
	return slices.ContainsFunc(steps, func(s StepResult) bool { return s.Status == "pending" || s.Status == "running" })
}

// ReconcileRuns finishes or goes on with runs whose execution ended without
// finishing them, as when Core restarts during a run. A run that Core
// stopped (not a person, nor its time limit) goes on: the step that was
// running is marked interrupted, for a person to check, and a new execution
// runs the steps not started yet, as the run's requester. Other runs fail,
// and the steps they had not recorded are stopped. An execution that ended
// only recently and was not stopped by Core may still be writing, so it
// gets two minutes.
func (m *Module) ReconcileRuns(ctx context.Context) error { return m.reconcileRuns(ctx, true) }

// reconcileRuns is ReconcileRuns; reads (resume false) leave runs that can
// go on to the watcher.
func (m *Module) reconcileRuns(ctx context.Context, resume bool) error {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.plan_id::text,r.steps,j.interrupted AND NOT j.cancel_requested FROM vuln_runs r JOIN jobs j ON j.id=r.job_id
 WHERE r.status IN ('queued','running') AND j.state IN ('succeeded','failed','cancelled') AND (j.interrupted OR j.finished_at<now()-interval '2 minutes')`)
	if err != nil {
		return err
	}
	type stuck struct {
		id, plan string
		steps    []StepResult
		stopped  bool
	}
	list := []stuck{}
	for rows.Next() {
		var s stuck
		var raw []byte
		if err = rows.Scan(&s.id, &s.plan, &raw, &s.stopped); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal(raw, &s.steps)
		list = append(list, s)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, s := range list {
		if s.stopped && resumable(s.steps) {
			if !resume {
				continue
			}
			handled, err := m.resumeRun(ctx, s.id, s.plan, s.steps)
			if err != nil {
				return err
			}
			if handled {
				continue
			}
		}
		if err = m.abandonRun(ctx, s.id, s.steps, unfinished); err != nil {
			return err
		}
	}
	return nil
}

// abandonRun fails a run that cannot go on: the step that was running is
// interrupted, and the steps not recorded are stopped, saying why.
func (m *Module) abandonRun(ctx context.Context, id string, steps []StepResult, why string) error {
	for i := range steps {
		switch {
		case steps[i].Status == "running":
			steps[i].Status, steps[i].Detail = "interrupted", interruptedStep+" before running it again"
		case steps[i].Status == "pending", steps[i].Status == "skipped" && steps[i].Detail == "":
			// Recorded steps have a detail; ones with nothing to run say so.
			steps[i].Status, steps[i].Detail = "stopped", why
		}
	}
	raw, _ := json.Marshal(steps)
	tag, err := m.DB.Exec(ctx, `UPDATE vuln_runs SET status='failed',finished_at=now(),steps=$2 WHERE id::text=$1 AND status IN ('queued','running')`, id, raw)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	// Core refused to go on with the run: the audit trail says so, and why.
	return platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: "system", Action: "vulnerability.remediation.abandon", Resource: id, Outcome: "refused",
		Details: map[string]string{"reason": why}})
}

// resumeRun goes on with a run Core stopped: the step that was running is
// interrupted, and a new execution runs the steps not started. It is not
// handled (the run is abandoned) when its requester is no longer an active
// administrator; it waits while another execution of the plan runs; a
// change freeze stops the rest.
func (m *Module) resumeRun(ctx context.Context, id, plan string, steps []StepResult) (bool, error) {
	var u platform.User
	var started *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role,r.started_at FROM vuln_runs r JOIN users u ON u.id=r.requested_by_id
 WHERE r.id::text=$1 AND u.status='active' AND u.role='admin'`, id).Scan(&u.ID, &u.Username, &u.Role, &started); err != nil {
		return false, nil
	}
	// Core was down for long: what was not run waits for a person.
	if resumeLate(started, steps, m.now()) {
		return true, m.abandonRun(ctx, id, steps, fmt.Sprintf("Not run: Core was stopped for more than %d hours during the run; run the plan again", int(resumeWithin.Hours())))
	}
	// The new execution marks the step that was running interrupted when it
	// starts; writing the steps here could overwrite what it records.
	j, err := m.Jobs.Enqueue(platform.WithChangeOrigin(ctx, platform.OriginRemediation), u, "vulnerability.remediate", "vulnerability-remediation:"+plan, "Remediate: run "+id[:8]+", going on after Core restarted",
		struct {
			RunID  string
			Resume bool
		}{id, true})
	if errors.Is(err, jobs.ErrBusy) {
		return true, nil
	}
	if _, _, frozen := platform.FrozenChange(err); frozen {
		return true, m.abandonRun(ctx, id, steps, "Not run: a change freeze began while Core restarted; run the plan again after it")
	}
	if err != nil {
		return false, nil
	}
	if _, err = m.DB.Exec(ctx, `UPDATE vuln_runs SET job_id=$2 WHERE id::text=$1`, id, j.ID); err != nil {
		return true, err
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: "vulnerability.remediation.resume", Resource: id, Outcome: "success"})
	return true, nil
}

// resumeSteps works out how a run Core stopped goes on: the steps of order
// not started yet (left), how many recorded steps count towards the failure
// limit, and whether a recorded step passed the canary. A step Core stopped
// in the middle of (running, or interrupted) did not pass it: what it did is
// not known, so the next step runs alone as the canary. ok is false when the
// recorded steps are not the plan's (another count, or another action or
// target at an index), and the run must not go on.
func resumeSteps(items []PlanItem, steps []StepResult, order []int) (left []int, failures int, passed, ok bool) {
	if len(steps) != len(items) {
		return nil, 0, false, false
	}
	for i, item := range items {
		if steps[i].Action != item.Action || steps[i].Target != item.Target {
			return nil, 0, false, false
		}
	}
	left = []int{}
	for _, i := range order {
		s := steps[i]
		switch {
		case s.Status == "pending":
			left = append(left, i)
		case failedStep(s.Status):
			failures++
			passed = true
		case slices.Contains([]string{"succeeded", "restart-needed", "proposed", "unverified"}, s.Status):
			passed = true
		}
	}
	return left, failures, passed, true
}

// resumeWithin is how long after its last recorded activity a run Core
// stopped still goes on by itself; after that, a person runs the plan again
// rather than it changing servers hours later with no one watching.
const resumeWithin = 3 * time.Hour

// resumeLate says whether a run's last recorded activity (its start, or a
// step starting or finishing) is longer ago than resumeWithin.
func resumeLate(started *time.Time, steps []StepResult, now time.Time) bool {
	last := time.Time{}
	if started != nil {
		last = *started
	}
	for _, s := range steps {
		for _, t := range []*time.Time{s.StartedAt, s.FinishedAt} {
			if t != nil && t.After(last) {
				last = *t
			}
		}
	}
	return last.IsZero() || now.Sub(last) > resumeWithin
}

// cancelRequested says whether a person stopped the current execution.
func (m *Module) cancelRequested(ctx context.Context) bool {
	var requested bool
	_ = m.DB.QueryRow(context.WithoutCancel(ctx), `SELECT cancel_requested FROM jobs WHERE id::text=$1`, jobs.Current(ctx)).Scan(&requested)
	return requested
}

func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	_ = m.reconcileRuns(r.Context(), false)
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	run, err := scanRun(m.DB.QueryRow(r.Context(), `SELECT `+runColumns+` WHERE r.id::text=$1 AND ($2 OR p.filter->>'environment'=ANY($3))`, r.PathValue("id"), sc.all, sc.envs))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	platform.JSON(w, 200, run)
}

func (m *Module) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE vuln_runs SET status='cancelled',finished_at=now() WHERE id::text=$1 AND status='scheduled'`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only scheduled runs can be cancelled here; cancel a running one from its execution")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.remediation.cancel", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// startRun runs a reviewed plan now or schedules it for the next window.
func (m *Module) startRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RunRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Override = strings.TrimSpace(in.Override)
	ctx := r.Context()
	plan, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if !planActive(w, plan) {
		return
	}
	if plan.Status != "reviewed" {
		platform.Error(w, 409, "Only reviewed plans run; review it first")
		return
	}
	// Substitutions and the override are approved with the plan, not given
	// to a run.
	if len(in.Procedures) > 0 && !maps.Equal(in.Procedures, plan.Procedures) {
		platform.Error(w, 409, "Procedure substitutions are part of the plan: set them on the plan and have it approved again")
		return
	}
	if in.Override != "" && in.Override != plan.Override {
		platform.Error(w, 409, "The reason to run outside the maintenance windows is part of the plan: set it on the plan and have it approved again")
		return
	}
	// A plan an older version made with steps planned differently now is
	// made again rather than run.
	if outdated := m.outdatedSteps(ctx, plan); len(outdated) > 0 {
		platform.Error(w, 409, "Make the plan again: "+strings.Join(outdated, "; "))
		return
	}
	g, err := m.governance(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	inside, next := window(g.Windows, m.now())
	in.Override = ""
	if in.When == "now" && !inside {
		in.Override = plan.Override
	}
	u := platform.CurrentUser(r)
	procedures, _ := json.Marshal(plan.Procedures)
	id := platform.ID()
	switch in.When {
	case "window":
		if next == nil {
			platform.Error(w, 400, "No maintenance window is defined; add one under Policy")
			return
		}
		when := *next
		if inside {
			when = m.now()
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_runs(id,plan_id,status,requested_by,requested_by_id,scheduled_for,procedures) VALUES($1,$2,'scheduled',$3,$4,$5,$6)`,
			id, r.PathValue("id"), u.Username, u.ID, when, procedures); err != nil {
			platform.Error(w, 500, "Could not schedule the run")
			return
		}
		platform.Audit(m.DB, r, "vulnerability.remediation.schedule", id, "success")
		m.Wake()
		platform.JSON(w, 200, map[string]any{"id": id, "scheduledFor": when})
		return
	case "now":
	default:
		platform.Error(w, 400, "when is now or window")
		return
	}
	if g.Remediation.RequireWindow && !inside && in.Override == "" {
		message := "Outside the maintenance windows"
		if next != nil {
			message += "; the next starts " + next.UTC().Format("2006-01-02 15:04 UTC")
		}
		platform.Error(w, 409, message+". Schedule it for the window, or set a reason to run it now on the plan and have it approved")
		return
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_runs(id,plan_id,status,requested_by,requested_by_id,override,procedures) VALUES($1,$2,'queued',$3,$4,$5,$6)`,
		id, r.PathValue("id"), u.Username, u.ID, in.Override, procedures); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	j, err := m.Jobs.Enqueue(ctx, u, "vulnerability.remediate", "vulnerability-remediation:"+r.PathValue("id"), "Remediate: run "+id[:8], struct{ RunID string }{id})
	if err != nil {
		_, _ = m.DB.Exec(ctx, `DELETE FROM vuln_runs WHERE id=$1`, id)
	} else {
		_, _ = m.DB.Exec(ctx, `UPDATE vuln_runs SET job_id=$2 WHERE id=$1`, id, j.ID)
		platform.Audit(m.DB, r, "vulnerability.remediation.start", id, "success")
	}
	jobs.Accepted(w, j, err)
}

// startScheduled queues runs whose window has come.
func (m *Module) startScheduled(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.plan_id::text,u.id::text,u.username,u.role FROM vuln_runs r JOIN users u ON u.id=r.requested_by_id
 WHERE r.status='scheduled' AND r.scheduled_for<=$1 AND u.status='active' AND u.role='admin'`, m.now())
	if err != nil {
		return err
	}
	type due struct {
		id, plan string
		u        platform.User
	}
	list := []due{}
	for rows.Next() {
		var d due
		if err = rows.Scan(&d.id, &d.plan, &d.u.ID, &d.u.Username, &d.u.Role); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	// Freeze windows that hold automatic changes hold scheduled runs.
	ctx = platform.WithChangeOrigin(ctx, platform.OriginRemediation)
	for _, d := range list {
		j, err := m.Jobs.Enqueue(ctx, d.u, "vulnerability.remediate", "vulnerability-remediation:"+d.plan, "Remediate: run "+d.id[:8], struct{ RunID string }{d.id})
		if errors.Is(err, jobs.ErrBusy) {
			continue
		}
		if deferral, until, frozen := platform.FrozenChange(err); frozen {
			// During a change freeze the run waits for the first maintenance
			// window after it, or is cancelled when the freeze skips.
			if deferral == "skip" {
				_, _ = m.DB.Exec(ctx, `UPDATE vuln_runs SET status='cancelled',finished_at=now() WHERE id=$1`, d.id)
				continue
			}
			next := m.now().Add(15 * time.Minute)
			if until != nil {
				next = *until
			}
			if g, gerr := m.governance(ctx); gerr == nil {
				next = maintenance.NextStart(g.Windows, next)
			}
			_, _ = m.DB.Exec(ctx, `UPDATE vuln_runs SET scheduled_for=$2 WHERE id=$1`, d.id, next)
			continue
		}
		if err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_runs SET status='queued',job_id=$2 WHERE id=$1`, d.id, j.ID); err != nil {
			return err
		}
	}
	return nil
}

var executable = []string{"upgrade-packages", "install-packages", "kernel-upgrade", "update-image", "use-fixed-image", "rebuild", "rebuild-image"}

// executeRemediation runs a plan's steps: a canary first, then batches,
// stopping after the policy's failure limit. Each step is recorded as
// running before it starts, so when Core stops during a run the step in
// flight is known: the run goes on with the steps not started when Core
// starts again (Resume), and that step is left for a person to check.
func (m *Module) executeRemediation(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct {
		RunID  string
		Resume bool
	}
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid remediation run")
	}
	// Progress noted, to stop a step that stalls (Compose and pull output
	// is filtered where it is written, pullOutput); exports that failed not
	// tried again in this run.
	progress := newProgressWriter(out)
	out = progress
	ctx = withRunFailures(ctx)
	run, err := scanRun(m.DB.QueryRow(ctx, `SELECT `+runColumns+` WHERE r.id::text=$1`, in.RunID))
	if err != nil {
		return errors.New("The remediation run was deleted")
	}
	plan, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, run.PlanID))
	if err != nil || plan.Status != "reviewed" {
		return errors.New("The plan is no longer reviewed")
	}
	// The run does only what the plan's approval covers.
	if !maps.Equal(run.Procedures, plan.Procedures) || (run.Override != "" && run.Override != plan.Override) {
		// Steps a resumed run recorded as pending or running are closed too.
		_ = m.abandonRun(ctx, run.ID, run.Steps, "Not run: the plan's Procedure substitutions or override changed")
		return errors.New("The run's Procedure substitutions or override are not the ones the plan was approved with")
	}
	g, err := m.governance(ctx)
	if err != nil {
		return err
	}
	if inside, next := window(g.Windows, m.now()); g.Remediation.RequireWindow && !inside && run.Override == "" {
		message := "Outside the maintenance windows"
		if next != nil {
			message += "; the next starts " + next.UTC().Format("2006-01-02 15:04 UTC")
		}
		if in.Resume {
			// Core came back after the window closed: what was not run waits
			// for the plan to run again.
			_ = m.abandonRun(ctx, run.ID, run.Steps, "Not run: Core restarted after the maintenance window closed; run the plan again in a window")
		} else {
			_, _ = m.DB.Exec(ctx, `UPDATE vuln_runs SET status='failed',finished_at=now() WHERE id=$1`, run.ID)
		}
		return errors.New(message)
	}
	if _, err = m.DB.Exec(ctx, `UPDATE vuln_runs SET status='running',started_at=COALESCE(started_at,now()),job_id=$2 WHERE id=$1`, run.ID, jobs.Current(ctx)); err != nil {
		return err
	}
	if run.Override != "" {
		fmt.Fprintf(out, "Running outside the maintenance windows: %s\n", run.Override)
	}
	results := make([]StepResult, len(plan.Items))
	order := []int{}
	excluded := func(i int) []string {
		kept, why := splitPlaces(plan.Items[i].Places, stepExclusions(plan, i, run.Procedures))
		if len(why) > 0 && len(kept) == 0 {
			return why
		}
		return nil
	}
	for i, item := range plan.Items {
		results[i] = StepResult{Index: i, Action: item.Action, Target: item.Target, Findings: item.Findings, Before: []ContainerState{}, After: []ContainerState{},
			Resolved: []string{}, Remaining: []string{}, Status: "pending"}
		if run.Procedures[strconv.Itoa(i)] != "" || slices.Contains(executable, item.Action) {
			if why := excluded(i); why != nil {
				results[i].Status, results[i].Detail, results[i].Manual = "excluded", "Excluded from the plan: "+strings.Join(why, "; "), why
				continue
			}
			order = append(order, i)
			continue
		}
		// Nothing to run: said as what it waits for.
		results[i].Environment = placesNames(item)
		switch item.Action {
		case "no-fix":
			results[i].Status, results[i].Detail = "no-fix", item.Detail
		case "waiting-upstream", "no-candidate":
			results[i].Status, results[i].Detail = "waiting-upstream", item.Detail
		default:
			results[i].Status, results[i].Detail = "skipped", "Nothing to run: "+item.Detail
		}
	}
	failures, succeeded, manual, unverified := 0, 0, 0, 0
	canary := true
	// Going on after Core restarted: steps already recorded keep what they
	// recorded, and only those not started run.
	if in.Resume {
		left, failed, passed, ok := resumeSteps(plan.Items, run.Steps, order)
		if !ok {
			// The steps recorded are not this plan's: going on could run a step
			// again, or the wrong one.
			_ = m.abandonRun(ctx, run.ID, run.Steps, "Not run: the plan's steps changed while Core restarted; run the plan again")
			return errors.New("The plan's steps changed while Core restarted, so the run does not go on")
		}
		for i := range results {
			if !slices.Contains(left, i) && slices.Contains(order, i) {
				results[i] = run.Steps[i]
				if results[i].Status == "running" {
					results[i].Status, results[i].Detail = "interrupted", interruptedStep+". The run went on with the other steps"
				}
			}
		}
		failures, canary, order = failed, !passed, left
		fmt.Fprintf(out, "Going on with the run after Core restarted: %d steps not started yet.\n", len(order))
	}
	record := func() error {
		raw, _ := json.Marshal(results)
		_, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_runs SET steps=$2 WHERE id=$1`, run.ID, raw)
		return err
	}
	save := func() { _ = record() }
	save()
	// stopping says whether Core is stopping (not a person, nor the run's
	// time limit): the run then goes on when Core starts again.
	stopping := func() bool {
		return errors.Is(ctx.Err(), context.Canceled) && !m.cancelRequested(ctx)
	}
	fmt.Fprintf(out, "Remediation of %s: %d steps to run, the first that changes something as a canary, then in batches of %d.\n", plan.Name, len(order), g.Remediation.BatchSize)
	interrupted := false
	// leftBehind is set once a stalled step did not stop when asked: it may
	// still be changing a Server (a rollback runs with its own time), so no
	// other step starts, and the execution (with the plan's lock) ends only
	// once it has returned.
	var leftBehind <-chan struct{}
	const behind = "Not run: an earlier step stalled and did not stop when asked, so it may still be changing a Server; run the plan again once it is checked"
	defer func() {
		if leftBehind != nil {
			fmt.Fprintln(out, "Waiting for the stalled step to end before the run ends.")
			<-leftBehind
		}
	}()
	for b, next := 0, 0; next < len(order) && !interrupted; b++ {
		size := g.Remediation.BatchSize
		if canary {
			size = 1
		}
		batch := order[next:min(next+size, len(order))]
		next += len(batch)
		if ctx.Err() != nil && stopping() {
			interrupted = true
			break
		}
		if failures >= g.Remediation.FailureLimit || ctx.Err() != nil || leftBehind != nil {
			why := fmt.Sprintf("Not run: the run stopped after %d failed steps", failures)
			switch {
			case leftBehind != nil:
				why = behind
			case ctx.Err() != nil:
				why = "Not run: the run was cancelled or ran out of time"
			}
			for _, i := range batch {
				results[i].Status, results[i].Detail = "stopped", why
			}
			continue
		}
		label := fmt.Sprintf("Batch %d", b+1)
		if canary {
			label = "Canary"
		}
		fmt.Fprintf(out, "%s: %d steps.\n", label, len(batch))
		for _, i := range batch {
			if ctx.Err() != nil && stopping() {
				interrupted = true
				break
			}
			if leftBehind != nil {
				results[i].Status, results[i].Detail = "stopped", behind
				continue
			}
			results[i].Batch = b + 1
			// Recorded before it starts, so a restart knows it was in flight.
			began := m.now()
			results[i].Status, results[i].StartedAt = "running", &began
			// Unrecorded, a restart would see the step as not started and run
			// it again: it does not start.
			if err := record(); err != nil {
				fmt.Fprintf(out, "Step %d not started: could not record it as running (%v).\n", i+1, err)
				return fmt.Errorf("Could not record step %d as running, so the run stopped before it: %w", i+1, err)
			}
			// Exclusions added since the run started still apply.
			var raw []byte
			if m.DB.QueryRow(ctx, `SELECT exclusions FROM vuln_plans WHERE id::text=$1`, plan.ID).Scan(&raw) == nil {
				_ = json.Unmarshal(raw, &plan.Exclusions)
			}
			if why := excluded(i); why != nil {
				results[i].Status, results[i].Detail, results[i].Manual = "excluded", "Excluded from the plan: "+strings.Join(why, "; "), why
				fmt.Fprintf(out, "Step %d: %s\n", i+1, results[i].Detail)
			} else {
				// Watched: a step that writes nothing for longer than any of
				// its stages may take is stopped, and the run goes on.
				stall := stallAfter(m.stepTime(g), time.Duration(g.Remediation.HealthSeconds)*time.Second)
				if m.StallTime > 0 {
					stall = m.StallTime
				}
				grace := stopGrace
				if m.StopGrace > 0 {
					grace = m.StopGrace
				}
				r := results[i]
				w := watchStepGrace(ctx, progress, stall, grace, func(sctx context.Context) {
					m.step(sctx, run, plan.Filter.Environment, plan.Items[i], stepExclusions(plan, i, run.Procedures), &r, g, out)
				})
				switch {
				case w.Abandoned:
					// It still runs, with its own copy of the result: nothing
					// else starts until it ends.
					leftBehind = w.left
					done := m.now()
					results[i].Status, results[i].Detail, results[i].FinishedAt = "interrupted", stalledDetail(stall, w, ""), &done
					fmt.Fprintf(out, "  %s\n", results[i].Detail)
				case w.Stalled && ctx.Err() == nil:
					results[i] = r
					if r.Status != "unverified" {
						results[i].Status = "interrupted"
					}
					results[i].Detail = stalledDetail(stall, w, r.Detail)
					fmt.Fprintf(out, "  %s\n", results[i].Detail)
				default:
					results[i] = r
				}
			}
			if ctx.Err() != nil && stopping() {
				// Core stopped while the step ran: it is not known how far it got.
				detail := interruptedStep + ". The run goes on with the other steps when Core starts again"
				if results[i].Detail != "" {
					detail += ". The step recorded: " + results[i].Detail
				}
				results[i].Status, results[i].Detail = "interrupted", detail
				save()
				interrupted = true
				break
			}
			save()
			switch results[i].Status {
			case "succeeded", "proposed", "restart-needed":
				succeeded++
			case "manual", "skipped", "excluded", "unchanged", "waiting-upstream":
				manual++
			case "unverified":
				unverified++
			default:
				failures++
			}
			if canary && (results[i].ran || failures > 0) {
				canary = false
			} else if canary {
				fmt.Fprintf(out, "  Step %d changed nothing, so the next step is the canary.\n", i+1)
			}
		}
	}
	if interrupted {
		// The run stays running: the watcher goes on with it once Core is
		// back (ReconcileRuns).
		fmt.Fprintln(out, "Core is stopping: the steps not started yet run when Core starts again.")
		return errors.New("Core stopped during the run; it goes on with the steps not started when Core starts again")
	}
	summary := summarizeRun(results)
	status := runStatus(summary)
	if ctx.Err() != nil {
		status = "cancelled"
	}
	save()
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_runs SET status=$2,finished_at=now() WHERE id=$1`, run.ID, status); err != nil {
		return err
	}
	fmt.Fprintf(out, "Remediation %s: %d of %d findings verified. %d steps succeeded, %d failed, were rolled back or stopped, and %d changed nothing (no fix to install, left to do by hand, excluded or not in use).\n",
		runLabel(status), summary.Verified, summary.Targeted, succeeded, failures, manual)
	if unverified > 0 {
		fmt.Fprintf(out, "%d %s changed something that could not be scanned afterwards, so %s findings could not be verified.\n", unverified, plural(unverified, "step", "steps"), plural(unverified, "its", "their"))
	}
	if waits := waitingLine(summary); waits != "" {
		fmt.Fprintf(out, "Waiting: %s.\n", waits)
	}
	if needs := needsYouLine(summary); needs != "" {
		fmt.Fprintf(out, "Needs you: %s.\n", needs)
	}
	// The execution fails when steps failed; a run that changed nothing is
	// reported as such, not as a failed execution.
	if failures > 0 || status == "cancelled" {
		return fmt.Errorf("Remediation %s: %d of %d steps did not complete", runLabel(status), failures, len(order))
	}
	return nil
}

// waitingLine names the findings that wait for a restart, on upstream or
// for a fix to exist, or is empty.
func waitingLine(s RunSummary) string {
	parts := []string{}
	if s.WaitingRestart > 0 {
		parts = append(parts, fmt.Sprintf("%d findings for a server restart", s.WaitingRestart))
	}
	if s.WaitingUpstream > 0 {
		parts = append(parts, fmt.Sprintf("%d findings on upstream (no fixed image or package published yet)", s.WaitingUpstream))
	}
	if s.NoFix > 0 {
		parts = append(parts, fmt.Sprintf("%d findings with no fixed version", s.NoFix))
	}
	return strings.Join(parts, ", ")
}

// needsYouLine names what waits on a person, or is empty.
func needsYouLine(s RunSummary) string {
	parts := []string{}
	if s.Manual > 0 {
		parts = append(parts, fmt.Sprintf("%d steps to do by hand", s.Manual))
	}
	if s.Proposed > 0 {
		parts = append(parts, fmt.Sprintf("%d merge requests waiting", s.Proposed))
	}
	if s.Restart > 0 {
		parts = append(parts, fmt.Sprintf("%d servers to restart", s.Restart))
	}
	if s.Interrupted > 0 {
		parts = append(parts, fmt.Sprintf("%d steps to check (stopped before they finished)", s.Interrupted))
	}
	if s.Unverified > 0 {
		parts = append(parts, fmt.Sprintf("%d steps whose findings could not be verified", s.Unverified))
	}
	return strings.Join(parts, ", ")
}

// untouched says whether containers are the same ones, running the same
// images, as before.
func untouched(before, after []ContainerState) bool {
	if len(before) != len(after) {
		return false
	}
	for i, b := range before {
		if a := after[i]; a.Name != b.Name || a.ID != b.ID || a.ImageID != b.ImageID {
			return false
		}
	}
	return true
}

// sameImages says whether containers run the images they ran before,
// recreated or not.
func sameImages(before, after []ContainerState) bool {
	if len(before) != len(after) {
		return false
	}
	for i, b := range before {
		if a := after[i]; a.Name != b.Name || a.ImageID != b.ImageID {
			return false
		}
	}
	return true
}

// nothingChanged says why a step changed nothing, and records its findings
// as having no update that provides the fix, so the next plan waits on
// upstream for them rather than running the step again.
func (m *Module) nothingChanged(ctx context.Context, item PlanItem, states []ContainerState, recreated bool, g Governance) string {
	images := []string{}
	for _, s := range states {
		if i := s.Image + " (" + short(s.ImageID) + ")"; s.ImageID != "" && !slices.Contains(images, i) {
			images = append(images, i)
		}
	}
	ids := []string{}
	for _, f := range item.Findings {
		ids = append(ids, f.ID)
	}
	// Each package once, with the highest fixed version it needs.
	packages := fixList(item.Findings)
	days := g.Patching.RecheckDays
	if days < 1 {
		days = 7
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_findings SET fix_state='no-candidate',fix_checked_at=$2::timestamptz,recheck_at=$2::timestamptz+make_interval(days => $3::int)
 WHERE id::text=ANY($1) AND resolved_at IS NULL AND fix_state<>'no-fix'`, ids, m.now(), days)
	what := "No fixed image published yet: " + strings.Join(images, ", ") + " is still the newest image for its tag"
	if item.Action == "rebuild" {
		what = "The build produced the image that already runs, " + strings.Join(images, ", ") + ","
	}
	how := "Nothing was recreated"
	if recreated {
		how = "Containers were recreated from the same images"
	}
	return fmt.Sprintf("%s and still has %s. %s, so the step changed nothing; the findings stay open, and the next plan waits on upstream for them", what, strings.Join(packages, "; "), how)
}

// upToDate pulls a container's image and says whether that got the image
// it already runs: recreating it would change nothing, so it is left as
// it is. When the pull fails, the redeploy pulls again and reports it.
func (m *Module) upToDate(ctx context.Context, e *containers.Engine, env environments.Environment, name string, before []ContainerState, say bool, out io.Writer) bool {
	i := slices.IndexFunc(before, func(s ContainerState) bool { return s.Name == name })
	if i < 0 || m.Pull == nil {
		return false
	}
	s := before[i]
	if s.ImageID == "" || s.Image == "" || strings.HasPrefix(s.Image, "sha256:") {
		return false
	}
	w, done := pullOutput(ctx, out)
	err := m.Pull(ctx, env.ID, s.Image, w)
	done()
	if err != nil {
		return false
	}
	b, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(s.Image)+"/json", nil)
	var image struct {
		ID string `json:"Id"`
	}
	if err != nil || json.Unmarshal(b, &image) != nil || image.ID != s.ImageID {
		return false
	}
	if say {
		fmt.Fprintf(out, "  %s: the pull got %s (%s), the image it already runs, so it is not recreated.\n", name, s.Image, short(image.ID))
	}
	return true
}

// stackUpToDate pulls the images of a stack's containers in the step and
// says whether every pull got the image its container already runs: then
// the stack is not redeployed at all, so Compose recreates nothing (a
// service whose configuration differs from what runs would otherwise be
// recreated from the same image) and the stack's files are not written
// again. Each image is pulled once.
func (m *Module) stackUpToDate(ctx context.Context, e *containers.Engine, env environments.Environment, t Target, before []ContainerState, out io.Writer) bool {
	if len(t.Containers) == 0 || m.Pull == nil {
		return false
	}
	pulled := map[string]bool{}
	for _, name := range t.Containers {
		i := slices.IndexFunc(before, func(s ContainerState) bool { return s.Name == name })
		if i < 0 {
			return false
		}
		key := before[i].Image + "|" + before[i].ImageID
		if same, done := pulled[key]; done {
			if !same {
				return false
			}
			continue
		}
		same := m.upToDate(ctx, e, env, name, before, false, out)
		pulled[key] = same
		if !same {
			return false
		}
	}
	fmt.Fprintf(out, "  %s: the pull got the images its services already run, so the stack is not redeployed and no container is recreated.\n", t.Name)
	return true
}

// containerStates inspects containers by name.
func containerStates(ctx context.Context, e *containers.Engine, names []string) []ContainerState {
	out := []ContainerState{}
	for _, name := range names {
		s := ContainerState{Name: name}
		b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil)
		var c struct {
			ID     string `json:"Id"`
			Image  string
			Config struct {
				Image  string
				Labels map[string]string
			}
			State struct {
				Running bool
				Health  *struct{ Status string }
			}
		}
		if err == nil && json.Unmarshal(b, &c) == nil {
			s.ID, s.ImageID, s.Image, s.Running = c.ID, c.Image, c.Config.Image, c.State.Running
			if c.State.Health != nil {
				s.Health = c.State.Health.Status
			}
		} else {
			s.Health = "missing"
		}
		out = append(out, s)
	}
	return out
}

var composeIndex = regexp.MustCompile(`[-_]\d+$`)

// present finds a step's containers on a server again. Inventory goes stale
// as Compose recreates containers, under new names too: a container that is
// gone is replaced by the one of its Compose project (and service, as its
// name says) that runs the step's images now. Gone lists those nothing
// replaces: the images are not in use there now. Unclear are those several
// containers could have replaced, left to a person. Containers outside
// Compose are never swapped for others.
func (m *Module) present(ctx context.Context, e *containers.Engine, environmentID string, item PlanItem, names []string, out io.Writer) (kept, gone, unclear []string) {
	kept, gone, unclear = []string{}, []string{}, []string{}
	var list []struct {
		Names   []string
		ImageID string
		State   string
		Labels  map[string]string
	}
	var images []string
	listed := false
	for _, name := range names {
		if _, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil); err == nil {
			kept = append(kept, name)
			continue
		}
		artifacts := item.Artifacts
		if len(artifacts) == 0 {
			artifacts = []string{item.ArtifactID}
		}
		var project string
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(project,'') FROM vuln_links WHERE environment_id::text=$1 AND kind='container' AND resource=$2 AND artifact_id::text=ANY($3) LIMIT 1`,
			environmentID, name, artifacts).Scan(&project)
		if !listed {
			listed = true
			if b, err := e.Call(ctx, "GET", "/containers/json", nil); err == nil {
				_ = json.Unmarshal(b, &list)
			}
			rows, err := m.DB.Query(ctx, `SELECT identity FROM vuln_artifacts WHERE id::text=ANY($1) AND kind='image'`, artifacts)
			if err == nil {
				for rows.Next() {
					var id string
					if rows.Scan(&id) == nil {
						images = append(images, id)
					}
				}
				rows.Close()
			}
		}
		service := composeService(name, project)
		found := []string{}
		for _, c := range list {
			if len(c.Names) == 0 || project == "" || c.Labels["com.docker.compose.project"] != project || !slices.Contains(images, c.ImageID) {
				continue
			}
			n := strings.TrimPrefix(c.Names[0], "/")
			if slices.Contains(names, n) || slices.Contains(kept, n) || (service != "" && c.Labels["com.docker.compose.service"] != service) {
				continue
			}
			found = append(found, n)
		}
		switch len(found) {
		case 0:
			fmt.Fprintf(out, "  %s is gone, and no container that replaces it runs the image: not in use now.\n", name)
			gone = append(gone, name)
		case 1:
			fmt.Fprintf(out, "  %s is gone; %s of the same Compose project runs the image now, so the step uses it.\n", name, found[0])
			kept = append(kept, found[0])
		default:
			unclear = append(unclear, fmt.Sprintf("%s is gone, and %s of its Compose project run the image; which replaced it is unclear, so make the plan again", name, strings.Join(found, ", ")))
		}
	}
	return kept, gone, unclear
}

// targets turns containers into redeploy targets: saved stacks by their
// Compose project, other containers by name. Containers of Compose
// projects that are not saved stacks are not WeManageIt's to redeploy:
// unmanaged lists them, for the step to leave to a person.
func (m *Module) targets(ctx context.Context, e *containers.Engine, env string, names []string) (out []Target, unmanaged []string, err error) {
	stacks := map[string]*Target{}
	out, unmanaged = []Target{}, []string{}
	for _, name := range names {
		b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil)
		var c struct {
			Config struct{ Labels map[string]string }
		}
		if err != nil || json.Unmarshal(b, &c) != nil {
			return nil, nil, fmt.Errorf("Container %s is gone", name)
		}
		project, service := c.Config.Labels["com.docker.compose.project"], c.Config.Labels["com.docker.compose.service"]
		if project == "" {
			out = append(out, Target{Kind: "container", Name: name})
			continue
		}
		t := stacks[project]
		if t == nil {
			id := m.savedStack(ctx, env, project)
			if id == "" {
				how := "; update it there, or save it as a Stack"
				if !m.stacksIncluded() {
					how = "; update it there"
				}
				unmanaged = append(unmanaged, name+": "+unmanagedReason(project)+how)
				continue
			}
			t = &Target{Kind: "stack", Name: project, StackID: id, Services: []string{}}
			stacks[project] = t
		}
		if service != "" && !slices.Contains(t.Services, service) {
			t.Services = append(t.Services, service)
		}
		t.Containers = append(t.Containers, name)
	}
	keys := make([]string, 0, len(stacks))
	for k := range stacks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, *stacks[k])
	}
	return out, unmanaged, nil
}

// worse says what got worse for containers since before: one that ran and
// no longer runs, or one that was not unhealthy and is unhealthy (or still
// starting) now. A container that was already unhealthy, or did not run,
// before the step is not the step's doing, so it is not a problem here.
func worse(before, after []ContainerState) string {
	problem := ""
	for i, s := range after {
		b := before[i]
		if !b.Running || b.Health == "unhealthy" {
			continue
		}
		switch {
		case !s.Running:
			problem = s.Name + " is not running"
		case s.Health == "unhealthy":
			problem = s.Name + " is unhealthy"
		case s.Health == "starting" && problem == "":
			problem = s.Name + " is still starting"
		}
	}
	return problem
}

// alreadyUnhealthy names the containers that were unhealthy or not running
// before a step, which its health check leaves out.
func alreadyUnhealthy(before []ContainerState) []string {
	out := []string{}
	for _, s := range before {
		switch {
		case s.Health == "missing":
		case !s.Running:
			out = append(out, s.Name+" (not running)")
		case s.Health == "unhealthy":
			out = append(out, s.Name+" (unhealthy)")
		}
	}
	return out
}

// healthy waits until every container that ran before runs again and none
// that was healthy before is unhealthy (or still starting) within the
// policy's time.
func healthy(ctx context.Context, e *containers.Engine, before []ContainerState, wait time.Duration) ([]ContainerState, string) {
	deadline := time.Now().Add(wait)
	names := []string{}
	for _, s := range before {
		names = append(names, s.Name)
	}
	for {
		after := containerStates(ctx, e, names)
		problem := worse(before, after)
		if problem == "" || time.Now().After(deadline) || ctx.Err() != nil {
			return after, problem
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

var packageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:~-]{0,127}$`)

// stepTime is the time a step's action has: the policy's step time.
func (m *Module) stepTime(g Governance) time.Duration {
	limit := time.Duration(g.Remediation.StepMinutes) * time.Minute
	if m.StepTime > 0 {
		limit = m.StepTime
	}
	if limit <= 0 {
		limit = 30 * time.Minute
	}
	return limit
}

// step runs one plan step on the servers and containers it was approved
// for that still run its images; scope is the plan's server (all when
// empty).
func (m *Module) step(ctx context.Context, run Run, scope string, item PlanItem, exclusions []Exclusion, res *StepResult, g Governance, out io.Writer) {
	now := m.now()
	// Each change gets the policy's step time; a rollback as long again.
	limit := m.stepTime(g)
	ctx = context.WithValue(ctx, stepLimit{}, limit)
	res.StartedAt = &now
	defer func() {
		done := m.now()
		res.FinishedAt = &done
		// A server's packages list only the containers whose health changed
		// or that are unhealthy or stopped afterwards; the rest in one line.
		if item.Kind == "host" {
			res.Before, res.After, res.Workloads = workloadChanges(res.Before, res.After)
		}
	}()
	fail := func(format string, args ...any) {
		res.Status, res.Detail = "failed", fmt.Sprintf(format, args...)
		fmt.Fprintf(out, "  %s: %s\n", item.Target, res.Detail)
	}
	fmt.Fprintf(out, "Step %d: %s %s.\n", res.Index+1, item.Action, item.Target)
	// Where the approval covers it: a substituted Procedure skips the check
	// of its findings, never the check of its servers.
	why := m.scopeReason(ctx, item, scope)
	if why == "" && run.Procedures[strconv.Itoa(res.Index)] == "" {
		why = m.plannerReason(ctx, item)
	}
	if why == "" && run.Procedures[strconv.Itoa(res.Index)] == "" {
		why = m.inputsReason(ctx, item)
	}
	if why != "" {
		res.Status, res.Detail = "stale", "Not run, the plan is out of date: "+why+". Make the plan again"
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	// A standalone edition replaces images and installs host packages only:
	// other steps (from a plan the full WeManageIt made) are left to a person.
	if why := m.fixNotIncluded(item, run.Procedures[strconv.Itoa(res.Index)]); why != "" {
		res.Status, res.Detail, res.Manual = "manual", "Not run: "+why, []string{why}
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	// Which server, and for images which containers: those it was approved
	// for that still run them.
	type place struct {
		env   environments.Environment
		names []string
	}
	places := []place{}
	current, err := m.currentPlaces(ctx, item, scope)
	if err != nil {
		fail("%v", err)
		return
	}
	// Without what the plan excludes, which a person does instead.
	kept, excluded := splitPlaces(within(item.Places, current), exclusions)
	res.Manual = append(res.Manual, excluded...)
	for _, p := range kept {
		env, _, err := m.Environments.Get(ctx, p.EnvironmentID)
		if err != nil {
			fail("Server unavailable")
			return
		}
		places = append(places, place{env, p.Containers})
	}
	if len(places) == 0 && len(res.Manual) > 0 {
		res.Status, res.Detail = "excluded", "Excluded from the plan: "+strings.Join(res.Manual, "; ")
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	if len(places) == 0 {
		res.Status, res.Detail = "skipped", "Not in use now on any server it was planned for"
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	// Places where the action ran; the others were left to a person.
	// Unchanged are those where it changed nothing: the same images run, or
	// the same package versions are installed. Recreated is set when an
	// unchanged place was recreated all the same.
	acted, unchanged := 0, 0
	var still []ContainerState
	recreated := false
	// Packages of host steps that changed nothing, before and after.
	var samePackages packageVersions
	// Gone are planned containers that no longer exist, with nothing that
	// replaced them running the step's images.
	gone := []string{}
	// Unverified says what of a rescan the findings depend on could not be
	// read: without it, a finding would look fixed only because its image
	// was not scanned.
	unverified := []string{}
	procedure := run.Procedures[strconv.Itoa(res.Index)]
	type proposal struct {
		environment string
		change      GitChange
	}
	proposals := []proposal{}
	// A restart that has to wait for a window keeps the findings that need
	// it fix pending.
	rebootPending := false
	// What kernel upgrades did on the servers where they changed something.
	kernels := []kernelHost{}
	res.Procedure = procedure
	envIDs := []string{}
	for _, p := range places {
		envIDs = append(envIDs, p.env.ID)
		res.Environment = strings.TrimPrefix(strings.Join([]string{res.Environment, p.env.Name}, ", "), ", ")
		_, credentials, _ := m.Environments.Get(ctx, p.env.ID)
		e, err := containers.NewEngine(ctx, p.env, credentials, m.Environments.AgentTransport)
		if err != nil {
			fail("%s: %v", p.env.Name, err)
			return
		}
		defer e.Close()
		e.HTTP.Timeout = 0
		// The containers as they are now: Compose may have recreated them.
		if item.Kind == "image" && len(p.names) > 0 {
			kept, lost, unclear := m.present(ctx, e, p.env.ID, item, p.names, out)
			for _, name := range lost {
				gone = append(gone, name+" on "+p.env.Name)
			}
			res.Manual = append(res.Manual, unclear...)
			if len(kept) == 0 {
				continue
			}
			p.names = kept
		}
		// What WeManageIt redeploys: containers of Compose projects that are
		// not saved stacks are left to a person, without failing the step.
		var targets []Target
		changes := item.Action == "update-image" && len(item.Changes) > 0 && procedure == ""
		if item.Kind == "image" && procedure == "" && !changes {
			var unmanaged []string
			if targets, unmanaged, err = m.targets(ctx, e, p.env.ID, p.names); err != nil {
				fail("%v", err)
				return
			}
			res.Manual = append(res.Manual, unmanaged...)
			if len(targets) == 0 {
				fmt.Fprintf(out, "  %s: %s redeploys nothing here: %s\n", p.env.Name, product(), strings.Join(unmanaged, "; "))
				continue
			}
		}
		// A kernel upgrade planned without a fix check: the kernel
		// metapackages apt says are installed here, and offers newer. With
		// none, the kernel is left to a person.
		if item.Action == "kernel-upgrade" && procedure == "" && len(item.Packages) == 0 {
			packages, why, upstream := m.kernelMetapackages(ctx, p.env, item, out)
			if upstream {
				res.Status, res.Detail = "waiting-upstream", why
				fmt.Fprintf(out, "  %s: %s\n", p.env.Name, why)
				return
			}
			if len(packages) == 0 {
				res.Manual = append(res.Manual, p.env.Name+": "+why)
				fmt.Fprintf(out, "  %s: %s\n", p.env.Name, why)
				continue
			}
			item.Packages = packages
		}
		// Backup gate.
		if g.Remediation.BackupMaxAgeHours > 0 {
			if m.Backup == nil {
				if !m.backupsIncluded() {
					fail("%s", backupNotIncluded())
					return
				}
				fail("The backup gate is on but backups are unavailable")
				return
			}
			// A backup run first may be quiet for long; it has its own limits.
			working := busy(ctx)
			ev, err := m.Backup(ctx, p.env.ID, time.Duration(g.Remediation.BackupMaxAgeHours)*time.Hour, g.Remediation.BackupFirst, out)
			working()
			if err != nil {
				fail("Backup gate on %s: %v", p.env.Name, err)
				return
			}
			res.Backup = &ev
			fmt.Fprintf(out, "  Backup gate: %s run %s of %s.\n", ev.Policy, ev.RunID[:8], ev.FinishedAt.UTC().Format("2006-01-02 15:04 UTC"))
		}
		// The workspace's backup gate: the affected data itself must be
		// backed up and verified.
		if m.BackupGate != nil {
			kind, targets := "host", []string{""}
			if item.Kind != "host" {
				kind, targets = "container", p.names
			}
			for _, target := range targets {
				passed, blocked, message, err := m.BackupGate(ctx, p.env.ID, kind, target)
				switch {
				case err != nil:
					fail("Backup gate on %s: %v", p.env.Name, err)
					return
				case blocked:
					fail("%s", message)
					return
				case !passed:
					fmt.Fprintf(out, "  %s\n", message)
				}
			}
		}
		// Workloads to watch: the image's containers, or for a server's
		// packages every running container on it.
		names := p.names
		if item.Kind == "host" {
			names = []string{}
			if b, err := e.Call(ctx, "GET", "/containers/json", nil); err == nil {
				var list []struct{ Names []string }
				_ = json.Unmarshal(b, &list)
				for _, c := range list {
					if len(c.Names) > 0 {
						names = append(names, strings.TrimPrefix(c.Names[0], "/"))
					}
				}
			}
		}
		before := containerStates(ctx, e, names)
		res.Before = append(res.Before, before...)
		if already := alreadyUnhealthy(before); len(already) > 0 {
			fmt.Fprintf(out, "  Already unhealthy or stopped before the step, so its health check does not count them: %s.\n", strings.Join(already, ", "))
		}
		// The packages a host step changes, as they are now, and what a
		// kernel upgrade did here.
		var versions packageVersions
		var placeHost *HostSteps
		// Containers given another image, to go back from.
		replaced := []replacement{}
		var st *changeState
		// The action, within the step's time.
		acted++
		res.ran = true
		actx, cancelAction := context.WithTimeout(ctx, limit)
		defer cancelAction()
		// timed says when the action ran out of time rather than failing.
		timed := func(err error) error {
			if err != nil && errors.Is(actx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				return fmt.Errorf("timed out after %s, the policy's step time, while it was still running (%v); raise Step time under Policy if it needs longer", limit, err)
			}
			return err
		}
		switch {
		case procedure != "":
			res.Rollback.Condition = "A Procedure has its own rollback; restore from the backup if it leaves the workload unhealthy"
			if err = timed(m.runProcedure(actx, run, procedure, out)); err != nil {
				fail("The Procedure failed: %v", err)
				return
			}
		case changes:
			res.Rollback.Condition = "If a workload is unhealthy afterwards, containers and stacks go back to the images that ran before, without pulling; app and plugin updates are restored from the backup"
			st, err = m.applyChanges(actx, run, res.Index, item, p.env, platform.User{ID: "", Username: run.RequestedBy}, out)
			if err = timed(err); err != nil {
				if st.changed {
					res.Rollback.Attempted = true
					res.Rollback.Result = m.rollbackChanges(ctx, e, p.env, st, before, platform.User{Username: run.RequestedBy}, out)
				}
				fail("%v", err)
				return
			}
			for _, c := range st.proposed {
				proposals = append(proposals, proposal{p.env.ID, c})
			}
			replaced = st.replaced
			if !st.changed {
				// Only proposed: nothing runs differently here yet.
				continue
			}
		case item.Action == "update-image":
			res.Rollback.Condition = "If a workload is unhealthy afterwards, it is recreated from the image it ran before, without pulling"
			var source string
			var raw []byte
			if err = m.DB.QueryRow(ctx, `SELECT source,detail FROM vuln_candidates WHERE id::text=$1`, item.CandidateID).Scan(&source, &raw); err != nil {
				fail("The update this step was planned with is no longer offered (a newer check replaced it); generate the plan again")
				return
			}
			var detail CandidateDetail
			_ = json.Unmarshal(raw, &detail)
			if m.ReplaceImage == nil || m.Redeploy == nil {
				fail("Redeploys are unavailable")
				return
			}
			for _, t := range targets {
				switch {
				case t.Kind == "stack" && source != "image-digest":
					err = fmt.Errorf("%s is a Compose stack; its Compose file names the tag, so change it there", t.Name)
				case t.Kind == "stack":
					w, done := pullOutput(actx, out)
					err = timed(m.Redeploy(actx, p.env, t, true, w))
					done()
				default:
					var r replacement
					r.name = t.Name
					w, done := pullOutput(actx, out)
					r.backup, r.previous, err = m.ReplaceImage(actx, p.env.ID, t.Name, item.FixedImage, true, w)
					done()
					err = timed(err)
					if err == nil || r.previous != "" {
						replaced = append(replaced, r)
					}
				}
				if err != nil {
					res.Rollback.Attempted = true
					res.Rollback.Result = m.rollbackReplaced(ctx, e, p.env, targets, replaced, before, out)
					fail("Updating %s failed: %v", t.Name, err)
					return
				}
			}
			if detail.ImageID != "" {
				for _, s := range containerStates(ctx, e, p.names) {
					if s.ImageID != "" && s.ImageID != detail.ImageID {
						fmt.Fprintf(out, "  %s runs %s, not %s that was checked: the tag moved since; the rescan decides.\n", s.Name, short(s.ImageID), short(detail.ImageID))
					}
				}
			}
		case item.Action == "install-packages" || item.Action == "kernel-upgrade":
			res.Rollback.Condition = "Package installs are not rolled back automatically; restore the server from its backup if it misbehaves"
			if item.Action == "kernel-upgrade" {
				res.Rollback.Condition = "Kernel upgrades are not rolled back automatically; the previous kernel stays installed, so it can be started from the boot menu, or restore the server from its backup"
			}
			hs, v, err := m.installPackages(actx, item, p.env, e, g, out)
			versions = v
			err = timed(err)
			res.Host = &hs
			if err != nil {
				fail("%v", err)
				return
			}
			if hs.Pending {
				rebootPending = true
			}
			if item.Action == "kernel-upgrade" {
				if old := oldKernel(item, hs); old != "" {
					fail("%s restarted but still runs the kernel %s, not the one just installed: check the boot loader's default entry. The old kernel packages are kept", p.env.Name, old)
					return
				}
				placeHost = &hs
			}
		case item.Action == "upgrade-packages":
			res.Rollback.Condition = "Package upgrades are not rolled back automatically; restore the server from its backup if it misbehaves"
			agent, ok := strings.CutPrefix(p.env.Endpoint, "agent://")
			if !ok || m.OSUpdate == nil {
				fail("Package upgrades need the WeManageIt agent with -host-root and -os-updates")
				return
			}
			packages := []string{}
			for _, f := range item.Findings {
				if packageName.MatchString(f.Package) && !slices.Contains(packages, f.Package) {
					packages = append(packages, f.Package)
				}
			}
			var os string
			_ = m.DB.QueryRow(ctx, `SELECT os FROM vuln_artifacts WHERE id::text=$1`, item.ArtifactID).Scan(&os)
			family := strings.ToLower(strings.Fields(os + " unknown")[0])
			queries := packageQueries(item)
			versions.before = m.installedPackages(actx, agent, queries)
			if err = timed(m.OSUpdate(actx, agent, family, packages, out)); err != nil {
				fail("Package upgrade failed: %v", err)
				return
			}
			if versions.before != nil {
				versions.after = m.installedPackages(actx, agent, queries)
			}
		default:
			res.Rollback.Condition = "If a workload is unhealthy afterwards, its previous image is tagged again and it is redeployed from it"
			if m.Redeploy == nil {
				fail("Redeploys are unavailable")
				return
			}
			pull := true
			if item.Action == "rebuild" && item.BuildID != "" {
				if m.RunBuild == nil {
					fail("Builds are unavailable")
					return
				}
				if err = timed(m.RunBuild(actx, item.BuildID, out)); err != nil {
					fail("The build failed: %v", err)
					return
				}
				var buildEnv string
				_ = m.DB.QueryRow(ctx, `SELECT COALESCE(environment_id::text,'') FROM builds WHERE id::text=$1`, item.BuildID).Scan(&buildEnv)
				pull = buildEnv != p.env.ID
			}
			for _, t := range targets {
				// A container whose pull gets the image it runs is not replaced.
				if t.Kind == "container" && pull && m.upToDate(actx, e, p.env, t.Name, before, true, out) {
					continue
				}
				// Nor is a stack whose pulls all got the images it runs.
				if t.Kind == "stack" && pull && m.stackUpToDate(actx, e, p.env, t, before, out) {
					continue
				}
				w, done := pullOutput(actx, out)
				err = timed(m.Redeploy(actx, p.env, t, pull, w))
				done()
				if err != nil {
					res.Rollback.Attempted = true
					res.Rollback.Result = m.rollback(ctx, e, p.env, targets, before, out)
					fail("Redeploying %s failed: %v", t.Name, err)
					return
				}
			}
			replaced = append(replaced, keptOriginals(ctx, e, before)...)
		}
		// Changed nothing, as when the registry has no newer image for the
		// tag: there is nothing to check the health of or roll back.
		if item.Kind == "image" && procedure == "" && st == nil {
			if now := containerStates(ctx, e, names); untouched(before, now) {
				res.After = append(res.After, now...)
				still = append(still, now...)
				unchanged++
				fmt.Fprintf(out, "  %s: nothing changed; the same images run and no container was recreated.\n", p.env.Name)
				continue
			}
		}
		// A package step that changed no package: nothing to check the health
		// of, roll back or rescan.
		if item.Kind == "host" && procedure == "" && unchangedStep(item, versions) {
			res.After = append(res.After, containerStates(ctx, e, names)...)
			samePackages.before = append(samePackages.before, versions.before...)
			samePackages.after = append(samePackages.after, versions.after...)
			unchanged++
			fmt.Fprintf(out, "  %s: nothing changed; every package is at the version it was before.\n", p.env.Name)
			continue
		}
		// Versioned kernel packages the upgrade left as they were: the fix
		// is installed by hand.
		if stuck := stuckKernel(versions.before, versions.after); len(stuck) > 0 {
			res.Manual = append(res.Manual, p.env.Name+": "+kernelNote(stuck))
		}
		// Health.
		after, problem := healthy(ctx, e, before, time.Duration(g.Remediation.HealthSeconds)*time.Second)
		res.After = append(res.After, after...)
		if problem != "" {
			if item.Kind == "image" && procedure == "" {
				res.Rollback.Attempted = true
				if st != nil {
					res.Rollback.Result = m.rollbackChanges(ctx, e, p.env, st, before, platform.User{Username: run.RequestedBy}, out)
				} else if item.Action == "update-image" {
					res.Rollback.Result = m.rollbackReplaced(ctx, e, p.env, targets, replaced, before, out)
				} else {
					res.Rollback.Result = m.rollback(ctx, e, p.env, targets, before, out)
				}
				res.Status, res.Detail = "rolled-back", "Unhealthy after the update: "+problem
				if !strings.HasPrefix(res.Rollback.Result, "Restored") {
					res.Status = "rollback-failed"
				}
				fmt.Fprintf(out, "  %s; %s\n", res.Detail, res.Rollback.Result)
				return
			}
			fail("Unhealthy afterwards: %s. %s", problem, res.Rollback.Condition)
			return
		}
		// Healthy: the originals kept as backups are no longer needed.
		m.removeBackups(ctx, p.env.ID, replaced, out)
		// Recreated from the same images: nothing to rescan.
		if item.Kind == "image" && procedure == "" && st == nil && sameImages(before, after) {
			still = append(still, after...)
			unchanged++
			recreated = true
			fmt.Fprintf(out, "  %s: recreated from the same images, so nothing changed.\n", p.env.Name)
			continue
		}
		if placeHost != nil {
			kernels = append(kernels, kernelHost{p.env.Name, *placeHost})
		}
		// Rescan what the step changed (a Procedure could change anything:
		// all of the server), within its own time.
		var scope *verifyScope
		if procedure == "" {
			scope = &verifyScope{Changed: changedImages(before, after), Failed: runFailures(ctx, p.env.ID)}
		}
		rctx, cancelRescan := context.WithTimeout(ctx, rescanLimit)
		outcome, err := m.scanServer(rctx, ScanRequest{EnvironmentID: p.env.ID, Host: item.Kind == "host", Trigger: "remediation"}, scope, out)
		if err != nil {
			err = timedOut(rctx, ctx, err, "The rescan", rescanLimit)
		}
		cancelRescan()
		if scope != nil {
			recordFailures(ctx, p.env.ID, scope.Failed)
		}
		if why := unscanned(p.env.Name, item.Kind == "host", after, outcome, err); len(why) > 0 {
			unverified = append(unverified, why...)
		} else if err != nil && scope == nil {
			fmt.Fprintf(out, "  Rescan: %v\n", err)
		}
	}
	// Nothing here was WeManageIt's to change.
	if acted == 0 && len(res.Manual) == 0 && len(gone) > 0 {
		verb := " no longer exists, and no container that replaced it runs"
		if len(gone) > 1 {
			verb = " no longer exist, and no containers that replaced them run"
		}
		res.Status, res.Detail = "skipped", "Not in use now: "+strings.Join(gone, ", ")+verb+" the image"
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	if acted == 0 {
		res.Status, res.Detail = "manual", "To do by hand: "+strings.Join(res.Manual, "; ")
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	// Changed nothing anywhere: no canary and no failure, and the findings
	// wait on a fixed image.
	if unchanged == acted && len(proposals) == 0 {
		res.ran = false
		if item.Action == "kernel-upgrade" && procedure == "" {
			res.Status, res.Detail = kernelUnchanged(item, samePackages.after)
		} else if item.Kind == "host" {
			res.Status, res.Detail = unchangedPackages(samePackages.before, samePackages.after)
			if stuck := stuckKernel(samePackages.before, samePackages.after); len(stuck) > 0 {
				res.Manual = append(res.Manual, kernelNote(stuck))
			}
		} else {
			// No newer image for the tag waits on upstream, as a plan step
			// that knew so beforehand does; a build that made the same image
			// is just unchanged.
			res.Status, res.Detail = "waiting-upstream", m.nothingChanged(ctx, item, still, recreated, g)
			if item.Action == "rebuild" {
				res.Status = "unchanged"
			}
		}
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	// Changes proposed to Git: the findings are fix pending until what
	// they change runs.
	if len(proposals) > 0 {
		links := []string{}
		for _, c := range proposals {
			if err = m.recordChange(ctx, run, res.Index, c.environment, c.change, item.Findings); err != nil {
				fail("%v", err)
				return
			}
			links = append(links, c.change.URL)
		}
		res.Status, res.Detail = "proposed", "Proposed "+strings.Join(links, ", ")+": the findings are verified once it is merged and the new image runs"
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	// What runs now could not be scanned: the findings are neither verified
	// nor still reported, so a person checks them (or the next scan does).
	if len(unverified) > 0 {
		res.Status, res.Detail = "unverified", "Healthy, but the findings could not be verified: "+strings.Join(unverified, "; ")+". They stay open until a scan reads what the step changed"
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	// A kernel upgrade's findings are on the old kernel's packages, which
	// stay installed until removed by hand.
	if item.Action == "kernel-upgrade" && procedure == "" {
		if err = m.kernelOutcome(ctx, run, item, res, envIDs, kernels, out); err != nil {
			fail("%v", err)
		}
		return
	}
	// Evidence: which findings are gone.
	ids := []string{}
	waiting := []PlanFinding{}
	for _, f := range item.Findings {
		if rebootPending && rebootPackages.MatchString(f.Package) {
			waiting = append(waiting, f)
			continue
		}
		ids = append(ids, f.ID)
	}
	if err = m.awaitRestart(ctx, run, res.Index, envIDs, waiting); err != nil {
		fail("%v", err)
		return
	}
	if err = m.verify(ctx, run, item, res, ids, envIDs); err != nil {
		fail("%v", err)
		return
	}
	if len(res.Remaining) > 0 && len(res.Manual) > 0 {
		// What was left to a person still runs the image, or for a server,
		// still has the package.
		what := "while these run the image"
		if item.Kind == "host" {
			what = "and are left to do by hand"
		}
		res.Status, res.Detail = "manual", fmt.Sprintf("Healthy where it ran; %d of %d findings are still reported %s: %s", len(res.Remaining), len(ids), what, strings.Join(res.Manual, "; "))
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	if len(res.Remaining) > 0 {
		fail("Healthy, but %d of %d findings are still reported after the rescan", len(res.Remaining), len(ids))
		return
	}
	// Installed, but the server runs the fix only once it restarts, which
	// the restart policy left for later or to a person.
	if len(waiting) > 0 {
		for _, f := range waiting {
			res.Pending = append(res.Pending, f.ID)
		}
		reboot := "the restart policy left it for later"
		if res.Host != nil && res.Host.Reboot != "" {
			reboot = res.Host.Reboot
		}
		res.Status, res.Detail = "restart-needed", fmt.Sprintf("Restart Needed: installed and healthy; %d findings verified, and %d wait until the Server restarts (%s), then the scan after the restart verifies them", len(ids), len(waiting), reboot)
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return
	}
	res.Status, res.Detail = "succeeded", fmt.Sprintf("Healthy, and all %d findings are no longer reported; verified", len(ids))
	fmt.Fprintf(out, "  %s\n", res.Detail)
}

// workloadChanges keeps, of the containers on a server before and after a
// step, those whose health or image changed, or that are unhealthy or not
// running afterwards, and says in one line how the others fared.
func workloadChanges(before, after []ContainerState) ([]ContainerState, []ContainerState, string) {
	if len(after) != len(before) || len(before) == 0 {
		return []ContainerState{}, []ContainerState{}, ""
	}
	keptBefore, keptAfter := []ContainerState{}, []ContainerState{}
	for i, b := range before {
		a := after[i]
		if a.Health != b.Health || a.Running != b.Running || a.ImageID != b.ImageID || a.Health == "unhealthy" || a.Health == "missing" || !a.Running {
			keptBefore, keptAfter = append(keptBefore, b), append(keptAfter, a)
		}
	}
	same := len(before) - len(keptBefore)
	switch {
	case same == 0:
		return keptBefore, keptAfter, ""
	case len(keptBefore) == 0 && same == 1:
		return keptBefore, keptAfter, "The 1 container on the Server runs as before"
	case len(keptBefore) == 0:
		return keptBefore, keptAfter, fmt.Sprintf("All %d containers on the Server run as before", same)
	case same == 1:
		return keptBefore, keptAfter, "1 other container runs as before"
	}
	return keptBefore, keptAfter, fmt.Sprintf("%d other containers run as before", same)
}

// verify records which of a step's findings are resolved now, and marks
// them verified with the step's evidence.
func (m *Module) verify(ctx context.Context, run Run, item PlanItem, res *StepResult, ids, envIDs []string) error {
	// A finding resolved because its image is no longer deployed anywhere
	// is not fixed until the images that replaced it are checked below.
	rows, err := m.DB.Query(ctx, `SELECT f.id::text,(f.resolved_at IS NOT NULL AND EXISTS(SELECT 1 FROM vuln_links WHERE artifact_id=f.artifact_id))
 OR NOT EXISTS(SELECT 1 FROM vuln_artifacts a WHERE a.id=f.artifact_id)
 FROM vuln_findings f WHERE f.id::text=ANY($1)`, ids)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for rows.Next() {
		var id string
		var resolved bool
		if err = rows.Scan(&id, &resolved); err != nil {
			rows.Close()
			return err
		}
		seen[id] = true
		if resolved {
			res.Resolved = append(res.Resolved, id)
		} else {
			res.Remaining = append(res.Remaining, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if !seen[id] {
			// Deleted with its SBOM: the image is gone from every server.
			res.Resolved = append(res.Resolved, id)
		}
	}
	// A finding on an image that no longer runs anywhere is resolved when the
	// images that replaced it on these servers do not have it.
	names := []string{}
	for _, s := range res.After {
		names = append(names, s.Name)
	}
	still := []string{}
	for _, id := range res.Remaining {
		var replaced bool
		if err = m.DB.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM vuln_links WHERE artifact_id=f.artifact_id)
 AND NOT EXISTS(SELECT 1 FROM vuln_findings o JOIN vuln_links l ON l.artifact_id=o.artifact_id WHERE o.resolved_at IS NULL AND o.advisory=f.advisory AND o.package=f.package
   AND l.environment_id::text=ANY($2) AND (l.kind='host' OR l.resource=ANY($3)))
 FROM vuln_findings f WHERE f.id::text=$1`, id, envIDs, names).Scan(&replaced); err != nil {
			return err
		}
		if !replaced {
			still = append(still, id)
			continue
		}
		tag, err := m.DB.Exec(ctx, `UPDATE vuln_findings SET resolved_at=now() WHERE id::text=$1 AND resolved_at IS NULL`, id)
		if err != nil {
			return err
		}
		// The scan may have resolved it already, as no longer deployed.
		if tag.RowsAffected() > 0 {
			if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) VALUES($1,'resolved',$2,$3)`, id, "No longer deployed: the workloads now run images without it", run.RequestedBy); err != nil {
				return err
			}
		}
		res.Resolved = append(res.Resolved, id)
	}
	res.Remaining = still
	evidence := fmt.Sprintf("remediation run %s step %d (%s on %s)", run.ID[:8], res.Index+1, item.Action, res.Environment)
	if res.Backup != nil {
		evidence += fmt.Sprintf(", backup %s run %s", res.Backup.Policy, res.Backup.RunID[:8])
	}
	changes := []string{}
	for i, b := range res.Before {
		if i < len(res.After) && b.ImageID != "" && res.After[i].ImageID != b.ImageID {
			changes = append(changes, fmt.Sprintf("%s %s → %s", b.Name, short(b.ImageID), short(res.After[i].ImageID)))
		}
	}
	if len(changes) > 0 {
		evidence += "; " + strings.Join(changes, ", ")
	}
	for _, id := range res.Resolved {
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_findings SET workflow='verified' WHERE id::text=$1`, id); err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) SELECT id,'verified',$2,$3 FROM vuln_findings WHERE id::text=$1`, id, "No longer reported after "+evidence+"; the workload is healthy", run.RequestedBy); err != nil {
			return err
		}
	}
	for _, id := range res.Remaining {
		if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) VALUES($1,'remediation',$2,$3)`, id, "Still reported after "+evidence, run.RequestedBy); err != nil {
			return err
		}
	}
	return nil
}

// rollback tags each container's previous image again and redeploys it
// without pulling, past the gate.
func (m *Module) rollback(ctx context.Context, e *containers.Engine, env environments.Environment, targets []Target, before []ContainerState, out io.Writer) string {
	fmt.Fprintln(out, "  Rolling back to the previous images.")
	ctx, cancel := detached(ctx)
	defer cancel()
	if err := retag(ctx, e, before); err != nil {
		return "Rollback failed: " + err.Error()
	}
	for _, t := range targets {
		w, done := pullOutput(ctx, out)
		err := m.Redeploy(ctx, env, t, false, w)
		done()
		if err != nil {
			return "Rollback failed: redeploying " + t.Name + ": " + err.Error()
		}
	}
	after := containerStates(ctx, e, func() []string {
		names := []string{}
		for _, s := range before {
			names = append(names, s.Name)
		}
		return names
	}())
	for i, s := range after {
		if before[i].ImageID != "" && s.ImageID != before[i].ImageID {
			return "Rollback failed: " + s.Name + " runs " + short(s.ImageID) + ", not " + short(before[i].ImageID)
		}
	}
	return "Restored the previous images"
}

// runProcedure runs a Procedure as the run's requester and waits for it.
func (m *Module) runProcedure(ctx context.Context, run Run, id string, out io.Writer) error {
	if m.Procedure == nil {
		return errors.New("Procedures are unavailable")
	}
	p, err := m.Procedure(ctx, id)
	if err != nil {
		return err
	}
	var u platform.User
	if err = m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM vuln_runs r JOIN users u ON u.id=r.requested_by_id WHERE r.id=$1`, run.ID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return errors.New("The run's requester is gone")
	}
	j, err := m.Jobs.Enqueue(ctx, u, p.Kind, p.Resource, p.Label, p.Payload)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "  Running %s [%s].\n", p.Label, j.ID)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		j, err = m.Jobs.Get(ctx, j.ID)
		if err != nil {
			return err
		}
		switch j.State {
		case "succeeded":
			return nil
		case "failed", "cancelled":
			return errors.New("the Procedure " + j.State)
		}
	}
}

// replacement is a container recreated with another image: the original
// kept stopped as backup, and the image reference it ran.
type replacement struct {
	name, backup, previous string
}

// keptOriginals finds the originals a redeploy kept stopped as backups: a
// container recreated on its own is renamed wmi-backup-<suffix>. They are
// removed once the step is healthy, as update-image steps' are.
func keptOriginals(ctx context.Context, e *containers.Engine, before []ContainerState) []replacement {
	out := []replacement{}
	for _, s := range before {
		if s.ID == "" {
			continue
		}
		b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(s.ID)+"/json", nil)
		var c struct {
			Name  string
			State struct{ Running bool }
		}
		if err != nil || json.Unmarshal(b, &c) != nil {
			continue
		}
		if name := strings.TrimPrefix(c.Name, "/"); strings.HasPrefix(name, "wmi-backup-") && !c.State.Running {
			out = append(out, replacement{name: s.Name, backup: name})
		}
	}
	return out
}

// retag tags each container's previous image with its reference again, so
// a redeploy without pulling runs it.
func retag(ctx context.Context, e *containers.Engine, before []ContainerState) error {
	for _, s := range before {
		if s.ImageID == "" || s.Image == "" || strings.Contains(s.Image, "@") || strings.HasPrefix(s.Image, "sha256:") {
			continue
		}
		repo, tag := s.Image, "latest"
		if i := strings.LastIndex(s.Image, ":"); i > strings.LastIndex(s.Image, "/") {
			repo, tag = s.Image[:i], s.Image[i+1:]
		}
		if _, err := e.Call(ctx, "POST", "/images/"+url.PathEscape(s.ImageID)+"/tag?repo="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag), nil); err != nil {
			return fmt.Errorf("could not tag %s as %s: %w", short(s.ImageID), s.Image, err)
		}
	}
	return nil
}

// rollbackReplaced recreates containers given another image from the image
// they ran before, without pulling and past the gate, and redeploys stacks
// from their previous images.
func (m *Module) rollbackReplaced(ctx context.Context, e *containers.Engine, env environments.Environment, targets []Target, replaced []replacement, before []ContainerState, out io.Writer) string {
	fmt.Fprintln(out, "  Rolling back to the previous images.")
	ctx, cancel := detached(ctx)
	defer cancel()
	if err := retag(ctx, e, before); err != nil {
		return "Rollback failed: " + err.Error()
	}
	backups := []replacement{}
	for _, r := range replaced {
		if r.previous == "" {
			continue
		}
		backup, _, err := m.ReplaceImage(ctx, env.ID, r.name, r.previous, false, out)
		if err != nil {
			kept := ""
			if r.backup != "" {
				kept = "; the original is kept stopped as " + r.backup
			}
			return "Rollback failed: recreating " + r.name + " from " + r.previous + ": " + err.Error() + kept
		}
		backups = append(backups, r, replacement{name: r.name, backup: backup})
	}
	for _, t := range targets {
		if t.Kind == "stack" {
			w, done := pullOutput(ctx, out)
			err := m.Redeploy(ctx, env, t, false, w)
			done()
			if err != nil {
				return "Rollback failed: redeploying " + t.Name + ": " + err.Error()
			}
		}
	}
	names := []string{}
	for _, s := range before {
		names = append(names, s.Name)
	}
	for i, s := range containerStates(ctx, e, names) {
		if before[i].ImageID != "" && s.ImageID != before[i].ImageID {
			return "Rollback failed: " + s.Name + " runs " + short(s.ImageID) + ", not " + short(before[i].ImageID)
		}
	}
	m.removeBackups(ctx, env.ID, backups, out)
	return "Restored the previous images"
}

// removeBackups removes the stopped originals that replacements kept.
func (m *Module) removeBackups(ctx context.Context, environmentID string, replaced []replacement, out io.Writer) {
	if m.RemoveContainer == nil {
		return
	}
	for _, r := range replaced {
		if r.backup == "" {
			continue
		}
		if err := m.RemoveContainer(context.WithoutCancel(ctx), environmentID, r.backup); err != nil {
			fmt.Fprintf(out, "  The previous %s is kept stopped as %s: %v\n", r.name, r.backup, err)
		} else {
			fmt.Fprintf(out, "  Removed %s, the stopped previous %s.\n", r.backup, r.name)
		}
	}
}
