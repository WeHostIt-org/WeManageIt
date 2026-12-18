package perfcache

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform/tenant"
)

// Limits and duplicates (docs/PERFORMANCE.md "Shared limits and
// duplicates"). Rate limits beyond sign-in (API keys, incoming webhooks,
// routes without sign-in on a tenant's domain) and the suppression of
// repeated deliveries are counted for every Core in Valkey, and on this
// Core alone when Valkey is absent or does not answer: a limit is never
// lifted and a delivery is never dropped because Valkey failed.
//
// Keys name the tenant, the kind and a keyed hash of what is counted, never
// a token or an address in the clear. Counters and delivery marks live in
// Core's own Valkey (Data), which does not evict, and expire on their own:
// a counter after its minute, a mark after the duplicate window.

// LimitKind is what a rate limit counts.
type LimitKind string

const (
	// LimitAPIKey counts requests per API key.
	LimitAPIKey LimitKind = "apikey"
	// LimitWebhook counts deliveries (or events) per incoming webhook: a Git
	// trigger, an incident integration, a billing system's address.
	LimitWebhook LimitKind = "webhook"
	// LimitDomain counts requests without sign-in per address on a tenant's
	// domain.
	LimitDomain LimitKind = "domain"
)

// Limiter counts rate limits and remembers deliveries. Layer, when set and
// usable, shares them between Cores; otherwise this Core counts alone.
// Settings gives the limits; a nil Limiter limits and suppresses nothing.
type Limiter struct {
	Layer    *Layer
	Settings func() Settings
	local    localCounts
}

func (s *Limiter) current() Settings {
	if s.Settings == nil {
		return Defaults()
	}
	return s.Settings().Normalize()
}

// max is the per-minute limit of kind; 0 is no limit.
func (s Settings) max(kind LimitKind) int {
	switch kind {
	case LimitAPIKey:
		return s.APIKeyPerMinute
	case LimitWebhook:
		return s.WebhookPerMinute
	case LimitDomain:
		return s.DomainPerMinute
	}
	return 0
}

// Limits and duplicates hold with the performance layer off too: each Core
// then counts and remembers on its own, as when Valkey is absent.

// Over counts n hits on key of tenant t in this minute and reports whether
// they go past the kind's limit. A refused hit still counts, so a sender
// that keeps going stays refused until a minute passes without it.
func (s *Limiter) Over(ctx context.Context, t tenant.ID, kind LimitKind, key string, n int) bool {
	if s == nil || n <= 0 {
		return false
	}
	set := s.current()
	limit := set.max(kind)
	if limit <= 0 {
		return false
	}
	minute := time.Now().Unix() / 60
	id := "limit:t" + t.String() + ":" + string(kind) + ":"
	if l := s.Layer; set.Enabled && l.usable() {
		k := l.Prefix + "perf:v1:" + id + l.mac(32, string(kind), t.String(), key) + ":" + strconv.FormatInt(minute, 10)
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		v, err := l.Data.Do(c, "INCRBY", k, strconv.Itoa(n))
		if err == nil {
			_, err = l.Data.Do(c, "EXPIRE", k, "120")
		}
		cancel()
		if got, ok := v.(int64); err == nil && ok {
			over := got > int64(limit)
			if over {
				l.stats.limited.Add(1)
			}
			return over
		}
		l.failed(context.Background(), err)
	}
	over := s.local.add(id+key, minute, n) > limit
	if over && s.Layer != nil {
		s.Layer.stats.limited.Add(1)
	}
	return over
}

// Delivered remembers that a delivery of kind for key (a webhook trigger, an
// incident integration's alert) was processed with digest, for the
// duplicate window, with what to answer a repeat. Call it only once the
// delivery is committed.
func (s *Limiter) Delivered(ctx context.Context, t tenant.ID, kind, key, digest, answer string) {
	if s == nil {
		return
	}
	set := s.current()
	window := time.Duration(set.DuplicateSeconds) * time.Second
	if window <= 0 {
		return
	}
	value := digest + "\n" + answer
	if l := s.Layer; set.Enabled && l.usable() {
		k := s.markKey(t, kind, key)
		if l.set(ctx, l.Data, k, l.seal(k, time.Now(), value), window) {
			return
		}
	}
	s.local.mark(string(kind)+":t"+t.String()+":"+key, value, time.Now().Add(window))
}

// Duplicate reports whether the last delivery of kind for key processed
// within the duplicate window had digest, and what was answered then. Only
// the latest delivery per key is remembered, so an alert that triggers,
// resolves and triggers again is processed every time. When Valkey does
// not answer, only this Core's own marks are read: a duplicate may then be
// processed again, never a new delivery dropped.
func (s *Limiter) Duplicate(ctx context.Context, t tenant.ID, kind, key, digest string) (string, bool) {
	if s == nil {
		return "", false
	}
	set := s.current()
	window := time.Duration(set.DuplicateSeconds) * time.Second
	if window <= 0 {
		return "", false
	}
	var value string
	found := false
	if l := s.Layer; set.Enabled && l.usable() {
		k := s.markKey(t, kind, key)
		if raw, ok := l.get(ctx, l.Data, k); ok {
			// A mark older than the window (its expiry extended by someone
			// else) is no mark.
			if at, v, ok := l.open(k, raw); ok && time.Since(at) <= window {
				value, found = v, true
			}
		}
	} else {
		value, found = s.local.marked(string(kind)+":t"+t.String()+":"+key, time.Now())
	}
	if !found {
		return "", false
	}
	got, answer, _ := strings.Cut(value, "\n")
	if got != digest {
		return "", false
	}
	if s.Layer != nil {
		s.Layer.stats.duplicates.Add(1)
	}
	return answer, true
}

func (s *Limiter) markKey(t tenant.ID, kind, key string) string {
	l := s.Layer
	return l.Prefix + "perf:v1:mark:t" + t.String() + ":" + kind + ":" + l.mac(32, "mark", kind, t.String(), key)
}

// localCounts are this Core's own counters and marks, for when Valkey is
// absent or down. They are bounded: past localMax entries the oldest
// minute's counters and expired marks are dropped, then everything.
type localCounts struct {
	mu     sync.Mutex
	minute int64
	counts map[string]int
	marks  map[string]localMark
}

type localMark struct {
	value string
	until time.Time
}

const localMax = 100000

func (c *localCounts) add(key string, minute int64, n int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil || c.minute != minute || len(c.counts) >= localMax {
		c.counts, c.minute = map[string]int{}, minute
	}
	c.counts[key] += n
	return c.counts[key]
}

func (c *localCounts) mark(key, value string, until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.marks == nil {
		c.marks = map[string]localMark{}
	}
	if len(c.marks) >= localMax {
		now := time.Now()
		for k, m := range c.marks {
			if now.After(m.until) {
				delete(c.marks, k)
			}
		}
		if len(c.marks) >= localMax {
			c.marks = map[string]localMark{}
		}
	}
	c.marks[key] = localMark{value, until}
}

func (c *localCounts) marked(key string, now time.Time) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.marks[key]
	if !ok || now.After(m.until) {
		return "", false
	}
	return m.value, true
}
