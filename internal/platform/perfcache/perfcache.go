// Package perfcache is Core's performance layer on Valkey
// (docs/PERFORMANCE.md): short-lived answers from other systems, agents'
// last-seen times and usage samples held for batched writes, and the live
// state pages poll.
//
// PostgreSQL stays the source of truth. Everything here can be lost and is
// rebuilt from the database or the next answer, and every call falls back
// to the path Core took before: when Valkey is absent, unreachable or full,
// a lookup reads live and a write goes straight to PostgreSQL.
//
// Every key is scoped to a tenant and carries an expiry. Values are sealed
// with Core's vault and bound to their key (AES-GCM associated data), so
// anyone who reaches Valkey can neither read them nor move one to another
// key or tenant, and cannot forge one. Keys hold no secrets: the parts that
// name what was asked are reduced to an HMAC under a key derived from the
// master key.
package perfcache

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/platform/valkey"
)

// Doer runs one Valkey command (valkey.Client or valkey.Pool).
type Doer interface {
	Do(ctx context.Context, args ...string) (any, error)
}

// Kind is a kind of answer from another system, each with its own lifetime.
type Kind string

const (
	// Proxmox is a Proxmox VE cluster's read API (status, nodes, guests'
	// snapshots and interfaces); task progress is never cached.
	Proxmox Kind = "proxmox"
	// Registry is browsing a container registry: its repositories and tags.
	Registry Kind = "registry"
	// Versions is an upstream version check: an image's tags and the digest
	// a registry serves for a tag.
	Versions Kind = "versions"
	// Cloud is a cloud provider's read API (servers, types, locations,
	// images).
	Cloud Kind = "cloud"
	// DNS is a reverse DNS lookup.
	DNS Kind = "dns"
	// Permissions is a person's groups, rights, role assignments and
	// resource permissions, replaced by every change to them (AccessArea).
	Permissions Kind = "permissions"
	// Rollups are summary pages computed from many rows (the vulnerability
	// overview, compliance posture, cost summary, service map,
	// Infrastructure Overview), replaced by the changes they show.
	Rollups Kind = "rollups"
	// Search is a search's results, replaced by every change.
	Search Kind = "search"
	// Catalog is the plugin and add-on catalogue.
	Catalog Kind = "catalog"
)

// Kinds are the kinds, in the order the settings show them.
var Kinds = []Kind{Proxmox, Registry, Versions, Cloud, DNS, Permissions, Rollups, Search, Catalog}

// Settings decide what the layer does. They live in the settings table
// (key performance) and are changed under Settings, Updates & Platform.
type Settings struct {
	// Enabled turns the whole layer on; off, Core behaves as without it.
	Enabled bool `json:"enabled"`
	// Lifetimes are how long each kind of answer is kept, in seconds; 0
	// does not cache that kind.
	Lifetimes map[Kind]int `json:"lifetimes"`
	// SeenBatchSeconds is how often agents' last-seen times are written to
	// PostgreSQL; 0 writes each one at once.
	SeenBatchSeconds int `json:"seenBatchSeconds"`
	// SampleBatchSeconds is how often usage samples are written to
	// PostgreSQL; 0 writes each one at once.
	SampleBatchSeconds int `json:"sampleBatchSeconds"`
	// LiveState serves Servers' online state, latest usage and active usage
	// alerts from Valkey.
	LiveState bool `json:"liveState"`
	// CacheMemoryPercent is the share of Valkey's memory limit cached
	// answers and live state may fill when Valkey does not evict
	// (noeviction): above it, Core stops writing them, so they never crowd
	// out rate limits and batched writes.
	CacheMemoryPercent int `json:"cacheMemoryPercent"`
}

// Bounds of the settings.
const (
	MaxLifetime      = 3600
	MaxSeenBatch     = 15
	MaxSampleBatch   = 60
	MinMemoryPercent = 10
	MaxMemoryPercent = 90
)

// Defaults are the settings of a new installation.
func Defaults() Settings {
	return Settings{
		Enabled:            true,
		Lifetimes:          map[Kind]int{Proxmox: 15, Registry: 120, Versions: 300, Cloud: 30, DNS: 600, Permissions: 5, Rollups: 120, Search: 30, Catalog: 300},
		SeenBatchSeconds:   10,
		SampleBatchSeconds: 10,
		LiveState:          true,
		CacheMemoryPercent: 50,
	}
}

