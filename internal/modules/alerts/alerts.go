// Package alerts records alerts about servers, containers, stacks and image
// updates, and delivers them through Alerters: notification destinations
// (Slack, Discord, Telegram, ntfy, Gotify, Apprise, email or a custom
// webhook), each with its own rules for alert types, levels and resources.
//
// An alert opens once per key (such as container:<environment>/<name>) and
// stays open until its condition clears. Deliveries are stored with the
// alert and sent by a background worker with retries, so a notification
// survives a slow destination or a Core restart.
package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sections"
)

// Alert types.
const (
	// The usage alerts: a server crossing its CPU, memory or disk threshold
	// (docs/MONITORING.md), a type each so rules can take only some.
	ServerUsageCPU    = "server_usage_cpu"
	ServerUsageMemory = "server_usage_memory"
	ServerUsageDisk   = "server_usage_disk"
	ServerUnreachable = "server_unreachable"
	ContainerState    = "container_state"
	StackState        = "stack_state"
	ImageUpdate       = "image_update"
	// VulnerabilityReport is a vulnerability, SBOM, backup coverage or
	// remediation report sent on request or every week.
	VulnerabilityReport = "vulnerability_report"
	// BackupRun is a backup policy's run: failed or partly failed (open
	// until a run succeeds) or succeeded. BackupMaintenance is repository
	// maintenance: integrity checks (damage stays open until a check
	// passes), measurements and catalog syncs.
	BackupRun         = "backup_run"
	BackupMaintenance = "backup_maintenance"
	// Identity is an account-security event: a new second factor or
	// recovery codes, a linked sign-in, a privilege change, a suspicious
	// sign-in, emergency access or temporary elevation. Only
	// administrators and the person it concerns (Details["userId"]) see
	// it in the app.
	Identity = "identity"
	// TenantQuota is a tenant reaching a warning level (warning) or a limit
	// (critical) of its plan (docs/TENANTS.md). Only administrators see it:
	// it names the tenant.
	TenantQuota = "tenant_quota"
	// SwarmHealth is a Docker Swarm degraded (warning) or down
	// (critical), open until it is healthy again.
	SwarmHealth = "swarm_health"
	// ProxmoxHealth is a Proxmox VE cluster unreachable, without quorum, a
	// node down (critical), storage nearly full (warning, critical at 95%)
	// or an HA resource in error (warning), open until it clears.
	ProxmoxHealth = "proxmox_health"
	// The Proxmox monitoring alerts (docs/PROXMOX.md#monitoring), each
	// open until its condition clears: a guest that starts on boot or is
	// under HA stopped unexpectedly, a guest without a recent backup,
	// updates pending on a node, a failing disk or ZFS pool, a node
	// certificate near expiry, an old template, capacity (overcommit, a
	// forecast to run out, right-sizing), old snapshots and onboarding
	// drift.
	ProxmoxGuestStopped = "proxmox_guest_stopped"
	ProxmoxBackup       = "proxmox_backup_missing"
	ProxmoxUpdates      = "proxmox_node_updates"
	ProxmoxDisk         = "proxmox_disk_health"
	ProxmoxCertificate  = "proxmox_certificate"
	ProxmoxTemplate     = "proxmox_template_age"
	ProxmoxCapacity     = "proxmox_capacity"
	ProxmoxSnapshots    = "proxmox_snapshots"
	ProxmoxDrift        = "proxmox_drift"
	// NetworkPath is a Network Paths finding (docs/NETWORK-PATHS.md): a
	// declared intent that differs from what is configured or observed,
	// open until it clears or someone accepts it with a reason.
	NetworkPath = "network_path"
	// One type per Network Paths finding, so each has its own silences,
	// routes and incident rules. NetworkPath stays for alerts raised before.
	NetworkPathPrivateExposed = "network_path_private_exposed"
	NetworkPathPublicNotProxy = "network_path_public_not_proxied"
	NetworkPathPublicNoRoute  = "network_path_public_no_route"
	NetworkPathDockerBypass   = "network_path_docker_bypass"
	NetworkPathClassMismatch  = "network_path_class_mismatch"
	NetworkPathNoOutbound     = "network_path_no_outbound"
	NetworkPathProxyTarget    = "network_path_proxy_target_public"
	NetworkPathMeshNoRules    = "network_path_mesh_no_rules"
	NetworkPathMeshUnused     = "network_path_mesh_route_unused"
	NetworkPathEgressMismatch = "network_path_egress_mismatch"
	NetworkPathMeshRefused    = "network_path_mesh_range_refused"
	// UptimeMonitor is an uptime monitor down (critical), open until it is
	// up again; reminders while it stays down are info events.
	UptimeMonitor = "uptime_monitor"
	// UptimeCertificate is a monitored certificate or domain registration
	// close to expiry (warning, critical within the shortest warning
	// period), open until renewed.
	UptimeCertificate = "uptime_certificate"
	// UptimePath is WeManageIt failing to reach a service that agents
	// confirm is up (warning).
	UptimePath = "uptime_path"
	// UptimeCore is WeManageIt's own network degraded or unreachable.
	UptimeCore = "uptime_core"
	// InstanceHealth is a critical failure of Core or its workers: a starved
	// database pool, a stopped dispatcher, worker groups without live
	// workers, unserved tags, a nearly full data volume (open until it
	// clears), or executions a restart interrupted.
	InstanceHealth = "instance_health"
	// Compliance is an asset with critical compliance findings (benchmark,
	// policy or drift), open until they are fixed or waived; incident rules
	// turn it into incidents (compliance-drift.md §13.2).
	Compliance = "compliance"
	// IncidentUnrouted is an incident nobody acknowledged and nobody could
	// be paged for (critical), open until the incident is acknowledged or
	// resolved.
	IncidentUnrouted = "incident_unrouted"
	// ObservabilityRule is an Observe alert rule firing (key obs:<fingerprint>;
	// details are label.<name>, annotation.<name>, rule_uid and value).
	ObservabilityRule = "observability_rule"
	// ObservabilityDatasource is a data source that failed three health
	// checks in a row (warning), open until it is healthy again.
	ObservabilityDatasource = "observability_datasource"
	// ObservabilityReport is a scheduled dashboard report (info, one-time):
	// a snapshot link, with panel CSVs attached to emails.
	ObservabilityReport = "observability_report"
	// AppReport is a scheduled report of an app (info, one-time): a PNG or
	// PDF attached to emails, with a link to the app.
	AppReport = "app_report"
	// SecretBackend is the OpenBao add-on sealed or unreachable for five
	// minutes (critical), open until it is unsealed again.
	SecretBackend = "secret_backend"
	// Fail2ban is a ban spike in a Server's Fail2ban jail, a protected
	// address banned (critical) or Fail2ban no longer answering, each open
	// until it clears (details jail, bans, baseline).
	Fail2ban = "fail2ban"
	// The CrowdSec types, each open until it clears: a spike of new
	// decisions on a Server or Local API (warning, critical at four times
	// the threshold); a protected address banned (critical); a CrowdSec
	// connection's Local API not answering (warning); bouncers that stopped
	// pulling decisions, so are not enforcing (warning); machines whose
	// heartbeat stopped (warning); hub updates available (info); CrowdSec
	// no longer answering on a Server where it answered (warning).
	CrowdSecDecisionSpike   = "crowdsec_decision_spike"
	CrowdSecProtectedBanned = "crowdsec_protected_banned"
	CrowdSecLAPIUnreachable = "crowdsec_lapi_unreachable"
	CrowdSecBouncerStale    = "crowdsec_bouncer_stale"
	CrowdSecMachineStale    = "crowdsec_machine_stale"
	CrowdSecHubUpdates      = "crowdsec_hub_updates"
	CrowdSecDown            = "crowdsec_down"
	CrowdSecBackupFailed    = "crowdsec_backup_failed"
	CrowdSecHeldUpdates     = "crowdsec_held_updates"
	// FirewallExposure is a Firewall Exposure finding that is open: an
	// unexpected open port, a service exposed outside the proxy, a
	// certificate expiring or DNS revealing the origin (critical for high
	// findings, warning for medium; key firewall-exposure:<finding>). It is
	// resolved when the finding is resolved, acknowledged or suppressed.
	FirewallExposure = "firewall_exposure"
	// FirewallDrift is WeManageIt's firewall table on a Server differing from
	// what was last applied, or gone (warning, key firewall-drift:<server>,
	// detail drift). Applying the rule set again or adopting what is there
	// resolves it.
	FirewallDrift = "firewall_drift"
	// FirewallThreatMatch is an address an alerting threat intel feed lists
	// seen in security events or traffic (warning, key
	// firewall-threat:<feed>). It is resolved after an hour without a match.
	FirewallThreatMatch = "firewall_threat_match"
	// FirewallIDS is an intrusion detection alert at or above the severity
	// set in the firewall settings on a Server (key firewall-ids:<server>,
	// details signature and sid). It is resolved after an hour without one.
	FirewallIDS = "firewall_ids"
	// FirewallResponse is an active response rule that could not act: a
	// ban failed, the rule reached its hourly cap, or its owner lost the
	// right (warning, key firewall-response:<rule>).
	FirewallResponse = "firewall_response"
	// ChangeFreeze is a change freeze window that started (info, open while
	// it is on) or an emergency override of one (warning, open until it
	// ends or is revoked).
	ChangeFreeze = "change_freeze"
	// CostBudget is a Cost view budget at its warning threshold or forecast
	// to pass its limit (warning), or past its limit (critical), for one
	// month (key cost_budget:<budget>:<month>); a cost source failing for a
	// day is a warning (key cost_source:<source>).
	CostBudget = "cost_budget"
	// CloudProvisioning is Cloud Provisioning needing attention: a provider
	// connection failing for an hour (warning, key cloud-provider:<id>), a
	// create or destroy that failed or whose outcome is unknown, a server
	// that did not enrol, or a pool's autoscaler stopping (warning or
	// critical; keys cloud-operation:<id>, cloud-enrol:<server> and
	// cloud-pool:<id>).
	CloudProvisioning = "cloud_provisioning"
	// AIUsage is a workspace's AI node usage at 80% (warning) or 100%
	// (critical) of its monthly limit for a model provider (key
	// ai_usage:<workspace>:<provider>:<month>).
	AIUsage = "ai_usage"
	// RunBlocked is a run that would act as an administrator but did not
	// start, because someone who is not an administrator last changed what
	// it runs (warning, open until resolved; key run_blocked:<item>, details
	// owner, item, by and reason). An administrator reviews and saves it
	// again.
	RunBlocked = "run_blocked"
	// NotifySource is a Notifications source rejecting 10 or more requests in
	// 15 minutes (warning, key notify_source:<source>); its next accepted
	// request resolves it.
	NotifySource = "notify_source"
	// SecurityDetection is a detection rule's hit (Security analytics): its
	// level follows the rule's severity, and it stays open while the rule
	// keeps matching the same group within its window (key
	// security_detection:<rule>:<group>).
	SecurityDetection = "security_detection"
	// SecurityCaseOverdue is a security Case past its response or
	// resolution target; it resolves when the Case responds or closes (key
	// security_case_overdue:<case>).
	SecurityCaseOverdue = "security_case_overdue"
	// SecuritySecretLeak is a secret seen in Observe's logs by Security
	// analytics' secret scanner (warning, critical for keys that open systems
	// on their own); it resolves when the finding is marked resolved or a
	// false positive (key security_secret_leak:<finding>).
	SecuritySecretLeak = "security_secret_leak"
	// SecurityReport is a security report sent to the Alerters (info, key
	// security_report:<kind>:<time>), such as the weekly security digest.
	SecurityReport = "security_report"
	// Database is a starter alert rule of a monitored PostgreSQL, Valkey or
	// Redis firing (warning or critical, key database:<id>:<rule>, details
	// database, databaseId, engine, rule, value, threshold and link), open
	// until the condition clears or the instance is no longer monitored.
	Database = "database"
	// RecoveryRPOBreach is a service with a recovery point objective whose
	// newest copy is older than it (warning, key recovery_rpo_breach:<service>);
	// RecoveryUntested is one with objectives whose data has no restore
	// evidence, or none recent enough (warning, key recovery_untested:<service>).
	// Each resolves when Recovery judges the service again and the condition
	// cleared; an unknown service resolves nothing.
	RecoveryRPOBreach = "recovery_rpo_breach"
	RecoveryUntested  = "recovery_untested"
	// ReadinessShortfall is a service below the level a readiness rule asks
	// of its tier (warning, key readiness_shortfall:<rule>:<service>);
	// ReadinessSlipped one that lost a level within a week (warning, key
	// readiness_slipped:<service>).
	ReadinessShortfall = "readiness_shortfall"
	ReadinessSlipped   = "readiness_slipped"
	// RemoteBreakGlass is a break-glass use in Remote Access (critical,
	// already resolved: one notification per use).
	RemoteBreakGlass = "remote_break_glass"
	// RecoveryDrillFailed is a recovery drill that did not succeed (key
	// recovery_drill_failed:<plan>), or one that left something on its drill
	// target (recovery_drill_failed:target:<target>) (warning).
	RecoveryDrillFailed = "recovery_drill_failed"
	// AIModelServerDown and AIModelGPUMemory are a model server of AI Local
	// Models that stopped answering, and its loaded models' GPU memory
	// past the alert an administrator set.
	AIModelServerDown = "ai_model_server_down"
	AIModelGPUMemory  = "ai_model_gpu_memory"
	// IacDrift is an IaC environment whose scheduled plan (or check on its
	// hosts) found resources that differ from its configuration (warning,
	// key iac-drift:<environment>), open until a run finds none or the
	// drift is accepted. It names the project, environment and count only.
	IacDrift = "iac_drift_detected"
	// NetworkQuality is a measured link that got slow, lossy or silent
	// (warning or critical, key network_quality:link:<link>), or most links to
	// one server (network_quality:server:<group>:<server>); it resolves when
	// they recover or are no longer measured.
	NetworkQuality = "network_quality"
	// DeliveryReport is the weekly Delivery Metrics report, sent once.
	DeliveryReport = "delivery_report"
	// AnalyticsReport is a site's weekly or monthly Web Analytics report,
	// sent once.
	AnalyticsReport = "analytics_report"
	// Advertising is about ad accounts: a monthly limit nearly or wholly
	// spent, an account that spent far more than it does, an ad its network
	// refused, and publishing that ended, failed or needs a look.
	Advertising = "advertising"
	// AdvertisingReport is a report of the Advertising workspace, sent once.
	AdvertisingReport = "advertising_report"
	// ApplicationError is a new, returning or frequent error of an
	// application whose errors are collected, sent once.
	ApplicationError = "application_error"
	// UpdateProposal is news of an image update proposal: opened or applied
	// (information), held back (warning), or failed or rolled back
	// (critical). It names the source, versions and request only.
	UpdateProposal = "update_proposal"
	// SecretExpiring is one secret that expires soon (warning) or has
	// (critical, key secret_expiring:<secret>); SecretStale and SecretUnused
	// are one alert each for all secrets not changed or not used for the
	// days Secrets Management's settings give. They name secrets, never
	// values.
	SecretExpiring = "secret_expiring"
	SecretStale    = "secret_stale"
	SecretUnused   = "secret_unused"
	// SecretRotation is a rotation that failed or was rolled back (warning)
	// or needs a decision (critical, key secret_rotation:<secret>).
	SecretRotation = "secret_rotation"
	// SecretBreakGlass is a secret revealed at once although it needed a
	// second administrator (critical, key secret_break_glass:<request>),
	// open for a day.
	SecretBreakGlass = "secret_break_glass"
	// SecretCommitted is a Git repository whose commits hold values that look
	// like secrets (critical when one opens something on its own, key
	// secret_committed:<repository>). It names the repository, never a value.
	SecretCommitted = "secret_committed"
	Test            = "test"
)

