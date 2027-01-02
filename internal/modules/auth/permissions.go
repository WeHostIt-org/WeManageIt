package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Permissions add to roles. An instance role (viewer, operator, admin)
// still decides what someone may do in general; groups, resource
// permissions and rights grant more, and in resource mode they are the
// only way non-administrators reach servers, stacks and the other
// resource kinds.
//
//   - Groups (teams) hold members, from people, providers or SCIM, with
//     their provenance; a group can carry an instance role and is a
//     principal for permissions and role templates. Everyone is a group
//     every account belongs to.
//   - Permissions grant a level (read, execute, write) on one resource,
//     every resource of a kind, or those whose name matches a regular
//     expression, plus specific permissions (logs, inspect, terminal,
//     attach, processes).
//   - Rights grant features (identity administration, deployments,
//     backups…). Some are separated from administration: with separation
//     of duties on, even administrators need them.
//   - Role templates bundle rights and permissions; they are assigned to
//     people and groups.
//
// The decision is made once per request in authorize, before any module
// runs; a permitted request runs with the role its operation needs.

const permissionSchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS super_admin boolean NOT NULL DEFAULT false;
UPDATE users SET super_admin=true WHERE role='admin' AND NOT EXISTS(SELECT 1 FROM users WHERE super_admin);
CREATE TABLE IF NOT EXISTS iam_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),mode text NOT NULL DEFAULT 'roles' CHECK(mode IN ('roles','resources')),
 transparent boolean NOT NULL DEFAULT false,separate_duties boolean NOT NULL DEFAULT false,version integer NOT NULL DEFAULT 1);
