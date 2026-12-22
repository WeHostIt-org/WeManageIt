// Package rightsizing recommends sizes from observed use
// (docs/RIGHT-SIZING.md): CPU and memory limits for containers and Stacks,
// and sizes for Servers, with the evidence each one rests on. Nothing is
// changed by itself: a person asks for a recommendation to be applied, an
// Approval follows when the settings say so, and the change is an ordinary
// container replacement made as that person.
package rightsizing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const schema = `
CREATE TABLE rightsizing_settings(id boolean PRIMARY KEY DEFAULT true CHECK (id), value jsonb NOT NULL, version integer NOT NULL DEFAULT 1);
CREATE TABLE rightsizing_items(
 server_id uuid NOT NULL, kind text NOT NULL CHECK (kind IN ('server','container')), name text NOT NULL,
 value jsonb NOT NULL, computed_at timestamptz NOT NULL, PRIMARY KEY (server_id, kind, name));
CREATE TABLE rightsizing_requests(
 id uuid PRIMARY KEY, server_id uuid NOT NULL, server text NOT NULL, container text NOT NULL, engine_id text NOT NULL,
 cpu_before double precision, memory_before double precision,
 cpu_after double precision NOT NULL, memory_after double precision NOT NULL, evidence jsonb NOT NULL,
 state text NOT NULL CHECK (state IN ('approval','applying','applied','rejected','failed')),
 approval_id text NOT NULL DEFAULT '', execution_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 requested_by text NOT NULL, requested_name text NOT NULL, created_at timestamptz NOT NULL, finished_at timestamptz);
CREATE UNIQUE INDEX rightsizing_requests_open ON rightsizing_requests(server_id, container) WHERE state IN ('approval','applying');
CREATE INDEX rightsizing_requests_created ON rightsizing_requests(created_at DESC);
INSERT INTO module_migrations VALUES('rightsizing',1);`

// ApprovalKind is the approval applying a recommendation waits for.
const ApprovalKind = "rightsizing"

// Sample is one series' value, and Points its values over a range.
type Sample struct {
	Labels map[string]string
	Value  float64
}
type Points struct {
	Labels map[string]string
	Values []float64
}

// Module is right-sizing.
type Module struct {
	DB *pgxpool.Pool
	// Vector and Range evaluate PromQL over Observe's metrics.
	Vector func(ctx context.Context, expr string, at time.Time) ([]Sample, error)
	Range  func(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]Points, error)
	// Costs returns what each Server is expected to cost this month, and
	// the currency; nil in an edition without the Cost view.
	Costs func(ctx context.Context) (map[string]float64, string, error)
	// API is Core's own API, which makes a change as the person who asked;
	// nil in an edition that does not manage containers.
	API http.Handler
	// ActiveUser returns an account that may still act.
	ActiveUser   func(ctx context.Context, id string) (platform.User, bool)
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	CanRead      func(ctx context.Context, userID, kind, id string) bool
	CanExecute   func(ctx context.Context, userID, kind, id string) bool
	HasRight     func(ctx context.Context, userID, right string) bool
	// StepUp asks for a recent sign-in, answering the request when there is
	// none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Now is replaced in tests.
	Now func() time.Time

	mu      sync.Mutex
	working bool
	work    sync.WaitGroup
}

// New creates the module's tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.rightsizing.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='rightsizing' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	s := defaults()
	var raw []byte
	var version int
	err := m.DB.QueryRow(ctx, `SELECT value,version FROM rightsizing_settings`).Scan(&raw, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(raw, &s); err != nil || s.validate() != nil {
		s = defaults()
	}
	s.Version = version
	return s, nil
}

