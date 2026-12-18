package iac

import (
	"context"
	"time"

	"wemanageit/internal/metrics"
)

// ObserveSamples are IaC's metrics for Observe and Prometheus, per project
// and environment (names, never values or resources):
//
//   - wmi_iac_run_finished_total: finished runs by kind and state (plans
//     and applies Core still keeps; it falls when old runs are removed);
//   - wmi_iac_run_duration_seconds_sum and _count: their time running;
//   - wmi_iac_run_active: runs queued or running;
//   - wmi_iac_run_last_success_timestamp_seconds: the newest successful
//     plan or apply;
//   - wmi_iac_drift_open: open drift reports (0 or 1).
func (m *Module) ObserveSamples(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var out []metrics.Sample
	rows, err := m.DB.Query(ctx, `SELECT p.name,e.name,r.kind,r.state,count(*),
 COALESCE(sum(EXTRACT(EPOCH FROM (r.finished_at-r.started_at))) FILTER (WHERE r.started_at IS NOT NULL AND r.finished_at IS NOT NULL),0)::float8,
 count(*) FILTER (WHERE r.started_at IS NOT NULL AND r.finished_at IS NOT NULL)
 FROM iac_runs r JOIN iac_projects p ON p.id=r.project_id JOIN iac_environments e ON e.id=r.environment_id
 GROUP BY 1,2,3,4 ORDER BY 1,2,3,4 LIMIT 2000`)
	if err != nil {
		return nil
	}
	type key struct{ p, e, k string }
	sum, cnt := map[key]float64{}, map[key]float64{}
	var order []key
	for rows.Next() {
		var p, e, kind, state string
		var n, timed int64
		var seconds float64
		if rows.Scan(&p, &e, &kind, &state, &n, &seconds, &timed) != nil {
			continue
		}
		l := []string{"project", p, "environment", e, "kind", kind}
		switch state {
		case "queued", "running":
			out = append(out, metrics.Sample{Name: "wmi_iac_run_active", Help: "IaC runs queued or running.", Labels: append(l, "state", state), Value: float64(n)})
			continue
		case "waiting":
			continue
		}
		out = append(out, metrics.Sample{Name: "wmi_iac_run_finished_total", Help: "Finished IaC runs that Core keeps, by kind and state.", Kind: "counter", Labels: append(l, "state", state), Value: float64(n)})
		k := key{p, e, kind}
		if _, ok := cnt[k]; !ok {
			order = append(order, k)
		}
		sum[k] += seconds
		cnt[k] += float64(timed)
	}
	rows.Close()
	for _, k := range order {
		l := []string{"project", k.p, "environment", k.e, "kind", k.k}
		out = append(out,
			metrics.Sample{Name: "wmi_iac_run_duration_seconds_sum", Help: "Seconds IaC runs spent running.", Kind: "counter", Labels: l, Value: sum[k]},
			metrics.Sample{Name: "wmi_iac_run_duration_seconds_count", Help: "IaC runs with a running time.", Kind: "counter", Labels: l, Value: cnt[k]})
	}
	rows, err = m.DB.Query(ctx, `SELECT p.name,e.name,
 COALESCE(EXTRACT(EPOCH FROM (SELECT max(r.finished_at) FROM iac_runs r WHERE r.environment_id=e.id AND r.state IN ('planned','no_changes','applied'))),0)::float8,
 EXISTS(SELECT 1 FROM iac_drift_reports d WHERE d.environment_id=e.id AND d.state='open')
 FROM iac_environments e JOIN iac_projects p ON p.id=e.project_id ORDER BY 1,2 LIMIT 1000`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p, e string
		var last float64
		var drift bool
		if rows.Scan(&p, &e, &last, &drift) != nil {
			continue
		}
		l := []string{"project", p, "environment", e}
		open := 0.0
		if drift {
			open = 1
		}
		if last > 0 {
			out = append(out, metrics.Sample{Name: "wmi_iac_run_last_success_timestamp_seconds", Help: "When the environment's newest successful IaC plan or apply finished.", Labels: l, Value: last})
		}
		out = append(out, metrics.Sample{Name: "wmi_iac_drift_open", Help: "1 while the environment has an open drift report.", Labels: l, Value: open})
	}
	return out
}
