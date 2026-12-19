package search

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/platform/shared"
)

type tailStore struct{}

func (tailStore) Limit(context.Context, string, int, time.Duration) (bool, error) { return false, nil }
func (tailStore) Publish(context.Context, string, string) error                   { return nil }

// TestTailReadsAtMostOnceASecond: a storm of wakes makes a tail read at
// most once a second, and the poll interval follows whether a shared store
// is in use at each wait.
func TestTailReadsAtMostOnceASecond(t *testing.T) {
	ctx := context.Background()
	wake := make(chan struct{}, 1)
	var last time.Time
	start := time.Now()
	reads := 0
	for range 3 {
		wake <- struct{}{}
		if !tailWait(ctx, wake, &last) {
			t.Fatal("ended")
		}
		reads++
	}
	if took := time.Since(start); took < 2*tailGap-50*time.Millisecond {
		t.Fatalf("%d reads in %v: woken faster than once a second", reads, took)
	}

	// Without a store the tail polls every second; with one, every
	// tailPoll. The store is checked again before each wait.
	shared.Set(nil)
	t.Cleanup(func() { shared.Set(nil) })
	last = time.Time{}
	start = time.Now()
	tailWait(ctx, make(chan struct{}), &last)
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("polled after %v without a store", took)
	}
	shared.Set(tailStore{})
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if tailWait(c, make(chan struct{}), &last) {
		t.Fatal("polled every second although a store wakes the tail")
	}
}
