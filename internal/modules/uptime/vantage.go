package uptime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/edition"
	"wemanageit/internal/probe"
)

// Vantage points (docs/design/status-monitoring.md §7): Core and agents
// started with -uptime. Each monitor says where it is checked, by which
// agents and how they agree. Core sends every uptime agent its plan,
// receives their results, and decides each check by consensus.

// schemaAgentTypes keeps the monitor types each uptime agent runs: agents
// built without the heavy drivers leave some out.
const schemaAgentTypes = `ALTER TABLE uptime_agents ADD COLUMN types text[];`

// schemaVantage adds what agent-verified checks need: each beat's vantage
// agreement and whether it arrived late, the uptime agents and their plans,
// the Core-down watchers, the canaries and the vantage defaults.
const schemaVantage = `ALTER TABLE uptime_beats ADD COLUMN verified jsonb,ADD COLUMN late boolean NOT NULL DEFAULT false;
CREATE TABLE uptime_agents(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,core_address text NOT NULL DEFAULT '',
 plan_version integer NOT NULL DEFAULT 0,plan_digest text NOT NULL DEFAULT '',running_plan integer NOT NULL DEFAULT 0,plan_sent_at timestamptz,
 plan_error text NOT NULL DEFAULT '',last_results timestamptz,results bigint NOT NULL DEFAULT 0,late bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE uptime_watchers(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 priority integer NOT NULL UNIQUE CHECK(priority BETWEEN 1 AND 3),alerters uuid[] NOT NULL DEFAULT '{}');
ALTER TABLE uptime_settings ADD COLUMN canaries text[] NOT NULL DEFAULT '{gateway,1.1.1.1:53,9.9.9.9:53,public}',
 ADD COLUMN vantage_any integer NOT NULL DEFAULT 2,ADD COLUMN vantage_quorum text NOT NULL DEFAULT 'all',ADD COLUMN vantage_tag text NOT NULL DEFAULT '';`

// schemaVantageTrust makes being a vantage point an explicit capability
// (docs/security/07-uptime-agents.md). An agent no longer becomes one by
// posting results: an administrator approves it (or its install key did,
// through EnableVantage).
// Agents that already ran uptime checks stay approved; the rest wait for an
// administrator. Trusted agents receive monitor credentials and may watch
// Core; existing watchers were chosen by an administrator, so they are
// trusted. plan_monitors are the monitors in the agent's current plan, so
// every Core accepts results only for those. Requests remember agents that
// posted without approval. The default agreement becomes majority, with
// Core counted.
const schemaVantageTrust = `ALTER TABLE uptime_agents ADD COLUMN enabled boolean NOT NULL DEFAULT false,ADD COLUMN trusted boolean NOT NULL DEFAULT false,
 ADD COLUMN enabled_at timestamptz,ADD COLUMN enabled_by text NOT NULL DEFAULT '',ADD COLUMN plan_monitors uuid[];
UPDATE uptime_agents SET enabled=true,enabled_at=created_at,enabled_by='upgrade' WHERE types IS NOT NULL OR results>0;
UPDATE uptime_agents SET trusted=true WHERE enabled AND environment_id IN (SELECT environment_id FROM uptime_watchers);
DELETE FROM uptime_watchers WHERE environment_id NOT IN (SELECT environment_id FROM uptime_agents WHERE enabled AND trusted);
CREATE TABLE uptime_agent_requests(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 first_at timestamptz NOT NULL DEFAULT now(),last_at timestamptz NOT NULL DEFAULT now(),posts bigint NOT NULL DEFAULT 1);
ALTER TABLE uptime_settings ALTER COLUMN vantage_quorum SET DEFAULT 'majority';
UPDATE uptime_settings SET vantage_quorum='majority' WHERE vantage_quorum='all';`

// Where a monitor is checked.
const (
	WhereCore   = "core"
	WhereAgents = "agents"
	WhereBoth   = "core+agents"
)

// Vantage is a monitor's choice of vantage points. Empty Where is the
// default: core+agents once any uptime agent exists, core before. Agents
// names chosen servers; otherwise Any picks that many uptime agents
// (0: the default), with Tag when set. Quorum is all, majority or any
// (empty: the default, majority).
type Vantage struct {
	Where  string   `json:"where"`
	Agents []string `json:"agents"`
	Any    int      `json:"any"`
	Tag    string   `json:"tag"`
	Quorum string   `json:"quorum"`
	// Secrets lets every uptime agent that checks the monitor receive its
	// credentials (sealed settings and proxy password). Without it, a
	// monitor that has any is checked only by trusted agents.
	Secrets bool `json:"secrets"`
}

// clean checks a monitor's vantage settings for its type.
func (v *Vantage) clean(typ string) error {
	if v.Agents == nil {
		v.Agents = []string{}
	}
	v.Tag = strings.TrimSpace(v.Tag)
	switch {
	case !slices.Contains([]string{"", WhereCore, WhereAgents, WhereBoth}, v.Where):
		return errors.New("Check from core, agents or core+agents")
	case !slices.Contains([]string{"", QuorumAll, QuorumMajority, QuorumAny}, v.Quorum):
		return errors.New("The agreement is all, majority or any")
	case len(v.Agents) > 20:
		return errors.New("Choose up to 20 agents")
	case v.Any < 0 || v.Any > 10:
		return errors.New("Use any 1 to 10 agents")
	case utf8.RuneCountInString(v.Tag) > 40:
		return errors.New("Agent tags have up to 40 characters")
	case v.Where != "" && v.Where != WhereCore && !agentCapable(typ):
		return fmt.Errorf("Agents cannot check %s monitors; check them from Core", typ)
	case probe.AgentOnly(typ) && v.Where == WhereCore:
		return fmt.Errorf("Only agents with -uptime can check %s monitors", typ)
	}
	for _, a := range v.Agents {
		if !uuidPattern.MatchString(a) {
			return errors.New("Agents are named by their IDs")
		}
	}
	return nil
}

