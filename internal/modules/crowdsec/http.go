package crowdsec

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/intrusion"
	"wemanageit/internal/platform"
)

// Decision is an active CrowdSec decision as last read. Source is the
// Server (env:<id>) or connection (lapi:<id>) holding it.
type Decision struct {
	Source        string     `json:"source"`
	EnvironmentID string     `json:"environmentId,omitempty"`
	ConnectionID  string     `json:"connectionId,omitempty"`
	Place         string     `json:"place"`
	ID            int64      `json:"id"`
	Origin        string     `json:"origin"`
	Type          string     `json:"type"`
	Scope         string     `json:"scope"`
	Value         string     `json:"value"`
	Scenario      string     `json:"scenario"`
	Until         *time.Time `json:"until"`
	Simulated     bool       `json:"simulated"`
	Country       string     `json:"country"`
	ASName        string     `json:"asName"`
	FirstSeen     time.Time  `json:"firstSeen"`
}

// Alert is a CrowdSec alert: a scenario that fired on a source address.
type Alert struct {
	Source        string    `json:"source"`
	EnvironmentID string    `json:"environmentId,omitempty"`
	ConnectionID  string    `json:"connectionId,omitempty"`
	Place         string    `json:"place"`
	ID            int64     `json:"id"`
	Scenario      string    `json:"scenario"`
	SourceScope   string    `json:"sourceScope"`
	SourceValue   string    `json:"sourceValue"`
	Country       string    `json:"country"`
	ASName        string    `json:"asName"`
	ASNumber      string    `json:"asNumber"`
	EventsCount   int       `json:"eventsCount"`
	Decisions     int       `json:"decisions"`
	MachineID     string    `json:"machineId"`
	CreatedAt     time.Time `json:"createdAt"`
	Truncated     bool      `json:"truncated"`
}

// Bouncer is a bouncer registered with a Server's Local API.
type Bouncer struct {
	EnvironmentID string     `json:"environmentId"`
	Server        string     `json:"server,omitempty"`
	Name          string     `json:"name"`
	IPAddress     string     `json:"ipAddress"`
	Type          string     `json:"type"`
	Version       string     `json:"version"`
	AuthType      string     `json:"authType"`
	Valid         bool       `json:"valid"`
	LastPull      *time.Time `json:"lastPull"`
	Stale         bool       `json:"stale"`
}

// Machine is a machine (log processor) registered with a Local API.
type Machine struct {
	EnvironmentID string     `json:"environmentId"`
	Server        string     `json:"server,omitempty"`
	MachineID     string     `json:"machineId"`
	IPAddress     string     `json:"ipAddress"`
	Version       string     `json:"version"`
	AuthType      string     `json:"authType"`
	Validated     bool       `json:"validated"`
	LastHeartbeat *time.Time `json:"lastHeartbeat"`
	Stale         bool       `json:"stale"`
}

