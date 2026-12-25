package iac

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// CredentialType is the Credential type a run takes provider settings
// from: environment variables, one NAME=value per line.
const CredentialType = "iac_env"

// execution is a queued plan run.
type execution struct {
	RunID string `json:"runId"`
}

// trigger is how a run was asked for.
type trigger struct {
	Kind         string // manual, push or merge_request
	Commit       string // a full SHA to plan, or "" for the branch's head
	MergeRequest string
	Untrusted    bool
	// ApprovedBy and ApprovedFrom record who approved a merge request's
	// commit, and on which untrusted run.
	ApprovedBy   string
	ApprovedFrom string
	// Limit and Tags narrow an Ansible run.
	Limit, Tags string
	// HostAccess is how an Ansible check may reach its hosts (see
	// Run.HostAccess); empty takes the environment's Check Login if it
	// has one.
	HostAccess string
	// Overrides set Terraform variables for this run only (a Cloud pool's
	// count); they are not secret and are shown with the run.
	Overrides map[string]string
	// AutoscaleFrom is how many servers the pool counted when it asked
	// for an autoscale plan, to check the plan's changes go its way.
	AutoscaleFrom int
}

// maxWaiting bounds the runs of one project waiting to start, whatever
// started them.
const maxWaiting = 10

// errTooMany is answered 429.
var errTooMany = errors.New("Ten runs of this project are already waiting; wait for them to start")

// queue records a run and queues its execution in one transaction, as
// actor (an administrator, or a person a right raised).
func (m *Module) queue(ctx context.Context, actor platform.User, p Project, e Environment, t trigger) (Run, jobs.Job, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Run{}, jobs.Job{}, err
	}
	defer tx.Rollback(ctx)
	// One limit for every trigger, counted under a lock per project.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.iac.queue:' || $1))`, p.ID); err != nil {
		return Run{}, jobs.Job{}, err
	}
	var waiting int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM iac_runs WHERE project_id=$1 AND state='queued'`, p.ID).Scan(&waiting); err != nil {
		return Run{}, jobs.Job{}, err
	}
	if waiting >= maxWaiting {
		return Run{}, jobs.Job{}, errTooMany
	}
	// One autoscale plan of an environment at a time, checked under the
	// project's queue lock so two evaluations never both queue one.
	if t.Kind == "autoscale" {
		var pending bool
		if err = tx.QueryRow(ctx, autoscalePendingSQL, e.ID).Scan(&pending); err != nil {
			return Run{}, jobs.Job{}, err
		}
		if pending {
			return Run{}, jobs.Job{}, errAutoscalePending
		}
	} else {
		t.AutoscaleFrom = -1
	}
	id := platform.ID()
	if p.Tool == "ansible" && t.HostAccess == "" {
		t.HostAccess = "none"
		if e.CheckLogin != "" {
			t.HostAccess = "check_login"
		}
	}
	overrides := ""
	if len(t.Overrides) > 0 {
		b, _ := json.Marshal(t.Overrides)
		overrides = string(b)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO iac_runs(id,project_id,environment_id,trigger,commit,merge_request,untrusted,started_by,started_by_id,approved_by,approved_from,tenant_id,limit_hosts,run_tags,host_access,overrides,autoscale_from)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, id, p.ID, e.ID, t.Kind, t.Commit, t.MergeRequest, t.Untrusted, actor.Username, actor.ID, t.ApprovedBy, t.ApprovedFrom, tenantArg(ctx), t.Limit, t.Tags, t.HostAccess, overrides, t.AutoscaleFrom); err != nil {
		return Run{}, jobs.Job{}, err
	}
	what := "plan"
	if p.Tool == "ansible" {
		what = "check"
	}
	label := p.Name + " · " + e.Name + " · " + what
	if t.MergeRequest != "" {
		label += " · " + t.MergeRequest
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, actor, Kind, "iac-run:"+id, label, execution{RunID: id})
	if err != nil {
		return Run{}, j, err
	}
	if _, err = tx.Exec(ctx, `UPDATE iac_runs SET job_id=$2 WHERE id=$1`, id, j.ID); err != nil {
		return Run{}, j, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Run{}, j, err
	}
	run, err := m.run(ctx, id)
	return run, j, err
}

// plan starts a plan of an environment (POST /api/iac/environments/{id}/plan).
func (m *Module) plan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, p, err := m.environment(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	var in struct {
		Commit string `json:"commit"`
		Limit  string `json:"limit"`
		Tags   string `json:"tags"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	if in.Limit, in.Tags, err = checkRunLimits(in.Limit, in.Tags); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if p.Tool != "ansible" && (in.Limit != "" || in.Tags != "") {
		platform.Error(w, 400, "Only an Ansible run is limited to hosts or tags")
		return
	}
	in.Commit = strings.ToLower(strings.TrimSpace(in.Commit))
	if in.Commit != "" && !fullSHA(in.Commit) {
		platform.Error(w, 400, "Give a full commit SHA, or leave it empty for the branch's newest commit")
		return
	}
	if err = m.mayRunOn(ctx, caller(ctx), e.RunnerKind, e.RunnerID); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	t := trigger{Kind: "manual", Commit: in.Commit, Limit: in.Limit, Tags: in.Tags}
	// A Flow's run is automatic: it checks on hosts only as an
	// administrator allowed.
	if _, flow := platform.FlowRun(ctx); flow {
		t.Kind = "flow"
	}
	if in.Commit != "" {
		// A commit that is not on the project's branch is anyone's: it is
		// planned without Credentials or secrets.
		t.Untrusted = m.onBranch(ctx, p, in.Commit) != nil
	}
	run, j, err := m.queue(ctx, platform.CurrentUser(r), p, e, t)
	if errors.Is(err, errTooMany) {
		platform.Error(w, 429, err.Error())
		return
	}
	if err != nil {
		jobs.Accepted(w, j, err)
		return
	}
	platform.Audit(m.DB, r, "iac.plan.start", "iac-run:"+run.ID, "success")
	platform.JSON(w, 202, run)
}

func fullSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

const runColumns = `r.id::text,r.project_id::text,p.name,r.environment_id::text,e.name,r.job_id,r.trigger,r.commit,r.merge_request,r.untrusted,
 r.credentials_given,r.state,r.adds,r.changes,r.destroys,r.imports,r.error,r.started_by,r.approved_by,r.approved_from,r.created_at,r.started_at,r.finished_at,f.expires_at,
 r.kind,COALESCE(r.plan_run_id::text,''),r.state_serial,r.approvals_needed,r.approvers,r.approval_id,r.fingerprint,r.image,r.state_version,
 COALESCE(i.tool,''),r.limit_hosts,r.run_tags,r.host_access,r.cost,r.overrides,r.autoscale_warning`