// agentCapable says whether agents can run a monitor type: probe's
// checkers, except containers (Core's environments), real browsers and
// GameDig, which need what only Core has.
func agentCapable(typ string) bool {
	return probe.Known(typ) && !slices.Contains([]string{"docker", "real-browser", "gamedig"}, typ)
}

// vantagePlan is how a monitor is checked now: where, by which agents,
// with which quorum.
type vantagePlan struct {
	where  string
	quorum string
	agents []string
	// withheld is set when agents were left out because the monitor's
	// credentials are not shared with them.
	withheld bool
}

// answer is an agent's latest result for a monitor; at is when Core
// received it.
type answer struct {
	agent   string
	up      bool
	at      time.Time
	message string
	latency int
}

// AgentLink connects the module to the agents module.
type AgentLink struct {
	Online func(ctx context.Context, id string) bool
	Asleep func(ctx context.Context, id string) bool
	Wake   func(ctx context.Context, id string) error
	Call   func(ctx context.Context, id, kind string, body []byte) ([]byte, error)
}

// vantageState is the module's view of the vantage points.
type vantageState struct {
	mu       sync.Mutex
	latest   map[string]map[string]answer
	plans    map[string]vantagePlan
	agentP   map[string]*agentprotocol.UptimePlan
	running  map[string]int
	sending  map[string]attempt
	online   map[string]onlineAt
	names    map[string]string
	pathOpen map[string]bool
	pathSeen map[string]bool
	dirty    atomic.Bool
	busy     atomic.Bool
	built    time.Time
	canaryAt time.Time
	canaryOn atomic.Bool
	limiter  postLimiter
}

// attempt is the last plan version sent to an agent, and when.
type attempt struct {
	version int
	at      time.Time
}

type onlineAt struct {
	online bool
	at     time.Time
}

func newVantageState() *vantageState {
	v := &vantageState{latest: map[string]map[string]answer{}, plans: map[string]vantagePlan{}, agentP: map[string]*agentprotocol.UptimePlan{},
		running: map[string]int{}, sending: map[string]attempt{}, online: map[string]onlineAt{}, names: map[string]string{},
		pathOpen: map[string]bool{}, pathSeen: map[string]bool{}}
	v.dirty.Store(true)
	return v
}

// changed asks for the plans to be built again.
func (m *Module) vantageChanged() { m.vs.dirty.Store(true) }

// planOf is how a monitor is checked now; core until plans are built.
func (m *Module) planOf(id string) vantagePlan {
	m.vs.mu.Lock()
	defer m.vs.mu.Unlock()
	if p, ok := m.vs.plans[id]; ok {
		return p
	}
	return vantagePlan{where: WhereCore, quorum: QuorumMajority}
}

// agentOnline is the agents module's liveness, cached for 5 seconds.
func (m *Module) agentOnline(ctx context.Context, id string) bool {
	now := time.Now()
	m.vs.mu.Lock()
	c, ok := m.vs.online[id]
	m.vs.mu.Unlock()
	if ok && now.Sub(c.at) < 5*time.Second {
		return c.online
	}
	online := m.Agents.Online != nil && m.Agents.Online(ctx, id)
	m.vs.mu.Lock()
	m.vs.online[id] = onlineAt{online, now}
	m.vs.mu.Unlock()
	return online
}

// freshness is how old an agent's scheduled result may be to count.
func freshness(interval time.Duration) time.Duration { return 2*interval + 30*time.Second }

// fresh returns the fresh answers of a monitor's agents: received within
// 2 × interval + 30 s from an agent that is online.
func (m *Module) fresh(ctx context.Context, id string, agents []string, interval time.Duration, now time.Time) []answer {
	m.vs.mu.Lock()
	cands := []answer{}
	for _, a := range agents {
		if ans, ok := m.vs.latest[id][a]; ok && now.Sub(ans.at) <= freshness(interval) {
			cands = append(cands, ans)
		}
	}
	m.vs.mu.Unlock()
	out := cands[:0]
	for _, a := range cands {
		if m.agentOnline(ctx, a.agent) {
			out = append(out, a)
		}
	}
	return out
}

func (m *Module) agentName(id string) string {
	m.vs.mu.Lock()
	defer m.vs.mu.Unlock()
	if n := m.vs.names[id]; n != "" {
		return n
	}
	return "agent " + id[:min(8, len(id))]
}

func (m *Module) points(answers []answer) []Point {
	out := make([]Point, len(answers))
	for i, a := range answers {
		out[i] = Point{Name: m.agentName(a.agent), Up: a.up}
	}
	return out
}

// remember keeps an agent's answer for consensus.
func (m *Module) remember(monitor string, a answer) {
	m.vs.mu.Lock()
	defer m.vs.mu.Unlock()
	if m.vs.latest[monitor] == nil {
		m.vs.latest[monitor] = map[string]answer{}
	}
	if old, ok := m.vs.latest[monitor][a.agent]; ok && old.at.After(a.at) {
		return
	}
	m.vs.latest[monitor][a.agent] = a
}

// Verified is what a decided beat records about its vantage points.
type Verified struct {
	Quorum   string          `json:"quorum"`
	Result   string          `json:"result"`
	Degraded bool            `json:"degraded,omitempty"`
	Core     *VerifiedPoint  `json:"core,omitempty"`
	Agents   []VerifiedPoint `json:"agents"`
	// Note is "verified", "not verified", "disputed" (too few agents saw it
	// up to overrule Core) or "path" (Core's path failing).
	Note string `json:"note"`
}