INSERT INTO iam_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS iam_groups(id uuid PRIMARY KEY,name text NOT NULL,description text NOT NULL DEFAULT '',role text NOT NULL DEFAULT '' CHECK(role IN ('','viewer','operator','admin')),
 everyone boolean NOT NULL DEFAULT false,source text NOT NULL DEFAULT 'manual',external_id text NOT NULL DEFAULT '',managers uuid[] NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS iam_groups_name ON iam_groups(lower(name));
INSERT INTO iam_groups(id,name,description,everyone,created_by) VALUES('` + EveryoneID + `','Everyone','Every account. Its permissions and roles apply to all people.',true,'system') ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS iam_group_members(group_id uuid NOT NULL REFERENCES iam_groups(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 source text NOT NULL DEFAULT 'manual',added_by text NOT NULL DEFAULT '',added_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(group_id,user_id));
CREATE INDEX IF NOT EXISTS iam_group_members_user ON iam_group_members(user_id);
CREATE TABLE IF NOT EXISTS iam_permissions(id uuid PRIMARY KEY,principal text NOT NULL,kind text NOT NULL,target text NOT NULL,level text NOT NULL CHECK(level IN ('read','execute','write')),
 specific text[] NOT NULL DEFAULT '{}',note text NOT NULL DEFAULT '',expires_at timestamptz,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS iam_permissions_principal ON iam_permissions(principal);
CREATE TABLE IF NOT EXISTS iam_roles(id uuid PRIMARY KEY,name text NOT NULL,description text NOT NULL DEFAULT '',builtin boolean NOT NULL DEFAULT false,
 rights text[] NOT NULL DEFAULT '{}',permissions jsonb NOT NULL DEFAULT '[]',version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS iam_roles_name ON iam_roles(lower(name));
CREATE TABLE IF NOT EXISTS iam_role_assignments(role_id uuid NOT NULL REFERENCES iam_roles(id) ON DELETE CASCADE,principal text NOT NULL,expires_at timestamptz,
 assigned_by text NOT NULL DEFAULT '',assigned_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(role_id,principal));
CREATE INDEX IF NOT EXISTS iam_role_assignments_principal ON iam_role_assignments(principal);
`

// EveryoneID is the group every account belongs to.
const EveryoneID = "00000000-0000-4000-8000-0000000000e0"

// DevOpsRoleID is the built-in DevOps role template.
const DevOpsRoleID = "00000000-0000-4000-8000-0000000000a7"

// Levels, lowest first.
var Levels = []string{"read", "execute", "write"}

func levelRank(l string) int {
	switch l {
	case "read":
		return 1
	case "execute":
		return 2
	case "write":
		return 3
	}
	return 0
}

// ResourceKind is a kind of resource that permissions apply to.
type ResourceKind struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Specific lists the specific permissions it supports.
	Specific []string `json:"specific"`
	table    string
}

// ResourceKinds are the kinds permissions apply to. Servers cover their
// containers, images, networks, volumes, host and terminals.
var ResourceKinds = []ResourceKind{
	{"server", "Servers", []string{"logs", "inspect", "terminal", "attach", "processes"}, "environments"},
	{"stack", "Compose stacks", []string{"logs"}, "stacks"},
	{"build", "Builds", []string{}, "builds"},
	{"repository", "Git repositories", []string{}, "git_repositories"},
	{"checkout", "Checkouts", []string{}, "checkouts"},
	{"procedure", "Procedures", []string{}, "procedures"},
	{"registry", "Registries", []string{}, "registries"},
	{"prefix", "Network prefixes", []string{}, "ipam_prefixes"},
	{"site", "Network sites", []string{}, "ipam_sites"},
	{"backup-policy", "Backup policies", []string{}, "backup_policies"},
	{"swarm", "Docker Swarms", []string{"logs", "inspect"}, "swarms"},
	{"uptime-monitor", "Uptime monitors", []string{}, "uptime_monitors"},
	{"status-page", "Status pages", []string{}, "uptime_pages"},
	// Databases on the Databases page: read opens an instance's live view.
	{"database", "Databases", []string{}, "database_instances"},
}

func kindOf(name string) (ResourceKind, bool) {
	for _, k := range ResourceKinds {
		if k.Name == name {
			return k, true
		}
	}
	return ResourceKind{}, false
}

// Specific permissions, beyond a level.
var Specifics = map[string]string{
	"logs":      "Read container, service and pod logs",
	"inspect":   "Read Docker inspections and image history",
	"terminal":  "Open terminals and run one-off commands",
	"attach":    "Attach to other people's terminals",
	"processes": "List the processes running in containers",
}

// Right is a feature-specific right.
type Right struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Separated rights are not part of administration when separation of
	// duties is on: administrators need them too.
	Separated bool `json:"separated"`
	match     []string
}

// Rights are matched against the API catalog: "METHOD /path" with * as
// any method and a trailing * as any path below. A leading ! excludes.
var Rights = []Right{
	{Name: "identity.admin", Label: "Identity administration", Description: "Users, groups, permissions, role templates, providers, mappings, invitations, reviews and sessions. It never makes someone an administrator or super administrator, and never grants rights its holder does not have.",
		match: []string{"* /api/authentication/*", "* /api/users*", "* /api/iam/*", "!PUT /api/authentication/policy", "!PUT /api/authentication/settings", "!PUT /api/iam/settings", "!PUT /api/iam/users/{id}/super-admin"}},
	{Name: "infrastructure.admin", Label: "Infrastructure administration", Description: "Servers, agents, enrollment keys, hosts and their updates, clusters, Docker Swarms, Proxmox, registries, monitoring, fleets and certificates.",
		match: []string{"* /api/environments*", "* /api/agents*", "* /api/agent-keys*", "* /api/host-updates*", "* /api/kubernetes*", "* /api/kubeconfig*", "* /api/swarms*", "* /api/proxmox", "* /api/proxmox/*", "* /api/proxmox-update*", "* /api/proxmox-expose*", "!* /api/proxmox/{id}/provision", "!* /api/proxmox/{id}/provisions", "!* /api/proxmox/{id}/templates", "!* /api/proxmox/{id}/guests/{vmid}/adopt", "!* /api/proxmox/{id}/guests/{vmid}/break-glass", "!* /api/proxmox/{id}/guests/{vmid}/onboarding", "!* /api/proxmox/{id}/unmanaged", "!* /api/proxmox/{id}/pbs-protection", "* /api/registries*", "* /api/monitoring*", "* /api/fleets*", "* /api/tls*", "* /api/aci*"}},
	{Name: "deployment.operate", Label: "Deployment operations", Description: "Read and run stacks, containers, builds, checkouts, repositories and Procedures: deploy, start, stop, restart, pull, build and run, without changing their definitions.",
		match: []string{"GET /api/stacks", "GET /api/stacks/status", "GET /api/stacks/{id}/services", "GET /api/stacks/{id}/logs", "GET /api/stacks/{id}/git", "POST /api/stacks/{id}/{action}",
			"GET /api/environments", "GET /api/environments/{id}/health", "GET /api/environments/{id}/stats", "GET /api/environments/{id}/containers*", "!GET /api/environments/{id}/containers/{container}/definition",
			"POST /api/environments/{id}/containers/{container}/{action}", "POST /api/environments/{id}/images/pull", "POST /api/environments/{id}/images/updates", "GET /api/environments/{id}/images",
			"GET /api/builds", "POST /api/builds/{id}/run", "GET /api/procedures", "POST /api/procedures/{id}/run", "GET /api/git/repositories", "POST /api/git/repositories/{id}/{action}",
			"GET /api/checkouts", "POST /api/checkouts/{id}/{action}", "GET /api/jobs*", "POST /api/jobs/{id}/cancel"}},
	{Name: "security.analyze", Label: "Security analysis", Description: "Vulnerability and compliance findings, SBOMs, scans, triage, exceptions, waiver requests, drift and reports; not approving or running remediation, or changing policies.",
		match: []string{"* /api/vulnerabilities*", "!PUT /api/vulnerabilities/plans/{id}/review", "!PUT /api/vulnerabilities/plans/{id}/amendment", "!* /api/vulnerabilities/plans/{id}/exclusions*", "!POST /api/vulnerabilities/plans/{id}/runs", "!DELETE /api/vulnerabilities/runs/{id}",
			"!POST /api/vulnerabilities/plans/archive", "!POST /api/vulnerabilities/plans/restore", "!DELETE /api/vulnerabilities/plans/{id}",
			"GET /api/compliance*", "POST /api/compliance/scans", "POST /api/compliance/scans/review", "POST /api/compliance/drift/check", "POST /api/compliance/waivers", "POST /api/compliance/waivers/review", "POST /api/compliance/waivers/{id}/renew", "POST /api/compliance/policies/test",
			"POST /api/compliance/plans", "POST /api/compliance/plans/review", "POST /api/compliance/plans/{id}/dry-run", "POST /api/compliance/plans/{id}/approval", "POST /api/compliance/baselines", "POST /api/compliance/endpoints",
			"POST /api/assessments/exceptions", "GET /api/deploy-policies*", "POST /api/deploy-policies/check", "POST /api/deploy-policies/run"}},
	{Name: "compliance.approve", Label: "Compliance approval", Separated: true, Description: "Approve changes compliance policies hold, waivers and host baselines.",
		match: []string{"POST /api/compliance/waivers/{id}/decision", "GET /api/compliance/waivers/{id}/review", "POST /api/compliance/baselines/{id}/approve"}},
	{Name: "deploypolicy.manage", Label: "Manage deploy policies", Description: "Applies to Deploy Policies in the Security & Access workspace: write the rules stacks and containers are checked against before they are deployed, and exceptions from them. It never overrides a deployment that was held, which needs an administrator with a recent sign-in.",
		match: []string{"* /api/deploy-policies*", "!POST /api/deploy-policies/decisions/{id}/override"}},
	{Name: "compliance.remediate", Label: "Compliance remediation", Separated: true, Description: "Run approved compliance remediation plans.",
		match: []string{"POST /api/compliance/plans/{id}/run", "GET /api/compliance/plans/{id}/review"}},
	{Name: "backup.operate", Label: "Backup operations", Description: "Backup policies, repositories, snapshots, holds, checks and restore tests; not destructive restores, deletion or recovery material.",
		match: []string{"* /api/backups*", "* /api/backup-*"}},
	{Name: "recovery.view", Label: "Recovery view", Description: "Recovery readiness, coverage and objectives of the services its holder may see, and the recovery plans that refer only to what they may see; it shows no other service or plan.",
		match: []string{"GET /api/recovery/overview", "GET /api/recovery/services", "GET /api/recovery/plans", "GET /api/recovery/plans/{id}", "GET /api/recovery/plans/{id}/*",
			"POST /api/recovery/plans/{id}/validate", "GET /api/recovery/runs", "GET /api/recovery/runs/{id}", "POST /api/recovery/runs/{id}/steps/{step}/complete",
			"GET /api/recovery/drill-targets", "GET /api/recovery/drill-schedules", "GET /api/recovery/drill-results", "GET /api/recovery/reports/quarter"}},
	{Name: "recovery.run", Label: "Recovery runs", Description: "Start runs of published recovery plans that refer only to what its holder may use, and pause, resume, cancel, roll back, skip, retry and decide about their steps; each step runs with its holder's own rights, checked again as it starts.",
		match: []string{"GET /api/recovery/overview", "GET /api/recovery/plans", "GET /api/recovery/plans/{id}", "GET /api/recovery/plans/{id}/*", "POST /api/recovery/plans/{id}/runs",
			"GET /api/recovery/runs", "GET /api/recovery/runs/{id}", "POST /api/recovery/runs/{id}/*", "GET /api/recovery/drill-targets", "GET /api/recovery/drill-schedules", "GET /api/recovery/drill-results", "GET /api/recovery/cutover-providers", "GET /api/recovery/reports/quarter"}},
	{Name: "recovery.drill", Label: "Recovery drills", Description: "Start drills of published recovery plans on drill targets (Servers set apart by the drill tag), schedule drills that run as its holder, and work them; a drill never acts on the Servers the plan names, refuses steps that could, and is cleaned up when it ends.",
		match: []string{"GET /api/recovery/overview", "GET /api/recovery/plans", "GET /api/recovery/plans/{id}", "GET /api/recovery/plans/{id}/*", "POST /api/recovery/plans/{id}/drills",
			"GET /api/recovery/runs", "GET /api/recovery/runs/{id}", "POST /api/recovery/runs/{id}/*", "GET /api/recovery/drill-targets", "* /api/recovery/drill-schedules*", "GET /api/recovery/drill-results", "GET /api/recovery/reports/quarter"}},
	{Name: "recovery.manage", Label: "Recovery management", Description: "Recovery objectives of the services its holder may see, evaluating coverage now, and building, importing, publishing and archiving recovery plans with what its holder may use; not the Recovery settings, and not drill targets, which only administrators set apart.",
		match: []string{"GET /api/recovery/overview", "GET /api/recovery/services", "PUT /api/recovery/objectives", "POST /api/recovery/objectives/review", "POST /api/recovery/evaluate", "* /api/recovery/plans*",
			"GET /api/recovery/catalog", "GET /api/recovery/drill-targets", "GET /api/recovery/drill-schedules", "GET /api/recovery/drill-results", "GET /api/recovery/cutover-providers", "GET /api/recovery/reports/quarter"}},
	{Name: "recovery.approve", Label: "Recovery plan approval", Description: "Approve publishing a recovery plan, starting a run and a run's approval steps when the Recovery settings or the plan ask for an Approval, for plans that refer only to what its holder may see; never a run its holder started."},
	{Name: "inventory.manage", Label: "Inventory management", Description: "Manual assets, hardware, lifecycle and warranty fields, ownership, projects, relationships, identity matches and CSV imports in the inventory, and everything in the Network Inventory except its settings and DNS changes; it gives no power over the resources themselves.",
		match: []string{"POST /api/inventory/assets", "DELETE /api/inventory/assets/{id}", "PUT /api/inventory/assets/{id}/attributes", "POST /api/inventory/assets/{id}/notes", "POST /api/inventory/assets/{id}/split",
			"PUT /api/inventory/bulk", "POST /api/inventory/edges", "DELETE /api/inventory/edges/{id}", "POST /api/inventory/edges/{id}/decision", "GET /api/inventory/matches",
			"POST /api/inventory/matches/{id}/decision", "POST /api/inventory/import", "POST /api/inventory/projects", "PUT /api/inventory/projects/{id}", "DELETE /api/inventory/projects/{id}",
			"POST /api/ipam/objects/{kind}", "PUT /api/ipam/objects/{kind}/{id}", "DELETE /api/ipam/objects/{kind}/{id}", "POST /api/ipam/reservations", "DELETE /api/ipam/reservations",
			"POST /api/ipam/import", "GET /api/ipam/discovery", "POST /api/ipam/discovery/run", "POST /api/ipam/findings/{id}", "GET /api/ipam/dns", "GET /api/ipam/dns/drift"}},
	{Name: "intrusion.block", Label: "Block and unblock addresses", Description: "Ban and unban addresses and ranges with CrowdSec, on the Servers its holder may run things on and through CrowdSec connections. Protected addresses are always refused, and the CrowdSec approval policy still applies.",
		match: []string{"POST /api/environments/{id}/crowdsec/ban", "POST /api/environments/{id}/crowdsec/unban", "POST /api/crowdsec/ban", "POST /api/crowdsec/unban"}},
	{Name: "firewall.collect", Label: "Firewall data collection", Description: "Choose what Firewall Management collects on the Servers its holder may change: reading proxy access logs, the access log file, and traffic collection. It changes nothing in any firewall.",
		match: []string{"PUT /api/environments/{id}/firewall/collect"}},
	{Name: "detections.manage", Label: "Detection rules", Description: "Write, import, enable and disable detection rules, add and end their suppressions, and mark hits as false positives. Rules over the audit trail and the engine's settings still need an administrator; hits only ever raise alerts.",
		match: []string{"POST /api/detections/rules", "PUT /api/detections/rules/{id}", "POST /api/detections/rules/{id}/status", "POST /api/detections/rules/{id}/suppressions",
			"POST /api/detections/suppressions/{id}/end", "POST /api/detections/hits/{id}/false-positive", "POST /api/detections/sigma"}},
	{Name: "fim.collect", Label: "File integrity collection", Description: "Turn file integrity monitoring on or off on the Servers its holder may change and on groups of only such Servers, choose the paths, exclusions, sensors and budgets, and start a scan. Scans only read metadata and hashes, and, where an administrator allows it, differences of listed configuration files with secrets masked; files that may hold secrets are never opened, and nothing on the Server changes.",
		match: []string{"PUT /api/environments/{id}/fim", "DELETE /api/environments/{id}/fim", "PUT /api/fim/groups/{id}", "DELETE /api/fim/groups/{id}", "POST /api/environments/{id}/fim/scan"}},
	{Name: "assessments.run", Label: "Configuration assessment", Description: "Turn configuration assessment on or off on the Servers its holder may change, choose its packs and how often it runs, and start an assessment. Assessments only read settings through the agent, never secret values, and nothing on the Server changes; exceptions still need Security analysis or an operator.",
		match: []string{"PUT /api/environments/{id}/assessment", "POST /api/environments/{id}/assessment/run"}},
	{Name: "cases.work", Label: "Security cases", Description: "Open security Cases and work on the Cases its holder can see: change them, add evidence from the Servers it may read, notes, tasks and files, assign, share, merge and link Incidents. It never shows a Case tied to a Server its holder may not read unless the Case is assigned or shared to them, and any ban from a Case still needs the CrowdSec or Fail2ban rights.",
		match: []string{"POST /api/cases", "PATCH /api/cases/{id}", "POST /api/cases/{id}/items", "POST /api/cases/{id}/items/{item}/done", "POST /api/cases/{id}/uploads",
			"PUT /api/cases/{id}/sharing", "POST /api/cases/{id}/merge", "PUT /api/cases/{id}/incident", "POST /api/cases/{id}/responses"}},
	{Name: "firewall.exposure", Label: "Exposure review", Description: "Declare the ports each Server is expected to expose, and acknowledge, suppress, assign or reopen exposure findings, on the Servers its holder may run things on, and declare Network Paths intents and accept or reopen their findings on the Servers its holder may change. It changes nothing in any firewall.",
		match: []string{"PUT /api/environments/{id}/firewall/expected", "PUT /api/firewall/exposure/findings/{id}",
			"POST /api/firewall/paths/intents", "DELETE /api/firewall/paths/intents/{id}", "POST /api/firewall/paths/findings/{id}"}},
	{Name: "firewall.scan", Label: "External exposure scans", Description: "Preview, start and stop external scans of the public addresses Core verified as the Servers' own, from the vantage point Server, on Servers its holder may run things on. Scans stay off until an administrator turns them on, need a recent sign-in, and follow the approval policy and the change calendar.",
		match: []string{"POST /api/firewall/exposure/scans/preview", "POST /api/firewall/exposure/scans", "POST /api/firewall/exposure/scans/{id}/stop"}},
	{Name: "firewall.rules", Label: "Firewall rule changes", Description: "Create and change rule sets, bind them to Servers, preview and apply them, keep or roll back a change, and adopt what a Server has, on Servers its holder may run things on. Only WeManageIt's own nftables table is written; changes stay off until an administrator turns them on, need a recent sign-in, follow the approval policy and the change calendar, and are rolled back by the agent unless confirmed in time.",
		match: []string{"POST /api/firewall/rulesets", "PUT /api/firewall/rulesets/{id}", "POST /api/firewall/rulesets/{id}/archive", "POST /api/environments/{id}/firewall/changes/preview",
			"POST /api/environments/{id}/firewall/changes", "POST /api/environments/{id}/firewall/adopt", "POST /api/firewall/changes/{id}/keep", "POST /api/firewall/changes/{id}/rollback"}},
	{Name: "firewall.response", Label: "Firewall active response", Description: "Create and change active response rules that ban addresses through CrowdSec or Fail2ban on Servers its holder may run things on, preview them, enforce them or return them to Dry Run, and undo their bans. Bans go only through those modules' own guarded paths; the Never Ban list and WeManageIt's own addresses are never banned. Rules stay in Dry Run until an administrator turns active response on, and enforcing one needs a recent sign-in, the change calendar and, when the policy asks, an approval. Cloudflare zones and CrowdSec Local API connections stay with administrators.",
		match: []string{"POST /api/firewall/response/rules", "POST /api/firewall/response/rules/preview", "PUT /api/firewall/response/rules/{id}", "POST /api/firewall/response/rules/{id}/preview",
			"POST /api/firewall/response/rules/{id}/enforce", "POST /api/firewall/response/rules/{id}/dry-run", "POST /api/firewall/response/rules/{id}/archive", "POST /api/firewall/response/{id}/undo"}},
	{Name: "firewall.ids", Label: "Intrusion detection rules", Description: "Create and change Suricata rule sets (ET Open groups and signatures turned off, suppressions, thresholds and alert-only custom signatures), bind them to Servers, preview and apply them, and keep or roll back a change, on Servers its holder may run things on. Only WeManageIt's own rule files are written, and only while Suricata runs as a passive IDS; changes stay off until an administrator turns them on, need a recent sign-in, follow the approval policy and the change calendar, and are rolled back by the agent unless confirmed in time.",
		match: []string{"POST /api/firewall/ids/rulesets", "PUT /api/firewall/ids/rulesets/{id}", "POST /api/firewall/ids/rulesets/{id}/archive", "POST /api/environments/{id}/firewall/ids/changes/preview",
			"POST /api/environments/{id}/firewall/ids/changes", "POST /api/firewall/ids/changes/{id}/keep", "POST /api/firewall/ids/changes/{id}/rollback"}},
	{Name: "firewall.ids.evidence", Label: "Intrusion detection evidence", Description: "Download the packet that raised an intrusion detection alert, as a pcap file, on the Servers its holder may read. Packets may hold payloads, so each download is audited; they are kept only where a Server's collection asks, for the packet retention set in the firewall settings.",
		match: []string{"GET /api/firewall/ids/alerts/{id}/packet"}},
	{Name: "firewall.investigate", Label: "Firewall investigations", Description: "Write notes on addresses, share saved hunts, schedule firewall reports and look up an address' reverse DNS names (when the firewall settings allow it). Nothing here changes a Server: what each page, hunt and report shows stays limited to the Servers its holder may read, and scheduled reports are built with their owner's access.",
		match: []string{"POST /api/firewall/investigate/notes", "POST /api/firewall/investigate/notes/{id}/archive", "POST /api/firewall/investigate/address/reverse-dns",
			"POST /api/firewall/reports/schedules", "PUT /api/firewall/reports/schedules/{id}", "POST /api/firewall/reports/schedules/{id}/archive", "POST /api/firewall/reports/schedules/{id}/run"}},
	{Name: "files.share", Label: "File sharing management", Description: "Create, change, archive and restore file shares on servers' folders, disks and Docker volumes, grant and revoke access to them, and read their activity. Sharing a system folder or allowing anonymous upload also needs an administrator.",
		match: []string{"* /api/file-shares*", "* /api/share-users*", "* /api/file-connections*", "* /api/transfer-jobs*", "GET /api/file-sharing/*"}},
	{Name: "audit.read", Label: "Auditing", Description: "Read, filter, verify and export the audit trail and service logs.",
		match: []string{"GET /api/audit*", "GET /api/service-logs*"}},
	{Name: "workers.manage", Label: "Worker management", Description: "Worker groups, their tokens and events, and service log settings.",
		match: []string{"* /api/worker-groups*", "* /api/service-logs*"}},
	{Name: "observability.admin", Label: "Observability administration", Description: "Data sources and their credentials, ingest tokens, scrape jobs, agent log collection, correlations, telemetry storage and retention, and Grafana migrations.",
		match: []string{"* /api/observe/datasources*", "* /api/observe/ingest*", "* /api/observe/scrape-jobs*", "* /api/observe/settings", "* /api/observe/storage*",
			"GET /api/observe/cardinality", "* /api/observe/correlations*", "* /api/observe/migrations*", "* /api/observe/agent-logs*", "* /api/observe/host-collectors*"}},
	{Name: "observability.write", Label: "Alerting and SLOs", Description: "Alert and recording rules, silences, notification policies, time intervals, SLOs and organization-wide annotations in the Observe workspace.",
		match: []string{"* /api/observe/rules*", "* /api/observe/silences*", "* /api/observe/slos*", "* /api/observe/annotations*", "* /api/observe/policies*", "* /api/observe/time-intervals*"}},
	{Name: "netmesh.manage", Label: "Network quality", Description: "Create, change and remove Network Quality groups, set the address each server is reached at, capture network paths and change the page's settings. Applies to every server, whatever the person's other permissions.",
		match: []string{"* /api/network-quality*"}},
	{Name: "deliverymetrics.manage", Label: "Delivery metrics", Description: "See the Delivery Metrics of every service, change what counts as a deployment or a failure, rename and merge services, add webhook sources with their secrets, and send the report.",
		match: []string{"* /api/delivery-metrics*"}},
	{Name: "cipipelines.read", Label: "Read CI pipelines", Description: "See the pipelines, jobs and job logs of every project the connected Git accounts can see, whatever the person may see on the Git server itself.",
		match: []string{"GET /api/ci-pipelines*", "PUT /api/ci-pipelines/preferences"}},
	{Name: "cipipelines.manage", Label: "CI pipelines", Description: "See the pipelines of every project the connected Git accounts can see, and retry, cancel and approve them as those accounts, which can start deployments.",
		match: []string{"* /api/ci-pipelines*"}},
	{Name: "webanalytics.read", Label: "Read web analytics", Description: "See the Web Analytics of every site.",
		match: []string{"GET /api/web-analytics*", "!GET /api/web-analytics/settings"}},
	{Name: "webanalytics.manage", Label: "Web analytics", Description: "See the Web Analytics of every site, add, change and remove sites, rotate their secrets, import numbers, save views and make share links that anyone who has them can open.",
		match: []string{"* /api/web-analytics*", "!* /api/web-analytics/settings"}},
	{Name: "advertising.read", Label: "Read advertising", Description: "See every connected ad account in the Advertising workspace: its campaigns, budgets, spend, results and reports, with the library, rules and research. Without it a person sees only the accounts they or their groups were given.",
		match: []string{"GET /api/advertising*", "!GET /api/advertising/networks", "!GET /api/advertising/connections"}},
	{Name: "advertising.manage", Label: "Manage advertising", Description: "See every ad account, save the apps WeManageIt signs in to ad networks with (their secrets are never shown again), connect and disconnect ad accounts, choose which are used, decide who may see or use each, publish and change campaigns, set spending limits and who must approve, and pause all ads or allow them again.",
		match: []string{"* /api/advertising*"}},
	{Name: "business.customers.read", Label: "Read customers", Description: "See every company in the Business workspace with its contacts: their names, roles, email addresses and phone numbers, customer accounts' included, their billing details, and your notes about them.",
		match: []string{"GET /api/business/companies*"}},
	{Name: "business.customers.manage", Label: "Manage customers", Description: "See, add, change, import, export, archive and remove companies and their contacts in the Business workspace. Renaming a company renames its organisation in Work.",
		match: []string{"* /api/business/companies*", "* /api/business/contacts*"}},
	{Name: "business.people.read", Label: "Read the people directory", Description: "See everyone who works here in the Business workspace: role, team, manager, location, work contact details, first and last day.",
		match: []string{"GET /api/business/people", "GET /api/business/people/{id}"}},
	{Name: "business.people.manage", Label: "Manage the people directory", Description: "See, add, change, import and remove people in the Business workspace's directory, and link them to accounts, whose names and email addresses it shows. It changes no account and grants no access.",
		match: []string{"* /api/business/people*", "* /api/business/jobs*", "POST /api/business/leave/changes", "* /api/business/checklists*", "* /api/business/equipment*", "GET /api/business/time/payroll.csv", "* /api/business/policies*", "* /api/business/news*"}},
	{Name: "business.hr", Label: "HR records", Separated: true, Description: "Open private details, pay and documents of the people in the Business workspace's directory, change them, and accept new bank details. Every opening asks for a reason, is audited, and is shown to the person. With separation of duties on, administrators need this right too.",
		match: []string{"* /api/business/people/{id}/private*", "* /api/business/people/{id}/documents*", "* /api/business/documents*", "GET /api/business/people/documents", "* /api/business/letters*", "* /api/business/people/{id}/letters*", "* /api/business/personal-data*", "GET /api/business/people/{id}/copy", "PUT /api/business/people/{id}/hold", "* /api/business/people/{id}/guest"}},
	{Name: "business.contracts.read", Label: "Read contracts and quotes", Description: "See the service catalogue, contracts with their files, and quotes in the Business workspace, with prices but not what services cost you.",
		match: []string{"GET /api/business/services", "GET /api/business/contracts*", "GET /api/business/quotes*"}},
	{Name: "business.contracts.manage", Label: "Manage contracts and quotes", Description: "See costs and margins, change the service catalogue and contracts, and write, send and close quotes in the Business workspace. A quote goes out to a customer by email or private link, in your company's name. Choosing a company needs Read customers too.",
		match: []string{"* /api/business/services*", "* /api/business/contracts*", "* /api/business/quotes*"}},
	{Name: "business.purchasing.read", Label: "Read purchasing", Description: "See every purchase, supplier, bill, price request, part in stock and expense in the Business workspace. Everyone in the directory sees their own purchases and expenses without it.",
		match: []string{"GET /api/business/orders*", "GET /api/business/suppliers", "GET /api/business/bills", "GET /api/business/price-requests", "GET /api/business/parts*"}},
	{Name: "business.purchasing.manage", Label: "Manage purchasing", Description: "Order and receive purchases, answer purchases, expenses and bills of anyone but themselves, ask suppliers for prices, count and use stock, mark expenses as paid, and change the spending rules in the Business workspace. Nothing is paid from here.",
		match: []string{"* /api/business/orders*", "* /api/business/bills*", "* /api/business/price-requests*", "* /api/business/parts*", "PUT /api/business/spending", "GET /api/business/expenses.csv", "POST /api/business/expenses/paid"}},
	{Name: "business.money.read", Label: "Read invoices, margin and budgets", Description: "See invoice drafts, sent invoices and what customers owe, what customers, projects and cost centres bring and cost, what an hour of a team or a person costs, and budgets in the Business workspace. Pay from HR records is never shown.",
		match: []string{"GET /api/business/books", "GET /api/business/invoices*", "!GET /api/business/invoices/{invoice}/reminder", "GET /api/business/margin", "GET /api/business/projects", "GET /api/business/centres", "GET /api/business/rates", "GET /api/business/budgets"}},
	{Name: "business.money.manage", Label: "Manage invoices, margin and budgets", Description: "Change invoice drafts and send them to the accounting system, connect that system, remind customers of late invoices in your company's name, give customers a private page of their invoices, and set rates, billed projects, cost centres and budgets in the Business workspace.",
		match: []string{"* /api/business/books*", "* /api/business/invoices*", "* /api/business/companies/{id}/invoice-page", "GET /api/business/margin", "* /api/business/projects*", "* /api/business/centres*", "* /api/business/rates", "* /api/business/budgets*"}},
	{Name: "errors.read", Label: "Read errors", Description: "See the errors, issues and releases of every Errors project.",
		match: []string{"GET /api/errors*", "!GET /api/errors/settings"}},
	{Name: "errors.manage", Label: "Errors", Description: "See the errors of every application, work with their issues, and add, change and remove projects, their keys, releases and source maps.",
		match: []string{"* /api/errors*", "!* /api/errors/settings"}},
	{Name: "slo.read", Label: "Read SLOs", Description: "Applies to Service Level Objectives in the Observe workspace: their targets, error budgets, breaches and reports. It never shows an SLO about a monitor, Flow, Action or backup policy its holder could not otherwise read.",
		match: []string{"GET /api/observe/slos*", "GET /api/observe/slo-breaches", "GET /api/observe/slo-reports"}},
	{Name: "readiness.manage", Label: "Manage readiness", Description: "Applies to Readiness in the Infrastructure workspace: levels, weights and settings, exemptions, custom checks over the inventory, and rules that alert or hold deployments back. It shows no service its holder could not otherwise see, and never lets anyone save a check that runs a Flow, which needs an administrator.",
		match: []string{"* /api/readiness*"}},
	{Name: "slo.manage", Label: "Manage SLOs", Description: "Applies to Service Level Objectives in the Observe workspace: create, change and delete them, exclude times and incidents from them with a reason, and choose which ones status pages may show.",
		match: []string{"* /api/observe/slos*", "GET /api/observe/slo-breaches", "GET /api/observe/slo-reports"}},
	{Name: "settings.read", Label: "Read instance settings", Description: "General, HTTPS, encryption status, telemetry, terminal, job and audit settings, read-only.",
		match: []string{"GET /api/settings*", "GET /api/tls*", "GET /api/security*", "GET /api/telemetry*", "GET /api/terminals/settings", "GET /api/jobs/settings", "GET /api/audit/settings", "GET /api/audit/destinations", "GET /api/iam/settings"}},
	{Name: "servers.create", Label: "Create servers", Description: "Add servers, enrollment keys, clusters and Docker Swarms.",
		match: []string{"POST /api/environments", "POST /api/environments/review", "POST /api/swarms", "POST /api/agent-keys", "POST /api/kubeconfig*"}},
	{Name: "builds.create", Label: "Create builds", Description: "Add image builds.",
		match: []string{"POST /api/builds"}},
	{Name: "incidents.manage", Label: "Incident management", Description: "Incident rules, inbound integrations, on-call schedules, escalation policies, paging providers, asset incident settings and runbooks across every team. It never shows incidents its holder could not otherwise see.",
		match: []string{"* /api/incident-rules*", "* /api/incident-integrations*", "* /api/oncall/*", "* /api/escalation-policies*", "* /api/incident-providers*", "* /api/incident-assets/*"}},
	{Name: "notifications.read", Label: "Read notifications", Description: "The Notifications workspace: its overview, event types, events with their route runs, sources (never their secrets), routes and templates, simulating routes and previewing templates. It never shows events about servers or resources its holder could not otherwise read.",
		match: []string{"GET /api/notify/*", "POST /api/notify/routes/simulate", "POST /api/notify/routes/{id}/simulate", "POST /api/notify/templates/preview"}},
	{Name: "notifications.manage", Label: "Manage notifications", Description: "Create, change, test and move to Trash Notifications sources, routes and templates, rotate sources' secrets, try their mappings and order routes. Secrets are shown only once, when made.",
		match: []string{"POST /api/notify/sources*", "PUT /api/notify/sources*", "DELETE /api/notify/sources*", "POST /api/notify/routes*", "PUT /api/notify/routes*", "DELETE /api/notify/routes*", "POST /api/notify/templates*", "PUT /api/notify/templates*", "DELETE /api/notify/templates*"}},
	{Name: "notifications.retry", Label: "Retry notifications", Description: "Cancel Notifications route runs that are waiting.",
		match: []string{"POST /api/notify/runs*"}},
	{Name: "changes.manage", Label: "Change management", Description: "Create, change, disable, archive and restore change freeze windows, and set the quiet times of plugins. It does not override them.",
		match: []string{"PUT /api/changes/timeline/settings", "POST /api/changes/freezes", "PUT /api/changes/freezes/{id}", "POST /api/changes/freezes/{id}/archive", "POST /api/changes/freezes/{id}/restore", "PUT /api/changes/quiet"}},
	{Name: "changes.override", Label: "Freeze override", Separated: true, Description: "Open and revoke emergency overrides of change freeze windows, with a reason; every override is audited and sent to Alerters.",
		match: []string{"POST /api/changes/overrides", "POST /api/changes/overrides/{id}/revoke"}},
	{Name: "costs.read", Label: "View costs", Description: "The Cost page and the Cost tabs of the Servers and Stacks the person can read, and budgets on them; not account-level or unattached costs, manual costs or settings.",
		match: []string{"GET /api/costs*", "!GET /api/costs/lines", "!GET /api/costs/manual", "!GET /api/costs/settings"}},
	{Name: "costs.manage", Label: "Manage costs", Description: "Every cost, including account-level and unattached costs; manual costs, budgets, assigning costs to Servers, currency rates and Cost settings.",
		match: []string{"* /api/costs*"}},
	{Name: "cloud.read", Label: "View cloud", Description: "The Cloud page: provider connections (never their tokens), their catalogs and rails, pools, proposals and activity, and the cloud servers linked to Servers the person can read. Changes nothing.",
		match: []string{"GET /api/cloud*"}},
	{Name: "cloud.provision", Label: "Create cloud servers", Description: "Applies to provider connections an administrator allowed changes on: create servers within the connection's rails (with a recent sign-in, the change calendar and Approvals when Cloud settings ask); resize, stop and start servers WeManageIt created, never a pool's (stop and resize with the name typed and a recent sign-in, a resize within the rails); take snapshots, restart into rescue mode and rebuild (a rebuild also needs Destroy Cloud Servers); add volumes, networks, firewalls and SSH keys; protect and label servers; report how full a server is and what it earns; and cancel one's own waiting changes. Destroying needs Destroy Cloud Servers.",
		match: []string{"POST /api/cloud/servers", "POST /api/cloud/servers/{id}/change", "POST /api/cloud/servers/{id}/protect", "POST /api/cloud/operations/{id}/cancel",
			"PUT /api/cloud/servers/{id}/details", "PUT /api/cloud/servers/{id}/report", "POST /api/cloud/servers/{id}/setup", "PUT /api/cloud/pools/{id}/queue",
			"POST /api/cloud/resources", "POST /api/cloud/resource-operations/{id}/cancel"}},
	{Name: "cloud.destroy", Label: "Destroy cloud servers", Separated: true, Description: "Applies to servers WeManageIt created on connections that allow destroying: destroy one with its name typed and a recent sign-in, after WeManageIt proves from the provider's tags that it created it. Never servers found in an account, protected ones or ones with data volumes. Also asks to delete unused snapshots, volumes, addresses and other resources, which always waits for an approval, and sets a time to live.",
		match: []string{"POST /api/cloud/servers/{id}/destroy", "POST /api/cloud/resources/{id}/delete", "POST /api/cloud/resource-operations/{id}/cancel"}},
	{Name: "ai.use", Label: "Use AI", Description: "Use AI features: local providers, cloud providers the AI policy enables for the person, their own provider keys on My AI, and the AI calls of Flows they run. What AI may read or do on each page is decided by the AI permission rules."},
	{Name: "ai.manage", Label: "Manage AI", Description: "Read the AI policy and everyone's AI usage, save group provider keys and test shared ones (never shown again), and set the AI permission rules of groups, only narrowing for groups they belong to. The policy itself, the key for everyone, the instance's rules and the kill switch stay with administrators. People's own keys are never reachable.",
		match: []string{"PUT /api/ai/keys/{provider}", "POST /api/ai/keys/{id}/remove", "POST /api/ai/providers/{provider}/test", "GET /api/ai/providers/{provider}/models"}},
	{Name: "ai.act", Label: "Act with AI", Description: "Let AI run operations for the person where the AI permission rules allow acting and the AI policy's act tier is on, always through an Approval. Without it AI only reads, explains and proposes."},
	{Name: "ai.connect", Label: "Connect AI clients", Description: "Let the person connect AI clients (Claude, editors, agents) to WeManageIt for themselves: make AI keys on Connect a Client and approve OAuth clients. A client acts as the person, never with more than their rights, inside the tier and scopes chosen."},
	{Name: "iac.read", Label: "Read infrastructure as code", Description: "Applies to the infrastructure-as-code projects its holder may see (every project without an access list, and those that list them or their groups): read projects, environments, variables (never a sensitive value), runner images, settings, runs, their output and resource changes with sensitive values masked. Not plan files.",
		match: iacReads()},
	{Name: "iac.plan", Label: "Run infrastructure plans", Description: "Applies to the environments of the projects its holder may see: start plans and stop them. Plans run in a disposable container on the environment's runner and change nothing; the environment's Credential is used as the person who starts the plan, so they also need use access to it.",
		match: append(iacReads(), "POST /api/iac/environments/{id}/plan", "POST /api/iac/runs/{id}/cancel", "GET /api/iac/runs/{id}/review", "POST /api/iac/runs/{id}/approve", "POST /api/iac/drift/{id}/reconcile")},
	{Name: "iac.manage", Label: "Manage infrastructure as code", Description: "Applies to the projects its holder may see: create, change and remove projects, environments, variables and runner images, set webhooks and limits. Access lists may only keep their holder on them.",
		match: append(iacReads(), "POST /api/iac/projects", "PUT /api/iac/projects/{id}", "DELETE /api/iac/projects/{id}", "POST /api/iac/projects/{id}/webhook", "POST /api/iac/projects/{id}/webhook/confirm",
			"POST /api/iac/projects/{id}/environments", "PUT /api/iac/environments/{id}", "DELETE /api/iac/environments/{id}",
			"POST /api/iac/projects/{id}/variables", "PUT /api/iac/variables/{id}", "DELETE /api/iac/variables/{id}",
			"POST /api/iac/runner-images", "PUT /api/iac/runner-images/{id}", "DELETE /api/iac/runner-images/{id}", "POST /api/iac/runner-images/digest", "PUT /api/iac/settings",
			"POST /api/iac/policies/test")},
	{Name: "iac.plan_files", Label: "Download plan files", Separated: true, Description: "Applies to runs of the projects its holder may see: download a run's sealed plan file while it is kept. Plan files can hold secret values, so every download is audited.",
		match: []string{"GET /api/iac/runs/{id}/plan-file"}},
	{Name: "iac.apply", Label: "Apply infrastructure changes", Separated: true, Description: "Applies to the environments of the projects its holder may see: ask for an apply of a trusted plan, cancel one waiting for approval, and approve other people's applies. An apply runs exactly the approved plan file after its Approvals, inside the Change Calendar; the person who asked never approves it alone unless an administrator marked the environment safe. It also asks for an Ansible Check On Hosts, which connects with the environment's login and waits for the same Approvals, and accepts drift for up to 90 days. AI clients never start or approve an apply.",
		match: append(iacReads(), "POST /api/iac/runs/{id}/apply", "POST /api/iac/runs/{id}/cancel", "POST /api/iac/environments/{id}/check-on-hosts", "POST /api/iac/drift/{id}/accept")},
	{Name: "iac.state", Label: "Handle infrastructure state", Separated: true, Description: "Applies to environments with built-in state of the projects its holder may see: download state versions, upload (import) a state, roll back to an earlier version, force-unlock, and make or remove state tokens for the HTTP backend. State holds secret values: every action needs a recent sign-in or is audited.",
		match: append(iacReads(), "GET /api/iac/environments/{id}/state/download", "POST /api/iac/environments/{id}/state", "POST /api/iac/environments/{id}/state/versions/{version}/rollback",
			"POST /api/iac/environments/{id}/state/unlock", "POST /api/iac/environments/{id}/state-tokens", "DELETE /api/iac/state-tokens/{id}", "POST /api/iac/state-tokens/{id}/renew")},
	{Name: "iac.outputs", Label: "Read infrastructure outputs", Description: "Applies to the environments of the projects its holder may see: read the outputs of the newest apply. Sensitive outputs are never shown.",
		match: append(iacReads(), "GET /api/iac/environments/{id}/outputs")},
	{Name: "restore.destructive", Label: "Destructive restores", Separated: true, Description: "Run reviewed restores that overwrite data, and restore from repositories.",
		match: []string{"POST /api/backup-restores/{id}/run", "POST /api/backup-repositories/{id}/restore"}},
	{Name: "backup.delete", Label: "Backup deletion", Separated: true, Description: "Delete database backups, snapshot records, repositories and repository keys.",
		match: []string{"DELETE /api/backups/{name}", "DELETE /api/backup-snapshots/{id}", "DELETE /api/backup-repositories/{id}", "POST /api/backup-repositories/{id}/keys/{key}/remove"}},
	{Name: "recovery.export", Label: "Recovery-material export", Separated: true, Description: "Download database backups and snapshots, and reveal repository passwords.",
		match: []string{"GET /api/backups/{name}/download", "POST /api/backup-snapshots/{id}/download", "POST /api/backup-repositories/{id}/keys/reveal"}},
	{Name: "remediation.approve", Label: "Remediation approval", Separated: true, Description: "Review and run vulnerability remediation plans, cancel scheduled runs, and archive, restore or delete plans.",
		match: []string{"PUT /api/vulnerabilities/plans/{id}/review", "PUT /api/vulnerabilities/plans/{id}/amendment", "* /api/vulnerabilities/plans/{id}/exclusions*", "POST /api/vulnerabilities/plans/{id}/runs", "DELETE /api/vulnerabilities/runs/{id}",
			"POST /api/vulnerabilities/plans/archive", "POST /api/vulnerabilities/plans/restore", "DELETE /api/vulnerabilities/plans/{id}"}},
	{Name: "databases.sensitive", Label: "Database sensitive data", Description: "See query text and client addresses unmasked on the Databases pages of the instances the person can read. Administrators always see them."},
	{Name: "auth.policy", Label: "Authentication policy", Separated: true, Description: "Change the security policy, authentication settings and the permission mode.",
		match: []string{"PUT /api/authentication/policy", "PUT /api/authentication/settings", "PUT /api/iam/settings"}},
	{Name: "tenants.manage", Label: "Tenant administration", Separated: true, Description: "Turn tenancy on or off; create, edit, suspend, resume and archive tenants; manage their members, invitations and sections; read and export their activity; offer servers to tenants, shared or dedicated. Platform staff only.",
		match: []string{"* /api/tenants*", "!POST /api/tenants/{id}/support", "!* /api/tenants/{id}/quota", "!* /api/tenants/{id}/billing*", "* /api/tenancy/settings", "* /api/tenancy/nodes*"}},
	{Name: "tenants.support", Label: "Tenant support access", Separated: true, Description: "Start time-limited, read-only support access to a tenant, with a reason the tenant sees in its activity. Platform staff only.",
		match: []string{"POST /api/tenants/{id}/support"}},
	{Name: "tenants.quotas", Label: "Tenant plans and quotas", Separated: true, Description: "Create and change plans; set each tenant's plan and limits; read every tenant's usage and the usage API. Platform staff only.",
		match: []string{"* /api/tenancy/plans*", "* /api/tenancy/usage*", "* /api/tenants/{id}/quota"}},
	{Name: "tenants.billing", Label: "Tenant billing links", Separated: true, Description: "Applies to every tenant's link with an outside billing system: set its customer and subscription references, read the usage export, turn billing signals and automatic suspension on or off, set the grace period, make or rotate the signing secret, and override billing for a tenant (hold automatic suspension, mark it paid up). Never prices or payment data, which Core does not hold. Platform staff only.",
		match: []string{"* /api/tenancy/billing*", "!POST /api/tenancy/billing/signal", "* /api/tenants/{id}/billing*"}},
}

func rightOf(name string) (Right, bool) {
	for _, r := range Rights {
		if r.Name == name {
			return r, true
		}
	}
	if pluginRightName.MatchString(name) {
		// A plugin's own right (plugin API 11): it covers no Core operation,
		// only the plugin handlers that name it, and like other rights for
		// changing other systems it is separated from administration.
		return Right{Name: name, Label: name, Separated: true}, true
	}
	return Right{}, false
}

// pluginRightName is the form of a plugin's right: plugin:<plugin>:<right>.
var pluginRightName = regexp.MustCompile(`^plugin:[a-z0-9][a-z0-9.-]{0,99}:[a-z][a-z0-9-]{0,31}$`)

// allRights is Core's rights and the installed plugins' (plugin API 11).
func (m *Module) allRights(ctx context.Context) []Right {
	out := slices.Clone(Rights)
	if m.PluginRights != nil {
		for _, r := range m.PluginRights(ctx) {
			r.Separated = true
			out = append(out, r)
		}
	}
	return out
}

// undeclaredPluginRight names a plugin right in rights that no installed
// plugin declares, or "".
func (m *Module) undeclaredPluginRight(ctx context.Context, rights []string) string {
	declared := map[string]bool{}
	for _, r := range m.allRights(ctx) {
		declared[r.Name] = true
	}
	for _, name := range rights {
		if strings.HasPrefix(name, "plugin:") && !declared[name] {
			return name
		}
	}
	return ""
}

// matches reports whether a right covers an operation.
func (r Right) matches(method, template string) bool {
	hit := false
	for _, m := range r.match {
		exclude := strings.HasPrefix(m, "!")
		pm, pp, _ := strings.Cut(strings.TrimPrefix(m, "!"), " ")
		if pm != "*" && pm != method {
			continue
		}
		ok := pp == template || (strings.HasSuffix(pp, "*") && strings.HasPrefix(template, strings.TrimSuffix(pp, "*")))
		if !ok {
			continue
		}
		if exclude {
			return false
		}
		hit = true
	}
	return hit
}

// separatedRight names the separated right an operation needs, if any.
func separatedRight(method, template string) string {
	for _, r := range Rights {
		if r.Separated && r.matches(method, template) {
			return r.Name
		}
	}
	return ""
}

// Grant is a level on resources of a kind: every one (*), one ID, or
// those whose name or ID matches a regular expression (re:…).
type Grant struct {
	Kind     string   `json:"kind"`
	Target   string   `json:"target"`
	Level    string   `json:"level"`
	Specific []string `json:"specific"`
}

func (g *Grant) validate() error {
	k, ok := kindOf(g.Kind)
	if !ok {
		return errors.New("Unknown resource kind " + g.Kind)
	}
	g.Target = strings.TrimSpace(g.Target)
	switch {
	case g.Target == "*":
	case strings.HasPrefix(g.Target, "re:"):
		pattern := strings.TrimPrefix(g.Target, "re:")
		if pattern == "" || len(pattern) > 200 {
			return errors.New("Use a regular expression of 1–200 characters")
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return errors.New("The regular expression is invalid: " + err.Error())
		}
	case uuidText.MatchString(g.Target):
	default:
		return errors.New("Target one resource by ID, all of them with *, or names matching re:<expression>")
	}
	if levelRank(g.Level) == 0 {
		return errors.New("Level is read, execute or write")
	}
	if g.Specific == nil {
		g.Specific = []string{}
	}
	slices.Sort(g.Specific)
	g.Specific = slices.Compact(g.Specific)
	for _, s := range g.Specific {
		if !slices.Contains(k.Specific, s) {
			return fmt.Errorf("%s do not have the %s permission", k.Label, s)
		}
	}
	return nil
}

// covers reports whether the grant reaches a resource with this ID and
// name.
func (g Grant) covers(id, name string) bool {
	switch {
	case g.Target == "*":
		return true
	case strings.HasPrefix(g.Target, "re:"):
		re, err := regexp.Compile(strings.TrimPrefix(g.Target, "re:"))
		return err == nil && (re.MatchString(name) || re.MatchString(id))
	}
	return g.Target == id
}

// AccessSettings choose how permissions apply.
type AccessSettings struct {
	// Mode is roles (roles reach every resource; permissions add to them)
	// or resources (non-administrators reach only resources permitted to
	// them, their groups or Everyone).
	Mode string `json:"mode"`
	// Transparent lets everyone read every resource in resource mode.
	Transparent bool `json:"transparent"`
	// SeparateDuties requires separated rights of administrators too
	// (super administrators keep them).
	SeparateDuties bool `json:"separateDuties"`
	Version        int  `json:"version"`
}

func (m *Module) accessSettings(ctx context.Context) AccessSettings {
	// A process-wide cache of platform settings: filled as the platform, so a
	// request confined to a tenant never fills it (docs/TENANCY.md, Caches).
	ctx = tenant.AsPlatform(ctx)
	m.accessMu.Lock()
	defer m.accessMu.Unlock()
	if time.Since(m.accessAt) < 5*time.Second {
		return m.accessVal
	}
	var s AccessSettings
	if err := m.DB.QueryRow(ctx, `SELECT mode,transparent,separate_duties,version FROM iam_settings`).Scan(&s.Mode, &s.Transparent, &s.SeparateDuties, &s.Version); err != nil {
		if !m.accessAt.IsZero() {
			return m.accessVal
		}
		s = AccessSettings{Mode: "roles"}
	}
	m.accessVal, m.accessAt = s, time.Now()
	return s
}

// forgetAccess drops cached settings after a change.
func (m *Module) forgetAccess() {
	m.accessMu.Lock()
	m.accessAt = time.Time{}
	m.accessMu.Unlock()
}

func (m *Module) getAccessSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.forgetAccess()
	platform.JSON(w, 200, m.accessSettings(r.Context()))
}

func (m *Module) saveAccessSettings(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in AccessSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Mode != "roles" && in.Mode != "resources" {
		platform.Error(w, 400, "Mode is roles or resources")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save access settings")
		return
	}
	defer tx.Rollback(ctx)
	var before AccessSettings
	if err = tx.QueryRow(ctx, `SELECT mode,transparent,separate_duties,version FROM iam_settings FOR UPDATE`).Scan(&before.Mode, &before.Transparent, &before.SeparateDuties, &before.Version); err != nil {
		platform.Error(w, 500, "Could not save access settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "Access settings changed; reload and try again")
		return
	}
	// Turning on separation of duties must leave someone who can hold
	// each separated right: super administrators always can.
	if _, err = tx.Exec(ctx, `UPDATE iam_settings SET mode=$1,transparent=$2,separate_duties=$3,version=version+1`, in.Mode, in.Transparent, in.SeparateDuties); err != nil {
		platform.Error(w, 500, "Could not save access settings")
		return
	}
	in.Version = before.Version + 1
	if err = platform.AuditTx(ctx, tx, r, "iam.settings", "access", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save access settings")
		return
	}
	m.forgetAccess()
	m.history(r, "access", "settings", before, in)
	platform.JSON(w, 200, in)
}

// Catalog describes what permissions can name, for the editor.
type Catalog struct {
	Kinds     []ResourceKind    `json:"kinds"`
	Levels    []string          `json:"levels"`
	Specifics map[string]string `json:"specifics"`
	Rights    []Right           `json:"rights"`
}

func (m *Module) accessCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, Catalog{Kinds: ResourceKinds, Levels: Levels, Specifics: Specifics, Rights: m.allRights(r.Context())})
}

// Permission is a grant to a person or group.
type Permission struct {
	ID string `json:"id"`
	// Principal is user:<id> or group:<id>.
	Principal string `json:"principal"`
	// PrincipalName is the person's or group's name.
	PrincipalName string `json:"principalName"`
	Grant
	// TargetName names a single resource.
	TargetName string     `json:"targetName"`
	Note       string     `json:"note"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// PermissionInput grants a permission.
type PermissionInput struct {
	Principal string `json:"principal"`
	Grant
	Note      string     `json:"note"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

const principalName = `COALESCE((SELECT u.username FROM users u WHERE 'user:'||u.id::text=p.principal),(SELECT g.name FROM iam_groups g WHERE 'group:'||g.id::text=p.principal),p.principal)`

func (m *Module) permissions(ctx context.Context, principal, kind string) ([]Permission, error) {
	rows, err := m.DB.Query(ctx, `SELECT p.id,p.principal,`+principalName+`,p.kind,p.target,p.level,p.specific,p.note,p.expires_at,p.created_by,p.created_at FROM iam_permissions p
 WHERE ($1='' OR p.principal=$1) AND ($2='' OR p.kind=$2) ORDER BY p.kind,p.target,2`, principal, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Permission{}
	for rows.Next() {
		var p Permission
		if err := rows.Scan(&p.ID, &p.Principal, &p.PrincipalName, &p.Kind, &p.Target, &p.Level, &p.Specific, &p.Note, &p.ExpiresAt, &p.CreatedBy, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].TargetName = m.resourceName(ctx, out[i].Kind, out[i].Target)
	}
	return out, nil
}

// ResourceName reads a resource's name, or "" when it is not one resource.
func (m *Module) ResourceName(ctx context.Context, kind, id string) string {
	return m.resourceName(ctx, kind, id)
}

// resourceName reads a resource's name, or "" when it is not one resource.
func (m *Module) resourceName(ctx context.Context, kind, id string) string {
	k, ok := kindOf(kind)
	if !ok || !uuidText.MatchString(id) || !hasTable(ctx, m.DB, k.table) {
		return ""
	}
	var name string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM `+k.table+` WHERE id::text=$1`, id).Scan(&name)
	return name
}

func (m *Module) listPermissions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.permissions(r.Context(), r.URL.Query().Get("principal"), r.URL.Query().Get("kind"))
	if err != nil {
		platform.Error(w, 500, "Could not load permissions")
		return
	}
	platform.JSON(w, 200, out)
}

// checkPrincipal resolves a principal. It refuses changes that reach the
// caller's own access (directly, through a group they belong to, or
// Everyone) when the caller acts through a delegated right rather than as
// an administrator, or when sensitive is set (rights separated from
// administration): nobody widens their own access that way. Super
// administrators are not limited.
func (m *Module) checkPrincipal(ctx context.Context, q querier, principal string, actor platform.User, delegatedActor, sensitive bool) (string, error) {
	kind, id, _ := strings.Cut(principal, ":")
	if !uuidText.MatchString(id) {
		return "", errors.New("Name a person (user:<id>) or a group (group:<id>)")
	}
	var name string
	var mine bool
	switch kind {
	case "user":
		// A service account the caller owns is theirs: they mint its keys.
		if err := q.QueryRow(ctx, `SELECT username,id::text=$2 OR (kind='service' AND owner_id::text=$2) FROM users WHERE id::text=$1`, id, actor.ID).Scan(&name, &mine); err != nil {
			return "", errNotFound("Person not found")
		}
	case "group":
		if err := q.QueryRow(ctx, `SELECT name,everyone OR EXISTS(SELECT 1 FROM iam_group_members gm JOIN users u ON u.id=gm.user_id WHERE gm.group_id=g.id AND (u.id::text=$2 OR (u.kind='service' AND u.owner_id::text=$2)))
 FROM iam_groups g WHERE id::text=$1`, id, actor.ID).Scan(&name, &mine); err != nil {
			return "", errNotFound("Group not found")
		}
	default:
		return "", errors.New("Name a person (user:<id>) or a group (group:<id>)")
	}
	if mine && (delegatedActor || sensitive) && !m.isSuperAdmin(ctx, actor.ID) {
		return name, errSelf
	}
	return name, nil
}

// delegated reports whether a request runs with a role it was raised to
// by a permission or right, rather than the caller's own.
func delegated(r *http.Request) bool {
	_, ok := platform.DelegationFrom(r.Context())
	return ok
}

// hasSeparated reports whether rights include ones separated from
// administration.
func hasSeparated(rights []string) bool {
	for _, name := range rights {
		if r, ok := rightOf(name); ok && r.Separated {
			return true
		}
	}
	return false
}

type errNotFound string

func (e errNotFound) Error() string { return string(e) }

var errSelf = errors.New("You cannot change your own access; ask another administrator")

func principalError(w http.ResponseWriter, err error) {
	var nf errNotFound
	switch {
	case errors.As(err, &nf):
		platform.Error(w, 404, err.Error())
	case errors.Is(err, errSelf):
		platform.Error(w, 403, err.Error())
	default:
		platform.Error(w, 400, err.Error())
	}
}

func (m *Module) grantPermission(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in PermissionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.Grant.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if utf8.RuneCountInString(in.Note) > 500 {
		platform.Error(w, 400, "Keep the note to 500 characters")
		return
	}
	if err := m.mayHandOut(r, nil, []Grant{in.Grant}); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		platform.Error(w, 400, "Choose an expiry in the future")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not grant the permission")
		return
	}
	defer tx.Rollback(ctx)
	name, err := m.checkPrincipal(ctx, tx, in.Principal, platform.CurrentUser(r), delegated(r), false)
	if err != nil {
		principalError(w, err)
		return
	}
	if uuidText.MatchString(in.Target) && m.resourceName(ctx, in.Kind, in.Target) == "" {
		platform.Error(w, 404, "Resource not found")
		return
	}
	id := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO iam_permissions(id,principal,kind,target,level,specific,note,expires_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, in.Principal, in.Kind, in.Target, in.Level, in.Specific, in.Note, in.ExpiresAt, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not grant the permission")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iam.permission.grant", in.Principal, "success", nil, map[string]any{"principal": name, "kind": in.Kind, "target": in.Target, "level": in.Level, "specific": in.Specific, "expiresAt": in.ExpiresAt}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not grant the permission")
		return
	}
	m.bumpPrincipal(ctx, in.Principal, platform.CurrentUser(r).ID)
	list, _ := m.permissions(ctx, in.Principal, "")
	for _, p := range list {
		if p.ID == id {
			platform.JSON(w, 200, p)
			return
		}
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) revokePermission(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not revoke the permission")
		return
	}
	defer tx.Rollback(ctx)
	var before Grant
	var principal string
	if err = tx.QueryRow(ctx, `DELETE FROM iam_permissions WHERE id::text=$1 RETURNING principal,kind,target,level,specific`, r.PathValue("id")).Scan(&principal, &before.Kind, &before.Target, &before.Level, &before.Specific); err != nil {
		platform.Error(w, 404, "Permission not found")
		return
	}
	if _, err = m.checkPrincipal(ctx, tx, principal, platform.CurrentUser(r), delegated(r), false); err != nil && !errors.As(err, new(errNotFound)) {
		principalError(w, err)
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iam.permission.revoke", principal, "success", before, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not revoke the permission")
		return
	}
	m.bumpPrincipal(ctx, principal, platform.CurrentUser(r).ID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// bumpPrincipal rotates the session tokens of everyone a change reaches
// (see session rotation), except the person making it.
func (m *Module) bumpPrincipal(ctx context.Context, principal, actorID string) {
	kind, id, _ := strings.Cut(principal, ":")
	switch kind {
	case "user":
		_, _ = m.DB.Exec(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE id::text=$1 AND id::text<>$2`, id, actorID)
	case "group":
		_, _ = m.DB.Exec(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE (id IN (SELECT user_id FROM iam_group_members WHERE group_id::text=$1) OR $1=$2) AND id::text<>$3`, id, EveryoneID, actorID)
	}
}

// RoleTemplate bundles rights and permissions.
type RoleTemplate struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Builtin     bool         `json:"builtin"`
	Rights      []string     `json:"rights"`
	Permissions []Grant      `json:"permissions"`
	Assignments []Assignment `json:"assignments"`
	Version     int          `json:"version"`
	CreatedBy   string       `json:"createdBy"`
}

// Assignment gives a role template to a person or group.
type Assignment struct {
	Principal     string     `json:"principal"`
	PrincipalName string     `json:"principalName"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	AssignedBy    string     `json:"assignedBy"`
	AssignedAt    time.Time  `json:"assignedAt"`
}

// RoleInput creates or changes a role template.
type RoleInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Rights      []string `json:"rights"`
	Permissions []Grant  `json:"permissions"`
	Version     int      `json:"version"`
}

func (in *RoleInput) validate() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Rights == nil {
		in.Rights = []string{}
	}
	if in.Permissions == nil {
		in.Permissions = []Grant{}
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		return errors.New("Use a name of 1–80 characters")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("Keep the description to 500 characters")
	case len(in.Permissions) > 50:
		return errors.New("Use at most 50 permissions")
	}
	slices.Sort(in.Rights)
	in.Rights = slices.Compact(in.Rights)
	for _, name := range in.Rights {
		if _, ok := rightOf(name); !ok {
			return errors.New("Unknown right " + name)
		}
	}
	for i := range in.Permissions {
		if err := in.Permissions[i].validate(); err != nil {
			return fmt.Errorf("Permission %d: %s", i+1, err.Error())
		}
	}
	return nil
}

// builtinRoles are reusable templates every installation has.
var builtinRoles = []RoleTemplate{
	{ID: "00000000-0000-4000-8000-0000000000a1", Name: "Identity administrator", Description: "Manages people, groups, permissions, providers and sessions. Cannot make administrators.", Rights: []string{"identity.admin"}},
	{ID: "00000000-0000-4000-8000-0000000000a2", Name: "Infrastructure administrator", Description: "Manages and creates servers, clusters and registries, and creates builds.", Rights: []string{"builds.create", "infrastructure.admin", "servers.create"}, Permissions: []Grant{{Kind: "server", Target: "*", Level: "write", Specific: []string{"inspect", "logs", "processes"}}}},
	{ID: "00000000-0000-4000-8000-0000000000a3", Name: "Deployment operator", Description: "Deploys and runs stacks, containers, builds and Procedures, and manages incident routing and on-call.", Rights: []string{"deployment.operate", "incidents.manage"}, Permissions: []Grant{{Kind: "server", Target: "*", Level: "execute", Specific: []string{"logs"}}, {Kind: "stack", Target: "*", Level: "execute", Specific: []string{"logs"}}, {Kind: "build", Target: "*", Level: "execute", Specific: []string{}}, {Kind: "procedure", Target: "*", Level: "execute", Specific: []string{}}}},
	{ID: "00000000-0000-4000-8000-0000000000a4", Name: "Security analyst", Description: "Triages vulnerabilities and reads the audit trail; cannot approve remediation.", Rights: []string{"audit.read", "security.analyze"}},
	{ID: "00000000-0000-4000-8000-0000000000a5", Name: "Backup operator", Description: "Runs and checks backups and restore tests; cannot restore destructively, delete or export recovery material.", Rights: []string{"backup.operate"}},
	{ID: "00000000-0000-4000-8000-0000000000a6", Name: "Auditor", Description: "Reads, verifies and exports the audit trail and service logs.", Rights: []string{"audit.read"}},
	{ID: DevOpsRoleID, Name: "DevOps", Description: "Reads instance settings, the audit trail and service logs, manages workers, and manages incident routing and on-call, without administering the instance.", Rights: []string{"audit.read", "incidents.manage", "settings.read", "workers.manage"}},
	{ID: "00000000-0000-4000-8000-0000000000a8", Name: "Incident manager", Description: "Manages incident rules, integrations, on-call schedules, escalation policies, paging providers and runbooks for every team.", Rights: []string{"incidents.manage"}},
}

// seedRoles creates the built-in templates and keeps them current.
func seedRoles(ctx context.Context, tx pgx.Tx) error {
	for _, role := range builtinRoles {
		if role.Permissions == nil {
			role.Permissions = []Grant{}
		}
		perms, _ := json.Marshal(role.Permissions)
		if _, err := tx.Exec(ctx, `INSERT INTO iam_roles(id,name,description,builtin,rights,permissions,created_by) VALUES($1,$2,$3,true,$4,$5,'system')
 ON CONFLICT(id) DO UPDATE SET name=$2,description=$3,rights=$4,permissions=$5`, role.ID, role.Name, role.Description, role.Rights, perms); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) roles(ctx context.Context, id string) ([]RoleTemplate, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.id,r.name,r.description,r.builtin,r.rights,r.permissions,r.version,r.created_by,
 COALESCE((SELECT json_agg(json_build_object('principal',p.principal,'principalName',`+principalName+`,'expiresAt',p.expires_at,'assignedBy',p.assigned_by,'assignedAt',p.assigned_at) ORDER BY p.assigned_at) FROM iam_role_assignments p WHERE p.role_id=r.id),'[]')
 FROM iam_roles r WHERE $1='' OR r.id::text=$1 ORDER BY NOT r.builtin,lower(r.name)`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleTemplate{}
	for rows.Next() {
		var t RoleTemplate
		var perms, assigned []byte
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &t.Builtin, &t.Rights, &perms, &t.Version, &t.CreatedBy, &assigned); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(perms, &t.Permissions)
		_ = json.Unmarshal(assigned, &t.Assignments)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *Module) listRoles(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.roles(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load role templates")
		return
	}
	platform.JSON(w, 200, out)
}

// grantsAdministration reports whether rights include ones only super
// administrators may hand out: identity administration and the
// authentication policy.
func grantsAdministration(rights []string) bool {
	return slices.Contains(rights, "identity.admin") || slices.Contains(rights, "auth.policy")
}

func (m *Module) saveRole(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in RoleInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if name := m.undeclaredPluginRight(r.Context(), in.Rights); name != "" {
		platform.Error(w, 400, "Unknown right "+name+": no installed plugin declares it")
		return
	}
	actor := platform.CurrentUser(r)
	if grantsAdministration(in.Rights) && !m.isSuperAdmin(r.Context(), actor.ID) {
		platform.Error(w, 403, "Only super administrators can create templates with identity administration or the authentication policy")
		return
	}
	if err := m.mayHandOut(r, in.Rights, in.Permissions); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the role template")
		return
	}
	defer tx.Rollback(ctx)
	id := r.PathValue("id")
	perms, _ := json.Marshal(in.Permissions)
	var before any
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO iam_roles(id,name,description,rights,permissions,created_by) VALUES($1,$2,$3,$4,$5,$6)`, id, in.Name, in.Description, in.Rights, perms, actor.Username)
	} else {
		var old RoleTemplate
		var raw []byte
		err = tx.QueryRow(ctx, `SELECT name,builtin,rights,permissions,version FROM iam_roles WHERE id::text=$1 FOR UPDATE`, id).Scan(&old.Name, &old.Builtin, &old.Rights, &raw, &old.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "Role template not found")
			return
		}
		_ = json.Unmarshal(raw, &old.Permissions)
		switch {
		case err != nil:
		case old.Builtin:
			platform.Error(w, 409, "Built-in templates cannot be changed; copy one instead")
			return
		case old.Version != in.Version:
			platform.Error(w, 409, "The template changed; reload and try again")
			return
		case grantsAdministration(old.Rights) && !m.isSuperAdmin(ctx, actor.ID):
			platform.Error(w, 403, "Only super administrators can change templates with identity administration or the authentication policy")
			return
		}
		if err == nil {
			before = old
			_, err = tx.Exec(ctx, `UPDATE iam_roles SET name=$2,description=$3,rights=$4,permissions=$5,version=version+1 WHERE id::text=$1`, id, in.Name, in.Description, in.Rights, perms)
		}
		// Nobody widens a template they hold themselves through a
		// delegated right, or adds separated rights to one.
		if err == nil && (delegated(r) || hasSeparated(in.Rights)) && !m.isSuperAdmin(ctx, actor.ID) {
			var holds bool
			_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_role_assignments a WHERE a.role_id::text=$1 AND a.principal IN (SELECT unnest($2::text[])))`, id, principalsOf(ctx, tx, actor.ID)).Scan(&holds)
			if holds {
				platform.Error(w, 403, errSelf.Error())
				return
			}
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "iam_roles_name") {
			platform.Error(w, 409, "Another template has that name")
			return
		}
		platform.Error(w, 500, "Could not save the role template")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iam.role.save", id, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the role template")
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE (('user:'||id::text) IN (SELECT principal FROM iam_role_assignments WHERE role_id::text=$1)
 OR id IN (SELECT gm.user_id FROM iam_group_members gm JOIN iam_role_assignments a ON a.principal='group:'||gm.group_id::text WHERE a.role_id::text=$1)) AND id::text<>$2`, id, actor.ID)
	list, _ := m.roles(ctx, id)
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeRole(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the role template")
		return
	}
	defer tx.Rollback(ctx)
	var name string
	var builtin bool
	var rights []string
	if err = tx.QueryRow(ctx, `SELECT name,builtin,rights FROM iam_roles WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")).Scan(&name, &builtin, &rights); err != nil {
		platform.Error(w, 404, "Role template not found")
		return
	}
	if builtin {
		platform.Error(w, 409, "Built-in templates cannot be removed")
		return
	}
	if grantsAdministration(rights) && !m.isSuperAdmin(ctx, platform.CurrentUser(r).ID) {
		platform.Error(w, 403, "Only super administrators can remove templates with identity administration or the authentication policy")
		return
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE ('user:'||id::text) IN (SELECT principal FROM iam_role_assignments WHERE role_id::text=$1)`, r.PathValue("id")); err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM iam_roles WHERE id::text=$1`, r.PathValue("id"))
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "iam.role.remove", r.PathValue("id"), "success", map[string]any{"name": name, "rights": rights}, nil)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the role template")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// AssignmentInput gives a template to a person or group, until an
// optional expiry.
type AssignmentInput struct {
	Principal string     `json:"principal"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

func (m *Module) assignRole(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in AssignmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		platform.Error(w, 400, "Choose an expiry in the future")
		return
	}
	m.assign(w, r, r.PathValue("id"), in, true)
}

func (m *Module) unassignRole(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	m.assign(w, r, r.PathValue("id"), AssignmentInput{Principal: r.PathValue("principal")}, false)
}

// assign adds or removes an assignment. Templates with identity
// administration or the authentication policy are handed out only by
// super administrators.
func (m *Module) assign(w http.ResponseWriter, r *http.Request, roleID string, in AssignmentInput, add bool) {
	defer m.accessChanged(r.Context())
	ctx := r.Context()
	actor := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the assignment")
		return
	}
	defer tx.Rollback(ctx)
	var name string
	var rights []string
	var raw []byte
	if err = tx.QueryRow(ctx, `SELECT name,rights,permissions FROM iam_roles WHERE id::text=$1`, roleID).Scan(&name, &rights, &raw); err != nil {
		platform.Error(w, 404, "Role template not found")
		return
	}
	if grantsAdministration(rights) && !m.isSuperAdmin(ctx, actor.ID) {
		platform.Error(w, 403, "Only super administrators can assign "+name)
		return
	}
	if add {
		var grants []Grant
		_ = json.Unmarshal(raw, &grants)
		if err = m.mayHandOut(r, rights, grants); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
	}
	who, err := m.checkPrincipal(ctx, tx, in.Principal, actor, delegated(r), add && hasSeparated(rights))
	if err != nil && (add || !errors.As(err, new(errNotFound))) {
		principalError(w, err)
		return
	}
	action := "iam.role.assign"
	if add {
		_, err = tx.Exec(ctx, `INSERT INTO iam_role_assignments(role_id,principal,expires_at,assigned_by) VALUES($1,$2,$3,$4) ON CONFLICT(role_id,principal) DO UPDATE SET expires_at=$3,assigned_by=$4,assigned_at=now()`, roleID, in.Principal, in.ExpiresAt, actor.Username)
	} else {
		action = "iam.role.unassign"
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `DELETE FROM iam_role_assignments WHERE role_id::text=$1 AND principal=$2`, roleID, in.Principal)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 404, "Assignment not found")
			return
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, action, in.Principal, "success", nil, map[string]any{"role": name, "principal": who, "expiresAt": in.ExpiresAt})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change the assignment")
		return
	}
	m.bumpPrincipal(ctx, in.Principal, platform.CurrentUser(r).ID)
	list, _ := m.roles(ctx, roleID)
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// principalsOf lists the principals a person acts as: themselves, their
// groups and Everyone. Where a missing group only takes access away, a
// failed lookup may give the shorter list; principalsChecked says when it
// failed, for callers where a group can also take access away (Remote
// Access policies).
func principalsOf(ctx context.Context, q querier, userID string) []string {
	out, _ := principalsChecked(ctx, q, userID)
	return out
}

func principalsChecked(ctx context.Context, q querier, userID string) ([]string, error) {
	out := []string{"user:" + userID, "group:" + EveryoneID}
	rows, err := q.Query(ctx, `SELECT 'group:'||group_id::text FROM iam_group_members WHERE user_id::text=$1`, userID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return out, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// iacReads are the infrastructure-as-code reads every iac right includes,
// so its holder can see what they act on.
func iacReads() []string {
	return []string{"GET /api/iac/overview", "GET /api/iac/projects", "GET /api/iac/projects/{id}", "GET /api/iac/runs", "GET /api/iac/runs/{id}", "GET /api/iac/runner-images", "GET /api/iac/settings", "GET /api/iac/networks", "GET /api/iac/environments/{id}/state",
		"GET /api/iac/drift", "GET /api/iac/runs/{id}/policies", "GET /api/iac/policies", "GET /api/iac/waivers"}
}
