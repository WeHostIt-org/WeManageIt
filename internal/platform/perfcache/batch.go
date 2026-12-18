package perfcache

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform/tenant"
)

// Batched writes keep in Valkey what Core would otherwise write to
// PostgreSQL on every request: agents' last-seen times and usage samples.
// A flush writes them in one statement per tenant. Losing what was not
// flushed yet (Valkey restarts, a few seconds at most) is accepted for this
// data only; everything else is written at once.

// seenTTL keeps a last-seen time for flushes that are late; an agent seen
// again sets it again.
const seenTTL = 10 * time.Minute

// sampleTTL bounds how long an unflushed sample waits.
const sampleTTL = time.Hour

// identifier is what an agent or Server ID in a key may look like: Core's
// IDs are UUIDs.
var identifier = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// SeenBatching reports whether last-seen times are batched now.
func (l *Layer) SeenBatching() bool {
	if l == nil {
		return false
	}
	s := l.settings()
	return s.Enabled && s.SeenBatchSeconds > 0 && l.usable()
}

// Seen keeps that agent (of tenant t) was seen at at, for the next batched
// write. It reports false when it did not (batching is off, or Valkey is
// unavailable or refused): the caller then writes at once.
func (l *Layer) Seen(ctx context.Context, t tenant.ID, agent string, at time.Time) bool {
	if l == nil {
		return false
	}
	if !l.SeenBatching() || !t.Valid() || !identifier.MatchString(agent) {
		l.stats.seenDirect.Add(1)
		return false
	}
	key := l.key("seen", t, strings.ToLower(agent))
	if !l.set(ctx, l.Data, key, l.seal(key, at, ""), seenTTL) {
		l.stats.seenDirect.Add(1)
		return false
	}
	l.stats.seenBuffered.Add(1)
	return true
}

// LastSeen reads the last-seen times kept for agents of tenant t that are
// not written yet; agents without one are left out. It returns nothing
// when Valkey is unavailable.
func (l *Layer) LastSeen(ctx context.Context, t tenant.ID, agents []string) map[string]time.Time {
	out := map[string]time.Time{}
	if l == nil || !l.usable() || !l.settings().Enabled {
		return out
	}
	keys := make([]string, 0, len(agents))
	ids := make([]string, 0, len(agents))
	for _, a := range agents {
		if identifier.MatchString(a) {
			keys = append(keys, l.key("seen", t, strings.ToLower(a)))
			ids = append(ids, a)
		}
	}
	for i, v := range l.mget(ctx, l.Data, keys) {
		raw, ok := v.(string)
		if !ok {
			continue
		}
		if at, _, ok := l.open(keys[i], raw); ok {
			out[ids[i]] = at
		}
	}
	return out
}

// Pending is what one flush writes for one tenant.
type Pending struct {
	Tenant tenant.ID
	IDs    []string
	At     []time.Time
	// Values are the samples (for FlushSamples); nil for last-seen times.
	Values [][]byte
	keys   []string
}

// parseKey splits a batched key into its tenant and the rest after area.
func (l *Layer) parseKey(area, key string) (tenant.ID, []string, bool) {
	rest, ok := strings.CutPrefix(key, l.Prefix+"perf:v1:"+area+":t")
	if !ok {
		return 0, nil, false
	}
	parts := strings.Split(rest, ":")
	n, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || !tenant.ID(n).Valid() || len(parts) < 2 {
		return 0, nil, false
	}
	return tenant.ID(n), parts[1:], true
}

// collect reads every batched value of an area, grouped by tenant.
func (l *Layer) collect(ctx context.Context, area string) ([]*Pending, error) {
	keys, err := l.scan(ctx, l.Data, l.Prefix+"perf:v1:"+area+":t*", 200000)
	if err != nil {
		return nil, err
	}
	byTenant := map[tenant.ID]*Pending{}
	var order []*Pending
	for len(keys) > 0 {
		n := min(len(keys), 500)
		chunk := keys[:n]
		keys = keys[n:]
		values := l.mget(ctx, l.Data, chunk)
		if values == nil {
			return order, nil
		}
		for i, v := range values {
			raw, ok := v.(string)
			if !ok {
				continue
			}
			t, parts, ok := l.parseKey(area, chunk[i])
			if !ok || !identifier.MatchString(parts[0]) {
				continue
			}
			at, value, ok := l.open(chunk[i], raw)
			if !ok {
				continue
			}
			p := byTenant[t]
			if p == nil {
				p = &Pending{Tenant: t}
				byTenant[t] = p
				order = append(order, p)
			}
			p.IDs = append(p.IDs, parts[0])
			p.At = append(p.At, at)
			p.keys = append(p.keys, chunk[i])
			if area == "sample" {
				p.Values = append(p.Values, []byte(value))
			}
		}
	}
	return order, nil
}