// VerifiedPoint is one vantage point's answer in a decided beat.
type VerifiedPoint struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Up      bool      `json:"up"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// judge decides a Core check of a monitor checked from core (in degraded
// mode) or core+agents. It returns the status to apply, what the vantage
// points said, and unknown when nothing can be decided.
func (s *scheduler) judge(ctx context.Context, id string, l *live, r *probe.Result, vp vantagePlan) (int, *Verified, bool) {
	m := s.m
	now := m.now()
	degraded := m.health.isDegraded()
	if r.Up {
		m.resolvePath(ctx, id)
		m.health.observe(now, id, false)
		return Up, nil, false
	}
	if vp.where != WhereBoth || len(vp.agents) == 0 {
		m.health.observe(now, id, false)
		if degraded {
			return 0, nil, true
		}
		return Down, nil, false
	}
	s.mu.Lock()
	final := l.maxRetries == 0 || l.retries >= l.maxRetries || r.NoRetry
	interval, name := l.interval, l.name
	s.mu.Unlock()
	answers := m.fresh(ctx, id, vp.agents, interval, now)
	// Retries used up: ask the agents now, beyond their schedules.
	if final {
		answers = m.probeAgents(ctx, id, vp.agents, answers)
	}
	coreMsg := r.Message
	v := Decide(&Point{Name: edition.Product(), Up: false}, m.points(answers), vp.quorum, degraded)
	m.health.observe(now, id, v.Status == Up)
	ver := &Verified{Quorum: vp.quorum, Degraded: degraded, Core: &VerifiedPoint{ID: "core", Name: edition.Product(), Up: false, Message: coreMsg, At: now}, Agents: []VerifiedPoint{}}
	for _, a := range answers {
		ver.Agents = append(ver.Agents, VerifiedPoint{ID: a.agent, Name: m.agentName(a.agent), Up: a.up, Message: a.message, At: a.at})
	}
	switch v.Status {
	case Unknown:
		return 0, nil, true
	case Up:
		ver.Result, ver.Note = "up", "path"
		r.Up = true
		r.Message = "Core's path failing: " + coreMsg
		if v.Path {
			m.raisePath(ctx, id, name, coreMsg, v.Agree)
		}
		return Up, ver, false
	}
	ver.Result = "down"
	switch {
	case len(v.Disputed) > 0:
		ver.Note = "disputed"
		r.Message = fmt.Sprintf("%s (%s saw it up; at least %d agents, a majority of the vantage points, must agree to overrule "+edition.Product()+")",
			coreMsg, strings.Join(v.Disputed, ", "), MinOverrule)
	case v.Verified:
		ver.Note = "verified"
		r.Message = fmt.Sprintf("%s (verified by %d of %d vantage points: %s)", coreMsg, len(v.Agree), v.Of, strings.Join(v.Agree, ", "))
	default:
		ver.Note = "not verified"
		r.Message = coreMsg + " (not verified: agents could not verify)"
	}
	return Down, ver, false
}

// agentsOnly decides a monitor only agents check: their quorum, or
// unknown without fresh answers.
func (s *scheduler) agentsOnly(ctx context.Context, id string, l *live, vp vantagePlan) {
	m := s.m
	now := m.now()
	s.mu.Lock()
	interval := l.interval
	s.mu.Unlock()
	answers := m.fresh(ctx, id, vp.agents, interval, now)
	v := Decide(nil, m.points(answers), vp.quorum, false)
	if v.Status == Unknown {
		msg := "No fresh answer from its agents"
		switch {
		case len(vp.agents) == 0 && vp.withheld:
			msg = "Its credentials are shared only with trusted agents: trust an uptime agent, or share them in the monitor's vantage settings"
		case len(vp.agents) == 0:
			msg = "No uptime agent is assigned to check it"
		}
		s.setUnknown(id, msg)
		return
	}
	ver := &Verified{Quorum: vp.quorum, Note: "verified", Agents: []VerifiedPoint{}}
	latency, n := 0, 0
	var up, down []string
	msg := ""
	for _, a := range answers {
		ver.Agents = append(ver.Agents, VerifiedPoint{ID: a.agent, Name: m.agentName(a.agent), Up: a.up, Message: a.message, At: a.at})
		if a.up {
			up = append(up, m.agentName(a.agent))
			latency += a.latency
			n++
		} else {
			down = append(down, m.agentName(a.agent))
			if msg == "" {
				msg = a.message
			}
		}
	}
	r := probe.Result{Up: v.Status == Up}
	if r.Up {
		ver.Result = "up"
		r.Message = "Up from " + strings.Join(up, ", ")
		if len(answers) > 0 && answers[0].message != "" {
			for _, a := range answers {
				if a.up {
					r.Message += ": " + a.message
					break
				}
			}
		}
	} else {
		ver.Result = "down"
		r.Message = fmt.Sprintf("%s (verified by %d of %d vantage points: %s)", msg, len(v.Agree), v.Of, strings.Join(v.Agree, ", "))
	}
	var lat *int
	if n > 0 {
		avg := latency / n
		lat = &avg
	}
	status := Down
	if r.Up {
		status = Up
	}
	s.applyVerified(ctx, id, status, lat, r, WhereAgents, ver)
}

// setUnknown marks a monitor unknown: no beat, no notification.
func (s *scheduler) setUnknown(id, message string) {
	s.mu.Lock()
	l := s.mons[id]
	if l == nil {
		s.mu.Unlock()
		return
	}
	row := stateRow{status: "unknown", retries: l.retries, downCount: l.downCount, at: s.m.now(), message: message}
	s.mu.Unlock()
	s.batchMu.Lock()
	s.states[id] = row
	s.batchMu.Unlock()
}

// probeAgents asks a monitor's agents to check it now and waits up to 15
// seconds for their answers, merged into what they already said.
func (m *Module) probeAgents(ctx context.Context, id string, agents []string, have []answer) []answer {
	if m.Agents.Call == nil {
		return have
	}
	body, _ := json.Marshal(agentprotocol.UptimeProbe{Monitors: []string{id}})
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	got := map[string]answer{}
	for _, a := range agents {
		if !m.agentOnline(ctx, a) || (m.Agents.Asleep != nil && m.Agents.Asleep(ctx, a)) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, err := m.Agents.Call(ctx, a, agentprotocol.UptimeProbeTask, body)
			if err != nil {
				return
			}
			var reply agentprotocol.UptimeProbeReply
			if json.Unmarshal(raw, &reply) != nil {
				return
			}
			for _, res := range reply.Results {
				if res.Monitor != id || res.Late {
					continue
				}
				res.At, _ = clampAt(res.At, false, 0, m.now(), time.Time{})
				ans := answer{agent: a, up: res.Up, at: m.now(), message: truncate(res.Message, 500), latency: res.LatencyMs}
				m.remember(id, ans)
				m.storeAgentBeats(context.Background(), a, []agentprotocol.UptimeResult{res})
				mu.Lock()
				got[a] = ans
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	out := []answer{}
	for _, a := range have {
		if _, newer := got[a.agent]; !newer {
			out = append(out, a)
		}
	}
	for _, a := range got {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].agent < out[j].agent })
	return out
}

func pathKey(id string) string { return "uptime-path:" + id }

// raisePath tells once per outage that Core cannot reach a service the
// agents confirm is up, at the level of the monitor's own down alerts: the
// agents' word kept the monitor up, so people hear about it as loudly.
func (m *Module) raisePath(ctx context.Context, id, name, coreMsg string, agree []string) {
	m.vs.mu.Lock()
	open := m.vs.pathOpen[id]
	m.vs.pathOpen[id], m.vs.pathSeen[id] = true, true
	m.vs.mu.Unlock()
	if open || m.Notifier.Raise == nil {
		return
	}
	alerters, tags, target := m.route(ctx, id)
	if target == "" {
		target = name
	}
	who := strings.Join(agree, " and ")
	if len(agree) > 2 {
		who = strings.Join(agree[:len(agree)-1], ", ") + " and " + agree[len(agree)-1]
	}
	verb := "confirm"
	if len(agree) == 1 {
		verb = "confirms"
	}
	msg := fmt.Sprintf(edition.Product()+" cannot reach %s (%s), but %s %s it is up.", target, coreMsg, who, verb)
	a := Alert{Key: pathKey(id), Type: AlertPath, Level: "critical", Title: edition.Product() + " cannot reach " + name, Message: msg, MonitorID: id, Monitor: name,
		Details: map[string]string{"Monitor": name, "Checks": target, "Core's error": coreMsg, "Confirmed up by": strings.Join(agree, ", ")}, Route: alerters, Tags: tags}
	if err := m.Notifier.Raise(ctx, a); err != nil {
		slog.ErrorContext(ctx, "Uptime: raising a path alert failed", "monitor_id", id, "error", err)
	}
}

// resolvePath resolves the path warning once Core's own check succeeds.
func (m *Module) resolvePath(ctx context.Context, id string) {
	m.vs.mu.Lock()
	open, seen := m.vs.pathOpen[id], m.vs.pathSeen[id]
	m.vs.pathOpen[id], m.vs.pathSeen[id] = false, true
	m.vs.mu.Unlock()
	if (!open && seen) || m.Notifier.Resolve == nil {
		return
	}
	if err := m.Notifier.Resolve(ctx, pathKey(id), edition.Product()+" reaches it again"); err != nil {
		slog.ErrorContext(ctx, "Uptime: resolving a path alert failed", "monitor_id", id, "error", err)
	}
}

// Bounds on what an uptime agent may post.
const (
	// lateHorizon is how far back buffered results may go: the agent's ring
	// keeps 24 hours.
	lateHorizon = 24 * time.Hour
	// postWindow and postsPerWindow rate-limit each agent's posts. Agents
	// post every 5 seconds and drain their ring in 1,000-result posts.
	postWindow     = 10 * time.Second
	postsPerWindow = 10
)

// postLimiter counts each agent's recent posts.
type postLimiter struct {
	mu   sync.Mutex
	seen map[string][]time.Time
}

func (l *postLimiter) allow(agent string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil || len(l.seen) > 10000 {
		l.seen = map[string][]time.Time{}
	}
	recent := l.seen[agent][:0]
	for _, t := range l.seen[agent] {
		if now.Sub(t) < postWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= postsPerWindow {
		l.seen[agent] = recent
		return false
	}
	l.seen[agent] = append(recent, now)
	return true
}

// errNotVantage refuses results from an agent that is not an approved
// vantage point.
const errNotVantage = "This server is not an approved uptime vantage point; an administrator approves it under Status → Vantage points"

// clampAt fits a result's time to the window its plan allows. A current
// result counts as received now unless it is within its monitor's
// freshness; a late one (buffered while Core was unreachable) must lie
// between floor (the agent's approval, at most 24 hours ago) and now, or
// it is dropped.
func clampAt(at time.Time, late bool, interval time.Duration, now, floor time.Time) (time.Time, bool) {
	if late {
		switch {
		case at.Before(floor) || at.After(now.Add(time.Minute)):
			return time.Time{}, false
		case at.After(now):
			return now, true
		}
		return at, true
	}
	if at.IsZero() || at.After(now) || now.Sub(at) > freshness(interval) {
		return now, true
	}
	return at, true
}

// AgentPost answers an uptime agent's post: results from its plan. Only
// approved vantage points are heard (an unapproved agent's post is kept as
// a request for an administrator), only for monitors in the plan Core
// built for them (stored, so every Core can tell), with times clamped to
// the plan's window, and at most postsPerWindow posts per postWindow on
// each Core.
func (m *Module) AgentPost(ctx context.Context, agentID, action string, body []byte) (any, int) {
	if action != "results" {
		return "Unknown uptime operation", 404
	}
	now := m.now()
	if !m.vs.limiter.allow(agentID, now) {
		return "Too many uptime posts; try again shortly", 429
	}
	var enabled bool
	var enabledAt *time.Time
	var planned []byte
	// The agent's plan as the scheduler last built it (on whichever Core
	// runs it): its monitors with their intervals.
	err := m.DB.QueryRow(ctx, `SELECT u.enabled,u.enabled_at,COALESCE((SELECT jsonb_object_agg(m.id::text,m.interval_s) FROM uptime_monitors m
 WHERE m.id=ANY(u.plan_monitors)),'{}') FROM uptime_agents u WHERE u.environment_id=$1`, agentID).Scan(&enabled, &enabledAt, &planned)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Never a vantage point: remember the request, create nothing else.
		if _, err := m.DB.Exec(ctx, `INSERT INTO uptime_agent_requests(environment_id) VALUES($1)
 ON CONFLICT(environment_id) DO UPDATE SET last_at=now(),posts=uptime_agent_requests.posts+1`, agentID); err != nil {
			return "Could not record the request", 500
		}
		return errNotVantage, 403
	case err != nil:
		return "Could not record the results", 500
	case !enabled:
		return errNotVantage, 403
	}
	var in agentprotocol.UptimeResults
	if err := json.Unmarshal(body, &in); err != nil || len(in.Results) > agentprotocol.MaxUptimeResults {
		return "Invalid uptime results", 400
	}
	core := strings.TrimRight(in.Core, "/")
	if len(core) > 300 || !strings.HasPrefix(core, "https://") {
		core = ""
	}
	seconds := map[string]int{}
	if err := json.Unmarshal(planned, &seconds); err != nil {
		return "Could not record the results", 500
	}
	intervals := map[string]time.Duration{}
	for id, s := range seconds {
		intervals[id] = time.Duration(s) * time.Second
	}
	floor := now.Add(-lateHorizon)
	if enabledAt != nil && enabledAt.After(floor) {
		floor = *enabledAt
	}
	late := 0
	kept := in.Results[:0]
	for _, r := range in.Results {
		interval, planned := intervals[r.Monitor]
		if !planned {
			continue
		}
		at, ok := clampAt(r.At, r.Late, interval, now, floor)
		if !ok {
			continue
		}
		r.At = at
		if r.Late {
			late++
		}
		kept = append(kept, r)
	}
	var version int
	var types []string
	if len(in.Types) > 0 && len(in.Types) <= 200 {
		types = in.Types
	}
	var changedTypes bool
	err = m.DB.QueryRow(ctx, `UPDATE uptime_agents SET core_address=CASE WHEN $2<>'' THEN $2 ELSE core_address END,
 running_plan=$3,last_results=now(),results=results+$4,late=late+$5,types=COALESCE($6,types) WHERE environment_id=$1 AND enabled
 RETURNING plan_version,$6::text[] IS NOT NULL AND $6::text[] IS DISTINCT FROM (SELECT types FROM uptime_agents WHERE environment_id=$1)`,
		agentID, core, in.Plan, len(kept), late, types).Scan(&version, &changedTypes)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotVantage, 403
	}
	if err != nil {
		return "Could not record the results", 500
	}
	if changedTypes {
		m.vantageChanged()
	}
	m.vs.mu.Lock()
	if m.vs.running[agentID] != in.Plan {
		m.vs.running[agentID] = in.Plan
	}
	m.vs.mu.Unlock()
	if len(kept) > 0 {
		if err := m.storeAgentBeats(ctx, agentID, kept); err != nil {
			return "Could not record the results", 500
		}
	}
	recheck := map[string]bool{}
	for _, r := range kept {
		if r.Late {
			continue
		}
		m.remember(r.Monitor, answer{agent: agentID, up: r.Up, at: now, message: truncate(r.Message, 500), latency: r.LatencyMs})
		if p := m.planOf(r.Monitor); p.where == WhereAgents {
			recheck[r.Monitor] = true
		}
	}
	// Monitors only agents check are decided as their answers change.
	for id := range recheck {
		m.sched.mu.Lock()
		l := m.sched.mons[id]
		changed := l != nil && l.status != statusOf(m, id)
		m.sched.mu.Unlock()
		if changed {
			m.sched.checkNow(id)
		}
	}
	return agentprotocol.UptimeResultsReply{Plan: version}, 200
}

// statusOf is the status the agents' latest answers suggest for a monitor
// only agents check (for deciding whether to decide again now).
func statusOf(m *Module, id string) int {
	m.vs.mu.Lock()
	defer m.vs.mu.Unlock()
	p := m.vs.plans[id]
	points := []Point{}
	for _, a := range p.agents {
		if ans, ok := m.vs.latest[id][a]; ok {
			points = append(points, Point{Up: ans.up})
		}
	}
	v := Decide(nil, points, p.quorum, false)
	if v.Status == Unknown {
		return -2
	}
	return v.Status
}

// storeAgentBeats stores agents' results as beats of their vantage.
func (m *Module) storeAgentBeats(ctx context.Context, agentID string, results []agentprotocol.UptimeResult) error {
	ids, ats, statuses, latencies, messages, lates := []string{}, []time.Time{}, []int16{}, []int32{}, []string{}, []bool{}
	now := m.now()
	for _, r := range results {
		at := r.At
		if at.IsZero() || at.After(now.Add(time.Minute)) {
			at = now
		}
		status := int16(Down)
		if r.Up {
			status = Up
		}
		ids, ats, statuses = append(ids, r.Monitor), append(ats, at), append(statuses, status)
		latencies, messages, lates = append(latencies, int32(max(r.LatencyMs, 0))), append(messages, truncate(r.Message, 500)), append(lates, r.Late)
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO uptime_beats(monitor_id,at,status,latency_ms,message,vantage,important,late)
 SELECT u.id,u.at,u.status,u.latency,u.message,$7,false,u.late FROM unnest($1::uuid[],$2::timestamptz[],$3::smallint[],$4::integer[],$5::text[],$6::boolean[]) u(id,at,status,latency,message,late)
 JOIN uptime_monitors m ON m.id=u.id`, ids, ats, statuses, latencies, messages, lates, agentID)
	if err != nil {
		return err
	}
	runs := 0
	for i, r := range results {
		var j probe.JourneyResult
		if len(r.Journey) == 0 || len(r.Journey) > journeyDetailMax || runs == agentprotocol.MaxUptimeJourneys || json.Unmarshal(r.Journey, &j) != nil || len(j.Steps) == 0 {
			continue
		}
		runs++
		m.storeRun(ctx, r.Monitor, agentID, ats[i], r.Late, &probe.Result{Up: r.Up, Latency: time.Duration(max(r.LatencyMs, 0)) * time.Millisecond, Message: r.Message, Journey: &j}, 0)
	}
	return nil
}

