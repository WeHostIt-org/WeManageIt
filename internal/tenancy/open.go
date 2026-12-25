package tenancy

import (
	"maps"
	"net/http"
	"slices"
)

// Opened is a module served to the members of a tenant other than the
// platform (phase TN3, docs/TENANCY.md "Open and closed modules"). Inside
// such a tenant the gate serves only the routes of opened modules (and
// the person's own account); every other route answers 404, as it did
// for every module in TN2. A module is opened only when every route,
// query, background job, cache, search entry, export, event stream and
// notification it has is scoped to the caller's tenant; the isolation
// suite (internal/server TestTenancyOpenModules) must cover every route
// listed here, and fails when one is added without a check.
type Opened struct {
	// Key names the module in the documentation and the tests.
	Key string
	// Section is the tenant section that shows the module (Sections). The
	// platform's staff can withhold it from a tenant; its routes then
	// answer 404 there, as a closed module's do.
	Section string
	// Tables are the module's tenant-owned tables. Their row-level
	// security is enforced (Enforce) once the module is open.
	Tables []string
	// Stateless is a confined module that keeps no rows of its own (live
	// updates): it has no Tables, and its only database work is the
	// access checks every confined request makes.
	Stateless bool
	// Confined modules run their database work as the application role
	// with the tenant set (tenant.Confine), so the database itself keeps
	// every query inside the tenant. Only the tenancy module's own pages
	// are not: they read and write the platform-global tenancy tables,
	// always naming the tenant, and write both audit trails.
	Confined bool
	// Uses are the other tables a confined module's work reads or
	// changes, with the privileges it needs (GRANT syntax). The
	// application role gets these, its Tables and confinedBase, and
	// nothing else (AppGrants).
	Uses   map[string]string
	Routes []Route
}

// confinedBase is what every confined request needs, whatever its module:
// the authorization middleware and the account checks that run inside it
// read the person's session, groups, permissions and section policies, and
// the platform's security and access settings (which are cached for every
// request, so a refused read here would loosen them). users is limited to
// the columns read, and UPDATE on one harmless column, which SELECT ... FOR
// UPDATE requires. Tenant-owned tables among them are filtered to the
// tenant by their policies.
var confinedBase = map[string]string{
	"users":                "SELECT(id,username,status,role,section_prefs),UPDATE(last_seen_at)",
	"sessions":             "SELECT",
	"auth_challenges":      "SELECT,DELETE",
	"auth_settings":        "SELECT",
	"iam_settings":         "SELECT",
	"iam_groups":           "SELECT",
	"iam_group_members":    "SELECT",
	"iam_permissions":      "SELECT",
	"iam_roles":            "SELECT",
	"iam_role_assignments": "SELECT",
	"section_policies":     "SELECT",
}

// AppGrants are the application role's privileges, by table: the opened
// confined modules' Tables in full, their Uses, and confinedBase. Every
// other table, view and sequence of Core's schema is closed to it, so a
// module that is not opened, or a table added later, cannot be reached by
// confined work even through a query that forgets its tenant.
func AppGrants() map[string]string {
	out := map[string]string{}
	for t, p := range confinedBase {
		out[t] = p
	}
	for _, o := range opened {
		if !o.Confined {
			continue
		}
		for t, p := range o.Uses {
			out[t] = p
		}
		for _, t := range o.Tables {
			out[t] = "SELECT,INSERT,UPDATE,DELETE"
		}
	}
	return out
}

// Route is one route of an opened module and the least tenant role that
// may use it ("viewer" for every member; "billing" for Owners, Admins and
// Billing members, see roleAllows). The handler's own checks still apply
// after the gate's.
type Route struct {
	Pattern string
	Min     string
}

