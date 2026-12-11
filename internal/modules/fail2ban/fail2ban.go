// Package fail2ban shows each agent-managed Server's Fail2ban jails and
// banned addresses, keeps their history, bans and unbans addresses as
// audited executions (behind Approvals when the policy asks), and raises
// alerts on ban spikes. The agent runs fixed fail2ban-client commands on
// the host or in a Fail2ban container; Core asks every 5 minutes.
package fail2ban

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE fail2ban_servers(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL, version text NOT NULL DEFAULT '', mode text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 truncated boolean NOT NULL DEFAULT false, checked_at timestamptz NOT NULL, ok_at timestamptz);
CREATE TABLE fail2ban_jails(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, jail text NOT NULL,
 current_failed integer NOT NULL DEFAULT 0, total_failed bigint NOT NULL DEFAULT 0,
 current_banned integer NOT NULL DEFAULT 0, total_banned bigint NOT NULL DEFAULT 0,
 bantime integer, findtime integer, maxretry integer, updated_at timestamptz NOT NULL,
 PRIMARY KEY(environment_id, jail));
CREATE TABLE fail2ban_bans(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, jail text NOT NULL, address inet NOT NULL,
 banned_at timestamptz, ends_at timestamptz, first_seen timestamptz NOT NULL,
 PRIMARY KEY(environment_id, jail, address));
CREATE INDEX fail2ban_bans_address ON fail2ban_bans(address);
CREATE TABLE fail2ban_events(
 id bigserial PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 jail text NOT NULL, address inet NOT NULL, kind text NOT NULL CHECK(kind IN ('ban','unban','gone')),
 source text NOT NULL CHECK(source IN ('fail2ban','wemanageit')), actor text NOT NULL DEFAULT '', at timestamptz NOT NULL DEFAULT now());
CREATE INDEX fail2ban_events_env_at ON fail2ban_events(environment_id, at DESC);
CREATE INDEX fail2ban_events_at ON fail2ban_events(at);
CREATE TABLE fail2ban_counts(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, jail text NOT NULL,
 bucket timestamptz NOT NULL, bans integer NOT NULL, PRIMARY KEY(environment_id, jail, bucket));
CREATE INDEX fail2ban_counts_bucket ON fail2ban_counts(bucket);
CREATE TABLE fail2ban_requests(
 id uuid PRIMARY KEY, op text NOT NULL CHECK(op IN ('ban','unban')), jail text NOT NULL DEFAULT '', address inet NOT NULL,
 targets jsonb NOT NULL, state text NOT NULL CHECK(state IN ('approval','queued','running','done','partial','failed','rejected')),
 approval_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', results jsonb NOT NULL DEFAULT '[]',
 requested_by text NOT NULL DEFAULT '', requested_by_name text NOT NULL DEFAULT '', requested_by_role text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz, finished_at timestamptz);
