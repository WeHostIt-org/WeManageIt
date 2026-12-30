// Package secanalytics is Security analytics in the Security workspace.
// Phase SA1 is the detection engine: rules over what WeManageIt already
// keeps (security events in sec_events, per-minute traffic in sec_flows,
// the audit trail and Observe's logs), written natively or imported from
// Sigma, with a lifecycle (draft, enabled, tuned by suppressions,
// disabled), versions, a test against the last hours, a starter pack, and
// hits that become Alerts.
//
// Nothing here collects new data, and nothing here acts on a Server: a hit
// raises an alert, never a ban or a block. Detections keep addresses like
// the event store they come from (full for the firewall settings'
// full-address period, then truncated) and are removed with its events.
package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

const schema = `
CREATE TABLE sec_rules(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '',
 severity text NOT NULL CHECK(severity IN ('informational','low','medium','high','critical')),
 status text NOT NULL CHECK(status IN ('draft','enabled','disabled')),
 tags jsonb NOT NULL DEFAULT '[]', refs jsonb NOT NULL DEFAULT '[]', definition jsonb NOT NULL, alert boolean NOT NULL DEFAULT true,
 origin text NOT NULL DEFAULT 'native' CHECK(origin IN ('native','sigma','starter')), starter_key text UNIQUE,
 sigma_id text NOT NULL DEFAULT '', author text NOT NULL DEFAULT '', license text NOT NULL DEFAULT '', origin_text text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(), created_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '',
 enabled_at timestamptz, learned_at timestamptz, last_run_at timestamptz, last_took_ms integer NOT NULL DEFAULT 0,
 last_error text NOT NULL DEFAULT '', last_hit_at timestamptz);
CREATE TABLE sec_rule_versions(
 rule_id uuid NOT NULL REFERENCES sec_rules(id) ON DELETE CASCADE, version integer NOT NULL, rule jsonb NOT NULL,
 saved_at timestamptz NOT NULL DEFAULT now(), saved_by text NOT NULL DEFAULT '', PRIMARY KEY(rule_id, version));
CREATE TABLE sec_detections(
 id bigserial PRIMARY KEY, rule_id uuid NOT NULL REFERENCES sec_rules(id) ON DELETE CASCADE, rule_version integer NOT NULL,
 source text NOT NULL, severity text NOT NULL, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 group_key text NOT NULL, group_values jsonb NOT NULL DEFAULT '{}', first_at timestamptz NOT NULL, last_at timestamptz NOT NULL,
 detected_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, count integer NOT NULL, samples jsonb NOT NULL DEFAULT '[]',
 open boolean NOT NULL DEFAULT true, ip_truncated boolean NOT NULL DEFAULT false,
 false_positive boolean NOT NULL DEFAULT false, fp_note text NOT NULL DEFAULT '', fp_by text NOT NULL DEFAULT '', fp_at timestamptz,
 alert_key text NOT NULL DEFAULT '');
CREATE INDEX sec_detections_at ON sec_detections(detected_at DESC, id DESC);
CREATE INDEX sec_detections_rule ON sec_detections(rule_id, detected_at DESC);
CREATE INDEX sec_detections_open ON sec_detections(rule_id, group_key) WHERE open;
CREATE INDEX sec_detections_env ON sec_detections(environment_id, detected_at DESC);
CREATE INDEX sec_detections_untruncated ON sec_detections(last_at) WHERE NOT ip_truncated;
CREATE TABLE sec_suppressions(
 id uuid PRIMARY KEY, rule_id uuid NOT NULL REFERENCES sec_rules(id) ON DELETE CASCADE, condition text NOT NULL,
 reason text NOT NULL DEFAULT '', expires_at timestamptz NOT NULL, ended_at timestamptz, ended_by text NOT NULL DEFAULT '',
 hits bigint NOT NULL DEFAULT 0, created_at timestamptz NOT NULL DEFAULT now(), created_by text NOT NULL DEFAULT '');
CREATE INDEX sec_suppressions_rule ON sec_suppressions(rule_id);
CREATE TABLE sec_rule_seen(
 rule_id uuid NOT NULL REFERENCES sec_rules(id) ON DELETE CASCADE, key text NOT NULL,
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, PRIMARY KEY(rule_id, key));
CREATE INDEX sec_rule_seen_last ON sec_rule_seen(last_seen);
INSERT INTO module_migrations VALUES('secanalytics',1);`