// opened are the modules open inside tenants. Order is the order the
// documentation lists them in.
var opened = []Opened{
	{
		Key: "tenant", Section: "",
		Routes: []Route{
			{"GET /api/tenant", "viewer"},
			{"GET /api/tenant/members", "viewer"},
			{"PUT /api/tenant/members/{user}", "viewer"},
			{"DELETE /api/tenant/members/{user}", "viewer"},
			{"GET /api/tenant/invitations", "viewer"},
			{"POST /api/tenant/invitations", "viewer"},
			{"DELETE /api/tenant/invitations/{invitation}", "viewer"},
			{"GET /api/tenant/activity", "viewer"},
			{"GET /api/tenant/policy", "viewer"},
			{"PUT /api/tenant/policy", "viewer"},
			{"GET /api/tenant/sections", "viewer"},
			{"GET /api/tenant/start", "viewer"},
			{"PUT /api/tenant/start", "admin"},
			{"PUT /api/tenant/sections", "admin"},
			// Usage and the billing status (TN7), read-only: Owners, Admins
			// and Billing members (roleAllows), as the handlers check again.
			{"GET /api/tenant/usage", "billing"},
			{"GET /api/tenant/billing", "billing"},
			// TN5 part three: the servers offered to the tenant, its own
			// containers on them, and their logs and metrics.
			{"GET /api/tenant/servers", "viewer"},
			{"GET /api/tenant/servers/{id}/containers", "viewer"},
			{"GET /api/tenant/logs", "viewer"},
			{"GET /api/tenant/metrics", "viewer"},
			// TN5 part four: the tenant's own inline Compose Stacks, and
			// writes on its own containers and Stacks, through the workload
			// policy (workloads.go). Writes need a Tenant Operator.
			{"POST /api/tenant/servers/{id}/containers", "operator"},
			{"POST /api/tenant/servers/{id}/containers/{container}/{action}", "operator"},
			{"DELETE /api/tenant/servers/{id}/containers/{container}", "operator"},
			{"GET /api/tenant/stacks", "viewer"},
			{"GET /api/tenant/apps", "viewer"},
			{"POST /api/tenant/apps/{source}/{app}/install", "operator"},
			{"POST /api/tenant/stacks", "operator"},
			{"GET /api/tenant/stacks/{id}", "viewer"},
			{"PUT /api/tenant/stacks/{id}", "operator"},
			{"POST /api/tenant/stacks/{id}/{action}", "operator"},
			{"DELETE /api/tenant/stacks/{id}", "operator"},
			// The tenant's own secrets (secrets.go).
			{"GET /api/tenant/secrets", "viewer"},
			{"POST /api/tenant/secrets", "admin"},
			{"PUT /api/tenant/secrets/{id}", "admin"},
			{"DELETE /api/tenant/secrets/{id}", "admin"},
			{"POST /api/tenant/secrets/{id}/reveal", "admin"},
			{"PUT /api/tenant/secret-settings", "admin"},
			{"POST /api/tenant/secret-requests/{id}/{action}", "admin"},
			// TN6: branding, the tenant's own domains and the getting started
			// list. Changes need a Tenant Admin; every member reads the logo
			// and icon the tenant view shows.
			{"GET /api/tenant/branding", "admin"},
			{"PUT /api/tenant/branding", "admin"},
			{"GET /api/tenant/branding/{asset}", "viewer"},
			{"PUT /api/tenant/branding/{asset}", "admin"},
			{"DELETE /api/tenant/branding/{asset}", "admin"},
			{"GET /api/tenant/domains", "admin"},
			{"POST /api/tenant/domains", "admin"},
			{"POST /api/tenant/domains/{id}/verify", "admin"},
			{"DELETE /api/tenant/domains/{id}", "admin"},
			{"GET /api/tenant/onboarding", "admin"},
			{"PUT /api/tenant/onboarding", "admin"},
			// Each member's own welcome page and tours, and what a Tenant Admin
			// decides about them (welcome.go).
			{"GET /api/tenant/my-onboarding", "viewer"},
			{"PUT /api/tenant/my-onboarding", "viewer"},
			{"DELETE /api/tenant/my-onboarding", "viewer"},
			{"PUT /api/tenant/my-onboarding/tours/{id}", "viewer"},
			{"GET /api/tenant/onboarding-settings", "admin"},
			{"PUT /api/tenant/onboarding-settings", "admin"},
			{"POST /api/tenant/onboarding-reset", "admin"},
		},
	},
	{
		Key: "notifications", Section: "tenant/notifications", Confined: true,
		Tables: []string{"user_notifications"},
		// The inbox shows the alert, server and Notifications event an
		// entry is about.
		Uses: map[string]string{"alerts": "SELECT", "environments": "SELECT", "notify_events": "SELECT"},
		Routes: []Route{
			{"GET /api/notifications", "viewer"},
			{"POST /api/notifications/read", "viewer"},
			{"POST /api/notifications/{id}/read", "viewer"},
			{"POST /api/notifications/{id}/unread", "viewer"},
			{"POST /api/notifications/{id}/archive", "viewer"},
			{"POST /api/notifications/{id}/unarchive", "viewer"},
			{"POST /api/notifications/{id}/snooze", "viewer"},
		},
	},
	{
		// Push notifications about the tenant's own notifications: a device
		// registered here gets what lands in the person's inbox here. Core
		// sends as itself, with the install's key, of which tenants read the
		// public half only.
		Key: "push", Section: "tenant/notifications", Confined: true,
		Tables: []string{"push_devices"},
		Uses:   map[string]string{"push_settings": "SELECT(id,enabled,public_key)"},
		Routes: []Route{
			{"GET /api/me/push", "viewer"},
			{"POST /api/me/push/devices", "viewer"},
			{"PATCH /api/me/push/devices/{id}", "viewer"},
			{"DELETE /api/me/push/devices/{id}", "viewer"},
			{"POST /api/me/push/devices/{id}/test", "viewer"},
		},
	},
	{
		Key: "api-keys", Section: "tenant/api-keys", Confined: true,
		Tables: []string{"auth_api_keys"},
		Routes: []Route{
			{"GET /api/me/api-keys", "viewer"},
			{"POST /api/me/api-keys", "viewer"},
			{"DELETE /api/me/api-keys/{id}", "viewer"},
		},
	},
	{
		// Web Analytics: the tenant's own sites. What visitors' browsers and
		// a site's server send arrives outside the tenant, by the site's key,
		// and is written as the site's tenant (docs/WEB-ANALYTICS.md).
		Key: "web-analytics", Section: "tenant/web-analytics", Confined: true,
		Tables: []string{"web_analytics_sites", "web_analytics_salts", "web_analytics_visits", "web_analytics_events", "web_analytics_usage",
			"web_analytics_imported", "web_analytics_shares", "web_analytics_views", "web_analytics_logs"},
		Routes: []Route{
			{"GET /api/web-analytics/sites", "viewer"},
			{"POST /api/web-analytics/sites", "admin"},
			{"PUT /api/web-analytics/sites/{id}", "admin"},
			{"DELETE /api/web-analytics/sites/{id}", "admin"},
			{"POST /api/web-analytics/sites/{id}/rotate", "admin"},
			{"GET /api/web-analytics/sites/{id}/report", "viewer"},
			{"GET /api/web-analytics/sites/{id}/breakdown", "viewer"},
			{"GET /api/web-analytics/sites/{id}/live", "viewer"},
			{"GET /api/web-analytics/sites/{id}/export", "viewer"},
			{"POST /api/web-analytics/sites/{id}/import", "admin"},
			{"GET /api/web-analytics/sites/{id}/shares", "admin"},
			{"POST /api/web-analytics/sites/{id}/shares", "admin"},
			{"DELETE /api/web-analytics/sites/{id}/shares/{share}", "admin"},
			{"GET /api/web-analytics/sites/{id}/views", "viewer"},
			{"POST /api/web-analytics/sites/{id}/views", "admin"},
			{"DELETE /api/web-analytics/sites/{id}/views/{view}", "admin"},
		},
	},
	{
		// Errors: the tenant's own projects. What applications send arrives
		// outside the tenant, by the project's key, and is written as the
		// project's tenant (docs/ERROR-TRACKING.md).
		Key: "errors", Section: "tenant/errors", Confined: true,
		Tables: []string{"error_projects", "error_keys", "error_releases", "error_sourcemaps", "error_issues", "error_groups", "error_events",
			"error_hours", "error_people", "error_usage"},
		Routes: []Route{
			{"GET /api/errors/projects", "viewer"},
			{"POST /api/errors/projects", "admin"},
			{"PUT /api/errors/projects/{id}", "admin"},
			{"DELETE /api/errors/projects/{id}", "admin"},
			{"GET /api/errors/projects/{id}/keys", "admin"},
			{"POST /api/errors/projects/{id}/keys", "admin"},
			{"DELETE /api/errors/projects/{id}/keys/{key}", "admin"},
			{"GET /api/errors/projects/{id}/releases", "viewer"},
			{"POST /api/errors/projects/{id}/releases", "admin"},
			{"GET /api/errors/projects/{id}/sourcemaps", "viewer"},
			{"POST /api/errors/projects/{id}/sourcemaps", "admin"},
			{"DELETE /api/errors/projects/{id}/sourcemaps/{map}", "admin"},
			{"GET /api/errors/issues", "viewer"},
			{"GET /api/errors/issues/{id}", "viewer"},
			{"PUT /api/errors/issues/{id}", "operator"},
			{"DELETE /api/errors/issues/{id}", "admin"},
			{"GET /api/errors/issues/{id}/events", "viewer"},
			{"GET /api/errors/issues/{id}/events/{event}", "viewer"},
			{"POST /api/errors/issues/{id}/merge", "operator"},
			{"POST /api/errors/issues/{id}/split", "operator"},
		},
	},
	{
		// ChatOps: the tenant's own chat connections and its people's
		// linked chat accounts. Owners and Admins manage connections (the
		// handlers check); commands from chat call the tenant's own routes
		// as the person who sent them.
		Key: "chatops", Section: "tenant/chatops", Confined: true,
		Tables: []string{"chatops_activity", "chatops_channels", "chatops_codes", "chatops_connections", "chatops_links", "chatops_posts", "chatops_rate", "chatops_requests", "chatops_seen"},
		Routes: []Route{
			{"GET /api/chatops", "viewer"},
			{"GET /api/chatops/activity", "admin"},
			{"POST /api/chatops/connections", "admin"},
			{"PUT /api/chatops/connections/{id}", "admin"},
			{"DELETE /api/chatops/connections/{id}", "admin"},
			{"POST /api/chatops/connections/{id}/register", "admin"},
			{"POST /api/chatops/connections/{id}/test", "admin"},
			{"POST /api/chatops/links/code", "viewer"},
			{"DELETE /api/chatops/links/{id}", "viewer"},
			{"POST /api/chatops/requests/{id}/confirm", "viewer"},
			{"POST /api/chatops/requests/{id}/cancel", "viewer"},
		},
	},
	{
		// Live updates (TN5). Every event names its tenant (the request's,
		// or the row's for trigger events); a stream inside a tenant hears
		// only its own tenant's events, and of those only paths the person
		// could open there (Readable). Its database work is the access
		// checks of confinedBase. The WebSocket (/api/ws) stays closed: it
		// replays requests to modules that are closed inside tenants.
		Key: "live", Section: "", Confined: true, Stateless: true,
		Routes: []Route{
			{"GET /api/events", "viewer"},
		},
	},
	{
		// A tenant's own network plan (docs/NETWORK-INVENTORY.md). What
		// discovery reads from agents, clouds and plugins, and DNS, belong to
		// the platform and stay closed.
		Key: "network", Section: "tenant/network", Confined: true,
		Tables: []string{"ipam_sites", "ipam_racks", "ipam_vlan_groups", "ipam_vlans", "ipam_vrfs", "ipam_devices", "ipam_interfaces", "ipam_cables", "ipam_power_feeds", "ipam_prefixes", "ipam_ranges", "ipam_addresses"},
		Routes: []Route{
			{"GET /api/ipam/kinds", "viewer"},
			{"GET /api/ipam/objects/{kind}", "viewer"},
			{"POST /api/ipam/objects/{kind}", "operator"},
			{"GET /api/ipam/objects/{kind}/{id}", "viewer"},
			{"PUT /api/ipam/objects/{kind}/{id}", "operator"},
			{"DELETE /api/ipam/objects/{kind}/{id}", "operator"},
			{"GET /api/ipam/objects/{kind}/{id}/dependants", "viewer"},
			{"GET /api/ipam/tree", "viewer"},
			{"GET /api/ipam/search", "viewer"},
			{"GET /api/ipam/racks/{id}/elevation", "viewer"},
			{"GET /api/ipam/topology", "viewer"},
			{"POST /api/ipam/reservations", "operator"},
			{"DELETE /api/ipam/reservations", "operator"},
			{"GET /api/ipam/export", "viewer"},
			{"POST /api/ipam/import", "operator"},
		},
	},
}

