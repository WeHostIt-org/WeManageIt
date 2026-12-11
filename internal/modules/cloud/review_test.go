package cloud

import (
	"strings"
	"testing"
	"time"
)

// TestScaleInLastCheck: the last thing before a pool's DELETE is a fresh
// check, after the provider's own answer: a container the engine itself
// reports (while the cache still says empty), one started while the
// provider was being asked, an engine that did not answer just now, or a
// least raised meanwhile, each stop the removal with nothing sent.
func TestScaleInLastCheck(t *testing.T) {
	for _, change := range []string{"live busy", "during provider read", "engine silent", "least raised", "control"} {
		s := newScaler(t, false)
		w := s.workloads()
		p, list := s.twoServers()
		victim := list[0]
		s.advance(time.Hour)
		s.load(p, 5)
		s.tick()
		s.advance(time.Duration(p.DrainMinutes) * time.Minute)
		s.load(p, 5)
		s.tick()
		var o Operation
		_ = s.m.DB.QueryRow(s.ctx, `SELECT id::text FROM cloud_operations WHERE pool_id=$1 AND kind='destroy'`, p.ID).Scan(&o.ID)
		if o.ID == "" || s.op(o.ID).State != "queued" {
			t.Fatalf("%s: no removal queued: %+v", change, s.poolNow(p.ID))
		}
		switch change {
		case "live busy":
			w.s.smu.Lock()
			w.live[victim.env] = Workload{Containers: 1, At: s.m.now()}
			w.s.smu.Unlock()
		case "during provider read":
			s.fake.mu.Lock()
			s.fake.hook = func(method, path string) {
				if method == "GET" && strings.HasSuffix(path, "/servers/"+victim.ext) {
					w.s.smu.Lock()
					w.live[victim.env] = Workload{Containers: 1, At: s.m.now()}
					w.s.smu.Unlock()
				}
			}
			s.fake.mu.Unlock()
		case "engine silent":
			w.s.smu.Lock()
			w.live[victim.env] = Workload{At: s.m.now().Add(-2 * time.Minute)}
			w.s.smu.Unlock()
		case "least raised":
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_pools SET min_size=2 WHERE id::text=$1`, p.ID)
		}
		s.advance(time.Minute)
		s.m.execute(s.ctx)
		got := s.op(o.ID)
		if change == "control" {
			if got.State != "done" || s.deletes() != 1 || w.fresh == 0 {
				t.Fatalf("control: %+v deletes %d fresh %d", got, s.deletes(), w.fresh)
			}
			continue
		}
		if got.State != "failed" || s.deletes() != 0 {
			t.Fatalf("%s: removed: %+v deletes %d", change, got, s.deletes())
		}
	}
}

// TestPoolCreateRechecked: a create the autoscaler asked for in Propose is
// checked against the pool again when it runs, however late it is
// approved: a pool turned Off or to Simulate, stopped, shrunk to fewer
// servers or given another size sends nothing.
func TestPoolCreateRechecked(t *testing.T) {
	for _, change := range []string{"off", "simulate", "stopped", "smaller", "other size", "control"} {
		s := newScaler(t, false)
		in := s.poolInput("ask", 2)
		in.MinSize, in.Mode = 1, "propose"
		p := s.addPool(in)
		s.tick()
		s.tick()
		var o Operation
		_ = s.m.DB.QueryRow(s.ctx, `SELECT id::text FROM cloud_operations WHERE pool_id=$1`, p.ID).Scan(&o.ID)
		if o.ID == "" || s.op(o.ID).State != "approval" {
			t.Fatalf("%s: no proposal waiting", change)
		}
		switch change {
		case "off", "simulate":
			s.setMode(p, change)
		case "stopped":
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_pools SET state='stopped' WHERE id::text=$1`, p.ID)
		case "smaller":
			// Another server of the pool took the last place.
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_pools SET max_size=1,min_size=0 WHERE id::text=$1`, p.ID)
			_, _ = s.m.DB.Exec(s.ctx, `INSERT INTO cloud_servers(id,provider_id,name,origin,ownership,state,status,type,location,image,pool_id,created_by)
 VALUES(gen_random_uuid(),$1::uuid,'ask-other','created','this','enrolled','running','cx22','nbg1','ubuntu-24.04',$2::uuid,'autoscaler')`, s.conn.ID, p.ID)
		case "other size":
			_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_pools SET type='cx32' WHERE id::text=$1`, p.ID)
		}
		s.approve(s.op(o.ID), "approved")
		s.m.execute(s.ctx)
		got := s.op(o.ID)
		if change == "control" {
			if got.State != "done" || s.creates() != 1 {
				t.Fatalf("control: the approved proposal did not run: %+v", got)
			}
			continue
		}
		if got.State != "failed" || s.creates() != 0 || !strings.Contains(got.Message, "nothing was sent") {
			t.Fatalf("%s: a stale proposal ran: %+v creates %d", change, got, s.creates())
		}
	}
}
