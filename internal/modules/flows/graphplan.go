package flows

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// planGraph checks a graph, resolves what its nodes run and the inputs,
// and returns the run's plan.
func (m *Module) planGraph(ctx context.Context, workspaceID, flowID, name string, version int, g Graph, input map[string]any, test bool) (plan, error) {
	if err := checkGraph(&g); err != nil {
		return plan{}, err
	}
	g.Before = nil
	g, editors, err := m.withConfigurations(ctx, workspaceID, g)
	if err != nil {
		return plan{}, err
	}
	if err := checkTenantGraph(ctx, &g); err != nil {
		return plan{}, err
	}
	owner := flowID
	if owner == "" {
		owner = platform.ID()
	}
	p := plan{Kind: KindGraph, FlowID: owner, Name: name, Version: version, WorkspaceID: workspaceID, Test: test, Graph: &g,
		Steps: map[string]actions.Snapshot{}, Subflows: map[string]OpenFlow{}, SubGraphs: map[string]Graph{}, editors: editors}
	if input != nil {
		if startTrigger(&g, "") == nil {
			return plan{}, &Problems{List: []string{"Add a Start node to run the Flow"}}
		}
		in, err := g.Schema.Apply(input)
		if err != nil {
			return plan{}, fmt.Errorf("Inputs: %w", err)
		}
		p.Input = in
	}
	if err := m.resolveGraph(ctx, &p, "", g, []string{flowID}, owner, name); err != nil {
		return plan{}, err
	}
	if len(p.Steps) > maxModules {
		return plan{}, fmt.Errorf("A run can have at most %d Action and Code nodes and steps, sub-Flows included", maxModules)
	}
	return p, nil
}

