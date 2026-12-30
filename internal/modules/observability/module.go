// Package observability is the Observe workspace's backend: WeManageIt's
// own metrics, logs and traces (internal/telemetry), external data sources,
// ingestion (agents, OpenTelemetry, Prometheus scrape and remote write),
// alert and recording rules that raise WeManageIt alerts, silences, SLOs,
// correlations, annotations, snapshots, reports and Grafana import
// (docs/design/observability-workspace.md).
package observability

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/snmp"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/pgstore"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

// Event is an alert raised or resolved by a rule (mirrors alerts.Event).
type Event struct {
	Key, Type, Level, Message string
	EnvironmentID             string
	Details                   map[string]string
	// Attachments go with Notify: Alerters that carry files (email) attach
	// them in place of the detail that links to each.
	Attachments []Attachment
	// Route names the Alerters that deliver the event (a report's
	// recipients) instead of every matching one.
	Route []string
	// ServiceID and Service are the inventory service a burn-rate alert is
	// about, whose on-call its incident goes to.
	ServiceID, Service string
}

// Attachment is a file sent with a notification (mirrors alerts.Attachment).
type Attachment struct {
	Name, ContentType string
	Data              []byte
	// Detail is the key of the detail that links to the same content.
	Detail string
}

// Module is the observability backend.
type Module struct {
	DB     *pgxpool.Pool
	Vault  *platform.Vault
	Store  *pgstore.Store
	Engine *query.Engine

	// Raise and Resolve are the alerts module's (one path for signals).
	Raise   func(ctx context.Context, e Event) error
	Resolve func(ctx context.Context, key, message string) error
	// Owners keeps the tenants' limits and use; nil has none.
	Owners Owners
	owners ownerIntake
	// Recent reports a fresh step-up (auth); it writes the 403 itself.
	Recent func(w http.ResponseWriter, r *http.Request) bool
	// API serves in-process reads as the caller (inventory source).
	API http.Handler
	// AgentHTTP sends an HTTP request through an agent's server (data
	// sources reached via an agent, agent-side scrapes).
	AgentHTTP func(ctx context.Context, environmentID string, req *http.Request) (*http.Response, error)
	// ShareRead reads a file of a File Sharing share as an account
	// (fileshare.ReadFor), for the CSV and SQLite data sources.
	ShareRead func(ctx context.Context, username, slug, path, session string, max int64) ([]byte, error)
	// Containers lists a server's containers as its engine reports them
	// (containers module), for scrape discovery from container labels.
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// ServerHost is the host name Core reaches a server's published ports
	// on ("" when it has none, such as agent servers).
	ServerHost func(ctx context.Context, environmentID string) string
	// PluginSecret opens a plugin connection field for a linked data
	// source (§7.5); nil until plugin API 6 provides it.
	PluginSecret func(ctx context.Context, pluginID, connection, kind, field string) (string, error)
	// PluginCanUse reports whether a user may use a plugin connection.
	PluginCanUse func(ctx context.Context, userID, pluginID, connection string) bool
	// Connections opens the saved Connection a subscription's broker is,
	// and ConnectionUsed audits its use; nil without Connections.
	Connections    credentials.Resources
	ConnectionUsed func(ctx context.Context, use credentials.Use, err error)
	// Addons lists installed engine add-ons (Core add-ons module).
	Addons AddonLister
	// Notify sends an informational message to Alerters (reports).
	Notify func(ctx context.Context, e Event) error
	// MaskLogs masks secrets in a log line's body and attributes before
	// it is stored (Security analytics' secret scanning, off unless its
	// settings turn it on); nil stores lines as they arrive.
	MaskLogs func(ctx context.Context, text string) string
	// WatchLogs is handed the log lines just stored, with their stamped
	// labels, on the Core that received them. It must not block or change
	// them (Firewall's Log Inputs); nil watches nothing.
	WatchLogs func(lines []model.LogLine)
	// Dashboard reads a dashboard as a user (dashboards module).
	Dashboard DashboardReader
	// ReachOf is a stored user's reach (auth), for work done on their behalf.
	ReachOf ReachOfFunc
	// ReachAt is a stored user's reach at a level such as read:logs (auth),
	// for public links that read logs as their sharer.
	ReachAt ReachAtFunc
	// ImportDashboard and CreateAlerter apply Grafana migrations.
	ImportDashboard ImportDashboardFunc
	// ProvisionDashboards plans or applies a bundle's folders and
	// dashboards. It returns the folders' IDs by uid too.
	ProvisionDashboards ProvisionDashboardsFunc
	CreateAlerter       CreateAlerterFunc
	// SelfMetrics writes Core's registry; Instance names this Core.
	// PushAgentConfig sends a server's collection settings to its agent now.
	PushAgentConfig func(ctx context.Context, environmentID string) error
	// AgentSNMP has a server's agent read an SNMP device once.
	AgentSNMP   func(ctx context.Context, environmentID string, d snmp.Device) (snmp.Reading, error)
	SelfMetrics SelfMetricsFunc
	Instance    string
	// Collectors lists installed collector add-ons (the Alloy Gateway);
	// CoreURL is Core's public address and CoreCA its own authority ("" when
	// its certificate is publicly trusted), both for collector configuration.
	Collectors func(ctx context.Context) []CollectorState
	CoreURL    func(ctx context.Context) string
	CoreCA     func(ctx context.Context) string
	// Profilers lists installed Alloy Profilers, one per Server.
	Profilers func(ctx context.Context) []ProfilerState
	// Serves says whether Core's edition serves a module (internal/edition);
	// nil serves every module. Without add-ons signals stay in PostgreSQL
	// and OTLP arrives over HTTP only; without containers, scrape jobs do
	// not discover a Server's containers (edition.go).
	Serves   func(module string) bool
	gateways gatewayCache

	Trigram pgstore.TrigramState

	mu       sync.Mutex
	settings Settings
	srcCache map[string]cachedSource
	limiter  *limiter
	tokens   *tokenCache
	delta    *ingest.DeltaConverter
	writer   routedWriter
	logs     *logBuffer
	live     liveThrottler
	// migrating is each signal's history copy progress, for the Storage
	// page while a copy runs on this Core.
	migrating map[string]string
	// ages is the data age on arrival per ingest path (freshness.go).
	ages *ageTracker
	// cache shares query results between viewers for a moment (querycache.go).
	cache *queryCache
	// streams counts open panel streams (stream.go).
	streams streamCounter
	// sources caches ingest source lookups, and pushes counts what push
	// protocols accepted and rejected (sources.go, push.go).
	sources sourceCache
	pushes  pushCounters
	// SessionCheck, when set, returns a check that fails once the session
	// that made r has ended (signed out, expired or revoked), so a panel
	// stream closes with it.
	SessionCheck func(r *http.Request) func(ctx context.Context) error
	// Sockets re-checks open streams with the other live sockets;
	// platform.Live when nil.
	Sockets *platform.Registry
	// public limits and caches public dashboard requests (publicdash.go).
	public publicGate
	// Renderers lists installed Renderer add-ons; renders holds the jobs
	// being drawn (render.go).
	Renderers func(ctx context.Context) []RendererState
	renders   renderJobs
	// policy caches the notification policy tree (notifypolicy.go).
	policy policyCache
	// SLO holds where SLOs that are not about metrics get their events
	// (slocollect.go).
	SLO SLOSources
}

