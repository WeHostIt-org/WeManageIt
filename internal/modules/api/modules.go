package api

import (
	"strings"

	"wemanageit/internal/edition"
	"wemanageit/internal/modules/auth"
)

// moduleRules map catalog routes to the module that serves them (an
// edition.Modules ID; see internal/edition). A key is a path prefix in
// whole segments, where {} stands for any parameter, optionally preceded by
// a method; the longest matching key wins, and a key with a method wins
// over the same prefix without one. TestEveryRouteHasAModule checks every
// catalog route against the package that registers its handler.
var moduleRules = map[string]string{
	"/api/aci":                                    "aci",
	"/api/action-codebases":                       "actions",
	"/api/action-dependencies":                    "actions",
	"/api/action-dependency-sets":                 "actions",
	"/api/action-items":                           "incidents",
	"/api/actions":                                "actions",
	"/api/actions/{}/collaborate":                 "workspaces",
	"/api/app-catalog":                            "appcatalog",
	"/api/addons":                                 "addons",
	"/api/addons/step-ca":                         "stepca",
	"/api/agent-keys":                             "agents",
	"/api/component-sources":                      "components",
	"/api/agent-library/configurations":           "flows",
	"/api/agent-library/sandboxes":                "actions",
	"/api/agent-library/volumes":                  "actions",
	"/api/agents":                                 "agents",
	"/api/alert-deliveries":                       "alerts",
	"/api/ai":                                     "ai",
	"/api/alerters":                               "alerts",
	"/api/alerts":                                 "alerts",
	"/api/approvals":                              "approvals",
	"/api/ai-sessions":                            "flows",
	"/api/apps":                                   "apps",
	"/api/attention":                              "resources",
	"/api/audit":                                  "audit",
	"/api/auth":                                   "auth",
	"/api/auth/scopes":                            "api",
	"/api/authentication":                         "auth",
	"/api/backup-coverage":                        "backuppolicies",
	"/api/backup-dashboard":                       "backuppolicies",
	"/api/backup-downloads":                       "backuppolicies",
	"/api/backup-gate":                            "backuppolicies",
	"/api/backup-holds":                           "backuppolicies",
	"/api/backup-limits":                          "backuppolicies",
	"/api/backup-policies":                        "backuppolicies",
	"/api/backup-recovery":                        "backuppolicies",
	"/api/backup-recovery-points":                 "backuppolicies",
	"/api/backup-repositories":                    "backuppolicies",
	"/api/backup-restores":                        "backuppolicies",
	"/api/backup-restore-tests":                   "backuppolicies",
	"/api/backup-servers":                         "backuppolicies",
	"/api/backup-snapshots":                       "backuppolicies",
	"/api/backups":                                "backups",
	"/api/badge":                                  "uptime",
	"/api/builders":                               "builders",
	"/api/builds":                                 "builds",
	"/api/changes":                                "changes",
	"/api/checkouts":                              "checkouts",
	"/api/ci-results":                             "delivery",
	"/api/ci-tests":                               "delivery",
	"/api/docs":                                   "docs",
	"/api/work":                                   "work",
	"/api/chatops":                                "chatops",
	"/hooks/chatops":                              "chatops",
	"/api/client-errors":                          "clienterrors",
	"/api/cloud":                                  "cloud",
	"/api/compliance":                             "compliance",
	"/api/deploy-policies":                        "compliance",
	"/api/connection-resources":                   "connresources",
	"/api/costs":                                  "costs",
	"/api/right-sizing":                           "rightsizing",
	"/api/credentials":                            "connresources",
	"/api/dashboard-folders":                      "dashboards",
	"/api/dashboard-playlists":                    "dashboards",
	"/api/dashboard-import":                       "dashboards",
	"/api/dashboard-library-panels":               "dashboards",
	"/api/dashboards":                             "dashboards",
	"/api/desktop":                                "versions",
	"/api/environments":                           "environments",
	"/api/environments/{}/compose-projects":       "stacks",
	"/api/environments/{}/containers":             "containers",
	"/api/environments/{}/crowdsec":               "crowdsec",
	"/api/environments/{}/fail2ban":               "fail2ban",
	"/api/environments/{}/firewall":               "firewall",
	"/api/environments/{}/fim":                    "secanalytics",
	"/api/environments/{}/assessment":             "secanalytics",
	"/api/environments/{}/health":                 "containers",
	"/api/environments/{}/host":                   "hosts",
	"/api/environments/{}/host/files/settings":    "files",
	"/api/environments/{}/host/files/change":      "files",
	"/api/environments/{}/host/files/download":    "files",
	"/api/environments/{}/host/files/uploads":     "files",
	"PUT /api/environments/{}/host/files/content": "files",
	"/api/environments/{}/images":                 "containers",
	"/api/environments/{}/kubernetes":             "kubernetes",
	"/api/environments/{}/networks":               "containers",
	"/api/environments/{}/plugin-panels":          "plugins",
	"/api/environments/{}/stats":                  "containers",
	"/api/environments/{}/volumes":                "containers",
	"/api/environments/{}/web-address":            "webviews",
	"/api/environments/{}/web-apps":               "webviews",
	"/api/escalation-policies":                    "incidents",
	"/api/detections":                             "secanalytics",
	"/api/cases":                                  "secanalytics",
	"/api/fim":                                    "secanalytics",
	"/api/assessments":                            "secanalytics",
	"/api/hunt":                                   "secanalytics",
	"/api/secret-scanning":                        "secanalytics",
	"/api/secrets":                                "secrets",
	"/api/secret-rotations":                       "secrets",
	"/api/secret-access":                          "secrets",
	"/api/secret-stores":                          "secrets",
	"/api/secret-references/{}":                   "secrets",
	"/api/secret-exposures":                       "secrets",
	"/api/secret-check":                           "secrets",
	"/api/secret-commits":                         "secrets",
	"/api/secret-reports":                         "secrets",
	"/api/config-trees":                           "secrets",
	"/api/config-assignments":                     "secrets",
	"/api/config-deliveries":                      "secrets",
	"/api/secret-targets":                         "secrets",
	"/api/secret-handovers":                       "secrets",
	"/api/security-reports":                       "secanalytics",
	"/api/events":                                 "live",
	"/api/fail2ban":                               "fail2ban",
	"/api/firewall":                               "firewall",
	"/api/crowdsec":                               "crowdsec",
	"/api/intrusion":                              "crowdsec",
	"/api/file-connections":                       "fileshare",
	"/api/file-connectors":                        "fileshare",
	"/api/file-page":                              "fileshare",
	"/api/file-protocols":                         "fileshare",
	"/api/file-shares":                            "fileshare",
	"/api/file-sharing":                           "fileshare",
	"/api/fleets":                                 "fleets",
	"/api/flow-runs":                              "flows",
	"/api/flow-runs/{}/events":                    "routes",
	"/api/flows":                                  "flows",
	"/api/flows/{}/collaborate":                   "workspaces",
	"/api/flows/{}/nodes/{}/listen":               "routes",
	"/api/flows/{}/nodes/{}/chat":                 "routes",
	"/api/flows/{}/nodes/{}/chat-token":           "routes",
	"/api/flows/{}/nodes/{}/test-chat":            "routes",
	"/api/flow-templates":                         "flows",
	"/api/git":                                    "git",
	"/api/gitops":                                 "gitops",
	"/api/gitops/automations":                     "automation",
	"/api/health":                                 "health",
	"/api/host-runs":                              "actions",
	"/api/host-update-plans":                      "hosts",
	"/api/host-update-runs":                       "hosts",
	"/api/host-updates":                           "hosts",
	"/api/http-routes":                            "routes",
	"/api/iam":                                    "auth",
	"/api/image-updates":                          "updates",
	"/api/supply-chain":                           "supplychain",
	"/api/devices":                                "devices",
	"/api/ipam":                                   "ipam",
	"/api/update-bot":                             "updatebot",
	"/api/imports":                                "imports",
	"/api/incident-assets":                        "incidents",
	"/api/incident-integrations":                  "incidents",
	"/api/incident-pages":                         "incidents",
	"/api/incident-providers":                     "incidents",
	"/api/incident-rules":                         "incidents",
	"/api/incidents":                              "incidents",
	"/api/infrastructure":                         "monitoring",
	"/api/instance/config":                        "instanceconfig",
	"/api/instance/replicas":                      "replicas",
	"/api/instance/workspaces":                    "workspaces",
	"/api/instance/workspace-defaults":            "workspaces",
	"/api/inventory":                              "inventory",
	"/api/invitations":                            "workspaces",
	"/api/item-versions":                          "delivery",
	"/api/kill-switches":                          "killswitches",
	"/api/jobs":                                   "jobs",
	"/api/jobs/{}/events":                         "routes",
	"/api/jobs/{}/links":                          "delivery",
	"/api/kubeconfig":                             "kubernetes",
	"/api/kubernetes":                             "kubernetes",
	"/api/kubernetes-protection":                  "kubernetes",
	"/api/loki":                                   "observability",
	"/api/marketplace":                            "plugins",
	"/api/mcp":                                    "mcp",
	"/api/me":                                     "auth",
	"/api/me/ai":                                  "ai",
	"/api/me/contact-methods":                     "incidents",
	"/api/me/datetime":                            "settings",
	"/api/me/sections":                            "settings",
	"/api/me/onboarding":                          "settings",
	"/api/me/quick-access":                        "settings",
	"/api/me/search":                              "search",
	"/api/me/file-access":                         "fileshare",
	"/api/me/notification-rules":                  "incidents",
	"/api/me/notify":                              "notify",
	"/api/me/oncall":                              "incidents",
	"/api/me/push":                                "push",
	"/api/metrics":                                "metrics",
	"/api/monitoring":                             "monitoring",
	"/api/moves":                                  "moves",
	"/api/notifications":                          "alerts",
	"/api/notify":                                 "notify",
	"/api/observe":                                "observability",
	"/api/oncall":                                 "incidents",
	"/api/openapi.json":                           "api",
	"/api/opentelemetry":                          "opentelemetry",
	"/api/performance":                            "performance",
	"/api/pipelines":                              "pipelines",
	"/api/web-push":                               "push",
	"/api/plugin-runtime":                         "plugins",
	"/api/plugins":                                "plugins",
	"/api/procedures":                             "procedures",
	"/api/prom":                                   "observability",
	"/api/promotions":                             "delivery",
	"/api/proxmox":                                "proxmox",
	"/api/databases":                              "databases",
	"/api/network-quality":                        "netquality",
	"/api/ci-pipelines":                           "cipipelines",
	"/api/delivery-metrics":                       "deliverymetrics",
	"/api/advertising":                            "advertising",
	"/api/business":                               "business",
	"/api/web-analytics":                          "webanalytics",
	"/api/errors":                                 "errortracking",
	"/api/readiness":                              "readiness",
	"/api/recovery":                               "recovery",
	"/api/proxmox-guests":                         "proxmox",
	"/api/proxmox-expose":                         "proxmox",
	"/api/proxmox-pbs":                            "proxmox",
	"/api/proxmox-pbs-handlers":                   "proxmox",
	"/api/proxmox-pbs-migration":                  "proxmox",
	"/api/proxmox-provisioning":                   "proxmox",
	"/api/proxmox-update-plans":                   "proxmox",
	"/api/proxmox-updates":                        "proxmox",
	"/api/iac":                                    "iac",
	"/api/push":                                   "uptime",
	"/api/queue":                                  "workers",
	"/api/registries":                             "registries",
	"/api/remote":                                 "remote",
	"/api/remote-instances":                       "delivery",
	"/api/resources":                              "resources",
	"/api/resource-types":                         "connresources",
	"/api/runbook-runs":                           "runbooks",
	"/api/runbooks":                               "runbooks",
	"/api/schedules":                              "schedules",
	"/api/sample-data":                            "sampledata",
	"/api/start":                                  "startpage",
	"/api/search":                                 "search",
	"/api/secret-backends":                        "connresources",
	"/api/secret-references":                      "connresources",
	"/api/secret-leases":                          "connresources",
	"/api/security":                               "encryption",
	"/api/servers/{}/ssh":                         "stepca",
	"/api/servers/{}/teleport":                    "teleport",
	"/api/service-logs":                           "servicelogs",
	"/api/settings":                               "settings",
	"/api/sections":                               "settings",
	"/api/onboarding":                             "settings",
	"/api/quick-access":                           "settings",
	"/api/shared-values":                          "stacks",
	"/api/share-users":                            "fileshare",
	"/api/ssh-logins":                             "stepca",
	"/api/ssh-servers":                            "files",
	"/api/stacks":                                 "stacks",
	"/api/tenancy":                                "tenancy",
	"/api/tenant/knowledge":                       "ai",
	"/api/tenant/status-page":                     "uptime",
	"/api/tenant":                                 "tenancy",
	"/api/tenant/plugins":                         "plugins",
	"/api/tenants/{}/plugins":                     "plugins",
	"/api/tenants":                                "tenancy",
	"/api/stacks/{}/drift":                        "compliance",
	"/api/stacks/{}/drift/file":                   "git",
	"/api/stacks/{}/drift/propose":                "git",
	"/api/stacks/{}/git":                          "git",
	"/api/stacks/{}/webhook":                      "git",
	"/api/stack-values":                           "stacks",
	"/api/status-page":                            "uptime",
	"/api/summary":                                "resources",
	"/api/swarms":                                 "swarm",
	"/api/supporter":                              "versions",
	"/api/telemetry":                              "versions",
	"/api/teleport":                               "teleport",
	"/api/templates":                              "templates",
	"/api/terminals":                              "terminals",
	"/api/tls":                                    "certificates",
	"/api/transfer-jobs":                          "fileshare",
	"/api/triggers":                               "triggers",
	"/api/uptime":                                 "uptime",
	"/api/users":                                  "auth",
	"/api/users/{}/contact-summary":               "incidents",
	"/api/versions":                               "versions",
	"/api/vulnerabilities":                        "vulnerabilities",
	"/api/vulnerabilities/software":               "software",
	"/api/webhooks":                               "webhooks",
	"/api/webhook-tokens":                         "routes",
	"/api/websites":                               "websites",
	"/api/web-views":                              "webviews",
	"/api/worker-groups":                          "workers",
	"/api/workflow-runs":                          "actions",
	"/api/workspaces":                             "workspaces",
	"/api/workspaces/{}/components":               "components",
	"/api/workspaces/{}/datatables":               "datatables",
	"/api/workspaces/{}/dbt-projects":             "dbt",
	"/api/workspaces/{}/ducklake":                 "duckdb",
	"/api/workspaces/{}/duckdb-macros":            "duckdb",
	"/api/workspaces/{}/definitions":              "delivery",
	"/api/workspaces/{}/delivery":                 "delivery",
	"/api/workspaces/{}/encryption-key":           "connresources",
	"/api/workspaces/{}/fork":                     "delivery",
	"/api/workspaces/{}/git":                      "delivery",
	"/api/workspaces/{}/storage":                  "storage",
	"/api/ws":                                     "api",
}

