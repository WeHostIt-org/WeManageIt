// Package moves moves a Compose stack, a Git deployment or a standalone
// container from one Docker environment to another, with its data.
//
// A move stops the workload on the source, creates it on the destination
// without starting it, copies the contents of its volumes and directory
// bind mounts into the new containers through Docker's archive API, then
// starts it there and checks that it runs. The saved stack or deployment
// keeps its ID, so Procedures, schedules, Alerters and update policies
// follow it. The source's containers are removed (or kept stopped) and its
// volumes are kept. A failure before the switch is complete rolls back.
package moves

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Jobs         *jobs.Module
	Environments *environments.Module
	// Upload sends a Docker request with a file body to an agent-managed
	// server (agents.Module.Upload).
	Upload func(ctx context.Context, agent, method, path, contentType, file string) (*http.Response, error)
	// Pull pulls an image with registry credentials (containers.Module.Pull).
	Pull func(ctx context.Context, environmentID, image string, out io.Writer) error
	// Check asks the deployment gates about an image that is on a Server and
	// returns the ID of the content they checked, if they hold to it
	// (containers.Module.Check).
	Check func(ctx context.Context, environmentID, container, image string, out io.Writer) (string, error)
	// Rules checks a container before it is created on the destination
	// (deploy policies).
	Rules func(ctx context.Context, env environments.Environment, name string, config map[string]any, out io.Writer) error
	// Ready refuses to move a workload whose service is held back
	// (docs/READINESS.md); kind and id are its key in the inventory.
	Ready func(ctx context.Context, kind, id string) error
	// StackCompose runs a Compose action for a saved stack and GitCompose
	// for a Git deployment, inside the move's execution.
	StackCompose func(ctx context.Context, id, action string, out io.Writer) error
	GitCompose   func(ctx context.Context, id, action string, out io.Writer) error
	// Bound are the shared values and references a container gets.
	Bound func(ctx context.Context, environmentID, container string) (map[string]string, error)
	// Record notes them for the container made at the destination.
	Record func(ctx context.Context, environmentID, id, name string, bindings map[string]string) error
	// StackConsumer is a Stack as what gets its secrets once it is on another
	// Server.
	StackConsumer func(ctx context.Context, id, environmentID string) (sharedvalues.Consumer, error)
	// Guard refuses moving workloads managed only from Git automation.
	Guard platform.Guard
	// Wait is how long a moved workload has to run and become healthy.
	Wait time.Duration
}

