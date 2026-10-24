package uptime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// VantageAgent is an uptime agent as the Vantage points page shows it.
type VantageAgent struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Tags []string `json:"tags"`
	// State is fresh (results within 90 seconds), stale (connected, but no
	// recent results), offline (the agent's liveness) or revoked.
	State       string     `json:"state"`
	Online      bool       `json:"online"`
	Mode        string     `json:"mode"`
	LastSeen    time.Time  `json:"lastSeen"`
	LastResults *time.Time `json:"lastResults"`
	// Plan is the plan version Core holds for it; RunningPlan the one it
	// reports running.
	Plan        int        `json:"plan"`
	RunningPlan int        `json:"runningPlan"`
	PlanSentAt  *time.Time `json:"planSentAt"`
	PlanError   string     `json:"planError"`
	Results     int64      `json:"results"`
	Late        int64      `json:"late"`
	CoreAddress string     `json:"coreAddress"`
	// Monitors counts what it checks; Names lists up to 20 of them.
	Monitors int      `json:"monitors"`
	Names    []string `json:"names"`
	// Watcher is its watcher priority (0: not a watcher).
	Watcher int `json:"watcher"`
	// Enabled is set once an administrator (or its install key) approved
	// it as a vantage point; only then does it get a plan. Trusted agents
	// also receive monitor credentials and may be watchers.
	Enabled   bool       `json:"enabled"`
	Trusted   bool       `json:"trusted"`
	EnabledAt *time.Time `json:"enabledAt"`
	EnabledBy string     `json:"enabledBy"`
}

// VantageRequest is a server whose agent posted uptime results without
// being an approved vantage point.
type VantageRequest struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Tags    []string  `json:"tags"`
	FirstAt time.Time `json:"firstAt"`
	LastAt  time.Time `json:"lastAt"`
	Posts   int64     `json:"posts"`
}

// VantageDefaults choose agents for monitors left at the default: any
// Any of the uptime agents, with Tag when set, agreeing by Quorum.
type VantageDefaults struct {
	Any    int    `json:"any"`
	Quorum string `json:"quorum"`
	Tag    string `json:"tag"`
}

// VantagePoints is the Vantage points page: Core's network, the uptime
// agents, the watchers and the defaults.
type VantagePoints struct {
	Core      HealthState     `json:"core"`
	Scheduler bool            `json:"scheduler"`
	Agents    []VantageAgent  `json:"agents"`
	Watchers  []Watcher       `json:"watchers"`
	Defaults  VantageDefaults `json:"defaults"`
	// Requests are agents waiting for an administrator's approval.
	Requests []VantageRequest `json:"requests"`
}

// Watcher is an agent that tells people when Core is unreachable, in
// priority order, with the Alerters it may send through.
type Watcher struct {
	AgentID  string   `json:"agentId"`
	Name     string   `json:"name,omitempty"`
	Priority int      `json:"priority"`
	Alerters []string `json:"alerters"`
}

func (m *Module) loadWatchers(r *http.Request) ([]Watcher, error) {
	rows, err := m.DB.Query(r.Context(), `SELECT w.environment_id::text,e.name,w.priority,w.alerters::text[] FROM uptime_watchers w JOIN environments e ON e.id=w.environment_id ORDER BY w.priority`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Watcher, error) {
		var w Watcher
		err := row.Scan(&w.AgentID, &w.Name, &w.Priority, &w.Alerters)
		if w.Alerters == nil {
			w.Alerters = []string{}
		}
		return w, err
	})
}

