// Package costs is the Cost view (docs/COST.md): what the infrastructure
// costs per Server, Stack, environment, tag and provider, with month to
// date, forecast and trend; budgets that raise alerts; and unit costs per
// Stack and container from a Server's cost split by CPU, memory or evenly.
//
// Costs come from plugins that declare contributes.costs (read every few
// hours, per connection and month), from manual costs (licences, a colo
// rack, a fixed monthly price per Server, a cost per Proxmox node) and are
// tied to Servers through the inventory. Amounts keep their own currency
// and are converted when read, with ECB rates and administrator
// overrides. Billing data is sensitive: reading needs the View Costs
// right, and changing anything Manage Costs.
package costs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE cost_sources(
 id text PRIMARY KEY, kind text NOT NULL CHECK (kind IN ('plugin','manual')),
 plugin text NOT NULL DEFAULT '', connection text NOT NULL DEFAULT '', label text NOT NULL,
 state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','removed')),
 every_seconds integer NOT NULL DEFAULT 21600, history integer NOT NULL DEFAULT 13,
 last_run timestamptz, last_ok timestamptz, failing_since timestamptz, error text NOT NULL DEFAULT '',
 invalid integer NOT NULL DEFAULT 0, months jsonb NOT NULL DEFAULT '[]');
CREATE TABLE cost_lines(
 id uuid PRIMARY KEY, source_id text NOT NULL REFERENCES cost_sources(id),
 line_key text NOT NULL, month date NOT NULL, period_start timestamptz, period_end timestamptz,
 kind text NOT NULL CHECK (kind IN ('actual','estimate','forecast')),
 origin text NOT NULL CHECK (origin IN ('invoice','usage','pricing','manual')),
 provider text NOT NULL DEFAULT '', ref_kind text NOT NULL DEFAULT '', ref_id text NOT NULL DEFAULT '', scope text NOT NULL DEFAULT '',
 service text NOT NULL DEFAULT '', description text NOT NULL DEFAULT '',
 amount numeric(24,6) NOT NULL, currency char(3) NOT NULL, tax numeric(24,6),
 labels jsonb NOT NULL DEFAULT '{}', invoice text NOT NULL DEFAULT '',
 superseded boolean NOT NULL DEFAULT false,
 server_id uuid, asset_key text NOT NULL DEFAULT '', attributed text NOT NULL DEFAULT 'unattached',
 fetched_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE (source_id, line_key));
CREATE INDEX cost_lines_month ON cost_lines(month, kind) WHERE NOT superseded;
CREATE INDEX cost_lines_ref ON cost_lines(ref_kind, ref_id);
CREATE INDEX cost_lines_server ON cost_lines(server_id, month);
CREATE TABLE cost_assignments(
 ref_kind text NOT NULL, ref_id text NOT NULL, server_id uuid NOT NULL,
 created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (ref_kind, ref_id));