// resolveGraph snapshots a graph's Actions and scripts and resolves its
// sub-Flows, of either kind, under prefix.
func (m *Module) resolveGraph(ctx context.Context, p *plan, prefix string, g Graph, stack []string, owner, name string) error {
	if len(stack) > maxSubflowDepth+1 {
		return fmt.Errorf("Sub-Flows nest at most %d levels deep", maxSubflowDepth)
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		key := prefix + n.ID
		if n.Settings.Disabled {
			continue
		}
		switch n.Type {
		case "core.code":
			if codeMode(n) == "javascript" {
				continue
			}
			v := codeModule(n)
			runtime, err := runtimeOf(v)
			if err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
			settings, err := codeSettings(n)
			if err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
			if d, ok := dialects[v.Language]; ok && runtime == "sql" && settings.Dialect == "" {
				settings.Dialect = d
			}
			snap, err := m.Actions.SnapshotScript(ctx, p.WorkspaceID, owner, name+": "+n.ID, runtime, settings, v.Content)
			if err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
			p.Steps[key] = snap
		case coderType:
			snap, err := m.planCoder(ctx, p.WorkspaceID, owner, name+": "+n.ID, n)
			if err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
			p.Steps[key] = snap
		case "wmi.action":
			snap, err := m.Actions.SnapshotAction(ctx, p.WorkspaceID, paramString(n, "action"))
			if err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
			p.Steps[key] = snap
		case "plugin.step":
			if m.Plugins == nil {
				return fmt.Errorf("Node %s: plugin steps are unavailable", n.Name)
			}
			if err := m.Plugins.CheckFlowStep(ctx, paramString(n, "step"), paramString(n, "connection")); err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
		case "core.subflow":
			ref := paramString(n, "flow")
			sub, err := m.load(ctx, p.WorkspaceID, ref)
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("Node %s: no Flow %s in this workspace", n.Name, ref)
			}
			if err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
			if sub.WorkspaceID != p.WorkspaceID {
				return fmt.Errorf("Node %s: Flow %s is in another workspace", n.Name, sub.Name)
			}
			for _, id := range stack {
				if id == sub.ID {
					return errCycle
				}
			}
			if err = m.callerMayRunFlow(ctx, p, sub); err != nil {
				return fmt.Errorf("Node %s: %w", n.Name, err)
			}
			p.editors = append(p.editors, sub.UpdatedBy)
			next := append(append([]string{}, stack...), sub.ID)
			if sub.Kind == KindGraph {
				if err = checkGraph(sub.Graph); err != nil {
					return fmt.Errorf("Node %s: Flow %s: %w", n.Name, sub.Name, err)
				}
				filled, editors, err := m.withConfigurations(ctx, p.WorkspaceID, *sub.Graph)
				if err != nil {
					return fmt.Errorf("Node %s: Flow %s: %w", n.Name, sub.Name, err)
				}
				sub.Graph, p.editors = &filled, append(p.editors, editors...)
				if err = checkTenantGraph(ctx, sub.Graph); err != nil {
					return fmt.Errorf("Node %s: Flow %s: %w", n.Name, sub.Name, err)
				}
				if startTrigger(sub.Graph, "") == nil {
					return fmt.Errorf("Node %s: Flow %s has no Start node", n.Name, sub.Name)
				}
				p.SubGraphs[key] = *sub.Graph
				if err = m.resolveGraph(ctx, p, key+">", *sub.Graph, next, owner, name); err != nil {
					return err
				}
				continue
			}
			if inTenant(ctx) {
				return fmt.Errorf("Node %s: Flow %s: %w", n.Name, sub.Name, errTenantOpenFlow)
			}
			if err = check(sub.Definition); err != nil {
				return fmt.Errorf("Node %s: Flow %s: %w", n.Name, sub.Name, err)
			}
			p.Subflows[key] = *sub.Definition
			if err = m.resolve(ctx, p, key+">", *sub.Definition, next, owner, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// planFlow plans a run of a saved Flow of either kind.
func (m *Module) planFlow(ctx context.Context, f Flow, input map[string]any, test bool) (plan, error) {
	if f.Kind == KindGraph {
		return m.planGraph(ctx, f.WorkspaceID, f.ID, f.Name, f.Version, *f.Graph, input, test)
	}
	return m.plan(ctx, f.WorkspaceID, f.ID, f.Name, f.Version, *f.Definition, input, test)
}

// schema is a saved Flow's inputs.
func (f Flow) schema() *actions.Schema {
	if f.Graph != nil {
		return f.Graph.Schema
	}
	if f.Definition != nil {
		return f.Definition.Schema
	}
	return nil
}

// slots are how many runs of a Flow may be active at once.
func (f Flow) slots() int {
	if f.Kind == KindGraph && f.Graph != nil {
		return f.Graph.Settings.concurrency()
	}
	return 1
}

// slotResource is the jobs resource of a Flow's runs in slot k: the first
// is flow:<id>, as runs of OpenFlow Flows are; the others flow:<id>#k.
func slotResource(id string, k int) string {
	if k == 0 {
		return "flow:" + id
	}
	return "flow:" + id + "#" + strconv.Itoa(k)
}

// RunResources is SQL for the jobs resources of the runs of the Flow in
// table alias f, for queries that find a Flow's runs.
func RunResources(f string) string {
	return `ARRAY(SELECT 'flow:'||` + f + `.id||CASE WHEN g=0 THEN '' ELSE '#'||g END FROM generate_series(0,` + f + `.slots-1) g)`
}

// enqueueRun queues a run of a saved Flow in its first free slot; every
// slot busy is jobs.ErrBusy, as a busy OpenFlow Flow is.
func (m *Module) enqueueRun(ctx context.Context, tx pgx.Tx, u platform.User, f Flow, p plan, label string) (jobs.Job, error) {
	ctx = asTenantsWork(ctx)
	if tx == nil {
		var err error
		if tx, err = m.DB.Begin(ctx); err != nil {
			return jobs.Job{}, err
		}
		defer tx.Rollback(ctx)
		j, err := m.enqueueRun(ctx, tx, u, f, p, label)
		if err != nil {
			return j, err
		}
		return j, tx.Commit(ctx)
	}
	// A capped request's caps stay with the run it starts.
	p.Caps = append(p.Caps, platform.RunCapsFrom(ctx)...)
	// The run is the Flow's tenant's, whoever starts it (tenant.go).
	ctx, err := asFlowTenant(ctx, tx, f.ID)
	if err != nil {
		return jobs.Job{}, err
	}
	for k := range f.slots() {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return jobs.Job{}, err
		}
		j, err := m.Jobs.EnqueueTx(ctx, sp, u, "flow.run", slotResource(f.ID, k), label, p)
		if errors.Is(err, jobs.ErrBusy) {
			_ = sp.Rollback(ctx)
			continue
		}
		if err != nil {
			_ = sp.Rollback(ctx)
			return jobs.Job{}, err
		}
		return j, sp.Commit(ctx)
	}
	return jobs.Job{}, jobs.ErrBusy
}