// FlushSeen writes the last-seen times kept since this Core last wrote
// them, one call of write per tenant. Writes are idempotent (write keeps
// the later time), so several Cores may flush at once. It returns how
// many times were written.
func (l *Layer) FlushSeen(ctx context.Context, write func(ctx context.Context, p Pending) error) (int, error) {
	if l == nil || !l.usable() {
		return 0, nil
	}
	groups, err := l.collect(ctx, "seen")
	if err != nil {
		return 0, err
	}
	written := 0
	for _, p := range groups {
		// Only what changed since this Core's last flush.
		fresh := Pending{Tenant: p.Tenant}
		for i, k := range p.keys {
			if last, ok := l.seen.Load(k); ok && last.(int64) >= p.At[i].UnixMilli() {
				continue
			}
			fresh.IDs, fresh.At, fresh.keys = append(fresh.IDs, p.IDs[i]), append(fresh.At, p.At[i]), append(fresh.keys, k)
		}
		if len(fresh.IDs) == 0 {
			continue
		}
		if err := write(ctx, fresh); err != nil {
			return written, err
		}
		for i, k := range fresh.keys {
			l.seen.Store(k, fresh.At[i].UnixMilli())
		}
		written += len(fresh.IDs)
		l.stats.seenFlushed.Add(int64(len(fresh.IDs)))
	}
	// Forget what has expired from Valkey too.
	cutoff := time.Now().Add(-seenTTL).UnixMilli()
	l.seen.Range(func(k, v any) bool {
		if v.(int64) < cutoff {
			l.seen.Delete(k)
		}
		return true
	})
	return written, nil
}

// SampleBatching reports whether usage samples are batched now.
func (l *Layer) SampleBatching() bool {
	if l == nil {
		return false
	}
	s := l.settings()
	return s.Enabled && s.SampleBatchSeconds > 0 && l.usable()
}

// Sample keeps a usage sample of a Server (of tenant t) taken at at, for
// the next batched insert. It reports false when it did not: the caller
// then inserts it at once.
func (l *Layer) Sample(ctx context.Context, t tenant.ID, server string, at time.Time, value []byte) bool {
	if l == nil {
		return false
	}
	if !l.SampleBatching() || !t.Valid() || !identifier.MatchString(server) || len(value) > MaxAnswer {
		l.stats.sampleDirect.Add(1)
		return false
	}
	key := l.key("sample", t, strings.ToLower(server), strconv.FormatInt(at.UnixMilli(), 10))
	if !l.set(ctx, l.Data, key, l.seal(key, at, string(value)), sampleTTL) {
		l.stats.sampleDirect.Add(1)
		return false
	}
	l.stats.sampleBuffered.Add(1)
	return true
}

// FlushSamples inserts the kept samples, one call of write per tenant, and
// removes those written. Inserts must ignore a sample already there, so
// several Cores may flush at once.
func (l *Layer) FlushSamples(ctx context.Context, write func(ctx context.Context, p Pending) error) (int, error) {
	if l == nil || !l.usable() {
		return 0, nil
	}
	groups, err := l.collect(ctx, "sample")
	if err != nil {
		return 0, err
	}
	written := 0
	for _, p := range groups {
		if err := write(ctx, *p); err != nil {
			return written, err
		}
		for len(p.keys) > 0 {
			n := min(len(p.keys), 500)
			l.del(ctx, l.Data, p.keys[:n]...)
			p.keys = p.keys[n:]
		}
		written += len(p.IDs)
		l.stats.sampleFlushed.Add(int64(len(p.IDs)))
	}
	return written, nil
}

// Live state: values pages poll, kept for a short time in the cache's
// Valkey. Their source of truth stays in PostgreSQL; a missing value is
// read from there.

// LiveEnabled reports whether live state is served from Valkey now.
func (l *Layer) LiveEnabled() bool {
	if l == nil {
		return false
	}
	s := l.settings()
	return s.Enabled && s.LiveState && l.usable()
}

// LiveValue is a live value and when it was taken.
type LiveValue struct {
	At    time.Time
	Value []byte
}

// PutLive keeps a live value of tenant t under name and id for ttl.
func (l *Layer) PutLive(ctx context.Context, t tenant.ID, name, id string, at time.Time, value []byte, ttl time.Duration) bool {
	if !l.LiveEnabled() || !t.Valid() || len(value) > MaxAnswer || !l.room(ctx) {
		return false
	}
	key := l.key("live", t, name, l.mac(32, id))
	return l.set(ctx, l.Cache, key, l.seal(key, at, string(value)), ttl)
}

// Live reads the live values of ids; missing ones are left out.
func (l *Layer) Live(ctx context.Context, t tenant.ID, name string, ids []string) map[string]LiveValue {
	out := map[string]LiveValue{}
	if !l.LiveEnabled() || len(ids) == 0 {
		return out
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = l.key("live", t, name, l.mac(32, id))
	}
	values := l.mget(ctx, l.Cache, keys)
	for i, v := range values {
		raw, ok := v.(string)
		if !ok {
			continue
		}
		if at, value, ok := l.open(keys[i], raw); ok {
			out[ids[i]] = LiveValue{At: at, Value: []byte(value)}
		}
	}
	l.stats.liveHits.Add(int64(len(out)))
	l.stats.liveMisses.Add(int64(len(ids) - len(out)))
	return out
}

// DropLive forgets live values, after a change their source of truth made.
// It reports false when Valkey could not be told; the values then expire
// on their own.
func (l *Layer) DropLive(ctx context.Context, t tenant.ID, name string, ids ...string) bool {
	if l == nil || !l.usable() || len(ids) == 0 {
		return false
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = l.key("live", t, name, l.mac(32, id))
	}
	return l.del(ctx, l.Cache, keys...)
}