type cachedSource struct {
	version int
	src     sources.Source
}

// Settings are the instance's observability settings.
type Settings struct {
	Enabled   bool              `json:"enabled"`
	Retention RetentionSettings `json:"retention"`
	Budgets   Budgets           `json:"budgets"`
	Backends  Backends          `json:"backends"`
	// AgentLogs is the default for new servers: errors, all or off.
	AgentLogs string `json:"agentLogs"`
	// GrafanaCom allows fetching dashboards from grafana.com by ID.
	GrafanaCom bool `json:"grafanaCom"`
	// SelfMetrics scrapes Core's own registry into the store.
	SelfMetrics bool `json:"selfMetrics"`
	// LocalTraces keeps Core's spans and service logs in the store.
	LocalTraces bool `json:"localTraces"`
	// Live sets collection and refresh speeds (live.go).
	Live LiveSettings `json:"live"`
	// Sharing holds public dashboards and rendering, both off until an
	// administrator turns them on; left out of a save, it keeps its value.
	Sharing *SharingSettings `json:"sharing,omitempty"`
	Version int              `json:"version"`
}

// LiveSettings are how fast data is collected and how fast views may
// refresh.
type LiveSettings struct {
	// DefaultIntervalSeconds is how often agents collect metrics and scrape
	// jobs scrape when they have no interval of their own (5 to 300).
	DefaultIntervalSeconds int `json:"defaultIntervalSeconds"`
	// MinRefreshSeconds is the shortest refresh interval dashboards and
	// Explore may use (5 to 3600), to protect a small server.
	MinRefreshSeconds int `json:"minRefreshSeconds"`
	// Streaming lets refreshing panels receive new points over one stream
	// instead of reading their whole range again.
	Streaming bool `json:"streaming"`
}

