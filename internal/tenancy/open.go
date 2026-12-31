package tenancy

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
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
	// Closed are routes that stay closed although a pattern of Routes would
	// match them ("GET /api/runbooks/suggest" beside
	// "GET /api/runbooks/{id}"). TestClosedRoutesStayClosed finds a missing
	// one.
	Closed []string
	// Scoped are the path prefixes of a module whose queries do not all
	// name a tenant. On the platform its requests see the platform's rows
	// only (tenant.Scope), and its background work runs for each tenant in
	// turn (platform.EachTenant).
	Scoped []string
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
	"users":                "SELECT(id,username,status,role,kind,expires_at,section_prefs),UPDATE(last_seen_at)",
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
	// What is done in a tenant goes to its trail, with the change it
	// records. The row's tenant is the session's, whatever is written.
	"audit": "INSERT",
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
		if o.Confined {
			maps.Copy(out, o.Uses)
		}
	}
	// A module that only reads another's table never narrows what its owner
	// may do.
	for _, o := range opened {
		if !o.Confined {
			continue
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
			{"GET /api/tenant/roles", "admin"},
			{"POST /api/tenant/roles", "admin"},
			{"PUT /api/tenant/roles/{role}", "admin"},
			{"DELETE /api/tenant/roles/{role}", "admin"},
			{"GET /api/tenant/groups", "admin"},
			{"POST /api/tenant/groups", "admin"},
			{"PUT /api/tenant/groups/{group}", "admin"},
			{"DELETE /api/tenant/groups/{group}", "admin"},
			{"GET /api/tenant/activity", "viewer"},
			{"GET /api/tenant/copies", "admin"},
			{"POST /api/tenant/copies", "admin"},
			{"GET /api/tenant/copies/{copy}/file", "admin"},
			{"DELETE /api/tenant/copies/{copy}", "admin"},
			{"GET /api/tenant/policy", "viewer"},
			{"PUT /api/tenant/policy", "viewer"},
			{"GET /api/tenant/support", "admin"},
			{"POST /api/tenant/support/{id}/approve", "admin"},
			{"POST /api/tenant/support/{id}/end", "admin"},
			{"GET /api/tenant/sign-in", "admin"},
			{"PUT /api/tenant/sign-in/provider", "owner"},
			{"DELETE /api/tenant/sign-in/provider", "owner"},
			{"PUT /api/tenant/sign-in/required", "owner"},
			{"POST /api/tenant/sign-in/test", "owner"},
			{"PUT /api/tenant/sign-in/mappings", "owner"},
			{"DELETE /api/tenant/sign-in/mappings/{id}", "owner"},
			{"POST /api/tenant/sign-in/domains", "owner"},
			{"POST /api/tenant/sign-in/domains/{id}/check", "owner"},
			{"DELETE /api/tenant/sign-in/domains/{id}", "owner"},
			{"GET /api/tenant/sections", "viewer"},
			// Search This Tenant asks the lists below as the person, and each
			// member keeps their own Quick Access (search.go).
			{"GET /api/tenant/search", "viewer"},
			{"GET /api/tenant/quick-access", "viewer"},
			{"PUT /api/tenant/quick-access", "viewer"},
			{"GET /api/tenant/start", "viewer"},
			{"PUT /api/tenant/start", "admin"},
			{"PUT /api/tenant/sections", "admin"},
			// Usage and the billing status (TN7), read-only: Owners, Admins
			// and Billing members (roleAllows), as the handlers check again.
			{"GET /api/tenant/usage", "billing"},
			{"GET /api/tenant/billing", "billing"},
			// A reseller's customers (resellers.go); 404 for other tenants.
			{"GET /api/tenant/customers", "admin"},
			{"POST /api/tenant/customers", "admin"},
			{"GET /api/tenant/customers/{id}", "admin"},
			{"PUT /api/tenant/customers/{id}", "admin"},
			{"GET /api/tenant/customers/{id}/members", "admin"},
			{"POST /api/tenant/customers/{id}/invitation", "admin"},
			{"POST /api/tenant/customers/{id}/suspend", "admin"},
			{"POST /api/tenant/customers/{id}/resume", "admin"},
			{"POST /api/tenant/customers/{id}/archive", "admin"},
			{"POST /api/tenant/customers/{id}/support", "admin"},
			// TN5 part three: the servers offered to the tenant, its own
			// containers on them, and their logs and metrics.
			{"GET /api/tenant/servers", "viewer"},
			{"GET /api/tenant/servers/enrolment", "admin"},
			{"POST /api/tenant/servers/enrolment", "admin"},
			{"DELETE /api/tenant/servers/enrolment/{id}", "admin"},
			{"POST /api/tenant/servers/{id}/remove", "admin"},
			{"GET /api/tenant/servers/{id}/containers", "viewer"},
			{"GET /api/tenant/logs", "viewer"},
			{"GET /api/tenant/metrics", "viewer"},
			{"GET /api/tenant/telemetry", "billing"},
			{"PUT /api/tenant/telemetry", "admin"},
			{"POST /api/tenant/telemetry/delete", "admin"},
			{"GET /api/tenant/telemetry/export", "viewer"},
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
			{"GET /api/tenant/stacks/{id}/versions", "viewer"},
			{"GET /api/tenant/registries", "viewer"},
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
			{"GET /api/tenant/email", "admin"},
			{"PUT /api/tenant/email", "admin"},
			{"POST /api/tenant/email/test", "admin"},
			{"POST /api/tenant/email/signing-key", "admin"},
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
		// AI tools (MCP) with a key made here get the tenant's tools
		// (mcp/tenant.go). Each tool calls a route of this list in process,
		// which passes the gate again, so the endpoint itself reads nothing.
		Key: "mcp", Section: "tenant/api-keys", Confined: true, Stateless: true,
		Routes: []Route{{"POST /api/mcp", "viewer"}},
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
		// Advertising: the accounts the platform shows the tenant, as
		// copies of what ran and what it cost, written for it by the
		// platform. Everything else about ads stays closed
		// (docs/ADVERTISING.md).
		Key: "advertising", Section: "tenant/advertising", Confined: true,
		Tables: []string{"advertising_client_reports", "advertising_client_pictures"},
		Routes: []Route{
			{"GET /api/advertising/client", "viewer"},
			{"GET /api/advertising/client/pictures/{id}", "viewer"},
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
		Tables: []string{"chatops_activity", "chatops_channels", "chatops_codes", "chatops_config", "chatops_config_versions", "chatops_connections", "chatops_links", "chatops_postings", "chatops_posts", "chatops_rate", "chatops_requests", "chatops_rooms", "chatops_runs", "chatops_seen"},
		Routes: []Route{
			{"GET /api/chatops", "viewer"},
			{"GET /api/chatops/activity", "admin"},
			{"POST /api/chatops/connections", "admin"},
			{"PUT /api/chatops/connections/{id}", "admin"},
			{"DELETE /api/chatops/connections/{id}", "admin"},
			{"POST /api/chatops/connections/{id}/register", "admin"},
			{"POST /api/chatops/connections/{id}/test", "admin"},
			{"GET /api/chatops/connections/{id}/teams-app", "admin"},
			{"GET /api/chatops/config", "admin"},
			{"PUT /api/chatops/config", "admin"},
			{"POST /api/chatops/config/discard", "admin"},
			{"POST /api/chatops/config/publish", "admin"},
			{"GET /api/chatops/config/versions", "admin"},
			{"POST /api/chatops/config/versions/{number}/restore", "admin"},
			{"POST /api/chatops/config/try", "admin"},
			{"POST /api/chatops/config/test", "admin"},
			{"GET /api/chatops/roles", "admin"},
			{"GET /api/chatops/posts", "admin"},
			{"POST /api/chatops/posts", "admin"},
			{"POST /api/chatops/posts/preview", "admin"},
			{"PUT /api/chatops/posts/{id}", "admin"},
			{"DELETE /api/chatops/posts/{id}", "admin"},
			{"POST /api/chatops/posts/{id}/send", "admin"},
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
	{
		// Docs: the tenant's own spaces (docs/DOCS-WORKSPACE.md). Rights
		// on spaces and pages decide who reads and writes, so the routes
		// need only a member; Owners and Admins administer every space.
		// Live blocks, linked assets, Runbooks, imports, Git sync and
		// Route Through read the platform's modules and stay closed.
		Key: "docs", Section: "tenant/docs", Confined: true,
		Tables: []string{"docs_settings", "docs_spaces", "docs_pages", "docs_page_versions", "docs_drafts", "docs_redirects", "docs_permissions", "docs_attachments", "docs_blobs", "docs_links", "docs_recent_searches", "docs_page_services", "docs_import_jobs", "docs_import_items", "docs_import_map", "docs_git_sync", "docs_git_files", "docs_public_sites", "docs_public_pages", "docs_comments", "docs_watches", "docs_digests", "docs_import_chunks", "docs_comment_edits", "docs_notices", "docs_limits"},
		// Rights name the tenant's groups and people. These tables have no
		// policy of their own, so every query names the tenant and only
		// the columns that say who belongs where are open.
		Uses: map[string]string{
			"tenant_groups":        "SELECT(id,tenant_id,name)",
			"tenant_group_members": "SELECT",
			"tenant_members":       "SELECT(tenant_id,user_id,role,removed_at)",
		},
		Routes: []Route{
			{"GET /api/docs/settings", "viewer"},
			{"PUT /api/docs/settings", "admin"},
			{"GET /api/docs/principals", "viewer"},
			{"GET /api/docs/search", "viewer"},
			{"GET /api/docs/recent-searches", "viewer"},
			{"DELETE /api/docs/recent-searches", "viewer"},
			{"GET /api/docs/trash", "viewer"},
			{"GET /api/docs/templates", "viewer"},
			{"GET /api/docs/spaces", "viewer"},
			{"POST /api/docs/spaces", "viewer"},
			{"GET /api/docs/spaces/{space}", "viewer"},
			{"PUT /api/docs/spaces/{space}", "viewer"},
			{"DELETE /api/docs/spaces/{space}", "viewer"},
			{"POST /api/docs/spaces/{space}/restore", "viewer"},
			{"GET /api/docs/spaces/{space}/tree", "viewer"},
			{"GET /api/docs/spaces/{space}/resolve", "viewer"},
			{"GET /api/docs/spaces/{space}/links", "viewer"},
			{"GET /api/docs/spaces/{space}/tags", "viewer"},
			{"GET /api/docs/spaces/{space}/health", "viewer"},
			{"GET /api/docs/spaces/{space}/export", "viewer"},
			{"GET /api/docs/spaces/{space}/permissions", "viewer"},
			{"PUT /api/docs/spaces/{space}/permissions", "viewer"},
			{"GET /api/docs/spaces/{space}/site", "viewer"},
			{"PUT /api/docs/spaces/{space}/site", "admin"},
			{"POST /api/docs/spaces/{space}/site/verify", "admin"},
			{"GET /api/docs/spaces/{space}/site/pages", "viewer"},
			{"GET /api/docs/sites/{slug}/sign-in", "viewer"},
			{"POST /api/docs/pages", "viewer"},
			{"GET /api/docs/pages/{id}", "viewer"},
			{"PUT /api/docs/pages/{id}", "viewer"},
			{"DELETE /api/docs/pages/{id}", "viewer"},
			{"POST /api/docs/pages/{id}/restore", "viewer"},
			{"POST /api/docs/pages/{id}/move", "viewer"},
			{"POST /api/docs/pages/{id}/publish", "viewer"},
			{"POST /api/docs/pages/{id}/unpublish", "viewer"},
			{"GET /api/docs/pages/{id}/export", "viewer"},
			{"GET /api/docs/pages/{id}/versions", "viewer"},
			{"GET /api/docs/pages/{id}/versions/{revision}", "viewer"},
			{"POST /api/docs/pages/{id}/versions/{revision}/restore", "viewer"},
			{"GET /api/docs/pages/{id}/draft", "viewer"},
			{"PUT /api/docs/pages/{id}/draft", "viewer"},
			{"DELETE /api/docs/pages/{id}/draft", "viewer"},
			{"GET /api/docs/pages/{id}/permissions", "viewer"},
			{"PUT /api/docs/pages/{id}/permissions", "viewer"},
			{"PUT /api/docs/pages/{id}/properties", "viewer"},
			{"GET /api/docs/pages/{id}/backlinks", "viewer"},
			{"GET /api/docs/pages/{id}/aliases", "viewer"},
			{"POST /api/docs/pages/{id}/aliases", "viewer"},
			{"DELETE /api/docs/pages/{id}/aliases", "viewer"},
			{"GET /api/docs/pages/{id}/attachments", "viewer"},
			{"POST /api/docs/pages/{id}/attachments", "viewer"},
			{"GET /api/docs/attachments/{id}", "viewer"},
			{"GET /api/docs/pages/{id}/comments", "viewer"},
			{"POST /api/docs/pages/{id}/comments", "viewer"},
			{"PUT /api/docs/comments/{id}", "viewer"},
			{"DELETE /api/docs/comments/{id}", "viewer"},
			{"PUT /api/docs/pages/{id}/watch", "viewer"},
			{"DELETE /api/docs/pages/{id}/watch", "viewer"},
			{"POST /api/docs/attachments/rescan", "admin"},
		},
	},
	{
		// Runbooks: the tenant's own guides, with instructions, checks and
		// inputs (docs/RUNBOOKS.md, "Inside a Tenant"). Their queries name
		// no tenant, so on the platform they see the platform's rows only.
		Key: "runbooks", Section: "tenant/runbooks", Confined: true,
		Closed: []string{"GET /api/runbooks/suggest"},
		Scoped: []string{"/api/runbooks", "/api/runbook-runs"},
		Tables: []string{"runbooks", "runbook_versions", "runbook_links", "runbook_runs", "runbook_run_steps", "runbook_run_attempts"},
		Uses:   map[string]string{"tenant_members": "SELECT(tenant_id,user_id,role,removed_at)"},
		Routes: []Route{
			{"GET /api/runbooks", "viewer"},
			{"POST /api/runbooks", "operator"},
			{"GET /api/runbooks/{id}", "viewer"},
			{"PUT /api/runbooks/{id}", "operator"},
			{"DELETE /api/runbooks/{id}", "operator"},
			{"POST /api/runbooks/{id}/restore", "operator"},
			{"DELETE /api/runbooks/{id}/draft", "operator"},
			{"POST /api/runbooks/{id}/publish", "operator"},
			{"GET /api/runbooks/{id}/versions", "viewer"},
			{"GET /api/runbooks/{id}/versions/{version}", "viewer"},
			{"POST /api/runbooks/{id}/runs", "operator"},
			{"GET /api/runbook-runs", "viewer"},
			{"GET /api/runbook-runs/{id}", "viewer"},
			{"POST /api/runbook-runs/{id}/steps/{step}/{action}", "operator"},
			{"POST /api/runbook-runs/{id}/finish", "operator"},
			{"POST /api/runbook-runs/{id}/abandon", "operator"},
		},
	},
	{
		// Flows: the tenant's own automation, made of the nodes on
		// flows.tenantNodes (docs/FLOWS.md, "Inside a Tenant"). A request is
		// confined; a run is Core's own work as the tenant and passes the gate
		// with every call it makes (flowgate.go). Starting and cancelling a run
		// writes the platform's queue, which the confined role only reads.
		Key: "flows", Section: "tenant/flows", Confined: true,
		Scoped: []string{"/api/flows", "/api/flow-runs", "/api/schedules", "/api/http-routes"},
		Closed: []string{"GET /api/flows/languages", "GET /api/flows/work-rules", "GET /api/flows/insights", "GET /api/flows/settings", "PUT /api/flows/settings"},
		Tables: []string{"flows", "flow_versions", "flow_runs", "flow_node_runs", "flow_waits", "flow_responses", "flow_plugin_hooks", "flow_unattended_grants", "schedules", "http_routes"},
		Uses:   map[string]string{"jobs": "SELECT"},
		Routes: []Route{
			{"GET /api/flows", "viewer"},
			{"POST /api/flows", "operator"},
			{"POST /api/flows/check", "operator"},
			{"POST /api/flows/test", "operator"},
			{"GET /api/flows/node-types", "viewer"},
			{"GET /api/flows/expressions/helpers", "viewer"},
			{"GET /api/flows/{id}", "viewer"},
			{"PUT /api/flows/{id}", "operator"},
			{"DELETE /api/flows/{id}", "operator"},
			{"POST /api/flows/{id}/run", "operator"},
			{"GET /api/flows/{id}/runs", "viewer"},
			{"GET /api/flows/{id}/graph", "viewer"},
			{"GET /api/flows/{id}/versions", "viewer"},
			{"GET /api/flows/{id}/versions/{version}", "viewer"},
			{"POST /api/flows/{id}/versions/{version}/restore", "operator"},
			{"GET /api/flows/{id}/expressions/context", "viewer"},
			{"POST /api/flows/{id}/expressions/evaluate", "operator"},
			{"GET /api/flows/{id}/nodes/{node}/webhook", "operator"},
			{"POST /api/flows/{id}/nodes/{node}/webhook/secret", "operator"},
			{"POST /api/schedules/preview", "viewer"},
			{"GET /api/flow-runs/{job}", "viewer"},
			{"GET /api/flow-runs/{job}/nodes/{path}", "viewer"},
			{"POST /api/flow-runs/{job}/cancel", "operator"},
			{"POST /api/flow-runs/{job}/restart", "operator"},
			{"POST /api/flow-runs/{job}/cancel-retry", "operator"},
		},
	},
	{
		// Plugins: the ones an administrator turned on for the tenant, with
		// the tenant's own connections or the scopes it was given
		// (docs/PLUGINS.md, "Plugins inside tenants"). What is installed is
		// read as Core's own work, and a handler runs as that too, held to
		// its tenant by plugins/tenants.go; its token comes back through
		// the gate as the person.
		Key: "plugins", Section: "tenant/plugins", Confined: true,
		Tables: []string{"plugin_tenants", "plugin_tenant_connections", "plugin_tenant_scopes"},
		Routes: []Route{
			{"GET /api/tenant/plugins", "viewer"},
			{"GET /api/tenant/plugins/{id}", "viewer"},
			{"GET /api/tenant/plugins/{id}/icons/{path...}", "viewer"},
			{"GET /api/tenant/plugins/{id}/connections", "viewer"},
			{"POST /api/tenant/plugins/{id}/connections", "admin"},
			{"PUT /api/tenant/plugins/{id}/connections/{conn}", "admin"},
			{"DELETE /api/tenant/plugins/{id}/connections/{conn}", "admin"},
			{"POST /api/tenant/plugins/{id}/connections/{conn}/test", "admin"},
			{"POST /api/tenant/plugins/{id}/call/{handler}", "viewer"},
			{"POST /api/tenant/plugins/{id}/consoles/{console}/tickets", "viewer"},
			{"GET /api/tenant/plugins/{id}/consoles/{console}/socket/{ticket}", "viewer"},
		},
	},
	{
		// AI Knowledge: the tenant's Docs, Runbooks and incidents searched
		// by meaning, with the built-in embedder only
		// (docs/AI-ASSISTANT.md, "Inside a Tenant"). The rest of the AI
		// area stays closed. Items are read to compare them with what was
		// indexed, and each is opened as the person before it is shown.
		Key: "knowledge", Section: "tenant/knowledge", Confined: true,
		Tables: []string{"ai_knowledge", "ai_knowledge_state", "ai_knowledge_searches"},
		Uses: map[string]string{
			"ai_policy":        "SELECT,INSERT,UPDATE(knowledge)",
			"docs_pages":       "SELECT",
			"docs_spaces":      "SELECT",
			"runbooks":         "SELECT",
			"runbook_versions": "SELECT",
			"incidents":        "SELECT",
		},
		Routes: []Route{
			{"GET /api/tenant/knowledge", "viewer"},
			{"PUT /api/tenant/knowledge", "admin"},
			{"POST /api/tenant/knowledge/index", "admin"},
			{"GET /api/tenant/knowledge/search", "viewer"},
		},
	},
	{
		// Status Page: the tenant's one public page, its services, updates
		// and domains (docs/STATUS-PAGES.md, "Inside a Tenant"). Only these routes
		// exist there; the platform's Status pages see the platform's rows.
		Key: "status-page", Section: "tenant/status-page", Confined: true,
		Scoped: []string{"/api/uptime"},
		Tables: []string{"uptime_monitors", "uptime_monitor_tags", "uptime_state", "uptime_beats", "uptime_stats", "uptime_pages", "uptime_page_groups", "uptime_page_monitors", "uptime_assets", "uptime_domains", "uptime_incidents", "uptime_incident_updates"},
		Uses:   map[string]string{"uptime_tags": "SELECT"},
		Routes: []Route{
			{"GET /api/tenant/status-page", "viewer"},
			{"PUT /api/tenant/status-page", "admin"},
			{"POST /api/tenant/status-page/services", "operator"},
			{"PUT /api/tenant/status-page/services/{id}", "operator"},
			{"DELETE /api/tenant/status-page/services/{id}", "operator"},
			{"POST /api/tenant/status-page/updates", "operator"},
			{"PUT /api/tenant/status-page/updates/{id}", "operator"},
			{"DELETE /api/tenant/status-page/updates/{id}", "operator"},
			{"POST /api/tenant/status-page/domains", "admin"},
			{"POST /api/tenant/status-page/domains/{id}/check", "admin"},
			{"DELETE /api/tenant/status-page/domains/{id}", "admin"},
		},
	},
	{
		// Incidents and on-call: the tenant's own incidents, schedules,
		// escalation policies, integrations and paging providers
		// (docs/INCIDENTS.md, "Inside a Tenant"). What a responder may do on
		// an incident is decided there, so those routes are open to every
		// member. A person's contact methods are theirs in every tenant and
		// are read as the platform's (incidents/tenants.go); confined work
		// sees which they have, never an address.
		Key: "incidents", Section: "tenant/oncall", Confined: true,
		Scoped: []string{"/api/incidents", "/api/incident-pages", "/api/incident-rules", "/api/incident-integrations", "/api/incident-providers", "/api/incident-assets",
			"/api/action-items", "/api/oncall", "/api/me/oncall", "/api/escalation-policies"},
		Tables: []string{"incident_settings", "incidents", "incident_resources", "incident_signals", "incident_responders", "incident_events", "incident_signal_queue", "incident_rules", "incident_paging_providers", "incident_pages", "incident_contact_tests", "incident_integrations", "incident_inbound", "incident_reviews", "incident_action_items", "oncall_schedules", "oncall_layers", "oncall_overrides", "oncall_unavailable", "oncall_swaps", "oncall_notes", "escalation_policies", "escalation_steps"},
		Uses: map[string]string{
			"contact_methods":         "SELECT(id,user_id,kind,hint,verified_at,created_at)",
			"notification_rules":      "SELECT",
			"alerters":                "SELECT(id,name,kind,enabled)",
			"workspaces":              "SELECT(id,name)",
			"incident_asset_settings": "SELECT(asset_id,escalation_policy_id)",
			"tenant_groups":           "SELECT(id,tenant_id,name)",
			"tenant_group_members":    "SELECT",
			"tenant_members":          "SELECT(tenant_id,user_id,role,removed_at)",
		},
		Routes: []Route{
			{"GET /api/incidents", "viewer"},
			{"POST /api/incidents", "operator"},
			{"GET /api/incidents/settings", "admin"},
			{"PUT /api/incidents/settings", "admin"},
			{"GET /api/incidents/reports", "viewer"},
			{"GET /api/incidents/{id}", "viewer"},
			{"PATCH /api/incidents/{id}", "viewer"},
			{"POST /api/incidents/{id}/acknowledge", "viewer"},
			{"POST /api/incidents/{id}/investigate", "viewer"},
			{"POST /api/incidents/{id}/mitigate", "viewer"},
			{"POST /api/incidents/{id}/resolve", "viewer"},
			{"POST /api/incidents/{id}/reopen", "viewer"},
			{"POST /api/incidents/{id}/responders", "viewer"},
			{"DELETE /api/incidents/{id}/responders/{user}", "viewer"},
			{"POST /api/incidents/{id}/notes", "viewer"},
			{"PATCH /api/incidents/{id}/notes/{event}", "viewer"},
			{"DELETE /api/incidents/{id}/notes/{event}", "viewer"},
			{"POST /api/incidents/{id}/events/{event}/pin", "viewer"},
			{"GET /api/incidents/{id}/timeline", "viewer"},
			{"POST /api/incidents/{id}/merge", "operator"},
			{"GET /api/incidents/{id}/pages", "viewer"},
			{"POST /api/incident-pages/{id}/retry", "admin"},
			{"GET /api/incidents/{id}/review", "viewer"},
			{"PUT /api/incidents/{id}/review", "viewer"},
			{"POST /api/incidents/{id}/review/publish", "viewer"},
			{"POST /api/incidents/{id}/review/reopen", "viewer"},
			{"GET /api/incidents/{id}/action-items", "viewer"},
			{"POST /api/incidents/{id}/action-items", "viewer"},
			{"PATCH /api/incidents/{id}/action-items/{item}", "viewer"},
			{"DELETE /api/incidents/{id}/action-items/{item}", "viewer"},
			{"GET /api/action-items", "viewer"},
			{"GET /api/incident-rules", "admin"},
			{"POST /api/incident-rules", "admin"},
			{"PUT /api/incident-rules/{id}", "admin"},
			{"DELETE /api/incident-rules/{id}", "admin"},
			{"POST /api/incident-rules/reorder", "admin"},
			{"POST /api/incident-rules/test", "admin"},
			{"GET /api/incident-integrations", "admin"},
			{"POST /api/incident-integrations", "admin"},
			{"PUT /api/incident-integrations/{id}", "admin"},
			{"DELETE /api/incident-integrations/{id}", "admin"},
			{"POST /api/incident-integrations/{id}/token", "admin"},
			{"GET /api/incident-providers", "admin"},
			{"GET /api/incident-providers/kinds", "admin"},
			{"POST /api/incident-providers", "admin"},
			{"PUT /api/incident-providers/{id}", "admin"},
			{"DELETE /api/incident-providers/{id}", "admin"},
			{"POST /api/incident-providers/{id}/test", "admin"},
			{"GET /api/oncall/schedules", "viewer"},
			{"POST /api/oncall/schedules", "admin"},
			{"GET /api/oncall/schedules/{id}", "viewer"},
			{"PUT /api/oncall/schedules/{id}", "admin"},
			{"DELETE /api/oncall/schedules/{id}", "admin"},
			{"GET /api/oncall/schedules/{id}/shifts", "viewer"},
			{"GET /api/oncall/schedules/{id}/overrides", "viewer"},
			{"POST /api/oncall/schedules/{id}/overrides", "viewer"},
			{"DELETE /api/oncall/schedules/{id}/overrides/{override}", "viewer"},
			{"POST /api/oncall/schedules/{id}/ics", "admin"},
			{"DELETE /api/oncall/schedules/{id}/ics", "admin"},
			{"GET /api/oncall/schedules/{id}/notes", "viewer"},
			{"POST /api/oncall/schedules/{id}/notes", "viewer"},
			{"DELETE /api/oncall/schedules/{id}/notes/{note}", "viewer"},
			{"POST /api/oncall/schedules/{id}/swaps", "viewer"},
			{"POST /api/oncall/swaps/{id}/{answer}", "viewer"},
			{"GET /api/oncall/now", "viewer"},
			{"POST /api/oncall/page", "operator"},
			{"GET /api/me/oncall", "viewer"},
			{"GET /api/me/oncall/unavailable", "viewer"},
			{"POST /api/me/oncall/unavailable", "viewer"},
			{"DELETE /api/me/oncall/unavailable/{id}", "viewer"},
			{"GET /api/me/oncall/swaps", "viewer"},
			{"GET /api/me/contact-methods", "viewer"},
			{"POST /api/me/contact-methods", "viewer"},
			{"PUT /api/me/contact-methods/{id}", "viewer"},
			{"DELETE /api/me/contact-methods/{id}", "viewer"},
			{"POST /api/me/contact-methods/{id}/verify", "viewer"},
			{"POST /api/me/contact-methods/{id}/test", "viewer"},
			{"GET /api/me/notification-rules", "viewer"},
			{"PUT /api/me/notification-rules", "viewer"},
			{"GET /api/escalation-policies", "viewer"},
			{"POST /api/escalation-policies", "admin"},
			{"GET /api/escalation-policies/{id}", "viewer"},
			{"PUT /api/escalation-policies/{id}", "admin"},
			{"DELETE /api/escalation-policies/{id}", "admin"},
			{"POST /api/escalation-policies/{id}/test", "admin"},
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
	"GET /api/tenant/copies":                                        "tenant/activity",
	"POST /api/tenant/copies":                                       "tenant/activity",
	"GET /api/tenant/copies/{copy}/file":                            "tenant/activity",
	"DELETE /api/tenant/copies/{copy}":                              "tenant/activity",
	"GET /api/tenant/policy":                                        "tenant/policy",
	"GET /api/tenant/support":                                       "tenant/policy",
	"POST /api/tenant/support/{id}/approve":                         "tenant/policy",
	"POST /api/tenant/support/{id}/end":                             "tenant/policy",
	"PUT /api/tenant/policy":                                        "tenant/policy",
	"GET /api/tenant/usage":                                         "tenant/usage",
	"GET /api/tenant/billing":                                       "tenant/billing",
	"GET /api/tenant/customers":                                     resellerSection,
	"POST /api/tenant/customers":                                    resellerSection,
	"GET /api/tenant/customers/{id}":                                resellerSection,
	"PUT /api/tenant/customers/{id}":                                resellerSection,
	"GET /api/tenant/customers/{id}/members":                        resellerSection,
	"POST /api/tenant/customers/{id}/invitation":                    resellerSection,
	"POST /api/tenant/customers/{id}/suspend":                       resellerSection,
	"POST /api/tenant/customers/{id}/resume":                        resellerSection,
	"POST /api/tenant/customers/{id}/archive":                       resellerSection,
	"POST /api/tenant/customers/{id}/support":                       resellerSection,
	"GET /api/tenant/servers":                                       "tenant/servers",
	"GET /api/tenant/servers/enrolment":                             "tenant/servers",
	"POST /api/tenant/servers/enrolment":                            "tenant/servers",
	"DELETE /api/tenant/servers/enrolment/{id}":                     "tenant/servers",
	"POST /api/tenant/servers/{id}/remove":                          "tenant/servers",
	"GET /api/tenant/servers/{id}/containers":                       "tenant/servers",
	"GET /api/tenant/logs":                                          "tenant/logs",
	"GET /api/tenant/metrics":                                       "tenant/logs",
	"GET /api/tenant/telemetry":                                     "tenant/usage",
	"PUT /api/tenant/telemetry":                                     "tenant/usage",
	"POST /api/tenant/telemetry/delete":                             "tenant/usage",
	"GET /api/tenant/telemetry/export":                              "tenant/logs",
	"POST /api/tenant/servers/{id}/containers":                      "tenant/servers",
	"POST /api/tenant/servers/{id}/containers/{container}/{action}": "tenant/servers",
	"DELETE /api/tenant/servers/{id}/containers/{container}":        "tenant/servers",
	"GET /api/tenant/apps":                                          "tenant/stacks",
	"POST /api/tenant/apps/{source}/{app}/install":                  "tenant/stacks",
	"GET /api/tenant/stacks":                                        "tenant/stacks",
	"POST /api/tenant/stacks":                                       "tenant/stacks",
	"GET /api/tenant/stacks/{id}":                                   "tenant/stacks",
	"GET /api/tenant/stacks/{id}/versions":                          "tenant/stacks",
	"GET /api/tenant/registries":                                    "tenant/stacks",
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
	"GET /api/tenant/email":                                         "tenant/email",
	"PUT /api/tenant/email":                                         "tenant/email",
	"POST /api/tenant/email/test":                                   "tenant/email",
	"POST /api/tenant/email/signing-key":                            "tenant/email",
	"GET /api/tenant/sign-in":                                       "tenant/sign-in",
	"PUT /api/tenant/sign-in/provider":                              "tenant/sign-in",
	"DELETE /api/tenant/sign-in/provider":                           "tenant/sign-in",
	"PUT /api/tenant/sign-in/required":                              "tenant/sign-in",
	"POST /api/tenant/sign-in/test":                                 "tenant/sign-in",
	"PUT /api/tenant/sign-in/mappings":                              "tenant/sign-in",
	"DELETE /api/tenant/sign-in/mappings/{id}":                      "tenant/sign-in",
	"POST /api/tenant/sign-in/domains":                              "tenant/sign-in",
	"POST /api/tenant/sign-in/domains/{id}/check":                   "tenant/sign-in",
	"DELETE /api/tenant/sign-in/domains/{id}":                       "tenant/sign-in",
	"GET /api/tenant/roles":                                         "tenant/roles",
	"POST /api/tenant/roles":                                        "tenant/roles",
	"PUT /api/tenant/roles/{role}":                                  "tenant/roles",
	"DELETE /api/tenant/roles/{role}":                               "tenant/roles",
	"GET /api/tenant/groups":                                        "tenant/groups",
	"POST /api/tenant/groups":                                       "tenant/groups",
	"PUT /api/tenant/groups/{group}":                                "tenant/groups",
	"DELETE /api/tenant/groups/{group}":                             "tenant/groups",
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

// closes reports whether a closed pattern matches, each segment compared as
// the router reads it, so an escaped letter does not get past.
func closes(pattern string, r *http.Request) bool {
	parts := strings.Split(r.URL.EscapedPath(), "/")
	for i, p := range parts {
		plain, err := url.PathUnescape(p)
		if err != nil || strings.Contains(plain, "/") {
			plain = "x"
		}
		parts[i] = plain
	}
	return matchRoute(pattern, r.Method, strings.Join(parts, "/"))
}

func openRoute(r *http.Request) (served, bool) {
	for _, o := range opened {
		for _, p := range o.Closed {
			if closes(p, r) {
				return served{}, false
			}
		}
	}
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

// scopedPath reports whether a path belongs to a module whose platform
// pages show the platform's rows only (Opened.Scoped).
func scopedPath(path string) bool {
	for _, o := range opened {
		for _, p := range o.Scoped {
			if path == p || strings.HasPrefix(path, p+"/") {
				return true
			}
		}
	}
	return false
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