// Types lists the alert types rules can select.
var Types = []string{ServerUsageCPU, ServerUsageMemory, ServerUsageDisk, ServerUnreachable, ContainerState, StackState, ImageUpdate, VulnerabilityReport, BackupRun, BackupMaintenance, Identity, TenantQuota, SwarmHealth, ProxmoxHealth, UptimeMonitor, UptimeCertificate, UptimePath, UptimeCore, InstanceHealth, Compliance, IncidentUnrouted, ObservabilityRule, ObservabilityDatasource, ObservabilityReport, AppReport, SecretBackend, Fail2ban, CrowdSecDecisionSpike, CrowdSecProtectedBanned, CrowdSecLAPIUnreachable, CrowdSecBouncerStale, CrowdSecMachineStale, CrowdSecHubUpdates, CrowdSecDown, FirewallExposure, FirewallDrift, ChangeFreeze, CostBudget, CloudProvisioning, AIUsage, RunBlocked, NotifySource, Database, SecurityDetection, SecurityCaseOverdue, SecuritySecretLeak, SecurityReport, FirewallThreatMatch, FirewallIDS, FirewallResponse, RecoveryRPOBreach, RecoveryUntested, ReadinessShortfall, ReadinessSlipped, RemoteBreakGlass, RecoveryDrillFailed, AIModelServerDown, AIModelGPUMemory, IacDrift, SecretExpiring, SecretStale, SecretUnused, SecretRotation, SecretBreakGlass, SecretCommitted, ProxmoxGuestStopped, ProxmoxBackup, ProxmoxUpdates, ProxmoxDisk, ProxmoxCertificate, ProxmoxTemplate, ProxmoxCapacity, ProxmoxSnapshots, ProxmoxDrift, NetworkPath, CrowdSecBackupFailed, CrowdSecHeldUpdates, NetworkPathPrivateExposed, NetworkPathPublicNotProxy, NetworkPathPublicNoRoute, NetworkPathDockerBypass, NetworkPathClassMismatch, NetworkPathNoOutbound, NetworkPathProxyTarget, NetworkPathMeshNoRules, NetworkPathMeshUnused, NetworkPathEgressMismatch, NetworkPathMeshRefused, NetworkQuality, DeliveryReport, AnalyticsReport, Advertising, AdvertisingReport, ApplicationError, UpdateProposal}

