package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/tenancy/workload"
)

// drillSandbox answers a DrillSandboxTask: a recovery drill's internal
// network and sandbox container on this Docker host. It never pulls an
// image, never mounts anything of the host and removes only what carries
// the drill's label.
func (c *Client) drillSandbox(ctx context.Context, task agentprotocol.Task) agentprotocol.DrillSandboxResult {
	var in agentprotocol.DrillSandboxRequest
	if len(task.Body) == 0 || len(task.Body) > 16<<10 || json.Unmarshal(task.Body, &in) != nil {
		return agentprotocol.DrillSandboxResult{State: "error", Message: "Invalid request", Networks: []string{}}
	}
	name := agentprotocol.DrillSandboxName(in.Run)
	out := agentprotocol.DrillSandboxResult{Name: name, Networks: []string{}}
	if name == "" {
		out.State, out.Message = "error", "Invalid drill"
		return out
	}
	if c.docker == nil {
		out.State, out.Message = "unavailable", "Docker is not available to this agent"
		return out
	}
	var err error
	switch in.Op {
	case agentprotocol.DrillSandboxCreate:
		err = c.drillSandboxCreate(ctx, in, name)
	case agentprotocol.DrillSandboxRemove:
		err = c.drillSandboxRemove(ctx, in.Run, name)
	case agentprotocol.DrillSandboxInspect:
	default:
		err = errors.New("Unknown sandbox operation")
	}
	if err != nil {
		out.State, out.Message = "error", err.Error()
		return out
	}
	return c.drillSandboxInspect(ctx, in.Run, name, out)
}

// ours reports whether the object called name carries the drill's label.
// A tenant's object never does (workload.LabelsUntrusted): its labels may
// say anything, and the agent removes what it takes as the drill's.
func ours(labels map[string]string, name, run string) bool {
	return !workload.LabelsUntrusted(labels, name) && labels[agentprotocol.DrillLabel] == run
}

func (c *Client) drillSandboxCreate(ctx context.Context, in agentprotocol.DrillSandboxRequest, name string) error {
	if len(in.Image) > 300 || !agentprotocol.DrillImage.MatchString(in.Image) {
		return errors.New("Invalid sandbox image")
	}
	// The image must already be on the host: a drill never pulls.
	if err := c.dockerJSON(ctx, "GET", "/images/"+in.Image+"/json", nil, nil); err != nil {
		if notFound(err) {
			return errors.New("The sandbox image " + in.Image + " is not on this host; pull it there first, as a drill never pulls images")
		}
		return err
	}
	labels := map[string]string{agentprotocol.DrillLabel: in.Run}
	var net struct {
		Internal bool
		Labels   map[string]string
	}
	switch err := c.dockerJSON(ctx, "GET", "/networks/"+name, nil, &net); {
	case notFound(err):
		if err := c.dockerJSON(ctx, "POST", "/networks/create", map[string]any{"Name": name, "Driver": "bridge", "Internal": true, "CheckDuplicate": true, "Labels": labels}, nil); err != nil {
			return errors.New("Could not create the drill's internal network: " + err.Error())
		}
	case err != nil:
		return err
	case !ours(net.Labels, name, in.Run) || !net.Internal:
		return errors.New("A network named " + name + " exists and is not this drill's internal network")
	}
	var ctr struct {
		Config struct{ Labels map[string]string }
	}
	switch err := c.dockerJSON(ctx, "GET", "/containers/"+name+"/json", nil, &ctr); {
	case notFound(err):
		body := map[string]any{
			"Image": in.Image,
			// The image's own entrypoint does not run, and nothing runs as
			// root.
			"Entrypoint": []string{},
			"Cmd":        []string{"sleep", "infinity"},
			"User":       "65534:65534",
			"Labels":     labels,
			"HostConfig": map[string]any{
				"NetworkMode":    name,
				"ReadonlyRootfs": true,
				"CapDrop":        []string{"ALL"},
				"SecurityOpt":    []string{"no-new-privileges"},
				"Memory":         256 << 20,
				"PidsLimit":      64,
				"RestartPolicy":  map[string]any{"Name": "no"},
			},
		}
		if err := c.dockerJSON(ctx, "POST", "/containers/create?name="+url.QueryEscape(name), body, nil); err != nil {
			return errors.New("Could not create the drill's sandbox container: " + err.Error())
		}
	case err != nil:
		return err
	case !ours(ctr.Config.Labels, name, in.Run):
		return errors.New("A container named " + name + " exists and is not this drill's sandbox")
	}
	if err := c.dockerJSON(ctx, "POST", "/containers/"+name+"/start", nil, nil); err != nil && !isNotModified(err) {
		return errors.New("Could not start the drill's sandbox container: " + err.Error())
	}
	return nil
}

func (c *Client) drillSandboxRemove(ctx context.Context, run, name string) error {
	var ctr struct {
		Config struct{ Labels map[string]string }
	}
	switch err := c.dockerJSON(ctx, "GET", "/containers/"+name+"/json", nil, &ctr); {
	case notFound(err):
	case err != nil:
		return err
	case !ours(ctr.Config.Labels, name, run):
		return errors.New("The container named " + name + " is not this drill's sandbox; it was left alone")
	default:
		if err := c.dockerJSON(ctx, "DELETE", "/containers/"+name+"?force=true", nil, nil); err != nil && !notFound(err) {
			return errors.New("Could not remove the drill's sandbox container: " + err.Error())
		}
	}
	var net struct{ Labels map[string]string }
	switch err := c.dockerJSON(ctx, "GET", "/networks/"+name, nil, &net); {
	case notFound(err):
	case err != nil:
		return err
	case !ours(net.Labels, name, run):
		return errors.New("The network named " + name + " is not this drill's; it was left alone")
	default:
		if err := c.dockerJSON(ctx, "DELETE", "/networks/"+name, nil, nil); err != nil && !notFound(err) {
			return errors.New("Could not remove the drill's internal network: " + err.Error())
		}
	}
	return nil
}

// drillSandboxInspect reads what is there: only what carries the drill's
// label counts.
func (c *Client) drillSandboxInspect(ctx context.Context, run, name string, out agentprotocol.DrillSandboxResult) agentprotocol.DrillSandboxResult {
	out.State = "ok"
	var net struct {
		Internal bool
		Labels   map[string]string
	}
	netGone, ctrGone := false, false
	switch err := c.dockerJSON(ctx, "GET", "/networks/"+name, nil, &net); {
	case notFound(err):
		netGone = true
	case err != nil:
		out.State, out.Message = "error", err.Error()
		return out
	default:
		out.Internal = net.Internal && ours(net.Labels, name, run)
	}
	var ctr struct {
		State           struct{ Running bool }
		Config          struct{ Labels map[string]string }
		NetworkSettings struct{ Networks map[string]json.RawMessage }
	}
	switch err := c.dockerJSON(ctx, "GET", "/containers/"+name+"/json", nil, &ctr); {
	case notFound(err):
		ctrGone = true
	case err != nil:
		out.State, out.Message = "error", err.Error()
		return out
	case ours(ctr.Config.Labels, name, run):
		out.Running = ctr.State.Running
		for n := range ctr.NetworkSettings.Networks {
			out.Networks = append(out.Networks, n)
		}
		slices.Sort(out.Networks)
	}
	out.Gone = netGone && ctrGone
	return out
}
