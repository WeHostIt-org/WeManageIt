// Package secrets is Secrets Management: one inventory of every secret
// WeManageIt keeps, what uses each one, findings about them, revealing
// with a reason, and rotation (docs/SECRETS.md).
//
// It stores no secret of its own: values stay where they are: Shared
// Configuration (stack_values), Credentials, a backend, or the module that
// owns them. Values never reach lists, logs, the audit trail, alerts or errors; an equality check uses a
// keyed fingerprint that the API never returns.
package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// schema is phase SM1: the inventory (metadata only), usages, fingerprints
// and the requests to reveal or delete one. A secret is known by its source and its ref there,
// so later sources (SM4 backends, SM6 files) need no new table.
const schema = `
CREATE TABLE secret_inventory(
 id uuid PRIMARY KEY, source text NOT NULL, ref text NOT NULL, name text NOT NULL, workspace_id text NOT NULL DEFAULT '',
 backend text NOT NULL DEFAULT 'core', detail text NOT NULL DEFAULT '', reference boolean NOT NULL DEFAULT false,
 owner text NOT NULL DEFAULT '', purpose text NOT NULL DEFAULT '',
 sensitivity text NOT NULL DEFAULT 'normal' CHECK(sensitivity IN ('low','normal','high','critical')),
 expires_on timestamptz, created_at timestamptz, changed_at timestamptz, last_used_at timestamptz, source_expires_at timestamptz,
 change_mark text NOT NULL DEFAULT '', first_seen timestamptz NOT NULL DEFAULT now(), seen_at timestamptz NOT NULL DEFAULT now(), gone_at timestamptz,
 version integer NOT NULL DEFAULT 1, updated_at timestamptz, updated_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX secret_inventory_ref ON secret_inventory(source,ref);
CREATE TABLE secret_usages(
 secret_id uuid NOT NULL REFERENCES secret_inventory(id) ON DELETE CASCADE, kind text NOT NULL, ref text NOT NULL,
 name text NOT NULL, server_id text NOT NULL DEFAULT '', detail text NOT NULL DEFAULT '', seen_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(secret_id,kind,ref));
CREATE INDEX secret_usages_server ON secret_usages(server_id) WHERE server_id<>'';
CREATE TABLE secret_fingerprints(
 secret_id uuid NOT NULL REFERENCES secret_inventory(id) ON DELETE CASCADE, field text NOT NULL, fingerprint text NOT NULL,
 weak text NOT NULL DEFAULT '', PRIMARY KEY(secret_id,field));
CREATE INDEX secret_fingerprints_value ON secret_fingerprints(fingerprint);
CREATE TABLE secret_requests(
 id uuid PRIMARY KEY, secret_id uuid NOT NULL REFERENCES secret_inventory(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('reveal','delete')), user_id text NOT NULL, username text NOT NULL, reason text NOT NULL,
 state text NOT NULL CHECK(state IN ('waiting','approved','done','rejected','expired')),
 approver text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), open_until timestamptz, done_at timestamptz);
CREATE INDEX secret_requests_secret ON secret_requests(secret_id,created_at DESC);
INSERT INTO module_migrations VALUES('secrets',1);`

var migrations = []string{schema, rotationSchema}

// Container is a container that names Shared Configuration values in its
// bindings label, as its Server last reported it.
type Container struct {
	Name     string
	Bindings map[string]string
}

// CredentialValue is one sealed field of a Credential, opened for a
// fingerprint only.
type CredentialValue struct{ ID, Field, Value string }

// Module is Secrets Management.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// StepUp requires a recent sign-in in a browser session, and answers
	// the request when there is none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Limited counts attempts per key (ten a minute).
	Limited func(key string) bool
	// Containers lists a Server's containers with shared bindings; tenant
	// workloads' labels are never trusted.
	Containers func(ctx context.Context, environmentID string) ([]Container, error)
	// Credentials opens every Credential's sealed fields one by one.
	Credentials func(ctx context.Context, visit func(CredentialValue)) error
	// Raise and Resolve are the alerts module's.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// ApprovalOpen is the approvals module's.
	ApprovalOpen func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	// Jobs runs rotations as executions.
	Jobs *jobs.Module
	// Redeploy deploys a consumer again with the value now in Shared
	// Configuration and waits until it is healthy. It answers false when the
	// consumer is not running.
	Redeploy func(ctx context.Context, u Usage, out io.Writer) (bool, error)
	// Connect opens a Credential of the default workspace as a connection
	// string, as whoever started the execution job.
	Connect func(ctx context.Context, job, credential, dialect string) (string, error)
	// Frozen refuses a rotation the Change Calendar does not allow now.
	Frozen func(ctx context.Context, c Change) error
	// Now is replaced in tests.
	Now func() time.Time

	rotators []Rotator
	scanning sync.Mutex
	usedMu   sync.Mutex
	used     map[string]time.Time
}

