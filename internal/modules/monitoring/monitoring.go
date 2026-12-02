// Package monitoring collects CPU, memory and disk usage from agent-managed
// servers, keeps bounded history and evaluates per-server alert thresholds.
package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/hoststats"
	"wemanageit/internal/modules/environments"
)

type Module struct {
	DB           *pgxpool.Pool
	Environments *environments.Module
	// OnAlert is told about each threshold alert that opens, changes level
	// or resolves, after it is stored.
	OnAlert     func(context.Context, Transition)
	mu          sync.Mutex
	lastCollect time.Time
	lastPrune   time.Time
	lastLive    time.Time
	// lastWatch is when this Core last recorded that someone has the
	// Infrastructure overview open (unix seconds).
	lastWatch atomic.Int64
}

// LiveSeconds is how often Core samples standard agents while someone has
// the Infrastructure overview open. Live samples replace the latest value
// only; history and threshold alerts stay on the collection interval.
const LiveSeconds = 10

type Settings struct {
	IntervalSeconds int `json:"intervalSeconds"`
	RetentionDays   int `json:"retentionDays"`
}
type Thresholds struct {
	CPUWarning     float64 `json:"cpuWarning"`
	CPUCritical    float64 `json:"cpuCritical"`
	MemoryWarning  float64 `json:"memoryWarning"`
	MemoryCritical float64 `json:"memoryCritical"`
	DiskWarning    float64 `json:"diskWarning"`
	DiskCritical   float64 `json:"diskCritical"`
}

var DefaultThresholds = Thresholds{80, 95, 85, 95, 80, 90}

const schema = `
CREATE TABLE IF NOT EXISTS monitoring_settings (singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), interval_seconds integer NOT NULL, retention_days integer NOT NULL);
INSERT INTO monitoring_settings VALUES (true,60,30) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS monitoring_thresholds (
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 cpu_warning real NOT NULL, cpu_critical real NOT NULL, memory_warning real NOT NULL,
 memory_critical real NOT NULL, disk_warning real NOT NULL, disk_critical real NOT NULL
);
CREATE TABLE IF NOT EXISTS monitoring_targets (
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 last_attempt timestamptz, last_success timestamptz, last_error text NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS host_metrics (
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 cpu real NOT NULL, memory_used bigint NOT NULL, memory_total bigint NOT NULL,
 disk_used bigint NOT NULL, disk_total bigint NOT NULL, disks jsonb NOT NULL DEFAULT '[]',
 PRIMARY KEY(environment_id, at)
);
CREATE INDEX IF NOT EXISTS host_metrics_time ON host_metrics(at);
CREATE TABLE IF NOT EXISTS monitoring_alerts (
 id bigserial PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 resource text NOT NULL CHECK(resource IN ('cpu','memory','disk')), level text NOT NULL CHECK(level IN ('warning','critical')),
 value real NOT NULL, threshold real NOT NULL, started_at timestamptz NOT NULL DEFAULT now(), resolved_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS monitoring_alert_active ON monitoring_alerts(environment_id, resource) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS monitoring_alert_time ON monitoring_alerts(started_at DESC);
-- Live sampling: until live_until, while someone has the Infrastructure
-- overview open, the active Core samples every LiveSeconds into host_metrics_live.
ALTER TABLE monitoring_settings ADD COLUMN IF NOT EXISTS live_until timestamptz;
CREATE TABLE IF NOT EXISTS host_metrics_live (
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 cpu real NOT NULL, memory_used bigint NOT NULL, memory_total bigint NOT NULL,
 disk_used bigint NOT NULL, disk_total bigint NOT NULL, disks jsonb NOT NULL DEFAULT '[]'
);
`