CREATE INDEX fail2ban_requests_created ON fail2ban_requests(created_at DESC);
CREATE TABLE fail2ban_settings(id boolean PRIMARY KEY DEFAULT true CHECK(id), value jsonb NOT NULL, version integer NOT NULL DEFAULT 1);
INSERT INTO module_migrations VALUES('fail2ban',1);`

// Intervals.
const (
	// pollEvery is how often a Server where Fail2ban runs is asked;
	// absentEvery how often one where it was not found.
	pollEvery   = 5 * time.Minute
	absentEvery = time.Hour
	// bucket is the width of a ban count; spikes look at the last
	// spikeBuckets of them.
	bucket       = 5 * time.Minute
	spikeBuckets = 3
	// parallel is how many Servers are asked at once.
	parallel = 8
)

// AlertType is the alert type of Fail2ban alerts.
const AlertType = alerts.Fail2ban

// Module is the Fail2ban module.
type Module struct {
	DB *pgxpool.Pool
	// Status and Act reach a Server's agent.
	Status func(ctx context.Context, agent string) (agentprotocol.Fail2banStatus, error)
	Act    func(ctx context.Context, agent string, in agentprotocol.Fail2banAction) (agentprotocol.Fail2banActionResult, error)
	// Launch, when set, replaces running queued requests in the
	// background (tests run them themselves).
	Launch func(id string)
	// OpenApproval opens an approval for a request the policy holds.
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	// Raise and Resolve reach the alerts module.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// CanRead and CanExecute check a person's access to a Server outside
	// its own routes (fleet views and fleet-wide requests).
	CanRead    func(ctx context.Context, userID, kind, id string) bool
	CanExecute func(ctx context.Context, userID, kind, id string) bool
	// StepUp asks for a recent sign-in, answering the request when there
	// is none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// PublicURL is WeManageIt's own address, which is never banned.
	PublicURL func(ctx context.Context) string
	// Now is replaced in tests.
	Now func() time.Time

	refreshing sync.Map
}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fail2ban.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='fail2ban' AND version=1)`).Scan(&exists); err != nil {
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
	return &Module{DB: db}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/environments/{id}/fail2ban", m.server)
	mux.HandleFunc("GET /api/environments/{id}/fail2ban/events", m.events)
	mux.HandleFunc("POST /api/environments/{id}/fail2ban/refresh", m.refresh)
	mux.HandleFunc("POST /api/environments/{id}/fail2ban/ban", m.serverAction("ban"))
	mux.HandleFunc("POST /api/environments/{id}/fail2ban/unban", m.serverAction("unban"))
	mux.HandleFunc("GET /api/fail2ban", m.fleet)
	mux.HandleFunc("GET /api/fail2ban/addresses", m.addresses)
	mux.HandleFunc("GET /api/fail2ban/requests", m.requests)
	mux.HandleFunc("POST /api/fail2ban/ban", m.fleetAction("ban"))
	mux.HandleFunc("POST /api/fail2ban/unban", m.fleetAction("unban"))
	mux.HandleFunc("GET /api/fail2ban/settings", m.getSettings)
	mux.HandleFunc("PUT /api/fail2ban/settings", m.saveSettings)
}

// Settings are the Fail2ban settings.
type Settings struct {
	// EventDays is how long ban history is kept; CountDays how long ban
	// counts are.
	EventDays int `json:"eventDays"`
	CountDays int `json:"countDays"`
	// A ban spike is at least SpikeMinimum bans in 15 minutes and at least
	// SpikeFactor times the jail's median over 7 days.
	SpikeMinimum int     `json:"spikeMinimum"`
	SpikeFactor  float64 `json:"spikeFactor"`
	// Protected are addresses and ranges that are never banned, one per
	// entry.
	Protected []string       `json:"protected"`
	Approval  ApprovalPolicy `json:"approval"`
	// StepUpFleet asks for a recent sign-in before banning or unbanning on
	// several Servers at once.
	StepUpFleet bool `json:"stepUpFleet"`
	Version     int  `json:"version"`
}

// ApprovalPolicy is which requests wait for an approval, shared with
// CrowdSec (intrusion.ApprovalPolicy).
type ApprovalPolicy = intrusion.ApprovalPolicy

func defaultSettings() Settings {
	return Settings{EventDays: 30, CountDays: 90, SpikeMinimum: 20, SpikeFactor: 5, Protected: []string{}, StepUpFleet: true,
		Approval: ApprovalPolicy{Mode: "none", Groups: []string{}, ExpiresHours: 24}}
}

func (s *Settings) normalize() {
	d := defaultSettings()
	if s.EventDays == 0 {
		s.EventDays = d.EventDays
	}
	if s.CountDays == 0 {
		s.CountDays = d.CountDays
	}
	if s.SpikeMinimum == 0 {
		s.SpikeMinimum = d.SpikeMinimum
	}
	if s.SpikeFactor == 0 {
		s.SpikeFactor = d.SpikeFactor
	}
	if s.Protected == nil {
		s.Protected = []string{}
	}
	if s.Approval.Mode == "" {
		s.Approval.Mode = "none"
	}
	if s.Approval.Groups == nil {
		s.Approval.Groups = []string{}
	}
	if s.Approval.ExpiresHours == 0 {
		s.Approval.ExpiresHours = d.Approval.ExpiresHours
	}
}

