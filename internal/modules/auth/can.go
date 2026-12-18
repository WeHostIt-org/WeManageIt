package auth

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"wemanageit/internal/platform"
)

// Can reports whether the person making r may call method and path: the
// same authorization steps a real request takes (separation of duties,
// rights, resource-mode permissions, lists and workspace roles), then the
// operation's role. Nothing is served. The command palette offers only
// what passes, and running a command still goes through the real request,
// step-up and approvals included.
func (m *Module) Can(r *http.Request, method, path string) bool {
	return m.can(r, method, path, nil)
}

func (m *Module) can(r *http.Request, method, path string, body []byte) bool {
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
	if len(body) > 0 {
		probe.Body = io.NopCloser(bytes.NewReader(body))
		probe.ContentLength = int64(len(body))
	}
	// A probe asks for no step-up and uses up no proof.
	probe = probe.WithContext(context.WithValue(probe.Context(), canProbe{}, true))
	allowed := false
	m.authorize(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		allowed = roleRank(platform.CurrentUser(r).Role) >= roleRank(neededRole(r.Context(), m, op, r))
	})).ServeHTTP(discard{header: http.Header{}}, probe)
	return allowed
}

// UserCan is Can for a person who is not making a request: the author or
// actor of something that calls method and path on their behalf, such as a
// Procedure's steps. It takes the person's own role (an active elevation
// counts, a delegation never does) through the same authorization steps,
// with body as the request body. Inactive and expired people may do nothing.
func (m *Module) UserCan(ctx context.Context, userID, method, path string, body []byte) bool {
	u, ok := m.ActiveUser(ctx, userID)
	if !ok {
		return false
	}
	// The person alone: no delegation, and not the caps of a run whose
	// cap is being checked (which would ask again, without end).
	ctx = platform.WithUser(platform.WithoutRunCaps(platform.WithoutDelegation(ctx)), u)
	r, err := http.NewRequestWithContext(ctx, method, path, nil)
	if err != nil {
		return false
	}
	return m.can(r, method, path, body)
}

// ActiveUser is a person as they are now, with their own role (an active
// elevation counts, a delegation never does); false when they are not
// active or have expired.
func (m *Module) ActiveUser(ctx context.Context, userID string) (platform.User, bool) {
	var u platform.User
	var elevated string
	if err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role,COALESCE((SELECT e.role FROM auth_elevations e WHERE e.user_id=u.id AND e.state='active' AND e.expires_at>now() ORDER BY e.role='admin' DESC LIMIT 1),'')
 FROM users u WHERE u.id::text=$1 AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, userID).Scan(&u.ID, &u.Username, &u.Role, &elevated); err != nil {
		return u, false
	}
	if roleRank(elevated) > roleRank(u.Role) {
		u.Role = elevated
	}
	return u, true
}

// CanReadPath reports whether the person making r may read what path shows:
// the GET operation at path or, for a path that is only written to (such
// as …/review), at the nearest parent path that has one. Live updates use
// it to tell people only about changes they could read.
func (m *Module) CanReadPath(r *http.Request, path string) bool {
	if m.Operations == nil {
		return platform.CurrentUser(r).Role == "admin"
	}
	for p := path; strings.Count(p, "/") > 1; p = p[:strings.LastIndex(p, "/")] {
		if _, ok := findOperation(m.operations(), http.MethodGet, (&url.URL{Path: p}).EscapedPath()); ok {
			return m.Can(r, http.MethodGet, p)
		}
	}
	return false
}

// canProbe marks a request Can makes up to ask authorize.
type canProbe struct{}

type discard struct{ header http.Header }

func (d discard) Header() http.Header         { return d.header }
func (d discard) Write(b []byte) (int, error) { return len(b), nil }
func (d discard) WriteHeader(int)             {}
