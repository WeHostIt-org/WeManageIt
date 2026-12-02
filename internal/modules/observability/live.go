package observability

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/live"
)

// Live updates (docs/LIVE-UPDATES.md). Every API write publishes its own
// path once served; this publishes what background work changes: rule
// states, data source health, scrape targets, token use, expiry and
// storage migrations. Pages subscribe to api:/observe/<area>.

// liveThrottle is how often one path may publish from background work,
// unless the throttler sets its own window. A change inside the window is
// published when it ends, so none is lost.
const liveThrottle = 5 * time.Second

type liveThrottler struct {
	mu     sync.Mutex
	next   map[string]time.Time
	queued map[string]bool
	// every replaces liveThrottle when set (tests).
	every time.Duration
	// pending counts the trailing publishes still waiting on a timer.
	pending sync.WaitGroup
}

// window is the throttle window; t.mu must be held.
func (t *liveThrottler) window() time.Duration {
	if t.every > 0 {
		return t.every
	}
	return liveThrottle
}

// publish tells open views that paths changed. q may be a transaction, so
// nothing is published for a change that rolls back.
func publish(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, paths ...string) error {
	for _, p := range paths {
		if err := live.Publish(ctx, q, p); err != nil {
			return err
		}
	}
	return nil
}

// publishNow publishes paths after a background change has committed.
func (m *Module) publishNow(paths ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := publish(ctx, m.DB, paths...); err != nil {
		slog.ErrorContext(ctx, "Observe: could not publish a live update", "paths", paths, "error", err)
	}
}

// publishSoon publishes path at most once per liveThrottle, for background
// work that changes the same thing often (evaluations, scrapes).
func (m *Module) publishSoon(path string) {
	t := &m.live
	t.mu.Lock()
	if t.next == nil {
		t.next, t.queued = map[string]time.Time{}, map[string]bool{}
	}
	if t.queued[path] {
		t.mu.Unlock()
		return
	}
	now := time.Now()
	if wait := t.next[path].Sub(now); wait > 0 {
		t.queued[path] = true
		t.pending.Add(1)
		t.mu.Unlock()
		time.AfterFunc(wait, func() {
			defer t.pending.Done()
			t.mu.Lock()
			delete(t.queued, path)
			t.next[path] = time.Now().Add(t.window())
			t.mu.Unlock()
			m.publishNow(path)
			t.sent(path)
		})
		return
	}
	if len(t.next) > 4096 {
		for p, at := range t.next {
			if at.Before(now) {
				delete(t.next, p)
			}
		}
	}
	t.next[path] = now.Add(t.window())
	t.mu.Unlock()
	m.publishNow(path)
	t.sent(path)
}

// sent starts path's window again once a publish has finished, so a slow
// database does not use the window up.
func (t *liveThrottler) sent(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if at := time.Now().Add(t.window()); at.After(t.next[path]) {
		t.next[path] = at
	}
}
