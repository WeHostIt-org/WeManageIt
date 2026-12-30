package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/encryption"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/swarm"
	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/platform"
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
	conns      *connresources.Module
	alerts     *alerts.Module
	certs      *certificates.Module
}

func (s uptimeSources) wire(m *uptime.Module) {
	m.Container = s.container
	m.Resource = s.resource
	if s.conns != nil {
		m.Credential = s.credential
	}
	event := func(a uptime.Alert) alerts.Event {
		return alerts.Event{Key: a.Key, Type: a.Type, Level: a.Level, Title: a.Title, Message: a.Message, Details: a.Details,
			ResourceKind: "monitor", ResourceID: a.MonitorID, ResourceName: a.Monitor, Route: a.Route, Tags: a.Tags}
	}
	m.Notifier = uptime.Notifier{
		Raise:   func(ctx context.Context, a uptime.Alert) error { return s.alerts.Raise(ctx, event(a)) },
		Resolve: s.alerts.Resolve,
		Notify:  func(ctx context.Context, a uptime.Alert) error { return s.alerts.Notify(ctx, event(a)) },
	}
	m.Recipients = func(ctx context.Context, a uptime.Alert) ([]platform.ReviewRecipient, error) {
		return s.alerts.Recipients(ctx, event(a))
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
	// Vantage points: uptime agents' liveness, plans, probes and posts,
	// and the Alerters watchers may send through.
	if s.agents != nil {
		m.Agents = uptime.AgentLink{Online: s.agents.Online, Asleep: s.agents.Asleep, Wake: s.agents.Wake, Call: s.agents.Call}
		s.agents.Uptime = m.AgentPost
		// Servers enrolled with a key that has the uptime capability.
		s.agents.EnableVantage = m.EnableVantage
	}
	m.WatcherKinds = alerts.WatcherKinds
	m.WatcherAlerters = func(ctx context.Context, ids []string) ([]agentprotocol.UptimeAlerter, error) {
		list, err := s.alerts.WatcherAlerters(ctx, ids)
		if err != nil {
			return nil, err
		}
		out := make([]agentprotocol.UptimeAlerter, len(list))
		for i, a := range list {
			dest, _ := json.Marshal(a.Destination)
			out[i] = agentprotocol.UptimeAlerter{ID: a.ID, Name: a.Name, Kind: a.Kind, Destination: dest, TechnicalDetails: a.TechnicalDetails}
		}
		return out, nil
	}
	m.Env.Chromium = os.Getenv("UPTIME_CHROMIUM")
	m.Env.Deno = os.Getenv("DENO_BIN")
	if m.Env.Deno == "" {
		m.Env.Deno = "deno"
	}
}

// credential reads a field of a Credential for a journey, as the person
// who chose it: losing access to the Credential ends the journey's.
func (s uptimeSources) credential(ctx context.Context, c probe.JourneyCredential) (string, error) {
	values, _, err := s.conns.ResolveAs(ctx, c.Workspace, c.User, "", c.Credential)
	if err != nil {
		return "", err
	}
	switch v := values[c.Field].(type) {
	case string:
		if v != "" {
			return v, nil
		}
	case float64, bool:
		return fmt.Sprint(v), nil
	}
	return "", errors.New("it has no such field")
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

// dockerSocketPaths reports Status's Docker socket hosts on Settings →
// Encryption: plain tcp:// to a public address is a plain path, plain TCP
// on a private network a warning.
func dockerSocketPaths(m *uptime.Module) func(context.Context) []encryption.Check {
	return func(ctx context.Context) []encryption.Check {
		paths, err := m.DockerHostPaths(ctx)
		if err != nil || len(paths) == 0 {
			return nil
		}
		var plain, private, noCert []string
		for _, p := range paths {
			switch {
			case p.Scheme == "tcp" && p.Public:
				plain = append(plain, p.Name)
			case p.Scheme == "tcp":
				private = append(private, p.Name)
			case !p.ClientCertificate:
				noCert = append(noCert, p.Name)
			}
		}
		c := encryption.Check{ID: "docker-sockets", Area: "outbound", Name: "Status to Docker socket proxies", Page: "Docker sockets"}
		switch {
		case len(plain) > 0:
			c.State, c.Items = encryption.Plain, plain
			c.Detail = encryption.Plural(len(plain), "host is", "hosts are") + " read over plain tcp:// at a public address; container details cross the internet unencrypted."
			c.Fix = "Put TLS with client certificates in front of the proxy (Traefik or stunnel) and use https://, or reach the host over a private network or VPN."
		case len(private) > 0:
			c.State, c.Items = encryption.Warning, private
			c.Detail = encryption.Plural(len(private), "host is", "hosts are") + " read over plain TCP on a private network."
			c.Fix = "Put TLS with client certificates in front of the proxy and use https://."
		case len(noCert) > 0:
			c.State, c.Items = encryption.Warning, noCert
			c.Detail = "TLS, but " + encryption.Plural(len(noCert), "host does", "hosts do") + " not ask for a client certificate."
			c.Fix = "Require client certificates on the TLS terminator and add one to the host."
		default:
			c.State = encryption.Encrypted
			c.Detail = encryption.Plural(len(paths), "host", "hosts") + " over TLS with client certificates."
		}
		return []encryption.Check{c}
	}
}
