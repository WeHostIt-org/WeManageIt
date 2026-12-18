package server

import (
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestExecutionQueue reports, per pool (Core and each worker group), what
// waits, how long the oldest has waited, what runs and the slots there
// are; tags no pool runs; start delays; and a per-minute history of it.
func TestExecutionQueue(t *testing.T) {
	f := newInfraFixture(t, "queue", nil)
	db := f.app.Workers.DB
	// Core's dispatcher would start pending work; this test reads the
	// queue as it stands.
	f.call(f.admin, "PUT", "/api/jobs/settings", map[string]any{"concurrency": 3, "timeoutMinutes": 30, "paused": true}, 200)
	f.call(f.admin, "POST", "/api/worker-groups", map[string]any{"name": "gpu", "tags": []string{"gpu"}, "concurrency": 4}, 200)
	// The executions below are made up: none runs in this process, so the
	// dispatcher's watchdog would record the running one as failed, at a
	// moment the test does not choose. Stop the dispatcher first.
	f.stopJobs()
	// The fixture's own background work queues executions of its own as
	// the first administrator (infra-admin): Compliance's scheduled scans
	// of its default assignments, drift checks and the like. Stop it, and
	// cancel what it queued, so the queue holds only what the test adds.
	// Its loops use the stopped context, so they queue nothing afterwards;
	// clearStray runs again before each read for one already in flight.
	f.app.stopLeader()
	clearStray := func() {
		t.Helper()
		if _, err := db.Exec(f.ctx, `UPDATE jobs SET state='cancelled',finished_at=now() WHERE state IN ('pending','running') AND actor<>'queue-admin'`); err != nil {
			t.Fatal(err)
		}
	}
	clearStray()
	live, lost := platform.ID(), platform.ID()
	db.Exec(f.ctx, `INSERT INTO workers(id,group_name,name) VALUES($1,'gpu','gpu-1'),($2,'gpu','gpu-2')`, live, lost)
	db.Exec(f.ctx, `UPDATE workers SET last_seen=now()-interval '10 minutes' WHERE id=$1`, lost)
	var actor string
	db.QueryRow(f.ctx, `SELECT id::text FROM users LIMIT 1`).Scan(&actor)
	job := func(kind, tag, state string, created, started string, remote bool, worker string) {
		t.Helper()
		var w any
		if worker != "" {
			w = worker
		}
		if _, err := db.Exec(f.ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload,tag,created_at,started_at,remote,worker_id)
 VALUES($1,$2,$10,'x','queue-admin',$3,$4,'',$5,now()-$6::interval,now()-NULLIF($7,'')::interval,$8,$9)`,
			platform.ID(), kind, actor, state, tag, created, started, remote, w, "r:"+platform.ID()); err != nil {
			t.Fatal(err)
		}
	}
	job("action.run", "gpu", "pending", "5 minutes", "", false, "")
	job("action.run", "gpu", "pending", "1 minute", "", false, "")
	job("action.run", "arm", "pending", "2 minutes", "", false, "")
	job("action.run", "", "pending", "30 seconds", "", false, "")
	job("stack.deploy", "", "running", "3 minutes", "2 minutes", false, "")
	job("action.run", "gpu", "running", "10 minutes", "9 minutes", true, live)
	job("action.run", "", "succeeded", "20 minutes", "19 minutes 30 seconds", false, "")

	var q struct {
		Pools []struct {
			Name, Kind              string
			Pending, Running, Slots int
			Workers, Lost           int
			OldestSeconds           float64
			Paused                  bool
		}
		Tags []struct {
			Tag     string
			Pending int
		}
		Unserved []string
		Delay    []struct {
			Where         string
			Started       int
			P50, P95, Max float64
		}
	}
	clearStray()
	f.decode(f.call(f.admin, "GET", "/api/queue", nil, 200), &q)
	if len(q.Pools) != 2 {
		t.Fatalf("pools %+v", q.Pools)
	}
	core, gpu := q.Pools[0], q.Pools[1]
	if core.Name != "core" || core.Pending != 1 || core.Running != 1 || core.Slots != 3 || !core.Paused || core.OldestSeconds < 29 {
		// Name the executions the queue holds, so a failure says where any
		// work the test did not queue came from.
		var held []string
		rows, err := db.Query(f.ctx, `SELECT concat_ws(' ',kind,state,'tag='||COALESCE(tag,''),'actor='||COALESCE(actor,''),'resource='||COALESCE(resource,'')) FROM jobs WHERE state IN ('pending','running') ORDER BY created_at`)
		if err == nil {
			for rows.Next() {
				var s string
				if rows.Scan(&s) == nil {
					held = append(held, s)
				}
			}
			rows.Close()
		}
		t.Fatalf("core %+v; executions held: %q", core, held)
	}
	if gpu.Name != "gpu" || gpu.Pending != 2 || gpu.Running != 1 || gpu.Workers != 1 || gpu.Lost != 1 || gpu.Slots != 4 || gpu.OldestSeconds < 299 {
		t.Fatalf("gpu %+v", gpu)
	}
	if len(q.Unserved) != 1 || q.Unserved[0] != "arm" || len(q.Tags) != 3 {
		t.Fatalf("tags %+v unserved %v", q.Tags, q.Unserved)
	}
	delays := map[string]float64{}
	for _, d := range q.Delay {
		delays[d.Where] = d.Max
	}
	// Core: 30 s and 60 s waits; workers: 60 s.
	if delays["core"] < 59 || delays["core"] > 61 || delays["workers"] < 59 || delays["workers"] > 61 {
		t.Fatalf("delays %+v", q.Delay)
	}
	f.app.Workers.Sample(f.ctx, true)
	f.app.Workers.Sample(f.ctx, false) // the same minute again is a no-op
	var samples int
	db.QueryRow(f.ctx, `SELECT count(*) FROM queue_samples`).Scan(&samples)
	if samples != 2 {
		t.Fatalf("%d samples", samples)
	}
	db.Exec(f.ctx, `INSERT INTO queue_samples(at,pool,pending,running,slots) VALUES(now()-interval '40 days','core',9,9,9)`)
	f.app.Workers.Sample(f.ctx, true)
	db.QueryRow(f.ctx, `SELECT count(*) FROM queue_samples WHERE at<now()-interval '30 days'`).Scan(&samples)
	if samples != 0 {
		t.Fatal("old samples kept")
	}
	var h struct {
		Range         string
		BucketSeconds int
		Pools         []struct {
			Name   string
			Points []struct {
				At      time.Time
				Pending float64
				Running int
				Slots   float64
			}
		}
		Delay []struct{ Where string }
	}
	f.decode(f.call(f.admin, "GET", "/api/queue/history?range=1h", nil, 200), &h)
	if h.Range != "1h" || h.BucketSeconds != 60 || len(h.Pools) != 2 || h.Pools[1].Name != "gpu" || h.Pools[1].Points[0].Pending != 2 || h.Pools[1].Points[0].Slots != 4 || len(h.Delay) < 2 {
		t.Fatalf("history %+v", h)
	}
	f.call(f.admin, "GET", "/api/queue/history?range=2y", nil, 400)
	viewer := f.user("queue-viewer", "viewer")
	f.call(viewer, "GET", "/api/queue", nil, 403)
	f.call(viewer, "GET", "/api/queue/history", nil, 403)
}
