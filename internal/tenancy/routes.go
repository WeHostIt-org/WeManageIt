package tenancy

import (
	"net/http"
	"strings"
)

// tenantRoutes are the routes served inside a tenant other than the
// platform, besides anyContextRoutes. Everything else answers 404 there
// until its module's queries are scoped by tenant (phase TN3).
var tenantRoutes = []string{
	"GET /api/tenant",
	"GET /api/tenant/members",
	"PUT /api/tenant/members/{user}",
	"DELETE /api/tenant/members/{user}",
	"GET /api/tenant/invitations",
	"POST /api/tenant/invitations",
	"DELETE /api/tenant/invitations/{invitation}",
	"GET /api/tenant/activity",
	"GET /api/tenant/policy",
	"PUT /api/tenant/policy",
}

// anyContextRoutes are served whatever tenant the request is in, while the
// person still has to choose one, and while a tenant is suspended: who the
// person is, their tenants and the choice, invitations they accept, ending
// their own support access, and client error reports. The person's own
// account security (AccountRoute) is added to them.
var anyContextRoutes = []string{
	"GET /api/me",
	"GET /api/tenancy/me",
	"POST /api/tenancy/switch",
	"POST /api/tenancy/invitations/join",
	"POST /api/tenancy/support/{id}/end",
	"POST /api/client-errors",
}

// leaveRoutes are the routes a tenant's IP allow-list does not hold back:
// reading one's own tenants and choosing another. They serve nothing of
// the tenant.
var leaveRoutes = []string{"GET /api/tenancy/me", "POST /api/tenancy/switch"}

// TenantRoutes and AnyContextRoutes list the routes above, for tests and
// the documentation.
func TenantRoutes() []string     { return append([]string{}, tenantRoutes...) }
func AnyContextRoutes() []string { return append([]string{}, anyContextRoutes...) }

func (m *Module) anyContext(r *http.Request) bool {
	return matchAny(anyContextRoutes, r) || m.AccountRoute != nil && m.AccountRoute(r)
}

func tenantRoute(r *http.Request) bool { return matchAny(tenantRoutes, r) }

func matchAny(patterns []string, r *http.Request) bool {
	for _, p := range patterns {
		if matchRoute(p, r.Method, r.URL.EscapedPath()) {
			return true
		}
	}
	return false
}

// matchRoute matches "METHOD /path/{param}" against a request's escaped
// path, segment by segment as the server's mux does, so an encoded slash
// can never make a path match here and reach another handler there; a
// {param} is one non-empty segment.
func matchRoute(pattern, method, path string) bool {
	pm, pp, _ := strings.Cut(pattern, " ")
	if pm != method {
		return false
	}
	want, got := strings.Split(pp, "/"), strings.Split(path, "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if strings.HasPrefix(want[i], "{") {
			if got[i] == "" {
				return false
			}
			continue
		}
		if want[i] != got[i] {
			return false
		}
	}
	return true
}
