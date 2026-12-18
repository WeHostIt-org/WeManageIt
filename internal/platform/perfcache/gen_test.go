package perfcache

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func computedFn(calls *atomic.Int64, v string, until time.Time) func(context.Context) ([]byte, time.Time, error) {
	return func(context.Context) ([]byte, time.Time, error) {
		calls.Add(1)
		return []byte(v), until, nil
	}
}

// flaky fails every command while off is set.
type flaky struct {
	Doer
	off atomic.Bool
}

func (f *flaky) Do(ctx context.Context, args ...string) (any, error) {
	if f.off.Load() {
		return nil, errors.New("connection refused")
	}
	return f.Doer.Do(ctx, args...)
}

func TestComputedKeptUntilItsAreaChanges(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	ctx := Page(tenant.With(context.Background(), 4))
	var calls atomic.Int64
	areas := []string{AccessArea}
	for i := 0; i < 3; i++ {
		if v, err := l.Computed(ctx, Permissions, areas, []string{"u1"}, computedFn(&calls, "rights", time.Time{})); err != nil || string(v) != "rights" {
			t.Fatalf("read %d: %q %v", i, v, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("computed %d times, want once", calls.Load())
	}
	// A change to anyone's access ends every kept copy at once.
	if !l.Bump(ctx, AccessArea) {
		t.Fatal("bump failed")
	}
	if v, _ := l.Computed(ctx, Permissions, areas, []string{"u1"}, computedFn(&calls, "fewer", time.Time{})); string(v) != "fewer" || calls.Load() != 2 {
		t.Fatalf("after a change: %q, %d calls", v, calls.Load())
	}
	// Another area's change leaves it.
	l.Bump(ctx, "costs")
	if _, _ = l.Computed(ctx, Permissions, areas, []string{"u1"}, computedFn(&calls, "x", time.Time{})); calls.Load() != 2 {
		t.Fatal("an unrelated change dropped the kept copy")
	}
}

func TestComputedApartByTenantRoleAndPerson(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	var calls atomic.Int64
	base := Page(tenant.With(context.Background(), 4))
	read := func(ctx context.Context, who, v string) string {
		out, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{who}, computedFn(&calls, v, time.Time{}))
		return string(out)
	}
	read(base, "u1", "t4")
	if got := read(Page(tenant.With(context.Background(), 5)), "u1", "t5"); got != "t5" {
		t.Fatalf("tenant 5 read tenant 4's copy: %q", got)
	}
	if got := read(tenant.WithRole(base, "viewer"), "u1", "viewer"); got != "viewer" {
		t.Fatalf("a viewer read the copy made for another role: %q", got)
	}
	if got := read(base, "u2", "u2"); got != "u2" {
		t.Fatalf("one person read another's copy: %q", got)
	}
}

func TestComputedEndsWithItsSoonestExpiry(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	ctx := Page(context.Background())
	var calls atomic.Int64
	until := time.Now().Add(150 * time.Millisecond)
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "temporary", until))
	time.Sleep(250 * time.Millisecond)
	if v, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "after", time.Time{})); string(v) != "after" {
		t.Fatalf("a grant that ended was still served: %q", v)
	}
	// Already over: not kept at all.
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u3"}, computedFn(&calls, "over", time.Now().Add(-time.Second)))
	n := calls.Load()
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u3"}, computedFn(&calls, "over", time.Time{}))
	if calls.Load() != n+1 {
		t.Fatal("a result that had already ended was kept")
	}
}

func TestComputedFailsClosedWhenValkeyIsDown(t *testing.T) {
	l, srv, _ := layer(t, Defaults())
	ctx := Page(context.Background())
	var calls atomic.Int64
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "old", time.Time{}))
	srv.Close()
	for i := 0; i < 2; i++ {
		if v, err := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "live", time.Time{})); err != nil || string(v) != "live" {
			t.Fatalf("Valkey down: %q %v", v, err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want every read from PostgreSQL", calls.Load())
	}
}

func TestBumpThatFailsStopsServingUntilWritten(t *testing.T) {
	l, _, client := layer(t, Defaults())
	f := &flaky{Doer: client}
	l.Cache, l.Data = f, f
	ctx := Page(context.Background())
	var calls atomic.Int64
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "before", time.Time{}))
	f.off.Store(true)
	if l.Bump(ctx, AccessArea) {
		t.Fatal("bump reported success with Valkey down")
	}
	f.off.Store(false)
	l.down.Store(0)
	// Valkey answers again, but the replacement is not written yet: this
	// Core must not serve the copy made before the change.
	if v, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "after", time.Time{})); string(v) != "after" {
		t.Fatalf("served %q before the change's bump was written", v)
	}
	if !l.Stats().PendingBumps {
		t.Fatal("pending bump not reported")
	}
	l.RetryBumps(ctx)
	if l.Stats().PendingBumps {
		t.Fatal("retry did not write the bump")
	}
	if v, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "after", time.Time{})); string(v) != "after" {
		t.Fatalf("after the retried bump: %q", v)
	}
}

