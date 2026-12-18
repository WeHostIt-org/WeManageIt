package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/hoststats"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

type Latest struct {
	At          time.Time        `json:"at"`
	CPU         float64          `json:"cpu"`
	MemoryUsed  int64            `json:"memoryUsed"`
	MemoryTotal int64            `json:"memoryTotal"`
	DiskUsed    int64            `json:"diskUsed"`
	DiskTotal   int64            `json:"diskTotal"`
	Disks       []hoststats.Disk `json:"disks"`
}
type Alert struct {
	ID            int64      `json:"id"`
	EnvironmentID string     `json:"environmentId"`
	Environment   string     `json:"environment"`
	Resource      string     `json:"resource"`
	Level         string     `json:"level"`
	Value         float64    `json:"value"`
	Threshold     float64    `json:"threshold"`
	StartedAt     time.Time  `json:"startedAt"`
	ResolvedAt    *time.Time `json:"resolvedAt"`
}
type Server struct {
	EnvironmentID string     `json:"environmentId"`
	Name          string     `json:"name"`
	Tags          []string   `json:"tags"`
	Supported     bool       `json:"supported"`
	Latest        *Latest    `json:"latest"`
	LastAttempt   *time.Time `json:"lastAttempt"`
	LastError     string     `json:"lastError"`
	Thresholds    Thresholds `json:"thresholds"`
	Alerts        []Alert    `json:"alerts"`
}
type Point struct {
	At     time.Time `json:"at"`
	CPU    float64   `json:"cpu"`
	Memory float64   `json:"memory"`
	Disk   *float64  `json:"disk"`
}
type Series struct {
	EnvironmentID string  `json:"environmentId"`
	Points        []Point `json:"points"`
}
type History struct {
	Range         string   `json:"range"`
	BucketSeconds int      `json:"bucketSeconds"`
	Series        []Series `json:"series"`
}

// Ranges keep each chart near 300 buckets.
var ranges = map[string][2]int{"1h": {3600, 60}, "6h": {21600, 120}, "24h": {86400, 300}, "7d": {604800, 1800}, "30d": {2592000, 7200}}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/monitoring", m.overview)
	mux.HandleFunc("GET /api/infrastructure/overview", m.infrastructure)
	mux.HandleFunc("GET /api/monitoring/history", m.history)
	mux.HandleFunc("GET /api/monitoring/alerts", m.alerts)
	mux.HandleFunc("GET /api/monitoring/settings", m.getSettings)
	mux.HandleFunc("PUT /api/monitoring/settings", m.putSettings)
	mux.HandleFunc("PUT /api/monitoring/{id}/thresholds", m.putThresholds)
}

const alertColumns = `a.id,a.environment_id,e.name,a.resource,a.level,a.value,a.threshold,a.started_at,a.resolved_at`

func scanAlert(row interface{ Scan(...any) error }) (Alert, error) {
	var a Alert
	err := row.Scan(&a.ID, &a.EnvironmentID, &a.Environment, &a.Resource, &a.Level, &a.Value, &a.Threshold, &a.StartedAt, &a.ResolvedAt)
	return a, err
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	list, err := m.servers(r.Context(), platform.Reaching(r, "read"))
	if err != nil {
		platform.Error(w, 500, "Could not load monitoring")
		return
	}
	out := make([]Server, len(list))
	for i, s := range list {
		out[i] = s.Server
	}
	platform.JSON(w, 200, out)
}

// ServerState is a server's monitoring with its kind and, for agent-managed
// servers, the agent's connection.
type ServerState struct {
	Server
	Kind  string      `json:"kind"`
	Agent *AgentState `json:"agent"`
}
type AgentState struct {
	Online   bool      `json:"online"`
	LastSeen time.Time `json:"lastSeen"`
	Mode     string    `json:"mode"`
	Approved bool      `json:"approved"`
	Revoked  bool      `json:"revoked"`
}

// latestJoin is a Server's latest sample: a live sample when it is newer
// than history.
const latestJoin = `LEFT JOIN LATERAL (SELECT * FROM (SELECT at,cpu,memory_used,memory_total,disk_used,disk_total,disks FROM host_metrics_live WHERE environment_id=e.id
 UNION ALL (SELECT at,cpu,memory_used,memory_total,disk_used,disk_total,disks FROM host_metrics WHERE environment_id=e.id ORDER BY at DESC LIMIT 1)) x ORDER BY at DESC LIMIT 1) h ON true`