// Default live settings: collection every 15 s, refresh as often as every
// 5 s, streaming on.
const (
	defaultCollectSeconds = 15
	minCollectSeconds     = 5
	maxCollectSeconds     = 300
	minRefreshFloor       = 5
)

// interval is the instance's default collection interval.
func (s Settings) interval() int {
	if s.Live.DefaultIntervalSeconds < minCollectSeconds || s.Live.DefaultIntervalSeconds > maxCollectSeconds {
		return defaultCollectSeconds
	}
	return s.Live.DefaultIntervalSeconds
}

// minRefresh is the shortest refresh interval allowed, in seconds.
func (s Settings) minRefresh() int {
	if s.Live.MinRefreshSeconds < minRefreshFloor {
		return minRefreshFloor
	}
	return s.Live.MinRefreshSeconds
}

// RetentionSettings are in days.
type RetentionSettings struct {
	RawDays     int `json:"rawDays"`
	FiveMinDays int `json:"fiveMinDays"`
	HourDays    int `json:"hourDays"`
	LogDays     int `json:"logDays"`
	TraceDays   int `json:"traceDays"`
}

// Budgets bound queries.
type Budgets struct {
	TimeoutSeconds   int   `json:"timeoutSeconds"`
	MaxSeries        int   `json:"maxSeries"`
	MaxPoints        int   `json:"maxPoints"`
	MaxSamples       int64 `json:"maxSamples"`
	MaxLines         int   `json:"maxLines"`
	ConcurrentUser   int   `json:"concurrentPerUser"`
	ConcurrentGlobal int   `json:"concurrentPerInstance"`
	SeriesPerSender  int   `json:"seriesPerSender"`
}

// Backends choose where each signal is stored.
type Backends struct {
	Metrics Backend `json:"metrics"`
	Logs    Backend `json:"logs"`
	Traces  Backend `json:"traces"`
}

// Backend is one signal's store: postgres, or an engine (an installed Core
// add-on or an external URL).
type Backend struct {
	Kind string `json:"kind"` // postgres, victoriametrics, victorialogs, jaeger, victoriatraces
	// Addon is the Core add-on installation ID it uses, when any.
	Addon string `json:"addon,omitempty"`
	URL   string `json:"url,omitempty"`
	// AllowPrivate lets Core reach the engine on a private address (add-ons
	// listen on private addresses).
	AllowPrivate bool   `json:"allowPrivate"`
	HasToken     bool   `json:"hasToken"`
	Migration    string `json:"migration,omitempty"` // "", copying, verified, done
	// Experimental must be set to use VictoriaTraces (decision 4).
	Experimental bool `json:"experimental,omitempty"`
}

// DefaultSettings are a fresh install's.
func DefaultSettings() Settings {
	return Settings{
		Enabled:   true,
		Retention: RetentionSettings{RawDays: 15, FiveMinDays: 90, HourDays: 400, LogDays: 7, TraceDays: 3},
		Budgets: Budgets{TimeoutSeconds: 30, MaxSeries: 10000, MaxPoints: 11000, MaxSamples: 50_000_000, MaxLines: 5000,
			ConcurrentUser: 4, ConcurrentGlobal: 32, SeriesPerSender: 20000},
		Backends:  Backends{Metrics: Backend{Kind: "postgres"}, Logs: Backend{Kind: "postgres"}, Traces: Backend{Kind: "postgres"}},
		AgentLogs: "errors", SelfMetrics: true, LocalTraces: true,
		Live:    LiveSettings{DefaultIntervalSeconds: defaultCollectSeconds, MinRefreshSeconds: minRefreshFloor, Streaming: true},
		Version: 1,
	}
}

// Retention converts settings to store retention.
func (s Settings) StoreRetention() pgstore.Retention {
	day := 24 * time.Hour
	r := s.Retention
	return pgstore.Retention{Raw: time.Duration(r.RawDays) * day, FiveMin: time.Duration(r.FiveMinDays) * day, Hour: time.Duration(r.HourDays) * day,
		Logs: time.Duration(r.LogDays) * day, Traces: time.Duration(r.TraceDays) * day, Exemplar: 3 * day}
}

