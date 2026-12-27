// Package deliverymetrics is Delivery Metrics (docs/DELIVERY-METRICS.md):
// how often services are deployed, how long a change takes to get there,
// how many deployments fail and how long restoring service takes. It counts
// what Core already records (the change ledger, deployed commits, incidents
// and alerts) and deployments other pipelines report to its webhooks.
//
// It measures services and teams, never people: who deployed is not kept.
// Definitions apply when the numbers are read, so changing one changes the
// past too, and every number is worked out from the list its page shows.
package deliverymetrics

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
)

// Tables (tenant-owned): delivery_metric_settings, delivery_metric_services,
// delivery_metric_sources, delivery_metric_deployments and
// delivery_metric_commits.
const schema = `CREATE TABLE IF NOT EXISTS delivery_metric_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 value jsonb NOT NULL DEFAULT '{}',collected_to timestamptz,reported_at timestamptz,
 revision integer NOT NULL DEFAULT 1,updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO delivery_metric_settings(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS delivery_metric_services(id uuid PRIMARY KEY,ref text NOT NULL UNIQUE,name text NOT NULL,team text NOT NULL DEFAULT '',environment text NOT NULL DEFAULT '',
 named boolean NOT NULL DEFAULT false,merged_into uuid REFERENCES delivery_metric_services(id) ON DELETE SET NULL,stack_id uuid,server_id uuid,
 revision integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS delivery_metric_sources(id uuid PRIMARY KEY,name text NOT NULL,kind text NOT NULL CHECK(kind IN ('gitlab','github','generic')),secret text NOT NULL,
 enabled boolean NOT NULL DEFAULT true,last_at timestamptz,last_result text NOT NULL DEFAULT '',revision integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS delivery_metric_deployments(id uuid PRIMARY KEY,service_id uuid NOT NULL REFERENCES delivery_metric_services(id) ON DELETE CASCADE,
 source_id uuid REFERENCES delivery_metric_sources(id) ON DELETE CASCADE,source_name text NOT NULL DEFAULT '',key text NOT NULL UNIQUE,environment text NOT NULL DEFAULT '',kind text NOT NULL,label text NOT NULL DEFAULT '',
 at timestamptz NOT NULL,state text NOT NULL CHECK(state IN ('succeeded','failed')),job_id uuid,commit text NOT NULL DEFAULT '',committed_at timestamptz,tries smallint NOT NULL DEFAULT 0,
 rollback boolean NOT NULL DEFAULT false,hotfix boolean NOT NULL DEFAULT false,url text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS delivery_metric_deployments_at ON delivery_metric_deployments(at);
CREATE INDEX IF NOT EXISTS delivery_metric_deployments_commit ON delivery_metric_deployments(commit) WHERE committed_at IS NULL AND commit<>'';
CREATE TABLE IF NOT EXISTS delivery_metric_commits(source_id uuid NOT NULL REFERENCES delivery_metric_sources(id) ON DELETE CASCADE,sha text NOT NULL,at timestamptz NOT NULL,
 seen_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(source_id,sha));`

// ManageRight lets someone who is not an administrator change definitions,
// services and webhook sources.
const ManageRight = "deliverymetrics.manage"

// External is the kind of a deployment a webhook reported.
const External = "external"

// Module is the Delivery Metrics page's server side.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// HasRight reports whether a person holds a right.
	HasRight func(ctx context.Context, userID, right string) bool
	// CommitTime is when a stack's commit was made and where to read it.
	CommitTime func(ctx context.Context, stackID, sha string) (at time.Time, url string, err error)
	// IncidentsVisible says which incidents the person making r may open.
	IncidentsVisible func(r *http.Request, ids []string) map[string]bool
	// Notify sends the weekly report to the Alerters.
	Notify func(ctx context.Context, key, title, message string) error
	// Delivered passes on a delivery of a GitLab or GitHub source once it
	// was checked and recorded: the event's name and delivery ID are the
	// forge's own headers, empty when it sends none.
	Delivered func(ctx context.Context, source, event, delivery string, body []byte)

	now    func() time.Time
	purged time.Time
	mu     sync.Mutex
	// reported is when somebody last sent the report by hand.
	reported time.Time
	rate     intake.Rates
	taking   intake.Gate
}

