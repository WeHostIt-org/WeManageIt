package metrics

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"wemanageit/internal/metrics"
)

// Each collector reads the database once per scrape, within its own short
// timeout, and reports nothing when its tables do not exist yet.
const collectTimeout = 3 * time.Second

func (m *Module) pool(context.Context) []metrics.Sample {
	s := m.DB.Stat()
	g := func(name, help string, v float64, labels ...string) metrics.Sample {
		return metrics.Sample{Name: name, Help: help, Value: v, Labels: labels}
	}
	c := func(name, help string, v float64) metrics.Sample {
		return metrics.Sample{Name: name, Help: help, Kind: "counter", Value: v}
	}
	const conns = "Core's pooled database connections, by state."
	return []metrics.Sample{
		g("wmi_db_pool_connections", conns, float64(s.AcquiredConns()), "state", "acquired"),
		g("wmi_db_pool_connections", conns, float64(s.IdleConns()), "state", "idle"),
		g("wmi_db_pool_connections", conns, float64(s.ConstructingConns()), "state", "constructing"),
		g("wmi_db_pool_max_connections", "The most connections Core's pool opens (DATABASE_MAX_CONNS or pool_max_conns).", float64(s.MaxConns())),
		c("wmi_db_pool_acquires_total", "Connections taken from the pool.", float64(s.AcquireCount())),
		c("wmi_db_pool_empty_acquires_total", "Connections taken when none was idle, so the caller waited or a connection was opened.", float64(s.EmptyAcquireCount())),
		c("wmi_db_pool_canceled_acquires_total", "Waits for a connection that ended because their context ended: a sign of a starved pool.", float64(s.CanceledAcquireCount())),
		c("wmi_db_pool_acquire_seconds_total", "Total time spent taking connections from the pool.", s.AcquireDuration().Seconds()),
	}
}

func (m *Module) executions(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT state,tag,remote,count(*),COALESCE(EXTRACT(EPOCH FROM now()-min(COALESCE(run_after,created_at)) FILTER (WHERE state='pending' AND (run_after IS NULL OR run_after<=now()))),0)::float8
 FROM jobs WHERE state IN ('pending','running') GROUP BY state,tag,remote`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []metrics.Sample{}
	oldest := map[string]float64{}
	for rows.Next() {
		var state, tag string
		var remote bool
		var n, age float64
		if rows.Scan(&state, &tag, &remote, &n, &age) != nil {
			continue
		}
		where := "core"
		if remote {
			where = "worker"
		}
		if state == "pending" {
			where = ""
			oldest[tag] = max(oldest[tag], age)
		}
		out = append(out, metrics.Sample{Name: "wmi_executions", Help: "Executions waiting (pending) or running, by worker tag (\"\" is untagged) and, when running, where (core or worker).",
			Labels: []string{"state", state, "tag", tag, "where", where}, Value: n})
	}
	for tag, age := range oldest {
		out = append(out, metrics.Sample{Name: "wmi_execution_oldest_pending_seconds", Help: "How long the oldest execution that could start has waited, by worker tag.",
			Labels: []string{"tag", tag}, Value: age})
	}
	return out
}

func (m *Module) agents(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,e.name,a.revoked,COALESCE(a.mode,''),
 NOT a.revoked AND a.last_seen>now()-CASE WHEN a.mode='async' THEN make_interval(secs => a.checkin_seconds*2+60) ELSE interval '60 seconds' END,
 EXTRACT(EPOCH FROM a.last_seen) FROM agents a JOIN environments e ON e.id=a.id ORDER BY e.name LIMIT 5000`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []metrics.Sample{}
	counts := map[[2]string]float64{}
	for rows.Next() {
		var id, name, mode string
		var revoked, online bool
		var seen float64
		if rows.Scan(&id, &name, &revoked, &mode, &online, &seen) != nil {
			continue
		}
		if mode == "" {
			mode = "standard"
		}
		state := map[bool]string{true: "online", false: "offline"}[online]
		if revoked {
			counts[[2]string{"revoked", mode}]++
			continue
		}
		counts[[2]string{state, mode}]++
		up := 0.0
		if online {
			up = 1
		}
		out = append(out,
			metrics.Sample{Name: "wmi_agent_up", Help: "Whether a server's agent is connected (1) or not (0).", Labels: []string{"agent", id, "name", name}, Value: up},
			metrics.Sample{Name: "wmi_agent_last_seen_timestamp_seconds", Help: "When a server's agent was last heard from.", Labels: []string{"agent", id, "name", name}, Value: seen})
	}
	for k, n := range counts {
		out = append(out, metrics.Sample{Name: "wmi_agents", Help: "Enrolled agents, by state (online, offline or revoked) and mode (standard or async).", Labels: []string{"state", k[0], "mode", k[1]}, Value: n})
	}
	return out
}