const runFrom = ` FROM iac_runs r JOIN iac_projects p ON p.id=r.project_id JOIN iac_environments e ON e.id=r.environment_id
 LEFT JOIN iac_plan_files f ON f.run_id=r.id AND f.expires_at>now() LEFT JOIN iac_runner_images i ON i.id=p.image_id`

func scanRun(row pgx.Row) (Run, error) {
	var r Run
	var cost, overrides string
	err := row.Scan(&r.ID, &r.ProjectID, &r.Project, &r.EnvironmentID, &r.Environment, &r.JobID, &r.Trigger, &r.Commit, &r.MergeRequest, &r.Untrusted,
		&r.CredentialsGiven, &r.State, &r.Summary.Add, &r.Summary.Change, &r.Summary.Destroy, &r.Summary.Import, &r.Error, &r.StartedBy,
		&r.ApprovedBy, &r.ApprovedFrom, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.PlanExpires,
		&r.Kind, &r.PlanRunID, &r.StateSerial, &r.ApprovalsNeeded, &r.Approvers, &r.ApprovalID, &r.Fingerprint, &r.image, &r.StateVersion,
		&r.Tool, &r.Limit, &r.Tags, &r.HostAccess, &cost, &overrides, &r.AutoscaleWarning)
	if overrides != "" {
		_ = json.Unmarshal([]byte(overrides), &r.Overrides)
	}
	r.PlanFile = r.PlanExpires != nil
	if cost != "" {
		r.Cost = new(CostEstimate)
		if json.Unmarshal([]byte(cost), r.Cost) != nil {
			r.Cost = nil
		}
	}
	return r, err
}

// run reads a run in the caller's tenant, whatever its project's access.
func (m *Module) run(ctx context.Context, id string) (Run, error) {
	if !uuidPattern.MatchString(id) {
		return Run{}, errNotFound
	}
	return scanRun(m.DB.QueryRow(ctx, `SELECT `+runColumns+runFrom+` WHERE r.id=$1 AND r.tenant_id=$2`, id, tenantArg(ctx)))
}

// visibleRun reads a run of a project the caller may see.
func (m *Module) visibleRun(ctx context.Context, id string) (Run, error) {
	run, err := m.run(ctx, id)
	if err != nil {
		return run, errNotFound
	}
	if _, err = m.project(ctx, run.ProjectID); err != nil {
		return Run{}, errNotFound
	}
	return run, nil
}

