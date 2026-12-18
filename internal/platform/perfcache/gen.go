package perfcache

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
// A token is a number (the time it was made, in milliseconds, and always
// above the token it replaces) with a keyed hash of the area and number, so
// nobody without the master key can make one. Each Core remembers the
// highest number it saw per area and refuses a lower one: someone who
// writes Valkey cannot put back an older token to bring back results from
// before a change. Tokens live in Core's own Valkey (Data), which does not
// evict, and have no expiry; a lost token is made again with a newer time.

// AccessArea is the generation of people's permissions: groups, rights,
// role assignments, resource permissions, roles, access settings and the
// members of tenants, workspaces and websites. It is one for every tenant.
const AccessArea = "access"

// SearchArea is the generation of search results.
const SearchArea = "search"

// allArea is replaced when Core cannot follow what changed (it started,
// Valkey was down, the live channel missed events): every kept result
// depends on it.
const allArea = "all"

func (l *Layer) genKey(area string) string { return l.Prefix + "perf:v1:gen:" + area }

// scopedAreas are the generations a result of tenant t in areas depends
// on: every result depends on allArea; access is one for every tenant;
// other areas have a generation per tenant ("t<id>:<area>") and one for
// every tenant ("*:<area>", replaced by a change on the platform).
func scopedAreas(t tenant.ID, areas []string) []string {
	out := []string{allArea}
	for _, a := range areas {
		switch a {
		case allArea:
		case AccessArea:
			out = append(out, AccessArea)
		default:
			out = append(out, "*:"+a, "t"+t.String()+":"+a)
		}
	}
	return out
}

// bumpAreas are the generations a change of tenant t in areas replaces: a
// change in a tenant replaces that tenant's and the platform's (which reads
// every tenant's rows); a change on the platform replaces every tenant's.
func bumpAreas(t tenant.ID, areas []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(a string) {
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	for _, a := range areas {
		switch {
		case a == allArea || a == AccessArea:
			add(a)
		case !t.Valid() || t == tenant.Platform:
			add("*:" + a)
		default:
			add("t" + t.String() + ":" + a)
			add("t" + tenant.Platform.String() + ":" + a)
		}
	}
	return out
}

// tokens reads the current tokens of (scoped) areas, creating those that
// do not exist yet. It reports false when they cannot be trusted: Valkey
// does not answer, or this Core has a replacement it could not write yet.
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
			_, err := l.Data.Do(c, "SET", keys[i], l.genToken(areas[i], l.nextNumber(areas[i])), "NX")
			cancel()
			if err != nil {
				l.failed(ctx, err)
				return nil, false
			}
			if s, _ = l.get(ctx, l.Data, keys[i]); s == "" {
				return nil, false
			}
		}
		if !l.current(areas[i], s) {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

// genToken is area's generation numbered n: the number, a random nonce and
// a keyed hash of the area, number and nonce.
func (l *Layer) genToken(area string, n int64) string {
	num := strconv.FormatInt(n, 10)
	nonce := newToken()[:16]
	return num + "." + nonce + "." + l.mac(32, "generation", area, num, nonce)
}

// current checks a token read for area: made with the master key, and not
// older than the newest this Core saw. A newer one becomes the newest.
func (l *Layer) current(area, token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		l.stats.rejected.Add(1)
		return false
	}
	n, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || !hmac.Equal([]byte(parts[2]), []byte(l.mac(32, "generation", area, parts[0], parts[1]))) {
		l.stats.rejected.Add(1)
		return false
	}
	for {
		v, _ := l.newest.LoadOrStore(area, n)
		seen := v.(int64)
		if n < seen {
			// An older token put back: nothing computed under it is served.
			l.stats.rejected.Add(1)
			return false
		}
		if n == seen || l.newest.CompareAndSwap(area, seen, n) {
			return true
		}
	}
}

// nextNumber is the number of a new token for area: now, and above every
// token this Core saw.
func (l *Layer) nextNumber(area string) int64 {
	n := time.Now().UnixMilli()
	if v, ok := l.newest.Load(area); ok && v.(int64) >= n {
		n = v.(int64) + 1
	}
	return n
}

// Bump replaces the generations of areas for the tenant of ctx, so results
// computed before are no longer served (see BumpFor).
func (l *Layer) Bump(ctx context.Context, areas ...string) bool {
	return l.BumpFor(ctx, tenant.Of(ctx), areas...)
}

