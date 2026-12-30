// Package firewall is Firewall Management in the Security workspace, phase
// FW1: it reads each agent-managed Server's host firewall through its
// agent (nftables, UFW, iptables, firewalld, Docker's chains, and detects
// Fail2ban and CrowdSec), keeps the normalised engines, policies and rules,
// writes firewall log lines and other sources' events into the security
// event store (sec_events), merges blocked addresses across sources, and
// enriches addresses with an optional GeoIP and ASN database.
//
// Everything here only reads: nothing in this package changes a host's
// firewall. Live views are kept within 5 seconds by reading a Server again
// when a person is looking at it and its last read is older than the
// interval they chose (1 to 5 seconds); other Servers are read in the
// background every minute.
package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwdevice"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

const schema = `
CREATE TABLE fw_hosts(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL, message text NOT NULL DEFAULT '', controlling text NOT NULL DEFAULT '',
 engines jsonb NOT NULL DEFAULT '[]', rules jsonb NOT NULL DEFAULT '[]', conflicts jsonb NOT NULL DEFAULT '[]', published jsonb NOT NULL DEFAULT '[]',
 truncated boolean NOT NULL DEFAULT false, digest text NOT NULL DEFAULT '',
 log_cursor text NOT NULL DEFAULT '', log_source text NOT NULL DEFAULT '', dropped_events bigint NOT NULL DEFAULT 0,
 took_ms integer NOT NULL DEFAULT 0, checked_at timestamptz NOT NULL, ok_at timestamptz, changed_at timestamptz);
CREATE TABLE sec_events(
 id bigserial PRIMARY KEY, at timestamptz NOT NULL,
 source text NOT NULL CHECK(source IN ('fail2ban','crowdsec','pangolin','cloudflare','traefik','host_fw','ids')),
 action text NOT NULL, src_ip inet, dst_ip inet, ip_truncated boolean NOT NULL DEFAULT false,
 port integer, proto text NOT NULL DEFAULT '', rule text NOT NULL DEFAULT '',
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 geo text NOT NULL DEFAULT '', asn bigint, as_org text NOT NULL DEFAULT '', confidence smallint,
 weight integer NOT NULL DEFAULT 1, ref text NOT NULL DEFAULT '');
CREATE INDEX sec_events_at ON sec_events(at);
CREATE INDEX sec_events_env_at ON sec_events(environment_id, at DESC);
CREATE INDEX sec_events_src ON sec_events(src_ip);
CREATE INDEX sec_events_untruncated ON sec_events(at) WHERE NOT ip_truncated;
CREATE UNIQUE INDEX sec_events_ref ON sec_events(source, ref) WHERE ref <> '';
CREATE TABLE sec_geoip(
 kind text PRIMARY KEY CHECK(kind IN ('country','asn')), release text NOT NULL, source text NOT NULL, licence text NOT NULL,
 sha256 text NOT NULL, ranges integer NOT NULL, fetched_at timestamptz NOT NULL, data bytea NOT NULL);
INSERT INTO module_migrations VALUES('firewall',1);`

// schemaProxy is FW2: HTTP fields on security events, each Server's
// collection choices, proxy access log counts, and Cloudflare connections
// and zones.
const schemaProxy = `
ALTER TABLE sec_events ADD COLUMN host text NOT NULL DEFAULT '', ADD COLUMN method text NOT NULL DEFAULT '', ADD COLUMN path text NOT NULL DEFAULT '',
 ADD COLUMN status smallint, ADD COLUMN user_agent text NOT NULL DEFAULT '';
CREATE TABLE fw_collect(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 proxy_log boolean NOT NULL DEFAULT true, proxy_path text NOT NULL DEFAULT '',
 traffic boolean NOT NULL DEFAULT false, traffic_seconds integer NOT NULL DEFAULT 15,
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '');
CREATE TABLE fw_proxy_hosts(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL, message text NOT NULL DEFAULT '', source text NOT NULL DEFAULT '', format text NOT NULL DEFAULT '',
 pangolin boolean NOT NULL DEFAULT false, cursor text NOT NULL DEFAULT '', lines bigint NOT NULL DEFAULT 0, unparsed bigint NOT NULL DEFAULT 0,
 dropped bigint NOT NULL DEFAULT 0, checked_at timestamptz NOT NULL, ok_at timestamptz);
CREATE TABLE fw_proxy_minutes(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, minute timestamptz NOT NULL, router text NOT NULL,
 requests integer NOT NULL DEFAULT 0, s2xx integer NOT NULL DEFAULT 0, s3xx integer NOT NULL DEFAULT 0, s4xx integer NOT NULL DEFAULT 0, s5xx integer NOT NULL DEFAULT 0,
 denied integer NOT NULL DEFAULT 0, auth_failed integer NOT NULL DEFAULT 0, rate_limited integer NOT NULL DEFAULT 0,
 bytes bigint NOT NULL DEFAULT 0, duration_ms bigint NOT NULL DEFAULT 0, PRIMARY KEY(environment_id, minute, router));
CREATE INDEX fw_proxy_minutes_minute ON fw_proxy_minutes(minute);
CREATE TABLE fw_proxy_top(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, minute timestamptz NOT NULL,
 kind text NOT NULL CHECK(kind IN ('path','agent','client')), key text NOT NULL, n integer NOT NULL,
 PRIMARY KEY(environment_id, minute, kind, key));
CREATE INDEX fw_proxy_top_minute ON fw_proxy_top(minute);
CREATE TABLE fw_cloudflare(
 id uuid PRIMARY KEY, name text NOT NULL, token text NOT NULL, revision integer NOT NULL DEFAULT 1,
 state text NOT NULL DEFAULT 'unknown', message text NOT NULL DEFAULT '', checked_at timestamptz, ok_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(), created_by text NOT NULL DEFAULT '');
CREATE TABLE fw_cloudflare_zones(
 connection_id uuid NOT NULL REFERENCES fw_cloudflare(id) ON DELETE CASCADE, zone_id text NOT NULL, name text NOT NULL,
 status text NOT NULL DEFAULT '', paused boolean NOT NULL DEFAULT false, plan text NOT NULL DEFAULT '', security_level text NOT NULL DEFAULT '',
 cursor timestamptz, events bigint NOT NULL DEFAULT 0, message text NOT NULL DEFAULT '', checked_at timestamptz,
 PRIMARY KEY(connection_id, zone_id));
INSERT INTO module_migrations VALUES('firewall',2);`