// HubItem is an installed hub collection, parser, scenario or other item.
type HubItem struct {
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	LocalVersion    string `json:"localVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Tainted         bool   `json:"tainted"`
}

// AllowlistItem is an address or range on an allowlist.
type AllowlistItem struct {
	Value      string `json:"value"`
	Comment    string `json:"comment"`
	Expiration string `json:"expiration"`
}

// Allowlist is a CrowdSec allowlist: addresses never banned.
type Allowlist struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Items       []AllowlistItem `json:"items"`
}

// Count is a number of active decisions by reason, origin and action, as
// CrowdSec's metrics give it.
type Count struct {
	Reason string `json:"reason"`
	Origin string `json:"origin"`
	Action string `json:"action"`
	Count  int    `json:"count"`
}

// Event is a decision added, ended, banned or unbanned in a source's
// history. Addresses older than 30 days are truncated.
type Event struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Value     string    `json:"value"`
	Scope     string    `json:"scope"`
	Type      string    `json:"type"`
	Origin    string    `json:"origin"`
	Scenario  string    `json:"scenario"`
	Actor     string    `json:"actor"`
	At        time.Time `json:"at"`
	Truncated bool      `json:"truncated"`
	Place     string    `json:"place,omitempty"`
	Engine    string    `json:"engine,omitempty"`
}

// ServerView is a Server's CrowdSec. State is unknown before the first
// read; LAPI reports whether the Local API runs there.
type ServerView struct {
	State          string      `json:"state"`
	Version        string      `json:"version"`
	Mode           string      `json:"mode"`
	Message        string      `json:"message"`
	LAPI           bool        `json:"lapi"`
	Truncated      bool        `json:"truncated"`
	CheckedAt      *time.Time  `json:"checkedAt"`
	OKAt           *time.Time  `json:"okAt"`
	HostManagement bool        `json:"hostManagement"`
	Decisions      []Decision  `json:"decisions"`
	More           bool        `json:"more"`
	Alerts         []Alert     `json:"alerts"`
	Bouncers       []Bouncer   `json:"bouncers"`
	Machines       []Machine   `json:"machines"`
	Hub            []HubItem   `json:"hub"`
	Allowlists     []Allowlist `json:"allowlists"`
	Counts         []Count     `json:"counts"`
	Requests       []Request   `json:"requests"`
}

func (m *Module) visible(ctx context.Context, u platform.User, env string) bool {
	return u.Role == "admin" || m.CanRead == nil || m.CanRead(ctx, u.ID, "server", env)
}

// visibleSource reports whether a person reads a source: a Server they
// read, or a connection (fleet-wide, so any signed-in reader).
func (m *Module) visibleSource(ctx context.Context, u platform.User, env string) bool {
	return env == "" || m.visible(ctx, u, env)
}

const decisionColumns = `d.source,COALESCE(d.environment_id::text,''),COALESCE(d.lapi_id::text,''),COALESCE(e.name,l.name,''),d.decision_id,d.origin,d.type,d.scope,d.value,d.scenario,d.until,d.simulated,d.country,d.as_name,d.first_seen
 FROM crowdsec_decisions d LEFT JOIN environments e ON e.id=d.environment_id LEFT JOIN crowdsec_lapis l ON l.id=d.lapi_id`

func scanDecisions(rows pgx.Rows) ([]Decision, error) {
	defer rows.Close()
	out := []Decision{}
	for rows.Next() {
		var d Decision
		if err := rows.Scan(&d.Source, &d.EnvironmentID, &d.ConnectionID, &d.Place, &d.ID, &d.Origin, &d.Type, &d.Scope, &d.Value, &d.Scenario, &d.Until, &d.Simulated, &d.Country, &d.ASName, &d.FirstSeen); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

const alertColumns = `a.source,COALESCE(a.environment_id::text,''),COALESCE(a.lapi_id::text,''),COALESCE(e.name,l.name,''),a.alert_id,a.scenario,a.source_scope,a.source_value,a.country,a.as_name,a.as_number,a.events_count,a.decisions,a.machine_id,a.created_at,a.truncated
 FROM crowdsec_alerts a LEFT JOIN environments e ON e.id=a.environment_id LEFT JOIN crowdsec_lapis l ON l.id=a.lapi_id`

func scanAlerts(rows pgx.Rows) ([]Alert, error) {
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		if err := rows.Scan(&a.Source, &a.EnvironmentID, &a.ConnectionID, &a.Place, &a.ID, &a.Scenario, &a.SourceScope, &a.SourceValue, &a.Country, &a.ASName, &a.ASNumber, &a.EventsCount, &a.Decisions, &a.MachineID, &a.CreatedAt, &a.Truncated); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *Module) view(ctx context.Context, env string) (ServerView, error) {
	v := ServerView{State: "unknown", Decisions: []Decision{}, Alerts: []Alert{}, Bouncers: []Bouncer{}, Machines: []Machine{}, Hub: []HubItem{}, Allowlists: []Allowlist{}, Counts: []Count{}, Requests: []Request{}}
	if m.HostManagement {
		_ = m.DB.QueryRow(ctx, `SELECT enabled FROM host_management WHERE environment_id::text=$1`, env).Scan(&v.HostManagement)
	} else {
		v.HostManagement = true
	}
	err := m.DB.QueryRow(ctx, `SELECT state,version,mode,message,lapi,truncated,checked_at,ok_at FROM crowdsec_servers WHERE environment_id::text=$1`, env).
		Scan(&v.State, &v.Version, &v.Mode, &v.Message, &v.LAPI, &v.Truncated, &v.CheckedAt, &v.OKAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	rows, err := m.DB.Query(ctx, `SELECT `+decisionColumns+` WHERE d.source=$1 ORDER BY d.first_seen DESC,d.decision_id DESC LIMIT 5001`, "env:"+env)
	if err != nil {
		return v, err
	}
	if v.Decisions, err = scanDecisions(rows); err != nil {
		return v, err
	}
	if len(v.Decisions) > 5000 {
		v.Decisions, v.More = v.Decisions[:5000], true
	}
	rows, err = m.DB.Query(ctx, `SELECT `+alertColumns+` WHERE a.source=$1 AND a.created_at>$2 ORDER BY a.created_at DESC LIMIT 200`, "env:"+env, m.now().Add(-24*time.Hour))
	if err != nil {
		return v, err
	}
	if v.Alerts, err = scanAlerts(rows); err != nil {
		return v, err
	}
	s, _ := m.Settings(ctx)
	if v.Bouncers, err = m.bouncers(ctx, env, s); err != nil {
		return v, err
	}
	if v.Machines, err = m.machines(ctx, env, s); err != nil {
		return v, err
	}
	rows, err = m.DB.Query(ctx, `SELECT kind,name,status,local_version,latest_version,update_available,tainted FROM crowdsec_hub WHERE environment_id::text=$1 ORDER BY update_available DESC,kind,name`, env)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var h HubItem
		if rows.Scan(&h.Kind, &h.Name, &h.Status, &h.LocalVersion, &h.LatestVersion, &h.UpdateAvailable, &h.Tainted) == nil {
			v.Hub = append(v.Hub, h)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT name,description,items FROM crowdsec_allowlists WHERE environment_id::text=$1 ORDER BY name`, env)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var a Allowlist
		var raw []byte
		if rows.Scan(&a.Name, &a.Description, &raw) == nil {
			_ = json.Unmarshal(raw, &a.Items)
			if a.Items == nil {
				a.Items = []AllowlistItem{}
			}
			v.Allowlists = append(v.Allowlists, a)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT reason,origin,action,count FROM crowdsec_counts WHERE environment_id::text=$1 ORDER BY count DESC,reason LIMIT 200`, env)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var c Count
		if rows.Scan(&c.Reason, &c.Origin, &c.Action, &c.Count) == nil {
			v.Counts = append(v.Counts, c)
		}
	}
	rows.Close()
	v.Requests, err = m.listRequests(ctx, "server", env, 10)
	return v, err
}

func (m *Module) bouncers(ctx context.Context, env string, s Settings) ([]Bouncer, error) {
	rows, err := m.DB.Query(ctx, `SELECT b.environment_id::text,e.name,b.name,b.ip_address,b.type,b.version,b.auth_type,b.valid,b.last_pull FROM crowdsec_bouncers b
 JOIN environments e ON e.id=b.environment_id WHERE $1='' OR b.environment_id::text=$1 ORDER BY e.name,b.name`, env)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bouncer{}
	for rows.Next() {
		var b Bouncer
		if rows.Scan(&b.EnvironmentID, &b.Server, &b.Name, &b.IPAddress, &b.Type, &b.Version, &b.AuthType, &b.Valid, &b.LastPull) == nil {
			b.Stale = b.Valid && b.LastPull != nil && m.now().Sub(*b.LastPull) > time.Duration(s.BouncerStaleMinutes)*time.Minute
			out = append(out, b)
		}
	}
	return out, rows.Err()
}

func (m *Module) machines(ctx context.Context, env string, s Settings) ([]Machine, error) {
	rows, err := m.DB.Query(ctx, `SELECT x.environment_id::text,e.name,x.machine_id,x.ip_address,x.version,x.auth_type,x.validated,x.last_heartbeat FROM crowdsec_machines x
 JOIN environments e ON e.id=x.environment_id WHERE $1='' OR x.environment_id::text=$1 ORDER BY e.name,x.machine_id`, env)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Machine{}
	for rows.Next() {
		var x Machine
		if rows.Scan(&x.EnvironmentID, &x.Server, &x.MachineID, &x.IPAddress, &x.Version, &x.AuthType, &x.Validated, &x.LastHeartbeat) == nil {
			x.Stale = x.Validated && x.LastHeartbeat != nil && m.now().Sub(*x.LastHeartbeat) > time.Duration(s.MachineStaleMinutes)*time.Minute
			out = append(out, x)
		}
	}
	return out, rows.Err()
}

func (m *Module) server(w http.ResponseWriter, r *http.Request) {
	v, err := m.view(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec")
		return
	}
	platform.JSON(w, 200, v)
}

// readEvents is history, newest first: of a source when set.
func (m *Module) readEvents(ctx context.Context, src, q string, before int64, limit int) ([]Event, error) {
	rows, err := m.DB.Query(ctx, `SELECT x.id,x.kind,x.value,x.scope,x.type,x.origin,x.scenario,x.actor,x.at,x.truncated,COALESCE(e.name,l.name,'') FROM crowdsec_events x
 LEFT JOIN environments e ON e.id=x.environment_id LEFT JOIN crowdsec_lapis l ON l.id=x.lapi_id
 WHERE ($1='' OR x.source=$1) AND ($2=0 OR x.id<$2) AND ($3='' OR x.value=$3 OR x.scenario ILIKE '%'||$3||'%') ORDER BY x.id DESC LIMIT $4`, src, before, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if rows.Scan(&e.ID, &e.Kind, &e.Value, &e.Scope, &e.Type, &e.Origin, &e.Scenario, &e.Actor, &e.At, &e.Truncated, &e.Place) == nil {
			e.Engine = "crowdsec"
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

func pageArgs(r *http.Request) (string, int64, int) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	return clip(strings.TrimSpace(r.URL.Query().Get("q")), 200), before, limit
}

func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	q, before, limit := pageArgs(r)
	out, err := m.readEvents(r.Context(), "env:"+r.PathValue("id"), q, before, limit)
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec history")
		return
	}
	platform.JSON(w, 200, out)
}

// refresh reads a Server's CrowdSec now. It changes nothing on the Server.
func (m *Module) refresh(w http.ResponseWriter, r *http.Request) {
	env := r.PathValue("id")
	t, err := m.target(r.Context(), env)
	if err != nil {
		if m.HostManagement {
			platform.Error(w, 409, "Turn on host management for this Server to read CrowdSec")
		} else {
			platform.Error(w, 409, "CrowdSec is read on Servers with the WeManageIt agent")
		}
		return
	}
	if m.Status == nil {
		platform.Error(w, 502, "Agent transport unavailable")
		return
	}
	if err = m.poll(r.Context(), t); err != nil {
		platform.Error(w, 500, "Could not keep what CrowdSec answered")
		return
	}
	v, err := m.view(r.Context(), env)
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec")
		return
	}
	platform.JSON(w, 200, v)
}

// FleetServer is one Server on the CrowdSec page.
type FleetServer struct {
	EnvironmentID string     `json:"environmentId"`
	Name          string     `json:"name"`
	State         string     `json:"state"`
	Version       string     `json:"version"`
	Mode          string     `json:"mode"`
	Message       string     `json:"message"`
	LAPI          bool       `json:"lapi"`
	CheckedAt     *time.Time `json:"checkedAt"`
	Decisions     int        `json:"decisions"`
	Alerts24h     int        `json:"alerts24h"`
	Bouncers      int        `json:"bouncers"`
	StaleBouncers int        `json:"staleBouncers"`
	HubUpdates    int        `json:"hubUpdates"`
}

// Tally is a count by a name: a scope, type, origin, scenario, country or
// network.
type Tally struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Point is a number of new decisions in an hour.
type Point struct {
	At        time.Time `json:"at"`
	Decisions int       `json:"decisions"`
}

// Fleet is the CrowdSec page: Servers and connections, active decisions
// by scope, type and origin, alerts in 24 hours with their top scenarios,
// countries and networks, bouncers, machines, and new decisions per hour
// over 7 days.
type Fleet struct {
	Servers     []FleetServer `json:"servers"`
	Connections []Connection  `json:"connections"`
	Decisions   int           `json:"decisions"`
	Alerts24h   int           `json:"alerts24h"`
	Running     int           `json:"running"`
	ByScope     []Tally       `json:"byScope"`
	ByType      []Tally       `json:"byType"`
	ByOrigin    []Tally       `json:"byOrigin"`
	Scenarios   []Tally       `json:"scenarios"`
	Countries   []Tally       `json:"countries"`
	Networks    []Tally       `json:"networks"`
	Bouncers    []Bouncer     `json:"bouncers"`
	Machines    []Machine     `json:"machines"`
	Hourly      []Point       `json:"hourly"`
	// Plugins are installed plugins that look like CrowdSec ones; Core
	// reads CrowdSec itself and leaves them as they are.
	Plugins []string `json:"plugins"`
}

func tallies(m map[string]int, n int) []Tally {
	out := make([]Tally, 0, len(m))
	for k, v := range m {
		if k == "" {
			k = "Unknown"
		}
		out = append(out, Tally{k, v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// sources are the source keys a person reads: Servers they read and every
// connection.
func (m *Module) sources(ctx context.Context, u platform.User) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT 'env:'||environment_id::text,environment_id::text FROM crowdsec_servers UNION ALL SELECT 'lapi:'||id::text,'' FROM crowdsec_lapis`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var key, env string
		if rows.Scan(&key, &env) == nil && m.visibleSource(ctx, u, env) {
			out = append(out, key)
		}
	}
	return out, rows.Err()
}

