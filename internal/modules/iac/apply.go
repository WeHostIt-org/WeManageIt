package iac

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// ApprovalKind is the kind of the Approvals an apply waits for.
const ApprovalKind = "iac.apply"

var (
	errAIApply   = errors.New("AI clients cannot start or approve an apply")
	errApplyOnce = errors.New("This plan already has an apply; plan again to apply again")
	// errChanged is an apply whose sealed plan no longer matches.
	errChanged = errors.New("changed since the plan, so nothing was applied: plan again and apply the new plan")
)

// mayApply checks a person may still apply in an environment: active,
// holding the apply right, seeing the project and running on its runner.
func (m *Module) mayApply(ctx context.Context, userID string, p Project, e Environment) (platform.User, error) {
	u, err := m.person(ctx, userID)
	if err != nil {
		return u, err
	}
	if !m.holds(ctx, u, "iac.apply") {
		return u, fmt.Errorf("%s may not apply infrastructure changes", u.Username)
	}
	if !m.visibleTo(ctx, u, p.Access) {
		return u, fmt.Errorf("%s may no longer see this project", u.Username)
	}
	if err = m.mayRunOn(ctx, u, e.RunnerKind, e.RunnerID); err != nil {
		return u, err
	}
	return u, nil
}

// checkApplyPolicy lets only administrators weaken who approves applies:
// fewer approvals, other approver groups, or marking an environment safe.
func (m *Module) checkApplyPolicy(ctx context.Context, p Project, before Environment, in EnvironmentInput) error {
	weaker := in.Approvals < before.Approvals || (in.Safe && !before.Safe) || !slices.Equal(before.ApproverGroups, in.ApproverGroups) && len(before.ApproverGroups) > 0
	if weaker && !jobs.InstanceAdmin(ctx) {
		return errors.New("Only an administrator lowers an environment's approvals, changes its approver groups or marks it safe")
	}
	if len(in.ApproverGroups) > 0 {
		ws := p.WorkspaceID
		if ws == "" {
			ws = workspaces.DefaultID
		}
		if missing := workspaces.GroupsExist(ctx, m.DB, ws, in.ApproverGroups); len(missing) > 0 {
			return errors.New("No group named " + strings.Join(missing, ", ") + " in the project's workspace")
		}
	}
	return nil
}

// fingerprint seals what a run got: every variable and Credential value,
// the image, the backend and the folder. Keyed, so it says nothing about
// the values.
func (m *Module) fingerprint(env map[string]string, l loaded) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	mac := hmac.New(sha256.New, m.Vault.Derive("iac.fingerprint"))
	for _, k := range keys {
		fmt.Fprintf(mac, "%d:%s=%d:%s\n", len(k), k, len(env[k]), env[k])
	}
	fmt.Fprintf(mac, "image=%s\nbackend=%s\nworkspace=%s\npath=%s\n", l.Image, l.Environment.Backend, l.Environment.WorkspaceName, l.Project.Path)
	return hex.EncodeToString(mac.Sum(nil))
}

// requestApply asks for an apply of a plan (POST /api/iac/runs/{id}/apply):
// the plan must be trusted, have changes and a kept plan file; a plan that
// destroys needs the environment's name typed. The apply waits for its
// Approvals.
func (m *Module) requestApply(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, errAIApply.Error())
		return
	}
	plan, err := m.visibleRun(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	e, p, err := m.environment(ctx, plan.EnvironmentID)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	u, err := m.mayApply(ctx, caller(ctx).ID, p, e)
	if err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if err = applicable(plan, e, in.Confirm); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	run, err := m.openApply(ctx, u, plan, p, e, "manual")
	switch {
	case errors.Is(err, errApplyOnce):
		platform.Error(w, 409, err.Error())
		return
	case err != nil:
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "iac.apply.request", "iac-run:"+run.ID, "success")
	platform.JSON(w, 202, run)
}