// fimSchema is phase SA2: file integrity monitoring. fim_hosts holds each
// Server's choices (off until turned on) and its last scan; fim_baselines
// what the last scan saw (files, and the host sensors' users, groups,
// kernel modules and containers as "user:<name>" and so on); fim_changes
// the differences found, which the fim source of detection rules reads.
const fimSchema = `
CREATE TABLE fim_hosts(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT false, paths jsonb NOT NULL DEFAULT '[]', exclude jsonb NOT NULL DEFAULT '[]', sensors boolean NOT NULL DEFAULT true,
 every_minutes integer NOT NULL DEFAULT 60, max_files integer NOT NULL DEFAULT 20000, max_mb integer NOT NULL DEFAULT 512,
 max_file_mb integer NOT NULL DEFAULT 64, cpu_percent integer NOT NULL DEFAULT 20,
 version integer NOT NULL DEFAULT 0, updated_at timestamptz, updated_by text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', checked_at timestamptz, took_ms integer NOT NULL DEFAULT 0,
 files integer NOT NULL DEFAULT 0, hashed_bytes bigint NOT NULL DEFAULT 0, complete boolean NOT NULL DEFAULT false, stopped text NOT NULL DEFAULT '',
 refused jsonb NOT NULL DEFAULT '[]', baseline_at timestamptz, dropped integer NOT NULL DEFAULT 0, pkg_digest text NOT NULL DEFAULT '', pkg_at timestamptz);
CREATE TABLE fim_baselines(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, path text NOT NULL, kind text NOT NULL,
 size bigint NOT NULL DEFAULT 0, mode integer NOT NULL DEFAULT 0, uid integer NOT NULL DEFAULT 0, gid integer NOT NULL DEFAULT 0,
 mtime bigint NOT NULL DEFAULT 0, ctime bigint NOT NULL DEFAULT 0, sha256 text NOT NULL DEFAULT '', target text NOT NULL DEFAULT '',
 skipped text NOT NULL DEFAULT '', detail text NOT NULL DEFAULT '', seen_at timestamptz NOT NULL, PRIMARY KEY(environment_id, path));
CREATE TABLE fim_changes(
 id bigserial PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, path text NOT NULL, kind text NOT NULL,
 change text NOT NULL CHECK(change IN ('added','modified','metadata','removed')), category text NOT NULL,
 during_update boolean NOT NULL DEFAULT false, before jsonb, after jsonb, detected_at timestamptz NOT NULL);
CREATE INDEX fim_changes_at ON fim_changes(detected_at DESC, id DESC);
CREATE INDEX fim_changes_env ON fim_changes(environment_id, detected_at DESC);
INSERT INTO module_migrations VALUES('secanalytics',2);`

// migrations are the module's schema versions, in order.
var migrations = []string{schema, fimSchema, casesSchema, assessSchema, sa5Schema, behaviourSchema, behaviourSchema2, fimDiffSchema, caseAccountSchema}

// ManageRight lets its holder change detection rules, suppressions and
// false-positive marks (administrators always may).
const ManageRight = "detections.manage"