// New migrates and builds the module.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	if err := pgstore.Migrate(ctx, db); err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		return nil, err
	}
	conn, err := pgstore.Open(ctx, db)
	if err != nil {
		return nil, err
	}
	st := pgstore.New(conn)
	if err := st.Load(ctx); err != nil {
		return nil, err
	}
	eng := query.NewEngine(st)
	eng.Families = query.Families(db)
	m := &Module{DB: db, Vault: vault, Store: st, Engine: eng, srcCache: map[string]cachedSource{},
		limiter: newLimiter(), tokens: newTokenCache(), delta: ingest.NewDeltaConverter(100000),
		ages: newAgeTracker(), cache: newQueryCache()}
	m.logs = newLogBuffer(m)
	m.Trigram = pgstore.EnsureTrigram(ctx, conn)
	s, err := m.loadSettings(ctx)
	if err != nil {
		return nil, err
	}
	m.apply(s)
	return m, nil
}

func (m *Module) loadSettings(ctx context.Context) (Settings, error) {
	var raw []byte
	var version int
	if err := m.DB.QueryRow(ctx, `SELECT value, version FROM obs_settings`).Scan(&raw, &version); err != nil {
		return Settings{}, err
	}
	s := DefaultSettings()
	if len(raw) > 2 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return Settings{}, err
		}
	}
	s.Version = version
	return s, nil
}

func (m *Module) apply(s Settings) {
	m.mu.Lock()
	m.settings = s
	m.mu.Unlock()
	m.Engine.SetRetention(s.StoreRetention())
	m.Engine.PromQL.MaxSeries = s.Budgets.MaxSeries
	m.Engine.PromQL.MaxPoints = s.Budgets.MaxPoints
	m.Engine.PromQL.MaxSamples = s.Budgets.MaxSamples
	m.Engine.LogQL.MaxLines = s.Budgets.MaxLines
	m.Store.MaxSeriesPerSender = s.Budgets.SeriesPerSender
	m.limiter.set(s.Budgets.ConcurrentUser, s.Budgets.ConcurrentGlobal)
	m.applyBackends(s.Backends)
}

// Current returns the settings in force.
func (m *Module) Current() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

// Write stores telemetry from Core itself (self metrics, service logs and
// spans): instance level, no environment.
func (m *Module) Write(ctx context.Context, source string, b ingest.Batch) error {
	if !m.Current().Enabled {
		return nil
	}
	return m.write(ctx, ingest.Sender{Source: source}, b)
}

// write stamps reserved labels and stores the batch in the active backend.
func (m *Module) write(ctx context.Context, from ingest.Sender, b ingest.Batch) error {
	for i := range b.Series {
		b.Series[i].Labels = ingest.Stamp(b.Series[i].Labels, from)
	}
	for i := range b.Logs {
		b.Logs[i].Labels = ingest.Stamp(b.Logs[i].Labels, from)
		if m.MaskLogs != nil {
			b.Logs[i].Body = m.MaskLogs(ctx, b.Logs[i].Body)
			for k, v := range b.Logs[i].Attrs {
				b.Logs[i].Attrs[k] = m.MaskLogs(ctx, v)
			}
		}
	}
	for i := range b.Spans {
		b.Spans[i].Labels = ingest.Stamp(b.Spans[i].Labels, from)
	}
	if err := m.backendWriter().Write(ctx, from, b); err != nil {
		return err
	}
	if m.WatchLogs != nil && len(b.Logs) > 0 {
		m.WatchLogs(b.Logs)
	}
	if m.ages != nil {
		m.ages.observe(from.Source, b)
	}
	return nil
}

// Run is the loop every Core runs: flush buffered samples every 5 s.
func (m *Module) Run(ctx context.Context) {
	go m.collectSelf(ctx)
	go m.logs.run(ctx)
	go m.watchOwners(ctx)
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = m.Store.Flush(flushCtx)
			cancel()
			return
		case <-t.C:
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			_ = m.Store.Flush(c)
			cancel()
		}
	}
}

// Start runs the active Core's background work: partitions, compaction,
// retention, rule evaluation, scrapes, SNMP devices, subscriptions, health checks and reports.
func (m *Module) Start(ctx context.Context) error {
	go m.maintain(ctx)
	go m.evaluate(ctx)
	go m.collectSLOs(ctx)
	go m.scrapeLoop(ctx)
	go m.subscribeLoop(ctx)
	go m.snmpLoop(ctx)
	go m.healthLoop(ctx)
	go m.reportLoop(ctx)
	go m.provisionLoop(ctx)
	return nil
}

