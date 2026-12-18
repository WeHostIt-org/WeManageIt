package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// shortLease shortens the lease and result bounds for a test.
func shortLease(t *testing.T) {
	every, grace := leaseEvery, leaseGrace
	retry, retryMax, patience := resultRetry, resultRetryMax, resultPatience
	leaseEvery, leaseGrace = 20*time.Millisecond, 600*time.Millisecond
	resultRetry, resultRetryMax, resultPatience = 10*time.Millisecond, 50*time.Millisecond, 2*time.Second
	t.Cleanup(func() {
		leaseEvery, leaseGrace = every, grace
		resultRetry, resultRetryMax, resultPatience = retry, retryMax, patience
	})
}

// waitFor waits for cond, for at most within.
func waitFor(t *testing.T, within time.Duration, cond func() bool) bool {
	t.Helper()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}

// TestLeaseSurvivesSlowCore: a lease renewal that fails or is slow on a
// busy Core does not stop the work; Core saying the task is gone does, and
// so does no renewal getting through for leaseGrace.
func TestLeaseSurvivesSlowCore(t *testing.T) {
	shortLease(t)
	var calls, mode atomic.Int32 // mode 0: answer; 1: slow or busy; 2: gone; 3: never answer
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		switch mode.Load() {
		case 1:
			if n%2 == 0 {
				time.Sleep(200 * time.Millisecond) // ten renewal intervals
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

	ctx, done := lease()
	if !waitFor(t, 5*time.Second, func() bool { return calls.Load() > 0 }) {
		t.Fatal("no renewal")
	}
	// Slow and busy answers for a while: the work goes on.
	mode.Store(1)
	start := calls.Load()
	waitFor(t, 5*time.Second, func() bool { return calls.Load() > start+6 })
	if ctx.Err() != nil {
		t.Fatal("a slow Core stopped the work")
	}
	// Core says it is gone: the work stops.
	mode.Store(2)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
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
	case <-time.After(5 * time.Second):
		t.Fatal("kept running without a lease")
	}
	if ctx.Err() == nil {
		t.Fatal("not canceled")
	}
}

// TestSlowRenewalsAreWaitedFor: a Core that answers every renewal, each
// slower than the renewal interval, keeps the work going: a renewal may
// take what is left of the grace, and at least the client's own timeout.
// (A review's proof: each renewal was abandoned after 15 seconds, Core
// recorded none, and the work stopped after the grace.)
func TestSlowRenewalsAreWaitedFor(t *testing.T) {
	shortLease(t)
	var completed atomic.Int32
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(150 * time.Millisecond): // seven renewal intervals
			completed.Add(1)
			w.Write([]byte(`{"ok":true}`))
		case <-r.Context().Done():
		}
	}))
	defer core.Close()
	c := testClient(t, nil)
	c.config.Core, c.http = core.URL, core.Client()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); c.lease(ctx, cancel, "task-1") }()
	waitFor(t, 10*time.Second, func() bool { return completed.Load() >= 8 })
	if ctx.Err() != nil || completed.Load() < 8 {
		t.Fatalf("stopped after %d renewals", completed.Load())
	}
	cancel()
	<-done
}

// TestConfirm: nothing runs before Core confirmed the task to this process.
// Every Core has the lease operation, so a 404 (from a proxy in front of
// Core) confirms nothing, and neither does it renew a lease: a review's
// proof was a task confirmed, and renewed for ever, on nothing but 404s.
func TestConfirm(t *testing.T) {
	shortLease(t)
	var status atomic.Int32
	var instance atomic.Value
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in agentprotocol.Lease
		json.NewDecoder(r.Body).Decode(&in)
		instance.Store(in.Instance)
		w.WriteHeader(int(status.Load()))
	}))
	defer core.Close()
	c := testClient(t, nil)
	c.config.Core, c.http = core.URL, core.Client()
	ctx := context.Background()
	for _, tc := range []struct {
		status int
		ok     bool
	}{{200, true}, {404, false}, {410, false}, {503, false}} {
		status.Store(int32(tc.status))
		err := c.confirm(ctx, "task-1")
		if (err == nil) != tc.ok || (!tc.ok && !errors.Is(err, errNotConfirmed)) {
			t.Fatalf("%d: %v", tc.status, err)
		}
	}
	if instance.Load() != c.instance || c.instance == "" {
		t.Fatalf("the lease names instance %q, not %q", instance.Load(), c.instance)
	}
}

// TestResultsDelivered: a result Core does not take is kept and sent again
// with the same sequence (409 says an earlier attempt got through), a
// failed post in the middle does not stop the work, and the final result
// gets through a short Core outage.
func TestResultsDelivered(t *testing.T) {
	shortLease(t)
	var mu sync.Mutex
	var got []string
	next, posts := 0, 0
	down := time.Time{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in agentprotocol.Result
		json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		defer mu.Unlock()
		posts++
		switch {
		case time.Now().Before(down):
			w.WriteHeader(http.StatusBadGateway)
		case in.Sequence != next:
			w.WriteHeader(http.StatusConflict)
		default:
			next++
			got = append(got, string(in.Body))
			if posts == 2 || posts == 5 {
				w.WriteHeader(http.StatusBadGateway) // taken, but the answer is lost
				return
			}
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer core.Close()
	c := testClient(t, nil)
	c.config.Core, c.http = core.URL, core.Client()
	out := &resultWriter{c: c, ctx: context.Background(), id: "task-1", status: 200, header: http.Header{}}
	for _, part := range []string{"a", "b", "c", "d"} {
		mu.Lock()
		if part == "c" {
			down = time.Now().Add(100 * time.Millisecond) // Core is down
		}
		mu.Unlock()
		if _, err := out.Write([]byte(part)); err != nil {
			t.Fatalf("a failed post stopped the work: %v", err)
		}
	}
	mu.Lock()
	down = time.Now().Add(300 * time.Millisecond)
	mu.Unlock()
	if err := out.send(nil, true, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, ",") != "a,b,c,d," || out.sequence != 5 {
		t.Fatalf("Core took %q, sequence %d", got, out.sequence)
	}
}

// TestTaskRefusedWhenItsIDCannotBeSaved: a task whose ID cannot be kept on
// disk could run again after a restart; it is refused, and stays refused.
func TestTaskRefusedWhenItsIDCannotBeSaved(t *testing.T) {
	c := testClient(t, nil)
	blocked := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocked, nil, 0600)
	c.config.StateFile = filepath.Join(blocked, "identity.json")
	task := agentprotocol.Task{ID: "unsaved", Kind: "stats", Deadline: time.Now().Add(time.Hour)}
	if err := c.acceptTask(task); err == nil || !strings.Contains(err.Error(), "not run") {
		t.Fatalf("accepted a task whose ID could not be saved: %v", err)
	}
	if err := c.acceptTask(task); err != errDuplicateTask {
		t.Fatalf("offered again: %v", err)
	}
}

// TestDuplicateTaskIgnored: a task offered again (Core did not confirm it
// yet) is recognised, so serve neither runs nor refuses it.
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

// TestLeaseNotRenewedBy404: a lease answered only 404 stops the work after
// the grace.
func TestLeaseNotRenewedBy404(t *testing.T) {
	shortLease(t)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "404 page not found", http.StatusNotFound)
	}))
	defer core.Close()
	c := testClient(t, nil)
	c.config.Core, c.http = core.URL, core.Client()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); c.lease(ctx, cancel, "task-1") }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("404s kept the work going")
	}
	if ctx.Err() == nil {
		t.Fatal("not canceled")
	}
}