// runs lists the newest runs of the projects the caller may see, of one
// project when given.
func (m *Module) runs(ctx context.Context, project string, limit int) ([]Run, error) {
	filter, args := m.visibleFilter(ctx, 3)
	q := `SELECT ` + runColumns + runFrom + ` WHERE r.tenant_id=$1 AND ($2='' OR r.project_id::text=$2)` + filter + ` ORDER BY r.created_at DESC LIMIT ` + strconv.Itoa(limit)
	rows, err := m.DB.Query(ctx, q, append([]any{tenantArg(ctx), project}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// latestRuns is each project's newest run.
func (m *Module) latestRuns(ctx context.Context, projects []string) (map[string]Run, error) {
	out := map[string]Run{}
	if len(projects) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (r.project_id) `+runColumns+runFrom+` WHERE r.tenant_id=$1 AND r.project_id::text=ANY($2) ORDER BY r.project_id,r.created_at DESC`, tenantArg(ctx), projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out[r.ProjectID] = r
	}
	return out, rows.Err()
}

func (m *Module) listRuns(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	project := r.URL.Query().Get("projectId")
	if project != "" && !uuidPattern.MatchString(project) {
		platform.Error(w, 400, "Invalid project")
		return
	}
	limit := 50
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= 200 {
		limit = n
	}
	out, err := m.runs(r.Context(), project, limit)
	if err != nil {
		platform.Error(w, 500, "Could not load runs")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	run, err := m.visibleRun(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	d := RunDetail{Run: run, Changes: []ResourceChange{}, Outputs: []OutputChange{}, Applies: []Run{}, Hosts: []HostResult{}, Tasks: []TaskGroup{}}
	if run.Kind == "plan" {
		if rows, err := m.DB.Query(ctx, `SELECT `+runColumns+runFrom+` WHERE r.plan_run_id=$1 AND r.tenant_id=$2 ORDER BY r.created_at DESC LIMIT 20`, run.ID, tenantArg(ctx)); err == nil {
			for rows.Next() {
				if a, err := scanRun(rows); err == nil {
					d.Applies = append(d.Applies, a)
				}
			}
			rows.Close()
		}
	}
	// An apply shows the changes of the plan it runs.
	diffRun := run.ID
	if run.Kind == "apply" && run.PlanRunID != "" {
		// A playbook run keeps its own results once it has them.
		var own bool
		_ = m.DB.QueryRow(ctx, `SELECT diff<>'' FROM iac_runs WHERE id=$1`, run.ID).Scan(&own)
		if !own {
			diffRun = run.PlanRunID
		}
	}
	if run.JobID != "" {
		if j, err := m.Jobs.Get(ctx, run.JobID); err == nil {
			d.Output = m.Jobs.MaskText(ctx, run.JobID, j.Output)
		}
	}
	var sealed string
	if m.DB.QueryRow(ctx, `SELECT diff FROM iac_runs WHERE id=$1`, diffRun).Scan(&sealed) == nil && sealed != "" {
		if plain, _, err := m.Vault.OpenFor("iac.diff", diffRun, sealed); err == nil {
			var diff Diff
			if json.Unmarshal([]byte(plain), &diff) == nil {
				d.Changes, d.Outputs, d.Truncated = diff.Changes, diff.Outputs, diff.Truncated
				if diff.Hosts != nil {
					d.Hosts = diff.Hosts
				}
				if diff.Tasks != nil {
					d.Tasks = diff.Tasks
				}
			}
		}
	}
	platform.JSON(w, 200, d)
}

func (m *Module) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	run, err := m.visibleRun(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	// Cancelling needs the right of the run's kind.
	person, err := m.person(ctx, caller(ctx).ID)
	if err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if run.Kind == "apply" {
		if !m.holds(ctx, person, "iac.apply") {
			platform.Error(w, 403, "Cancelling an apply needs the Apply Infrastructure Changes right")
			return
		}
	} else if !m.holds(ctx, person, "iac.plan") {
		platform.Error(w, 403, "Cancelling a plan needs the Start Infrastructure Plans right")
		return
	}
	if run.State == "waiting" {
		if m.ApprovalClose != nil {
			m.ApprovalClose(ctx, ApprovalKind, run.ID)
		}
		m.endApply(ctx, run.ID, "cancelled", "Cancelled before it was approved")
		platform.Audit(m.DB, r, "iac.apply.cancel", "iac-run:"+run.ID, "success")
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if run.State != "queued" && run.State != "running" {
		platform.Error(w, 409, "The run has ended")
		return
	}
	if run.Kind == "apply" {
		// Only an apply that has not started is cancelled, in one step that
		// fails once it starts; its execution then finds nothing to run.
		tag, err := m.DB.Exec(ctx, `UPDATE iac_runs SET state='cancelled',error='Cancelled before it started',finished_at=now() WHERE id=$1 AND kind='apply' AND state='queued' AND NOT applying`, run.ID)
		if err != nil {
			platform.Error(w, 500, "Could not cancel the apply")
			return
		}
		if tag.RowsAffected() == 0 {
			platform.Error(w, 409, "An apply that is running is not stopped: stopping it partway could leave resources half changed")
			return
		}
		if run.JobID != "" {
			_, _ = m.Jobs.Cancel(ctx, platform.CurrentUser(r), run.JobID)
		}
		platform.Audit(m.DB, r, "iac.apply.cancel", "iac-run:"+run.ID, "success")
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	j, err := m.Jobs.Cancel(ctx, platform.CurrentUser(r), run.JobID)
	if err != nil && !errors.Is(err, jobs.ErrFinished) {
		platform.Error(w, 500, "Could not stop the run")
		return
	}
	if j.State == "cancelled" {
		_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET state='cancelled',finished_at=now() WHERE id=$1 AND state='queued'`, run.ID)
	}
	platform.Audit(m.DB, r, "iac.plan.cancel", "iac-run:"+run.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// planFile serves a run's plan file, which may hold secrets: it needs its
// own right, and every download is audited.
func (m *Module) planFile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	run, err := m.visibleRun(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	var sealed string
	if m.DB.QueryRow(ctx, `SELECT plan FROM iac_plan_files WHERE run_id=$1 AND expires_at>now()`, run.ID).Scan(&sealed) != nil {
		platform.Error(w, 404, "The run has no plan file, or it has expired")
		return
	}
	plain, _, err := m.Vault.OpenFor("iac.plan", run.ID, sealed)
	if err != nil {
		platform.Error(w, 500, "The plan file could not be decrypted")
		return
	}
	b, err := base64.StdEncoding.DecodeString(plain)
	if err != nil {
		platform.Error(w, 500, "The plan file could not be read")
		return
	}
	platform.Audit(m.DB, r, "iac.plan_file.download", "iac-run:"+run.ID, "success")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="plan-`+shortID(run.ID)+`.tfplan"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// loaded is everything a run needs, read when it starts.
type loaded struct {
	Run         Run
	StartedByID string
	Project     Project
	Environment Environment
	Image       string
	Tool        string
	// ImageApproved says an administrator approved the image at its
	// current digest.
	ImageApproved bool
}

func (m *Module) load(ctx context.Context, id string) (loaded, error) {
	var l loaded
	run, err := m.run(ctx, id)
	if err != nil {
		return l, errors.New("The run was removed")
	}
	l.Run = run
	if err = m.DB.QueryRow(ctx, `SELECT started_by_id FROM iac_runs WHERE id=$1`, id).Scan(&l.StartedByID); err != nil {
		return l, err
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1`, run.ProjectID))
	if err != nil {
		return l, errors.New("The project was removed")
	}
	if p.Variables, err = m.variables(ctx, p.ID); err != nil {
		return l, err
	}
	l.Project = p
	if l.Environment, err = scanEnvironment(m.DB.QueryRow(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.id=$1`, run.EnvironmentID)); err != nil {
		return l, errors.New("The environment was removed")
	}
	if err = m.DB.QueryRow(ctx, `SELECT image,tool,approved_image=image FROM iac_runner_images WHERE id=$1`, p.ImageID).Scan(&l.Image, &l.Tool, &l.ImageApproved); err != nil {
		return l, errors.New("The runner image was removed")
	}
	return l, nil
}

// execute runs one plan (the iac.plan handler).
func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) (runErr error) {
	var in execution
	if json.Unmarshal(raw, &in) != nil || !uuidPattern.MatchString(in.RunID) {
		return errors.New("Invalid plan run")
	}
	l, err := m.load(ctx, in.RunID)
	if err != nil {
		return err
	}
	apply := l.Run.Kind == "apply"
	if l.Run.State != "queued" {
		if apply && l.Run.State == "running" {
			// Core stopped while this apply ran: it is never run again.
			m.markUnknown(ctx, l.Run.ID, "The apply was interrupted (Core restarted while it ran)."+unknownHelp)
		}
		return errors.New("This run has already started")
	}
	jobID := jobs.Current(ctx)
	var secrets []string
	redact := sharedvalues.NewRedactor(out, nil)
	defer func() { m.finish(l.Run.ID, jobID, ctx.Err() != nil, secrets, runErr) }()

	// One run of a project at a time: a later one waits for the earlier,
	// and for its container to be gone.
	if err = m.serialise(ctx, l.Project.ID, l.Run.ID, out); err != nil {
		return err
	}
	// Only one execution starts a run: another that got here first, or a
	// cancel, leaves nothing to start.
	tag, err := m.DB.Exec(ctx, `UPDATE iac_runs SET state='running',started_at=now() WHERE id=$1 AND state='queued'`, l.Run.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errNotStarted
	}
	// The person the run acts as, checked again now: still active, still
	// allowed to plan (or apply), still seeing the project and running on
	// its runner.
	var actor platform.User
	ansible := l.Tool == "ansible"
	access, login := "none", ""
	if ansible {
		access, login = hostAccess(l, apply)
		if !apply {
			l.Run.HostAccess = access
		}
	}
	// A Check On Hosts connects with the run's login: it acts with the apply
	// right and asks the Change Calendar, as a run does.
	onHosts := !apply && access == "login"
	if apply || onHosts {
		actor, err = m.mayApply(ctx, l.StartedByID, l.Project, l.Environment)
	} else {
		actor, err = m.mayPlan(ctx, l.StartedByID, l.Project)
	}
	if err != nil {
		return err
	}
	if err = m.mayRunOn(ctx, actor, l.Environment.RunnerKind, l.Environment.RunnerID); err != nil {
		return err
	}
	settings := m.settings(ctx)
	builtin := l.Environment.Backend == "builtin"
	pulumi := l.Tool == "pulumi"
	var planFile []byte
	if apply {
		fmt.Fprintf(out, "Apply of %s in %s with %s, approved by %s.\n", l.Project.Name, l.Environment.Name, l.Image, l.Run.ApprovedBy)
		if planFile, err = m.sealedPlan(ctx, l); err != nil {
			return err
		}
		// Policies decide again now: a waiver may have ended or been revoked.
		if err = m.policyBlock(ctx, l.Run.PlanRunID, l.Environment.ID); err != nil {
			return err
		}
		// The Change Calendar decides now, as the apply starts.
		if m.ChangeGate != nil {
			if err = m.ChangeGate(ctx, actor, ApplyKind, "Apply "+l.Project.Name+" in "+l.Environment.Name, l.Run.Trigger == "merge"); err != nil {
				return fmt.Errorf("The Change Calendar holds this apply: %w", err)
			}
		}
	} else {
		fmt.Fprintf(out, "Plan of %s in %s with %s.\n", l.Project.Name, l.Environment.Name, l.Image)
		_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET image=$2,host_access=$3 WHERE id=$1`, l.Run.ID, l.Image, access)
		if onHosts && m.ChangeGate != nil {
			if err = m.ChangeGate(ctx, actor, ApplyKind, "Check "+l.Project.Name+" on hosts in "+l.Environment.Name, false); err != nil {
				return fmt.Errorf("The Change Calendar holds this check: %w", err)
			}
		}
	}
	if pulumi && (builtin || l.Environment.WorkspaceName == "") {
		return errors.New("A Pulumi environment keeps its state in the stack's own backend: name its stack, with the repository's backend")
	}
	if pulumi && l.Run.Untrusted {
		return errors.New("An untrusted Pulumi preview does not run: a preview runs the program with the stack's backend. Approve the commit to preview it")
	}
	if builtin && l.Run.Untrusted {
		return errors.New("An untrusted plan does not run in an environment with built-in state, which holds secret values: approve the commit to plan it")
	}
	if builtin && !l.ImageApproved {
		return fmt.Errorf("The runner image %s is not approved by an administrator at this digest; environments with built-in state need an approved image", l.Image)
	}
	if l.Run.ApprovedBy != "" {
		fmt.Fprintf(out, "%s approved this commit of the merge request for a plan with Credentials.\n", l.Run.ApprovedBy)
	}

	// The values the run gets; secrets are masked wherever output goes.
	env, given, secretValues, err := m.values(ctx, l, actor, jobID, out)
	secrets = secretValues
	if err != nil {
		return err
	}
	if ansible && l.Project.Playbook == "" {
		return errors.New("The project names no playbook")
	}
	if len(secrets) > 0 {
		m.Jobs.Mask(ctx, jobID, maskForms(secrets)...)
		redact = sharedvalues.NewRedactor(out, maskForms(secrets))
		out = redact
	}
	defer redact.Finish(&runErr)
	if given {
		_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET credentials_given=true WHERE id=$1`, l.Run.ID)
	}
	// Everything the run got is sealed into its fingerprint, the Ansible
	// extra variables and vault passwords included, before they are split
	// out into files.
	sealed := maps.Clone(env)
	var extra []extraFile
	if ansible {
		files, err := ansibleFiles(env)
		if err != nil {
			return err
		}
		extra = append(extra, files...)
	} else if err = m.checkFingerprint(ctx, l, apply, sealed); err != nil {
		return err
	}

	// Built-in state: the newest version goes into the run. An apply holds
	// the lock, and runs only from the version its plan was made from.
	lockHeld := false
	defer func() {
		if lockHeld {
			m.releaseRunLock(ctx, l, runErr)
		}
	}()
	if builtin {
		if apply {
			// The lock's ID is new for each start and never told to anyone.
			lock, got, err := m.lockState(ctx, l.Environment.ID, runHolder+l.Run.ID+":"+platform.ID(), runHolder+l.Run.ID, "Apply "+l.Run.ID)
			if err != nil {
				return err
			}
			if !got {
				return fmt.Errorf("The state is locked by %s; nothing was applied", holderName(lock.Holder))
			}
			lockHeld = true
		}
		v, body, have, err := m.latestState(ctx, m.DB, l.Environment.ID)
		if err != nil {
			return err
		}
		version, serial := "", int64(-1)
		if have {
			version, serial = v.ID, v.Serial
			extra = append(extra, extraFile{Name: "work/.wmi-state/terraform.tfstate", Mode: 0o600, Body: body})
		}
		if apply && version != l.Run.StateVersion {
			return errors.New("The state " + errChanged.Error())
		}
		if !apply {
			_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET state_version=$2,state_serial=$3 WHERE id=$1`, l.Run.ID, version, serial)
			if have {
				fmt.Fprintf(out, "Planning from built-in state serial %d.\n", serial)
			} else {
				fmt.Fprintln(out, "The environment has no state yet.")
			}
		}
		dir := "work/"
		if l.Project.Path != "." {
			dir += l.Project.Path + "/"
		}
		extra = append(extra, extraFile{Name: dir + "wmi_backend_override.tf", Mode: 0o444, Body: []byte(backendOverride)})
	}
	if apply && !ansible {
		extra = append(extra, extraFile{Name: "work/.wmi-in/plan.bin", Mode: 0o400, Body: planFile})
	}

	// The source: Core fetches the commit and checks it before it reaches
	// the runner.
	source, commit, err := m.source(ctx, l, settings, builtin, out)
	if err != nil {
		return err
	}
	if apply && commit != l.Run.Commit {
		return errors.New("The commit " + errChanged.Error())
	}
	defer os.Remove(source.Name())
	defer source.Close()
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET commit=$2 WHERE id=$1`, l.Run.ID, commit)
	m.keepReadme(ctx, l, source.Name(), commit)

	timeout := time.Duration(l.Environment.TimeoutMinutes) * time.Minute
	env["WMI_PATH"] = l.Project.Path
	env["WMI_TOOL"] = l.Tool
	env["WMI_WORKSPACE"] = l.Environment.WorkspaceName
	env["WMI_BACKEND_FLAG"] = ""
	env["WMI_TIMEOUT"] = strconv.Itoa(int(timeout.Seconds()))
	env["WMI_MODE"] = "plan"
	if apply {
		env["WMI_MODE"] = "apply"
	}
	if ansible {
		ansibleEnv(env, l, newCallbacks())
		switch {
		case l.Run.Untrusted:
			env["WMI_MODE"] = "syntax"
		case !apply && access == "none":
			env["WMI_MODE"] = "list"
		}
	}
	if l.Environment.Backend == "none" {
		env["WMI_BACKEND_FLAG"] = "-backend=false"
	}

	// The runner: a Server, or one leased from a Build Runner pool.
	runnerEnv := l.Environment.RunnerID
	if l.Environment.RunnerKind == "builder" {
		if m.Builders == nil {
			return errors.New("Build Runners are unavailable")
		}
		lease, err := m.Builders.Acquire(ctx, l.Environment.RunnerID, false, out)
		if err != nil {
			return err
		}
		defer lease.Release()
		runnerEnv = lease.EnvironmentID
	}
	if m.Environments != nil {
		re, _, err := m.Environments.Get(ctx, runnerEnv)
		if err != nil {
			return errors.New("The runner Server is unavailable")
		}
		if err = runnerEndpoint(re.Kind, re.Endpoint); err != nil {
			return err
		}
		fmt.Fprintf(out, "Running on %s.\n", re.Name)
	}
	if m.Engine == nil {
		return errors.New("Docker runners are unavailable")
	}
	engine, err := m.Engine(ctx, runnerEnv)
	if err != nil {
		return fmt.Errorf("The runner is unavailable: %w", err)
	}
	defer engine.Close()
	if err = m.notCoreHost(ctx, engine); err != nil {
		return err
	}
	// The network: one an administrator allowed on this Server, checked
	// again now; an untrusted plan gets none unless it is allowed for
	// untrusted plans too.
	network := l.Environment.Network
	if allowed, forUntrusted := m.allowedNetwork(ctx, runnerEnv, network); !allowed {
		return fmt.Errorf("An administrator has not allowed the network %s for plans on this Server", network)
	} else if l.Run.Untrusted && !forUntrusted {
		fmt.Fprintln(out, "An untrusted plan runs with no network: its network is not allowed for untrusted plans.")
		network = "none"
	}
	// Ansible: the inventory, built as late as possible as the person the
	// run acts as, with an SSH certificate signed now for the hosts it may
	// reach and lasting the run's time limit. A check without host access
	// only lists the hosts; an untrusted run gets none and no SSH access:
	// only the playbook's syntax is checked.
	var inv inventoryRun
	if ansible {
		inventory := []byte(emptyInventory)
		if !l.Run.Untrusted {
			if inv, err = m.inventory(ctx, l, actor, "iac:"+l.Run.ID, login, access != "none"); err != nil {
				return err
			}
			inventory = inv.JSON
			if access != "none" {
				keyForms := keySecrets(inv.Access.PrivateKey)
				secrets = append(secrets, keyForms...)
				m.Jobs.Mask(ctx, jobID, maskForms(keyForms)...)
				keyRedact := sharedvalues.NewRedactor(out, maskForms(keyForms))
				out = keyRedact
				defer keyRedact.Finish(&runErr)
				extra = append(extra,
					extraFile{Name: "work/.wmi-in/ssh/id", Mode: 0o400, Body: []byte(inv.Access.PrivateKey)},
					extraFile{Name: "work/.wmi-in/ssh/id-cert.pub", Mode: 0o444, Body: []byte(inv.Access.Certificate)},
					extraFile{Name: "work/.wmi-in/ssh/known_hosts", Mode: 0o444, Body: []byte(inv.Access.KnownHosts)})
				fmt.Fprintf(out, "Inventory: %d hosts as %s.\n", inv.Hosts, login)
			} else {
				fmt.Fprintf(out, "Inventory: %d hosts. This check connects to no host: it checks the syntax and lists the hosts and tasks.\n", inv.Hosts)
			}
			extra = append(extra, extraFile{Name: "work/.wmi-in/connection.json", Mode: 0o444, Body: connectionVars(login)})
			for _, s := range inv.Skipped[:min(20, len(inv.Skipped))] {
				fmt.Fprintf(out, "Left out %s.\n", s)
			}
		}
		cb := callbacks{Results: env["ANSIBLE_CALLBACKS_ENABLED"], Output: env["ANSIBLE_STDOUT_CALLBACK"]}
		if l.Environment.ShowDiff {
			cb.Output = "wmi_unused"
		}
		extra = append(extra, extraFile{Name: "work/.wmi-in/inventory.json", Mode: 0o444, Body: inventory},
			extraFile{Name: "wmi/ansible.cfg", Mode: 0o444, Body: []byte(ansibleConfig(cb, l.Environment.ShowDiff))},
			extraFile{Name: "wmi/callbacks/" + cb.Results + ".py", Mode: 0o444, Body: []byte(resultsCallback(cb.Results))},
			extraFile{Name: "wmi/callbacks/" + cb.Output + ".py", Mode: 0o444, Body: []byte(outputCallback(cb.Output))})
		// What the check ran against seals its playbook run: the hosts, the
		// login it runs as, the playbook, limits and diff output.
		sealed["WMI_INVENTORY_DIGEST"] = inv.Digest
		sealed["WMI_PLAYBOOK"], sealed["WMI_LIMIT"], sealed["WMI_TAGS"] = l.Project.Playbook, l.Run.Limit, l.Run.Tags
		sealed["WMI_SSH_LOGIN"], sealed["WMI_DIFF"] = l.Environment.SSHLogin, env["WMI_DIFF"]
		if l.Run.Limit != "" || l.Run.Tags != "" {
			fmt.Fprintf(out, "Limited to hosts %q and tags %q.\n", l.Run.Limit, l.Run.Tags)
		}
		if err = m.checkFingerprint(ctx, l, apply, sealed); err != nil {
			return err
		}
	}
	files, err := runFiles(env, extra...)
	if err != nil {
		return err
	}
	var diff Diff
	var scans []PolicyResult
	spec := containerSpec{RunID: l.Run.ID, Image: l.Image, Network: network, ProxyURL: l.Environment.ProxyURL, CPUs: l.Environment.CPUs,
		MemoryMB: l.Environment.MemoryMB, DiskMB: l.Environment.DiskMB, Pids: l.Environment.Pids, DiskQuota: l.Environment.DiskQuota,
		Untrusted: l.Run.Untrusted, Timeout: timeout, Source: source, Files: files}
	if apply {
		spec.Apply = true
		spec.ReadBack = []string{"/work/.wmi-out/outputs.json"}
		if builtin {
			spec.ReadBack = append(spec.ReadBack, "/work/.wmi-state/terraform.tfstate")
		}
		if ansible {
			spec.ReadBack = []string{"/work/.wmi-out/plan.json"}
		}
	} else if ansible {
		spec.ReadPlan = func(r io.Reader) error {
			var err error
			diff, err = parseAnsibleResults(r, secrets)
			return err
		}
	} else if pulumi {
		// Only the saved update plan comes out: Core reads the diff from it,
		// as `pulumi up --plan` holds the update to it, never from what the
		// program printed.
		spec.Step = "plan"
	} else {
		// The plan's container gives the plan file only; showPlan makes its
		// JSON and the estimate in a fresh one.
		spec.Step = "plan"
	}
	if network != "none" {
		spec.ProxyURL = l.Environment.ProxyURL
	} else {
		spec.ProxyURL = ""
	}
	var pull func(context.Context, string, io.Writer) error
	if m.Pull != nil {
		pull = func(ctx context.Context, image string, out io.Writer) error {
			return m.Pull(ctx, runnerEnv, image, out)
		}
	}
	created := func(id string) {
		// An apply's container may change things from here on.
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE iac_runs SET runner_environment=$2,container=$3,cleaned=false,applying=(kind='apply') WHERE id=$1`, l.Run.ID, runnerEnv, id)
	}
	removed := func(string) {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE iac_runs SET cleaned=true WHERE id=$1`, l.Run.ID)
	}
	res, err := runContainer(ctx, engine, pull, spec, created, removed, out)
	if apply {
		return m.finishApply(ctx, l, res, err, secrets, out, &lockHeld)
	}
	if err != nil {
		return err
	}
	if pulumi {
		if diff, err = parsePulumiPlan(res.Plan, secrets); err != nil {
			return err
		}
	}
	if !ansible && !pulumi {
		// A fresh container, from the sealed plan file: nothing the
		// repository's code left behind can change the JSON or estimate.
		show := maps.Clone(env)
		sum := sha256.Sum256(res.Plan)
		show["WMI_MODE"], show["WMI_PLAN_SHA256"] = "show", hex.EncodeToString(sum[:])
		delete(show, "WMI_COST")
		if l.Environment.CostEstimate {
			show["WMI_COST"] = "1"
		}
		showFiles, err := runFiles(show, extraFile{Name: "work/.wmi-in/plan.bin", Mode: 0o400, Body: res.Plan})
		if err != nil {
			return err
		}
		// The copy into the plan's container closed the source: it is read
		// again from Core's file.
		again, err := os.Open(source.Name())
		if err != nil {
			return err
		}
		defer again.Close()
		showSpec := spec
		showSpec.Step, showSpec.Source, showSpec.Files, showSpec.Cost = "show", again, showFiles, l.Environment.CostEstimate
		showSpec.ReadPlan = func(r io.Reader) error {
			var err error
			diff, err = parsePlanStream(r, secrets)
			return err
		}
		shown, err := runContainer(ctx, engine, pull, showSpec, created, removed, out)
		if err != nil {
			return fmt.Errorf("The plan's JSON could not be made from the sealed plan file: %w", err)
		}
		res.Cost, res.CostNote = shown.Cost, shown.CostNote
		scans = m.runScans(ctx, l, source.Name(), spec, func(s containerSpec) (containerResult, error) {
			return runContainer(ctx, engine, pull, s, created, removed, out)
		}, secrets, out)
	}
	// Policies, the estimate and drift are kept before the run shows as
	// planned, so no apply can be asked for before its policies are known.
	if res.CostNote != "" {
		fmt.Fprintf(out, "No cost estimate: %s\n", res.CostNote)
	}
	if err = m.beforeRecord(ctx, l, diff, res.Cost, source.Name(), scans, out); err != nil {
		return err
	}
	if ansible {
		bundle, _ := json.Marshal(runBundle{Inventory: json.RawMessage(nonEmpty(inv.JSON, emptyInventory)), Digest: inv.Digest, Playbook: l.Project.Playbook, Limit: l.Run.Limit, Tags: l.Run.Tags})
		if err = m.recordCheck(ctx, l, settings, diff, bundle, out); err != nil {
			return err
		}
	} else if err = m.record(ctx, l.Run.ID, settings, diff, res.Plan, out); err != nil {
		return err
	}
	m.afterPlan(ctx, l, actor, diff, out)
	return nil
}

// serialise waits until no other run of the project holds it, and until
// the container of an earlier run is confirmed gone or its own time
// limit has passed.
func (m *Module) serialise(ctx context.Context, project, run string, out io.Writer) error {
	poll := m.Poll
	if poll <= 0 {
		poll = 5 * time.Second
	}
	said, saidLeft := false, false
	leased := false
	for {
		if !leased {
			err := m.Jobs.Lease(ctx, "iac-project:"+project)
			switch {
			case err == nil:
				leased = true
			case !errors.Is(err, jobs.ErrBusy):
				return err
			case !said:
				fmt.Fprintln(out, "Waiting for the project's earlier run to finish.")
				said = true
			}
		}
		if leased {
			var left bool
			if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_runs r JOIN iac_environments e ON e.id=r.environment_id
 WHERE r.project_id=$1 AND r.id<>$2 AND NOT r.cleaned AND r.container<>''
 AND COALESCE(r.started_at,r.created_at)+make_interval(mins=>e.timeout_minutes+5)>now())`, project, run).Scan(&left); err != nil {
				return err
			}
			if !left {
				return nil
			}
			if !saidLeft {
				fmt.Fprintln(out, "Waiting until the container of the project's earlier run is gone.")
				saidLeft = true
			}
			m.Reap(context.WithoutCancel(ctx))
		}
		select {
		case <-ctx.Done():
			return errors.New("Run stopped while waiting")
		case <-time.After(poll):
		}
	}
}

// values are what the run's environment file holds: Terraform variables
// (TF_VAR_<name>), environment variables and the environment's Credential.
// A run from an untrusted source gets no Credential, no sensitive value
// and no reference. secrets are every value to mask. References are
// checked again for the person the run acts as; a run that gets any
// secret needs an image an administrator approved at its digest.
func (m *Module) values(ctx context.Context, l loaded, actor platform.User, jobID string, out io.Writer) (env map[string]string, given bool, secrets []string, err error) {
	env = map[string]string{}
	untrusted := l.Run.Untrusted
	if untrusted {
		fmt.Fprintln(out, "This plan is untrusted (a merge request no one approved yet, or a commit not on the project's branch): it gets no Credential, no sensitive variable and no reference.")
	}
	needsApproved := func() error {
		if !l.ImageApproved {
			return fmt.Errorf("The runner image %s is not approved by an administrator at this digest; plans with Credentials or secrets need an approved image", l.Image)
		}
		return nil
	}
	// Variables for one environment win over the project's.
	chosen := map[string]Variable{}
	ansible := l.Tool == "ansible"
	for _, v := range l.Project.Variables {
		if v.EnvironmentID != "" && v.EnvironmentID != l.Environment.ID {
			continue
		}
		// Each tool reads its own kinds; environment variables reach both.
		if (v.Kind == "ansible" || v.Kind == "vault") != ansible && v.Kind != "env" {
			continue
		}
		// Pulumi reads its configuration from the stack: only environment
		// variables reach it.
		if l.Tool == "pulumi" && v.Kind != "env" {
			continue
		}
		key := v.Kind + ":" + v.Name
		if have, ok := chosen[key]; ok && have.EnvironmentID != "" {
			continue
		}
		chosen[key] = v
	}
	refs := map[string]string{}
	for _, v := range chosen {
		if untrusted && (v.Sensitive || v.Source == "reference") {
			continue
		}
		name := v.Name
		switch v.Kind {
		case "terraform":
			name = "TF_VAR_" + v.Name
		case "ansible", "vault":
			// Kept apart; ansibleFiles writes them to Core's files.
			name = v.Kind + ":" + v.Name
		}
		switch v.Source {
		case "reference":
			if err = m.refAllowed(ctx, actor, l.Project.WorkspaceID, v.Reference); err != nil {
				return nil, false, secrets, fmt.Errorf("Variable %s: %w", v.Name, err)
			}
			refs[name] = v.Reference
		default:
			value := v.Value
			if v.Sensitive && v.HasValue {
				var sealed string
				if err = m.DB.QueryRow(ctx, `SELECT value FROM iac_variables WHERE id=$1`, v.ID).Scan(&sealed); err != nil {
					return nil, false, secrets, err
				}
				if value, _, err = m.Vault.OpenFor("iac.variable", v.ID, sealed); err != nil {
					return nil, false, secrets, fmt.Errorf("Variable %s could not be decrypted", v.Name)
				}
				secrets = append(secrets, value)
			}
			env[name] = value
		}
	}
	// A run's own overrides (a Cloud pool's count) win over the project's
	// values; an apply takes its plan's. WeManageIt's tags reach every
	// Terraform or OpenTofu run, for modules that declare wmi_tags.
	if !ansible && l.Tool != "pulumi" {
		overrides := l.Run.Overrides
		if l.Run.PlanRunID != "" {
			var text string
			overrides = nil
			if m.DB.QueryRow(ctx, `SELECT overrides FROM iac_runs WHERE id::text=$1`, l.Run.PlanRunID).Scan(&text) == nil && text != "" {
				_ = json.Unmarshal([]byte(text), &overrides)
			}
		}
		for name, value := range overrides {
			if variablePattern.MatchString(name) {
				env["TF_VAR_"+name] = value
			}
		}
		env["TF_VAR_wmi_tags"] = wmiTags(l.Project.Name, l.Environment.Name, l.Environment.ID)
	}
	if len(secrets) > 0 || len(refs) > 0 {
		if err = needsApproved(); err != nil {
			return nil, false, secrets, err
		}
	}
	ctx = consumer(ctx, l, chosen, actor)
	if len(refs) > 0 {
		resolved, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, refs)
		if err != nil {
			return nil, false, secrets, fmt.Errorf("Could not read the referenced values: %w", maskedError(err, secrets))
		}
		for name, value := range resolved {
			env[name] = value
			secrets = append(secrets, value)
		}
	}
	if l.Environment.CredentialID == "" || untrusted {
		return env, false, secrets, nil
	}
	if err = needsApproved(); err != nil {
		return nil, false, secrets, err
	}
	if m.Resources == nil {
		return nil, false, secrets, errors.New("Credentials are unavailable")
	}
	use := credentials.Use{Workspace: l.Project.WorkspaceID, UserID: actor.ID, Job: jobID, Flow: "iac:" + l.Project.ID, Node: l.Environment.Name, Credential: l.Environment.CredentialID}
	res, err := m.Resources.Resource(ctx, use, CredentialType)
	if m.Service != nil {
		defer m.Service.Done(ctx, use, err)
	}
	if err != nil {
		return nil, false, secrets, fmt.Errorf("The environment's Credential: %w", err)
	}
	text, _ := res.Values["variables"].(string)
	pairs, err := ParseCredentialVariables(text)
	if err != nil {
		return nil, false, secrets, fmt.Errorf("The environment's Credential: %w", err)
	}
	plain := notSecret(res.Values["notSecret"])
	for name, value := range pairs {
		env[name] = value
		if !plain[strings.ToUpper(name)] {
			secrets = append(secrets, value)
		}
	}
	fmt.Fprintf(out, "Using the Credential %s.\n", res.Name)
	return env, true, secrets, nil
}

// notSecret reads a Credential's Not Secret names: values of those are
// not masked, such as a region.
func notSecret(v any) map[string]bool {
	out := map[string]bool{}
	s, _ := v.(string)
	for _, n := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' || r == ';' }) {
		if variablePattern.MatchString(n) {
			out[strings.ToUpper(n)] = true
		}
	}
	return out
}

// ParseCredentialVariables reads a Runner Environment Variables
// Credential: one NAME=value per line, names that only set what providers
// read.
func ParseCredentialVariables(text string) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok {
			return nil, fmt.Errorf("line %d is not NAME=value", i+1)
		}
		if err := checkEnvName(name); err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("line %d holds a NUL character", i+1)
		}
		out[name] = value
	}
	if len(out) > 100 {
		return nil, errors.New("at most 100 variables")
	}
	return out, nil
}

// source fetches the commit with the repository's own account, within the
// time and size the settings allow, and writes the checked archive to a
// temporary file.
func (m *Module) source(ctx context.Context, l loaded, s Settings, builtin bool, out io.Writer) (*os.File, string, error) {
	if m.Git == nil {
		return nil, "", errors.New("Git is unavailable")
	}
	repo, err := m.Git.Repository(ctx, l.Project.RepositoryID)
	if err != nil {
		return nil, "", errors.New("The project's repository was removed")
	}
	if l.Project.Branch != "" {
		repo.Branch, repo.Commit = l.Project.Branch, ""
	}
	src, err := m.Git.Resolve(ctx, repo)
	if err != nil {
		return nil, "", err
	}
	ref := "branch " + src.Repo.Branch
	if l.Run.Commit != "" {
		ref = "commit " + l.Run.Commit[:12]
	} else if src.Repo.Commit != "" {
		ref = "pinned commit " + src.Repo.Commit[:12]
	}
	fmt.Fprintf(out, "Fetching %s (%s).\n", repo.Name, ref)
	lim := s.limits()
	lim.Resolve = lookupHost
	lim.BuiltinState = builtin
	fetchMinutes := s.FetchMinutes
	if fetchMinutes <= 0 {
		fetchMinutes = DefaultSettings.FetchMinutes
	}
	fetchCtx, cancel := context.WithTimeout(ctx, time.Duration(fetchMinutes)*time.Minute)
	defer cancel()
	// The fetched objects may take more room than the archive: twice the
	// source limit, and at least 64 MB.
	tree, err := git.OpenTreeLimited(fetchCtx, src.Repo, src.Credential, l.Run.Commit, max(2*lim.MaxBytes, 64<<20))
	if err != nil {
		if fetchCtx.Err() != nil && ctx.Err() == nil {
			return nil, "", fmt.Errorf("Fetching the commit took longer than %d minutes", fetchMinutes)
		}
		return nil, "", err
	}
	defer tree.Close()
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(tree.Archive(pw, lim.MaxBytes+64<<20)) }()
	f, err := os.CreateTemp("", "wmi-iac-*.tar")
	if err != nil {
		pr.CloseWithError(err)
		return nil, "", err
	}
	lim.Playbook = l.Tool == "ansible" || l.Tool == "pulumi"
	check, err := prepareSource(pr, f, l.Project.Path, lim)
	_, _ = io.Copy(io.Discard, pr)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, "", err
	}
	fmt.Fprintf(out, "Commit %s: %d files, %d configuration files, %d module and provider sources checked.\n", tree.Commit()[:12], check.Files, check.TFFiles, check.ModuleSrc)
	if len(check.Dropped) > 0 {
		fmt.Fprintf(out, "Left out %d entries the repository may not bring into a run (Git data, CLI configuration, plugin folders, working data).\n", len(check.Dropped))
	}
	return f, tree.Commit(), nil
}

// record keeps the masked diff with the run and the sealed plan file for
// its time, and finishes the run.
func (m *Module) record(ctx context.Context, id string, s Settings, d Diff, plan []byte, out io.Writer) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	state := "no_changes"
	if d.Summary != (Summary{}) {
		state = "planned"
	}
	for _, o := range d.Outputs {
		if o.Action != "no-op" {
			state = "planned"
		}
	}
	// An autoscale plan whose changes do not go the way the pool asked is
	// flagged: it is never applied without the environment's name typed.
	warning := m.autoscaleWarning(ctx, id, d.Summary)
	if warning != "" {
		fmt.Fprintf(out, "WARNING: %s\n", warning)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE iac_runs SET state=$2,adds=$3,changes=$4,destroys=$5,imports=$6,diff=$7,autoscale_warning=$8,finished_at=now() WHERE id=$1`,
		id, state, d.Summary.Add, d.Summary.Change, d.Summary.Destroy, d.Summary.Import, m.Vault.SealFor("iac.diff", id, string(b)), warning); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO iac_plan_files(run_id,plan,bytes,expires_at,tenant_id) SELECT $1,$2,$3,now()+make_interval(hours=>$4),tenant_id FROM iac_runs WHERE id=$1
 ON CONFLICT (run_id) DO NOTHING`, id, m.Vault.SealFor("iac.plan", id, base64.StdEncoding.EncodeToString(plan)), len(plan), s.PlanFileHours); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(out, "Plan: %d to add, %d to change, %d to destroy, %d to import. The plan file is kept sealed for %d hours.\n",
		d.Summary.Add, d.Summary.Change, d.Summary.Destroy, d.Summary.Import, s.PlanFileHours)
	return nil
}

// checkFingerprint seals what a plan got, or checks an apply got the same.
func (m *Module) checkFingerprint(ctx context.Context, l loaded, apply bool, sealed map[string]string) error {
	// The first key is the one in charge. A plan made before the master key
	// was replaced needs a new plan once that is committed.
	keys := m.Vault.DeriveAccepted("iac.fingerprint")
	print := m.fingerprintWith(keys[0], sealed, l)
	if apply && print != l.Run.Fingerprint && (len(keys) < 2 || m.fingerprintWith(keys[1], sealed, l) != l.Run.Fingerprint) {
		return errors.New("The variables, the Credential, the runner image, the folder or the hosts " + errChanged.Error())
	}
	if !apply {
		_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET fingerprint=$2 WHERE id=$1`, l.Run.ID, print)
	}
	return nil
}

