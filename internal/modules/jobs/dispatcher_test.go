package jobs

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestOrphanedRunningRowDoesNotBlockTheQueue reproduces a running row with
// no execution behind it, as a final state that could not be saved leaves
// one: it held a slot until Core restarted, and every later execution
// waited forever.
func TestOrphanedRunningRowDoesNotBlockTheQueue(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE settings SET value='{"concurrency":1,"timeoutMinutes":30,"paused":false}' WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	runWorker(t, m)
	orphan := enqueue(t, m, u, "orphan")
	waitJob(t, m, orphan.ID, "succeeded")
	// The dispatcher ran it, but its final save was lost.
	if _, err := m.DB.Exec(ctx, `UPDATE jobs SET state='running',finished_at=NULL WHERE id=$1`, orphan.ID); err != nil {
		t.Fatal(err)
	}
	next := enqueue(t, m, u, "next")
	waitJob(t, m, next.ID, "succeeded")
	if j := waitJob(t, m, orphan.ID, "failed"); !j.Interrupted {
		t.Fatalf("orphan not marked interrupted: %+v", j)
	}
}

// TestWatchdogSparesSlowExecutions checks that the watchdog, which fails
// running executions nothing runs, leaves alone one that has just started
// and one whose handler is slow and writes nothing: the dispatcher tracks
// an execution before its next watchdog round, so age and silence do not
// count.
func TestWatchdogSparesSlowExecutions(t *testing.T) {
	m, u := fixture(t)
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	m.Handle("quiet", func(ctx context.Context, _ json.RawMessage, _ io.Writer) error {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE settings SET value='{"concurrency":2,"timeoutMinutes":30,"paused":false}' WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	stop := runWorker(t, m)
	defer stop()
	first, err := m.Enqueue(ctx, u, "quiet", "first", "First", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	// Many watchdog rounds (every 100 ms here) pass while it runs quietly;
	// a second execution starts among them.
	second, err := m.Enqueue(ctx, u, "quiet", "second", "Second", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	time.Sleep(time.Second)
	for _, id := range []string{first.ID, second.ID} {
		if j, err := m.Get(ctx, id); err != nil || j.State != "running" {
			t.Fatalf("%s: %+v %v", id, j, err)
		}
	}
	close(release)
	waitJob(t, m, first.ID, "succeeded")
	waitJob(t, m, second.ID, "succeeded")
}

// TestHandlersThatNeverReturnDoNotStarveTheQueue reproduces handlers that
// ignore their context: marked failed, they kept their slots forever, so
// with every slot taken nothing ran and nothing showed as running.
func TestHandlersThatNeverReturnDoNotStarveTheQueue(t *testing.T) {
	m, u := fixture(t)
	m.StopGrace = 100 * time.Millisecond
	m.StuckHold = 5 * time.Second
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	started := make(chan struct{})
	m.Handle("hang", func(context.Context, json.RawMessage, io.Writer) error { close(started); <-release; return nil })
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE settings SET value='{"concurrency":1,"timeoutMinutes":30,"paused":false}' WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	hung, err := m.Enqueue(ctx, u, "hang", "hung", "Hung execution", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	owner := platform.ID()
	id, payload, kind, err := m.claim(ctx, owner, 1, []string{""}, DefaultFlowSlots)
	if err != nil {
		t.Fatal(err)
	}
	// The execution is stopped once its handler runs. A short time limit
	// instead could end before the handler started on a busy database, and
	// then nothing would be left holding the slot.
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		select {
		case <-started:
			stop()
		case <-runCtx.Done():
		}
	}()
	m.execute(runCtx, owner, id, kind, payload, time.Minute)
	waitJob(t, m, hung.ID, "failed")
	// While the handler holds the slot, the pending execution says so.
	blocked := enqueue(t, m, u, "blocked")
	if why := m.Why(ctx, blocked); why.Code != "slots" || !strings.Contains(why.Reason, "“Hung execution” (stopped, its handler has not returned)") {
		t.Fatalf("reason: %+v", why)
	}
	runWorker(t, m)
	waitJob(t, m, blocked.ID, "succeeded")
	if problem, _ := m.Problem(time.Minute); !strings.Contains(problem, "has not returned") {
		t.Fatalf("readiness does not report the handler: %q", problem)
	}
}

func waitLeader(t *testing.T, m *Module) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !m.Health().Leader || m.Heartbeat().IsZero(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not leading: %+v", m.Health())
		}
	}
}

// lockPID is the backend that holds m's dispatcher lock, or 0.
func lockPID(t *testing.T, m *Module) int {
	t.Helper()
	var pid int
	_ = m.DB.QueryRow(context.Background(), `SELECT l.pid FROM pg_locks l WHERE l.locktype='advisory' AND l.granted AND l.objsubid=1
 AND ((l.classid::bigint<<32)|l.objid::bigint)=hashtext(current_schema() || ':wmi.jobs.worker')::bigint`).Scan(&pid)
	return pid
}

// TestDispatcherTakesOverWhenTheLockFrees checks that a dispatcher whose
// lock another session holds waits, says who holds it, and leads once the
// lock is free, instead of giving up.
func TestDispatcherTakesOverWhenTheLockFrees(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	ctx := context.Background()
	other, err := platform.LockConn(ctx, m.DB, ":wmi.jobs.worker", false)
	if err != nil || other == nil {
		t.Fatal("could not take the lock", err)
	}
	runWorker(t, m)
	j := enqueue(t, m, u, "waits")
	for deadline := time.Now().Add(10 * time.Second); m.Health().State != "standby"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not in standby: %+v", m.Health())
		}
	}
	if why := m.Why(ctx, j); why.Code != "dispatcher" || !strings.Contains(why.Reason, "PostgreSQL session") {
		t.Fatalf("reason: %+v", why)
	}
	if problem, action := m.Problem(time.Minute); !strings.Contains(problem, "not the jobs dispatcher") || action == "" {
		t.Fatalf("problem: %q %q", problem, action)
	}
	if err = other.Close(ctx); err != nil {
		t.Fatal(err)
	}
	waitJob(t, m, j.ID, "succeeded")
	if h := m.Health(); !h.Leader || h.State != "running" {
		t.Fatalf("health: %+v", h)
	}
}