// Normalize fills what is missing from the defaults, so settings saved
// before a kind existed still name every kind.
func (s Settings) Normalize() Settings {
	d := Defaults()
	if s.Lifetimes == nil {
		s.Lifetimes = map[Kind]int{}
	}
	for _, k := range Kinds {
		if _, ok := s.Lifetimes[k]; !ok {
			s.Lifetimes[k] = d.Lifetimes[k]
		}
	}
	for k := range s.Lifetimes {
		if !knownKind(k) {
			delete(s.Lifetimes, k)
		}
	}
	if s.CacheMemoryPercent == 0 {
		s.CacheMemoryPercent = d.CacheMemoryPercent
	}
	return s
}

func knownKind(k Kind) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Validate says what is out of bounds, in words for the person who set it.
func (s Settings) Validate() error {
	for k, v := range s.Lifetimes {
		if !knownKind(k) {
			return fmt.Errorf("%s is not a kind of answer Core caches", k)
		}
		if v < 0 || v > lifetimeBound(k) {
			if k == Permissions {
				return fmt.Errorf("Keep permissions at most %d seconds", MaxPermissionLifetime)
			}
			return fmt.Errorf("Keep each lifetime between 0 and %d seconds", MaxLifetime)
		}
	}
	if s.SeenBatchSeconds < 0 || s.SeenBatchSeconds > MaxSeenBatch {
		return fmt.Errorf("Write last-seen times at least every %d seconds (0 writes each at once)", MaxSeenBatch)
	}
	if s.SampleBatchSeconds < 0 || s.SampleBatchSeconds > MaxSampleBatch {
		return fmt.Errorf("Write usage samples at least every %d seconds (0 writes each at once)", MaxSampleBatch)
	}
	if s.CacheMemoryPercent < MinMemoryPercent || s.CacheMemoryPercent > MaxMemoryPercent {
		return fmt.Errorf("Keep the cache's share of Valkey's memory between %d%% and %d%%", MinMemoryPercent, MaxMemoryPercent)
	}
	return nil
}

func (s Settings) lifetime(k Kind) time.Duration {
	return time.Duration(s.Lifetimes[k]) * time.Second
}

// Layer is the performance layer. A nil *Layer is valid and does nothing:
// every method then takes Core's direct path.
type Layer struct {
	// Prefix starts every key, such as "wmi:<schema>:".
	Prefix string
	// Cache holds answers and live state, which may be evicted; Data holds
	// batched writes, which must not be. They are the same Valkey unless
	// a separate cache instance is configured (VALKEY_CACHE_URL).
	Cache, Data Doer
	// Separate reports that Cache is its own Valkey instance.
	Separate bool
	// Seal and Open bind a value to its key (platform.Vault's SealFor and
	// OpenFor).
	Seal func(purpose, id, plain string) string
	Open func(purpose, id, sealed string) (string, bool, error)
	// KeyMAC hashes what names an answer in its key (Vault.Derive).
	KeyMAC []byte
	// Settings reads the current settings; nil uses Defaults.
	Settings func() Settings

	down      atomic.Int64 // unix nanoseconds until which Valkey is skipped
	lastError atomic.Value // string
	budget    budget
	flight    flight
	stats     counters
	seen      sync.Map // key -> int64 unix ms last flushed by this Core
	bumps     pendingBumps
}

// purpose is the vault purpose of every sealed value.
const purpose = "perfcache"

// downFor is how long Core skips Valkey after it failed, so an outage
// costs one timeout every few seconds instead of one per call.
const downFor = 5 * time.Second

func (l *Layer) settings() Settings {
	if l.Settings == nil {
		return Defaults()
	}
	return l.Settings().Normalize()
}

// Current is the settings the layer runs with.
func (l *Layer) Current() Settings {
	if l == nil {
		return Defaults()
	}
	return l.settings()
}

// usable reports whether Valkey may be asked now.
func (l *Layer) usable() bool {
	return l != nil && l.Cache != nil && l.Data != nil && time.Now().UnixNano() >= l.down.Load()
}

