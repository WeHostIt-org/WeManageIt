package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/edition"
	"wemanageit/internal/keyring"
	"wemanageit/internal/modules/aci"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/addons"
	"wemanageit/internal/modules/advertising"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/alerts"
	apimodule "wemanageit/internal/modules/api"
	"wemanageit/internal/modules/appcatalog"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/apps"
	"wemanageit/internal/modules/audit"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/automation"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/backups"
	"wemanageit/internal/modules/builders"
	"wemanageit/internal/modules/builds"
	"wemanageit/internal/modules/business"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/chatops"
	"wemanageit/internal/modules/checkouts"
	"wemanageit/internal/modules/cipipelines"
	"wemanageit/internal/modules/clienterrors"
	"wemanageit/internal/modules/cloud"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/components"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/costs"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/crowdsec"
	"wemanageit/internal/modules/dashboards"
	"wemanageit/internal/modules/databases"
	"wemanageit/internal/modules/datatables"
	"wemanageit/internal/modules/dbt"
	"wemanageit/internal/modules/delivery"
	"wemanageit/internal/modules/deliverymetrics"
	"wemanageit/internal/modules/devices"
	"wemanageit/internal/modules/docs"
	"wemanageit/internal/modules/duckdb"
	"wemanageit/internal/modules/encryption"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/errortracking"
	"wemanageit/internal/modules/fail2ban"
	"wemanageit/internal/modules/files"
	"wemanageit/internal/modules/fileshare"
	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/modules/flows"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/gitops"
	"wemanageit/internal/modules/health"
	"wemanageit/internal/modules/hosts"
	"wemanageit/internal/modules/iac"
	"wemanageit/internal/modules/imports"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/instanceconfig"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/modules/ipam"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/killswitches"
	"wemanageit/internal/modules/kubernetes"
	liveupdates "wemanageit/internal/modules/live"
	"wemanageit/internal/modules/mcp"
	metricsmodule "wemanageit/internal/modules/metrics"
	"wemanageit/internal/modules/monitoring"
	"wemanageit/internal/modules/moves"
	"wemanageit/internal/modules/netquality"
	"wemanageit/internal/modules/notify"
	"wemanageit/internal/modules/observability"
	"wemanageit/internal/modules/opentelemetry"
	"wemanageit/internal/modules/performance"
	"wemanageit/internal/modules/pipelines"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/modules/proxmox"
	"wemanageit/internal/modules/push"
	"wemanageit/internal/modules/readiness"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/registries"
	"wemanageit/internal/modules/remote"
	"wemanageit/internal/modules/replicas"
	"wemanageit/internal/modules/resources"
	"wemanageit/internal/modules/rightsizing"
	"wemanageit/internal/modules/routes"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/modules/sampledata"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/modules/secanalytics"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/modules/servicelogs"
	"wemanageit/internal/modules/settings"
	"wemanageit/internal/modules/software"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/startpage"
	"wemanageit/internal/modules/stepca"
	"wemanageit/internal/modules/storage"
	"wemanageit/internal/modules/supplychain"
	"wemanageit/internal/modules/swarm"
	"wemanageit/internal/modules/templates"
	tenancyroutes "wemanageit/internal/modules/tenancy"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/modules/triggers"
	"wemanageit/internal/modules/updatebot"
	"wemanageit/internal/modules/updates"
	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/modules/versions"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/modules/webanalytics"
	"wemanageit/internal/modules/webhooks"
	"wemanageit/internal/modules/websites"
	"wemanageit/internal/modules/webviews"
	"wemanageit/internal/modules/work"
	"wemanageit/internal/modules/workers"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/netguard"
	"wemanageit/internal/onboarding"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
	"wemanageit/internal/telemetry/grafana"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/tenancy"
	"wemanageit/internal/terminal"
	"wemanageit/internal/tracing"
	"wemanageit/internal/version"
	"wemanageit/internal/vulnscan"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/statecache"
	"wemanageit/internal/platform/valkey"
)

type App struct {
	http.Handler
	// SampleData is the sample data view's process; Stop it on shutdown.
	SampleData *sampledata.Module
	// State is the cache of each Server's last known state; Run it on
	// every Core.
	State *statecache.Cache
	// Audit seals, forwards and prunes the audit trail.
	Audit      *audit.Module
	Jobs       *jobs.Module
	Auth       *auth.Module
	Schedules  *schedules.Module
	Monitoring *monitoring.Module
	Actions    *actions.Module
	Apps       *apps.Module
	// Credentials adds workspace Credentials to Flow node requests at
	// egress; the graph engine calls it (docs/CREDENTIALS.md).
	Credentials credentials.Service
	Terminals   *terminals.Module
	// Remote is Remote Access (docs/REMOTE-ACCESS.md).
	Remote     *remote.Module
	Automation *automation.Module
	Updates    *updates.Module
	UpdateBot  *updatebot.Module
	Supply     *supplychain.Module
	// Network is the network inventory.
	Devices *devices.Module
	Network *ipam.Module
	Builds  *builds.Module
	Backups *backups.Module
	Alerts  *alerts.Module
	// ChatOps answers commands from chat platforms (docs/CHATOPS.md).
	ChatOps *chatops.Module
	// Websites edits and publishes connected websites.
	Websites *websites.Module
	// WebViews keeps people's boards of embedded web pages.
	WebViews *webviews.Module
	// Uptime checks services and keeps their uptime history.
	Uptime *uptime.Module
	// Fleets manages environment groups, fleet deployments and Edge jobs.
	Fleets *fleets.Module
	// Templates is the application catalog.
	Templates *templates.Module
	Imports   *imports.Module
	Moves     *moves.Module
	Policies  *backuppolicies.Module
	Vulns     *vulnerabilities.Module
	Software  *software.Module
	// Readiness scores the services of the inventory (docs/READINESS.md).
	Readiness *readiness.Module
	// Compliance scores benchmarks and policies, detects drift and keeps
	// waivers.
	Compliance *compliance.Module
	Hosts      *hosts.Module
	// FileShare holds the file channels to agents (File Sharing, phase 1).
	FileShare  *fileshare.Module
	Kubernetes *kubernetes.Module
	// Swarm manages Docker Swarms through their manager servers.
	Swarm    *swarm.Module
	Versions *versions.Module
	Proxmox  *proxmox.Module
	// Cloud creates and watches servers at cloud providers.
	Cloud *cloud.Module
	// Firewall is the firewall module, for tests that stand in for its hooks.
	Firewall *firewall.Module
	// Plugins installs and runs Marketplace plugins.
	Plugins    *plugins.Module
	Workspaces *workspaces.Module
	Flows      *flows.Module
	// AI is the Artificial Intelligence workspace: the AI policy, keys,
	// permission engine and per-person usage.
	AI *ai.Module
	// Pipelines builds data models into workspaces' data tables.
	Pipelines *pipelines.Module
	// ServiceLogs keeps Core's and workers' logs; Workers supervises
	// remote workers.
	ServiceLogs *servicelogs.Module
	Workers     *workers.Module
	// Search keeps the search index (on the active Core) and answers it.
	Search *search.Module
	// Triggers start runs from events and messages.
	Triggers *triggers.Module
	// Delivery versions, synchronizes, forks and promotes definitions.
	Delivery *delivery.Module
	// Dbt keeps dbt projects.
	Dbt *dbt.Module
	// Components is the Component Catalog.
	Components *components.Module
	// DuckDB connects DuckDB scripts to their workspace.
	DuckDB *duckdb.Module
	// Builders cleans up temporary build instances.
	Builders *builders.Module
	// Incidents owns incidents, on-call and paging.
	Incidents *incidents.Module
	// Push sends to people's browsers.
	Push *push.Module
	// IaC runs infrastructure plans (docs/IAC.md); tests swap its runner.
	IaC *iac.Module
	// Secrets is Secrets Management (its inventory, for tests).
	Secrets *secrets.Module
	// Notifications routes events to Channels, people and incidents.
	Notifications *notify.Module
	// Runbooks holds Runbooks and their runs.
	Runbooks *runbooks.Module
	Changes  *changes.Module
	// Certificates holds the certificate Core serves over HTTPS.
	Certificates *certificates.Module
	// OpenTelemetry exports traces and service logs to a collector.
	OpenTelemetry *opentelemetry.Module
	Observability *observability.Module
	// Metrics serves Prometheus metrics and records Core's own.
	Metrics *metricsmodule.Module
	// Health raises alerts for critical failures of Core and its workers.
	Health *health.Module

	// Inventory is the asset inventory and service map.
	Inventory *inventory.Module
	// Tenancy holds the tenants, the table classification and the
	// capability switch (docs/TENANCY.md).
	Tenancy *tenancy.Module

	// Replicas registers this Core among those sharing the database.
	Replicas *replicas.Module
	// Addons is the Core add-on catalog and runs the OpenBao lifecycle;
	// RunValkey connects every Core to Core's own Valkey (or, without one,
	// to the retired Valkey add-on when its Use for Core setting is on).
	Addons *addons.Module
	// AppCatalog installs self-hosted apps; tests replace its container list,
	// download client and proxy routes.
	AppCatalog *appcatalog.Module
	// StartPage serves the Start page; tests replace its installed apps and
	// its page check.
	StartPage *startpage.Module
	// Agents enrols Servers and keeps the agent trust anchors (step-ca).
	Agents *agents.Module
	// Keyring replaces the master key; Run on every Core.
	Keyring *keyring.Module
	// Performance is the performance layer's settings; Run its flush of
	// batched writes on every Core (docs/PERFORMANCE.md).
	Performance *performance.Module

	leader []func(ctx context.Context) error
	// leaderModules are the modules leader's work belongs to, in order.
	leaderModules []string
	// stopLeader ends the background work New started, for Close.
	stopLeader context.CancelFunc
	// edition says which modules serve routes and run background work.
	edition edition.Edition
}

// Options change how New builds Core.
type Options struct {
	// HighAvailability is for a Core that shares its database with other
	// Cores (see platform.Lead): the background work that runs on one
	// Core at a time waits for StartLeader, and a master key that differs
	// from the database's is an error.
	HighAvailability bool
	// Edition chooses which modules serve their routes and run their
	// background work (docs/EDITIONS.md). Every module is built, and every
	// migration runs, whatever the edition. The zero value is the full
	// edition: every module, as WeManageIt always was.
	Edition edition.Edition
	// Valkey is where Core keeps each Server's last known state and shares
	// state with other Cores (docs/CACHE.md). cmd/server requires it; nil
	// keeps the cache in this process, as tests do, and leaves the
	// performance layer out (docs/PERFORMANCE.md).
	Valkey *valkey.Options
	// ValkeyCache, when set, is a separate Valkey for the performance
	// layer's cached answers and live state, which may evict them
	// (VALKEY_CACHE_URL); batched writes stay in Valkey.
	ValkeyCache *valkey.Options
	// StartLeaderLater leaves the background work to the caller's
	// StartLeader without HighAvailability too, so fields set on the App
	// after New (Actions.APIBase, Plugins, Certificates) are in place before
	// any background work reads them.
	StartLeaderLater bool
	// Keyring is the master key's ring, which cmd/server opens before
	// anything reads a sealed value. Without it New opens one that cannot
	// replace the key, for lack of a place to keep it.
	Keyring *keyring.Module
}

// Edition is the edition Core runs.
func (a *App) Edition() edition.Edition { return a.edition.Normalize() }

// Has reports whether the edition serves a module (see edition.Modules).
func (a *App) Has(module string) bool { return a.edition.Has(module) }

// LeaderModules are the modules whose active-Core work StartLeader starts,
// in order (one entry per piece of work).
func (a *App) LeaderModules() []string { return append([]string{}, a.leaderModules...) }

func New(db *pgxpool.Pool, vault *platform.Vault, setupToken, webDir string, secure bool) (*App, error) {
	return NewWithOptions(db, vault, setupToken, webDir, secure, Options{})
}

// NewWithOptions is New with options. A Core starting while another one
// is serving can deadlock with that Core's work in a module's setup DDL
// (ALTER TABLE takes an exclusive lock even when there is nothing to
// change); PostgreSQL rolls that module's transaction back, and the whole
// construction runs again. That is safe to repeat: each module prepares its
// tables in its own transaction, idempotently, as on every start, and
// background work starts only with StartLeader.
func NewWithOptions(db *pgxpool.Pool, vault *platform.Vault, setupToken, webDir string, secure bool, opts Options) (*App, error) {
	return retryDeadlock(setupAttempts, func(undo *[]func()) (*App, error) {
		return newWithOptions(db, vault, setupToken, webDir, secure, opts, undo)
	})
}

// setupAttempts is how often the construction runs before a deadlock is
// returned.
const setupAttempts = 5

// retryDeadlock runs build again, up to attempts times in all, while it
// fails with a deadlock (SQLSTATE 40P01). What a failed attempt opened
// and added to undo (Valkey pools and the like) is closed, newest first,
// before the next.
func retryDeadlock[T any](attempts int, build func(undo *[]func()) (T, error)) (T, error) {
	for i := 1; ; i++ {
		var undo []func()
		v, err := build(&undo)
		if err != nil {
			for k := len(undo) - 1; k >= 0; k-- {
				undo[k]()
			}
		}
		var pgErr *pgconn.PgError
		if err == nil || i >= attempts || !errors.As(err, &pgErr) || pgErr.Code != "40P01" {
			return v, err
		}
		slog.Warn("module setup deadlocked with another Core's work, retrying", "attempt", i, "error", err)
		time.Sleep(time.Duration(i) * 200 * time.Millisecond)
	}
}

