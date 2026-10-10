package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"wemanageit/internal/modules/jobs"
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
	return m.prepareWith(ctx, id, "deploy", services, 0, false)
}
func (m *Module) prepare(ctx context.Context, id, action string, services []string, version int) (jobs.Prepared, error) {
	return m.prepareWith(ctx, id, action, services, version, false)
}
func (m *Module) prepareWith(ctx context.Context, id, action string, services []string, version int, pull bool) (jobs.Prepared, error) {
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
	values, err := m.resolve(ctx, s.Configuration)
	if err != nil {
		return jobs.Prepared{}, err
	}
	var opts *ExecutionOptions
	config := s.Configuration
	if config.Source != "" || len(config.Files) > 0 || len(config.HostFiles) > 0 || config.EnvFile != "" || len(config.Bindings) > 0 || len(config.Arguments) > 0 || len(services) > 0 || pull {
		opts = &ExecutionOptions{Configuration: config, Variables: values, Services: services, Pull: pull}
		encoded, err := json.Marshal(opts)
		if err != nil {
			return jobs.Prepared{}, err
		}
		if len(encoded)+len(s.Definition) > 2<<20 {
			return jobs.Prepared{}, errors.New("Resolved stack bundle exceeds 2 MiB; reduce file contents or shared values")
		}
	}
	return jobs.Prepare("compose."+action, "compose:"+strings.TrimRight(e.Endpoint, "/")+":"+s.Name, s.Name+" · "+e.Name, execution{Action: action, Name: s.Name, Definition: s.Definition, Environment: e, TLS: c, Options: opts})
}