// BumpFor replaces the generations of areas for tenant t. When Valkey does
// not answer, or is known to be down, the replacement is kept without
// waiting and retried (RetryBumps), and until it is written this Core
// serves no kept result; results on other Cores end with their lifetime.
func (l *Layer) BumpFor(ctx context.Context, t tenant.ID, areas ...string) bool {
	if l == nil || len(areas) == 0 {
		return true
	}
	scoped := bumpAreas(t, areas)
	if l.Data == nil || !l.usable() {
		l.bumps.add(scoped)
		return false
	}
	ok := l.writeTokens(ctx, scoped)
	if !ok {
		l.bumps.add(scoped)
	}
	return ok
}

// BumpAll replaces every generation: when Core starts, and when it cannot
// follow what changed.
func (l *Layer) BumpAll(ctx context.Context) bool {
	return l.BumpFor(ctx, tenant.Platform, allArea, AccessArea)
}

// AllAreas are the areas BumpFor replaces to end every kept result.
func AllAreas() []string { return []string{allArea, AccessArea} }

func (l *Layer) writeTokens(ctx context.Context, areas []string) bool {
	// Learn the current tokens first, so the new ones are above them even
	// when another Core's clock runs ahead.
	keys := make([]string, len(areas))
	for i, a := range areas {
		keys[i] = l.genKey(a)
	}
	for i, v := range l.mget(context.WithoutCancel(ctx), l.Data, keys) {
		if s, _ := v.(string); s != "" {
			l.current(areas[i], s)
		}
	}
	args := []string{"MSET"}
	for _, a := range areas {
		token := l.genToken(a, l.nextNumber(a))
		l.current(a, token)
		args = append(args, l.genKey(a), token)
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := l.Data.Do(c, args...)
	l.failed(context.Background(), err)
	if err == nil {
		l.stats.bumps.Add(int64(len(areas)))
	}
	return err == nil
}

// RetryBumps writes the replacements a failed Bump kept. The performance
// module calls it every second. They stay pending (so nothing kept is
// served) until the write succeeded.
func (l *Layer) RetryBumps(ctx context.Context) {
	if l == nil || l.Data == nil {
		return
	}
	areas, seq := l.bumps.snapshot()
	if len(areas) == 0 {
		return
	}
	if l.writeTokens(ctx, areas) {
		l.bumps.done(areas, seq)
	}
}

// pendingBumps are replacements not written yet, each with the sequence of
// its latest addition, so one added again while a retry runs stays.
type pendingBumps struct {
	mu    sync.Mutex
	seq   uint64
	areas map[string]uint64
}

func (p *pendingBumps) add(areas []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.areas == nil {
		p.areas = map[string]uint64{}
	}
	p.seq++
	for _, a := range areas {
		p.areas[a] = p.seq
	}
}

func (p *pendingBumps) snapshot() ([]string, uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.areas))
	for a := range p.areas {
		out = append(out, a)
	}
	return out, p.seq
}

// done removes areas written, unless added again after the snapshot seq.
func (p *pendingBumps) done(areas []string, seq uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range areas {
		if s, ok := p.areas[a]; ok && s <= seq {
			delete(p.areas, a)
		}
	}
}

func (p *pendingBumps) pending() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.areas) > 0
}

// accessLayer is the layer AccessChanged bumps (Use).
var accessLayer atomic.Pointer[Layer]

// Use makes l the layer AccessChanged bumps; Core calls it once.
func Use(l *Layer) { accessLayer.Store(l) }

// AccessChanged ends every kept copy of people's permissions, and every
// kept page (which depend on them). Every function that commits a change
// to groups, members, permissions, role templates and their assignments,
// access settings or the members of tenants, workspaces and websites calls
// it after its commit, whoever calls the function (an API request, a Flow
// node, the assistant, a single sign-on return, a leader loop).
func AccessChanged(ctx context.Context) {
	accessLayer.Load().Bump(context.WithoutCancel(ctx), AccessArea)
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
	// Only page reads (GET and HEAD, marked by Writes) are served kept
	// results: a change, and every check in the background (jobs, live
	// streams), reads PostgreSQL.
	if !s.Enabled || ttl <= 0 || IsFresh(ctx) || ctx.Value(pageKey) != true {
		if IsFresh(ctx) {
			l.stats.bypasses.Add(1)
		}
		return direct()
	}
	t := tenant.Of(ctx)
	toks, ok := l.tokens(ctx, scopedAreas(t, areas))
	if !ok {
		return direct()
	}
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

// Changed replaces the generations of areas for tenant t on the layer Core
// uses (Use), for changes made outside a request: a search index batch, a
// background import.
func Changed(ctx context.Context, t tenant.ID, areas ...string) {
	accessLayer.Load().BumpFor(context.WithoutCancel(ctx), t, areas...)
}
