package containers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// Volume is one Docker volume on an engine.
type Volume struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Scope      string            `json:"scope"`
	Mountpoint string            `json:"mountpoint"`
	Options    map[string]string `json:"options"`
	Labels     map[string]string `json:"labels"`
	Created    string            `json:"created"`
	// Anonymous volumes were created by Docker for a container without a name.
	Anonymous  bool              `json:"anonymous"`
	Containers []VolumeContainer `json:"containers"`
	// Size is in bytes, or -1 when it was not measured or the driver does not report it.
	Size int64 `json:"size"`
}

// VolumeContainer is a container that mounts a volume.
type VolumeContainer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
	State    string `json:"state"`
}

// VolumeInput creates a volume.
type VolumeInput struct {
	Name    string            `json:"name"`
	Driver  string            `json:"driver"`
	Options map[string]string `json:"options"`
	Labels  map[string]string `json:"labels"`
}

// VolumeAttachment mounts a volume into an existing container by replacing it.
type VolumeAttachment struct {
	Container string `json:"container"`
	Target    string `json:"target"`
	ReadOnly  bool   `json:"readOnly"`
}

var (
	volumeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)
	anonymous  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type rawVolume struct {
	Name       string
	Driver     string
	Scope      string
	Mountpoint string
	CreatedAt  string
	Options    map[string]string
	Labels     map[string]string
	UsageData  *struct{ Size int64 }
}

func (r rawVolume) volume() Volume {
	v := Volume{Name: r.Name, Driver: r.Driver, Scope: r.Scope, Mountpoint: r.Mountpoint, Created: r.CreatedAt, Options: r.Options, Labels: r.Labels,
		Containers: []VolumeContainer{}, Size: -1}
	if v.Options == nil {
		v.Options = map[string]string{}
	}
	if v.Labels == nil {
		v.Labels = map[string]string{}
	}
	_, labelled := v.Labels["com.docker.volume.anonymous"]
	v.Anonymous = labelled || anonymous.MatchString(v.Name)
	return v
}

// listVolumes lists volumes with the containers that mount them. With
// sizes=true it also asks Docker for disk usage, which can be slow.
func (m *Module) listVolumes(w http.ResponseWriter, r *http.Request) {
	var volumeList, containerList []byte
	var e *Engine
	if r.URL.Query().Get("sizes") == "true" {
		// Measuring is asked for explicitly and read live.
		if e = m.engine(w, r); e == nil {
			return
		}
		defer e.Close()
		var err error
		if volumeList, err = e.Call(r.Context(), "GET", "/volumes", nil); err == nil {
			containerList, err = e.Call(r.Context(), "GET", "/containers/json?all=true", nil)
		}
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
	} else {
		res, ok := m.states(w, r, StateVolumes, StateContainers)
		if !ok {
			return
		}
		volumeList, containerList = res[0].Data, res[1].Data
	}
	var list struct{ Volumes []rawVolume }
	if json.Unmarshal(volumeList, &list) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	b := containerList
	var running []struct {
		ID     string `json:"Id"`
		Names  []string
		State  string
		Mounts []struct {
			Type, Name, Destination string
			RW                      bool
		}
	}
	if json.Unmarshal(b, &running) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	users := map[string][]VolumeContainer{}
	for _, c := range running {
		name := c.ID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		for _, mount := range c.Mounts {
			if mount.Type == "volume" {
				users[mount.Name] = append(users[mount.Name], VolumeContainer{ID: c.ID, Name: name, Target: mount.Destination, ReadOnly: !mount.RW, State: c.State})
			}
		}
	}
	sizes := map[string]int64{}
	if e != nil {
		if b, err := e.Call(r.Context(), "GET", "/system/df?type=volume", nil); err == nil {
			var df struct{ Volumes []rawVolume }
			if json.Unmarshal(b, &df) == nil {
				for _, v := range df.Volumes {
					if v.UsageData != nil && v.UsageData.Size >= 0 {
						sizes[v.Name] = v.UsageData.Size
					}
				}
			}
		}
	}
	out := []Volume{}
	for _, raw := range list.Volumes {
		v := raw.volume()
		if u := users[v.Name]; u != nil {
			sort.Slice(u, func(i, j int) bool { return u[i].Name < u[j].Name })
			v.Containers = u
		}
		if size, ok := sizes[v.Name]; ok {
			v.Size = size
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Anonymous != out[j].Anonymous {
			return !out[i].Anonymous
		}
		return out[i].Name < out[j].Name
	})
	platform.JSON(w, 200, out)
}

func volumePath(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("volume")
	if !volumeName.MatchString(name) {
		platform.Error(w, 400, "Invalid volume")
		return "", false
	}
	return "/volumes/" + url.PathEscape(name), true
}

