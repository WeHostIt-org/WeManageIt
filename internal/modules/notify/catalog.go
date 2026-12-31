package notify

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/edition"
	"wemanageit/internal/modules/alerts"
)

// EventType is a named kind of event that routes and templates select.
type EventType struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Origin is core (WeManageIt's own), source (a source's preset),
	// plugin (an installed plugin) or learned (first seen from a source,
	// waiting for an operator to confirm it).
	Origin          string `json:"origin"`
	SourceID        string `json:"sourceId"`
	DefaultSeverity string `json:"defaultSeverity"`
	Confirmed       bool   `json:"confirmed"`
	// Section is the part of the app the type comes from (internal/sections),
	// empty for none: people who hide it get only its critical events.
	Section string `json:"section,omitempty"`
}

// alertLabels names WeManageIt's alert types as the Alerts page does, in
// Title Case.
var alertLabels = map[string]string{
	alerts.ServerUsageCPU:            "Server CPU Usage",
	alerts.ServerUsageMemory:         "Server Memory Usage",
	alerts.ServerUsageDisk:           "Server Disk Usage",
	alerts.ServerUnreachable:         "Server Offline or Unreachable",
	alerts.ContainerState:            "Container Stopped or Unhealthy",
	alerts.StackState:                "Stack Unhealthy or Down",
	alerts.ImageUpdate:               "Image Update Found",
	alerts.UpdateProposal:            "Image Update Proposal",
	alerts.VulnerabilityReport:       "Vulnerability Report",
	alerts.BackupRun:                 "Backup Run",
	alerts.BackupMaintenance:         "Repository Maintenance",
	alerts.Identity:                  "Account Security",
	alerts.TenantQuota:               "Tenant Quota Reached",
	alerts.SwarmHealth:               "Swarm Degraded or Down",
	alerts.ProxmoxHealth:             "Proxmox Cluster, Node or Storage Problem",
	alerts.IacDrift:                  "Infrastructure Drift Detected",
	alerts.ProxmoxGuestStopped:       "Proxmox Guest Stopped Unexpectedly",
	alerts.ProxmoxBackup:             "Proxmox Guest Without a Recent Backup",
	alerts.ProxmoxUpdates:            "Proxmox Node Updates Pending",
	alerts.ProxmoxDisk:               "Proxmox Disk or ZFS Pool Failing",
	alerts.ProxmoxCertificate:        "Proxmox Certificate Near Expiry",
	alerts.ProxmoxTemplate:           "Proxmox Template Out of Date",
	alerts.ProxmoxCapacity:           "Proxmox Capacity",
	alerts.ProxmoxSnapshots:          "Proxmox Old Snapshots",
	alerts.ProxmoxDrift:              "Proxmox Guest Drifted From Its Profile",
	alerts.NetworkPath:               "Network Path Differs From Its Intent",
	alerts.UptimeMonitor:             "Uptime Monitor Down",
	alerts.UptimeCertificate:         "Certificate or Domain Expiring",
	alerts.UptimePath:                "Service Unreachable From WeManageIt",
	alerts.UptimeCore:                "WeManageIt Network Degraded",
	alerts.InstanceHealth:            "Core or Worker Failure",
	alerts.Compliance:                "Critical Compliance Findings",
	alerts.IncidentUnrouted:          "Incident Nobody Could Be Paged For",
	alerts.ObservabilityRule:         "Observe Alert Rule",
	alerts.ObservabilityDatasource:   "Observe Data Source Failing",
	alerts.ObservabilityReport:       "Scheduled Dashboard Report",
	alerts.AppReport:                 "Scheduled App Report",
	alerts.SecretBackend:             "OpenBao Sealed or Unreachable",
	alerts.Fail2ban:                  "Fail2ban Ban Spike or Stopped",
	alerts.CrowdSecDecisionSpike:     "CrowdSec Decision Spike",
	alerts.CrowdSecProtectedBanned:   "CrowdSec Banned a Protected Address",
	alerts.CrowdSecLAPIUnreachable:   "CrowdSec Local API Unreachable",
	alerts.CrowdSecBouncerStale:      "CrowdSec Bouncer Not Pulling",
	alerts.CrowdSecMachineStale:      "CrowdSec Machine Heartbeat Stopped",
	alerts.CrowdSecHubUpdates:        "CrowdSec Hub Updates Available",
	alerts.CrowdSecBackupFailed:      "CrowdSec Backup Failed",
	alerts.CrowdSecHeldUpdates:       "CrowdSec Held Items Have Updates",
	alerts.CrowdSecDown:              "CrowdSec Stopped Answering",
	alerts.FirewallExposure:          "Firewall Exposure Finding",
	alerts.FirewallDrift:             "Firewall Rules Drifted",
	alerts.FirewallThreatMatch:       "Firewall Threat Intel Match",
	alerts.FirewallIDS:               "Firewall Intrusion Detection Alert",
	alerts.FirewallResponse:          "Firewall Active Response Problem",
	alerts.Database:                  "Database Alert Rule",
	alerts.ChangeFreeze:              "Change Freeze Started or Overridden",
	alerts.CostBudget:                "Cost Budget or Cost Source",
	alerts.CloudProvisioning:         "Cloud Provisioning Needs Attention",
	alerts.AIUsage:                   "AI Usage Limit",
	alerts.RunBlocked:                "Unreviewed Run Blocked",
	alerts.NotifySource:              "Notification Source Rejecting Requests",
	alerts.NetworkPathPrivateExposed: "Private Service Reachable Without Sign-In",
	alerts.NetworkPathPublicNotProxy: "Public Service Not Behind the Proxy",
	alerts.NetworkPathPublicNoRoute:  "Open Port with No Proxy Route",
	alerts.NetworkPathDockerBypass:   "Docker Port Bypasses the Firewall",
	alerts.NetworkPathClassMismatch:  "Network Path Differs From Its Intent",
	alerts.NetworkPathNoOutbound:     "Guest with No Outbound Path",
	alerts.NetworkPathProxyTarget:    "Proxy Target on a Public Address",
	alerts.NetworkPathMeshNoRules:    "Mesh Object with No Access Rules",
	alerts.NetworkPathMeshUnused:     "Unused Mesh Route",
	alerts.NetworkPathEgressMismatch: "Guest Outbound Path Differs From Its Profile",
	alerts.NetworkPathMeshRefused:    "Mesh Range Refused",
	alerts.NetworkQuality:            "Network Degraded or Down",
	alerts.DeliveryReport:            "Delivery Metrics Report",
	alerts.AnalyticsReport:           "Web Analytics Report",
	alerts.ApplicationError:          "Application Error",
	alerts.Advertising:               "Advertising Limit or Problem",
	alerts.AdvertisingReport:         "Advertising Report",
}