// TestDispatcherRestartsAfterLosingItsConnection checks that losing the
// lock's connection restarts the dispatcher instead of stopping it.
func TestDispatcherRestartsAfterLosingItsConnection(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	ctx := context.Background()
	runWorker(t, m)
	first := enqueue(t, m, u, "first")
	waitJob(t, m, first.ID, "succeeded")
	pid := lockPID(t, m)
	if pid == 0 {
		t.Fatal("no lock holder")
	}
	if _, err := m.DB.Exec(ctx, `SELECT pg_terminate_backend($1)`, pid); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); m.Health().Restarts == 0 || !m.Health().Leader; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("did not restart: %+v", m.Health())
		}
	}
	if lockPID(t, m) == pid {
		t.Fatal("the lock is still on the terminated connection")
	}
	next := enqueue(t, m, u, "next")
	waitJob(t, m, next.ID, "succeeded")
}

// TestWaitingReasons checks the reasons pending executions give.
func TestWaitingReasons(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	m.Handle("action.run", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	m.Route("action.run", func(string, []byte) Options { return Options{Tag: "gpu"} })
	ctx := context.Background()
	runWorker(t, m)
	waitLeader(t, m)
	remote, err := m.Enqueue(ctx, u, "action.run", "gpu-action", "GPU Action", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if why := m.Why(ctx, remote); why.Code != "worker" || !strings.Contains(why.Reason, "“gpu”") || why.Link != workersLink {
		t.Fatalf("remote reason: %+v", why)
	}
	if _, err = m.DB.Exec(ctx, `UPDATE settings SET value=jsonb_set(value,'{paused}','true') WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	paused := enqueue(t, m, u, "paused")
	if why := m.Why(ctx, paused); why.Code != "paused" || why.Link != settingsLink {
		t.Fatalf("paused reason: %+v", why)
	}
	got, err := m.Get(ctx, paused.ID)
	if err != nil {
		t.Fatal(err)
	}
	if why := m.Why(ctx, got); why.Code != "paused" {
		t.Fatalf("paused reason after Get: %+v", why)
	}
}
