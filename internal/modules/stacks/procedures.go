package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

func (m *Module) PrepareProcedure(ctx context.Context, id, action string) (jobs.Prepared, error) {
	return m.prepare(ctx, id, action, nil, 0)
}

// PrepareUpdate prepares a deploy that pulls images again first, limited to
// services when given, for automatic image updates.
func (m *Module) PrepareUpdate(ctx context.Context, id string, services []string) (jobs.Prepared, error) {
	return m.prepareWith(ctx, id, "deploy", services, 0, true)
}

// PrepareRedeploy deploys services of a stack again from the images on the
// server, without pulling (as for rollbacks to a previous image).
func (m *Module) PrepareRedeploy(ctx context.Context, id string, services []string) (jobs.Prepared, error) {
	return m.prepareStack(ctx, id, "deploy", services, 0, false, func(o *ExecutionOptions) error {
		o.Local = true
		return nil
	})
}
func (m *Module) prepare(ctx context.Context, id, action string, services []string, version int) (jobs.Prepared, error) {
	return m.prepareWith(ctx, id, action, services, version, false)
}
func (m *Module) prepareWith(ctx context.Context, id, action string, services []string, version int, pull bool) (jobs.Prepared, error) {
	return m.prepareStack(ctx, id, action, services, version, pull, nil)
}

// PreparePush deploys a Git Stack at a pushed commit; unless force, a push
// of the deployed commit deploys nothing.
func (m *Module) PreparePush(ctx context.Context, id, commit string, force bool) (jobs.Prepared, error) {
	return m.prepareStack(ctx, id, "deploy", nil, 0, false, func(o *ExecutionOptions) error {
		if o.Configuration.Source != "git" || o.Configuration.Git == nil {
			return errors.New("Only Git Stacks deploy on a push")
		}
		if o.Configuration.Git.Commit != "" {
			return errors.New("This Git Stack is pinned to a commit, so pushes do not deploy it")
		}
		o.Configuration.Git.Commit, o.SkipUnchanged = commit, !force
		return nil
	})
}

func (m *Module) prepareStack(ctx context.Context, id, action string, services []string, version int, pull bool, adjust func(*ExecutionOptions) error) (jobs.Prepared, error) {
	if _, err := composeArgs(action); err != nil {
		return jobs.Prepared{}, err
	}
	if err := validateServices(action, services); err != nil {
		return jobs.Prepared{}, err
	}
	s, err := m.load(ctx, id)
	if err != nil {
		return jobs.Prepared{}, errors.New("Stack not found or configuration unavailable")
	}
	if version != 0 && version != s.Version {
		return jobs.Prepared{}, errors.New("Stack changed; reload before running")
	}
	if err = validateConfiguration(s.Configuration, s.Definition); err != nil {
		return jobs.Prepared{}, err
	}
	e, c, err := m.Environments.Get(ctx, s.EnvironmentID)
	if err != nil {
		return jobs.Prepared{}, errors.New("Environment unavailable")
	}
	if s.Configuration.Source == "git" && !strings.HasPrefix(e.Endpoint, "agent://") && !strings.HasPrefix(e.Endpoint, "unix://") {
		return jobs.Prepared{}, errors.New("Git Stacks need a server running the agent, or Core's local engine socket")
	}
	if action == "restart" {
		return m.prepareRestart(ctx, s, e, c, services)
	}
	ctx, consumer, err := m.given(ctx, s)
	quiet := harmless(action, s.Configuration)
	if err != nil && !quiet {
		return jobs.Prepared{}, err
	}
	var values map[string]string
	if err == nil {
		asking := ctx
		if quiet {
			// Nobody is asked to agree only to stop it.
			asking = platform.WithUser(ctx, platform.User{})
		}
		values, err = m.resolve(asking, s.Configuration)
	}
	if quiet && (values == nil && err == nil || sharedvalues.Waiting(err) || err != nil && consumer.Print == "") {
		values, err = withheld(s.Configuration), nil
	}
	if err != nil {
		return jobs.Prepared{}, err
	}
	var opts *ExecutionOptions
	config := s.Configuration
	if config.Source != "" || len(config.Files) > 0 || len(config.HostFiles) > 0 || config.EnvFile != "" || len(config.Bindings) > 0 || len(config.Arguments) > 0 || len(services) > 0 || pull || adjust != nil {
		opts = &ExecutionOptions{Configuration: config, Variables: values, Services: services, Pull: pull}
		opts.givenTo(consumer)
		if adjust != nil {
			if err := adjust(opts); err != nil {
				return jobs.Prepared{}, err
			}
		}
		// The Stack's own command for this action, as saved now: a run
		// request never names it.
		if key := commandKey(action, opts); key != "" {
			if sc, ok := config.script(key); ok {
				if e.Security.Any() {
					return jobs.Prepared{}, errors.New("This Server restricts what Stacks may run, and a command could do anything, so the Stack's " + key + " command is refused. Set it back to Compose (Default)")
				}
				env, err := m.resolveCommandEnv(ctx, sc)
				if err != nil {
					return jobs.Prepared{}, err
				}
				opts.Run, opts.CommandEnv = key, env
			}
		}
		encoded, err := json.Marshal(opts)
		if err != nil {
			return jobs.Prepared{}, err
		}
		if len(encoded)+len(s.Definition) > 2<<20 {
			return jobs.Prepared{}, errors.New("Resolved stack bundle exceeds 2 MiB; reduce file contents or shared values")
		}
	}
	if adjust != nil && opts == nil {
		return jobs.Prepared{}, errors.New("Only Git Stacks deploy on a push")
	}
	return jobs.Prepare("compose."+action, "compose:"+strings.TrimRight(e.Endpoint, "/")+":"+s.Name, s.Name+" · "+e.Name, execution{Action: action, Name: s.Name, Definition: s.Definition, Environment: e, TLS: c, Options: opts, StackID: s.ID})
}
