package auth

import (
	"net/http"
	"net/url"

	"wemanageit/internal/platform"
)

// Can reports whether the person making r may call method and path: the
// same authorization steps a real request takes (separation of duties,
// rights, resource-mode permissions, lists and workspace roles), then the
// operation's role. Nothing is served. The command palette offers only
// what passes, and running a command still goes through the real request,
// step-up and approvals included.
func (m *Module) Can(r *http.Request, method, path string) bool {
	if m.Operations == nil {
		return platform.CurrentUser(r).Role == "admin"
	}
	op, ok := findOperation(m.operations(), method, (&url.URL{Path: path}).EscapedPath())
	if !ok {
		return false
	}
	probe := r.Clone(r.Context())
	probe.Method = method
	probe.URL = &url.URL{Path: path}
	probe.RequestURI = path
	probe.Body = http.NoBody
	probe.ContentLength = 0
	allowed := false
	m.authorize(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		allowed = roleRank(platform.CurrentUser(r).Role) >= roleRank(neededRole(r.Context(), m, op, r))
	})).ServeHTTP(discard{header: http.Header{}}, probe)
	return allowed
}

type discard struct{ header http.Header }

func (d discard) Header() http.Header         { return d.header }
func (d discard) Write(b []byte) (int, error) { return len(b), nil }
func (d discard) WriteHeader(int)             {}
