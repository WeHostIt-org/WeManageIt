package swarm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/settings"
	"wemanageit/internal/platform"
)

func (m *Module) registerServices(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/swarms/{id}/services", m.listServices)
	mux.HandleFunc("POST /api/swarms/{id}/services", m.createService)
	mux.HandleFunc("GET /api/swarms/{id}/services/{service}", m.service)
	mux.HandleFunc("PUT /api/swarms/{id}/services/{service}", m.updateService)
	mux.HandleFunc("DELETE /api/swarms/{id}/services/{service}", m.removeService)
	mux.HandleFunc("GET /api/swarms/{id}/services/{service}/inspect", m.inspectService)
	mux.HandleFunc("GET /api/swarms/{id}/services/{service}/logs", m.serviceLogs)
	mux.HandleFunc("POST /api/swarms/{id}/services/{service}/scale", m.scaleService)
	mux.HandleFunc("POST /api/swarms/{id}/services/{service}/restart", m.restartService)
	mux.HandleFunc("POST /api/swarms/{id}/services/{service}/rollback", m.rollbackService)
	mux.HandleFunc("GET /api/swarms/{id}/tasks", m.listTasks)
}

// StackLabel names the stack a service, network, config or secret was
// deployed with by docker stack deploy.
const StackLabel = "com.docker.stack.namespace"

// Service is one row of the services list.
type Service struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Image string `json:"image"`
	// Mode is replicated, global, replicated-job or global-job.
	Mode     string `json:"mode"`
	Replicas *int   `json:"replicas,omitempty"`
	// Running, Desired and Completed are Docker's task counts.
	Running      int               `json:"running"`
	Desired      int               `json:"desired"`
	Completed    int               `json:"completed"`
	Ports        []ServicePort     `json:"ports"`
	Stack        string            `json:"stack,omitempty"`
	Labels       map[string]string `json:"labels"`
	UpdateState  string            `json:"updateState,omitempty"`
	UpdateDetail string            `json:"updateDetail,omitempty"`
	// Rollback is whether there is a previous definition to roll back to.
	Rollback  bool   `json:"rollback"`
	Version   int    `json:"version"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// ServicePort publishes a container port.
type ServicePort struct {
	Target    int    `json:"target"`
	Published int    `json:"published,omitempty"`
	Protocol  string `json:"protocol"`
	// Mode is ingress (routing mesh, every node) or host (the node running
	// the task).
	Mode string `json:"mode"`
}

// ServiceNetwork attaches a service to a network.
type ServiceNetwork struct {
	Target  string   `json:"target"`
	Aliases []string `json:"aliases,omitempty"`
}

// ServiceMount mounts a volume, a host path or a tmpfs into each task.
type ServiceMount struct {
	// Type is volume, bind, tmpfs or cluster (a CSI cluster volume).
	Type     string `json:"type"`
	Source   string `json:"source,omitempty"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

// FileReference attaches a config or secret to a service as a file.
type FileReference struct {
	// Name is the config or secret's name (or ID).
	Name string `json:"name"`
	// Target is the file's path in the container; configs default to
	// /<name>, secrets to /run/secrets/<name>.
	Target string `json:"target,omitempty"`
	UID    string `json:"uid,omitempty"`
	GID    string `json:"gid,omitempty"`
	// Mode is the file mode in octal, such as 0444.
	Mode string `json:"mode,omitempty"`
}

// Placement decides which nodes run a service's tasks.
type Placement struct {
	// Constraints such as node.role==worker or node.labels.zone==a.
	Constraints []string `json:"constraints"`
	// Preferences spread tasks over a node label, such as
	// node.labels.zone.
	Preferences []string `json:"preferences"`
	// MaxReplicas limits tasks per node; 0 is no limit.
	MaxReplicas int `json:"maxReplicas"`
}

// Resources limit and reserve CPU and memory per task.
type Resources struct {
	CPULimit          float64 `json:"cpuLimit"`
	MemoryLimit       int64   `json:"memoryLimit"`
	CPUReservation    float64 `json:"cpuReservation"`
	MemoryReservation int64   `json:"memoryReservation"`
	PidsLimit         int64   `json:"pidsLimit"`
}

// RestartPolicy restarts tasks.
type RestartPolicy struct {
	// Condition is none, on-failure or any.
	Condition   string `json:"condition"`
	Delay       string `json:"delay,omitempty"`
	MaxAttempts int    `json:"maxAttempts"`
	Window      string `json:"window,omitempty"`
}

// UpdatePolicy rolls out changes (and rollbacks).
type UpdatePolicy struct {
	Parallelism int    `json:"parallelism"`
	Delay       string `json:"delay,omitempty"`
	// FailureAction is pause, continue or rollback.
	FailureAction string `json:"failureAction,omitempty"`
	Monitor       string `json:"monitor,omitempty"`
	// Order is stop-first or start-first.
	Order string `json:"order,omitempty"`
}

// ServiceInput creates or changes a service. On a change, settings this
// form does not cover (health checks, DNS, hosts and others) are kept.
type ServiceInput struct {
	Name  string `json:"name"`
	Image string `json:"image"`
	// Mode is replicated (default), global, replicated-job or global-job.
	Mode            string            `json:"mode"`
	Replicas        *int              `json:"replicas,omitempty"`
	Command         []string          `json:"command"`
	Args            []string          `json:"args"`
	Env             []string          `json:"env"`
	Workdir         string            `json:"workdir"`
	User            string            `json:"user"`
	Labels          map[string]string `json:"labels"`
	ContainerLabels map[string]string `json:"containerLabels"`
	Ports           []ServicePort     `json:"ports"`
	Networks        []ServiceNetwork  `json:"networks"`
	Mounts          []ServiceMount    `json:"mounts"`
	Configs         []FileReference   `json:"configs"`
	Secrets         []FileReference   `json:"secrets"`
	Placement       Placement         `json:"placement"`
	Resources       Resources         `json:"resources"`
	Restart         RestartPolicy     `json:"restart"`
	Update          UpdatePolicy      `json:"update"`
	Rollback        UpdatePolicy      `json:"rollback"`
	// Version is the service's version when changing it.
	Version int `json:"version"`
}

