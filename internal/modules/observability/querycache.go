package observability

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
)

// Query results are shared for a moment (docs/OBSERVABILITY.md, "Live
// data"). Identical queries running at the same time share one read, and a
// finished result is reused for a short window: one fifth of the shorter of
// the query's step and the viewer's refresh interval, between 1 and 15
// seconds. A 5 s refresh therefore reuses results for at most 1 s, so a
// cached result is never older than the refresh interval. Identical means
// the same data source, query text after variables, step, time range
// (rounded to the window), ad hoc filters and scope: viewers who may read
// different servers never share a result.

const (
	cacheMinWindow = time.Second
	cacheMaxWindow = 15 * time.Second
	// cacheMaxEntries bounds the cache; past it, expired entries go, and
	// then everything.
	cacheMaxEntries = 1024
	// cacheMaxValues skips caching results larger than this many values.
	cacheMaxValues = 200_000
)

type cacheEntry struct {
	res     RefResult
	expires time.Time
}

type flight struct {
	done chan struct{}
	res  RefResult
}

type queryCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
	calls   map[string]*flight
	now     func() time.Time

	hits, shared, misses atomic.Int64
}

func newQueryCache() *queryCache {
	return &queryCache{entries: map[string]cacheEntry{}, calls: map[string]*flight{}, now: time.Now}
}

// cacheWindow is how long a result may be reused, and the grain the time
// range is rounded to: a fifth of the shorter of step and refresh, 1 to 15
// seconds. refresh 0 means the viewer does not refresh.
func cacheWindow(step, refresh time.Duration) time.Duration {
	w := step
	if refresh > 0 && refresh < w {
		w = refresh
	}
	w /= 5
	return max(cacheMinWindow, min(cacheMaxWindow, w)).Truncate(time.Second)
}

// cacheKeyInput is what makes two queries identical.
type cacheKeyInput struct {
	UID       string                `json:"u"`
	Raw       json.RawMessage       `json:"q"`
	Points    int                   `json:"p"`
	Interval  int64                 `json:"i"`
	From      int64                 `json:"f"`
	To        int64                 `json:"t"`
	Scope     promql.Scope          `json:"s"`
	LogScope  promql.Scope          `json:"l"`
	AdHoc     []sources.AdHocFilter `json:"a,omitempty"`
	Dashboard string                `json:"d,omitempty"`
	// Viewer is set for sources that answer per person (inventory,
	// annotations, profiles).
	Viewer string `json:"v,omitempty"`
}

// normalScope sorts a scope's lists so equal scopes give equal keys.
func normalScope(s promql.Scope) promql.Scope {
	s.Environments = slices.Sorted(slices.Values(s.Environments))
	if s.Tenants != nil {
		s.Tenants = slices.Sorted(slices.Values(s.Tenants))
	}
	return s
}

func (k cacheKeyInput) key(window time.Duration) string {
	w := window.Milliseconds()
	if w > 0 {
		k.From -= k.From % w
		k.To -= k.To % w
	}
	k.Scope, k.LogScope = normalScope(k.Scope), normalScope(k.LogScope)
	b, _ := json.Marshal(k)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// do returns the cached result for key, waits for an identical query that
// is running, or runs fn and keeps its result for window when it
// succeeded. bypass skips the cache but still shares a running read.
func (c *queryCache) do(key string, window time.Duration, bypass bool, fn func() RefResult) RefResult {
	c.mu.Lock()
	now := c.now()
	if e, ok := c.entries[key]; ok && !bypass {
		if now.Before(e.expires) {
			c.mu.Unlock()
			c.hits.Add(1)
			return e.res
		}
		delete(c.entries, key)
	}
	if f, ok := c.calls[key]; ok {
		c.mu.Unlock()
		<-f.done
		if f.res.Status == 200 && f.res.Error == "" {
			c.shared.Add(1)
			return f.res
		}
		// The other read failed, perhaps because its viewer left: run this
		// one on its own.
		c.misses.Add(1)
		return fn()
	}
	f := &flight{done: make(chan struct{})}
	c.calls[key] = f
	c.mu.Unlock()
	c.misses.Add(1)
	defer func() {
		c.mu.Lock()
		delete(c.calls, key)
		if f.res.Status == 200 && f.res.Error == "" && window > 0 && values(f.res) <= cacheMaxValues {
			if len(c.entries) >= cacheMaxEntries {
				for k, e := range c.entries {
					if !now.Before(e.expires) {
						delete(c.entries, k)
					}
				}
				if len(c.entries) >= cacheMaxEntries {
					clear(c.entries)
				}
			}
			c.entries[key] = cacheEntry{res: f.res, expires: c.now().Add(window)}
		}
		c.mu.Unlock()
		close(f.done)
	}()
	f.res = fn()
	return f.res
}

func values(r RefResult) int {
	n := 0
	for _, f := range r.Frames {
		n += f.Len() * len(f.Fields)
	}
	return n
}

// CacheStats are the cache's counters since start.
type CacheStats struct {
	Hits    int64 `json:"hits"`
	Shared  int64 `json:"shared"`
	Misses  int64 `json:"misses"`
	Entries int   `json:"entries"`
}

func (c *queryCache) stats() CacheStats {
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	return CacheStats{Hits: c.hits.Load(), Shared: c.shared.Load(), Misses: c.misses.Load(), Entries: n}
}