// schemaTraffic is FW3: the netflow event source, each Server's traffic
// sampler state, flow records per minute and per hour, names from DNS
// answers, and the networks each Server has talked to (for new
// destinations).
const schemaTraffic = `
ALTER TABLE sec_events DROP CONSTRAINT IF EXISTS sec_events_source_check;
ALTER TABLE sec_events ADD CONSTRAINT sec_events_source_check CHECK(source IN ('fail2ban','crowdsec','pangolin','cloudflare','traefik','host_fw','ids','netflow'));
ALTER TABLE fw_collect ADD COLUMN traffic_dns boolean NOT NULL DEFAULT false;
CREATE TABLE fw_traffic_hosts(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL, message text NOT NULL DEFAULT '', conntrack text NOT NULL DEFAULT '', accounting boolean NOT NULL DEFAULT false,
 sockets boolean NOT NULL DEFAULT false, dns text NOT NULL DEFAULT '', connections integer NOT NULL DEFAULT 0,
 dropped integer NOT NULL DEFAULT 0, untracked integer NOT NULL DEFAULT 0, truncated boolean NOT NULL DEFAULT false, sampled_at timestamptz,
 took_ms integer NOT NULL DEFAULT 0, cpu_ms integer NOT NULL DEFAULT 0, memory_bytes bigint NOT NULL DEFAULT 0,
 since timestamptz, checked_at timestamptz NOT NULL, ok_at timestamptz);
CREATE TABLE sec_flows(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 direction text NOT NULL CHECK(direction IN ('out','in','local','forward')), proto text NOT NULL, remote inet NOT NULL, port integer NOT NULL DEFAULT 0,
 process text NOT NULL DEFAULT '', container text NOT NULL DEFAULT '', ip_truncated boolean NOT NULL DEFAULT false,
 bytes_in bigint NOT NULL DEFAULT 0, bytes_out bigint NOT NULL DEFAULT 0, packets_in bigint NOT NULL DEFAULT 0, packets_out bigint NOT NULL DEFAULT 0,
 connections integer NOT NULL DEFAULT 0, geo text NOT NULL DEFAULT '', asn bigint, as_org text NOT NULL DEFAULT '',
 PRIMARY KEY(environment_id, at, direction, proto, remote, port, process, container));
CREATE INDEX sec_flows_at ON sec_flows(at);
CREATE INDEX sec_flows_untruncated ON sec_flows(at) WHERE NOT ip_truncated;
CREATE TABLE sec_flows_hourly(LIKE sec_flows INCLUDING DEFAULTS INCLUDING CONSTRAINTS,
 PRIMARY KEY(environment_id, at, direction, proto, remote, port, process, container),
 FOREIGN KEY(environment_id) REFERENCES environments(id) ON DELETE CASCADE);
CREATE INDEX sec_flows_hourly_at ON sec_flows_hourly(at);
CREATE INDEX sec_flows_hourly_untruncated ON sec_flows_hourly(at) WHERE NOT ip_truncated;
CREATE TABLE sec_dns_names(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, address inet NOT NULL, name text NOT NULL,
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, PRIMARY KEY(environment_id, address, name));
CREATE INDEX sec_dns_names_seen ON sec_dns_names(last_seen);
CREATE TABLE fw_flow_destinations(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, network cidr NOT NULL, port integer NOT NULL, proto text NOT NULL,
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, PRIMARY KEY(environment_id, network, port, proto));
CREATE INDEX fw_flow_destinations_seen ON fw_flow_destinations(last_seen);
INSERT INTO module_migrations VALUES('firewall',3);`

// migrations are the module's schema versions, in order.
var migrations = []string{schema, schemaProxy, schemaTraffic, schemaExposure, schemaRules, schemaThreat, schemaResponse, schemaCloudflareWrite, schemaIDS, schemaInvestigate, schemaPaths, schemaPathsReview, schemaPathsLayers, schemaThreatGroups, schemaTrafficViews, schemaCloudflareAudit, schemaLogInputs, schemaRuleGroups, schemaDevices, schemaFollow, schemaIsolation, schemaLoad}

// Sources are the event sources of the security event schema. netflow is
// FW3's traffic sampler (new destinations).
var Sources = []string{"fail2ban", "crowdsec", "pangolin", "cloudflare", "traefik", "host_fw", "ids", "netflow", "proxmox", applianceSource}

// Intervals and limits.
const (
	// LiveMax is the oldest a live view's data may be: 5 seconds.
	LiveMax = 5 * time.Second
	// readTimeout bounds one read of a Server.
	readTimeout = 20 * time.Second
	// parallel is how many Servers one Core reads at once.
	parallel = 16
	// FullIPDays is how long addresses from logs and hits are kept whole;
	// after that they are truncated (owner decision).
	FullIPDays = 30
)