// New prepares the tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.deliverymetrics.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, now: time.Now}, nil
}

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/delivery-metrics", m.overview)
	mux.HandleFunc("GET /api/delivery-metrics/deployments", m.listDeployments)
	mux.HandleFunc("GET /api/delivery-metrics/incidents", m.listIncidents)
	mux.HandleFunc("GET /api/delivery-metrics/export", m.export)
	mux.HandleFunc("GET /api/delivery-metrics/services", m.listServices)
	mux.HandleFunc("PUT /api/delivery-metrics/services/{id}", m.updateService)
	mux.HandleFunc("GET /api/delivery-metrics/settings", m.getSettings)
	mux.HandleFunc("PUT /api/delivery-metrics/settings", m.saveSettings)
	mux.HandleFunc("GET /api/delivery-metrics/sources", m.listSources)
	mux.HandleFunc("POST /api/delivery-metrics/sources", m.createSource)
	mux.HandleFunc("PUT /api/delivery-metrics/sources/{id}", m.updateSource)
	mux.HandleFunc("POST /api/delivery-metrics/sources/{id}/rotate", m.rotateSource)
	mux.HandleFunc("DELETE /api/delivery-metrics/sources/{id}", m.deleteSource)
	mux.HandleFunc("POST /api/delivery-metrics/report", m.sendReport)
}

// RegisterPublic adds the webhook, whose secret is its only credential.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/delivery-metrics/{id}", m.receive)
}

// Start runs the leader's work until ctx ends.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			if err := m.step(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Delivery Metrics: could not collect deployments", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (m *Module) step(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return err
	}
	if err = m.collect(ctx, s); err != nil {
		return err
	}
	m.findCommits(ctx)
	if now := m.now(); now.Sub(m.purged) > time.Hour {
		if _, err = m.DB.Exec(ctx, `DELETE FROM delivery_metric_deployments WHERE at < $1`, s.oldest(now)); err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `DELETE FROM delivery_metric_commits WHERE seen_at < $1`, now.AddDate(0, 0, -90)); err != nil {
			return err
		}
		m.purged = now
	}
	return m.reportDue(ctx, s)
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Report is the weekly summary sent to the Alerters, off by default.
type Report struct {
	Weekly bool `json:"weekly"`
	// Day is the weekday, 0 (Sunday) to 6, and Hour 0 to 23, in the
	// definitions' time zone.
	Day  int `json:"day"`
	Hour int `json:"hour"`
}

// Settings are the page's settings.
type Settings struct {
	Definitions Definitions `json:"definitions"`
	// KeepDays is how long deployments are kept, 30 to 3650 (730).
	KeepDays  int       `json:"keepDays"`
	Report    Report    `json:"report"`
	Revision  int       `json:"revision"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`

	collectedTo, reportedAt *time.Time
}

func (s Settings) oldest(now time.Time) time.Time { return now.AddDate(0, 0, -s.KeepDays) }

func (m *Module) settings(ctx context.Context, q querier) (Settings, error) {
	s := Settings{Definitions: DefaultDefinitions(), KeepDays: 730, Report: Report{Day: 1, Hour: 8}}
	var raw []byte
	var out Settings
	if err := q.QueryRow(ctx, `SELECT value,revision,updated_by,updated_at,collected_to,reported_at FROM delivery_metric_settings`).
		Scan(&raw, &out.Revision, &out.UpdatedBy, &out.UpdatedAt, &out.collectedTo, &out.reportedAt); err != nil {
		return s, err
	}
	err := json.Unmarshal(raw, &s)
	s.Revision, s.UpdatedBy, s.UpdatedAt, s.collectedTo, s.reportedAt = out.Revision, out.UpdatedBy, out.UpdatedAt, out.collectedTo, out.reportedAt
	return s, err
}