func (m *Module) vantagePoints(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	agents, err := m.uptimeAgents(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the vantage points")
		return
	}
	watchers, err := m.loadWatchers(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the watchers")
		return
	}
	priority := map[string]int{}
	for _, x := range watchers {
		priority[x.AgentID] = x.Priority
	}
	reach := platform.Reaching(r, "read")
	m.vs.mu.Lock()
	counts, names := map[string]int{}, map[string][]string{}
	for id, p := range m.vs.agentP {
		counts[id] = len(p.Monitors)
		for _, mon := range p.Monitors {
			if len(names[id]) < 20 && reach("uptime-monitor", mon.ID) {
				names[id] = append(names[id], mon.Name)
			}
		}
	}
	m.vs.mu.Unlock()
	now := m.now()
	out := VantagePoints{Core: m.health.state(), Scheduler: m.sched.running.Load(), Agents: []VantageAgent{}, Watchers: watchers}
	out.Defaults.Any, out.Defaults.Quorum, out.Defaults.Tag = m.vantageDefaults(ctx)
	rows, err := m.DB.Query(ctx, `SELECT r.environment_id::text,e.name,e.tags,r.first_at,r.last_at,r.posts FROM uptime_agent_requests r
 JOIN environments e ON e.id=r.environment_id JOIN agents a ON a.id=r.environment_id WHERE NOT a.revoked ORDER BY r.last_at DESC LIMIT 100`)
	if err == nil {
		out.Requests, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (VantageRequest, error) {
			var q VantageRequest
			err := row.Scan(&q.ID, &q.Name, &q.Tags, &q.FirstAt, &q.LastAt, &q.Posts)
			if q.Tags == nil {
				q.Tags = []string{}
			}
			return q, err
		})
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the vantage points")
		return
	}
	if out.Requests == nil {
		out.Requests = []VantageRequest{}
	}
	for _, a := range agents {
		window := 60 * time.Second
		if a.mode == "async" {
			window = time.Duration(a.checkinEvery*2+60) * time.Second
		}
		online := !a.revoked && now.Sub(a.lastSeen) < window
		state := "offline"
		switch {
		case a.revoked:
			state = "revoked"
		case online && a.lastResults != nil && now.Sub(*a.lastResults) < 90*time.Second:
			state = "fresh"
		case online:
			state = "stale"
		}
		list := names[a.id]
		sort.Strings(list)
		if list == nil {
			list = []string{}
		}
		if a.tags == nil {
			a.tags = []string{}
		}
		out.Agents = append(out.Agents, VantageAgent{ID: a.id, Name: a.name, Tags: a.tags, State: state, Online: online, Mode: a.mode, LastSeen: a.lastSeen,
			LastResults: a.lastResults, Plan: a.version, RunningPlan: a.running, PlanSentAt: a.planSentAt, PlanError: a.planError, Results: a.results,
			Late: a.late, CoreAddress: a.core, Monitors: counts[a.id], Names: list, Watcher: priority[a.id],
			Enabled: a.enabled, Trusted: a.trusted, EnabledAt: a.enabledAt, EnabledBy: a.enabledBy})
	}
	scopeVantage(&out, reach)
	platform.JSON(w, 200, out)
}

func (m *Module) saveVantageDefaults(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VantageDefaults
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Tag = strings.TrimSpace(in.Tag)
	if in.Quorum == "" {
		in.Quorum = QuorumMajority
	}
	switch {
	case in.Any < 1 || in.Any > 10:
		platform.Error(w, 400, "Check from any 1 to 10 agents")
		return
	case !slices.Contains([]string{QuorumAll, QuorumMajority, QuorumAny}, in.Quorum):
		platform.Error(w, 400, "The agreement is all, majority or any")
		return
	case utf8.RuneCountInString(in.Tag) > 40:
		platform.Error(w, 400, "Agent tags have up to 40 characters")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the defaults")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE uptime_settings SET vantage_any=$1,vantage_quorum=$2,vantage_tag=$3,updated_at=now() WHERE id=1`, in.Any, in.Quorum, in.Tag); err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.vantage.defaults", "uptime-settings", "success", nil, in)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the defaults")
		return
	}
	m.vantageChanged()
	platform.JSON(w, 200, in)
}

// VantageAgentSettings approves a server as an uptime vantage point (or
// withdraws it) and says whether it is trusted with monitor credentials.
type VantageAgentSettings struct {
	Enabled bool `json:"enabled"`
	Trusted bool `json:"trusted"`
}

