package swarm

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform"
)

// FromContainer deploys a container deployment as a Swarm service: a
// container's settings on a server (environmentId and container), or a
// container definition as the container editor saves it (deployment).
type FromContainer struct {
	EnvironmentID string                  `json:"environmentId,omitempty"`
	Container     string                  `json:"container,omitempty"`
	Deployment    *containers.CreateInput `json:"deployment,omitempty"`
	// Name defaults to the container's name.
	Name     string `json:"name"`
	Replicas *int   `json:"replicas,omitempty"`
	// Networks replace the container's network, which is usually a local
	// bridge network a service cannot join.
	Networks []ServiceNetwork `json:"networks"`
	// Preview converts without creating the service.
	Preview bool `json:"preview"`
}

// Converted is a container definition as a service, with the settings that
// could not be carried over.
type Converted struct {
	Input   ServiceInput `json:"input"`
	Skipped []string     `json:"skipped"`
	ID      string       `json:"id,omitempty"`
	// Warnings are Docker's, when the service was created.
	Warnings []string `json:"warnings"`
}

var sizeText = regexp.MustCompile(`^(\d+(?:\.\d+)?)([bkmgBKMG]?)$`)

func size(v string) (int64, bool) {
	m := sizeText.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	unit := map[string]float64{"": 1, "b": 1, "k": 1 << 10, "m": 1 << 20, "g": 1 << 30}[strings.ToLower(m[2])]
	return int64(n * unit), true
}

// convert turns a container definition into a service. Settings a service
// has no equivalent for (or that Docker would refuse) are listed, not
// silently dropped.
func convert(in containers.CreateInput) (ServiceInput, []string) {
	out := emptyServiceInput()
	out.Name, out.Image, out.Env, out.Args = in.Name, in.Image, append([]string{}, in.Env...), append([]string{}, in.Command...)
	skipped := []string{}
	for k, v := range in.Labels {
		// Compose and WeManageIt's own labels belong to the container.
		if strings.HasPrefix(k, "com.docker.compose.") {
			continue
		}
		out.ContainerLabels[k] = v
	}
	for _, p := range in.Ports {
		protocol := p.Protocol
		if protocol == "" {
			protocol = "tcp"
		}
		out.Ports = append(out.Ports, ServicePort{Target: p.Container, Published: p.Host, Protocol: protocol, Mode: "ingress"})
		if p.Bind != "" && p.Bind != "0.0.0.0" && p.Bind != "::" {
			skipped = append(skipped, "Port "+strconv.Itoa(p.Host)+" was bound to "+p.Bind+" only; the routing mesh publishes it on every node")
		}
	}
	for _, mt := range in.Mounts {
		kind := mt.Type
		if kind == "" {
			kind = "volume"
		}
		out.Mounts = append(out.Mounts, ServiceMount{Type: kind, Source: mt.Source, Target: mt.Target, ReadOnly: mt.ReadOnly})
		if kind == "bind" {
			skipped = append(skipped, "Host path "+mt.Source+" must exist on every node that runs a task")
		}
	}
	switch in.Restart {
	case "always", "unless-stopped", "":
		out.Restart.Condition = "any"
	case "no":
		out.Restart.Condition = "none"
	default:
		if strings.HasPrefix(in.Restart, "on-failure") {
			out.Restart.Condition = "on-failure"
			if _, n, ok := strings.Cut(in.Restart, ":"); ok {
				out.Restart.MaxAttempts, _ = strconv.Atoi(n)
			}
		}
	}
	switch in.Network {
	case "", "default", "bridge":
	case "host":
		out.Networks = append(out.Networks, ServiceNetwork{Target: "host"})
	default:
		out.Networks = append(out.Networks, ServiceNetwork{Target: in.Network})
	}
	pairs, err := containers.ParseRunArgs(in.Args)
	if err != nil {
		skipped = append(skipped, "Additional docker run options: "+err.Error())
	}
	for _, p := range pairs {
		name, value := p[0], p[1]
		switch name {
		case "memory":
			if n, ok := size(value); ok {
				out.Resources.MemoryLimit = n
				continue
			}
		case "memory-reservation":
			if n, ok := size(value); ok {
				out.Resources.MemoryReservation = n
				continue
			}
		case "cpus":
			if n, err := strconv.ParseFloat(value, 64); err == nil {
				out.Resources.CPULimit = n
				continue
			}
		case "pids-limit":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil && n > 0 {
				out.Resources.PidsLimit = n
				continue
			}
		case "workdir":
			out.Workdir = value
			continue
		case "user":
			out.User = value
			continue
		case "entrypoint":
			out.Command = []string{value}
			continue
		case "env", "e":
			out.Env = append(out.Env, value)
			continue
		}
		skipped = append(skipped, "--"+name+" "+value+" has no Swarm service equivalent here")
	}
	if in.Build != "" {
		skipped = append(skipped, "The image comes from a saved build; the service uses "+in.Image+" as built")
	}
	if len(in.Bindings) > 0 {
		skipped = append(skipped, "Shared values bound to environment variables are written in as their current values")
	}
	return out, skipped
}