func New(ctx context.Context, db *pgxpool.Pool, e *environments.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.monitoring.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Environments: e}, nil
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT interval_seconds,retention_days FROM monitoring_settings`).Scan(&s.IntervalSeconds, &s.RetentionDays)
	return s, err
}

// Run collects on the configured interval and prunes expired history hourly.
func (m *Module) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		s, err := m.settings(ctx)
		now := time.Now()
		if err == nil && now.Sub(m.lastCollect) >= time.Duration(s.IntervalSeconds)*time.Second {
			m.lastCollect, m.lastLive = now, now
			tick, cancel := context.WithTimeout(ctx, 45*time.Second)
			err = m.Collect(tick)
			cancel()
		}
		if err == nil && now.Sub(m.lastLive) >= LiveSeconds*time.Second {
			var watched bool
			if err = m.DB.QueryRow(ctx, `SELECT COALESCE(live_until>now(),false) FROM monitoring_settings`).Scan(&watched); err == nil && watched {
				m.lastLive = now
				tick, cancel := context.WithTimeout(ctx, (LiveSeconds-1)*time.Second)
				err = m.SampleLive(tick)
				cancel()
			}
		}
		if err == nil && now.Sub(m.lastPrune) >= time.Hour {
			m.lastPrune = now
			err = m.Prune(ctx)
		}
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Monitoring failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type target struct{ env, agent string }

// targets are the servers Core polls for metrics. Asynchronous servers
// report at check-in (see Checkin); clusters have no host metrics.
func (m *Module) targets(ctx context.Context) ([]target, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id,e.endpoint FROM environments e LEFT JOIN agents a ON a.id=e.id WHERE e.endpoint LIKE 'agent://%' AND e.kind='docker' AND COALESCE(a.mode,'standard')<>'async' ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := []target{}
	for rows.Next() {
		var id, endpoint string
		if err = rows.Scan(&id, &endpoint); err != nil {
			return nil, err
		}
		targets = append(targets, target{id, strings.TrimPrefix(endpoint, "agent://")})
	}
	return targets, rows.Err()
}

// SampleLive samples every polled server once, eight at a time, and keeps
// only each one's latest value: no history, no threshold alerts. A server
// that fails keeps its last value; Collect reports the error.
func (m *Module) SampleLive(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	targets, err := m.targets(ctx)
	if err != nil {
		return err
	}
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			s, err := m.sample(ctx, t.agent)
			if err != nil {
				return
			}
			disks, _ := json.Marshal(s.Disks)
			_, _ = m.DB.Exec(ctx, `INSERT INTO host_metrics_live VALUES($1,now(),$2,$3,$4,$5,$6,$7)
ON CONFLICT(environment_id) DO UPDATE SET at=EXCLUDED.at,cpu=EXCLUDED.cpu,memory_used=EXCLUDED.memory_used,memory_total=EXCLUDED.memory_total,disk_used=EXCLUDED.disk_used,disk_total=EXCLUDED.disk_total,disks=EXCLUDED.disks`,
				t.env, s.CPUPercent, s.MemoryUsed, s.MemoryTotal, s.DiskUsed, s.DiskTotal, disks)
		}()
	}
	wg.Wait()
	return nil
}

// Collect samples every agent-managed environment once, eight at a time.
func (m *Module) Collect(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	targets, err := m.targets(ctx)
	if err != nil {
		return err
	}
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			sampleCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			sample, err := m.sample(sampleCtx, t.agent)
			if err == nil {
				err = m.record(ctx, t.env, time.Now().UTC(), sample)
			}
			message := ""
			if err != nil {
				message = err.Error()
			}
			_, _ = m.DB.Exec(ctx, `INSERT INTO monitoring_targets(environment_id,last_attempt,last_success,last_error) VALUES($1,now(),CASE WHEN $2='' THEN now() END,$2)
