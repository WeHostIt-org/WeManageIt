package agent

import (
	"context"
	"errors"
	"net/url"
	"strconv"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/tenancy/workload"
)

// Tenant work (docs/TENANCY.md "Shared nodes: threat model"). A task with a
// tenant is held to the tenant workload policy here as well as in Core,
// whatever Core sent: the agent refuses a tenant task that is not signed,
// that the policy does not allow, that touches an object without the
// tenant's label, or that publishes a host port a running container of
// another tenant or of the platform publishes. List requests are filtered
// to the tenant's label again here.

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
	for _, o := range need.Objects {
		if err := c.tenantOwns(ctx, need.Tenant, o); err != nil {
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
	return task, nil
}

// tenantOwns checks that an existing object carries tenant's label.
func (c *Client) tenantOwns(ctx context.Context, tenant int64, o workload.Object) error {
	var labels map[string]string
	switch o.Kind {
	case "container":
		var v struct {
			Config struct{ Labels map[string]string }
		}
		if c.dockerJSON(ctx, "GET", "/containers/"+url.PathEscape(o.Ref)+"/json", nil, &v) != nil {
			return errNotTenant
		}
		labels = v.Config.Labels
	case "network":
		var v struct{ Labels map[string]string }
		if c.dockerJSON(ctx, "GET", "/networks/"+url.PathEscape(o.Ref), nil, &v) != nil {
			return errNotTenant
		}
		labels = v.Labels
	case "volume":
		var v struct{ Labels map[string]string }
		if c.dockerJSON(ctx, "GET", "/volumes/"+url.PathEscape(o.Ref), nil, &v) != nil {
			return errNotTenant
		}
		labels = v.Labels
	default:
		return errNotTenant
	}
	if labels[workload.Label] != strconv.FormatInt(tenant, 10) {
		return errNotTenant
	}
	return nil
}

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