func TestLostGenerationNeverMatchesOldCopies(t *testing.T) {
	l, _, client := layer(t, Defaults())
	ctx := Page(context.Background())
	var calls atomic.Int64
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "old", time.Time{}))
	// Valkey lost the generation (a restart without persistence): a new
	// random one is made, which no kept copy carries.
	if _, err := client.Do(ctx, "DEL", l.genKey(AccessArea)); err != nil {
		t.Fatal(err)
	}
	if v, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "new", time.Time{})); string(v) != "new" {
		t.Fatalf("an old copy matched a new generation: %q", v)
	}
}

func TestPermissionLifetimeBound(t *testing.T) {
	s := Defaults()
	s.Lifetimes[Permissions] = MaxPermissionLifetime + 1
	if err := s.Validate(); err == nil {
		t.Fatal("a permissions lifetime above the bound was accepted")
	}
	s.Lifetimes[Permissions] = MaxPermissionLifetime
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestWritesBumpAfterChanges(t *testing.T) {
	l, _, client := layer(t, Defaults())
	ctx := context.Background()
	token := func(area string) string {
		v, _ := client.Do(ctx, "GET", l.genKey(area))
		s, _ := v.(string)
		return s
	}
	watch := []string{AccessArea, "t2:costs", "t1:costs", "t3:costs", "t2:vulnerabilities"}
	read := func() []string {
		out := make([]string, len(watch))
		for i, a := range watch {
			out[i] = token(a)
		}
		return out
	}
	l.tokens(ctx, watch)
	status, user, streamed := 200, "u1", false
	var during string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if streamed {
			w.WriteHeader(status)
			w.(http.Flusher).Flush()
			// The change commits after the response started.
			during = token("t2:costs")
			return
		}
		w.WriteHeader(status)
	})
	// As in Core: the person and tenant are known inside authentication.
	h := l.Writes(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := tenant.With(r.Context(), 2)
		if user != "" {
			c = platform.WithUser(c, platform.User{ID: user})
		}
		Note(inner).ServeHTTP(w, r.WithContext(c))
	}))
	do := func(method, path string) {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
	}
	before := read()
	do("GET", "/api/costs/summary")
	if got := read(); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Fatal("a read replaced generations")
	}
	do("POST", "/api/costs/budgets")
	got := read()
	if got[0] != before[0] {
		t.Fatal("a cost change replaced access (people's permissions change at their source)")
	}
	if got[1] == before[1] || got[2] == before[2] {
		t.Fatal("a cost change in tenant 2 did not replace tenant 2's and the platform's costs")
	}
	if got[3] != before[3] || got[4] != before[4] {
		t.Fatal("a cost change replaced another tenant's or another area's generation")
	}
	// Refused, failed or anonymous requests change nothing.
	for _, c := range []struct {
		status int
		user   string
	}{{401, "u1"}, {400, "u1"}, {403, "u1"}, {404, "u1"}, {429, "u1"}, {200, ""}} {
		status, user = c.status, c.user
		before = read()
		do("DELETE", "/api/costs/budgets/1")
		if got := read(); strings.Join(got, ",") != strings.Join(before, ",") {
			t.Fatalf("a %d request (user %q) replaced generations", c.status, c.user)
		}
	}
	status, user = 200, "u1"
	before = read()
	do("POST", "/api/observe/query")
	if got := read(); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Fatal("a read-only query replaced generations")
	}
	// A streamed change is replaced again once the handler returned.
	streamed = true
	do("POST", "/api/costs/imports")
	if token("t2:costs") == during {
		t.Fatal("a change committed after its stream started was not announced")
	}
}