ON CONFLICT(environment_id) DO UPDATE SET last_attempt=now(),last_success=CASE WHEN $2='' THEN now() ELSE monitoring_targets.last_success END,last_error=$2`, t.env, message)
		}()
	}
	wg.Wait()
	return nil
}

func (m *Module) sample(ctx context.Context, agent string) (*hoststats.Sample, error) {
	if m.Environments.AgentStats == nil {
		return nil, errors.New("Agent transport unavailable")
	}
	res, err := m.Environments.AgentStats(ctx, agent)
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return nil, errors.New("Upgrade this server's agent to collect metrics")
		}
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var s hoststats.Sample
	if res.StatusCode != 200 || json.Unmarshal(b, &s) != nil || s.MemoryTotal <= 0 || s.CPUPercent < 0 || s.CPUPercent > 100 {
		return nil, errors.New("Invalid agent metrics")
	}
	return &s, nil
}

func percent(used, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}
func level(value, warning, critical float64) (string, float64) {
	switch {
	case value >= critical:
		return "critical", critical
	case value >= warning:
		return "warning", warning
	}
	return "", 0
}

// Transition is a threshold alert that opened, changed level or resolved
// (Level is empty).
type Transition struct {
	EnvironmentID string
	Resource      string
	Level         string
	Value         float64
	Threshold     float64
}

// record stores a sample and opens, changes or resolves alerts in one transaction.
func (m *Module) record(ctx context.Context, env string, at time.Time, s *hoststats.Sample) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	disks, _ := json.Marshal(s.Disks)
	if _, err = tx.Exec(ctx, `INSERT INTO host_metrics VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, env, at, s.CPUPercent, s.MemoryUsed, s.MemoryTotal, s.DiskUsed, s.DiskTotal, disks); err != nil {
		return err
	}
	t, err := thresholds(ctx, tx, env)
	if err != nil {
		return err
	}
	changes := []Transition{}
	values := []struct {
		resource              string
		value, warn, critical float64
	}{{"cpu", s.CPUPercent, t.CPUWarning, t.CPUCritical}, {"memory", percent(s.MemoryUsed, s.MemoryTotal), t.MemoryWarning, t.MemoryCritical}}
	if s.DiskTotal > 0 {
		values = append(values, struct {
			resource              string
			value, warn, critical float64
		}{"disk", percent(s.DiskUsed, s.DiskTotal), t.DiskWarning, t.DiskCritical})
	}
	for _, v := range values {
		want, limit := level(v.value, v.warn, v.critical)
		var id int64
		var current string
		err = tx.QueryRow(ctx, `SELECT id,level FROM monitoring_alerts WHERE environment_id=$1 AND resource=$2 AND resolved_at IS NULL FOR UPDATE`, env, v.resource).Scan(&id, &current)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil // No active alert for this resource.
		} else if err != nil {
			return err
		}
		if current == want {
			if want != "" {
				_, err = tx.Exec(ctx, `UPDATE monitoring_alerts SET value=GREATEST(value,$2) WHERE id=$1`, id, v.value)
			}
		} else {
			if current != "" {
				_, err = tx.Exec(ctx, `UPDATE monitoring_alerts SET resolved_at=$2 WHERE id=$1`, id, at)
			}
			if err == nil && want != "" {
				_, err = tx.Exec(ctx, `INSERT INTO monitoring_alerts(environment_id,resource,level,value,threshold,started_at) VALUES($1,$2,$3,$4,$5,$6)`, env, v.resource, want, v.value, limit, at)
			}
			changes = append(changes, Transition{env, v.resource, want, v.value, limit})
		}
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if m.OnAlert != nil {
		for _, c := range changes {
			m.OnAlert(ctx, c)
		}
	}
	return nil
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func thresholds(ctx context.Context, q querier, env string) (Thresholds, error) {
	t := DefaultThresholds
	err := q.QueryRow(ctx, `SELECT cpu_warning,cpu_critical,memory_warning,memory_critical,disk_warning,disk_critical FROM monitoring_thresholds WHERE environment_id=$1`, env).Scan(&t.CPUWarning, &t.CPUCritical, &t.MemoryWarning, &t.MemoryCritical, &t.DiskWarning, &t.DiskCritical)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultThresholds, nil
	}
	return t, err
}

// Prune deletes samples and resolved alerts older than the retention period.
func (m *Module) Prune(ctx context.Context) error {
	s, err := m.settings(ctx)
	if err != nil {
		return err
	}
	cutoff := fmt.Sprintf("%d days", s.RetentionDays)
	if _, err = m.DB.Exec(ctx, `DELETE FROM host_metrics WHERE at < now() - $1::interval`, cutoff); err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM monitoring_alerts WHERE resolved_at < now() - $1::interval`, cutoff)
	return err
}

// Checkin records the usage sample an asynchronous server sent with its
// check-in. Samples without metrics are ignored.
func (m *Module) Checkin(ctx context.Context, env string, at time.Time, raw []byte) {
	var s hoststats.Sample
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil || s.MemoryTotal <= 0 || s.CPUPercent < 0 || s.CPUPercent > 100 {
		return
	}
	message := ""
	if err := m.record(ctx, env, at, &s); err != nil {
		message = err.Error()
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO monitoring_targets(environment_id,last_attempt,last_success,last_error) VALUES($1,now(),CASE WHEN $2='' THEN now() END,$2)
ON CONFLICT(environment_id) DO UPDATE SET last_attempt=now(),last_success=CASE WHEN $2='' THEN now() ELSE monitoring_targets.last_success END,last_error=$2`, env, message)
}
