package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

type planExecution struct {
	SyncID            string
	Version           int
	Commit            string `json:",omitempty"`
	RepositoryVersion int    `json:",omitempty"`
}
type applyExecution struct {
	SyncID  string
	Version int
	Digest  string
	Actor   platform.User
}

func (m *Module) current(ctx context.Context, id string, version int) (Sync, error) {
	s, err := m.getSync(ctx, id)
	if err != nil || s.Version != version {
		return s, errors.New("Resource sync changed or was deleted; submit a new execution")
	}
	return s, nil
}

// executePlan fetches definitions, compares them with current configuration and saves the plan for review.
func (m *Module) executePlan(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in planExecution
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid resource sync execution")
	}
	s, err := m.current(ctx, in.SyncID, in.Version)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Fetching %s and comparing definitions with current configuration.\n", s.Name)
	if in.RepositoryVersion != 0 {
		r, e := m.Git.Repository(ctx, s.RepositoryID)
		if e != nil || r.Version != in.RepositoryVersion {
			return errors.New("Source repository changed; submit a new refresh")
		}
	}
	plan, ws, err := m.build(ctx, s, map[string]string{"": in.Commit})
	if err != nil {
		return err
	}
	ws.Close()
	report(out, plan)
	if err = m.savePlan(ctx, s, plan); err != nil {
		return err
	}
	fmt.Fprintln(out, "Plan saved. Review it in Resource syncs, then apply. Nothing has been changed.")
	return nil
}

// savePlan stores a computed plan for review; it is discarded if the sync changed.
func (m *Module) savePlan(ctx context.Context, s Sync, plan *Plan) error {
	b, _ := json.Marshal(plan)
	summary, _ := json.Marshal(plan.Summary)
	tag, err := m.DB.Exec(ctx, `UPDATE gitops_syncs SET plan=$3,plan_commit=$4,plan_digest=$5,summary=$6,planned_at=now() WHERE id=$1 AND version=$2`, s.ID, s.Version, m.Vault.Seal(string(b)), plan.Commit, plan.Digest, summary)
	if err != nil {
		return errors.New("Could not save the plan")
	}
	if tag.RowsAffected() == 0 {
		return errors.New("Resource sync changed during planning; plan discarded")
	}
	return nil
}
func report(out io.Writer, plan *Plan) {
	fmt.Fprintf(out, "Commit %s · %s\n", plan.Commit, strings.Join(plan.Files, ", "))
	for _, s := range plan.Sources {
		fmt.Fprintf(out, "Source repository %s at %s\n", s.Repository, s.Commit)
	}
	for _, step := range plan.Steps {
		where := ""
		if step.Environment != "" {
			where = " on " + step.Environment
		}
		deploy := ""
		if step.Deploy {
			deploy = " (deploy)"
		}
		fmt.Fprintf(out, "  %-9s %s %s%s%s\n", step.Action, step.Kind, step.Name, where, deploy)
		for _, p := range step.Policy {
			fmt.Fprintf(out, "            deploy policy (%s) %s\n", p.Mode, p.Message)
		}
	}
}
func (m *Module) storedPlan(ctx context.Context, id string) (*Plan, error) {
	var encrypted string
	if err := m.DB.QueryRow(ctx, `SELECT plan FROM gitops_syncs WHERE id=$1`, id).Scan(&encrypted); err != nil || encrypted == "" {
		return nil, errors.New("No plan has been saved; refresh first")
	}
	raw, err := m.Vault.Open(encrypted)
	if err != nil {
		return nil, errors.New("Could not decrypt the saved plan")
	}
	var p Plan
	if json.Unmarshal([]byte(raw), &p) != nil {
		return nil, errors.New("Invalid saved plan")
	}
	return &p, nil
}

