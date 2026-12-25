package containers

import (
	"context"
	"errors"

	"wemanageit/internal/modules/jobs"
)

// Images lists an environment's local images with their registry digests.
func (m *Module) Images(ctx context.Context, environmentID string) ([]Image, error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return nil, err
	}
	defer e.Close()
	return images(ctx, e)
}

// PrepareUpdate prepares pulling a container's image again and replacing the
// container with its current configuration, for automatic image updates.
// The replacement keeps the usual revision check, so a container changed in
// the meantime is left alone.
func (m *Module) PrepareUpdate(ctx context.Context, environmentID, name string) (jobs.Prepared, error) {
	return m.PrepareRedeploy(ctx, environmentID, name, true)
}

// PrepareRedeploy recreates a container with its configuration, pulling
// its image first or using the image its reference names locally (as for
// rollbacks to a previous image).
func (m *Module) PrepareRedeploy(ctx context.Context, environmentID, name string, pull bool) (jobs.Prepared, error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return jobs.Prepared{}, errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return jobs.Prepared{}, err
	}
	defer e.Close()
	id, err := findContainer(ctx, e, name)
	if err != nil {
		return jobs.Prepared{}, err
	}
	if id == "" {
		return jobs.Prepared{}, errors.New("Container " + name + " no longer exists")
	}
	old, err := m.inspectBound(ctx, e, environmentID, id)
	if err != nil {
		return jobs.Prepared{}, err
	}
	if old.unconfirmed() != nil {
		return jobs.Prepared{}, ErrUnconfirmed
	}
	in, err := inputFromInspection(old)
	if err != nil {
		return jobs.Prepared{}, err
	}
	in, err = m.resolveInput(ctx, in)
	if err != nil {
		return jobs.Prepared{}, err
	}
	in.Pull = pull
	config, err := replacementConfig(old, in)
	if err != nil {
		return jobs.Prepared{}, err
	}
	pinBindings(in, config)
	payload := containerExecution{Input: in, Environment: env, TLS: tls, Config: config, Original: old, Revision: revision(old)}
	return jobs.Prepare("container.replace", containerResource(env.Endpoint), name+" · "+env.Name, payload)
}
