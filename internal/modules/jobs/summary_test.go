package jobs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// The summary counts what runs and waits, the last day's outcomes, and
// says why waiting work waits; history takes several states at once.
func TestSummaryAndStates(t *testing.T) {
	m, u := fixture(t)
	ctx := context.Background()
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	mux := http.NewServeMux()
	m.Register(mux)
	get := func(path string, user platform.User) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r = r.WithContext(platform.WithUser(r.Context(), user))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	summary := func() Summary {
		t.Helper()
		w := get("/api/jobs/summary", u)
		if w.Code != 200 {
			t.Fatalf("summary: %d %s", w.Code, w.Body)
		}
		var s Summary
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if get("/api/jobs/summary", platform.User{ID: platform.ID(), Username: "v", Role: "viewer"}).Code != 403 {
		t.Fatal("viewers read the summary")
	}

	// Finished runs from today: two succeeded (2 s and 10 s), one failed.
	for i, row := range []struct {
		state string
		took  time.Duration
	}{{"succeeded", 2 * time.Second}, {"succeeded", 10 * time.Second}, {"failed", 4 * time.Second}} {
		j := enqueue(t, m, u, "done-"+string(rune('a'+i)))
		if _, err := m.DB.Exec(ctx, `UPDATE jobs SET state=$2,started_at=now()-make_interval(secs=>$3),finished_at=now() WHERE id=$1`, j.ID, row.state, row.took.Seconds()); err != nil {
			t.Fatal(err)
		}
	}
	// With no dispatcher, waiting work says so first.
	waiting := enqueue(t, m, u, "waiting")
	s := summary()
	if s.Pending != 1 || s.Running != 0 || s.Day.Succeeded != 2 || s.Day.Failed != 1 || s.Unresolved != 1 {
		t.Fatalf("counts: %+v", s)
	}
	if s.Day.SuccessRate == nil || *s.Day.SuccessRate < 0.66 || *s.Day.SuccessRate > 0.67 || s.Day.P95Seconds == nil || *s.Day.P95Seconds < 8 {
		t.Fatalf("rate or p95: %+v", s.Day)
	}
	if s.Dispatcher.OK || s.Waiting[waiting.ID].Code != "dispatcher" {
		t.Fatalf("dispatcher: %+v %+v", s.Dispatcher, s.Waiting)
	}
	if len(s.Kinds) != 1 || s.Kinds[0] != "test" || len(s.People) != 1 || s.People[0] != u.Username {
		t.Fatalf("facets: %v %v", s.Kinds, s.People)
	}

	// A running, paused dispatcher: the pause is the reason.
	if _, err := m.DB.Exec(ctx, `UPDATE settings SET value='{"concurrency":1,"timeoutMinutes":30,"paused":true}' WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	stop := runWorker(t, m)
	defer stop()
	deadline := time.Now().Add(90 * time.Second)
	for !summary().Dispatcher.OK {
		if time.Now().After(deadline) {
			t.Fatal("dispatcher never reported running")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s = summary(); !s.Paused || s.Waiting[waiting.ID].Code != "paused" {
		t.Fatalf("paused: %+v", s.Waiting)
	}
	// Debounced work names when it may start. A run holding the only
	// shared slot is set up while paused, so the dispatcher never claims it.
	busy := enqueue(t, m, u, "busy")
	// Marked live first: a dispatcher that restarts during the test runs the
	// watchdog, which fails a running execution nothing is running.
	d := m.state()
	d.mu.Lock()
	d.live[busy.ID] = true
	d.mu.Unlock()
	if _, err := m.DB.Exec(ctx, `UPDATE jobs SET state='running',started_at=now() WHERE id=$1`, busy.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE jobs SET run_after=$2 WHERE id=$1`, waiting.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE settings SET value='{"concurrency":1,"timeoutMinutes":30,"paused":false}' WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	if s = summary(); s.Waiting[waiting.ID].Code != "scheduled" {
		t.Fatalf("scheduled: %+v", s.Waiting)
	}
	// A full shared slot: the slots are the reason.
	if _, err := m.DB.Exec(ctx, `UPDATE jobs SET run_after=NULL WHERE id=$1`, waiting.ID); err != nil {
		t.Fatal(err)
	}
	s = summary()
	if s.Waiting[waiting.ID].Code != "slots" || s.Slots.Busy != 1 || s.Slots.Total != 1 || s.Running != 1 {
		t.Fatalf("slots: %+v %+v", s.Slots, s.Waiting)
	}
	// Several states at once, and a bad one refused.
	w := get("/api/jobs?state=failed,succeeded", u)
	var page struct{ Items []Job }
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 || len(page.Items) != 3 {
		t.Fatalf("states: %d %s", w.Code, w.Body)
	}
	for _, j := range page.Items {
		if j.State != "failed" && j.State != "succeeded" {
			t.Fatalf("state filter let %s through", j.State)
		}
	}
	if w := get("/api/jobs?state=failed,nope", u); w.Code != 400 || !strings.Contains(w.Body.String(), "Invalid execution state") {
		t.Fatalf("bad state: %d %s", w.Code, w.Body)
	}
}