func newWithOptions(db *pgxpool.Pool, vault *platform.Vault, setupToken, webDir string, secure bool, opts Options, undo *[]func()) (*App, error) {
	// leader is the background work only the active Core runs.
	var leader []func(ctx context.Context) error
	// Editions: every module below is built (its migrations run) whatever
	// the edition; has says whether it also serves routes and runs work.
	// route hands a module the mux it registers on: the real one when the
	// edition serves the module, otherwise a mux nothing serves, so the
	// module's Register runs as always but no request reaches its routes.
	// lead adds a module's active-Core work only when the edition serves
	// it. In the full edition has is always true, so route returns the mux
	// it is given and lead is the append it replaces.
	has := opts.Edition.Has
	// Messages that name the product (sign-in mail, status pages, alerts)
	// name the edition's.
	edition.SetRunning(opts.Edition)
	route := func(module string, mux *http.ServeMux) *http.ServeMux {
		if has(module) {
			return mux
		}
		return http.NewServeMux()
	}
	var leaderModules []string
	lead := func(module string, start func(ctx context.Context) error) {
		if has(module) {
			leader = append(leader, start)
			leaderModules = append(leaderModules, module)
		}
	}
	// Every module prepares its tables here. On a busy or slow database a
	// new install needs well over half a minute, so the limit only catches
	// a database that has stopped answering; one on a very busy disk was
	// still at work after five minutes.
	migrationCtx, cancelMigration := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancelMigration()
	keys := opts.Keyring
	if keys == nil {
		var err error
		if keys, err = keyring.New(migrationCtx, db, vault, keyring.Files{}); err != nil {
			return nil, err
		}
	}
	queue, err := jobs.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	public := http.NewServeMux()
	private := http.NewServeMux()
	metricsModule, err := metricsmodule.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	metricsModule.Register(private, public)
	queue.Observe = metricsModule.Execution
	// The performance layer on Valkey (docs/PERFORMANCE.md): its settings
	// first, as modules below are handed the layer.
	performanceModule, err := performance.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	performanceModule.Register(route("performance", private))
	perf, perfConnection, err := newPerfLayer(migrationCtx, db, vault, opts, performanceModule.Settings)
	if err != nil {
		return nil, err
	}
	if perf != nil {
		// A construction that fails later closes the layer's pools.
		*undo = append(*undo, func() {
			pools := []any{perf.Data}
			if perf.Separate {
				pools = append(pools, perf.Cache)
			}
			for _, p := range pools {
				if c, ok := p.(interface{ Close() error }); ok {
					_ = c.Close()
				}
			}
		})
	}
	performanceModule.Layer, performanceModule.Connection = perf, perfConnection
	// Rate limits beyond sign-in and repeated deliveries, counted for every
	// Core in Valkey and on each Core alone without it.
	limits := &perfcache.Limiter{Layer: perf, Settings: performanceModule.Settings}
	// Changes to people's access end kept copies wherever they are made
	// (perfcache.AccessChanged).
	perfcache.Use(perf)
	a, err := auth.New(migrationCtx, db, vault, setupToken, secure)
	if err != nil {
		return nil, err
	}
	auditModule, err := audit.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	auditModule.Operations = func() []audit.Operation {
		out := []audit.Operation{}
		for _, op := range apimodule.AuthOperationsFor(opts.Edition) {
			out = append(out, audit.Operation{Method: op.Method, Path: op.Path, Title: op.Title})
		}
		return out
	}
	auditModule.Register(private)
	a.Register(public)
	a.RegisterUsers(private)
	a.RegisterSecurity(private, public)
	env := &environments.Module{DB: db, Vault: vault}
	agentModule, err := agents.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	agentModule.Register(route("agents", private), route("agents", public))
	env.AgentTransport = agentModule
	env.AgentCompose = agentModule.Compose
	env.AgentComposeV2 = agentModule.ComposeV2
	env.AgentComposeV3 = agentModule.ComposeV3
	env.AgentStackCommands = agentModule.StackCommands
	env.AgentStackRelocate = agentModule.StackRelocate
	env.AgentComposeTree = agentModule.ComposeTree
	env.AgentComposeTreeV2 = agentModule.ComposeTreeV2
	env.AgentHost = agentModule.Host
	env.AgentHostChange = agentModule.HostChange
	env.AgentStats = agentModule.Stats
	env.AgentAsleep = agentModule.AsleepIn
	kubernetesModule, err := kubernetes.New(migrationCtx, db, env, queue)
	if err != nil {
		return nil, err
	}
	kubernetesModule.Agent = agentModule.Kubernetes
	kubernetesModule.Principals, kubernetesModule.IAMLevel = a.Principals, a.ResourceLevel
	kubernetesModule.Vault, kubernetesModule.HelmBin, kubernetesModule.Secure = vault, os.Getenv("HELM_BIN"), secure
	kubernetesModule.KubectlBin, kubernetesModule.OmnictlBin = os.Getenv("KUBECTL_BIN"), os.Getenv("OMNICTL_BIN")
	env.CloudToken = kubernetesModule.CloudToken
	a.ExtraLevel = kubernetesModule.ExtraLevel
	kubernetesModule.Register(route("kubernetes", private))
	kubernetesModule.RegisterPublic(route("kubernetes", public))
	env.KubernetesHealth = kubernetesModule.Health
	env.Probe = func(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) (string, error) {
		if e.Kind == "kubernetes" {
			return kubernetesModule.Version(ctx, e, c)
		}
		return containers.EngineVersion(ctx, e, c)
	}
	env.Register(route("environments", private))
	registryModule, err := registries.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	registryModule.Register(route("registries", private))
	proxmoxModule, err := proxmox.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	proxmoxModule.Jobs = queue
	proxmoxModule.Register(route("proxmox", private))
	proxmoxModule.RegisterProvisioning(route("proxmox", private), route("proxmox", public))
	// Proxmox Backup Server is part of the Proxmox area and, with the
	// vzdump backups, of the WeRecoverIt edition.
	if has("proxmox") || has("recovery") {
		proxmoxModule.RegisterPBS(private, public)

		if !has("proxmox") {
			proxmoxModule.RegisterBackups(private)
		}
	}
	// Plugins add Integrations pages whose handlers run in Deno like Actions,
	// and API 3 plugins extend Core: alerts, Procedure steps, Resource Sync
	// tables, vulnerability ingress and containment, identity and hooks.
	pluginModule, err := plugins.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	pluginModule.RegisterPublic(route("plugins", public))
	pluginModule.Host.StepUp = a.Recent
	proxmoxModule.Recent = a.Recent
	proxmoxModule.Relay = func(ctx context.Context, environmentID, method, target string, header http.Header, body []byte) (*http.Response, error) {
		return agentModule.Relay(ctx, environmentID, method, target, header, body)
	}
	pluginModule.Host.Session, pluginModule.Host.SessionAlive = auth.SessionOf, a.SessionAlive
	pluginModule.Host.Environment = func(ctx context.Context, id string) error {
		_, _, err := env.Get(ctx, id)
		return err
	}
	pluginModule.Host.SharedValue = func(ctx context.Context, name string) (string, error) {
		values, err := sharedvalues.Resolve(ctx, db, vault, map[string]string{"VALUE": name})
		return values["VALUE"], err
	}
	// Pangolin and Proxmox Backup Server were built in before they became
	// plugins; each plugin reads what was kept from that time.
	pluginModule.Host.Legacy = map[string]string{"wemanageit.pangolin": "pangolin_", "wemanageit.pbs": "pbs_"}
	containerModule := &containers.Module{DB: db, Environments: env, Jobs: queue, RegistryAuth: registryModule.EngineAuth, RemoteDigest: registryModule.RemoteDigest}
	containerModule.Register(route("containers", private))
	if err := containerModule.RecordDeployed(migrationCtx); err != nil {
		return nil, err
	}
	// Each Server's last known state, answered at once and refreshed in
	// the background (docs/CACHE.md).
	stateCache, err := newStateCache(migrationCtx, db, vault, opts)
	if err != nil {
		return nil, err
	}
	containerModule.RegisterState(stateCache)
	pluginModule.Host.DeployContainer = func(ctx context.Context, environmentID string, raw json.RawMessage, out io.Writer) (string, error) {
		var in containers.CreateInput
		if err := json.Unmarshal(raw, &in); err != nil {
			return "", errors.New("The container is not valid")
		}
		return containerModule.ReplaceNow(ctx, environmentID, in, out)
	}
	pluginModule.Host.RemoveContainer = containerModule.RemoveNow
	hostModule, err := hosts.New(migrationCtx, db, env)
	if err != nil {
		return nil, err
	}
	hostModule.OSCheck = agentModule.OSCheck
	hostModule.HostState = containerModule.HostState
	hostModule.Jobs = queue
	hostModule.OSUpdate = agentModule.OSUpdate
	hostModule.Reboot = agentModule.Reboot
	hostModule.Register(route("hosts", private))
	monitorModule, err := monitoring.New(migrationCtx, db, env)
	if err != nil {
		return nil, err
	}
	monitorModule.Register(route("monitoring", private))
	// Asynchronous servers deliver their usage sample with each check-in.
	agentModule.OnCheckin = func(ctx context.Context, id string, at time.Time, snapshot map[string]json.RawMessage) {
		monitorModule.Checkin(ctx, id, at, snapshot["stats"])
		stateFromCheckin(stateCache, id, at, snapshot)
	}
	terminalModule, err := terminals.New(migrationCtx, db, env)
	if err != nil {
		return nil, err
	}
	terminalModule.Agent = agentModule.Terminal
	terminalModule.Secure = secure
	terminalModule.Register(route("terminals", private))
	a.Terminals = terminalModule.Owned
	a.Terminal = terminalModule.Lookup
	// Terminals, attached browsers, consoles and agent terminal sockets
	// share one registry, re-checked with the person's current access.
	live := platform.NewRegistry()
	live.Permits = a.LivePermits
	terminalModule.Live, kubernetesModule.Live, agentModule.Live = live, live, live
	stackModule := &stacks.Module{DB: db, Vault: vault, Environments: env, Jobs: queue, RegistryConfig: registryModule.DockerConfig, RemoteDigest: registryModule.RemoteDigest}
	// Projects deployed with their repository's files on Core's own engine.
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		stackModule.ProjectsDir = filepath.Join(dir, "projects")
	} else {
		stackModule.ProjectsDir = filepath.Join("data", "projects")
	}
	// Working directories adopted Git Stacks keep on Core's own engine.
	for _, dir := range strings.Split(os.Getenv("WMI_STACK_DIRS"), ",") {
		if dir = strings.TrimSpace(dir); dir != "" {
			stackModule.StackDirs = append(stackModule.StackDirs, dir)
		}
	}
	stackModule.Register(route("stacks", private))
	agentModule.RestrictionFindings = stackModule.RestrictionFindings
	gitModule, err := gitmodule.New(migrationCtx, db, vault, queue, env, stackModule)
	if err != nil {
		return nil, err
	}
	gitModule.Register(route("git", private), route("git", public))
	// Git Stack drift reads a Stack's directory through the Server's agent,
	// or directly on Core's own engine.
	gitModule.Probe = func(ctx context.Context, environmentID string, in agentprotocol.StackDriftRequest) (agentprotocol.StackDriftResult, error) {
		e, _, err := env.Get(ctx, environmentID)
		if err != nil {
			return agentprotocol.StackDriftResult{}, errors.New("the Stack's Server was not found")
		}
		switch {
		case strings.HasPrefix(e.Endpoint, "agent://"):
			in.EnvironmentID = ""
			return agentModule.StackDrift(ctx, strings.TrimPrefix(e.Endpoint, "agent://"), in)
		case strings.HasPrefix(e.Endpoint, "unix://"):
			res := stackModule.Probe(in)
			if res.Error != "" {
				return res, errors.New(res.Error)
			}
			return res, nil
		}
		return agentprotocol.StackDriftResult{}, errors.New("the Server is reached through its Docker API, so its files cannot be read; run the agent on it")
	}
	syncModule, err := gitops.New(migrationCtx, db, vault, queue, env, gitModule, stackModule, containerModule)
	if err == nil {
		syncModule.Plugins = pluginModule
	}
	if err != nil {
		return nil, err
	}
	syncModule.Register(route("gitops", private), route("gitops", public))
	fleetModule, err := fleets.New(migrationCtx, db, vault, queue, env, stackModule, gitModule)
	if err != nil {
		return nil, err
	}
	fleetModule.Engine = func(ctx context.Context, id string) (*containers.Engine, error) {
		e, credentials, err := env.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return containers.NewEngine(ctx, e, credentials, env.AgentTransport)
	}
	fleetModule.Pull = containerModule.Pull
	fleetModule.Workloads = func(ctx context.Context, id string) ([]fleets.Manifest, error) {
		objects, err := kubernetesModule.Objects(ctx, id)
		if err != nil {
			return nil, err
		}
		out := make([]fleets.Manifest, 0, len(objects))
		for _, o := range objects {
			meta, _ := o["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			ns, _ := meta["namespace"].(string)
			kind, _ := o["kind"].(string)
			out = append(out, fleets.Manifest{Kind: kind, Name: name, Namespace: ns, Object: o})
		}
		return out, nil
	}
	fleetModule.Register(route("fleets", private))
	kubernetesModule.Policy = func(ctx context.Context, id string, objects []map[string]any) ([]string, error) {
		manifests := make([]fleets.Manifest, 0, len(objects))
		for _, o := range objects {
			meta, _ := o["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			ns, _ := meta["namespace"].(string)
			kind, _ := o["kind"].(string)
			manifests = append(manifests, fleets.Manifest{Kind: kind, Name: name, Namespace: ns, Object: o})
		}
		findings, err := fleetModule.CheckManifests(ctx, id, manifests)
		out := []string{}
		for _, f := range findings {
			out = append(out, strings.TrimPrefix(f.Resource+": "+f.Message, ": "))
		}
		return out, err
	}
	registryModule.Groups = fleetModule.GroupsOf
	stackModule.Policy = fleetModule.ComposePolicy
	lead("fleets", func(ctx context.Context) error { fleetModule.Start(ctx); return nil })
	kubernetesModule.GitID = func(ctx context.Context, repository string) (string, error) {
		if r, err := gitModule.Repository(ctx, repository); err == nil {
			return r.ID, nil
		}
		byName, err := gitModule.RepositoriesByName(ctx)
		if err != nil {
			return "", err
		}
		if r, ok := byName[repository]; ok {
			return r.ID, nil
		}
		return "", errors.New("Git repository not found")
	}
	kubernetesModule.GitFiles = func(ctx context.Context, repository, commit, dir string) (string, map[string][]byte, error) {
		id, err := kubernetesModule.GitID(ctx, repository)
		if err != nil {
			return "", nil, err
		}
		r, c, err := gitModule.Credentials(ctx, id)
		if err != nil {
			return "", nil, err
		}
		return gitmodule.Files(ctx, r, c, commit, dir)
	}
	kubernetesModule.GitHead = func(ctx context.Context, repository string) (string, error) {
		id, err := kubernetesModule.GitID(ctx, repository)
		if err != nil {
			return "", err
		}
		_, sha, err := gitModule.Head(ctx, id)
		return sha, err
	}
	lead("kubernetes", func(ctx context.Context) error { kubernetesModule.Start(ctx); return nil })
	templateModule, err := templates.New(migrationCtx, db, vault, queue, stackModule, fleetModule)
	if err != nil {
		return nil, err
	}
	templateModule.Apply = kubernetesModule.Apply
	templateModule.KubeGate = kubernetesModule.TemplateGate
	templateModule.Delete = kubernetesModule.Delete
	templateModule.Register(route("templates", private))
	// Core add-ons deploy through the templates module, as stacks.
	addonModule, err := addons.New(migrationCtx, db, templateModule, stackModule)
	if err != nil {
		return nil, errors.New("add-on catalog: " + err.Error())
	}
	addonModule.Containers = containerModule.List
	// With Valkey configured, Core shares its state across Cores through it
	// (the add-on's Use for Core setting no longer applies).
	addonModule.CoreValkey = opts.Valkey
	if err := addons.Migrate(migrationCtx, db); err != nil {
		return nil, err
	}
	// OpenBao: Core unseals the add-on when a bao:// read finds it sealed,
	// and checks it every 30 seconds.
	addonModule.Vault = vault
	secretref.Unseal = addonModule.BaoUnseal
	lead("addons", func(ctx context.Context) error { go addonModule.RunOpenBao(ctx, 30*time.Second); return nil })
	addonModule.Register(route("addons", private))
	automationModule, err := automation.New(migrationCtx, db, queue, gitModule, syncModule)
	if err != nil {
		return nil, err
	}
	automationModule.Register(route("automation", private))
	stackModule.Guard = automationModule.Locked
	stackModule.Owner = automationModule.StackOwner
	containerModule.Guard = automationModule.Locked
	gitModule.Guard = automationModule.Locked
	updateModule, err := updates.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	// Updates and alerts decide on what runs now: they read live.
	updateModule.Containers = containerModule.ListLive
	updateModule.Images = func(ctx context.Context, id string) ([]updates.Image, error) {
		list, err := containerModule.Images(ctx, id)
		out := make([]updates.Image, len(list))
		for i, img := range list {
			out[i] = updates.Image{ID: img.ID, Digests: img.Digests}
		}
		return out, err
	}
	updateModule.RemoteDigest = registryModule.RemoteDigest
	updateModule.UpdateContainer = containerModule.PrepareUpdate
	updateModule.UpdateStack = stackModule.PrepareUpdate
	stackModule.RefreshUpdates = updateModule.Refresh
	updateModule.States = func(ctx context.Context, id string, names []string) ([]updates.ContainerState, error) {
		list, err := containerModule.States(ctx, id, names)
		out := make([]updates.ContainerState, len(list))
		for i, s := range list {
			out[i] = updates.ContainerState(s)
		}
		return out, err
	}
	updateModule.TagImage = containerModule.TagImage
	updateModule.Redeploy = func(ctx context.Context, id, kind, target string, services []string) (jobs.Prepared, error) {
		if kind == "stack" {
			return stackModule.PrepareRedeploy(ctx, target, services)
		}
		return containerModule.PrepareRedeploy(ctx, id, target, false)
	}
	updateModule.Services = func(ctx context.Context, id string) ([]string, error) {
		all, err := stackModule.Services(ctx)
		for _, s := range all {
			if s.ID == id {
				names := []string{}
				for _, svc := range s.Services {
					names = append(names, svc.Name)
				}
				return names, err
			}
		}
		return nil, errors.New("Stack not found")
	}
	updateModule.Register(route("updates", private))
	alertModule, err := alerts.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	alertModule.Register(private)
	addonModule.Alert = func(ctx context.Context, open bool, key, environmentID, name, message string) error {
		if !open {
			return alertModule.Resolve(ctx, key, message)
		}
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: alerts.SecretBackend, Level: "critical", EnvironmentID: environmentID, ResourceKind: "container",
			ResourceID: environmentID + "/" + name + "-openbao-1", ResourceName: name + "-openbao-1", Title: "OpenBao is sealed or unreachable", Message: message})
	}
	swarmModule, err := swarm.New(migrationCtx, db, vault, env, queue)
	if err != nil {
		return nil, err
	}
	swarmModule.RegistryConfig = registryModule.DockerConfig
	swarmModule.RegistryAuth = registryModule.EngineAuth
	swarmModule.ContainerDefinition = containerModule.Definition
	swarmModule.Alert = func(ctx context.Context, key, swarmID, name, level, title, message string, raise bool) error {
		if !raise {
			return alertModule.Resolve(ctx, key, message)
		}
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: alerts.SwarmHealth, Level: level, Title: title, Message: message, ResourceKind: "swarm", ResourceID: swarmID, ResourceName: name})
	}
	swarmModule.Register(route("swarm", private))
	proxmoxModule.Alert = func(ctx context.Context, key, cluster, name, level, title, message string, raise bool) error {
		if !raise {
			return alertModule.Resolve(ctx, key, message)
		}
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: proxmox.AlertType(key), Level: level, Title: title, Message: message, ResourceKind: "proxmox", ResourceID: cluster, ResourceName: name})
	}
	proxmoxModule.OpenAlerts = alertModule.OpenKeys
	// Proxmox Backup Server events keep the retired plugin's alert names,
	// so silences and incident rules made for them still match.
	proxmoxModule.EventAlert = func(ctx context.Context, key, kind, level, title, message string, raise bool) error {
		if !raise {
			return alertModule.Resolve(ctx, key, message)
		}
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: plugins.AlertType(proxmox.PBSPlugin, kind), Level: level, Title: title, Message: message, ResourceKind: "proxmox-backup-server"})
	}
	// Backup servers poll with the cluster work, or with recovery in an
	// edition without the Proxmox page.
	lead("proxmox", func(ctx context.Context) error { proxmoxModule.Start(ctx); proxmoxModule.StartPBS(ctx); return nil })
	if !has("proxmox") {
		// WeRecoverIt serves the clusters' vzdump backups and Proxmox
		// Backup Server without the Proxmox area: the inventory poll runs
		// too, as the backups read the guests and storages it finds.
		lead("recovery", func(ctx context.Context) error { proxmoxModule.Start(ctx); proxmoxModule.StartPBS(ctx); return nil })
	}
	a.Notify = func(ctx context.Context, key, level, title, message string, details map[string]string) error {
		return alertModule.Notify(ctx, alerts.Event{Key: key, Type: alerts.Identity, Level: level, Title: title, Message: message, Details: details})
	}
	a.SendMail = func(ctx context.Context, s auth.MailServer, to, subject, body string) error {
		return alertModule.SendMail(ctx, alerts.Destination{Host: s.Host, Port: s.Port, Security: s.Security, Username: s.Username, Password: s.Password, From: s.From, To: []string{to}}, subject, body)
	}
	alertModule.Watch = alerts.Sources{Containers: containerModule.ListLive, Stacks: func(ctx context.Context, id string, rows []map[string]any) ([]alerts.StackHealth, error) {
		list, err := stackModule.Health(ctx, id, rows)
		out := make([]alerts.StackHealth, len(list))
		for i, s := range list {
			out[i] = alerts.StackHealth(s)
		}
		return out, err
	}}
	monitorModule.OnAlert = func(ctx context.Context, t monitoring.Transition) {
		alertModule.UsageChange(ctx, t.EnvironmentID, t.Resource, t.Level, t.Value, t.Threshold)
	}
	updateModule.OnFound = func(ctx context.Context, found []updates.Status) {
		for _, s := range found {
			alertModule.ImageUpdate(ctx, s.EnvironmentID, s.Environment, s.Image, s.RemoteDigest, s.Outdated)
		}
	}
	// Builders run builds and checkouts on server pools or temporary EC2
	// instances; their table must exist before the builds and checkouts
	// migrations that reference it.
	builderModule, err := builders.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	builderModule.IssueKey, builderModule.RevokeKey, builderModule.Online, builderModule.Forget = agentModule.IssueKey, agentModule.RevokeKey, agentModule.Online, agentModule.Forget
	builderModule.PublicURL = func(ctx context.Context) string {
		var public string
		_ = db.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
		return public
	}
	builderModule.Register(route("builders", private))
	checkoutModule, err := checkouts.New(migrationCtx, db, vault, queue, gitModule)
	if err != nil {
		return nil, err
	}
	checkoutModule.Agent = agentModule.Checkout
	checkoutModule.Builders = builderModule
	checkoutModule.Register(route("checkouts", private))
	websiteModule, err := websites.New(migrationCtx, db, gitModule)
	if err != nil {
		return nil, err
	}
	websiteModule.Vault = vault
	websiteModule.Deployer = websites.Deployer{RemoteDigest: registryModule.RemoteDigest, Redeploy: containerModule.RedeployImage, WaitRunning: containerModule.WaitRunning, Remove: containerModule.RemoveNow,
		Compose: containerModule.ComposeService, RedeployService: composeRedeploy(containerModule, stackModule, queue)}
	websiteModule.Previewer = websites.Previewer{Agent: func(ctx context.Context, id string) (string, error) {
		e, _, err := env.Get(ctx, id)
		if err != nil {
			return "", err
		}
		agent, _ := strings.CutPrefix(e.Endpoint, "agent://")
		if agent == e.Endpoint {
			return "", nil
		}
		return agent, nil
	}, Build: agentModule.Build, RegistryConfig: registryModule.DockerConfig, Start: containerModule.StartPreview, State: containerModule.PreviewState,
		Remove: containerModule.RemovePreview, Relay: agentModule.Preview}
	websiteModule.Register(route("websites", private))
	lead("websites", websiteModule.Start)
	buildModule, err := builds.New(migrationCtx, db, vault, queue, gitModule, env)
	if err != nil {
		return nil, err
	}
	buildModule.RegistryConfig = registryModule.DockerConfig
	buildModule.Agent = agentModule.Build
	buildModule.Builders = builderModule
	containerModule.BuildImage = buildModule.Image
	buildModule.Register(route("builds", private))
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	backupModule, err := backups.New(migrationCtx, db, queue, filepath.Join(dataDir, "backups"), version.Version)
	if err != nil {
		return nil, err
	}
	backupModule.Register(private)
	// Backup policies manage their own Procedure and Schedule, so they are
	// created once those tables exist; Procedures reach them through this.
	var policyModule *backuppolicies.Module
	vulnModule, err := vulnerabilities.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	vulnModule.Environments = env
	vulnModule.Packages = agentModule.Packages
	vulnModule.Dir = filepath.Join(dataDir, "vulnerabilities", "work")
	trivy := &vulnscan.Trivy{Binary: os.Getenv("TRIVY_BINARY"), CacheDir: filepath.Join(dataDir, "vulnerabilities", "trivy")}
	if settings, err := vulnModule.Settings(migrationCtx); err == nil {
		trivy.SetRepository(settings.DBRepository)
	}
	vulnModule.Scanner = trivy
	if has("vulnerabilities") {
		queue.Finished = vulnModule.Finished
	}
	// WeSecureIt fixes findings by replacing images and installing host
	// packages only; the hooks into modules an edition does not serve are
	// left unset below (vulnerabilities/edition.go).
	if !opts.Edition.IsFull() {
		vulnModule.Serves = has
	}
	stackModule.Gate = vulnModule.GateCompose
	containerModule.Gate = func(ctx context.Context, e environments.Environment, container, image string, out io.Writer) error {
		if err := fleetModule.ImagePolicy(ctx, e, container, image, out); err != nil {
			return err
		}
		return vulnModule.GateImage(ctx, e, container, image, out)
	}
	buildModule.Gate = vulnModule.GateBuild
	vulnModule.Register(route("vulnerabilities", private))
	// The software inventory indexes the SBOMs vulnerability scans store.
	softwareModule, err := software.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	softwareModule.Scope = vulnModule.ServerScope
	vulnModule.ArtifactSaved = softwareModule.Saved
	softwareModule.Register(route("software", private))
	pluginModule.Host.ExposureChanged = func(ctx context.Context) {
		if err := vulnModule.Reprioritize(context.WithoutCancel(ctx)); err != nil {
			slog.ErrorContext(ctx, "Could not update vulnerability priorities after a plugin's exposure changed", "error", err)
		}
	}
	if has("plugins") {
		vulnModule.Containment = pluginContainment{pluginModule}
	}
	pluginModule.Host.Raise = func(ctx context.Context, plugin string, in plugins.Alert) error {
		e := alerts.Event{Key: in.Key, Type: plugins.AlertType(plugin, in.Type), Level: in.Level, Title: in.Title, Message: in.Message, ResourceKind: "environment", ResourceID: in.EnvironmentID, EnvironmentID: in.EnvironmentID}
		if in.EnvironmentID == "" {
			e.ResourceKind = ""
		}
		return alertModule.Raise(ctx, e)
	}
	pluginModule.Host.Resolve = alertModule.Resolve
	pluginModule.Host.RestorePlan = func(ctx context.Context, id string) (any, error) { return policyModule.Plan(ctx, id) }
	pluginModule.Host.BackupState = func(ctx context.Context, servers []string) (any, error) {
		return backuppolicies.CoverageOf(ctx, policyModule, servers)
	}
	pluginModule.Host.AppBackups = func(ctx context.Context, apps []pluginkit.App) (any, error) {
		return backuppolicies.AppBackups(ctx, policyModule, apps)
	}
	pluginModule.Host.RunRestore = func(ctx context.Context, id, digest, confirm string, out io.Writer) (any, error) {
		return policyModule.RunPlanNow(ctx, id, digest, confirm, out)
	}
	webViewModule, err := webviews.New(migrationCtx, db, env)
	if err != nil {
		return nil, err
	}
	webViewModule.Containers = containerModule.List
	// Pangolin routes reach containers through plugins' exposure evidence.
	webViewModule.Ingress = func(ctx context.Context) (map[string]string, error) {
		workloads, _, err := pluginModule.Exposure(ctx)
		out := map[string]string{}
		for k, in := range workloads {
			if in.Level != "private" {
				out[k] = in.Detail
			}
		}
		return out, err
	}
	webViewModule.Register(route("webviews", private))
	// Status: uptime monitors of services and WeManageIt's own resources.
	uptimeModule, err := uptime.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	// Uptime Kuma imports run as executions that call the API in process.
	uptimeModule.Jobs = queue
	uptimeModule.API = private
	uptimeModule.StepUp = a.Recent
	// Monitors of what the edition does not serve (stacks, Kubernetes,
	// Swarm, containers on Servers) cannot be created or changed to.
	if !opts.Edition.IsFull() {
		uptimeModule.Serves = has
	}
	uptimeModule.Register(route("uptime", private))
	uptimeModule.RegisterPublic(route("uptime", public))
	// Exposure through ingress comes from plugins (Pangolin).
	if has("plugins") {
		vulnModule.Ingress = func(ctx context.Context) (vulnerabilities.IngressEvidence, error) {
			workloads, incomplete, err := pluginModule.Exposure(ctx)
			out := vulnerabilities.IngressEvidence{Workloads: map[string]vulnerabilities.Ingress{}, Incomplete: incomplete}
			for k, in := range workloads {
				out.Workloads[k] = vulnerabilities.Ingress{Level: in.Level, Detail: in.Detail, Source: in.Source, AsOf: in.AsOf, Stale: in.Stale}
			}
			return out, err
		}
	}
	procedureModule, err := procedures.New(migrationCtx, db, vault, queue, func(ctx context.Context, action, id, image string) (jobs.Prepared, error) {
		switch {
		case strings.HasPrefix(action, "git."):
			return gitModule.PrepareProcedure(ctx, id, strings.TrimPrefix(action, "git."))
		case strings.HasPrefix(action, "compose."):
			return stackModule.PrepareProcedure(ctx, id, strings.TrimPrefix(action, "compose."))
		case strings.HasPrefix(action, "checkout."):
			return checkoutModule.PrepareProcedure(ctx, id, strings.TrimPrefix(action, "checkout."))
		case action == "build.run":
			return buildModule.PrepareProcedure(ctx, id)
		case action == "image.updates":
			return updateModule.PrepareProcedure(ctx, id)
		case action == "database.backup":
			return backupModule.PrepareProcedure(ctx)
		case action == "backup.run":
			return policyModule.PrepareProcedure(ctx, id)
		case action == "backup.verify":
			return policyModule.PrepareVerify(ctx, id)
		case action == "backup.replicate":
			return policyModule.PrepareReplicate(ctx, id)
		case action == "backup.restoretest":
			return policyModule.PrepareProcedureRestoreTest(ctx, id)
		case action == "vulnerability.scan":
			return vulnModule.PrepareProcedure(ctx, id)
		case strings.HasPrefix(action, "plugin:"):
			return pluginModule.PrepareProcedure(ctx, action, id)
		default:
			return containerModule.PrepareProcedurePull(ctx, id, image)
		}
	})
	if err != nil {
		return nil, err
	}
	procedureModule.Targets = func(ctx context.Context) ([]procedures.Target, error) {
		out, err := checkoutModule.Targets(ctx)
		if err != nil {
			return nil, err
		}
		more, err := buildModule.Targets(ctx)
		if err != nil {
			return nil, err
		}
		database, err := backupModule.Targets(ctx)
		if err != nil {
			return nil, err
		}
		policies, err := policyModule.Targets(ctx)
		if err != nil {
			return nil, err
		}
		repositories, err := policyModule.RepositoryTargets(ctx)
		if err != nil {
			return nil, err
		}
		policies = append(policies, repositories...)
		// Steps plugins add run on the targets their plugin lists.
		steps, err := pluginModule.ProcedureTargets(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range steps {
			policies = append(policies, procedures.Target{ID: s.ID, Name: s.Name, Kind: s.Kind, Tags: []string{}})
		}
		// Actions, with their Resources tags for tag filters.
		rows, err := db.Query(ctx, `SELECT a.id::text,a.name,'action',COALESCE(md.tags,'{}') FROM actions a
 LEFT JOIN resource_metadata md ON md.kind='action' AND md.id=a.id::text ORDER BY a.name`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var actionTargets []procedures.Target
		for rows.Next() {
			var t procedures.Target
			if err = rows.Scan(&t.ID, &t.Name, &t.Kind, &t.Tags); err != nil {
				return nil, err
			}
			actionTargets = append(actionTargets, t)
		}
		return append(append(append(append(out, more...), database...), policies...), actionTargets...), rows.Err()
	}
	// A standalone edition runs only the steps of modules it serves: in
	// WeRecoverIt, the backup steps and Core's database backup
	// (procedures/edition.go).
	if !opts.Edition.IsFull() {
		procedureModule.Serves = has
	}
	procedureModule.Register(private, public)
	scheduleModule, err := schedules.New(migrationCtx, db, queue, procedureModule.PrepareSchedule)
	if err != nil {
		return nil, err
	}
	scheduleModule.Register(private)
	policyModule, err = backuppolicies.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	policyModule.Agent = agentModule.Backup
	policyModule.RunEnded = metricsModule.BackupRun
	policyModule.Online = agentModule.Online
	policyModule.RecentSignIn = a.Recent
	// WeRecoverIt has no backup gate (nothing it runs consults it) and no
	// new shared values for repositories (backuppolicies/edition.go).
	if !opts.Edition.IsFull() {
		policyModule.Serves = has
	}
	policyModule.Notify = func(ctx context.Context, n backuppolicies.Notice) {
		kind := map[string]string{"run": alerts.BackupRun, "maintenance": alerts.BackupMaintenance}[n.Kind]
		e := alerts.Event{Key: n.Key, Type: kind, Level: n.Level, EnvironmentID: n.EnvironmentID, ResourceKind: "environment", ResourceID: n.EnvironmentID,
			ResourceName: n.Server, Title: n.Title, Message: n.Message, Details: n.Details}
		var err error
		switch n.State {
		case "raise":
			err = alertModule.Raise(ctx, e)
		case "resolve":
			err = alertModule.Resolve(ctx, n.Key, n.Message)
		default:
			err = alertModule.Notify(ctx, e)
		}
		if err != nil {
			slog.ErrorContext(ctx, "Backup notification failed", "key", n.Key, "error", err)
		}
	}
	updateModule.BackupGate = func(ctx context.Context, environmentID, kind, target string) (bool, bool, string, error) {
		res, err := policyModule.Gate(ctx, environmentID, kind, target)
		return res.Passed, res.Blocked, res.Message, err
	}
	if has("backuppolicies") {
		vulnModule.BackupGate = updateModule.BackupGate
	}
	hostModule.BackupGate = updateModule.BackupGate
	policyModule.Inventory = func(ctx context.Context, id string) ([]map[string]any, []map[string]any, error) {
		list, err := containerModule.List(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		volumes, err := containerModule.VolumeList(ctx, id)
		return list, volumes, err
	}
	// The backup gate decides whether an update may go ahead, so it reads
	// the engine now: the state cache may still hold a list taken before
	// the container was created (another module, such as Databases or the
	// Firewall, may have read it moments earlier).
	policyModule.LiveInventory = func(ctx context.Context, id string) ([]map[string]any, []map[string]any, error) {
		list, err := containerModule.ListLive(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		volumes, err := containerModule.VolumeListLive(ctx, id)
		return list, volumes, err
	}
	policyModule.Register(route("backuppolicies", private))
	// Remediation runs act through the modules that own each change.
	vulnModule.Redeploy = func(ctx context.Context, env environments.Environment, t vulnerabilities.Target, pull bool, out io.Writer) error {
		var p jobs.Prepared
		var err error
		switch {
		case t.Kind == "stack" && pull:
			p, err = stackModule.PrepareUpdate(ctx, t.StackID, t.Services)
		case t.Kind == "stack":
			p, err = stackModule.PrepareRedeploy(ctx, t.StackID, t.Services)
		default:
			p, err = containerModule.PrepareRedeploy(ctx, env.ID, t.Name, pull)
		}
		if err != nil {
			return err
		}
		return queue.RunNow(ctx, p, out)
	}
	if has("builds") {
		vulnModule.RunBuild = func(ctx context.Context, id string, out io.Writer) error {
			p, err := buildModule.PrepareProcedure(ctx, id)
			if err != nil {
				return err
			}
			return queue.RunNow(ctx, p, out)
		}
	}
	// Fix candidates: registries say what newer images exist; checks pull
	// them, and plans recreate containers with them.
	vulnModule.RemoteDigest, vulnModule.RemoteTags = registryModule.RemoteDigest, registryModule.RemoteTags
	vulnModule.Pull, vulnModule.ReplaceImage, vulnModule.RemoveContainer = containerModule.Pull, containerModule.ReplaceImage, containerModule.RemoveNow
	// Saved stacks are changed in place; stacks Git owns get a merge request.
	// Editions without Stacks (WeSecureIt) leave Compose projects to a
	// person: these hooks stay unset there.
	vulnStack := func(ctx context.Context, environmentID, project string) (vulnerabilities.StackFile, error) {
		var id string
		if err := db.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, environmentID, project).Scan(&id); err != nil {
			return vulnerabilities.StackFile{}, errors.New(project + " is not a saved stack")
		}
		s, err := stackModule.WebhookTarget(ctx, id)
		if err != nil {
			return vulnerabilities.StackFile{}, err
		}
		out := vulnerabilities.StackFile{ID: s.ID, Name: s.Name, EnvironmentID: s.EnvironmentID, Definition: s.Definition, Version: s.Version, HostFiles: s.Configuration.Source == "host"}
		o, err := automationModule.StackOwner(ctx, environmentID, project, s.Definition)
		if err != nil {
			return out, err
		}
		if o != nil {
			out.Owner = &vulnerabilities.GitOwner{Kind: o.Kind, ID: o.ID, Name: o.Name, RepositoryID: o.ID, Repository: o.Repository, URL: o.URL, Branch: o.Branch, Path: o.Path}
			if o.Kind == "sync" {
				_ = db.QueryRow(ctx, `SELECT repository_id::text FROM gitops_syncs WHERE id::text=$1`, o.ID).Scan(&out.Owner.RepositoryID)
			}
		}
		return out, nil
	}
	if has("stacks") {
		vulnModule.Stack, vulnModule.SaveStack = vulnStack, stackModule.RefreshDefinition
	}
	vulnReadGit := func(ctx context.Context, repositoryID, path string) ([]byte, error) {
		r, c, err := gitModule.Credentials(ctx, repositoryID)
		if err != nil {
			return nil, err
		}
		t, err := gitmodule.OpenTree(ctx, r, c, "")
		if err != nil {
			return nil, err
		}
		defer t.Close()
		return t.ReadBytes(path, gitmodule.MaxFile)
	}
	vulnProposeGit := func(ctx context.Context, repositoryID, branch string, files map[string][]byte, title, description string) (vulnerabilities.GitChange, error) {
		c, err := gitModule.Propose(ctx, repositoryID, branch, files, title, description)
		return vulnerabilities.GitChange{Branch: c.Branch, Commit: c.Commit, URL: c.URL, Request: c.Request, Note: c.Note}, err
	}
	if has("git") {
		vulnModule.ReadGitFile, vulnModule.ProposeGit = vulnReadGit, vulnProposeGit
	}
	// App and plugin updates go through plugins.
	if has("plugins") {
		vulnModule.Apps = pluginApps{pluginModule}
	}
	// A server's own packages: candidates, exact installs, service restarts
	// and server restarts through its agent.
	vulnModule.OSCandidates, vulnModule.OSInstall = agentModule.OSCandidates, agentModule.OSInstall
	vulnModule.OSProcesses, vulnModule.OSRestart = agentModule.OSProcesses, agentModule.OSRestart
	vulnModule.HostBoot, vulnModule.Restart = hostModule.BootTime, hostModule.Restart
	vulnModule.OSProcessesNow = agentModule.OSProcessesUsing
	vulnModule.OSUpdate = agentModule.OSUpdate
	if has("backuppolicies") {
		vulnModule.Backup = func(ctx context.Context, environmentID string, maxAge time.Duration, runFirst bool, out io.Writer) (vulnerabilities.BackupEvidence, error) {
			policy, name, run, at, ran, err := policyModule.Recent(ctx, environmentID, maxAge, runFirst, out)
			return vulnerabilities.BackupEvidence{PolicyID: policy, Policy: name, RunID: run, FinishedAt: at, Ran: ran}, err
		}
	}
	vulnModule.Procedure = func(ctx context.Context, id string) (jobs.Prepared, error) {
		p, _, err := procedureModule.PrepareSchedule(ctx, id)
		return p, err
	}
	hostModule.Procedure = vulnModule.Procedure
	// Guest updates act through the agent in a guest, by its server.
	agentOf := func(ctx context.Context, id string) (string, error) {
		e, _, err := env.Get(ctx, id)
		if err != nil {
			return "", errors.New("Server unavailable")
		}
		agent, ok := strings.CutPrefix(e.Endpoint, "agent://")
		if !ok {
			return "", errors.New("The server is not managed by a WeManageIt agent")
		}
		return agent, nil
	}
	proxmoxModule.BackupGate = updateModule.BackupGate
	// A node's configuration copy goes to the Git repository an
	// administrator picked; the directory it owns is replaced each time.
	proxmoxModule.GitCopy = func(ctx context.Context, repositoryID, dir string, files map[string][]byte, message string) (string, error) {
		r, c, err := gitModule.Credentials(ctx, repositoryID)
		if err != nil {
			return "", err
		}
		sha, _, err := gitmodule.Commit(ctx, r, c, []string{dir}, files, message, "WeManageIt", "proxmox@wemanageit")
		return sha, err
	}
	proxmoxModule.PackageCheck = func(ctx context.Context, id string) (string, []string, bool, error) {
		agent, err := agentOf(ctx, id)
		if err != nil {
			return "", nil, false, err
		}
		c, err := agentModule.OSCheck(ctx, agent)
		if err == nil && c.Error != "" {
			err = errors.New(c.Error)
		}
		names := []string{}
		for _, u := range c.Updates {
			names = append(names, u.Name)
		}
		return c.Family, names, c.RebootRequired, err
	}
	proxmoxModule.PackageUpgrade = func(ctx context.Context, id, family string, packages []string, out io.Writer) error {
		agent, err := agentOf(ctx, id)
		if err != nil {
			return err
		}
		return agentModule.OSUpdate(ctx, agent, family, packages, out)
	}
	// Provisioning runs scripts on nodes and guests through their Servers'
	// agents (Host Scripts) and makes agent install commands for new guests.
	proxmoxModule.HostAgent = func(ctx context.Context, id string) bool {
		agent, err := agentOf(ctx, id)
		if err != nil {
			return false
		}
		s := agentModule.HostScriptState(ctx, agent)
		return s.Agent && s.Online && s.Enabled
	}
	proxmoxModule.HostRun = func(ctx context.Context, id, script string, timeout int) (int, string, error) {
		agent, err := agentOf(ctx, id)
		if err != nil {
			return -1, "", err
		}
		// Output up to the agent's limit is kept whole; past it the answer
		// is an explicit refusal (proxmox.ErrOutputTruncated) with the tail,
		// never a silently shortened capture.
		var out []byte
		exit, truncated := -1, false
		err = agentModule.HostScript(ctx, agent, agentprotocol.HostScript{Interpreter: "sh", Script: script, SHA256: agentprotocol.HostScriptSHA256(script),
			RunAs: "root", TimeoutSeconds: timeout, MaxOutput: agentprotocol.HostScriptMaxOutput}, func(e agentprotocol.HostScriptEvent) {
			switch e.Event {
			case "output":
				if len(out) < agentprotocol.HostScriptMaxOutput {
					out = append(out, e.Output...)
				}
			case "truncated":
				truncated = true
			case "exit":
				exit = e.ExitCode
				if e.Truncated {
					truncated = true
					out = e.Tail
				}
			}
		})
		if err == nil && truncated {
			err = proxmox.ErrOutputTruncated
		}
		return exit, string(out), err
	}
	// Guest consoles open as terminal sessions; the fallback runs pct enter
	// or qm terminal through the node's Server agent.
	proxmoxModule.ServerTerminalAllowed = terminalModule.ServerAllowed
	proxmoxModule.OpenTerminal = func(r *http.Request, name, via, serverID string, backend terminal.Session, check func(context.Context) error) (any, error) {
		info, err := terminalModule.Adopt(r, terminals.External{Name: name, Target: "proxmox-guest", Via: via, Backend: backend, Check: check, ServerID: serverID})
		var refused *terminals.RefusedError
		if errors.As(err, &refused) {
			return nil, &proxmox.TerminalRefused{Message: refused.Message}
		}
		return info, err
	}
	proxmoxModule.HostTerminal = func(ctx context.Context, id string, command []string, cols, rows int) (terminal.Session, error) {
		agent, err := agentOf(ctx, id)
		if err != nil {
			return nil, err
		}
		return agentModule.Terminal(ctx, agent, terminal.Spec{Mode: "shell", Command: command, Cols: cols, Rows: rows})
	}
	if proxmoxModule.Hooks == nil {
		proxmoxModule.Hooks = map[string]proxmox.StepHook{}
	}
	// The inventory links a guest to its Server by the machine identity the
	// agent reads, which needs Host Management on.
	agentModule.EnableHost = func(ctx context.Context, tx pgx.Tx, id string) error {
		_, err := tx.Exec(ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true) ON CONFLICT(environment_id) DO NOTHING`, id)
		return err
	}
	proxmoxModule.Hooks["wemanageit.agent"] = proxmox.StepHook{Label: "WeManageIt agent", Module: "agents", Provides: []string{"agent.install"},
		Run: func(ctx context.Context, actor platform.User, g proxmox.GuestVars) (map[string]string, error) {
			command, err := agentModule.InstallCommand(ctx, actor, agents.InstallRequest{Name: g.Name, Method: "systemd", Hours: 24, HostManagement: true, HostScripts: true, Terminal: true, EnableHost: true})
			if err != nil {
				return nil, err
			}
			return map[string]string{"agent.install": command}, nil
		}}
	proxmoxModule.WindowsInstall = func(ctx context.Context, actor platform.User, name string) (string, error) {
		return agentModule.InstallCommand(ctx, actor, agents.InstallRequest{Name: name, Method: "windows", Hours: 24, HostManagement: true, HostScripts: true, Terminal: true, OSUpdates: true, EnableHost: true})
	}
	proxmoxModule.Reachable = func(ctx context.Context, id string) bool {
		agent, err := agentOf(ctx, id)
		return err == nil && agentModule.Online(ctx, agent)
	}
	vulnModule.Notify = func(ctx context.Context, key, title, message string) error {
		return alertModule.Notify(ctx, alerts.Event{Key: key, Type: alerts.VulnerabilityReport, Level: "info", Title: title, Message: message})
	}
	// Flows start after Actions, which run their steps; webhooks reach them
	// through this variable.
	var flowModule *flows.Module
	hooks, err := webhooks.New(migrationCtx, db, vault, queue, gitModule, func(ctx context.Context, t webhooks.Trigger, commit string, actor platform.User) (jobs.Prepared, []webhooks.Guard, error) {
		switch t.Action {
		case "git.sync", "git.deploy", "stack.refresh":
			p, v, e := gitModule.PrepareWebhook(ctx, t.RepositoryID, t.Action, commit, t.TargetID, actor)
			var guards []webhooks.Guard
			if t.Action == "stack.refresh" {
				guards = append(guards, webhooks.Guard{Table: "stacks", ID: t.TargetID, Version: v})
			}
			return p, guards, e
		case "stack.deploy":
			s, e := stackModule.WebhookTarget(ctx, t.TargetID)
			if e != nil {
				return jobs.Prepared{}, nil, e
			}
			p, e := stackModule.PreparePush(ctx, t.TargetID, commit, true)
			return p, []webhooks.Guard{{Table: "stacks", ID: t.TargetID, Version: s.Version}}, e
		case "build.run":
			p, v, e := buildModule.PrepareWebhook(ctx, t.TargetID, t.RepositoryID, commit, actor)
			return p, []webhooks.Guard{{Table: "builds", ID: t.TargetID, Version: v}}, e
		case "checkout.pull":
			p, v, e := checkoutModule.PrepareWebhook(ctx, t.TargetID, t.RepositoryID, commit)
			return p, []webhooks.Guard{{Table: "checkouts", ID: t.TargetID, Version: v}}, e
		case "procedure.run":
			// Both run as the trigger's owner, so unreviewed changes are
			// refused (and recorded as a blocked delivery).
			p, v, e := procedureModule.PrepareWebhook(ctx, t.TargetID, actor)
			return p, []webhooks.Guard{{Table: "procedures", ID: t.TargetID, Version: v}}, e
		case "flow.run":
			p, v, e := flowModule.PrepareWebhook(ctx, t.TargetID, actor)
			return p, []webhooks.Guard{{Table: "flows", ID: t.TargetID, Version: v}}, e
		default:
			p, v, e := syncModule.PrepareWebhook(ctx, t.TargetID, t.RepositoryID, t.Action, commit, t.PlanDigest, actor)
			return p, []webhooks.Guard{{Table: "gitops_syncs", ID: t.TargetID, Version: v, Digest: t.PlanDigest}}, e
		}
	})
	if err != nil {
		return nil, err
	}
	hooks.Defer = automationModule.Defer
	hooks.Limits = limits
	hooks.BuildTarget = buildModule.ValidWebhookTarget
	hooks.CheckoutTarget = checkoutModule.ValidWebhookTarget
	hooks.Register(route("webhooks", private), route("webhooks", public))
	actionModule, err := actions.New(migrationCtx, db, vault, queue, sync.OnceValues(apimodule.TypeScript))
	if err != nil {
		return nil, err
	}
	// Container runtimes run on Docker servers with registry credentials.
	actionModule.Engine = func(ctx context.Context, id string) (*containers.Engine, error) {
		e, credentials, err := env.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return containers.NewEngine(ctx, e, credentials, env.AgentTransport)
	}
	actionModule.Pull = containerModule.Pull
	wireHostScripts(actionModule, agentModule, fleetModule)
	actionModule.CodebaseDir = filepath.Join(dataDir, "actions", "codebases")
	actionModule.Register(route("actions", private))
	if flowModule, err = flows.New(migrationCtx, db, vault, queue, actionModule); err != nil {
		return nil, err
	}
	flowModule.Register(route("flows", private))
	flowModule.RegisterPublic(route("flows", public))
	// Service logs and workers that run Actions over HTTPS.
	serviceLogs, err := servicelogs.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	serviceLogs.Vault = vault
	serviceLogs.Register(private)
	// Traces of requests, executions and outbound HTTP, and service logs,
	// go to an OpenTelemetry collector when an administrator turns it on.
	otelModule, err := opentelemetry.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	otelModule.Register(private)
	serviceLogs.Export = func(l servicelogs.Line) {
		otelModule.Tracer.Log(context.Background(), l.At, l.Level, l.Source, l.Message)
	}
	queue.Trace = func(ctx context.Context, kind, id string) (context.Context, func(string)) {
		ctx, span := otelModule.Tracer.Start(ctx, "execution "+kind, tracing.Internal)
		span.Set("wmi.execution.id", id)
		span.Set("wmi.execution.kind", kind)
		return ctx, func(state string) {
			span.Set("wmi.execution.state", state)
			if state != "succeeded" {
				span.Fail("Execution " + state)
			}
			span.End()
		}
	}
	// Critical failures of Core and its workers become Instance health
	// alerts.
	healthModule, err := health.New(migrationCtx, db, queue)
	if err != nil {
		return nil, err
	}
	healthModule.Raise, healthModule.Resolve, healthModule.Notify = alertModule.Raise, alertModule.Resolve, alertModule.Notify
	healthModule.DataDir = dataDir
	healthModule.Register(private)
	workerModule, err := workers.New(migrationCtx, db, vault, queue, actionModule, serviceLogs)
	if err != nil {
		return nil, err
	}
	workerModule.StartAction = func(ctx context.Context, u platform.User, actionID string, args map[string]any) (string, error) {
		start, _, err := actionModule.PrepareScheduled(ctx, actionID, args, true)
		if err != nil {
			return "", err
		}
		tx, err := db.Begin(ctx)
		if err != nil {
			return "", err
		}
		defer tx.Rollback(ctx)
		job, _, err := start(ctx, tx, u, true)
		if err != nil {
			return "", err
		}
		return job, tx.Commit(ctx)
	}
	workerModule.Register(route("workers", private), route("workers", public))
	// Full-code apps build on Core, in a temporary directory, and run their
	// backends as Actions.
	appsDir := filepath.Join(os.TempDir(), "wemanageit-apps")
	if err = os.MkdirAll(appsDir, 0o700); err != nil {
		return nil, err
	}
	appModule, err := apps.New(migrationCtx, db, vault, queue, actionModule, appsDir)
	if err != nil {
		return nil, err
	}
	appModule.Protect = a.Protect
	appModule.Guests, appModule.IsGuest = a.GuestAccess, a.IsGuest
	appModule.GuestProviders = func(ctx context.Context, ids []string) any { return a.GuestProviders(ctx, ids) }
	appModule.PrepareScript, appModule.PrepareFlow = actionModule.PrepareScheduled, flowModule.PrepareScheduled
	appModule.Outcome = func(ctx context.Context, ref string) (string, string, json.RawMessage) {
		return runOutcome(ctx, queue, actionModule, flowModule, ref)
	}
	appModule.Register(route("apps", private), route("apps", public))
	pluginModule.Deno = func() string { return actionModule.Deno }
	pluginModule.Host.PublicURL = actionModule.PublicURL
	pluginModule.DenoDir = actionModule.DenoDir
	// Handlers call the operations their plugin declares, through the same
	// address as Actions, and relay through agents to hosts they declare.
	pluginModule.APIBase = func() string { return actionModule.APIBase }
	pluginModule.Operations = sync.OnceValue(func() []plugins.Operation {
		var out []plugins.Operation
		for _, op := range apimodule.OperationsFor(opts.Edition) {
			out = append(out, plugins.Operation{Name: op.Name, Method: op.Method, Path: op.Path, Title: op.Title, Access: op.Access})
		}
		return out
	})
	pluginModule.Agents = agentModule
	pluginModule.Register(route("plugins", private))
	a.PluginTokens = pluginModule.VerifyToken
	scheduleModule.PrepareFlow = func(ctx context.Context, id string, args map[string]any, loose bool) (schedules.Starter, int, error) {
		start, v, err := flowModule.PrepareScheduled(ctx, id, args, loose)
		return start, v, err
	}
	hooks.PrepareAction = func(ctx context.Context, id string, p webhooks.Push) (webhooks.Start, []webhooks.Guard, error) {
		// The Action gets the inputs it has of these; the rest keep their
		// defaults.
		start, v, err := actionModule.PrepareScheduled(ctx, id, map[string]any{"commit": p.Commit, "branch": p.Branch, "repository": p.Repository}, true)
		if err != nil {
			return nil, nil, err
		}
		return func(ctx context.Context, tx pgx.Tx, u platform.User) (string, error) {
			job, _, err := start(ctx, tx, u, true)
			return job, err
		}, []webhooks.Guard{{Table: "actions", ID: id, Version: v}}, nil
	}
	scheduleModule.PrepareAction = func(ctx context.Context, id string, args map[string]any, loose bool) (schedules.Starter, int, error) {
		start, v, err := actionModule.PrepareScheduled(ctx, id, args, loose)
		return start, v, err
	}
	scheduleModule.PrepareProcedure = func(ctx context.Context, id string, args map[string]any, loose bool) (schedules.Starter, int, error) {
		start, v, err := procedureModule.PrepareScheduled(ctx, id, args, loose)
		return start, v, err
	}
	procedureModule.Alert = alertModule.Raise
	scheduleModule.Result = actionModule.Result
	scheduleModule.Follow = func(ctx context.Context, ref string) (string, string) {
		return followRun(ctx, queue, actionModule, flowModule, ref)
	}
	actionModule.PrepareFlow = flowModule.PrepareCall
	a.RunTokens, a.RunTokenCaps = actionModule.VerifyToken, actionModule.TokenCaps
	// Operations and API key scopes are the edition's part of the catalog
	// (the whole catalog in the full edition).
	a.Operations = func() []auth.Operation { return apimodule.AuthOperationsFor(opts.Edition) }
	// API key scopes come from the catalog (one model for every module).
	a.ScopeOf, a.ExplicitScopes, a.ValidScope = apimodule.ScopeOf, apimodule.ExplicitScopes, apimodule.ValidScopeFor(opts.Edition)
	proxmoxModule.ScopeOf, proxmoxModule.ExplicitScopes, proxmoxModule.CanExecute = apimodule.ScopeOf, apimodule.ExplicitScopes, a.CanExecute
	// GET /api/auth/status names the edition before sign-in.
	a.Edition = opts.Edition
	// Executions queued through a permission or right are checked again
	// when they start.
	queue.Delegated = func(ctx context.Context, user, grant string) bool {
		if ok, known := flowModule.TenantPermits(ctx, user, grant); known {
			return ok
		}
		return a.Permits(ctx, user, grant)
	}
	actionModule.Permits, appModule.Permits = a.Permits, a.Permits
	resourceModule, err := resources.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	resourceModule.Containers = containerModule.List
	resourceModule.Services = stackModule.Services
	resourceModule.Sites = func(ctx context.Context, u platform.User, q string, limit int) ([]resources.Result, error) {
		sites, err := websiteModule.Search(ctx, u, q, limit)
		out := make([]resources.Result, 0, len(sites))
		for _, s := range sites {
			where := s.Repository
			if len(s.Domains) > 0 {
				where = strings.Join(s.Domains, ", ")
			}
			out = append(out, resources.Result{Kind: "website", ID: s.ID, Name: s.Name, Context: where})
		}
		return out, err
	}
	resourceModule.Asleep = agentModule.Asleep
	resourceModule.Backups = func(ctx context.Context) (int, int, int, error) {
		s, err := policyModule.Status(ctx)
		return s.Policies, s.Attention, s.Failing, err
	}
	resourceModule.Register(private)
	// Search: one index of everything, every query scoped to the caller.
	searchModule, err := search.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	searchModule.Containers = containerModule.List
	searchModule.Services = stackModule.Services
	searchModule.ContainerLogs = containerModule.TailLines
	searchModule.CanRun = a.Can
	searchModule.Live = a.LivePermits
	searchModule.Legacy = resourceModule.Search
	searchModule.RegisterTextSource(softwareModule.TextSource(a.CanReadPath))
	searchModule.Annotate(softwareModule.Annotate, "sbom")
	searchModule.RunPluginOn = func(ctx context.Context, plugin, connection, handler string, args map[string]any) (json.RawMessage, error) {
		res, err := pluginModule.RunOn(ctx, plugin, connection, handler, args)
		if err == nil && res.Error != "" {
			err = errors.New(res.Error)
		}
		return res.Result, err
	}
	searchModule.PluginConnections = func(ctx context.Context, plugin string) []search.PluginConnection {
		list, err := pluginModule.InstanceConnections(ctx, plugin)
		if err != nil {
			return nil
		}
		out := make([]search.PluginConnection, 0, len(list))
		for _, c := range list {
			out = append(out, search.PluginConnection{ID: c.ID, Name: c.Name})
		}
		return out
	}
	searchModule.RunPlugin = func(ctx context.Context, plugin, handler string, args map[string]any) (json.RawMessage, error) {
		res, err := pluginModule.Run(ctx, plugin, handler, args)
		if err == nil && res.Error != "" {
			err = errors.New(res.Error)
		}
		return res.Result, err
	}
	pluginModule.Host.SearchUpsert = func(ctx context.Context, plugin, typ string, raw json.RawMessage) error {
		var docs []search.PluginDoc
		if err := json.Unmarshal(raw, &docs); err != nil {
			return errors.New("search.upsert takes a type and a list of documents")
		}
		// A workspace connection's documents carry its workspace, whatever
		// the plugin sent.
		for i := range docs {
			docs[i].Workspace = plugins.ConnectionWorkspace(ctx)
		}
		return searchModule.PluginUpsert(ctx, plugin, typ, docs)
	}
	pluginModule.Host.SearchRemove = searchModule.PluginRemove
	// Start registers Core's types, which queues them for indexing; an
	// edition without search keeps no index.
	if has("search") {
		searchModule.Start()
	}
	searchModule.RegisterRoutes(route("search", private))
	auditModule.QueryFilter = searchModule.AuditQuery
	// The index is kept on the active Core.
	lead("search", func(ctx context.Context) error { go searchModule.Run(ctx); return nil })
	// Workspaces extend the Action, Procedure and Schedule tables, so they
	// start after those modules.
	workspaceModule, err := workspaces.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	workspaceModule.Secure = secure
	// A workspace's error handler is an Action run like a Schedule's.
	workspaceModule.PrepareErrorHandler = func(ctx context.Context, actionID string, args map[string]any) (workspaces.ErrorStarter, error) {
		start, _, err := actionModule.PrepareScheduled(ctx, actionID, args, true)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, tx pgx.Tx, u platform.User) (string, error) {
			job, _, err := start(ctx, tx, u, true)
			return job, err
		}, nil
	}
	workspaceModule.Register(route("workspaces", private))
	actionModule.Saved = workspaceModule.Saved
	// Procedures run Actions as steps.
	procedureModule.PrepareAction = actionModule.PrepareRun
	procedureModule.MayTarget = func(ctx context.Context, userID, action, target string) bool {
		method, path, body := procedureStepOperation(action, target)
		if path == "" {
			// Steps with no single direct operation (plugin steps) stay
			// with active administrators (Permits holds every grant for them).
			return a.Permits(ctx, userID, "role:admin")
		}
		return a.UserCan(ctx, userID, method, path, body)
	}
	actionModule.Deleted = workspaceModule.Deleted
	flowModule.Saved, flowModule.Deleted = workspaceModule.FlowSaved, workspaceModule.FlowDeleted
	actionModule.Trash, procedureModule.Trash, scheduleModule.Trash, flowModule.Trash = workspaces.Trash, workspaces.Trash, workspaces.Trash, workspaces.Trash
	appModule.Trash = workspaces.Trash
	// Connection resources are workspace items; Actions, Flow steps and
	// app backends resolve them as the run's user.
	connModule, err := connresources.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	connModule.Trash = workspaces.Trash
	// Graph Flow nodes send their Credentials' requests through it.
	flowModule.Credentials = connModule
	flowModule.Alert = alertModule.Raise
	// Database, Object Storage and Send Email open Connection Resources
	// with it, and Object Storage S3 backup repositories.
	flowModule.Resources = connModule
	flowModule.Backups = flowBackups(policyModule)
	connModule.Register(route("connresources", private))
	connModule.RegisterPublic(route("connresources", public))
	// Files: changing a server's files through its agent, and SSH Servers
	// reached over SFTP with an SSH Credential.
	filesModule, err := files.New(migrationCtx, db, env)
	if err != nil {
		return nil, err
	}
	filesModule.Resources, filesModule.Service, filesModule.StepUp = connModule, connModule, a.Recent
	// File Sharing's first part: the streaming file channel to agents,
	// which the Files tab uses for large and resumable transfers.
	fileshareModule, err := fileshare.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	fileshareModule.Open, fileshareModule.OpenAt = agentModule.Files, agentModule.FilesAt
	// LAN connectors: a long-lived connection to an agent started with
	// -file-connector, and its short "file-connector-info" task.
	fileshareModule.Connect, fileshareModule.AgentCall = agentModule.Terminal, agentModule.Call
	filesModule.Share = fileshareModule
	pluginModule.Host.Files = filesModule
	lead("fileshare", func(ctx context.Context) error { fileshareModule.Start(ctx); return nil })
	// File Sharing (docs/FILE-SHARING.md): shares on servers' folders,
	// mounts and Docker volumes, grants, and the File Share page's API.
	fileshareModule.HasRight, fileshareModule.StepUp, fileshareModule.AgentHost, fileshareModule.Accounts = a.HasRight, a.Recent, env.AgentHost, a
	// Protocol servers (SFTP and SCP): sign-in through auth, host keys
	// sealed with the master key.
	fileshareModule.SignIn, fileshareModule.Vault, fileshareModule.PublicURL = a, vault, actionModule.PublicURL
	fileshareModule.Resources, fileshareModule.CredentialService = connModule, connModule
	fileshareModule.Flows, flowModule.Transfers = flowModule, fileshareModule
	fileshareModule.Volumes = func(ctx context.Context, id string) ([]fileshare.Volume, error) {
		e, credentials, err := env.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		engine, err := containers.NewEngine(ctx, e, credentials, env.AgentTransport)
		if err != nil {
			return nil, err
		}
		raw, err := engine.Call(ctx, "GET", "/volumes", nil)
		if err != nil {
			return nil, err
		}
		var list struct {
			Volumes []struct{ Name, Driver, Mountpoint string }
		}
		if err = json.Unmarshal(raw, &list); err != nil {
			return nil, err
		}
		out := []fileshare.Volume{}
		for _, v := range list.Volumes {
			out = append(out, fileshare.Volume{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint})
		}
		return out, nil
	}
	fileshareModule.Register(route("fileshare", private))
	filesPortal := http.NewServeMux()
	fileshareModule.RegisterPortal(filesPortal)
	route("fileshare", public).Handle("/files-api/", a.Protect(filesPortal))
	// Public links and WebDAV sign callers in themselves.
	fileshareModule.Secure = secure
	fileshareModule.RegisterLinks(route("fileshare", public))
	fileshareModule.RegisterDAV(route("fileshare", public))
	filesModule.Register(route("files", private))
	// Remote Access: the connection catalogue launches through Terminals,
	// so every terminal rule applies; it adds Connect access and audits
	// every launch (docs/REMOTE-ACCESS.md).
	remoteModule, err := remote.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	remoteModule.Principals, remoteModule.Permits, remoteModule.Jump = a.PrincipalsChecked, a.Permits, agentModule.Jump
	remoteModule.Wake = agentModule.WakeOnLAN
	// Break-glass needs a recent sign-in in a browser or desktop session.
	remoteModule.StepUp = a.Recent
	remoteModule.Resources, remoteModule.Service = connModule, connModule
	// Graphical sessions (RDP and VNC) run through an installed guacd.
	remoteModule.Gateways = func(ctx context.Context) ([]remote.Gateway, error) {
		list, err := addonModule.Gateways(ctx)
		out := make([]remote.Gateway, 0, len(list))
		for _, g := range list {
			out = append(out, remote.Gateway{Installation: g.Installation, Name: g.Name, Environment: g.Environment, Address: g.Address,
				Local: g.Local, Source: g.Source, Relay: g.Relay, Status: g.Status, Detail: g.Detail})
		}
		return out, err
	}
	remoteModule.Register(route("remote", private))
	// Infrastructure as code: plans run in disposable containers on the
	// runners environments choose, never on Core (docs/IAC.md).
	iacModule, err := iac.New(migrationCtx, db, vault, queue, gitModule, env)
	if err != nil {
		return nil, err
	}
	iacModule.Builders, iacModule.Pull, iacModule.RemoteDigest = builderModule, containerModule.Pull, registryModule.RemoteDigest
	iacModule.Engine = func(ctx context.Context, id string) (*containers.Engine, error) {
		e, credentials, err := env.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return containers.NewEngine(ctx, e, credentials, env.AgentTransport)
	}
	iacModule.Resources, iacModule.Service = connModule, connModule
	iacModule.Principals, iacModule.HasRight = a.Principals, a.HasRight
	iacModule.CanExecute, iacModule.MayUseCredential, iacModule.StepUp = a.CanExecute, connModule.MayUse, a.Recent
	iacModule.CoreEngineIDs = coreEngineIDs(db, func(ctx context.Context, id string) (*containers.Engine, error) {
		e, credentials, err := env.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return containers.NewEngine(ctx, e, credentials, env.AgentTransport)
	})
	iacModule.Register(route("iac", private))
	iacModule.RegisterHooks(route("iac", public))
	lead("iac", iacModule.Start)
	// Recordings are sealed with keys derived from the master key; the
	// module reaches live terminals to watch and end them (RA2).
	if err := remoteModule.UseVault(vault); err != nil {
		return nil, err
	}
	remoteModule.Running, remoteModule.Terminate, remoteModule.Watch = terminalModule.Running, terminalModule.Terminate, terminalModule.Watch
	// Shared typing in live terminal sessions (RA5).
	remoteModule.Invite, remoteModule.Uninvite = terminalModule.Invite, terminalModule.Uninvite
	remoteModule.Typing, remoteModule.Typists = terminalModule.Typing, terminalModule.Typists
	// SFTP files sessions and port forwards (RA5).
	remoteModule.Backend, remoteModule.Secure = terminalModule.Backend, secure
	if has("remote") {
		terminalModule.Remote = remoteModule
		terminalModule.Recorder = remoteModule
		// Ways in that cannot be recorded are refused where every session
		// on a Server must be.
		containerModule.RecordingRequired = remoteModule.RequiredOn
		kubernetesModule.RecordingRequired = remoteModule.RequiredOn
		pluginModule.RecordingRequired = remoteModule.RequiredOn
		// The access policies of a Server's own connection hold every way
		// onto it: those that cannot keep their controls are refused.
		containerModule.WayIn, kubernetesModule.WayIn, pluginModule.WayIn = remoteModule.WayIn, remoteModule.WayIn, remoteModule.WayIn
		if has("search") {
			searchModule.Register(remoteModule.SearchType())
		}
	}
	actionModule.Resources, actionModule.Connection, actionModule.ResourceExists = connModule.ResolveArguments, connModule.Connection, connModule.Exists
	// Each workspace's object storage is one of its resources.
	storageModule, err := storage.New(migrationCtx, db, connModule)
	if err != nil {
		return nil, err
	}
	storageModule.Register(route("storage", private))
	storageModule.Verify, storageModule.Caps, storageModule.Parts = actionModule.VerifyToken, actionModule.TokenCaps, filepath.Join(dataDir, "storage-parts")
	public.HandleFunc("/"+storage.GatewayBucket+"/", storageModule.Gateway)
	public.HandleFunc("/"+storage.GatewayBucket, storageModule.Gateway)
	actionModule.Volumes = storageModule.Volumes
	actionModule.Files = storageModule.SQLFiles
	// Flows keep items' files on Core's disk or in an S3 Backup Repository,
	// and Read and Write File use the workspace's storage.
	flowModule.BinaryDir, flowModule.S3, flowModule.Storage = filepath.Join(dataDir, "flow-binary"), policyModule, storageModule
	lead("flows", func(ctx context.Context) error {
		go flowModule.RunBinarySweep(ctx)
		go flowModule.RunPriceList(ctx)
		return nil
	})
	// Data tables are a workspace's PostgreSQL resource.
	dataModule, err := datatables.New(migrationCtx, db, connModule, queue)
	if err != nil {
		return nil, err
	}
	dataModule.Register(route("datatables", private))
	// Pipelines build models into the data tables.
	pipelineModule, err := pipelines.New(migrationCtx, db, vault, queue, dataModule)
	if err != nil {
		return nil, err
	}
	pipelineModule.Trash = workspaces.Trash
	pipelineModule.DuckDB = actionModule.RunDuckDB
	// DuckDB scripts reach their workspace's data tables, storage, DuckLake
	// tables and macro libraries.
	duckdbModule, err := duckdb.New(migrationCtx, db, dataModule)
	if err != nil {
		return nil, err
	}
	duckdbModule.HasStorage = storageModule.Configured
	duckdbModule.Register(route("duckdb", private))
	actionModule.DuckDB = duckdbModule.Prepare
	pipelineModule.Register(route("pipelines", private))
	// dbt projects run as scripts, on workers or Docker servers; their
	// repositories are read the way Flows read theirs.
	dbtModule, err := dbt.New(migrationCtx, db, vault, actionModule)
	if err != nil {
		return nil, err
	}
	dbtModule.ResourceType = connModule.TypeOf
	dbtModule.Read = func(ctx context.Context, address, branch, user, token string, private bool, read func(dbt.Repository) error) error {
		return flowModule.ReadRepository(ctx, address, branch, user, token, private, func(t *gitmodule.Tree) error { return read(t) })
	}
	dbtModule.Register(route("dbt", private))
	lead("dbt", dbtModule.Start)
	// The Component Catalog reads and saves items through Core's API.
	componentModule, err := components.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	componentModule.Register(route("components", private))
	dataModule.Written = pipelineModule.SourcesWritten
	// Stale pipeline assets refresh on the active Core only.
	lead("pipelines", func(ctx context.Context) error { pipelineModule.Start(ctx); return nil })
	// Approvals pause durable workflows and Flows; their groups are
	// workspace groups.
	approvalModule, err := approvals.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	approvalModule.Base = actionModule.PublicURL
	approvalModule.Channels = func(ctx context.Context) ([]approvals.Channel, error) {
		list, err := alertModule.EnabledAlerters(ctx)
		out := make([]approvals.Channel, 0, len(list))
		for _, a := range list {
			out = append(out, approvals.Channel{ID: a.ID, Name: a.Name, Kind: a.Kind, Version: a.Version})
		}
		return out, err
	}
	approvalModule.Notify = func(ctx context.Context, n approvals.Notice) error {
		e := alerts.Event{Key: n.Key, Type: alerts.Identity, Level: "warning", Title: n.Title, Message: n.Text, Details: n.Details, Must: true}
		if n.AlerterID != "" {
			e.Route = []string{n.AlerterID}
		}
		return alertModule.Notify(ctx, e)
	}
	approvalModule.SendTest = func(ctx context.Context, id, title, text string) error {
		a, ok := alertModule.AlerterByID(ctx, id)
		if !ok {
			return errors.New("the Alerter is gone or turned off")
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return alertModule.SendThrough(ctx, a, alerts.Notification{Event: "test", Key: "wmi-approval-notice-test", Alert: alerts.Alert{Type: alerts.Test, Level: "info", Title: title, Message: text, StartedAt: time.Now()}})
	}
	// Remote Access's access requests are answered here (RA3), and a
	// break-glass use raises a critical alert.
	remoteModule.RegisterApprovals(approvalModule)
	remoteModule.Notify = alertModule.Notify
	approvalModule.Apply = func(form json.RawMessage, values map[string]any) (map[string]any, error) {
		var s actions.Schema
		if err := json.Unmarshal(form, &s); err != nil {
			return nil, err
		}
		return s.Apply(values)
	}
	approvalModule.Register(route("approvals", private), route("approvals", public))
	actionModule.Approvals, flowModule.Approvals = approvalModule, approvalModule
	// Scripts on Server hosts wait for an Approval unless Run Without
	// Approval, turned on with step-up, covers the deployed version.
	actionModule.RegisterHostApprovals(approvalModule)
	actionModule.StepUp = a.Recent
	// AI Agent tool approvals need an approver who holds the run's rights.
	approvalModule.RegisterKind("flow", approvals.Kind{Permit: flowModule.PermitApproval})
	// A webhook trigger node's new secret is shown once, after step-up.
	flowModule.StepUp = a.Recent
	// Artificial Intelligence (docs/AI.md): the AI policy, people's own
	// provider keys, the permission engine and per-person usage. Every
	// Flow model call asks the policy first, and its kill switch also
	// stops AI MCP access.
	aiModule, err := ai.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	aiModule.HasRight, aiModule.StepUp = a.HasRight, a.Recent
	// YOLO Mode is confirmed in a browser, with the password when there is one.
	aiModule.LocalPassword, aiModule.CheckPassword = a.LocalPassword, a.CheckPassword
	aiModule.BrowserSession = auth.SessionOf
	// A deleted account's own sealed AI keys go with it.
	a.OnDelete = append(a.OnDelete, aiModule.DeleteUserKeys)
	// The pending Flows notice warns administrators through instance health.
	aiModule.Alert = func(ctx context.Context, raise bool, title, message string) error {
		if !raise {
			return alertModule.Resolve(ctx, "ai.flows.notice", "The Flows notice was answered, or no Flow uses an AI Credential")
		}
		return alertModule.Raise(ctx, alerts.Event{Key: "ai.flows.notice", Type: alerts.InstanceHealth, Level: "warning", Title: title, Message: message,
			ResourceKind: "ai", ResourceID: "policy", ResourceName: "AI policy"})
	}
	aiModule.FlowUses = func(ctx context.Context, ids []string) ([]ai.FlowUse, error) {
		uses, err := flowModule.CredentialUses(ctx, ids)
		out := make([]ai.FlowUse, 0, len(uses))
		for _, u := range uses {
			out = append(out, ai.FlowUse{ID: u.FlowID, Name: u.Name, SavedBy: u.SavedBy, NodeTypes: u.NodeTypes})
		}
		return out, err
	}
	lead("ai", func(ctx context.Context) error {
		go aiModule.WatchFlowsNotice(ctx)
		// The assistant's retention and turns a stopped replica left running.
		go aiModule.WatchAssistant(ctx)
		go aiModule.WatchDigests(ctx)
		go aiModule.WatchModelServers(ctx)
		// Unused OAuth clients, spent codes and tokens, and old grants.
		go aiModule.SweepOAuth(ctx)
		return nil
	})
	aiModule.Register(route("ai", private))
	// AI clients (AI2): scoped AI keys and OAuth reach the MCP endpoint as
	// one person; propose and act tools wait for an Approval only a signed-in
	// person can answer.
	aiModule.Base = actionModule.PublicURL
	aiModule.RegisterPublic(route("ai", public))
	if has("ai") {
		flowModule.AIGate = ai.FlowGate{M: aiModule}
		a.AITokens = aiModule.VerifyToken
		aiModule.Approvals = approvalModule
		aiModule.CloseApprovals = approvalModule.Close
		approvalModule.RegisterKind(ai.ApprovalKind, approvals.Kind{Permit: aiModule.PermitApproval, StepUp: true, Resolved: aiModule.ApprovalResolved})
		ai.ValidDomain = mcp.ValidDomain
	}
	// Remediation plans can wait for an approval too.
	vulnModule.OpenApproval, approvalModule.Resolved = approvalModule.Open, vulnModule.ApprovalResolved
	approvalModule.Separated = a.Separated
	// Plugin API 6: gated plugin calls wait for approvals, given with step-up.
	approvalModule.StepUp = a.Recent
	// Approving needs a person's browser session, not an API key or token.
	approvalModule.Session = func(ctx context.Context) bool {
		return auth.SessionOf((&http.Request{}).WithContext(ctx)) != ""
	}
	pluginModule.RegisterApprovals(approvalModule)
	pluginModule.API = private
	pluginModule.RegisterConsumer("backup-repository", pluginModule.BackupRepositoryConsumer)
	pluginModule.Host.WorkspaceExists = func(ctx context.Context, id string) bool { return workspaces.Exists(ctx, db, id) }
	pluginModule.Host.ResolveServer = func(ctx context.Context, identifier string) (string, error) {
		return resolveServer(ctx, db, identifier)
	}
	// Incidents turn alerts and other signals into incidents people own,
	// and page the people on call.
	incidentModule, err := incidents.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	incidentModule.Alerts = alertModule
	incidentModule.Limits = limits
	incidentModule.Base = actionModule.PublicURL
	alertModule.Base = actionModule.PublicURL
	incidentModule.HasRight = a.HasRight
	incidentModule.CanRead = a.CanRead
	incidentModule.SendMail = a.SendInstanceMail
	// Push notifications to browsers (docs/NOTIFICATIONS.md#push): each
	// device is a contact method, sent to with this install's own key.
	pushModule, err := push.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	pushModule.Contacts, pushModule.Client, pushModule.Base = incidentModule, incidentModule.Client, actionModule.PublicURL
	pushModule.Guard = incidentModule.GuardHost
	pushModule.Session, pushModule.Recent = auth.SessionOf, a.Recent
	pushModule.Register(route("push", private))
	lead("push", func(ctx context.Context) error { go pushModule.Run(ctx); return nil })
	incidentModule.Push = pushModule.SendTo
	a.SignedOut = pushModule.SessionsEnded
	incidentModule.Windows = func(ctx context.Context, at time.Time) ([]incidents.Window, error) {
		list, err := uptimeModule.ActiveWindows(ctx, at)
		out := []incidents.Window{}
		for _, w := range list {
			iw := incidents.Window{ID: w.ID, Title: w.Title, Monitors: w.MonitorIDs, SuppressPaging: w.SuppressPaging == nil || *w.SuppressPaging, PageAfter: w.PageAfter == nil || *w.PageAfter}
			for _, t := range w.Targets {
				iw.Targets = append(iw.Targets, incidents.Target{Kind: t.Kind, ID: t.ID})
			}
			out = append(out, iw)
		}
		return out, err
	}
	alertModule.OnChange = incidentModule.QueueAlert
	incidentModule.Related = incidentRelated(db)
	// Proposals from responders wait in approvals and run as the approver.
	incidentModule.OpenApproval, incidentModule.CloseApproval = approvalModule.Open, approvalModule.Close
	approvalModule.RegisterKind("incident", approvals.Kind{Resolved: incidentModule.ApprovalResolved})
	// Fail2ban: jails and bans read through agents, bans and unbans as
	// audited requests behind Approvals when its policy asks, spike alerts.
	fail2banModule, err := fail2ban.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	fail2banModule.Status, fail2banModule.Act = agentModule.Fail2banStatus, agentModule.Fail2banAction
	fail2banModule.OpenApproval, fail2banModule.Raise, fail2banModule.Resolve = approvalModule.Open, alertModule.Raise, alertModule.Resolve
	fail2banModule.CanRead, fail2banModule.CanExecute, fail2banModule.StepUp = a.CanRead, a.CanExecute, a.Recent
	fail2banModule.PublicURL = actionModule.PublicURL
	approvalModule.RegisterKind(fail2ban.ApprovalKind, approvals.Kind{Resolved: fail2banModule.ApprovalResolved})
	fail2banModule.Register(route("fail2ban", private))
	lead("fail2ban", func(ctx context.Context) error { go fail2banModule.Run(ctx); return nil })
	// Firewall Management (FW1, read-only): host firewalls read through
	// agents, security events, merged blocks and GeoIP. The Fail2ban
	// module's bans and history are sources where the edition runs it; so
	// are CrowdSec's decisions, registered below with the CrowdSec module.
	firewallModule, err := firewall.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	firewallModule.State, firewallModule.CanRead = agentModule.FirewallState, a.CanRead
	firewallModule.ProxyLog, firewallModule.HasRight, firewallModule.Vault = agentModule.ProxyLog, a.HasRight, vault
	firewallModule.Traffic = agentModule.Traffic
	firewallModule.WatchState = agentModule.FirewallWatch
	// Proxmox sign-ins become security events of the "proxmox" source.
	// Core's own addresses (its interfaces, which it listens and connects
	// from) never make Proxmox sign-in events; the module adds the address
	// Provisioning settings give for Core and the proxies Core is behind.
	proxmoxModule.CoreAddresses = func(context.Context) []netip.Addr { return interfaceAddresses() }
	proxmoxModule.SignIns = func(ctx context.Context, cluster string, in []proxmox.SignInEvent) error {
		events := make([]firewall.Event, 0, len(in))
		for _, e := range in {
			action := "auth_failure"
			if e.OK {
				action = "auth_success"
			}
			events = append(events, firewall.Event{At: e.At, Source: "proxmox", Action: action, SrcIP: e.Address, Proto: "tcp", Port: 8006,
				Rule: "proxmox:" + e.User, Server: e.Server, Ref: "proxmox:" + cluster + ":" + e.Node + ":" + e.At.UTC().Format(time.RFC3339Nano) + ":" + e.Address + ":" + e.User})
		}
		_, err := firewallModule.Ingest(ctx, "proxmox", events)
		if errors.Is(err, firewall.ErrSourceOff) {
			return nil
		}
		return err
	}
	// FW4, Exposure: listening ports and interface addresses through the
	// agents, the address each agent connects from (ownership proof),
	// containers' Traefik labels, Pangolin routes from plugins, and the
	// external scan behind the Exposure Scans right, a recent sign-in,
	// Approvals and the change calendar (wired below with it).
	firewallModule.Listen, firewallModule.Scan = agentModule.ExposureListen, agentModule.ExposureScan
	firewallModule.Peers = func(ctx context.Context, window time.Duration) (map[string]firewall.PeerAddress, error) {
		list, err := agentModule.PeerAddresses(ctx, window)
		out := map[string]firewall.PeerAddress{}
		for id, p := range list {
			out[id] = firewall.PeerAddress{Address: p.Address, Seen: p.Seen}
		}
		return out, err
	}
	firewallModule.Containers = containerModule.List
	firewallModule.Ingress = func(ctx context.Context) (map[string]firewall.IngressRoute, error) {
		workloads, _, err := pluginModule.Exposure(ctx)
		out := map[string]firewall.IngressRoute{}
		for k, in := range workloads {
			out[k] = firewall.IngressRoute{Level: in.Level, Detail: in.Detail, Source: in.Source, Target: in.Target, Tunnel: in.Tunnel}
		}
		return out, err
	}
	firewallModule.CanExecute, firewallModule.StepUp = a.CanExecute, a.Recent
	firewallModule.CanWrite = a.CanWrite
	firewallModule.OpenApproval, firewallModule.CloseApproval = approvalModule.Open, approvalModule.Close
	firewallModule.Raise, firewallModule.Resolve = alertModule.Raise, alertModule.Resolve
	approvalModule.RegisterKind(firewall.ScanApprovalKind, approvals.Kind{Permit: firewallModule.ApprovalPermit, Resolved: firewallModule.ApprovalResolved})
	// FW5: changes to WeManageIt's own firewall table, through the agent.
	firewallModule.Apply, firewallModule.Confirm, firewallModule.Rollback = agentModule.FirewallApply, agentModule.FirewallConfirm, agentModule.FirewallRollback
	firewallModule.AgentApproved = agentModule.Approved
	approvalModule.RegisterKind(firewall.RulesApprovalKind, approvals.Kind{Permit: firewallModule.ChangeApprovalPermit, Resolved: firewallModule.ChangeApprovalResolved})
	approvalModule.RegisterKind(firewall.DeviceApprovalKind, approvals.Kind{Permit: firewallModule.DeviceApprovalPermit, Resolved: firewallModule.DeviceApprovalResolved})
	// FW7: intrusion detection logs read through the agents, and Suricata
	// rule changes on the same guarded path as FW5.
	firewallModule.IDSRead = agentModule.IDSRead
	firewallModule.IDSApply, firewallModule.IDSConfirm, firewallModule.IDSRollback = agentModule.IDSApply, agentModule.IDSConfirm, agentModule.IDSRollback
	approvalModule.RegisterKind(firewall.IDSApprovalKind, approvals.Kind{Permit: firewallModule.IDSApprovalPermit, Resolved: firewallModule.IDSApprovalResolved})
	// FW6: active response bans only through CrowdSec's and Fail2ban's own
	// guarded paths (registered below where the edition runs them) and
	// Cloudflare changes, run as the person who enforced the rule.
	firewallModule.ActiveUser, firewallModule.PublicURL = a.ActiveUser, actionModule.PublicURL
	firewallModule.NeverBan = fail2banModule.NeverBan
	approvalModule.RegisterKind(firewall.ResponseApprovalKind, approvals.Kind{Permit: firewallModule.ResponseApprovalPermit, Resolved: firewallModule.ResponseApprovalResolved})
	approvalModule.RegisterKind(firewall.CloudflareApprovalKind, approvals.Kind{Permit: firewallModule.CloudflareApprovalPermit, Resolved: firewallModule.CloudflareApprovalResolved})
	if has("firewall") {
		metricsModule.Registry.Collect(firewallModule.Samples)
		metricsModule.Registry.Collect(firewallModule.TrafficSamples)
	}
	metricsModule.Registry.Collect(aiModule.ModelSamples)
	if has("fail2ban") {
		firewallModule.AddBlockSource(firewall.Fail2banBlocks(db))
		firewallModule.AddEventSource(firewall.Fail2banEvents(db))
		firewallModule.AddBanner(firewall.Fail2banBanner(fail2banModule, db))
	}
	firewallModule.HostGroups = func(ctx context.Context) ([]firewall.HostGroup, error) {
		rows, err := db.Query(ctx, `SELECT g.id::text,g.name,COALESCE(array_agg(m.environment_id::text) FILTER(WHERE m.environment_id IS NOT NULL),'{}')
 FROM fleet_groups g LEFT JOIN `+fleets.MemberRows+` m ON m.group_id=g.id GROUP BY g.id,g.name ORDER BY g.name`)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(row pgx.CollectableRow) (firewall.HostGroup, error) {
			var g firewall.HostGroup
			return g, row.Scan(&g.ID, &g.Name, &g.Servers)
		})
	}
	firewallModule.Register(route("firewall", private))
	lead("firewall", func(ctx context.Context) error { go firewallModule.Run(ctx); return nil })
	incidentModule.PrepareRun = func(ctx context.Context, kind, id string, args map[string]any) (incidents.Starter, error) {
		prepare := actionModule.PrepareScheduled
		if kind == "flow" {
			prepare = flowModule.PrepareScheduled
		}
		start, _, err := prepare(ctx, id, args, true)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, tx pgx.Tx, u platform.User) (string, error) {
			job, _, err := start(ctx, tx, u, false)
			return job, err
		}, nil
	}
	incidentModule.CanRun = func(ctx context.Context, u platform.User, kind, id string) bool {
		if u.Role == "admin" {
			return true
		}
		level, _ := workspaces.ItemLevel(ctx, db, u, kind, id)
		return level >= 2
	}
	incidentModule.Register(route("incidents", private), route("incidents", public))
	// Runbooks: step-by-step procedures people work through, suggested on
	// incidents, with Run steps that run Actions, Procedures and Flows.
	runbookModule, err := runbooks.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	runbookSources{db: db, queue: queue, actions: actionModule, flows: flowModule, procedures: procedureModule, incidents: incidentModule, alerts: alertModule,
		approvals: approvalModule, canRead: a.CanRead, canRun: incidentModule.CanRun}.wire(runbookModule)
	runbookModule.Register(route("runbooks", private))
	lead("runbooks", func(ctx context.Context) error { runbookModule.Start(ctx); return nil })
	// Docs workspace (docs/DOCS-WORKSPACE.md): spaces of Markdown pages,
	// apart from the built-in Wiki.
	docsModule, err := docs.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	// Remote Access scans SFTP downloads with the same malware scanner when
	// an access policy asks (RA5).
	remoteModule.Scanner = docsModule
	docsModule.Register(route("docs", private))
	docsModule.RegisterPublic(route("docs", public))
	// Work on existing pages and files (links, search language, stored
	// bytes, image metadata, rescans) runs in small batches after start.
	lead("docs", func(ctx context.Context) error { go docsModule.Run(ctx); return nil })
	// Work workspace (docs/WORK.md): projects of issues with custom fields,
	// screens and rights per project. Closed inside tenants.
	workModule, err := work.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	workModule.Inbox = workInbox(db)
	// Transitions with an approval step wait in Approvals.
	// The approval lists only for people who may browse the issue; an
	// approved change happens as its requester, as they are now.
	workModule.OpenApproval, workModule.CloseApproval, workModule.ApprovalByID = approvalModule.Open, approvalModule.Close, approvalModule.ByID
	workModule.ActiveUser = a.ActiveUser
	workModule.StepUp = a.Recent
	// A transition's Flow carries the chain of Flows that led to it.
	workModule.FlowChain, workModule.WithFlowChain = flows.ChainOf, flows.WithChain
	approvalModule.RegisterKind(work.ApprovalKind, approvals.Kind{Permit: workModule.PermitApproval, Resolved: workModule.ApprovalResolved, Hidden: workModule.ApprovalHidden})
	workModule.Register(route("work", private))
	workModule.RegisterPublic(route("work", public))
	workModule.Vault = vault
	// The service desk: customer accounts, the public Docs space of its
	// knowledge base, and the customer portal (/support/, /portal-api/),
	// which customer accounts are confined to.
	workModule.Customers = deskAccounts{db: db, a: a}
	workModule.Knowledge = deskKnowledge{d: docsModule}
	workPortal := http.NewServeMux()
	workModule.RegisterPortal(workPortal)
	route("work", public).Handle("/portal-api/", portalSessionOnly(a.Protect(workPortal)))
	// Waiting changes whose approval ended, and transition webhooks and
	// Flows, from a bounded queue.
	lead("work", func(ctx context.Context) error { workModule.Start(ctx); return nil })
	// Notifications: every alert change is also recorded as a notification
	// event, in the alert's own transaction, and webhook sources post events
	// to /hooks/notify/{slug} (docs/NOTIFICATIONS.md).
	notifyModule, err := notify.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	// Notices go through each person's own Notifications preferences
	// (work.issue.<kind>): activity always lands in the inbox, and their
	// formats, quiet hours, digests and mute decide the rest.
	workModule.Deliver = func(ctx context.Context, n work.Notice, level string) error {
		return notifyModule.Personal(ctx, n.UserID, notify.PersonalNote{Type: "work.issue." + n.Kind, Severity: level, Title: n.Title, Body: n.Body,
			Link: n.Link, Context: "Work", InboxAlways: true,
			FromName: n.FromName, FromAddress: n.FromAddress})
	}
	// On-call notes and approvals that wait for someone go the same way.
	incidentModule.Tell = func(ctx context.Context, userID string, n incidents.Note) error {
		if tenant.Of(ctx) != tenant.Platform {
			level := "info"
			switch n.Type {
			case "oncall.swap":
				level = "warning"
			case "incident.unrouted":
				level = "critical"
			}
			return alertModule.TenantNote(ctx, userID, n.Title, n.Body, n.Link, level, "On-Call")
		}
		return notifyModule.Personal(ctx, userID, notify.PersonalNote{Type: n.Type, Severity: map[string]string{"oncall.swap": "warning"}[n.Type], Title: n.Title, Body: n.Body,
			Link: n.Link, Context: "On-Call", InboxAlways: true})
	}
	incidentModule.QuietUntil = notifyModule.QuietUntil
	incidentModule.Refresh = func(ctx context.Context) { _ = liveupdates.Publish(ctx, db, "/incidents") }
	approvalModule.Opened = func(ctx context.Context, ap approvals.Approval, people []string) {
		for _, id := range people {
			_ = notifyModule.Personal(ctx, id, notify.PersonalNote{Type: "approval.waiting", Severity: "warning", Title: "Approval Waiting: " + ap.Title,
				Body: ap.SourceName, Link: "#Approvals", Context: "Approvals", InboxAlways: true})
		}
	}
	notifyModule.Vault = vault
	notifyModule.Alerts = alertModule
	notifyModule.Channels = alertModule
	alertModule.Prefs = notifyModule
	notifyModule.Base = actionModule.PublicURL
	// Subscribers are reached through contact methods (incidents), on-call
	// audiences through schedules and resource audiences through permissions.
	notifyModule.Contacts = incidentModule
	notifyModule.OnCall = incidentModule.OnCallNow
	notifyModule.Concerned = a.Concerned
	notifyModule.ResourceName = a.ResourceName
	// Escalate steps open incidents; acknowledging or resolving one
	// carries back to the route runs that opened or joined it.
	notifyModule.Incidents = incidentModule
	// WeManageIt's own events: Run Flow steps start Flows, and backup
	// runs and image updates found are events (executions and Flow events
	// are recorded in wireFlowNodes).
	notifyModule.Flows = flowModule
	// FW8: a scheduled firewall report finished; counts only.
	firewallModule.Notify = func(ctx context.Context, n firewall.ReportNotice) {
		notifyModule.FirewallReport(ctx, n.RunID, n.ScheduleID, n.Schedule, n.Kind, n.Title, n.Summary, n.Link)
	}
	if policyModule != nil {
		policyModule.Finished = func(ctx context.Context, p backuppolicies.Policy, runID, status, message string) {
			notifyModule.BackupEnded(ctx, p.ID, p.Name, p.Server, runID, status, message)
		}
	}
	foundBefore := updateModule.OnFound
	updateModule.OnFound = func(ctx context.Context, found []updates.Status) {
		if foundBefore != nil {
			foundBefore(ctx, found)
		}
		for _, s := range found {
			notifyModule.UpdateFound(ctx, s.EnvironmentID, s.Environment, s.Image, s.RemoteDigest, s.Outdated)
		}
	}
	incidentModule.Changed = chainIncident(incidentModule.Changed, func(ctx context.Context, c incidents.Change) {
		var by string
		if c.Event != "incident.resolved" {
			_ = db.QueryRow(ctx, `SELECT COALESCE(u.username,'') FROM incidents i LEFT JOIN users u ON u.id=i.acknowledged_by WHERE i.id::text=$1`, c.ID).Scan(&by)
		}
		notifyModule.IncidentChanged(ctx, c.ID, c.Event, by)
	})
	alertModule.SendContact = incidentModule.SendToContact
	alertModule.OnEvent = notifyModule.RecordAlert
	// Plugin API 8: plugins add sources, Channel providers, event types
	// and templates; their providers are Channel kinds like the built-in
	// ones.
	notifyModule.Plugins = notifyPlugins{pluginModule}
	notifyModule.AddOnState = func(ctx context.Context, addon string) string {
		list, err := addonModule.Deployments(ctx, addon)
		if err != nil {
			return "not-installed"
		}
		return addons.Overall(list)
	}
	alerts.SetDynamicKinds(notifyModule.PluginKinds)
	notifyModule.Register(private)
	notifyModule.RegisterPublic(public)
	lead("notify", func(ctx context.Context) error { notifyModule.Start(ctx); return nil })
	resourceModule.Approvals = func(ctx context.Context, u platform.User) ([]resources.WaitingApproval, error) {
		list, err := approvalModule.Visible(ctx, u, "", "", "")
		out := []resources.WaitingApproval{}
		for _, a := range list {
			if a.CanRespond {
				out = append(out, resources.WaitingApproval{ID: a.ID, Title: a.Title, Source: a.SourceName, WorkspaceID: a.WorkspaceID, Created: a.CreatedAt, Expires: a.ExpiresAt})
			}
		}
		return out, err
	}
	resourceModule.Vulnerabilities = func(ctx context.Context, u platform.User) (resources.VulnerabilityCounts, error) {
		c, err := vulnModule.Attention(ctx, u)
		return resources.VulnerabilityCounts{P1: c.P1, P2: c.P2, Exploited: c.Exploited, Overdue: c.Overdue}, err
	}
	// HTTP routes, webhook endpoints and run streams.
	routeModule, err := routes.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	routeModule.PrepareAction = actionModule.PrepareScheduled
	routeModule.PrepareFlow = flowModule.PrepareScheduled
	routeModule.Outcome = func(ctx context.Context, ref string) (string, string, json.RawMessage) {
		return runOutcome(ctx, queue, actionModule, flowModule, ref)
	}
	routeModule.Steps = func(ctx context.Context, job string) (json.RawMessage, error) {
		run, err := flowModule.Run(ctx, job)
		if err != nil {
			return nil, err
		}
		return json.Marshal(run.Steps)
	}
	routeModule.Protect = a.Protect
	// Graph Flows' Webhook and Form nodes are served on routes they own.
	routeModule.Flows = flowModule
	flowModule.Routes = routeModule
	flowModule.Schedules = scheduleModule
	scheduleModule.PrepareNode = flowModule.PrepareScheduleNode
	routeModule.Register(route("routes", private), route("routes", public))
	triggerModule, err := triggers.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	triggerModule.PrepareAction = actionModule.PrepareScheduled
	triggerModule.PrepareFlow = flowModule.PrepareScheduled
	triggerModule.Base = actionModule.PublicURL
	triggerModule.Register(route("triggers", private), route("triggers", public))
	// API 4 plugins: their events start plugin triggers, and Flows run
	// their steps.
	triggerModule.PluginEvent = pluginModule.CheckEvent
	pluginModule.Host.FlowTemplates = func(ctx context.Context, plugin, name, actor string, files map[string][]byte) []string {
		list := make([]flows.PluginTemplate, 0, len(files))
		for id, raw := range files {
			list = append(list, flows.PluginTemplate{ID: id, File: raw})
		}
		return flowModule.SyncPluginTemplates(ctx, plugin, name, actor, list)
	}
	pluginModule.Host.DropFlowTemplates = flowModule.ArchivePluginTemplates
	pluginModule.Host.Fire = func(ctx context.Context, e plugins.FiredEvent) (int, error) {
		raw, _ := json.Marshal(e)
		payload := map[string]any{}
		_ = json.Unmarshal(raw, &payload)
		n, err := triggerModule.FirePlugin(ctx, e.Plugin, e.Connection, e.Event, payload)
		return n + flowModule.FirePlugin(ctx, e.Plugin, e.Connection, e.Event, payload), err
	}
	// The built-in Proxmox Backup Server stands in for its retired plugin:
	// its events start the plugin's triggers and Flows, and the plugin's
	// Flow steps and webhook address keep working.
	proxmoxModule.FireEvent = func(ctx context.Context, e proxmox.PBSFired) (int, error) {
		return pluginModule.Host.Fire(ctx, plugins.FiredEvent{Plugin: proxmox.PBSPlugin, PluginName: "Proxmox Backup Server", Connection: e.Connection,
			ConnectionName: e.ConnectionName, Source: e.Source, Event: e.Event, Label: e.Label, ID: e.ID, Key: e.Key, Title: e.Title, Message: e.Message,
			Resolve: e.Resolve, Data: e.Data, At: e.At})
	}
	if has("proxmox") || has("recovery") {
		var pbsManifest pluginkit.Manifest
		if err := json.Unmarshal([]byte(proxmox.PBSManifest), &pbsManifest); err != nil {
			return nil, err
		}
		pluginModule.Builtins = map[string]*plugins.Builtin{proxmox.PBSPlugin: {Manifest: pbsManifest, Connection: proxmoxModule.PBSConnection,
			List: proxmoxModule.PBSConnections, Call: proxmoxModule.CallPBSStep, Webhook: proxmoxModule.PBSWebhook, Handle: proxmoxModule.PBSCompat}}
	}
	// Plugin API 7: plugin nodes, with workspace Credentials.
	pluginModule.Credentials = connModule
	flowModule.UsePlugins(pluginModule)
	pluginModule.NodesChanged = func() {
		flowModule.PluginsChanged()
		notifyModule.ForgetPlugins()
	}
	importModule, err := imports.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	importModule.API = private
	importModule.CreateContainer = containerModule.CreateNow
	importModule.CreateUser = a.ImportUser
	importModule.Recent = a.Recent
	importModule.Register(route("imports", private))
	// The instance and worker configuration as YAML, applied through the
	// same API as the UI.
	(&instanceconfig.Module{DB: db, API: private}).Register(route("instanceconfig", private))
	moveModule := &moves.Module{DB: db, Vault: vault, Jobs: queue, Environments: env, Upload: agentModule.Upload, Pull: containerModule.Pull, Check: containerModule.Check, Guard: automationModule.Locked}
	moveModule.Bound = func(ctx context.Context, environmentID, container string) (map[string]string, error) {
		list, err := containerModule.SharedBindings(ctx, environmentID)
		for _, b := range list {
			if b.Name == strings.TrimPrefix(container, "/") {
				if b.Unconfirmed {
					return nil, containers.ErrUnconfirmed
				}
				return b.Bindings, nil
			}
		}
		return nil, err
	}
	moveModule.Record, moveModule.StackConsumer = containerModule.RecordBindings, stackModule.ConsumerOn
	moveModule.Rules = func(ctx context.Context, e environments.Environment, name string, config map[string]any, out io.Writer) error {
		if containerModule.Rules == nil {
			return nil
		}
		return containerModule.Rules(ctx, e, name, config, out)
	}
	moveModule.StackCompose = func(ctx context.Context, id, action string, out io.Writer) error {
		p, err := stackModule.PrepareProcedure(ctx, id, action)
		if err != nil {
			return err
		}
		return queue.RunNow(ctx, p, out)
	}
	moveModule.GitCompose = func(ctx context.Context, id, action string, out io.Writer) error {
		err := gitModule.Compose(ctx, id, action, out)
		if err != nil && strings.HasPrefix(err.Error(), "Sync the repository") {
			// Never fetched: fetch the branch once, then run on that commit.
			p, prepErr := gitModule.PrepareProcedure(ctx, id, "sync")
			if prepErr != nil {
				return prepErr
			}
			if err = queue.RunNow(ctx, p, out); err == nil {
				err = gitModule.Compose(ctx, id, action, out)
			}
		}
		return err
	}
	moveModule.Register(route("moves", private))
	// Delivery guards every change to workspace items: protection rules,
	// versions, CI tests and Git commits.
	deliveryModule, err := delivery.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	// Without delivery (an edition that does not serve it) no protection
	// rule guards the API.
	var guarded http.Handler = private
	if has("delivery") {
		guarded = deliveryModule.Guard(private)
	}
	deliveryModule.API, deliveryModule.Git, deliveryModule.Base = guarded, gitModule, actionModule.PublicURL
	deliveryModule.PrepareAction = actionModule.PrepareScheduled
	deliveryModule.Register(route("delivery", private), route("delivery", public))
	// MCP tool calls go through authorization and the audit trail, as the
	// same calls made directly do.
	mcpModule := &mcp.Module{API: auditModule.Outer(perf.Writes(a.InProcess(perfcache.Note(auditModule.Inner(guarded))))), Delivery: deliveryModule, Firewall: has("firewall"), Stopped: aiStopped(has("ai"), aiModule),
		Can: a.Can, ActiveUser: a.ActiveUser, Docs: docsSource(webDir)}
	if has("ai") {
		mcpModule.AI = aiModule
		aiModule.Execute = mcpModule.Execute
		// The built-in assistant (AI3) uses the same tool layer as AI clients.
		aiModule.AssistantTools, aiModule.AssistantCall = mcpModule.AssistantTools, mcpModule.AssistantCall
		aiModule.AssistantLogs = mcpModule.AssistantLogs
		aiModule.AssistantRead = mcpModule.AssistantRead
		aiModule.ContainerName = mcpModule.ContainerName
		aiModule.DigestAlerters = func(ctx context.Context) ([]ai.DigestAlerter, error) {
			list, err := alertModule.EnabledAlerters(ctx)
			out := make([]ai.DigestAlerter, 0, len(list))
			for _, a := range list {
				out = append(out, ai.DigestAlerter{ID: a.ID, Name: a.Name, Kind: a.Kind, Digests: a.AIDigests})
			}
			return out, err
		}
		aiModule.SendDigest = func(ctx context.Context, alerterID, key, title, text string) error {
			a, ok := alertModule.AlerterByID(ctx, alerterID)
			if !ok {
				return errors.New("the Alerter is gone or turned off")
			}
			return alertModule.SendThrough(ctx, a, alerts.Notification{Event: "ai_digest", Key: key, Title: title, Body: text,
				Alert: alerts.Alert{Type: "ai_digest", Level: "info", Title: title, Message: text, StartedAt: time.Now()}})
		}
		aiModule.ModelAlert = func(ctx context.Context, key, typ, level, title, message string, resolved bool) error {
			if resolved {
				return alertModule.Resolve(ctx, key, message)
			}
			return alertModule.Raise(ctx, alerts.Event{Key: key, Type: typ, Level: level, ResourceKind: "ai_model_server", Title: title, Message: message})
		}
		aiModule.InstallOllama = func(ctx context.Context, r *http.Request, environmentID, name string, values map[string]string) (string, error) {
			id, err := addonModule.InstallFor(r, "ollama", environmentID, name, values)
			if err != nil {
				return "", ai.StatusError(templates.ErrorStatus(err), err.Error())
			}
			return id, nil
		}
		aiModule.RemoveOllama = func(r *http.Request, installation string) (string, error) {
			return addonModule.UninstallFor(r, "ollama", installation)
		}
		aiModule.ServerAddresses = aiServerAddresses(db, agentModule)
	}
	mcpModule.Register(route("mcp", private))
	// Flows' WeManageIt nodes call the API the same way, as the run's actor.
	wireFlowNodes(db, flowModule, auditModule.Outer(perf.Writes(a.InProcess(perfcache.Note(auditModule.Inner(guarded))))), a, queue, incidentModule, alertModule, runbookModule, approvalModule, notifyModule)
	// Work issues and sprints start Flows; a Flow's owner must be able to
	// browse the issue an event is about.
	if read := flowModule.WMI.CanRead; read != nil {
		flowModule.WMI.CanRead = func(ctx context.Context, userID, kind, id string) bool {
			switch kind {
			case "work_issue":
				return workModule.CanBrowse(ctx, userID, id)
			case "work_project":
				return workModule.CanBrowseProject(ctx, userID, id)
			case "business_company":
				if a.HasRight(ctx, userID, business.CustomersRead) || a.HasRight(ctx, userID, business.CustomersManage) {
					return true
				}
			case "error_project":
				// As Errors' own pages: Read errors, Errors, or reading everything.
				if a.HasRight(ctx, userID, "errors.read") || a.HasRight(ctx, userID, "errors.manage") {
					return true
				}
			}
			return read(ctx, userID, kind, id)
		}
	}
	workModule.Event = func(ctx context.Context, typ, kind, id string, data map[string]any) {
		flowModule.Fire(ctx, flows.Event{Type: typ, Kind: kind, ID: id, Data: data})
	}
	workModule.Buttons = func(ctx context.Context, data map[string]any) ([]work.IssueButton, error) {
		list, err := flowModule.WorkButtons(ctx, flows.Event{Type: work.ButtonEvent, Data: data})
		out := make([]work.IssueButton, len(list))
		for i, b := range list {
			out[i] = work.IssueButton(b)
		}
		return out, err
	}
	workModule.Press = func(ctx context.Context, flowID, issueID string, data map[string]any) bool {
		return flowModule.Fire(ctx, flows.Event{Type: work.ButtonEvent, Kind: "work_issue", ID: issueID, FlowID: flowID, Data: data}) > 0
	}
	// Docs live blocks, linked assets and Runbooks made from pages read and
	// run as the reader the same way (docs/DOCS-WORKSPACE.md, Live Blocks).
	docsModule.API, docsModule.Can = auditModule.Outer(perf.Writes(a.InProcess(perfcache.Note(auditModule.Inner(guarded))))), a.Can
	docsModule.UserCan = a.UserCan
	// Work's Infrastructure panel and references read as the reader too.
	workModule.API = auditModule.Outer(perf.Writes(a.InProcess(perfcache.Note(auditModule.Inner(guarded)))))
	wireDocsSources(docsModule, gitModule, connModule)
	// Commands from chat run as the linked person the same way
	// (docs/CHATOPS.md).
	chatModule, err := chatops.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	chatModule.API = auditModule.Outer(perf.Writes(a.InProcess(perfcache.Note(auditModule.Inner(guarded)))))
	componentModule.API = chatModule.API
	chatModule.ActiveUser, chatModule.Recent, chatModule.Base, chatModule.Serves = a.ActiveUser, a.Recent, actionModule.PublicURL, has
	wireChatOps(db, chatModule, alertModule, incidentModule, runbookModule, uptimeModule, aiModule, has)
	chatModule.Register(route("chatops", private))
	chatModule.RegisterPublic(route("chatops", public))
	lead("chatops", func(ctx context.Context) error { go chatModule.Run(ctx); return nil })
	queue.Register(private)
	certificateModule, err := certificates.New(migrationCtx, db, vault, certificates.Options{})
	if err != nil {
		return nil, err
	}
	// The date What's New shows is when this version first ran here.
	if err := onboarding.NoteVersion(migrationCtx, db, version.Version); err != nil {
		return nil, err
	}
	(&settings.Module{DB: db, Cache: func(ctx context.Context) (bool, bool) {
		_, answers := perf.MemoryNow(ctx)
		return perf != nil, answers
	}, CertificateProblem: func(ctx context.Context) string {
		s, err := certificateModule.Status(ctx)
		if err != nil || !s.Serving {
			return ""
		}
		if s.Error == "" && s.Certificate != nil && time.Now().After(s.Certificate.NotAfter) {
			return "The certificate has expired"
		}
		return s.Error
	}}).Register(private)
	certificateModule.Register(private)
	certificateModule.PublicURL = actionModule.PublicURL
	// FTPS serves Core's certificate, so renewals apply.
	fileshareModule.TLS = certificateModule.TLSConfig
	// The File Share hostname gets its certificate as status domains do.
	fileshareModule.CoreNames = certificateModule.CoreNames
	docsModule.CoreNames = certificateModule.CoreNames
	docsModule.CoreURL = actionModule.PublicURL
	// Comments, mentions, watched pages and the owners' digest reach the
	// people's inboxes (docs/DOCS-WORKSPACE.md).
	docsModule.Inbox = func(ctx context.Context, tx pgx.Tx, userID, title, body, link string) error {
		return alertModule.AddInbox(ctx, tx, alerts.InboxEntry{UserID: userID, Title: title, Body: body, Link: link, Severity: "info", Context: "Docs"})
	}
	// Public Docs sites neither claim nor answer on a tenant's domain, a
	// status page's, the File Share page's or a website preview's; those
	// in turn never take a name a Docs site proved.
	docsModule.HostTaken = func(ctx context.Context, host string) bool {
		var taken bool
		err := db.QueryRow(tenant.AsPlatform(ctx), `SELECT (to_regclass('tenant_domains') IS NOT NULL AND EXISTS(SELECT 1 FROM tenant_domains WHERE domain=$1 AND status='verified'))
 OR (to_regclass('uptime_domains') IS NOT NULL AND EXISTS(SELECT 1 FROM uptime_domains WHERE hostname=$1))
 OR (to_regclass('file_page_settings') IS NOT NULL AND EXISTS(SELECT 1 FROM file_page_settings WHERE hostname=$1 AND hostname<>''))
 OR (to_regclass('website_settings') IS NOT NULL AND EXISTS(SELECT 1 FROM website_settings WHERE preview_domain<>'' AND ($1=preview_domain OR $1 LIKE '%.'||preview_domain)))`, host).Scan(&taken)
		return err != nil || taken
	}
	// A status page's name is nobody else's: no tenant's sign-in domain and
	// no Docs site.
	uptimeModule.HostTaken = func(ctx context.Context, host string) bool {
		var taken bool
		err := db.QueryRow(tenant.AsPlatform(ctx), `SELECT to_regclass('tenant_domains') IS NOT NULL AND EXISTS(SELECT 1 FROM tenant_domains WHERE domain=$1 AND status='verified')`, host).Scan(&taken)
		return err != nil || taken || has("docs") && docsModule.HostVerified(ctx, host)
	}
	if has("docs") {
		fileshareModule.HostTaken = docsModule.HostVerified
	}
	// Route Through (WMI-2308): plugins that contribute siteRoute (API 17)
	// route a site's proved host name to WeManageIt; Docs names none.
	docsModule.Routers = func(ctx context.Context) ([]docs.SiteRouter, error) {
		list, err := pluginModule.SiteRouters(ctx)
		out := make([]docs.SiteRouter, 0, len(list))
		for _, r := range list {
			out = append(out, docs.SiteRouter{ID: r.ID, Name: r.Name, Label: r.Label, Caches: r.Caches, Protects: r.Protects})
		}
		return out, err
	}
	docsModule.RouteApply = func(ctx context.Context, router, key, host, target string, opts docs.RouteOptions) (string, string, error) {
		made, err := pluginModule.SiteRouteApply(ctx, router, key, host, target, plugins.SiteRouteOptions(opts))
		return made.ID, made.Note, err
	}
	docsModule.RouteRemove = pluginModule.SiteRouteRemove
	docsModule.RoutePurge = pluginModule.SiteRoutePurge
	// The app catalog wires apps through the modules that own each part:
	// Stacks, proxy plugins, monitors and backup policies.
	appCatalog, err := appcatalog.New(migrationCtx, db, vault, queue, stackModule)
	if err != nil {
		return nil, errors.New("app catalog: " + err.Error())
	}
	appCatalog.API, appCatalog.StepUp, appCatalog.Serves = private, a.Recent, has
	appCatalog.Containers = containerModule.ListLive
	appCatalog.Policy = func(ctx context.Context, env, definition string) ([]appcatalog.Finding, error) {
		found, err := fleetModule.Check(ctx, env, "compose", definition)
		out := make([]appcatalog.Finding, 0, len(found))
		for _, f := range found {
			out = append(out, appcatalog.Finding{Resource: f.Resource, Message: f.Message})
		}
		return out, err
	}
	appCatalog.HostUsed = hostnameUser(db, certificateModule.CoreNames, actionModule.PublicURL)
	appCatalog.Address = webViewModule.AddressOf
	appCatalog.Routers = func(ctx context.Context) ([]appcatalog.Router, error) {
		list, err := pluginModule.SiteRouters(ctx)
		out := make([]appcatalog.Router, 0, len(list))
		for _, r := range list {
			out = append(out, appcatalog.Router{ID: r.ID, Name: r.Name, Label: r.Label})
		}
		return out, err
	}
	appCatalog.Route = func(ctx context.Context, router, key, host, target string) (string, string, error) {
		made, err := pluginModule.SiteRouteApply(ctx, router, key, host, target, plugins.SiteRouteOptions{})
		return made.ID, made.Note, err
	}
	appCatalog.Unroute = pluginModule.SiteRouteRemove
	appCatalog.Providers = func(ctx context.Context) ([]appcatalog.Provider, error) {
		list, err := pluginModule.SignOnProviders(ctx)
		out := make([]appcatalog.Provider, 0, len(list))
		for _, p := range list {
			out = append(out, appcatalog.Provider(p))
		}
		return out, err
	}
	appCatalog.SignOn = func(ctx context.Context, provider string, in appcatalog.SignOnRequest) (appcatalog.Client, error) {
		c, err := pluginModule.SignOnApply(ctx, provider, plugins.SignOnRequest(in))
		return appcatalog.Client{ID: c.ID, Issuer: c.Issuer, Discovery: c.Discovery, ClientID: c.ClientID, ClientSecret: c.ClientSecret, Note: c.Note}, err
	}
	appCatalog.SignOff = pluginModule.SignOnRemove
	appCatalog.RunIn = containerModule.RunIn
	appCatalog.Backup = policyModule.PrepareProcedure
	appCatalog.GitFiles = func(ctx context.Context, repository, dir string, files int, bytes int64) (string, map[string][]byte, error) {
		repo, cred, err := gitModule.Credentials(ctx, repository)
		if err != nil {
			return "", nil, err
		}
		return gitmodule.FilesWithin(ctx, repo, cred, "", dir, files, bytes)
	}
	appCatalog.Register(route("appcatalog", private))
	// The Start page reads what it shows through the API, authorized as
	// whoever looks at it.
	startModule, err := startpage.New(migrationCtx, db)
	if err != nil {
		return nil, errors.New("start page: " + err.Error())
	}
	startModule.API, startModule.Base = a.InProcess(perfcache.Note(private)), actionModule.PublicURL
	if has("appcatalog") {
		startModule.Apps = func(ctx context.Context) ([]startpage.App, error) {
			list, err := appCatalog.Tiles(ctx)
			out := make([]startpage.App, 0, len(list))
			for _, t := range list {
				out = append(out, startpage.App(t))
			}
			return out, err
		}
	}
	if has("webviews") {
		startModule.Allow = webViewModule.Allow
		startModule.Look = func(r *http.Request, address string) (startpage.Look, error) {
			p, err := webViewModule.Look(r, address)
			return startpage.Look{Reachable: p.Reachable, Status: p.Status, Title: p.Title, Icon: p.Icon, Error: p.Error}, err
		}
	}
	startModule.Register(route("startpage", private), route("startpage", public))
	lead("appcatalog", func(ctx context.Context) error { go appCatalog.Run(ctx); return nil })
	docsModule.DefaultTarget = actionModule.PublicURL
	docsModule.StepUp = a.Recent
	fileshareModule.SetHostname = func(host string) {
		names := []certificates.Name{}
		if host != "" {
			mode := "internal"
			switch {
			case !certificateModule.ServesTLS():
				mode = "proxy"
			case certificates.PublicName(host):
				mode = "acme"
			}
			names = append(names, certificates.Name{Host: host, Mode: mode})
		}
		certificateModule.SetNames("file-share", names)
	}
	fileshareModule.HostCert = func(host string) fileshare.HostCertificate {
		st := certificateModule.NameState(host)
		return fileshare.HostCertificate{Mode: st.Mode, State: st.State, Error: st.Error, NotAfter: st.NotAfter}
	}
	// Compliance and drift: benchmarks, CEL policies at admission and
	// continuously, drift, waivers, remediation and reports.
	complianceModule, err := compliance.New(migrationCtx, db, vault, queue)
	if err != nil {
		return nil, err
	}
	complianceSources{db: db, queue: queue, env: env, agents: agentModule, kubernetes: kubernetesModule, swarm: swarmModule, stacks: stackModule, containers: containerModule, builds: buildModule,
		gitops: syncModule, git: gitModule, fleets: fleetModule, alerts: alertModule, approvals: approvalModule, procedures: procedureModule, policies: &policyModule,
		certificates: certificateModule, delivery: deliveryModule}.wire(complianceModule)
	complianceModule.HasRight, complianceModule.StepUp = a.HasRight, a.Recent
	complianceModule.Register(route("compliance", private))
	lead("compliance", func(ctx context.Context) error { complianceModule.Start(ctx); return nil })
	uptimeSources{db: db, env: env, agents: agentModule, containers: containerModule, stacks: stackModule, kubernetes: kubernetesModule, swarm: swarmModule, conns: connModule, alerts: alertModule, certs: certificateModule}.wire(uptimeModule)
	// Agents trust Core's authority from enrolment, and connect with mutual
	// TLS when they reach Core directly.
	certificateModule.ClientCAs = agentModule.ClientCAs
	agentModule.CoreCA = certificateModule.AgentTrust
	// Agent Trust (Settings → HTTPS) changes need step-up, and checks
	// Core's public address against the system's authorities.
	agentModule.StepUp = a.Recent
	agentModule.PublicURL = actionModule.PublicURL
	builderModule.CoreCA = certificateModule.AgentTrust
	// Settings → Encryption: how every network path is protected.
	encryptionModule := &encryption.Module{DB: db, Vault: vault, Certificates: certificateModule, APIBase: func() string { return actionModule.APIBase }, PublicURL: actionModule.PublicURL}
	encryptionModule.Sources = append(encryptionModule.Sources, dockerSocketPaths(uptimeModule))
	encryptionModule.Register(route("encryption", private))
	// Azure Container Instances, reached as a service principal.
	aciModule, err := aci.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	aciModule.Register(route("aci", private))
	resourceModule.CoreCertificate = certificateModule.Expiry
	resourceModule.Unencrypted = encryptionModule.Unencrypted
	// The inventory projects every module above into one asset graph, so
	// it starts after them; collection runs on the active Core only.
	inventoryModule, err := inventory.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	inventorySources{db: db, auth: a, env: env, agents: agentModule, containers: containerModule, kubernetes: kubernetesModule, stacks: stackModule, alerts: alertModule, git: gitModule}.wire(inventoryModule)
	inventoryModule.Register(route("inventory", private))
	lead("inventory", func(ctx context.Context) error { inventoryModule.Start(ctx); return nil })
	// The change calendar: freeze windows every execution and Runbook step
	// that changes something asks first, overrides, change requests and the
	// ledger. It reads the modules above for planned changes and windows.
	changeModule, err := changes.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	// Access policies may use Change Calendar windows as their hours and
	// close connections during freezes (Remote Access RA5).
	remoteModule.Calendar = changeModule
	changeSources{db: db, queue: queue, auth: a, approvals: approvalModule, alerts: alertModule, incidents: incidentModule, runbooks: runbookModule,
		schedules: scheduleModule, uptime: uptimeModule, compliance: complianceModule}.wire(changeModule)
	// Open Work change requests with a date are planned changes.
	changeModule.Planned = append(changeModule.Planned, func(ctx context.Context, from, to time.Time) ([]changes.Planned, error) {
		list, err := workModule.PlannedChanges(ctx, from, to)
		out := []changes.Planned{}
		for _, x := range list {
			out = append(out, changes.Planned{ID: "work-change:" + x.ID, Source: "work", Class: changes.Other, Kind: "work.change",
				Label: "Change " + x.Key + ": " + x.Summary, At: x.At, Link: "#work/" + x.Key})
		}
		return out, err
	})
	// Work versions with a release date are planned releases.
	changeModule.Planned = append(changeModule.Planned, func(ctx context.Context, from, to time.Time) ([]changes.Planned, error) {
		list, err := workModule.PlannedReleases(ctx, from, to)
		out := []changes.Planned{}
		for _, x := range list {
			out = append(out, changes.Planned{ID: "work-release:" + x.ID, Source: "release", Class: changes.Deploys, Kind: "work.release",
				Label: "Release " + x.Project + " " + x.Name, At: x.At, Link: "#work-project/" + x.Project + "/versions"})
		}
		return out, err
	})
	if !has("changes") {
		// Freeze windows kept from the full edition do not hold up
		// executions in an edition that cannot show or change them.
		queue.Gate = nil
	}
	// Update proposals: newer image versions as merge requests, or as
	// changes to review here (updatebot.go).
	updateBot, err := updatebot.New(migrationCtx, db, queue)
	if err != nil {
		return nil, err
	}
	updateBotParts := updateBotSources{db: db, env: env, registries: registryModule, git: gitModule, stacks: stackModule, containers: containerModule, automation: automationModule,
		fleets: fleetModule, updates: updateModule, changes: changeModule, alerts: alertModule, has: has}
	updateBotParts.wire(updateBot)
	updateBot.Register(route("updatebot", private))
	// The supply chain: component lists, signatures, licences and VEX, and
	// the rules for what may be deployed (supplychain.go).
	supplyModule, err := supplychain.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	supplySources := supplyChainSources{agents: agentModule, permits: a.Permits, db: db, environments: env, swarm: swarmModule, kubernetes: kubernetesModule, registries: registryModule, containers: containerModule, stacks: stackModule, vulns: vulnModule, software: softwareModule}
	if has("supplychain") {
		supplySources.wire(supplyModule)
	}
	supplyModule.Register(route("supplychain", private))
	// The network inventory: prefixes, addresses, racks and cables, what
	// agents see of them, and the DNS records that follow (ipam.go).
	ipamModule, err := ipam.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	if has("ipam") {
		ipamSources{db: db, auth: a, agents: agentModule, plugins: pluginModule, approvals: approvalModule, has: has}.wire(ipamModule)
	}
	ipamModule.Register(route("ipam", private))
	// Device management: what computers are, their policies, patch runs and
	// remote assistance (devices.go).
	deviceModule, err := devices.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	agentModule.Personal = personalDevice(db)
	if has("devices") {
		deviceSources{db: db, auth: a, agents: agentModule, hosts: hostModule, actions: actionModule, compliance: complianceModule, remote: remoteModule, approvals: approvalModule, has: has}.wire(deviceModule)
	}
	deviceModule.Register(route("devices", private))
	changeModule.Base = actionModule.PublicURL
	// Plugins may say when Servers are to be left alone (quiet times).
	changeModule.QuietSources = func(ctx context.Context) ([]changes.QuietSource, error) {
		list, err := pluginModule.QuietSources(ctx)
		out := []changes.QuietSource{}
		for _, s := range list {
			out = append(out, changes.QuietSource(s))
		}
		return out, err
	}
	changeModule.QuietTimes = pluginModule.QuietTimes
	pluginModule.Host.ServerState = func(ctx context.Context, plugin, connection string) ([]plugins.ServerState, error) {
		return quietServers(ctx, db, changeModule, plugin, connection, func(ctx context.Context, ids []string) (backuppolicies.PluginCoverage, error) {
			return backuppolicies.CoverageOf(ctx, policyModule, ids)
		})
	}
	pluginModule.Host.DropQuietTimes = changeModule.DropQuiet
	// The change timeline ranks by distance on the service map, and tells
	// notifications what changed shortly before, when its settings say so.
	changeModule.Map = inventoryModule
	alertModule.TopChanges = func(ctx context.Context, contact string, a alerts.Alert) []string {
		if a.Type == "incident" || a.ResourceKind == "" && a.EnvironmentID == "" {
			return nil // incidents add their own
		}
		userID := ""
		if contact != "" && db.QueryRow(ctx, `SELECT COALESCE(user_id::text,'') FROM contact_methods WHERE id::text=$1`, contact).Scan(&userID) != nil || contact != "" && userID == "" {
			return nil // an external subscriber
		}
		objects := []string{a.ResourceKind + ":" + a.ResourceID}
		if a.ResourceKind == "" || a.ResourceKind == "environment" {
			objects = []string{"server:" + a.EnvironmentID}
		} else if a.ResourceKind == "monitor" {
			objects = []string{"uptime-monitor:" + a.ResourceID}
		}
		return changeModule.Top(ctx, userID, objects, a.StartedAt)
	}
	incidentModule.TopChanges = func(ctx context.Context, userID string, i *incidents.Incident) []string {
		objects := []string{}
		for _, r := range i.Resources {
			if r.AssetID != "" {
				objects = append(objects, "asset:"+r.AssetID)
			} else {
				objects = append(objects, r.Kind+":"+r.ID)
			}
		}
		return changeModule.Top(ctx, userID, objects, i.TriggeredAt)
	}
	if !has("changes") {
		alertModule.TopChanges, incidentModule.TopChanges = nil, nil
	}
	changeModule.Register(route("changes", private))
	changeModule.RegisterFeed(route("changes", public))
	// The Work calendar feed takes the Change Calendar's subscription tokens,
	// so a person keeps one calendar secret.
	workModule.FeedOwner = changeModule.FeedOwner
	workModule.ICal = work.ICal{Text: changes.ICalText, Line: changes.ICalLine}
	workModule.FeedTokens = workFeedTokens{changeModule}
	workModule.Base = actionModule.PublicURL
	workModule.IssuePanel = pluginModule.WorkIssuePanel
	// Plugin API 16: Work field types, card badges, gadgets and request
	// forms, used only where Work allows them.
	workModule.PluginCall, workModule.PluginView = pluginModule.WorkCall, pluginModule.WorkView
	workModule.PluginForm = func(ctx context.Context, plugin, id string) (string, json.RawMessage, error) {
		label, fields, err := pluginModule.WorkForm(ctx, plugin, id)
		if err != nil {
			return "", nil, err
		}
		raw, err := json.Marshal(fields)
		return label, raw, err
	}
	workModule.FindAssets = inventoryModule.Named
	workModule.Branches = workBranches{gitModule}
	// Work's AI helpers ask the AI area, at the Work Issues page.
	workModule.AI = func(ctx context.Context, u platform.User, q work.AIRequest) (work.AIAnswer, error) {
		res, err := aiModule.Help(ctx, ai.HelperCall{User: u, Feature: q.Feature, Node: "work/issues", Capability: q.Capability, ItemKind: q.ItemKind, ItemID: q.ItemID,
			System: q.System, Prompt: q.Prompt, MaxTokens: q.MaxTokens})
		if err != nil {
			var rf *ai.Refusal
			if errors.As(err, &rf) && rf.Policy == "busy" {
				return work.AIAnswer{}, work.AIBusy(err.Error())
			}
			if errors.Is(err, ai.ErrRefused) {
				return work.AIAnswer{}, work.AIRefusal(err.Error())
			}
			return work.AIAnswer{}, work.AIFailed("The AI provider could not answer: " + err.Error())
		}
		return work.AIAnswer{Text: res.Text, Provider: res.Provider, Model: res.Model, Locality: res.Locality, Redacted: res.Redacted}, nil
	}
	workModule.AIAllowed = func(ctx context.Context, u platform.User, capability, itemKind, itemID string) bool {
		return aiModule.HelperReady(ctx, u, ai.Question{Node: "work/issues", Capability: capability, ItemKind: itemKind, ItemID: itemID})
	}
	// The Work feed is read as its token's owner, allowed the Work
	// calendar now, checked on every read.
	workModule.FeedCan = func(ctx context.Context, userID string) bool {
		return a.UserCan(ctx, userID, "GET", "/api/work/calendar", nil)
	}
	lead("changes", func(ctx context.Context) error { go changeModule.Start(ctx); return nil })
	// CrowdSec: decisions, alerts, bouncers, machines and hub read through
	// agents and Local APIs, Ban and Unban behind the Block and Unblock
	// Addresses right and Approvals, reviewed changes, alerts, metrics,
	// inventory, and the Intrusion Protection overview with Fail2ban. It
	// shares Fail2ban's Never Ban list; hub updates ask the change calendar.
	crowdsecModule, err := crowdsec.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	crowdsecModule.Status, crowdsecModule.Act, crowdsecModule.Relay = agentModule.CrowdSecStatus, agentModule.CrowdSecAction, agentModule.Relay
	// Hub and configuration management (CS4): reviewed plans, sealed
	// backups, on every Server where CrowdSec runs.
	crowdsecModule.Config, crowdsecModule.Apply, crowdsecModule.Backup = agentModule.CrowdSecConfig, agentModule.CrowdSecApply, agentModule.CrowdSecBackup
	crowdsecModule.OpenApproval, crowdsecModule.Raise, crowdsecModule.Resolve = approvalModule.Open, alertModule.Raise, alertModule.Resolve
	crowdsecModule.CanRead, crowdsecModule.CanExecute, crowdsecModule.HasRight, crowdsecModule.StepUp = a.CanRead, a.CanExecute, a.HasRight, a.Recent
	crowdsecModule.PublicURL, crowdsecModule.ActiveUser = actionModule.PublicURL, a.ActiveUser
	flowModule.WMI.MayBan = crowdsecModule.UserMayBlock
	// Copies of CrowdSec backups go to the S3 Backup Repositories.
	if policyModule != nil {
		crowdsecModule.ExternalClient = policyModule.BinaryS3Client
		crowdsecModule.ExternalRepositories = func(ctx context.Context) ([]crowdsec.ExternalRepository, error) {
			list, err := policyModule.BinaryS3Repositories(ctx)
			out := make([]crowdsec.ExternalRepository, 0, len(list))
			for _, r := range list {
				out = append(out, crowdsec.ExternalRepository{ID: r.ID, Name: r.Name, Provider: r.Provider, Bucket: r.Bucket})
			}
			return out, err
		}
	}
	if has("changes") {
		// Background route changes for Docs public sites wait during a
		// freeze of automatic changes (docs.site.route).
		docsModule.RouteGate = func(ctx context.Context, u platform.User, kind, label string) error {
			d, err := changeModule.Check(ctx, changes.Request{Kind: kind, Resource: label, Label: label, Actor: u, Origin: "automation"})
			if err != nil {
				return err
			}
			if !d.Allowed() {
				return errors.New(d.Reason)
			}
			return nil
		}
	}
	crowdsecModule.NeverBan, crowdsecModule.SaveNeverBan = fail2banModule.NeverBan, fail2banModule.SaveNeverBan
	crowdsecModule.Fail2ban, crowdsecModule.HostManagement = has("fail2ban"), has("hosts")
	if has("changes") {
		crowdsecModule.ChangeGate = func(ctx context.Context, u platform.User, kind, label string, servers []string) error {
			d, err := changeModule.Check(ctx, changes.Request{Kind: kind, Resource: label, Label: label, Servers: servers, Actor: u, Origin: "manual"})
			if err != nil {
				return err
			}
			if !d.Allowed() {
				return errors.New(d.Reason)
			}
			return nil
		}
	}
	// Plugin API 11: guarded plugin actions need the plugin's right, which
	// role templates may grant, and ask the Change Calendar where there is
	// one (an edition without it has no freezes to answer).
	pluginModule.Host.HoldsRight = a.UserHoldsRight
	pluginModule.Host.ChangeGate = func(context.Context, platform.User, string, string, []string) error { return nil }
	if has("changes") {
		// The origin is the call's: a person's on a page, an automation's
		// for a Flow's guarded node operation, so a freeze on automatic
		// changes holds the latter.
		pluginModule.Host.ChangeGate = func(ctx context.Context, u platform.User, kind, label string, servers []string) error {
			d, err := changeModule.Check(ctx, changes.Request{Kind: kind, Resource: label, Label: label, Servers: servers, Actor: u, Origin: platform.ChangeOrigin(ctx)})
			if err != nil {
				return err
			}
			if !d.Allowed() {
				return errors.New(d.Reason)
			}
			return nil
		}
		proxmoxModule.ChangeGate = func(ctx context.Context, u platform.User, kind, label string) error {
			return pluginModule.Host.ChangeGate(ctx, u, kind, label, nil)
		}
	}
	a.PluginRights = func(ctx context.Context) []auth.Right {
		var out []auth.Right
		for _, r := range pluginModule.DeclaredRights(ctx) {
			out = append(out, auth.Right{Name: r.Name, Label: r.Label, Description: r.Description, Separated: true})
		}
		return out
	}
	crowdsecModule.Plugins = func(ctx context.Context) []string {
		list, err := pluginModule.Plugins(ctx)
		if err != nil {
			return nil
		}
		var out []string
		for _, p := range list {
			if name := p.Manifest.Name; strings.Contains(strings.ToLower(p.ID+" "+name), "crowdsec") {
				if name == "" {
					name = p.ID
				}
				out = append(out, name)
			}
		}
		return out
	}
	approvalModule.RegisterKind(crowdsec.ApprovalKind, approvals.Kind{StepUp: true, Permit: crowdsecModule.ApprovalPermit, Resolved: crowdsecModule.ApprovalResolved})
	// Firewall Exposure's external scans ask the change calendar too.
	if has("changes") {
		firewallModule.ChangeGate = crowdsecModule.ChangeGate
	}
	crowdsecModule.Register(route("crowdsec", private))
	lead("crowdsec", func(ctx context.Context) error { go crowdsecModule.Run(ctx); return nil })
	if has("crowdsec") {
		metricsModule.Registry.Collect(crowdsecModule.Samples)
		inventoryModule.AddSource(crowdsecModule.InventorySource())
		// Firewall Management reads CrowdSec's decisions as blocks and ban
		// events through DecisionService, read-only.
		cs := firewall.CrowdSecSource(crowdsecModule)
		firewallModule.AddBlockSource(cs)
		firewallModule.AddEventSource(cs)
		// Active response bans and the push to Cloudflare go through
		// CrowdSec's guarded decision path.
		firewallModule.AddBanner(firewall.CrowdSecBanner(crowdsecModule, db))
		firewallModule.SetCrowdSec(crowdsecModule)
	}
	// Cloud Provisioning (docs/CLOUD.md): provider connections with sealed
	// tokens and fixed endpoints, the servers in their accounts, and
	// creating, destroying and autoscaling servers inside budget rails.
	// Only the active Core reads providers or acts on them.
	cloudModule, err := cloud.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	cloudModule.CanRead, cloudModule.HasRight, cloudModule.StepUp, cloudModule.ActiveUser = a.CanRead, a.HasRight, a.Recent, a.ActiveUser
	cloudModule.Raise, cloudModule.Resolve = alertModule.Raise, alertModule.Resolve
	// Creates and destroys: a single-use key per new server, Approvals and
	// the change calendar as for other changes to infrastructure.
	cloudModule.Install = func(ctx context.Context, keyName, serverName string, ttl time.Duration, autoApprove bool) (cloud.MachineInstall, error) {
		in, err := agentModule.IssueMachineInstall(ctx, keyName, serverName, ttl, autoApprove)
		return cloud.MachineInstall{KeyID: in.KeyID, Token: in.Token, Core: in.Core, CASHA256: in.CASHA256, SystemRoots: in.SystemRoots, ExpiresAt: in.ExpiresAt}, err
	}
	cloudModule.Reinstall = func(ctx context.Context, keyName, server string, ttl time.Duration) (cloud.MachineInstall, error) {
		in, err := agentModule.IssueMachineReinstall(ctx, keyName, server, ttl)
		return cloud.MachineInstall{KeyID: in.KeyID, Token: in.Token, Core: in.Core, CASHA256: in.CASHA256, SystemRoots: in.SystemRoots, ExpiresAt: in.ExpiresAt}, err
	}
	// Flows finish a new server, take it out of use and put it back. The
	// person who chose the Flow is read again each time: someone who left,
	// or is no longer an administrator, runs nothing.
	if has("flows") {
		mayRun := func(ctx context.Context, userID string) (platform.User, error) {
			u, ok := a.ActiveUser(ctx, userID)
			if !ok || u.Role != "admin" {
				return u, errors.New("Flows are run by administrators; an administrator needs to choose this one")
			}
			return u, nil
		}
		cloudModule.Flows = cloud.FlowHooks{
			May: func(ctx context.Context, userID, id string) (string, error) {
				if _, err := mayRun(ctx, userID); err != nil {
					return "", err
				}
				f, err := flowModule.LoadFlow(ctx, id)
				if err != nil {
					return "", errors.New("There is no such Flow")
				}
				return f.Name, nil
			},
			Start: func(ctx context.Context, userID, id string, input map[string]any) (string, error) {
				u, err := mayRun(ctx, userID)
				if err != nil {
					return "", err
				}
				return flowModule.RunFlowWith(ctx, u, id, input)
			},
			State: func(ctx context.Context, run string) (string, string) {
				r, err := flowModule.Started(ctx, run)
				switch {
				case errors.Is(err, pgx.ErrNoRows):
					return "failed", "The Flow's run is gone"
				case err != nil || r.State != "succeeded" && r.State != "failed" && r.State != "cancelled":
					return "running", ""
				case r.State == "succeeded":
					return "done", ""
				}
				return "failed", "The Flow's run " + r.State
			},
		}
	}
	cloudModule.RevokeKey = agentModule.RevokeKey
	cloudModule.KeyUsed = func(ctx context.Context, id string) bool {
		var used bool
		_ = db.QueryRow(ctx, `SELECT uses>0 FROM agent_keys WHERE id=$1`, id).Scan(&used)
		return used
	}
	cloudModule.OpenApproval, cloudModule.CloseApproval = approvalModule.Open, approvalModule.Close
	approvalModule.RegisterKind(cloud.ApprovalKind, approvals.Kind{Permit: cloudModule.ApprovalPermit, Resolved: cloudModule.ApprovalResolved})
	if has("changes") {
		cloudModule.ChangeGate = func(ctx context.Context, u platform.User, kind, label string, servers []string, automatic bool) error {
			origin := platform.OriginManual
			if automatic {
				origin = platform.OriginAutomation
			}
			d, err := changeModule.Check(ctx, changes.Request{Kind: kind, Resource: label, Label: label, Servers: servers, Actor: u, Origin: origin})
			if err != nil {
				return err
			}
			if !d.Allowed() {
				return errors.New(d.Reason)
			}
			return nil
		}
	}
	cloudModule.LinkFound = func(ctx context.Context, provider, externalID, ipv4 string) string {
		// The inventory's Server asset carrying the cloud instance ID (from
		// an agent that reports it), or else the public address.
		var env string
		_ = db.QueryRow(ctx, `SELECT substr(a.key,8) FROM inventory_identifiers i JOIN inventory_assets a ON a.id=i.asset_id
 WHERE a.key LIKE 'server:%' AND i.trusted AND ((i.scheme=$1 AND i.value=$2) OR ($3<>'' AND i.scheme='ip' AND i.value=$3))
 ORDER BY (i.scheme=$1) DESC LIMIT 1`, "cloud-instance:"+provider, externalID, ipv4).Scan(&env)
		return env
	}
	// The autoscaler reads the pools' Servers' host metrics (CPU and memory
	// use, sampled by Monitoring, dated by Core), each Server's newest
	// samples and a bounded number of them; a Server without a reported
	// memory total gives -1, which the autoscaler does not trust.
	cloudModule.Samples = func(ctx context.Context, servers []string, since time.Time) (map[string][]cloud.Sample, error) {
		read, err := monitoring.UsageSince(ctx, db, servers, since, monitoring.UsagePerServer)
		if err != nil {
			return nil, err
		}
		out := make(map[string][]cloud.Sample, len(read))
		for id, list := range read {
			for _, s := range list {
				out[id] = append(out[id], cloud.Sample{At: s.At, CPU: s.CPU, Memory: s.Memory})
			}
		}
		return out, nil
	}
	// Scale-in removes only Servers whose engine answered lately with no
	// containers and no volumes; the last check before a delete asks the
	// engine itself.
	cloudModule.Workloads = func(ctx context.Context, server string, fresh bool) (cloud.Workload, error) {
		n, v, at, err := containerModule.Workload(ctx, server, fresh)
		return cloud.Workload{Containers: n, Volumes: v, At: at}, err
	}
	// Cloud asks IaC which servers it manages, and IaC pools queue plans
	// (never applies) through it.
	if has("iac") {
		cloudModule.Iac = cloud.IacHooks{
			Managed: func(ctx context.Context, provider string, ids []string) map[string]cloud.IacRef {
				out := map[string]cloud.IacRef{}
				for id, r := range iacModule.Managed(ctx, provider, ids) {
					out[id] = cloud.IacRef{ProjectID: r.ProjectID, Project: r.Project, EnvironmentID: r.EnvironmentID, Environment: r.Environment, Address: r.Address}
				}
				return out
			},
			Readable: iacModule.Readable, Members: iacModule.Members, Target: iacModule.AutoscaleTarget, Pending: iacModule.AutoscalePending,
			Settled: iacModule.AutoscaleSettled,
			Plan: func(ctx context.Context, userID, env, variable string, from, count int, pool, reason string) (string, error) {
				run, err := iacModule.AutoscalePlan(ctx, userID, env, variable, from, count, pool, reason)
				switch {
				case errors.Is(err, iac.ErrAutoscalePending):
					return "", cloud.ErrIacPending
				case errors.Is(err, iac.ErrAutoscaleRefused):
					return "", cloud.IacRefused(err)
				}
				return run, err
			},
		}
	}
	cloudModule.Register(route("cloud", private))
	lead("cloud", func(ctx context.Context) error { go cloudModule.Run(ctx); return nil })
	if has("cloud") {
		inventoryModule.AddSource(cloudModule.InventorySource())
		metricsModule.Registry.Collect(cloudModule.ObserveSamples)
	}
	if has("iac") {
		inventoryModule.AddSource(iacModule.InventorySource())
		metricsModule.Registry.Collect(iacModule.ObserveSamples)
	}
	// Live updates: open pages and dialogs hear what changed and refetch.
	// Its triggers watch tables of the modules above, so it starts after
	// them; the active Core serves the streams, as standbys forward them.
	liveModule, err := liveupdates.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	liveModule.CanReadPath, liveModule.Sockets, liveModule.Readable = a.CanReadPath, live, tenancy.Readable
	liveModule.Register(private)
	lead("live", func(ctx context.Context) error { go liveModule.Run(ctx); return nil })
	// The performance layer reaches the modules that use it
	// (docs/PERFORMANCE.md).
	env.Perf, agentModule.Perf, monitorModule.Perf, a.Perf = perf, perf, perf, perf
	a.Limits = limits
	// Changes the live channel hears (triggers, state, missed events)
	// replace the generations of what they show.
	liveModule.Changed = func(changes []liveupdates.Change, resync bool) { perfChanged(perf, changes, resync) }
	proxmoxModule.Perf, registryModule.Perf, cloudModule.Perf, firewallModule.Perf = perf, perf, perf, perf
	performanceModule.WriteSeen, performanceModule.WriteSamples = agentModule.WriteSeen, monitorModule.WriteSamples
	// A Server's cached state that changed is announced to open pages.
	stateCache.Changed = func(server, kind string) {
		liveModule.StateChanged(context.Background(), statePath(server, kind), kind)
	}
	// Every API operation is recorded before it runs (see the audit module).
	// A change the change calendar refuses answers 423 (or 409 for an
	// approval) with the decision, whatever error the handler wrote.
	// Middleware of a module the edition does not serve is left out; in
	// the full edition this is auditModule.Inner(searchModule.Watch(
	// liveModule.Watch(platform.QuotaRefusals(changes.Refusals(guarded))))).
	watched := guarded
	if has("changes") {
		watched = changes.Refusals(watched)
	}
	// A change a tenant's quota refuses answers 409 with the limit, whatever
	// error the handler wrote (docs/TENANCY.md, "Quotas").
	watched = platform.QuotaRefusals(watched)
	// Page reads may be answered from the performance layer's cache;
	// a refresh reads past it.
	watched = perfcache.Middleware(perf.Responses(watched))
	watched = liveModule.Watch(stateWrites(stateCache, watched))
	if has("search") {
		watched = searchModule.Watch(watched)
	}
	recorded := auditModule.Inner(watched)
	(&apimodule.Module{Handler: Security(a.Protect(recorded)), Secure: secure, Edition: opts.Edition}).Register(private)
	// Dashboards read their widgets' data in process, through the same
	// authentication, authorization and filtering as the API.
	dashboardModule, err := dashboards.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	dashboardModule.API = Security(a.Protect(recorded))
	if has("startpage") {
		dashboardModule.Landing = startModule.Landing
	}
	dashboardModule.Register(route("dashboards", private))
	// Observe: WeManageIt's own metrics, logs and traces, data sources,
	// ingestion, rules and Grafana import (observability-workspace.md).
	obsModule, err := observability.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	obsModule.API = Security(a.Protect(recorded))
	obsModule.Recent = a.Recent
	// Subscriptions may listen to a broker that is a saved Connection.
	obsModule.Connections, obsModule.ConnectionUsed = connModule, connModule.Done
	// Panel streams close when their session ends or their access goes.
	obsModule.SessionCheck, obsModule.Sockets = a.SessionAlive, live
	toAlert := func(e observability.Event) alerts.Event {
		files := make([]alerts.Attachment, len(e.Attachments))
		for i, f := range e.Attachments {
			files[i] = alerts.Attachment{Name: f.Name, ContentType: f.ContentType, Data: f.Data, Detail: f.Detail}
		}
		out := alerts.Event{Key: e.Key, Type: e.Type, Level: e.Level, EnvironmentID: e.EnvironmentID, Title: e.Message, Message: e.Message, Details: e.Details, Attachments: files, Route: e.Route}
		if e.ServiceID != "" {
			out.ResourceKind, out.ResourceID, out.ResourceName = "service", e.ServiceID, e.Service
		}
		return out
	}
	obsModule.Raise = func(ctx context.Context, e observability.Event) error { return alertModule.Raise(ctx, toAlert(e)) }
	obsModule.Resolve = alertModule.Resolve
	obsModule.Notify = func(ctx context.Context, e observability.Event) error { return alertModule.Notify(ctx, toAlert(e)) }
	obsModule.SelfMetrics = func(ctx context.Context, w io.Writer) error { return metricsModule.Registry.Write(ctx, w) }
	obsModule.Instance, _ = os.Hostname()
	// Core's own spans and service logs go to Observe's store only in an
	// edition that runs Observe, which flushes it.
	if has("observability") {
		otelModule.Tracer.SetLocal(0.1, obsModule.LocalSpans)
		logExport := serviceLogs.Export
		serviceLogs.Export = func(l servicelogs.Line) {
			if logExport != nil {
				logExport(l)
			}
			obsModule.ServiceLog(l.At, l.Level, l.Source, l.Message)
		}
	}
	dashboardModule.FetchGrafanaCom = obsModule.FetchGrafanaCom
	// Security analytics: detection rules over the firewall's event store,
	// traffic, the audit trail and (where Observe runs) Observe's logs.
	// A hit raises an alert; nothing here bans or blocks (docs/DETECTIONS.md).
	secAnalytics, err := secanalytics.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	secAnalytics.Firewall, secAnalytics.CanRead, secAnalytics.CanWrite, secAnalytics.HasRight = firewallModule, a.CanRead, a.CanWrite, a.HasRight
	firewallModule.Linked = secAnalytics.Linked
	secAnalytics.Raise, secAnalytics.Resolve = alertModule.Raise, alertModule.Resolve
	// The secret scanner's fingerprint key is sealed with the master key.
	secAnalytics.Vault = vault
	// File integrity scans go through the agent, read-only (docs/FILE-INTEGRITY.md).
	secAnalytics.FIMScan = agentModule.FIMScan
	secAnalytics.HostGroups = firewallModule.HostGroups
	secAnalytics.Accounts, secAnalytics.OpenApproval, secAnalytics.StepUp = a, approvalModule.Open, a.Recent
	approvalModule.RegisterKind(secanalytics.AccountApprovalKind, approvals.Kind{Permit: secAnalytics.AccountApprovalPermit, Resolved: secAnalytics.AccountApprovalResolved})
	// Cases (docs/CASES.md) keep uploads in the binary data store Flows
	// use, under an owner of their own, and link to Incidents as the person
	// may see them.
	secAnalytics.Files = caseFiles{flowModule}
	// Configuration assessment (docs/ASSESSMENTS.md) runs Compliance's
	// assessment packs through the agent's read-only facts and ranks
	// Servers with Vulnerabilities' counts (as the reader may see them) and
	// the firewall's exposure findings. Where the Compliance pages are not
	// served (WeSecureIt), its waivers still expire on time from here.
	secAnalytics.Assess = complianceModule
	secAnalytics.VulnCounts = func(ctx context.Context, u platform.User, envs []string) (map[string]secanalytics.VulnCounts, error) {
		in, err := vulnModule.ServerCounts(ctx, u, envs)
		if err != nil {
			return nil, err
		}
		out := make(map[string]secanalytics.VulnCounts, len(in))
		for id, c := range in {
			out[id] = secanalytics.VulnCounts(c)
		}
		return out, nil
	}
	if !has("compliance") {
		secAnalytics.ExpireWaivers = complianceModule.ExpireWaivers
	}
	if has("incidents") {
		secAnalytics.ReadIncident = func(r *http.Request, ref string) (secanalytics.IncidentRef, bool) {
			i, _, ok := incidentModule.ReadIncident(r, ref)
			if !ok {
				return secanalytics.IncidentRef{}, false
			}
			return secanalytics.IncidentRef{ID: i.ID, Number: i.Number, Title: i.Title, State: i.State}, true
		}
	}
	if has("observability") {
		secAnalytics.Logs = secanalytics.ObserveLogs(obsModule.Store)
		// Firewall's Log Inputs read appliances' lines as they are stored.
		obsModule.WatchLogs, firewallModule.RecentLogs = firewallModule.WatchLogs, firewall.ObserveLines(obsModule.Store)
		// Security analytics' secret scanner may mask secrets in log
		// lines before Observe stores them (off by default).
		obsModule.MaskLogs = secAnalytics.MaskLog
	}
	// Security reports go to the Alerters like Vulnerabilities' weekly
	// report, and include its burn-down as the reader may see it.
	secAnalytics.Notify = func(ctx context.Context, key, title, message string) error {
		return alertModule.Notify(ctx, alerts.Event{Key: key, Type: alerts.SecurityReport, Level: "info", Title: title, Message: message})
	}
	if has("vulnerabilities") {
		secAnalytics.BurnDown = func(ctx context.Context, u platform.User, envs []string, from, to time.Time) (secanalytics.VulnBurnDown, bool, error) {
			b, ok, err := vulnModule.BurnDown(ctx, u, envs, from, to)
			out := secanalytics.VulnBurnDown{Days: make([]secanalytics.VulnBurnDay, 0, len(b.Days)), Opened: b.Opened, Fixed: b.Fixed, OpenAtStart: b.OpenAtStart, OpenNow: b.OpenNow}
			for _, d := range b.Days {
				out.Days = append(out.Days, secanalytics.VulnBurnDay(d))
			}
			return out, ok, err
		}
	}
	secAnalytics.Register(route("secanalytics", private))
	lead("secanalytics", func(ctx context.Context) error { go secAnalytics.Run(ctx); return nil })
	// Secrets Management (docs/SECRETS.md): the inventory of what the other
	// modules keep, revealing and rotating it. It holds no values itself.
	secretsModule, err := secrets.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	secretsModule.StepUp, secretsModule.Limited = a.Recent, a.Limited
	pluginModule.Host.SecretFolders = func(ctx context.Context, server string) ([]string, error) {
		list, err := secretsModule.Folders(ctx, server)
		if err != nil {
			return nil, err
		}
		root, err := agentModule.SecretRoot(ctx, server)
		if root != "" {
			list = append(list, root)
		}
		return list, err
	}
	secretsModule.Raise, secretsModule.Resolve, secretsModule.Remind = alertModule.Raise, alertModule.Resolve, alertModule.Notify
	secretsModule.Containers = func(ctx context.Context, environmentID string) ([]secrets.Container, error) {
		list, err := containerModule.SharedBindings(ctx, environmentID)
		out := make([]secrets.Container, len(list))
		for i, c := range list {
			out[i] = secrets.Container(c)
		}
		return out, err
	}
	secretsModule.Credentials = func(ctx context.Context, visit func(secrets.CredentialValue)) error {
		return connModule.EachSecret(ctx, func(id, field, value string) {
			visit(secrets.CredentialValue{ID: id, Field: field, Value: value})
		})
	}
	secretsModule.Texts = func(ctx context.Context, visit func(secrets.Text)) []string {
		skipped := gitModule.Texts(ctx, func(repository, path, body string) {
			visit(secrets.Text{Kind: "git", Place: repository, Detail: path, Body: body})
		})
		rows, err := db.Query(ctx, `SELECT id::text FROM environments WHERE tenant_id=1 AND kind<>'kubernetes'`)
		if err != nil {
			return skipped
		}
		servers, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, id := range servers {
			err := containerModule.Texts(ctx, id, func(t containers.Text) {
				kind := "env"
				if t.File {
					kind = "file"
				}
				visit(secrets.Text{Kind: kind, ServerID: id, Place: t.Container, Detail: t.Detail, Body: t.Body, Bound: t.Bound})
			})
			if err != nil {
				skipped = append(skipped, id)
			}
		}
		return skipped
	}
	secretsModule.Commits = secrets.CommitSource{
		Repositories: func(ctx context.Context) ([]secrets.CommitRepo, error) {
			list, err := gitModule.ScanRepos(ctx)
			out := make([]secrets.CommitRepo, len(list))
			for i, r := range list {
				out[i] = secrets.CommitRepo(r)
			}
			return out, err
		},
		Read: func(ctx context.Context, id, since string, limit int, visit func(secrets.CommitText)) (secrets.CommitRead, error) {
			read, err := gitModule.CommitTexts(ctx, id, since, limit, func(t gitmodule.CommitText) { visit(secrets.CommitText(t)) })
			return secrets.CommitRead(read), err
		},
	}
	gitModule.Pushed = secretsModule.CommitPushed
	// Security analytics' scan of logs can look for the inventory's values.
	secAnalytics.Inventory = func(ctx context.Context) ([]secanalytics.KnownSecret, error) {
		list, err := secretsModule.KnownValues(ctx)
		out := make([]secanalytics.KnownSecret, len(list))
		for i, x := range list {
			out[i] = secanalytics.KnownSecret(x)
		}
		return out, err
	}
	secAnalytics.Logged = func(ctx context.Context, list []secanalytics.LoggedSecret) error {
		out := make([]secrets.Logged, len(list))
		for i, x := range list {
			out[i] = secrets.Logged(x)
		}
		return secretsModule.NoteLogged(ctx, out)
	}
	secretsModule.PluginRotators = func(ctx context.Context) ([]secrets.PluginRotator, error) {
		list, err := pluginModule.SecretRotators(ctx)
		out := []secrets.PluginRotator{}
		for _, r := range list {
			out = append(out, secrets.PluginRotator{Plugin: r.Plugin, Name: r.Name, Digest: r.Digest, SecretRotator: r.Rotator})
		}
		return out, err
	}
	pluginModule.Busy = secretsModule.PluginBusy
	secretsModule.RunRotator = func(ctx context.Context, p secrets.PluginRotator, handler string, args map[string]any, hosts, values []string) (json.RawMessage, error) {
		return pluginModule.RunSecretRotator(ctx, p.Plugin, p.Digest, handler, args, hosts, values)
	}
	secretsModule.Deliver = agentModule.SecretFiles
	agentModule.Connected = secretsModule.ServerConnected
	secretsModule.Reload = func(ctx context.Context, server string, x secrets.FileReload) error {
		return containerModule.Tell(ctx, server, x.Container, x.Signal)
	}
	secretsModule.ApprovalOpen, secretsModule.ApprovalRehearse = approvalModule.Open, approvalModule.Rehearse
	secretsModule.Jobs = queue
	secretsModule.Keyring = keys
	keys.Movers["action codebases"], keys.Movers["workspace keys in a backend"] = actionModule.Reseal, connModule.Reseal
	// What is under a key derived from the master key moves as well.
	keys.Derived["session recordings"], keys.Derived["files of flow runs"] = remoteModule.Rekey, flowModule.RekeyBinary
	keys.Derived["search index"], keys.Derived["fingerprints"] = searchModule.Rekey, secretsModule.Rekey
	keys.Committing = append(keys.Committing, auditModule.Relink)
	// Backends are checked, and the accounts they lend renewed and ended,
	// by the module that keeps them.
	connModule.StepUp, connModule.HealthSettings = a.Recent, secretsModule.HealthSettings
	connModule.Agree = secretsModule.Agree
	connModule.Alert = func(ctx context.Context, open bool, key, id, name, level, title, message string) error {
		if !open {
			return alertModule.Resolve(ctx, key, message)
		}
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: alerts.SecretBackend, Level: level, ResourceKind: "secret_backend", ResourceID: id, ResourceName: name, Title: title, Message: message})
	}
	lead("connresources", func(ctx context.Context) error { go connModule.Run(ctx); return nil })
	stackModule.SecretFiles = func(ctx context.Context, in stacks.SecretFiles) (stacks.SecretFilesState, error) {
		dir, changed, done, err := secretsModule.PlaceStackFiles(ctx, secrets.StackFiles(in))
		return stacks.SecretFilesState{Dir: dir, Changed: changed, Done: done}, err
	}
	secretsModule.Redeploy = redeployForSecret(queue, stackModule, containerModule)
	secretsModule.MayDeploy = func(ctx context.Context, u secrets.Usage) error {
		if u.Kind != "stack" {
			return nil
		}
		return stackModule.Agreed(ctx, u.Ref)
	}
	secretsModule.Connect = func(ctx context.Context, job, credential, dialect string) (string, error) {
		var actor string
		if err := db.QueryRow(ctx, `SELECT COALESCE(actor_id::text,'') FROM jobs WHERE id::text=$1`, job).Scan(&actor); err != nil {
			return "", err
		}
		dsn, _, err := connModule.Connection(ctx, workspaces.DefaultID, actor, job, credential, dialect)
		return dsn, err
	}
	secretsModule.SignIn = func(ctx context.Context, job, credential string) (string, string, error) {
		var actor string
		if err := db.QueryRow(ctx, `SELECT COALESCE(actor_id::text,'') FROM jobs WHERE id::text=$1`, job).Scan(&actor); err != nil {
			return "", "", err
		}
		return connModule.HTTPSignIn(ctx, workspaces.DefaultID, actor, job, credential)
	}
	secretsModule.Fields = connModule
	if has("changes") {
		secretsModule.Frozen = func(ctx context.Context, tx pgx.Tx, c secrets.Change) (func(job string) error, error) {
			origin := "manual"
			if c.Automatic {
				origin = "schedule"
			}
			// Decided and recorded like every other change: a refusal, an
			// override and an approved change request leave their entry.
			_, record, err := changeModule.Decide(ctx, tx, changes.Request{Kind: secrets.JobKind, Resource: c.Resource, Label: c.Label, Servers: c.Servers, Actor: c.Actor, Origin: origin})
			return record, err
		}
	}
	queue.HandleLong(secrets.JobKind, secretsModule.HandleJob, secrets.RotationLimit)
	approvalModule.RegisterKind(secrets.ApprovalKind, approvals.Kind{StepUp: true, Permit: secretsModule.ApprovalPermit, Resolved: secretsModule.ApprovalResolved})
	secretsModule.Watch()
	secretsModule.Register(route("secrets", private))
	lead("secrets", func(ctx context.Context) error { go secretsModule.Run(ctx); return nil })
	// Every edition finishes a replacement of the master key that was started.
	lead("settings", func(ctx context.Context) error { go keys.RunWorker(ctx); return nil })
	if has("secrets") {
		stackModule.ValueInUse = secretsModule.InUse
	}
	// A standalone edition keeps Observe to what it serves: no storage
	// engines, collectors or profiles without add-ons, no container
	// discovery without containers (WeObserveIt; observability/edition.go),
	// and dashboards offer no widgets of absent modules.
	if !opts.Edition.IsFull() {
		obsModule.Serves = has
		obsModule.ServedFamilies()
		dashboardModule.Serves = has
	}
	// Alert rules mute during Status maintenance windows where Status runs.
	if has("uptime") {
		observability.MaintenanceActive = uptimeModule.MaintenanceActive
	}
	if has("observability") {
		agentModule.OnTelemetry = obsModule.AgentCheckin
		agentModule.TelemetryConfig = func(ctx context.Context, env string) ([]byte, error) {
			return json.Marshal(obsModule.AgentConfigFor(ctx, env))
		}
	}
	obsModule.PushAgentConfig = agentModule.PushTelemetryConfig
	obsModule.AgentSNMP = agentModule.ReadSNMP
	// Data sources marked "reach through agent" go out as the agent's
	// "http" task (the agent needs -plugin-relay), after Core's guard checks.
	obsModule.AgentHTTP = observability.AgentHTTPVia(agentModule.Relay)
	// CSV and SQLite data sources can read a file of a share, through the
	// grants of the account that added them.
	if fileshareModule != nil {
		obsModule.ShareRead = fileshareModule.ReadFor
	}
	// Container scrape discovery reads the Server's live container list,
	// where the edition serves containers.
	if has("containers") {
		obsModule.Containers = containerModule.List
	}
	obsModule.ServerHost = func(ctx context.Context, environmentID string) string {
		e, _, err := env.Get(ctx, environmentID)
		if err != nil {
			return ""
		}
		return observability.EndpointHost(e.Endpoint)
	}
	// Storage engines, collectors and profilers are Core add-ons: an edition
	// without add-ons leaves those it may find from the full WeManageIt
	// inactive.
	obsModule.Addons = func(ctx context.Context) []observability.AddonState {
		if !has("addons") {
			return nil
		}
		engines, err := addonModule.Engines(ctx)
		if err != nil {
			return nil
		}
		var out []observability.AddonState
		for _, e := range engines {
			out = append(out, observability.AddonState{ID: e.Installation, Name: e.Addon, Signal: e.Signal, Installed: e.URL != "" && e.Status == "running",
				Server: e.Environment, URL: e.URL, State: strings.TrimSpace(e.Status + " " + e.Detail)})
		}
		return out
	}
	// Cost view: plugin cost lines (contributes.costs), manual costs, ECB
	// rates, Observe's container use for unit costs, budget alerts.
	costModule, err := costs.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	// Proxmox writes its metrics to Observe and reads node costs for its
	// cost view (docs/PROXMOX.md#metrics, #costs).
	proxmoxModule.History = func(ctx context.Context, b ingest.Batch) error { return obsModule.WriteOn(ctx, "proxmox", "", b) }
	proxmoxModule.NodeCosts = costModule.ProxmoxNodeCosts
	firewallModule.GuestEgress = func(ctx context.Context) ([]firewall.GuestEgress, error) {
		list, err := proxmoxModule.GuestPaths(ctx)
		out := make([]firewall.GuestEgress, 0, len(list))
		for _, g := range list {
			out = append(out, firewall.GuestEgress{Cluster: g.Cluster, Name: g.Name, Node: g.Node, EnvironmentID: g.EnvironmentID, VMID: g.VMID, Bridges: g.Bridges, Egress: g.Egress, Firewall: g.Firewall, Expected: g.Expected, Profile: g.Profile})
		}
		return out, err
	}
	// Expose through the proxy (docs/PROXMOX.md#expose): reverse proxy
	// plugins publish, Network Paths records the intent, and each module's
	// rights apply to the person themselves.
	proxmoxModule.Publishers = func(ctx context.Context) ([]proxmox.Publisher, error) {
		list, err := pluginModule.Publishers(ctx)
		out := make([]proxmox.Publisher, 0, len(list))
		for _, p := range list {
			conns := make([]proxmox.PublishConnection, 0, len(p.Connections))
			for _, c := range p.Connections {
				conns = append(conns, proxmox.PublishConnection{ID: c.ID, Name: c.Name})
			}
			out = append(out, proxmox.Publisher{Plugin: p.Plugin, Name: p.Name, Label: p.Label, Right: p.Right, Connections: conns})
		}
		return out, err
	}
	proxmoxModule.PublishCall = pluginModule.Publish
	proxmoxModule.HoldsRight = a.UserHoldsRight
	proxmoxModule.ActiveUser, proxmoxModule.PublicURL = a.ActiveUser, actionModule.PublicURL
	proxmoxModule.WithdrawIntent = firewallModule.WithdrawIntent
	proxmoxModule.MayDeclare, proxmoxModule.DeclareIntent = firewallModule.MayDeclare, firewallModule.DeclareIntent
	firewallModule.Mesh = func(ctx context.Context) ([]firewall.MeshReport, error) {
		list, err := pluginModule.Mesh(ctx)
		out := make([]firewall.MeshReport, 0, len(list))
		for _, r := range list {
			out = append(out, firewall.MeshReport{Source: r.Source, Raw: r.Raw})
		}
		return out, err
	}
	costModule.Sources = func(ctx context.Context) ([]costs.PluginSource, error) {
		list, err := pluginModule.CostSources(ctx)
		out := make([]costs.PluginSource, 0, len(list))
		for _, s := range list {
			out = append(out, costs.PluginSource{Plugin: s.Plugin, Name: s.Name, Connection: s.Connection, Label: s.Label, Every: s.Every, Months: s.Months})
		}
		return out, err
	}
	costModule.Lines = pluginModule.CostLines
	costModule.Vector = func(ctx context.Context, expr string, at time.Time) ([]costs.Sample, error) {
		list, err := obsModule.Vector(ctx, expr, at)
		out := make([]costs.Sample, 0, len(list))
		for _, s := range list {
			out = append(out, costs.Sample{Labels: s.Labels, Value: s.Value})
		}
		return out, err
	}
	costModule.Raise, costModule.Resolve = alertModule.Raise, alertModule.Resolve
	costModule.CanRead, costModule.HasRight, costModule.StepUp = a.CanRead, a.HasRight, a.Recent
	costModule.Register(route("costs", private))
	lead("costs", func(ctx context.Context) error { go costModule.Run(ctx); return nil })
	// Right-sizing reads Observe's container and host metrics and the Cost
	// view's forecasts, and replaces a container only through Core's API as
	// the person who asked (docs/RIGHT-SIZING.md).
	sizingModule, err := rightsizing.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	sizingModule.Vector = func(ctx context.Context, expr string, at time.Time) ([]rightsizing.Sample, error) {
		list, err := obsModule.Vector(ctx, expr, at)
		out := make([]rightsizing.Sample, 0, len(list))
		for _, s := range list {
			out = append(out, rightsizing.Sample{Labels: s.Labels, Value: s.Value})
		}
		return out, err
	}
	sizingModule.Range = func(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]rightsizing.Points, error) {
		list, err := obsModule.Range(ctx, expr, start, end, step)
		out := make([]rightsizing.Points, 0, len(list))
		for _, p := range list {
			out = append(out, rightsizing.Points{Labels: p.Labels, Values: p.Values})
		}
		return out, err
	}
	if has("costs") {
		sizingModule.Costs = costModule.Forecasts
	}
	if has("containers") && has("approvals") {
		sizingModule.API = chatModule.API
	}
	sizingModule.CanRead, sizingModule.CanExecute, sizingModule.HasRight, sizingModule.StepUp = a.CanRead, a.CanExecute, a.HasRight, a.Recent
	sizingModule.ActiveUser, sizingModule.OpenApproval = a.ActiveUser, approvalModule.Open
	approvalModule.RegisterKind(rightsizing.ApprovalKind, approvals.Kind{StepUp: true, Permit: sizingModule.ApprovalPermit, Resolved: sizingModule.ApprovalResolved})
	sizingModule.Register(route("rightsizing", private))
	lead("rightsizing", func(ctx context.Context) error { go sizingModule.Run(ctx); return nil })
	// The Alloy Gateway add-on: Observe renders its configuration and
	// issues its token at install, and revokes the token when it goes.
	obsModule.CoreURL, obsModule.CoreCA = actionModule.PublicURL, certificateModule.AgentTrust
	obsModule.Collectors = func(ctx context.Context) []observability.CollectorState {
		if !has("addons") {
			return nil
		}
		list, err := addonModule.Collectors(ctx)
		if err != nil {
			return nil
		}
		var out []observability.CollectorState
		for _, c := range list {
			out = append(out, observability.CollectorState{ID: c.Installation, Name: c.Name, Server: c.Environment, ServerID: c.EnvironmentID, Status: c.Status,
				Detail: c.Detail, GRPC: c.GRPC, HTTP: c.HTTP, Config: c.Config, Values: c.Values})
		}
		return out
	}
	addonModule.Provide = map[string]func(context.Context, addons.Provision) (addons.Provided, error){
		"alloy-gateway": func(ctx context.Context, in addons.Provision) (addons.Provided, error) {
			values, installed, failed, err := obsModule.ProvisionGateway(ctx, in.Name, in.Values)
			return addons.Provided{Values: values, Installed: installed, Failed: failed}, err
		},
		// The Alloy Profiler (eBPF, privileged): its token is bound to the
		// Server it profiles.
		"alloy-profiler": func(ctx context.Context, in addons.Provision) (addons.Provided, error) {
			values, installed, failed, err := obsModule.ProvisionProfiler(ctx, in.EnvironmentID, in.Name)
			return addons.Provided{Values: values, Installed: installed, Failed: failed}, err
		},
		// The Registry (zot): its clean-up and scans are rendered from what
		// was chosen, and its account is saved under Registries.
		"registry": func(_ context.Context, in addons.Provision) (addons.Provided, error) {
			return addons.ProvideRegistry(in, func(ctx context.Context, x addons.RegistryAccount) {
				if err := registryModule.SaveAddon(ctx, x.Deployment, x.Name, x.Address, x.Username, x.Password); err != nil {
					slog.ErrorContext(ctx, "Could not save the Registry add-on under Registries", "error", err)
				}
			})
		},
	}
	addonModule.Removed = map[string]func(context.Context, string){"alloy-gateway": obsModule.CollectorRemoved, "alloy-profiler": obsModule.CollectorRemoved, "registry": registryModule.RemoveAddon}
	addonModule.Superseded = map[string]func(context.Context, string){"alloy-gateway": obsModule.CollectorSuperseded, "alloy-profiler": obsModule.CollectorSuperseded,
		// The saved registry is changed in place.
		"registry": func(context.Context, string) {}}
	addonModule.StepUp = a.Recent
	obsModule.Profilers = func(ctx context.Context) []observability.ProfilerState {
		if !has("addons") {
			return []observability.ProfilerState{}
		}
		list, err := addonModule.Deployments(ctx, "alloy-profiler")
		if err != nil {
			return nil
		}
		out := []observability.ProfilerState{}
		for _, d := range list {
			out = append(out, observability.ProfilerState{ID: d.ID, Name: d.Project, ServerID: d.EnvironmentID, Server: d.Environment, Status: d.Status})
		}
		return out
	}
	obsModule.Renderers = func(ctx context.Context) []observability.RendererState {
		if !has("addons") {
			return nil
		}
		list, err := addonModule.Renderers(ctx)
		if err != nil {
			return nil
		}
		out := []observability.RendererState{}
		for _, r := range list {
			out = append(out, observability.RendererState{URL: r.URL, Status: r.Status})
		}
		return out
	}
	obsModule.Dashboard = dashboardModule.Read
	// Apps are drawn by the same Renderer, and sent like any alert.
	appModule.Draw = func(ctx context.Context, d apps.Drawing) ([]byte, error) {
		return obsModule.DrawPage(ctx, observability.PageDrawing{Path: d.Path, Header: d.Header, HeaderValue: d.HeaderValue, Format: d.Format,
			Width: d.Width, Height: d.Height, Ready: d.Ready, HeightExpression: d.HeightWhenSet})
	}
	appModule.Send = func(ctx context.Context, f apps.ReportFile) error {
		return alertModule.Notify(ctx, alerts.Event{Key: f.Key, Type: alerts.AppReport, Level: "info", Title: f.Name,
			Message: "Report " + f.Name + " of the app " + f.App, Details: map[string]string{"report": f.Name, "app": f.App, "path": "/apps/" + f.Path},
			Attachments: []alerts.Attachment{{Name: f.FileName, ContentType: f.Type, Data: f.Data}}, Route: f.Recipients})
	}
	lead("app-reports", appModule.RunReports)
	obsModule.ProvisionDashboards = dashboardModule.Provision
	obsModule.ImportDashboard = func(ctx context.Context, r *http.Request, raw json.RawMessage, inputs map[string]string, folder string, keep bool) (string, []grafana.PanelReport, error) {
		// Migrated dashboards keep their folder: found by title, made when missing.
		folderID, err := dashboardModule.FolderByTitle(ctx, r, folder)
		if err != nil {
			return "", nil, err
		}
		return dashboardModule.ImportGrafana(ctx, r, raw, inputs, folderID, keep)
	}
	obsModule.ReachOf = func(ctx context.Context, userID string) (platform.Reach, platform.User, error) {
		var u platform.User
		if err := db.QueryRow(ctx, `SELECT id::text, username, role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
			return nil, u, err
		}
		req, _ := http.NewRequestWithContext(platform.WithUser(ctx, u), "GET", "/", nil)
		return a.Reach(req, "read"), u, nil
	}
	obsModule.ReachAt = func(ctx context.Context, userID, level string) (platform.Reach, platform.User, error) {
		var u platform.User
		if err := db.QueryRow(ctx, `SELECT id::text, username, role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
			return nil, u, err
		}
		req, _ := http.NewRequestWithContext(platform.WithUser(ctx, u), "GET", "/", nil)
		return a.Reach(req, level), u, nil
	}
	obsModule.SLO = sloSources{db: db, uptime: uptimeModule}.hooks()
	uptimeModule.SLOs = publicSLOs(obsModule)
	obsModule.Register(route("observability", private), route("observability", public))
	// Kill Switches (docs/KILL-SWITCHES.md): every kill switch on one page,
	// and Kill All.
	killModule, err := killswitches.New(migrationCtx, db, queue)
	if err != nil {
		return nil, err
	}
	killModule.StepUp = a.Recent
	aiModule.KillRecorded, aiModule.KillExplained = killModule.Record, killModule.Explained
	cloudModule.KillRecorded, secAnalytics.KillRecorded = killModule.Record, killModule.Record
	if has("ai") {
		killModule.Switches = append(killModule.Switches, killswitches.Switch{ID: "ai", Title: "AI", Description: "The assistant, AI clients, and AI steps in Flows", InAll: true, Page: "AI policy",
			Stopped: aiModule.Killed, Running: aiModule.Replying, Set: aiModule.SetKillTx, Explain: aiModule.ExplainKillTx})
	}
	killModule.Switches = append(killModule.Switches, killswitches.JobSwitches(queue)...)
	if has("cloud") {
		killModule.Switches = append(killModule.Switches, killswitches.Switch{ID: "cloud", Title: "Cloud Changes", Description: "Creating, resizing and destroying cloud servers", Page: "Cloud",
			Stopped: cloudModule.Paused, Running: cloudModule.Changing, Set: cloudModule.SetPausedTx, Explain: cloudModule.ExplainPauseTx})
	}
	if has("secanalytics") {
		killModule.Switches = append(killModule.Switches,
			killswitches.Switch{ID: "fim", Title: "File Integrity Scans", Description: "Scans of files on every Server", Page: "File Integrity", Stopped: secAnalytics.FIMStopped, Running: secAnalytics.FIMScanning,
				Set: func(ctx context.Context, tx pgx.Tx, _ platform.User, stop bool, _ string) error {
					return secAnalytics.SetFIMStoppedTx(ctx, tx, stop)
				}},
			killswitches.Switch{ID: "assessments", Title: "Assessments", Description: "Security assessments of every Server", Page: "Assessments", Stopped: secAnalytics.AssessStopped, Running: secAnalytics.Assessing,
				Set: func(ctx context.Context, tx pgx.Tx, _ platform.User, stop bool, _ string) error {
					return secAnalytics.SetAssessStoppedTx(ctx, tx, stop)
				}})
	}
	killModule.Register(private)
	lead("observability", obsModule.Start)
	if has("ai") {
		// An AI client without a valid token learns where to sign in
		// (RFC 9728): a 401 from /api/mcp names the resource metadata.
		public.Handle("/api/", aiModule.Challenge(a.Protect(recorded)))
	} else {
		public.Handle("/api/", a.Protect(recorded))
	}
	replicaModule, err := replicas.New(migrationCtx, db, vault, opts.HighAvailability)
	if err != nil {
		return nil, err
	}
	addonModule.CoreID = func() string { return replicaModule.ID }
	remoteModule.CoreID = func() string { return replicaModule.ID }
	// Standbys forward protocol connections (SFTP) to the active Core.
	fileshareModule.Standby = func() bool { return replicaModule.Role() == platform.RoleStandby }
	fileshareModule.Tunnel, fileshareModule.Forwarded = replicaModule.Tunnel, replicas.Forwarded
	fileshareModule.RegisterTunnel(route("fileshare", public))
	replicaModule.Trust = certificateModule.Own
	replicaModule.Register(private)
	// step-ca (Core add-on): agent certificates and SSH Logins through
	// Core's own provisioners.
	stepcaModule, err := stepca.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	stepcaModule.Agents, stepcaModule.Deployments, stepcaModule.Files = agentModule, addonModule.Deployments, containerModule
	stepcaModule.Tunnel, stepcaModule.StepUp, stepcaModule.Instance = agentModule.Tunnel, a.Recent, obsModule.Instance
	stepcaModule.Raise = func(ctx context.Context, key, level, title, message string) error {
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: alerts.InstanceHealth, Level: level, Title: title, Message: message, ResourceKind: "addon", ResourceID: stepca.Addon, ResourceName: "step-ca"})
	}
	stepcaModule.Resolve = alertModule.Resolve
	stepcaModule.Register(route("stepca", private))
	agentModule.StepCA = stepcaModule
	agentModule.CoreID = func() string { return replicaModule.ID }
	if err = agentModule.LoadAnchors(migrationCtx); err != nil {
		return nil, err
	}
	terminalModule.SSH, terminalModule.StepUp = stepcaModule, a.Recent
	lead("stepca", func(ctx context.Context) error { go stepcaModule.Run(ctx); return nil })
	// Databases: live views of PostgreSQL and Valkey (docs/DATABASES.md).
	// Discovery reads containers only in editions that manage them.
	databaseModule, err := databases.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	if err = databaseModule.UseCoreValkey(migrationCtx, opts.Valkey); err != nil {
		return nil, err
	}
	databaseModule.Tunnel, databaseModule.HasRight = agentModule.Tunnel, a.HasRight
	// Postgres has no network counters: the database container's traffic
	// comes from the container metrics agents send to Observe.
	databaseModule.Traffic = func(ctx context.Context, env, container string) (float64, float64, bool, error) {
		sel := `{wmi_environment=` + strconv.Quote(env) + `,name=` + strconv.Quote(container) + `}`
		read := func(metric string) (float64, bool, error) {
			list, err := obsModule.Vector(ctx, `sum(rate(`+metric+sel+`[2m]))`, time.Now())
			if err != nil || len(list) == 0 {
				return 0, false, err
			}
			return list[0].Value, true, nil
		}
		in, ok, err := read("container_network_receive_bytes_total")
		if err != nil || !ok {
			return 0, 0, false, err
		}
		out, ok, err := read("container_network_transmit_bytes_total")
		return in, out, ok, err
	}
	if has("containers") {
		databaseModule.Containers = containerModule.List
	}
	// History goes to Observe's metrics store through its write API, and
	// the starter alert rules raise database alerts like any other.
	databaseModule.History = func(ctx context.Context, env string, b ingest.Batch) error {
		return obsModule.WriteOn(ctx, "databases", env, b)
	}
	databaseModule.Raise, databaseModule.Resolve, databaseModule.OpenAlerts = alertModule.Raise, alertModule.Resolve, alertModule.OpenKeys
	// A starved pool or a stuck dispatcher links to Core's own database,
	// where the edition has the Databases page.
	if has("databases") {
		healthModule.DatabaseLink = "#Databases?db=" + databases.CorePostgresID + "&tab=activity"
	}
	databaseModule.Register(route("databases", private))
	lead("databases", func(ctx context.Context) error { databaseModule.Start(ctx); return nil })
	// Network Quality: agents measure the network between servers
	// (docs/NETWORK-QUALITY.md).
	networkModule, err := netquality.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	networkModule.Agents = netquality.AgentLink{Online: agentModule.Online, Call: agentModule.Call, Peers: func(ctx context.Context) map[string]string {
		out := map[string]string{}
		peers, _ := agentModule.PeerAddresses(ctx, 24*time.Hour)
		for id, p := range peers {
			out[id] = p.Address
		}
		return out
	}}
	networkModule.History = func(ctx context.Context, env string, b ingest.Batch) error {
		return obsModule.WriteOn(ctx, "network-quality", env, b)
	}
	networkModule.Raise, networkModule.Resolve, networkModule.OpenAlerts = alertModule.Raise, alertModule.Resolve, alertModule.OpenKeys
	if has("netquality") {
		agentModule.NetMesh = networkModule.AgentPost
	}
	networkModule.HasRight = a.HasRight
	networkModule.Register(route("netquality", private))
	lead("netquality", func(ctx context.Context) error { networkModule.Start(ctx); return nil })
	// Delivery Metrics: how often and how safely services are deployed
	// (docs/DELIVERY-METRICS.md).
	deliveryMetrics, err := deliverymetrics.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	deliveryMetrics.HasRight, deliveryMetrics.CommitTime = a.HasRight, gitModule.CommitTime
	deliveryMetrics.IncidentsVisible = incidentModule.Visible
	deliveryMetrics.Notify = func(ctx context.Context, key, title, message string) error {
		return alertModule.Notify(ctx, alerts.Event{Key: key, Type: alerts.DeliveryReport, Level: "info", Title: title, Message: message})
	}
	// A project of Work can take the Git events of a source kept here.
	if has("deliverymetrics") && has("work") {
		deliveryMetrics.Delivered = workModule.GitDelivery
		workModule.GitSources = func(ctx context.Context) ([]work.GitSource, error) {
			list, err := deliveryMetrics.GitSources(ctx)
			out := make([]work.GitSource, len(list))
			for i, s := range list {
				out[i] = work.GitSource{ID: s.ID, Name: s.Name, Kind: s.Kind, Enabled: s.Enabled}
			}
			return out, err
		}
	}
	deliveryMetrics.Register(route("deliverymetrics", private))
	deliveryMetrics.RegisterPublic(route("deliverymetrics", public))
	lead("deliverymetrics", func(ctx context.Context) error { deliveryMetrics.Start(ctx); return nil })
	// CI Pipelines: the pipelines of the connected Git accounts' projects
	// (docs/CI-PIPELINES.md).
	ciPipelines, err := cipipelines.New(migrationCtx, db, gitModule)
	if err != nil {
		return nil, err
	}
	ciPipelines.HasRight = a.HasRight
	ciPipelines.Register(route("cipipelines", private))
	// Web Analytics: visits of websites, without cookies or identities
	// (docs/WEB-ANALYTICS.md).
	webAnalytics, err := webanalytics.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	webAnalytics.HoldsRight, webAnalytics.ProxyLog, webAnalytics.Country = a.HoldsRight, agentModule.ProxyLog, firewallModule.Country
	webAnalytics.ServerVisible = func(r *http.Request, id string) bool { return platform.Reaching(r, "read")("server", id) }
	tenantOpen := func(ctx context.Context, id tenant.ID) bool {
		var active bool
		err := db.QueryRow(tenant.AsPlatform(ctx), `SELECT status='active' FROM tenants WHERE id=$1`, int64(id)).Scan(&active)
		return err == nil && active
	}
	quota := func(kind string) func(context.Context, tenant.ID) *int64 {
		return func(ctx context.Context, id tenant.ID) *int64 {
			return tenancy.HardLimit(ctx, db, id, kind)
		}
	}
	webAnalytics.TenantOpen, webAnalytics.Limit, webAnalytics.ImportLimit = tenantOpen, quota("web_events"), quota("web_imported_rows")
	webAnalytics.Notify = func(ctx context.Context, key, title, message string) error {
		return alertModule.Notify(ctx, alerts.Event{Key: key, Type: alerts.AnalyticsReport, Level: "info", Title: title, Message: message})
	}
	webAnalytics.Register(route("webanalytics", private))
	webAnalytics.RegisterPublic(route("webanalytics", public))
	lead("webanalytics", func(ctx context.Context) error { webAnalytics.Start(ctx); return nil })
	// Advertising: ad accounts at Meta, Google and TikTok
	// (docs/ADVERTISING.md).
	advertisingModule, err := advertising.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	advertisingModule.HoldsRight, advertisingModule.UserHoldsRight, advertisingModule.ActiveUser = a.HoldsRight, a.UserHoldsRight, a.ActiveUser
	advertisingModule.PublicURL = actionModule.PublicURL
	advertisingModule.Approve, advertisingModule.CloseApproval = approvalModule.Open, approvalModule.Close
	approvalModule.RegisterKind(advertising.ApprovalKind, approvals.Kind{Permit: advertisingModule.PermitApproval, Resolved: advertisingModule.ApprovalResolved, Hidden: advertisingModule.HideApproval})
	advertisingModule.Notify, advertisingModule.Clients, advertisingModule.ClientOf = alertModule.Notify, adClients(db), adClient(db)
	if has("ai") {
		advertisingModule.AI = aiModule
	}
	if has("uptime") {
		advertisingModule.Monitor = monitorOf(db)
	}
	if has("webanalytics") && has("advertising") {
		advertisingModule.SiteGoals = adSites(webAnalytics)
		webAnalytics.AdGoal = func(ctx context.Context, g webanalytics.AdGoal) error {
			return advertisingModule.GoalReached(ctx, g.Site, g.Visit, g.Goal, g.ClickKind, g.ClickID, g.Ad, g.ClickedAt, g.At)
		}
	}
	if has("advertising") {
		killModule.Switches = append(killModule.Switches, adSwitch(advertisingModule))
		advertisingModule.SwitchRecorded = adSwitchRecorded(killModule)
	}
	advertisingModule.Register(route("advertising", private))
	advertisingModule.RegisterPublic(route("advertising", public))
	lead("advertising", func(ctx context.Context) error { advertisingModule.Start(ctx); return nil })
	// Business: companies, contacts and the people who work here
	// (docs/BUSINESS.md). Organisations of Work are companies too.
	businessModule, err := business.New(migrationCtx, db, has("work"))
	if err != nil {
		return nil, err
	}
	businessModule.HoldsRight, businessModule.Staff, businessModule.Vault = a.HoldsRight, staffAccounts(db), vault
	businessModule.Assets = businessAssets(inventoryModule)
	businessModule.Accounts, businessModule.Devices = businessAccounts(a, db), businessDevices(inventoryModule, db, has("devices"))
	if has("incidents") {
		businessModule.Incidents = incidentModule.List
	}
	businessModule.Signals = businessSignals(db, has("work"), has("uptime"))
	businessModule.ActiveUser = a.ActiveUser
	if has("costs") {
		businessModule.ServerCosts = businessServerCosts(costModule, db)
	}
	if has("work") {
		businessModule.Effort, businessModule.WorkProjects = businessEffort(db), businessProjects(db)
		businessModule.Support = businessSupport(db)
		businessModule.Away, businessModule.Back = work.RecordAbsence, work.EndAbsence
		businessModule.Hours, businessModule.Worked = businessHours(db), businessWorked(db)
	}
	businessModule.Can, businessModule.HasMail = a.HasRight, a.HasMail
	businessModule.Mail = func(ctx context.Context, to, subject, body, name string, file []byte) error {
		if name != "" {
			kind := "text/csv; charset=utf-8"
			if strings.HasSuffix(name, ".pdf") {
				kind = "application/pdf"
			}
			ctx = alerts.WithFiles(ctx, alerts.Attachment{Name: name, ContentType: kind, Data: file})
		}
		return a.SendInstanceMail(ctx, to, subject, body)
	}
	businessModule.Base = actionModule.PublicURL
	if has("flows") {
		wirePlaybooks(businessModule, flowModule)
	}
	businessModule.API = auditModule.Outer(perf.Writes(a.InProcess(perfcache.Note(auditModule.Inner(guarded)))))
	businessModule.Tell = func(ctx context.Context, account string, n business.Note) error {
		return notifyModule.Personal(ctx, account, notify.PersonalNote{Type: n.Type, Severity: "info", Title: n.Title, Body: n.Body, Link: n.Link, Context: "Business", InboxAlways: true})
	}
	if has("changes") {
		businessModule.Calendar = &business.Calendar{Active: changeModule.FeedTokenActive, Make: changeModule.MakeFeedToken, Text: changes.ICalText, Line: changes.ICalLine,
			Owner: func(ctx context.Context, token, path string) (string, error) {
				id, err := changeModule.FeedOwner(ctx, token)
				if err == nil && !a.UserCan(ctx, id, "GET", path, nil) {
					err = errors.New("not allowed")
				}
				return id, err
			}}
	}
	businessModule.Register(route("business", private))
	businessModule.RegisterPublic(route("business", public))
	if has("business") {
		workModule.OrgsChanged = businessModule.OrgsChanged
	}
	lead("business", func(ctx context.Context) error {
		ctx = tenant.AsPlatform(ctx)
		businessModule.OrgsChanged(ctx)
		go businessModule.Run(ctx, func(err error) { slog.ErrorContext(ctx, "Business: today's scores were not kept", "error", err) })
		return nil
	})
	// Errors: what applications report, grouped into issues
	// (docs/ERROR-TRACKING.md).
	errorTracking, err := errortracking.New(migrationCtx, db, vault)
	if err != nil {
		return nil, err
	}
	errorTracking.HoldsRight, errorTracking.TenantOpen = a.HoldsRight, tenantOpen
	docsModule.FileLimit = quota("docs_files")
	errorTracking.Limit, errorTracking.MapLimit = quota("error_events"), quota("error_source_maps")
	errorTracking.Notify = func(ctx context.Context, x errortracking.Alert) error {
		details := map[string]string{"project": x.Project, "change": x.Kind}
		for k, v := range map[string]string{"issue": x.IssueID, "environment": x.Environment, "release": x.Release} {
			if v != "" {
				details[k] = v
			}
		}
		return alertModule.Notify(ctx, alerts.Event{Key: "errors:" + x.Kind + ":" + x.IssueID + x.Project, Type: alerts.ApplicationError, Level: x.Level, Title: x.Title, Message: x.Detail, Details: details})
	}
	errorTracking.Changed = func(ctx context.Context, c errortracking.Change) {
		flowModule.Fire(ctx, flows.Event{Type: "error." + c.Kind, Kind: "error_project", ID: c.ProjectID, Data: map[string]any{
			"id": c.IssueID, "number": c.Number, "project": c.Project, "projectId": c.ProjectID, "title": c.Title, "culprit": c.Culprit,
			"level": c.Level, "environment": c.Environment, "release": c.Release, "path": "/errors/issues/" + c.IssueID}})
	}
	// A Stack that runs an application records its releases when deployed.
	errorTracking.CanReadStack = func(ctx context.Context, userID, id string) bool { return a.CanRead(ctx, userID, "stack", id) }
	errorTracking.StackRun = func(ctx context.Context, id string) (run errortracking.StackRun, err error) {
		var environment, name string
		if err = db.QueryRow(ctx, `SELECT environment_id::text,name,git_commit FROM stacks WHERE id::text=$1`, id).Scan(&environment, &name, &run.Commit); err != nil {
			return run, err
		}
		run.Images = func(ctx context.Context) (map[string]string, error) {
			return stackModule.RunningImages(ctx, environment, name)
		}
		return run, nil
	}
	stackEnded := queue.Ended
	queue.Ended = func(id, kind, state string) {
		if stackEnded != nil {
			stackEnded(id, kind, state)
		}
		if kind == "compose.deploy" && state == "succeeded" {
			go errorTracking.StackDeployed(context.Background(), deployedStack(db, id))
		}
	}
	errorTracking.Register(route("errortracking", private))
	errorTracking.RegisterPublic(route("errortracking", public))
	lead("errortracking", func(ctx context.Context) error { errorTracking.Start(ctx); return nil })
	// Recovery: objectives, coverage and readiness (docs/RECOVERY.md).
	recoveryModule, err := recovery.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	recoveryModule.Vault = vault
	keys.Derived["recovery plans and runs"] = recoveryModule.Rekey
	wireRecovery(recoveryModule, db, a, policyModule, inventoryModule, alertModule, has)
	wireRecoveryPlans(recoveryModule, db, approvalModule, has)
	wireRecoveryReports(recoveryModule, complianceModule, actionModule.PublicURL, has)
	// Readiness: scorecards of the service catalog (docs/READINESS.md).
	readinessModule, err := readiness.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	readinessSources{db: db, auth: a, inventory: inventoryModule, recovery: recoveryModule, vulns: vulnModule, flows: flowModule, alerts: alertModule, swarm: swarmModule, kubernetes: kubernetesModule,
		stacks: stackModule, containers: containerModule, moves: moveModule, has: has}.wire(readinessModule)
	updateBotEvidence{updateBotSources: updateBotParts, inventory: inventoryModule, readiness: readinessModule, compliance: complianceModule}.wire(updateBot)
	readinessModule.Register(route("readiness", private))
	lead("readiness", func(ctx context.Context) error { readinessModule.Start(ctx); return nil })
	// The AI Knowledge store indexes recovery plans with their last four
	// quarters; each search opens the plan again as the person.
	aiModule.RecoveryDocs = func(ctx context.Context) ([][3]string, error) {
		docs, err := recoveryModule.KnowledgeDocs(ctx)
		out := make([][3]string, len(docs))
		for i, d := range docs {
			out[i] = [3]string{d.Ref, d.Title, d.Body}
		}
		return out, err
	}
	aiModule.RecoveryDoc = func(ctx context.Context, ref string) ([3]string, bool) {
		d, ok := recoveryModule.KnowledgeDoc(ctx, ref)
		return [3]string{d.Ref, d.Title, d.Body}, ok
	}
	recoveryRunSources{db: db, auth: a, queue: queue, items: runbookSources{db: db, queue: queue, actions: actionModule, flows: flowModule, procedures: procedureModule},
		policies: policyModule, agents: agentModule, approvals: approvalModule, notify: notifyModule, changes: changeModule, runbooks: runbookModule, proxmox: proxmoxModule, cloud: cloudModule, uptime: uptimeModule, has: has}.wire(recoveryModule)
	// Cutover steps need the plugins that switch traffic; an edition without
	// plugins (WeRecoverIt) offers neither cutover nor maintenance steps.
	if has("plugins") {
		wireRecoveryCutover(recoveryModule, pluginModule)
	} else {
		wireRecoveryCutover(recoveryModule, nil)
	}
	// Work projects may open issues for alerts and recovery runs.
	workModule.OnCall = incidentModule.OnCallNow
	workModule.OnCallExists = incidentModule.ScheduleExists
	workModule.PolicyExists = incidentModule.PolicyExists
	workModule.PagePolicy = incidentModule.PagePolicy
	// The Work chat connector posts through Alerters, as incident channel
	// posts do: no chat provider of its own.
	// Only chat Alerters: other kinds (email, webhooks, paging) are not a
	// channel's conversation.
	chatAlerter := func(ctx context.Context, id string) (alerts.Alerter, bool) {
		a, ok := alertModule.AlerterByID(ctx, id)
		return a, ok && a.Enabled && alerts.KindGroup(a.Kind) == "chat"
	}
	workModule.ChatName = func(ctx context.Context, id string) string {
		if a, ok := chatAlerter(ctx, id); ok {
			return a.Name
		}
		return ""
	}
	workModule.Chat = func(ctx context.Context, id string, p work.ChatPost) error {
		a, ok := chatAlerter(ctx, id)
		if !ok {
			return errors.New("the Alerter was removed, disabled or is not a chat Alerter")
		}
		n := alerts.Notification{Event: "open", Key: p.Key, Alert: alerts.Alert{Type: "work", Level: p.Level, Title: p.Title, Message: p.Text, StartedAt: time.Now(), Details: map[string]string{}}}
		if p.Link != "" {
			n.Links = []alerts.Link{{Kind: "open", Label: "Open", URL: p.Link}}
		}
		return alertModule.SendThrough(ctx, a, n)
	}
	wireWorkIntake(db, workModule, a, alertModule, recoveryModule, secAnalytics)
	recoveryModule.Register(route("recovery", private))
	lead("recovery", func(ctx context.Context) error {
		recoveryModule.Start(ctx)
		recoveryModule.StartEngine(ctx)
		return nil
	})
	probes(public, db, queue, scheduleModule, replicaModule)
	// Teleport (optional): Terminals through Teleport, access requests as
	// Approvals, nodes as Servers, its audit log in Audit and Observe.
	teleportModule, err := newTeleport(migrationCtx, db, vault, route("teleport", private), approvalModule, terminalModule, obsModule, alertModule, a.Recent)
	if err != nil {
		return nil, err
	}
	lead("teleport", func(ctx context.Context) error { go teleportModule.Run(ctx); return nil })
	// Remote Access lists Teleport sessions beside its own (RA5).
	remoteModule.Teleport = teleportModule.RecentSessions
	versionModule, err := versions.New(migrationCtx, db)
	if err != nil {
		return nil, err
	}
	versionModule.Jobs, versionModule.Environments, versionModule.RegistryAuth, versionModule.Vault = queue, env, registryModule.EngineAuth, vault
	// Agents that run as the system service upgrade their own binary.
	versionModule.NativeUpgrade = agentModule.NativeUpgrade
	// The in-app upgrade pulls the edition's own image ("server" in full).
	versionModule.ImageKey = opts.Edition.Normalize().ImageKey
	// install.sh checks the agent it downloads against the signed manifest of
	// the release Core runs, which Core serves next to the binaries.
	agentModule.ReleaseManifest = versionModule.OwnRelease
	versionModule.Register(private)
	// Sample data an administrator can look around in (docs/SAMPLE-DATA.md):
	// a second, read-only process over a schema of its own.
	sampleModule := sampledata.New(db, secure, webDir, sampleUnavailable(opts))
	sampleModule.Register(private)
	lead("sampledata", func(ctx context.Context) error {
		go func() {
			if err := sampleModule.Clean(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("Sample data from an earlier run could not be removed", "error", err)
			}
		}()
		return nil
	})
	// The web app and WeManageIt Desktop report errors they catch to Core's log.
	clienterrors.New().Register(private)
	// The health check needs no sign-in, so it says only whether Core is
	// up: the version (which tells what to attack) is for signed-in users.
	public.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.Ping(r.Context()); err != nil {
			platform.JSON(w, 503, map[string]string{"status": "unavailable"})
			return
		}
		platform.JSON(w, 200, map[string]string{"status": "ok"})
	})
	public.HandleFunc("GET /api/maintenance", func(w http.ResponseWriter, r *http.Request) {
		platform.JSON(w, 200, map[string]bool{"active": false})
	})
	// Custom panels' sandbox frame: a fixed document, no session or data.
	public.HandleFunc("GET /panel-frame/v1", dashboards.PanelFrame)
	// A Work project's public form: its own page too (work/forms.go).
	public.HandleFunc("GET /public/forms/{key}", workModule.FormPage(filepath.Join(webDir, "public-form.html")))
	// A public dashboard: its own page without the app shell, under a
	// strict policy, served only for a live link (publicdash.go).
	public.HandleFunc("GET /public/dashboards/{key}", obsModule.PublicPage(filepath.Join(webDir, "public-dashboard.html")))
	// A render job's page, for the Renderer add-on's browser only (render.go).
	public.HandleFunc("GET /render/jobs/{id}", obsModule.RenderPage(filepath.Join(webDir, "public-dashboard.html")))
	public.HandleFunc("/", webFiles(webDir, opts.Edition.Normalize()))
	// Requests are counted by the route that answers them.
	pattern := func(r *http.Request) string {
		mux := public
		if strings.HasPrefix(r.URL.Path, "/api/") {
			mux = private
		}
		_, pattern := mux.Handler(r)
		return pattern
	}
	// Requests are traced by the route that answers them; static files are
	// not.
	routeOf := func(r *http.Request) string {
		if p := pattern(r); p != "/" {
			return p
		}
		return ""
	}
	// Status domains reach only their status pages (see uptime.StatusHosts),
	// and preview hosts only their previews (websites.PreviewHosts).
	// Middleware of a module the edition does not serve is left out; in the
	// full edition this is metricsModule.Instrument(replicaModule.Forward(
	// replicaModule.Accept(websiteModule.PreviewHosts(fileshareModule.FileHosts(
	// uptimeModule.StatusHosts(auditModule.Outer(Security(public))))))), pattern).
	// Every change replaces the performance layer's generations of what it
	// affects (docs/PERFORMANCE.md).
	outer := auditModule.Outer(Security(perf.Writes(public)))
	// A tenant's verified domain (TN6) stays the tenant's: the host routers
	// are skipped there even when a status page, File Sharing or a preview
	// was later given the same name (tenancy.OnDomain).
	hostRouter := func(route func(http.Handler) http.Handler, next http.Handler) http.Handler {
		routed := route(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tenancy.OnDomain(r.Context()) {
				next.ServeHTTP(w, r)
				return
			}
			routed.ServeHTTP(w, r)
		})
	}
	if has("uptime") {
		outer = hostRouter(uptimeModule.StatusHosts, outer)
	}
	if has("fileshare") {
		outer = hostRouter(fileshareModule.FileHosts, outer)
	}
	if has("websites") {
		outer = hostRouter(websiteModule.PreviewHosts, outer)
	}
	// Public Docs sites answer on their own host names (docs/DOCS-WORKSPACE.md).
	if has("docs") {
		outer = hostRouter(docsModule.SiteHosts, outer)
	}
	handler := metricsModule.Instrument(replicaModule.Forward(replicaModule.Accept(outer)), pattern)
	// Public status pages may be listed by search engines.
	var indexable func(*http.Request) bool
	if has("uptime") {
		indexable = uptimeModule.StatusSurface
	}
	if has("docs") {
		status := indexable
		indexable = func(r *http.Request) bool {
			return (status != nil && status(r)) || docsModule.SiteSurface(r)
		}
	}
	// Tenancy (docs/TENANCY.md): every module's tables exist now, so
	// tenant-owned ones get tenant_id and their row-level security policies
	// (audit mode, TN1), and the application role is prepared.
	tenancyModule, err := tenancy.New(migrationCtx, db)
	if err != nil {
		return nil, errors.New("tenancy: " + err.Error())
	}
	// TN2: every authenticated request gets its tenant from the person's
	// memberships (the gate runs in every edition, so tenant members stay
	// confined whatever image runs); the Tenants pages, invitations and
	// tenant sign-in addresses are the tenancy module's routes.
	tenancyModule.Recent = a.Recent
	tenancyModule.Limited = a.Limited
	tenancyModule.Limits = limits
	tenancyModule.LimitKey = a.LimitKey
	tenancyModule.SessionID = auth.SessionID
	tenancyModule.API = perf.Writes(a.InProcess(guarded))
	if aiModule != nil {
		aiModule.TenantOpens = tenancyModule.Opens
	}
	tenancyModule.AccountRoute = auth.AccountRoute
	tenancyModule.SecondFactor = auth.SecondFactor
	tenancyModule.ValidAccount = auth.ValidAccount
	tenancyModule.HashPassword = auth.HashNewPassword
	tenancyModule.HoldsRight = a.HoldsRight
	// Tenant quota notices reach platform staff as alerts (TN4).
	tenancyModule.Notify = func(ctx context.Context, key, level, title, message string, details map[string]string) error {
		return alertModule.Notify(ctx, alerts.Event{Key: key, Type: alerts.TenantQuota, Level: level, Title: title, Message: message, Details: details})
	}
	// Servers offered to tenants: what runs on one decides whether it may
	// be dedicated or taken back (TN5).
	tenancyModule.Enrolment = tenantEnrolment{agentModule}
	tenancyModule.PullImage = containerModule.PullAnonymous
	tenancyModule.ImageTags, tenancyModule.RemoteDigest = registryModule.RemoteTags, registryModule.RemoteDigest
	tenancyModule.ImageDigests = func(ctx context.Context, server, image string) ([]string, error) {
		digests, found, err := containerModule.ImageDigests(ctx, server, image)
		if err == nil && !found {
			err = tenancy.ErrNoImage
		}
		return digests, err
	}
	agentModule.BindTenant = func(ctx context.Context, tx pgx.Tx, id, name string, t tenant.ID) error {
		refused, err := tenancyModule.BindServer(ctx, tx, id, name, t)
		if refused != "" {
			return &agents.TenantRefused{Reason: refused}
		}
		return err
	}
	tenancyModule.NodeContainers = func(ctx context.Context, id string) ([]tenancy.NodeContainer, error) {
		list, err := agentModule.Containers(ctx, id)
		if err != nil {
			return nil, err
		}
		out := make([]tenancy.NodeContainer, len(list))
		for i, c := range list {
			out[i] = tenancy.NodeContainer{ID: c.ID, Name: c.Name, State: c.State, Labels: c.Labels}
		}
		return out, nil
	}
	tenancyModule.StopContainer = agentModule.StopContainer
	tenancyModule.TenantContainers = func(ctx context.Context, id string) (any, error) {
		return agentModule.TenantContainers(ctx, id)
	}
	// A tenant's writes on its own containers and Stacks reach agents only
	// through the agents module's gate, as the tenant (TN5).
	tenancyModule.TenantDocker = agentModule.TenantDocker
	tenancyModule.TenantDisk = agentModule.TenantDisk
	tenancyModule.TenantCompose = agentModule.TenantCompose
	if has("appcatalog") {
		tenancyModule.Apps, tenancyModule.AppDefinition = appCatalog.TenantApps, appCatalog.TenantDefinition
	}
	if has("startpage") {
		tenancyModule.StartPage, tenancyModule.SaveStartPage = startModule.Tenant, startModule.SaveTenant
	}
	tenancyModule.Seal, tenancyModule.Open = vault.Seal, vault.Open
	tenancyModule.SigningSeed, tenancyModule.BlankActivity = vault.Derive("tenant-data-signing"), auditModule.BlankTenant
	chatModule.Egress = tenancyModule.EgressHosts
	incidentModule.Egress = tenancyModule.EgressHosts
	uptimeModule.Tenants = &uptime.TenantLinks{Egress: tenancyModule.EgressHosts, Image: tenancyModule.BrandImage,
		Page: func(ctx context.Context, id tenant.ID) (uptime.TenantOf, error) {
			p, err := tenancyModule.PublicLook(ctx, id, "tenant/status-page")
			return uptime.TenantOf{Slug: p.Slug, Runs: p.Status != "archived", Open: p.Status != "archived" && !p.Withheld,
				AccentLight: p.Brand.AccentLight, AccentDark: p.Brand.AccentDark, Logo: p.Brand.Logo, Icon: p.Brand.Icon, Version: p.Brand.Version}, err
		},
		Tell: func(ctx context.Context, id tenant.ID, title, body, link, level string) error {
			ids, err := tenancyModule.Managers(ctx, id)
			for _, u := range ids {
				err = errors.Join(err, alertModule.TenantNote(tenant.With(ctx, id), u, title, body, link, level, "Status Page"))
			}
			return err
		}}
	// Email and webhooks of tenants (docs/TENANTS.md, "Email").
	tenancyModule.PublicURL = actionModule.PublicURL
	tenancyModule.HasMail = a.HasMail
	tenancyModule.SendAs = func(ctx context.Context, s tenancy.Sender, id tenant.ID, to, subject, body string, words map[string]string) error {
		as := senderOf(s)
		as.Words = words
		ctx = alerts.WithSender(ctx, as)
		if s.Server == nil {
			return a.SendInstanceMail(ctx, to, subject, body)
		}
		if err := tenancyModule.ReachMail(ctx, id, s.Server.Host); err != nil {
			return err
		}
		ctx = alerts.WithSMTPDialer(ctx, netguard.GuardedDialer(tenantMailPrivate, 15*time.Second))
		return alertModule.SendMail(ctx, alerts.Destination{Host: s.Server.Host, Port: s.Server.Port, Security: s.Server.Security, Username: s.Server.Username,
			Password: s.Server.Password, From: s.Server.From, To: []string{to}}, subject, body)
	}
	incidentModule.AsTenant = func(ctx context.Context) context.Context {
		s, err := tenancyModule.Sender(ctx, tenant.Of(ctx), "page")
		if err != nil {
			slog.Warn("tenant sender", "tenant", int64(tenant.Of(ctx)), "error", err)
			return ctx
		}
		return alerts.WithSender(ctx, senderOf(s))
	}
	incidentModule.TenantMail = func(ctx context.Context, to, subject, body string) error {
		id := tenant.Of(ctx)
		s, err := tenancyModule.Sender(ctx, id, "page")
		if err != nil {
			return err
		}
		err = tenancyModule.SendAs(ctx, s, id, to, subject, body, nil)
		if err == nil || s.Server == nil {
			return err
		}
		// A page still goes out when the tenant's own server fails.
		slog.Warn("tenant mail server", "tenant", int64(id), "error", err)
		s.Server, s.FromName = nil, s.FromName+" via "+edition.Product()
		return tenancyModule.SendAs(ctx, s, id, to, subject, body, nil)
	}
	docsModule.BrandImage = tenancyModule.BrandImage
	docsModule.SiteBrand = func(ctx context.Context, id tenant.ID) (docs.SiteBrand, error) {
		p, err := tenancyModule.PublicLook(ctx, id, "tenant/docs")
		return docs.SiteBrand{Open: p.Status != "archived" && !p.Withheld, Accent: p.Brand.AccentLight, Logo: p.Brand.Logo, Icon: p.Brand.Icon, Version: p.Brand.Version}, err
	}
	tenantKeys := platform.TenantKeys{DB: db, Vault: vault}
	tenancyModule.SealFor = func(ctx context.Context, t tenant.ID, purpose, id, s string) (string, error) {
		return tenantKeys.Seal(ctx, int64(t), purpose, id, s)
	}
	tenancyModule.OpenFor = func(ctx context.Context, t tenant.ID, purpose, id, s string) (string, error) {
		return tenantKeys.Open(ctx, int64(t), purpose, id, s)
	}
	tenancyModule.ChangeAllowed = func(ctx context.Context, kind, server, label string) error {
		d, err := changeModule.Check(ctx, changes.Request{Kind: kind, Resource: server, Label: label, Servers: []string{server}, Origin: platform.OriginManual})
		if err != nil {
			return errors.New("Could not check the change calendar. Try again shortly.")
		}
		if d.Outcome == changes.Allow || d.Outcome == changes.Warn {
			return nil
		}
		return errors.New("Changes on this server are paused by your provider right now. Try again later.")
	}
	tenancyModule.Logs, tenancyModule.Metrics = obsModule.TenantLogs, obsModule.TenantMetrics
	tenancyModule.Telemetry, tenancyModule.TelemetryExport = tenantTelemetry{obsModule}, obsModule.TenantExport
	obsModule.Owners = tenantOwners{tenancyModule}
	pluginModule.Tenants = plugins.TenantHost{Name: tenancyModule.Named, Egress: tenancyModule.EgressHosts, Seal: tenancyModule.SealFor, Open: tenancyModule.OpenFor, Recheck: tenancyModule.StreamCheck,
		Audit: func(ctx context.Context, to tenant.ID, e platform.AuditEntry) error {
			return tenancy.RecordBoth(tenant.AsPlatform(ctx), db, to, e)
		}}
	a.PluginContext = tenantPluginCalls(pluginModule)
	flowModule.TenantTokens = quota("ai_tokens")
	flowModule.Tenants = tenantFlows(tenancyModule, alertModule)
	scheduleModule.TenantOwner = flowModule.TenantOwner
	queue.TenantFlowRuns = tenancyModule.FlowRunLimits
	// A live stream inside a tenant closes when its person's standing there
	// changes (re-checked with the other live sockets).
	liveModule.Recheck = tenancyModule.StreamCheck
	// Tenant domains (TN6): Core's own names, status page domains and the
	// File Share hostname can never become a tenant's.
	tenancyModule.CoreNames = certificateModule.CoreNames
	tenancyModule.HostTaken = func(ctx context.Context, host string) bool {
		ctx = tenant.AsPlatform(ctx)
		var taken bool
		if has("uptime") {
			if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_domains WHERE hostname=$1)`, host).Scan(&taken); err != nil || taken {
				return true
			}
		}
		if has("fileshare") {
			if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM file_page_settings WHERE hostname=$1 AND hostname<>'')`, host).Scan(&taken); err != nil || taken {
				return true
			}
		}
		if has("docs") && docsModule.HostVerified(ctx, host) {
			return true
		}
		return false
	}
	tenancyroutes.Register(route("tenancy", private), route("tenancy", public), tenancyModule)
	a.SetTenantGate(tenancyModule.Gate)
	a.SetTenantSignIn(tenancyModule.SignIn)
	a.SetTenantStaff(tenancyModule.Staff)
	a.SetTenantDomain(tenancyModule.DomainSlug)
	a.SetTenantRules(tenancyModule)
	a.SetTenantProviders(tenancyModule)
	tenancyModule.PublicAddress, tenancyModule.ProviderAddresses = a.PublicAddress, a.TenantProviderAddresses
	tenancyModule.PrepareProvider = func(ctx context.Context, p tenant.Provider, in tenancy.SignInInput) (tenant.Provider, error) {
		return a.PrepareTenantProvider(ctx, p, auth.TenantProviderInput{Kind: in.Kind, Issuer: in.Issuer, ClientID: in.ClientID, ClientSecret: in.ClientSecret, CA: in.CA, Metadata: in.Metadata})
	}
	tenancyModule.StartProvider = func(w http.ResponseWriter, r *http.Request, id string, s tenancy.SignInStart) {
		a.StartTenantProvider(w, r, id, s.Test, s.Connect, s.Invitation)
	}
	a.SetTenantSession(tenancyModule.BindSession)
	// A tenant's verified domain serves the web app, sign-in and the API
	// behind sign-in only (TN6); the public mux's pattern says which.
	publicPattern := func(r *http.Request) string {
		_, p := public.Handler(r)
		return p
	}
	stateAfterJobs(stateCache, db, queue)
	coreFeatures{plugins: pluginModule, observability: obsModule, inventory: inventoryModule, compliance: complianceModule, incidents: incidentModule, auth: a, search: searchModule, db: db}.wire()
	// Applies of IaC plans wait for Approvals and ask the Change Calendar
	// when they start.
	iacModule.ApprovalOpen, iacModule.ApprovalClose, iacModule.ApprovalByID = approvalModule.Open, approvalModule.Close, approvalModule.ByID
	approvalModule.RegisterKind(iac.ApprovalKind, approvals.Kind{StepUp: true, Permit: iacModule.ApprovalPermit, Resolved: iacModule.ApprovalResolved})
	// Ansible runs reach their hosts with a short-lived SSH certificate
	// step-ca signs for the person the run acts as.
	iacModule.SSHCertMax = stepca.RunnerCertMax
	iacModule.Alert = func(ctx context.Context, key, environmentID, name, level, title, message string, raise bool) error {
		if !raise {
			return alertModule.Resolve(ctx, key, message)
		}
		return alertModule.Raise(ctx, alerts.Event{Key: key, Type: alerts.IacDrift, Level: level, Title: title, Message: message,
			ResourceKind: "iac-environment", ResourceID: environmentID, ResourceName: name})
	}
	iacModule.RunnerSSH = func(ctx context.Context, u platform.User, servers []string, login, keyID string, lifetime time.Duration) (iac.SSHAccess, error) {
		g, err := stepcaModule.RunnerAccess(ctx, u, servers, login, keyID, lifetime)
		a := iac.SSHAccess{Hosts: map[string]iac.SSHHost{}, Skipped: g.Skipped, PrivateKey: g.PrivateKey, Certificate: g.Certificate, KnownHosts: g.KnownHosts}
		for id, h := range g.Hosts {
			a.Hosts[id] = iac.SSHHost{Address: h.Address, Port: h.Port}
		}
		return a, err
	}
	if has("changes") {
		iacModule.ChangeGate = func(ctx context.Context, u platform.User, kind, label string, automatic bool) error {
			origin := platform.OriginManual
			if automatic {
				origin = platform.OriginAutomation
			}
			d, err := changeModule.Check(ctx, changes.Request{Kind: kind, Resource: label, Label: label, Actor: u, Origin: origin})
			if err != nil {
				return err
			}
			if !d.Allowed() {
				return errors.New(d.Reason)
			}
			return nil
		}
	}
	app := &App{Apps: appModule, Keyring: keys, AI: aiModule, State: stateCache, Performance: performanceModule, edition: opts.Edition, leaderModules: leaderModules, leader: leader, Agents: agentModule, Observability: obsModule, Replicas: replicaModule, Addons: addonModule, AppCatalog: appCatalog, StartPage: startModule, Pipelines: pipelineModule, Dbt: dbtModule, Components: componentModule, DuckDB: duckdbModule, Health: healthModule, Tenancy: tenancyModule, Handler: tenancy.Middleware(tenancyModule.DomainHosts(Requests(NoIndex(tracing.Middleware(sampleModule.Wrap(handler), routeOf), indexable), pattern), publicPattern)), SampleData: sampleModule, OpenTelemetry: otelModule, Metrics: metricsModule, Audit: auditModule, Jobs: queue, Auth: a, Schedules: scheduleModule, Monitoring: monitorModule, Actions: actionModule, Credentials: connModule, Terminals: terminalModule, Remote: remoteModule, Automation: automationModule, Updates: updateModule, Devices: deviceModule, Network: ipamModule, Supply: supplyModule, UpdateBot: updateBot, Builds: buildModule, Backups: backupModule, Alerts: alertModule, ChatOps: chatModule, Imports: importModule, Moves: moveModule, Policies: policyModule, Vulns: vulnModule, Software: softwareModule, Compliance: complianceModule, Hosts: hostModule, FileShare: fileshareModule, Proxmox: proxmoxModule, Cloud: cloudModule, Firewall: firewallModule, Plugins: pluginModule, Kubernetes: kubernetesModule, Swarm: swarmModule, Versions: versionModule, Workspaces: workspaceModule, Flows: flowModule, ServiceLogs: serviceLogs, Search: searchModule, Workers: workerModule, Triggers: triggerModule, Delivery: deliveryModule, Websites: websiteModule, WebViews: webViewModule, Uptime: uptimeModule, Fleets: fleetModule, Templates: templateModule, Certificates: certificateModule, Builders: builderModule, Inventory: inventoryModule, Incidents: incidentModule, Push: pushModule, Notifications: notifyModule, Runbooks: runbookModule, Changes: changeModule, IaC: iacModule, Secrets: secretsModule, Readiness: readinessModule}
	// Every module's tables exist now: record the edition and warn about
	// data this edition does not run (a move down from the full
	// WeManageIt), as an Instance health warning (docs/EDITIONS.md).
	switchCtx, cancelSwitch := context.WithTimeout(context.Background(), 15*time.Second)
	inactive := editionSwitch(switchCtx, db, opts.Edition)
	cancelSwitch()
	// The edition's warning, and tenancy's while its database role is not
	// ready (tenant members' confined pages answer 503 until it is).
	healthModule.Conditions = func(ctx context.Context) []health.Condition {
		var out []health.Condition
		if inactive != nil {
			out = append(out, *inactive)
		}
		if detail, action, ok := tenancyModule.AppRoleWarning(ctx); ok {
			out = append(out, health.Condition{Key: "health:tenancy-app-role", Title: "Tenant Pages Unavailable", Level: "warning", Detail: detail, Action: action})
		}
		// Limits whose database trigger is missing or disabled (TN4).
		if detail, action, ok := tenancyModule.QuotaWarning(ctx); ok {
			out = append(out, health.Condition{Key: "health:tenancy-quotas", Title: "Tenant Limits Not Enforced", Level: "warning", Detail: detail, Action: action})
		}
		return out
	}
	if !opts.HighAvailability && !opts.StartLeaderLater {
		ctx, stop := context.WithCancel(context.Background())
		app.stopLeader = stop
		if err := app.StartLeader(ctx); err != nil {
			stop()
			return nil, err
		}
	}
	return app, nil
}

// sampleUnavailable says why a Core cannot show sample data, "" when it can.
func sampleUnavailable(o Options) string {
	switch {
	case os.Getenv("WMI_DEMO") != "" && os.Getenv("WMI_DEMO") != "off":
		return "This is a demo already"
	case o.HighAvailability:
		return "Sample data runs beside one Core only, and this installation has several (high availability)"
	case !o.Edition.IsFull():
		return "Sample data shows the full WeManageIt, and this is one of its standalone apps"
	}
	return ""
}

// Close stops the background work New started without HighAvailability;
// work started with StartLeader stops with its own context.
func (a *App) Close() {
	if a.stopLeader != nil {
		a.stopLeader()
	}
	if a.SampleData != nil {
		a.SampleData.Stop()
	}
}

// StartLeader starts the background work only the active Core runs; it
// stops when ctx ends (see Wait).
func (a *App) StartLeader(ctx context.Context) error {
	for _, start := range a.leader {
		if err := start(ctx); err != nil {
			return err
		}
	}
	return nil
}

// permissionsPolicy turns off the powerful browser features WeManageIt
// does not use.
const permissionsPolicy = "accelerometer=(), bluetooth=(), camera=(), display-capture=(), geolocation=(), gyroscope=(), hid=(), " +
	"magnetometer=(), microphone=(), midi=(), payment=(), serial=(), usb=(), xr-spatial-tracking=()"

// webFiles serves the web app from webDir: index.html for any path that
// is not a file, so the app's own routes load it. Files are compressed and
// cached as static.go says: Vite's hashed /assets/ files for a year, the
// rest (index.html included) revalidated on every use. The icons and the
// manifest are the running edition's (icons.go).
func webFiles(webDir string, ed edition.Edition) http.HandlerFunc {
	files := compressStatic(http.FileServer(http.Dir(webDir)))
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "HEAD" {
			platform.Error(w, 405, "Method not allowed")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/files-api/") || strings.HasPrefix(r.URL.Path, "/portal-api/") {
			platform.Error(w, 404, "Route not found")
			return
		}
		// clean finds the file (with Windows separators on Windows); urlPath
		// is the same path with URL slashes, for deciding what it is.
		// (filepath.Clean reads "//s/…" as a Windows network share, so its
		// result cannot be matched against URL prefixes there.)
		clean := filepath.Clean("/" + r.URL.Path)
		urlPath := path.Clean("/" + r.URL.Path)
		if serveIcon(webDir, ed, urlPath, w, r) || urlPath == "/manifest.webmanifest" && serveManifest(webDir, ed, w) {
			return
		}
		p := filepath.Join(webDir, clean)
		if _, err := os.Stat(p); err != nil || urlPath == "/" || urlPath == "/files" || urlPath == "/support" {
			// The File Share page (/files/…) is its own small app.
			page, cache := "index.html", revalidate
			if urlPath == "/files" || strings.HasPrefix(urlPath, "/files/") {
				page = "files.html"
			}
			// The service desk's customer portal (/support/) is its own app.
			if urlPath == "/support" || strings.HasPrefix(urlPath, "/support/") {
				page = "support.html"
			}
			// A public link's page (/s/<token>) is the File Share app too,
			// never kept or indexed.
			if strings.HasPrefix(urlPath, "/s/") {
				page, cache = "files.html", "no-store"
				w.Header().Set("X-Robots-Tag", "noindex, nofollow")
			}
			w.Header().Set("Cache-Control", cache)
			compressStatic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if page == "index.html" && servePage(webDir, ed, w, r) {
					return
				}
				http.ServeFile(w, r, filepath.Join(webDir, page))
			})).ServeHTTP(w, r)
			return
		}
		// Hashed build files are kept; everything else, such as the
		// service worker and manifest, is checked for updates each time.
		w.Header().Set("Cache-Control", staticCacheControl(urlPath))
		files.ServeHTTP(w, r)
	}
}

func Security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// An app's page may be framed by WeManageIt itself, for previews.
		ancestors, frames := "'none'", "DENY"
		if strings.HasPrefix(r.URL.Path, "/apps/") {
			ancestors, frames = "'self'", "SAMEORIGIN"
		}
		w.Header().Set("X-Frame-Options", frames)
		w.Header().Set("Referrer-Policy", "no-referrer")
		// No feature a page could use to reach the person's devices; web
		// views' frames inherit it. Passkeys (publickey-credentials) stay.
		w.Header().Set("Permissions-Policy", permissionsPolicy)
		// The app shell keeps windows it opens, and windows that open it,
		// from holding a reference to it. Apps' pages are framed and opened
		// by WeManageIt itself and keep the default.
		if !strings.HasPrefix(r.URL.Path, "/apps/") && !strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		}
		// Web views frame other sites' pages, in sandboxed iframes; their
		// icons are stored as data: URIs, so images stay same-origin.
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-src 'self' https: http:; frame-ancestors "+ancestors+"; base-uri 'self'; form-action 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/files-api/") || strings.HasPrefix(r.URL.Path, "/portal-api/") || strings.HasPrefix(r.URL.Path, "/s/") {
			w.Header().Set("Cache-Control", "no-store")
			// kubectl cannot send the header; with an API key in the
			// Authorization header, other sites cannot forge its requests.
			kubectl := strings.Contains(r.URL.Path, "/kubernetes/proxy/") && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
			// Nor can MCP clients (docs/MCP.md), for the same reason.
			mcpClient := r.URL.Path == "/api/mcp" && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
			if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" && !kubectl && !mcpClient {
				if r.Header.Get("X-WMI-Request") != "1" {
					platform.Error(w, 403, "Missing request protection header")
					return
				}
				if origin := r.Header.Get("Origin"); origin != "" {
					u, err := url.Parse(origin)
					if err != nil || !strings.EqualFold(u.Host, r.Host) {
						platform.Error(w, 403, "Cross-origin request rejected")
						return
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// aiStopped is the AI kill switch as MCP asks it: nil in editions without
// the AI workspace.
// docsSource is the guides shipped beside the web app (/app/docs in the
// image), or the repository's docs folder in development; nil without
// either.
func docsSource(webDir string) mcp.Docs {
	for _, dir := range []string{filepath.Join(filepath.Dir(webDir), "docs"), filepath.Join(webDir, "..", "..", "docs")} {
		if d := mcp.NewDirDocs(dir); d != nil {
			return d
		}
	}
	return nil
}

func aiStopped(on bool, m *ai.Module) func(ctx context.Context) error {
	if !on {
		return nil
	}
	return m.Stopped
}

// interfaceAddresses lists the addresses of this host's interfaces.
func interfaceAddresses() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := []netip.Addr{}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}
