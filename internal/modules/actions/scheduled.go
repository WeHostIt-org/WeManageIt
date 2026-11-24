package actions

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Starter starts a prepared run inside a transaction and returns its first
// execution and a reference to follow the run by: job:<id>, or
// workflow:<run> for a durable workflow. unique gives the run its own
// resource, for runs that may overlap.
type Starter = func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (job, ref string, err error)

// PrepareScheduled prepares a run of the deployed version with arguments,
// for Schedules and HTTP routes, and returns the version it runs; loose
// drops arguments the Action does not take. Durable workflows start a
// workflow run.
func (m *Module) PrepareScheduled(ctx context.Context, id string, args map[string]any, loose bool) (Starter, int, error) {
	var name, runtime, script, workspaceID, codebase string
	var version int
	var settings Settings
	var defaults []byte
	var schema *Schema
	err := m.DB.QueryRow(ctx, `SELECT name,runtime,settings,script,arguments,schema,version,workspace_id,codebase FROM actions WHERE id::text=$1`, id).
		Scan(&name, &runtime, &settings, &script, &defaults, &schema, &version, &workspaceID, &codebase)
	if err != nil {
		return nil, 0, errors.New("Action not found")
	}
	if script, err = m.Vault.Open(script); err != nil {
		return nil, 0, err
	}
	if loose {
		kept := map[string]any{}
		if schema != nil {
			for _, n := range schema.Names() {
				if v, ok := args[n]; ok {
					kept[n] = v
				}
			}
		}
		args = kept
	}
	var d map[string]any
	_ = json.Unmarshal(defaults, &d)
	p, err := runPayload(id, name, runtime, settings, script, d, schema, args)
	if err == nil && onHosts(runtime, settings) {
		p.Version = version
		return m.scheduledHost(p, workspaceID), version, nil
	}
	if err == nil {
		p.Codebase = codebase
		err = m.prepare(ctx, &p, workspaceID)
	}
	if err != nil {
		return nil, 0, errors.New("Action " + name + ": " + err.Error())
	}
	p.Version = version
	// The run starts as an administrator only when administrators wrote
	// what it runs (see CheckReviewed).
	editors := m.Editors(ctx, workspaceID, id, runtime, p.Shared)
	if IsWorkflow(runtime, script) {
		return func(ctx context.Context, tx pgx.Tx, u platform.User, _ bool) (string, string, error) {
			if err := CheckReviewed(ctx, tx, u, editors); err != nil {
				return "", "", err
			}
			run, j, err := m.startWorkflowTx(ctx, tx, u, workspaceID, p)
			return j.ID, "workflow:" + run, err
		}, version, nil
	}
	prepared, err := jobs.Prepare("action.run", "action:"+id, "Action: "+name, p)
	if err != nil {
		return nil, 0, err
	}
	return func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (string, string, error) {
		if err := CheckReviewed(ctx, tx, u, editors); err != nil {
			return "", "", err
		}
		resource := prepared.Resource
		if unique {
			resource = "action-run:" + platform.ID()
		}
		j, err := m.Jobs.EnqueueTx(ctx, tx, u, prepared.Kind, resource, prepared.Label, prepared.Payload)
		return j.ID, "job:" + j.ID, err
	}, version, nil
}

// WorkflowRun reads a durable workflow run, without its calls.
func (m *Module) WorkflowRun(ctx context.Context, id string) (WorkflowRun, error) {
	return m.workflowRun(ctx, id, false)
}

// FailureLine picks the line of a failed execution's output that says why.
func FailureLine(output, fallback string) string { return failureLine(output, fallback) }
