package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// reconcileExecution plans at the branch head and applies the result in the
// same job. It is queued only by GitOps automation with automatic apply.
type reconcileExecution struct {
	SyncID  string
	Version int
	Actor   platform.User
}

// Get returns a resource sync for GitOps automation.
func (m *Module) Get(ctx context.Context, id string) (Sync, error) { return m.getSync(ctx, id) }

// PrepareAutomation queues a plan, or a reconcile (plan and apply) when apply is set.
func (m *Module) PrepareAutomation(ctx context.Context, id string, apply bool, actor platform.User) (jobs.Prepared, error) {
	s, err := m.getSync(ctx, id)
	if err != nil {
		return jobs.Prepared{}, errors.New("Resource sync not found")
	}
	if apply {
		return jobs.Prepare("gitops.reconcile", "gitops:"+s.ID, s.Name+" · reconcile", reconcileExecution{s.ID, s.Version, actor})
	}
	return jobs.Prepare("gitops.plan", "gitops:"+s.ID, s.Name+" · plan", planExecution{SyncID: s.ID, Version: s.Version})
}

// changes reports whether applying the plan would change anything.
func changes(p *Plan) bool {
	for _, step := range p.Steps {
		if step.Adopt || (step.Action != "unchanged" && step.Action != "retain") {
			return true
		}
	}
	return false
}

// executeReconcile brings managed resources back to the definitions at the
// head of the branch. The plan is saved for review either way; nothing is
// applied when it matches current configuration.
func (m *Module) executeReconcile(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in reconcileExecution
	if json.Unmarshal(raw, &in) != nil || in.Actor.ID == "" {
		return errors.New("Invalid resource sync execution")
	}
	s, err := m.current(ctx, in.SyncID, in.Version)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Reconciling %s with the head of its branch.\n", s.Name)
	plan, ws, err := m.build(ctx, s, map[string]string{"": ""})
	if err != nil {
		return err
	}
	defer ws.Close()
	report(out, plan)
	if err = m.savePlan(ctx, s, plan); err != nil {
		return err
	}
	if !changes(plan) {
		if _, err = m.DB.Exec(ctx, `UPDATE gitops_syncs SET applied_commit=$3,applied_digest=$4,applied_at=now() WHERE id=$1 AND version=$2`, s.ID, s.Version, plan.Commit, plan.Digest); err != nil {
			return errors.New("Could not save the sync status")
		}
		fmt.Fprintf(out, "Current configuration matches commit %s. Nothing was changed.\n", plan.Commit)
		return nil
	}
	fmt.Fprintln(out, "Applying the differences automatically, as configured in GitOps automation.")
	return m.applyPlan(ctx, s, plan, ws, in.Actor, out)
}