// failed records a failed command. A refusal (an error reply, such as OOM
// at the memory limit) is not an outage.
func (l *Layer) failed(err error) {
	if err == nil {
		return
	}
	var refused valkey.Error
	if errors.As(err, &refused) {
		if strings.HasPrefix(string(refused), "OOM") {
			l.stats.refused.Add(1)
		}
		return
	}
	l.stats.errors.Add(1)
	l.lastError.Store(err.Error())
	l.down.Store(time.Now().Add(downFor).UnixNano())
}

// mac is an HMAC of parts under KeyMAC, in hex, n characters long.
func (l *Layer) mac(n int, parts ...string) string {
	h := hmac.New(sha256.New, l.KeyMAC)
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:n]
}

func (l *Layer) key(area string, t tenant.ID, rest ...string) string {
	return l.Prefix + "perf:v1:" + area + ":t" + t.String() + ":" + strings.Join(rest, ":")
}

// seal binds value and when it was made to key.
func (l *Layer) seal(key string, at time.Time, value string) string {
	return l.Seal(purpose, key, strconv.FormatInt(at.UnixMilli(), 10)+"\n"+value)
}

// open reads a value sealed for key. A value sealed for another key, an
// unbound (legacy) value or one Core cannot open is no value.
func (l *Layer) open(key, sealed string) (time.Time, string, bool) {
	plain, legacy, err := l.Open(purpose, key, sealed)
	if err != nil || legacy {
		l.stats.rejected.Add(1)
		return time.Time{}, "", false
	}
	ms, value, ok := strings.Cut(plain, "\n")
	n, err := strconv.ParseInt(ms, 10, 64)
	if !ok || err != nil {
		l.stats.rejected.Add(1)
		return time.Time{}, "", false
	}
	return time.UnixMilli(n), value, true
}

