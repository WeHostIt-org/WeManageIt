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

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/firewall"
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

// migrations are the module's schema versions, in order.
var migrations = []string{schema}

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
	// HasRight checks a feature right (ManageRight).
	HasRight func(ctx context.Context, userID, right string) bool
	// Raise and Resolve open and close alerts (the alerts module).
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// Logs reads Observe's logs; nil where the edition runs no Observe, and
	// rules over logs then wait.
	Logs LogReader
	// Now is replaced in tests.
	Now func() time.Time

	mu       sync.Mutex
	state    map[string]*sourceState
	engine   EngineState
	settings cachedSettings
	running  sync.Mutex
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
	if err = installStarter(ctx, tx); err != nil {
		return nil, err
	}
	// Every table here is tenant-owned (internal/tenancy/registry.go);
	// tenancy.Adopt gives them tenant_id when Core starts.
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, state: map[string]*sourceState{}}, nil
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
	mux.HandleFunc("GET /api/detections/settings", m.getSettings)
	mux.HandleFunc("PUT /api/detections/settings", m.saveSettings)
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
	return m.Firewall.Lookup(addr)
}

// Run is the leader's loop: rules every interval, upkeep every hour.
func (m *Module) Run(ctx context.Context) {
	next := time.Time{}
	upkeep := time.Time{}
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
	eventDays, fullIPDays := m.retention(ctx)
	now := m.now()
	if _, err := m.truncateOld(ctx, now.Add(-time.Duration(fullIPDays)*24*time.Hour)); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_detections WHERE updated_at < $1 AND NOT open`, now.Add(-time.Duration(eventDays)*24*time.Hour)); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM sec_rule_seen s USING sec_rules r WHERE r.id=s.rule_id
 AND s.last_seen < $1::timestamptz - make_interval(days => GREATEST(1, LEAST(90, COALESCE((r.definition->>'baselineDays')::int, 30))))`, now)
	return err
}
