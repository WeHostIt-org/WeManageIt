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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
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
	// overview, compliance posture, cost summary, service map), replaced by
	// the changes they show.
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
	// APIKeyPerMinute, WebhookPerMinute and DomainPerMinute are rate limits
	// counted for every Core (on this Core alone without Valkey): requests
	// per API key, deliveries or events per incoming webhook, and requests
	// without sign-in per address on a tenant's domain. 0 is no limit.
	APIKeyPerMinute  int `json:"apiKeyPerMinute"`
	WebhookPerMinute int `json:"webhookPerMinute"`
	DomainPerMinute  int `json:"domainPerMinute"`
	// DuplicateSeconds is how long a processed webhook delivery or alert is
	// remembered, so the same one again is answered without processing it
	// twice; 0 processes every one.
	DuplicateSeconds int `json:"duplicateSeconds"`
}

// Bounds of the settings.
const (
	MaxLifetime      = 3600
	MaxSeenBatch     = 15
	MaxSampleBatch   = 60
	MinMemoryPercent = 10
	MaxMemoryPercent = 90
	MaxPerMinute     = 1000000
	MaxDuplicate     = 600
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
		APIKeyPerMinute:    1200,
		WebhookPerMinute:   120,
		DomainPerMinute:    300,
		DuplicateSeconds:   60,
	}
}

// Normalize fills what is missing from the defaults, so settings saved
// before a kind existed still name every kind.
//
// It never writes into s's map: settings are shared between goroutines
// (a cached copy hands out the same map), so it works on a clone.
func (s Settings) Normalize() Settings {
	d := Defaults()
	s = s.Clone()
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
	// Lifetimes are clamped when read, so a value stored before a bound
	// existed (or written around the API) never keeps longer than allowed.
	for k, v := range s.Lifetimes {
		s.Lifetimes[k] = min(max(v, 0), lifetimeBound(k))
	}
	return s
}

// Clone is s with its own Lifetimes map, so a change to one never reaches
// the other.
func (s Settings) Clone() Settings {
	if s.Lifetimes != nil {
		s.Lifetimes = maps.Clone(s.Lifetimes)
	}
	return s
}

// MaxProxmoxLifetime bounds how long a cluster's answers are kept: guests'
// state there changes outside Core too.
const MaxProxmoxLifetime = 120

