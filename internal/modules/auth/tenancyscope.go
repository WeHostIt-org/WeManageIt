package auth

// Scope says where a right may be granted once tenants exist
// (docs/TENANCY.md, "Rights").
type Scope string

const (
	// PlatformOnly rights act on the whole installation (its nodes,
	// identity, settings, workers, telemetry or database), so only the
	// platform tenant's people may hold them.
	PlatformOnly Scope = "platform_only"
	// TenantSafe rights act on data a tenant owns; inside a tenant they
	// reach that tenant's rows only (from TN3, when queries are scoped).
	TenantSafe Scope = "tenant_safe"
)

// rightScopes flags every right in Rights. A new right must be added here
// (TestRightScopes fails otherwise); when in doubt, PlatformOnly. It is
// not part of the API in TN1 and changes nothing yet.
var rightScopes = map[string]Scope{
	"identity.admin":         PlatformOnly, // providers, mappings and every user; a tenant's own members are managed by its Tenant Owners and Tenant Admins (TN2)
	"tenants.manage":         PlatformOnly, // acts on every tenant
	"tenants.support":        PlatformOnly, // enters any tenant
	"tenants.quotas":         PlatformOnly, // every tenant's plan, limits and usage
	"tenants.billing":        PlatformOnly, // every tenant's billing link, the usage export, signals, automatic suspension and overrides
	"infrastructure.admin":   PlatformOnly, // nodes are shared by default
	"deployment.operate":     TenantSafe,
	"security.analyze":       TenantSafe,
	"compliance.approve":     TenantSafe,
	"compliance.remediate":   TenantSafe,
	"backup.operate":         TenantSafe,
	"inventory.manage":       TenantSafe,
	"recovery.view":          TenantSafe,
	"recovery.manage":        TenantSafe,
	"recovery.run":           TenantSafe,
	"recovery.drill":         TenantSafe,
	"recovery.approve":       TenantSafe,
	"intrusion.block":        TenantSafe,   // bans through the tenant's Servers and CrowdSec connections
	"firewall.collect":       TenantSafe,   // collection choices on the tenant's Servers
	"detections.manage":      TenantSafe,   // the tenant's own detection rules, suppressions and hits
	"fim.collect":            TenantSafe,   // file integrity choices on the tenant's Servers
	"assessments.run":        TenantSafe,   // configuration assessment choices on the tenant's Servers
	"cases.work":             TenantSafe,   // the tenant's own security Cases and their evidence
	"firewall.exposure":      TenantSafe,   // expected ports and findings of the tenant's Servers
	"firewall.scan":          TenantSafe,   // scans of the tenant's own Servers' verified addresses
	"firewall.rules":         TenantSafe,   // WeManageIt's own firewall table on the tenant's Servers
	"firewall.response":      TenantSafe,   // bans through CrowdSec and Fail2ban on the tenant's own Servers
	"firewall.ids":           TenantSafe,   // WeManageIt's own Suricata rule files on the tenant's Servers
	"firewall.ids.evidence":  TenantSafe,   // packets of alerts on the tenant's own Servers
	"firewall.investigate":   TenantSafe,   // notes, shared hunts and reports within the tenant, read as the holder
	"files.share":            PlatformOnly, // shares folders and disks of shared servers
	"audit.read":             PlatformOnly, // includes service logs, which are platform-wide
	"workers.manage":         PlatformOnly,
	"observability.admin":    PlatformOnly, // data sources, ingest tokens and storage are platform-wide
	"observability.write":    TenantSafe,
	"netmesh.manage":         PlatformOnly, // probes between the platform's servers
	"deliverymetrics.manage": PlatformOnly, // measures the platform's stacks and incidents
	"cipipelines.read":       PlatformOnly, // the platform's Git accounts
	"cipipelines.manage":     PlatformOnly, // the platform's Git accounts
	"errors.read":            TenantSafe,   // the tenant's own projects
	"errors.manage":          TenantSafe,   // the tenant's own projects, without the platform's Alerters
	"webanalytics.read":      TenantSafe,   // the tenant's own sites
	"webanalytics.manage":    TenantSafe,   // the tenant's own sites, without the platform's access logs and Alerters
	"advertising.read":       PlatformOnly, // the platform's own ad accounts; a tenant's members read their client page through their role
	"advertising.manage":     PlatformOnly,
	"slo.read":               PlatformOnly, // SLOs measure the platform's telemetry, monitors, Flows and backups
	"slo.manage":             PlatformOnly,
	"deploypolicy.manage":    PlatformOnly, // deploy policies are the operator's, on top of the tenant workload policy
	"readiness.manage":       PlatformOnly, // Readiness judges the platform's service catalog, which tenants do not see
	"settings.read":          PlatformOnly,
	"servers.create":         PlatformOnly,
	"builds.create":          TenantSafe,
	"incidents.manage":       TenantSafe,
	"notifications.read":     TenantSafe,
	"notifications.manage":   TenantSafe,
	"notifications.retry":    TenantSafe,
	"changes.manage":         TenantSafe,
	"changes.override":       TenantSafe,
	"costs.read":             TenantSafe,
	"costs.manage":           PlatformOnly, // currency rates and Cost settings are platform-wide
	// Cloud is installation-wide until it is tenant-aware: one kill switch,
	// settings and installation ID, every connection listed to readers,
	// and provision and destroy acting on any connection's servers.
	"cloud.read":      PlatformOnly,
	"cloud.provision": PlatformOnly,
	"cloud.destroy":   PlatformOnly,
	// The AI workspace keeps its rows per tenant, but stays closed inside
	// tenants until its provider calls are reviewed for tenants (AI5).
	"ai.use":     PlatformOnly,
	"ai.manage":  PlatformOnly,
	"ai.act":     PlatformOnly,
	"ai.connect": PlatformOnly,
	// Infrastructure as code keeps its rows per tenant but stays closed
	// inside tenants: plans run on shared runners (docs/IAC.md).
	"iac.read":            PlatformOnly,
	"iac.plan":            PlatformOnly,
	"iac.manage":          PlatformOnly,
	"iac.plan_files":      PlatformOnly,
	"iac.apply":           PlatformOnly,
	"iac.state":           PlatformOnly,
	"iac.outputs":         PlatformOnly,
	"restore.destructive": TenantSafe,
	"backup.delete":       TenantSafe,
	"recovery.export":     PlatformOnly, // database backups hold every tenant
	"remediation.approve": TenantSafe,
	"auth.policy":         PlatformOnly,
	"databases.sensitive": TenantSafe, // query text and addresses of databases the person may read; Core's own stay administrator-only

	// The platform's own customers and staff.
	"business.customers.read":    PlatformOnly,
	"business.customers.manage":  PlatformOnly,
	"business.people.read":       PlatformOnly,
	"business.people.manage":     PlatformOnly,
	"business.hr":                PlatformOnly,
	"business.contracts.read":    PlatformOnly,
	"business.contracts.manage":  PlatformOnly,
	"business.purchasing.read":   PlatformOnly,
	"business.purchasing.manage": PlatformOnly,
	"business.money.read":        PlatformOnly,
	"business.money.manage":      PlatformOnly,
}

