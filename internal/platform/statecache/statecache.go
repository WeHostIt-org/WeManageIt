// Package statecache keeps the last known state of each Server (its
// containers, images, volumes, networks and host facts, as the engine
// reports them) in Valkey, so pages answer at once instead of waiting on
// every Server they show (docs/CACHE.md).
//
// Reads are answered from the cache and refreshed in the background: when
// an entry is older than Fresh, on an interval while someone looks at it,
// when an asynchronous agent checks in, and right after a change made
// through Core (Invalidate). A Server that is slow or offline never holds
// a page up once something is known about it: the last known state comes
// back with its age and the last refresh error. Only a first read, with
// nothing cached, waits for the Server, and then at most Wait.
//
// Entries hold raw engine state, never a response rendered for one person:
// handlers still check permissions on every request, exactly as on live
// data. Values are sealed with Core's vault before they leave Core, keys
// are versioned (Version) so a Core of another version never reads an
// entry of another shape, and every key has a TTL.
//
// When Valkey cannot be reached, reads go live (as before the cache) and
// the cache tries Valkey again after a short pause; Core never stops
// because of it once started.
package statecache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform/timing"
)

// Version is part of every key: raise it when an entry's shape changes.
const Version = "v1"

// Backend stores entries: Valkey in Core, Memory in tests.
type Backend interface {
	Get(ctx context.Context, key string) (string, bool, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	// SetNX sets key only when it does not exist, and reports whether it did.
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	Del(ctx context.Context, keys ...string) error
}

// Loader reads one kind of state from a Server, live.
type Loader func(ctx context.Context, server string) ([]byte, error)

// Kind is one kind of state.
type Kind struct {
	Load Loader
	// Normalize, when set, returns the state without values that change
	// all the time (such as "Up 5 minutes"), for deciding whether it
	// changed; the stored state keeps them.
	Normalize func([]byte) []byte
}

// ErrPending is returned when nothing is known about a Server yet and it
// did not answer within Wait; the read goes on in the background.
var ErrPending = errors.New("statecache: the server has not answered yet")

// Result is one read.
type Result struct {
	Data []byte
	// At is when the state was read from the Server.
	At time.Time
	// Source is cache (answered from the cache), live (read from the
	// Server for this request) or direct (Valkey unavailable: read live).
	Source string
	// Error is the last refresh's error when it failed after At.
	Error string
}

// Age is how old the state is.
func (r Result) Age() time.Duration { return time.Since(r.At) }

// Headers tell the client how old a response's state is.
func (r Result) Headers(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-WMI-State-Source", r.Source)
	if !r.At.IsZero() {
		h.Set("X-WMI-State-At", r.At.UTC().Format(time.RFC3339Nano))
		h.Set("X-WMI-State-Age", strconv.FormatInt(max(int64(0), int64(r.Age()/time.Second)), 10))
	}
	if r.Error != "" {
		h.Set("X-WMI-State-Error", headerSafe(r.Error))
	}
}

func headerSafe(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c < 0x20 || c == 0x7f {
			b[i] = ' '
		}
	}
	if len(b) > 300 {
		b = b[:300]
	}
	return string(b)
}

// entry is what is stored, as JSON.
type entry struct {
	At    int64  `json:"at"` // Unix milliseconds
	Hash  string `json:"hash"`
	Data  string `json:"data"` // sealed
	Error string `json:"err,omitempty"`
}

// Cache is the state cache. Set the fields before use; the zero values of
// the durations take the defaults.
type Cache struct {
	Backend Backend
	// Prefix starts every key, such as wmi:<schema>:.
	Prefix string
	// Seal and Open protect values in the store (Core's vault).
	Seal func(string) string
	Open func(string) (string, error)
	// Changed is called when a refresh finds a Server's state of a kind
	// different from before (the change signal).
	Changed func(server, kind string)
	// Fresh: an entry older than this is refreshed in the background
	// when read (5 s). Every: how often state someone looks at is
	// refreshed (15 s). Hot: how long after the last read it counts as
	// looked at (5 min). Keep: the entries' TTL (24 h). Wait: how long a
	// first read waits (10 s). Limit: how long one load may take (60 s).
	// Pause: how long Valkey is left alone after it failed (5 s).
	// FullLog: how often a full Valkey is logged (1 min).
	Fresh, Every, Hot, Keep, Wait, Limit, Pause, FullLog time.Duration
	// Log receives the cache's warnings (slog.Default when nil). Now is
	// the clock the FullLog interval is measured on (time.Now when nil).
	Log *slog.Logger
	Now func() time.Time

	mu      sync.Mutex
	kinds   map[string]Kind
	flights map[string]*flight
	gen     map[string]uint64
	hot     map[string]*hotKey
	down    time.Time
	warned  bool
	// fullLogged is when a refused write was last logged, fullSince how
	// many were refused since.
	fullLogged time.Time
	fullSince  int
}