// Module is Security analytics.
type Module struct {
	DB *pgxpool.Pool
	// Firewall shares the event store's retention, full-address period
	// and GeoIP; nil uses the defaults (90 days, 30 days, no GeoIP).
	Firewall *firewall.Module
	// CanRead checks a person's read access to a Server.
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// CanWrite checks a person's write access to a Server: the routes that
	// choose what a Server's agent reads need it besides their right, which
	// alone the gateway does not tie to the Server. Nil refuses everyone
	// but administrators.
	CanWrite func(ctx context.Context, userID, envID string) bool
	// Accounts closes accounts, OpenApproval asks for an approval and StepUp
	// for a recent sign-in, for closing an account from a Case.
	Accounts     Accounts
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	StepUp       func(w http.ResponseWriter, r *http.Request) bool
	// HostGroups lists the groups of Servers something can be chosen for.
	HostGroups func(ctx context.Context) ([]firewall.HostGroup, error)
	// HasRight checks a feature right (ManageRight).
	HasRight func(ctx context.Context, userID, right string) bool
	// OnCase hears, after commit, that a Case opened, changed status or
	// closed (Work's Alert Intake, docs/WORK.md). It must not block.
	OnCase func(ctx context.Context, c CaseChange)
	// Raise and Resolve open and close alerts (the alerts module).
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// Logs reads Observe's logs; nil where the edition runs no Observe, and
	// rules over logs then wait.
	Logs LogReader
	// Inventory reads the strong values Secrets keeps, and Logged hears
	// which of them were in log lines (the secrets module).
	Inventory func(ctx context.Context) ([]KnownSecret, error)
	Logged    func(ctx context.Context, list []LoggedSecret) error
	// FIMScan asks a Server's agent for a file integrity scan (the agents
	// module); nil leaves file integrity monitoring off.
	FIMScan func(ctx context.Context, agent string, in agentprotocol.FIMScanRequest) (agentprotocol.FIMScan, error)
	// KillRecorded notes a use of the file integrity or assessment kill
	// switch in the Kill Switches log (killswitches.Module), in the
	// change's transaction.
	KillRecorded func(ctx context.Context, tx pgx.Tx, u platform.User, id string, stop bool, reason string) error
	// Files keeps Cases' uploads (the binary data store); nil refuses
	// uploads.
	Files EvidenceStore
	// ReadIncident reads an Incident as the person making r may see it
	// (the incidents module); nil where the edition runs no Incidents.
	ReadIncident func(r *http.Request, ref string) (IncidentRef, bool)
	// Assess runs configuration assessment packs and reads their results
	// (the compliance module); nil leaves configuration assessment off.
	Assess Assessor
	// VulnCounts reads Servers' open vulnerability findings as a person may
	// see them (the vulnerabilities module); nil leaves them out of the
	// Assessments page's risk ranking.
	VulnCounts func(ctx context.Context, u platform.User, envs []string) (map[string]VulnCounts, error)
	// ExpireWaivers ends compliance waivers past their expiry, where the
	// Compliance module's own loop does not run (an edition without its
	// pages); nil elsewhere.
	ExpireWaivers func(ctx context.Context)
	// Notify sends a security report to the Alerters (the alerts module);
	// nil leaves reports to download only.
	Notify func(ctx context.Context, key, title, message string) error
	// BurnDown reads open vulnerability findings per day as a person may
	// see them (the vulnerabilities module); nil leaves the burn-down out of
	// security reports. ok is false when the person may see none.
	BurnDown func(ctx context.Context, u platform.User, envs []string, from, to time.Time) (b VulnBurnDown, ok bool, err error)
	// Vault seals the secret scanner's fingerprint key; nil leaves scanning
	// and masking without fingerprints (masking by kind only).
	Vault *platform.Vault
	// Now is replaced in tests.
	Now func() time.Time

	mu       sync.Mutex
	state    map[string]*sourceState
	engine   EngineState
	settings cachedSettings
	// behaviour is the behaviour detectors' last pass and next run.
	behaviour behaviourState
	running   sync.Mutex
	// scanning holds the Servers being scanned on this Core.
	scanning sync.Map
	// assessing holds the Servers being assessed on this Core.
	assessing sync.Map
	// secrets is where the secret scanner stopped reading.
	secrets *secretState
	// maskCache keeps, per tenant, whether Observe masks secrets at ingest
	// and the fingerprint key.
	maskCache struct {
		mu sync.Mutex
		by map[tenant.ID]*maskEntry
	}
	// hunts bounds the hunts running at once on this Core.
	hunts chan struct{}
	// huntBy counts each person's running hunts.
	huntMu sync.Mutex
	huntBy map[string]int
}

type cachedSettings struct {
	mu sync.Mutex
	at time.Time
	s  Settings
}

