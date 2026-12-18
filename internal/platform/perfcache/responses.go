package perfcache

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Route is a page read whose answer is a computed result: kept per person
// and query while the areas it shows have not changed.
type Route struct {
	// Path is the exact API path (GET).
	Path string
	Kind Kind
	// Area is the generation the answer depends on, besides AccessArea.
	Area string
}

// Routes are the computed page reads Core keeps: roll-ups, search and the
// plugin catalogue. Infrastructure Overview is not one: it shows usage that
// changes every few seconds without an announcement, and already reads it
// from the live state in Valkey.
var Routes = []Route{
	{"/api/vulnerabilities", Rollups, "vulnerabilities"},
	{"/api/compliance/overview", Rollups, "compliance"},
	{"/api/costs/summary", Rollups, "costs"},
	{"/api/inventory/graph", Rollups, "inventory"},
	{"/api/search", Search, SearchArea},
	{"/api/marketplace", Catalog, "catalog"},
	{"/api/marketplace/catalogs", Catalog, "catalog"},
}

// areaPrefixes say which changes (an API write's path, or a live event's
// path, without /api) replace which areas. Jobs finish background work
// (scans, cost imports, compliance checks), so they replace the roll-ups.
var areaPrefixes = map[string][]string{
	"vulnerabilities": {"/vulnerabilities", "/software", "/environments", "/images", "/jobs"},
	"compliance":      {"/compliance", "/inventory", "/environments", "/vulnerabilities", "/policies", "/jobs"},
	"costs":           {"/costs", "/cloud", "/jobs"},
	"inventory":       {"/inventory", "/environments", "/stacks", "/containers", "/kubernetes", "/jobs"},
	"catalog":         {"/plugins", "/marketplace", "/addons"},
}

// AreasFor are the areas a change at path (without /api) replaces: always
// search, and the roll-ups and catalogue that show it.
func AreasFor(path string) []string {
	out := []string{SearchArea}
	for area, prefixes := range areaPrefixes {
		for _, p := range prefixes {
			if path == p || strings.HasPrefix(path, p+"/") {
				out = append(out, area)
				break
			}
		}
	}
	return out
}

// readOnlyWrite reports POSTs that change nothing: Observe's panel queries
// and streams, which dashboards send every few seconds.
func readOnlyWrite(path string) bool {
	for _, p := range []string{"/api/observe/query", "/api/observe/stream", "/api/events"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// changer is filled in by Middleware (inside authentication and the
// tenancy gate) for Writes (outside them): who made the change, and in
// which tenant.
type changer struct {
	mu     sync.Mutex
	user   string
	tenant tenant.ID
}

type changerKey struct{}

// Writes runs around every request, served over HTTP or in process (Flow
// nodes, MCP and assistant tools, Docs, Work). Reads (GET, HEAD) are
// marked as page reads, the only requests kept results are served to.
// Changes replace the generations of the summary pages and search that
// show the changed path, in the changer's tenant, when the response starts
// (after the handler committed) and again when the handler returns (a
// streamed response starts before its change). Requests nobody signed in
// for, and requests refused (any 4xx), replace nothing. People's
// permissions are not replaced here but where they change
// (AccessChanged), whoever makes the change.
func (l *Layer) Writes(next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r.WithContext(Page(r.Context())))
			return
		}
		p, ok := strings.CutPrefix(r.URL.Path, "/api")
		if !ok || readOnlyWrite(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		who := &changer{}
		ctx := context.WithValue(r.Context(), changerKey{}, who)
		bump := func(code int) {
			who.mu.Lock()
			user, t := who.user, who.tenant
			who.mu.Unlock()
			if user == "" || code >= 400 {
				return
			}
			l.BumpFor(ctx, t, AreasFor(p)...)
		}
		bw := &bumpWriter{ResponseWriter: w, bump: bump}
		next.ServeHTTP(bw, r.WithContext(ctx))
		code := bw.code
		if code == 0 {
			code = http.StatusOK
		}
		bw.once(code)
		// Again after the handler returned: a change committed after its
		// response started (a stream) is announced as well.
		bump(code)
	})
}