// ModuleOf is the module that serves a catalog route, or "" for a route
// no rule covers (TestEveryRouteHasAModule keeps that from happening).
func ModuleOf(method, path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "{") {
			parts[i] = "{}"
		}
	}
	for n := len(parts); n > 0; n-- {
		prefix := "/" + strings.Join(parts[:n], "/")
		if m, ok := moduleRules[method+" "+prefix]; ok {
			return m
		}
		if m, ok := moduleRules[prefix]; ok {
			return m
		}
	}
	return ""
}

// alsoInRecovery are Proxmox routes the WeRecoverIt edition serves without
// the Proxmox area (server.go registers them for recovery): Proxmox
// Backup Server, and the clusters' list, inventory and vzdump backups.
// Entries with a method match that route alone; the rest match a prefix.
var alsoInRecovery = []string{"/api/proxmox-pbs", "/api/proxmox-pbs-handlers", "/api/proxmox-pbs-migration", "GET /api/proxmox",
	"GET /api/proxmox/{}/inventory", "GET /api/proxmox/{}/pbs-protection", "/api/proxmox/{}/backups"}

// servedBy reports whether an edition serves a catalog route.
func servedBy(e edition.Edition, method, path string) bool {
	if e.Has(ModuleOf(method, path)) {
		return true
	}
	if !e.Has("recovery") {
		return false
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "{") {
			parts[i] = "{}"
		}
	}
	norm := "/" + strings.Join(parts, "/")
	for _, rule := range alsoInRecovery {
		if m, p, exact := strings.Cut(rule, " "); exact {
			if m == method && p == norm {
				return true
			}
		} else if norm == rule || strings.HasPrefix(norm, rule+"/") {
			return true
		}
	}
	return false
}

