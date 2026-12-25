package containers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

type inspection struct {
	ID         string `json:"Id"`
	Name       string
	Image      string
	Config     map[string]any
	HostConfig map[string]any
	Mounts     []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	NetworkSettings struct{ Networks map[string]map[string]any }
	State           struct{ Running, Paused, Restarting, Dead bool }
	// bound are the shared values Core recorded for it (inspectBound).
	bound map[string]string
}
type definition struct {
	Input CreateInput `json:"input"`
	// Unconfirmed are the variables whose shared value only the container's
	// label names. Saving them confirms them.
	Unconfirmed []string `json:"unconfirmed"`
	Revision    string   `json:"revision"`
}
type containerExecution struct {
	Input       CreateInput
	Environment environments.Environment
	TLS         *environments.TLSCredentials
	Original    *inspection
	Revision    string
	Config      map[string]any
	// Suffix names the staged replacement and backup; random when empty.
	Suffix string `json:",omitempty"`
	// record notes the container that was created (recorder).
	record func(ctx context.Context, id string) error
}

func containerResource(endpoint string) string {
	return "containers:" + strings.TrimRight(endpoint, "/")
}

// The server is single-replica. Serialize immediate actions and job submission/execution.
// The persistent jobs resource index additionally excludes all queued deployment overlap.
func (m *Module) tryMutation(endpoint string) (func(), bool) {
	v, _ := m.locks.LoadOrStore(containerResource(endpoint), make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, true
	default:
		return nil, false
	}
}
func inspectContainer(ctx context.Context, e *Engine, id string) (*inspection, error) {
	b, err := e.Call(ctx, "GET", "/containers/"+id+"/json", nil)
	if err != nil {
		return nil, err
	}
	var in inspection
	if json.Unmarshal(b, &in) != nil || !containerID.MatchString(in.ID) || in.Config == nil || in.HostConfig == nil {
		return nil, errors.New("Invalid container inspection")
	}
	return &in, nil
}
func revision(in *inspection) string {
	b, _ := json.Marshal(in)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func stringValue(v any) string { s, _ := v.(string); return s }
func stringsValue(v any) []string {
	b, _ := json.Marshal(v)
	var out []string
	_ = json.Unmarshal(b, &out)
	return out
}
func object(v any) map[string]any {
	out, _ := v.(map[string]any)
	if out == nil {
		return map[string]any{}
	}
	return out
}
func inputFromInspection(in *inspection) (CreateInput, error) {
	out := CreateInput{Name: strings.TrimPrefix(in.Name, "/"), Image: stringValue(in.Config["Image"]), Env: stringsValue(in.Config["Env"]), Command: stringsValue(in.Config["Cmd"]), Network: stringValue(in.HostConfig["NetworkMode"]), Start: in.State.Running, Labels: map[string]string{}}
	for k, v := range object(in.Config["Labels"]) {
		out.Labels[k] = stringValue(v)
	}
	readBindings(in, &out)
	if err := readRunArgs(in, &out); err != nil {
		return out, err
	}
	for _, value := range append(append([]string{}, out.Env...), out.Command...) {
		if strings.ContainsAny(value, "\r\n") {
			return out, errors.New("This container has multiline values; use its original deployment definition")
		}
	}
	for _, arg := range out.Command {
		if arg == "" {
			return out, errors.New("Empty command arguments require the original deployment definition")
		}
	}
	for k, v := range out.Labels {
		if strings.ContainsAny(k+v, "\r\n") || strings.Contains(k, "=") {
			return out, errors.New("This container has multiline labels; use its original deployment definition")
		}
	}
	if in.State.Paused || in.State.Restarting || in.State.Dead {
		return out, errors.New("Stop or unpause this container before editing")
	}
	if in.HostConfig["AutoRemove"] == true {
		return out, errors.New("Auto-remove containers cannot be safely replaced")
	}
	if len(in.NetworkSettings.Networks) > 1 {
		return out, errors.New("This editor supports one network; manage multi-network containers through their original deployment definition")
	}
	for name := range in.NetworkSettings.Networks {
		out.Network = name
	}
	for k := range out.Labels {
		if strings.HasPrefix(k, "com.docker.compose.") || strings.HasPrefix(k, "com.docker.swarm.") {
			return out, errors.New("Edit this workload through its Compose stack or Swarm service")
		}
	}
	out.Restart = stringValue(object(in.HostConfig["RestartPolicy"])["Name"])
	if out.Restart == "" {
		out.Restart = "no"
	}
	bindings := object(in.HostConfig["PortBindings"])
	for key, v := range bindings {
		port, proto, ok := strings.Cut(key, "/")
		if !ok {
			return out, errors.New("Unsupported port configuration")
		}
		number, _ := strconv.Atoi(port)
		b, _ := json.Marshal(v)
		var rows []struct{ HostIp, HostPort string }
		if json.Unmarshal(b, &rows) != nil {
			return out, errors.New("Unsupported port bindings")
		}
		for _, row := range rows {
			host, _ := strconv.Atoi(row.HostPort)
			bind := row.HostIp
			if bind == "" {
				bind = "0.0.0.0"
			}
			out.Ports = append(out.Ports, Port{Host: host, Container: number, Protocol: proto, Bind: bind})
		}
	}
	sort.Slice(out.Ports, func(i, j int) bool { a, b := out.Ports[i], out.Ports[j]; return fmt.Sprint(a) < fmt.Sprint(b) })
	for _, mount := range in.Mounts {
		if mount.Type != "bind" && mount.Type != "volume" {
			continue
		} // tmpfs remains in the original HostConfig.
		source := mount.Source
		if mount.Type == "volume" {
			source = mount.Name
		}
		out.Mounts = append(out.Mounts, Mount{Type: mount.Type, Source: source, Target: mount.Destination, ReadOnly: !mount.RW})
	}
	if _, err := BuildConfig(out); err != nil {
		return out, fmt.Errorf("This container cannot be edited without losing settings: %w", err)
	}
	return out, nil
}
func (m *Module) definition(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validID(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	in, err := m.inspectBound(r.Context(), e, r.PathValue("id"), r.PathValue("container"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	form, err := inputFromInspection(in)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	out := definition{Input: form, Unconfirmed: []string{}, Revision: revision(in)}
	if names := in.unconfirmed(); len(names) > 0 {
		out.Input.Bindings, out.Unconfirmed = names, slices.Sorted(maps.Keys(names))
	}
	platform.Audit(m.DB, r, "container.definition", in.ID, "success")
	platform.JSON(w, 200, out)
}

// Definition reads a container's settings as the container editor's form,
// by ID or name.
func (m *Module) Definition(ctx context.Context, environmentID, container string) (CreateInput, error) {
	env, creds, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return CreateInput{}, errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, creds, m.agentTransport())
	if err != nil {
		return CreateInput{}, err
	}
	defer e.Close()
	in, err := m.inspectBound(ctx, e, environmentID, url.PathEscape(container))
	if err != nil {
		return CreateInput{}, err
	}
	if in.unconfirmed() != nil {
		return CreateInput{}, ErrUnconfirmed
	}
	return inputFromInspection(in)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request)  { m.queueContainer(w, r, false) }
func (m *Module) replace(w http.ResponseWriter, r *http.Request) { m.queueContainer(w, r, true) }
func (m *Module) queueContainer(w http.ResponseWriter, r *http.Request, replace bool) {
	if !platform.RequireRole(w, r, "admin") || (replace && !validID(w, r)) {
		return
	}
	var request struct {
		CreateInput
		Revision string `json:"revision"`
		Confirm  bool   `json:"confirm"`
	}
	if !platform.Decode(w, r, &request) {
		return
	}
	if request.Build != "" {
		image, err := m.buildImage(r.Context(), request.Build, r.PathValue("id"))
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		request.Image = image
	}
	// Someone who may deploy here names only secrets they were granted, or
	// that the container they replace had already.
	place := sharedvalues.Place{Server: r.PathValue("id"), Container: request.Name, Content: sharedvalues.Print(request.CreateInput)}
	if !replace {
		if err := workspaces.NewBindings(r.Context(), m.DB, nil, request.Bindings, place); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
	}
	resolved, err := m.resolveInput(r.Context(), request.CreateInput)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	config, err := BuildConfig(resolved)
	if err == nil && !replace {
		err = unsupported(resolved)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	pinBindings(request.CreateInput, config)
	env, tls, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	if platform.Locked(w, r, m.Guard, [2]string{"deployment", env.ID + "/" + request.Name}) {
		return
	}
	unlock, ok := m.tryMutation(env.Endpoint)
	if !ok {
		platform.Error(w, 409, "A container operation is in progress on this engine")
		return
	}
	defer unlock()
	payload := containerExecution{Input: request.CreateInput, Environment: env, TLS: tls, Config: config}
	kind := "container.create"
	if replace {
		if !request.Confirm || request.Revision == "" {
			platform.Error(w, 400, "Confirm replacement and provide the reviewed revision")
			return
		}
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
		if platform.Locked(w, r, m.Guard, gitKeys(env.ID, old)...) {
			return
		}
		if revision(old) != request.Revision {
			platform.Error(w, 409, "Container changed. Reopen the editor and review it again")
			return
		}
		before, err := inputFromInspection(old)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		// Another image or command could hand on what the container had.
		place.Changed = sharedvalues.Print(before) != place.Content
		if err = workspaces.NewBindings(r.Context(), m.DB, before.Bindings, request.Bindings, place); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
		config, err = replacementConfig(old, resolved)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		pinBindings(request.CreateInput, config)
		payload.Original = old
		payload.Revision = request.Revision
		payload.Config = config
		kind = "container.replace"
	}
	// The engine checks again when the execution creates the container.
	if err := env.Security.CheckContainer(env.Name, config); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), kind, containerResource(env.Endpoint), request.Name+" · "+env.Name, payload)
	jobs.Accepted(w, j, err)
}

// Copy Docker's existing configuration, replacing only explicitly edited fields.
// Unexposed settings (healthcheck, user, entrypoint, resources, capabilities, etc.) survive.
func replacementConfig(old *inspection, in CreateInput) (map[string]any, error) {
	before, err := inputFromInspection(old)
	if err != nil {
		return nil, err
	}
	if in.Name != before.Name {
		return nil, errors.New("Keep the original name when replacing a container")
	}
	fresh, err := BuildConfig(in)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(old.Config)
	var cfg map[string]any
	_ = json.Unmarshal(b, &cfg)
	b, _ = json.Marshal(old.HostConfig)
	var host map[string]any
	_ = json.Unmarshal(b, &host)
	cfg["HostConfig"] = host
	cfg["Image"] = in.Image
	if hostname := stringValue(cfg["Hostname"]); hostname == old.ID || hostname == old.ID[:12] {
		delete(cfg, "Hostname")
	}
	if !reflect.DeepEqual(in.Env, stringsValue(old.Config["Env"])) {
		cfg["Env"] = in.Env
	}
	if !reflect.DeepEqual(in.Command, before.Command) {
		cfg["Cmd"] = in.Command
	}
	cfg["Labels"] = fresh["Labels"]
	nextHost := fresh["HostConfig"].(map[string]any)
	if in.Restart != before.Restart {
		host["RestartPolicy"] = nextHost["RestartPolicy"]
	}
	if !reflect.DeepEqual(in.Ports, before.Ports) {
		host["PortBindings"] = nextHost["PortBindings"]
		cfg["ExposedPorts"] = fresh["ExposedPorts"]
		host["PublishAllPorts"] = false
	}
	if !reflect.DeepEqual(in.Mounts, before.Mounts) {
		// Mixed legacy bind strings and structured mounts can carry extra options.
		// The editor only rewrites them when the user explicitly edits mount rows.
		delete(host, "Binds")
		updated := nextHost["Mounts"].([]map[string]any)
		previous, _ := host["Mounts"].([]any)
		for _, v := range previous {
			mount := object(v)
			if stringValue(mount["Type"]) != "bind" && stringValue(mount["Type"]) != "volume" {
				updated = append(updated, mount)
			}
		}
		host["Mounts"] = updated
		volumes := object(cfg["Volumes"])
		for _, mount := range before.Mounts {
			delete(volumes, mount.Target)
		}
		cfg["Volumes"] = volumes
	} else {
		// Pin anonymous volumes to their actual existing names instead of allocating new data volumes.
		existing := map[string]bool{}
		binds := stringsValue(host["Binds"])
		for index, v := range binds {
			parts := strings.Split(v, ":")
			if len(parts) == 1 {
				for _, actual := range before.Mounts {
					if actual.Target == v && actual.Type == "volume" {
						binds[index] = actual.Source + ":" + actual.Target
						existing[v] = true
					}
				}
			}
			if len(parts) > 1 {
				existing[parts[1]] = true
			}
		}
		if len(binds) > 0 {
			host["Binds"] = binds
		}
		mounts, _ := host["Mounts"].([]any)
		for _, v := range mounts {
			mount := object(v)
			target := stringValue(mount["Target"])
			if stringValue(mount["Type"]) == "volume" && stringValue(mount["Source"]) == "" {
				for _, actual := range before.Mounts {
					if actual.Target == target {
						mount["Source"] = actual.Source
					}
				}
			}
			existing[target] = true
		}
		for _, mount := range before.Mounts {
			if !existing[mount.Target] {
				mounts = append(mounts, map[string]any{"Type": mount.Type, "Source": mount.Source, "Target": mount.Target, "ReadOnly": mount.ReadOnly})
			}
		}
		host["Mounts"] = mounts
	}
	if !reflect.DeepEqual(in.Args, before.Args) {
		resetRunArgs(cfg, host, before.Args)
		if err := applyRunArgs(cfg, host, in.Args); err != nil {
			return nil, err
		}
	}
	host["NetworkMode"] = in.Network
	endpoints := map[string]any{}
	if in.Network == before.Network {
		for name, network := range old.NetworkSettings.Networks {
			endpoint := map[string]any{}
			// Runtime-assigned IPs/MACs and endpoint IDs must not be copied.
			for _, key := range []string{"IPAMConfig", "Links", "DriverOpts"} {
				if network[key] != nil {
					endpoint[key] = network[key]
				}
			}
			aliases := []string{}
			for _, alias := range stringsValue(network["Aliases"]) {
				if alias != old.ID && alias != old.ID[:12] {
					aliases = append(aliases, alias)
				}
			}
			if len(aliases) > 0 {
				endpoint["Aliases"] = aliases
			}
			endpoints[name] = endpoint
		}
	} else if in.Network != "" && in.Network != "default" && in.Network != "bridge" && in.Network != "none" {
		endpoints[in.Network] = map[string]any{}
	}
	cfg["NetworkingConfig"] = map[string]any{"EndpointsConfig": endpoints}
	return cfg, nil
}
func (m *Module) executeContainer(ctx context.Context, raw json.RawMessage, out io.Writer) (result error) {
	var in containerExecution
	if json.Unmarshal(raw, &in) != nil || in.Config == nil {
		return errors.New("Invalid saved container execution")
	}
	in.record = m.recorder(in.Environment.ID, in.Input)
	redactor := sharedvalues.NewRedactor(out, boundValues(in.Input, stringsValue(in.Config["Env"])))
	out = redactor
	defer redactor.Finish(&result)
	v, _ := m.locks.LoadOrStore(containerResource(in.Environment.Endpoint), make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	e, err := NewEngine(ctx, in.Environment, in.TLS, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	if in.Original != nil {
		current, err := inspectContainer(ctx, e, in.Original.ID)
		if err != nil {
			return err
		}
		if revision(current) != in.Revision {
			return errors.New("Container changed after submission; reopen and review before retrying")
		}
	}
	if in.Input.Pull {
		fmt.Fprintln(out, "Pulling the requested public image before changing any container.")
		pull, _ := json.Marshal(imageExecution{in.Input.Image, in.Environment, in.TLS})
		if err = m.executePull(ctx, pull, out); err != nil {
			return err
		}
	}
	if m.Gate != nil {
		if err = m.Gate(ctx, in.Environment, in.Input.Name, in.Input.Image, out); err != nil {
			return err
		}
	}
	if m.Rules != nil {
		if err = m.Rules(ctx, in.Environment, in.Input.Name, in.Config, out); err != nil {
			return err
		}
	}
	if in.Original != nil && in.Input.Pull {
		current, err := inspectContainer(ctx, e, in.Original.ID)
		if err != nil {
			return err
		}
		if revision(current) != in.Revision {
			return errors.New("Container changed during the image pull; reopen and review before retrying")
		}
	}
	return runContainer(ctx, e, in, out)
}
func createOnEngine(ctx context.Context, e *Engine, name string, config map[string]any) (string, error) {
	b, err := e.Call(ctx, "POST", "/containers/create?name="+url.QueryEscape(name), config)
	if err != nil {
		return "", err
	}
	var response struct {
		ID string `json:"Id"`
	}
	if json.Unmarshal(b, &response) != nil || !containerID.MatchString(response.ID) {
		return "", errors.New("Invalid create response; inspect the engine before retrying")
	}
	return response.ID, nil
}
func runContainer(ctx context.Context, e *Engine, in containerExecution, out io.Writer) (result error) {
	name := in.Input.Name
	if in.Original == nil {
		fmt.Fprintf(out, "Creating %s.\n", name)
		id, err := in.create(ctx, e, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Created container %s.\n", id)
		if in.Input.Start {
			if _, err = e.Call(ctx, "POST", "/containers/"+id+"/start", nil); err != nil {
				return fmt.Errorf("Container %s was created but start did not complete; inspect it before retrying: %w", id, err)
			}
		}
		fmt.Fprintln(out, "Container creation completed.")
		return nil
	}
	old := in.Original
	suffix := in.Suffix
	if suffix == "" {
		suffix = strings.ReplaceAll(platform.ID(), "-", "")[:12]
	}
	staged := "wmi-new-" + suffix
	backup := "wmi-backup-" + suffix
	fmt.Fprintf(out, "Original: %s (%s). Replacement staging name: %s. Backup name: %s.\n", name, old.ID, staged, backup)
	candidate, err := in.create(ctx, e, staged)
	if err != nil {
		return fmt.Errorf("Replacement creation did not complete; original is unchanged. Check staging name %s before retrying: %w", staged, err)
	}
	fmt.Fprintf(out, "Replacement container: %s.\n", candidate)
	changed := false
	// Rollback is bounded and independent of a cancelled job context. Never delete volumes.
	defer func() {
		if result == nil {
			return
		}
		recovery, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		fmt.Fprintln(out, "Replacement failed or was cancelled. Attempting recovery.")
		if _, err := e.Call(recovery, "POST", "/containers/"+candidate+"/stop?t=10", nil); err != nil {
			fmt.Fprintf(out, "Recovery stop warning: %s\n", err)
		}
		if _, err := e.Call(recovery, "DELETE", "/containers/"+candidate+"?force=false&v=false", nil); err != nil {
			fmt.Fprintf(out, "Recovery requires attention: cannot remove replacement %s: %s\n", candidate, err)
			return
		}
		if changed {
			restored, inspectErr := inspectContainer(recovery, e, old.ID)
			if inspectErr != nil {
				fmt.Fprintf(out, "Recovery requires attention: cannot inspect original %s: %s\n", old.ID, inspectErr)
				return
			}
			if restored.Name != "/"+name {
				if _, err := e.Call(recovery, "POST", "/containers/"+old.ID+"/rename?name="+url.QueryEscape(name), nil); err != nil {
					fmt.Fprintf(out, "Recovery requires attention: restore original name for %s: %s\n", old.ID, err)
					return
				}
			}
			if _, err := e.Call(recovery, "POST", "/containers/"+old.ID+"/update", map[string]any{"RestartPolicy": old.HostConfig["RestartPolicy"]}); err != nil {
				fmt.Fprintf(out, "Recovery requires attention: restore restart policy for %s: %s\n", old.ID, err)
				return
			}
			if old.State.Running && !restored.State.Running {
				if _, err := e.Call(recovery, "POST", "/containers/"+old.ID+"/start", nil); err != nil {
					fmt.Fprintf(out, "Recovery requires attention: restart original %s: %s\n", old.ID, err)
					return
				}
			}
		}
		fmt.Fprintln(out, "Recovery completed; original container retained. Verify its application health.")
	}()
	changed = true // Even a failed mutation request may have reached Docker.
	// A retained backup must not restart alongside its replacement after an engine restart.
	if _, err = e.Call(ctx, "POST", "/containers/"+old.ID+"/update", map[string]any{"RestartPolicy": map[string]any{"Name": "no", "MaximumRetryCount": 0}}); err != nil {
		return err
	}
	if old.State.Running {
		fmt.Fprintln(out, "Stopping original container.")
		if _, err = e.Call(ctx, "POST", "/containers/"+old.ID+"/stop?t=10", nil); err != nil {
			return err
		}
	}
	if _, err = e.Call(ctx, "POST", "/containers/"+old.ID+"/rename?name="+backup, nil); err != nil {
		return err
	}
	if _, err = e.Call(ctx, "POST", "/containers/"+candidate+"/rename?name="+url.QueryEscape(name), nil); err != nil {
		return err
	}
	if in.Input.Start {
		fmt.Fprintln(out, "Starting replacement.")
		if _, err = e.Call(ctx, "POST", "/containers/"+candidate+"/start", nil); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	fmt.Fprintf(out, "Replacement completed. Old container %s is stopped under %s. Volumes are preserved. Remove the backup after verifying application health; do not run both against shared data.\n", old.ID, backup)
	return nil
}

// gitKeys names a container for the Git-only guard: as a deployment, and as
// part of its Compose project when it belongs to one.
func gitKeys(environmentID string, c *inspection) [][2]string {
	keys := [][2]string{{"deployment", environmentID + "/" + strings.TrimPrefix(c.Name, "/")}}
	if labels, ok := c.Config["Labels"].(map[string]any); ok {
		if project, ok := labels["com.docker.compose.project"].(string); ok && project != "" {
			keys = append(keys, [2]string{"stack", environmentID + "/" + project})
		}
	}
	return keys
}

// CreateNow creates a container on an environment straight away, pulling
// its image first when asked and starting it when Start is set. Imports call
// it from their own execution; it applies the same validation as the create
// API and waits for other container work on the engine.
func (m *Module) CreateNow(ctx context.Context, environmentID string, in CreateInput, out io.Writer) (string, error) {
	if in.Build != "" {
		image, err := m.buildImage(ctx, in.Build, environmentID)
		if err != nil {
			return "", err
		}
		in.Image = image
	}
	resolved, err := m.resolveInput(ctx, in)
	if err != nil {
		return "", err
	}
	config, err := BuildConfig(resolved)
	if err != nil {
		return "", err
	}
	pinBindings(in, config)
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return "", errors.New("Environment unavailable")
	}
	v, _ := m.locks.LoadOrStore(containerResource(env.Endpoint), make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return "", err
	}
	defer e.Close()
	if in.Pull {
		pull, _ := json.Marshal(imageExecution{in.Image, env, tls})
		if err = m.executePull(ctx, pull, out); err != nil {
			return "", err
		}
	}
	if m.Gate != nil {
		if err = m.Gate(ctx, env, in.Name, in.Image, out); err != nil {
			return "", err
		}
	}
	if m.Rules != nil {
		if err = m.Rules(ctx, env, in.Name, config, out); err != nil {
			return "", err
		}
	}
	id, err := containerExecution{Config: config, record: m.recorder(env.ID, in)}.create(ctx, e, in.Name)
	if err != nil {
		return "", err
	}
	if in.Start {
		if _, err = e.Call(ctx, "POST", "/containers/"+id+"/start", nil); err != nil {
			return id, fmt.Errorf("Container %s was created but did not start: %w", in.Name, err)
		}
	}
	return id, nil
}

// ReplaceNow deploys in under its name straight away: created when no
// container has the name, otherwise replaced the way edits are, with the
// original kept as a stopped backup (named in the result) once the
// replacement runs, and restored when it does not. Bound secrets stay out
// of the output.
func (m *Module) ReplaceNow(ctx context.Context, environmentID string, in CreateInput, out io.Writer) (backup string, result error) {
	resolved, err := m.resolveInput(ctx, in)
	if err != nil {
		return "", err
	}
	config, err := BuildConfig(resolved)
	if err != nil {
		return "", err
	}
	pinBindings(in, config)
	redactor := sharedvalues.NewRedactor(out, boundValues(in, stringsValue(config["Env"])))
	out = redactor
	defer redactor.Finish(&result)
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return "", errors.New("Environment unavailable")
	}
	v, _ := m.locks.LoadOrStore(containerResource(env.Endpoint), make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return "", err
	}
	defer e.Close()
	if in.Pull {
		pull, _ := json.Marshal(imageExecution{in.Image, env, tls})
		if err = m.executePull(ctx, pull, out); err != nil {
			return "", err
		}
	}
	if m.Gate != nil {
		if err = m.Gate(ctx, env, in.Name, in.Image, out); err != nil {
			return "", err
		}
	}
	if m.Rules != nil {
		if err = m.Rules(ctx, env, in.Name, config, out); err != nil {
			return "", err
		}
	}
	current, err := inspectContainer(ctx, e, url.PathEscape(in.Name))
	var engineErr *EngineError
	if errors.As(err, &engineErr) && engineErr.Status == http.StatusNotFound {
		current, err = nil, nil
	}
	if err != nil {
		return "", err
	}
	suffix := strings.ReplaceAll(platform.ID(), "-", "")[:12]
	if err = runContainer(ctx, e, containerExecution{Input: in, Original: current, Config: config, Suffix: suffix, record: m.recorder(env.ID, in)}, out); err != nil {
		return "", err
	}
	if current != nil {
		backup = "wmi-backup-" + suffix
	}
	return backup, nil
}

// RemoveNow removes a stopped container, keeping its volumes.
func (m *Module) RemoveNow(ctx context.Context, environmentID, name string) error {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	v, _ := m.locks.LoadOrStore(containerResource(env.Endpoint), make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	_, err = e.Call(ctx, "DELETE", "/containers/"+url.PathEscape(name)+"?force=false&v=false", nil)
	return err
}