func (l *Layer) get(ctx context.Context, d Doer, key string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	v, err := d.Do(ctx, "GET", key)
	if err != nil {
		l.failed(err)
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func (l *Layer) set(ctx context.Context, d Doer, key, value string, ttl time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := d.Do(ctx, "SET", key, value, "PX", strconv.FormatInt(max(ttl.Milliseconds(), 1), 10))
	l.failed(err)
	return err == nil
}

func (l *Layer) mget(ctx context.Context, d Doer, keys []string) []any {
	if len(keys) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	v, err := d.Do(ctx, append([]string{"MGET"}, keys...)...)
	if err != nil {
		l.failed(err)
		return nil
	}
	list, _ := v.([]any)
	if len(list) != len(keys) {
		return nil
	}
	return list
}

func (l *Layer) del(ctx context.Context, d Doer, keys ...string) bool {
	if len(keys) == 0 {
		return true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := d.Do(ctx, append([]string{"DEL"}, keys...)...)
	l.failed(err)
	return err == nil
}

// scan lists the keys matching pattern, at most limit of them.
func (l *Layer) scan(ctx context.Context, d Doer, pattern string, limit int) ([]string, error) {
	var out []string
	cursor := "0"
	for {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		v, err := d.Do(c, "SCAN", cursor, "MATCH", pattern, "COUNT", "500")
		cancel()
		if err != nil {
			l.failed(err)
			return out, err
		}
		parts, _ := v.([]any)
		if len(parts) != 2 {
			return out, errors.New("valkey: unexpected SCAN reply")
		}
		cursor, _ = parts[0].(string)
		keys, _ := parts[1].([]any)
		for _, k := range keys {
			if s, ok := k.(string); ok {
				out = append(out, s)
			}
		}
		if cursor == "0" || cursor == "" || len(out) >= limit {
			return out, nil
		}
	}
}

// Context markers.
type ctxKey int

const (
	pageKey ctxKey = iota
	freshKey
)

// Page marks ctx as a page read: cached answers may be served to it. Only
// reads people make are served from the cache; background work (polls,
// alerts, jobs) always reads live and refreshes the cache with what it
// read.
func Page(ctx context.Context) context.Context { return context.WithValue(ctx, pageKey, true) }

// Fresh marks ctx as an explicit refresh: it reads live and stores what it
// read.
func Fresh(ctx context.Context) context.Context { return context.WithValue(ctx, freshKey, true) }

// IsFresh reports whether ctx asked for an explicit refresh.
func IsFresh(ctx context.Context) bool { return ctx.Value(freshKey) == true }

func servable(ctx context.Context) bool {
	return ctx.Value(pageKey) == true && ctx.Value(freshKey) != true
}

// RefreshHeader asks Core to read past the cache, as the Refresh buttons
// do; Cache-Control: no-cache does the same.
const RefreshHeader = "X-WMI-Refresh"

// Middleware marks GET and HEAD requests as page reads, and those that ask
// for a refresh (RefreshHeader: 1, or Cache-Control: no-cache) as fresh.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		ctx := Page(r.Context())
		if r.Header.Get(RefreshHeader) == "1" || strings.Contains(strings.ToLower(r.Header.Get("Cache-Control")), "no-cache") {
			ctx = Fresh(ctx)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// MaxAnswer bounds one cached answer; larger answers are not cached.
const MaxAnswer = 1 << 20

// Remember answers a read of another system: from the cache when ctx is a
// page read and a fresh enough answer is cached, otherwise from fn, whose
// answer is then cached for the kind's lifetime. scope names what the
// answer belongs to (an integration, a registry credential, a provider
// connection), so a change through it can Forget its answers; parts name
// the question. Neither ends up in the key as it is. Errors are not cached.
func (l *Layer) Remember(ctx context.Context, kind Kind, scope string, parts []string, fn func(context.Context) ([]byte, error)) ([]byte, error) {
	if l == nil {
		return fn(ctx)
	}
	s := l.settings()
	ttl := s.lifetime(kind)
	if !s.Enabled || ttl <= 0 {
		return fn(ctx)
	}
	t := tenant.Of(ctx)
	key := l.key("ans", t, string(kind), l.mac(16, scope), l.mac(32, parts...))
	if servable(ctx) && l.usable() {
		if raw, ok := l.get(ctx, l.Cache, key); ok {
			if at, v, ok := l.open(key, raw); ok && time.Since(at) < ttl {
				l.stats.hit(kind)
				return []byte(v), nil
			}
		}
		l.stats.miss(kind)
		// Concurrent page reads of the same answer share one live read.
		return l.flight.do(key, func() ([]byte, error) { return l.fill(ctx, key, ttl, fn) })
	}
	if IsFresh(ctx) {
		l.stats.bypasses.Add(1)
	}
	return l.fill(ctx, key, ttl, fn)
}

func (l *Layer) fill(ctx context.Context, key string, ttl time.Duration, fn func(context.Context) ([]byte, error)) ([]byte, error) {
	v, err := fn(ctx)
	if err == nil && len(v) <= MaxAnswer && l.usable() && l.room(ctx) {
		l.set(ctx, l.Cache, key, l.seal(key, time.Now(), string(v)), ttl)
	}
	return v, err
}

// Forget drops the cached answers of a scope, after a change made through
// it (an operation on a cluster, a provider's server). It reports whether
// they are gone; when Valkey is unavailable they expire on their own.
func (l *Layer) Forget(ctx context.Context, kind Kind, scope string) bool {
	if l == nil || !l.usable() {
		return false
	}
	keys, err := l.scan(ctx, l.Cache, l.key("ans", tenant.Of(ctx), string(kind), l.mac(16, scope), "*"), 10000)
	if err != nil {
		return false
	}
	for len(keys) > 0 {
		n := min(len(keys), 500)
		if !l.del(ctx, l.Cache, keys[:n]...) {
			return false
		}
		keys = keys[n:]
	}
	return true
}

// flight shares one live read between concurrent misses of the same key.
type flight struct {
	mu    sync.Mutex
	calls map[string]*call
}

type call struct {
	done chan struct{}
	v    []byte
	err  error
}

func (f *flight) do(key string, fn func() ([]byte, error)) ([]byte, error) {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[string]*call{}
	}
	if c, ok := f.calls[key]; ok {
		f.mu.Unlock()
		<-c.done
		return c.v, c.err
	}
	c := &call{done: make(chan struct{})}
	f.calls[key] = c
	f.mu.Unlock()
	c.v, c.err = fn()
	f.mu.Lock()
	delete(f.calls, key)
	f.mu.Unlock()
	close(c.done)
	return c.v, c.err
}
