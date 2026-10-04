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
func (m *Module) prepare(ctx context.Context, id, action string, services []string, version int) (jobs.Prepared, error) {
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
	if config.Source != "" || len(config.Files) > 0 || len(config.HostFiles) > 0 || config.EnvFile != "" || len(config.Bindings) > 0 || len(config.Arguments) > 0 || len(services) > 0 {
		opts = &ExecutionOptions{Configuration: config, Variables: values, Services: services}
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