func (m *Module) workers(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT g.name,g.concurrency,count(w.id) FILTER (WHERE w.last_seen>now()-interval '60 seconds'),
 count(w.id) FILTER (WHERE w.last_seen<=now()-interval '60 seconds'),COALESCE(sum(w.running) FILTER (WHERE w.last_seen>now()-interval '60 seconds'),0)
 FROM worker_groups g LEFT JOIN workers w ON w.group_name=g.name GROUP BY g.name,g.concurrency ORDER BY g.name`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []metrics.Sample{}
	for rows.Next() {
		var group string
		var concurrency, alive, lost, running float64
		if rows.Scan(&group, &concurrency, &alive, &lost, &running) != nil {
			continue
		}
		const help = "Remote workers by group and state: alive (heard from within a minute) or lost."
		out = append(out,
			metrics.Sample{Name: "wmi_workers", Help: help, Labels: []string{"group", group, "state", "alive"}, Value: alive},
			metrics.Sample{Name: "wmi_workers", Help: help, Labels: []string{"group", group, "state", "lost"}, Value: lost},
			metrics.Sample{Name: "wmi_worker_running", Help: "Executions a group's live workers are running.", Labels: []string{"group", group}, Value: running},
			metrics.Sample{Name: "wmi_worker_slots", Help: "Executions a group's live workers can run at once (workers × runs at once per worker).", Labels: []string{"group", group}, Value: alive * concurrency})
	}
	return out
}

func (m *Module) backupPolicies(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT p.name,p.enabled,l.status,EXTRACT(EPOCH FROM l.finished_at),EXTRACT(EPOCH FROM s.finished_at) FROM backup_policies p
 LEFT JOIN LATERAL (SELECT status,finished_at FROM backup_runs WHERE policy_id=p.id AND finished_at IS NOT NULL ORDER BY started_at DESC LIMIT 1) l ON true
 LEFT JOIN LATERAL (SELECT finished_at FROM backup_runs WHERE policy_id=p.id AND status='succeeded' ORDER BY started_at DESC LIMIT 1) s ON true
 ORDER BY p.name LIMIT 5000`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []metrics.Sample{}
	for rows.Next() {
		var name string
		var enabled bool
		var status *string
		var last, success *float64
		if rows.Scan(&name, &enabled, &status, &last, &success) != nil {
			continue
		}
		on := 0.0
		if enabled {
			on = 1
		}
		out = append(out, metrics.Sample{Name: "wmi_backup_policy_enabled", Help: "Whether a backup policy is enabled.", Labels: []string{"policy", name}, Value: on})
		if last != nil && status != nil {
			ok := 0.0
			if *status == "succeeded" {
				ok = 1
			}
			out = append(out,
				metrics.Sample{Name: "wmi_backup_last_run_timestamp_seconds", Help: "When a backup policy's last run ended.", Labels: []string{"policy", name}, Value: *last},
				metrics.Sample{Name: "wmi_backup_last_run_succeeded", Help: "Whether a backup policy's last run succeeded (1) or not (0: partial, failed or cancelled).", Labels: []string{"policy", name}, Value: ok})
		}
		if success != nil {
			out = append(out, metrics.Sample{Name: "wmi_backup_last_success_timestamp_seconds", Help: "When a backup policy last succeeded.", Labels: []string{"policy", name}, Value: *success})
		}
	}
	return out
}