// serverUsage was one type for CPU, memory and disk usage together.
const serverUsage = "server_usage"

// UsageTypes are the usage alerts' types.
var UsageTypes = []string{ServerUsageCPU, ServerUsageMemory, ServerUsageDisk}

// CurrentTypes replaces server_usage, the earlier single type of the usage
// alerts, with the three it became, so scripts and exports that still name it
// keep selecting all three. prefix comes before each type ("alert." for event
// types). Other lists come back as they are.
func CurrentTypes(prefix string, list []string) []string {
	if !slices.Contains(list, prefix+serverUsage) {
		return list
	}
	out := make([]string, 0, len(list)+2)
	add := func(t string) {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	for _, t := range list {
		if t != prefix+serverUsage {
			add(t)
			continue
		}
		for _, u := range UsageTypes {
			add(prefix + u)
		}
	}
	return out
}

// splitUsageSchema (version 12) gives the usage alerts a type each. Whatever
// selected them together selects all three.
const splitUsageSchema = `UPDATE alerts SET type='server_usage_'||substring(key from '[^:]+$') WHERE type='server_usage' AND key ~ ':(cpu|memory|disk)$';
UPDATE alerters SET types=array_remove(types,'server_usage')||ARRAY['server_usage_cpu','server_usage_memory','server_usage_disk'] WHERE 'server_usage'=ANY(types);
UPDATE user_notification_settings SET types=array_remove(types,'server_usage')||ARRAY['server_usage_cpu','server_usage_memory','server_usage_disk'] WHERE 'server_usage'=ANY(types);
INSERT INTO module_migrations VALUES('alerts',12);`

// SplitUsageTypes is SQL that replaces server_usage in the "types" list of a
// jsonb column with the three types it became, for the modules that keep alert
// types in their rules. prefix is as in CurrentTypes.
func SplitUsageTypes(table, column, prefix string) string {
	old := prefix + serverUsage
	return `UPDATE ` + table + ` SET ` + column + `=jsonb_set(` + column + `,'{types}',(SELECT jsonb_agg(u.v ORDER BY t.o,u.p) FROM jsonb_array_elements_text(` + column + `->'types') WITH ORDINALITY t(x,o),
 LATERAL unnest(CASE WHEN t.x='` + old + `' THEN ARRAY['` + old + `_cpu','` + old + `_memory','` + old + `_disk'] ELSE ARRAY[t.x] END) WITH ORDINALITY u(v,p))) WHERE ` + column + `->'types' @> '["` + old + `"]';
`
}

// KnownType says whether rules can select a type: Core's own, or one an
// installed plugin raises (plugin:<plugin>:<type>).
func KnownType(t string) bool {
	return slices.Contains(Types, t) || pluginType.MatchString(t)
}

var pluginType = regexp.MustCompile(`^plugin:[a-z0-9.-]{3,64}:[A-Za-z][A-Za-z0-9_]{0,63}$`)

// builtinKinds are the destinations with their own fields and form; other
// kinds register through RegisterKind (kinds.go).
var builtinKinds = []string{"slack", "discord", "telegram", "ntfy", "gotify", "apprise", "email", "webhook"}

var levels = map[string]int{"info": 1, "warning": 2, "critical": 3}

// Event raises or reports an alert.
type Event struct {
	// Key identifies the condition; one alert per key is open at a time.
	Key           string
	Type          string
	Level         string
	EnvironmentID string
	// ResourceKind is environment, stack or container; ResourceID is the
	// environment or stack ID, or <environment ID>/<name> for containers.
	ResourceKind string
	ResourceID   string
	ResourceName string
	Title        string
	Message      string
	// Details are named facts for notifications, such as the policy,
	// execution, repository and error.
	Details map[string]string
	// Route, when set, names the Alerters that deliver this alert instead
	// of their rules (an uptime monitor's chosen Alerters); each still
	// applies its minimum level and send-resolved setting.
	Route []string
	// Must marks a notice nobody's settings may silence, about how this
	// installation is administered: every administrator's notifications get
	// it whatever they chose, the Alerters in Route whatever their minimum
	// level, and other Alerters by their rules as usual.
	Must bool
	// Tags are the tag IDs of the monitor an uptime alert is about, for
	// allowlists and blocklists of monitor tags.
	Tags []string
	// Attachments are files sent with the notification by Alerters that
	// carry attachments (email); others send the details' links instead.
	// Only Notify stores them.
	Attachments []Attachment
}

// Alert is a stored alert.
type Alert struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Level string `json:"level"`
	// Workspace is the id of the workspace the alert belongs to, such as
	// infrastructure: the one with the page its type is about. Lists set it;
	// a Channel's payload has none.
	Workspace     string `json:"workspace,omitempty"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	ResourceKind  string `json:"resourceKind"`
	ResourceID    string `json:"resourceId"`
	ResourceName  string `json:"resourceName"`
	Title         string `json:"title"`
	Message       string `json:"message"`
	// Details are named facts, such as the policy, execution, repository
	// and error of a backup.
	Details    map[string]string `json:"details"`
	StartedAt  time.Time         `json:"startedAt"`
	ResolvedAt *time.Time        `json:"resolvedAt"`
	Deliveries []Delivery        `json:"deliveries"`
}

// Delivery is one notification of an alert through an Alerter.
type Delivery struct {
	Alerter  string     `json:"alerter"`
	Event    string     `json:"event"`
	State    string     `json:"state"`
	Attempts int        `json:"attempts"`
	Error    string     `json:"error"`
	SentAt   *time.Time `json:"sentAt"`
}

// Ref names a resource in an allowlist or blocklist.
type Ref struct {
	// Kind is environment, stack, container, monitor (an uptime monitor) or
	// monitor-tag (an uptime tag).
	Kind string `json:"kind"`
	// ID is an environment or stack ID, or <environment ID>/<container name>.
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Destination holds where an Alerter delivers. Secret fields (URL for
// webhook-style kinds, Token, Secret, Password, Targets and Headers) are
// write-only: the API returns them empty, listed in Configured, and an empty
// value on update keeps the saved one.
type Destination struct {
	URL     string            `json:"url"`
	Token   string            `json:"token"`
	ChatID  string            `json:"chatId"`
	Secret  string            `json:"secret"`
	Headers map[string]string `json:"headers"`
	Targets string            `json:"targets"`
	// Tag selects the URLs of an Apprise configuration that have it.
	Tag      string   `json:"tag,omitempty"`
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Security string   `json:"security"`
	Username string   `json:"username"`
	Password string   `json:"password"`
	From     string   `json:"from"`
	To       []string `json:"to"`
	// Fields hold a registered kind's settings by key; its secret fields
	// are write-only like the others.
	Fields map[string]string `json:"fields,omitempty"`
}

// Alerter is a notification destination with its rules.
type Alerter struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Kind        string      `json:"kind"`
	Enabled     bool        `json:"enabled"`
	Destination Destination `json:"destination"`
	Configured  []string    `json:"configured"`
	// Types selects alert types; empty means all.
	Types        []string `json:"types"`
	MinLevel     string   `json:"minLevel"`
	Allow        []Ref    `json:"allow"`
	Block        []Ref    `json:"block"`
	SendResolved bool     `json:"sendResolved"`
	// UptimeDefault ticks this Alerter on new uptime monitors.
	UptimeDefault bool `json:"uptimeDefault"`
	// AIDigests lets people who are not administrators send their AI ops
	// digests through this Alerter. Off by default.
	AIDigests bool `json:"aiDigests"`
	// TechnicalDetails puts error texts, addresses, vantage points and
	// links into uptime messages; without them the messages are plain
	// enough for customers. Left out, chat channels go without.
	TechnicalDetails *bool      `json:"technicalDetails"`
	Version          int        `json:"version"`
	LastSent         *time.Time `json:"lastSent"`
	LastError        string     `json:"lastError"`
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Client sends HTTP notifications; Now and SMTP are replaced in tests.
	Client *http.Client
	Now    func() time.Time
	// Telegram is the Bot API address (https://api.telegram.org).
	Telegram string
	// Base is the public address of the web app, for the link back to
	// Alerts in each notification; nil or empty sends none.
	Base func(ctx context.Context) string
	// Watch reads environments, containers and stacks for the poller.
	Watch   Sources
	wake    chan struct{}
	mu      sync.Mutex
	polling sync.Mutex
	seen    map[string]string
	// started is when this process began watching; agents that have not
	// reconnected since a restart get a full window from then.
	started time.Time
	fails   map[string]int
	// OnChange is told about each alert that opens ("open"), rises to a
	// higher level ("escalate") or resolves ("resolve"), inside the
	// transaction that writes it. Incidents queues its signals here.
	OnChange func(ctx context.Context, tx pgx.Tx, id int64, event string) error
	// SendContact sends a Notifications delivery to a subscriber's contact
	// method (package incidents owns them). Its error never holds the
	// destination.
	SendContact func(ctx context.Context, contactMethodID string, n Notification) error
	// Prefs, when set (Notifications), decides whose inbox an alert
	// reaches and keeps the old inbox settings, which become each person's
	// default preference.
	Prefs InboxPrefs
	// OnEvent is told about every alert change that the Notifications
	// workspace records as an event, inside the transaction that writes it:
	// "open", "update" (any level change), "resolve", or "event" (a one-time
	// event from Notify). It is separate from OnChange so that incidents and
	// Flow triggers keep exactly the signals they had.
	OnEvent func(ctx context.Context, tx pgx.Tx, id int64, action string) error
	// RunbookLink is the best Runbook for an alert sent through an Alerter
	// (package runbooks): its name and absolute address, or "".
	RunbookLink func(ctx context.Context, alerter, alertType string) (name, url string)
	// TopChanges are the changes shortly before an alert and near what it
	// is about, in words, for its notification (package changes). contact
	// is the contact method it goes to, whose person sees only what they
	// may read, or empty for a Channel. Nil or empty adds nothing.
	TopChanges func(ctx context.Context, contact string, a Alert) []string
	// ChatPost sends a notification to a channel of a ChatOps connection
	// (package chatops).
	ChatPost func(ctx context.Context, channel string, n Notification) error
}

const schema = `CREATE TABLE alerters(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,kind text NOT NULL,enabled boolean NOT NULL DEFAULT true,
 destination text NOT NULL,types text[] NOT NULL DEFAULT '{}',min_level text NOT NULL DEFAULT 'warning' CHECK(min_level IN ('info','warning','critical')),
 allow jsonb NOT NULL DEFAULT '[]',block jsonb NOT NULL DEFAULT '[]',send_resolved boolean NOT NULL DEFAULT true,version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE alerts(id bigserial PRIMARY KEY,key text NOT NULL,type text NOT NULL,level text NOT NULL CHECK(level IN ('info','warning','critical')),
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,resource_kind text NOT NULL DEFAULT '',resource_id text NOT NULL DEFAULT '',
 resource_name text NOT NULL DEFAULT '',title text NOT NULL,message text NOT NULL DEFAULT '',started_at timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz);
CREATE UNIQUE INDEX alerts_open ON alerts(key) WHERE resolved_at IS NULL;
CREATE INDEX alerts_time ON alerts(started_at DESC);
CREATE TABLE alert_deliveries(id bigserial PRIMARY KEY,alert_id bigint NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
 alerter_id uuid NOT NULL REFERENCES alerters(id) ON DELETE CASCADE,event text NOT NULL CHECK(event IN ('open','resolve')),
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','sent','failed')),attempts integer NOT NULL DEFAULT 0,
 next_attempt timestamptz NOT NULL DEFAULT now(),last_error text NOT NULL DEFAULT '',sent_at timestamptz,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX alert_deliveries_due ON alert_deliveries(next_attempt) WHERE state='pending';
CREATE INDEX alert_deliveries_alert ON alert_deliveries(alert_id);`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.alerts.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('alerts',1);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, `ALTER TABLE alerts ADD COLUMN details jsonb NOT NULL DEFAULT '{}';INSERT INTO module_migrations VALUES('alerts',2);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=3)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, inboxSchema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=4)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, deliverySchema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=5)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		// Pangolin moved to the wemanageit.pangolin plugin: its health alerts
		// keep their history under the plugin's type, open ones are resolved
		// (the plugin raises its own once installed), and rules follow.
		if _, err = tx.Exec(ctx, `UPDATE alerts SET resolved_at=now(),message=message||' (Pangolin moved to a plugin; install it from the Marketplace to follow health again.)' WHERE type='pangolin_health' AND resolved_at IS NULL;
UPDATE alerts SET type='plugin:wemanageit.pangolin:health' WHERE type='pangolin_health';
UPDATE alerters SET types=array_replace(types,'pangolin_health','plugin:wemanageit.pangolin:health');
INSERT INTO module_migrations VALUES('alerts',5);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=6)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		// Uptime monitors choose their Alerters; resolutions follow the same
		// route, and tag lists match the monitor's tags.
		if _, err = tx.Exec(ctx, `ALTER TABLE alerts ADD COLUMN route uuid[] NOT NULL DEFAULT '{}',ADD COLUMN tags text[] NOT NULL DEFAULT '{}';
ALTER TABLE alerters ADD COLUMN uptime_default boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('alerts',6);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=7)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, notifySchema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=8)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, contactTargetSchema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=9)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, inboxContextSchema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=10)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		// An administrator marks the Alerters people may send their AI ops
		// digests through (docs/AI-ASSISTANT.md, Ops Digests).
		if _, err = tx.Exec(ctx, `ALTER TABLE alerters ADD COLUMN ai_digests boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('alerts',10);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=11)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		// NULL: nobody chose, so the kind decides (detailed).
		if _, err = tx.Exec(ctx, `ALTER TABLE alerters ADD COLUMN technical_details boolean;
INSERT INTO module_migrations VALUES('alerts',11);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='alerts' AND version=12)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, splitUsageSchema); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, attachmentSchema); err != nil {
		return nil, err
	}
	if err = resealDestinations(ctx, tx, vault); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, wake: make(chan struct{}, 1), seen: map[string]string{}, fails: map[string]int{}, started: time.Now()}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/alerts", m.list)
	mux.HandleFunc("GET /api/alerts/triage", m.triage)
	mux.HandleFunc("GET /api/alert-deliveries", m.listDeliveries)
	mux.HandleFunc("POST /api/alert-deliveries/{id}/retry", m.retryDelivery)
	mux.HandleFunc("GET /api/notifications", m.listInbox)
	mux.HandleFunc("POST /api/notifications/{id}/read", m.readOne)
	mux.HandleFunc("POST /api/notifications/read", m.readAll)
	mux.HandleFunc("POST /api/notifications/{id}/unread", m.inboxAction("unread"))
	mux.HandleFunc("POST /api/notifications/{id}/archive", m.inboxAction("archive"))
	mux.HandleFunc("POST /api/notifications/{id}/unarchive", m.inboxAction("unarchive"))
	mux.HandleFunc("POST /api/notifications/{id}/snooze", m.inboxAction("snooze"))
	mux.HandleFunc("GET /api/notifications/settings", m.getInboxSettings)
	mux.HandleFunc("PUT /api/notifications/settings", m.saveInboxSettings)
	mux.HandleFunc("POST /api/alerts/send", m.sendFlow)
	mux.HandleFunc("POST /api/alerts/{id}/resolve", m.resolve)
	mux.HandleFunc("GET /api/alerters", m.listAlerters)
	mux.HandleFunc("GET /api/alerters/kinds", m.kinds)
	mux.HandleFunc("POST /api/alerters", m.save)
	mux.HandleFunc("PUT /api/alerters/{id}", m.save)
	mux.HandleFunc("DELETE /api/alerters/{id}", m.remove)
	mux.HandleFunc("POST /api/alerters/{id}/test", m.test)
}

