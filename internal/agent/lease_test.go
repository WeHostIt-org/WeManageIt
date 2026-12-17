package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestLeaseSurvivesSlowCore: a lease renewal that fails or times out on a
// busy Core does not stop the work; Core saying the task is gone does, and
// so does no renewal getting through for leaseGrace. The first renewal is
// sent at once, as the task's acknowledgement.
func TestLeaseSurvivesSlowCore(t *testing.T) {
	every, timeout, grace := leaseEvery, leaseTimeout, leaseGrace
	leaseEvery, leaseTimeout, leaseGrace = 20*time.Millisecond, 100*time.Millisecond, 600*time.Millisecond
	t.Cleanup(func() { leaseEvery, leaseTimeout, leaseGrace = every, timeout, grace })
	var calls, mode atomic.Int32 // mode 0: answer; 1: slow then busy; 2: gone; 3: never answer
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		switch mode.Load() {
		case 1:
			if n%2 == 0 {
				time.Sleep(200 * time.Millisecond) // past the renewal's timeout
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		case 2:
			w.WriteHeader(http.StatusGone)
			return
		case 3:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer core.Close()
	c := testClient(t, nil)
	c.config.Core, c.http = core.URL, core.Client()
	lease := func() (context.Context, chan struct{}) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		done := make(chan struct{})
		go func() { defer close(done); c.lease(ctx, cancel, "task-1") }()
		return ctx, done
	}

	// The acknowledgement goes out at once.
	ctx, done := lease()
	time.Sleep(10 * time.Millisecond)
	if calls.Load() == 0 {
		t.Fatal("no acknowledgement at once")
	}
	// Slow and busy answers for a while: the work goes on.
	mode.Store(1)
	time.Sleep(400 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("a slow Core stopped the work")
	}
	mode.Store(0)
	time.Sleep(100 * time.Millisecond)
	// Core says it is gone: the work stops.
	mode.Store(2)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a task Core ended kept running")
	}
	if ctx.Err() == nil {
		t.Fatal("not canceled")
	}

	// No renewal gets through for leaseGrace: the work stops.
	mode.Store(3)
	ctx, done = lease()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("kept running without a lease")
	}
	if ctx.Err() == nil {
		t.Fatal("not canceled")
	}
}

// TestDuplicateTaskIgnored: a task offered again (Core did not hear that
// the agent took it) is recognised, so serve neither runs nor refuses it.
func TestDuplicateTaskIgnored(t *testing.T) {
	c := testClient(t, nil)
	task := agentprotocol.Task{ID: "again", Kind: "stats", Deadline: time.Now().Add(time.Hour)}
	if err := c.acceptTask(task); err != nil {
		t.Fatal(err)
	}
	if err := c.acceptTask(task); err != errDuplicateTask {
		t.Fatalf("offered again: %v", err)
	}
}