// EnableVantage makes a server an approved uptime vantage point inside tx,
// for the agents module to call when an agent enrols with an install key
// created with uptime checks. It is idempotent, never trusts the server
// and never lowers trust.
func (m *Module) EnableVantage(ctx context.Context, tx pgx.Tx, environmentID string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO uptime_agents(environment_id,enabled,enabled_at,enabled_by) VALUES($1,true,now(),'install key')
 ON CONFLICT(environment_id) DO UPDATE SET enabled=true,enabled_at=now(),enabled_by=EXCLUDED.enabled_by WHERE NOT uptime_agents.enabled`,
		environmentID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM uptime_agent_requests WHERE environment_id=$1`, environmentID)
	m.vantageChanged()
	return err
}

// setVantageAgent approves, trusts or withdraws a server as a vantage
// point. Withdrawing also drops its trust and its watcher role.
func (m *Module) setVantageAgent(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	var in VantageAgentSettings
	if !uuidPattern.MatchString(id) || !platform.Decode(w, r, &in) {
		if !uuidPattern.MatchString(id) {
			platform.Error(w, 404, "Server not found")
		}
		return
	}
	if !in.Enabled {
		in.Trusted = false
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the vantage point")
		return
	}
	defer tx.Rollback(ctx)
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents WHERE id=$1 AND NOT revoked)`, id).Scan(&ok); err != nil || !ok {
		platform.Error(w, 404, "Server not found or its agent is revoked")
		return
	}
	by := platform.CurrentUser(r).Username
	if _, err = tx.Exec(ctx, `INSERT INTO uptime_agents(environment_id,enabled,trusted,enabled_at,enabled_by) VALUES($1,$2,$3,CASE WHEN $2 THEN now() END,CASE WHEN $2 THEN $4 ELSE '' END)
 ON CONFLICT(environment_id) DO UPDATE SET enabled=EXCLUDED.enabled,trusted=EXCLUDED.trusted,
 enabled_at=CASE WHEN EXCLUDED.enabled AND NOT uptime_agents.enabled THEN now() WHEN EXCLUDED.enabled THEN uptime_agents.enabled_at END,
 enabled_by=CASE WHEN EXCLUDED.enabled AND NOT uptime_agents.enabled THEN EXCLUDED.enabled_by WHEN EXCLUDED.enabled THEN uptime_agents.enabled_by ELSE '' END`,
		id, in.Enabled, in.Trusted, by); err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM uptime_agent_requests WHERE environment_id=$1`, id)
	}
	if err == nil && !in.Trusted {
		_, err = tx.Exec(ctx, `DELETE FROM uptime_watchers WHERE environment_id=$1`, id)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.vantage.agent", "environment:"+id, "success", nil, in)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the vantage point")
		return
	}
	m.vantageChanged()
	platform.JSON(w, 200, in)
}

