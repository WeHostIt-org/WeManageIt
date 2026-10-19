package server

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/swarm"
	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/probe"
)

// uptimeSources connects uptime monitors of WeManageIt resources to the
// modules that know them.
type uptimeSources struct {
	db         *pgxpool.Pool
	env        *environments.Module
	agents     *agents.Module
	containers *containers.Module
	stacks     *stacks.Module
	kubernetes *kubernetes.Module
	swarm      *swarm.Module
	alerts     *alerts.Module
	certs      *certificates.Module
}

func (s uptimeSources) wire(m *uptime.Module) {
	m.Container = s.container
	m.Resource = s.resource
	event := func(a uptime.Alert) alerts.Event {
		return alerts.Event{Key: a.Key, Type: a.Type, Level: a.Level, Title: a.Title, Message: a.Message, Details: a.Details,
			ResourceKind: "monitor", ResourceID: a.MonitorID, ResourceName: a.Monitor, Route: a.Route, Tags: a.Tags}
	}
	m.Notifier = uptime.Notifier{
		Raise:   func(ctx context.Context, a uptime.Alert) error { return s.alerts.Raise(ctx, event(a)) },
		Resolve: s.alerts.Resolve,
		Notify:  func(ctx context.Context, a uptime.Alert) error { return s.alerts.Notify(ctx, event(a)) },
	}
	if s.certs != nil {
		m.SetTLSNames = func(names []uptime.TLSName) {
			list := make([]certificates.Name, len(names))
			for i, n := range names {
				list[i] = certificates.Name{Host: n.Host, Mode: n.Mode}
			}
			s.certs.SetNames("status-pages", list)
		}
		m.TLSState = func(host string) uptime.TLSState {
			st := s.certs.NameState(host)
			return uptime.TLSState{Mode: st.Mode, State: st.State, Error: st.Error, NotAfter: st.NotAfter, Issuer: st.Issuer}
		}
		m.CoreNames = s.certs.CoreNames
		m.ServesTLS = s.certs.ServesTLS
	}
	m.Env.Chromium = os.Getenv("UPTIME_CHROMIUM")
	m.Env.Deno = os.Getenv("DENO_BIN")
	if m.Env.Deno == "" {
		m.Env.Deno = "deno"
	}
}

func (s uptimeSources) container(ctx context.Context, environmentID, name string) (probe.ContainerState, error) {
	rows, err := s.containers.List(ctx, environmentID)
	if err != nil {
		return probe.ContainerState{}, err
	}
	return uptime.ContainerState(rows, name), nil
}

func (s uptimeSources) resource(ctx context.Context, r uptime.Resource) probe.Result {
	fail := func(format string, args ...any) probe.Result {
		return probe.Result{Message: fmt.Sprintf(format, args...)}
	}
	switch r.Kind {
	case "server":
		e, c, err := s.env.Get(ctx, r.EnvironmentID)
		if err != nil {
			return fail("The server no longer exists")
		}
		if strings.HasPrefix(e.Endpoint, "agent://") {
			if s.agents.Online(ctx, r.EnvironmentID) {
				return probe.Result{Up: true, Message: "Agent connected"}
			}
			return fail("The agent has not checked in within its window")
		}
		if e.Kind == "kubernetes" {
			if _, err := s.kubernetes.Health(ctx, e, c); err != nil {
				return fail("The cluster does not answer: %v", err)
			}
			return probe.Result{Up: true, Message: "The cluster answers"}
		}
		if _, err := s.containers.List(ctx, r.EnvironmentID); err != nil {
			return fail("The Docker engine does not answer: %v", err)
		}
		return probe.Result{Up: true, Message: "The Docker engine answers"}
	case "stack":
		var envID, name string
		if err := s.db.QueryRow(ctx, `SELECT environment_id::text,name FROM stacks WHERE id::text=$1`, r.ID).Scan(&envID, &name); err != nil {
			return fail("The stack no longer exists")
		}
		rows, err := s.containers.List(ctx, envID)
		if err != nil {
			return fail("The server does not answer: %v", err)
		}
		list, err := s.stacks.Health(ctx, envID, rows)
		if err != nil {
			return fail("Could not read the stack: %v", err)
		}
		for _, h := range list {
			if h.ID != r.ID {
				continue
			}
			msg := fmt.Sprintf("%s: %d of %d containers running", h.Health, h.Running, h.Containers)
			return probe.Result{Up: h.Health == "healthy", Message: msg}
		}
		return fail("The stack has no containers")
	case "kubernetes":
		parts := strings.SplitN(r.Name, "/", 3)
		if len(parts) != 3 {
			return fail("The workload is not namespace/kind/name")
		}
		e, c, err := s.env.Get(ctx, r.EnvironmentID)
		if err != nil {
			return fail("The cluster no longer exists")
		}
		list, err := s.kubernetes.ReadWorkloads(ctx, e, c, parts[0])
		if err != nil {
			return fail("The cluster does not answer: %v", err)
		}
		for _, w := range list.Workloads {
			if strings.EqualFold(w.Kind, parts[1]) && w.Name == parts[2] && w.Namespace == parts[0] {
				msg := fmt.Sprintf("%d of %d ready", w.Ready, w.Desired)
				if len(w.Problems) > 0 {
					msg += ": " + strings.Join(w.Problems, "; ")
				}
				return probe.Result{Up: w.Ready >= w.Desired && w.State != "failing", Message: msg}
			}
		}
		return fail("The workload no longer exists")
	case "swarm":
		running, desired, err := s.swarm.ServiceTasks(ctx, r.ID, r.Name)
		if err != nil {
			return fail("%v", err)
		}
		return probe.Result{Up: running >= desired, Message: fmt.Sprintf("%d of %d tasks running", running, desired)}
	}
	return fail("Unknown resource %q", r.Kind)
}
