package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Host collectors' settings (docs/HOST-HEALTH.md): which of the shared
// list's collectors a server's agent runs, how often, and how much CPU they
// may use. A server without settings of its own runs the default ones.

func (m *Module) registerHosts(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/observe/host-collectors", m.listHostCollectors)
	mux.HandleFunc("PUT /api/observe/host-collectors/{environmentId}", m.putHostCollectors)
	mux.HandleFunc("GET /api/observe/host-health", m.hostFleet)
	mux.HandleFunc("GET /api/observe/host-health/{environmentId}", m.hostHealth)
	mux.HandleFunc("GET /api/observe/rules/host-starters", m.hostStarters)
	mux.HandleFunc("POST /api/observe/rules/host-starters", m.addHostStarters)
}

// HostCollectorChoice is one collector on one server.
type HostCollectorChoice struct {
	Name string `json:"name"`
	On   bool   `json:"on"`
	// IntervalS is the time between two readings; 0 follows the collector's
	// default.
	IntervalS int `json:"intervalSeconds"`
}

// HostCollectSettings are a server's collector settings.
type HostCollectSettings struct {
	EnvironmentID string                `json:"environmentId"`
	Name          string                `json:"name"`
	Collectors    []HostCollectorChoice `json:"collectors"`
	// CPUPercent is the share of one CPU the collectors may use together.
	CPUPercent int `json:"cpuPercent"`
	// CertificatePaths are the folders the Certificate Files collector
	// looks in.
	CertificatePaths []string `json:"certificatePaths"`
	// Default is true while the server has no settings of its own.
	Default bool `json:"default"`
	// Editable says whether the caller may change them; it is ignored in a
	// request.
	Editable bool `json:"editable"`
	Version  int  `json:"version"`
}

// HostCollectorList answers GET /api/observe/host-collectors.
type HostCollectorList struct {
	Collectors []agentprotocol.HostCollector `json:"collectors"`
	Servers    []HostCollectSettings         `json:"servers"`
}

// fillChoices returns a choice for every known collector, in the list's
// order: the stored one, else the default. Names no longer known are left
// out.
func fillChoices(stored []HostCollectorChoice) []HostCollectorChoice {
	out := make([]HostCollectorChoice, 0, len(agentprotocol.HostCollectors))
	for _, c := range agentprotocol.HostCollectors {
		choice := HostCollectorChoice{Name: c.Name, On: c.DefaultOn}
		if i := slices.IndexFunc(stored, func(s HostCollectorChoice) bool { return s.Name == c.Name }); i >= 0 {
			choice = stored[i]
		}
		out = append(out, choice)
	}
	return out
}

func hostSettings(collectors []byte, cpu int, paths []string) HostCollectSettings {
	var stored []HostCollectorChoice
	_ = json.Unmarshal(collectors, &stored)
	if cpu <= 0 {
		cpu = agentprotocol.DefaultHostCPUPercent
	}
	if paths == nil {
		paths = []string{}
	}
	return HostCollectSettings{Collectors: fillChoices(stored), CPUPercent: cpu, CertificatePaths: paths}
}

// hostSettingsOf returns a server's collector settings.
func (m *Module) hostSettingsOf(ctx context.Context, environmentID string) HostCollectSettings {
	var raw []byte
	var cpu, version int
	var paths []string
	err := m.DB.QueryRow(ctx, `SELECT collectors, cpu_percent, certificate_paths, version FROM obs_host_collectors WHERE environment_id::text=$1`, environmentID).
		Scan(&raw, &cpu, &paths, &version)
	s := hostSettings(raw, cpu, paths)
	s.EnvironmentID, s.Default, s.Version = environmentID, err != nil, version
	return s
}

// addHostCollectors puts the server's collectors in its agent's settings.
func (m *Module) addHostCollectors(ctx context.Context, environmentID string, cfg *AgentConfig) {
	s := m.hostSettingsOf(ctx, environmentID)
	for _, c := range s.Collectors {
		if !c.On || c.Name == "certificates" && len(s.CertificatePaths) == 0 {
			continue
		}
		if c.IntervalS <= 0 {
			def, _ := agentprotocol.HostCollectorNamed(c.Name)
			c.IntervalS = def.IntervalS
		}
		cfg.Host = append(cfg.Host, agentprotocol.HostCollect{Name: c.Name, Interval: c.IntervalS})
		if c.Name == "certificates" {
			cfg.CertPaths = s.CertificatePaths
		}
	}
	if len(cfg.Host) > 0 {
		cfg.HostCPUPercent = s.CPUPercent
	}
}

