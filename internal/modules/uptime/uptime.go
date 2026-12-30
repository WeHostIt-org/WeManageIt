// Package uptime checks whether services answer: HTTP, TCP, DNS, databases,
// messaging, game servers, containers, stacks and every other monitor type
// in internal/probe. A scheduler runs each active monitor at its interval,
// applies Uptime Kuma's retry and state rules, stores every beat and keeps
// minute, hour and day statistics for uptime and response time. Push
// monitors are told by the service itself. Maintenance windows silence
// monitors. The Status workspace in the web client shows it all.
package uptime

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
	"wemanageit/internal/tenancy"
)

// Module owns monitors, their state, beats and statistics, tags, proxies
// and maintenance windows.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Env is what checks may use; the server sets Docker, Resource,
	// Chromium and Deno through ProbeEnv.
	Env probe.Env
	// Container reports a container's state on a WeManageIt environment.
	Container func(ctx context.Context, environmentID, container string) (probe.ContainerState, error)
	// Resource checks a WeManageIt resource: a stack, server, Kubernetes
	// workload or Swarm service.
	Resource func(ctx context.Context, r Resource) probe.Result
	// OnChange is told about each important beat and each reminder while
	// a monitor stays down, after it is stored.
	OnChange func(ctx context.Context, c Change)
	// Notifier delivers monitor and expiry alerts.
	Notifier Notifier
	// Recipients lists who an alert would reach, without sending it, for
	// the review of a new monitor.
	Recipients func(ctx context.Context, a Alert) ([]platform.ReviewRecipient, error)
	// Serves says whether Core's edition serves a module (see
	// internal/edition); nil serves every module. Monitors that check what
	// an absent module manages cannot be created or changed to.
	Serves func(module string) bool
	// Client makes the dead-man's-switch and RDAP requests.
	Client *http.Client
	// SanitizeCSS cleans a status page's CSS before it is saved; external
	// allows https: images.
	SanitizeCSS func(css string, external bool) (string, error)
	// OnPageChanged is told when a page, its incidents or its files
	// change, so cached renderings are dropped.
	OnPageChanged func(pageID string)
	// Now replaces time.Now in tests.
	Now func() time.Time
	// StepUp asks for a recent browser sign-in (the auth module's Recent)
	// before an export that includes secrets; API keys are refused.
	StepUp func(w http.ResponseWriter, r *http.Request) bool

	// SetTLSNames gives the certificates module every verified status
	// domain with its certificate mode.
	SetTLSNames func(names []TLSName)
	// TLSState reports a status domain's certificate.
	TLSState func(host string) TLSState
	// CoreNames are Core's own names, which status pages may not take.
	CoreNames func() []string
	// HostTaken says another module (a public Docs site) proved a name.
	HostTaken func(ctx context.Context, host string) bool
	// ServesTLS says whether Core terminates TLS; without it every status
	// domain's certificate is the proxy's.
	ServesTLS func() bool
	// ProofDial connects the routing proof (tests point it at a test
	// server); nil dials the name.
	ProofDial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Resolver returns the DNS resolver at addr ("" for the system's) for
	// domain checks; nil uses real resolvers.
	Resolver func(addr string) DNSResolver

	// Agents reaches uptime agents: their liveness, and the plan and
	// probe tasks. WatcherAlerters returns the Alerters (kinds agents may
	// send through) for watchers' plans.
	Agents          AgentLink
	WatcherAlerters func(ctx context.Context, ids []string) ([]agentprotocol.UptimeAlerter, error)
	// WatcherKinds are the Alerter kinds watchers may send through.
	WatcherKinds []string
	// CheckCanary replaces the canary checks (tests).
	CheckCanary func(ctx context.Context, target string) Canary

	// Credential reads a field of a Credential for a journey, as the person
	// who chose it; nil where there is no Credentials store.
	Credential func(ctx context.Context, c probe.JourneyCredential) (string, error)

	// SLOs are those of the given SLOs that may be shown in public
	// (Observe); nil where there is no Observe.
	SLOs func(ctx context.Context, ids []string) map[string]PublicSLO

	// Jobs runs uptime.import executions; API is Core's API router, which
	// imports call in process as the importing administrator.
	Jobs *jobs.Module
	API  http.Handler
	// KumaClient reads Uptime Kuma (tests replace it).
	KumaClient *http.Client

	// Tenants serves the tenants' status pages (tenants.go); nil where there
	// are none.
	Tenants *TenantLinks

	sched  *scheduler
	hosts  hostState
	vs     *vantageState
	health *health
}

// Statuses as beats store them (Uptime Kuma's numbering).
const (
	Down        = 0
	Up          = 1
	Pending     = 2
	Maintenance = 3
)

