package swarm

import (
	"context"
	"time"
)

// RunningService is a service as Docker has it now.
type RunningService struct {
	ID, Name, Stack string
	// Spec is its Docker specification, and Networks the shared networks it
	// joins, by name.
	Spec     map[string]any
	Networks []string
}

// Running is what one connected Swarm runs. Err says why it could not be
// read.
type Running struct {
	Swarm    Swarm
	Services []RunningService
	Err      error
}

// Running reads the services of every connected Swarm, for reports.
func (m *Module) Running(ctx context.Context) ([]Running, error) {
	list, err := m.load(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	out := []Running{}
	for _, s := range list {
		services, err := m.runningServices(ctx, s.ID)
		out = append(out, Running{Swarm: s, Services: services, Err: err})
	}
	return out, nil
}

func (m *Module) runningServices(ctx context.Context, id string) ([]RunningService, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c, err := m.Connect(ctx, id)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	raw, err := m.services(ctx, c)
	if err != nil {
		return nil, err
	}
	known, err := knownNetworks(ctx, c)
	if err != nil {
		return nil, err
	}
	out := []RunningService{}
	for _, r := range raw {
		s := r.row()
		out = append(out, RunningService{ID: s.ID, Name: s.Name, Stack: s.Stack, Spec: r.Spec, Networks: sharedOf(known, r.Spec, s.Stack)})
	}
	return out, nil
}
