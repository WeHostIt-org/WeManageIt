package containers

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/statecache"
	"wemanageit/internal/sharedvalues"
	"wemanageit/internal/tenancy/workload"
)

type Module struct {
	// RecordingRequired says whether everything on a Server must be
	// recorded (remote.Module.RequiredOn): commands and consoles that cannot
	// be recorded are refused then. Nil means never.
	RecordingRequired func(ctx context.Context, environmentID string) (bool, error)
	// WayIn holds this way onto a Server to the access policies of its own
	// connection (remote.Module.WayIn): an error refuses it.
	WayIn        func(r *http.Request, environmentID string) error
	locks        sync.Map
	Jobs         *jobs.Module
	DB           *pgxpool.Pool
	Environments *environments.Module
	// RegistryAuth returns the X-Registry-Auth header and registry name for a pull.
	RegistryAuth func(ctx context.Context, environmentID, image string) (string, string, error)
	// RemoteDigest returns the digest a registry serves for an image tag.
	RemoteDigest func(ctx context.Context, environmentID, image string) (string, error)
	// Guard refuses manual changes to containers deployed only from Git.
	Guard platform.Guard
	// BuildImage returns the image a saved build last produced, checking
	// that the environment can run it.
	BuildImage func(ctx context.Context, buildID, environmentID string) (string, error)
	// Gate, when set, checks an image against the vulnerability policy
	// before a container is created from it.
	Gate func(ctx context.Context, env environments.Environment, container, image string, out io.Writer) error
	// Admit, when set, checks an image by the supply chain rules after Gate.
	// It answers the ID of the content it checked: what is created must have
	// it. An empty ID holds to nothing.
	Admit func(ctx context.Context, env environments.Environment, container, image string, out io.Writer) (string, error)
	// Rules checks a container's whole configuration before it is created
	// (deploy policies).
	Rules func(ctx context.Context, env environments.Environment, name string, config map[string]any, out io.Writer) error
	// State is the cache of Servers' last known state (RegisterState); nil
	// reads every Server live.
	State *statecache.Cache
	// clusters holds each Kubernetes cluster's last known health (health.go).
	clusters clusterHealth
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("image.pull", m.executePull)
	m.Jobs.Handle("image.prune", m.executePrune)
	m.Jobs.Handle("container.create", m.executeContainer)
	m.Jobs.Handle("container.replace", m.executeContainer)
	m.Jobs.Handle("container.exec", m.executeExec)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/definition", m.definition)
	mux.HandleFunc("POST /api/environments/{id}/containers/{container}/replace", m.replace)
	mux.HandleFunc("POST /api/environments/{id}/containers/{container}/duplicate", m.duplicate)
	mux.HandleFunc("POST /api/environments/{id}/images/pull", m.pull)
	mux.HandleFunc("GET /api/environments/{id}/images", m.listImages)
	mux.HandleFunc("POST /api/environments/{id}/images/prune", m.pruneImages)
	mux.HandleFunc("POST /api/environments/{id}/images/updates", m.checkUpdates)
	mux.HandleFunc("GET /api/environments/{id}/images/{image}/inspect", m.inspectImage)
	mux.HandleFunc("GET /api/environments/{id}/images/{image}/history", m.imageHistory)
	mux.HandleFunc("DELETE /api/environments/{id}/images/{image}", m.removeImage)
	mux.HandleFunc("GET /api/environments/{id}/health", m.health)
	mux.HandleFunc("GET /api/environments/{id}/networks", m.listNetworks)
	mux.HandleFunc("POST /api/environments/{id}/networks", m.createNetwork)
	mux.HandleFunc("POST /api/environments/{id}/networks/prune", m.pruneNetworks)
	mux.HandleFunc("GET /api/environments/{id}/networks/{network}", m.inspectNetwork)
	mux.HandleFunc("DELETE /api/environments/{id}/networks/{network}", m.removeNetwork)
	mux.HandleFunc("POST /api/environments/{id}/networks/{network}/{action}", m.connectNetwork)
	mux.HandleFunc("GET /api/environments/{id}/volumes", m.listVolumes)
	mux.HandleFunc("POST /api/environments/{id}/volumes", m.createVolume)
	mux.HandleFunc("POST /api/environments/{id}/volumes/prune", m.pruneVolumes)
	mux.HandleFunc("GET /api/environments/{id}/volumes/{volume}", m.inspectVolume)
	mux.HandleFunc("DELETE /api/environments/{id}/volumes/{volume}", m.removeVolume)
	mux.HandleFunc("POST /api/environments/{id}/volumes/{volume}/attach", m.attachVolume)
	mux.HandleFunc("GET /api/environments/{id}/containers", m.list)
	mux.HandleFunc("GET /api/environments/{id}/containers/page", m.page)
	mux.HandleFunc("POST /api/environments/{id}/containers", m.create)
	mux.HandleFunc("POST /api/environments/{id}/containers/review", m.reviewCreate)
	mux.HandleFunc("POST /api/environments/{id}/containers/{container}/replace/review", m.reviewReplace)
	mux.HandleFunc("POST /api/environments/{id}/containers/{container}/{action}", m.action)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/logs", m.logs)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/inspect", m.inspect)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/processes", m.processes)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/summary", m.summary)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/removal", m.removal)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/stats", m.stats)
	mux.HandleFunc("GET /api/environments/{id}/stats", m.allStats)
	mux.HandleFunc("POST /api/environments/{id}/containers/{container}/exec", m.runCommand)
}
func (m *Module) engine(w http.ResponseWriter, r *http.Request) *Engine {
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return nil
	}
	engine, err := NewEngine(r.Context(), e, c, m.agentTransport())
	if err != nil {
		platform.Error(w, 502, err.Error())
		return nil
	}
	return engine
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	b, ok := m.state(w, r, StateContainers)
	if !ok {
		return
	}
	rows, err := parseRows(b)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.annotateManagers(r.Context(), r.PathValue("id"), rows)
	platform.JSON(w, 200, rows)
}

