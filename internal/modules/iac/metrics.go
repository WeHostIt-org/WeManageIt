package iac

import (
	"context"
	"time"

	"wemanageit/internal/metrics"
)

// ObserveSamples are IaC's metrics for Observe and Prometheus, per project
// and environment, never values or resources. Every series carries the
// project_id and environment_id labels; the project and environment labels
// (names) are added only for projects without an Access list, since the
// metrics endpoint is not read through it. Runs are counted from an index
// on (environment, kind, state), grouped before names are joined, and at
// most 2,000 series of each:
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
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,e.id::text,cardinality(p.access)=0,p.name,e.name,x.kind,x.state,x.n,x.seconds,x.timed FROM (
 SELECT r.environment_id,r.kind,r.state,count(*) AS n,
  COALESCE(sum(EXTRACT(EPOCH FROM (r.finished_at-r.started_at))) FILTER (WHERE r.started_at IS NOT NULL AND r.finished_at IS NOT NULL),0)::float8 AS seconds,
  count(*) FILTER (WHERE r.started_at IS NOT NULL AND r.finished_at IS NOT NULL) AS timed
 FROM iac_runs r GROUP BY 1,2,3 ORDER BY 1,2,3 LIMIT 2000) x JOIN iac_environments e ON e.id=x.environment_id JOIN iac_projects p ON p.id=e.project_id`)
	if err != nil {
		return nil
	}
	type key struct{ p, e, k string }
	sum, cnt := map[key]float64{}, map[key]float64{}
	labels := map[key][]string{}
	var order []key
	for rows.Next() {
		var pid, eid, p, e, kind, state string
		var open bool
		var n, timed int64
		var seconds float64
		if rows.Scan(&pid, &eid, &open, &p, &e, &kind, &state, &n, &seconds, &timed) != nil {
			continue
		}
		l := append(metricLabels(pid, eid, open, p, e), "kind", kind)
		switch state {
		case "queued", "running":
			out = append(out, metrics.Sample{Name: "wmi_iac_run_active", Help: "IaC runs queued or running.", Labels: append(l, "state", state), Value: float64(n)})
			continue
		case "waiting":
			continue
		}
		out = append(out, metrics.Sample{Name: "wmi_iac_run_finished_total", Help: "Finished IaC runs that Core keeps, by kind and state.", Kind: "counter", Labels: append(l, "state", state), Value: float64(n)})
		k := key{pid, eid, kind}
		if _, ok := cnt[k]; !ok {
			order = append(order, k)
			labels[k] = l
		}
		sum[k] += seconds
		cnt[k] += float64(timed)
	}
	rows.Close()
	for _, k := range order {
		l := labels[k]
		out = append(out,
			metrics.Sample{Name: "wmi_iac_run_duration_seconds_sum", Help: "Seconds IaC runs spent running.", Kind: "counter", Labels: l, Value: sum[k]},
			metrics.Sample{Name: "wmi_iac_run_duration_seconds_count", Help: "IaC runs with a running time.", Kind: "counter", Labels: l, Value: cnt[k]})
	}
	rows, err = m.DB.Query(ctx, `SELECT p.id::text,e.id::text,cardinality(p.access)=0,p.name,e.name,
 COALESCE(EXTRACT(EPOCH FROM (SELECT max(r.finished_at) FROM iac_runs r WHERE r.environment_id=e.id AND r.state IN ('planned','no_changes','applied'))),0)::float8,
 EXISTS(SELECT 1 FROM iac_drift_reports d WHERE d.environment_id=e.id AND d.state='open')
 FROM iac_environments e JOIN iac_projects p ON p.id=e.project_id ORDER BY 1,2 LIMIT 1000`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var pid, eid, p, e string
		var open, drift bool
		var last float64
		if rows.Scan(&pid, &eid, &open, &p, &e, &last, &drift) != nil {
			continue
		}
		l := metricLabels(pid, eid, open, p, e)
		value := 0.0
		if drift {
			value = 1
		}
		if last > 0 {
			out = append(out, metrics.Sample{Name: "wmi_iac_run_last_success_timestamp_seconds", Help: "When the environment's newest successful IaC plan or apply finished.", Labels: l, Value: last})
		}
		out = append(out, metrics.Sample{Name: "wmi_iac_drift_open", Help: "1 while the environment has an open drift report.", Labels: l, Value: value})
	}
	return out
}

// metricLabels are a series' project and environment labels: IDs always,
// names only for a project without an Access list.
func metricLabels(projectID, environmentID string, open bool, project, environment string) []string {
	l := []string{"project_id", projectID, "environment_id", environmentID}
	if open {
		l = append(l, "project", project, "environment", environment)
	}
	return l
}