// tenantSections maps the tenancy module's own routes to the section
// that shows them, so withholding a section closes its routes too.
var tenantSections = map[string]string{
	"GET /api/tenant/members":                                       "tenant/members",
	"PUT /api/tenant/members/{user}":                                "tenant/members",
	"DELETE /api/tenant/members/{user}":                             "tenant/members",
	"GET /api/tenant/invitations":                                   "tenant/invitations",
	"POST /api/tenant/invitations":                                  "tenant/invitations",
	"DELETE /api/tenant/invitations/{invitation}":                   "tenant/invitations",
	"GET /api/tenant/activity":                                      "tenant/activity",
	"GET /api/tenant/policy":                                        "tenant/policy",
	"PUT /api/tenant/policy":                                        "tenant/policy",
	"GET /api/tenant/usage":                                         "tenant/usage",
	"GET /api/tenant/billing":                                       "tenant/billing",
	"GET /api/tenant/servers":                                       "tenant/servers",
	"GET /api/tenant/servers/{id}/containers":                       "tenant/servers",
	"GET /api/tenant/logs":                                          "tenant/logs",
	"GET /api/tenant/metrics":                                       "tenant/logs",
	"POST /api/tenant/servers/{id}/containers":                      "tenant/servers",
	"POST /api/tenant/servers/{id}/containers/{container}/{action}": "tenant/servers",
	"DELETE /api/tenant/servers/{id}/containers/{container}":        "tenant/servers",
	"GET /api/tenant/apps":                                          "tenant/stacks",
	"POST /api/tenant/apps/{source}/{app}/install":                  "tenant/stacks",
	"GET /api/tenant/stacks":                                        "tenant/stacks",
	"POST /api/tenant/stacks":                                       "tenant/stacks",
	"GET /api/tenant/stacks/{id}":                                   "tenant/stacks",
	"PUT /api/tenant/stacks/{id}":                                   "tenant/stacks",
	"POST /api/tenant/stacks/{id}/{action}":                         "tenant/stacks",
	"DELETE /api/tenant/stacks/{id}":                                "tenant/stacks",
	"GET /api/tenant/secrets":                                       "tenant/secrets",
	"POST /api/tenant/secrets":                                      "tenant/secrets",
	"PUT /api/tenant/secrets/{id}":                                  "tenant/secrets",
	"DELETE /api/tenant/secrets/{id}":                               "tenant/secrets",
	"POST /api/tenant/secrets/{id}/reveal":                          "tenant/secrets",
	"PUT /api/tenant/secret-settings":                               "tenant/secrets",
	"POST /api/tenant/secret-requests/{id}/{action}":                "tenant/secrets",
	"GET /api/tenant/branding":                                      "tenant/branding",
	"PUT /api/tenant/branding":                                      "tenant/branding",
	"GET /api/tenant/branding/{asset}":                              "tenant/branding",
	"PUT /api/tenant/branding/{asset}":                              "tenant/branding",
	"DELETE /api/tenant/branding/{asset}":                           "tenant/branding",
	"GET /api/tenant/domains":                                       "tenant/domains",
	"POST /api/tenant/domains":                                      "tenant/domains",
	"POST /api/tenant/domains/{id}/verify":                          "tenant/domains",
	"DELETE /api/tenant/domains/{id}":                               "tenant/domains",
}

