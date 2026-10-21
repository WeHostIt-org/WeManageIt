package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

func TestFindOperationPrefersTheMostSpecificEntry(t *testing.T) {
	// A general entry listed before specific ones must not shadow them.
	ops := []Operation{
		{"GET", "/api/environments/{id}/{rest...}", "Anything", "admin"},
		{"GET", "/api/environments/{id}/containers/{container}/{action}", "Container action", "operator"},
		{"GET", "/api/environments/{id}/containers/{container}/logs", "Container logs", "user"},
		{"GET", "/api/terminals/{id}", "Terminal", "admin"},
		{"GET", "/api/terminals/settings", "Terminal settings", "admin"},
	}
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/environments/e1/containers/web/logs", "Container logs"},
		{"GET", "/api/environments/e1/containers/web/top", "Container action"},
		{"GET", "/api/environments/e1/host/files/etc", "Anything"},
		{"GET", "/api/terminals/settings", "Terminal settings"},
		{"GET", "/api/terminals/t1", "Terminal"},
		// HEAD is served by GET handlers, so it is the GET operation.
		{"HEAD", "/api/terminals/settings", "Terminal settings"},
		// An encoded slash stays inside its segment, as for the router.
		{"GET", "/api/environments/e1/containers/a%2Fb/logs", "Container logs"},
		{"GET", "/api/terminals/a%2Fb", "Terminal"},
	} {
		op, ok := findOperation(ops, c.method, c.path)
		if !ok || op.Title != c.want {
			t.Errorf("%s %s: got %q (%v), want %q", c.method, c.path, op.Title, ok, c.want)
		}
	}
	if _, ok := findOperation(ops, "GET", "/api/terminals/a/b"); ok {
		t.Error("too many segments matched")
	}
}

func TestAuthorizeMatchesHeadAndEscapedPathsAndDeniesUnknownInResourceMode(t *testing.T) {
	p := newPermFixture(t)
	_, operator := p.addUser(t, "hedy", "operator")
	prod := p.servers["prod-1"]
	p.settings(t, func(s *AccessSettings) { s.Mode = "resources" })
	// HEAD and an encoded path reach authorize like GET and plain paths.
	p.call(t, "HEAD", "/api/environments/"+prod+"/health", nil, operator, 403)
	p.call(t, "GET", "/api/environments/"+prod+"/containers/a%2Fb/logs", nil, operator, 403)
	// An API path the catalog does not know is refused, not left to roles.
	p.call(t, "GET", "/api/me/probe", nil, operator, 403)
	p.call(t, "GET", "/api/me/probe", nil, p.admin, 200)
}

func TestTerminalOwnerMatchedByID(t *testing.T) {
	m := &Module{Terminal: func(string) (string, string, bool) { return "srv", "user-1", true }}
	op := Operation{"GET", "/api/terminals/{id}/attach", "Attach", "admin"}
	for _, c := range []struct {
		user     platform.User
		specific string
	}{
		{platform.User{ID: "user-1", Username: "ann"}, "terminal"},
		// Another person who took over the username is not the owner.
		{platform.User{ID: "user-2", Username: "user-1"}, "attach"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/terminals/t1/attach", nil)
		r = r.WithContext(platform.WithUser(r.Context(), c.user))
		target, ok := m.classify(r, op)
		if !ok || target.Specific != c.specific || target.ID != "srv" {
			t.Errorf("%+v: %+v", c.user, target)
		}
	}
}