// Module is Firewall Management.
type Module struct {
	DB *pgxpool.Pool
	// paths keeps Network Paths evaluations single-flight.
	paths pathRun
	// Perf, when set, keeps reverse DNS answers for a while
	// (docs/PERFORMANCE.md).
	Perf *perfcache.Layer
	// State reads a Server's firewall through its agent.
	State func(ctx context.Context, agent string, in agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error)
	// WatchState has a Server's agent send its firewall's changes until ctx
	// ends (follow.go).
	WatchState func(ctx context.Context, agent string, in agentprotocol.FirewallWatchRequest, frame func(agentprotocol.FirewallFrame) error) error
	// follows counts the Servers this Core follows; unfollowed holds when an
	// agent could not be.
	follows    atomic.Int32
	unfollowed sync.Map
	// CanRead checks a person's read access to a Server.
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// HasRight checks a feature right (CollectRight).
	HasRight func(ctx context.Context, userID, right string) bool
	// Linked reads the Cases, detections and file changes about an address
	// or a Server, in the caller's scope (nil without security analytics).
	Linked func(ctx context.Context, u platform.User, q LinkedQuery) (Linked, error)
	// ProxyLog reads a Server's proxy access log through its agent.
	ProxyLog func(ctx context.Context, agent string, in agentprotocol.ProxyLogRequest) (agentprotocol.ProxyLog, error)
	// Traffic samples a Server's connections through its agent.
	Traffic func(ctx context.Context, agent string, in agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error)
	// ResolveName looks a DNS name up for the Cloudflare DNS audit (tests
	// replace the system's resolver).
	ResolveName func(ctx context.Context, name string) error
	// Vault seals Cloudflare API tokens.
	Vault *platform.Vault
	// CloudflareAPI is Cloudflare's API base; tests replace it, with
	// Client.
	CloudflareAPI string
	Client        *http.Client
	// Fetch downloads the GeoIP databases; tests replace it.
	Fetch func(ctx context.Context, u string) ([]byte, error)
	// Now is replaced in tests.
	Now func() time.Time

	// FW4, Exposure. Listen reads a Server's listening sockets and
	// interface addresses through its agent; Scan runs an external scan
	// from the vantage Server's agent.
	Listen func(ctx context.Context, agent string, in agentprotocol.ExposureListenRequest) (agentprotocol.ExposureListen, error)
	Scan   func(ctx context.Context, agent string, in agentprotocol.ExposureScanRequest) (agentprotocol.ExposureScanResult, error)
	// Peers are the addresses agents last connected to Core from directly,
	// by agent ID, seen within the window.
	Peers func(ctx context.Context, window time.Duration) (map[string]PeerAddress, error)
	// Containers lists a Server's containers (for Traefik labels).
	Containers func(ctx context.Context, env string) ([]map[string]any, error)
	// Ingress is plugins' (Pangolin's) routes to workloads, keyed
	// "<environment ID>/<container>".
	Ingress func(ctx context.Context) (map[string]IngressRoute, error)
	// GuestEgress lists the Proxmox guests and how they reach out, for
	// Network Paths (paths.go); nil without the Proxmox module.
	GuestEgress func(ctx context.Context) ([]GuestEgress, error)
	// Mesh reads the mesh plugins' peers, routes and groups (plugin API
	// 13), for Network Paths; nil or empty when no mesh is connected.
	Mesh func(ctx context.Context) ([]MeshReport, error)
	// CanExecute checks a person's execute access to a Server.
	CanExecute func(ctx context.Context, userID, kind, id string) bool
	// CanWrite checks a person's write access to a Server. A right opens its
	// routes without the Server's own resource check, so routes that change
	// what happens on a Server ask this (or CanExecute) themselves.
	CanWrite func(ctx context.Context, userID, env string) bool
	// StepUp asks for a recent sign-in, answering the request when there
	// was none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// OpenApproval and CloseApproval hold a scan for Approvals.
	OpenApproval  func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	CloseApproval func(ctx context.Context, kind, run string)
	// ChangeGate asks the Change Calendar whether a change to Servers may
	// go ahead now.
	ChangeGate func(ctx context.Context, u platform.User, kind, label string, servers []string) error
	// Raise and Resolve open and close alerts.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error

	// FW5, rule changes. Apply, Confirm and Rollback reach a Server's agent
	// (which restores the previous rules by itself unless confirmed);
	// AgentApproved says whether an administrator approved the agent.
	Apply         func(ctx context.Context, agent string, in agentprotocol.FirewallApplyRequest) (agentprotocol.FirewallApplyResult, error)
	Confirm       func(ctx context.Context, agent string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error)
	Rollback      func(ctx context.Context, agent string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error)
	AgentApproved func(ctx context.Context, agent string) bool

	// FW6, threat intel. FeedFetch downloads a feed; tests replace it.
	FeedFetch func(ctx context.Context, url string, header http.Header) ([]byte, error)

	// FW6, active response. ActiveUser finds an active person by ID (the
	// rule's owner); NeverBan is the shared Never Ban list; PublicURL is
	// WeManageIt's public address.
	ActiveUser func(ctx context.Context, id string) (platform.User, bool)
	NeverBan   func(ctx context.Context) ([]string, int)
	PublicURL  func(ctx context.Context) string

	// FW7, intrusion detection. IDSRead reads a Server's Suricata and Zeek
	// logs through its agent; IDSApply, IDSConfirm and IDSRollback change
	// WeManageIt's Suricata rule files there (the agent restores them by
	// itself unless confirmed).
	IDSRead     func(ctx context.Context, agent string, in agentprotocol.IDSReadRequest) (agentprotocol.IDSRead, error)
	IDSApply    func(ctx context.Context, agent string, in agentprotocol.IDSApplyRequest) (agentprotocol.IDSApplyResult, error)
	IDSConfirm  func(ctx context.Context, agent string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error)
	IDSRollback func(ctx context.Context, agent string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error)

	// FW8, investigations and reports. Notify records a finished scheduled
	// report as a notification event (routes decide where it goes);
	// LookupAddr resolves an address's reverse DNS names (tests replace
	// it).
	Notify     func(ctx context.Context, n ReportNotice)
	LookupAddr func(ctx context.Context, addr string) ([]string, error)
	rdnsMu     sync.Mutex
	rdnsUsed   map[string][]time.Time
	// huntMu guards the hunts running now, per person and in all.
	huntMu      sync.Mutex
	huntRunning map[string]int
	huntTotal   int

	// HostGroups lists the groups a rule set can be bound to, with the
	// Servers in each now.
	HostGroups func(ctx context.Context) ([]HostGroup, error)
	// RecentLogs reads the newest log lines with all of the labels from
	// Observe, for the preview of a Log Input; nil without Observe.
	RecentLogs func(ctx context.Context, labels map[string]string, limit int) ([]string, error)
	logTap     logTap
	// OpenDevice connects to a firewall device; tests replace it.
	OpenDevice func(c fwdevice.Config) (fwdevice.Device, error)

	mu         sync.Mutex
	blocks     []BlockSource
	events     []EventSource
	reading    sync.Map
	sem        chan struct{}
	budget     map[string]*bucket
	geo        *geoDB
	geoMu      sync.RWMutex
	settings   cachedSettings
	scans      sync.Map // scan ID to its cancel function
	banners    map[string]Banner
	crowdsec   *crowdsecSource
	responseAt time.Time
	cfSyncAt   time.Time
}