type flight struct {
	done chan struct{}
	res  Result
	err  error
}

type hotKey struct {
	server, kind string
	read         time.Time
	refreshed    time.Time
}

func (c *Cache) dur(v, d time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return d
}

func (c *Cache) logger() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

func (c *Cache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Register adds a kind of state.
func (c *Cache) Register(name string, k Kind) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.kinds == nil {
		c.kinds = map[string]Kind{}
	}
	c.kinds[name] = k
}

// Kinds lists the registered kinds.
func (c *Cache) Kinds() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.kinds))
	for k := range c.kinds {
		out = append(out, k)
	}
	return out
}

// Key is where a Server's state of a kind is kept.
func (c *Cache) Key(server, kind string) string {
	return c.Prefix + "state:" + Version + ":" + kind + ":" + server
}

func (c *Cache) lockKey(server, kind string) string {
	return c.Prefix + "state:" + Version + ":lock:" + kind + ":" + server
}

// usable reports whether Valkey may be asked now.
func (c *Cache) usable() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Backend != nil && time.Now().After(c.down)
}

// failed leaves Valkey alone for Pause after an error.
func (c *Cache) failed(err error) {
	c.mu.Lock()
	c.down = time.Now().Add(c.dur(c.Pause, 5*time.Second))
	warn := !c.warned
	c.warned = true
	c.mu.Unlock()
	if warn {
		c.logger().Warn("State cache: Valkey is unavailable; pages read Servers live until it answers again", "error", err)
	}
}

// Full reports whether err is Valkey refusing a write at its memory limit
// (maxmemory with noeviction, as Core's Valkey runs so that sign-in rate
// limits are never evicted).
func Full(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "OOM ")
}

// writeFailed handles a refused write. When Valkey is full the state is
// simply not cached: reads miss and go live, nothing else changes, and it
// is logged at most once per FullLog. Any other error is Valkey failing.
func (c *Cache) writeFailed(err error) {
	if !Full(err) {
		c.failed(err)
		return
	}
	c.mu.Lock()
	c.fullSince++
	n := c.fullSince
	now := c.now()
	log := c.fullLogged.IsZero() || now.Sub(c.fullLogged) >= c.dur(c.FullLog, time.Minute)
	if log {
		c.fullLogged, c.fullSince = now, 0
	}
	c.mu.Unlock()
	if log {
		c.logger().Warn("State cache: Valkey is at its memory limit and refuses new entries; pages read those Servers live. Raise Valkey's maxmemory (docs/CACHE.md#sizing-valkey)", "refused", n, "error", err)
	}
}

func (c *Cache) recovered() {
	c.mu.Lock()
	was := c.warned
	c.warned = false
	c.mu.Unlock()
	if was {
		c.logger().Info("State cache: Valkey answers again; pages read from the cache")
	}
}