// applicable checks a plan may be applied at all.
func applicable(plan Run, e Environment, confirm string) error {
	switch {
	case plan.Kind != "plan":
		return errors.New("Only a plan is applied")
	case plan.State != "planned":
		return errors.New("Only a finished plan with changes is applied")
	case plan.Untrusted:
		return errors.New("An untrusted plan is never applied: approve the commit, plan again and apply that plan")
	case !plan.PlanFile:
		return errors.New("The plan file has expired; plan again")
	case plan.Summary.Destroy > 0 && confirm != e.Name:
		return fmt.Errorf("This plan destroys %d resources: type the environment's name, %s, to confirm", plan.Summary.Destroy, e.Name)
	}
	return nil
}

// openApply records an apply of a plan and opens its first Approval. Each
// plan is applied at most once.
func (m *Module) openApply(ctx context.Context, u platform.User, plan Run, p Project, e Environment, kind string) (Run, error) {
	if m.ApprovalOpen == nil {
		return Run{}, errors.New("Approvals are unavailable, so nothing is applied")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.iac.apply:' || $1))`, plan.ID); err != nil {
		return Run{}, err
	}
	var taken bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_runs WHERE plan_run_id=$1 AND kind='apply' AND (state IN ('waiting','queued','running','applied','outcome_unknown') OR applying))`, plan.ID).Scan(&taken); err != nil {
		return Run{}, err
	}
	if taken {
		return Run{}, errApplyOnce
	}
	id := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO iac_runs(id,project_id,environment_id,trigger,commit,merge_request,untrusted,started_by,started_by_id,tenant_id,
 kind,plan_run_id,state,fingerprint,image,state_version,state_serial,approvals_needed,adds,changes,destroys,imports)
 SELECT $1,project_id,environment_id,$2,commit,merge_request,false,$3,$4,tenant_id,'apply',id,'waiting',fingerprint,image,state_version,state_serial,$5,adds,changes,destroys,imports
 FROM iac_runs WHERE id=$6`, id, kind, u.Username, u.ID, e.Approvals, plan.ID); err != nil {
		return Run{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Run{}, err
	}
	run, err := m.run(ctx, id)
	if err != nil {
		return run, err
	}
	if err = m.openApplyApproval(ctx, run, plan, p, e, u, 1); err != nil {
		m.endApply(ctx, id, "failed", "Could not open the Approval: "+err.Error())
		return run, err
	}
	return m.run(ctx, id)
}

// openApplyApproval opens the step-th Approval of an apply. The person who
// asked never approves it alone: only one approval on an environment an
// administrator marked safe lets them.
func (m *Module) openApplyApproval(ctx context.Context, run, plan Run, p Project, e Environment, starter platform.User, step int) error {
	ws := p.WorkspaceID
	if ws == "" {
		ws = workspaces.DefaultID
	}
	timeout := 7 * 24 * time.Hour
	if plan.PlanExpires != nil {
		left := time.Until(*plan.PlanExpires)
		if left < time.Minute {
			return errors.New("the plan file expires before anyone could approve")
		}
		timeout = min(timeout, left)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s asks to apply the plan of **%s** in **%s**", starter.Username, p.Name, e.Name)
	if plan.Commit != "" {
		fmt.Fprintf(&b, " at commit `%s`", plan.Commit[:min(12, len(plan.Commit))])
	}
	fmt.Fprintf(&b, ": %d to add, %d to change, %d to destroy, %d to import.\n\n", plan.Summary.Add, plan.Summary.Change, plan.Summary.Destroy, plan.Summary.Import)
	if plan.Summary.Destroy > 0 {
		b.WriteString("**This plan destroys resources.** ")
	}
	b.WriteString("Approving runs exactly this plan file. If the commit, a variable, the Credential, the runner image or the state changes first, nothing is applied and a new plan is needed.")
	if e.Approvals > 1 {
		fmt.Fprintf(&b, "\n\nApproval %d of %d: each comes from a different person.", step, e.Approvals)
	}
	return m.openApprovalRequest(ctx, approvals.Request{WorkspaceID: ws, Kind: ApprovalKind, RunID: run.ID, Key: fmt.Sprintf("apply-%d", step), SourceID: p.ID, SourceName: p.Name,
		Title: clip("Apply "+p.Name+" in "+e.Name, 200), Description: b.String(), RequireAuth: true, DisallowSelf: !(e.Safe && e.Approvals == 1),
		Groups: e.ApproverGroups, Timeout: timeout, StartedBy: starter})
}

func (m *Module) openApprovalRequest(ctx context.Context, q approvals.Request) error {
	a, err := m.ApprovalOpen(ctx, q)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE iac_runs SET approval_id=$2 WHERE id=$1`, q.RunID, a.ID)
	return err
}

// endApply ends an apply that never ran.
func (m *Module) endApply(ctx context.Context, id, state, why string) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(c, `UPDATE iac_runs SET state=$2,error=$3,finished_at=now() WHERE id=$1 AND state IN ('waiting','queued')`, id, state, clip(why, 2000))
}

// ApprovalPermit decides who may answer an apply's Approval: a person who
// sees the project and holds the apply right, never an AI client, and not
// someone who already approved this apply.
func (m *Module) ApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		return false, errAIApply.Error()
	}
	var project string
	var approvers []string
	if m.DB.QueryRow(ctx, `SELECT project_id::text,approvers FROM iac_runs WHERE id::text=$1 AND kind='apply'`, a.RunID).Scan(&project, &approvers) != nil {
		return false, "The apply was removed"
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1`, project))
	if err != nil {
		return false, "The project was removed"
	}
	person, err := m.person(ctx, u.ID)
	if err != nil {
		return false, err.Error()
	}
	if !m.holds(ctx, person, "iac.apply") || !m.visibleTo(ctx, person, p.Access) {
		return false, "Approving an apply needs the Apply Infrastructure Changes right on this project"
	}
	if slices.Contains(approvers, person.Username) {
		return false, "You approved this apply already: another person gives the next approval"
	}
	return true, ""
}

