package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// inventorySources wires the inventory to the modules it projects
// (docs/design/service-map-inventory.md): live reads of engines, clusters
// and agents, what a person may read, alerts, audit retention and Git
// files for the Backstage import.
type inventorySources struct {
	db         *pgxpool.Pool
	auth       *auth.Module
	env        *environments.Module
	agents     *agents.Module
	containers *containers.Module
	kubernetes *kubernetes.Module
	stacks     *stacks.Module
	alerts     *alerts.Module
	git        *gitmodule.Module
}

func (s inventorySources) wire(m *inventory.Module) {
	m.GrantsFor = func(ctx context.Context, u platform.User) inventory.Grants {
		a := s.auth.AccessFor(ctx, u)
		return inventory.Grants{UserID: u.ID, Admin: a.Admin, Resources: a.Resources, Transparent: a.Transparent, Rights: a.Rights, Groups: a.Groups, Permit: a.Permit}
	}
	m.Resolver = func(ctx context.Context, host string) ([]string, error) {
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		out := []string{}
		for _, a := range addrs {
			// Like the probe guard: metadata addresses are never used.
			if a = a.Unmap(); a.IsValid() && !probe.IsMetadata(a) {
				out = append(out, a.String())
			}
		}
		return out, nil
	}
	m.Alert = func(ctx context.Context, key, typ, level, title, message string, resolved bool) {
		if resolved {
			_ = s.alerts.Resolve(ctx, key, "")
			return
		}
		_ = s.alerts.Raise(ctx, alerts.Event{Key: key, Type: typ, Level: level, Title: title, Message: message})
	}
	m.AuditRetention = func(ctx context.Context) int {
		var days int
		_ = s.db.QueryRow(ctx, `SELECT retention_days FROM audit_settings LIMIT 1`).Scan(&days)
		return days
	}
	m.GitFile = func(ctx context.Context, repositoryID, path string) ([]byte, error) {
		r, c, err := s.git.Credentials(ctx, repositoryID)
		if err != nil {
			return nil, err
		}
		t, err := gitmodule.OpenTree(ctx, r, c, r.Commit)
		if err != nil {
			return nil, err
		}
		defer t.Close()
		return t.ReadBytes(path, 256<<10)
	}
	live := inventory.Live{
		Containers:       s.containers.List,
		KubeObjects:      s.kubernetes.Inventory,
		StackDefinitions: s.stacks.Definitions,
		Asleep:           s.agents.Asleep,
		EngineInfo: func(ctx context.Context, id string) (map[string]any, error) {
			e, credentials, err := s.env.Get(ctx, id)
			if err != nil {
				return nil, err
			}
			engine, err := containers.NewEngine(ctx, e, credentials, s.env.AgentTransport)
			if err != nil {
				return nil, err
			}
			defer engine.Close()
			b, err := engine.Call(ctx, "GET", "/info", nil)
			if err != nil {
				return nil, err
			}
			var info map[string]any
			if json.Unmarshal(b, &info) != nil {
				return nil, errors.New("Invalid engine response")
			}
			return info, nil
		},
		HostIdentity: func(ctx context.Context, id string) (map[string]string, []string, error) {
			// Only for servers whose host management is on, as the agent's
			// other host reads.
			var enabled bool
			_ = s.db.QueryRow(ctx, `SELECT enabled FROM host_management WHERE environment_id::text=$1`, id).Scan(&enabled)
			if !enabled || s.env.AgentHost == nil {
				return nil, nil, errors.New("host management is off")
			}
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			res, err := s.env.AgentHost(ctx, id, "identity", "")
			if err != nil {
				return nil, nil, err
			}
			defer res.Body.Close()
			var ident hostinfo.Identity
			if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&ident) != nil {
				return nil, nil, errors.New("the agent did not report its identity")
			}
			return map[string]string{"vendor": ident.Vendor, "model": ident.Model, "serial": ident.Serial, "smbiosUuid": ident.SMBIOSUUID,
				"machineId": ident.MachineID, "biosVersion": ident.BIOSVersion, "chassis": ident.Chassis}, ident.MACs, nil
		},
	}
	for _, src := range m.CoreSources(live) {
		m.AddSource(src)
	}
	m.AddSource(m.BackstageSource())
	for _, op := range inventoryOperations {
		m.RegisterOperation(op)
	}
}

// inventoryOperations are the disruptive routes confirmations show the
// impact of (§7.1).
var inventoryOperations = []inventory.Operation{
	{Method: "POST", Path: "/api/environments/{id}/containers/{container}/{action}", OpFrom: "action",
		Ops: map[string]string{"stop": "stop", "kill": "stop", "pause": "stop", "restart": "restart", "remove": "delete"}, Target: "container:{id}/{container}"},
	{Method: "POST", Path: "/api/stacks/{id}/{action}", OpFrom: "action",
		Ops: map[string]string{"down": "stop", "stop": "stop", "restart": "restart", "deploy": "upgrade", "redeploy": "upgrade", "pull": "upgrade", "remove": "delete", "delete": "delete"}, Target: "stack:{id}"},
	{Method: "POST", Path: "/api/stacks/{id}/relocate", Op: "restart", Target: "stack:{id}"},
	{Method: "DELETE", Path: "/api/environments/{id}", Op: "delete", Target: "server:{id}"},
	{Method: "POST", Path: "/api/environments/{id}/host/update-plans", Op: "upgrade", Target: "server:{id}"},
	{Method: "DELETE", Path: "/api/environments/{id}/volumes/{volume}", Op: "delete", Target: "volume:{id}/{volume}"},
	{Method: "POST", Path: "/api/swarms/{id}/services/{service}/restart", Op: "restart", Target: "swarm-service:{id}/{service}"},
	{Method: "POST", Path: "/api/swarms/{id}/services/{service}/scale", Op: "scale-down", Target: "swarm-service:{id}/{service}"},
	{Method: "DELETE", Path: "/api/swarms/{id}/services/{service}", Op: "delete", Target: "swarm-service:{id}/{service}"},
	{Method: "POST", Path: "/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/{action}", OpFrom: "action",
		Ops: map[string]string{"restart": "restart", "scale": "scale-down"}, Target: "k8s-object:{id}/{ns}/{kind}/{name}"},
	{Method: "DELETE", Path: "/api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}", Op: "delete", Target: "k8s-object:{id}/{ns}/{kind}/{name}"},
	{Method: "DELETE", Path: "/api/environments/{id}/kubernetes/namespaces/{ns}", Op: "delete", Target: "k8s-namespace:{id}/{ns}"},
	{Method: "POST", Path: "/api/environments/{id}/kubernetes/nodes/{node}/{action}", OpFrom: "action", Ops: map[string]string{"drain": "stop"}, Target: "k8s-node:{id}/{node}"},
	{Method: "POST", Path: "/api/environments/{id}/kubernetes/lifecycle/upgrade", Op: "upgrade", Target: "cluster:{id}"},
	{Method: "DELETE", Path: "/api/websites/sites/{id}", Op: "delete", Target: "website:{id}"},
}