// Get returns a Server's state of kind: from the cache when it has it,
// refreshing it in the background when it is older than Fresh; otherwise
// read live, waiting at most Wait.
func (c *Cache) Get(ctx context.Context, server, kind string) (Result, error) {
	c.touch(server, kind)
	if c.usable() {
		e, ok, err := c.read(ctx, server, kind)
		switch {
		case err != nil:
			c.failed(err)
		case ok:
			c.recovered()
			data, err := c.open(e.Data)
			if err == nil {
				res := Result{Data: data, At: time.UnixMilli(e.At), Source: "cache", Error: e.Error}
				if res.Age() > c.dur(c.Fresh, 5*time.Second) {
					c.start(server, kind)
				}
				return res, nil
			}
			// An entry Core cannot open (another master key) is read again.
		}
	}
	f := c.start(server, kind)
	defer timing.Begin(ctx, timing.Agent).End(timing.Agent)
	wait := time.NewTimer(c.dur(c.Wait, 10*time.Second))
	defer wait.Stop()
	select {
	case <-f.done:
		return f.res, f.err
	case <-wait.C:
		return Result{}, ErrPending
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
}

func (c *Cache) read(ctx context.Context, server, kind string) (entry, bool, error) {
	var e entry
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, ok, err := c.Backend.Get(rctx, c.Key(server, kind))
	if err != nil || !ok {
		return e, false, err
	}
	if json.Unmarshal([]byte(raw), &e) != nil {
		return e, false, nil
	}
	return e, true, nil
}

func (c *Cache) open(sealed string) ([]byte, error) {
	if c.Open == nil {
		return []byte(sealed), nil
	}
	s, err := c.Open(sealed)
	return []byte(s), err
}

func (c *Cache) seal(data []byte) string {
	if c.Seal == nil {
		return string(data)
	}
	return c.Seal(string(data))
}

func (c *Cache) touch(server, kind string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hot == nil {
		c.hot = map[string]*hotKey{}
	}
	k := kind + ":" + server
	h := c.hot[k]
	if h == nil {
		h = &hotKey{server: server, kind: kind}
		c.hot[k] = h
	}
	h.read = time.Now()
}

// start begins loading a Server's state of kind, or joins the load already
// running for the current generation.
func (c *Cache) start(server, kind string) *flight {
	k := kind + ":" + server
	c.mu.Lock()
	if c.flights == nil {
		c.flights = map[string]*flight{}
		c.gen = map[string]uint64{}
	}
	if f := c.flights[k]; f != nil {
		c.mu.Unlock()
		return f
	}
	loader, ok := c.kinds[kind]
	f := &flight{done: make(chan struct{})}
	if !ok {
		f.err = errors.New("statecache: unknown kind " + kind)
		close(f.done)
		c.mu.Unlock()
		return f
	}
	c.flights[k] = f
	gen := c.gen[k]
	if h := c.hot[k]; h != nil {
		h.refreshed = time.Now()
	}
	c.mu.Unlock()
	go func() {
		defer close(f.done)
		f.res, f.err = c.load(server, kind, loader, gen)
		c.mu.Lock()
		if c.flights[k] == f {
			delete(c.flights, k)
		}
		c.mu.Unlock()
	}()
	return f
}

// load reads live and stores the result unless the entry was invalidated
// meanwhile (a newer generation).
func (c *Cache) load(server, kind string, k Kind, gen uint64) (Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.dur(c.Limit, time.Minute))
	defer cancel()
	data, err := k.Load(ctx, server)
	at := time.Now()
	store := c.usable()
	var prev entry
	var had bool
	if store {
		var rerr error
		if prev, had, rerr = c.read(ctx, server, kind); rerr != nil {
			c.failed(rerr)
			store = false
		}
	}
	current := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.gen[kind+":"+server] == gen
	}
	if err != nil {
		// The last known state stays, marked with this error.
		if store && had && current() {
			prev.Error = err.Error()
			if raw, merr := json.Marshal(prev); merr == nil {
				if serr := c.Backend.Set(ctx, c.Key(server, kind), string(raw), c.dur(c.Keep, 24*time.Hour)); serr != nil {
					c.writeFailed(serr)
				}
			}
		}
		return Result{}, err
	}
	source := "live"
	if !store {
		source = "direct"
	}
	res := Result{Data: data, At: at, Source: source}
	hash := c.hash(k, data)
	stored := false
	if store && current() {
		raw, _ := json.Marshal(entry{At: at.UnixMilli(), Hash: hash, Data: c.seal(data)})
		if serr := c.Backend.Set(ctx, c.Key(server, kind), string(raw), c.dur(c.Keep, 24*time.Hour)); serr != nil {
			c.writeFailed(serr)
		} else {
			stored = true
			c.recovered()
		}
	}
	// Without Valkey nothing says what the state was before, so there is
	// nothing to compare: no signal (pages were told to refetch when the
	// shared connection dropped). When Valkey was full and kept nothing,
	// only a difference from what it still holds is a change; otherwise
	// every refresh would look like one.
	if store && (stored && !had || had && prev.Hash != hash) && c.Changed != nil && current() {
		c.Changed(server, kind)
	}
	return res, nil
}