// New creates the module's tables on first start.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secrets.schema'))`); err != nil {
		return nil, err
	}
	for v, ddl := range migrations {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='secrets' AND version=$1)`, v+1).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			if _, err = tx.Exec(ctx, ddl); err != nil {
				return nil, err
			}
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, used: map[string]time.Time{}, rotators: rotators()}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// TrackUse records that Shared Configuration values were resolved, at most
// once in five minutes per name on each Core. It never blocks or fails the
// deploy that read them.
func (m *Module) TrackUse(db *pgxpool.Pool, names []string) {
	if db != m.DB {
		return
	}
	now, due := m.now(), []string{}
	m.usedMu.Lock()
	for _, n := range names {
		if now.Sub(m.used[n]) >= 5*time.Minute {
			m.used[n] = now
			due = append(due, n)
		}
	}
	m.usedMu.Unlock()
	if len(due) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(ctx, `UPDATE secret_inventory SET last_used_at=GREATEST(last_used_at,$2) WHERE source='shared' AND ref=ANY($1)`, due, now)
	}()
}

// Watch makes this module hear every resolved Shared Configuration value.
func (m *Module) Watch() { sharedvalues.OnUse(m.TrackUse) }

// Settings are Secrets Management's choices, kept in the settings table.
type Settings struct {
	// ScanMinutes is how often the inventory is rebuilt (5-1440).
	ScanMinutes int `json:"scanMinutes"`
	// UnusedDays, StaleDays and ExpiringDays are when a secret counts as
	// unused, not rotated and expiring soon.
	UnusedDays   int `json:"unusedDays"`
	StaleDays    int `json:"staleDays"`
	ExpiringDays int `json:"expiringDays"`
	// MaxConsumers is how many consumers one secret may have before it is
	// reported as shared too widely.
	MaxConsumers int `json:"maxConsumers"`
	// Alerts raises secret_expiring, secret_stale and secret_unused.
	Alerts bool `json:"alerts"`
	// SecondApprover makes every reveal wait for another administrator.
	SecondApprover bool `json:"secondApprover"`
	// ApproveRotations makes every rotation someone starts wait for another
	// administrator.
	ApproveRotations bool `json:"approveRotations"`
	// RevealMinutes is how long an approved reveal may be opened, once.
	RevealMinutes int `json:"revealMinutes"`
	// HideSeconds is when a revealed value is hidden again on the page.
	HideSeconds int `json:"hideSeconds"`
	Version     int `json:"version"`
}

const settingsKey = "secrets"

func defaultSettings() Settings {
	return Settings{ScanMinutes: 15, UnusedDays: 90, StaleDays: 180, ExpiringDays: 30, MaxConsumers: 10, Alerts: true, RevealMinutes: 15, HideSeconds: 30}
}

func (s Settings) validate() error {
	in := func(v, lo, hi int) bool { return v >= lo && v <= hi }
	switch {
	case !in(s.ScanMinutes, 5, 1440):
		return errors.New("Scan every 5 to 1,440 minutes")
	case !in(s.UnusedDays, 1, 3650), !in(s.StaleDays, 1, 3650), !in(s.ExpiringDays, 1, 365):
		return errors.New("Unused and not rotated are 1 to 3,650 days, expiring soon is 1 to 365 days")
	case !in(s.MaxConsumers, 1, 1000):
		return errors.New("Shared too widely starts at 1 to 1,000 consumers")
	case !in(s.RevealMinutes, 1, 60):
		return errors.New("An approved reveal stays open for 1 to 60 minutes")
	case !in(s.HideSeconds, 5, 300):
		return errors.New("A revealed value is hidden after 5 to 300 seconds")
	}
	return nil
}

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (m *Module) settings(ctx context.Context, q querier) (Settings, error) {
	s := defaultSettings()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, settingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	return s, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	in := defaultSettings()
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	before, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not save the secrets settings")
		return
	}
	// Taking a second approver away weakens every later reveal or rotation,
	// so it needs the same proof of identity as a reveal.
	if m.weakens(before, in) && !m.stepUp(w, r) {
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secrets.settings'))`); err != nil {
			return err
		}
		if before, err = m.settings(ctx, tx); err != nil {
			return err
		}
		if before.Version != in.Version {
			return errConflict
		}
		in.Version++
		raw, _ := json.Marshal(in)
		if _, err := tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, settingsKey, raw); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.settings", settingsKey, "success", before, in)
	})
	if errors.Is(err, errConflict) {
		platform.Error(w, 409, "The secrets settings changed since you opened them; reload and try again")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the secrets settings")
		return
	}
	platform.JSON(w, 200, in)
}

func (m *Module) weakens(before, after Settings) bool {
	return before.SecondApprover && !after.SecondApprover || before.ApproveRotations && !after.ApproveRotations
}

var errConflict = errors.New("conflict")

// ownAdmin requires an administrator in their own right: a right or
// permission that raises someone for one request is not enough to see or
// replace a secret.
func ownAdmin(w http.ResponseWriter, r *http.Request) bool {
	if d, ok := platform.DelegationFrom(r.Context()); ok && d.Role != "admin" {
		platform.Error(w, 403, "This needs an administrator")
		return false
	}
	if _, ai := platform.AIPrincipalFrom(r.Context()); ai {
		platform.Error(w, 403, "AI clients may read secret metadata only")
		return false
	}
	return platform.RequireRole(w, r, "admin")
}

func (m *Module) stepUp(w http.ResponseWriter, r *http.Request) bool {
	if m.StepUp == nil {
		platform.Error(w, 503, "Sign-in confirmation is unavailable")
		return false
	}
	return m.StepUp(w, r)
}

// Run keeps the inventory and the alerts current on the leading Core.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTimer(20 * time.Second)
	defer t.Stop()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		t.Reset(time.Minute)
		if err := m.Tick(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Secrets: rotations could not be checked", "error", err)
		}
		s, err := m.settings(ctx, m.DB)
		if err != nil || m.now().Sub(last) < time.Duration(s.ScanMinutes)*time.Minute {
			continue
		}
		last = m.now()
		if err := m.Scan(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Secrets: the inventory scan did not finish", "error", err)
			continue
		}
		if err := m.CheckAlerts(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Secrets: alerts could not be checked", "error", err)
		}
	}
}
