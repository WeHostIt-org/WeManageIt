package iac

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A Cloud pool with the IaC backend scales through an OpenTofu or
// Terraform environment instead of creating servers itself: when it
// decides to grow or shrink, it queues a plan of the environment with one
// variable (the server count) set for that run only, trigger autoscale.
// The plan is reviewed and applied as any other, through Approvals and the
// Change Calendar: an autoscale plan never applies by itself.
//
// The plan acts as the person who set the pool up, read again each time:
// one who is no longer active, lost the plan right, the project or execute
// rights on its runner stops the pool. One autoscale plan of an
// environment waits at a time.

// errAutoscalePending says an autoscale plan of the environment waits for
// review or apply.
var errAutoscalePending = errors.New("An autoscale plan of this environment is waiting to be reviewed and applied")

// ErrAutoscalePending is errAutoscalePending, for Cloud.
var ErrAutoscalePending = errAutoscalePending

// ErrAutoscaleRefused marks the answers that stop a pool until someone
// saves it again: the person lost a right, the environment is gone or not
// one a pool can scale. Anything else (a full queue, a database error) is
// temporary, and the pool tries again later.
var ErrAutoscaleRefused = errors.New("autoscale refused")

type refusal struct{ error }

func (r refusal) Is(target error) bool { return target == ErrAutoscaleRefused }

func refused(err error) error { return refusal{err} }

const autoscaleKeys = `
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS autoscale_from integer NOT NULL DEFAULT -1;
ALTER TABLE iac_runs ADD COLUMN IF NOT EXISTS autoscale_warning text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS iac_runs_environment_kind ON iac_runs(environment_id,kind,state,started_at,finished_at);
`

// autoscalePendingSQL is true while an autoscale plan of the environment
// ($1) is queued or running, or planned with a plan file and no finished
// apply, and while any apply of the environment waits for Approvals, is
// queued or runs: the count it will leave is not known yet.
const autoscalePendingSQL = `SELECT EXISTS(SELECT 1 FROM iac_runs r LEFT JOIN iac_plan_files f ON f.run_id=r.id
 WHERE r.environment_id::text=$1::text AND ((r.kind='apply' AND r.state IN ('waiting','queued','running'))
  OR (r.kind='plan' AND r.trigger='autoscale' AND (r.state IN ('queued','running')
   OR (r.state='planned' AND f.expires_at>now() AND NOT EXISTS(SELECT 1 FROM iac_runs a WHERE a.plan_run_id=r.id
    AND a.state IN ('applied','failed','rejected','cancelled','outcome_unknown')))))))`

// AutoscaleTarget checks, when an administrator saves a pool, that the
// environment and variable can be scaled by userID: a Terraform or
// OpenTofu environment of a project they may plan, on a runner they may
// run on, and a valid variable name. It returns "project / environment".
func (m *Module) AutoscaleTarget(ctx context.Context, userID, envID, variable string) (string, error) {
	if !variablePattern.MatchString(variable) {
		return "", errors.New("The count variable is a Terraform variable name, such as server_count")
	}
	if !uuidPattern.MatchString(envID) {
		return "", errors.New("Choose an IaC environment")
	}
	e, err := scanEnvironment(m.DB.QueryRow(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.id=$1 AND e.tenant_id=$2`, envID, tenantArg(ctx)))
	if err != nil {
		return "", errors.New("Choose an IaC environment")
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1 AND p.tenant_id=$2`, e.ProjectID, tenantArg(ctx)))
	if err != nil {
		return "", errors.New("Choose an IaC environment")
	}
	if p.Tool == "ansible" {
		return "", errors.New("An Ansible environment cannot scale a pool; choose an OpenTofu or Terraform one")
	}
	if e.Backend != "builtin" {
		return "", errors.New("A pool counts its servers from built-in state: choose an environment that keeps its state in WeManageIt")
	}
	actor, err := m.mayPlan(ctx, userID, p)
	if err != nil {
		return "", err
	}
	if err = m.mayRunOn(ctx, actor, e.RunnerKind, e.RunnerID); err != nil {
		return "", err
	}
	return p.Name + " / " + e.Name, nil
}

// AutoscalePending reports whether an autoscale plan of the environment is
// queued, running, or planned and not yet applied, rejected or expired.
func (m *Module) AutoscalePending(ctx context.Context, envID string) bool {
	var pending bool
	err := m.DB.QueryRow(ctx, autoscalePendingSQL, envID).Scan(&pending)
	// Fail closed: a pool that cannot tell waits.
	return err != nil || pending
}

// AutoscaleSettled says the newest autoscale plan of the environment
// asked for count with variable, from the same number of servers, and
// changed nothing: a repository tfvars file or a fixed count overrides the
// variable, and asking again would change nothing either. The pool waits
// until its servers change.
func (m *Module) AutoscaleSettled(ctx context.Context, envID, variable string, from, count int) bool {
	var state, overrides string
	var was int
	err := m.DB.QueryRow(ctx, `SELECT state,overrides,autoscale_from FROM iac_runs WHERE environment_id::text=$1 AND kind='plan' AND trigger='autoscale'
 ORDER BY created_at DESC LIMIT 1`, envID).Scan(&state, &overrides, &was)
	if err != nil || state != "no_changes" || was != from {
		return false
	}
	var o map[string]string
	return json.Unmarshal([]byte(overrides), &o) == nil && o[variable] == strconv.Itoa(count)
}

