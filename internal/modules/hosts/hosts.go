// Package hosts presents engine host details and opt-in, read-only host
// management (filesystem, PCI devices and disks) for agent-managed servers.
package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/statecache"
)

type Module struct {
	DB           *pgxpool.Pool
	Environments *environments.Module
	// HostState, when set, gives a Server's /info, /version and /plugins
	// responses from the state cache (containers.Module.HostState) and how
	// old they are; without it they are read live.
	HostState func(ctx context.Context, id string) (map[string]json.RawMessage, statecache.Result, error)
	// OSCheck lists a server's pending package updates through its agent.
	OSCheck func(ctx context.Context, agent string) (agentprotocol.OSUpdateCheck, error)
	// Reviewed package updates: Jobs runs them, OSUpdate and Reboot act
	// through the agent, BackupGate judges the server's backups first and
	// Procedure prepares the Procedure that verifies the server afterwards.
	Jobs       *jobs.Module
	OSUpdate   func(ctx context.Context, agent, family string, packages []string, out io.Writer) error
	Reboot     func(ctx context.Context, agent string, out io.Writer) error
	BackupGate func(ctx context.Context, environmentID, kind, target string) (passed, blocked bool, message string, err error)
	Procedure  func(ctx context.Context, id string) (jobs.Prepared, error)
	// Now and RebootPoll are replaced in tests.
	Now        func() time.Time
	RebootPoll time.Duration
}

type ManagedPlugin struct {
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Types   []string `json:"types"`
}
type Plugins struct {
	Volume        []string        `json:"volume"`
	Network       []string        `json:"network"`
	Log           []string        `json:"log"`
	Authorization []string        `json:"authorization"`
	Managed       []ManagedPlugin `json:"managed"`
}
type Management struct {
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}
type Details struct {
	Hostname        string     `json:"hostname"`
	OperatingSystem string     `json:"operatingSystem"`
	OSType          string     `json:"osType"`
	Kernel          string     `json:"kernel"`
	Architecture    string     `json:"architecture"`
	CPUs            int        `json:"cpus"`
	Memory          int64      `json:"memory"`
	Engine          string     `json:"engine"`
	EngineVersion   string     `json:"engineVersion"`
	APIVersion      string     `json:"apiVersion"`
	StorageDriver   string     `json:"storageDriver"`
	DriverStatus    [][]string `json:"driverStatus"`
	LoggingDriver   string     `json:"loggingDriver"`
	CgroupDriver    string     `json:"cgroupDriver"`
	CgroupVersion   string     `json:"cgroupVersion"`
	RootDir         string     `json:"rootDir"`
	DefaultRuntime  string     `json:"defaultRuntime"`
	Runtimes        []string   `json:"runtimes"`
	SecurityOptions []string   `json:"securityOptions"`
	Containers      int        `json:"containers"`
	Images          int        `json:"images"`
	Plugins         Plugins    `json:"plugins"`
	Management      Management `json:"management"`
	// EngineError says why the container engine did not answer, and then no
	// engine detail is given: an agent also runs on Servers without Docker,
	// whose host can be managed all the same.
	EngineError string `json:"engineError"`
	// Status is the host's uptime and whether it needs a restart, read
	// through the agent for administrators while host management is on; nil
	// otherwise.
	Status *hostinfo.Status `json:"status"`
}
type SettingsInput struct {
	Enabled bool `json:"enabled"`
}

const schema = `CREATE TABLE IF NOT EXISTS host_management (
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT false, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS host_update_checks (
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 result jsonb NOT NULL, checked_at timestamptz NOT NULL DEFAULT now()
);`