func emptyServiceInput() ServiceInput {
	one := 1
	return ServiceInput{Mode: "replicated", Replicas: &one, Labels: map[string]string{}, ContainerLabels: map[string]string{}, Ports: []ServicePort{}, Networks: []ServiceNetwork{},
		Mounts: []ServiceMount{}, Configs: []FileReference{}, Secrets: []FileReference{}, Command: []string{}, Args: []string{}, Env: []string{},
		Placement: Placement{Constraints: []string{}, Preferences: []string{}}, Update: UpdatePolicy{Parallelism: 1, FailureAction: "pause", Order: "stop-first"},
		Rollback: UpdatePolicy{Parallelism: 1, FailureAction: "pause", Order: "stop-first"}}
}

// fromContainer deploys a container deployment as a service.
func (m *Module) fromContainer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in FromContainer
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var def containers.CreateInput
	switch {
	case in.Deployment != nil:
		def = *in.Deployment
	case in.EnvironmentID != "" && in.Container != "":
		if !uuidText.MatchString(in.EnvironmentID) || !objectRef.MatchString(in.Container) {
			platform.Error(w, 400, "Choose a server and a container")
			return
		}
		if m.ContainerDefinition == nil {
			platform.Error(w, 503, "Container definitions are unavailable")
			return
		}
		var err error
		if def, err = m.ContainerDefinition(ctx, in.EnvironmentID, in.Container); err != nil {
			var engine *containers.EngineError
			status := 409
			if errors.As(err, &engine) && engine.Status == 404 {
				status = 404
			}
			platform.Error(w, status, err.Error())
			return
		}
	default:
		platform.Error(w, 400, "Choose a server and a container, or send a container definition")
		return
	}
	svc, skipped := convert(def)
	if in.Name != "" {
		svc.Name = in.Name
	}
	if in.Replicas != nil {
		svc.Replicas = in.Replicas
	}
	if in.Networks != nil {
		svc.Networks = in.Networks
	}
	for _, n := range svc.Networks {
		if n.Target == "host" {
			skipped = append(skipped, "The container used the host network; the service joins it too, which publishes no ports through the routing mesh")
		}
	}
	if err := svc.validate(); err != nil {
		platform.Error(w, 400, "The container cannot be deployed as a service: "+err.Error())
		return
	}
	out := Converted{Input: svc, Skipped: skipped, Warnings: []string{}}
	if in.Preview {
		platform.JSON(w, 200, out)
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	id, warnings, err := m.create(ctx, c, svc, nil)
	resource := c.Swarm.ID + "/service/" + svc.Name
	if err != nil {
		platform.Audit(m.DB, r, "swarm.service.create", resource, "failure")
		var miss *missing
		if errors.As(err, &miss) {
			platform.Error(w, 400, err.Error())
			return
		}
		platform.Error(w, engineStatus(err), fmt.Sprint(err))
		return
	}
	platform.Audit(m.DB, r, "swarm.service.create", resource, "success")
	out.ID, out.Warnings = id, warnings
	platform.JSON(w, 201, out)
}
