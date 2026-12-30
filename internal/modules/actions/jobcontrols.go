package actions

import (
	"context"
	"encoding/json"
	"strings"

	"wemanageit/internal/modules/jobs"
)

// registerJobs routes Action runs by their settings and lets the run view
// inspect their inputs and results.
func (m *Module) registerJobs(queue *jobs.Module) {
	queue.Route("action.run", func(resource string, raw []byte) jobs.Options {
		var p payload
		if json.Unmarshal(raw, &p) != nil {
			return jobs.Options{}
		}
		o := jobs.Options{Tag: p.Settings.Tag, Priority: p.Settings.Priority}
		// A container runtime placed on WeManageIt goes to the bundled
		// runner when one offers it; otherwise Core runs it on the default
		// Docker server, or fails saying what to set up.
		if rt, ok := RuntimeByID(p.Runtime); ok && rt.Kind == "container" {
			ctx, cancel := context.WithTimeout(context.Background(), routeTimeout)
			route := m.route
			if hasDependencies(p.Manifest) || len(p.Settings.Volumes) > 0 || p.Settings.Artifacts != nil {
				// The runner installs no packages yet: such scripts use the
				// default Docker server, which installs them into /deps. It
				// has no volumes and keeps no artifacts either.
				route = func(ctx context.Context, rt Runtime, s Settings) (Route, error) {
					return chooseRoute(rt, s, false, m.defaultServer(ctx))
				}
			}
			if r, err := route(ctx, rt, p.Settings); err == nil {
				o.Tag = r.Tag
			} else {
				o.Tag = ""
			}
			cancel()
		}
		// Debouncing applies to an Action's own runs, not to Flow steps,
		// workflow tasks or app calls, which have resources of their own.
		if strings.HasPrefix(resource, "action:") && p.Workflow == nil {
			o.DebounceSeconds = p.Settings.DebounceSeconds
		}
		return o
	})
	queue.Inspect("action.run", func(raw []byte) any {
		var p payload
		if json.Unmarshal(raw, &p) != nil {
			return nil
		}
		return redacted(p)
	}, func(ctx context.Context, id string) json.RawMessage {
		res, _ := m.Result(ctx, id)
		return res
	})
	queue.OnScrub(func(ctx context.Context, id string) {
		_, _ = m.DB.Exec(ctx, `DELETE FROM action_results WHERE job_id::text=$1`, id)
	})
}

// RunInputs are what a run was given, without secrets.
type RunInputs struct {
	Action    string         `json:"action"`
	Runtime   string         `json:"runtime"`
	Version   int            `json:"version,omitempty"`
	Test      bool           `json:"test,omitempty"`
	Arguments map[string]any `json:"arguments"`
	Tag       string         `json:"tag,omitempty"`
}

// redacted are a run's inputs with secret inputs hidden.
func redacted(p payload) RunInputs {
	args := map[string]any{}
	secrets := map[string]bool{}
	if p.Schema != nil {
		for _, n := range p.Schema.Secrets() {
			secrets[n] = true
		}
	}
	for k, v := range p.Arguments {
		if secrets[k] {
			v = "[secret]"
		}
		args[k] = v
	}
	return RunInputs{Action: p.Name, Runtime: p.Runtime, Version: p.Version, Test: p.Test, Arguments: args, Tag: p.Settings.Tag}
}
