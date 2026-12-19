package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/tenancy/workload"
)

// Tenant work (docs/TENANCY.md "Shared nodes: threat model"). A task with a
// tenant is held to the tenant workload policy here as well as in Core,
// whatever Core sent: the agent refuses a tenant task that is not signed,
// that the policy does not allow, that touches an object without the
// tenant's label, or that publishes a host port a running container of
// another tenant or of the platform publishes. List requests are filtered
// to the tenant's label again here.

// tenantConcurrent is how many tenant tasks, of all tenants together, run
// at once on this agent. They have their own slots, so tenant work never
// holds the operation slots the platform's work needs.
const tenantConcurrent = 3

// errTenantBusy refuses a tenant task while tenantConcurrent run.
var errTenantBusy = errors.New("This server is busy with other tenant work. Try again shortly.")

// tenantSlot takes one of the tenant slots, or reports false while
// tenantConcurrent tenant tasks run.
func (c *Client) tenantSlot() (release func(), ok bool) {
	select {
	case c.tenantSlots <- struct{}{}:
		return func() { <-c.tenantSlots }, true
	default:
		return nil, false
	}
}

// errNotTenant is the one answer for an object that does not exist and
// one that is not the tenant's, so a tenant learns nothing of the other.
var errNotTenant = errors.New("No such container, network or volume")

// tenantTask checks a tenant task before it runs and returns it with its
// list filters forced. A platform task (no tenant) is returned unchanged.
func (c *Client) tenantTask(ctx context.Context, task agentprotocol.Task) (agentprotocol.Task, error) {
	if task.Tenant == "" {
		return task, nil
	}
	c.mu.RLock()
	key := c.identity.TaskKey
	c.mu.RUnlock()
	// The tenant is part of the task's signature; an agent without a
	// pinned key accepts unsigned tasks, whose tenant anyone could strip.
	if key == "" {
		return task, errors.New("tenant work needs signed tasks; re-enrol the server")
	}
	task = workload.ForceFilters(task)
	need, err := workload.Check(task)
	if err != nil {
		return task, err
	}
	// Each object is resolved once, to its full ID, and the task then
	// names it by that ID, so what runs is what was checked.
	ids := map[workload.Object]string{}
	for _, o := range need.Objects {
		id, err := c.tenantOwns(ctx, need.Tenant, o)
		if err != nil {
			return task, err
		}
		ids[o] = id
	}
	if task, err = workload.Pin(task, ids); err != nil {
		return task, err
	}
	if task.Kind == workload.KindDocker && task.Method == "POST" && isContainerCreate(task.Path) {
		if task.Body, err = c.tenantImage(ctx, task.Body); err != nil {
			return task, err
		}
	}
	// Compose files: a second, independent reading of the file Core
	// validated, by WeManageIt's Compose restrictions; Compose's own
	// resolution of it is checked the same way before it runs
	// (tenantProject).
	if task.Kind == workload.KindCompose {
		if err := tenantCompose.CheckComposeProject(tenantServer, task.Project, []string{task.Definition}, map[string]string{}); err != nil {
			return task, err
		}
		if err := c.tenantProjectOwned(ctx, need.Tenant, task.Project); err != nil {
			return task, err
		}
	}
	if len(need.Ports) > 0 {
		taken, err := c.othersPorts(ctx, need.Tenant)
		if err != nil {
			return task, err
		}
		if p := workload.Clash(need.Ports, taken); p != nil {
			return task, &workload.Refused{What: "host port " + strconv.Itoa(p.Port) + "/" + p.Proto + ", which is in use on this server"}
		}
	}
	// The fence covers every tenant network before any tenant work runs
	// (tenantnet.go); a network this task creates is covered after it.
	if err := c.tenantFence(ctx); err != nil {
		return task, err
	}
	return task, nil
}

// tenantOwns checks that an existing object is tenant's, and returns its
// full ID (a volume's name). It must carry the tenant's label and have a
// name Core gave the tenant (t<tenant>-...): the label alone could come
// from an image or from a mount's volume options, the name alone from the
// platform.
func (c *Client) tenantOwns(ctx context.Context, tenant int64, o workload.Object) (string, error) {
	var v struct {
		ID     string `json:"Id"`
		Name   string
		Labels map[string]string
		Config struct{ Labels map[string]string }
	}
	switch o.Kind {
	case "container":
		if c.dockerJSON(ctx, "GET", "/containers/"+url.PathEscape(o.Ref)+"/json", nil, &v) != nil {
			return "", errNotTenant
		}
		v.Labels = v.Config.Labels
	case "network":
		if c.dockerJSON(ctx, "GET", "/networks/"+url.PathEscape(o.Ref), nil, &v) != nil {
			return "", errNotTenant
		}
	case "volume":
		if c.dockerJSON(ctx, "GET", "/volumes/"+url.PathEscape(o.Ref), nil, &v) != nil {
			return "", errNotTenant
		}
		v.ID = v.Name
	default:
		return "", errNotTenant
	}
	if v.Labels[workload.Label] != strconv.FormatInt(tenant, 10) || !workload.Owns(tenant, v.Name) || !fullID(o.Kind, v.ID) {
		return "", errNotTenant
	}
	return v.ID, nil
}

