package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/platform"
)

// TestRecoveryChecksMonitor runs a check step's uptime monitor through
// Uptime itself: the step follows what the check finds, and the monitor's
// own history stays as it was.
func TestRecoveryChecksMonitor(t *testing.T) {
	f := newIncidentFixture(t)
	var down atomic.Bool
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			http.Error(w, "closed", 503)
		}
	}))
	defer shop.Close()
	add := func(in map[string]any) string {
		var v struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", in, 200), &v)
		return v.ID
	}
	web := add(map[string]any{"name": "Storefront", "type": "http", "intervalSeconds": 3600, "retryIntervalSeconds": 60, "spec": map[string]any{"url": shop.URL}})
	push := add(map[string]any{"name": "Nightly job", "type": "push", "intervalSeconds": 3600, "retryIntervalSeconds": 60, "spec": map[string]any{}})
	var catalog recovery.Catalog
	f.decode(f.call(f.admin, "GET", "/api/recovery/catalog", nil, 200), &catalog)
	if len(catalog.Monitors) != 1 || catalog.Monitors[0].ID != web {
		t.Fatalf("monitors: %+v", catalog.Monitors)
	}
	um := f.app.Uptime
	// The monitor's own first check ends before its history is compared.
	time.Sleep(2 * time.Second)
	beats := func() (n int) {
		if err := um.DB.QueryRow(f.ctx, `SELECT count(*) FROM uptime_beats WHERE monitor_id::text=$1`, web).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := beats()
	ex := checkExecutor{s: recoveryRunSources{uptime: um, has: func(string) bool { return true }, checks: &monitorChecks{running: map[string]*monitorCheck{}}}}
	run := func(w recovery.Work) recovery.Outcome {
		t.Helper()
		out, err := ex.Start(f.ctx, w)
		for i := 0; err == nil && out.State == "running" && i < 200; i++ {
			time.Sleep(50 * time.Millisecond)
			out, err = ex.Poll(f.ctx, w, out.Ref)
		}
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	work := recovery.Work{Step: recovery.Step{Type: recovery.StepCheck, Monitor: web}}
	out := run(work)
	if out.State != "succeeded" || !strings.HasPrefix(out.Message, "Storefront is up (") || out.Evidence[0].Link != "#monitor/"+web {
		t.Fatalf("up: %+v", out)
	}
	down.Store(true)
	work.Drill = true
	if out = run(work); out.State != "failed" || !strings.Contains(out.Message, "503") || !strings.Contains(out.Evidence[0].Text, "may not be the drill target") {
		t.Fatalf("down: %+v", out)
	}
	if n := beats(); n != before {
		t.Fatalf("the monitor's history changed: %d, then %d", before, n)
	}
	for id, want := range map[string]string{push: "nothing to check on request", platform.ID(): "no longer exists"} {
		if out = run(recovery.Work{Step: recovery.Step{Type: recovery.StepCheck, Monitor: id}}); out.State != "failed" || !strings.Contains(out.Message, want) {
			t.Fatalf("%s: %+v", want, out)
		}
	}
}

// TestMonitorOutcomePicture hands a check's picture to Recovery, which
// keeps a journey's for who may change the monitor.
func TestMonitorOutcomePicture(t *testing.T) {
	w := recovery.Work{Step: recovery.Step{Monitor: "m1"}}
	out := monitorOutcome(w, uptime.Probed{Name: "Checkout", Up: true, Picture: []byte{1}, Private: true}, nil)
	if e := out.Evidence[0]; len(e.Image) != 1 || !e.Private || e.Monitor != "m1" {
		t.Fatalf("evidence: %+v", e)
	}
	if out = monitorOutcome(w, uptime.Probed{}, context.DeadlineExceeded); out.State != "failed" {
		t.Fatalf("late: %+v", out)
	}
}