// executeApply re-fetches the reviewed commits, verifies that the recomputed plan is identical
// to the reviewed one, and applies its steps in order, stopping at the first failure.
func (m *Module) executeApply(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in applyExecution
	if json.Unmarshal(raw, &in) != nil || in.Actor.ID == "" {
		return errors.New("Invalid resource sync execution")
	}
	s, err := m.current(ctx, in.SyncID, in.Version)
	if err != nil {
		return err
	}
	if s.PlanDigest != in.Digest {
		return errors.New("A newer plan replaced the reviewed one; review it before applying")
	}
	reviewed, err := m.storedPlan(ctx, s.ID)
	if err != nil {
		return err
	}
	pins := map[string]string{"": reviewed.Commit}
	for _, src := range reviewed.Sources {
		pins[src.Repository] = src.Commit
	}
	fmt.Fprintf(out, "Re-fetching reviewed commit %s and verifying the plan.\n", reviewed.Commit)
	plan, ws, err := m.build(ctx, s, pins)
	if err != nil {
		return err
	}
	defer ws.Close()
	if plan.Digest != in.Digest {
		return errors.New("Definitions or current configuration changed since the plan was reviewed. Nothing was applied; refresh and review the new plan")
	}
	if err = m.checkPolicies(ctx, plan, out); err != nil {
		return err
	}
	return m.applyPlan(ctx, s, plan, ws, in.Actor, out)
}

// applyPlan applies a verified plan's steps in order, stopping at the first failure.
func (m *Module) applyPlan(ctx context.Context, s Sync, plan *Plan, ws *workspace, actor platform.User, out io.Writer) error {
	var err error
	changed := 0
	for i, step := range plan.Steps {
		if err = ctx.Err(); err != nil {
			fmt.Fprintf(out, "Stopped before %s %s. %d change(s) were applied.\n", step.Kind, step.Name, changed)
			return err
		}
		fmt.Fprintf(out, "[%d/%d] %s %s %s\n", i+1, len(plan.Steps), step.Action, step.Kind, step.Name)
		did, err := m.applyStep(ctx, s, ws, step, actor, out)
		if err != nil {
			fmt.Fprintf(out, "Stopped at %s %s. %d earlier change(s) were applied; later steps were not started.\n", step.Kind, step.Name, changed)
			return fmt.Errorf("%s %s: %w", step.Kind, step.Name, err)
		}
		if did {
			changed++
		}
	}
	if _, err = m.DB.Exec(ctx, `UPDATE gitops_syncs SET applied_commit=$3,applied_digest=$4,applied_at=now() WHERE id=$1 AND version=$2`, s.ID, s.Version, plan.Commit, plan.Digest); err != nil {
		return errors.New("Changes were applied but the sync status could not be saved")
	}
	fmt.Fprintf(out, "Resource sync applied: %d change(s) at commit %s.\n", changed, plan.Commit)
	return nil
}