// StatusWord names a beat status.
func StatusWord(s int) string {
	switch s {
	case Down:
		return "down"
	case Up:
		return "up"
	case Pending:
		return "pending"
	case Maintenance:
		return "maintenance"
	}
	return "unknown"
}

// Monitor types handled by the module rather than probe.
const (
	TypePush       = "push"
	TypeGroup      = "group"
	TypeManual     = "manual"
	TypeStack      = "stack"
	TypeServer     = "server"
	TypeKubernetes = "kubernetes"
	TypeSwarm      = "swarm"
)

var moduleTypes = []string{TypePush, TypeGroup, TypeManual, TypeStack, TypeServer, TypeKubernetes, TypeSwarm}

// Resource is the WeManageIt resource behind a monitor.
type Resource struct {
	// Kind is container, stack, server, kubernetes or swarm.
	Kind          string `json:"kind"`
	EnvironmentID string `json:"environmentId,omitempty"`
	// DockerHostID is a socket-proxy host (Status → Docker sockets) a
	// container monitor reads instead of an environment.
	DockerHostID string `json:"dockerHostId,omitempty"`
	// ID is the stack or Swarm ID.
	ID string `json:"id,omitempty"`
	// Name is the container's name, the workload as namespace/kind/name,
	// or the Swarm service's name.
	Name string `json:"name,omitempty"`
	// Label is what the picker showed, kept for display after renames.
	Label string `json:"label,omitempty"`
}

const schema = `CREATE TABLE uptime_proxies(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,protocol text NOT NULL CHECK(protocol IN ('http','https','socks4','socks5','socks5h')),
 host text NOT NULL,port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),username text NOT NULL DEFAULT '',password text NOT NULL DEFAULT '',
 is_default boolean NOT NULL DEFAULT false,version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE uptime_monitors(id uuid PRIMARY KEY,name text NOT NULL,type text NOT NULL,parent_id uuid REFERENCES uptime_monitors(id) ON DELETE SET NULL,
 description text NOT NULL DEFAULT '',spec jsonb NOT NULL DEFAULT '{}',secrets text NOT NULL DEFAULT '',
 interval_s integer NOT NULL DEFAULT 60,retry_interval_s integer NOT NULL DEFAULT 60,max_retries integer NOT NULL DEFAULT 0,resend_every integer NOT NULL DEFAULT 0,
 active boolean NOT NULL DEFAULT true,weight integer NOT NULL DEFAULT 0,resource jsonb,proxy_id uuid REFERENCES uptime_proxies(id) ON DELETE SET NULL,
 push_token_digest text UNIQUE,alerters uuid[] NOT NULL DEFAULT '{}',vantage jsonb NOT NULL DEFAULT '{}',
 cert_expiry boolean NOT NULL DEFAULT true,domain_expiry boolean NOT NULL DEFAULT false,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX uptime_monitors_parent ON uptime_monitors(parent_id);
CREATE TABLE uptime_state(monitor_id uuid PRIMARY KEY REFERENCES uptime_monitors(id) ON DELETE CASCADE,
 status text NOT NULL DEFAULT 'unknown',retries integer NOT NULL DEFAULT 0,down_count integer NOT NULL DEFAULT 0,
 last_check timestamptz,last_change timestamptz,latency_ms integer,message text NOT NULL DEFAULT '',cert jsonb,
 response text NOT NULL DEFAULT '',screenshot bytea,last_push timestamptz);
CREATE TABLE uptime_beats(monitor_id uuid NOT NULL REFERENCES uptime_monitors(id) ON DELETE CASCADE,at timestamptz NOT NULL,
 status smallint NOT NULL,latency_ms integer,message text NOT NULL DEFAULT '',vantage text NOT NULL DEFAULT 'core',important boolean NOT NULL DEFAULT false);
CREATE INDEX uptime_beats_monitor ON uptime_beats(monitor_id,at DESC);
CREATE INDEX uptime_beats_important ON uptime_beats(monitor_id,at DESC) WHERE important;
CREATE INDEX uptime_beats_time ON uptime_beats USING brin(at);
CREATE TABLE uptime_stats(monitor_id uuid NOT NULL REFERENCES uptime_monitors(id) ON DELETE CASCADE,period char(1) NOT NULL CHECK(period IN ('m','h','d')),
 bucket timestamptz NOT NULL,up integer NOT NULL DEFAULT 0,down integer NOT NULL DEFAULT 0,maintenance integer NOT NULL DEFAULT 0,
 latency_sum bigint NOT NULL DEFAULT 0,latency_n integer NOT NULL DEFAULT 0,latency_min integer,latency_max integer,
 PRIMARY KEY(monitor_id,period,bucket));
CREATE INDEX uptime_stats_time ON uptime_stats(period,bucket);
CREATE TABLE uptime_tags(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,color text NOT NULL DEFAULT '#00cbea',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE uptime_monitor_tags(monitor_id uuid NOT NULL REFERENCES uptime_monitors(id) ON DELETE CASCADE,tag_id uuid NOT NULL REFERENCES uptime_tags(id) ON DELETE CASCADE,
 value text NOT NULL DEFAULT '',PRIMARY KEY(monitor_id,tag_id,value));
CREATE TABLE uptime_maintenance(id uuid PRIMARY KEY,title text NOT NULL,description text NOT NULL DEFAULT '',
 strategy text NOT NULL CHECK(strategy IN ('manual','single','recurring-interval','recurring-weekday','recurring-day-of-month','cron')),
 active boolean NOT NULL DEFAULT true,timezone text NOT NULL DEFAULT 'UTC',starts timestamptz,ends timestamptz,
 start_time text NOT NULL DEFAULT '',end_time text NOT NULL DEFAULT '',weekdays integer[] NOT NULL DEFAULT '{}',days_of_month integer[] NOT NULL DEFAULT '{}',
 interval_days integer NOT NULL DEFAULT 1,cron text NOT NULL DEFAULT '',duration_minutes integer NOT NULL DEFAULT 60,
 monitor_ids uuid[] NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,created_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE uptime_settings(id integer PRIMARY KEY CHECK(id=1),retention_days integer NOT NULL DEFAULT 14,cert_days integer[] NOT NULL DEFAULT '{7,14,21}',
 concurrency integer NOT NULL DEFAULT 256,chromium text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO uptime_settings(id) VALUES(1);`