// dismissVantageRequest forgets a server's request to be a vantage point;
// it comes back if the agent posts again.
func (m *Module) dismissVantageRequest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Request not found")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM uptime_agent_requests WHERE environment_id=$1`, id)
	if err != nil {
		platform.Error(w, 500, "Could not dismiss the request")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Request not found")
		return
	}
	platform.Audit(m.DB, r, "uptime.vantage.request.dismiss", "environment:"+id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// watchers lists the watchers and the Alerter kinds they may use.
func (m *Module) watchers(w http.ResponseWriter, r *http.Request) {
	list, err := m.loadWatchers(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the watchers")
		return
	}
	kinds := m.WatcherKinds
	if kinds == nil {
		kinds = []string{}
	}
	platform.JSON(w, 200, map[string]any{"watchers": scopeWatchers(list, platform.Reaching(r, "read")), "kinds": kinds})
}

// saveWatchers replaces the watchers: 0–3 uptime agents, in priority
// order, each with the Alerters it may send through.
func (m *Module) saveWatchers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Watchers []Watcher `json:"watchers"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Watchers) > 3 {
		platform.Error(w, 400, "Choose up to 3 watchers")
		return
	}
	ctx := r.Context()
	seen := map[string]bool{}
	for i := range in.Watchers {
		x := &in.Watchers[i]
		if !uuidPattern.MatchString(x.AgentID) || seen[x.AgentID] {
			platform.Error(w, 400, "Choose each watcher once, by its server ID")
			return
		}
		seen[x.AgentID] = true
		var ok bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_agents u JOIN agents a ON a.id=u.environment_id WHERE u.environment_id=$1 AND NOT a.revoked AND u.enabled AND u.trusted)`, x.AgentID).Scan(&ok); err != nil || !ok {
			platform.Error(w, 400, "Watchers are trusted uptime vantage points: they keep copies of their Alerters' addresses and tokens")
			return
		}
		if x.Alerters == nil {
			x.Alerters = []string{}
		}
		if len(x.Alerters) == 0 || len(x.Alerters) > 10 {
			platform.Error(w, 400, "Give each watcher 1 to 10 Alerters")
			return
		}
		for _, a := range x.Alerters {
			if !uuidPattern.MatchString(a) {
				platform.Error(w, 400, "Alerters are named by their IDs")
				return
			}
		}
		if m.WatcherAlerters != nil {
			valid, err := m.WatcherAlerters(ctx, x.Alerters)
			if err != nil || len(valid) != len(slices.Compact(slices.Sorted(slices.Values(x.Alerters)))) {
				platform.Error(w, 400, "Watchers can only use enabled Alerters of plain HTTPS kinds: "+strings.Join(m.WatcherKinds, ", "))
				return
			}
		}
		x.Priority = i + 1
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the watchers")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM uptime_watchers`); err == nil {
		for _, x := range in.Watchers {
			if _, err = tx.Exec(ctx, `INSERT INTO uptime_watchers(environment_id,priority,alerters) VALUES($1,$2,$3::uuid[])`, x.AgentID, x.Priority, x.Alerters); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.watchers", "uptime-watchers", "success", nil, in.Watchers)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the watchers")
		return
	}
	m.vantageChanged()
	m.watchers(w, r)
}

// MonitorVantage is a monitor's vantage points: how it is checked, each
// point's latest result, and the latest decision.
type MonitorVantage struct {
	Vantage Vantage `json:"vantage"`
	// Where and Quorum are what applies now, defaults included.
	Where  string         `json:"where"`
	Quorum string         `json:"quorum"`
	Points []VantagePoint `json:"points"`
	// Decision is the latest decided beat's agreement, when vantage points
	// decided it.
	Decision   *Verified  `json:"decision"`
	DecisionAt *time.Time `json:"decisionAt"`
	Degraded   bool       `json:"degraded"`
}

// VantagePoint is one point's latest result for a monitor.
type VantagePoint struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Assigned is false for agents that checked it before but no longer do.
	Assigned  bool       `json:"assigned"`
	Online    bool       `json:"online"`
	Fresh     bool       `json:"fresh"`
	At        *time.Time `json:"at"`
	Status    *int       `json:"status"`
	LatencyMs *int       `json:"latencyMs"`
	Message   string     `json:"message"`
	Late      bool       `json:"late"`
}