// lifetimeBound is the most a kind's lifetime may be.
func lifetimeBound(k Kind) int {
	switch k {
	case Proxmox:
		return MaxProxmoxLifetime
	case Permissions:
		return MaxPermissionLifetime
	}
	return MaxLifetime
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
			switch k {
			case Permissions:
				return fmt.Errorf("Keep permissions at most %d seconds", MaxPermissionLifetime)
			case Proxmox:
				return fmt.Errorf("Keep Proxmox answers at most %d seconds", MaxProxmoxLifetime)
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
	for _, v := range []int{s.APIKeyPerMinute, s.WebhookPerMinute, s.DomainPerMinute} {
		if v < 0 || v > MaxPerMinute {
			return fmt.Errorf("Keep each rate limit between 0 and %d a minute (0 is no limit)", MaxPerMinute)
		}
	}
	if s.DuplicateSeconds < 0 || s.DuplicateSeconds > MaxDuplicate {
		return fmt.Errorf("Remember deliveries at most %d seconds (0 processes every one)", MaxDuplicate)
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
	// Key, when set, gives KeyMAC anew for each use: it changes when the
	// master key is replaced, and what is cached is then made again.
	Key func() []byte
	// Settings reads the current settings; nil uses Defaults.
	Settings func() Settings

	down      atomic.Int64 // unix nanoseconds until which Valkey is skipped
	lastError atomic.Value // string
	budget    budget
	flight    flight
	stats     counters
	seen      sync.Map // key -> int64 unix ms last flushed by this Core
	bumps     pendingBumps
	newest    sync.Map // area -> int64, the newest generation this Core saw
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
// at the memory limit) is not an outage, and neither is a command cut
// short because the caller's own context ended (a page that was closed).
func (l *Layer) failed(ctx context.Context, err error) {
	if err == nil || ctx.Err() != nil {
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
	// Only what kind of failure, never an address or a reply's text.
	l.lastError.Store(errorCategory(err))
	l.down.Store(time.Now().Add(downFor).UnixNano())
	// Changes made while Valkey does not answer are not announced: once
	// it answers again, every generation is replaced before anything kept
	// is served (RetryBumps; until then tokens() serves nothing).
	l.bumps.add(bumpAreas(tenant.Platform, AllAreas()))
}

// errorCategory names a failure without its details.
func errorCategory(err error) string {
	var timeout interface{ Timeout() bool }
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	case strings.Contains(msg, "refused"):
		return "connection refused"
	case strings.Contains(msg, "noauth") || strings.Contains(msg, "wrongpass") || strings.Contains(msg, "auth"):
		return "authentication"
	case strings.Contains(msg, "tls") || strings.Contains(msg, "certificate") || strings.Contains(msg, "x509"):
		return "tls"
	case strings.Contains(msg, "eof") || strings.Contains(msg, "reset") || strings.Contains(msg, "closed") || strings.Contains(msg, "broken pipe"):
		return "connection lost"
	}
	return "other"
}

// mac is an HMAC of parts under KeyMAC, in hex, n characters long.
func (l *Layer) mac(n int, parts ...string) string {
	key := l.KeyMAC
	if l.Key != nil {
		key = l.Key()
	}
	h := hmac.New(sha256.New, key)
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
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	v, err := d.Do(c, "GET", key)
	if err != nil {
		l.failed(ctx, err)
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func (l *Layer) set(ctx context.Context, d Doer, key, value string, ttl time.Duration) bool {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := d.Do(c, "SET", key, value, "PX", strconv.FormatInt(max(ttl.Milliseconds(), 1), 10))
	l.failed(context.Background(), err)
	return err == nil
}

func (l *Layer) mget(ctx context.Context, d Doer, keys []string) []any {
	if len(keys) == 0 {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	v, err := d.Do(c, append([]string{"MGET"}, keys...)...)
	if err != nil {
		l.failed(ctx, err)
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
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := d.Do(c, append([]string{"DEL"}, keys...)...)
	l.failed(context.Background(), err)
	return err == nil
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
		noteChanger(r.Context())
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
// the question, and should include a version of the credential used, so a
// changed credential never reads answers made with the old one. Neither
// ends up in the key as it is. Errors are not cached.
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
	if !l.usable() {
		return fn(ctx)
	}
	token, cached, ok := l.scoped(ctx, kind, scope, key)
	if !ok {
		// The scope's generation is unknown: nothing cached can be trusted
		// and nothing is stored.
		return fn(ctx)
	}
	if servable(ctx) {
		if cached != "" {
			if at, v, ok := l.open(key, cached); ok && time.Since(at) < ttl {
				if tok, answer, ok := strings.Cut(v, "\n"); ok && tok == token {
					l.stats.hit(kind)
					return []byte(answer), nil
				}
			}
		}
		l.stats.miss(kind)
		// Concurrent page reads of the same answer share one live read,
		// which runs on its own time, not the first caller's: a caller that
		// leaves does not fail the others.
		return l.flight.do(ctx, key+"\n"+token, func() ([]byte, error) {
			shared, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedReadLimit)
			defer cancel()
			return l.fill(shared, key, token, ttl, fn)
		})
	}
	if IsFresh(ctx) {
		l.stats.bypasses.Add(1)
	}
	return l.fill(ctx, key, token, ttl, fn)
}

// sharedReadLimit bounds a live read several page reads share.
const sharedReadLimit = time.Minute

// scopeKey holds a scope's generation: a random token that every cached
// answer of the scope carries. Forget replaces it, so every answer made
// before is no longer served, in every tenant, without looking for them.
// It lives in Core's own Valkey (Data) for scopeTTL, longer than any
// answer's lifetime, and is random, so a token that expired or was lost
// never comes back to match old answers.
const scopeTTL = 24 * time.Hour

func (l *Layer) scopeKey(kind Kind, scope string) string {
	return l.Prefix + "perf:v1:scope:" + string(kind) + ":" + l.mac(16, scope)
}

// scoped reads a scope's token (making one when there is none) and the
// answer cached at key, in one round trip when both live in one Valkey.
func (l *Layer) scoped(ctx context.Context, kind Kind, scope, key string) (token, cached string, ok bool) {
	sk := l.scopeKey(kind, scope)
	if l.Separate {
		token, _ = l.get(ctx, l.Data, sk)
		if !l.usable() {
			return "", "", false
		}
		if token != "" {
			cached, _ = l.get(ctx, l.Cache, key)
		}
	} else {
		list := l.mget(ctx, l.Data, []string{sk, key})
		if list == nil {
			return "", "", false
		}
		token, _ = list[0].(string)
		cached, _ = list[1].(string)
	}
	if token == "" {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		_, err := l.Data.Do(c, "SET", sk, newToken(), "NX", "PX", strconv.FormatInt(scopeTTL.Milliseconds(), 10))
		cancel()
		if err != nil {
			l.failed(ctx, err)
			return "", "", false
		}
		if token, _ = l.get(ctx, l.Data, sk); token == "" {
			return "", "", false
		}
		cached = ""
	}
	return token, cached, true
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (l *Layer) fill(ctx context.Context, key, token string, ttl time.Duration, fn func(context.Context) ([]byte, error)) ([]byte, error) {
	v, err := fn(ctx)
	if err == nil && len(v) <= MaxAnswer && l.usable() && l.room(ctx) {
		l.set(ctx, l.Cache, key, l.seal(key, time.Now(), token+"\n"+string(v)), ttl)
	}
	return v, err
}

// Forget drops the cached answers of a scope, after a change made through
// it (an operation on a cluster, a provider's server, a changed or removed
// credential), in every tenant. It replaces the scope's token, so it looks
// for no keys. It reports whether they are gone; when Valkey is
// unavailable they expire on their own.
func (l *Layer) Forget(ctx context.Context, kind Kind, scope string) bool {
	if l == nil || l.Data == nil {
		return false
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := l.Data.Do(c, "SET", l.scopeKey(kind, scope), newToken(), "PX", strconv.FormatInt(scopeTTL.Milliseconds(), 10))
	l.failed(context.Background(), err)
	return err == nil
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

// do runs fn once for concurrent callers of key. fn runs on its own, so
// every caller, the first included, stops waiting when its own context
// ends, and the entry is released however fn ends (even by a panic).
func (f *flight) do(ctx context.Context, key string, fn func() ([]byte, error)) ([]byte, error) {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[string]*call{}
	}
	if c, ok := f.calls[key]; ok {
		f.mu.Unlock()
		select {
		case <-c.done:
			return c.v, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c := &call{done: make(chan struct{}), err: errors.New("perfcache: the shared read did not finish")}
	f.calls[key] = c
	f.mu.Unlock()
	go func() {
		defer func() {
			if p := recover(); p != nil {
				c.v, c.err = nil, fmt.Errorf("perfcache: the shared read failed: %v", p)
			}
			f.mu.Lock()
			delete(f.calls, key)
			f.mu.Unlock()
			close(c.done)
		}()
		c.v, c.err = fn()
	}()
	select {
	case <-c.done:
		return c.v, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