func (c *Cache) hash(k Kind, data []byte) string {
	if k.Normalize != nil {
		data = k.Normalize(data)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:12])
}

// Put stores state Core received without asking, such as an asynchronous
// agent's check-in, read at at.
func (c *Cache) Put(ctx context.Context, server, kind string, data []byte, at time.Time) {
	c.mu.Lock()
	k, ok := c.kinds[kind]
	c.mu.Unlock()
	if !ok || !c.usable() {
		return
	}
	prev, had, err := c.read(ctx, server, kind)
	if err != nil {
		c.failed(err)
		return
	}
	if had && prev.At > at.UnixMilli() {
		return
	}
	hash := c.hash(k, data)
	raw, _ := json.Marshal(entry{At: at.UnixMilli(), Hash: hash, Data: c.seal(data)})
	if err = c.Backend.Set(ctx, c.Key(server, kind), string(raw), c.dur(c.Keep, 24*time.Hour)); err != nil {
		c.writeFailed(err)
		return
	}
	if (!had || prev.Hash != hash) && c.Changed != nil {
		c.Changed(server, kind)
	}
}

// Invalidate forgets a Server's state of kinds (every kind when none are
// given) after a change made through Core, so the next read waits for the
// Server rather than show the state from before; state someone is looking
// at is read again at once.
func (c *Cache) Invalidate(ctx context.Context, server string, kinds ...string) {
	if len(kinds) == 0 {
		kinds = c.Kinds()
	}
	var keys, again []string
	c.mu.Lock()
	if c.gen == nil {
		c.flights, c.gen = map[string]*flight{}, map[string]uint64{}
	}
	for _, kind := range kinds {
		k := kind + ":" + server
		c.gen[k]++
		// A load that started before the change must not be joined.
		delete(c.flights, k)
		keys = append(keys, c.Key(server, kind))
		if h := c.hot[k]; h != nil && time.Since(h.read) < c.dur(c.Hot, 5*time.Minute) {
			again = append(again, kind)
		}
	}
	c.mu.Unlock()
	if c.usable() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		if err := c.Backend.Del(dctx, keys...); err != nil {
			c.failed(err)
		}
		cancel()
	}
	for _, kind := range again {
		c.start(server, kind)
	}
}

// Refresh reads a Server's state of kinds again in the background (every
// kind when none are given), keeping what is cached until it answers.
func (c *Cache) Refresh(server string, kinds ...string) {
	if len(kinds) == 0 {
		kinds = c.Kinds()
	}
	for _, kind := range kinds {
		c.start(server, kind)
	}
}

// RefreshLooked refreshes, in the background, every state someone looked
// at within Hot (such as after an execution whose Server is unknown).
func (c *Cache) RefreshLooked() {
	for _, h := range c.looked() {
		c.start(h.server, h.kind)
	}
}

func (c *Cache) looked() []hotKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []hotKey
	for k, h := range c.hot {
		if time.Since(h.read) > c.dur(c.Hot, 5*time.Minute) {
			delete(c.hot, k)
			continue
		}
		out = append(out, *h)
	}
	return out
}

// Run refreshes state someone looks at every Every until ctx ends. With
// several Cores, one refreshes each entry per interval (a lock in Valkey).
func (c *Cache) Run(ctx context.Context) {
	every := c.dur(c.Every, 15*time.Second)
	t := time.NewTicker(max(every/3, 250*time.Millisecond))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, h := range c.looked() {
			if time.Since(h.refreshed) < every {
				continue
			}
			if c.usable() {
				lctx, cancel := context.WithTimeout(ctx, time.Second)
				ok, err := c.Backend.SetNX(lctx, c.lockKey(h.server, h.kind), "1", every)
				cancel()
				if err != nil && !Full(err) {
					c.failed(err)
				} else if err == nil && !ok {
					// Another Core refreshes it this time.
					c.mu.Lock()
					if hk := c.hot[h.kind+":"+h.server]; hk != nil {
						hk.refreshed = time.Now()
					}
					c.mu.Unlock()
					continue
				}
			}
			c.start(h.server, h.kind)
		}
	}
}