// TenantRoleRights are the rights each tenant role holds inside its
// tenant (phase TN3). Only TenantSafe rights may be listed
// (TestTenantRoleRights), so platform-only rights are never held inside a
// tenant. There they are a person's only rights: the platform's groups,
// permissions and role templates are the platform's rows, which work
// confined to a tenant cannot read. A right held this way never raises a
// request's role (see authorize); it counts where a module checks the
// right itself (HoldsRight).
var TenantRoleRights = map[string][]string{
	"owner": {"deployment.operate", "security.analyze", "compliance.approve", "compliance.remediate", "backup.operate", "inventory.manage",
		"observability.write", "builds.create", "incidents.manage", "notifications.read", "notifications.manage", "notifications.retry",
		"changes.manage", "changes.override", "costs.read", "restore.destructive", "backup.delete", "remediation.approve", "databases.sensitive",
		"webanalytics.read", "webanalytics.manage", "errors.read", "errors.manage"},
	"admin": {"deployment.operate", "security.analyze", "compliance.approve", "compliance.remediate", "backup.operate", "inventory.manage",
		"observability.write", "builds.create", "incidents.manage", "notifications.read", "notifications.manage", "notifications.retry",
		"changes.manage", "costs.read", "restore.destructive", "backup.delete", "remediation.approve", "webanalytics.read", "webanalytics.manage", "errors.read", "errors.manage"},
	"operator": {"deployment.operate", "security.analyze", "backup.operate", "inventory.manage", "observability.write", "builds.create",
		"incidents.manage", "notifications.read", "changes.manage"},
	"billing": {"costs.read"},
	"viewer":  {},
}

// ScopeOf returns a right's tenancy scope; unknown rights are PlatformOnly.
// A plugin's own rights (plugin API 11) are TenantSafe: they only add to
// what a person may already do with a connection they can use, and a
// tenant reaches only its own workspaces' connections.
func ScopeOf(right string) Scope {
	if s, ok := rightScopes[right]; ok {
		return s
	}
	if pluginRightName.MatchString(right) {
		return TenantSafe
	}
	return PlatformOnly
}