CREATE TABLE cost_manual(
 id uuid PRIMARY KEY, name text NOT NULL, category text NOT NULL,
 target_kind text NOT NULL CHECK (target_kind IN ('none','server','stack','tag','proxmox-node')), target text NOT NULL DEFAULT '',
 amount numeric(24,6) NOT NULL, currency char(3) NOT NULL,
 cadence text NOT NULL CHECK (cadence IN ('monthly','yearly','once')),
 starts date NOT NULL, ends date, split text NOT NULL DEFAULT 'even' CHECK (split IN ('even','cpu','memory')),
 notes text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE cost_rates(day date NOT NULL, currency char(3) NOT NULL, per_eur numeric(24,10) NOT NULL, PRIMARY KEY (day, currency));
CREATE TABLE cost_usage_daily(
 day date NOT NULL, server_id uuid NOT NULL, stack text NOT NULL, container text NOT NULL,
 cpu_core_hours double precision NOT NULL, mem_gib_hours double precision NOT NULL,
 PRIMARY KEY (day, server_id, stack, container));
CREATE TABLE cost_capacity_daily(
 day date NOT NULL, server_id uuid NOT NULL, cpu_cores double precision NOT NULL, mem_gib double precision NOT NULL,
 PRIMARY KEY (day, server_id));
CREATE TABLE cost_budgets(
 id uuid PRIMARY KEY, name text NOT NULL,
 scope_kind text NOT NULL CHECK (scope_kind IN ('all','provider','source','server','stack','tag','environment')), scope text NOT NULL DEFAULT '',
 amount numeric(24,6) NOT NULL, currency char(3) NOT NULL,
 warn_at integer NOT NULL DEFAULT 80, alert_at integer NOT NULL DEFAULT 100, on_forecast boolean NOT NULL DEFAULT true,
 enabled boolean NOT NULL DEFAULT true, archived_at timestamptz, version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE cost_budget_months(
 budget_id uuid NOT NULL REFERENCES cost_budgets(id), month date NOT NULL,
 spent numeric(24,6) NOT NULL, forecast numeric(24,6) NOT NULL, currency char(3) NOT NULL,
 percent integer, forecast_percent integer, level text NOT NULL, checked_at timestamptz NOT NULL,
 PRIMARY KEY (budget_id, month));
CREATE TABLE cost_settings(id boolean PRIMARY KEY DEFAULT true CHECK (id), value jsonb NOT NULL, version integer NOT NULL DEFAULT 1);
INSERT INTO cost_sources(id,kind,label) VALUES('manual','manual','Manual Costs');
INSERT INTO module_migrations VALUES('costs',1);`

// Sample is one series of Observe's instant vector.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// PluginSource is one plugin connection that sends cost lines.
type PluginSource struct {
	Plugin, Name, Connection, Label string
	Every                           time.Duration
	Months                          int
}

// Module is the Cost view.
type Module struct {
	DB *pgxpool.Pool
	// Sources and Lines reach the plugins that declare contributes.costs.
	Sources func(ctx context.Context) ([]PluginSource, error)
	Lines   func(ctx context.Context, plugin, conn, month, cursor string) (json.RawMessage, error)
	// Vector evaluates PromQL over Observe's metrics, for the usage rollup.
	Vector func(ctx context.Context, expr string, at time.Time) ([]Sample, error)
	// Raise and Resolve reach the alerts module.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// CanRead checks a person's read access to a Server or Stack.
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// HasRight reports whether a person holds a right (Manage Costs).
	HasRight func(ctx context.Context, userID, right string) bool
	// StepUp asks for a recent sign-in, answering the request when there
	// is none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Get fetches the rates feed; tests replace it.
	Get func(ctx context.Context, url string) (string, error)
	// Now is replaced in tests.
	Now func() time.Time

	// work tracks the checks and fetches a save starts in the background,
	// so tests can wait for them.
	work sync.WaitGroup

	mu      sync.Mutex
	running map[string]bool
}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.costs.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='costs' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, running: map[string]bool{}}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

// Settings are the Cost view's settings.
type Settings struct {
	// Currency is the reporting currency.
	Currency string `json:"currency"`
	// Allocation is how a Server's cost is split over its Stacks: cpu,
	// memory, cpu-memory (half each) or even; ServerAllocation overrides
	// it per Server ID.
	Allocation       string            `json:"allocation"`
	ServerAllocation map[string]string `json:"serverAllocation"`
	// Idle is spread (every unit of a Server's cost lands on a Stack) or
	// show (Stacks get their share of the Server's capacity and the rest
	// is an Idle row).
	Idle string `json:"idle"`
	// EnvironmentTag is the Server tag key whose value is the Environment:
	// with "env", a Server tagged env:production is in production.
	EnvironmentTag string `json:"environmentTag"`
	// ECB reads the ECB's daily rates; Overrides replace them.
	ECB       bool       `json:"ecb"`
	Overrides []Override `json:"overrides"`
	// IncludeTax adds the tax plugins report to totals.
	IncludeTax bool `json:"includeTax"`
	// AlertAmounts puts amounts in budget alerts, which everyone can see;
	// otherwise they carry percentages only.
	AlertAmounts bool `json:"alertAmounts"`
	Version      int  `json:"version"`
}

func defaultSettings() Settings {
	return Settings{Currency: "EUR", Allocation: "cpu-memory", ServerAllocation: map[string]string{}, Idle: "spread",
		EnvironmentTag: "env", ECB: true, Overrides: []Override{}}
}

var allocations = map[string]bool{"cpu": true, "memory": true, "cpu-memory": true, "even": true}

func (s *Settings) normalize() {
	d := defaultSettings()
	if s.Currency == "" {
		s.Currency = d.Currency
	}
	if s.Allocation == "" {
		s.Allocation = d.Allocation
	}
	if s.ServerAllocation == nil {
		s.ServerAllocation = map[string]string{}
	}
	if s.Idle == "" {
		s.Idle = d.Idle
	}
	if s.Overrides == nil {
		s.Overrides = []Override{}
	}
}

func (s Settings) validate() error {
	if !currencyCode.MatchString(s.Currency) {
		return errors.New("Choose a three-letter ISO 4217 currency, such as EUR")
	}
	if !allocations[s.Allocation] {
		return errors.New("Allocation is cpu, memory, cpu-memory or even")
	}
	for id, a := range s.ServerAllocation {
		if !allocations[a] || len(id) > 64 {
			return errors.New("A Server's allocation is cpu, memory, cpu-memory or even")
		}
	}
	if s.Idle != "spread" && s.Idle != "show" {
		return errors.New("Idle is spread or show")
	}
	if len(s.EnvironmentTag) > 40 {
		return errors.New("The environment tag is at most 40 characters")
	}
	if len(s.Overrides) > 100 {
		return errors.New("At most 100 rate overrides")
	}
	for _, o := range s.Overrides {
		if !currencyCode.MatchString(o.Currency) || o.Currency == "EUR" {
			return errors.New("An override names a three-letter currency other than EUR")
		}
		if v, err := parseMicros(o.PerEUR); err != nil || v <= 0 {
			return errors.New("An override's rate is a positive number of units per euro")
		}
		if _, err := time.Parse("2006-01-02", o.From); err != nil {
			return errors.New("An override starts on a date (YYYY-MM-DD)")
		}
	}
	return nil
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	s := defaultSettings()
	var raw []byte
	var version int
	err := m.DB.QueryRow(ctx, `SELECT value,version FROM cost_settings`).Scan(&raw, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return defaultSettings(), nil
	}
	s.normalize()
	s.Version = version
	return s, nil
}

// publish tells open Cost views that costs changed.
func (m *Module) publish(ctx context.Context) {
	cache.clear()
	_ = publish(ctx, m.DB, "/costs")
}

// Run is the leader's loop: plugin sources, rates, the daily usage
// rollup and budget checks.
func (m *Module) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	var ratesAt, usageAt time.Time
	for {
		now := m.now()
		s, err := m.settings(ctx)
		if err == nil {
			changed := m.pollSources(ctx)
			if s.ECB && now.Sub(ratesAt) > 6*time.Hour {
				if err := m.fetchRates(ctx); err == nil {
					ratesAt, changed = now, true
				}
			}
			if now.Sub(usageAt) > time.Hour {
				if n, err := m.rollup(ctx, now); err == nil {
					usageAt, changed = now, changed || n > 0
				}
			}
			m.checkBudgets(ctx)
			if changed {
				m.publish(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// audit records a change.
func audit(m *Module, r *http.Request, action, resource string) {
	platform.Audit(m.DB, r, action, resource, "success")
}

// background runs f on its own goroutine, tracked by m.work.
func (m *Module) background(f func()) {
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		f()
	}()
}