func (s Settings) validate() error {
	switch {
	case s.EventDays < 7 || s.EventDays > 365:
		return errors.New("Ban history is kept 7–365 days")
	case s.CountDays < 7 || s.CountDays > 730:
		return errors.New("Ban counts are kept 7–730 days")
	case s.SpikeMinimum < 1 || s.SpikeMinimum > 100000:
		return errors.New("A ban spike needs at least 1 ban")
	case s.SpikeFactor < 1 || s.SpikeFactor > 1000:
		return errors.New("The spike factor is 1–1000")
	case s.Approval.Mode != "none" && s.Approval.Mode != "unban" && s.Approval.Mode != "all":
		return errors.New("Approvals are needed for none, unban or all requests")
	case s.Approval.ExpiresHours < 1 || s.Approval.ExpiresHours > 720 || len(s.Approval.Groups) > 20 || len(s.Approval.Workspace) > 64:
		return errors.New("Approvals wait 1–720 hours, with up to 20 groups")
	case len(s.Protected) > 500:
		return errors.New("Up to 500 protected addresses and ranges")
	}
	for _, p := range s.Protected {
		if _, err := parsePrefix(p); err != nil {
			return errors.New("Not an address or range: " + p)
		}
	}
	return nil
}

// parsePrefix reads an address or a range.
func parsePrefix(s string) (netip.Prefix, error) { return intrusion.ParsePrefix(s) }

// Settings reads the settings, with defaults for what was never saved.
func (m *Module) Settings(ctx context.Context) (Settings, error) {
	s := defaultSettings()
	var raw []byte
	var version int
	err := m.DB.QueryRow(ctx, `SELECT value,version FROM fail2ban_settings WHERE id`).Scan(&raw, &version)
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
	s.Version = version
	return s, nil
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.Settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the Fail2ban settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid settings")
		return
	}
	in.normalize()
	cleaned := []string{}
	for _, p := range in.Protected {
		if p = strings.TrimSpace(p); p != "" {
			cleaned = append(cleaned, p)
		}
	}
	in.Protected = cleaned
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Fail2ban settings")
		return
	}
	defer tx.Rollback(ctx)
	before, _ := m.Settings(ctx)
	if before.Version != in.Version {
		platform.Error(w, 409, "The Fail2ban settings changed since you opened them; reload and try again")
		return
	}
	version := in.Version + 1
	in.Version = 0
	raw, _ := json.Marshal(in)
	tag, err := tx.Exec(ctx, `INSERT INTO fail2ban_settings(id,value,version) VALUES(true,$1,$2)
 ON CONFLICT(id) DO UPDATE SET value=EXCLUDED.value,version=EXCLUDED.version WHERE fail2ban_settings.version=$3`, raw, version, version-1)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The Fail2ban settings changed since you opened them; reload and try again")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "fail2ban.settings", "fail2ban", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the Fail2ban settings")
		return
	}
	in.Version = version
	platform.JSON(w, 200, in)
}

// NeverBan is the Never Ban list, which CrowdSec shares, and the version of
// the settings that hold it.
func (m *Module) NeverBan(ctx context.Context) ([]string, int) {
	s, err := m.Settings(ctx)
	if err != nil {
		return []string{}, 0
	}
	return s.Protected, s.Version
}

// SaveNeverBan replaces the Never Ban list from the Intrusion Protection
// page, keeping the other settings; version must be the settings' current
// one. Audited as a settings change.
func (m *Module) SaveNeverBan(ctx context.Context, r *http.Request, list []string, version int) (int, error) {
	s, err := m.Settings(ctx)
	if err != nil {
		return 0, err
	}
	if s.Version != version {
		return 0, ErrStale
	}
	before := s
	cleaned := []string{}
	for _, p := range list {
		if p = strings.TrimSpace(p); p != "" {
			cleaned = append(cleaned, p)
		}
	}
	s.Protected = cleaned
	if err := s.validate(); err != nil {
		return 0, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	next := version + 1
	s.Version = 0
	raw, _ := json.Marshal(s)
	tag, err := tx.Exec(ctx, `INSERT INTO fail2ban_settings(id,value,version) VALUES(true,$1,$2)
 ON CONFLICT(id) DO UPDATE SET value=EXCLUDED.value,version=EXCLUDED.version WHERE fail2ban_settings.version=$3`, raw, next, version)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, ErrStale
	}
	if err = platform.AuditTx(ctx, tx, r, "intrusion.never_ban", "fail2ban", "success", map[string]any{"protected": before.Protected}, map[string]any{"protected": cleaned}); err != nil {
		return 0, err
	}
	if err = live.Publish(ctx, tx, "/fail2ban/settings"); err != nil {
		return 0, err
	}
	return next, tx.Commit(ctx)
}

// ErrStale is a settings change made on an older version.
var ErrStale = intrusion.ErrStale
