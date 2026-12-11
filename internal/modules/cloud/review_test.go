package cloud

import (
	"strings"
	"testing"
)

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