func TestKeptOnlyForPageReadsAndPerTenant(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	var calls atomic.Int64
	read := func(ctx context.Context, v string) string {
		out, _ := l.Computed(ctx, Rollups, []string{"costs"}, []string{"q"}, computedFn(&calls, v, time.Time{}))
		return string(out)
	}
	// Background work (no page mark) always computes.
	bg := tenant.With(context.Background(), 4)
	read(bg, "a")
	read(bg, "a")
	if calls.Load() != 2 {
		t.Fatal("a kept result was served to background work")
	}
	t4, t5, platformCtx := Page(tenant.With(context.Background(), 4)), Page(tenant.With(context.Background(), 5)), Page(tenant.With(context.Background(), tenant.Platform))
	read(t4, "t4")
	read(t5, "t5")
	read(platformCtx, "p")
	n := calls.Load()
	// A change in tenant 4 ends tenant 4's and the platform's copies, not
	// tenant 5's.
	l.BumpFor(context.Background(), 4, "costs")
	read(t4, "t4b")
	read(t5, "t5b")
	read(platformCtx, "pb")
	if calls.Load() != n+2 {
		t.Fatalf("after a tenant 4 change: %d computed, want 2 (tenant 4 and the platform)", calls.Load()-n)
	}
	if read(t5, "x") != "t5" {
		t.Fatal("tenant 5's copy was dropped by tenant 4's change")
	}
	// A change on the platform ends every tenant's.
	n = calls.Load()
	l.BumpFor(context.Background(), tenant.Platform, "costs")
	read(t4, "c")
	read(t5, "c")
	if calls.Load() != n+2 {
		t.Fatal("a platform change did not end every tenant's copy")
	}
	// BumpAll ends everything.
	n = calls.Load()
	l.BumpAll(context.Background())
	read(t4, "d")
	if calls.Load() != n+1 {
		t.Fatal("BumpAll left a kept copy")
	}
}

func TestOutageAndRetryFailClosed(t *testing.T) {
	l, _, client := layer(t, Defaults())
	f := &flaky{Doer: client}
	l.Cache, l.Data = f, f
	ctx := Page(context.Background())
	var calls atomic.Int64
	read := func(v string) string {
		out, _ := l.Computed(ctx, Rollups, []string{"costs"}, []string{"q"}, computedFn(&calls, v, time.Time{}))
		return string(out)
	}
	read("before")
	// Valkey stops answering: changes made meanwhile are not announced, so
	// every generation is pending until it is back.
	f.off.Store(true)
	read("down")
	if !l.Stats().PendingBumps {
		t.Fatal("an outage did not make every generation pending")
	}
	// A bump while it is known to be down does not wait for it.
	start := time.Now()
	l.Bump(ctx, "costs")
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("a bump waited on a Valkey known to be down")
	}
	f.off.Store(false)
	l.down.Store(0)
	if read("back") != "back" {
		t.Fatal("a kept copy was served while bumps were pending")
	}
	// A retry that fails keeps them pending.
	f.off.Store(true)
	l.RetryBumps(ctx)
	f.off.Store(false)
	l.down.Store(0)
	if !l.Stats().PendingBumps {
		t.Fatal("a failed retry cleared the pending bumps")
	}
	l.RetryBumps(ctx)
	if l.Stats().PendingBumps {
		t.Fatal("a successful retry left them pending")
	}
	if read("fresh") != "fresh" {
		t.Fatal("the copy from before the outage was served")
	}
	// One added again while a retry runs stays pending.
	var p pendingBumps
	p.add([]string{"a"})
	areas, seq := p.snapshot()
	p.add([]string{"a"})
	p.done(areas, seq)
	if !p.pending() {
		t.Fatal("a bump added during a retry was dropped")
	}
}