// kinds are the execution kinds that may count as deployments.
var kinds = append(DefaultDefinitions().Kinds, "container.create", "container.recreate", "stack.update", "helm.upgrade")

func words(list []string, most int) ([]string, bool) {
	out := []string{}
	for _, w := range list {
		if w = strings.TrimSpace(w); w != "" && !slices.Contains(out, w) {
			out = append(out, w)
		}
		if utf8.RuneCountInString(w) > 60 {
			return nil, false
		}
	}
	return out, len(out) <= most
}

func (s *Settings) check() string {
	d := &s.Definitions
	var a, b, c, e bool
	d.Kinds, a = words(d.Kinds, 50)
	d.Production, b = words(d.Production, 50)
	d.RollbackWords, c = words(d.RollbackWords, 50)
	d.HotfixWords, e = words(d.HotfixWords, 50)
	d.Untagged = strings.TrimSpace(d.Untagged)
	switch {
	case !a || !b || !c || !e || utf8.RuneCountInString(d.Untagged) > 60:
		return "Use up to 50 kinds, environments and words of up to 60 characters"
	case len(d.Kinds) == 0:
		return "Choose at least one kind of execution that counts as a deployment"
	case len(d.Production) == 0:
		return "Name at least one production environment"
	case d.IncidentHours < 0 || d.IncidentHours > 720:
		return "Count an incident against a deployment for 0 to 720 hours"
	case d.UnhealthyMinute < 0 || d.UnhealthyMinute > 1440:
		return "Count an unhealthy stack against a deployment for 0 to 1440 minutes"
	case d.Severity < 1 || d.Severity > 4:
		return "Choose the least severe incident that counts, 1 to 4"
	case d.Restored != "resolved" && d.Restored != "mitigated":
		return "Service is restored when an incident is resolved or mitigated"
	case s.KeepDays < 30 || s.KeepDays > 3650:
		return "Keep deployments for 30 to 3650 days"
	case s.Report.Day < 0 || s.Report.Day > 6 || s.Report.Hour < 0 || s.Report.Hour > 23:
		return "The report's day is 0 (Sunday) to 6 and its hour 0 to 23"
	}
	if _, err := time.LoadLocation(d.Timezone); err != nil || d.Timezone == "" || d.Timezone == "Local" || len(d.Timezone) > 64 {
		return "Choose a time zone such as UTC or Europe/Berlin"
	}
	return ""
}

func (m *Module) manages(r *http.Request) bool {
	u := platform.CurrentUser(r)
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(r.Context(), u.ID, ManageRight))
}

// SettingsView is the settings with the kinds one can choose from.
type SettingsView struct {
	Settings
	Kinds []string `json:"kinds"`
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.settings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, view(s))
}

func view(s Settings) SettingsView {
	out := SettingsView{Settings: s, Kinds: slices.Clone(kinds)}
	for _, k := range s.Definitions.Kinds {
		if !slices.Contains(out.Kinds, k) {
			out.Kinds = append(out.Kinds, k)
		}
	}
	return out
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not save the settings") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.settings(ctx, tx)
	if err != nil {
		fail()
		return
	}
	raw, _ := json.Marshal(map[string]any{"definitions": in.Definitions, "keepDays": in.KeepDays, "report": in.Report})
	tag, err := tx.Exec(ctx, `UPDATE delivery_metric_settings SET value=$2,updated_by=$3,revision=revision+1,updated_at=now() WHERE revision=$1`, in.Revision, raw, platform.CurrentUser(r).Username)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them; reload them")
		return
	}
	after, err2 := m.settings(ctx, tx)
	if errors.Join(err, err2) != nil || platform.AuditTx(ctx, tx, r, "deliverymetrics.settings", "delivery-metrics", "success", before, after) != nil || tx.Commit(ctx) != nil {
		fail()
		return
	}
	platform.JSON(w, 200, view(after))
}

func clip(s string, n int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(strings.TrimSpace(s), "\x00", ""), "")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
