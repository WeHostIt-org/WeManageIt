package perfcache

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"wemanageit/internal/platform/valkey"
)

// budget keeps cached answers and live state within their share of a
// Valkey that does not evict. With maxmemory-policy noeviction, Valkey
// refuses every write once it is full, including rate limit counters and
// batched writes; Core therefore stops writing what it can do without
// (cache entries) well before that. A Valkey that evicts (any other
// policy, such as allkeys-lru on a separate cache instance) needs no
// budget: every cache key has an expiry and may go.
type budget struct {
	mu       sync.Mutex
	checked  time.Time
	used     int64
	limit    int64
	policy   string
	over     bool
	refusals atomic.Int64
}

// budgetEvery is how often Core reads INFO memory for the budget.
const budgetEvery = 10 * time.Second

// Memory is what INFO memory says about the cache's Valkey.
type Memory struct {
	Used   int64  `json:"used"`
	Limit  int64  `json:"limit"`
	Policy string `json:"policy"`
	// Over reports that the cache is at its share: Core writes no cache
	// entries until it is below it again.
	Over bool `json:"over"`
}

// room reports whether a cache entry may be written now.
func (l *Layer) room(ctx context.Context) bool {
	b := &l.budget
	b.mu.Lock()
	stale := time.Since(b.checked) > budgetEvery
	if stale {
		b.checked = time.Now()
	}
	b.mu.Unlock()
	if stale {
		l.readMemory(ctx)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.over {
		b.refusals.Add(1)
	}
	return !b.over
}

func (l *Layer) readMemory(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	v, err := l.Cache.Do(ctx, "INFO", "memory")
	if err != nil {
		l.failed(context.Background(), err)
		return
	}
	raw, _ := v.(string)
	info := valkey.Info(raw)
	used, _ := strconv.ParseInt(info["used_memory"], 10, 64)
	limit, _ := strconv.ParseInt(info["maxmemory"], 10, 64)
	policy := info["maxmemory_policy"]
	share := int64(l.settings().CacheMemoryPercent)
	b := &l.budget
	b.mu.Lock()
	b.used, b.limit, b.policy = used, limit, policy
	// Without a limit Valkey takes what the host gives it; with eviction it
	// makes room itself.
	b.over = limit > 0 && (policy == "" || policy == "noeviction") && used*100 > limit*share
	b.mu.Unlock()
}

// MemoryNow reads the cache Valkey's memory now (for the settings page).
func (l *Layer) MemoryNow(ctx context.Context) (Memory, bool) {
	if l == nil || !l.usable() {
		return Memory{}, false
	}
	l.readMemory(ctx)
	b := &l.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	return Memory{Used: b.used, Limit: b.limit, Policy: b.policy, Over: b.over}, b.policy != "" || b.limit > 0 || b.used > 0
}

// counters are what the layer did since Core started, for the settings
// page and the tests.
type counters struct {
	mu                           sync.Mutex
	hits, misses                 map[Kind]int64
	bypasses, errors, refused    atomic.Int64
	rejected                     atomic.Int64
	seenBuffered, seenDirect     atomic.Int64
	seenFlushed                  atomic.Int64
	sampleBuffered, sampleDirect atomic.Int64
	sampleFlushed                atomic.Int64
	seenFailed, sampleDropped    atomic.Int64
	liveHits, liveMisses         atomic.Int64
	bumps                        atomic.Int64
	limited, duplicates          atomic.Int64
}

func (c *counters) hit(k Kind) {
	c.mu.Lock()
	if c.hits == nil {
		c.hits = map[Kind]int64{}
	}
	c.hits[k]++
	c.mu.Unlock()
}

func (c *counters) miss(k Kind) {
	c.mu.Lock()
	if c.misses == nil {
		c.misses = map[Kind]int64{}
	}
	c.misses[k]++
	c.mu.Unlock()
}

// KindStats are one kind's cache hits and misses.
type KindStats struct {
	Kind   Kind  `json:"kind"`
	Hits   int64 `json:"hits"`
	Misses int64 `json:"misses"`
}

// Stats are the layer's counters since this Core started.
type Stats struct {
	Kinds []KindStats `json:"kinds"`
	// Bypasses are reads an explicit refresh sent past the cache.
	Bypasses int64 `json:"bypasses"`
	// Errors are failed Valkey commands; each one makes Core skip Valkey
	// for a few seconds. A command cut short because the page that asked
	// was closed is not one.
	Errors int64 `json:"errors"`
	// Refused are writes Valkey refused at its memory limit.
	Refused int64 `json:"refused"`
	// Rejected are values that did not open for their key (moved, forged
	// or sealed with another master key) and were ignored.
	Rejected int64 `json:"rejected"`
	// BudgetSkips are cache writes Core left out at the cache's memory
	// share.
	BudgetSkips    int64 `json:"budgetSkips"`
	SeenBuffered   int64 `json:"seenBuffered"`
	SeenDirect     int64 `json:"seenDirect"`
	SeenFlushed    int64 `json:"seenFlushed"`
	SampleBuffered int64 `json:"sampleBuffered"`
	SampleDirect   int64 `json:"sampleDirect"`
	SampleFlushed  int64 `json:"sampleFlushed"`
	// SeenFailed are tenants' last-seen writes that failed (offered again
	// at the next flush); SampleDropped are samples PostgreSQL refused even
	// one by one, which were dropped.
	SeenFailed    int64 `json:"seenFailed"`
	SampleDropped int64 `json:"sampleDropped"`
	LiveHits      int64 `json:"liveHits"`
	LiveMisses    int64 `json:"liveMisses"`
	// LastError is the kind of the last Valkey failure, if any (timeout,
	// connection refused, connection lost, authentication, tls or other),
	// never its address or text.
	LastError string `json:"lastError"`
	// Down reports that Core is skipping Valkey after a failure.
	Down bool `json:"down"`
	// Bumps are generations replaced after changes; PendingBumps reports
	// replacements not written yet (computed results are not served
	// meanwhile).
	Bumps        int64 `json:"bumps"`
	PendingBumps bool  `json:"pendingBumps"`
	// Limited are requests refused by a shared rate limit; Duplicates are
	// repeated deliveries answered without processing them again.
	Limited    int64 `json:"limited"`
	Duplicates int64 `json:"duplicates"`
}

// Stats returns the counters.
func (l *Layer) Stats() Stats {
	if l == nil {
		return Stats{Kinds: []KindStats{}}
	}
	c := &l.stats
	out := Stats{Kinds: []KindStats{}, Bypasses: c.bypasses.Load(), Errors: c.errors.Load(), Refused: c.refused.Load(), Rejected: c.rejected.Load(),
		BudgetSkips: l.budget.refusals.Load(), SeenBuffered: c.seenBuffered.Load(), SeenDirect: c.seenDirect.Load(), SeenFlushed: c.seenFlushed.Load(),
		SampleBuffered: c.sampleBuffered.Load(), SampleDirect: c.sampleDirect.Load(), SampleFlushed: c.sampleFlushed.Load(), SeenFailed: c.seenFailed.Load(), SampleDropped: c.sampleDropped.Load(),
		LiveHits: c.liveHits.Load(), LiveMisses: c.liveMisses.Load(), Bumps: c.bumps.Load(), PendingBumps: l.bumps.pending(), Limited: c.limited.Load(), Duplicates: c.duplicates.Load(), Down: time.Now().UnixNano() < l.down.Load()}
	out.LastError, _ = l.lastError.Load().(string)
	c.mu.Lock()
	for _, k := range Kinds {
		out.Kinds = append(out.Kinds, KindStats{Kind: k, Hits: c.hits[k], Misses: c.misses[k]})
	}
	c.mu.Unlock()
	return out
}
