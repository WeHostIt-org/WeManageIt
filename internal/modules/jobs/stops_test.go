package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"wemanageit/internal/platform"
)

func block(t *testing.T, m *Module, class string) {
	t.Helper()
	ctx := context.Background()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err = m.BlockTx(ctx, tx, class); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func resume(t *testing.T, m *Module, class string) {
	t.Helper()
	ctx := context.Background()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err = m.ResumeTx(ctx, tx, class); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestStopClass keeps Core's own upkeep running and stops everything
// nobody classed.
func TestStopClass(t *testing.T) {
	for kind, want := range map[string]string{"flow.run": StopAutomations, "procedure.run": StopAutomations, "action.run": StopAutomations,
		"backup.restore": StopAgentJobs, "host.packages": StopAgentJobs, "something.new": StopAgentJobs, "database.backup": "", "compliance.evaluate": ""} {
		if got := StopClass(kind); got != want {
			t.Errorf("%s is %q, want %q", kind, got, want)
		}
	}
}

// TestKillSwitchStopsExecutions stops one class: what waits is cancelled,
// what runs is asked to stop, a restore finishes, the other class goes on,
// and nothing new is queued until the switch is off.
func TestKillSwitchStopsExecutions(t *testing.T) {
	m, u := fixture(t)
	ctx := context.Background()
	release := make(chan struct{})
	started := make(chan string, 8)
	wait := func(kind string) {
		m.Handle(kind, func(ctx context.Context, _ json.RawMessage, _ io.Writer) error {
			started <- kind
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		})
	}
	for _, k := range []string{"stack.test", "backup.restore", "flow.run", "database.backup"} {
		wait(k)
	}
	add := func(kind, key string) Job {
		t.Helper()
		j, err := m.Enqueue(ctx, u, kind, key, kind, struct{}{})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	deploy, restore, flow := add("stack.test", "a"), add("backup.restore", "b"), add("flow.run", "c")
	runWorker(t, m)
	for range 3 {
		<-started
	}
	block(t, m, StopAgentJobs)
	met, err := m.StopRunning(ctx, u, StopAgentJobs)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]StoppedJob{}
	for _, s := range met {
		got[s.ID] = s
	}
	if len(met) != 2 || got[deploy.ID].Finishes || !got[restore.ID].Finishes || got[restore.ID].Fixed || got[restore.ID].Why == "" {
		t.Fatalf("met %+v", met)
	}
	waitJob(t, m, deploy.ID, "cancelled")
	if j, _ := m.Get(ctx, restore.ID); j.State != "running" || j.CancelRequested {
		t.Fatalf("the restore was not left to finish: %+v", j)
	}
	if j, _ := m.Get(ctx, flow.ID); j.State != "running" || j.CancelRequested {
		t.Fatalf("the other class was stopped too: %+v", j)
	}
	// Refused: by hand as an error that is not deferred, automatically as a
	// skipped occurrence.
	var stopped *StoppedError
	_, err = m.Enqueue(ctx, u, "stack.test", "d", "x", struct{}{})
	if !errors.As(err, &stopped) || stopped.Class != StopAgentJobs || stopped.Deferral() != "" {
		t.Fatalf("queued by hand: %v", err)
	}
	_, err = m.Enqueue(platform.WithChangeOrigin(ctx, platform.OriginAutomation), u, "stack.test", "d", "x", struct{}{})
	if !errors.As(err, &stopped) || stopped.Deferral() != "skip" {
		t.Fatalf("queued automatically: %v", err)
	}
	// Core's own upkeep is never refused.
	if _, err = m.Enqueue(ctx, u, "database.backup", "own", "x", struct{}{}); err != nil {
		t.Fatalf("Core's own backup: %v", err)
	}
	close(release)
	waitJob(t, m, restore.ID, "succeeded")
	waitJob(t, m, flow.ID, "succeeded")
	resume(t, m, StopAgentJobs)
	waitJob(t, m, add("stack.test", "e").ID, "succeeded")
}

// TestKillSwitchCancelsWaiting cancels what no worker has taken yet, also
// when the switch is pressed a second time.
func TestKillSwitchCancelsWaiting(t *testing.T) {
	m, u := fixture(t)
	ctx := context.Background()
	m.Handle("flow.run", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	j, err := m.Enqueue(ctx, u, "flow.run", "w", "Waiting", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	block(t, m, StopAutomations)
	if met, err := m.StopRunning(ctx, u, StopAutomations); err != nil || len(met) != 1 || met[0].Finishes {
		t.Fatalf("%+v %v", met, err)
	}
	if got, _ := m.Get(ctx, j.ID); got.State != "cancelled" {
		t.Fatalf("still %s", got.State)
	}
	if met, err := m.StopRunning(ctx, u, StopAutomations); err != nil || len(met) != 0 {
		t.Fatalf("pressed again: %+v %v", met, err)
	}
}