// OpenedModules lists the modules open inside tenants.
func OpenedModules() []Opened {
	out := make([]Opened, len(opened))
	for i, o := range opened {
		o.Tables = slices.Clone(o.Tables)
		o.Routes = slices.Clone(o.Routes)
		o.Uses = maps.Clone(o.Uses)
		out[i] = o
	}
	return out
}

// OpenRoutes lists every route served inside tenants besides the
// person's own account and the routes of anyContextRoutes.
func OpenRoutes() []string {
	var out []string
	for _, o := range opened {
		for _, r := range o.Routes {
			out = append(out, r.Pattern)
		}
	}
	return out
}

// TenantRoutes is OpenRoutes, under its TN2 name.
func TenantRoutes() []string { return OpenRoutes() }

// OpenTables are the tables of opened modules, whose row-level security
// is enforced.
func OpenTables() []string {
	var out []string
	for _, o := range opened {
		out = append(out, o.Tables...)
	}
	return out
}

// served is the opened route a request matches: its module, its section
// and the least role it needs.
type served struct {
	module   string
	section  string
	min      string
	confined bool
}

func openRoute(r *http.Request) (served, bool) {
	for _, o := range opened {
		for _, rt := range o.Routes {
			if matchRoute(rt.Pattern, r.Method, r.URL.EscapedPath()) {
				s := served{module: o.Key, section: o.Section, min: rt.Min, confined: o.Confined}
				if s.section == "" {
					s.section = tenantSections[rt.Pattern]
				}
				return s, true
			}
		}
	}
	return served{}, false
}

