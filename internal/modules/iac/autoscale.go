package iac

import (
	"context"
	"errors"
	"strconv"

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
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_runs r LEFT JOIN iac_plan_files f ON f.run_id=r.id
 WHERE r.environment_id::text=$1 AND r.kind='plan' AND r.trigger='autoscale' AND (r.state IN ('queued','running')
  OR (r.state='planned' AND f.expires_at>now() AND NOT EXISTS(SELECT 1 FROM iac_runs a WHERE a.plan_run_id=r.id AND a.state IN ('applied','failed','rejected','cancelled','outcome_unknown')))))`, envID).Scan(&pending)
	// Fail closed: a pool that cannot tell waits.
	return err != nil || pending
}

// AutoscalePlan queues a plan of the environment with variable set to
// count, as userID, for a Cloud pool. It never applies; reason is kept on
// the run's audit entry.
func (m *Module) AutoscalePlan(ctx context.Context, userID, envID, variable string, count int, pool, reason string) (string, error) {
	if !uuidPattern.MatchString(envID) || !variablePattern.MatchString(variable) || count < 0 || count > 1000 {
		return "", errors.New("The pool's IaC settings are not valid")
	}
	var tid int64
	if err := m.DB.QueryRow(ctx, `SELECT tenant_id FROM iac_environments WHERE id::text=$1`, envID).Scan(&tid); err != nil {
		return "", errors.New("The pool's IaC environment is gone")
	}
	ctx = tenant.With(ctx, tenant.ID(tid))
	e, err := scanEnvironment(m.DB.QueryRow(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.id=$1 AND e.tenant_id=$2`, envID, tenantArg(ctx)))
	if err != nil {
		return "", errors.New("The pool's IaC environment is gone")
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1 AND p.tenant_id=$2`, e.ProjectID, tenantArg(ctx)))
	if err != nil || p.Tool == "ansible" {
		return "", errors.New("The pool's IaC environment is gone")
	}
	if m.AutoscalePending(ctx, envID) {
		return "", errAutoscalePending
	}
	actor, err := m.mayPlan(ctx, userID, p)
	if err != nil {
		return "", err
	}
	if err = m.mayRunOn(ctx, actor, e.RunnerKind, e.RunnerID); err != nil {
		return "", err
	}
	// As the scheduled plan does: the person's plan right, raised for the
	// queue only.
	qctx := ctx
	if actor.Role != "admin" {
		qctx = platform.WithDelegation(qctx, platform.Delegation{Grant: "right:iac.plan", Role: actor.Role})
		actor.Role = "admin"
	}
	qctx = platform.WithUser(qctx, actor)
	run, _, err := m.queue(qctx, actor, p, e, trigger{Kind: "autoscale", Overrides: map[string]string{variable: strconv.Itoa(count)}})
	if err != nil {
		return "", err
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "iac.plan.start", Resource: "iac-run:" + run.ID, Outcome: "success",
		Details: map[string]any{"trigger": "autoscale", "pool": clip(pool, 64), variable: count, "reason": clip(reason, 300)}})
	return run.ID, nil
}