// New creates the module's tables on first start and installs the starter
// pack's rules that are not there yet, as drafts.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secanalytics.schema'))`); err != nil {
		return nil, err
	}
	for v, ddl := range migrations {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='secanalytics' AND version=$1)`, v+1).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			if _, err = tx.Exec(ctx, ddl); err != nil {
				return nil, err
			}
		}
	}
	// The starter pack is per tenant: its key is unique within a tenant.
	// Checked on every start (like jobs), so a database whose tenancy was
	// rolled back gets the column and the index again.
	for _, table := range []string{"sec_rules", "sec_rule_versions", "sec_behaviour_findings"} {
		if err = tenancy.Own(ctx, tx, table); err != nil {
			return nil, err
		}
	}
	// A behaviour finding's key is unique within a tenant.
	if _, err = tx.Exec(ctx, `DROP INDEX IF EXISTS sec_behaviour_findings_key`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS sec_behaviour_findings_tenant_key ON sec_behaviour_findings(tenant_id, key)`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `ALTER TABLE sec_rules DROP CONSTRAINT IF EXISTS sec_rules_starter_key_key`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS sec_rules_tenant_starter ON sec_rules(tenant_id, starter_key)`); err != nil {
		return nil, err
	}
	if err = installStarter(ctx, tx, tenant.Platform); err != nil {
		return nil, err
	}
	// Every table here is tenant-owned (internal/tenancy/registry.go);
	// tenancy.Adopt gives them tenant_id when Core starts.
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, state: map[string]*sourceState{}, hunts: make(chan struct{}, maxHunts)}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/detections", m.overview)
	mux.HandleFunc("GET /api/detections/hits", m.listHits)
	mux.HandleFunc("GET /api/detections/hits/{id}", m.getHit)
	mux.HandleFunc("POST /api/detections/hits/{id}/false-positive", m.markHit)
	mux.HandleFunc("GET /api/detections/rules", m.listRules)
	mux.HandleFunc("POST /api/detections/rules", m.createRule)
	mux.HandleFunc("GET /api/detections/rules/{id}", m.getRule)
	mux.HandleFunc("PUT /api/detections/rules/{id}", m.saveRule)
	mux.HandleFunc("POST /api/detections/rules/{id}/status", m.setStatus)
	mux.HandleFunc("GET /api/detections/rules/{id}/versions", m.ruleVersions)
	mux.HandleFunc("GET /api/detections/rules/{id}/suppressions", m.listSuppressions)
	mux.HandleFunc("POST /api/detections/rules/{id}/suppressions", m.addSuppression)
	mux.HandleFunc("POST /api/detections/suppressions/{id}/end", m.endSuppression)
	mux.HandleFunc("POST /api/detections/test", m.testRule)
	mux.HandleFunc("POST /api/detections/sigma", m.convertSigma)
	mux.HandleFunc("GET /api/detections/fields", m.fields)
	mux.HandleFunc("GET /api/detections/coverage", m.coverageView)
	mux.HandleFunc("GET /api/detections/settings", m.getSettings)
	mux.HandleFunc("PUT /api/detections/settings", m.saveSettings)
	mux.HandleFunc("GET /api/detections/retention", m.getRetention)
	mux.HandleFunc("PUT /api/detections/retention", m.saveRetention)
	m.registerFIM(mux)
	m.registerCases(mux)
	m.registerAssess(mux)
	m.registerHunt(mux)
	m.registerSecrets(mux)
	m.registerReports(mux)
	m.registerBehaviour(mux)
}

// Settings are the detection engine's settings, kept in the settings
// table under "secanalytics".
type Settings struct {
	// Enabled is the engine's kill switch: off, no rule runs.
	Enabled bool `json:"enabled"`
	// IntervalSeconds is how often enabled rules run (30-600).
	IntervalSeconds int `json:"intervalSeconds"`
	// MaxHitsPerRun caps the hits one rule records in one run (1-1000), so
	// a noisy rule cannot flood alerts.
	MaxHitsPerRun int `json:"maxHitsPerRun"`
	Version       int `json:"version"`
}

func defaultSettings() Settings {
	return Settings{Enabled: true, IntervalSeconds: 60, MaxHitsPerRun: 100}
}

func (s *Settings) normalize() {
	d := defaultSettings()
	if s.IntervalSeconds == 0 {
		s.IntervalSeconds = d.IntervalSeconds
	}
	if s.MaxHitsPerRun == 0 {
		s.MaxHitsPerRun = d.MaxHitsPerRun
	}
}

func (s Settings) validate() error {
	switch {
	case s.IntervalSeconds < 30 || s.IntervalSeconds > 600:
		return errors.New("Rules run every 30-600 seconds")
	case s.MaxHitsPerRun < 1 || s.MaxHitsPerRun > 1000:
		return errors.New("A rule records 1-1,000 hits a run")
	}
	return nil
}

// Settings reads the settings, kept for 2 seconds.
func (m *Module) Settings(ctx context.Context) (Settings, error) {
	m.settings.mu.Lock()
	defer m.settings.mu.Unlock()
	if !m.settings.at.IsZero() && m.now().Sub(m.settings.at) < 2*time.Second {
		return m.settings.s, nil
	}
	s, err := readSettings(ctx, m.DB)
	if err == nil {
		m.settings.s, m.settings.at = s, m.now()
	}
	return s, err
}

func readSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (Settings, error) {
	s := defaultSettings()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key='secanalytics'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil {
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

// retention is the event store's: how long detections are kept and how
// long their addresses stay whole.
func (m *Module) retention(ctx context.Context) (eventDays, fullIPDays int) {
	eventDays, fullIPDays = 90, firewall.FullIPDays
	if m.Firewall != nil {
		if s, err := m.Firewall.Settings(ctx); err == nil {
			eventDays, fullIPDays = s.EventDays, s.FullIPDays
		}
	}
	return
}

func (m *Module) lookup(addr string) (string, int64, string) {
	if m.Firewall == nil {
		return "", 0, ""
	}
	return m.Firewall.GeoLookup(addr)
}

// Run is the leader's loop: rules every interval, upkeep every hour. It
// acts for the platform tenant, named rather than ambient: the rules, hits,
// Cases and retention it handles are the platform tenant's (TN1), and a
// later phase that runs other tenants' rules sets each one explicitly.
func (m *Module) Run(ctx context.Context) {
	ctx = tenant.With(ctx, tenant.Platform)
	next := time.Time{}
	upkeep := time.Time{}
	deadlines := time.Time{}
	secretsAt := time.Time{}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		now := m.now()
		s, err := m.Settings(ctx)
		if err == nil && s.Enabled && !now.Before(next) {
			next = now.Add(time.Duration(s.IntervalSeconds) * time.Second)
			c, cancel := context.WithTimeout(ctx, 5*time.Minute)
			if err := m.RunOnce(c); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Detections: a run failed", "error", err)
			}
			cancel()
		}
		if m.FIMScan != nil {
			m.scanDue(ctx)
		}
		if m.Assess != nil {
			m.assessDue(ctx)
		}
		m.behaviourDue(ctx)
		if now.Sub(secretsAt) >= time.Minute {
			secretsAt = now
			if err := m.ScanSecretsOnce(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Secret scanning: a scan failed", "error", err)
			}
			m.reportDue(ctx)
			if err := m.settleAccounts(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Cases: settling account requests failed", "error", err)
			}
			if err := m.syncFIMGroups(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "File integrity: following groups failed", "error", err)
			}
		}
		if now.Sub(deadlines) >= time.Minute {
			deadlines = now
			if err := m.caseDeadlines(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Cases: checking targets failed", "error", err)
			}
		}
		if now.Sub(upkeep) >= time.Hour {
			upkeep = now
			c, cancel := context.WithTimeout(ctx, 10*time.Minute)
			if err := m.Upkeep(c); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Detections: upkeep failed", "error", err)
			}
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Upkeep truncates addresses past the full-address period and removes
// detections and remembered values past retention.
func (m *Module) Upkeep(ctx context.Context) error {
	// Each kind's period (retention.go): by default as long as security
	// events, and a year for scores and sent reports.
	p, err := m.periods(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	if _, err := m.truncateOld(ctx, now.Add(-p.fullIP)); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_detections WHERE updated_at < $1 AND NOT open`, now.Add(-p.detections)); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM fim_changes WHERE detected_at < $1`, now.Add(-p.fileChanges)); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_reports WHERE at < $1`, now.Add(-p.reports)); err != nil {
		return err
	}
	if err := m.ensureStarter(ctx); err != nil {
		return err
	}
	if err := m.caseUpkeep(ctx); err != nil {
		return err
	}
	if err := m.secretUpkeep(ctx, p); err != nil {
		return err
	}
	// The behaviour findings' upkeep never holds back the steps after it.
	if err := m.behaviourUpkeep(ctx, p.fullIP, p.detections); err != nil {
		slog.WarnContext(ctx, "Behaviour detectors: upkeep did not finish", "error", err)
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_assess_history WHERE day < $1::date`, now.Add(-p.assessHistory).Format("2006-01-02")); err != nil {
		return err
	}
	if m.ExpireWaivers != nil {
		m.ExpireWaivers(ctx)
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM sec_rule_seen s USING sec_rules r WHERE r.id=s.rule_id
 AND s.last_seen < $1::timestamptz - make_interval(days => GREATEST(1, LEAST(90, COALESCE((r.definition->>'baselineDays')::int, 30))))`, now)
	return err
}