var containerID = regexp.MustCompile(`^[a-f0-9]{12,64}$`)

func validID(w http.ResponseWriter, r *http.Request) bool {
	if !containerID.MatchString(r.PathValue("container")) {
		platform.Error(w, 400, "Invalid container ID")
		return false
	}
	return true
}

// signalPattern accepts signal names, with or without SIG, and numbers.
var signalPattern = regexp.MustCompile(`^(SIG)?[A-Z][A-Z0-9+-]{1,11}$|^([1-9]|[1-5][0-9]|6[0-4])$`)

func (m *Module) action(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") || !validID(w, r) {
		return
	}
	action := r.PathValue("action")
	var removal removeOptions
	method := "POST"
	path := "/containers/" + r.PathValue("container") + "/" + action
	switch action {
	case "start", "stop", "restart", "pause", "unpause":
	case "kill":
		// kill sends SIGKILL, or the signal given, such as HUP to reload.
		if sig := r.URL.Query().Get("signal"); sig != "" {
			if !signalPattern.MatchString(sig) {
				platform.Error(w, 400, "Use a signal name such as SIGTERM or HUP, or a number from 1 to 64")
				return
			}
			path += "?signal=" + sig
		}
	case "remove":
		if !platform.RequireRole(w, r, "admin") {
			return
		}
		if !m.removalAllowed(r.Context()) {
			platform.Error(w, 403, "Container removal is disabled in Settings")
			return
		}
		force, err := boolQuery(r, "force")
		if err == nil {
			removal.Volumes, err = boolQuery(r, "volumes")
		}
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		removal.Force = force
	default:
		platform.Error(w, 400, "Unsupported operation")
		return
	}
	env, credentials, err := m.Environments.Get(r.Context(), r.PathValue("id"))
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
	var busy bool
	if err = m.DB.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM jobs WHERE resource=$1 AND state IN ('pending','running'))", containerResource(env.Endpoint)).Scan(&busy); err != nil || busy {
		platform.Error(w, 409, "A container deployment is queued or running on this engine")
		return
	}
	e, err := NewEngine(r.Context(), env, credentials, m.agentTransport())
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer e.Close()
	if action == "remove" {
		m.remove(w, r, e, env.ID, env.Name, removal)
		return
	}
	_, err = e.Call(r.Context(), method, path, nil)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "container."+action, "container:"+env.ID+"/"+auditName(r.Context(), e, r.PathValue("container")), outcome)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

var engineID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

// auditName is the container's name, as the audit trail names it, when a
// request named it by its engine ID: a name still means something once the
// container is replaced.
func auditName(ctx context.Context, e *Engine, container string) string {
	if !engineID.MatchString(container) {
		return container
	}
	raw, err := e.Call(ctx, "GET", "/containers/"+container+"/json", nil)
	if err != nil {
		return container
	}
	var c struct{ Name string }
	if json.Unmarshal(raw, &c) != nil || c.Name == "" {
		return container
	}
	return strings.TrimPrefix(c.Name, "/")
}

type CreateInput struct {
	Bindings map[string]string `json:"bindings,omitempty"`
	Labels   map[string]string `json:"labels"`
	Start    bool              `json:"start"`
	Pull     bool              `json:"pull"`
	Name     string            `json:"name"`
	Image    string            `json:"image"`
	Env      []string          `json:"env"`
	Ports    []Port            `json:"ports"`
	Mounts   []Mount           `json:"mounts"`
	Restart  string            `json:"restart"`
	Command  []string          `json:"command"`
	Network  string            `json:"network"`
	// Args are additional docker run options, such as --memory 512m.
	Args []string `json:"args,omitempty"`
	// Build deploys the image of a saved build (its ID); the image is
	// resolved when the deployment is queued.
	Build string `json:"build,omitempty"`
}
type Port struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol"`
	Bind      string `json:"bind"`
}
type Mount struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