func (m *Module) monitorVantage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mon, err := m.one(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	p := m.planOf(mon.ID)
	out := MonitorVantage{Vantage: mon.Vantage, Where: p.where, Quorum: p.quorum, Points: []VantagePoint{}, Degraded: m.health.isDegraded()}
	var raw []byte
	var at time.Time
	if m.DB.QueryRow(ctx, `SELECT verified,at FROM uptime_beats WHERE monitor_id=$1 AND vantage IN ('core','agents') AND verified IS NOT NULL ORDER BY at DESC LIMIT 1`, mon.ID).Scan(&raw, &at) == nil {
		var v Verified
		if json.Unmarshal(raw, &v) == nil {
			out.Decision, out.DecisionAt = &v, &at
		}
	}
	if p.where != WhereAgents {
		core := VantagePoint{ID: "core", Name: "WeManageIt", Assigned: true, Online: true, Fresh: true, Message: mon.State.Message}
		core.At, core.LatencyMs = mon.State.LastCheck, mon.State.LatencyMs
		if s := statusNumber(mon.State.Status); s >= 0 {
			core.Status = &s
		}
		if out.Decision != nil && out.Decision.Core != nil && out.DecisionAt != nil && mon.State.LastCheck != nil && !out.DecisionAt.Before(*mon.State.LastCheck) {
			down := Down
			core.Status, core.Message = &down, out.Decision.Core.Message
		}
		out.Points = append(out.Points, core)
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (b.vantage) b.vantage,COALESCE(e.name,''),b.at,b.status,b.latency_ms,b.message,b.late FROM uptime_beats b
 LEFT JOIN environments e ON e.id::text=b.vantage WHERE b.monitor_id=$1 AND b.vantage NOT IN ('core','agents') AND b.at>now()-interval '7 days' ORDER BY b.vantage,b.at DESC`, mon.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the vantage points")
		return
	}
	defer rows.Close()
	listed := map[string]bool{}
	now := m.now()
	interval := time.Duration(mon.IntervalSeconds) * time.Second
	for rows.Next() {
		var pt VantagePoint
		var at time.Time
		var status int
		if err := rows.Scan(&pt.ID, &pt.Name, &at, &status, &pt.LatencyMs, &pt.Message, &pt.Late); err != nil {
			platform.Error(w, 500, "Could not load the vantage points")
			return
		}
		pt.At, pt.Status = &at, &status
		pt.Assigned = slices.Contains(p.agents, pt.ID)
		pt.Online = m.agentOnline(ctx, pt.ID)
		m.vs.mu.Lock()
		ans, ok := m.vs.latest[mon.ID][pt.ID]
		m.vs.mu.Unlock()
		pt.Fresh = ok && pt.Online && now.Sub(ans.at) <= freshness(interval)
		if pt.Name == "" {
			pt.Name = m.agentName(pt.ID)
		}
		listed[pt.ID] = true
		out.Points = append(out.Points, pt)
	}
	for _, a := range p.agents {
		if !listed[a] {
			out.Points = append(out.Points, VantagePoint{ID: a, Name: m.agentName(a), Assigned: true, Online: m.agentOnline(ctx, a)})
		}
	}
	hidePoints(out.Points, platform.Reaching(r, "read"))
	platform.JSON(w, 200, out)
}

// hidePoints replaces the ID and name of each vantage point (an agent's
// server) the person may not read: a permission on a monitor does not
// reveal the servers that check it. Their results stay, under a
// placeholder.
func hidePoints(points []VantagePoint, reach platform.Reach) {
	if platform.Everything(reach) {
		return
	}
	n := 0
	for i := range points {
		if points[i].ID != "core" && !reach("server", points[i].ID) {
			n++
			points[i].ID, points[i].Name = fmt.Sprintf("hidden-%d", n), "Another server"
		}
	}
}

// scopeVantage keeps the uptime agents, requests and watchers on servers
// the person may read, and the names of the monitors they may read.
func scopeVantage(out *VantagePoints, reach platform.Reach) {
	if platform.Everything(reach) {
		return
	}
	agents := []VantageAgent{}
	for _, a := range out.Agents {
		if reach("server", a.ID) {
			agents = append(agents, a)
		}
	}
	out.Agents = agents
	requests := []VantageRequest{}
	for _, q := range out.Requests {
		if reach("server", q.ID) {
			requests = append(requests, q)
		}
	}
	out.Requests = requests
	out.Watchers = scopeWatchers(out.Watchers, reach)
}

// scopeWatchers keeps the watchers on servers the person may read.
func scopeWatchers(list []Watcher, reach platform.Reach) []Watcher {
	if platform.Everything(reach) {
		return list
	}
	out := []Watcher{}
	for _, x := range list {
		if reach("server", x.AgentID) {
			out = append(out, x)
		}
	}
	return out
}