// serversQuery lists Servers with their thresholds, agent and, unless live
// state comes from Valkey, their latest sample.
func serversQuery(withLatest bool) string {
	latest, join := `NULL::timestamptz,NULL::real,NULL::bigint,NULL::bigint,NULL::bigint,NULL::bigint,NULL::jsonb`, ``
	if withLatest {
		latest, join = `h.at,h.cpu,h.memory_used,h.memory_total,h.disk_used,h.disk_total,h.disks`, latestJoin
	}
	return `SELECT e.id,e.name,e.tags,e.endpoint LIKE 'agent://%',e.kind,t.last_attempt,COALESCE(t.last_error,''),
 ` + latest + `,
 COALESCE(th.cpu_warning,$1),COALESCE(th.cpu_critical,$2),COALESCE(th.memory_warning,$3),COALESCE(th.memory_critical,$4),COALESCE(th.disk_warning,$5),COALESCE(th.disk_critical,$6),
 a.id IS NOT NULL,a.last_seen,a.mode,a.approved,a.revoked,COALESCE(a.checkin_seconds,0),e.tenant_id
FROM environments e
LEFT JOIN monitoring_targets t ON t.environment_id=e.id
LEFT JOIN monitoring_thresholds th ON th.environment_id=e.id
LEFT JOIN agents a ON a.id=e.id
` + join + `
ORDER BY e.name`
}

// online is whether an agent counts as connected: seen in the last minute,
// or for asynchronous servers until a check-in is overdue (as Servers
// shows it).
func online(revoked bool, mode string, checkin int, seen time.Time) bool {
	window := 60 * time.Second
	if mode == "async" {
		window = time.Duration(checkin*2+60) * time.Second
	}
	return !revoked && time.Since(seen) < window
}

