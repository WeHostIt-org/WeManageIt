package cloud

import (
	"strings"
	"testing"
	"time"
)

// TestPoolLoosensNeedsStepUp: every change that lets a pool spend more, act
// sooner or more often, or act on its own asks for a recent sign-in;
// tightening never does.
func TestPoolLoosensNeedsStepUp(t *testing.T) {
	s := newScaler(t, false)
	base := s.poolInput("game", 3)
	base.MinSize, base.Mode = 1, "propose"
	p := s.addPool(base)
	loosen := map[string]func(*PoolInput){
		"mode act":         func(in *PoolInput) { in.Mode = "act" },
		"more at most":     func(in *PoolInput) { in.MaxSize = 4 },
		"more at least":    func(in *PoolInput) { in.MinSize = 2 },
		"bigger step":      func(in *PoolInput) { in.MaxStep = 2 },
		"other image":      func(in *PoolInput) { in.Image = "debian-12" },
		"other metric":     func(in *PoolInput) { in.Metric = "memory" },
		"lower out":        func(in *PoolInput) { in.OutAbove = 70 },
		"higher in":        func(in *PoolInput) { in.InBelow = 30 },
		"shorter signal":   func(in *PoolInput) { in.SustainMinutes = 5 },
		"shorter out wait": func(in *PoolInput) { in.CooldownOutMinutes = 5 },
		"shorter in wait":  func(in *PoolInput) { in.CooldownInMinutes = 15 },
		"shorter drain":    func(in *PoolInput) { in.DrainMinutes = 5 },
		"scale-in on":      func(in *PoolInput) { in.ScaleIn = true },
		"another location": func(in *PoolInput) { in.Location = "fsn1" },
	}
	s.stepUp = false
	for name, f := range loosen {
		in := poolToInputGo(s.poolNow(p.ID))
		f(&in)
		if code, body := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in); code != 403 {
			t.Errorf("%s without a recent sign-in: %d %s", name, code, body)
		}
	}
	tighten := map[string]func(*PoolInput){
		"mode simulate":  func(in *PoolInput) { in.Mode = "simulate" },
		"fewer at most":  func(in *PoolInput) { in.MaxSize = 2 },
		"higher out":     func(in *PoolInput) { in.OutAbove = 80 },
		"longer signal":  func(in *PoolInput) { in.SustainMinutes = 20 },
		"longer drain":   func(in *PoolInput) { in.DrainMinutes = 30 },
		"longer in wait": func(in *PoolInput) { in.CooldownInMinutes = 120 },
	}
	for name, f := range tighten {
		in := poolToInputGo(s.poolNow(p.ID))
		f(&in)
		if code, body := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in); code != 200 {
			t.Errorf("%s asked for a sign-in or failed: %d %s", name, code, body)
		}
	}
}

// TestResumeAcknowledges: an administrator's audited resume lets a pool
// stopped by the anomaly brake or by a server that did not enrol run
// again (it is not stopped again at once by what was resumed), while a new
// failure after the resume stops it again. Editing the pool or toggling
// its mode never resets either.
func TestResumeAcknowledges(t *testing.T) {
	s := newScaler(t, false)
	in := s.poolInput("game", 3)
	in.MinSize, in.Mode = 1, "act"
	p := s.addPool(in)
	for i := 0; i < anomalyChanges; i++ {
		_, _ = s.m.DB.Exec(s.ctx, `INSERT INTO cloud_scale_events(pool_id,at,mode,action,count,reason) VALUES($1,$2,'act','out',1,'test')`, p.ID, s.m.now().Add(-time.Duration(i)*time.Minute))
	}
	s.tick()
	if got := s.poolNow(p.ID); got.State != "stopped" || !strings.Contains(got.StopReason, "in the last hour") {
		t.Fatalf("the brake did not stop the pool: %+v", got)
	}
	// Toggling the mode or editing does not resume it or reset the brake.
	s.setMode(p, "simulate")
	s.setMode(p, "act")
	s.tick()
	if got := s.poolNow(p.ID); got.State != "stopped" {
		t.Fatal("editing the pool resumed it")
	}
	code, body := s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/resume", nil)
	s.decode(code, 200, body, nil)
	s.tick()
	if got := s.poolNow(p.ID); got.State != "ok" {
		t.Fatalf("stopped again at once after the resume: %+v", got)
	}
	// A server that did not enrol, asked for before the resume: noticed by
	// the resume. One asked for after it stops the pool again.
	s.tick()
	_, _ = s.m.DB.Exec(s.ctx, `UPDATE cloud_servers SET state='enrol_failed' WHERE pool_id=$1`, p.ID)
	s.tick()
	got := s.poolNow(p.ID)
	if got.State != "stopped" || !strings.Contains(got.StopReason, "did not enrol") {
		t.Fatalf("a server that did not enrol after the resume did not stop the pool: %+v", got)
	}
	code, body = s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/resume", nil)
	s.decode(code, 200, body, nil)
	s.tick()
	if got := s.poolNow(p.ID); got.State != "ok" {
		t.Fatalf("the acknowledged server stopped the pool again: %+v", got)
	}
}

// TestModeOffEndsDrain: turning a pool to Off or Simulate ends its drains:
// a drain nobody watched never resumes where it stopped.
func TestModeOffEndsDrain(t *testing.T) {
	s := newScaler(t, false)
	s.workloads()
	p, _ := s.twoServers()
	s.advance(time.Hour)
	s.load(p, 5)
	s.tick()
	if len(s.drained(p)) != 1 {
		t.Fatal("not drained")
	}
	s.setMode(p, "simulate")
	if d := s.drained(p); len(d) != 0 {
		t.Fatal("a drain survived the pool's turn to Simulate:", d)
	}
}
