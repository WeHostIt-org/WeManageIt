package jobs

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"wemanageit/internal/platform/shared"
)

// relay is a shared store that delivers in process, as the Valkey add-on
// would to every subscribed Core.
type relay struct{}

func (relay) Limit(context.Context, string, int, time.Duration) (bool, error) { return false, nil }
func (relay) Publish(_ context.Context, topic, message string) error {
	go shared.Deliver(topic, message)
	return nil
}

// With the Valkey add-on in use, a queued execution starts at once instead
// of at the dispatcher's next poll; without it, it waits for the poll.
func TestWakeThroughSharedStore(t *testing.T) {
	t.Cleanup(func() { shared.Set(nil) })
	m, actor := fixture(t)
	m.PollInterval = time.Hour
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	runWorker(t, m)
	// The dispatcher's first poll happens at start; let it pass.
	deadline := time.Now().Add(10 * time.Second)
	for m.beat.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the dispatcher did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	first := m.beat.Load()
	shared.Set(relay{})
	j := enqueue(t, m, actor, "woken")
	waitJob(t, m, j.ID, "succeeded")
	// The poll that started it keeps looking for more work; an execution
	// queued before it ends would start without being woken.
	for m.beat.Load() == first {
		if time.Now().After(deadline) {
			t.Fatal("the dispatcher did not finish the woken poll")
		}
		time.Sleep(10 * time.Millisecond)
	}

	shared.Set(nil)
	j = enqueue(t, m, actor, "unwoken")
	time.Sleep(500 * time.Millisecond)
	if got, _ := m.Get(context.Background(), j.ID); got.State != "pending" {
		t.Fatalf("without Valkey the execution did not wait for the poll: %s", got.State)
	}
}