// schema2 adds expiry warnings and the dead-man's switch.
const schema2 = `ALTER TABLE uptime_state ADD COLUMN cert_notified integer NOT NULL DEFAULT 0,ADD COLUMN domain_expires timestamptz,
 ADD COLUMN domain_checked timestamptz,ADD COLUMN domain_error text NOT NULL DEFAULT '',ADD COLUMN domain_notified integer NOT NULL DEFAULT 0;
ALTER TABLE uptime_settings ADD COLUMN deadman_url text NOT NULL DEFAULT '',ADD COLUMN deadman_seconds integer NOT NULL DEFAULT 60,
 ADD COLUMN deadman_at timestamptz,ADD COLUMN deadman_error text NOT NULL DEFAULT '';`

var migrations = []string{schema, schema2, schema3, schema4, schema5, schemaSocket, schemaVantage, schemaImport, schemaAgentTypes, schemaVantageTrust, schemaIncidentTargets, schemaStale, schemaJourneys}

// New migrates the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.uptime.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='uptime' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('uptime',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	// What a tenant's status page keeps names its tenant (tenants.go).
	for _, t := range []string{"uptime_monitors", "uptime_state", "uptime_beats", "uptime_stats", "uptime_pages", "uptime_page_groups", "uptime_page_monitors",
		"uptime_domains", "uptime_incidents", "uptime_incident_updates"} {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	m := &Module{DB: db, Vault: vault, SanitizeCSS: SanitizeCSS, vs: newVantageState(), health: &health{}}
	m.sched = newScheduler(m)
	return m, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Register adds the signed-in routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/uptime/overview", m.overview)
	mux.HandleFunc("GET /api/uptime/types", m.types)
	mux.HandleFunc("GET /api/uptime/monitors", m.list)
	mux.HandleFunc("POST /api/uptime/monitors", m.save)
	mux.HandleFunc("POST /api/uptime/monitors/review", m.review)
	mux.HandleFunc("POST /api/uptime/monitors/bulk", m.bulk)
	mux.HandleFunc("GET /api/uptime/monitors/{id}", m.get)
	mux.HandleFunc("PUT /api/uptime/monitors/{id}", m.save)
	mux.HandleFunc("DELETE /api/uptime/monitors/{id}", m.remove)
	mux.HandleFunc("POST /api/uptime/monitors/{id}/{action}", m.action)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/beats", m.beats)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/stats", m.stats)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/events", m.events)
	mux.HandleFunc("DELETE /api/uptime/monitors/{id}/beats", m.clearBeats)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/response", m.response)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/screenshot", m.screenshot)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/journey-runs", m.journeyRuns)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/journey-runs/{run}", m.journeyRun)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/journey-runs/{run}/screenshot", m.journeyScreenshot)
	mux.HandleFunc("POST /api/uptime/journeys/test", m.testJourney)
	mux.HandleFunc("GET /api/uptime/tags", m.tags)
	mux.HandleFunc("POST /api/uptime/tags", m.saveTag)
	mux.HandleFunc("PUT /api/uptime/tags/{id}", m.saveTag)
	mux.HandleFunc("DELETE /api/uptime/tags/{id}", m.removeTag)
	mux.HandleFunc("GET /api/uptime/proxies", m.proxies)
	mux.HandleFunc("POST /api/uptime/proxies", m.saveProxy)
	mux.HandleFunc("PUT /api/uptime/proxies/{id}", m.saveProxy)
	mux.HandleFunc("DELETE /api/uptime/proxies/{id}", m.removeProxy)
	mux.HandleFunc("GET /api/uptime/maintenance", m.maintenance)
	mux.HandleFunc("POST /api/uptime/maintenance", m.saveMaintenance)
	mux.HandleFunc("PUT /api/uptime/maintenance/{id}", m.saveMaintenance)
	mux.HandleFunc("DELETE /api/uptime/maintenance/{id}", m.removeMaintenance)
	mux.HandleFunc("POST /api/uptime/alerters/{id}/apply", m.applyAlerter)
	mux.HandleFunc("GET /api/uptime/metrics", m.metrics)
	mux.HandleFunc("GET /api/uptime/pages", m.pages)
	mux.HandleFunc("POST /api/uptime/pages", m.savePage)
	mux.HandleFunc("GET /api/uptime/pages/{id}", m.page)
	mux.HandleFunc("PUT /api/uptime/pages/{id}", m.savePage)
	mux.HandleFunc("DELETE /api/uptime/pages/{id}", m.removePage)
	mux.HandleFunc("POST /api/uptime/pages/{id}/assets", m.uploadAsset)
	mux.HandleFunc("DELETE /api/uptime/pages/{id}/assets/{asset}", m.removeAsset)
	mux.HandleFunc("GET /api/uptime/pages/{id}/domains", m.listDomains)
	mux.HandleFunc("POST /api/uptime/pages/{id}/domains", m.addDomain)
	mux.HandleFunc("PUT /api/uptime/pages/{id}/domains/{domain}", m.setDomain)
	mux.HandleFunc("DELETE /api/uptime/pages/{id}/domains/{domain}", m.removeDomain)
	mux.HandleFunc("POST /api/uptime/pages/{id}/domains/{domain}/check", m.checkDomainNow)
	m.registerDesign(mux)
	mux.HandleFunc("GET /api/uptime/incidents", m.incidents)
	mux.HandleFunc("POST /api/uptime/incidents", m.saveIncident)
	mux.HandleFunc("PUT /api/uptime/incidents/{id}", m.saveIncident)
	mux.HandleFunc("DELETE /api/uptime/incidents/{id}", m.removeIncident)
	m.registerDockerHosts(mux)
	mux.HandleFunc("GET /api/uptime/settings", m.settings)
	mux.HandleFunc("PUT /api/uptime/settings", m.saveSettings)
	mux.HandleFunc("GET /api/uptime/vantage", m.vantagePoints)
	mux.HandleFunc("PUT /api/uptime/vantage", m.saveVantageDefaults)
	mux.HandleFunc("GET /api/uptime/watchers", m.watchers)
	mux.HandleFunc("PUT /api/uptime/watchers", m.saveWatchers)
	mux.HandleFunc("PUT /api/uptime/vantage/agents/{id}", m.setVantageAgent)
	mux.HandleFunc("DELETE /api/uptime/vantage/requests/{id}", m.dismissVantageRequest)
	mux.HandleFunc("GET /api/uptime/monitors/{id}/vantage", m.monitorVantage)
	m.registerImport(mux)
	m.registerTenants(mux)
}

// RegisterPublic adds the routes services and visitors call without
// signing in: push, status pages, their JSON and feeds, and badges.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/push/{token}", m.push)
	mux.HandleFunc("POST /api/push/{token}", m.push)
	m.RegisterStatus(mux)
}

// Run schedules checks until ctx ends. Only one Core runs the scheduler at
// a time: it holds a session advisory lock. Every Core keeps its own map
// of status domains and gives their names to its certificates.
func (m *Module) Run(ctx context.Context) {
	go m.hostLoop(ctx)
	m.sched.run(ctx)
}

// Reload reads a monitor again after its row changed outside this module.
func (m *Module) Reload(id string) {
	m.sched.forget(id)
	m.sched.reload(id)
}

// Forget drops a page's cached renderings.
func (m *Module) Forget(pageID string) { m.dropRendered(pageID) }

// CheckOnce checks a monitor now, records the result and writes it out,
// whether or not this Core runs the scheduler.
func (m *Module) CheckOnce(ctx context.Context, id string) error {
	err := m.sched.runOne(ctx, id)
	m.sched.flush(ctx)
	return err
}
