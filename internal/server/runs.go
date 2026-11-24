package server

import (
	"context"
	"encoding/json"
	"strings"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/jobs"
)

// runOutcome is followRun with the run's result, once it succeeded.
func runOutcome(ctx context.Context, queue *jobs.Module, a *actions.Module, f *flows.Module, ref string) (string, string, json.RawMessage) {
	state, message := followRun(ctx, queue, a, f, ref)
	if state != "succeeded" {
		return state, message, nil
	}
	kind, id, _ := strings.Cut(ref, ":")
	switch kind {
	case "workflow":
		run, _ := a.WorkflowRun(ctx, id)
		return state, "", run.Result
	case "flow":
		run, _ := f.Run(ctx, id)
		return state, "", run.Result
	case "hostrun":
		// A run on Server hosts has a result per Server, not one result.
		return state, message, nil
	}
	raw, _ := a.Result(ctx, id)
	return state, "", raw
}

// followRun reports how a run started by a Schedule or an HTTP route
// ended: "" while it runs, otherwise succeeded or failed with a message.
// Refs are job:<id>, flow:<first execution>, workflow:<run> or
// hostrun:<run> (a Script on Server hosts, whose message is its summary
// per Server).
func followRun(ctx context.Context, queue *jobs.Module, a *actions.Module, f *flows.Module, ref string) (string, string) {
	kind, id, _ := strings.Cut(ref, ":")
	switch kind {
	case "hostrun":
		return a.HostRunOutcome(ctx, id)
	case "workflow":
		run, err := a.WorkflowRun(ctx, id)
		if err != nil {
			return "failed", "The workflow run is missing"
		}
		switch run.State {
		case "replaying", "waiting":
			return "", ""
		case "succeeded":
			return "succeeded", ""
		}
		return "failed", "Workflow " + run.State + ": " + run.Error
	case "flow":
		run, err := f.Run(ctx, id)
		if err != nil {
			// The run's record appears once its execution starts.
			if j, err := queue.Get(ctx, id); err == nil && (j.State == "pending" || j.State == "running") {
				return "", ""
			}
			return "failed", "The Flow run is missing"
		}
		switch run.State {
		case "pending", "running", "waiting":
			return "", ""
		case "succeeded":
			return "succeeded", ""
		}
		for i := len(run.Steps) - 1; i >= 0; i-- {
			if run.Steps[i].Error != "" {
				return "failed", "Flow " + run.State + ": step " + run.Steps[i].ID + ": " + run.Steps[i].Error
			}
		}
		return "failed", "Flow " + run.State
	}
	j, err := queue.Get(ctx, id)
	if err != nil {
		return "failed", "The execution is missing"
	}
	switch j.State {
	case "pending", "running":
		return "", ""
	case "succeeded":
		return "succeeded", ""
	}
	return "failed", actions.FailureLine(j.Output, "Execution "+j.State)
}