// AlertType is the event type of an alert type: alert.<type>.
func AlertType(alertType string) string { return "alert." + alertType }

// CoreTypes are the event types WeManageIt raises itself: one per alert
// type, then its other events (internal.go).
func CoreTypes() []EventType {
	out := make([]EventType, 0, len(alerts.Types))
	for _, t := range alerts.Types {
		label := alertLabels[t]
		if label == "" {
			label = titleOf(t)
		}
		out = append(out, EventType{Key: AlertType(t), Label: label, Description: edition.Product() + " alert: " + label + ".", Origin: "core", SourceID: InternalSource, DefaultSeverity: "warning", Confirmed: true})
	}
	for _, t := range internalTypes {
		out = append(out, EventType{Key: t.key, Label: t.label, Description: t.description, Origin: "core", SourceID: InternalSource, DefaultSeverity: t.severity, Confirmed: true})
	}
	return out
}

// titleOf turns a key such as backup_run into Backup Run.
func titleOf(key string) string {
	words := strings.FieldsFunc(key, func(r rune) bool { return r == '_' || r == '.' || r == '-' || r == ':' })
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// syncCore keeps Core's own event types current: new ones are added and
// labels follow the code. Event types are never removed; one Core no longer
// raises simply stops receiving events.
func syncCore(ctx context.Context, tx pgx.Tx) error {
	for _, t := range CoreTypes() {
		if _, err := tx.Exec(ctx, `INSERT INTO notify_event_types(key,label,description,source_id,origin,default_severity,confirmed) VALUES($1,$2,$3,$4,'core',$5,true)
 ON CONFLICT(key) DO UPDATE SET label=EXCLUDED.label,description=EXCLUDED.description WHERE notify_event_types.origin='core'`,
			t.Key, t.Label, t.Description, t.SourceID, t.DefaultSeverity); err != nil {
			return err
		}
	}
	return nil
}

// ensureType adds an event type seen for the first time, such as a plugin's
// alert type (plugin:<plugin>:<type>).
func ensureType(ctx context.Context, tx pgx.Tx, key, origin, severity string) error {
	label := titleOf(key)
	if rest, ok := strings.CutPrefix(key, "alert.plugin:"); ok {
		if _, kind, found := strings.Cut(rest, ":"); found {
			label = titleOf(kind)
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO notify_event_types(key,label,source_id,origin,default_severity,confirmed) VALUES($1,$2,$3,$4,$5,true) ON CONFLICT(key) DO NOTHING`,
		key, label, InternalSource, origin, severity)
	return err
}
