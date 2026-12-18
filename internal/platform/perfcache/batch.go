package perfcache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
//
// Each kept value's key is also listed in a set per area (pending), so a
// flush reads what is waiting without looking through Valkey's keys.

// seenTTL keeps a last-seen time for flushes that are late; an agent seen
// again sets it again.
const seenTTL = 10 * time.Minute

// sampleTTL bounds how long an unflushed sample waits.
const sampleTTL = time.Hour

// pendingTTL keeps a waiting list while Cores flush it.
const pendingTTL = 2 * time.Hour

// maxPending bounds how many waiting values one flush reads.
const maxPending = 200000

// identifier is what an agent or Server ID in a key may look like: Core's
// IDs are UUIDs.
var identifier = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

func (l *Layer) pendingKey(area string) string { return l.Prefix + "perf:v1:pending:" + area }

// keep stores a batched value and lists its key as waiting.
func (l *Layer) keep(ctx context.Context, area, key, value string, ttl time.Duration) bool {
	if !l.set(ctx, l.Data, key, value, ttl) {
		return false
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := l.Data.Do(c, "SADD", l.pendingKey(area), key)
	l.failed(context.Background(), err)
	if err != nil {
		// Not listed, so no flush would find it: the caller writes it.
		l.del(ctx, l.Data, key)
		return false
	}
	return true
}

// unlist removes keys from an area's waiting list.
func (l *Layer) unlist(ctx context.Context, area string, keys []string) {
	for len(keys) > 0 {
		n := min(len(keys), 500)
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		_, err := l.Data.Do(c, append([]string{"SREM", l.pendingKey(area)}, keys[:n]...)...)
		cancel()
		l.failed(context.Background(), err)
		keys = keys[n:]
	}
}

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
	if !l.keep(ctx, "seen", key, l.seal(key, at, ""), seenTTL) {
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

// one is the i-th row of p alone.
func (p Pending) one(i int) Pending {
	o := Pending{Tenant: p.Tenant, IDs: []string{p.IDs[i]}, At: []time.Time{p.At[i]}, keys: []string{p.keys[i]}}
	if p.Values != nil {
		o.Values = [][]byte{p.Values[i]}
	}
	return o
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

// collect reads every waiting value of an area, grouped by tenant. Keys
// whose value is gone (expired, or unreadable) leave the waiting list.
func (l *Layer) collect(ctx context.Context, area string) ([]*Pending, error) {
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	v, err := l.Data.Do(c, "SMEMBERS", l.pendingKey(area))
	if err == nil {
		// The list ends when no Core flushes it any more, as do the values
		// it names.
		_, err = l.Data.Do(c, "PEXPIRE", l.pendingKey(area), strconv.FormatInt(pendingTTL.Milliseconds(), 10))
	}
	cancel()
	if err != nil {
		l.failed(ctx, err)
		return nil, err
	}
	list, _ := v.([]any)
	keys := make([]string, 0, min(len(list), maxPending))
	for _, k := range list {
		if s, ok := k.(string); ok && len(keys) < maxPending {
			keys = append(keys, s)
		}
	}
	byTenant := map[tenant.ID]*Pending{}
	var order []*Pending
	var gone []string
	for len(keys) > 0 {
		n := min(len(keys), 500)
		chunk := keys[:n]
		keys = keys[n:]
		values := l.mget(ctx, l.Data, chunk)
		if values == nil {
			break
		}
		for i, v := range values {
			raw, ok := v.(string)
			if !ok {
				gone = append(gone, chunk[i])
				continue
			}
			t, parts, ok := l.parseKey(area, chunk[i])
			if !ok || !identifier.MatchString(parts[0]) {
				gone = append(gone, chunk[i])
				continue
			}
			at, value, ok := l.open(chunk[i], raw)
			if !ok {
				gone = append(gone, chunk[i])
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
	l.unlist(ctx, area, gone)
	return order, nil
}

// FlushSeen writes the last-seen times kept since this Core last wrote
// them, one call of write per tenant. write returns the agents it wrote;
// only those count as written, so an agent it skipped is offered again.
// Writes are idempotent (write keeps the later time), so several Cores may
// flush at once. One tenant's failure does not stop the others. It returns
// how many times were written and the first error.
func (l *Layer) FlushSeen(ctx context.Context, write func(ctx context.Context, p Pending) ([]string, error)) (int, error) {
	if l == nil || !l.usable() {
		return 0, nil
	}
	groups, err := l.collect(ctx, "seen")
	if err != nil {
		return 0, err
	}
	written := 0
	var first error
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
		done, err := write(ctx, fresh)
		if err != nil {
			l.stats.seenFailed.Add(1)
			if first == nil {
				first = err
			}
			continue
		}
		ok := map[string]bool{}
		for _, id := range done {
			ok[strings.ToLower(id)] = true
		}
		for i, k := range fresh.keys {
			if ok[strings.ToLower(fresh.IDs[i])] {
				l.seen.Store(k, fresh.At[i].UnixMilli())
				written++
			}
		}
	}
	l.stats.seenFlushed.Add(int64(written))
	// Forget what has expired from Valkey too.
	cutoff := time.Now().Add(-seenTTL).UnixMilli()
	l.seen.Range(func(k, v any) bool {
		if v.(int64) < cutoff {
			l.seen.Delete(k)
		}
		return true
	})
	return written, first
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
// then inserts it at once. The caller checks the sample first: a flush
// inserts many at once.
func (l *Layer) Sample(ctx context.Context, t tenant.ID, server string, at time.Time, value []byte) bool {
	if l == nil {
		return false
	}
	if !l.SampleBatching() || !t.Valid() || !identifier.MatchString(server) || len(value) > MaxAnswer {
		l.stats.sampleDirect.Add(1)
		return false
	}
	key := l.key("sample", t, strings.ToLower(server), strconv.FormatInt(at.UnixMilli(), 10)+"-"+nonce())
	if !l.keep(ctx, "sample", key, l.seal(key, at, string(value)), sampleTTL) {
		l.stats.sampleDirect.Add(1)
		return false
	}
	l.stats.sampleBuffered.Add(1)
	return true
}

func nonce() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// FlushSamples inserts the kept samples, one call of write per tenant, and
// removes those written. When a tenant's batch fails, its samples are
// inserted one by one and a sample that still fails is dropped (counted as
// SampleDropped), so one bad sample never holds back the others; one
// tenant's failure does not stop the next. Inserts must ignore a sample
// already there, so several Cores may flush at once.
func (l *Layer) FlushSamples(ctx context.Context, write func(ctx context.Context, p Pending) error) (int, error) {
	if l == nil || !l.usable() {
		return 0, nil
	}
	groups, err := l.collect(ctx, "sample")
	if err != nil {
		return 0, err
	}
	written := 0
	var first error
	for _, p := range groups {
		var done []string
		if err := write(ctx, *p); err == nil {
			done = p.keys
			written += len(p.IDs)
		} else {
			if first == nil {
				first = err
			}
			for i := range p.IDs {
				if ctx.Err() != nil {
					break
				}
				if write(ctx, p.one(i)) == nil {
					written++
				} else {
					l.stats.sampleDropped.Add(1)
				}
				// Written or not writable: either way it does not wait.
				done = append(done, p.keys[i])
			}
		}
		for rest := done; len(rest) > 0; {
			n := min(len(rest), 500)
			l.del(ctx, l.Data, rest[:n]...)
			rest = rest[n:]
		}
		l.unlist(ctx, "sample", done)
	}
	l.stats.sampleFlushed.Add(int64(written))
	return written, first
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

// Live reads the live values of ids taken within maxAge; missing ones, and
// older ones (a value written late), are left out.
func (l *Layer) Live(ctx context.Context, t tenant.ID, name string, ids []string, maxAge time.Duration) map[string]LiveValue {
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
		if at, value, ok := l.open(keys[i], raw); ok && time.Since(at) <= maxAge {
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

// liveTokenTTL keeps a live generation; a lost one is replaced, and no
// value made under the old one is read again.
const liveTokenTTL = time.Hour

// LiveGeneration is the current generation of a tenant's live value name
// (such as its active alerts). A reader takes it before reading the source
// of truth and keeps what it read under it (id plus generation); a change
// replaces it (NewLiveGeneration), so a reader that read before the change
// and writes after it writes where nobody reads. ok is false when Valkey
// does not answer.
func (l *Layer) LiveGeneration(ctx context.Context, t tenant.ID, name string) (string, bool) {
	if !l.LiveEnabled() || !t.Valid() {
		return "", false
	}
	key := l.key("livegen", t, name)
	if v, ok := l.get(ctx, l.Cache, key); ok && v != "" {
		return v, true
	}
	if !l.usable() {
		return "", false
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	_, err := l.Cache.Do(c, "SET", key, newToken(), "NX", "PX", strconv.FormatInt(liveTokenTTL.Milliseconds(), 10))
	cancel()
	if err != nil {
		l.failed(ctx, err)
		return "", false
	}
	v, ok := l.get(ctx, l.Cache, key)
	return v, ok && v != ""
}

// NewLiveGeneration replaces a live value name's generation after a change
// to its source of truth. It reports false when Valkey could not be told;
// values then end with their lifetime.
func (l *Layer) NewLiveGeneration(ctx context.Context, t tenant.ID, name string) bool {
	if l == nil || l.Cache == nil || !t.Valid() {
		return false
	}
	return l.set(ctx, l.Cache, l.key("livegen", t, name), newToken(), liveTokenTTL)
}