// servers lists the servers reach allows with their latest sample (a live
// sample when it is newer than history), thresholds and active alerts.
// With live state on, the latest samples, agents' last-seen times not yet
// written and the active alerts come from Valkey; whatever Valkey does not
// have is read from PostgreSQL, as without it.
func (m *Module) servers(ctx context.Context, reach platform.Reach) ([]ServerState, error) {
	live := m.Perf.LiveEnabled()
	rows, err := m.DB.Query(ctx, serversQuery(!live), DefaultThresholds.CPUWarning, DefaultThresholds.CPUCritical, DefaultThresholds.MemoryWarning, DefaultThresholds.MemoryCritical, DefaultThresholds.DiskWarning, DefaultThresholds.DiskCritical)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServerState{}
	index := map[string]int{}
	tenants := map[string]tenant.ID{}
	checkins := map[string]int{}
	for rows.Next() {
		var s ServerState
		var at, seen *time.Time
		var cpu *float64
		var memUsed, memTotal, diskUsed, diskTotal *int64
		var disks []byte
		var agent bool
		var mode *string
		var approved, revoked *bool
		var checkin int
		var t int64
		th := &s.Thresholds
		if err = rows.Scan(&s.EnvironmentID, &s.Name, &s.Tags, &s.Supported, &s.Kind, &s.LastAttempt, &s.LastError, &at, &cpu, &memUsed, &memTotal, &diskUsed, &diskTotal, &disks, &th.CPUWarning, &th.CPUCritical, &th.MemoryWarning, &th.MemoryCritical, &th.DiskWarning, &th.DiskCritical,
			&agent, &seen, &mode, &approved, &revoked, &checkin, &t); err != nil {
			return nil, err
		}
		if !reach("server", s.EnvironmentID) {
			continue
		}
		if at != nil {
			s.Latest = &Latest{At: *at, CPU: *cpu, MemoryUsed: *memUsed, MemoryTotal: *memTotal, DiskUsed: *diskUsed, DiskTotal: *diskTotal, Disks: []hoststats.Disk{}}
			_ = json.Unmarshal(disks, &s.Latest.Disks)
		}
		if agent {
			s.Agent = &AgentState{Online: online(*revoked, *mode, checkin, *seen), LastSeen: *seen, Mode: *mode, Approved: *approved, Revoked: *revoked}
		}
		s.Alerts = []Alert{}
		index[s.EnvironmentID] = len(out)
		tenants[s.EnvironmentID] = tenant.ID(t)
		checkins[s.EnvironmentID] = checkin
		out = append(out, s)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err = m.overlay(ctx, out, tenants, checkins, live); err != nil {
		return nil, err
	}
	alerts, err := m.activeAlerts(ctx, live)
	if err != nil {
		return nil, err
	}
	for _, a := range alerts {
		if i, ok := index[a.EnvironmentID]; ok {
			out[i].Alerts = append(out[i].Alerts, a)
		}
	}
	return out, nil
}

// overlay adds what Valkey holds to the Servers read from PostgreSQL: the
// latest samples (when live state is on; those Valkey lacks are read from
// PostgreSQL) and agents' last-seen times that are newer than the
// database's because they wait for a batched write. A last-seen time only
// moves a Server's time forward and is re-checked against the same rule,
// so Valkey can never make an agent look connected beyond what it
// reported.
func (m *Module) overlay(ctx context.Context, out []ServerState, tenants map[string]tenant.ID, checkins map[string]int, live bool) error {
	if m.Perf == nil {
		return nil
	}
	byTenant := map[tenant.ID][]int{}
	for i := range out {
		t := tenants[out[i].EnvironmentID]
		byTenant[t] = append(byTenant[t], i)
	}
	missing := []string{}
	for t, list := range byTenant {
		var ids, agents []string
		for _, i := range list {
			ids = append(ids, out[i].EnvironmentID)
			if out[i].Agent != nil {
				agents = append(agents, out[i].EnvironmentID)
			}
		}
		seen := m.Perf.LastSeen(ctx, t, agents)
		var latest map[string]perfcache.LiveValue
		if live {
			latest = m.Perf.Live(ctx, t, liveUsage, ids, liveUsageFor)
		}
		for _, i := range list {
			s := &out[i]
			if a := s.Agent; a != nil {
				if at, ok := seen[s.EnvironmentID]; ok && at.After(a.LastSeen) && !at.After(time.Now().Add(5*time.Second)) {
					a.LastSeen = at
					a.Online = online(a.Revoked, a.Mode, checkins[s.EnvironmentID], at)
				}
			}
			if !live {
				continue
			}
			if v, ok := latest[s.EnvironmentID]; ok {
				var l Latest
				if json.Unmarshal(v.Value, &l) == nil {
					if l.Disks == nil {
						l.Disks = []hoststats.Disk{}
					}
					s.Latest = &l
					continue
				}
			}
			missing = append(missing, s.EnvironmentID)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	// What Valkey does not hold (a restart, a Server sampled before live
	// state was on) is read as without it.
	rows, err := m.DB.Query(ctx, `SELECT e.id,h.at,h.cpu,h.memory_used,h.memory_total,h.disk_used,h.disk_total,h.disks FROM environments e `+latestJoin+` WHERE e.id::text=ANY($1) AND h.at IS NOT NULL`, missing)
	if err != nil {
		return err
	}
	defer rows.Close()
	at := map[string]int{}
	for i := range out {
		at[out[i].EnvironmentID] = i
	}
	for rows.Next() {
		var id string
		var l Latest
		var disks []byte
		if err = rows.Scan(&id, &l.At, &l.CPU, &l.MemoryUsed, &l.MemoryTotal, &l.DiskUsed, &l.DiskTotal, &disks); err != nil {
			return err
		}
		l.Disks = []hoststats.Disk{}
		_ = json.Unmarshal(disks, &l.Disks)
		if i, ok := at[id]; ok {
			out[i].Latest = &l
		}
	}
	return rows.Err()
}

// activeAlerts are the active usage alerts the request's tenant sees: from
// Valkey when live state is on and it holds them, otherwise from
// PostgreSQL (and then kept in Valkey for a few seconds). The list is kept
// under the alerts' generation read before PostgreSQL was, and every change
// of an alert replaces the generation (record), so a list read before a
// change and kept after it is never served.
func (m *Module) activeAlerts(ctx context.Context, live bool) ([]Alert, error) {
	t := tenant.Of(ctx)
	gen := ""
	if live {
		gen, live = m.Perf.LiveGeneration(ctx, t, liveAlerts)
	}
	if live {
		if v, ok := m.Perf.Live(ctx, t, liveAlerts, []string{"active:" + gen}, liveAlertsFor)["active:"+gen]; ok {
			var out []Alert
			if json.Unmarshal(v.Value, &out) == nil {
				return out, nil
			}
		}
	}
	taken := time.Now()
	rows, err := m.DB.Query(ctx, `SELECT `+alertColumns+` FROM monitoring_alerts a JOIN environments e ON e.id=a.environment_id WHERE a.resolved_at IS NULL ORDER BY a.started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if live {
		if raw, err := json.Marshal(out); err == nil {
			m.Perf.PutLive(ctx, t, liveAlerts, "active:"+gen, taken, raw, liveAlertsFor)
		}
	}
	return out, nil
}
func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("range")
	if name == "" {
		name = "24h"
	}
	spec, ok := ranges[name]
	if !ok {
		platform.Error(w, 400, "Range must be 1h, 6h, 24h, 7d or 30d")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT environment_id, date_bin(make_interval(secs=>$2), at, TIMESTAMPTZ '2000-01-01') b,
 avg(cpu), avg(memory_used::float8*100/NULLIF(memory_total,0)), avg(disk_used::float8*100/NULLIF(disk_total,0))
FROM host_metrics WHERE at >= now() - make_interval(secs=>$1) AND ($3='' OR environment_id::text=$3) GROUP BY 1,2 ORDER BY 1,2`, spec[0], spec[1], r.URL.Query().Get("environment"))
	if err != nil {
		platform.Error(w, 500, "Could not load history")
		return
	}
	defer rows.Close()
	reach := platform.Reaching(r, "read")
	out := History{Range: name, BucketSeconds: spec[1], Series: []Series{}}
	for rows.Next() {
		var env string
		var p Point
		var memory *float64
		if err = rows.Scan(&env, &p.At, &p.CPU, &memory, &p.Disk); err != nil {
			platform.Error(w, 500, "Could not read history")
			return
		}
		if !reach("server", env) {
			continue
		}
		if memory != nil {
			p.Memory = *memory
		}
		if n := len(out.Series); n == 0 || out.Series[n-1].EnvironmentID != env {
			out.Series = append(out.Series, Series{EnvironmentID: env, Points: []Point{}})
		}
		last := &out.Series[len(out.Series)-1]
		last.Points = append(last.Points, p)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) alerts(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+alertColumns+` FROM monitoring_alerts a JOIN environments e ON e.id=a.environment_id ORDER BY a.resolved_at IS NOT NULL, a.started_at DESC LIMIT 200`)
	if err != nil {
		platform.Error(w, 500, "Could not load alerts")
		return
	}
	defer rows.Close()
	reach := platform.Reaching(r, "read")
	out := []Alert{}
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read alerts")
			return
		}
		if !reach("server", a.EnvironmentID) {
			continue
		}
		out = append(out, a)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load monitoring settings")
		return
	}
	platform.JSON(w, 200, s)
}
func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.IntervalSeconds < 15 || in.IntervalSeconds > 3600 || in.RetentionDays < 1 || in.RetentionDays > 365 {
		platform.Error(w, 400, "Use a collection interval of 15–3600 seconds and retention of 1–365 days")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE monitoring_settings SET interval_seconds=$1,retention_days=$2`, in.IntervalSeconds, in.RetentionDays); err != nil {
		platform.Error(w, 500, "Could not save monitoring settings")
		return
	}
	platform.Audit(m.DB, r, "monitoring.settings", "monitoring", "success")
	platform.JSON(w, 200, in)
}

func (m *Module) putThresholds(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var t Thresholds
	if !platform.Decode(w, r, &t) {
		return
	}
	for _, pair := range [][2]float64{{t.CPUWarning, t.CPUCritical}, {t.MemoryWarning, t.MemoryCritical}, {t.DiskWarning, t.DiskCritical}} {
		if pair[0] < 1 || pair[1] > 100 || pair[0] >= pair[1] {
			platform.Error(w, 400, "Thresholds must be 1–100% with each warning below its critical level")
			return
		}
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO monitoring_thresholds SELECT id,$2,$3,$4,$5,$6,$7 FROM environments WHERE id::text=$1
ON CONFLICT(environment_id) DO UPDATE SET cpu_warning=$2,cpu_critical=$3,memory_warning=$4,memory_critical=$5,disk_warning=$6,disk_critical=$7`, id, t.CPUWarning, t.CPUCritical, t.MemoryWarning, t.MemoryCritical, t.DiskWarning, t.DiskCritical)
	if err != nil {
		platform.Error(w, 500, "Could not save thresholds")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Environment not found")
		return
	}
	platform.Audit(m.DB, r, "monitoring.thresholds", strings.TrimSpace(id), "success")
	platform.JSON(w, 200, t)
}