// Run delivers notifications as they are queued and retries failed ones,
// and watches servers, containers and stacks every interval.
func (m *Module) Run(ctx context.Context, interval time.Duration) {
	deliver := time.NewTicker(5 * time.Second)
	defer deliver.Stop()
	watch := time.NewTicker(interval)
	defer watch.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	go m.Poll(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-deliver.C:
		case <-watch.C:
			go m.Poll(ctx)
			continue
		case <-prune.C:
			_, _ = m.DB.Exec(ctx, `DELETE FROM alerts WHERE resolved_at < now() - interval '90 days'`)
			continue
		}
		if err := m.Deliver(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Alerts: delivering notifications failed", "error", err)
		}
	}
}

func (m *Module) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// matches reports whether an Alerter's rules select an alert.
func (a Alerter) matches(e Event) bool {
	if e.Must && a.Enabled && slices.Contains(e.Route, a.ID) {
		return true
	}
	if len(e.Route) > 0 && !e.Must {
		// A scheduled report goes to the Alerters it names whatever their
		// minimum level: it is info, and choosing them was the point.
		return a.Enabled && slices.Contains(e.Route, a.ID) && (levels[e.Level] >= levels[a.MinLevel] || e.Type == ObservabilityReport || e.Type == AppReport)
	}
	if !a.Enabled || (len(a.Types) > 0 && !slices.Contains(a.Types, e.Type)) || levels[e.Level] < levels[a.MinLevel] {
		return false
	}
	refs := []Ref{}
	if e.EnvironmentID != "" {
		refs = append(refs, Ref{Kind: "environment", ID: e.EnvironmentID})
	}
	if e.ResourceKind == "stack" || e.ResourceKind == "container" || e.ResourceKind == "monitor" {
		refs = append(refs, Ref{Kind: e.ResourceKind, ID: e.ResourceID})
	}
	for _, t := range e.Tags {
		refs = append(refs, Ref{Kind: "monitor-tag", ID: t})
	}
	listed := func(list []Ref) bool {
		for _, l := range list {
			for _, r := range refs {
				if l.Kind == r.Kind && strings.EqualFold(l.ID, r.ID) {
					return true
				}
			}
		}
		return false
	}
	return (len(a.Allow) == 0 || listed(a.Allow)) && !listed(a.Block)
}