// uptimeAgent is a server known as an uptime vantage point. Only enabled
// ones (approved by an administrator or their install key) get plans;
// trusted ones also receive monitor credentials and may watch Core.
type uptimeAgent struct {
	id, name  string
	tags      []string
	revoked   bool
	enabled   bool
	trusted   bool
	enabledAt *time.Time
	enabledBy string
	// planMonitors are the monitors of its stored plan; nil before one is
	// stored.
	planMonitors []string
	core         string
	version      int
	digest       string
	running      int
	lastResults  *time.Time
	planSentAt   *time.Time
	planError    string
	results      int64
	late         int64
	mode         string
	lastSeen     time.Time
	checkinEvery int
	// types are the monitor types the agent runs; nil for agents that
	// do not say (every type).
	types []string
}

func (m *Module) uptimeAgents(ctx context.Context) ([]uptimeAgent, error) {
	rows, err := m.DB.Query(ctx, `SELECT u.environment_id::text,e.name,e.tags,a.revoked,u.core_address,u.plan_version,u.plan_digest,u.running_plan,u.last_results,
 u.plan_sent_at,u.plan_error,u.results,u.late,a.mode,a.last_seen,a.checkin_seconds,u.types,u.enabled,u.trusted,u.enabled_at,u.enabled_by,
 u.plan_monitors::text[] FROM uptime_agents u JOIN agents a ON a.id=u.environment_id JOIN environments e ON e.id=u.environment_id ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (uptimeAgent, error) {
		var a uptimeAgent
		err := row.Scan(&a.id, &a.name, &a.tags, &a.revoked, &a.core, &a.version, &a.digest, &a.running, &a.lastResults, &a.planSentAt, &a.planError,
			&a.results, &a.late, &a.mode, &a.lastSeen, &a.checkinEvery, &a.types, &a.enabled, &a.trusted, &a.enabledAt, &a.enabledBy, &a.planMonitors)
		return a, err
	})
}

// settingsDefaults are the vantage defaults: any N agents, quorum, tag.
func (m *Module) vantageDefaults(ctx context.Context) (int, string, string) {
	n, q, tag := 2, QuorumMajority, ""
	_ = m.DB.QueryRow(ctx, `SELECT vantage_any,vantage_quorum,vantage_tag FROM uptime_settings WHERE id=1`).Scan(&n, &q, &tag)
	return n, q, tag
}

// effective works out how a monitor is checked from its settings, the
// uptime agents and the defaults. Only enabled agents count; a monitor
// with credentials (secrets) goes only to trusted agents unless its
// settings share them.
func effective(id, typ string, v Vantage, secrets bool, agents []uptimeAgent, defAny int, defQuorum, defTag string) vantagePlan {
	p := vantagePlan{quorum: v.Quorum, agents: []string{}}
	if p.quorum == "" {
		p.quorum = defQuorum
	}
	live := []uptimeAgent{}
	for _, a := range agents {
		// An agent built without a type's driver never gets its monitors.
		if a.revoked || !a.enabled || (a.types != nil && !slices.Contains(a.types, typ)) {
			continue
		}
		if secrets && !v.Secrets && !a.trusted {
			p.withheld = true
			continue
		}
		live = append(live, a)
	}
	switch {
	case !agentCapable(typ), typ == probe.TypeBrowserJourney && v.Where == "":
		// Agents run browser journeys only when asked to: each needs a
		// browser runner it can reach.
		p.where = WhereCore
	case probe.AgentOnly(typ):
		p.where = WhereAgents
	case v.Where != "":
		p.where = v.Where
	case len(live) > 0:
		p.where = WhereBoth
	default:
		p.where = WhereCore
	}
	if p.where == WhereCore {
		return p
	}
	if len(v.Agents) > 0 {
		for _, a := range live {
			if slices.Contains(v.Agents, a.id) {
				p.agents = append(p.agents, a.id)
			}
		}
		return p
	}
	n, tag := v.Any, v.Tag
	if n == 0 {
		n = defAny
	}
	if tag == "" && v.Any == 0 {
		tag = defTag
	}
	cands := []uptimeAgent{}
	for _, a := range live {
		if tag == "" || slices.Contains(a.tags, tag) {
			cands = append(cands, a)
		}
	}
	// Rendezvous hashing spreads monitors over the agents and keeps each
	// monitor on the same agents as others come and go.
	score := func(a string) uint64 {
		h := fnv.New64a()
		h.Write([]byte(id + "/" + a))
		return h.Sum64()
	}
	sort.Slice(cands, func(i, j int) bool { return score(cands[i].id) > score(cands[j].id) })
	for _, a := range cands[:min(n, len(cands))] {
		p.agents = append(p.agents, a.id)
	}
	sort.Strings(p.agents)
	return p
}

// vantageTick builds the plans when something changed (or every five
// minutes), sends agents whose running plan is behind, and checks the
// canaries. The scheduler calls it every second.
func (m *Module) vantageTick(ctx context.Context) {
	now := m.now()
	if !m.vs.canaryOn.Load() && now.Sub(m.vs.canaryAt) >= canaryEvery {
		m.vs.canaryAt = now
		m.vs.canaryOn.Store(true)
		go func() {
			defer m.vs.canaryOn.Store(false)
			m.runCanaries(ctx)
		}()
	}
	if entered, left, affected := m.health.evaluate(now); entered || left {
		m.coreAlert(ctx, entered, affected)
	}
	if m.health.expire(now) {
		m.coreCapped(ctx)
	}
	if m.vs.busy.Load() {
		return
	}
	m.vs.busy.Store(true)
	go func() {
		defer m.vs.busy.Store(false)
		if m.vs.dirty.Load() || now.Sub(m.vs.built) >= 5*time.Minute {
			m.vs.dirty.Store(false)
			if err := m.buildPlans(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Uptime: building agent plans failed", "error", err)
				m.vs.dirty.Store(true)
			}
			m.vs.built = now
		}
		m.sendPlans(ctx)
	}()
}

// runCanaries checks every canary at once.
func (m *Module) runCanaries(ctx context.Context) {
	var list []string
	_ = m.DB.QueryRow(ctx, `SELECT canaries FROM uptime_settings WHERE id=1`).Scan(&list)
	var public string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
	out := make([]Canary, len(list))
	var wg sync.WaitGroup
	now := m.now()
	for i, target := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if m.CheckCanary != nil {
				out[i] = m.CheckCanary(ctx, target)
				return
			}
			out[i] = m.checkCanary(ctx, target, strings.TrimRight(public, "/"), now)
		}()
	}
	wg.Wait()
	m.health.setCanaries(out)
}

const coreKey = "uptime-core"

// coreAlert raises or resolves the one uptime_core alert of degraded mode.
func (m *Module) coreAlert(ctx context.Context, entered bool, affected int) {
	n := m.Notifier
	if n.Raise == nil {
		return
	}
	var err error
	if entered {
		msg := fmt.Sprintf(edition.Product()+"'s network is degraded; %d monitors could only be checked by agents.", affected)
		st := m.health.state()
		failed := []string{}
		for _, c := range st.Canaries {
			if !c.Up && !c.Skipped {
				failed = append(failed, c.Target+": "+c.Message)
			}
		}
		details := map[string]string{"Checks failing while agents report up": fmt.Sprintf("%d of %d in the last minute", st.Failing, st.Checks)}
		if len(failed) > 0 {
			details["Canaries failing"] = strings.Join(failed, "; ")
		}
		level, title := "warning", edition.Product()+"'s network is degraded"
		if st.CanariesOnly {
			// No agent corroborates it, and Core's own downs are held: say so
			// loudly, with when they count again.
			level, title = "critical", edition.Product()+"'s canaries fail: its own downs are held"
			msg += fmt.Sprintf(" Only the canaries say so; until %s, downs that rest only on "+edition.Product()+"'s own checks are held back.", st.HoldUntil.UTC().Format("15:04 MST"))
			details["Downs held until"] = st.HoldUntil.UTC().Format(time.RFC3339)
		}
		err = n.Raise(ctx, Alert{Key: coreKey, Type: AlertCore, Level: level, Title: title, Message: msg, Details: details})
	} else {
		err = n.Resolve(ctx, coreKey, edition.Product()+"'s network is healthy again")
	}
	if err != nil {
		slog.ErrorContext(ctx, "Uptime: network alert failed", "error", err)
	}
}

// coreCapped tells that a degraded spell resting on canaries alone reached
// its cap: Core's own downs count again.
func (m *Module) coreCapped(ctx context.Context) {
	if m.Notifier.Raise == nil {
		return
	}
	msg := fmt.Sprintf(edition.Product()+"'s canaries have failed for %d minutes and no agent corroborates it, so downs resting only on "+edition.Product()+"'s own checks count again.", int(canaryCap/time.Minute))
	if err := m.Notifier.Raise(ctx, Alert{Key: coreKey, Type: AlertCore, Level: "critical", Title: edition.Product() + "'s canaries still fail: its own downs count again", Message: msg}); err != nil {
		slog.ErrorContext(ctx, "Uptime: raising the network alert failed", "error", err)
	}
}

// buildPlans works out every monitor's vantage plan and each uptime
// agent's check plan, giving a plan a new version when its content
// changed.
func (m *Module) buildPlans(ctx context.Context) error {
	agents, err := m.uptimeAgents(ctx)
	if err != nil {
		return err
	}
	defAny, defQuorum, defTag := m.vantageDefaults(ctx)
	// A monitor has credentials when it has sealed settings or a proxy
	// with a password.
	rows, err := m.DB.Query(ctx, `SELECT m.id::text,m.type,m.active,m.vantage,
 (m.secrets<>'' OR COALESCE(jsonb_array_length(NULLIF(m.spec->'journey'->'credentials','null')),0)>0 OR EXISTS(SELECT 1 FROM uptime_proxies p WHERE p.id=m.proxy_id AND p.password<>'')) FROM uptime_monitors m ORDER BY m.id`)
	if err != nil {
		return err
	}
	type mon struct {
		id, typ string
		active  bool
		v       Vantage
		secrets bool
	}
	mons, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (mon, error) {
		var x mon
		var raw []byte
		err := row.Scan(&x.id, &x.typ, &x.active, &raw, &x.secrets)
		_ = json.Unmarshal(raw, &x.v)
		return x, err
	})
	if err != nil {
		return err
	}
	trusted := map[string]bool{}
	for _, a := range agents {
		trusted[a.id] = a.enabled && a.trusted
	}
	// shared says which monitors' credentials may go to any of their agents.
	shared := map[string]bool{}
	plans := map[string]vantagePlan{}
	perAgent := map[string][]string{}
	for _, x := range mons {
		shared[x.id] = !x.secrets || x.v.Secrets
		p := effective(x.id, x.typ, x.v, x.secrets, agents, defAny, defQuorum, defTag)
		plans[x.id] = p
		if x.active {
			for _, a := range p.agents {
				perAgent[a] = append(perAgent[a], x.id)
			}
		}
	}
	type watch struct {
		agent    string
		priority int
		alerters []string
	}
	wrows, err := m.DB.Query(ctx, `SELECT environment_id::text,priority,alerters::text[] FROM uptime_watchers ORDER BY priority`)
	if err != nil {
		return err
	}
	watchers, err := pgx.CollectRows(wrows, func(row pgx.CollectableRow) (watch, error) {
		var w watch
		err := row.Scan(&w.agent, &w.priority, &w.alerters)
		return w, err
	})
	if err != nil {
		return err
	}
	var public string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
	public = strings.TrimRight(public, "/")
	names, cores := map[string]string{}, map[string]string{}
	for _, a := range agents {
		names[a.id], cores[a.id] = a.name, a.core
	}
	built := map[string]*agentprotocol.UptimePlan{}
	for _, a := range agents {
		if a.revoked || !a.enabled {
			continue
		}
		p := &agentprotocol.UptimePlan{Agent: a.id, Name: a.name, Core: public, Monitors: []agentprotocol.UptimeMonitor{}}
		for _, id := range perAgent[a.id] {
			// effective already keeps credentials from untrusted agents;
			// this makes sure no plan ever carries them.
			if !shared[id] && !trusted[a.id] {
				continue
			}
			l, err := m.sched.read(ctx, id)
			if err != nil {
				continue
			}
			if m.fillJourney(ctx, &l.spec, journeyPlace{id, l.name, a.id, a.name}) != nil {
				// Without its Credentials no agent checks it: that is no
				// answer rather than a false down.
				continue
			}
			spec, _ := json.Marshal(l.spec)
			p.Monitors = append(p.Monitors, agentprotocol.UptimeMonitor{ID: id, Name: l.name, Type: l.typ, Spec: spec, Interval: int(l.interval / time.Second)})
		}
		for _, w := range watchers {
			// Watchers hold Alerters' destinations: trusted agents only.
			if w.agent != a.id || !trusted[a.id] {
				continue
			}
			wp := &agentprotocol.UptimeWatcher{Priority: w.priority, Alerters: []agentprotocol.UptimeAlerter{}, Others: []agentprotocol.UptimePeer{}}
			if m.WatcherAlerters != nil && len(w.alerters) > 0 {
				if list, err := m.WatcherAlerters(ctx, w.alerters); err == nil {
					wp.Alerters = list
				}
			}
			for _, o := range watchers {
				if o.agent != a.id {
					wp.Others = append(wp.Others, agentprotocol.UptimePeer{Name: names[o.agent], Priority: o.priority, Core: cores[o.agent]})
				}
			}
			p.Watcher = wp
		}
		p.Digest = agentprotocol.PlanDigest(*p)
		p.Version = a.version
		ids := make([]string, len(p.Monitors))
		for i, mon := range p.Monitors {
			ids[i] = mon.ID
		}
		switch {
		case p.Digest != a.digest:
			if err := m.DB.QueryRow(ctx, `UPDATE uptime_agents SET plan_version=plan_version+1,plan_digest=$2,plan_monitors=$3::uuid[] WHERE environment_id=$1 RETURNING plan_version`,
				a.id, p.Digest, ids).Scan(&p.Version); err != nil {
				return err
			}
		case a.planMonitors == nil:
			// Plans built before monitors were stored with them.
			if _, err := m.DB.Exec(ctx, `UPDATE uptime_agents SET plan_monitors=$2::uuid[] WHERE environment_id=$1`, a.id, ids); err != nil {
				return err
			}
		}
		built[a.id] = p
	}
	m.vs.mu.Lock()
	m.vs.plans, m.vs.agentP = plans, built
	for _, a := range agents {
		m.vs.names[a.id] = a.name
		if _, ok := m.vs.running[a.id]; !ok {
			m.vs.running[a.id] = a.running
		}
	}
	m.vs.mu.Unlock()
	return nil
}

// sendPlans sends each agent its plan when the one it runs is behind: a
// new version at once, the same one again after 30 seconds. Asleep asynchronous agents are woken
// and get it once connected.
func (m *Module) sendPlans(ctx context.Context) {
	if m.Agents.Call == nil {
		return
	}
	now := time.Now()
	m.vs.mu.Lock()
	due := []*agentprotocol.UptimePlan{}
	for id, p := range m.vs.agentP {
		last := m.vs.sending[id]
		if m.vs.running[id] == p.Version || (last.version == p.Version && now.Sub(last.at) < 30*time.Second) {
			continue
		}
		m.vs.sending[id] = attempt{p.Version, now}
		due = append(due, p)
	}
	m.vs.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range due {
		if !m.agentOnline(ctx, p.Agent) {
			continue
		}
		if m.Agents.Asleep != nil && m.Agents.Asleep(ctx, p.Agent) {
			if m.Agents.Wake != nil {
				_ = m.Agents.Wake(ctx, p.Agent)
			}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			body, _ := json.Marshal(p)
			cctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			raw, err := m.Agents.Call(cctx, p.Agent, agentprotocol.UptimePlanTask, body)
			var reply struct{ Version int }
			if err == nil {
				err = json.Unmarshal(raw, &reply)
			}
			msg := ""
			if err != nil {
				msg = truncate(err.Error(), 300)
			} else {
				m.vs.mu.Lock()
				m.vs.running[p.Agent] = reply.Version
				m.vs.mu.Unlock()
			}
			_, _ = m.DB.Exec(context.Background(), `UPDATE uptime_agents SET plan_sent_at=now(),plan_error=$2,running_plan=CASE WHEN $2='' THEN $3 ELSE running_plan END WHERE environment_id=$1`,
				p.Agent, msg, reply.Version)
		}()
	}
	wg.Wait()
}