func (m *Module) maintain(ctx context.Context) {
	tick := time.NewTicker(15 * time.Minute)
	defer tick.Stop()
	hourly := time.Now()
	for {
		lock, err := platform.LockConn(ctx, m.DB, ":wmi.observability.maintain", false)
		if err == nil && lock != nil {
			c, cancel := context.WithTimeout(ctx, 10*time.Minute)
			now := time.Now()
			_ = m.Store.EnsurePartitions(c, now)
			_, _ = m.Store.Compact(c)
			if time.Since(hourly) >= time.Hour {
				s := m.Current()
				_ = m.Store.Expire(c, s.StoreRetention())
				_ = m.Store.TouchSeries(c)
				m.ExpireOwners(c)
				if m.Trigram.Available {
					_ = pgstore.IndexBodies(c, m.Store.DB, m.Trigram, s.StoreRetention().Logs, time.Now())
				}
				m.expireOther(c)
				hourly = now
			}
			cancel()
			lock.Close(context.Background())
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (m *Module) expireOther(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM obs_query_history WHERE NOT starred AND at < now() - interval '14 days'`)
	_, _ = m.DB.Exec(ctx, `DELETE FROM obs_rule_history WHERE at < now() - interval '30 days'`)
	if ct, err := m.DB.Exec(ctx, `DELETE FROM obs_snapshots WHERE expires_at < now()`); err == nil && ct.RowsAffected() > 0 {
		m.publishNow("/observe/snapshots")
	}
	if ct, err := m.DB.Exec(ctx, `UPDATE obs_silences SET expired_at=now() WHERE expired_at IS NULL AND ends_at < now()`); err == nil && ct.RowsAffected() > 0 {
		m.publishNow("/observe/silences")
	}
}

// Register mounts the API (private mux) and token-authenticated ingest
// endpoints (public mux).
func (m *Module) Register(private, public *http.ServeMux) {
	m.registerSettings(private)
	m.registerDatasources(private)
	m.registerQuery(private)
	m.registerEditor(private)
	m.registerSavedQueries(private)
	m.registerIngest(private, public)
	m.registerSources(private)
	m.registerSubscriptions(private)
	m.registerSNMP(private)
	m.registerPush(public)
	m.registerCollectors(private, public)
	m.registerProfiles(private, public)
	m.registerRules(private)
	m.registerHosts(private)
	m.registerExtras(private)
	m.registerCompat(private)
	m.registerPublic(private, public)
	m.registerRender(private, public)
	m.registerPolicies(private)
	m.registerProvisioning(private)
}

var errNotFound = errors.New("not found")

func notFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errNotFound) }

// user returns the caller.
func user(r *http.Request) platform.User { return platform.CurrentUser(r) }

func isAdmin(r *http.Request) bool { return user(r).Role == "admin" }

// Stats exposes store counters for the Storage page.
func (m *Module) Stats() map[string]int64 {
	st := &m.Store.Stats
	out := map[string]int64{
		"samplesWritten": st.SamplesWritten.Load(), "samplesDropped": st.SamplesDropped.Load(), "seriesCreated": st.SeriesCreated.Load(),
		"seriesRefused": st.SeriesRefused.Load(), "linesWritten": st.LinesWritten.Load(), "spansWritten": st.SpansWritten.Load(),
		"flushErrors": st.FlushErrors.Load(), "lastFlushMs": st.LastFlushMillis.Load(), "liveTails": int64(m.Engine.TailCount()),
		"panelStreams": int64(m.streams.count()),
	}
	if m.cache != nil {
		c := m.cache.stats()
		out["queryCacheHits"], out["queryCacheShared"], out["queryCacheMisses"] = c.Hits, c.Shared, c.Misses
	}
	return out
}

var _ = model.MetricName

// WriteOn stores telemetry Core learned about a Server from elsewhere,
// such as Teleport's audit log (source "teleport:<connection>"), labelled
// with that Server (environment, or "" for instance level).
func (m *Module) WriteOn(ctx context.Context, source, environment string, b ingest.Batch) error {
	if !m.Current().Enabled {
		return nil
	}
	return m.write(ctx, ingest.Sender{Source: source, Environment: environment}, b)
}

// WriteFor stores telemetry written on behalf of a source that is not an
// agent, such as a plugin (source "plugin:<id>"), in a workspace's tenant
// when tenant is set.
func (m *Module) WriteFor(ctx context.Context, source, tenant string, b ingest.Batch) error {
	if !m.Current().Enabled {
		return nil
	}
	return m.write(ctx, ingest.Sender{Source: source, Tenant: tenant}, b)
}