// queue adds deliveries of an alert event for every Alerter whose rules
// select it.
func (m *Module) queue(ctx context.Context, tx pgx.Tx, id int64, e Event, event string) error {
	list, err := m.alerters(ctx, tx, false)
	if err != nil {
		return err
	}
	for _, a := range list {
		if !a.matches(e) || (event == "resolve" && !a.SendResolved) {
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO alert_deliveries(alert_id,alerter_id,event) VALUES($1,$2,$3)`, id, a.ID, event); err != nil {
			return err
		}
	}
	return m.inbox(ctx, tx, id, e, event)
}

func valid(e Event) error {
	if e.Key == "" || len(e.Key) > 512 || levels[e.Level] == 0 || e.Title == "" || (e.Type != Test && !KnownType(e.Type)) {
		return fmt.Errorf("invalid alert %+v", e)
	}
	return nil
}

func details(e Event) map[string]string {
	if e.Details == nil {
		return map[string]string{}
	}
	return e.Details
}

// list is a never-nil slice for array columns.
func list(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// OpenKeys lists the keys of open alerts that start with prefix.
func (m *Module) OpenKeys(ctx context.Context, prefix string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT key FROM alerts WHERE resolved_at IS NULL AND starts_with(key,$1)`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err = rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// Raise opens an alert for a condition, or changes the level of the open
// one. A new alert, or a higher level, is delivered.
func (m *Module) Raise(ctx context.Context, e Event) error {
	ctx = asPlatform(ctx)
	if err := valid(e); err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.alerts:' || $1))`, e.Key); err != nil {
		return err
	}
	var id int64
	var current string
	err = tx.QueryRow(ctx, `SELECT id,level FROM alerts WHERE key=$1 AND resolved_at IS NULL`, e.Key).Scan(&id, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = tx.QueryRow(ctx, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title,message,started_at,details,route,tags) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::uuid[],$13) RETURNING id`,
			e.Key, e.Type, e.Level, nullable(e.EnvironmentID), e.ResourceKind, e.ResourceID, e.ResourceName, e.Title, e.Message, m.now(), details(e), list(e.Route), list(e.Tags)).Scan(&id)
		if err == nil {
			err = m.queue(ctx, tx, id, e, "open")
		}
		if err == nil && m.OnChange != nil {
			err = m.OnChange(ctx, tx, id, "open")
		}
		if err == nil {
			err = m.event(ctx, tx, id, "open")
		}
	case err != nil:
	case current != e.Level:
		_, err = tx.Exec(ctx, `UPDATE alerts SET level=$2,title=$3,message=$4,details=$5,route=$6::uuid[],tags=$7 WHERE id=$1`, id, e.Level, e.Title, e.Message, details(e), list(e.Route), list(e.Tags))
		if err == nil && levels[e.Level] > levels[current] {
			err = m.queue(ctx, tx, id, e, "open")
		}
		if err == nil && m.OnChange != nil {
			err = m.OnChange(ctx, tx, id, "escalate")
		}
		if err == nil {
			err = m.event(ctx, tx, id, "update")
		}
	default:
		return nil
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err == nil {
		m.signal()
	}
	return err
}

// Resolve closes the open alert for a condition, if there is one.
func (m *Module) Resolve(ctx context.Context, key, message string) error {
	ctx = asPlatform(ctx)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var e Event
	var id int64
	var env *string
	err = tx.QueryRow(ctx, `UPDATE alerts SET resolved_at=$2,message=CASE WHEN $3<>'' THEN $3 ELSE message END WHERE key=$1 AND resolved_at IS NULL
 RETURNING id,type,level,environment_id::text,resource_kind,resource_id,resource_name,title,route::text[],tags`, key, m.now(), message).Scan(&id, &e.Type, &e.Level, &env, &e.ResourceKind, &e.ResourceID, &e.ResourceName, &e.Title, &e.Route, &e.Tags)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if env != nil {
		e.EnvironmentID = *env
	}
	if err = m.queue(ctx, tx, id, e, "resolve"); err != nil {
		return err
	}
	if m.OnChange != nil {
		if err = m.OnChange(ctx, tx, id, "resolve"); err != nil {
			return err
		}
	}
	if err = m.event(ctx, tx, id, "resolve"); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err == nil {
		m.signal()
	}
	return err
}

// Notify records a one-time event, such as a newly found image update, as
// an alert that is already resolved, and delivers it.
func (m *Module) Notify(ctx context.Context, e Event) error {
	ctx = asPlatform(ctx)
	if err := valid(e); err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id int64
	at := m.now()
	if err = tx.QueryRow(ctx, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title,message,started_at,resolved_at,details,route,tags) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10,$11,$12::uuid[],$13) RETURNING id`,
		e.Key, e.Type, e.Level, nullable(e.EnvironmentID), e.ResourceKind, e.ResourceID, e.ResourceName, e.Title, e.Message, at, details(e), list(e.Route), list(e.Tags)).Scan(&id); err != nil {
		return err
	}
	if err = storeAttachments(ctx, tx, id, e.Attachments); err != nil {
		return err
	}
	if err = m.queue(ctx, tx, id, e, "open"); err != nil {
		return err
	}
	if err = m.event(ctx, tx, id, "event"); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err == nil {
		m.signal()
	}
	return err
}

type originKey struct{}

// asPlatform is ctx writing as the platform tenant, as audit.start does:
// alerts, their deliveries and their inbox rows are the platform's records
// whoever raised them, so a notice raised by a route inside a tenant is
// never stamped with that tenant by the tenant_id column default. The
// tenant it was raised in is kept for the inbox (tenantInbox).
func asPlatform(ctx context.Context) context.Context {
	if _, ok := ctx.Value(originKey{}).(tenant.ID); ok {
		return ctx
	}
	origin := tenant.Of(ctx)
	return context.WithValue(tenant.With(ctx, tenant.Platform), originKey{}, origin)
}

// Origin is the tenant an alert change was raised in, for OnChange
// hooks that act inside that tenant only.
func Origin(ctx context.Context) tenant.ID { return originOf(ctx) }

// Reachable says whether reach allows an alert, as the alert list scopes
// it: the Server it names and the stack, swarm or monitor it is about,
// and for an administrator only the kinds only administrators see
// (AdminOnlyKinds).
func Reachable(reach platform.Reach, admin bool, environmentID, resourceKind, resourceID string) bool {
	list := scoped([]Alert{{EnvironmentID: environmentID, ResourceKind: resourceKind, ResourceID: resourceID}}, reach, admin)
	return len(list) == 1
}

// originOf is the tenant a notice was raised in.
func originOf(ctx context.Context) tenant.ID {
	if id, ok := ctx.Value(originKey{}).(tenant.ID); ok {
		return id
	}
	return tenant.Of(ctx)
}

// event tells OnEvent about a change, if it is set.
func (m *Module) event(ctx context.Context, tx pgx.Tx, id int64, action string) error {
	if m.OnEvent == nil {
		return nil
	}
	return m.OnEvent(ctx, tx, id, action)
}

// ---- API -------------------------------------------------------------------

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "all"
	}
	if state != "all" && state != "open" {
		platform.Error(w, 400, "state must be open or all")
		return
	}
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			platform.Error(w, 400, "limit must be from 1 to 1000")
			return
		}
		limit = n
	}
	rows, err := m.DB.Query(r.Context(), alertSelect+`WHERE ($1='all' OR a.resolved_at IS NULL) AND `+personal(`$2`, `$3`)+`
 ORDER BY (a.resolved_at IS NULL) DESC,a.started_at DESC,a.id DESC LIMIT $4`, state, platform.CurrentUser(r).Role == "admin", platform.CurrentUser(r).ID, limit)
	if err != nil {
		platform.Error(w, 500, "Could not load alerts")
		return
	}
	out, err := pgx.CollectRows(rows, scanAlert)
	if err != nil {
		platform.Error(w, 500, "Could not read alerts")
		return
	}
	// Alerts from sections the person does not see are left out, except
	// critical ones, unless they ask for them (include=hidden).
	if r.URL.Query().Get("include") != "hidden" {
		if e, err := sections.ForUser(r.Context(), m.DB, platform.CurrentUser(r).ID); err == nil {
			kept := out[:0]
			for _, a := range out {
				if !e.Silenced("alert."+a.Type, a.Level) {
					kept = append(kept, a)
				}
			}
			out = kept
		}
	}
	platform.JSON(w, 200, scoped(out, platform.Reaching(r, "read"), platform.CurrentUser(r).Role == "admin"))
}