func (m *Module) fleet(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the CrowdSec settings")
		return
	}
	f, err := m.readFleet(ctx, u, s)
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec")
		return
	}
	platform.JSON(w, 200, f)
}

func (m *Module) readFleet(ctx context.Context, u platform.User, s Settings) (Fleet, error) {
	now := m.now().UTC()
	f := Fleet{Servers: []FleetServer{}, Bouncers: []Bouncer{}, Machines: []Machine{}, Plugins: []string{}}
	rows, err := m.DB.Query(ctx, `SELECT s.environment_id::text,e.name,s.state,s.version,s.mode,s.message,s.lapi,s.checked_at,
 (SELECT count(*) FROM crowdsec_decisions d WHERE d.environment_id=s.environment_id),
 (SELECT count(*) FROM crowdsec_alerts a WHERE a.environment_id=s.environment_id AND a.created_at>$1),
 (SELECT count(*) FROM crowdsec_bouncers b WHERE b.environment_id=s.environment_id),
 (SELECT count(*) FROM crowdsec_bouncers b WHERE b.environment_id=s.environment_id AND b.valid AND b.last_pull < $2),
 (SELECT count(*) FROM crowdsec_hub h WHERE h.environment_id=s.environment_id AND h.update_available)
 FROM crowdsec_servers s JOIN environments e ON e.id=s.environment_id WHERE s.state<>'not_installed' ORDER BY e.name`,
		now.Add(-24*time.Hour), now.Add(-time.Duration(s.BouncerStaleMinutes)*time.Minute))
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var x FleetServer
		if rows.Scan(&x.EnvironmentID, &x.Name, &x.State, &x.Version, &x.Mode, &x.Message, &x.LAPI, &x.CheckedAt, &x.Decisions, &x.Alerts24h, &x.Bouncers, &x.StaleBouncers, &x.HubUpdates) == nil {
			f.Servers = append(f.Servers, x)
		}
	}
	rows.Close()
	kept := f.Servers[:0]
	for _, x := range f.Servers {
		if m.visible(ctx, u, x.EnvironmentID) {
			if x.State == "ok" {
				f.Running++
			}
			kept = append(kept, x)
		}
	}
	f.Servers = kept
	if f.Connections, err = m.Connections(ctx); err != nil {
		return f, err
	}
	keys, err := m.sources(ctx, u)
	if err != nil {
		return f, err
	}
	scope, typ, origin := map[string]int{}, map[string]int{}, map[string]int{}
	rows, err = m.DB.Query(ctx, `SELECT scope,type,origin,count(*) FROM crowdsec_decisions WHERE source = ANY($1) GROUP BY 1,2,3`, keys)
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var sc, t, o string
		var n int
		if rows.Scan(&sc, &t, &o, &n) == nil {
			scope[sc] += n
			typ[t] += n
			origin[o] += n
			f.Decisions += n
		}
	}
	rows.Close()
	f.ByScope, f.ByType, f.ByOrigin = tallies(scope, 10), tallies(typ, 10), tallies(origin, 10)
	scenario, country, network := map[string]int{}, map[string]int{}, map[string]int{}
	rows, err = m.DB.Query(ctx, `SELECT scenario,country,as_name,count(*) FROM crowdsec_alerts WHERE source = ANY($1) AND created_at>$2 GROUP BY 1,2,3`, keys, now.Add(-24*time.Hour))
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var sc, c, a string
		var n int
		if rows.Scan(&sc, &c, &a, &n) == nil {
			scenario[sc] += n
			country[c] += n
			network[a] += n
			f.Alerts24h += n
		}
	}
	rows.Close()
	f.Scenarios, f.Countries, f.Networks = tallies(scenario, 10), tallies(country, 10), tallies(network, 10)
	bouncers, err := m.bouncers(ctx, "", s)
	if err != nil {
		return f, err
	}
	for _, b := range bouncers {
		if m.visible(ctx, u, b.EnvironmentID) {
			f.Bouncers = append(f.Bouncers, b)
		}
	}
	machines, err := m.machines(ctx, "", s)
	if err != nil {
		return f, err
	}
	for _, x := range machines {
		if m.visible(ctx, u, x.EnvironmentID) {
			f.Machines = append(f.Machines, x)
		}
	}
	if f.Hourly, err = m.hourly(ctx, keys); err != nil {
		return f, err
	}
	if m.Plugins != nil {
		if p := m.Plugins(ctx); p != nil {
			f.Plugins = p
		}
	}
	return f, nil
}

