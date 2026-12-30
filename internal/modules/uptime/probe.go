package uptime

import (
	"context"
	"time"

	"wemanageit/internal/probe"
)

// Probed is what one check of a monitor outside its schedule found.
type Probed struct {
	Name, Type string
	Up         bool
	Message    string
	Latency    time.Duration
	// Picture is a JPEG of the page, for monitors with a browser. A
	// journey's shows what its own account saw (Private), and is taken only
	// when the journey keeps pictures.
	Picture []byte
	Private bool
}

// ErrNoProbe says why a monitor cannot be checked on request.
type ErrNoProbe string

func (e ErrNoProbe) Error() string { return string(e) }

// CanProbe reports whether Probe can check a type of monitor: one Core
// asks, not one that waits for a push, a person or other monitors.
func CanProbe(typ string) bool {
	return typ != TypeManual && typ != TypePush && typ != TypeGroup
}

// Probe checks a monitor once, now, with its own settings, secrets, proxy
// and address rules, and changes nothing about it: no heartbeat, status or
// alert. It waits for a free place among the checks of its type.
func (m *Module) Probe(ctx context.Context, id string) (Probed, error) {
	l, err := m.sched.read(ctx, id)
	if err != nil {
		return Probed{}, err
	}
	out := Probed{Name: l.name, Type: l.typ}
	if !CanProbe(l.typ) {
		return out, ErrNoProbe("A " + l.typ + " monitor has nothing to check on request")
	}
	if slot := m.sched.kinds[l.typ]; slot != nil {
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
	var r probe.Result
	switch l.typ {
	case TypeStack, TypeServer, TypeKubernetes, TypeSwarm:
		if m.Resource == nil || l.resource == nil {
			return out, ErrNoProbe("This WeManageIt resource cannot be checked here")
		}
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, l.spec.Timeout())
		r = m.Resource(cctx, *l.resource)
		cancel()
		if r.Latency == 0 {
			r.Latency = time.Since(start)
		}
		if l.spec.UpsideDown {
			r.Up = !r.Up
		}
	default:
		if m.planOf(id).where == WhereAgents {
			return out, ErrNoProbe("Only agents check this monitor, so it cannot be checked on request")
		}
		spec := l.spec
		switch {
		case isJourney(l.typ):
			out.Private = true
			if spec.Journey != nil && spec.Journey.Screenshot {
				j := *spec.Journey
				j.ScreenshotAlways, spec.Journey = true, &j
			}
		case l.typ == "real-browser":
			spec.Screenshot = true
		}
		r = m.probeCore(ctx, id, l.name, &spec, l.resource)
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	out.Up, out.Message, out.Latency, out.Picture = r.Up, r.Message, r.Latency, r.Screenshot
	return out, nil
}

// probeCore runs a check from Core itself.
func (m *Module) probeCore(ctx context.Context, id, name string, spec *probe.Spec, resource *Resource) probe.Result {
	env := m.Env
	if spec.Type == "docker" && resource != nil {
		// The engine is a socket-proxy host, read through the
		// allowlisted client, or a WeManageIt environment.
		if hostID := resource.DockerHostID; hostID != "" {
			env.Docker = func(ctx context.Context, name string) (probe.ContainerState, error) {
				return m.dockerHostContainer(ctx, hostID, name)
			}
		} else if m.Container != nil {
			envID := resource.EnvironmentID
			env.Docker = func(ctx context.Context, name string) (probe.ContainerState, error) {
				return m.Container(ctx, envID, name)
			}
		}
		if spec.Container == "" {
			spec.Container = resource.Name
		}
	}
	if err := m.fillJourney(ctx, spec, journeyPlace{id: id, name: name}); err != nil {
		return probe.Result{Message: sentence(err.Error())}
	}
	return probe.Run(ctx, spec, &env)
}