// ApprovalResolved moves an apply on when an Approval is answered: the
// next Approval, the queue once all are given, or the end when one is not.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	ctx = context.WithoutCancel(ctx)
	if a.Kind != ApprovalKind {
		return
	}
	if a.State != "approved" {
		state := "rejected"
		switch a.State {
		case "cancelled":
			state = "cancelled"
		case "expired":
			state = "failed"
		}
		m.endApply(ctx, a.RunID, state, a.Failure())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	var state, starterID, planID string
	var needed int
	var approvers []string
	if tx.QueryRow(ctx, `SELECT state,started_by_id,approvals_needed,approvers,COALESCE(plan_run_id::text,'') FROM iac_runs WHERE id::text=$1 AND kind='apply' FOR UPDATE`, a.RunID).
		Scan(&state, &starterID, &needed, &approvers, &planID) != nil || state != "waiting" {
		return
	}
	if slices.Contains(approvers, a.Responder) {
		return
	}
	approvers = append(approvers, a.Responder)
	if _, err = tx.Exec(ctx, `UPDATE iac_runs SET approvers=$2,approved_by=$3 WHERE id::text=$1`, a.RunID, approvers, strings.Join(approvers, ", ")); err != nil {
		return
	}
	run, err := m.run(ctx, a.RunID)
	if err != nil {
		return
	}
	e, err := scanEnvironment(tx.QueryRow(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.id=$1`, run.EnvironmentID))
	if err != nil {
		_ = tx.Rollback(ctx)
		m.endApply(ctx, a.RunID, "failed", "The environment was removed")
		return
	}
	p, err := scanProject(tx.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1`, run.ProjectID))
	if err != nil {
		_ = tx.Rollback(ctx)
		m.endApply(ctx, a.RunID, "failed", "The project was removed")
		return
	}
	starter, err := m.mayApply(ctx, starterID, p, e)
	if err != nil {
		_ = tx.Rollback(ctx)
		m.endApply(ctx, a.RunID, "failed", err.Error())
		return
	}
	if len(approvers) < needed {
		if err = tx.Commit(ctx); err != nil {
			return
		}
		plan, err := m.run(ctx, planID)
		if err == nil {
			err = m.openApplyApproval(ctx, run, plan, p, e, starter, len(approvers)+1)
		}
		if err != nil {
			m.endApply(ctx, a.RunID, "failed", "Could not open the next Approval: "+err.Error())
		}
		return
	}
	// Every approval is in: the apply is queued as the person who asked.
	qctx := ctx
	actor := starter
	if actor.Role != "admin" {
		qctx = platform.WithDelegation(qctx, platform.Delegation{Grant: "right:iac.apply", Role: actor.Role})
		actor.Role = "admin"
	}
	qctx = platform.WithUser(qctx, actor)
	j, err := m.Jobs.EnqueueTx(qctx, tx, actor, ApplyKind, "iac-run:"+run.ID, p.Name+" · "+e.Name+" · apply", execution{RunID: run.ID})
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE iac_runs SET state='queued',job_id=$2 WHERE id::text=$1`, run.ID, j.ID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		m.endApply(ctx, a.RunID, "failed", "Could not queue the apply: "+err.Error())
	}
}

// syncApprovals settles applies whose Approval was answered or expired
// while Core was not told (a restart in between).
func (m *Module) syncApprovals(ctx context.Context) {
	if m.ApprovalByID == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT approval_id,tenant_id FROM iac_runs WHERE kind='apply' AND state='waiting' AND approval_id<>'' LIMIT 100`)
	if err != nil {
		return
	}
	type waiting struct {
		id     string
		tenant int64
	}
	var list []waiting
	for rows.Next() {
		var w waiting
		if rows.Scan(&w.id, &w.tenant) == nil {
			list = append(list, w)
		}
	}
	rows.Close()
	for _, w := range list {
		tctx := tenant.With(ctx, tenant.ID(w.tenant))
		if a, err := m.ApprovalByID(tctx, w.id); err == nil && a.State != "waiting" {
			m.ApprovalResolved(tctx, a)
		}
	}
}

