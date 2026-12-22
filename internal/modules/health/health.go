// Package health watches for critical failures of Core and its workers:
// a starved database pool, a stopped execution dispatcher, worker groups
// with work waiting and no live workers, tags no pool runs, a nearly full
// data volume, and executions a restart interrupted. Each raises an
// Instance health alert, which Alerters deliver and which administrators
// see in a banner until they acknowledge it; it resolves on its own when
// the condition clears.
package health

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

const schema = `CREATE TABLE IF NOT EXISTS health_acks(alert_id bigint NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(alert_id,user_id));`

// Check is one condition as this Core last saw it.
type Check struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	OK     bool   `json:"ok"`
	Level  string `json:"level,omitempty"`
	Detail string `json:"detail"`
	Action string `json:"action,omitempty"`
	// Link is an address in the app that shows more, such as the live view
	// of Core's own database for a starved connection pool.
	Link string `json:"link,omitempty"`
	// Since is when the condition began, while it holds.
	Since *time.Time `json:"since,omitempty"`
}

// Condition is a check that is failing, from outside this package (see
// Module.Conditions). Level is warning or critical.
type Condition struct {
	Key, Title, Level, Detail, Action string
}

// OpenAlert is an open Instance health alert.
type OpenAlert struct {
	ID int64 `json:"id"`
	// Check is the Key of the check in Report.Checks that raised the alert:
	// the check's current detail belongs with the report's checkedAt, while
	// Title and Message stay as they were when the alert opened. Alerts that
	// report something that happened once name no check in the report.
	Check   string `json:"check"`
	Level   string `json:"level"`
	Title   string `json:"title"`
	Message string `json:"message"`
	// Link is the check's Link, when it has one.
	Link         string    `json:"link,omitempty"`
	StartedAt    time.Time `json:"startedAt"`
	Acknowledged bool      `json:"acknowledged"`
	// AcknowledgedBy lists the administrators who acknowledged it.
	AcknowledgedBy []string `json:"acknowledgedBy"`
}

// Report is the checks and the open alerts, read together: the banner and
// the Instance Health panel both show it, so they name one reading and one
// check time.
type Report struct {
	CheckedAt *time.Time  `json:"checkedAt"`
	Checks    []Check     `json:"checks"`
	Alerts    []OpenAlert `json:"alerts"`
}

// Module evaluates the checks and raises and resolves their alerts.
type Module struct {
	DB   *pgxpool.Pool
	Jobs *jobs.Module
	// Raise, Resolve and Notify reach the alerts module.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	Notify  func(ctx context.Context, e alerts.Event) error
	// DataDir is the volume whose free space is watched.
	DataDir string
	// Liveness is how long a worker may go without a heartbeat.
	Liveness time.Duration
	// Conditions are further checks from the rest of Core, such as data
	// the edition does not run; each is raised like the built-in checks
	// while it is returned, and resolves once it is not.
	Conditions func(ctx context.Context) []Condition
	// DatabaseLink, when set, is the live view of Core's own database: the
	// database pool and dispatcher checks link to it.
	DatabaseLink string
	Now          func() time.Time

	mu       sync.Mutex
	started  time.Time
	since    map[string]time.Time
	raised   map[string]bool
	last     []Check
	lastAt   time.Time
	recovery time.Time
}

// New creates the acknowledgement table.
func New(ctx context.Context, db *pgxpool.Pool, queue *jobs.Module) (*Module, error) {
	if _, err := db.Exec(ctx, schema); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Jobs: queue, Liveness: time.Minute, Now: time.Now, since: map[string]time.Time{}, raised: map[string]bool{}}
	m.started = m.Now()
	m.recovery = m.started
	return m, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health/instance", m.get)
	mux.HandleFunc("POST /api/health/instance/alerts/{id}/acknowledge", m.acknowledge)
}

// Run evaluates the checks every 30 seconds until ctx ends.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		m.Evaluate(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// failure is a check's outcome: ok, or a level with what is wrong.
type failure struct {
	key, title, level, detail, action, link string
	// after is how long the condition must hold before it is raised.
	after time.Duration
}