// Run works the recommendations out again when they are old, and follows
// the changes that are being applied, until ctx ends.
func (m *Module) Run(ctx context.Context) {
	ctx = tenant.AsPlatform(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var tried time.Time
	for {
		if err := m.settle(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Right-sizing: following changes failed", "error", err)
		}
		// A run that failed or found nothing is not tried again at once.
		if s, err := m.settings(ctx); err == nil && m.now().Sub(tried) > time.Hour {
			var last *time.Time
			err = m.DB.QueryRow(ctx, `SELECT max(computed_at) FROM rightsizing_items`).Scan(&last)
			if err == nil && (last == nil || m.now().Sub(*last) >= time.Duration(s.RefreshHours)*time.Hour) {
				tried = m.now()
				if err := m.Compute(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "Right-sizing: working out the recommendations failed", "error", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type place struct{ id, name string }

// Compute works out every Server's recommendations. Only one runs at a time.
func (m *Module) Compute(ctx context.Context) error {
	m.mu.Lock()
	if m.working {
		m.mu.Unlock()
		return nil
	}
	m.working = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.working = false
		m.mu.Unlock()
		_ = live.Publish(ctx, m.DB, "/right-sizing")
	}()
	set, err := m.settings(ctx)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments ORDER BY name`)
	if err != nil {
		return err
	}
	places, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (p place, err error) { return p, r.Scan(&p.id, &p.name) })
	if err != nil {
		return err
	}
	now := m.now().Truncate(time.Minute)
	servers, containers := []Server{}, []Container{}
	for _, p := range places {
		if !uuidText.MatchString(p.id) {
			continue
		}
		s, err := m.readServer(ctx, p, set, now)
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		if s != nil {
			servers = append(servers, *s)
		}
		cs, err := m.readContainers(ctx, p, set, now)
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		containers = append(containers, cs...)
	}
	combine(servers, set)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM rightsizing_items`); err != nil {
		return err
	}
	put := func(server, kind, name string, v any) error {
		raw, err := json.Marshal(v)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO rightsizing_items(server_id,kind,name,value,computed_at) VALUES($1,$2,$3,$4,$5)`, server, kind, name, raw, now)
		}
		return err
	}
	for _, s := range servers {
		if err = put(s.ServerID, "server", "", s); err != nil {
			return err
		}
	}
	for _, c := range containers {
		if err = put(c.ServerID, "container", c.Name, c); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// span is the window with its step; long windows are read more coarsely.
func span(set Settings, now time.Time) (from time.Time, step time.Duration, steps int) {
	step = 5 * time.Minute
	if set.WindowDays > 14 {
		step = 10 * time.Minute
	}
	window := time.Duration(set.WindowDays) * 24 * time.Hour
	return now.Add(-window), step, int(window / step)
}

func (m *Module) readServer(ctx context.Context, p place, set Settings, now time.Time) (*Server, error) {
	from, step, steps := span(set, now)
	env := `wmi_environment="` + p.id + `"`
	one := func(expr string) (Sample, error) {
		list, err := m.Vector(ctx, expr, now)
		if err != nil || len(list) == 0 {
			return Sample{}, err
		}
		return list[0], nil
	}
	cores, err := one(`count(last_over_time(node_cpu_seconds_total{mode="idle",` + env + `}[1h]))`)
	if err != nil {
		return nil, err
	}
	memory, err := one(`max(last_over_time(node_memory_MemTotal_bytes{` + env + `}[1h]))`)
	// A Server that sent nothing in the last hour has no size to compare.
	if err != nil || cores.Value <= 0 || memory.Value <= 0 {
		return nil, err
	}
	machine, err := one(`last_over_time(node_uname_info{` + env + `}[1h])`)
	if err != nil {
		return nil, err
	}
	s := &Server{ServerID: p.id, Server: p.name, Machine: machine.Labels["machine"], Cores: cores.Value, Memory: memory.Value}
	cpu, err := m.Range(ctx, `sum(rate(node_cpu_seconds_total{mode=~"user|nice|system|irq|softirq",`+env+`}[15m]))`, from, now, step)
	if err != nil {
		return nil, err
	}
	used, err := m.Range(ctx, `max(node_memory_MemTotal_bytes{`+env+`}) - max(node_memory_MemAvailable_bytes{`+env+`})`, from, now, step)
	if err != nil {
		return nil, err
	}
	got := 0
	if len(cpu) > 0 && len(used) > 0 {
		s.CPUUsage, s.MemoryUsage = usageOf(cpu[0].Values), usageOf(used[0].Values)
		got = min(len(cpu[0].Values), len(used[0].Values))
	}
	s.Evidence = evidence(from, now, got, steps)
	s.recommend(set)
	return s, nil
}

const byContainer = `(name, container_label_com_docker_compose_project, container_label_com_docker_compose_service)`

func (m *Module) readContainers(ctx context.Context, p place, set Settings, now time.Time) ([]Container, error) {
	from, step, steps := span(set, now)
	env := `{wmi_environment="` + p.id + `"}`
	window := fmt.Sprintf("[%dd]", set.WindowDays)
	key := func(l map[string]string) string { return l["name"] }
	// The containers there are now: what ran earlier is not sized.
	present, err := m.Vector(ctx, `max by `+byContainer+` (last_over_time(container_memory_working_set_bytes`+env+`[1h]))`, now)
	if err != nil || len(present) == 0 {
		return nil, err
	}
	out := []Container{}
	at := map[string]int{}
	for _, s := range present {
		name := key(s.Labels)
		if _, ok := at[name]; ok || name == "" {
			continue
		}
		at[name] = len(out)
		out = append(out, Container{ServerID: p.id, Server: p.name, Name: name,
			Stack: s.Labels["container_label_com_docker_compose_project"], Service: s.Labels["container_label_com_docker_compose_service"]})
	}
	got := map[string]int{}
	for i, expr := range []string{
		`sum by (name) (rate(container_cpu_usage_seconds_total` + env + `[15m]))`,
		`max by (name) (max_over_time(container_memory_working_set_bytes` + env + fmt.Sprintf(`[%dm]))`, int(step.Minutes())),
	} {
		list, err := m.Range(ctx, expr, from, now, step)
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			j, ok := at[key(s.Labels)]
			if !ok {
				continue
			}
			if i == 0 {
				out[j].CPU.Usage = usageOf(s.Values)
				got[out[j].Name] = len(s.Values)
			} else {
				out[j].Memory.Usage = usageOf(s.Values)
				got[out[j].Name] = min(got[out[j].Name], len(s.Values))
			}
		}
	}
	read := func(expr string, set func(c *Container, v float64)) error {
		list, err := m.Vector(ctx, expr, now)
		if err != nil {
			return err
		}
		for _, s := range list {
			if j, ok := at[key(s.Labels)]; ok {
				set(&out[j], s.Value)
			}
		}
		return nil
	}
	for _, q := range []struct {
		expr string
		set  func(c *Container, v float64)
	}{
		// An agent that sends the memory limit sends the CPU quota too, when
		// there is one.
		{`max by (name) (last_over_time(container_spec_memory_limit_bytes` + env + `[1h]))`, func(c *Container, v float64) {
			none := 0.0
			c.Memory.Limit, c.CPU.Limit = &v, &none
		}},
		{`max by (name) (last_over_time(container_spec_cpu_quota` + env + `[15m])) / max by (name) (last_over_time(container_spec_cpu_period` + env + `[15m]))`,
			func(c *Container, v float64) { v = math.Round(v*100) / 100; c.CPU.Limit = &v }},
		{`100 * sum by (name) (increase(container_cpu_cfs_throttled_periods_total` + env + window + `)) / sum by (name) (increase(container_cpu_cfs_periods_total` + env + window + `))`,
			func(c *Container, v float64) { c.Throttled = &v }},
		{`sum by (name) (increase(container_oom_events_total` + env + window + `))`, func(c *Container, v float64) { c.OutOfMemory = &v }},
		{`sum by (name) (increase(wmi_container_restarts_total` + env + window + `))`, func(c *Container, v float64) { c.Restarts = &v }},
	} {
		if err := read(q.expr, q.set); err != nil {
			return nil, err
		}
	}
	for i := range out {
		out[i].Evidence = evidence(from, now, got[out[i].Name], steps)
		out[i].recommend(set)
	}
	return out, nil
}