// Request names what to move and where. Kind is stack (ID is the saved
// stack), git (ID is the Git repository that deploys it) or container
// (EnvironmentID and Container name it).
type Request struct {
	Kind          string `json:"kind"`
	ID            string `json:"id,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
	Container     string `json:"container,omitempty"`
	Destination   string `json:"destination"`
	// RemoveSource removes the source's containers after a successful
	// move; otherwise they are kept stopped with restarts turned off.
	// Volumes on the source are always kept.
	RemoveSource bool `json:"removeSource"`
}

type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Plan is what a move would do, checked against both environments now.
type Plan struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Source      Ref    `json:"source"`
	Destination Ref    `json:"destination"`
	// Deployed is false when nothing runs on the source; only the saved
	// definition moves then.
	Deployed       bool            `json:"deployed"`
	Containers     []PlanContainer `json:"containers"`
	Volumes        []PlanVolume    `json:"volumes"`
	Binds          []PlanBind      `json:"binds"`
	Networks       []PlanNetwork   `json:"networks"`
	Ports          []string        `json:"ports"`
	Warnings       []string        `json:"warnings"`
	Blockers       []string        `json:"blockers"`
	containers     []containerState
	destinationURL string
}

type PlanContainer struct {
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
	Image   string `json:"image"`
	State   string `json:"state"`
}

type PlanVolume struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Target string `json:"target"`
	Copy   bool   `json:"copy"`
	Reason string `json:"reason,omitempty"`
}

type PlanBind struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Copy   bool   `json:"copy"`
	Reason string `json:"reason,omitempty"`
}

type PlanNetwork struct {
	Name string `json:"name"`
	// Action is create (on the destination), exists, or compose (the stack
	// creates it).
	Action string `json:"action"`
}

// inspection is the part of a container inspection a move uses.
type inspection struct {
	ID     string `json:"Id"`
	Name   string
	Config struct {
		Image       string
		Labels      map[string]string
		Healthcheck *struct{ Test []string }
	}
	HostConfig      map[string]any
	NetworkSettings struct {
		Networks map[string]map[string]any
	}
	Mounts []struct {
		Type, Name, Source, Destination, Driver string
		RW                                      bool
	}
	State struct {
		Status  string
		Running bool
		Health  *struct{ Status string }
	}
}

type containerState struct {
	in      inspection
	raw     map[string]any
	service string
	number  string
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("workload.move", m.execute)
	mux.HandleFunc("POST /api/moves/plan", m.planHandler)
	mux.HandleFunc("POST /api/moves", m.start)
}

func (m *Module) engine(ctx context.Context, id string) (*containers.Engine, environments.Environment, error) {
	env, tls, err := m.Environments.Get(ctx, id)
	if err != nil {
		return nil, env, errors.New("Environment unavailable")
	}
	if env.Kind == "kubernetes" {
		return nil, env, errors.New(env.Name + " is a Kubernetes cluster")
	}
	e, err := containers.NewEngine(ctx, env, tls, m.Environments.AgentTransport)
	if err != nil {
		return nil, env, err
	}
	// Archives of large volumes outlast the usual request timeout; the
	// execution's context bounds them instead.
	e.HTTP.Timeout = 0
	return e, env, nil
}

func call(ctx context.Context, e *containers.Engine, method, p string, body, out any) error {
	b, err := e.Call(ctx, method, p, body)
	if err != nil {
		return err
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// list returns the containers of a Compose project, or the one named.
func list(ctx context.Context, e *containers.Engine, project, name string) ([]containerState, error) {
	filter := map[string][]string{}
	if project != "" {
		filter["label"] = []string{"com.docker.compose.project=" + project}
	} else {
		filter["name"] = []string{"^/" + name + "$"}
	}
	f, _ := json.Marshal(filter)
	var rows []struct{ Id string }
	if err := call(ctx, e, "GET", "/containers/json?all=true&filters="+url.QueryEscape(string(f)), nil, &rows); err != nil {
		return nil, err
	}
	out := []containerState{}
	for _, row := range rows {
		b, err := e.Call(ctx, "GET", "/containers/"+row.Id+"/json", nil)
		if err != nil {
			return nil, err
		}
		var c containerState
		if err = json.Unmarshal(b, &c.in); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(b, &c.raw)
		if project == "" && strings.TrimPrefix(c.in.Name, "/") != name {
			continue
		}
		if project != "" && strings.EqualFold(c.in.Config.Labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		c.service = c.in.Config.Labels["com.docker.compose.service"]
		c.number = c.in.Config.Labels["com.docker.compose.container-number"]
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].in.Name < out[j].in.Name })
	return out, nil
}

// systemPath reports host paths a move never copies: sockets, devices,
// system directories and Docker's own data.
func systemPath(p string) bool {
	p = path.Clean(p)
	if strings.HasSuffix(p, ".sock") || p == "/" {
		return true
	}
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/etc", "/usr", "/lib", "/lib64", "/bin", "/sbin", "/boot", "/var/lib/docker", "/var/log", "/tmp"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

// pathStat reads whether a container path is a directory, from Docker's
// archive HEAD response.
func pathStat(ctx context.Context, e *containers.Engine, id, p string) (dir bool, err error) {
	req, err := http.NewRequestWithContext(ctx, "HEAD", e.Base+e.Prefix+"/containers/"+id+"/archive?path="+url.QueryEscape(p), nil)
	if err != nil {
		return false, err
	}
	res, err := e.HTTP.Do(req)
	if err != nil {
		return false, err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return false, fmt.Errorf("Docker answered %d", res.StatusCode)
	}
	var stat struct {
		Mode uint32 `json:"mode"`
	}
	raw := res.Header.Get("X-Docker-Container-Path-Stat")
	if decoded, err := decodeBase64(raw); err == nil {
		_ = json.Unmarshal(decoded, &stat)
	}
	return stat.Mode&(1<<31) != 0, nil
}

type source struct {
	kind, id, name, project, env string
	hostFiles                    []string
	// scripted is a Stack with Stack commands (stacks.StackCommand), which
	// run programs on the Server they are on.
	scripted bool
	bindings map[string]string
	// print stands for what runs with them, for an approval.
	print string
}

func (m *Module) source(ctx context.Context, in Request) (source, error) {
	s := source{kind: in.Kind, id: in.ID}
	switch in.Kind {
	case "stack":
		var sealed, definition string
		if err := m.DB.QueryRow(ctx, `SELECT name,environment_id::text,configuration,definition FROM stacks WHERE id::text=$1`, in.ID).Scan(&s.name, &s.env, &sealed, &definition); err != nil {
			return s, errors.New("Stack not found")
		}
		// Sealed as they are, they change when the Stack is saved.
		s.print = sharedvalues.Print(definition, sealed)
		s.project = s.name
		if sealed != "" {
			if raw, err := m.Vault.Open(sealed); err == nil {
				var c stacks.Configuration
				if json.Unmarshal([]byte(raw), &c) == nil {
					s.bindings = c.References()
					if c.Source == "host" {
						s.hostFiles = c.HostFiles
						s.scripted = c.HasScripts()
					}
				}
			}
		}
	case "git":
		var env *string
		if err := m.DB.QueryRow(ctx, `SELECT name,environment_id::text,project FROM git_repositories WHERE id::text=$1`, in.ID).Scan(&s.name, &env, &s.project); err != nil {
			return s, errors.New("Repository not found")
		}
		if env == nil || s.project == "" {
			return s, errors.New("This repository does not deploy to an environment")
		}
		s.env = *env
	case "container":
		if in.EnvironmentID == "" || in.Container == "" {
			return s, errors.New("Name the container and its environment")
		}
		s.env, s.name = in.EnvironmentID, in.Container
		if m.Bound != nil {
			var err error
			if s.bindings, err = m.Bound(ctx, s.env, s.name); err != nil {
				return s, errors.New("Could not read which secrets the container uses")
			}
			s.print = sharedvalues.Print(s.bindings)
		}
	default:
		return s, errors.New("Move a stack, a Git deployment or a container")
	}
	return s, nil
}

// plan checks a move against both environments.
func (m *Module) plan(ctx context.Context, in Request) (Plan, source, *containers.Engine, *containers.Engine, error) {
	p := Plan{Kind: in.Kind, Containers: []PlanContainer{}, Volumes: []PlanVolume{}, Binds: []PlanBind{}, Networks: []PlanNetwork{}, Ports: []string{}, Warnings: []string{}, Blockers: []string{}}
	s, err := m.source(ctx, in)
	if err != nil {
		return p, s, nil, nil, err
	}
	p.Name = s.name
	if in.Destination == s.env {
		return p, s, nil, nil, errors.New("Choose a different environment to move to")
	}
	block := func(format string, args ...any) { p.Blockers = append(p.Blockers, fmt.Sprintf(format, args...)) }
	warn := func(format string, args ...any) { p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...)) }
	src, srcEnv, err := m.engine(ctx, s.env)
	p.Source = Ref{ID: s.env, Name: srcEnv.Name}
	if err != nil {
		block("The source %s is unreachable: %v", srcEnv.Name, err)
	}
	dst, dstEnv, dstErr := m.engine(ctx, in.Destination)
	p.Destination = Ref{ID: in.Destination, Name: dstEnv.Name}
	if dstErr != nil {
		block("The destination is unreachable: %v", dstErr)
	}
	if src == nil || dst == nil {
		return p, s, src, dst, nil
	}
	keys := [][2]string{}
	switch s.kind {
	case "stack", "git":
		keys = append(keys, [2]string{"stack", s.env + "/" + s.project})
	case "container":
		keys = append(keys, [2]string{"deployment", s.env + "/" + s.name})
	}
	if m.Guard != nil {
		for _, k := range keys {
			owner, err := m.Guard(ctx, k[0], k[1])
			if err != nil {
				block("Could not check Git-only locks")
			} else if owner != "" {
				block("%s", owner)
			}
		}
	}
	project, name := s.project, ""
	if s.kind == "container" {
		project, name = "", s.name
	}
	states, err := list(ctx, src, project, name)
	if err != nil {
		block("Could not read the source: %v", err)
		return p, s, src, dst, nil
	}
	if s.kind == "container" && len(states) == 0 {
		return p, s, src, dst, errors.New("Container not found on " + srcEnv.Name)
	}
	p.Deployed = len(states) > 0
	p.containers = states
	if s.kind != "container" && !p.Deployed {
		warn("Nothing of %s runs on %s; only its definition moves, and it is not deployed on %s", s.name, srcEnv.Name, dstEnv.Name)
	}
	// What already exists on the destination.
	existing, err := list(ctx, dst, project, name)
	if err != nil {
		block("Could not read the destination: %v", err)
	} else if len(existing) > 0 {
		if project != "" {
			block("The Compose project %s already has containers on %s", project, dstEnv.Name)
		} else {
			block("A container named %s already exists on %s", name, dstEnv.Name)
		}
	}
	switch s.kind {
	case "stack":
		var taken bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stacks WHERE environment_id::text=$1 AND name=$2)`, in.Destination, s.name).Scan(&taken)
		if taken {
			block("%s already has a stack named %s", dstEnv.Name, s.name)
		}
		if len(s.hostFiles) > 0 {
			warn("This stack reads %s from the server's disk: copy those files to the same paths on %s first", strings.Join(s.hostFiles, ", "), dstEnv.Name)
			if !strings.HasPrefix(dstEnv.Endpoint, "agent://") && !strings.HasPrefix(dstEnv.Endpoint, "unix://") {
				block("Host-file stacks need an agent-managed destination or the local Docker socket")
			}
		}
	case "git":
		var taken bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM git_repositories WHERE environment_id::text=$1 AND project=$2 AND id::text<>$3)`, in.Destination, s.project, s.id).Scan(&taken)
		if taken {
			block("Another repository already deploys %s on %s", s.project, dstEnv.Name)
		}
	}
	var dstRows []struct {
		Names []string
		State string
		Ports []struct {
			IP         string
			PublicPort int
			Type       string
		}
	}
	_ = call(ctx, dst, "GET", "/containers/json?all=true", nil, &dstRows)
	used := map[string]string{}
	for _, r := range dstRows {
		for _, port := range r.Ports {
			if port.PublicPort > 0 && r.State == "running" {
				used[fmt.Sprintf("%d/%s", port.PublicPort, port.Type)] = strings.TrimPrefix(strings.Join(r.Names, ","), "/")
			}
		}
	}
	volumes := map[string]bool{}
	binds := map[string]bool{}
	networks := map[string]bool{}
	for _, c := range states {
		cname := strings.TrimPrefix(c.in.Name, "/")
		p.Containers = append(p.Containers, PlanContainer{Name: cname, Service: c.service, Image: c.in.Config.Image, State: c.in.State.Status})
		if s.kind == "container" {
			if proj := c.in.Config.Labels["com.docker.compose.project"]; proj != "" {
				block("%s belongs to the Compose project %s: move that stack instead", cname, proj)
			}
			if c.raw != nil {
				if auto, _ := c.in.HostConfig["AutoRemove"].(bool); auto {
					block("%s removes itself when it stops, so it cannot be moved", cname)
				}
			}
		}
		if mode, _ := c.in.HostConfig["NetworkMode"].(string); mode == "host" {
			warn("%s uses host networking: its ports open directly on %s", cname, dstEnv.Name)
		} else if strings.HasPrefix(mode, "container:") {
			block("%s shares another container's network (%s), which a move cannot recreate", cname, mode)
		}
		if devices, _ := c.in.HostConfig["Devices"].([]any); len(devices) > 0 {
			warn("%s uses host devices; they must exist on %s", cname, dstEnv.Name)
		}
		if bindings, ok := c.in.HostConfig["PortBindings"].(map[string]any); ok {
			for key, v := range bindings {
				list, _ := v.([]any)
				for _, b := range list {
					hb, _ := b.(map[string]any)
					hostPort, _ := hb["HostPort"].(string)
					if hostPort == "" {
						continue
					}
					_, proto, _ := strings.Cut(key, "/")
					label := hostPort + "/" + proto
					if !contains(p.Ports, label) {
						p.Ports = append(p.Ports, label)
					}
					if other := used[label]; other != "" {
						block("Port %s is already used by %s on %s", label, other, dstEnv.Name)
					}
				}
			}
		}
		for netName, endpoint := range c.in.NetworkSettings.Networks {
			if networks[netName] || netName == "bridge" || netName == "host" || netName == "none" {
				continue
			}
			networks[netName] = true
			if ipam, _ := endpoint["IPAMConfig"].(map[string]any); len(ipam) > 0 {
				warn("%s has a fixed address on %s; it must be free on %s", cname, netName, dstEnv.Name)
			}
			var info struct {
				Labels map[string]string
			}
			_ = call(ctx, src, "GET", "/networks/"+url.PathEscape(netName), nil, &info)
			action := "create"
			if s.kind != "container" && info.Labels["com.docker.compose.project"] == s.project {
				action = "compose"
			} else if call(ctx, dst, "GET", "/networks/"+url.PathEscape(netName), nil, nil) == nil {
				action = "exists"
			}
			p.Networks = append(p.Networks, PlanNetwork{Name: netName, Action: action})
		}
		for _, mnt := range c.in.Mounts {
			switch mnt.Type {
			case "volume":
				if volumes[mnt.Name] {
					continue
				}
				volumes[mnt.Name] = true
				var v struct {
					Driver  string
					Options map[string]string
					Labels  map[string]string
				}
				_ = call(ctx, src, "GET", "/volumes/"+url.PathEscape(mnt.Name), nil, &v)
				pv := PlanVolume{Name: mnt.Name, Driver: v.Driver, Target: mnt.Destination, Copy: true}
				if v.Driver != "" && v.Driver != "local" {
					pv.Copy, pv.Reason = false, "the "+v.Driver+" driver keeps data outside the server; it must be available on "+dstEnv.Name
				} else if t := v.Options["type"]; t != "" && t != "none" {
					pv.Copy, pv.Reason = false, "shared "+t+" storage; it is mounted the same way on "+dstEnv.Name
				}
				if call(ctx, dst, "GET", "/volumes/"+url.PathEscape(mnt.Name), nil, nil) == nil {
					block("A volume named %s already exists on %s; remove or rename it first", mnt.Name, dstEnv.Name)
				}
				p.Volumes = append(p.Volumes, pv)
			case "bind":
				if binds[mnt.Source] {
					continue
				}
				binds[mnt.Source] = true
				pb := PlanBind{Source: mnt.Source, Target: mnt.Destination, Copy: true}
				if systemPath(mnt.Source) {
					pb.Copy, pb.Reason = false, "system path; it is used as it is on "+dstEnv.Name
				} else if dir, err := pathStat(ctx, src, c.in.ID, mnt.Destination); err == nil && !dir {
					pb.Copy, pb.Reason = false, "a single file: copy it to "+dstEnv.Name+" first"
				} else if err != nil {
					pb.Copy, pb.Reason = false, "it could not be read: "+err.Error()
				}
				p.Binds = append(p.Binds, pb)
			}
		}
	}
	for _, v := range p.Volumes {
		if !v.Copy {
			warn("Volume %s is not copied: %s", v.Name, v.Reason)
		}
	}
	for _, b := range p.Binds {
		if !b.Copy {
			warn("%s is not copied: %s", b.Source, b.Reason)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT name FROM registries WHERE cardinality(environment_ids)>0 AND $1::uuid=ANY(environment_ids) AND NOT $2::uuid=ANY(environment_ids)`, s.env, in.Destination)
	if err == nil {
		for rows.Next() {
			var r string
			if rows.Scan(&r) == nil {
				warn("The registry %s is limited to %s; add %s to it so images can be pulled", r, srcEnv.Name, dstEnv.Name)
			}
		}
		rows.Close()
	}
	if strings.HasPrefix(dstEnv.Endpoint, "agent://") {
		warn("Data is sent to %s through its agent, which must run this version of WeManageIt", dstEnv.Name)
	}
	sort.Strings(p.Ports)
	return p, s, src, dst, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (m *Module) planHandler(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Request
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	p, _, src, dst, err := m.plan(ctx, in)
	for _, e := range []*containers.Engine{src, dst} {
		if e != nil {
			e.Close()
		}
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

// mayMoveCommands: a Stack's commands run programs on its Server, so moving
// a Stack with commands takes what setting them on the destination takes.
func mayMoveCommands(r *http.Request, s source, destination string) error {
	if s.kind != "stack" || !s.scripted {
		return nil
	}
	if err := stacks.MayChangeCommands(r, destination, s.id); err != nil {
		return errors.New("This Stack runs commands on its Server. " + err.Error())
	}
	return nil
}

func (m *Module) start(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Request
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	p, s, src, dst, err := m.plan(ctx, in)
	for _, e := range []*containers.Engine{src, dst} {
		if e != nil {
			e.Close()
		}
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := mayMoveCommands(r, s, in.Destination); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if len(p.Blockers) > 0 {
		platform.Error(w, 409, "This move cannot run: "+strings.Join(p.Blockers, "; "))
		return
	}
	// Its secrets go to another Server with it, so whoever moves it needs
	// the same rights as to bind them there.
	place := sharedvalues.Place{Server: in.Destination, Content: s.print}
	if s.kind == "stack" {
		place.Stack, place.StackID = s.name, s.id
		if m.StackConsumer != nil && len(s.bindings) > 0 {
			c, err := m.StackConsumer(r.Context(), s.id, in.Destination)
			if err != nil {
				platform.Error(w, 409, err.Error())
				return
			}
			place.For = &c
		}
	} else {
		place.Container = s.name
	}
	if err := workspaces.NewBindings(r.Context(), m.DB, nil, s.bindings, place); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	env, _, _ := m.Environments.Get(r.Context(), s.env)
	resource := "compose:" + strings.TrimRight(env.Endpoint, "/") + ":" + s.project
	if s.kind == "container" {
		resource = "containers:" + strings.TrimRight(env.Endpoint, "/")
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "workload.move", resource, "Move "+p.Name+" from "+p.Source.Name+" to "+p.Destination.Name, in)
	if err == nil {
		platform.Audit(m.DB, r, "workload.move", in.Kind+":"+p.Name, "queued")
	}
	jobs.Accepted(w, j, err)
}