// noteChanger records who is changing, and in which tenant, for Writes.
func noteChanger(ctx context.Context) {
	if who, ok := ctx.Value(changerKey{}).(*changer); ok {
		who.mu.Lock()
		who.user, who.tenant = platform.ContextUser(ctx).ID, tenant.Of(ctx)
		who.mu.Unlock()
	}
}

// Note records who is changing, and in which tenant, for Writes around
// it; it runs after authentication and the tenancy gate (Middleware does
// the same for requests served over HTTP).
func Note(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		noteChanger(r.Context())
		next.ServeHTTP(w, r)
	})
}

// Responses serves the computed page reads (Routes) from Valkey, per
// person, role, tenant and query, while neither their permissions nor the
// area the page shows changed (see Writes, and the live channel's
// changes), and no longer than people's permissions are kept. It runs
// after authentication, so it knows who is asking.
func (l *Layer) Responses(next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := routeOf(r.URL.Path)
		if !ok || r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		u := platform.CurrentUser(r)
		if u.ID == "" {
			next.ServeHTTP(w, r)
			return
		}
		var served bool
		body, err := l.Computed(r.Context(), route.Kind, []string{AccessArea, route.Area}, []string{"resp", u.ID, u.Role, r.URL.Path, r.URL.RawQuery},
			func(ctx context.Context) ([]byte, time.Time, error) {
				served = true
				rec := &recorder{ResponseWriter: w, status: 200}
				next.ServeHTTP(rec, r.WithContext(ctx))
				if rec.status != 200 || rec.over || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || rec.Header().Get(NotKeptHeader) != "" {
					return nil, time.Time{}, errNotKept
				}
				// What a page shows depends on the reader's access, which
				// may end without a change (a grant or role assignment that
				// expires): it is kept no longer than permissions are.
				return rec.body.Bytes(), time.Now().Add(l.settings().lifetime(Permissions)), nil
			})
		if served {
			return
		}
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-WMI-Cache", "hit")
		w.WriteHeader(200)
		_, _ = w.Write(body)
	})
}

// NotKeptHeader, set by a handler on its answer, says the answer must not
// be kept: it is incomplete (a search while the index is rebuilding or
// behind).
const NotKeptHeader = "X-WMI-Not-Kept"

func routeOf(path string) (Route, bool) {
	for _, rt := range Routes {
		if rt.Path == path {
			return rt, true
		}
	}
	return Route{}, false
}

type keptError string

func (e keptError) Error() string { return string(e) }

// errNotKept is a response that is not kept (not a 200 JSON answer); it
// was already sent.
const errNotKept = keptError("not kept")

// recorder passes a response through and keeps a copy of it.
type recorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
	over   bool
	wrote  bool
}

func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.status, r.wrote = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	if !r.over {
		if r.body.Len()+len(b) > MaxAnswer {
			r.over = true
			r.body.Reset()
		} else {
			r.body.Write(b)
		}
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// bumpWriter replaces generations as the response starts, after the
// handler committed its change.
type bumpWriter struct {
	http.ResponseWriter
	bump   func(code int)
	bumped bool
	code   int
}

func (b *bumpWriter) once(code int) {
	if !b.bumped {
		b.bumped = true
		b.bump(code)
	}
}

func (b *bumpWriter) WriteHeader(code int) {
	if code >= 200 && b.code == 0 {
		b.code = code
	}
	if code >= 200 {
		b.once(code)
	}
	b.ResponseWriter.WriteHeader(code)
}

func (b *bumpWriter) Write(p []byte) (int, error) {
	if b.code == 0 {
		b.code = http.StatusOK
	}
	b.once(http.StatusOK)
	return b.ResponseWriter.Write(p)
}

func (b *bumpWriter) Flush() {
	b.once(http.StatusOK)
	if f, ok := b.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (b *bumpWriter) Unwrap() http.ResponseWriter { return b.ResponseWriter }