// Evaluate runs every check once, raising alerts for conditions that have
// held long enough and resolving those that cleared.
func (m *Module) Evaluate(ctx context.Context) []Check {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	now := m.Now()
	var found []failure
	titles := map[string]string{}
	add := func(key, title string, f *failure) {
		titles[key] = title
		if f != nil {
			f.key, f.title = key, title
			found = append(found, *f)
		}
	}
	add("health:database-pool", "Database connections", m.linked(m.pool(now)))
	add("health:dispatcher", "Execution dispatcher", m.linked(m.dispatcher(now)))
	add("health:disk", "Data volume", m.disk())
	groups, tags, err := m.pools(ctx)
	if err == nil {
		for name, f := range groups {
			add("health:workers:"+name, "Worker group "+name, f)
		}
		for tag, f := range tags {
			add("health:unserved:"+tag, "Executions tagged "+label(tag), f)
		}
	}
	m.interrupted(ctx, now)
	if m.Conditions != nil {
		for _, c := range m.Conditions(ctx) {
			add(c.Key, c.Title, &failure{level: c.Level, detail: c.Detail, action: c.Action})
		}
	}

	failing := map[string]failure{}
	for _, f := range found {
		failing[f.key] = f
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Conditions open before this Core started are known from their alerts.
	if open, err := m.openKeys(ctx); err == nil {
		for k := range open {
			m.raised[k] = true
			if _, ok := titles[k]; !ok {
				titles[k] = k
			}
		}
	}
	checks := []Check{}
	for key, title := range titles {
		f, bad := failing[key]
		if !bad {
			delete(m.since, key)
			if m.raised[key] {
				if m.Resolve == nil || m.Resolve(ctx, key, title+" recovered") == nil {
					delete(m.raised, key)
				}
			}
			checks = append(checks, Check{Key: key, Title: title, OK: true, Detail: "OK"})
			continue
		}
		details := map[string]string{"check": key}
		if f.link != "" {
			details["link"] = f.link
		}
		start, ok := m.since[key]
		if !ok {
			start = now
			m.since[key] = start
		}
		at := start
		checks = append(checks, Check{Key: key, Title: title, Level: f.level, Detail: f.detail, Action: f.action, Link: f.link, Since: &at})
		// A second of slack keeps ticker jitter from costing a whole interval.
		if now.Sub(start) >= f.after-time.Second && m.Raise != nil {
			details["since"] = start.UTC().Format(time.RFC3339)
			e := alerts.Event{Key: key, Type: alerts.InstanceHealth, Level: f.level, Title: title + ": " + f.detail, Message: f.action, Details: details}
			if m.Raise(ctx, e) == nil {
				m.raised[key] = true
			}
		}
	}
	sortChecks(checks)
	m.last, m.lastAt = checks, now
	return checks
}

func label(tag string) string {
	if tag == "" {
		return "untagged"
	}
	return tag
}

// linked adds the live view of Core's own database to a failure, when
// there is one.
func (m *Module) linked(f *failure) *failure {
	if f != nil {
		f.link = m.DatabaseLink
	}
	return f
}

// pool fails when every pooled connection has been in use for a minute.
func (m *Module) pool(now time.Time) *failure {
	busy, in, max := platform.PoolBusy(m.DB)
	if !busy {
		return nil
	}
	return &failure{level: "critical", after: time.Minute, detail: fmt.Sprintf("all %d database connections are in use (%d acquired)", max, in),
		action: "Core's work is waiting on the database or on itself. Check pg_stat_activity and Core's log; restart Core to recover, and raise DATABASE_MAX_CONNS only if the database is just busy."}
}

// dispatcher fails when the jobs dispatcher has stopped looking for work.
func (m *Module) dispatcher(now time.Time) *failure {
	if m.Jobs == nil {
		return nil
	}
	beat := m.Jobs.Heartbeat()
	limit := max(3*m.Jobs.PollInterval, time.Minute)
	switch {
	case beat.IsZero() && now.Sub(m.started) > 2*time.Minute:
		return &failure{level: "critical", detail: "the execution dispatcher is not running, so no execution starts",
			action: "Check Core's log for why the dispatcher stopped, such as another Core using the same database or a lost database connection, and restart Core."}
	case !beat.IsZero() && time.Since(beat) > limit:
		return &failure{level: "critical", detail: "the execution dispatcher last looked for work " + time.Since(beat).Round(time.Second).String() + " ago",
			action: "The dispatcher may be blocked on the database. Check Core's log and pg_stat_activity, and restart Core if it does not recover."}
	}
	return nil
}

// disk fails when the data volume is nearly full.
func (m *Module) disk() *failure {
	if m.DataDir == "" {
		return nil
	}
	free, total, err := disk(m.DataDir)
	if err != nil || total == 0 {
		return nil
	}
	pct := float64(free) / float64(total) * 100
	detail := fmt.Sprintf("%.1f%% free (%s of %s) on the volume of %s", pct, size(free), size(total), m.DataDir)
	action := "Free space or grow the volume: backups, Core database snapshots and caches are written there, and PostgreSQL may share it."
	switch {
	case pct < 5 || free < 1<<30:
		return &failure{level: "critical", detail: detail, action: action}
	case pct < 10:
		return &failure{level: "warning", detail: detail, action: action}
	}
	return nil
}

func size(b uint64) string {
	const gib = 1 << 30
	if b >= gib {
		return strconv.FormatFloat(float64(b)/gib, 'f', 1, 64) + " GiB"
	}
	return strconv.FormatUint(b>>20, 10) + " MiB"
}

// pools finds worker groups with ready work and no live workers (for two
// minutes), groups whose workers stopped responding, and tags no pool
// runs with work waiting five minutes.
func (m *Module) pools(ctx context.Context) (map[string]*failure, map[string]*failure, error) {
	groups, tags := map[string]*failure{}, map[string]*failure{}
	live := m.Liveness
	if live <= 0 {
		live = time.Minute
	}
	rows, err := m.DB.Query(ctx, `SELECT g.name,
 count(w.id) FILTER (WHERE w.last_seen>now()-make_interval(secs=>$1)),
 count(w.id) FILTER (WHERE w.last_seen<=now()-make_interval(secs=>$1) AND w.last_seen>now()-interval '1 hour'),
 (SELECT count(*) FROM jobs j WHERE j.kind='action.run' AND j.state='pending' AND j.tag=ANY(g.tags) AND (g.dedicated='' OR j.resource=g.dedicated) AND (j.run_after IS NULL OR j.run_after<=now()))
 FROM worker_groups g LEFT JOIN workers w ON w.group_name=g.name GROUP BY g.name`, live.Seconds())
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var name string
		var alive, lost, pending int
		if err = rows.Scan(&name, &alive, &lost, &pending); err != nil {
			rows.Close()
			return nil, nil, err
		}
		switch {
		case alive == 0 && pending > 0:
			groups[name] = &failure{level: "critical", after: 2 * time.Minute, detail: "no live workers, and " + count(pending, "execution") + " " + map[bool]string{true: "waits", false: "wait"}[pending == 1] + " for it",
				action: "Start workers with the group's token, or check why they stopped (Automation → Workers → Events, and the workers' own logs)."}
		case lost > 0:
			groups[name] = &failure{level: "warning", detail: fmt.Sprintf("%s stopped responding in the last hour (%d live)", count(lost, "worker"), alive),
				action: "Their running executions failed as interrupted. Check the machines and the workers' logs."}
		default:
			groups[name] = nil
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	config, err := m.Jobs.Configuration(ctx)
	if err != nil {
		return groups, tags, nil
	}
	core := config.CoreTags
	if len(core) == 0 {
		core = []string{""}
	}
	rows, err = m.DB.Query(ctx, `SELECT j.tag,count(*),EXTRACT(EPOCH FROM now()-min(GREATEST(j.created_at,COALESCE(j.run_after,j.created_at))))::float8 FROM jobs j
 WHERE j.kind='action.run' AND j.state='pending' AND (j.run_after IS NULL OR j.run_after<=now()) AND NOT j.tag=ANY($1)
 AND NOT EXISTS(SELECT 1 FROM worker_groups g WHERE j.tag=ANY(g.tags)) GROUP BY j.tag`, core)
	if err != nil {
		return groups, tags, nil
	}
	defer rows.Close()
	for rows.Next() {
		var tag string
		var n int
		var age float64
		if rows.Scan(&tag, &n, &age) != nil {
			continue
		}
		if age >= 300 {
			tags[tag] = &failure{level: "critical", detail: fmt.Sprintf("%s waited up to %s, and no worker group or Core runs %s", count(n, "execution"), (time.Duration(age) * time.Second).Round(time.Second), label(tag)),
				action: "Give a worker group the tag, let Core run it (Settings → Executions → Worker tags Core runs), or change the Actions' worker tag."}
		}
	}
	return groups, tags, nil
}

// interrupted reports, once, executions that a restart of Core or the
// loss of a worker interrupted since the last check.
func (m *Module) interrupted(ctx context.Context, now time.Time) {
	m.mu.Lock()
	from := m.recovery
	m.mu.Unlock()
	var n int
	var latest *time.Time
	// Executions failed as interrupted, by a restart or a lost worker.
	if err := m.DB.QueryRow(ctx, `SELECT count(*),max(finished_at) FROM jobs WHERE interrupted AND state='failed' AND finished_at>$1`, from.Add(-time.Minute)).Scan(&n, &latest); err != nil {
		return
	}
	m.mu.Lock()
	if latest != nil && latest.After(m.recovery) {
		m.recovery = *latest
	}
	m.mu.Unlock()
	if n == 0 || latest == nil || !latest.After(from) || m.Notify == nil {
		return
	}
	_ = m.Notify(ctx, alerts.Event{Key: "health:interrupted:" + latest.UTC().Format(time.RFC3339Nano), Type: alerts.InstanceHealth, Level: "warning",
		Title:   count(n, "execution") + map[bool]string{true: " was", false: " were"}[n == 1] + " interrupted",
		Message: "A restart of Core or the loss of a worker interrupted them. They are not retried: check the resources they changed and run them again (Executions, filtered by interrupted).",
		Details: map[string]string{"executions": strconv.Itoa(n)}})
}

func (m *Module) openKeys(ctx context.Context) (map[string]bool, error) {
	rows, err := m.DB.Query(ctx, `SELECT key FROM alerts WHERE type=$1 AND resolved_at IS NULL`, alerts.InstanceHealth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			out[k] = true
		}
	}
	return out, rows.Err()
}

func sortChecks(c []Check) {
	rank := func(x Check) int {
		switch {
		case !x.OK && x.Level == "critical":
			return 0
		case !x.OK:
			return 1
		}
		return 2
	}
	for i := 1; i < len(c); i++ {
		for j := i; j > 0 && (rank(c[j]) < rank(c[j-1]) || rank(c[j]) == rank(c[j-1]) && c[j].Title < c[j-1].Title); j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.mu.Lock()
	out := Report{Checks: append([]Check{}, m.last...), Alerts: []OpenAlert{}}
	if !m.lastAt.IsZero() {
		at := m.lastAt
		out.CheckedAt = &at
	}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT a.id,a.key,a.level,a.title,a.message,COALESCE(a.details->>'link',''),a.started_at,
 EXISTS(SELECT 1 FROM health_acks k WHERE k.alert_id=a.id AND k.user_id::text=$2),
 COALESCE((SELECT array_agg(u.username ORDER BY k.at) FROM health_acks k JOIN users u ON u.id=k.user_id WHERE k.alert_id=a.id),'{}')
 FROM alerts a WHERE a.type=$1 AND a.resolved_at IS NULL ORDER BY a.level='critical' DESC,a.started_at DESC LIMIT 50`, alerts.InstanceHealth, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load instance health")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var a OpenAlert
		if rows.Scan(&a.ID, &a.Check, &a.Level, &a.Title, &a.Message, &a.Link, &a.StartedAt, &a.Acknowledged, &a.AcknowledgedBy) == nil {
			out.Alerts = append(out.Alerts, a)
		}
	}
	platform.JSON(w, 200, out)
}

// acknowledge hides an alert from the caller's banner; it stays open, and
// in Alerts, until its condition clears.
func (m *Module) acknowledge(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		platform.Error(w, 404, "Alert not found")
		return
	}
	var open bool
	err = m.DB.QueryRow(r.Context(), `SELECT resolved_at IS NULL FROM alerts WHERE id=$1 AND type=$2`, id, alerts.InstanceHealth).Scan(&open)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !open) {
		platform.Error(w, 404, "Alert not found or already resolved")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not acknowledge the alert")
		return
	}
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO health_acks(alert_id,user_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, platform.CurrentUser(r).ID); err != nil {
		platform.Error(w, 500, "Could not acknowledge the alert")
		return
	}
	platform.Audit(m.DB, r, "health.acknowledge", strconv.FormatInt(id, 10), "success")
	m.get(w, r)
}

// count says "1 execution" or "3 executions".
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}
