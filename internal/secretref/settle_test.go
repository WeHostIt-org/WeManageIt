package secretref

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestQueue: one request at a time per key gets as far as the database, and
// nobody fills the queue alone.
func TestQueue(t *testing.T) {
	ctx := context.Background()
	q := queue{turns: map[string]*turn{}, people: map[string]int{}}
	first, err := q.enter(ctx, "a", "ann")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := q.enter(ctx, "b", "ann")
	if err != nil {
		t.Fatal(err)
	}
	through := make(chan func(), 3)
	for range 2 {
		go func() {
			leave, err := q.enter(ctx, "a", "ann")
			if err != nil {
				t.Error(err)
				leave = func() {}
			}
			through <- leave
		}()
	}
	for wait := time.Now(); ; time.Sleep(time.Millisecond) {
		q.mu.Lock()
		n := q.people["ann"]
		q.mu.Unlock()
		if n == maxCreates {
			break
		}
		if time.Since(wait) > 10*time.Second {
			t.Fatal("they do not wait")
		}
	}
	if len(through) != 0 {
		t.Fatal("two have the same turn")
	}
	if _, err = q.enter(ctx, "c", "ann"); !errors.Is(err, errTooMany) {
		t.Errorf("one person has more than %d: %v", maxCreates, err)
	}
	// Another person waits only as long as the request lives.
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err = q.enter(short, "a", "bob"); !errors.Is(err, errBusy) {
		t.Error(err)
	}
	first()
	first()
	(<-through)()
	(<-through)()
	elsewhere()
	if len(q.turns) != 0 || len(q.people) != 0 {
		t.Errorf("left behind: %v %v", q.turns, q.people)
	}
}