// keySecrets is a private key as secrets to mask: the whole key and each of
// its lines, so a line printed alone is masked too.
func keySecrets(key string) []string {
	if key == "" {
		return nil
	}
	out := []string{key}
	for _, line := range strings.Split(key, "\n") {
		if line = strings.TrimSpace(line); len(line) >= 8 && !strings.HasPrefix(line, "-----") {
			out = append(out, line)
		}
	}
	return out
}

// finish records how a run ended when it did not record a plan: failed
// with its error (masked), or cancelled.
func (m *Module) finish(id, jobID string, stopped bool, secrets []string, err error) {
	if err == nil || errors.Is(err, errNotStarted) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, msg := "failed", maskText(err.Error(), secrets)
	if stopped {
		state, msg = "cancelled", "Stopped"
	}
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET state=$2,error=$3,finished_at=now() WHERE id=$1 AND state IN ('queued','running')`, id, state, clip(msg, 2000))
}

// errNotStarted is an execution that found its run already started or
// cancelled: it leaves the run alone.
var errNotStarted = errors.New("This run has already started or was cancelled")

// maskText hides secrets in text.
func maskText(text string, secrets []string) string {
	for _, s := range usable(secrets) {
		text = strings.ReplaceAll(text, s, MaskedValue)
	}
	return text
}

func maskedError(err error, secrets []string) error {
	return errors.New(maskText(err.Error(), secrets))
}
