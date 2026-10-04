package containers

import (
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type Module struct {
	Jobs         *jobs.Module
	DB           *pgxpool.Pool
	Environments *environments.Module
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("image.pull", m.executePull)
	mux.HandleFunc("POST /api/environments/{id}/images/pull", m.pull)
	mux.HandleFunc("GET /api/environments/{id}/health", m.health)
	mux.HandleFunc("GET /api/environments/{id}/containers", m.list)
	mux.HandleFunc("POST /api/environments/{id}/containers", m.create)
	mux.HandleFunc("POST /api/environments/{id}/containers/{container}/{action}", m.action)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/logs", m.logs)
	mux.HandleFunc("GET /api/environments/{id}/containers/{container}/inspect", m.inspect)
}
func (m *Module) engine(w http.ResponseWriter, r *http.Request) *Engine {
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return nil
	}
	engine, err := NewEngine(r.Context(), e, c)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return nil
	}
	return engine
}
func (m *Module) health(w http.ResponseWriter, r *http.Request) {
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/info", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var data map[string]any
	if json.Unmarshal(b, &data) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	platform.JSON(w, 200, map[string]any{"name": data["Name"], "version": data["ServerVersion"], "os": data["OperatingSystem"], "cpus": data["NCPU"], "memory": data["MemTotal"], "containers": data["Containers"], "running": data["ContainersRunning"]})
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/containers/json?all=true", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var rows []map[string]any
	if json.Unmarshal(b, &rows) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	if rows == nil {
		rows = []map[string]any{}
	}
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
func (m *Module) action(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") || !validID(w, r) {
		return
	}
	action := r.PathValue("action")
	method := "POST"
	path := "/containers/" + r.PathValue("container") + "/" + action
	switch action {
	case "start", "stop", "restart", "pause", "unpause":
	case "remove":
		if !platform.RequireRole(w, r, "admin") {
			return
		}
		var allowed bool
		err := m.DB.QueryRow(r.Context(), "SELECT COALESCE((value->>'allowContainerRemoval')::boolean,false) FROM settings WHERE key='general'").Scan(&allowed)
		if err != nil || !allowed {
			platform.Error(w, 403, "Container removal is disabled in Settings")
			return
		}
		method = "DELETE"
		path = "/containers/" + r.PathValue("container") + "?force=false&v=false"
	default:
		platform.Error(w, 400, "Unsupported operation")
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	_, err := e.Call(r.Context(), method, path, nil)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "container."+action, r.PathValue("container"), outcome)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) logs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") || !validID(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/containers/"+r.PathValue("container")+"/logs?stdout=true&stderr=true&tail=500&timestamps=true", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]string{"logs": DecodeLogs(b)})
}
func (m *Module) inspect(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validID(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/containers/"+r.PathValue("container")+"/json", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.Audit(m.DB, r, "container.inspect", r.PathValue("container"), "success")
	var data any
	if json.Unmarshal(b, &data) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	platform.JSON(w, 200, data)
}

type CreateInput struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Env     []string `json:"env"`
	Ports   []Port   `json:"ports"`
	Mounts  []Mount  `json:"mounts"`
	Restart string   `json:"restart"`
	Command []string `json:"command"`
	Network string   `json:"network"`
}
type Port struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol"`
	Bind      string `json:"bind"`
}
type Mount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

func BuildConfig(in CreateInput) (map[string]any, error) {
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`).MatchString(in.Name) {
		return nil, &validationError{"Use a container name with letters, numbers, dots, underscores or hyphens"}
	}
	if strings.TrimSpace(in.Image) == "" || strings.ContainsAny(in.Image, " \r\n\t") {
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
		if p.Host < 1 || p.Host > 65535 || p.Container < 1 || p.Container > 65535 || (p.Protocol != "tcp" && p.Protocol != "udp") || (p.Bind != "127.0.0.1" && p.Bind != "0.0.0.0") {
			return nil, &validationError{"Invalid port mapping"}
		}
		key := strconv.Itoa(p.Container) + "/" + p.Protocol
		ports[key] = []map[string]string{{"HostIp": p.Bind, "HostPort": strconv.Itoa(p.Host)}}
		exposed[key] = map[string]any{}
	}
	mounts := []map[string]any{}
	for _, m := range in.Mounts {
		if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(m.Source) || !strings.HasPrefix(m.Target, "/") {
			return nil, &validationError{"Mounts require a named volume and an absolute container path"}
		}
		mounts = append(mounts, map[string]any{"Type": "volume", "Source": m.Source, "Target": m.Target, "ReadOnly": m.ReadOnly})
	}
	for _, s := range in.Env {
		if !strings.Contains(s, "=") {
			return nil, &validationError{"Environment variables must use KEY=value"}
		}
	}
	host := map[string]any{"RestartPolicy": map[string]string{"Name": in.Restart}, "PortBindings": ports, "Mounts": mounts}
	if in.Network != "" {
		if in.Network == "host" {
			return nil, &validationError{"Host networking is not enabled in this release"}
		}
		host["NetworkMode"] = in.Network
	}
	return map[string]any{"Image": in.Image, "Env": in.Env, "Cmd": in.Command, "ExposedPorts": exposed, "HostConfig": host, "Labels": map[string]string{"io.wemanageit.managed": "true"}}, nil
}

type validationError struct{ message string }

func (e *validationError) Error() string { return e.message }
func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CreateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	config, err := BuildConfig(in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "POST", "/containers/create?name="+url.QueryEscape(in.Name), config)
	if err != nil {
		platform.Error(w, 502, err.Error()+". The image must already be present on this engine.")
		return
	}
	var data any
	_ = json.Unmarshal(b, &data)
	platform.Audit(m.DB, r, "container.create", in.Name, "success")
	platform.JSON(w, 201, data)
}
