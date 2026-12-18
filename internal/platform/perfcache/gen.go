package perfcache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"wemanageit/internal/platform/tenant"
)

// Generations say whether a computed result is still current. Each area
// (permissions, a roll-up such as the vulnerability overview, search) has a
// generation token in Valkey; a result is stored with the tokens it was
// computed under and served only while they are unchanged. Every change
// that can affect an area replaces its token (Bump) before the change's
// response is sent, so no result computed before it is served afterwards.
//
// Tokens are random, never counters, so a token that was lost (Valkey
// restarted) never comes back and matches an old result. They live in
// Core's own Valkey (Data), which does not evict, and have no expiry.

// AccessArea is the generation of people's permissions: groups, rights,
// role assignments, resource permissions, roles and tenant memberships.
const AccessArea = "access"

// SearchArea is the generation of search results, replaced by every change.
const SearchArea = "search"

func (l *Layer) genKey(area string) string { return l.Prefix + "perf:v1:gen:" + area }

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// tokens reads the current tokens of areas, creating those that do not
// exist yet. It reports false when they cannot be trusted: Valkey does not
// answer, or this Core has a replacement it could not write yet.
func (l *Layer) tokens(ctx context.Context, areas []string) ([]string, bool) {
	if l == nil || !l.usable() || l.bumps.pending() {
		return nil, false
	}
	keys := make([]string, len(areas))
	for i, a := range areas {
		keys[i] = l.genKey(a)
	}
	list := l.mget(ctx, l.Data, keys)
	if list == nil {
		return nil, false
	}
	out := make([]string, len(areas))
	for i, v := range list {
		s, _ := v.(string)
		if s == "" {
			// First use: one Core sets it; the others read what it set.
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			_, err := l.Data.Do(c, "SET", keys[i], newToken(), "NX")
			cancel()
			if err != nil {
				l.failed(err)
				return nil, false
			}
			if s, _ = l.get(ctx, l.Data, keys[i]); s == "" {
				return nil, false
			}
		}
		out[i] = s
	}
	return out, true
}

// Bump replaces the tokens of areas, so results computed before are no
// longer served. When Valkey does not answer, the replacement is kept and
// retried (RetryBumps), and until it is written this Core serves no
// computed result; results on other Cores end with their lifetime.
func (l *Layer) Bump(ctx context.Context, areas ...string) bool {
	if l == nil || len(areas) == 0 {
		return true
	}
	if l.Data == nil {
		return false
	}
	ok := l.writeTokens(ctx, areas)
	if !ok {
		l.bumps.add(areas)
	}
	return ok
}

func (l *Layer) writeTokens(ctx context.Context, areas []string) bool {
	args := []string{"MSET"}
	for _, a := range areas {
		args = append(args, l.genKey(a), newToken())
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := l.Data.Do(c, args...)
	l.failed(err)
	if err == nil {
		l.stats.bumps.Add(int64(len(areas)))
	}
	return err == nil
}

// RetryBumps writes the replacements a failed Bump kept. The performance
// module calls it every second.
func (l *Layer) RetryBumps(ctx context.Context) {
	if l == nil {
		return
	}
	areas := l.bumps.take()
	if len(areas) == 0 {
		return
	}
	if !l.writeTokens(ctx, areas) {
		l.bumps.add(areas)
	}
}

// pendingBumps are replacements not written yet.
type pendingBumps struct {
	mu    sync.Mutex
	areas map[string]bool
}

func (p *pendingBumps) add(areas []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.areas == nil {
		p.areas = map[string]bool{}
	}
	for _, a := range areas {
		p.areas[a] = true
	}
}

func (p *pendingBumps) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.areas))
	for a := range p.areas {
		out = append(out, a)
	}
	p.areas = nil
	return out
}

func (p *pendingBumps) pending() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.areas) > 0
}

// computed is a stored result with the tokens it was computed under.
type computed struct {
	Tokens []string `json:"t"`
	Value  []byte   `json:"v"`
}

// Computed answers a result derived from Core's own data (a person's
// permissions, a roll-up, a search): from Valkey while the tokens of areas
// are those it was computed under and its lifetime (kind's) has not run
// out, otherwise from fn. fn returns the result and, when it holds
// something that expires (a grant with an end), the time it does, which
// ends the cached copy too. parts name the result within the tenant of ctx
// (a person, a query); they end up in the key only as a keyed hash.
//
// Anything wrong (Valkey down, a token not readable, a value that does not
// open) reads fn: the cache never decides anything PostgreSQL would not.
func (l *Layer) Computed(ctx context.Context, kind Kind, areas, parts []string, fn func(context.Context) ([]byte, time.Time, error)) ([]byte, error) {
	direct := func() ([]byte, error) { v, _, err := fn(ctx); return v, err }
	if l == nil {
		return direct()
	}
	s := l.settings()
	ttl := s.lifetime(kind)
	if !s.Enabled || ttl <= 0 || IsFresh(ctx) {
		if IsFresh(ctx) {
			l.stats.bypasses.Add(1)
		}
		return direct()
	}
	toks, ok := l.tokens(ctx, areas)
	if !ok {
		return direct()
	}
	t := tenant.Of(ctx)
	key := l.key("cmp", t, string(kind), l.mac(32, append([]string{t.String(), tenant.Role(ctx)}, parts...)...))
	if raw, ok := l.get(ctx, l.Cache, key); ok {
		if at, v, ok := l.open(key, raw); ok && time.Since(at) < ttl {
			var c computed
			if json.Unmarshal([]byte(v), &c) == nil && sameTokens(c.Tokens, toks) {
				l.stats.hit(kind)
				return c.Value, nil
			}
		}
	}
	l.stats.miss(kind)
	v, until, err := fn(ctx)
	if err != nil || len(v) > MaxAnswer || !l.room(ctx) {
		return v, err
	}
	keep := ttl
	if !until.IsZero() {
		if left := time.Until(until); left < keep {
			keep = left
		}
	}
	if keep > 0 {
		raw, _ := json.Marshal(computed{Tokens: toks, Value: v})
		l.set(ctx, l.Cache, key, l.seal(key, time.Now(), string(raw)), keep)
	}
	return v, nil
}

func sameTokens(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// MaxPermissionLifetime bounds how long a person's permissions are kept.
const MaxPermissionLifetime = 30

// lifetimeBound is the most a kind's lifetime may be.
func lifetimeBound(k Kind) int {
	if k == Permissions {
		return MaxPermissionLifetime
	}
	return MaxLifetime
}