func New(ctx context.Context, db *pgxpool.Pool, e *environments.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.hosts.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+packageSchema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Environments: e}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/environments/{id}/host", m.details)
	mux.HandleFunc("PUT /api/environments/{id}/host/settings", m.settings)
	mux.HandleFunc("GET /api/environments/{id}/host/devices", m.devices)
	mux.HandleFunc("GET /api/environments/{id}/host/disks", m.disks)
	mux.HandleFunc("GET /api/environments/{id}/host/status", m.status)
	mux.HandleFunc("GET /api/environments/{id}/host/updates", m.updates)
	mux.HandleFunc("POST /api/environments/{id}/host/updates/check", m.checkUpdates)
	mux.HandleFunc("GET /api/environments/{id}/host/update-plans", m.plans)
	mux.HandleFunc("POST /api/environments/{id}/host/update-plans", m.createPlan)
	mux.HandleFunc("POST /api/host-update-plans/{id}/run", m.runPlan)
	mux.HandleFunc("POST /api/host-update-runs/{id}/cancel", m.cancelRun)
	mux.HandleFunc("GET /api/host-updates/settings", m.getPackageSettings)
	mux.HandleFunc("PUT /api/host-updates/settings", m.savePackageSettings)
	if m.Jobs != nil {
		m.Jobs.Handle("host.packages", m.runPackages)
	}
	mux.HandleFunc("GET /api/environments/{id}/host/files", m.files)
	mux.HandleFunc("GET /api/environments/{id}/host/files/content", m.content)
}

const unavailable = "Host browsing, devices and disks require an agent-managed server"

func agentID(e environments.Environment) (string, bool) {
	id, ok := strings.CutPrefix(e.Endpoint, "agent://")
	return id, ok
}
func (m *Module) enabled(ctx context.Context, id string) (bool, error) {
	var on bool
	err := m.DB.QueryRow(ctx, `SELECT enabled FROM host_management WHERE environment_id=$1`, id).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return on, err
}

func (m *Module) details(w http.ResponseWriter, r *http.Request) {
	env, credentials, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	management := Management{Reason: unavailable}
	if _, ok := agentID(env); ok {
		management = Management{Available: true}
	}
	if management.Enabled, err = m.enabled(r.Context(), env.ID); err != nil {
		platform.Error(w, 500, "Could not load host settings")
		return
	}
	details, ok := m.engineDetails(w, r, env, credentials, management.Available)
	if !ok {
		return
	}
	details.Management = management
	// Uptime and restart needs come from the host itself: a host operation,
	// so only for administrators, and only while host management is on.
	if agent, ok := agentID(env); ok && management.Enabled && m.Environments.AgentHost != nil && platform.CurrentUser(r).Role == "admin" {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		if res, err := m.Environments.AgentHost(ctx, agent, "status", ""); err == nil {
			var s hostinfo.Status
			if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&s) == nil {
				details.Status = &s
			}
			res.Body.Close()
		}
		cancel()
	}
	platform.JSON(w, 200, details)
}

// engineDetails reads what the engine reports; false when it wrote an
// error. An engine that fails on an agent's Server is reported in the
// details instead, so the host's own settings stay within reach.
func (m *Module) engineDetails(w http.ResponseWriter, r *http.Request, env environments.Environment, credentials *environments.TLSCredentials, agent bool) (*Details, bool) {
	failed := func(err error) (*Details, bool) {
		if !agent {
			platform.Error(w, 502, err.Error())
			return nil, false
		}
		return &Details{DriverStatus: [][]string{}, Runtimes: []string{}, SecurityOptions: []string{}, EngineError: err.Error(),
			Plugins: Plugins{Volume: []string{}, Network: []string{}, Log: []string{}, Authorization: []string{}, Managed: []ManagedPlugin{}}}, true
	}
	var call func(path string) ([]byte, error)
	if m.HostState != nil && env.Kind != "kubernetes" {
		bundle, res, err := m.HostState(r.Context(), env.ID)
		if errors.Is(err, statecache.ErrPending) {
			w.Header().Set("Retry-After", "2")
			platform.Error(w, 503, env.Name+" has not answered yet. Its data appears here once it does; try again in a moment.")
			return nil, false
		}
		if err != nil {
			return failed(err)
		}
		res.Headers(w)
		call = func(path string) ([]byte, error) {
			if b, ok := bundle[path]; ok {
				return b, nil
			}
			return nil, errors.New("not reported")
		}
	} else {
		engine, err := containers.NewEngine(r.Context(), env, credentials, m.Environments.AgentTransport)
		if err != nil {
			return failed(err)
		}
		defer engine.Close()
		call = func(path string) ([]byte, error) { return engine.Call(r.Context(), "GET", path, nil) }
	}
	details, err := read(call)
	if err != nil {
		return failed(err)
	}
	return details, true
}