// permissionKinds maps alert resource kinds to permission kinds.
var permissionKinds = map[string]string{"environment": "server", "stack": "stack", "swarm": "swarm", "monitor": "uptime-monitor"}

// AdminOnlyKinds are resource kinds of alerts about no Server that only
// administrators see: Proxmox clusters and backup servers, and Network
// Paths findings without a Server (a guest with no outbound path), and
// readiness, whose alerts name a service of the inventory.
var AdminOnlyKinds = map[string]bool{"proxmox": true, "proxmox-backup-server": true, "network-path": true, "readiness": true}

// scoped keeps the alerts about resources reach allows: the server an
// alert names, and the stack, swarm or monitor it is about. Alerts about
// no resource (Core itself) stay; those of AdminOnlyKinds stay only for
// administrators.
func scoped(list []Alert, reach platform.Reach, admin bool) []Alert {
	if !admin {
		kept := []Alert{}
		for _, a := range list {
			if !AdminOnlyKinds[a.ResourceKind] {
				kept = append(kept, a)
			}
		}
		list = kept
	}
	if platform.Everything(reach) {
		return list
	}
	out := []Alert{}
	for _, a := range list {
		if a.EnvironmentID != "" && !reach("server", a.EnvironmentID) {
			continue
		}
		if kind, ok := permissionKinds[a.ResourceKind]; ok && a.ResourceID != "" && !reach(kind, a.ResourceID) {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (m *Module) resolve(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		platform.Error(w, 400, "Invalid alert")
		return
	}
	var key string
	if err = m.DB.QueryRow(r.Context(), `SELECT key FROM alerts WHERE id=$1 AND resolved_at IS NULL`, id).Scan(&key); err != nil {
		platform.Error(w, 404, "No open alert with that ID")
		return
	}
	if err = m.Resolve(r.Context(), key, "Resolved by "+platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not resolve the alert")
		return
	}
	// A condition that persists opens a new alert at the next check.
	m.mu.Lock()
	delete(m.seen, key)
	m.mu.Unlock()
	platform.Audit(m.DB, r, "alert.resolve", key, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

const alerterColumns = `a.id,a.name,a.kind,a.enabled,a.destination,a.types,a.min_level,a.allow,a.block,a.send_resolved,a.uptime_default,a.ai_digests,a.technical_details,a.version,
 (SELECT max(sent_at) FROM alert_deliveries d WHERE d.alerter_id=a.id),
 COALESCE((SELECT last_error FROM alert_deliveries d WHERE d.alerter_id=a.id AND d.last_error<>'' ORDER BY d.id DESC LIMIT 1),'')`

type rowQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// alerters loads Alerters with their destinations.
func (m *Module) alerters(ctx context.Context, q rowQuerier, includeDisabled bool) ([]Alerter, error) {
	rows, err := q.Query(ctx, `SELECT `+alerterColumns+` FROM alerters a WHERE $1 OR a.enabled ORDER BY a.name`, includeDisabled)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Alerter, error) {
		var a Alerter
		var sealed string
		var allow, block []byte
		err := row.Scan(&a.ID, &a.Name, &a.Kind, &a.Enabled, &sealed, &a.Types, &a.MinLevel, &allow, &block, &a.SendResolved, &a.UptimeDefault, &a.AIDigests, &a.TechnicalDetails, &a.Version, &a.LastSent, &a.LastError)
		if err != nil {
			return a, err
		}
		_ = json.Unmarshal(allow, &a.Allow)
		_ = json.Unmarshal(block, &a.Block)
		a.Destination.URL = sealed
		return a, nil
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		sealed := list[i].Destination.URL
		list[i].Destination = Destination{}
		raw, _, err := OpenDestination(m.Vault, list[i].ID, sealed)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &list[i].Destination)
		}
		if err != nil {
			return nil, fmt.Errorf("Alerter %s: cannot read its destination", list[i].Name)
		}
		on := detailed(list[i])
		list[i].TechnicalDetails = &on
	}
	return list, nil
}

// secrets lists the write-only destination fields of a kind.
func secrets(kind string) []string {
	switch kind {
	case "slack", "discord", "apprise":
		return []string{"url", "targets"}
	case "webhook":
		return []string{"url", "secret", "headers"}
	case "telegram":
		return []string{"token"}
	case "ntfy", "gotify":
		return []string{"token", "password"}
	case "email":
		return []string{"password"}
	}
	return kindSecrets(kind)
}

func field(d *Destination, name string) (get func() bool, clear func(), keep func(old Destination)) {
	if key, ok := strings.CutPrefix(name, "fields."); ok {
		return func() bool { return d.Fields[key] != "" }, func() { delete(d.Fields, key) }, func(o Destination) {
			if o.Fields[key] == "" {
				return
			}
			if d.Fields == nil {
				d.Fields = map[string]string{}
			}
			d.Fields[key] = o.Fields[key]
		}
	}
	switch name {
	case "url":
		return func() bool { return d.URL != "" }, func() { d.URL = "" }, func(o Destination) { d.URL = o.URL }
	case "targets":
		return func() bool { return d.Targets != "" }, func() { d.Targets = "" }, func(o Destination) { d.Targets = o.Targets }
	case "secret":
		return func() bool { return d.Secret != "" }, func() { d.Secret = "" }, func(o Destination) { d.Secret = o.Secret }
	case "headers":
		return func() bool { return len(d.Headers) > 0 }, func() { d.Headers = nil }, func(o Destination) { d.Headers = o.Headers }
	case "token":
		return func() bool { return d.Token != "" }, func() { d.Token = "" }, func(o Destination) { d.Token = o.Token }
	case "password":
		return func() bool { return d.Password != "" }, func() { d.Password = "" }, func(o Destination) { d.Password = o.Password }
	}
	return func() bool { return false }, func() {}, func(Destination) {}
}

// hostField names registered-kind settings that pick where a notification
// goes even when they are not URLs (a host, a region, an instance).
var hostField = regexp.MustCompile(`(?i)host|server|domain|endpoint|region|instance|site|url|tenant|subdomain`)

// destinationChanged reports whether an update sends to another host than
// old: the address (the saved one when a write-only address is left
// empty), the SMTP host, or a registered kind's URL and host settings.
func destinationChanged(kind string, old, in Destination) bool {
	if k := kindOf(kind); k != nil {
		for _, f := range k.Fields {
			if f.Type == "secret" {
				continue
			}
			o, n := old.Fields[f.Key], in.Fields[f.Key]
			switch {
			case f.Type == "url" && o != "" && n != "":
				if !platform.SameHost(o, n) {
					return true
				}
			case f.Type == "url" || hostField.MatchString(f.Key):
				if !strings.EqualFold(strings.TrimSpace(o), strings.TrimSpace(n)) {
					return true
				}
			}
		}
		return false
	}
	if kind == "email" {
		return !strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(old.Host), "."), strings.TrimSuffix(strings.TrimSpace(in.Host), "."))
	}
	address := in.URL
	if address == "" && slices.Contains(secrets(kind), "url") {
		address = old.URL
	}
	return !platform.SameHost(old.URL, address)
}