// hourly is new decisions per hour over the last 7 days on the sources,
// zero hours filled in.
func (m *Module) hourly(ctx context.Context, keys []string) ([]Point, error) {
	end := m.now().UTC().Truncate(time.Hour)
	start := end.Add(-167 * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT date_trunc('hour',bucket),sum(decisions) FROM crowdsec_buckets WHERE bucket>=$1 AND source = ANY($2) GROUP BY 1`, start, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byHour := map[time.Time]int{}
	for rows.Next() {
		var at time.Time
		var n int
		if rows.Scan(&at, &n) == nil {
			byHour[at.UTC()] = n
		}
	}
	out := make([]Point, 0, 168)
	for t := start; !t.After(end); t = t.Add(time.Hour) {
		out = append(out, Point{At: t, Decisions: byHour[t]})
	}
	return out, rows.Err()
}

// DecisionFilter narrows active decisions. Q is an address (decisions on
// it or on a range holding it), a range (decisions inside it) or text in
// the scenario; Source, Type, Origin and Scope match exactly.
type DecisionFilter struct {
	Q, Source, Type, Origin, Scope string
	Limit                          int
}

// ActiveDecisions lists the active decisions in the sources the person
// reads (every source with a zero User and no CanRead), newest first.
func (m *Module) activeDecisions(ctx context.Context, u *platform.User, f DecisionFilter) ([]Decision, error) {
	if f.Limit <= 0 || f.Limit > 5000 {
		f.Limit = 1000
	}
	text, fetch := "", f.Limit*2
	var match []netip.Prefix
	if f.Q != "" {
		if p, err := intrusion.ParsePrefix(f.Q); err == nil {
			match, fetch = []netip.Prefix{p}, 50000
		} else {
			text = f.Q
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT `+decisionColumns+` WHERE ($1='' OR d.source=$1) AND ($2='' OR d.type=$2) AND ($3='' OR d.origin=$3) AND ($4='' OR lower(d.scope)=lower($4))
 AND ($5='' OR d.scenario ILIKE '%'||$5||'%' OR d.value=$5)
 ORDER BY d.first_seen DESC,d.decision_id DESC LIMIT $6`, f.Source, f.Type, f.Origin, f.Scope, text, fetch)
	if err != nil {
		return nil, err
	}
	list, err := scanDecisions(rows)
	if err != nil {
		return nil, err
	}
	kept := list[:0]
	for _, d := range list {
		if len(kept) >= f.Limit {
			break
		}
		if match != nil {
			p, err := intrusion.ParsePrefix(d.Value)
			if err != nil || !intrusion.Overlaps(match, p) {
				continue
			}
		}
		if u == nil || m.visibleSource(ctx, *u, d.EnvironmentID) {
			kept = append(kept, d)
		}
	}
	return kept, nil
}

