package statecache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// server is a fake Server: what it reports, how long it takes and how
// often it was asked. A load answers with the state and delay set when it
// started, but fails as soon as the Server does, even mid-way: a slow
// Server that goes offline fails the read it was answering.
type server struct {
	mu      sync.Mutex
	state   string
	delay   time.Duration
	fail    error
	changed chan struct{}
	loads   atomic.Int32
}

func (s *server) load(ctx context.Context, _ string) ([]byte, error) {
	s.loads.Add(1)
	s.mu.Lock()
	state, fail := s.state, s.fail
	deadline := time.Now().Add(s.delay)
	s.mu.Unlock()
	for fail == nil && time.Now().Before(deadline) {
		s.mu.Lock()
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-time.After(time.Until(deadline)):
		case <-changed:
			s.mu.Lock()
			fail = s.fail
			s.mu.Unlock()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if fail != nil {
		return nil, fail
	}
	return []byte(state), nil
}

func (s *server) set(state string, delay time.Duration, fail error) {
	s.mu.Lock()
	s.state, s.delay, s.fail = state, delay, fail
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
	s.mu.Unlock()
}

type signals struct {
	mu   sync.Mutex
	seen []string
}

func (g *signals) changed(server, kind string) {
	g.mu.Lock()
	g.seen = append(g.seen, kind+":"+server)
	g.mu.Unlock()
}

func (g *signals) count() int { g.mu.Lock(); defer g.mu.Unlock(); return len(g.seen) }

func newCache(b Backend, s *server, g *signals) *Cache {
	c := &Cache{Backend: b, Prefix: "wmi:test:", Fresh: 200 * time.Millisecond, Wait: 500 * time.Millisecond, Every: 100 * time.Millisecond, Pause: 200 * time.Millisecond,
		Seal: func(v string) string { return "sealed:" + v }, Open: func(v string) (string, error) {
			if !strings.HasPrefix(v, "sealed:") {
				return "", errors.New("not sealed")
			}
			return strings.TrimPrefix(v, "sealed:"), nil
		}}
	if g != nil {
		c.Changed = g.changed
	}
	c.Register("containers", Kind{Load: s.load, Normalize: func(b []byte) []byte { return []byte(strings.Split(string(b), "|")[0]) }})
	return c
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func valkeyBackend(t *testing.T) (*valkeytest.Server, Valkey) {
	srv := valkeytest.Start(t, "secret")
	pool := valkey.NewPool(valkey.Options{Address: srv.Addr, Password: "secret", Timeout: 500 * time.Millisecond}, 2)
	t.Cleanup(func() { pool.Close() })
	return srv, Valkey{Client: pool}
}

// TestMissThenHit: a first read waits for the Server; the next is answered
// from Valkey without asking it, sealed there, with its age.
func TestMissThenHit(t *testing.T) {
	srv, b := valkeyBackend(t)
	s := &server{state: "a"}
	g := &signals{}
	c := newCache(b, s, g)
	ctx := context.Background()
	r, err := c.Get(ctx, "srv1", "containers")
	if err != nil || string(r.Data) != "a" || r.Source != "live" {
		t.Fatalf("miss: %+v %v", r, err)
	}
	r, err = c.Get(ctx, "srv1", "containers")
	if err != nil || string(r.Data) != "a" || r.Source != "cache" || s.loads.Load() != 1 {
		t.Fatalf("hit: %+v %v loads=%d", r, err, s.loads.Load())
	}
	if r.Age() < 0 || r.Age() > time.Second {
		t.Fatalf("age %s", r.Age())
	}
	raw, _, _ := b.Get(ctx, "wmi:test:state:v1:containers:srv1")
	if strings.Contains(raw, `"data":"a"`) || !strings.Contains(raw, "sealed:a") {
		t.Fatalf("stored value is not sealed: %s", raw)
	}
	if srv.Count("SET") == 0 || g.count() != 1 {
		t.Fatalf("SET %d, signals %d", srv.Count("SET"), g.count())
	}
}

// TestBackgroundRefresh: an old entry is answered at once and refreshed
// behind it; a change is signalled, a change of only volatile values is not.
func TestBackgroundRefresh(t *testing.T) {
	_, b := valkeyBackend(t)
	s := &server{state: "a|up 1 minute"}
	g := &signals{}
	c := newCache(b, s, g)
	ctx := context.Background()
	c.Get(ctx, "srv1", "containers")
	time.Sleep(250 * time.Millisecond)
	s.set("a|up 2 minutes", 0, nil)
	r, _ := c.Get(ctx, "srv1", "containers")
	if string(r.Data) != "a|up 1 minute" || r.Source != "cache" {
		t.Fatalf("old entry: %+v", r)
	}
	eventually(t, "the refresh", func() bool { r, _ := c.Get(ctx, "srv1", "containers"); return string(r.Data) == "a|up 2 minutes" })
	if g.count() != 1 {
		t.Fatalf("a volatile change was signalled: %v", g.seen)
	}
	time.Sleep(250 * time.Millisecond)
	s.set("b|up 2 minutes", 0, nil)
	c.Get(ctx, "srv1", "containers")
	eventually(t, "the change signal", func() bool { return g.count() == 2 })
}

// TestSlowServer: once something is known, a slow or failing Server never
// holds a read up; its last known state comes back with the error.
func TestSlowServer(t *testing.T) {
	_, b := valkeyBackend(t)
	s := &server{state: "a"}
	c := newCache(b, s, nil)
	ctx := context.Background()
	c.Get(ctx, "srv1", "containers")
	time.Sleep(250 * time.Millisecond)
	s.set("b", 3*time.Second, nil)
	start := time.Now()
	r, err := c.Get(ctx, "srv1", "containers")
	if err != nil || string(r.Data) != "a" || time.Since(start) > 200*time.Millisecond {
		t.Fatalf("slow server held the read: %s %+v %v", time.Since(start), r, err)
	}
	// Offline: the refresh fails and the error is kept with the old state.
	// The slow load the read started is under way, and fails too.
	eventually(t, "the slow load to start", func() bool { return s.loads.Load() == 2 })
	s.set("b", 0, errors.New("Server is offline or revoked"))
	c.Invalidate(ctx, "other") // unrelated
	c.Refresh("srv1")
	eventually(t, "the error", func() bool {
		r, _ := c.Get(ctx, "srv1", "containers")
		return r.Error == "Server is offline or revoked" && string(r.Data) == "a"
	})
	// A first read of a Server that does not answer gives up after Wait.
	s.set("x", 3*time.Second, nil)
	start = time.Now()
	if _, err := c.Get(ctx, "srv2", "containers"); !errors.Is(err, ErrPending) || time.Since(start) > time.Second {
		t.Fatalf("first read of a slow server: %v after %s", err, time.Since(start))
	}
}

// TestInvalidate: after a change through Core the next read waits for the
// Server instead of showing the state from before, even when a load that
// started before the change finishes later.
func TestInvalidate(t *testing.T) {
	_, b := valkeyBackend(t)
	s := &server{state: "before"}
	c := newCache(b, s, nil)
	ctx := context.Background()
	c.Get(ctx, "srv1", "containers")
	// A load from before the change, still running.
	s.set("before", 300*time.Millisecond, nil)
	c.Refresh("srv1", "containers")
	time.Sleep(50 * time.Millisecond)
	s.set("after", 0, nil)
	c.Invalidate(ctx, "srv1", "containers")
	r, err := c.Get(ctx, "srv1", "containers")
	if err != nil || string(r.Data) != "after" {
		t.Fatalf("read after the change: %+v %v", r, err)
	}
	time.Sleep(400 * time.Millisecond)
	if r, _ := c.Get(ctx, "srv1", "containers"); string(r.Data) != "after" {
		t.Fatalf("the earlier load overwrote the change: %q", r.Data)
	}
}

// TestValkeyDown: without Valkey at start reads go live; when it goes away
// while running they go live too, and use it again once it is back.
func TestValkeyDown(t *testing.T) {
	m := &Memory{}
	m.SetFail(errors.New("connection refused"))
	s := &server{state: "a"}
	c := newCache(m, s, nil)
	ctx := context.Background()
	for range 3 {
		r, err := c.Get(ctx, "srv1", "containers")
		if err != nil || string(r.Data) != "a" || r.Source != "direct" {
			t.Fatalf("down at start: %+v %v", r, err)
		}
	}
	m.SetFail(nil)
	time.Sleep(250 * time.Millisecond)
	c.Get(ctx, "srv1", "containers")
	r, _ := c.Get(ctx, "srv1", "containers")
	if r.Source != "cache" {
		t.Fatalf("back: %+v", r)
	}
	m.SetFail(errors.New("connection reset"))
	r, err := c.Get(ctx, "srv1", "containers")
	if err != nil || string(r.Data) != "a" || r.Source != "direct" {
		t.Fatalf("down while running: %+v %v", r, err)
	}
	// With a real server that stops.
	srv, b := valkeyBackend(t)
	c = newCache(b, s, nil)
	c.Get(ctx, "srv1", "containers")
	srv.Close()
	start := time.Now()
	r, err = c.Get(ctx, "srv1", "containers")
	if err != nil || string(r.Data) != "a" || time.Since(start) > 2*time.Second {
		t.Fatalf("after Valkey stopped: %+v %v %s", r, err, time.Since(start))
	}
}

// TestRunRefreshesLookedAt: state someone looks at is refreshed on the
// interval; with two Cores, one refreshes it per interval.
func TestRunRefreshesLookedAt(t *testing.T) {
	_, b := valkeyBackend(t)
	s := &server{state: "a"}
	c1, c2 := newCache(b, s, nil), newCache(b, s, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c1.Get(ctx, "srv1", "containers")
	c2.Get(ctx, "srv1", "containers")
	before := s.loads.Load()
	go c1.Run(ctx)
	go c2.Run(ctx)
	time.Sleep(time.Second)
	n := s.loads.Load() - before
	// About ten intervals of 100 ms: one Core refreshes each. A busy
	// machine does fewer.
	if n < 1 || n > 16 {
		t.Fatalf("%d refreshes in a second", n)
	}
	s.set("b", 0, nil)
	eventually(t, "the refreshed state", func() bool { r, _ := c1.Get(ctx, "srv1", "containers"); return string(r.Data) == "b" })
}

// TestPut stores a check-in's state, but never over newer state.
func TestPut(t *testing.T) {
	_, b := valkeyBackend(t)
	s := &server{state: "live"}
	g := &signals{}
	c := newCache(b, s, g)
	ctx := context.Background()
	c.Put(ctx, "srv1", "containers", []byte("checkin"), time.Now())
	if r, _ := c.Get(ctx, "srv1", "containers"); string(r.Data) != "checkin" || s.loads.Load() != 0 {
		t.Fatalf("put: %q", r.Data)
	}
	c.Put(ctx, "srv1", "containers", []byte("older"), time.Now().Add(-time.Hour))
	if r, _ := c.Get(ctx, "srv1", "containers"); string(r.Data) != "checkin" {
		t.Fatalf("an older check-in replaced newer state: %q", r.Data)
	}
	if g.count() != 1 {
		t.Fatalf("signals: %v", g.seen)
	}
}

func TestConcurrentMissesLoadOnce(t *testing.T) {
	_, b := valkeyBackend(t)
	s := &server{state: "a", delay: 100 * time.Millisecond}
	c := newCache(b, s, nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := c.Get(context.Background(), "srv1", "containers"); err != nil || string(r.Data) != "a" {
				panic(fmt.Sprint(i, r, err))
			}
		}()
	}
	wg.Wait()
	if s.loads.Load() != 1 {
		t.Fatalf("%d loads for 20 concurrent first reads", s.loads.Load())
	}
}

// countingHandler counts warnings, to check a full Valkey is logged once
// per interval rather than on every refused write.
type countingHandler struct {
	mu    sync.Mutex
	warns []string
}

func (h *countingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *countingHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		h.mu.Lock()
		h.warns = append(h.warns, r.Message)
		h.mu.Unlock()
	}
	return nil
}
func (h *countingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *countingHandler) WithGroup(string) slog.Handler      { return h }
func (h *countingHandler) count() int                         { h.mu.Lock(); defer h.mu.Unlock(); return len(h.warns) }

// TestValkeyFull: Core's Valkey runs with noeviction, so at its memory
// limit it refuses writes (OOM) rather than evict sign-in rate limits. A
// refused write is a miss: reads go live, Valkey stays in use for
// everything else (it is not treated as down), no change signal fires on
// every refresh, and it is logged once per interval.
func TestValkeyFull(t *testing.T) {
	if !Full(valkey.Error("OOM command not allowed when used memory > 'maxmemory'.")) || Full(errors.New("connection refused")) || Full(nil) {
		t.Fatal("Full does not recognise Valkey's OOM answer")
	}
	// The cache logs to its own handler, so warnings from other tests'
	// caches still refreshing in the background are not counted, and the
	// interval runs on a clock the test moves, not on how fast it runs.
	logs := &countingHandler{}
	var clock atomic.Int64
	start := time.Now()

	m := &Memory{}
	s := &server{state: "a"}
	g := &signals{}
	c := newCache(m, s, g)
	c.Log = slog.New(logs)
	c.Now = func() time.Time { return start.Add(time.Duration(clock.Load())) }
	c.FullLog = time.Minute
	ctx := context.Background()
	// Something cached before Valkey filled up stays readable.
	c.Get(ctx, "srv0", "containers")
	m.SetFull(true)
	signalsBefore := g.count()
	for i := range 5 {
		r, err := c.Get(ctx, "srv1", "containers")
		if err != nil || string(r.Data) != "a" || r.Source != "live" {
			t.Fatalf("read %d while full: %+v %v", i, r, err)
		}
	}
	if n := s.loads.Load(); n < 6 {
		t.Fatalf("reads while full were not live: %d loads", n)
	}
	if !c.usable() {
		t.Fatal("a full Valkey was treated as down")
	}
	if r, err := c.Get(ctx, "srv0", "containers"); err != nil || r.Source != "cache" {
		t.Fatalf("entry from before it filled: %+v %v", r, err)
	}
	if logs.count() != 1 {
		t.Fatalf("full Valkey logged %d times, want once per interval: %v", logs.count(), logs.warns)
	}
	if g.count() != signalsBefore {
		t.Fatalf("refused writes sent change signals: %v", g.seen)
	}
	// The refresh lock is a write too: refused, the refresh still runs.
	runCtx, stop := context.WithCancel(ctx)
	go c.Run(runCtx)
	loads := s.loads.Load()
	eventually(t, "a refresh without the lock", func() bool { return s.loads.Load() > loads })
	stop()
	if logs.count() != 1 {
		t.Fatalf("within the interval: logged %d times, want once: %v", logs.count(), logs.warns)
	}
	clock.Add(int64(time.Minute))
	c.Get(ctx, "srv1", "containers")
	if logs.count() != 2 {
		t.Fatalf("after the interval: logged %d times, want 2", logs.count())
	}
	// Room again: entries are kept and read from the cache.
	m.SetFull(false)
	c.Get(ctx, "srv1", "containers")
	if r, err := c.Get(ctx, "srv1", "containers"); err != nil || r.Source != "cache" {
		t.Fatalf("after room again: %+v %v", r, err)
	}
}