type cachedSettings struct {
	mu sync.Mutex
	at time.Time
	s  Settings
}

// New creates the module's tables on first start.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.schema'))`); err != nil {
		return nil, err
	}
	for v, ddl := range migrations {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='firewall' AND version=$1)`, v+1).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			if _, err = tx.Exec(ctx, ddl); err != nil {
				return nil, err
			}
		}
	}
	// sec_geoip is shared reference data and every other table here is
	// tenant-owned (internal/tenancy/registry.go); tenancy.Adopt gives
	// them tenant_id when Core starts.
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, sem: make(chan struct{}, parallel), budget: map[string]*bucket{}}
	m.logTap.queue = make(chan pendingLine, logQueue)
	m.loadGeo(ctx)
	return m, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/firewall", m.overview)
	mux.HandleFunc("GET /api/firewall/blocks", m.listBlocks)
	mux.HandleFunc("GET /api/firewall/events", m.listEvents)
	mux.HandleFunc("GET /api/firewall/engines", m.engines)
	mux.HandleFunc("GET /api/firewall/settings", m.getSettings)
	mux.HandleFunc("PUT /api/firewall/settings", m.saveSettings)
	mux.HandleFunc("POST /api/firewall/geoip/update", m.updateGeo)
	mux.HandleFunc("GET /api/environments/{id}/firewall", m.host)
	mux.HandleFunc("POST /api/environments/{id}/firewall/refresh", m.refresh)
	// FW2: proxies and Cloudflare, read-only.
	mux.HandleFunc("GET /api/firewall/proxy", m.proxyView)
	mux.HandleFunc("GET /api/environments/{id}/firewall/collect", m.getCollect)
	mux.HandleFunc("PUT /api/environments/{id}/firewall/collect", m.saveCollect)
	mux.HandleFunc("GET /api/firewall/cloudflare", m.cloudflareView)
	mux.HandleFunc("GET /api/firewall/cloudflare/connections", m.listCloudflare)
	mux.HandleFunc("POST /api/firewall/cloudflare/connections", m.addCloudflare)
	mux.HandleFunc("PUT /api/firewall/cloudflare/connections/{id}", m.saveCloudflare)
	mux.HandleFunc("DELETE /api/firewall/cloudflare/connections/{id}", m.removeCloudflare)
	mux.HandleFunc("POST /api/firewall/cloudflare/connections/{id}/refresh", m.refreshCloudflare)
	// Log Inputs: firewall appliances' log lines as events.
	mux.HandleFunc("GET /api/firewall/log-inputs", m.listLogInputs)
	mux.HandleFunc("POST /api/firewall/log-inputs", m.addLogInput)
	mux.HandleFunc("POST /api/firewall/log-inputs/preview", m.previewLogs)
	mux.HandleFunc("PUT /api/firewall/log-inputs/{id}", m.saveLogInput)
	mux.HandleFunc("DELETE /api/firewall/log-inputs/{id}", m.removeLogInput)
	// FW3: traffic, read-only.
	mux.HandleFunc("GET /api/firewall/traffic", m.trafficView)
	mux.HandleFunc("GET /api/firewall/traffic/flows", m.trafficFlows)
	// FW4: exposure map, findings and the external scan.
	mux.HandleFunc("GET /api/firewall/exposure", m.exposureView)
	m.registerPaths(mux)
	m.registerDevices(mux)
	mux.HandleFunc("GET /api/firewall/exposure/findings", m.listFindings)
	mux.HandleFunc("PUT /api/firewall/exposure/findings/{id}", m.saveFinding)
	mux.HandleFunc("GET /api/environments/{id}/firewall/expected", m.getExpected)
	mux.HandleFunc("PUT /api/environments/{id}/firewall/expected", m.saveExpected)
	mux.HandleFunc("POST /api/environments/{id}/firewall/exposure/refresh", m.refreshExposure)
	mux.HandleFunc("GET /api/firewall/exposure/scans", m.listScans)
	mux.HandleFunc("POST /api/firewall/exposure/scans/preview", m.previewScan)
	mux.HandleFunc("POST /api/firewall/exposure/scans", m.startScan)
	mux.HandleFunc("GET /api/firewall/exposure/scans/{id}", m.getScan)
	mux.HandleFunc("POST /api/firewall/exposure/scans/{id}/stop", m.stopScan)
	// FW5: rule sets and changes to WeManageIt's own nftables table.
	mux.HandleFunc("GET /api/firewall/rulesets", m.listRuleSets)
	mux.HandleFunc("POST /api/firewall/rulesets", m.createRuleSet)
	mux.HandleFunc("PUT /api/firewall/rulesets/{id}", m.saveRuleSet)
	mux.HandleFunc("POST /api/firewall/rulesets/{id}/archive", m.archiveRuleSet)
	mux.HandleFunc("POST /api/firewall/rulesets/{id}/apply/preview", m.previewBatch)
	mux.HandleFunc("POST /api/firewall/rulesets/{id}/apply", m.requestBatch)
	mux.HandleFunc("GET /api/firewall/rulesets/groups", m.listHostGroups)
	mux.HandleFunc("GET /api/firewall/rulesets/compare", m.compareRules)
	mux.HandleFunc("GET /api/firewall/rule-templates", m.templates)
	mux.HandleFunc("GET /api/environments/{id}/firewall/managed", m.managedView)
	mux.HandleFunc("POST /api/environments/{id}/firewall/changes/preview", m.previewChange)
	mux.HandleFunc("POST /api/environments/{id}/firewall/changes", m.requestChange)
	mux.HandleFunc("POST /api/environments/{id}/firewall/adopt", m.adoptObserved)
	mux.HandleFunc("GET /api/firewall/changes", m.listChanges)
	mux.HandleFunc("GET /api/firewall/changes/{id}", m.getChange)
	mux.HandleFunc("POST /api/firewall/changes/{id}/keep", m.keepChange)
	mux.HandleFunc("POST /api/firewall/changes/{id}/rollback", m.rollbackChange)
	// FW6: threat intel feeds and their matches.
	mux.HandleFunc("GET /api/firewall/threat-intel", m.threatView)
	mux.HandleFunc("GET /api/firewall/threat-intel/lookup", m.lookupAddress)
	mux.HandleFunc("GET /api/firewall/threat-intel/groups", m.threatGroups)
	mux.HandleFunc("POST /api/firewall/threat-intel/feeds", m.createFeed)
	mux.HandleFunc("PUT /api/firewall/threat-intel/feeds/{id}", m.saveFeed)
	mux.HandleFunc("DELETE /api/firewall/threat-intel/feeds/{id}", m.removeFeed)
	mux.HandleFunc("GET /api/firewall/threat-intel/feeds/{id}/entries", m.feedEntries)
	mux.HandleFunc("POST /api/firewall/threat-intel/feeds/{id}/sync", m.syncFeedNow)
	// FW6, active response.
	mux.HandleFunc("GET /api/firewall/response", m.responseView)
	mux.HandleFunc("POST /api/firewall/response/rules", m.createRule)
	mux.HandleFunc("POST /api/firewall/response/rules/preview", m.previewUnsaved)
	mux.HandleFunc("PUT /api/firewall/response/rules/{id}", m.saveRule)
	mux.HandleFunc("POST /api/firewall/response/rules/{id}/preview", m.previewRule)
	mux.HandleFunc("POST /api/firewall/response/rules/{id}/enforce", m.enforceRule)
	mux.HandleFunc("POST /api/firewall/response/rules/{id}/dry-run", m.setMode(false))
	mux.HandleFunc("POST /api/firewall/response/rules/{id}/archive", m.setMode(true))
	mux.HandleFunc("POST /api/firewall/response/{id}/undo", m.undoResponse)
	// FW6, Cloudflare changes.
	mux.HandleFunc("GET /api/firewall/cloudflare/changes", m.cloudflareChanges)
	mux.HandleFunc("PUT /api/firewall/cloudflare/connections/{id}/writes", m.setCloudflareWrites)
	mux.HandleFunc("POST /api/firewall/cloudflare/changes/preview", m.previewCloudflare)
	mux.HandleFunc("POST /api/firewall/cloudflare/changes", m.requestCloudflare)
	// FW7: intrusion detection.
	mux.HandleFunc("GET /api/firewall/ids", m.idsView)
	mux.HandleFunc("GET /api/firewall/ids/alerts", m.idsAlerts)
	mux.HandleFunc("GET /api/firewall/ids/alerts/{id}", m.idsAlert)
	mux.HandleFunc("GET /api/firewall/ids/alerts/{id}/packet", m.idsPacket)
	mux.HandleFunc("GET /api/firewall/ids/records", m.idsRecords)
	mux.HandleFunc("POST /api/environments/{id}/firewall/ids/refresh", m.refreshIDS)
	mux.HandleFunc("GET /api/firewall/ids/rulesets", m.listIDSRuleSets)
	mux.HandleFunc("POST /api/firewall/ids/rulesets", m.createIDSRuleSet)
	mux.HandleFunc("PUT /api/firewall/ids/rulesets/{id}", m.saveIDSRuleSet)
	mux.HandleFunc("POST /api/firewall/ids/rulesets/{id}/archive", m.archiveIDSRuleSet)
	mux.HandleFunc("POST /api/environments/{id}/firewall/ids/changes/preview", m.previewIDSChange)
	mux.HandleFunc("POST /api/environments/{id}/firewall/ids/changes", m.requestIDSChange)
	mux.HandleFunc("GET /api/firewall/ids/changes", m.listIDSChanges)
	mux.HandleFunc("POST /api/firewall/ids/changes/{id}/keep", m.keepIDSChange)
	mux.HandleFunc("POST /api/firewall/ids/changes/{id}/rollback", m.rollbackIDSChange)
	// FW8: investigations, logs (hunts), reports and top attackers, all
	// read-only but for notes, saved hunts and report schedules, which
	// change nothing on any Server.
	mux.HandleFunc("GET /api/firewall/attackers", m.attackers)
	mux.HandleFunc("GET /api/firewall/investigate/address", m.investigateAddress)
	mux.HandleFunc("GET /api/firewall/investigate/timeline", m.timeline)
	mux.HandleFunc("GET /api/firewall/traffic/views", m.listTrafficViews)
	mux.HandleFunc("POST /api/firewall/traffic/views", m.saveTrafficView)
	mux.HandleFunc("DELETE /api/firewall/traffic/views/{id}", m.removeTrafficView)
	mux.HandleFunc("POST /api/firewall/investigate/address/reverse-dns", m.reverseDNS)
	mux.HandleFunc("POST /api/firewall/investigate/notes", m.addNote)
	mux.HandleFunc("POST /api/firewall/investigate/notes/{id}/archive", m.archiveNote)
	mux.HandleFunc("GET /api/firewall/investigate/people", m.investigatePerson)
	mux.HandleFunc("GET /api/environments/{id}/firewall/investigation", m.investigateHost)
	mux.HandleFunc("GET /api/firewall/hunt", m.hunt)
	mux.HandleFunc("GET /api/firewall/hunts", m.listHunts)
	mux.HandleFunc("POST /api/firewall/hunts", m.createHunt)
	mux.HandleFunc("PUT /api/firewall/hunts/{id}", m.saveHunt)
	mux.HandleFunc("POST /api/firewall/hunts/{id}/archive", m.archiveHunt)
	mux.HandleFunc("GET /api/firewall/reports", m.listReports)
	mux.HandleFunc("GET /api/firewall/reports/{kind}", m.report)
	mux.HandleFunc("POST /api/firewall/reports/schedules", m.createSchedule)
	mux.HandleFunc("PUT /api/firewall/reports/schedules/{id}", m.saveSchedule)
	mux.HandleFunc("POST /api/firewall/reports/schedules/{id}/archive", m.archiveSchedule)
	mux.HandleFunc("POST /api/firewall/reports/schedules/{id}/run", m.runScheduleNow)
	mux.HandleFunc("GET /api/firewall/reports/runs/{id}", m.reportRun)
}

// Settings are Firewall Management's settings, kept in the settings table
// under "firewall".
type Settings struct {
	// Live turns on reading a Server again while someone watches it; off,
	// Servers are read only in the background (the kill switch).
	Live bool `json:"live"`
	// BackgroundSeconds is how often every Server is read (30–3600).
	BackgroundSeconds int `json:"backgroundSeconds"`
	// ReadLogs reads firewall log lines into security events.
	ReadLogs bool `json:"readLogs"`
	// EventDays is how long security events are kept (7–365).
	EventDays int `json:"eventDays"`
	// FullIPDays is how long addresses in events are kept whole, at most
	// 30; after that they are truncated to /24 (IPv4) or /48 (IPv6).
	FullIPDays int `json:"fullIpDays"`
	// EventsPerMinute is each source's write budget; beyond it events are
	// sampled, each kept event counting for those left out (weight).
	EventsPerMinute int `json:"eventsPerMinute"`
	// Sources turns each event source on or off (the per-source kill
	// switch); a source not named is on.
	Sources map[string]bool `json:"sources"`
	// GeoIP downloads DB-IP's free country and ASN databases monthly and
	// enriches addresses with them.
	GeoIP bool `json:"geoip"`
	// GeoIPMirror is an HTTPS base URL to download them from instead of
	// download.db-ip.com, holding the same file names.
	GeoIPMirror string `json:"geoipMirror"`
	// CountDays is how long per-minute proxy counts and traffic records
	// are kept (1–30); hourly traffic records are kept EventDays.
	CountDays int `json:"countDays"`
	// CloudflareSeconds is how often Cloudflare is read (60–3600); its API
	// limits how often it may be asked.
	CloudflareSeconds int `json:"cloudflareSeconds"`
	// ExposureSeconds is how often each Server's listening ports are read
	// (60–3600).
	ExposureSeconds int `json:"exposureSeconds"`
	// CertDays is how close to expiry a certificate makes a finding (1–90).
	CertDays int `json:"certDays"`
	// ExposureScans turns external scans on. Off by default; turning it off
	// is the kill switch: running scans stop and no new one starts.
	ExposureScans bool `json:"exposureScans"`
	// ScanVantage is the Server whose agent scans (it must run with
	// -exposure-scanner).
	ScanVantage string `json:"scanVantage"`
	// ScanRate is connections a second (1–20); ScanConcurrency is
	// connections at once (1–8).
	ScanRate        int `json:"scanRate"`
	ScanConcurrency int `json:"scanConcurrency"`
	// ScanApproval is when a scan waits for Approvals: broad (more than one
	// Server, more than 100 ports, or an address proven one way only),
	// always, or never (scans of addresses proven one way only, by the
	// interface or by the agent's connection, still wait).
	ScanApproval string `json:"scanApproval"`
	// ScanApprovalGroups may approve; empty means administrators and
	// operators.
	ScanApprovalGroups []string `json:"scanApprovalGroups"`
	// ScanSelfApproval lets whoever started a scan approve it. Off by
	// default.
	ScanSelfApproval bool `json:"scanSelfApproval"`
	// RuleChanges turns changes to Servers' firewalls on (FW5). Off by
	// default; turning it off is the kill switch: changes waiting are
	// cancelled and changes in their window rolled back.
	RuleChanges bool `json:"ruleChanges"`
	// RuleWindowSeconds is how long an agent waits for confirmation before
	// it restores the previous rules (30–600).
	RuleWindowSeconds int `json:"ruleWindowSeconds"`
	// RuleApproval is when a change waits for Approvals: broad (a new
	// default for incoming traffic, a drop from every address, a removal,
	// or more than 20 changed lines), always, or never.
	RuleApproval       string   `json:"ruleApproval"`
	RuleApprovalGroups []string `json:"ruleApprovalGroups"`
	RuleSelfApproval   bool     `json:"ruleSelfApproval"`
	// ManagementSources are the networks administrators reach Servers from
	// (CIDRs): SSH from them must stay open. Empty means SSH from
	// everywhere must stay open.
	ManagementSources []string `json:"managementSources"`
	// SSHPorts are the SSH ports to keep open, besides those sshd is seen
	// listening on.
	SSHPorts []int `json:"sshPorts"`
	// ActiveResponse lets enforced active response rules ban (FW6). Off by
	// default; turning it off is the kill switch: rules stop banning and
	// bans already made end with their duration.
	ActiveResponse bool `json:"activeResponse"`
	// ResponseApproval is whether enforcing a rule waits for Approvals:
	// always (the default) or never.
	ResponseApproval       string   `json:"responseApproval"`
	ResponseApprovalGroups []string `json:"responseApprovalGroups"`
	ResponseSelfApproval   bool     `json:"responseSelfApproval"`
	// CloudflareWrites lets WeManageIt change Cloudflare zones (FW6): access
	// rules, Under Attack mode and pushing CrowdSec's bans. Off by default;
	// turning it off cancels changes waiting and stops the push. Rules
	// already made end with their end date.
	CloudflareWrites bool `json:"cloudflareWrites"`
	// CloudflareApproval is whether a change that blocks more waits for
	// Approvals: always (the default) or never.
	CloudflareApproval       string   `json:"cloudflareApproval"`
	CloudflareApprovalGroups []string `json:"cloudflareApprovalGroups"`
	CloudflareSelfApproval   bool     `json:"cloudflareSelfApproval"`
	// UnderAttackHours is the longest Under Attack period (1–168).
	UnderAttackHours int `json:"underAttackHours"`
	// IDSChanges turns intrusion detection rule changes on (FW7). Off by
	// default; turning it off is the kill switch: changes waiting are
	// cancelled and changes in their window rolled back.
	IDSChanges bool `json:"idsChanges"`
	// IDSApproval is when an IDS rule change waits for Approvals: broad (a
	// group turned off, a wide suppression, many signatures turned off, or
	// more than 20 changed lines), always, or never.
	IDSApproval       string   `json:"idsApproval"`
	IDSApprovalGroups []string `json:"idsApprovalGroups"`
	IDSSelfApproval   bool     `json:"idsSelfApproval"`
	// PacketDays is how long packets that raised alerts are kept (1-30, at
	// most FullIPDays).
	PacketDays int `json:"packetDays"`
	// IDSAlertSeverity raises an alert for IDS alerts of this severity or
	// worse (1 is the most severe, 3 the least).
	IDSAlertSeverity int `json:"idsAlertSeverity"`
	// SummaryDays is how long hourly event counts (sec_event_hours) are
	// kept (30-730). They hold no addresses, so reports can show trends
	// beyond the events' own retention.
	SummaryDays int `json:"summaryDays"`
	// ReverseDNS lets investigators ask Core's resolver for an address's
	// reverse DNS names. Off by default: the address's owner can see the
	// question arrive.
	ReverseDNS bool `json:"reverseDns"`
	Version    int  `json:"version"`
}

func defaultSettings() Settings {
	return Settings{Live: true, BackgroundSeconds: 60, ReadLogs: true, EventDays: 90, FullIPDays: FullIPDays, EventsPerMinute: 6000, Sources: map[string]bool{}, CountDays: 7, CloudflareSeconds: 300,
		ExposureSeconds: 300, CertDays: 21, ScanRate: 10, ScanConcurrency: 4, ScanApproval: "broad", ScanApprovalGroups: []string{},
		RuleWindowSeconds: 120, RuleApproval: "broad", RuleApprovalGroups: []string{}, ManagementSources: []string{}, SSHPorts: []int{22},
		ResponseApproval: "always", ResponseApprovalGroups: []string{}, CloudflareApproval: "always", CloudflareApprovalGroups: []string{}, UnderAttackHours: 24,
		IDSApproval: "broad", IDSApprovalGroups: []string{}, PacketDays: 7, IDSAlertSeverity: 1, SummaryDays: 365}
}

func (s *Settings) normalize() {
	d := defaultSettings()
	if s.BackgroundSeconds == 0 {
		s.BackgroundSeconds = d.BackgroundSeconds
	}
	if s.EventDays == 0 {
		s.EventDays = d.EventDays
	}
	if s.FullIPDays == 0 {
		s.FullIPDays = d.FullIPDays
	}
	if s.EventsPerMinute == 0 {
		s.EventsPerMinute = d.EventsPerMinute
	}
	if s.Sources == nil {
		s.Sources = map[string]bool{}
	}
	if s.CountDays == 0 {
		s.CountDays = d.CountDays
	}
	if s.CloudflareSeconds == 0 {
		s.CloudflareSeconds = d.CloudflareSeconds
	}
	s.GeoIPMirror = strings.TrimSpace(s.GeoIPMirror)
	if s.ExposureSeconds == 0 {
		s.ExposureSeconds = d.ExposureSeconds
	}
	if s.CertDays == 0 {
		s.CertDays = d.CertDays
	}
	if s.ScanRate == 0 {
		s.ScanRate = d.ScanRate
	}
	if s.ScanConcurrency == 0 {
		s.ScanConcurrency = d.ScanConcurrency
	}
	if s.ScanApproval == "" {
		s.ScanApproval = d.ScanApproval
	}
	if s.ScanApprovalGroups == nil {
		s.ScanApprovalGroups = []string{}
	}
	s.ScanVantage = strings.TrimSpace(s.ScanVantage)
	if s.RuleWindowSeconds == 0 {
		s.RuleWindowSeconds = d.RuleWindowSeconds
	}
	if s.RuleApproval == "" {
		s.RuleApproval = d.RuleApproval
	}
	if s.RuleApprovalGroups == nil {
		s.RuleApprovalGroups = []string{}
	}
	if s.ManagementSources == nil {
		s.ManagementSources = []string{}
	}
	for i := range s.ManagementSources {
		s.ManagementSources[i] = strings.TrimSpace(s.ManagementSources[i])
	}
	if s.SSHPorts == nil {
		s.SSHPorts = d.SSHPorts
	}
	if s.ResponseApproval == "" {
		s.ResponseApproval = d.ResponseApproval
	}
	if s.ResponseApprovalGroups == nil {
		s.ResponseApprovalGroups = []string{}
	}
	if s.CloudflareApproval == "" {
		s.CloudflareApproval = d.CloudflareApproval
	}
	if s.CloudflareApprovalGroups == nil {
		s.CloudflareApprovalGroups = []string{}
	}
	if s.UnderAttackHours == 0 {
		s.UnderAttackHours = d.UnderAttackHours
	}
	if s.IDSApproval == "" {
		s.IDSApproval = d.IDSApproval
	}
	if s.IDSApprovalGroups == nil {
		s.IDSApprovalGroups = []string{}
	}
	if s.PacketDays == 0 {
		s.PacketDays = min(d.PacketDays, s.FullIPDays)
	}
	if s.IDSAlertSeverity == 0 {
		s.IDSAlertSeverity = d.IDSAlertSeverity
	}
	if s.SummaryDays == 0 {
		s.SummaryDays = d.SummaryDays
	}
}

func (s Settings) validate() error {
	switch {
	case s.BackgroundSeconds < 30 || s.BackgroundSeconds > 3600:
		return errors.New("Servers are read in the background every 30–3600 seconds")
	case s.EventDays < 7 || s.EventDays > 365:
		return errors.New("Security events are kept 7–365 days")
	case s.FullIPDays < 1 || s.FullIPDays > FullIPDays:
		return errors.New("Full addresses are kept 1–30 days")
	case s.EventsPerMinute < 100 || s.EventsPerMinute > 100000:
		return errors.New("Each source may write 100–100,000 events a minute")
	case s.CountDays < 1 || s.CountDays > 30:
		return errors.New("Per-minute counts are kept 1–30 days")
	case s.CloudflareSeconds < 60 || s.CloudflareSeconds > 3600:
		return errors.New("Cloudflare is read every 60–3600 seconds")
	case len(s.Sources) > len(Sources):
		return errors.New("Unknown event source")
	case s.ExposureSeconds < 60 || s.ExposureSeconds > 3600:
		return errors.New("Listening ports are read every 60–3600 seconds")
	case s.CertDays < 1 || s.CertDays > 90:
		return errors.New("Certificates are flagged 1–90 days before they expire")
	case s.ScanRate < 1 || s.ScanRate > agentprotocol.MaxScanRate:
		return errors.New("A scan makes 1–20 connections a second")
	case s.ScanConcurrency < 1 || s.ScanConcurrency > agentprotocol.MaxScanConcurrency:
		return errors.New("A scan makes 1–8 connections at once")
	case s.ScanApproval != "broad" && s.ScanApproval != "always" && s.ScanApproval != "never":
		return errors.New("Scans wait for approval when broad, always or never")
	case len(s.ScanApprovalGroups) > 20:
		return errors.New("At most 20 approval groups")
	case s.ScanVantage != "" && !uuidLike(s.ScanVantage):
		return errors.New("The vantage point is a Server")
	case s.ExposureScans && s.ScanVantage == "":
		return errors.New("Choose the vantage point Server before turning scans on")
	case s.RuleWindowSeconds < agentprotocol.MinConfirmSeconds || s.RuleWindowSeconds > agentprotocol.MaxConfirmSeconds:
		return errors.New("The confirmation window is 30–600 seconds")
	case s.RuleApproval != "broad" && s.RuleApproval != "always" && s.RuleApproval != "never":
		return errors.New("Rule changes wait for approval when broad, always or never")
	case len(s.RuleApprovalGroups) > 20:
		return errors.New("At most 20 approval groups")
	case len(s.ManagementSources) > 32:
		return errors.New("At most 32 management networks")
	case len(s.SSHPorts) > 8:
		return errors.New("At most 8 SSH ports")
	case s.ResponseApproval != "always" && s.ResponseApproval != "never":
		return errors.New("Enforcing a rule waits for approval always or never")
	case s.CloudflareApproval != "always" && s.CloudflareApproval != "never":
		return errors.New("Cloudflare changes wait for approval always or never")
	case len(s.ResponseApprovalGroups) > 20 || len(s.CloudflareApprovalGroups) > 20:
		return errors.New("At most 20 approval groups")
	case s.UnderAttackHours < 1 || s.UnderAttackHours > 168:
		return errors.New("Under Attack mode lasts 1–168 hours")
	case s.IDSApproval != "broad" && s.IDSApproval != "always" && s.IDSApproval != "never":
		return errors.New("Intrusion detection rule changes wait for approval when broad, always or never")
	case len(s.IDSApprovalGroups) > 20:
		return errors.New("At most 20 approval groups")
	case s.PacketDays < 1 || s.PacketDays > 30 || s.PacketDays > s.FullIPDays:
		return errors.New("Packets are kept 1–30 days, and no longer than full addresses")
	case s.IDSAlertSeverity < 1 || s.IDSAlertSeverity > 3:
		return errors.New("Intrusion detection alerts are raised from severity 1, 2 or 3")
	case s.SummaryDays < 30 || s.SummaryDays > 730:
		return errors.New("Hourly summaries are kept 30–730 days")
	}
	for _, src := range s.ManagementSources {
		if _, err := fwrules.ParsePrefix(src); err != nil {
			return errors.New("Management network " + printable(src, 60) + " is not an address or network")
		}
	}
	for _, p := range s.SSHPorts {
		if p < 1 || p > 65535 {
			return errors.New("SSH ports are 1–65535")
		}
	}
	for k := range s.Sources {
		if !known(k) {
			return errors.New("Unknown event source " + k)
		}
	}
	if s.GeoIPMirror != "" {
		u, err := url.Parse(s.GeoIPMirror)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(s.GeoIPMirror) > 300 {
			return errors.New("The GeoIP mirror is an HTTPS address")
		}
	}
	return nil
}

func known(source string) bool {
	for _, s := range Sources {
		if s == source {
			return true
		}
	}
	return false
}

// SourceOn reports whether a source writes events.
func (s Settings) SourceOn(source string) bool {
	on, set := s.Sources[source]
	return !set || on
}

// Settings reads the settings, with defaults for what was never saved; it
// keeps them for 2 seconds.
func (m *Module) Settings(ctx context.Context) (Settings, error) {
	m.settings.mu.Lock()
	defer m.settings.mu.Unlock()
	if !m.settings.at.IsZero() && m.now().Sub(m.settings.at) < 2*time.Second {
		return m.settings.s, nil
	}
	s, err := m.readSettings(ctx, m.DB)
	if err == nil {
		m.settings.s, m.settings.at = s, m.now()
	}
	return s, err
}

func (m *Module) readSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (Settings, error) {
	s := defaultSettings()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key='firewall'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(raw, &s); err != nil {
		return defaultSettings(), nil
	}
	s.normalize()
	return s, nil
}

func (m *Module) forgetSettings() {
	m.settings.mu.Lock()
	m.settings.at = time.Time{}
	m.settings.mu.Unlock()
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.forgetSettings()
	s, err := m.Settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return
	}
	platform.JSON(w, 200, SettingsView{Settings: s, GeoIPDatabases: m.geoStatus(r.Context())})
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid settings")
		return
	}
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the firewall settings")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.settings'))`); err != nil {
		platform.Error(w, 500, "Could not save the firewall settings")
		return
	}
	before, err := m.readSettings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the firewall settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The firewall settings changed since you opened them; reload and try again")
		return
	}
	in.Version++
	raw, _ := json.Marshal(in)
	if _, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('firewall',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
		platform.Error(w, 500, "Could not save the firewall settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.settings", "firewall", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the firewall settings")
		return
	}
	m.forgetSettings()
	if before.ExposureScans && !in.ExposureScans {
		// The kill switch: running and waiting scans stop.
		m.stopAllScans(context.WithoutCancel(ctx), platform.CurrentUser(r).Username)
	}
	if before.RuleChanges && !in.RuleChanges {
		// The kill switch for rule changes: waiting changes are cancelled,
		// changes in their window rolled back.
		go m.stopAllChanges(context.WithoutCancel(ctx), platform.CurrentUser(r).Username)
	}
	if before.IDSChanges && !in.IDSChanges {
		// The kill switch for intrusion detection rule changes.
		go m.stopAllIDSChanges(context.WithoutCancel(ctx), platform.CurrentUser(r).Username)
	}
	if before.CloudflareWrites && !in.CloudflareWrites {
		// The kill switch for Cloudflare changes.
		m.stopCloudflare(context.WithoutCancel(ctx), platform.CurrentUser(r).Username, "")
	}
	if before.ActiveResponse != in.ActiveResponse {
		_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/response")
	}
	if in.GeoIP && !before.GeoIP {
		go m.refreshGeo(context.WithoutCancel(ctx), false)
	}
	platform.JSON(w, 200, in)
}