// autoscaleWarning checks an autoscale plan's changes go the way its pool
// asked: a scale-out adds and destroys nothing, a scale-in destroys and
// adds nothing, and neither changes more resources than the step. "" for
// other runs, and for plans that go the right way.
func (m *Module) autoscaleWarning(ctx context.Context, runID string, s Summary) string {
	var trigger, overrides string
	var from int
	if m.DB.QueryRow(ctx, `SELECT trigger,overrides,autoscale_from FROM iac_runs WHERE id::text=$1`, runID).Scan(&trigger, &overrides, &from) != nil || trigger != "autoscale" {
		return ""
	}
	var o map[string]string
	_ = json.Unmarshal([]byte(overrides), &o)
	to := -1
	for _, v := range o {
		to, _ = strconv.Atoi(v)
	}
	return autoscaleCheck(from, to, s)
}

// AutoscaleCheck is autoscaleWarning's rule, for tests.
func AutoscaleCheck(from, to int, s Summary) string { return autoscaleCheck(from, to, s) }

// autoscaleCheck is autoscaleWarning's rule.
func autoscaleCheck(from, to int, s Summary) string {
	total := s.Add + s.Change + s.Destroy + s.Import
	switch {
	case from < 0 || to < 0:
		return "This autoscale plan's servers before and after are not known"
	case to > from && s.Destroy > 0:
		return fmt.Sprintf("This autoscale plan was asked to add servers, but it destroys %d resources", s.Destroy)
	case to < from && s.Add > 0:
		return fmt.Sprintf("This autoscale plan was asked to remove servers, but it adds %d resources", s.Add)
	case to == from && total > 0:
		return fmt.Sprintf("This autoscale plan was asked for no change in servers, but it changes %d resources", total)
	case total > abs(to-from):
		return fmt.Sprintf("This autoscale plan was asked to change %d servers, but it changes %d resources", abs(to-from), total)
	}
	return ""
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// AutoscalePlan queues a plan of the environment with variable set to
// count, as userID, for a Cloud pool that counted from servers. It never
// applies; reason is kept on the run's audit entry. Errors that need
// someone to save the pool again are ErrAutoscaleRefused.
func (m *Module) AutoscalePlan(ctx context.Context, userID, envID, variable string, from, count int, pool, reason string) (string, error) {
	if !uuidPattern.MatchString(envID) || !variablePattern.MatchString(variable) || count < 0 || count > 1000 || from < 0 {
		return "", refused(errors.New("The pool's IaC settings are not valid"))
	}
	var tid int64
	if err := m.DB.QueryRow(ctx, `SELECT tenant_id FROM iac_environments WHERE id::text=$1`, envID).Scan(&tid); errors.Is(err, pgx.ErrNoRows) {
		return "", refused(errors.New("The pool's IaC environment is gone"))
	} else if err != nil {
		return "", err
	}
	ctx = tenant.With(ctx, tenant.ID(tid))
	e, err := scanEnvironment(m.DB.QueryRow(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.id=$1 AND e.tenant_id=$2`, envID, tenantArg(ctx)))
	if err != nil {
		return "", refused(errors.New("The pool's IaC environment is gone"))
	}
	if e.Backend != "builtin" {
		return "", refused(errors.New("The pool's IaC environment no longer keeps its state in WeManageIt"))
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1 AND p.tenant_id=$2`, e.ProjectID, tenantArg(ctx)))
	if err != nil || p.Tool == "ansible" {
		return "", refused(errors.New("The pool's IaC environment is gone"))
	}
	if m.AutoscalePending(ctx, envID) {
		return "", errAutoscalePending
	}
	actor, err := m.mayPlan(ctx, userID, p)
	if err != nil {
		return "", refused(err)
	}
	if err = m.mayRunOn(ctx, actor, e.RunnerKind, e.RunnerID); err != nil {
		return "", refused(err)
	}
	// As the scheduled plan does: the person's plan right, raised for the
	// queue only.
	qctx := ctx
	if actor.Role != "admin" {
		qctx = platform.WithDelegation(qctx, platform.Delegation{Grant: "right:iac.plan", Role: actor.Role})
		actor.Role = "admin"
	}
	qctx = platform.WithUser(qctx, actor)
	run, _, err := m.queue(qctx, actor, p, e, trigger{Kind: "autoscale", Overrides: map[string]string{variable: strconv.Itoa(count)}, AutoscaleFrom: from})
	if err != nil {
		return "", err
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "iac.plan.start", Resource: "iac-run:" + run.ID, Outcome: "success",
		Details: map[string]any{"trigger": "autoscale", "pool": clip(pool, 64), variable: count, "reason": clip(reason, 300)}})
	return run.ID, nil
}
