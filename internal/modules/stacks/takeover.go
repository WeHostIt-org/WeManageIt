package stacks

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"strings"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform"
)

// Take Over adopts a Compose project already running on a Server, started
// by hand with docker compose, by Komodo, Portainer or any other tool, as
// a Stack in place: same project name, the same Compose files where they
// are, run from the directory its containers ran from, with that
// directory's .env (or the env files Compose recorded). Nothing is moved,
// rewritten or recreated by taking over; later deploys run Compose there.

// TakeOver is what taking over a project does, or why it cannot.
type TakeOver struct {
	Project string `json:"project"`
	// Tool is the other tool its containers' labels name, if any.
	Tool string `json:"tool,omitempty"`
	// StackID is set when the project already is a Stack.
	StackID          string   `json:"stackId,omitempty"`
	Services         int      `json:"services"`
	Containers       int      `json:"containers"`
	HostFiles        []string `json:"hostFiles"`
	HostEnvFiles     []string `json:"hostEnvFiles"`
	WorkingDirectory string   `json:"workingDirectory"`
	// Ready is false when it cannot be taken over; Reason says why.
	Ready  bool   `json:"ready"`
	Reason string `json:"reason,omitempty"`
	// Warning says the other tool may still act on the project.
	Warning string `json:"warning,omitempty"`
}

// mountedDirectory maps a path inside a tool's container (Portainer keeps
// projects in its /data) to the host path it mounts there.
type mountedDirectory struct{ Destination, Source string }

func (d mountedDirectory) host(p string) (string, bool) {
	if d.Source == "" || (p != d.Destination && !strings.HasPrefix(p, d.Destination+"/")) {
		return "", false
	}
	return path.Clean(d.Source + strings.TrimPrefix(p, d.Destination)), true
}