func (m *Module) listHostCollectors(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT e.id::text, e.name, coalesce(h.collectors,'[]'), coalesce(h.cpu_percent,0), coalesce(h.certificate_paths,'{}'),
		h.environment_id IS NULL, coalesce(h.version,0) FROM environments e LEFT JOIN obs_host_collectors h ON h.environment_id=e.id ORDER BY e.name`)
	if err != nil {
		platform.Error(w, 500, "Servers could not be read")
		return
	}
	defer rows.Close()
	reach, write := platform.Reaching(r, "read"), platform.Reaching(r, "write")
	out := HostCollectorList{Collectors: agentprotocol.HostCollectors, Servers: []HostCollectSettings{}}
	for rows.Next() {
		var id, name string
		var raw []byte
		var cpu, version int
		var paths []string
		var def bool
		if err := rows.Scan(&id, &name, &raw, &cpu, &paths, &def, &version); err != nil {
			platform.Error(w, 500, "Servers could not be read")
			return
		}
		if !reach("server", id) {
			continue
		}
		s := hostSettings(raw, cpu, paths)
		s.EnvironmentID, s.Name, s.Default, s.Version = id, name, def, version
		s.Editable = isAdmin(r) || write("server", id)
		out.Servers = append(out.Servers, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) putHostCollectors(w http.ResponseWriter, r *http.Request) {
	env := r.PathValue("environmentId")
	if _, err := uuid.Parse(env); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if !isAdmin(r) && !platform.Reaching(r, "write")("server", env) {
		platform.Error(w, 403, "You need write access to this server")
		return
	}
	var in HostCollectSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	var name string
	if err := m.DB.QueryRow(r.Context(), `SELECT name FROM environments WHERE id=$1`, env).Scan(&name); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	seen := []string{}
	for _, c := range in.Collectors {
		def, ok := agentprotocol.HostCollectorNamed(c.Name)
		if !ok || slices.Contains(seen, c.Name) {
			platform.Error(w, 400, "collectors: each known collector at most once")
			return
		}
		seen = append(seen, c.Name)
		if c.IntervalS != 0 && (c.IntervalS < def.MinIntervalS || c.IntervalS > agentprotocol.MaxHostIntervalS) {
			platform.Error(w, 400, def.Title+": the interval is too short or longer than a day")
			return
		}
	}
	if in.CPUPercent < 1 || in.CPUPercent > agentprotocol.MaxHostCPUPercent {
		platform.Error(w, 400, "The CPU limit is 1 to 50 percent of one CPU")
		return
	}
	if len(in.CertificatePaths) > agentprotocol.MaxCertificatePaths {
		platform.Error(w, 400, "At most 20 certificate folders")
		return
	}
	before := m.hostSettingsOf(r.Context(), env)
	paths := []string{}
	for _, p := range in.CertificatePaths {
		p = strings.TrimSpace(p)
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p || !pathAllowed(p, []string{p}) {
			platform.Error(w, 400, "Certificate folders are absolute paths, and folders that hold secrets cannot be read")
			return
		}
		// As for log files: which other folders the agent reads is an
		// administrator's choice.
		if !isAdmin(r) && !slices.Contains(before.CertificatePaths, p) {
			platform.Error(w, 403, "Only an administrator may add certificate folders")
			return
		}
		paths = append(paths, p)
	}
	raw, _ := json.Marshal(fillChoices(in.Collectors))
	ct, err := m.DB.Exec(r.Context(), `INSERT INTO obs_host_collectors(environment_id, collectors, cpu_percent, certificate_paths, updated_by)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT (environment_id) DO UPDATE SET collectors=excluded.collectors, cpu_percent=excluded.cpu_percent,
		certificate_paths=excluded.certificate_paths, updated_by=excluded.updated_by, updated_at=now(), version=obs_host_collectors.version+1
		WHERE obs_host_collectors.version=$6`, env, raw, in.CPUPercent, paths, user(r).Username, in.Version)
	if err != nil {
		platform.Error(w, 500, "The settings could not be saved")
		return
	}
	if ct.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed elsewhere; reload and try again")
		return
	}
	on := []string{}
	for _, c := range fillChoices(in.Collectors) {
		if c.On {
			on = append(on, c.Name)
		}
	}
	m.audit(r, "observability.host_collectors.update", "server:"+env, "success", map[string]any{"collectors": on, "cpuPercent": in.CPUPercent, "certificatePaths": paths})
	if m.PushAgentConfig != nil {
		_ = m.PushAgentConfig(r.Context(), env)
	}
	out := m.hostSettingsOf(r.Context(), env)
	out.Name, out.Editable = name, true
	platform.JSON(w, 200, out)
}

// hostWindow is how far back health looks: longer than a reading is sent
// again (HostSampleS), so a late post does not empty the page.
const hostWindow = 10 * time.Minute