func read(call func(path string) ([]byte, error)) (*Details, error) {
	var info struct {
		Name, OperatingSystem, OSType, KernelVersion, Architecture, ServerVersion, Driver, LoggingDriver, CgroupDriver, CgroupVersion, DockerRootDir, DefaultRuntime string
		NCPU, Containers, Images                                                                                                                                     int
		MemTotal                                                                                                                                                     int64
		DriverStatus                                                                                                                                                 [][]string
		SecurityOptions                                                                                                                                              []string
		Runtimes                                                                                                                                                     map[string]json.RawMessage
		Plugins                                                                                                                                                      struct{ Volume, Network, Log, Authorization []string }
	}
	var version struct {
		Version, APIVersion string
		Platform            struct{ Name string }
		Components          []struct{ Name string }
	}
	b, err := call("/info")
	if err == nil {
		err = json.Unmarshal(b, &info)
	}
	if err != nil {
		return nil, err
	}
	if b, err = call("/version"); err == nil {
		err = json.Unmarshal(b, &version)
	}
	if err != nil {
		return nil, err
	}
	d := &Details{Hostname: info.Name, OperatingSystem: info.OperatingSystem, OSType: info.OSType, Kernel: info.KernelVersion, Architecture: info.Architecture, CPUs: info.NCPU, Memory: info.MemTotal, Engine: "Docker Engine", EngineVersion: info.ServerVersion, APIVersion: version.APIVersion, StorageDriver: info.Driver, DriverStatus: info.DriverStatus, LoggingDriver: info.LoggingDriver, CgroupDriver: info.CgroupDriver, CgroupVersion: info.CgroupVersion, RootDir: info.DockerRootDir, DefaultRuntime: info.DefaultRuntime, Runtimes: []string{}, SecurityOptions: info.SecurityOptions, Containers: info.Containers, Images: info.Images}
	if d.EngineVersion == "" {
		d.EngineVersion = version.Version
	}
	if version.Platform.Name != "" {
		d.Engine = version.Platform.Name
	}
	for _, c := range version.Components {
		if strings.Contains(strings.ToLower(c.Name), "podman") {
			d.Engine = "Podman"
		}
	}
	for name := range info.Runtimes {
		d.Runtimes = append(d.Runtimes, name)
	}
	sort.Strings(d.Runtimes)
	d.Plugins = Plugins{Volume: nonNil(info.Plugins.Volume), Network: nonNil(info.Plugins.Network), Log: nonNil(info.Plugins.Log), Authorization: nonNil(info.Plugins.Authorization), Managed: []ManagedPlugin{}}
	if d.DriverStatus == nil {
		d.DriverStatus = [][]string{}
	}
	d.SecurityOptions = nonNil(d.SecurityOptions)
	// Managed plugins are optional: some compatible engines do not implement them.
	if b, err = call("/plugins"); err == nil {
		var managed []struct {
			Name    string
			Enabled bool
			Config  struct {
				Interface struct{ Types []json.RawMessage }
			}
		}
		if json.Unmarshal(b, &managed) == nil {
			for _, p := range managed {
				item := ManagedPlugin{Name: p.Name, Enabled: p.Enabled, Types: []string{}}
				for _, raw := range p.Config.Interface.Types {
					var text string
					var typed struct{ Prefix, Capability, Version string }
					if json.Unmarshal(raw, &text) == nil {
						item.Types = append(item.Types, text)
					} else if json.Unmarshal(raw, &typed) == nil && typed.Capability != "" {
						item.Types = append(item.Types, typed.Prefix+"."+typed.Capability+"/"+typed.Version)
					}
				}
				d.Plugins.Managed = append(d.Plugins.Managed, item)
			}
		}
	}
	return d, nil
}
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (m *Module) settings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	env, _, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	if _, ok := agentID(env); !ok && in.Enabled {
		platform.Error(w, 400, unavailable)
		return
	}
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO host_management(environment_id,enabled) VALUES($1,$2) ON CONFLICT(environment_id) DO UPDATE SET enabled=$2,updated_at=now()`, env.ID, in.Enabled); err != nil {
		platform.Error(w, 500, "Could not save host settings")
		return
	}
	action := "host.disable"
	if in.Enabled {
		action = "host.enable"
	}
	platform.Audit(m.DB, r, action, env.ID, "success")
	platform.JSON(w, 200, in)
}

// call checks the administrator role and the environment's switch before every
// agent request, so disabling host management takes effect immediately.
func (m *Module) call(w http.ResponseWriter, r *http.Request, action, path string, timeout time.Duration) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	env, _, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	agent, ok := agentID(env)
	if !ok {
		platform.Error(w, 400, unavailable)
		return
	}
	on, err := m.enabled(r.Context(), env.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load host settings")
		return
	}
	if !on {
		platform.Error(w, 403, "Host management is disabled for this environment")
		return
	}
	if m.Environments.AgentHost == nil {
		platform.Error(w, 502, "Agent transport unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	res, err := m.Environments.AgentHost(ctx, agent, action, path)
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			platform.Error(w, 502, "Upgrade this server's agent to use host management")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 12<<20))
	if err != nil {
		platform.Error(w, 502, "Host request interrupted")
		return
	}
	if res.StatusCode != 200 {
		var failure struct{ Message string }
		if json.Unmarshal(b, &failure) != nil || failure.Message == "" {
			failure.Message = "Host request failed"
		}
		status := res.StatusCode
		if status != 400 && status != 403 && status != 404 {
			status = 502
		}
		platform.Error(w, status, failure.Message)
		return
	}
	if !json.Valid(b) {
		platform.Error(w, 502, "Invalid agent response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(b)
}

func (m *Module) devices(w http.ResponseWriter, r *http.Request) {
	m.call(w, r, "devices", "", 30*time.Second)
}
func (m *Module) disks(w http.ResponseWriter, r *http.Request) {
	m.call(w, r, "disks", "", 30*time.Second)
}

// status reads the host's uptime and restart needs.
func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	m.call(w, r, "status", "", 15*time.Second)
}
func (m *Module) path(w http.ResponseWriter, r *http.Request) (string, bool) {
	p, err := hostinfo.CleanPath(r.URL.Query().Get("path"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return "", false
	}
	return p, true
}
func (m *Module) files(w http.ResponseWriter, r *http.Request) {
	if p, ok := m.path(w, r); ok {
		m.call(w, r, "list", p, 30*time.Second)
	}
}

// content is audited because host files can hold credentials.
func (m *Module) content(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := m.path(w, r)
	if !ok {
		return
	}
	recorder := &status{ResponseWriter: w, code: 200}
	m.call(recorder, r, "read", p, 2*time.Minute)
	outcome := "success"
	if recorder.code != 200 {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "host.download", r.PathValue("id")+":"+p, outcome)
}

type status struct {
	http.ResponseWriter
	code int
}

func (s *status) WriteHeader(code int) { s.code = code; s.ResponseWriter.WriteHeader(code) }

// updates returns a server's last package update check.
func (m *Module) updates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var raw []byte
	err := m.DB.QueryRow(r.Context(), `SELECT result FROM host_update_checks WHERE environment_id::text=$1`, r.PathValue("id")).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Not checked yet")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the update check")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

// checkUpdates lists a server's pending package updates now, read-only,
// and keeps the result. It needs host management on.
func (m *Module) checkUpdates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	env, _, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	agent, ok := agentID(env)
	if !ok {
		platform.Error(w, 400, unavailable)
		return
	}
	if on, err := m.enabled(r.Context(), env.ID); err != nil || !on {
		platform.Error(w, 403, "Host management is disabled for this environment")
		return
	}
	if m.OSCheck == nil {
		platform.Error(w, 502, "Agent transport unavailable")
		return
	}
	// Windows can search for minutes, longer than a proxy may wait for the
	// answer: what it finds is kept either way.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 11*time.Minute)
	defer cancel()
	res, err := m.OSCheck(ctx, agent)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	b, _ := json.Marshal(res)
	if _, err := m.DB.Exec(ctx, `INSERT INTO host_update_checks(environment_id,result,checked_at) VALUES($1,$2,now())
 ON CONFLICT(environment_id) DO UPDATE SET result=EXCLUDED.result,checked_at=now()`, env.ID, b); err != nil {
		platform.Error(w, 500, "Could not keep the update check")
		return
	}
	platform.Audit(m.DB, r, "host.updates.check", env.ID, map[bool]string{true: "success", false: "failed"}[res.Error == ""])
	platform.JSON(w, 200, res)
}