// roleAllows reports whether a tenant role may use a route whose Min is
// min. "billing" is not a rank but the readers of usage and billing:
// Owners, Admins and Billing members, never Operators or Viewers.
func roleAllows(role, min string) bool {
	if min == "billing" {
		return seesUsage(role)
	}
	return roleRank(role) >= roleRank(min)
}

// roleRank orders tenant roles for Route.Min: billing reads like a
// viewer; owners and admins manage.
func roleRank(role string) int {
	switch role {
	case "owner":
		return 4
	case "admin":
		return 3
	case "operator":
		return 2
	case "billing", "viewer":
		return 1
	}
	return 0
}

// InstanceRole is the instance role a tenant role acts with inside its
// tenant, whatever the person's own instance role is: Tenant Owners,
// Tenant Admins and Operators act as operators, Billing and Viewers as
// viewers. Nobody is an administrator inside a tenant: administration of
// a tenant is its tenant roles' (members, invitations, policy, sections),
// and every administrator-only route of Core acts on the platform.
func InstanceRole(tenantRole string) string {
	switch tenantRole {
	case "owner", "admin", "operator":
		return "operator"
	}
	return "viewer"
}

// keyTenantRole is the tenant role an API key acts with: its maker's
// tenant role, lowered to the key's own role. A key's role is an instance
// role (viewer or operator inside a tenant); an operator key acts at most
// as a tenant Operator and a viewer key as a Viewer (or Billing, which
// ranks with it), so no key manages a tenant. A key of any other role
// acts as a viewer.
func keyTenantRole(tenantRole, keyRole string) string {
	limit := "viewer"
	if keyRole == "operator" || keyRole == "admin" {
		limit = "operator"
	}
	if roleRank(tenantRole) <= roleRank(limit) {
		return tenantRole
	}
	return limit
}

// instanceRank orders instance roles.
func instanceRank(role string) int {
	switch role {
	case "admin":
		return 3
	case "operator":
		return 2
	case "viewer":
		return 1
	}
	return 0
}
