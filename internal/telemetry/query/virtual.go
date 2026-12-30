package query

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// sqlFamily reads rows (environment id, server name, time, label pairs,
// values) and turns each value column into a metric.
type sqlFamily struct {
	db      *pgxpool.Pool
	prefix  string
	metrics map[string]string // name -> help
	// read returns rows for [mint, maxt] (ms).
	read func(ctx context.Context, db *pgxpool.Pool, mint, maxt int64) ([]virtualRow, error)
}

type virtualRow struct {
	labels model.Labels
	t      int64
	values map[string]float64
}

func (f *sqlFamily) Prefix() string           { return f.prefix }
func (f *sqlFamily) Names() map[string]string { return f.metrics }

func (f *sqlFamily) Select(ctx context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error) {
	// Only read when some of the family's names can match.
	wanted := map[string]bool{}
	for name := range f.metrics {
		ls := model.Labels{{Name: model.MetricName, Value: name}}
		ok := true
		for _, m := range ms {
			if m.Name == model.MetricName && !m.Matches(name) {
				ok = false
			}
		}
		if ok {
			wanted[name] = true
			_ = ls
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	rows, err := f.read(ctx, f.db, mint, maxt)
	if err != nil {
		return nil, err
	}
	series := map[string]*model.Series{}
	var order []string
	for _, r := range rows {
		for name, v := range r.values {
			if !wanted[name] {
				continue
			}
			ls := r.labels.With(model.MetricName, name)
			if !promql.MatchLabels(ms, ls) {
				continue
			}
			k := ls.Key()
			s := series[k]
			if s == nil {
				s = &model.Series{Labels: ls}
				series[k] = s
				order = append(order, k)
			}
			s.Samples = append(s.Samples, model.Sample{T: r.t, V: v})
		}
	}
	out := make([]model.Series, 0, len(order))
	for _, k := range order {
		out = append(out, *series[k])
	}
	return out, nil
}

// Families returns the virtual families over existing WeManageIt tables.
func Families(db *pgxpool.Pool) []Family {
	return []Family{
		&sqlFamily{db: db, prefix: "wmi_host_", metrics: map[string]string{
			"wmi_host_cpu_percent":         "CPU in use, percent, from the agent's monitoring samples",
			"wmi_host_memory_used_bytes":   "Memory in use, bytes",
			"wmi_host_memory_total_bytes":  "Memory installed, bytes",
			"wmi_host_disk_used_bytes":     "Disk space used, bytes (all mounts)",
			"wmi_host_disk_total_bytes":    "Disk capacity, bytes (all mounts)",
			"wmi_host_memory_used_percent": "Memory in use, percent",
			"wmi_host_disk_used_percent":   "Disk space used, percent",
		}, read: func(ctx context.Context, db *pgxpool.Pool, mint, maxt int64) ([]virtualRow, error) {
			rows, err := db.Query(ctx, `SELECT h.environment_id::text, e.name, h.at, h.cpu, h.memory_used, h.memory_total, h.disk_used, h.disk_total
				FROM host_metrics h JOIN environments e ON e.id=h.environment_id WHERE h.at BETWEEN $1 AND $2 ORDER BY h.at LIMIT 2000000`,
				time.UnixMilli(mint), time.UnixMilli(maxt))
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []virtualRow
			for rows.Next() {
				var env, name string
				var at time.Time
				var cpu float64
				var mu, mt, du, dt int64
				if err := rows.Scan(&env, &name, &at, &cpu, &mu, &mt, &du, &dt); err != nil {
					return nil, err
				}
				vals := map[string]float64{
					"wmi_host_cpu_percent": cpu, "wmi_host_memory_used_bytes": float64(mu), "wmi_host_memory_total_bytes": float64(mt),
					"wmi_host_disk_used_bytes": float64(du), "wmi_host_disk_total_bytes": float64(dt),
				}
				if mt > 0 {
					vals["wmi_host_memory_used_percent"] = 100 * float64(mu) / float64(mt)
				}
				if dt > 0 {
					vals["wmi_host_disk_used_percent"] = 100 * float64(du) / float64(dt)
				}
				out = append(out, virtualRow{labels: model.Labels{{Name: "server", Value: name}, {Name: model.Environment, Value: env}}, t: at.UnixMilli(), values: vals})
			}
			return out, rows.Err()
		}},
		&sqlFamily{db: db, prefix: "wmi_kube_", metrics: map[string]string{
			"wmi_kube_cpu_cores":    "Kubernetes CPU in use, cores, by scope (cluster, node or namespace)",
			"wmi_kube_memory_bytes": "Kubernetes memory in use, bytes, by scope",
		}, read: func(ctx context.Context, db *pgxpool.Pool, mint, maxt int64) ([]virtualRow, error) {
			rows, err := db.Query(ctx, `SELECT k.environment_id::text, e.name, k.at, k.scope, k.cpu, k.memory
				FROM kube_metrics k JOIN environments e ON e.id=k.environment_id WHERE k.at BETWEEN $1 AND $2 ORDER BY k.at LIMIT 2000000`,
				time.UnixMilli(mint), time.UnixMilli(maxt))
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []virtualRow
			for rows.Next() {
				var env, name, scope string
				var at time.Time
				var cpu float64
				var mem int64
				if err := rows.Scan(&env, &name, &at, &scope, &cpu, &mem); err != nil {
					return nil, err
				}
				out = append(out, virtualRow{labels: model.FromMap(map[string]string{"cluster": name, "scope": scope, model.Environment: env}),
					t: at.UnixMilli(), values: map[string]float64{"wmi_kube_cpu_cores": cpu, "wmi_kube_memory_bytes": float64(mem)}})
			}
			return out, rows.Err()
		}},
		&sqlFamily{db: db, prefix: "wmi_uptime_", metrics: map[string]string{
			"wmi_uptime_checks_up":           "Checks that passed in the minute (or hour, for older data)",
			"wmi_uptime_checks_down":         "Checks that failed",
			"wmi_uptime_ratio":               "Share of checks that passed (0–1)",
			"wmi_uptime_latency_seconds_avg": "Average response time, seconds",
			"wmi_uptime_latency_seconds_min": "Fastest response, seconds",
			"wmi_uptime_latency_seconds_max": "Slowest response, seconds",
		}, read: func(ctx context.Context, db *pgxpool.Pool, mint, maxt int64) ([]virtualRow, error) {
			// Minute buckets for the last day, hours beyond.
			period := "m"
			if time.Since(time.UnixMilli(mint)) > 25*time.Hour {
				period = "h"
			}
			rows, err := db.Query(ctx, `SELECT s.monitor_id::text, m.name, m.type, s.bucket, s.up, s.down, s.latency_sum, s.latency_n, s.latency_min, s.latency_max
				FROM uptime_stats s JOIN uptime_monitors m ON m.id=s.monitor_id WHERE m.tenant_id=1 AND s.period=$3 AND s.bucket BETWEEN $1 AND $2 ORDER BY s.bucket LIMIT 2000000`,
				time.UnixMilli(mint), time.UnixMilli(maxt), period)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []virtualRow
			for rows.Next() {
				var id, name, typ string
				var at time.Time
				var up, down, n int
				var sum int64
				var mn, mx *int
				if err := rows.Scan(&id, &name, &typ, &at, &up, &down, &sum, &n, &mn, &mx); err != nil {
					return nil, err
				}
				vals := map[string]float64{"wmi_uptime_checks_up": float64(up), "wmi_uptime_checks_down": float64(down)}
				if up+down > 0 {
					vals["wmi_uptime_ratio"] = float64(up) / float64(up+down)
				}
				if n > 0 {
					vals["wmi_uptime_latency_seconds_avg"] = float64(sum) / float64(n) / 1000
				}
				if mn != nil {
					vals["wmi_uptime_latency_seconds_min"] = float64(*mn) / 1000
				}
				if mx != nil {
					vals["wmi_uptime_latency_seconds_max"] = float64(*mx) / 1000
				}
				// Monitors are instance-level (no server); their own grants
				// apply in the Status workspace.
				out = append(out, virtualRow{labels: model.FromMap(map[string]string{"monitor": name, "monitor_id": id, "type": typ}),
					t: at.UnixMilli(), values: vals})
			}
			return out, rows.Err()
		}},
	}
}
