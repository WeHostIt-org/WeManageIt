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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/keyring"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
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

var migrations = []string{schema, rotationSchema, settingsSchema, accessSchema, storeSchema, adminSchema, exposureSchema, filesSchema, disclosureSchema, rekeySchema, approverSchema, targetsSchema, boundSchema, mentionsSchema, fieldSchema, stackFilesSchema, handoverSchema, stackConsumerSchema, revokedSchema, commitsSchema, loggedSchema, keptSchema,
	KeptBackfill + "\nINSERT INTO module_migrations VALUES('secrets',23);"}

// Container is a container that gets Shared Configuration values, as Core
// recorded it, or as its label says.
type Container struct {
	Name     string
	Bindings map[string]string
	// Unconfirmed: only its label says so (containers.Bound).
	Unconfirmed bool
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
	// LockRepository holds the scan of a repository to one Core
	// (platform.LockConn when nil).
	LockRepository func(ctx context.Context, key string) (*pgx.Conn, error)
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
	// Remind delivers an alert that is open already once more.
	Remind func(ctx context.Context, e alerts.Event) error
	// ApprovalOpen is the approvals module's.
	ApprovalOpen func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	// ApprovalRehearse does the same work and leaves nothing behind.
	ApprovalRehearse func(ctx context.Context, q approvals.Request) error
	// Jobs runs rotations as executions.
	Jobs *jobs.Module
	// Redeploy deploys a consumer again with the value now in Shared
	// Configuration and waits until it is healthy. It answers false when the
	// consumer is not running.
	Redeploy func(ctx context.Context, u Usage, out io.Writer) (bool, error)
	// MayDeploy checks that a consumer that holds a copy may be given the
	// new value (stacks.Module.Agreed).
	MayDeploy func(ctx context.Context, u Usage) error
	// Connect opens a Credential of the default workspace as a connection
	// string, as whoever started the execution job.
	Connect func(ctx context.Context, job, credential, dialect string) (string, error)
	// SignIn opens an HTTP API Credential of the default workspace the same
	// way: its address and its Authorization header.
	SignIn func(ctx context.Context, job, credential string) (base, authorization string, err error)
	// Fields reads and replaces what Credentials keep.
	Fields CredentialFields
	// Frozen refuses a rotation the Change Calendar does not allow now. An
	// allowed one is written to its ledger by record, once it is queued.
	Frozen func(ctx context.Context, tx pgx.Tx, c Change) (record func(job string) error, err error)
	// PluginRotators lists the ways to rotate that plugins add, and
	// RunRotator runs one of their handlers, which reaches only hosts.
	PluginRotators func(ctx context.Context) ([]PluginRotator, error)
	RunRotator     func(ctx context.Context, p PluginRotator, handler string, args map[string]any, hosts, secrets []string) (json.RawMessage, error)
	// Texts visits what the search may read on Servers and in Git, and
	// answers with the Servers and repositories it could not read.
	Texts func(ctx context.Context, visit func(Text)) (skipped []string)
	// Commits reads the commits of Git repositories.
	Commits CommitSource
	// Deliver sends config files into a Server's memory, or asks what is
	// there. Reload tells a container about changed ones.
	Deliver func(ctx context.Context, server, action string, in agentprotocol.SecretFiles) (agentprotocol.SecretFilesState, error)
	Reload  func(ctx context.Context, server string, x FileReload) error
	// Keyring replaces the master key.
	Keyring *keyring.Module
	// Now is replaced in tests.
	Now func() time.Time

	rotators []Rotator
	scanning sync.Mutex
	// searching: a search for exposed values runs.
	searching sync.Mutex
	// committing: a scan of commits runs. commitWake starts one.
	committing sync.Mutex
	commitWake chan struct{}
	// known are the values a text is checked against; knowing: they are
	// being read.
	known   atomic.Pointer[knownSet]
	knowing sync.Mutex
	// filesWake starts a round of deliveries; delivering holds them to one.
	filesWake  chan struct{}
	delivering sync.Mutex
	usedMu     sync.Mutex
	used       map[string]time.Time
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
	return &Module{DB: db, Vault: vault, used: map[string]time.Time{}, rotators: rotators(), filesWake: make(chan struct{}, 1), commitWake: make(chan struct{}, 1)}, nil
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

// Watch makes this module hear every resolved Shared Configuration value,
// and decide who was granted one.
func (m *Module) Watch() {
	sharedvalues.OnUse(m.TrackUse)
	sharedvalues.SetGrants(m.notGranted)
	sharedvalues.SetDisclosed(m.disclosedAt)
	sharedvalues.SetHandover(m.handover)
	sharedvalues.SetRuns(m.beginRun, m.runConsumer, m.guardedRun)
}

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
	// administrator. SecondApprover does so too.
	ApproveRotations bool `json:"approveRotations"`
	// ProductionApprover does what SecondApprover does for secrets marked
	// as production only.
	ProductionApprover bool `json:"productionApprover"`
	// BreakGlass lets an administrator reveal at once in an emergency what
	// needs a second one, with an alert.
	BreakGlass bool `json:"breakGlass"`
	// GrantedReveals lets people with the reveal right ask for a value. An
	// administrator approves each time.
	GrantedReveals bool `json:"grantedReveals"`
	// BindNeedsGrant: somebody who is no administrator binds a secret to a
	// Stack or container only with a grant.
	BindNeedsGrant bool `json:"bindNeedsGrant"`
	// HostGroupTags is what a server tag begins with to be a host group;
	// empty, every tag is one.
	HostGroupTags string `json:"hostGroupTags"`
	// BackendApprover: creating a secret in a backend, or giving one there a
	// new value, waits for another administrator.
	BackendApprover bool `json:"backendApprover"`
	// NotifyOwner tells a secret's owner that somebody revealed it.
	NotifyOwner bool `json:"notifyOwner"`
	// AccessHours is the longest a person may ask for access.
	AccessHours int `json:"accessHours"`
	// RevealMinutes is how long an approved reveal may be opened, once.
	RevealMinutes int `json:"revealMinutes"`
	// HideSeconds is when a revealed value is hidden again on the page.
	HideSeconds int `json:"hideSeconds"`
	// StuckDays is how long a stuck rotation keeps its two values.
	StuckDays int `json:"stuckDays"`
	// HealthMinutes is how often secrets backends are checked, and
	// TokenDays how many days before its end Core's token there is
	// reported.
	HealthMinutes int `json:"healthMinutes"`
	TokenDays     int `json:"tokenDays"`
	// SearchHours is how often Core looks for the inventory's values outside
	// the place they are kept in; 0 is never.
	SearchHours int `json:"searchHours"`
	// LogSeenDays is how long a value seen in Observe's logs stays listed.
	LogSeenDays int `json:"logSeenDays"`
	// CommitScan reads each new commit of the Git repositories and looks for
	// values that look like secrets; off until somebody turns it on.
	// CommitMinutes is how often Core asks a repository that sends no
	// webhook, CommitLimit how many commits it reads at a time.
	CommitScan    bool `json:"commitScan"`
	CommitMinutes int  `json:"commitMinutes"`
	CommitLimit   int  `json:"commitLimit"`
	// CommitEntropy also reports random-looking strings of no known kind.
	CommitEntropy bool `json:"commitEntropy"`
	// CommitExclude are paths that are not read, one a line.
	CommitExclude string `json:"commitExclude"`
	// FilesApprover: releasing config files to a production assignment needs
	// a second administrator.
	FilesApprover bool `json:"filesApprover"`
	// FilesMinutes is how often Servers' config files are checked.
	// FilesKeepHours is after how long without Core an agent removes them; 0
	// is never.
	FilesMinutes   int `json:"filesMinutes"`
	FilesKeepHours int `json:"filesKeepHours"`
	// FilesDropOnStop: an agent that is stopped removes them, and gets them
	// again when it has started.
	FilesDropOnStop bool `json:"filesDropOnStop"`
	// FilesDropSensitive: it removes at least the files that are marked
	// sensitive or hold a secret.
	FilesDropSensitive bool `json:"filesDropSensitive"`
	// AIFiles lets AI clients of administrators read the text and the
	// values of config files. Without it they see names only.
	AIFiles bool `json:"aiFiles"`
	// LeaseHours is the longest a lent database account is renewed for.
	LeaseHours int `json:"leaseHours"`
	Version    int `json:"version"`
}