// tenantProjectOwned checks that every container Compose counts in
// project (by its project label) is the tenant's, so a Compose task of the
// tenant's never stops, removes or reuses a container the platform made
// under a name that looks like the tenant's.
func (c *Client) tenantProjectOwned(ctx context.Context, tenant int64, project string) error {
	filters, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + project}})
	var list []struct {
		Names  []string
		Labels map[string]string
	}
	if err := c.dockerJSON(ctx, "GET", "/containers/json?all=1&filters="+url.QueryEscape(string(filters)), nil, &list); err != nil {
		return errors.New("Could not check the Compose project on this server")
	}
	own := strconv.FormatInt(tenant, 10)
	for _, ct := range list {
		name := ""
		if len(ct.Names) > 0 {
			name = ct.Names[0]
		}
		if ct.Labels[workload.Label] != own || !workload.Owns(tenant, name) {
			return &workload.Refused{What: "a Compose project with containers outside the tenant"}
		}
	}
	return nil
}

// fullID reports an ID Docker returned in full: 64 hex digits for
// containers and networks, the name for volumes.
func fullID(kind, id string) bool {
	if kind == "volume" {
		return id != ""
	}
	if len(id) != 64 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// isContainerCreate reports a container create path, with or without the
// API version.
func isContainerCreate(p string) bool {
	u, err := url.Parse(p)
	return err == nil && (u.Path == "/containers/create" || strings.HasSuffix(u.Path, "/containers/create") && strings.Count(u.Path, "/") == 3)
}

// tenantImage checks the image a tenant container is created from: it
// must be on the server (Docker does not pull on create) and carry no
// reserved label, which the container would inherit. The body then names
// the image by its ID, so a later pull under the same name cannot swap in
// another image between the check and the create.
func (c *Client) tenantImage(ctx context.Context, body []byte) ([]byte, error) {
	ref := workload.ImageOf(body)
	if !imageRef.MatchString(ref) || strings.Contains(ref, "..") || strings.Contains(ref, "//") {
		return nil, &workload.Refused{What: "this image name"}
	}
	var img struct {
		ID     string `json:"Id"`
		Config struct{ Labels map[string]string }
	}
	if c.dockerJSON(ctx, "GET", "/images/"+ref+"/json", nil, &img) != nil || !strings.HasPrefix(img.ID, "sha256:") {
		return nil, errors.New("No such image on this server: pull it first")
	}
	return workload.ImageLabels(body, img.Config.Labels, img.ID)
}

// tenantCompose is what every tenant Compose file is held to again, in the
// agent, besides the workload policy: no host paths, privileges, host
// namespaces or devices. (Capabilities are left to the workload policy,
// which allows naming Docker's default set and no-new-privileges.)
var tenantCompose = environments.Security{DenyBindMounts: true, DenyPrivileged: true, DenyHostNamespaces: true, DenyDevices: true}

const tenantServer = "This server (tenant work)"

// tenantProject adds tenantCompose to the restrictions a tenant Compose
// task runs under, so Compose's resolved model of the file is checked
// before anything runs.
func tenantProject(env environments.Environment) environments.Environment {
	env.Security = env.Security.Union(tenantCompose)
	if env.Name == "" {
		env.Name = tenantServer
	}
	return env
}

// imageRef is an image reference: a name with an optional registry, tag
// and digest.
var imageRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,511}$`)

// othersPorts are the host ports running containers of anyone but tenant
// publish.
func (c *Client) othersPorts(ctx context.Context, tenant int64) ([]workload.HostPort, error) {
	var list []struct {
		Labels map[string]string
		Ports  []struct {
			PublicPort int
			Type       string
		}
	}
	if err := c.dockerJSON(ctx, "GET", "/containers/json", nil, &list); err != nil {
		return nil, errors.New("Could not check the server's published ports")
	}
	own := strconv.FormatInt(tenant, 10)
	var out []workload.HostPort
	for _, ct := range list {
		if ct.Labels[workload.Label] == own {
			continue
		}
		for _, p := range ct.Ports {
			if p.PublicPort > 0 {
				out = append(out, workload.HostPort{Port: p.PublicPort, Proto: p.Type})
			}
		}
	}
	return out, nil
}