var (
	serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
	constraint  = regexp.MustCompile(`^[A-Za-z0-9_.\-]+ *(==|!=) *[^\s].{0,255}$`)
	descriptor  = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,128}$`)
	envEntry    = regexp.MustCompile(`^[^=\x00]+=`)
	fileMode    = regexp.MustCompile(`^0?[0-7]{3}$`)
	idText      = regexp.MustCompile(`^[0-9]{1,10}$`)
)

func duration(name, v string) error {
	if v == "" {
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 || d > 24*time.Hour {
		return fmt.Errorf("%s must be a duration such as 10s or 2m", name)
	}
	return nil
}

func nanos(v string) int64 {
	d, _ := time.ParseDuration(v)
	return int64(d)
}

func durationText(n any) string {
	f, ok := n.(float64)
	if !ok || f <= 0 {
		return ""
	}
	return time.Duration(int64(f)).String()
}

func (p UpdatePolicy) validate(name string) error {
	if p.Parallelism < 0 || p.Parallelism > 1000 {
		return errors.New(name + " parallelism must be 0–1000")
	}
	switch p.FailureAction {
	case "", "pause", "continue", "rollback":
	default:
		return errors.New(name + " failure action is pause, continue or rollback")
	}
	switch p.Order {
	case "", "stop-first", "start-first":
	default:
		return errors.New(name + " order is stop-first or start-first")
	}
	if err := duration(name+" delay", p.Delay); err != nil {
		return err
	}
	return duration(name+" monitor", p.Monitor)
}

func (r FileReference) validate(kind string) error {
	if !objectRef.MatchString(r.Name) {
		return fmt.Errorf("Choose a %s by name", kind)
	}
	if r.Target != "" && (len(r.Target) > 512 || strings.ContainsAny(r.Target, "\x00\r\n")) {
		return fmt.Errorf("The %s file path for %s is not valid", kind, r.Name)
	}
	if r.Mode != "" && !fileMode.MatchString(r.Mode) {
		return fmt.Errorf("The %s file mode for %s must be octal, such as 0444", kind, r.Name)
	}
	for _, id := range []string{r.UID, r.GID} {
		if id != "" && !idText.MatchString(id) {
			return fmt.Errorf("The %s owner for %s must be numeric", kind, r.Name)
		}
	}
	return nil
}

func (in *ServiceInput) validate() error {
	in.Name, in.Image = strings.TrimSpace(in.Name), strings.TrimSpace(in.Image)
	if !serviceName.MatchString(in.Name) {
		return errors.New("Use a service name of letters, digits, ., _ and - (up to 63)")
	}
	if in.Image == "" || len(in.Image) > 512 || strings.ContainsAny(in.Image, " \t\r\n") {
		return errors.New("Image is required and must not contain whitespace")
	}
	switch in.Mode {
	case "":
		in.Mode = "replicated"
	case "replicated", "global", "replicated-job", "global-job":
	default:
		return errors.New("Mode is replicated, global, replicated-job or global-job")
	}
	if in.Replicas != nil && (*in.Replicas < 0 || *in.Replicas > 1000) {
		return errors.New("Replicas must be 0–1000")
	}
	if len(in.Env) > 200 || len(in.Command) > 64 || len(in.Args) > 256 {
		return errors.New("Too many environment values or command arguments")
	}
	for _, e := range in.Env {
		if !envEntry.MatchString(e) || len(e) > 32<<10 {
			return fmt.Errorf("Write environment values as NAME=value: %q", strings.SplitN(e, "=", 2)[0])
		}
	}
	for _, s := range append(append([]string{}, in.Command...), in.Args...) {
		if strings.ContainsRune(s, 0) || len(s) > 8<<10 {
			return errors.New("A command argument is not valid")
		}
	}
	if len(in.Workdir) > 512 || len(in.User) > 128 || strings.ContainsAny(in.Workdir+in.User, "\x00\r\n") {
		return errors.New("Working directory or user is not valid")
	}
	if err := validLabels(in.Labels); err != nil {
		return err
	}
	if err := validLabels(in.ContainerLabels); err != nil {
		return err
	}
	if len(in.Ports) > 64 || len(in.Networks) > 16 || len(in.Mounts) > 64 || len(in.Configs) > 64 || len(in.Secrets) > 64 {
		return errors.New("Too many ports, networks, mounts, configs or secrets")
	}
	for i := range in.Ports {
		p := &in.Ports[i]
		if p.Protocol == "" {
			p.Protocol = "tcp"
		}
		if p.Mode == "" {
			p.Mode = "ingress"
		}
		if p.Target < 1 || p.Target > 65535 || p.Published < 0 || p.Published > 65535 {
			return errors.New("Ports must be 1–65535")
		}
		if p.Protocol != "tcp" && p.Protocol != "udp" && p.Protocol != "sctp" {
			return errors.New("Port protocol is tcp, udp or sctp")
		}
		if p.Mode != "ingress" && p.Mode != "host" {
			return errors.New("Port mode is ingress or host")
		}
	}
	for _, n := range in.Networks {
		if !objectRef.MatchString(n.Target) || len(n.Aliases) > 16 {
			return errors.New("Choose networks by name (with at most 16 aliases)")
		}
		for _, a := range n.Aliases {
			if !serviceName.MatchString(a) {
				return errors.New("Invalid network alias " + a)
			}
		}
	}
	for i := range in.Mounts {
		mt := &in.Mounts[i]
		if mt.Type == "" {
			mt.Type = "volume"
		}
		if !strings.HasPrefix(mt.Target, "/") || len(mt.Target) > 512 || strings.ContainsAny(mt.Target, "\x00\r\n") {
			return errors.New("Mount targets must be absolute paths in the container")
		}
		switch mt.Type {
		case "volume", "cluster":
			if mt.Source != "" && !objectRef.MatchString(mt.Source) {
				return errors.New("Volume names use letters, digits, ., _ and -")
			}
			if mt.Type == "cluster" && mt.Source == "" {
				return errors.New("Cluster volume mounts name their volume")
			}
		case "bind":
			if !strings.HasPrefix(mt.Source, "/") || len(mt.Source) > 512 || strings.ContainsAny(mt.Source, "\x00\r\n") {
				return errors.New("Bind mounts need an absolute host path")
			}
		case "tmpfs":
			mt.Source = ""
		default:
			return errors.New("Mount type is volume, bind, tmpfs or cluster")
		}
	}
	for _, r := range in.Configs {
		if err := r.validate("config"); err != nil {
			return err
		}
	}
	for _, r := range in.Secrets {
		if err := r.validate("secret"); err != nil {
			return err
		}
	}
	pl := in.Placement
	if len(pl.Constraints) > 32 || len(pl.Preferences) > 8 || pl.MaxReplicas < 0 || pl.MaxReplicas > 1000 {
		return errors.New("Use at most 32 constraints, 8 spread preferences and up to 1000 tasks per node")
	}
	for _, c := range pl.Constraints {
		if !constraint.MatchString(c) {
			return fmt.Errorf("Write constraints as attribute==value or attribute!=value, such as node.role==worker: %q", c)
		}
	}
	for _, p := range pl.Preferences {
		if !descriptor.MatchString(p) {
			return fmt.Errorf("Spread preferences name a node attribute, such as node.labels.zone: %q", p)
		}
	}
	rs := in.Resources
	if rs.CPULimit < 0 || rs.CPULimit > 1024 || rs.CPUReservation < 0 || rs.CPUReservation > 1024 || rs.MemoryLimit < 0 || rs.MemoryReservation < 0 || rs.PidsLimit < 0 {
		return errors.New("Resources must be positive (at most 1024 CPUs)")
	}
	if (rs.CPULimit > 0 && rs.CPUReservation > rs.CPULimit) || (rs.MemoryLimit > 0 && rs.MemoryReservation > rs.MemoryLimit) {
		return errors.New("Reservations cannot exceed limits")
	}
	if rs.MemoryLimit > 0 && rs.MemoryLimit < 6<<20 {
		return errors.New("Memory limits start at 6 MiB")
	}
	switch in.Restart.Condition {
	case "", "none", "on-failure", "any":
	default:
		return errors.New("Restart condition is none, on-failure or any")
	}
	if in.Restart.MaxAttempts < 0 || in.Restart.MaxAttempts > 1000 {
		return errors.New("Restart attempts must be 0–1000")
	}
	if err := duration("Restart delay", in.Restart.Delay); err != nil {
		return err
	}
	if err := duration("Restart window", in.Restart.Window); err != nil {
		return err
	}
	if err := in.Update.validate("Update"); err != nil {
		return err
	}
	return in.Rollback.validate("Rollback")
}

func obj(m map[string]any, key string) map[string]any {
	v, ok := m[key].(map[string]any)
	if !ok {
		v = map[string]any{}
		m[key] = v
	}
	return v
}

func setOrDelete(m map[string]any, key string, v any, empty bool) {
	if empty {
		delete(m, key)
		return
	}
	m[key] = v
}

func policy(p UpdatePolicy) map[string]any {
	out := map[string]any{"Parallelism": p.Parallelism}
	if p.Delay != "" {
		out["Delay"] = nanos(p.Delay)
	}
	if p.FailureAction != "" {
		out["FailureAction"] = p.FailureAction
	}
	if p.Monitor != "" {
		out["Monitor"] = nanos(p.Monitor)
	}
	if p.Order != "" {
		out["Order"] = p.Order
	}
	return out
}

// references resolves config or secret names to Docker's references,
// which need their IDs.
type resolver func(kind, name string) (id, resolved string, err error)

// apply writes the form onto a service spec, keeping what the form does
// not cover.
func (in ServiceInput) apply(spec map[string]any, resolve resolver) error {
	spec["Name"] = in.Name
	spec["Labels"] = in.Labels
	tt := obj(spec, "TaskTemplate")
	cs := obj(tt, "ContainerSpec")
	cs["Image"] = in.Image
	setOrDelete(cs, "Command", in.Command, len(in.Command) == 0)
	setOrDelete(cs, "Args", in.Args, len(in.Args) == 0)
	setOrDelete(cs, "Env", in.Env, len(in.Env) == 0)
	setOrDelete(cs, "Dir", in.Workdir, in.Workdir == "")
	setOrDelete(cs, "User", in.User, in.User == "")
	setOrDelete(cs, "Labels", in.ContainerLabels, len(in.ContainerLabels) == 0)
	mounts := []any{}
	for _, mt := range in.Mounts {
		mount := map[string]any{"Type": mt.Type, "Target": mt.Target, "ReadOnly": mt.ReadOnly}
		if mt.Source != "" {
			mount["Source"] = mt.Source
		}
		mounts = append(mounts, mount)
	}
	setOrDelete(cs, "Mounts", mounts, len(mounts) == 0)
	for _, kind := range []string{"config", "secret"} {
		refs, key := in.Configs, "Configs"
		if kind == "secret" {
			refs, key = in.Secrets, "Secrets"
		}
		out := []any{}
		for _, r := range refs {
			id, name, err := resolve(kind, r.Name)
			if err != nil {
				return err
			}
			target := r.Target
			if target == "" {
				target = "/" + name
				if kind == "secret" {
					target = name
				}
			}
			mode := uint64(0o444)
			if r.Mode != "" {
				mode, _ = strconv.ParseUint(r.Mode, 8, 32)
			}
			uid, gid := r.UID, r.GID
			if uid == "" {
				uid = "0"
			}
			if gid == "" {
				gid = "0"
			}
			idKey, nameKey := "ConfigID", "ConfigName"
			if kind == "secret" {
				idKey, nameKey = "SecretID", "SecretName"
			}
			out = append(out, map[string]any{idKey: id, nameKey: name, "File": map[string]any{"Name": target, "UID": uid, "GID": gid, "Mode": mode}})
		}
		setOrDelete(cs, key, out, len(out) == 0)
	}
	rs := in.Resources
	limits, reservations := map[string]any{}, map[string]any{}
	if rs.CPULimit > 0 {
		limits["NanoCPUs"] = int64(rs.CPULimit * 1e9)
	}
	if rs.MemoryLimit > 0 {
		limits["MemoryBytes"] = rs.MemoryLimit
	}
	if rs.PidsLimit > 0 {
		limits["Pids"] = rs.PidsLimit
	}
	if rs.CPUReservation > 0 {
		reservations["NanoCPUs"] = int64(rs.CPUReservation * 1e9)
	}
	if rs.MemoryReservation > 0 {
		reservations["MemoryBytes"] = rs.MemoryReservation
	}
	resources := obj(tt, "Resources")
	setOrDelete(resources, "Limits", limits, len(limits) == 0)
	setOrDelete(resources, "Reservations", reservations, len(reservations) == 0)
	placement := obj(tt, "Placement")
	setOrDelete(placement, "Constraints", in.Placement.Constraints, len(in.Placement.Constraints) == 0)
	prefs := []any{}
	for _, p := range in.Placement.Preferences {
		prefs = append(prefs, map[string]any{"Spread": map[string]any{"SpreadDescriptor": p}})
	}
	setOrDelete(placement, "Preferences", prefs, len(prefs) == 0)
	setOrDelete(placement, "MaxReplicas", in.Placement.MaxReplicas, in.Placement.MaxReplicas == 0)
	restart := map[string]any{}
	if in.Restart.Condition != "" {
		restart["Condition"] = in.Restart.Condition
	}
	if in.Restart.Delay != "" {
		restart["Delay"] = nanos(in.Restart.Delay)
	}
	if in.Restart.MaxAttempts > 0 {
		restart["MaxAttempts"] = in.Restart.MaxAttempts
	}
	if in.Restart.Window != "" {
		restart["Window"] = nanos(in.Restart.Window)
	}
	setOrDelete(tt, "RestartPolicy", restart, len(restart) == 0)
	networks := []any{}
	for _, n := range in.Networks {
		net := map[string]any{"Target": n.Target}
		if len(n.Aliases) > 0 {
			net["Aliases"] = n.Aliases
		}
		networks = append(networks, net)
	}
	setOrDelete(tt, "Networks", networks, len(networks) == 0)
	delete(spec, "Networks")
	replicas := 1
	if in.Replicas != nil {
		replicas = *in.Replicas
	}
	switch in.Mode {
	case "replicated":
		spec["Mode"] = map[string]any{"Replicated": map[string]any{"Replicas": replicas}}
	case "global":
		spec["Mode"] = map[string]any{"Global": map[string]any{}}
	case "replicated-job":
		spec["Mode"] = map[string]any{"ReplicatedJob": map[string]any{"MaxConcurrent": replicas, "TotalCompletions": replicas}}
	case "global-job":
		spec["Mode"] = map[string]any{"GlobalJob": map[string]any{}}
	}
	spec["UpdateConfig"] = policy(in.Update)
	spec["RollbackConfig"] = policy(in.Rollback)
	ports := []any{}
	for _, p := range in.Ports {
		port := map[string]any{"Protocol": p.Protocol, "TargetPort": p.Target, "PublishMode": p.Mode}
		if p.Published > 0 {
			port["PublishedPort"] = p.Published
		}
		ports = append(ports, port)
	}
	endpoint := obj(spec, "EndpointSpec")
	setOrDelete(endpoint, "Ports", ports, len(ports) == 0)
	return nil
}

// rawService is Docker's service object.
type rawService struct {
	// image is what the service ran when it was read; Spec may be changed.
	image   string
	ID      string
	Version struct{ Index int }
	Spec    map[string]any
	// PreviousSpec is there after an update, so a rollback is possible.
	PreviousSpec  map[string]any
	CreatedAt     string
	UpdatedAt     string
	ServiceStatus *struct {
		RunningTasks   int
		DesiredTasks   int
		CompletedTasks int
	}
	UpdateStatus *struct {
		State   string
		Message string
	}
}

func str(v any) string { s, _ := v.(string); return s }

func strs(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func labels(v any) map[string]string {
	out := map[string]string{}
	m, _ := v.(map[string]any)
	for k, val := range m {
		out[k] = str(val)
	}
	return out
}

func num(v any) int {
	f, _ := v.(float64)
	return int(f)
}

func mode(spec map[string]any) (string, *int) {
	m, _ := spec["Mode"].(map[string]any)
	switch {
	case m["Global"] != nil:
		return "global", nil
	case m["ReplicatedJob"] != nil:
		n := num(m["ReplicatedJob"].(map[string]any)["TotalCompletions"])
		return "replicated-job", &n
	case m["GlobalJob"] != nil:
		return "global-job", nil
	}
	rep, _ := m["Replicated"].(map[string]any)
	n := 1
	if r, ok := rep["Replicas"]; ok {
		n = num(r)
	}
	return "replicated", &n
}

func (r rawService) row() Service {
	spec := r.Spec
	tt, _ := spec["TaskTemplate"].(map[string]any)
	cs, _ := tt["ContainerSpec"].(map[string]any)
	s := Service{ID: r.ID, Name: str(spec["Name"]), Image: str(cs["Image"]), Labels: labels(spec["Labels"]), Version: r.Version.Index,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, Rollback: r.PreviousSpec != nil, Ports: []ServicePort{}}
	s.Mode, s.Replicas = mode(spec)
	s.Stack = s.Labels[StackLabel]
	if r.ServiceStatus != nil {
		s.Running, s.Desired, s.Completed = r.ServiceStatus.RunningTasks, r.ServiceStatus.DesiredTasks, r.ServiceStatus.CompletedTasks
	}
	if r.UpdateStatus != nil {
		s.UpdateState, s.UpdateDetail = r.UpdateStatus.State, r.UpdateStatus.Message
	}
	endpoint, _ := spec["EndpointSpec"].(map[string]any)
	for _, pm := range anyList(endpoint["Ports"]) {
		s.Ports = append(s.Ports, ServicePort{Target: num(pm["TargetPort"]), Published: num(pm["PublishedPort"]), Protocol: str(pm["Protocol"]), Mode: str(pm["PublishMode"])})
	}
	return s
}

// input reads a service spec back into the form.
func input(r rawService) ServiceInput {
	spec := r.Spec
	tt, _ := spec["TaskTemplate"].(map[string]any)
	cs, _ := tt["ContainerSpec"].(map[string]any)
	in := ServiceInput{Name: str(spec["Name"]), Image: str(cs["Image"]), Command: strs(cs["Command"]), Args: strs(cs["Args"]), Env: strs(cs["Env"]),
		Workdir: str(cs["Dir"]), User: str(cs["User"]), Labels: labels(spec["Labels"]), ContainerLabels: labels(cs["Labels"]), Version: r.Version.Index,
		Ports: []ServicePort{}, Networks: []ServiceNetwork{}, Mounts: []ServiceMount{}, Configs: []FileReference{}, Secrets: []FileReference{}}
	in.Mode, in.Replicas = mode(spec)
	for _, mt := range anyList(cs["Mounts"]) {
		in.Mounts = append(in.Mounts, ServiceMount{Type: str(mt["Type"]), Source: str(mt["Source"]), Target: str(mt["Target"]), ReadOnly: mt["ReadOnly"] == true})
	}
	for _, kind := range []string{"Config", "Secret"} {
		for _, ref := range anyList(cs[kind+"s"]) {
			file, _ := ref["File"].(map[string]any)
			fr := FileReference{Name: str(ref[kind+"Name"]), Target: str(file["Name"]), UID: str(file["UID"]), GID: str(file["GID"])}
			if m, ok := file["Mode"].(float64); ok {
				fr.Mode = fmt.Sprintf("%04o", int(m))
			}
			if kind == "Config" {
				in.Configs = append(in.Configs, fr)
			} else {
				in.Secrets = append(in.Secrets, fr)
			}
		}
	}
	nets := anyList(tt["Networks"])
	if len(nets) == 0 {
		nets = anyList(spec["Networks"])
	}
	for _, n := range nets {
		in.Networks = append(in.Networks, ServiceNetwork{Target: str(n["Target"]), Aliases: strs(n["Aliases"])})
	}
	res, _ := tt["Resources"].(map[string]any)
	lim, _ := res["Limits"].(map[string]any)
	resv, _ := res["Reservations"].(map[string]any)
	f := func(m map[string]any, k string) float64 { v, _ := m[k].(float64); return v }
	in.Resources = Resources{CPULimit: f(lim, "NanoCPUs") / 1e9, MemoryLimit: int64(f(lim, "MemoryBytes")), PidsLimit: int64(f(lim, "Pids")),
		CPUReservation: f(resv, "NanoCPUs") / 1e9, MemoryReservation: int64(f(resv, "MemoryBytes"))}
	pl, _ := tt["Placement"].(map[string]any)
	in.Placement = Placement{Constraints: strs(pl["Constraints"]), Preferences: []string{}, MaxReplicas: num(pl["MaxReplicas"])}
	for _, p := range anyList(pl["Preferences"]) {
		if spread, ok := p["Spread"].(map[string]any); ok {
			in.Placement.Preferences = append(in.Placement.Preferences, str(spread["SpreadDescriptor"]))
		}
	}
	rp, _ := tt["RestartPolicy"].(map[string]any)
	in.Restart = RestartPolicy{Condition: str(rp["Condition"]), Delay: durationText(rp["Delay"]), MaxAttempts: num(rp["MaxAttempts"]), Window: durationText(rp["Window"])}
	read := func(v any) UpdatePolicy {
		m, _ := v.(map[string]any)
		return UpdatePolicy{Parallelism: num(m["Parallelism"]), Delay: durationText(m["Delay"]), FailureAction: str(m["FailureAction"]), Monitor: durationText(m["Monitor"]), Order: str(m["Order"])}
	}
	in.Update, in.Rollback = read(spec["UpdateConfig"]), read(spec["RollbackConfig"])
	endpoint, _ := spec["EndpointSpec"].(map[string]any)
	for _, p := range anyList(endpoint["Ports"]) {
		in.Ports = append(in.Ports, ServicePort{Target: num(p["TargetPort"]), Published: num(p["PublishedPort"]), Protocol: str(p["Protocol"]), Mode: str(p["PublishMode"])})
	}
	return in
}

func anyList(v any) []map[string]any {
	list, _ := v.([]any)
	out := []map[string]any{}
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (m *Module) services(ctx context.Context, c *Conn) ([]rawService, error) {
	var raw []rawService
	if err := call(ctx, c.Engine, "GET", "/services?status=true", nil, &raw); err != nil {
		return nil, err
	}
	sort.Slice(raw, func(i, j int) bool { return str(raw[i].Spec["Name"]) < str(raw[j].Spec["Name"]) })
	return raw, nil
}

func (m *Module) listServices(w http.ResponseWriter, r *http.Request) {
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	raw, err := m.services(r.Context(), c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	out := []Service{}
	for _, s := range raw {
		if stack := r.URL.Query().Get("stack"); stack != "" && str(labels(s.Spec["Labels"])[StackLabel]) != stack {
			continue
		}
		out = append(out, s.row())
	}
	platform.JSON(w, 200, out)
}

func servicePath(w http.ResponseWriter, r *http.Request) (string, bool) {
	ref := r.PathValue("service")
	if !objectRef.MatchString(ref) {
		platform.Error(w, 400, "Invalid service")
		return "", false
	}
	return "/services/" + url.PathEscape(ref), true
}

func (m *Module) readService(ctx context.Context, c *Conn, p string) (rawService, error) {
	var s rawService
	err := call(ctx, c.Engine, "GET", p+"?insertDefaults=false", nil, &s)
	s.image = specImage(s.Spec)
	return s, err
}

// Task is one task of a service.
type Task struct {
	ID           string `json:"id"`
	ServiceID    string `json:"serviceId"`
	Service      string `json:"service"`
	Slot         int    `json:"slot,omitempty"`
	NodeID       string `json:"nodeId"`
	Node         string `json:"node"`
	DesiredState string `json:"desiredState"`
	State        string `json:"state"`
	Message      string `json:"message"`
	Error        string `json:"error,omitempty"`
	ContainerID  string `json:"containerId,omitempty"`
	ExitCode     *int   `json:"exitCode,omitempty"`
	Image        string `json:"image"`
	Timestamp    string `json:"timestamp"`
}

type rawTask struct {
	ID           string
	ServiceID    string
	Slot         int
	NodeID       string
	DesiredState string
	CreatedAt    string
	Status       struct {
		Timestamp       string
		State           string
		Message         string
		Err             string
		ContainerStatus *struct {
			ContainerID string
			ExitCode    *int
		}
	}
	Spec struct {
		ContainerSpec struct{ Image string }
	}
}

// tasks lists tasks, newest first, named after their services and nodes.
func (m *Module) tasks(ctx context.Context, c *Conn, service string) ([]Task, error) {
	q := ""
	if service != "" {
		f, _ := json.Marshal(map[string][]string{"service": {service}})
		q = "?filters=" + url.QueryEscape(string(f))
	}
	var raw []rawTask
	if err := call(ctx, c.Engine, "GET", "/tasks"+q, nil, &raw); err != nil {
		return nil, err
	}
	names, hosts := map[string]string{}, map[string]string{}
	var services []rawService
	if call(ctx, c.Engine, "GET", "/services", nil, &services) == nil {
		for _, s := range services {
			names[s.ID] = str(s.Spec["Name"])
		}
	}
	var nodes []rawNode
	if call(ctx, c.Engine, "GET", "/nodes", nil, &nodes) == nil {
		for _, n := range nodes {
			hosts[n.ID] = n.Description.Hostname
		}
	}
	out := []Task{}
	for _, t := range raw {
		task := Task{ID: t.ID, ServiceID: t.ServiceID, Service: names[t.ServiceID], Slot: t.Slot, NodeID: t.NodeID, Node: hosts[t.NodeID], DesiredState: t.DesiredState,
			State: t.Status.State, Message: t.Status.Message, Error: t.Status.Err, Image: t.Spec.ContainerSpec.Image, Timestamp: t.Status.Timestamp}
		if cs := t.Status.ContainerStatus; cs != nil {
			task.ContainerID, task.ExitCode = cs.ContainerID, cs.ExitCode
		}
		out = append(out, task)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		if (out[i].DesiredState == "running") != (out[j].DesiredState == "running") {
			return out[i].DesiredState == "running"
		}
		return out[i].Timestamp > out[j].Timestamp
	})
	return out, nil
}

// TaskSummary counts tasks by state across services.
type TaskSummary struct {
	Tasks []Task `json:"tasks"`
	// States counts current task states (running, failed, complete…);
	// Desired counts desired states.
	States  map[string]int `json:"states"`
	Desired map[string]int `json:"desired"`
}

// listTasks lists every task, or a service's, with counts by state.
func (m *Module) listTasks(w http.ResponseWriter, r *http.Request) {
	service := r.URL.Query().Get("service")
	if service != "" && !objectRef.MatchString(service) {
		platform.Error(w, 400, "Invalid service")
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	list, err := m.tasks(r.Context(), c, service)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	out := TaskSummary{Tasks: []Task{}, States: map[string]int{}, Desired: map[string]int{}}
	state := r.URL.Query().Get("state")
	for _, t := range list {
		out.States[t.State]++
		out.Desired[t.DesiredState]++
		if state == "" || t.State == state || (state == "current" && t.DesiredState != "shutdown") {
			out.Tasks = append(out.Tasks, t)
		}
	}
	platform.JSON(w, 200, out)
}

// ServiceDetail is a service with its form and tasks.
type ServiceDetail struct {
	Service
	Input ServiceInput `json:"input"`
	Tasks []Task       `json:"tasks"`
}

func (m *Module) service(w http.ResponseWriter, r *http.Request) {
	p, ok := servicePath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	s, err := m.readService(r.Context(), c, p)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	// The single-service read has no status; take it from the list.
	if all, err := m.services(r.Context(), c); err == nil {
		for _, x := range all {
			if x.ID == s.ID {
				s.ServiceStatus = x.ServiceStatus
			}
		}
	}
	tasks, err := m.tasks(r.Context(), c, s.ID)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	in := input(s)
	if platform.CurrentUser(r).Role != "admin" {
		for i, e := range in.Env {
			name, _, _ := strings.Cut(e, "=")
			in.Env[i] = name + "=" + containers.Masked
		}
	}
	platform.JSON(w, 200, ServiceDetail{Service: s.row(), Input: in, Tasks: tasks})
}

// inspectService returns Docker's raw service object, with environment
// values masked for people who are not administrators.
func (m *Module) inspectService(w http.ResponseWriter, r *http.Request) {
	p, ok := servicePath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var raw map[string]any
	if err := call(r.Context(), c.Engine, "GET", p, nil, &raw); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if platform.CurrentUser(r).Role != "admin" {
		for _, key := range []string{"Spec", "PreviousSpec"} {
			spec, _ := raw[key].(map[string]any)
			tt, _ := spec["TaskTemplate"].(map[string]any)
			if cs, ok := tt["ContainerSpec"].(map[string]any); ok {
				containers.MaskEnvironment(map[string]any{"Config": cs})
			}
		}
	}
	platform.JSON(w, 200, raw)
}

// rawObject is a Swarm config or secret.
type rawObject struct {
	ID        string
	Version   struct{ Index int }
	CreatedAt string
	UpdatedAt string
	Spec      struct {
		Name       string
		Labels     map[string]string
		Data       string
		Templating *struct{ Name string }
		Driver     *struct{ Name string }
	}
}

// resolver looks up configs and secrets by name for service references.
func (m *Module) resolver(ctx context.Context, c *Conn) resolver {
	cache := map[string][]rawObject{}
	return func(kind, name string) (string, string, error) {
		list, ok := cache[kind]
		if !ok {
			if err := call(ctx, c.Engine, "GET", "/"+kind+"s", nil, &list); err != nil {
				return "", "", err
			}
			cache[kind] = list
		}
		for _, o := range list {
			if o.ID == name || o.Spec.Name == name {
				return o.ID, o.Spec.Name, nil
			}
		}
		return "", "", &missing{kind: kind, name: name}
	}
}

type missing struct{ kind, name string }

func (e *missing) Error() string {
	return "There is no " + e.kind + " named " + e.name + " in this Swarm"
}

// registryHeader returns X-Registry-Auth for an image, from the
// registries that apply to the manager server.
func (m *Module) registryHeader(ctx context.Context, c *Conn, image string) (http.Header, error) {
	if m.RegistryAuth == nil {
		return nil, nil
	}
	auth, _, err := m.RegistryAuth(ctx, c.Manager.EnvironmentID, image)
	if err != nil || auth == "" {
		return nil, err
	}
	return http.Header{"X-Registry-Auth": {auth}}, nil
}

func (m *Module) createService(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ServiceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	id, warnings, err := m.create(r.Context(), c, in, nil)
	resource := c.Swarm.ID + "/service/" + in.Name
	if err != nil {
		platform.Audit(m.DB, r, "swarm.service.create", resource, "failure")
		var miss *missing
		if errors.As(err, &miss) {
			platform.Error(w, 400, err.Error())
			return
		}
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.service.create", resource, "success")
	platform.JSON(w, 201, map[string]any{"id": id, "warnings": warnings})
}

// create creates a service from the form, onto base (a spec to start from)
// when given.
func (m *Module) create(ctx context.Context, c *Conn, in ServiceInput, base map[string]any) (string, []string, error) {
	spec := base
	if spec == nil {
		spec = map[string]any{}
	}
	if err := in.apply(spec, m.resolver(ctx, c)); err != nil {
		return "", nil, err
	}
	notes, err := m.admitService(ctx, c, in.Name, spec)
	if err != nil {
		return "", nil, err
	}
	if err := m.admitImages(ctx, c, spec, ""); err != nil {
		return "", nil, err
	}
	header, err := m.registryHeader(ctx, c, in.Image)
	if err != nil {
		return "", nil, err
	}
	b, err := c.CallWith(ctx, "POST", "/services/create", spec, header)
	if err != nil {
		return "", nil, err
	}
	var out struct {
		ID       string
		Warnings []string
	}
	_ = json.Unmarshal(b, &out)
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	return out.ID, append(out.Warnings, notes...), nil
}

// update sends a changed spec at the version it was read at.
func (m *Module) update(ctx context.Context, c *Conn, s rawService, spec map[string]any, query string) ([]string, error) {
	// Putting back the previous definition is always possible.
	if query == "" {
		if err := m.admitImages(ctx, c, spec, s.image); err != nil {
			return nil, err
		}
	}
	header, err := m.registryHeader(ctx, c, specImage(spec))
	if err != nil {
		return nil, err
	}
	b, err := c.CallWith(ctx, "POST", "/services/"+url.PathEscape(s.ID)+"/update?version="+strconv.Itoa(s.Version.Index)+query, spec, header)
	if err != nil {
		return nil, err
	}
	var out struct{ Warnings []string }
	_ = json.Unmarshal(b, &out)
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	return out.Warnings, nil
}

func (m *Module) updateService(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := servicePath(w, r)
	if !ok {
		return
	}
	var in ServiceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	s, err := m.readService(r.Context(), c, p)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if in.Version != s.Version.Index {
		platform.Error(w, 409, "This service changed since it was read; reload it and try again")
		return
	}
	// Masked environment values keep what the service has.
	current := input(s)
	for i, e := range in.Env {
		name, value, _ := strings.Cut(e, "=")
		if value == containers.Masked {
			for _, old := range current.Env {
				if n, _, _ := strings.Cut(old, "="); n == name {
					in.Env[i] = old
				}
			}
		}
	}
	spec := s.Spec
	if err = in.apply(spec, m.resolver(r.Context(), c)); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	resource := c.Swarm.ID + "/service/" + str(s.Spec["Name"])
	notes, err := m.admitService(r.Context(), c, str(s.Spec["Name"]), spec)
	warnings := []string{}
	if err == nil {
		warnings, err = m.update(r.Context(), c, s, spec, "")
	}
	if err != nil {
		platform.Audit(m.DB, r, "swarm.service.update", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.service.update", resource, "success")
	platform.JSON(w, 200, map[string]any{"warnings": append(warnings, notes...)})
}

func (m *Module) removeService(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := servicePath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	resource := c.Swarm.ID + "/service/" + r.PathValue("service")
	if err := call(r.Context(), c.Engine, "DELETE", p, nil, nil); err != nil {
		platform.Audit(m.DB, r, "swarm.service.remove", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.service.remove", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Scale sets a replicated service's replica count.
type Scale struct {
	Replicas int `json:"replicas"`
}

// operate runs an operator action (scale, restart, rollback) on a service.
func (m *Module) operate(w http.ResponseWriter, r *http.Request, action string, change func(s *rawService) (string, error)) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	p, ok := servicePath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	s, err := m.readService(r.Context(), c, p)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	query, err := change(&s)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	resource := c.Swarm.ID + "/service/" + str(s.Spec["Name"])
	// Restarting and scaling run what was deployed; a rollback deploys the
	// definition before it.
	notes, warnings := []string{}, []string{}
	if action == "rollback" {
		notes, err = m.admitService(r.Context(), c, str(s.Spec["Name"]), s.PreviousSpec)
	}
	if err == nil {
		warnings, err = m.update(r.Context(), c, s, s.Spec, query)
	}
	if err != nil {
		platform.Audit(m.DB, r, "swarm.service."+action, resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.service."+action, resource, "success")
	platform.JSON(w, 200, map[string]any{"warnings": append(warnings, notes...)})
}

func (m *Module) scaleService(w http.ResponseWriter, r *http.Request) {
	var in Scale
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Replicas < 0 || in.Replicas > 1000 {
		platform.Error(w, 400, "Replicas must be 0–1000")
		return
	}
	m.operate(w, r, "scale", func(s *rawService) (string, error) {
		if mode, _ := mode(s.Spec); mode != "replicated" {
			return "", errors.New("Only replicated services can be scaled; this one is " + mode)
		}
		s.Spec["Mode"] = map[string]any{"Replicated": map[string]any{"Replicas": in.Replicas}}
		return "", nil
	})
}

// restartService replaces every task with the same definition, as
// docker service update --force does.
func (m *Module) restartService(w http.ResponseWriter, r *http.Request) {
	m.operate(w, r, "restart", func(s *rawService) (string, error) {
		tt := obj(s.Spec, "TaskTemplate")
		tt["ForceUpdate"] = num(tt["ForceUpdate"]) + 1
		return "", nil
	})
}

// rollbackService returns to the definition before the last update.
func (m *Module) rollbackService(w http.ResponseWriter, r *http.Request) {
	m.operate(w, r, "rollback", func(s *rawService) (string, error) {
		if s.PreviousSpec == nil {
			return "", errors.New("This service has no previous definition to roll back to")
		}
		return "&rollback=previous", nil
	})
}

// serviceLogs reads a service's logs from all its tasks, each line named
// after its task and node, with the same options as container logs.
func (m *Module) serviceLogs(w http.ResponseWriter, r *http.Request) {
	p, ok := servicePath(w, r)
	if !ok {
		return
	}
	if _, ok := settings.Require(w, r, m.DB, func(g settings.General) string { return g.LogsRole }, "Logs"); !ok {
		return
	}
	o, err := containers.ParseLogOptions(r.URL.Query())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	s, err := m.readService(r.Context(), c, p)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if tt, _ := s.Spec["TaskTemplate"].(map[string]any); tt != nil {
		if ld, _ := tt["LogDriver"].(map[string]any); ld != nil {
			if d := str(ld["Name"]); d != "" && d != "json-file" && d != "local" && d != "journald" {
				platform.Error(w, 409, "This service logs with the "+d+" driver, which docker service logs cannot read")
				return
			}
		}
	}
	b, err := c.Call(r.Context(), "GET", p+"/logs?details=true&"+o.Query(), nil)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	tasks, _ := m.tasks(r.Context(), c, s.ID)
	names := map[string]string{}
	for _, t := range tasks {
		names[t.ID] = fmt.Sprintf("%s.%d@%s", str(s.Spec["Name"]), t.Slot, t.Node)
		if t.Slot == 0 {
			names[t.ID] = fmt.Sprintf("%s@%s", str(s.Spec["Name"]), t.Node)
		}
	}
	text := strings.TrimRight(containers.DecodeLogs(b), "\n")
	lines := []containers.LogLine{}
	if text != "" {
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSuffix(line, "\r")
			at, rest, ok := strings.Cut(line, " ")
			if !ok || len(at) < 20 || at[4] != '-' {
				at, rest = "", line
			}
			prefix := ""
			// details=true puts com.docker.swarm.* attributes before the text.
			if attrs, msg, ok := strings.Cut(rest, " "); ok && strings.Contains(attrs, "com.docker.swarm.") {
				rest = msg
				for _, kv := range strings.Split(attrs, ",") {
					if k, v, _ := strings.Cut(kv, "="); k == "com.docker.swarm.task.id" {
						prefix = names[v]
						if prefix == "" {
							prefix = path.Base(v)
						}
					}
				}
			}
			lines = append(lines, containers.LogLine{At: at, Prefix: prefix, Text: rest})
		}
	}
	platform.JSON(w, 200, containers.FormatLogs(lines, o, len(lines) >= o.Tail))
}