// needsSecond says whether another administrator has to agree before
// anybody or anything outside Core may have the value.
func (s Settings) needsSecond(x Secret) bool {
	return s.SecondApprover || s.ProductionApprover && x.Production
}

// rotationsWait says whether a rotation someone starts needs another
// administrator. It does whenever a reveal does: a rotation signs in with
// the value where its policy says, so it can act as a reveal.
func (s Settings) rotationsWait(x Secret) bool { return s.ApproveRotations || s.needsSecond(x) }

const settingsKey = "secrets"

func defaultSettings() Settings {
	return Settings{ScanMinutes: 15, UnusedDays: 90, StaleDays: 180, ExpiringDays: 30, MaxConsumers: 10, Alerts: true, BindNeedsGrant: true, NotifyOwner: true, AccessHours: 720, RevealMinutes: 15, HideSeconds: 30, StuckDays: 14, HealthMinutes: 5, TokenDays: 7, LeaseHours: 24, SearchHours: 24, LogSeenDays: 30, CommitMinutes: 15, CommitLimit: 200, CommitEntropy: true, FilesApprover: true, FilesMinutes: 5, FilesKeepHours: 24, FilesDropSensitive: true}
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
	case !in(s.AccessHours, 1, 8760):
		return errors.New("People may ask for access for at most 1 to 8,760 hours")
	case len(s.HostGroupTags) > 40 || strings.ContainsAny(s.HostGroupTags, " ,\n\t"):
		return errors.New("What a host group's tag begins with has at most 40 characters, without spaces or commas")
	case !in(s.SearchHours, 0, 720):
		return errors.New("Look for exposed values every 1 to 720 hours, or 0 for never")
	case !in(s.LogSeenDays, 1, 365):
		return errors.New("List values seen in logs for 1 to 365 days")
	case !in(s.CommitMinutes, 1, 1440):
		return errors.New("Ask repositories for new commits every 1 to 1,440 minutes")
	case !in(s.CommitLimit, 1, 1000):
		return errors.New("Read 1 to 1,000 commits at a time")
	case !in(s.FilesMinutes, 1, 1440):
		return errors.New("Check config files every 1 to 1,440 minutes")
	case !in(s.FilesKeepHours, 0, 8760):
		return errors.New("Servers keep config files without Core for 1 to 8,760 hours, or 0 for always")
	case !in(s.StuckDays, 1, 90):
		return errors.New("A stuck rotation keeps its values for 1 to 90 days")
	case !in(s.LeaseHours, 1, 720):
		return errors.New("A lent database account lasts at most 1 to 720 hours")
	case !in(s.HealthMinutes, 1, 1440), !in(s.TokenDays, 1, 90):
		return errors.New("Backends are checked every 1 to 1,440 minutes, and a token's end is reported 1 to 90 days before")
	}
	_, err := commitGlobs(s.CommitExclude)
	return err
}

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (m *Module) settings(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}) (Settings, error) {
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

// HealthSettings are the settings the backends' checks follow.
func (m *Module) HealthSettings(ctx context.Context) (minutes, tokenDays, leaseHours int) {
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		s = defaultSettings()
	}
	return s.HealthMinutes, s.TokenDays, s.LeaseHours
}