func TestLifetimesClampedWhenRead(t *testing.T) {
	s := Defaults()
	s.Lifetimes[Permissions] = 3600
	s.Lifetimes[Proxmox] = 9999
	s.Lifetimes[Search] = -5
	n := s.Normalize()
	if n.Lifetimes[Permissions] != MaxPermissionLifetime || n.Lifetimes[Proxmox] != MaxProxmoxLifetime || n.Lifetimes[Search] != 0 {
		t.Fatalf("not clamped: %v", n.Lifetimes)
	}
}
func TestResponsesKeptPerPersonUntilChanged(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	var calls atomic.Int64
	body := `{"n":1}`
	status := 200
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	h := Middleware(l.Responses(inner))
	get := func(user, path string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		r = r.WithContext(tenant.With(r.Context(), 2))
		if user != "" {
			r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: user, Role: "operator"}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	get("u1", "/api/vulnerabilities")
	w := get("u1", "/api/vulnerabilities")
	if calls.Load() != 1 || w.Body.String() != body || w.Header().Get("X-WMI-Cache") != "hit" {
		t.Fatalf("second read: %d calls, %q", calls.Load(), w.Body.String())
	}
	get("u2", "/api/vulnerabilities")
	if calls.Load() != 2 {
		t.Fatal("one person was served another's page")
	}
	get("u1", "/api/vulnerabilities?server=3")
	if calls.Load() != 3 {
		t.Fatal("a different query was served the same page")
	}
	get("u1", "/api/vulnerabilities", RefreshHeader, "1")
	if calls.Load() != 4 {
		t.Fatal("a refresh was served from the cache")
	}
	l.Bump(context.Background(), "vulnerabilities")
	body = `{"n":2}`
	if w := get("u1", "/api/vulnerabilities"); w.Body.String() != body {
		t.Fatalf("after a change: %q", w.Body.String())
	}
	// Not signed in, not a kept route, or not a 200: never kept.
	get("", "/api/vulnerabilities")
	get("", "/api/vulnerabilities")
	if calls.Load() != 7 {
		t.Fatalf("an anonymous read was kept (%d calls)", calls.Load())
	}
	get("u1", "/api/environments")
	get("u1", "/api/environments")
	if calls.Load() != 9 {
		t.Fatal("a route that is not a roll-up was kept")
	}
	status = 500
	get("u1", "/api/costs/summary")
	status = 200
	if w := get("u1", "/api/costs/summary"); w.Header().Get("X-WMI-Cache") == "hit" {
		t.Fatal("an error was kept")
	}
}

func TestAreasFor(t *testing.T) {
	has := func(list []string, s string) bool {
		for _, x := range list {
			if x == s {
				return true
			}
		}
		return false
	}
	a := AreasFor("/vulnerabilities/findings")
	if !has(a, "vulnerabilities") || !has(a, "compliance") || !has(a, SearchArea) || has(a, "costs") {
		t.Fatalf("AreasFor(findings) = %v", a)
	}
	if a := AreasFor("/costsx"); has(a, "costs") {
		t.Fatalf("a path that only starts like /costs matched: %v", a)
	}
	if !strings.Contains(strings.Join(AllAreas(), ","), AccessArea) {
		t.Fatal("AllAreas misses access")
	}
}

func TestOlderOrForgedGenerationIsRefused(t *testing.T) {
	l, _, client := layer(t, Defaults())
	ctx := Page(context.Background())
	var calls atomic.Int64
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "before", time.Time{}))
	old, _ := client.Do(ctx, "GET", l.genKey(AccessArea))
	// The change: access is replaced.
	l.Bump(ctx, AccessArea)
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "after", time.Time{}))
	// Someone who writes Valkey puts the old generation back, so the copy
	// kept before the change would match again.
	client.Do(ctx, "SET", l.genKey(AccessArea), old.(string))
	if v, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "live", time.Time{})); string(v) != "live" {
		t.Fatalf("an older generation put back served %q", v)
	}
	// A generation made without the master key is refused too.
	client.Do(ctx, "SET", l.genKey(AccessArea), "99999999999999.0123456789abcdef0123456789abcdef")
	if v, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "live2", time.Time{})); string(v) != "live2" {
		t.Fatalf("a forged generation served %q", v)
	}
	// The next real change makes a newer generation and serving resumes.
	l.Bump(ctx, AccessArea)
	l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "fresh", time.Time{}))
	n := calls.Load()
	if v, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{"u1"}, computedFn(&calls, "x", time.Time{})); string(v) != "fresh" || calls.Load() != n {
		t.Fatalf("after a real change: %q", v)
	}
}

// TestKeptPagesEndWithPermissions: a kept page shows what its reader may
// see, so it ends no later than kept permissions do, and a handler can say
// an answer must not be kept.
func TestKeptPagesEndWithPermissions(t *testing.T) {
	s := Defaults()
	s.Lifetimes[Permissions], s.Lifetimes[Rollups], s.Lifetimes[Search] = 1, 3600, 3600
	l, _, _ := layer(t, s)
	var calls atomic.Int64
	partial := false
	h := Middleware(l.Responses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if partial {
			w.Header().Set(NotKeptHeader, "1")
		}
		_, _ = w.Write([]byte(`{}`))
	})))
	get := func(path string) {
		r := httptest.NewRequest("GET", path, nil)
		r = r.WithContext(platform.WithUser(tenant.With(r.Context(), 2), platform.User{ID: "u1", Role: "operator"}))
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	get("/api/costs/summary")
	get("/api/costs/summary")
	if calls.Load() != 1 {
		t.Fatal("not kept at all")
	}
	time.Sleep(1100 * time.Millisecond)
	get("/api/costs/summary")
	if calls.Load() != 2 {
		t.Fatal("a kept page outlived the permissions lifetime")
	}
	partial = true
	get("/api/search")
	get("/api/search")
	if calls.Load() != 4 {
		t.Fatal("an answer marked not to be kept was kept")
	}
}