func BuildConfig(in CreateInput) (map[string]any, error) {
	if err := sharedvalues.Validate(in.Bindings); err != nil {
		return nil, err
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`).MatchString(in.Name) {
		return nil, &validationError{"Use a container name with letters, numbers, dots, underscores or hyphens"}
	}
	if len(in.Image) > 512 || strings.TrimSpace(in.Image) == "" || strings.ContainsAny(in.Image, " \r\n\t") {
		return nil, &validationError{"Image is required and must not contain whitespace"}
	}
	switch in.Restart {
	case "no", "always", "unless-stopped", "on-failure":
	default:
		return nil, &validationError{"Invalid restart policy"}
	}
	ports := map[string]any{}
	exposed := map[string]any{}
	for _, p := range in.Ports {
		if p.Host < 1 || p.Host > 65535 || p.Container < 1 || p.Container > 65535 || (p.Protocol != "tcp" && p.Protocol != "udp") || net.ParseIP(p.Bind) == nil {
			return nil, &validationError{"Invalid port mapping"}
		}
		key := strconv.Itoa(p.Container) + "/" + p.Protocol
		bindings, _ := ports[key].([]map[string]string)
		ports[key] = append(bindings, map[string]string{"HostIp": p.Bind, "HostPort": strconv.Itoa(p.Host)})
		exposed[key] = map[string]any{}
	}
	mounts := []map[string]any{}
	for _, m := range in.Mounts {
		kind := m.Type
		if kind == "" {
			kind = "volume"
		}
		if (kind != "volume" && kind != "bind") || !strings.HasPrefix(m.Target, "/") || strings.ContainsAny(m.Target+m.Source, "\x00\r\n") {
			return nil, &validationError{"Mounts require volume or bind type and an absolute container path"}
		}
		if (kind == "volume" && !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(m.Source)) || (kind == "bind" && !strings.HasPrefix(m.Source, "/")) {
			return nil, &validationError{"Use a named volume or an absolute Linux host path for bind mounts"}
		}
		for _, previous := range mounts {
			if previous["Target"] == m.Target {
				return nil, &validationError{"Mount targets must be unique"}
			}
		}
		mounts = append(mounts, map[string]any{"Type": kind, "Source": m.Source, "Target": m.Target, "ReadOnly": m.ReadOnly})
	}
	for _, s := range in.Env {
		if key, _, ok := strings.Cut(s, "="); !ok || key == "" || strings.ContainsAny(key, " \t\r\n\x00") || strings.ContainsRune(s, 0) {
			return nil, &validationError{"Environment variables must use KEY=value"}
		}
	}
	host := map[string]any{"RestartPolicy": map[string]string{"Name": in.Restart}, "PortBindings": ports, "Mounts": mounts}
	if in.Network != "" {
		if in.Network == "host" || strings.HasPrefix(in.Network, "container:") || strings.ContainsAny(in.Network, " /\\\r\n\x00") {
			return nil, &validationError{"Host networking is not enabled in this release"}
		}
		host["NetworkMode"] = in.Network
	}
	// Only a tenant's own container keeps the mark of a tenant: on another
	// it would keep Core from trusting what Core put there.
	labels := map[string]string{"io.wemanageit.managed": "true"}
	for k, v := range in.Labels {
		if k == "" || strings.ContainsRune(k+v, 0) || strings.HasPrefix(k, "com.docker.compose.") || strings.HasPrefix(k, "com.docker.swarm.") {
			return nil, &validationError{"Invalid or orchestration-owned label"}
		}
		if k != "io.wemanageit.managed" && k != bindingsLabel && k != argsLabel && k != buildLabel && (k != workload.Label || workload.OwnerOf(v, in.Name) != 0) {
			labels[k] = v
		}
	}
	if len(in.Bindings) > 0 {
		raw, _ := json.Marshal(in.Bindings)
		labels[bindingsLabel] = string(raw)
	}
	if len(in.Args) > 0 {
		raw, _ := json.Marshal(in.Args)
		labels[argsLabel] = string(raw)
	}
	if in.Build != "" {
		if !buildID.MatchString(in.Build) {
			return nil, &validationError{"Invalid build"}
		}
		labels[buildLabel] = in.Build
	}
	for _, arg := range in.Command {
		if strings.ContainsRune(arg, 0) {
			return nil, &validationError{"Command arguments cannot contain NUL"}
		}
	}
	cfg := map[string]any{"Image": in.Image, "Env": in.Env, "Cmd": in.Command, "ExposedPorts": exposed, "Labels": labels}
	if err := applyRunArgs(cfg, host, in.Args); err != nil {
		return nil, &validationError{err.Error()}
	}
	cfg["HostConfig"] = host
	return cfg, nil
}

type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }
