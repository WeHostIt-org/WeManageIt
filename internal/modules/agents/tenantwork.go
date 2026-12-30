package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// Tenant work (docs/TENANCY.md, "The workload policy"). Every task queued
// for an agent passes start; a task queued by work that acts for a tenant
// other than the platform (tenant.Of) is a tenant task, and is sent only
// when:
//   - the server is offered to that tenant: shared with every tenant, or
//     dedicated to it (tenant_nodes, which the tenancy module keeps);
//   - its agent enforces the current workload policy (it reports it,
//     agents.tenancy_policy), so an older agent never receives tenant work;
//   - workload.Prepare names, labels and checks it, and no running
//     container of anyone else publishes a host port it publishes.
// Anything else is refused before it is queued, so nothing reaches the
// agent. A server that is not offered to the tenant answers exactly as a
// server that does not exist.

// errNoServer is the one answer for a server that does not exist and one
// that is not offered to the tenant.
var errNoServer = errors.New("Server not found")

// errOldAgent is a server offered to the tenant whose agent does not
// enforce the workload policy yet.
var errOldAgent = errors.New("This server's agent cannot run tenant work yet: ask your provider to upgrade it")

// tenantWork reports whether ctx acts for a tenant other than the
// platform, and which.
func tenantWork(ctx context.Context) (tenant.ID, bool) {
	t := tenant.Of(ctx)
	return t, t != tenant.Platform
}

// asPlatform is ctx for Core's own bookkeeping of a task (queueing, the
// agent's liveness): it runs as the platform, never confined, while the
// task itself carries the tenant.
func asPlatform(ctx context.Context) context.Context {
	return tenant.With(ctx, tenant.Platform)
}

// errArchived is any task of an archived tenant: archiving stops its work
// (docs/TENANTS.md "Archive"), whatever asks for it.
var errArchived = errors.New("This tenant is archived, so its work does not run")

// TenantNode reports whether server id may run work of tenant t: t is not
// archived, the server is offered to t (shared, or dedicated to t) and its
// agent enforces the workload policy. The error is errArchived,
// errNoServer or errOldAgent.
func (m *Module) TenantNode(ctx context.Context, id string, t tenant.ID) error {
	var policy *int
	var mode, status *string
	var owner, bound *int64
	err := m.DB.QueryRow(asPlatform(ctx), `SELECT a.tenancy_policy,n.mode,n.tenant_id,a.for_tenant,(SELECT status FROM tenants WHERE id=$2) FROM agents a LEFT JOIN tenant_nodes n ON n.environment_id=a.id
 WHERE a.id::text=$1 AND NOT a.revoked`, id, int64(t)).Scan(&policy, &mode, &owner, &bound, &status)
	if err == nil && status != nil && *status == "archived" {
		return errArchived
	}
	if err != nil || mode == nil || bound != nil && *bound != int64(t) {
		return errNoServer
	}
	switch *mode {
	case "shared":
	case "dedicated":
		if owner == nil || *owner != int64(t) {
			return errNoServer
		}
	default:
		return errNoServer
	}
	if policy == nil || *policy < workload.Version {
		return errOldAgent
	}
	return nil
}

// tenantTask prepares and checks a task for tenant t on server id, or
// refuses it.
func (m *Module) tenantTask(ctx context.Context, id string, t tenant.ID, task agentprotocol.Task) (agentprotocol.Task, error) {
	if err := m.TenantNode(ctx, id, t); err != nil {
		return task, err
	}
	prepared, need, err := workload.Prepare(int64(t), task)
	if err != nil {
		return task, err
	}
	if len(need.Ports) > 0 {
		taken, err := m.othersPorts(asPlatform(ctx), id, int64(t))
		if err != nil {
			return task, err
		}
		if p := workload.Clash(need.Ports, taken); p != nil {
			return task, &workload.Refused{What: "host port " + strconv.Itoa(p.Port) + "/" + p.Proto + ", which is in use on this server"}
		}
	}
	// The operator's deploy policies, then the supply chain rules, come last
	// and can only refuse more.
	if m.TenantRules != nil {
		if err := m.TenantRules(ctx, id, t, prepared); err != nil {
			return task, err
		}
	}
	if m.TenantAdmit != nil {
		if prepared, err = m.TenantAdmit(ctx, id, t, prepared); err != nil {
			return task, err
		}
		if _, err = workload.Check(prepared); err != nil {
			return task, err
		}
	}
	return prepared, nil
}

// Containers lists every container on server id, running or not, with its
// name and labels, asked of its agent as the platform (the tenancy
// module's node offers read the tenant label from it).
func (m *Module) Containers(ctx context.Context, id string) ([]Container, error) {
	res, err := m.stream(asPlatform(ctx), id, agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/json?all=true"})
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var list []struct {
		ID     string `json:"Id"`
		Names  []string
		State  string
		Labels map[string]string
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&list) != nil {
		return nil, errors.New("Could not list the server's containers")
	}
	out := make([]Container, 0, len(list))
	for _, c := range list {
		name := ""
		if len(c.Names) > 0 {
			name = c.Names[0]
		}
		out = append(out, Container{ID: c.ID, Name: name, State: c.State, Labels: c.Labels})
	}
	return out, nil
}

// containerID is a full Docker container ID, the only form StopContainer
// takes.
var containerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

// StopContainer stops one container on server id, asked of its agent as the
// platform (an archived tenant's work, stopped by the tenancy module; the
// container and its data stay). The path is built from a checked ID only.
func (m *Module) StopContainer(ctx context.Context, id, container string) error {
	if !containerID.MatchString(container) {
		return errors.New("Not a container ID")
	}
	res, err := m.stream(asPlatform(ctx), id, agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/" + container + "/stop"})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	// 304: it was stopped already.
	if res.StatusCode != 204 && res.StatusCode != 304 && res.StatusCode != 200 {
		return fmt.Errorf("The server refused to stop the container (%d)", res.StatusCode)
	}
	return nil
}

// TenantDisk is the disk tenant t's containers (their writable layers) and
// volumes take on server id, from Docker's disk usage report, asked as the
// platform (the report is node-wide, so a tenant never reads it). An
// object counts for t only when its label and its name both say t's.
func (m *Module) TenantDisk(ctx context.Context, id string, t tenant.ID) (int64, error) {
	res, err := m.stream(asPlatform(ctx), id, agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/system/df?type=container&type=volume"})
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	var df struct {
		Containers []struct {
			Names  []string
			Labels map[string]string
			SizeRw int64
		}
		Volumes []struct {
			Name      string
			Labels    map[string]string
			UsageData *struct{ Size int64 }
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&df) != nil {
		return 0, errors.New("Could not read the server's disk use")
	}
	var total int64
	for _, c := range df.Containers {
		name := ""
		if len(c.Names) > 0 {
			name = c.Names[0]
		}
		if workload.OwnerOf(c.Labels[workload.Label], name) == int64(t) && c.SizeRw > 0 {
			total += c.SizeRw
		}
	}
	for _, v := range df.Volumes {
		if workload.OwnerOf(v.Labels[workload.Label], v.Name) == int64(t) && v.UsageData != nil && v.UsageData.Size > 0 {
			total += v.UsageData.Size
		}
	}
	return total, nil
}

// TenantContainers lists the containers of the request's tenant on server
// id (TN5 part three). The task runs as the tenant, so start prepares it
// (the agent's list is filtered to the tenant's label whatever was asked)
// and the agent checks it; what comes back is filtered again by ownership
// (label and name together, workload.OwnerOf). Only what the tenant may see
// is kept: no host paths, addresses, networks or the platform's labels.
// A server not offered to the tenant answers errNoServer.
func (m *Module) TenantContainers(ctx context.Context, id string) ([]TenantContainer, error) {
	t, ok := tenantWork(ctx)
	if !ok {
		return nil, errNoServer
	}
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/json?all=true"})
	if err != nil {
		if errors.Is(err, errNoServer) || errors.Is(err, errOldAgent) || errors.Is(err, errArchived) {
			return nil, err
		}
		return nil, errors.New("Could not list the server's containers")
	}
	defer res.Body.Close()
	var list []struct {
		ID      string `json:"Id"`
		Names   []string
		Image   string
		State   string
		Status  string
		Created int64
		Labels  map[string]string
		Ports   []struct {
			PrivatePort int
			PublicPort  int
			Type        string
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&list) != nil {
		return nil, errors.New("Could not list the server's containers")
	}
	prefix := "t" + strconv.FormatInt(int64(t), 10) + "-"
	out := make([]TenantContainer, 0, len(list))
	for _, c := range list {
		if len(c.Names) == 0 || workload.OwnerOf(c.Labels[workload.Label], c.Names[0]) != int64(t) {
			continue
		}
		tc := TenantContainer{ID: c.ID, Name: strings.TrimPrefix(strings.TrimPrefix(c.Names[0], "/"), prefix),
			Image: c.Image, State: c.State, Status: c.Status, Created: c.Created,
			Project: strings.TrimPrefix(c.Labels["com.docker.compose.project"], prefix), Service: c.Labels["com.docker.compose.service"],
			Ports: []TenantPort{}}
		for _, p := range c.Ports {
			tc.Ports = append(tc.Ports, TenantPort{Private: p.PrivatePort, Public: p.PublicPort, Proto: p.Type})
		}
		out = append(out, tc)
	}
	return out, nil
}

// TenantDocker sends one Docker Engine API request to server id's agent as
// the context's tenant (TN5, the tenant view's writes): start prepares and
// checks it against the workload policy before anything is queued, and the
// agent checks it again and resolves every object it names to one of the
// tenant's. It answers the agent's status and at most 16 MiB of its body.
// A platform context is refused: it has no tenant to act for.
func (m *Module) TenantDocker(ctx context.Context, id, method, path string, body []byte) (int, []byte, error) {
	if _, ok := tenantWork(ctx); !ok {
		return 0, nil, errNoServer
	}
	task := agentprotocol.Task{Kind: "docker", Method: method, Path: path}
	if len(body) > 0 {
		task.Header = http.Header{"Content-Type": []string{"application/json"}}
		task.Body = body
	}
	res, err := m.stream(ctx, id, task)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return 0, nil, errors.New("The server's agent stopped answering")
	}
	return res.StatusCode, out, nil
}

// TenantCompose runs a Compose action (validate, deploy, create, images,
// down) on an inline Compose file as the context's tenant, under the
// project Core names t<tenant>-<project>; it answers Compose's output (at
// most 1 MiB). The policy and the agent check the file as for every
// tenant task.
func (m *Module) TenantCompose(ctx context.Context, id, action, project, definition string) (string, error) {
	if _, ok := tenantWork(ctx); !ok {
		return "", errNoServer
	}
	var out limitedBuffer
	err := m.Compose(ctx, id, action, project, definition, &out)
	return out.String(), err
}

// limitedBuffer keeps the first MiB written to it. The builder is a named
// field, as an embedded one's WriteString would let io.WriteString go
// around Write and so around the limit.
type limitedBuffer struct{ buf strings.Builder }

func (b *limitedBuffer) String() string { return b.buf.String() }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := 1<<20 - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// TenantContainer is one of a tenant's containers, as the tenant sees it:
// its name and Compose project without the tenant's prefix.
type TenantContainer struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Image   string       `json:"image"`
	State   string       `json:"state"`
	Status  string       `json:"status"`
	Created int64        `json:"created"`
	Project string       `json:"project"`
	Service string       `json:"service"`
	Ports   []TenantPort `json:"ports"`
}

// TenantPort is a port a tenant's container exposes, and the host port it
// publishes (0 for none).
type TenantPort struct {
	Private int    `json:"private"`
	Public  int    `json:"public"`
	Proto   string `json:"proto"`
}

// Container is a container on a server: its ID, name, state and labels.
type Container struct {
	ID     string
	Name   string
	State  string
	Labels map[string]string
}

// othersPorts are the host ports running containers of anyone but tenant
// publish on server id, asked of its agent as the platform.
func (m *Module) othersPorts(ctx context.Context, id string, t int64) ([]workload.HostPort, error) {
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/json"})
	if err != nil {
		return nil, errors.New("Could not check the server's published ports")
	}
	defer res.Body.Close()
	var list []struct {
		Labels map[string]string
		Ports  []struct {
			PublicPort int
			Type       string
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&list) != nil {
		return nil, errors.New("Could not check the server's published ports")
	}
	own := strconv.FormatInt(t, 10)
	var out []workload.HostPort
	for _, c := range list {
		if c.Labels[workload.Label] == own {
			continue
		}
		for _, p := range c.Ports {
			if p.PublicPort > 0 {
				out = append(out, workload.HostPort{Port: p.PublicPort, Proto: p.Type})
			}
		}
	}
	return out, nil
}