// inspectVolume returns Docker's raw volume inspection.
func (m *Module) inspectVolume(w http.ResponseWriter, r *http.Request) {
	p, ok := volumePath(w, r)
	if !ok {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", p, nil)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.JSON(w, 200, json.RawMessage(b))
}

func (in *VolumeInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if !volumeName.MatchString(in.Name) {
		return errors.New("Use a volume name of letters, digits, ., _ and -")
	}
	if in.Driver == "" {
		in.Driver = "local"
	}
	if !networkDriver.MatchString(in.Driver) {
		return errors.New("Enter a valid driver, such as local")
	}
	for _, m := range []map[string]string{in.Options, in.Labels} {
		if len(m) > 64 {
			return errors.New("Use at most 64 options and 64 labels")
		}
		for k, v := range m {
			if !optionKey.MatchString(k) || len(v) > 1024 || strings.ContainsAny(v, "\x00\r\n") {
				return fmt.Errorf("Option or label %q is not valid", k)
			}
		}
	}
	return nil
}

// createVolume creates a volume. Docker returns an existing volume of the
// same name instead of failing, so that case is refused here first.
func (m *Module) createVolume(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VolumeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	if _, err := e.Call(r.Context(), "GET", "/volumes/"+url.PathEscape(in.Name), nil); err == nil {
		platform.Error(w, 409, "A volume named "+in.Name+" already exists")
		return
	} else if engineStatus(err) != 404 {
		platform.Error(w, 502, err.Error())
		return
	}
	body := map[string]any{"Name": in.Name, "Driver": in.Driver, "DriverOpts": in.Options, "Labels": in.Labels}
	b, err := e.Call(r.Context(), "POST", "/volumes/create", body)
	if err != nil {
		platform.Audit(m.DB, r, "volume.create", in.Name, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	var created rawVolume
	_ = json.Unmarshal(b, &created)
	platform.Audit(m.DB, r, "volume.create", r.PathValue("id")+"/"+in.Name, "success")
	platform.JSON(w, 201, created.volume())
}

func (m *Module) removeVolume(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := volumePath(w, r)
	if !ok {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	if _, err := e.Call(r.Context(), "DELETE", p, nil); err != nil {
		platform.Audit(m.DB, r, "volume.remove", r.PathValue("volume"), "failure")
		status, message := engineStatus(err), err.Error()
		if status == 409 {
			message = "Remove the containers using this volume first (" + message + ")"
		}
		platform.Error(w, status, message)
		return
	}
	platform.Audit(m.DB, r, "volume.remove", r.PathValue("id")+"/"+r.PathValue("volume"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// pruneVolumes removes unused volumes: anonymous ones only, or with all
// every unused volume (Docker API 1.42 and later).
func (m *Module) pruneVolumes(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		All bool `json:"all"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	p := "/volumes/prune"
	if in.All {
		p += "?filters=" + url.QueryEscape(`{"all":["true"]}`)
	}
	b, err := e.Call(r.Context(), "POST", p, nil)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	var out struct {
		VolumesDeleted []string
		SpaceReclaimed int64
	}
	_ = json.Unmarshal(b, &out)
	if out.VolumesDeleted == nil {
		out.VolumesDeleted = []string{}
	}
	platform.Audit(m.DB, r, "volume.prune", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]any{"removed": out.VolumesDeleted, "spaceReclaimed": out.SpaceReclaimed})
}

// attachVolume mounts a volume into an existing container. Docker cannot add
// mounts to a container, so this queues the same reviewed replacement the
// container editor uses, keeping every other setting.
func (m *Module) attachVolume(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := volumePath(w, r)
	if !ok {
		return
	}
	var in VolumeAttachment
	if !platform.Decode(w, r, &in) {
		return
	}
	if !containerRef.MatchString(in.Container) {
		platform.Error(w, 400, "Choose a container")
		return
	}
	if !strings.HasPrefix(in.Target, "/") || path.Clean(in.Target) != in.Target || in.Target == "/" || strings.ContainsAny(in.Target, ":,\x00") {
		platform.Error(w, 400, "Enter an absolute path inside the container, such as /data")
		return
	}
	env, tls, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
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
	if _, err := e.Call(r.Context(), "GET", p, nil); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	old, err := m.inspectBound(r.Context(), e, env.ID, url.PathEscape(in.Container))
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if platform.Locked(w, r, m.Guard, gitKeys(env.ID, old)...) {
		return
	}
	if old.unconfirmed() != nil {
		platform.Error(w, 409, ErrUnconfirmed.Error())
		return
	}
	input, err := inputFromInspection(old)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	volume := r.PathValue("volume")
	for _, mount := range input.Mounts {
		if mount.Target == in.Target {
			platform.Error(w, 409, "The container already mounts something at "+in.Target)
			return
		}
		if mount.Type == "volume" && mount.Source == volume {
			platform.Error(w, 409, "The container already mounts "+volume+" at "+mount.Target)
			return
		}
	}
	input.Mounts = append(input.Mounts, Mount{Type: "volume", Source: volume, Target: in.Target, ReadOnly: in.ReadOnly})
	// With the shared values it gets: the new container is made with them,
	// and another mount can decide where they go.
	place := sharedvalues.Place{Server: env.ID, Container: input.Name, Content: sharedvalues.Print(input), Changed: true}
	if err = workspaces.NewBindings(r.Context(), m.DB, input.Bindings, input.Bindings, place); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	resolved, err := m.resolveInput(r.Context(), input)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	config, err := replacementConfig(old, resolved)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	pinBindings(input, config)
	payload := containerExecution{Input: input, Environment: env, TLS: tls, Config: config, Original: old, Revision: revision(old)}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "container.replace", containerResource(env.Endpoint), input.Name+" · "+env.Name, payload)
	if err == nil {
		platform.Audit(m.DB, r, "volume.attach", env.ID+"/"+volume+"/"+input.Name, "success")
	}
	jobs.Accepted(w, j, err)
}