func splitList(s string) []string {
	out := []string{}
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func cleanAbsolute(p string) bool {
	return strings.HasPrefix(p, "/") && path.Clean(p) == p && p != "/" && len(p) <= 1024 && !strings.ContainsAny(p, "\x00\r\n\\")
}

// planTakeOver works out a take over from the project's containers.
// portainer is where Portainer's /data is on the host, when it runs there;
// local is false for a Server reached over a Docker connection, whose files
// WeManageIt cannot use.
func planTakeOver(project string, rows []Container, portainer mountedDirectory, local bool) TakeOver {
	t := TakeOver{Project: project, HostFiles: []string{}, HostEnvFiles: []string{}}
	services := map[string]bool{}
	var labels map[string]string
	for _, c := range rows {
		t.Containers++
		services[c.Labels["com.docker.compose.service"]] = true
		if labels == nil || (labels["com.docker.compose.project.config_files"] == "" && c.Labels["com.docker.compose.project.config_files"] != "") {
			labels = c.Labels
		}
	}
	t.Services = len(services)
	fail := func(reason string) TakeOver { t.Ready, t.Reason = false, reason; return t }
	if t.Containers == 0 {
		return fail("The Compose project " + project + " is no longer on this Server")
	}
	t.Tool = containers.ToolOf(labels)
	if t.Tool != "" {
		t.Warning = t.Tool + " may still manage " + project + ". Stop managing it in " + t.Tool + " after taking over, or " + t.Tool + " can recreate its containers or undo changes made here."
	}
	files, dir, envs := splitList(labels["com.docker.compose.project.config_files"]), path.Clean(labels["com.docker.compose.project.working_dir"]), splitList(labels["com.docker.compose.project.environment_file"])
	if dir == "." {
		dir = ""
	}
	if len(envs) == 0 && dir != "" {
		// Compose reads the project directory's .env when given no env file.
		envs = []string{path.Join(dir, ".env")}
	}
	if t.Tool == "Portainer" {
		if portainer.Source == "" {
			return fail("Portainer keeps this project's Compose files in its own data, and Portainer does not run on this Server. Import it from Portainer (Import), or supply its definition with Import Project on the Compose Stacks page")
		}
		mapped := func(list []string) ([]string, bool) {
			out := []string{}
			for _, p := range list {
				h, ok := portainer.host(p)
				if !ok {
					return nil, false
				}
				out = append(out, h)
			}
			return out, true
		}
		var ok1, ok2, ok3 bool
		var d []string
		files, ok1 = mapped(files)
		envs, ok2 = mapped(envs)
		d, ok3 = mapped([]string{dir})
		if !ok1 || !ok2 || !ok3 {
			return fail("Its Compose files are outside Portainer's data directory; supply its definition with Import Project on the Compose Stacks page")
		}
		dir = d[0]
	}
	if len(files) == 0 {
		return fail("Its containers do not record their Compose files; supply its definition with Import Project on the Compose Stacks page")
	}
	if len(files) > 8 || len(envs) > 8 {
		return fail("It uses more than eight Compose or env files; supply its definition with Import Project on the Compose Stacks page")
	}
	for _, p := range append(append([]string{dir}, files...), envs...) {
		if !cleanAbsolute(p) {
			return fail("Its containers record files outside a clean absolute path (" + p + "); supply its definition with Import Project on the Compose Stacks page")
		}
	}
	t.HostFiles, t.HostEnvFiles, t.WorkingDirectory = files, envs, dir
	if !local {
		return fail("Taking over runs Compose with the project's files on the Server, which needs the agent or Core's local engine. Supply its definition with Import Project on the Compose Stacks page instead")
	}
	t.Ready = true
	return t
}

// configuration is the Stack a ready take over creates.
func (t TakeOver) configuration() Configuration {
	return Configuration{Source: "host", Files: []ComposeFile{}, HostFiles: t.HostFiles, HostEnvFiles: t.HostEnvFiles, WorkingDirectory: t.WorkingDirectory,
		Bindings: map[string]string{}, Arguments: map[string][]string{}, IgnoredServices: []string{}}
}

// portainerData finds where a Portainer server on this engine keeps its
// /data on the host.
func portainerData(ctx context.Context, e *containers.Engine) mountedDirectory {
	b, err := e.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil {
		return mountedDirectory{}
	}
	var rows []struct {
		Image  string
		Mounts []struct{ Source, Destination string }
	}
	if json.Unmarshal(b, &rows) != nil {
		return mountedDirectory{}
	}
	for _, r := range rows {
		if !strings.Contains(r.Image, "portainer/portainer") {
			continue
		}
		for _, mount := range r.Mounts {
			if mount.Destination == "/data" && cleanAbsolute(mount.Source) {
				return mountedDirectory{Destination: "/data", Source: mount.Source}
			}
		}
	}
	return mountedDirectory{}
}

// planFor plans taking over a project on an environment.
func (m *Module) planFor(ctx context.Context, environmentID, project string) (TakeOver, int, error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return TakeOver{}, 404, err
	}
	if env.Kind == "kubernetes" {
		return TakeOver{Project: project, HostFiles: []string{}, HostEnvFiles: []string{}, Reason: env.Name + " is a Kubernetes cluster"}, 200, nil
	}
	rows, err := m.inventory(ctx, environmentID, project)
	if err != nil {
		return TakeOver{}, 502, err
	}
	var portainer mountedDirectory
	for _, c := range rows {
		if containers.ToolOf(c.Labels) == "Portainer" {
			if e, err := containers.NewEngine(ctx, env, tls, m.Environments.AgentTransport); err == nil {
				portainer = portainerData(ctx, e)
				e.Close()
			}
			break
		}
	}
	local := strings.HasPrefix(env.Endpoint, "agent://") || strings.HasPrefix(env.Endpoint, "unix://")
	t := planTakeOver(project, rows, portainer, local)
	_ = m.DB.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id=$1 AND name=$2`, environmentID, project).Scan(&t.StackID)
	if t.StackID != "" {
		t.Ready, t.Reason, t.Warning = false, "The Compose project "+project+" already is a Stack", ""
	}
	return t, 200, nil
}

// takeOverPreview answers GET …/compose-projects/{project}/take-over.
func (m *Module) takeOverPreview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	project := r.PathValue("project")
	if !projectName.MatchString(project) {
		platform.Error(w, 400, "Invalid Compose project name")
		return
	}
	t, status, err := m.planFor(r.Context(), r.PathValue("id"), project)
	if err != nil {
		platform.Error(w, status, "Could not read the project's containers: "+err.Error())
		return
	}
	platform.JSON(w, 200, t)
}

// takeOver answers POST …/compose-projects/{project}/take-over: it saves
// the project as a Stack of its host files, in place, without running
// anything.
func (m *Module) takeOver(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	environmentID, project := r.PathValue("id"), r.PathValue("project")
	if !projectName.MatchString(project) {
		platform.Error(w, 400, "Invalid Compose project name")
		return
	}
	if platform.Locked(w, r, m.Guard, [2]string{"stack", environmentID + "/" + project}) {
		return
	}
	t, status, err := m.planFor(r.Context(), environmentID, project)
	if err != nil {
		platform.Error(w, status, "Could not read the project's containers: "+err.Error())
		return
	}
	if !t.Ready {
		platform.Error(w, 409, t.Reason)
		return
	}
	c := t.configuration()
	if err := validateConfiguration(c, ""); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	raw, _ := json.Marshal(c)
	id := platform.ID()
	var version int
	if err := m.DB.QueryRow(r.Context(), "INSERT INTO stacks(id,environment_id,name,definition,configuration,saved_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING version", id, environmentID, project, m.Vault.Seal(""), m.Vault.Seal(string(raw)), platform.CurrentUser(r).Username).Scan(&version); err != nil {
		platform.Error(w, 409, "Could not save the Stack; it may have been saved meanwhile")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "stack.take-over", id, "success", map[string]any{"project": project, "tool": t.Tool, "files": t.HostFiles, "workingDirectory": t.WorkingDirectory}))
	t.StackID, t.Ready = id, false
	platform.JSON(w, 200, map[string]any{"id": id, "version": version, "plan": t})
}