func (m *Module) decisions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	u := platform.CurrentUser(r)
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := m.activeDecisions(r.Context(), &u, DecisionFilter{Q: clip(strings.TrimSpace(q.Get("q")), 200), Source: q.Get("source"), Type: q.Get("type"), Origin: q.Get("origin"), Scope: q.Get("scope"), Limit: limit})
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec decisions")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) alertList(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q, before, limit := pageArgs(r)
	src := r.URL.Query().Get("source")
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours <= 0 || hours > 24*365 {
		hours = 24
	}
	var beforeAt *time.Time
	if before > 0 {
		t := time.Unix(before, 0)
		beforeAt = &t
	}
	rows, err := m.DB.Query(ctx, `SELECT `+alertColumns+` WHERE ($1='' OR a.source=$1) AND a.created_at>$2 AND ($3::timestamptz IS NULL OR a.created_at<$3)
 AND ($4='' OR a.source_value=$4 OR a.scenario ILIKE '%'||$4||'%' OR a.country=$4 OR a.as_name ILIKE '%'||$4||'%') ORDER BY a.created_at DESC LIMIT $5`,
		src, m.now().Add(-time.Duration(hours)*time.Hour), beforeAt, q, limit*2)
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec alerts")
		return
	}
	list, err := scanAlerts(rows)
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec alerts")
		return
	}
	kept := list[:0]
	for _, a := range list {
		if len(kept) < limit && m.visibleSource(ctx, u, a.EnvironmentID) {
			kept = append(kept, a)
		}
	}
	platform.JSON(w, 200, kept)
}

