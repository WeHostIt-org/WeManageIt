package perfcache

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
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
// plugin catalogue.
var Routes = []Route{
	{"/api/vulnerabilities", Rollups, "vulnerabilities"},
	{"/api/compliance/overview", Rollups, "compliance"},
	{"/api/costs/summary", Rollups, "costs"},
	{"/api/inventory/graph", Rollups, "inventory"},
	{"/api/infrastructure/overview", Rollups, "infrastructure"},
	{"/api/search", Search, SearchArea},
	{"/api/marketplace", Catalog, "catalog"},
}

// areaPrefixes say which changes (an API write's path, or a live event's
// path, without /api) replace which areas. Jobs finish background work
// (scans, cost imports, compliance checks), so they replace the roll-ups.
var areaPrefixes = map[string][]string{
	"vulnerabilities": {"/vulnerabilities", "/software", "/environments", "/images", "/jobs"},
	"compliance":      {"/compliance", "/inventory", "/environments", "/vulnerabilities", "/policies", "/jobs"},
	"costs":           {"/costs", "/cloud", "/jobs"},
	"inventory":       {"/inventory", "/environments", "/stacks", "/containers", "/kubernetes", "/jobs"},
	"infrastructure":  {"/environments", "/monitoring", "/alerts", "/containers", "/stacks", "/agents", "/kubernetes", "/swarm", "/updates", "/images", "/jobs"},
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

// AllAreas are every area, for a change Core could not follow (live
// updates missed events).
func AllAreas() []string {
	out := []string{AccessArea, SearchArea}
	for area := range areaPrefixes {
		out = append(out, area)
	}
	return out
}

// readOnlyWrites are POSTs that change nothing: Observe's panel queries
// and streams, which dashboards send every few seconds.
func readOnlyWrite(path string) bool {
	for _, p := range []string{"/api/observe/query", "/api/observe/stream", "/api/events"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// Writes replaces generations after every change Core is asked to make:
// AccessArea and search always (a change anywhere may change what someone
// may do or find), and the areas that show the changed path. It wraps
// every request, signed in or not (sign-in, single sign-on, SCIM, invited
// people joining), and the replacement happens as the response starts,
// after the change committed and before anyone hears of it, so no result
// computed before the change is served afterwards. Single sign-on
// callbacks are GETs that change groups and roles, so they count as
// changes too. Requests refused before they ran (401, 429) do not.
func (l *Layer) Writes(next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		if (read && !signInCallback(r.URL.Path)) || readOnlyWrite(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		areas := []string{AccessArea, SearchArea}
		if p, ok := strings.CutPrefix(r.URL.Path, "/api"); ok && !read {
			areas = append([]string{AccessArea}, AreasFor(p)...)
		}
		bw := &bumpWriter{ResponseWriter: w, bump: func(code int) {
			if code != http.StatusUnauthorized && code != http.StatusTooManyRequests {
				l.Bump(r.Context(), areas...)
			}
		}}
		next.ServeHTTP(bw, r)
		// A handler that wrote nothing still changed something.
		bw.once(http.StatusOK)
	})
}

// signInCallback is a single sign-on return, which signs someone in and
// applies their directory groups and roles.
func signInCallback(path string) bool {
	return strings.HasPrefix(path, "/api/auth/") && strings.Contains(path, "callback")
}

// Responses serves the computed page reads (Routes) from Valkey, per
// person, role, tenant and query, while neither their permissions nor the
// area the page shows changed (see Writes, and the live channel's
// changes). It runs after authentication, so it knows who is asking.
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
				if rec.status != 200 || rec.over || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
					return nil, time.Time{}, errNotKept
				}
				return rec.body.Bytes(), time.Time{}, nil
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
}

func (b *bumpWriter) once(code int) {
	if !b.bumped {
		b.bumped = true
		b.bump(code)
	}
}

func (b *bumpWriter) WriteHeader(code int) {
	if code >= 200 {
		b.once(code)
	}
	b.ResponseWriter.WriteHeader(code)
}

func (b *bumpWriter) Write(p []byte) (int, error) {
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