// keptAcrossHosts lists the saved secrets an update would keep (left
// empty) although it sends to another host: they must be entered again.
func keptAcrossHosts(kind string, old, in Destination) []string {
	if !destinationChanged(kind, old, in) {
		return nil
	}
	var kept []string
	for _, name := range secrets(kind) {
		set, _, _ := field(&in, name)
		saved, _, _ := field(&old, name)
		if !set() && saved() {
			kept = append(kept, strings.TrimPrefix(name, "fields."))
		}
	}
	return kept
}

// redact clears secret fields and lists the ones that are set.
func redact(a Alerter) Alerter {
	a.Configured = []string{}
	for _, name := range secrets(a.Kind) {
		set, clear, _ := field(&a.Destination, name)
		if set() {
			a.Configured = append(a.Configured, name)
		}
		clear()
	}
	return a
}

func (m *Module) listAlerters(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.alerters(r.Context(), m.DB, true)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	for i := range list {
		list[i] = redact(list[i])
	}
	platform.JSON(w, 200, list)
}

var (
	headerName  = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	chatPattern = regexp.MustCompile(`^(-?\d{1,20}|@[A-Za-z0-9_]{5,64})$`)
)

func checkURL(raw, what string, required bool) error {
	if raw == "" && !required {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2048 {
		return fmt.Errorf("%s must be an http or https URL", what)
	}
	return nil
}

// validate checks an Alerter after secret fields kept their saved values.
func validate(a Alerter) error {
	if strings.TrimSpace(a.Name) == "" || len(a.Name) > 80 {
		return errors.New("Use a name up to 80 characters")
	}
	if !knownKind(a.Kind) {
		return errors.New("Choose a supported destination")
	}
	if levels[a.MinLevel] == 0 {
		return errors.New("The minimum level must be info, warning or critical")
	}
	for _, t := range a.Types {
		if !KnownType(t) {
			return fmt.Errorf("Unknown alert type %q", t)
		}
	}
	if len(a.Allow)+len(a.Block) > 200 {
		return errors.New("Use at most 200 listed resources")
	}
	for _, ref := range append(append([]Ref{}, a.Allow...), a.Block...) {
		if !slices.Contains([]string{"environment", "stack", "container", "monitor", "monitor-tag"}, ref.Kind) || ref.ID == "" || len(ref.ID) > 300 || len(ref.Name) > 300 {
			return errors.New("List environments, stacks, containers, uptime monitors or monitor tags")
		}
	}
	d := a.Destination
	if k := kindOf(a.Kind); k != nil {
		if d.Fields == nil {
			d.Fields = map[string]string{}
		}
		return validateFields(k, d.Fields)
	}
	if len(d.Fields) > 0 {
		return errors.New("This destination takes no extra settings")
	}
	switch a.Kind {
	case "slack", "discord", "apprise", "webhook", "ntfy", "gotify":
		if err := checkURL(d.URL, "The address", true); err != nil {
			return err
		}
		if a.Kind == "apprise" {
			if err := checkApprise(d); err != nil {
				return err
			}
		}
	case "telegram":
		if d.Token == "" || !chatPattern.MatchString(d.ChatID) {
			return errors.New("Telegram needs a bot token and a chat ID (a number or @channel)")
		}
		if err := checkURL(d.URL, "The Bot API address", false); err != nil {
			return err
		}
	case "email":
		if d.Host == "" || strings.ContainsAny(d.Host, " /:") || d.Port < 1 || d.Port > 65535 {
			return errors.New("Email needs an SMTP host and port")
		}
		if d.Security != "starttls" && d.Security != "tls" && d.Security != "none" {
			return errors.New("SMTP security must be starttls, tls or none")
		}
		if _, err := mail.ParseAddress(d.From); err != nil {
			return errors.New("Enter a sender address")
		}
		if len(d.To) == 0 || len(d.To) > 20 {
			return errors.New("Enter 1–20 recipient addresses")
		}
		for _, to := range d.To {
			if _, err := mail.ParseAddress(to); err != nil {
				return fmt.Errorf("%q is not an email address", to)
			}
		}
		if d.Password != "" && d.Username == "" {
			return errors.New("Enter the SMTP user name for the password")
		}
	}
	if d.Tag != "" && a.Kind != "apprise" {
		return errors.New("Only Apprise destinations take a tag")
	}
	for k, v := range d.Headers {
		if !headerName.MatchString(k) || strings.ContainsAny(v, "\r\n") || len(v) > 4096 {
			return errors.New("Header names use letters, digits and hyphens; values are single lines")
		}
	}
	if len(d.Headers) > 20 || len(d.Token)+len(d.Secret)+len(d.Password)+len(d.Targets)+len(d.ChatID)+len(d.Username)+len(d.Tag) > 16384 {
		return errors.New("The destination is too large")
	}
	return nil
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Alerter
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	in.Name = strings.TrimSpace(in.Name)
	if in.Types == nil {
		in.Types = []string{}
	}
	if in.Allow == nil {
		in.Allow = []Ref{}
	}
	if in.Block == nil {
		in.Block = []Ref{}
	}
	if in.MinLevel == "" {
		in.MinLevel = "warning"
	}
	if id != "" {
		var sealed, kind string
		if err := m.DB.QueryRow(r.Context(), `SELECT destination,kind FROM alerters WHERE id=$1`, id).Scan(&sealed, &kind); err != nil {
			platform.Error(w, 404, "Alerter not found")
			return
		}
		var old Destination
		if raw, _, err := OpenDestination(m.Vault, id, sealed); err == nil {
			_ = json.Unmarshal([]byte(raw), &old)
		}
		if kind == in.Kind {
			// Saved secrets go only where they were entered for: a new
			// destination host needs them entered again.
			if kept := keptAcrossHosts(in.Kind, old, in.Destination); len(kept) > 0 {
				platform.Error(w, 400, "The destination's address changed, so its saved secrets are not sent there: re-enter "+strings.Join(kept, ", ")+", or keep the old address")
				return
			}
			for _, name := range secrets(in.Kind) {
				set, _, keep := field(&in.Destination, name)
				if !set() {
					keep(old)
				}
			}
		}
	}
	in.Types = CurrentTypes("", in.Types)
	if err := validate(in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	dest, _ := json.Marshal(in.Destination)
	allow, _ := json.Marshal(in.Allow)
	block, _ := json.Marshal(in.Block)
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO alerters(id,name,kind,enabled,destination,types,min_level,allow,block,send_resolved,uptime_default,ai_digests,technical_details) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			id, in.Name, in.Kind, in.Enabled, m.Vault.SealFor(DestinationPurpose, id, string(dest)), in.Types, in.MinLevel, allow, block, in.SendResolved, in.UptimeDefault, in.AIDigests, in.TechnicalDetails)
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(r.Context(), `UPDATE alerters SET name=$2,kind=$3,enabled=$4,destination=$5,types=$6,min_level=$7,allow=$8,block=$9,send_resolved=$10,uptime_default=$12,ai_digests=$13,technical_details=COALESCE($14,technical_details),version=version+1 WHERE id=$1 AND version=$11`,
			id, in.Name, in.Kind, in.Enabled, m.Vault.SealFor(DestinationPurpose, id, string(dest)), in.Types, in.MinLevel, allow, block, in.SendResolved, in.Version, in.UptimeDefault, in.AIDigests, in.TechnicalDetails)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This Alerter changed; reload it and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the Alerter; names must be unique")
		return
	}
	platform.Audit(m.DB, r, "alerter.save", id, "success")
	list, err := m.alerters(r.Context(), m.DB, true)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	for _, a := range list {
		if a.ID == id {
			platform.JSON(w, 200, redact(a))
			return
		}
	}
	platform.Error(w, 404, "Alerter not found")
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM alerters WHERE id=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Alerter not found")
		return
	}
	platform.Audit(m.DB, r, "alerter.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// test sends a test notification immediately and reports the result.
func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.alerters(r.Context(), m.DB, true)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	for _, a := range list {
		if a.ID != r.PathValue("id") {
			continue
		}
		n := Notification{Event: "test", Alert: Alert{Type: Test, Level: "info", Title: "Test notification from " + edition.Product(), Message: "Alerter " + a.Name + " is set up. Sent by " + platform.CurrentUser(r).Username + ".", StartedAt: m.now()}, Links: m.links(r.Context())}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := m.send(ctx, a, n); err != nil {
			platform.Audit(m.DB, r, "alerter.test", a.ID, "failed")
			platform.Error(w, 502, "The test notification failed: "+err.Error())
			return
		}
		platform.Audit(m.DB, r, "alerter.test", a.ID, "success")
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	platform.Error(w, 404, "Alerter not found")
}

// NetworkPathType is the alert type of a Network Paths finding kind
// (private_exposed and so on); an unknown kind keeps NetworkPath.
func NetworkPathType(kind string) string {
	t := NetworkPath + "_" + kind
	for _, x := range Types {
		if x == t {
			return t
		}
	}
	return NetworkPath
}