// recorder captures the status code, and passes on flushes and hijacks.
type recorder struct {
	http.ResponseWriter
	status   int
	hijacked bool
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = 200
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijacking is not supported")
	}
	r.hijacked = true
	return h.Hijack()
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// flows exports each Flow's lifetime insights from the Flows rollup
// (flow_insights). The totals come from the database, so they survive
// restarts and every replica reports the same values.
func (m *Module) flows(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()
	// Every Flow is exported, at 0 until it runs, so increase() counts its
	// first runs too.
	rows, err := m.DB.Query(ctx, `SELECT f.id::text,f.name,COALESCE(w.name,''),COALESCE(i.kind,f.kind),COALESCE(i.succeeded,0),COALESCE(i.failed,0),COALESCE(i.cancelled,0),
 COALESCE(i.timed,0),COALESCE(i.seconds,0),COALESCE(i.saved,0),
 ARRAY(SELECT COALESCE(sum(b.v),0)::float8 FROM flow_insights x, unnest(x.buckets) WITH ORDINALITY b(v,n) WHERE x.flow_id=f.id AND x.kind=i.kind GROUP BY b.n ORDER BY b.n)
 FROM flows f LEFT JOIN workspaces w ON w.id=f.workspace_id
 LEFT JOIN LATERAL (SELECT kind,sum(succeeded)::float8 succeeded,sum(failed)::float8 failed,sum(cancelled)::float8 cancelled,sum(timed)::float8 timed,
  sum(seconds)::float8 seconds,sum(saved_seconds)::float8 saved FROM flow_insights WHERE flow_id=f.id GROUP BY kind) i ON true
 WHERE f.tenant_id=1 ORDER BY f.name LIMIT 5000`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []metrics.Sample{}
	for rows.Next() {
		var id, name, workspace, kind string
		var succeeded, failed, cancelled, timed, seconds, saved float64
		var buckets []float64
		if rows.Scan(&id, &name, &workspace, &kind, &succeeded, &failed, &cancelled, &timed, &seconds, &saved, &buckets) != nil {
			continue
		}
		flow := []string{"workspace", workspace, "flow", name, "flow_id", id}
		const runs = "Production Flow runs that ended, by Flow and final state (succeeded, failed or cancelled). Each retry attempt is a run; tests are not counted."
		for _, s := range []struct {
			state string
			n     float64
		}{{"succeeded", succeeded}, {"failed", failed}, {"cancelled", cancelled}} {
			out = append(out, metrics.Sample{Name: "wmi_flow_runs_total", Help: runs, Kind: "counter", Labels: append(slices.Clone(flow), "kind", kind, "state", s.state), Value: s.n})
		}
		out = append(out, metrics.Sample{Name: "wmi_flow_time_saved_seconds_total", Help: "Time saved by a Flow's successful production runs, from its time saved per run.", Kind: "counter",
			Labels: append(slices.Clone(flow), "kind", kind), Value: saved})
		const took = "Running time of ended production Flow runs (time waiting for an Approval is left out)."
		var cumulative float64
		for i, le := range metrics.DurationBuckets {
			if i < len(buckets) {
				cumulative += buckets[i]
			}
			out = append(out, metrics.Sample{Name: "wmi_flow_run_duration_seconds_bucket", Help: took, Kind: "histogram",
				Labels: append(slices.Clone(flow), "kind", kind, "le", strconv.FormatFloat(le, 'g', -1, 64)), Value: cumulative})
		}
		out = append(out,
			metrics.Sample{Name: "wmi_flow_run_duration_seconds_bucket", Help: took, Kind: "histogram", Labels: append(slices.Clone(flow), "kind", kind, "le", "+Inf"), Value: timed},
			metrics.Sample{Name: "wmi_flow_run_duration_seconds_sum", Help: took, Kind: "histogram", Labels: append(slices.Clone(flow), "kind", kind), Value: seconds},
			metrics.Sample{Name: "wmi_flow_run_duration_seconds_count", Help: took, Kind: "histogram", Labels: append(slices.Clone(flow), "kind", kind), Value: timed})
	}
	return out
}