var errConflict = errors.New("conflict")

// ownAdmin requires an administrator in their own right: a right or
// permission that raises someone for one request is not enough to see or
// replace a secret.
func ownAdmin(w http.ResponseWriter, r *http.Request) bool {
	if refusal := notOwn(r.Context()); refusal != "" {
		platform.Error(w, 403, refusal)
		return false
	}
	return platform.RequireRole(w, r, "admin")
}

// reader requires somebody with the administrator's role in the platform's
// own tenant, for what names secrets and never shows one.
func reader(w http.ResponseWriter, r *http.Request) bool {
	if tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, 403, "This belongs to the platform")
		return false
	}
	return platform.RequireRole(w, r, "admin")
}

// notOwn says why a request is not an administrator's own: an AI client's,
// or one whose role was raised or lowered to something else.
func notOwn(ctx context.Context) string {
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		return "AI clients may read secret metadata only"
	}
	// A tenant's administrator is one in their tenant only.
	if tenant.Of(ctx) != tenant.Platform {
		return "This belongs to the platform"
	}
	if d, ok := platform.DelegationFrom(ctx); ok && d.Role != "admin" || platform.RaisedWithoutGrant(ctx) {
		return "This needs an administrator"
	}
	return ""
}

func (m *Module) stepUp(w http.ResponseWriter, r *http.Request) bool {
	if m.StepUp == nil {
		platform.Error(w, 503, "Sign-in confirmation is unavailable")
		return false
	}
	return m.StepUp(w, r)
}

// runCommits scans commits every minute that a repository is due, and at
// once after a push that this Core heard of.
func (m *Module) runCommits(ctx context.Context) {
	t := time.NewTimer(40 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.commitWake:
		}
		if err := m.ScanCommits(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Secrets: the commit scan did not finish", "error", err)
		}
		t.Reset(time.Minute)
	}
}

// Run keeps the inventory and the alerts current on the leading Core.
func (m *Module) Run(ctx context.Context) {
	go m.runFiles(ctx)
	go m.runCommits(ctx)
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
		if err == nil && s.SearchHours > 0 {
			if x, err := m.exposures(ctx); err == nil && !x.Searching && (x.SearchedAt == nil || m.now().Sub(*x.SearchedAt) > time.Duration(s.SearchHours)*time.Hour) {
				go func() {
					if err := m.Search(ctx); err != nil && ctx.Err() == nil {
						slog.Warn("Secrets: the search for exposed values did not finish", "error", err)
					}
				}()
			}
		}
		if err != nil || m.now().Sub(last) < time.Duration(s.ScanMinutes)*time.Minute {
			continue
		}
		last = m.now()
		if err := m.DropLogged(ctx, s.LogSeenDays); err != nil && ctx.Err() == nil {
			slog.Warn("Secrets: old exposures in logs were not removed", "error", err)
		}
		if err := m.Scan(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Secrets: the inventory scan did not finish", "error", err)
			continue
		}
		if err := m.CheckAlerts(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Secrets: alerts could not be checked", "error", err)
		}
	}
}
