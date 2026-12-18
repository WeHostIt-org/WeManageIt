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
	ctx := tenant.With(context.Background(), 4)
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
	base := tenant.With(context.Background(), 4)
	read := func(ctx context.Context, who, v string) string {
		out, _ := l.Computed(ctx, Permissions, []string{AccessArea}, []string{who}, computedFn(&calls, v, time.Time{}))
		return string(out)
	}
	read(base, "u1", "t4")
	if got := read(tenant.With(context.Background(), 5), "u1", "t5"); got != "t5" {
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
	ctx := context.Background()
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
	ctx := context.Background()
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
	ctx := context.Background()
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
	ctx := context.Background()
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
	toks, _ := l.tokens(ctx, []string{AccessArea, "costs", "vulnerabilities"})
	status := 200
	h := l.Writes(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The change is committed before the response starts; the bump
		// has not happened yet.
		if r.Method == http.MethodPost && token(AccessArea) != toks[0] {
			t.Error("generation replaced before the handler finished its change")
		}
		w.WriteHeader(status)
	}))
	do := func(method, path string) {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
	}
	do("GET", "/api/costs/summary")
	if token(AccessArea) != toks[0] || token("costs") != toks[1] {
		t.Fatal("a read replaced generations")
	}
	do("POST", "/api/costs/budgets")
	if token(AccessArea) == toks[0] || token("costs") == toks[1] || token("vulnerabilities") != toks[2] {
		t.Fatal("a cost change did not replace access and costs only")
	}
	toks, _ = l.tokens(ctx, []string{AccessArea, "costs", "vulnerabilities"})
	status = 401
	do("DELETE", "/api/iam/groups/1")
	if token(AccessArea) != toks[0] {
		t.Fatal("a request refused before it ran replaced generations")
	}
	status = 200
	do("GET", "/api/auth/oidc/callback")
	if token(AccessArea) == toks[0] {
		t.Fatal("a single sign-on return did not replace access")
	}
	toks, _ = l.tokens(ctx, []string{AccessArea})
	do("POST", "/api/observe/query")
	if token(AccessArea) != toks[0] {
		t.Fatal("a read-only query replaced generations")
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
	ctx := context.Background()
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
