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

// TestStuckHandlerFreesItsSlot checks that a handler ignoring its timeout
// is recorded as failed after StopGrace, so it cannot hold an execution
// slot forever, while its leases stay until it returns.
func TestStuckHandlerFreesItsSlot(t *testing.T) {
	m, u := fixture(t)
	m.StopGrace = 200 * time.Millisecond
	release := make(chan struct{})
	returned := make(chan struct{})
	m.Handle("test", func(ctx context.Context, _ json.RawMessage, _ io.Writer) error {
		if err := m.Lease(context.WithoutCancel(ctx), "stuck-extra"); err != nil {
			t.Error(err)
		}
		<-release // ignores ctx
		close(returned)
		return nil
	})
	j := enqueue(t, m, u, "stuck")
	owner := platform.ID()
	id, payload, kind, err := m.claim(context.Background(), owner, 1, []string{""}, DefaultFlowSlots)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	m.execute(context.Background(), owner, id, kind, payload, 500*time.Millisecond)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("execute waited %s for a stuck handler", took)
	}
	failed := waitJob(t, m, j.ID, "failed")
	if !strings.Contains(failed.Output, "did not stop within") {
		t.Fatalf("output: %q", failed.Output)
	}
	var leased int
	m.DB.QueryRow(context.Background(), `SELECT count(*) FROM job_leases WHERE job_id=$1`, j.ID).Scan(&leased)
	if leased != 1 {
		t.Fatalf("%d leases while the handler still runs", leased)
	}
	// Its job is no longer running, but the handler still counts against
	// the dispatcher's concurrency until it returns, so stuck handlers
	// (each perhaps holding a connection) never pile up beyond it.
	if n := m.stuck.Load(); n != 1 {
		t.Fatalf("%d stuck handlers counted", n)
	}
	next := enqueue(t, m, u, "next")
	if id, _, _, err = m.claim(context.Background(), platform.ID(), 1-int(m.stuck.Load()), []string{""}, DefaultFlowSlots); err == nil {
		t.Fatalf("an execution started beside a stuck handler: %s", id)
	}
	close(release)
	<-returned
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.DB.QueryRow(context.Background(), `SELECT count(*) FROM job_leases WHERE job_id=$1`, j.ID).Scan(&leased)
		if leased == 0 && m.stuck.Load() == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the stuck handler's lease and slot were not released after it returned")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if id, _, _, err = m.claim(context.Background(), platform.ID(), 1-int(m.stuck.Load()), []string{""}, DefaultFlowSlots); err != nil || id != next.ID {
		t.Fatalf("the next execution was not claimed once the handler returned: %v %s", err, id)
	}
}

// TestInstallsHaveTheirOwnSlots checks that a plugin install starts while
// background executions take every shared slot.
func TestInstallsHaveTheirOwnSlots(t *testing.T) {
	m, u := fixture(t)
	m.Handle("plugin.install", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	busy := enqueue(t, m, u, "background")
	owner := platform.ID()
	if id, _, _, err := m.claim(context.Background(), owner, 1, []string{""}, DefaultFlowSlots); err != nil || id != busy.ID {
		t.Fatalf("background: %v %s", err, id)
	}
	other := enqueue(t, m, u, "another")
	install, err := m.Enqueue(context.Background(), u, "plugin.install", "plugin:dev.example.x", "Install dev.example.x 1.0.1", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	id, _, kind, err := m.claim(context.Background(), owner, 1, []string{""}, DefaultFlowSlots)
	if err != nil || id != install.ID || kind != "plugin.install" {
		t.Fatalf("the install did not start beside a full queue: %v %s %s", err, id, kind)
	}
	if j, _ := m.Get(context.Background(), other.ID); j.State != "pending" {
		t.Fatalf("the shared limit was not kept: %+v", j)
	}
}

// TestExpirePending checks that an execution that cannot start fails with
// the reason, here that executions are paused.
func TestExpirePending(t *testing.T) {
	m, u := fixture(t)
	m.Handle("plugin.install", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE settings SET value=jsonb_set(value,'{paused}','true') WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	old, err := m.Enqueue(ctx, u, "plugin.install", "plugin:dev.example.old", "Install old", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	recent, err := m.Enqueue(ctx, u, "plugin.install", "plugin:dev.example.new", "Install new", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.DB.Exec(ctx, `UPDATE jobs SET created_at=now()-interval '11 minutes' WHERE id=$1`, old.ID); err != nil {
		t.Fatal(err)
	}
	n, err := m.ExpirePending(ctx, "plugin.install", 10*time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("expired %d: %v", n, err)
	}
	j := waitJob(t, m, old.ID, "failed")
	if !strings.Contains(j.Output, "did not start within 10m0s") || !strings.Contains(j.Output, "executions are paused") {
		t.Fatalf("output: %q", j.Output)
	}
	if j, _ := m.Get(ctx, recent.ID); j.State != "pending" {
		t.Fatalf("a recent install was expired: %+v", j)
	}
	// With the queue running but every install slot taken, the reason
	// names what holds them.
	if _, err = m.DB.Exec(ctx, `UPDATE settings SET value=jsonb_set(value,'{paused}','false') WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	if _, err = m.DB.Exec(ctx, `UPDATE jobs SET state='running',started_at=now(),worker_id=$1 WHERE id=$2`, platform.ID(), recent.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		x, err := m.Enqueue(ctx, u, "plugin.install", "plugin:dev.example.r"+string(rune('a'+i)), "Install r", map[string]string{})
		if err != nil {
			t.Fatal(err)
		}
		m.DB.Exec(ctx, `UPDATE jobs SET state='running',started_at=now(),worker_id=$1 WHERE id=$2`, platform.ID(), x.ID)
	}
	if why := m.Waiting(ctx, "plugin.install"); !strings.Contains(why, "all 4 execution slots are taken by “Install new”") {
		t.Fatalf("waiting: %q", why)
	}
}