// markUnknown records that an apply may have changed things but how it
// ended is not known. It is never run again by itself; the state lock
// stays held until a person checks and unlocks it.
func (m *Module) markUnknown(ctx context.Context, id, why string) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(c, `UPDATE iac_runs SET state='outcome_unknown',error=$2,finished_at=now() WHERE id=$1 AND state IN ('queued','running')`, id, clip(why, 2000))
}

const unknownHelp = " What it changed is unknown and it is not run again by itself: check the resources at the provider, then plan again (with built-in state, upload the state the provider shows or unlock the state first)."

// sealedPlan checks an apply against its plan before anything runs: the
// plan file is still kept and the runner image is the one planned with.
// The commit, values and state are checked as the run reads them.
func (m *Module) sealedPlan(ctx context.Context, l loaded) ([]byte, error) {
	if l.Run.PlanRunID == "" {
		return nil, errors.New("The apply names no plan")
	}
	plan, err := m.run(ctx, l.Run.PlanRunID)
	if err != nil {
		return nil, errors.New("The plan was removed")
	}
	if plan.Commit != l.Run.Commit || plan.Untrusted || plan.State != "planned" {
		return nil, errors.New("The plan " + errChanged.Error())
	}
	if l.Image != l.Run.image {
		return nil, errors.New("The runner image " + errChanged.Error())
	}
	var sealed string
	if m.DB.QueryRow(ctx, `SELECT plan FROM iac_plan_files WHERE run_id=$1 AND expires_at>now()`, plan.ID).Scan(&sealed) != nil {
		return nil, errors.New("The plan file has expired, so nothing was applied: plan again")
	}
	plain, _, err := m.Vault.OpenFor("iac.plan", plan.ID, sealed)
	if err != nil {
		return nil, errors.New("The plan file could not be decrypted")
	}
	return base64.StdEncoding.DecodeString(plain)
}

// releaseRunLock frees the state lock an apply held, unless its outcome is
// unknown: then a person unlocks it after checking.
func (m *Module) releaseRunLock(ctx context.Context, l loaded, runErr error) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var state string
	_ = m.DB.QueryRow(c, `SELECT state FROM iac_runs WHERE id=$1`, l.Run.ID).Scan(&state)
	if state == "outcome_unknown" {
		return
	}
	_, _ = m.DB.Exec(c, `DELETE FROM iac_state_locks WHERE environment_id=$1 AND lock_id=$2`, l.Environment.ID, "run:"+l.Run.ID)
}