// listRequests is the latest requests, of one Server or connection when id
// is set.
func (m *Module) listRequests(ctx context.Context, kind, id string, limit int) ([]Request, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,op,scope,value,params,targets,state,approval_id,message,requested_by_name,created_at,started_at,finished_at FROM crowdsec_requests
 WHERE $1='' OR targets @> jsonb_build_array(jsonb_build_object('kind',$2::text,'id',$1::text)) ORDER BY created_at DESC LIMIT $3`, id, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Request{}
	for rows.Next() {
		var q Request
		var rawParams, rawSteps []byte
		if err := rows.Scan(&q.ID, &q.Op, &q.Scope, &q.Value, &rawParams, &rawSteps, &q.State, &q.ApprovalID, &q.Message, &q.RequestedBy, &q.CreatedAt, &q.StartedAt, &q.FinishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rawParams, &q.Params)
		_ = json.Unmarshal(rawSteps, &q.Steps)
		if q.Steps == nil {
			q.Steps = []Step{}
		}
		if q.Params == nil {
			q.Params = map[string]any{}
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (m *Module) requests(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	env := r.URL.Query().Get("environment")
	if env != "" && !m.visible(ctx, u, env) {
		platform.Error(w, 403, "You do not have permission for this operation")
		return
	}
	kind := ""
	if env != "" {
		kind = "server"
	}
	list, err := m.listRequests(ctx, kind, env, 100)
	if err != nil {
		platform.Error(w, 500, "Could not read CrowdSec requests")
		return
	}
	// People see requests whose every Server they read.
	kept := list[:0]
	for _, q := range list {
		ok := true
		for _, s := range q.Steps {
			ok = ok && (s.Kind != "server" || m.visible(ctx, u, s.ID))
		}
		if ok {
			kept = append(kept, q)
		}
	}
	platform.JSON(w, 200, kept)
}
