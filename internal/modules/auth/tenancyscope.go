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
	"identity.admin":        PlatformOnly, // providers, mappings and every user; TN2 adds a tenant-scoped member right
	"infrastructure.admin":  PlatformOnly, // nodes are shared by default
	"deployment.operate":    TenantSafe,
	"security.analyze":      TenantSafe,
	"compliance.approve":    TenantSafe,
	"compliance.remediate":  TenantSafe,
	"backup.operate":        TenantSafe,
	"inventory.manage":      TenantSafe,
	"intrusion.block":       TenantSafe,   // bans through the tenant's Servers and CrowdSec connections
	"firewall.collect":      TenantSafe,   // collection choices on the tenant's Servers
	"detections.manage":     TenantSafe,   // the tenant's own detection rules, suppressions and hits
	"fim.collect":           TenantSafe,   // file integrity choices on the tenant's Servers
	"assessments.run":       TenantSafe,   // configuration assessment choices on the tenant's Servers
	"cases.work":            TenantSafe,   // the tenant's own security Cases and their evidence
	"firewall.exposure":     TenantSafe,   // expected ports and findings of the tenant's Servers
	"firewall.scan":         TenantSafe,   // scans of the tenant's own Servers' verified addresses
	"firewall.rules":        TenantSafe,   // WeManageIt's own firewall table on the tenant's Servers
	"firewall.response":     TenantSafe,   // bans through CrowdSec and Fail2ban on the tenant's own Servers
	"firewall.ids":          TenantSafe,   // WeManageIt's own Suricata rule files on the tenant's Servers
	"firewall.ids.evidence": TenantSafe,   // packets of alerts on the tenant's own Servers
	"firewall.investigate":  TenantSafe,   // notes, shared hunts and reports within the tenant, read as the holder
	"files.share":           PlatformOnly, // shares folders and disks of shared servers
	"audit.read":            PlatformOnly, // includes service logs, which are platform-wide
	"workers.manage":        PlatformOnly,
	"observability.admin":   PlatformOnly, // data sources, ingest tokens and storage are platform-wide
	"observability.write":   TenantSafe,
	"settings.read":         PlatformOnly,
	"servers.create":        PlatformOnly,
	"builds.create":         TenantSafe,
	"incidents.manage":      TenantSafe,
	"notifications.read":    TenantSafe,
	"notifications.manage":  TenantSafe,
	"notifications.retry":   TenantSafe,
	"changes.manage":        TenantSafe,
	"changes.override":      TenantSafe,
	"costs.read":            TenantSafe,
	"costs.manage":          PlatformOnly, // currency rates and Cost settings are platform-wide
	"restore.destructive":   TenantSafe,
	"backup.delete":         TenantSafe,
	"recovery.export":       PlatformOnly, // database backups hold every tenant
	"remediation.approve":   TenantSafe,
	"auth.policy":           PlatformOnly,
	"databases.sensitive":   TenantSafe, // query text and addresses of databases the person may read; Core's own stay administrator-only
}

// ScopeOf returns a right's tenancy scope; unknown rights are PlatformOnly.
func ScopeOf(right string) Scope {
	if s, ok := rightScopes[right]; ok {
		return s
	}
	return PlatformOnly
}