// finishApply records how an apply ended: applied with its outputs and new
// state, failed partway with the state it saved, failed before it changed
// anything, or outcome unknown.
func (m *Module) finishApply(ctx context.Context, l loaded, res containerResult, runErr error, secrets []string, out io.Writer, lockHeld *bool) error {
	if res.Started {
		// A plan file applies once, whatever happened.
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM iac_plan_files WHERE run_id=$1`, l.Run.PlanRunID)
	}
	if runErr != nil && res.Started && (!res.Exited || (res.ExitCode != 3 && res.ExitCode != 10 && res.ExitCode != 11 && res.ExitCode != 14)) {
		why := "The apply was interrupted: " + maskText(runErr.Error(), secrets) + "."
		m.markUnknown(ctx, l.Run.ID, why+unknownHelp)
		fmt.Fprintln(out, why+unknownHelp)
		return runErr
	}
	if res.Files != nil {
		if state, ok := res.Files["/work/.wmi-state/terraform.tfstate"]; ok && l.Environment.Backend == "builtin" {
			if _, err := m.putState(context.WithoutCancel(ctx), m.DB, l.Environment.ID, state, "apply", l.Run.ID, l.Run.StartedBy); err != nil {
				why := "The apply ended but its state could not be stored: " + err.Error() + "."
				m.markUnknown(ctx, l.Run.ID, why+unknownHelp)
				return errors.New(why)
			}
			fmt.Fprintln(out, "The new state is kept as the environment's newest version.")
		}
	}
	if runErr != nil {
		return runErr
	}
	values := readOutputValues(res.Files["/work/.wmi-out/outputs.json"])
	b, _ := json.Marshal(values)
	if _, err := m.DB.Exec(ctx, `UPDATE iac_runs SET state='applied',outputs=$2,finished_at=now() WHERE id=$1 AND state='running'`, l.Run.ID,
		m.Vault.SealFor("iac.outputs", l.Run.ID, maskText(string(b), secrets))); err != nil {
		return err
	}
	fmt.Fprintf(out, "Applied. %d outputs recorded (sensitive values are not kept).\n", len(values))
	return nil
}

// afterPlan posts a merge request plan's summary as a comment, and asks
// for an apply of a branch plan where the environment applies on merge.
// Both happen after the plan is recorded, with no transaction open.
func (m *Module) afterPlan(ctx context.Context, l loaded, actor platform.User, d Diff, out io.Writer) {
	run, err := m.run(ctx, l.Run.ID)
	if err != nil {
		return
	}
	if run.MergeRequest != "" && l.Project.RequestComments && m.Git != nil {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := m.Git.CommentRequest(c, l.Project.RepositoryID, run.MergeRequest, requestComment(l, run))
		cancel()
		if err != nil {
			fmt.Fprintf(out, "Could not comment on %s: %s\n", run.MergeRequest, err)
		} else {
			_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET commented=true WHERE id=$1`, run.ID)
			fmt.Fprintf(out, "Posted the summary on %s.\n", run.MergeRequest)
		}
	}
	if run.Trigger == "push" && l.Environment.ApplyOnMerge && run.State == "planned" && !run.Untrusted {
		if run.Summary.Destroy > 0 {
			fmt.Fprintln(out, "This plan destroys resources, so no apply is asked for on merge: ask for it by hand and confirm the environment's name.")
			return
		}
		if _, err := m.openApply(ctx, actor, run, l.Project, l.Environment, "merge"); err != nil {
			fmt.Fprintf(out, "Could not ask for an apply: %s\n", err)
			return
		}
		fmt.Fprintln(out, "Asked for an apply of this plan; it runs once it is approved.")
	}
}

// requestComment is a plan's summary for a merge request: counts only,
// never resource values.
func requestComment(l loaded, run Run) string {
	var b strings.Builder
	commit := run.Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	fmt.Fprintf(&b, "**WeManageIt plan** of %s in %s at `%s`: ", l.Project.Name, l.Environment.Name, commit)
	if run.State == "no_changes" {
		b.WriteString("no changes.")
	} else {
		fmt.Fprintf(&b, "%d to add, %d to change, %d to destroy, %d to import.", run.Summary.Add, run.Summary.Change, run.Summary.Destroy, run.Summary.Import)
	}
	if run.Untrusted {
		b.WriteString("\n\nThis plan ran without Credentials or secrets. Someone with the right reviews this commit in WeManageIt to plan it with them.")
	}
	b.WriteString("\n\nThe resource changes are in WeManageIt, on IaC Runs.")
	return b.String()
}