// lease holds a resource for the duration of one step, so ordinary jobs cannot overlap it.
func (m *Module) lease(ctx context.Context, resource, what string) (func(), error) {
	if err := m.Jobs.Lease(ctx, resource); err != nil {
		if errors.Is(err, jobs.ErrBusy) {
			return nil, errors.New("Another execution is using " + what + "; retry after it finishes")
		}
		return nil, err
	}
	return func() { m.Jobs.Release(ctx, resource) }, nil
}
func (m *Module) applyStep(ctx context.Context, s Sync, ws *workspace, step Step, actor platform.User, out io.Writer) (bool, error) {
	if step.Kind == "stack" && step.source != "" {
		m.syncSource(ctx, ws, step.source, out)
	}
	// Whoever can push to the repository decides where a bound value goes.
	ctx = sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "gitops", ID: s.ID + "/" + step.Kind + "/" + step.key, Name: step.Name + " of " + s.Name, User: actor,
		Print: sharedvalues.Print(s.RepositoryID, step.envID, step.project, step.compose, step.input)})
	switch step.Action {
	case "retain":
		return false, nil
	case "release":
		if step.sync != nil && m.Plugins != nil {
			if err := m.Plugins.ReleaseSync(ctx, *step.sync, step.connID, step.owner); err != nil {
				return false, err
			}
		}
		return false, m.disown(ctx, s.ID, step.Kind, step.key)
	case "unchanged":
		if step.Adopt {
			return false, m.claim(ctx, s.ID, step.Kind, step.key, step.Name, step.Desired, step.state)
		}
		return false, nil
	case "delete":
		var err error
		if step.Kind == "repository" {
			err = m.Git.DeleteRepository(ctx, step.repoID, actor)
		} else {
			err = m.Stacks.Forget(ctx, step.envID, step.project, actor)
		}
		if err != nil {
			return false, err
		}
		return true, m.disown(ctx, s.ID, step.Kind, step.key)
	}
	switch step.Kind {
	case "repository":
		if _, err := m.Git.ApplyRepository(ctx, step.repo, step.version, actor); err != nil {
			return false, err
		}
		fmt.Fprintln(out, "Repository configuration saved.")
	case "stack":
		if step.Deploy {
			env, tls, err := m.Environments.Get(ctx, step.envID)
			if err != nil {
				return false, errors.New("Environment unavailable")
			}
			release, err := m.lease(ctx, "compose:"+strings.TrimRight(env.Endpoint, "/")+":"+step.project, "Compose project "+step.project)
			if err != nil {
				return false, err
			}
			if m.deployStack != nil {
				err = m.deployStack(ctx, step.project, step.compose, env, tls, out)
			} else {
				err = m.Stacks.ExecuteDefinition(ctx, "deploy", step.project, step.compose, env, tls, out)
			}
			release()
			if err != nil {
				return false, err
			}
		}
		if err := m.Stacks.SaveDefinition(ctx, step.envID, step.project, step.compose, actor); err != nil {
			return false, err
		}
		fmt.Fprintln(out, "Compose definition saved.")
	case "deployment":
		env, tls, err := m.Environments.Get(ctx, step.envID)
		if err != nil {
			return false, errors.New("Environment unavailable")
		}
		release, err := m.lease(ctx, "containers:"+strings.TrimRight(env.Endpoint, "/"), "containers on "+env.Name)
		if err != nil {
			return false, err
		}
		if m.converge != nil {
			err = m.converge(ctx, env, tls, step.input, out)
		} else {
			err = m.Containers.Converge(ctx, env, tls, step.input, out)
		}
		release()
		if err != nil {
			return false, err
		}
	default:
		if err := m.applyPlugin(ctx, step, out); err != nil {
			return false, err
		}
	}
	return true, m.claim(ctx, s.ID, step.Kind, step.key, step.Name, step.Desired, step.state)
}

// syncSource records the fetched commit (and Compose snapshot) of a repository that supplies
// stack files, before its first dependent stack is processed.
func (m *Module) syncSource(ctx context.Context, ws *workspace, name string, out io.Writer) {
	if ws.synced[name] {
		return
	}
	ws.synced[name] = true
	repos, err := m.Git.RepositoriesByName(ctx)
	saved, ok := repos[name]
	if err != nil || !ok {
		return
	}
	tree := ws.trees[name]
	content := ""
	if saved.ComposePath != "" {
		if content, err = tree.Read(saved.ComposePath); err != nil {
			content = ""
		}
	}
	if err = m.Git.RecordSync(ctx, saved.ID, saved.Version, tree.Commit(), content); err != nil {
		fmt.Fprintf(out, "Repository %s was fetched at %s, but its snapshot was not recorded: %s\n", name, tree.Commit(), err)
		return
	}
	fmt.Fprintf(out, "Synced repository %s at %s.\n", name, tree.Commit())
}

// SyncRef names a Resource Sync.
type SyncRef struct{ ID, Name string }

// SyncRefs lists the Resource Syncs (for compliance drift).
func (m *Module) SyncRefs(ctx context.Context) ([]SyncRef, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM gitops_syncs ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SyncRef{}
	for rows.Next() {
		var s SyncRef
		if err = rows.Scan(&s.ID, &s.Name); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DriftPlan computes what applying a sync would change now, at its
// branch head, without saving the plan or changing anything.
func (m *Module) DriftPlan(ctx context.Context, id string) (*Plan, error) {
	s, err := m.getSync(ctx, id)
	if err != nil {
		return nil, errors.New("Resource sync not found")
	}
	plan, ws, err := m.build(ctx, s, map[string]string{"": ""})
	if err != nil {
		return nil, err
	}
	ws.Close()
	return plan, nil
}
