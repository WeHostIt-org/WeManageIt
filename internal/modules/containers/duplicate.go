package containers

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// DuplicateInput creates a copy of a container under a new name.
type DuplicateInput struct {
	Name string `json:"name"`
	// KeepPorts keeps the published host ports, which must then be free;
	// otherwise the copy publishes none.
	KeepPorts bool `json:"keepPorts"`
	Start     bool `json:"start"`
}

var containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

// duplicateConfig copies a container's full configuration (everything
// docker run could set, including settings the editor does not show) for a
// new container. Named volumes and bind mounts are shared with the original;
// anonymous volumes start empty. The copy leaves its Compose project, gets
// its own hostname and, unless keepPorts, publishes no host ports.
func duplicateConfig(old *inspection, keepPorts bool) map[string]any {
	b, _ := json.Marshal(old.Config)
	var cfg map[string]any
	_ = json.Unmarshal(b, &cfg)
	b, _ = json.Marshal(old.HostConfig)
	var host map[string]any
	_ = json.Unmarshal(b, &host)
	if host == nil {
		host = map[string]any{}
	}
	cfg["HostConfig"] = host
	if hostname := stringValue(cfg["Hostname"]); hostname == old.ID || (len(old.ID) >= 12 && hostname == old.ID[:12]) {
		delete(cfg, "Hostname")
	}
	delete(cfg, "MacAddress")
	labels := map[string]any{}
	for k, v := range object(cfg["Labels"]) {
		if !strings.HasPrefix(k, "com.docker.compose.") {
			labels[k] = v
		}
	}
	cfg["Labels"] = labels
	if !keepPorts {
		delete(host, "PortBindings")
		host["PublishAllPorts"] = false
	}
	oldName := strings.TrimPrefix(old.Name, "/")
	endpoints := map[string]any{}
	for name, network := range old.NetworkSettings.Networks {
		endpoint := map[string]any{}
		// Addresses are assigned anew; a fixed IP would clash.
		for _, key := range []string{"Links", "DriverOpts"} {
			if network[key] != nil {
				endpoint[key] = network[key]
			}
		}
		aliases := []string{}
		for _, alias := range stringsValue(network["Aliases"]) {
			if alias != old.ID && (len(old.ID) < 12 || alias != old.ID[:12]) && alias != oldName {
				aliases = append(aliases, alias)
			}
		}
		if len(aliases) > 0 {
			endpoint["Aliases"] = aliases
		}
		endpoints[name] = endpoint
	}
	cfg["NetworkingConfig"] = map[string]any{"EndpointsConfig": endpoints}
	return cfg
}

// duplicate queues the creation of a copy of a container.
func (m *Module) duplicate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validID(w, r) {
		return
	}
	var in DuplicateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !containerName.MatchString(in.Name) {
		platform.Error(w, 400, "Use a container name with letters, numbers, dots, underscores or hyphens")
		return
	}
	env, tls, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	if platform.Locked(w, r, m.Guard, [2]string{"deployment", env.ID + "/" + in.Name}) {
		return
	}
	unlock, ok := m.tryMutation(env.Endpoint)
	if !ok {
		platform.Error(w, 409, "A container operation is in progress on this engine")
		return
	}
	defer unlock()
	e, err := NewEngine(r.Context(), env, tls, m.agentTransport())
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer e.Close()
	old, err := m.inspectBound(r.Context(), e, env.ID, r.PathValue("container"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if strings.TrimPrefix(old.Name, "/") == in.Name {
		platform.Error(w, 400, "Choose a new name for the copy")
		return
	}
	// The copy gets the same secrets in another place.
	if old.unconfirmed() != nil {
		platform.Error(w, 409, ErrUnconfirmed.Error())
		return
	}
	config := duplicateConfig(old, in.KeepPorts)
	if err := workspaces.NewBindings(r.Context(), m.DB, nil, old.bound, sharedvalues.Place{Server: env.ID, Container: in.Name, Content: sharedvalues.Print(revision(old), in)}); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if err := env.Security.CheckContainer(env.Name, config); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	payload := containerExecution{Input: CreateInput{Name: in.Name, Image: stringValue(old.Config["Image"]), Start: in.Start, Bindings: old.bound}, Environment: env, TLS: tls, Config: config}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "container.create", containerResource(env.Endpoint), in.Name+" · copy of "+strings.TrimPrefix(old.Name, "/")+" · "+env.Name, payload)
	jobs.Accepted(w, j, err)
}
