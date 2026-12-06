package containers

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Manager names what owns a container that is not standalone. WeManageIt
// removes only standalone containers; the rest are removed where they are
// managed, or they come back or leave their owner inconsistent.
type Manager struct {
	// Kind is stack, compose, swarm or kubernetes.
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`
}

// Origin names another tool (Komodo, Portainer, Coolify) whose labels a
// container still carries. WeManageIt manages such a container fully; the
// warning says the other tool may still act on it while it runs.
type Origin struct {
	Tool string `json:"tool"`
	// Project is its Compose project when that is not a WeManageIt Stack
	// yet: Take Over adopts it as one.
	Project string `json:"project,omitempty"`
	Warning string `json:"warning"`
}

// portainerDir matches the directories Portainer runs Compose stacks in,
// as its containers record them (/data/compose/<stack id>).
var portainerDir = regexp.MustCompile(`^/data/compose/[0-9]+(/|$)`)

// ToolOf names the other tool a container's labels show it came from, or
// "" when none does.
func ToolOf(labels map[string]string) string {
	for k := range labels {
		if strings.HasPrefix(k, "komodo.") {
			return "Komodo"
		}
	}
	dir := labels["com.docker.compose.project.working_dir"]
	switch {
	case labels["com.docker.compose.project"] != "" && strings.Contains(dir, "/komodo/"):
		return "Komodo"
	case labels["com.docker.compose.project"] != "" && portainerDir.MatchString(dir):
		return "Portainer"
	case labels["coolify.managed"] == "true":
		return "Coolify"
	}
	return ""
}

// originOf reports the other tool a container came from, or nil when it
// came from none or its Compose project is a WeManageIt Stack: then it is
// WeManageIt's, whatever labels the other tool left.
func originOf(labels map[string]string, stacks map[string]bool) *Origin {
	tool := ToolOf(labels)
	project := labels["com.docker.compose.project"]
	if tool == "" || (project != "" && stacks[project]) {
		return nil
	}
	if labels["com.docker.swarm.service.name"] != "" || labels["io.kubernetes.pod.name"] != "" {
		return nil
	}
	o := &Origin{Tool: tool, Project: project, Warning: tool + " may still manage this container. While " + tool + " runs, it can recreate it or undo changes made here."}
	if project != "" {
		o.Warning = tool + " may still manage the Compose project " + project + ". While " + tool + " runs, it can recreate this container or undo changes made here. Take Over the project to manage it as a Stack."
	}
	return o
}

// Removal describes what removing a container does, for its confirmation.
type Removal struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Server  string `json:"server"`
	State   string `json:"state"`
	Running bool   `json:"running"`
	// StopTimeout is how long, in seconds, a graceful stop waits before the
	// container is killed.
	StopTimeout int `json:"stopTimeout"`
	// Allowed is false while container removal is off in Settings.
	Allowed   bool     `json:"allowed"`
	ManagedBy *Manager `json:"managedBy,omitempty"`
	// Origin is set for a container another tool's labels mark; removal is
	// allowed, with its warning.
	Origin  *Origin         `json:"origin,omitempty"`
	Volumes []RemovalVolume `json:"volumes"`
}

// RemovalVolume is a volume mounted in the container. Anonymous volumes are
// removed only when asked; named volumes are always kept.
type RemovalVolume struct {
	Name        string `json:"name"`
	Destination string `json:"destination"`
	Anonymous   bool   `json:"anonymous"`
}

// anonymousVolume matches the generated names of anonymous volumes.
var anonymousVolume = regexp.MustCompile(`^[a-f0-9]{64}$`)

// managedBy reports what owns a container from its labels, or nil when it
// is standalone. stacks holds the Compose project names of this Server's
// WeManageIt Stacks. Another tool's labels do not make an owner: such a
// container is managed here (originOf), and its Compose project can be
// taken over as a Stack.
func managedBy(labels map[string]string, stacks map[string]bool) *Manager {
	if pod := labels["io.kubernetes.pod.name"]; pod != "" {
		if ns := labels["io.kubernetes.pod.namespace"]; ns != "" {
			pod = ns + "/" + pod
		}
		return &Manager{Kind: "kubernetes", Name: pod, Reason: "Kubernetes pod " + pod + "; delete it through Kubernetes"}
	}
	if labels["com.docker.swarm.task.id"] != "" || labels["com.docker.swarm.service.name"] != "" || labels["com.docker.swarm.service.id"] != "" {
		service := labels["com.docker.swarm.service.name"]
		return &Manager{Kind: "swarm", Name: service, Reason: "Swarm task of service " + cmp.Or(service, "unknown") + "; scale or remove the service"}
	}
	project := labels["com.docker.compose.project"]
	if project != "" && stacks[project] {
		return &Manager{Kind: "stack", Name: project, Reason: "Managed by Stack " + project + "; remove it from the Stack"}
	}
	if project != "" && ToolOf(labels) == "" {
		return &Manager{Kind: "compose", Name: project, Reason: "Part of Compose project " + project + "; Take Over the project as a Stack, or remove it with docker compose down"}
	}
	return nil
}

func labelsOf(in *inspection) map[string]string {
	out := map[string]string{}
	for k, v := range object(in.Config["Labels"]) {
		out[k] = stringValue(v)
	}
	return out
}

// stackProjects returns the Compose project names of an environment's
// Stacks.
func (m *Module) stackProjects(ctx context.Context, environmentID string) map[string]bool {
	out := map[string]bool{}
	if m.DB == nil {
		return out
	}
	rows, err := m.DB.Query(ctx, "SELECT name FROM stacks WHERE environment_id=$1", environmentID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			out[name] = true
		}
	}
	return out
}

// removalAllowed reads the Settings switch for container removal.
func (m *Module) removalAllowed(ctx context.Context) bool {
	var allowed bool
	err := m.DB.QueryRow(ctx, "SELECT COALESCE((value->>'allowContainerRemoval')::boolean,false) FROM settings WHERE key='general'").Scan(&allowed)
	return err == nil && allowed
}

// stopTimeout is the container's stop timeout in seconds: its own, or
// Docker's default of 10. Waiting forever (-1) and long timeouts are held
// to what one request can wait.
func stopTimeout(in *inspection) int {
	t := 10
	if v, ok := in.Config["StopTimeout"].(float64); ok {
		t = int(v)
	}
	if t < 0 || t > 180 {
		t = 180
	}
	return t
}

func describeRemoval(in *inspection, server string, stacks map[string]bool) Removal {
	out := Removal{ID: in.ID, Name: strings.TrimPrefix(in.Name, "/"), Image: stringValue(in.Config["Image"]), Server: server, State: "exited", Running: in.State.Running, StopTimeout: stopTimeout(in), ManagedBy: managedBy(labelsOf(in), stacks), Origin: originOf(labelsOf(in), stacks), Volumes: []RemovalVolume{}}
	switch {
	case in.State.Paused:
		out.State = "paused"
	case in.State.Restarting:
		out.State = "restarting"
	case in.State.Running:
		out.State = "running"
	case in.State.Dead:
		out.State = "dead"
	}
	for _, mount := range in.Mounts {
		if mount.Type == "volume" && mount.Name != "" {
			out.Volumes = append(out.Volumes, RemovalVolume{Name: mount.Name, Destination: mount.Destination, Anonymous: anonymousVolume.MatchString(mount.Name)})
		}
	}
	return out
}

// removal describes what removing a container would do, and whether it is
// allowed, for the confirmation dialog.
func (m *Module) removal(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validID(w, r) {
		return
	}
	env, credentials, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	e, err := NewEngine(r.Context(), env, credentials, m.agentTransport())
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer e.Close()
	in, err := inspectContainer(r.Context(), e, r.PathValue("container"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := describeRemoval(in, env.Name, m.stackProjects(r.Context(), env.ID))
	out.Allowed = m.removalAllowed(r.Context())
	platform.JSON(w, 200, out)
}

// removeOptions are the choices of a removal: force stops a running
// container first, volumes also removes its anonymous volumes.
type removeOptions struct {
	Force, Volumes bool
}

func boolQuery(r *http.Request, key string) (bool, error) {
	switch r.URL.Query().Get(key) {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	}
	return false, fmt.Errorf("%s must be true or false", key)
}

// removeContainer removes a standalone container. A running container is
// removed only with force: it gets its stop signal, up to its stop timeout
// to exit, and is killed when it has not. It reports whether the container
// stopped by itself.
func removeContainer(ctx context.Context, e *Engine, in *inspection, opt removeOptions, poll time.Duration) (graceful bool, err error) {
	id := in.ID
	running := in.State.Running || in.State.Paused || in.State.Restarting
	if running && !opt.Force {
		return false, errRunning
	}
	if running {
		if in.State.Paused {
			if _, err = e.Call(ctx, "POST", "/containers/"+id+"/unpause", nil); err != nil {
				return false, err
			}
		}
		signal := stringValue(in.Config["StopSignal"])
		if !signalPattern.MatchString(signal) {
			signal = "SIGTERM"
		}
		// A stop request would hold the connection for the whole timeout,
		// longer than the engine client waits; signal and watch instead.
		if _, err = e.Call(ctx, "POST", "/containers/"+id+"/kill?signal="+signal, nil); err != nil && !strings.Contains(err.Error(), "is not running") {
			return false, err
		}
		deadline := time.Now().Add(time.Duration(stopTimeout(in)) * time.Second)
		for {
			now, err := inspectContainer(ctx, e, id)
			if err != nil || !now.State.Running {
				graceful = err == nil
				break
			}
			if time.Now().After(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(poll):
			}
		}
	}
	// force=true kills a container that ignored its stop signal.
	_, err = e.Call(ctx, "DELETE", fmt.Sprintf("/containers/%s?force=%t&v=%t", id, running, opt.Volumes), nil)
	return graceful, err
}

// remove removes the request's container when it is standalone and not
// deployed only from Git, and records the choices in the audit trail.
func (m *Module) remove(w http.ResponseWriter, r *http.Request, e *Engine, environmentID, server string, opt removeOptions) {
	id := r.PathValue("container")
	in, err := inspectContainer(r.Context(), e, id)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	about := describeRemoval(in, server, m.stackProjects(r.Context(), environmentID))
	details := map[string]any{"name": about.Name, "image": about.Image, "force": opt.Force, "volumes": opt.Volumes}
	audit := func(outcome string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "container.remove", id, outcome, details))
	}
	if about.Origin != nil {
		details["origin"] = about.Origin.Tool
	}
	if about.ManagedBy != nil {
		details["managedBy"] = about.ManagedBy.Reason
		audit("refused")
		platform.Error(w, 409, about.ManagedBy.Reason)
		return
	}
	if m.Guard != nil && platform.Locked(w, r, m.Guard, gitKeys(environmentID, in)...) {
		return
	}
	graceful, err := removeContainer(r.Context(), e, in, opt, 500*time.Millisecond)
	if err == errRunning {
		audit("refused")
		platform.Error(w, 409, err.Error())
		return
	}
	if about.Running {
		details["stoppedGracefully"] = graceful
	}
	if err != nil {
		audit("failed")
		platform.Error(w, 502, err.Error())
		return
	}
	audit("success")
	platform.JSON(w, 200, map[string]any{"ok": true, "stoppedGracefully": graceful})
}

type removalError struct{ message string }

func (e *removalError) Error() string { return e.message }

var errRunning = &removalError{"This container is running; choose Stop and Remove to stop it first"}

// annotateManagers adds ManagedBy to the rows of containers that are not
// standalone, so lists can explain why they cannot be removed, and Origin
// to those another tool's labels mark, so lists can offer Take Over.
func (m *Module) annotateManagers(ctx context.Context, environmentID string, rows []map[string]any) {
	stacks := m.stackProjects(ctx, environmentID)
	for _, row := range rows {
		labels := map[string]string{}
		for k, v := range object(row["Labels"]) {
			labels[k] = stringValue(v)
		}
		if manager := managedBy(labels, stacks); manager != nil {
			row["ManagedBy"] = manager
		}
		if origin := originOf(labels, stacks); origin != nil {
			row["Origin"] = origin
		}
	}
}