// inEdition is the catalog the edition serves: the routes of its modules.
func inEdition(e edition.Edition) []route {
	if e.IsFull() {
		return catalog
	}
	out := make([]route, 0, len(catalog))
	for _, r := range catalog {
		if servedBy(e, r.method, r.path) {
			out = append(out, r)
		}
	}
	return out
}

// SpecificationFor is the OpenAPI document of what an edition serves; for
// the full edition it is Specification.
func SpecificationFor(e edition.Edition) schema { return specification(inEdition(e)) }

// AuthOperationsFor are AuthOperations an edition serves.
func AuthOperationsFor(e edition.Edition) []auth.Operation { return authOperations(inEdition(e)) }

// OperationsFor are Operations an edition serves, under the same names as
// in the full edition.
func OperationsFor(e edition.Edition) []Operation {
	all := Operations()
	if e.IsFull() {
		return all
	}
	out := make([]Operation, 0, len(all))
	for _, op := range all {
		if servedBy(e, op.Method, op.Path) {
			out = append(out, op)
		}
	}
	return out
}

// ScopesFor are the scopes an edition's routes use.
func ScopesFor(e edition.Edition) []ScopeInfo { return scopes(inEdition(e)) }

// ValidScopeFor is ValidScope against the scopes an edition's routes use.
func ValidScopeFor(e edition.Edition) func(string) bool {
	return func(entry string) bool { return validScope(entry, ScopesFor(e)) }
}
