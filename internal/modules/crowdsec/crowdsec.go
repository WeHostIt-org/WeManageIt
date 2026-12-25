// Package crowdsec shows CrowdSec across the fleet beside Fail2ban: each
// agent-managed Server's decisions, alerts, bouncers, machines, hub and
// allowlists (read with fixed cscli commands through its agent), and the
// decisions and alerts of central Local APIs (CrowdSec connections, read
// over HTTP through the outbound guard). It bans and unbans addresses as
// audited requests behind Approvals when the policy asks, makes reviewed
// changes (allowlists, hub updates, removing bouncers and machines),
// raises crowdsec_* alerts, writes wmi_crowdsec_* metrics, contributes
// bouncers and machines to the inventory and serves the Intrusion
// Protection overview of what Fail2ban and CrowdSec block. Hub and
// configuration management (manage.go, backups.go) changes the hub and
// WeManageIt's own acquisition files and restores backups, only as
// reviewed plans bound to CrowdSec's state, tested by CrowdSec before any
// reload and rolled back when it fails; it never edits other files freely.
package crowdsec

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
	"wemanageit/internal/sharedvalues"
)

// Sources are written as source keys: env:<environment id> for a Server
// read through its agent, lapi:<connection id> for a Local API.
const schema = `
CREATE TABLE crowdsec_servers(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL, version text NOT NULL DEFAULT '', mode text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 lapi boolean NOT NULL DEFAULT false, truncated boolean NOT NULL DEFAULT false, checked_at timestamptz NOT NULL, ok_at timestamptz);
CREATE TABLE crowdsec_lapis(
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, url text NOT NULL, auth text NOT NULL CHECK(auth IN ('bouncer','machine')),
 machine_id text NOT NULL DEFAULT '', secret text NOT NULL, relay_environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 state text NOT NULL DEFAULT 'unknown', version text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', checked_at timestamptz, ok_at timestamptz,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE crowdsec_decisions(
 source text NOT NULL, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, lapi_id uuid REFERENCES crowdsec_lapis(id) ON DELETE CASCADE,
 decision_id bigint NOT NULL, origin text NOT NULL DEFAULT '', type text NOT NULL DEFAULT '', scope text NOT NULL DEFAULT '', value text NOT NULL,
 scenario text NOT NULL DEFAULT '', until timestamptz, simulated boolean NOT NULL DEFAULT false, country text NOT NULL DEFAULT '', as_name text NOT NULL DEFAULT '',
 first_seen timestamptz NOT NULL, PRIMARY KEY(source, decision_id));
CREATE INDEX crowdsec_decisions_value ON crowdsec_decisions(value);
CREATE TABLE crowdsec_alerts(
 source text NOT NULL, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, lapi_id uuid REFERENCES crowdsec_lapis(id) ON DELETE CASCADE,
 alert_id bigint NOT NULL, scenario text NOT NULL DEFAULT '', source_scope text NOT NULL DEFAULT '', source_value text NOT NULL DEFAULT '',
 country text NOT NULL DEFAULT '', as_name text NOT NULL DEFAULT '', as_number text NOT NULL DEFAULT '', events_count integer NOT NULL DEFAULT 0,
 decisions integer NOT NULL DEFAULT 0, machine_id text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, truncated boolean NOT NULL DEFAULT false,
 PRIMARY KEY(source, alert_id));
CREATE INDEX crowdsec_alerts_created ON crowdsec_alerts(created_at DESC);
CREATE TABLE crowdsec_bouncers(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, name text NOT NULL, ip_address text NOT NULL DEFAULT '',
 type text NOT NULL DEFAULT '', version text NOT NULL DEFAULT '', auth_type text NOT NULL DEFAULT '', valid boolean NOT NULL DEFAULT true,
 last_pull timestamptz, PRIMARY KEY(environment_id, name));
CREATE TABLE crowdsec_machines(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, machine_id text NOT NULL, ip_address text NOT NULL DEFAULT '',
 version text NOT NULL DEFAULT '', auth_type text NOT NULL DEFAULT '', validated boolean NOT NULL DEFAULT false, last_heartbeat timestamptz,
 PRIMARY KEY(environment_id, machine_id));
CREATE TABLE crowdsec_hub(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, kind text NOT NULL, name text NOT NULL,
 status text NOT NULL DEFAULT '', local_version text NOT NULL DEFAULT '', latest_version text NOT NULL DEFAULT '',
 update_available boolean NOT NULL DEFAULT false, tainted boolean NOT NULL DEFAULT false, PRIMARY KEY(environment_id, kind, name));
CREATE TABLE crowdsec_allowlists(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, name text NOT NULL, description text NOT NULL DEFAULT '',
 items jsonb NOT NULL DEFAULT '[]', PRIMARY KEY(environment_id, name));
CREATE TABLE crowdsec_counts(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, reason text NOT NULL, origin text NOT NULL, action text NOT NULL,
 count integer NOT NULL, PRIMARY KEY(environment_id, reason, origin, action));
CREATE TABLE crowdsec_events(
 id bigserial PRIMARY KEY, source text NOT NULL, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 lapi_id uuid REFERENCES crowdsec_lapis(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('decision','ended','ban','unban')), value text NOT NULL, scope text NOT NULL DEFAULT '',
 type text NOT NULL DEFAULT '', origin text NOT NULL DEFAULT '', scenario text NOT NULL DEFAULT '', actor text NOT NULL DEFAULT '',
 truncated boolean NOT NULL DEFAULT false, at timestamptz NOT NULL DEFAULT now());
CREATE INDEX crowdsec_events_source_at ON crowdsec_events(source, at DESC);
CREATE INDEX crowdsec_events_at ON crowdsec_events(at);
CREATE TABLE crowdsec_buckets(
 source text NOT NULL, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, lapi_id uuid REFERENCES crowdsec_lapis(id) ON DELETE CASCADE,
 bucket timestamptz NOT NULL, decisions integer NOT NULL, PRIMARY KEY(source, bucket));
CREATE INDEX crowdsec_buckets_bucket ON crowdsec_buckets(bucket);
CREATE TABLE crowdsec_requests(
 id uuid PRIMARY KEY, op text NOT NULL, scope text NOT NULL DEFAULT '', value text NOT NULL DEFAULT '', params jsonb NOT NULL DEFAULT '{}',
 targets jsonb NOT NULL, state text NOT NULL CHECK(state IN ('approval','queued','running','done','partial','failed','rejected')),
 approval_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', truncated boolean NOT NULL DEFAULT false,
 requested_by text NOT NULL DEFAULT '', requested_by_name text NOT NULL DEFAULT '', requested_by_role text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz, finished_at timestamptz);
CREATE INDEX crowdsec_requests_created ON crowdsec_requests(created_at DESC);
CREATE TABLE crowdsec_settings(id boolean PRIMARY KEY DEFAULT true CHECK(id), value jsonb NOT NULL, version integer NOT NULL DEFAULT 1);
INSERT INTO module_migrations VALUES('crowdsec',1);`

// Intervals.
const (
	// absentEvery is how often a Server where CrowdSec was not found is
	// asked; Settings.PollMinutes how often the others are.
	absentEvery = time.Hour
	// bucket is the width of a count of new decisions; spikes look at the
	// last spikeBuckets of them.
	bucket       = 5 * time.Minute
	spikeBuckets = 3
	// parallel is how many Servers are asked at once.
	parallel = 8
)

// ApprovalKind is the kind of approvals CrowdSec requests wait for.
const ApprovalKind = "crowdsec"

// Right is the right that bans and unbans addresses; administrators hold
// it, operators need it given (docs/PERMISSIONS.md).
const Right = "intrusion.block"

// Module is the CrowdSec module.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Status and Act reach a Server's agent; Relay makes an HTTP request
	// from an agent's Server (for a Local API on a private network).
	Status func(ctx context.Context, agent string) (agentprotocol.CrowdSecStatus, error)
	Act    func(ctx context.Context, agent string, in agentprotocol.CrowdSecAction) (agentprotocol.CrowdSecActionResult, error)
	Relay  func(ctx context.Context, agent, method, target string, header http.Header, body []byte) (*http.Response, error)
	// Config, Apply and Backup reach a Server's agent for hub and
	// configuration management (CS4).
	Config func(ctx context.Context, agent string, in agentprotocol.CrowdSecConfigRequest) (agentprotocol.CrowdSecConfig, error)
	Apply  func(ctx context.Context, agent string, in agentprotocol.CrowdSecApply) (agentprotocol.CrowdSecApplyResult, error)
	Backup func(ctx context.Context, agent string, in agentprotocol.CrowdSecBackupRequest) (agentprotocol.CrowdSecBackup, error)
	// Client, when set, replaces the guarded HTTP client (tests).
	Client func(allowPrivate bool) *http.Client
	// Launch, when set, replaces running queued requests in the background
	// (tests run them themselves).
	Launch func(id string)
	// OpenApproval opens an approval for a request the policy holds.
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	// Raise and Resolve reach the alerts module.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// CanRead and CanExecute check a person's access to a Server; HasRight
	// whether they hold a right.
	CanRead    func(ctx context.Context, userID, kind, id string) bool
	CanExecute func(ctx context.Context, userID, kind, id string) bool
	HasRight   func(ctx context.Context, userID, right string) bool
	// StepUp asks for a recent sign-in, answering the request when there
	// is none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// ActiveUser is a person as they are now (false when not active), for
	// checking who approved a Flow's ban.
	ActiveUser func(ctx context.Context, userID string) (platform.User, bool)
	// PublicURL is WeManageIt's own address, which is never banned.
	PublicURL func(ctx context.Context) string
	// NeverBan reads the Never Ban list shared with Fail2ban and the
	// version of the settings that hold it; SaveNeverBan changes it,
	// audited, when that version is still current.
	NeverBan     func(ctx context.Context) ([]string, int)
	SaveNeverBan func(ctx context.Context, r *http.Request, list []string, version int) (int, error)
	// ChangeGate asks the Change Calendar whether a change to Servers may
	// happen now; nil allows it (editions without the calendar).
	ChangeGate func(ctx context.Context, u platform.User, kind, label string, servers []string) error
	// ExternalRepositories lists the S3 Backup Repositories and
	// ExternalClient connects to one (with its prefix), for copies of
	// backups; nil in editions without Backup Repositories.
	ExternalRepositories func(ctx context.Context) ([]ExternalRepository, error)
	ExternalClient       func(ctx context.Context, id string) (*s3.Client, string, error)
	// Plugins lists installed plugins whose name says CrowdSec.
	Plugins func(ctx context.Context) []string
	// Fail2ban says whether the Intrusion Protection overview includes
	// Fail2ban (editions that run it); HostManagement whether a Server
	// needs host management on to be read (editions that run hosts).
	Fail2ban       bool
	HostManagement bool
	// Now is replaced in tests.
	Now func() time.Time

	refreshing sync.Map
	lapiLocks  sync.Map
	tokens     sync.Map
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.crowdsec.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='crowdsec' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='crowdsec' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaManage); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='crowdsec' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaExternal); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='crowdsec' AND version=4)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaCopies); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, HostManagement: true}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/environments/{id}/crowdsec", m.server)
	mux.HandleFunc("GET /api/environments/{id}/crowdsec/events", m.events)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/refresh", m.refresh)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/ban", m.serverAction("ban"))
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/unban", m.serverAction("unban"))
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/changes", m.serverChange)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/bouncers", m.addBouncer)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/machines", m.addMachine)
	mux.HandleFunc("GET /api/environments/{id}/crowdsec/config", m.config)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/plans", m.createPlan)
	mux.HandleFunc("GET /api/environments/{id}/crowdsec/plans/{plan}", m.getPlan)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/plans/{plan}/apply", m.applyPlan)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/plans/{plan}/cancel", m.cancelPlan)
	mux.HandleFunc("PUT /api/environments/{id}/crowdsec/hub/holds", m.holdItem)
	mux.HandleFunc("GET /api/environments/{id}/crowdsec/registrations", m.registrations)
	mux.HandleFunc("GET /api/environments/{id}/crowdsec/backups", m.listBackups)
	mux.HandleFunc("POST /api/environments/{id}/crowdsec/backups", m.createBackup)
	mux.HandleFunc("GET /api/crowdsec/backup-repositories", m.backupRepositories)
	mux.HandleFunc("GET /api/crowdsec/notify-values", m.notifySecrets)
	mux.HandleFunc("GET /api/crowdsec", m.fleet)
	mux.HandleFunc("GET /api/crowdsec/decisions", m.decisions)
	mux.HandleFunc("GET /api/crowdsec/alerts", m.alertList)
	mux.HandleFunc("GET /api/crowdsec/requests", m.requests)
	mux.HandleFunc("POST /api/crowdsec/ban", m.fleetAction("ban"))
	mux.HandleFunc("POST /api/crowdsec/unban", m.fleetAction("unban"))
	mux.HandleFunc("GET /api/crowdsec/connections", m.listLAPIs)
	mux.HandleFunc("POST /api/crowdsec/connections", m.createLAPI)
	mux.HandleFunc("PUT /api/crowdsec/connections/{id}", m.updateLAPI)
	mux.HandleFunc("DELETE /api/crowdsec/connections/{id}", m.deleteLAPI)
	mux.HandleFunc("POST /api/crowdsec/connections/{id}/test", m.testLAPI)
	mux.HandleFunc("POST /api/crowdsec/connections/{id}/refresh", m.refreshLAPI)
	mux.HandleFunc("GET /api/crowdsec/settings", m.getSettings)
	mux.HandleFunc("PUT /api/crowdsec/settings", m.saveSettings)
	mux.HandleFunc("GET /api/intrusion", m.intrusion)
	mux.HandleFunc("PUT /api/intrusion/never-ban", m.saveNeverBan)
}

// Settings are the CrowdSec settings. The Never Ban list is Fail2ban's,
// shared by both.
type Settings struct {
	// PollMinutes is how often Servers and Local APIs are read (1–60).
	PollMinutes int `json:"pollMinutes"`
	// EventDays is how long decision history and alerts are kept; their
	// addresses are truncated after intrusion.FullDays.
	EventDays int `json:"eventDays"`
	// A decision spike is at least SpikeMinimum new decisions in 15
	// minutes and at least SpikeFactor times the source's median over 7
	// days.
	SpikeMinimum int     `json:"spikeMinimum"`
	SpikeFactor  float64 `json:"spikeFactor"`
	// A bouncer that has not pulled for BouncerStaleMinutes is not
	// enforcing; a machine without a heartbeat for MachineStaleMinutes has
	// stopped.
	BouncerStaleMinutes int  `json:"bouncerStaleMinutes"`
	MachineStaleMinutes int  `json:"machineStaleMinutes"`
	HubAlerts           bool `json:"hubAlerts"`
	// Approval holds Ban and Unban requests; ReviewChanges holds allowlist
	// changes, hub updates and removing bouncers or machines for an
	// approval too (with the same workspace, groups and expiry).
	Approval      intrusion.ApprovalPolicy `json:"approval"`
	ReviewChanges bool                     `json:"reviewChanges"`
	// StepUpFleet asks for a recent sign-in before banning or unbanning in
	// several places at once.
	StepUpFleet bool `json:"stepUpFleet"`
	// ConfigApproval holds hub and configuration plans for a second
	// person's approval (with the Approval workspace, groups and expiry);
	// every plan already needs a recent sign-in.
	ConfigApproval bool `json:"configApproval"`
	// Backups: on a schedule every BackupHours (1–168), keeping BackupKeep
	// (1–100) per Server, with the Local API database and the lists when
	// asked.
	BackupSchedule bool `json:"backupSchedule"`
	BackupHours    int  `json:"backupHours"`
	BackupKeep     int  `json:"backupKeep"`
	BackupDatabase bool `json:"backupDatabase"`
	BackupLists    bool `json:"backupLists"`
	// BackupFailAlert raises an alert after this many failed scheduled
	// backups in a row (1–50); BeforeChangeKeep caps the backups kept
	// before changes per Server (1–200).
	BackupFailAlert  int `json:"backupFailAlert"`
	BeforeChangeKeep int `json:"beforeChangeKeep"`
	// BackupRepository is an S3 Backup Repository scheduled and manual
	// backups are copied to, still sealed ("" copies nowhere);
	// ExternalKeep is how many backups per Server are kept there once
	// past Backup Keep (1–1000).
	BackupRepository string `json:"backupRepository"`
	ExternalKeep     int    `json:"externalKeep"`
	// NotifyValues are the secret Shared Values notification templates
	// may name (each turned on by an administrator); none by default.
	NotifyValues []string `json:"notifyValues"`
	// HoldDays is how long a hub item is held against upgrades (1–365);
	// holding it again renews the hold. PlanHours is how long a plan may
	// be applied (1–72), including waiting for an approval.
	HoldDays  int `json:"holdDays"`
	PlanHours int `json:"planHours"`
	Version   int `json:"version"`
}

func defaultSettings() Settings {
	return Settings{PollMinutes: 5, EventDays: 90, SpikeMinimum: 20, SpikeFactor: 5, BouncerStaleMinutes: 60, MachineStaleMinutes: 30, HubAlerts: true,
		Approval: intrusion.ApprovalPolicy{Mode: "none", Groups: []string{}, ExpiresHours: 24}, ReviewChanges: true, StepUpFleet: true,
		BackupSchedule: true, BackupHours: 24, BackupKeep: 14, BackupDatabase: true, BackupLists: true,
		BackupFailAlert: 3, BeforeChangeKeep: 20, ExternalKeep: 90, HoldDays: 30, PlanHours: 4}
}

func (s *Settings) normalize() {
	d := defaultSettings()
	if s.PollMinutes == 0 {
		s.PollMinutes = d.PollMinutes
	}
	if s.EventDays == 0 {
		s.EventDays = d.EventDays
	}
	if s.SpikeMinimum == 0 {
		s.SpikeMinimum = d.SpikeMinimum
	}
	if s.SpikeFactor == 0 {
		s.SpikeFactor = d.SpikeFactor
	}
	if s.BouncerStaleMinutes == 0 {
		s.BouncerStaleMinutes = d.BouncerStaleMinutes
	}
	if s.MachineStaleMinutes == 0 {
		s.MachineStaleMinutes = d.MachineStaleMinutes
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
	if s.BackupHours == 0 {
		s.BackupHours = d.BackupHours
	}
	if s.BackupKeep == 0 {
		s.BackupKeep = d.BackupKeep
	}
	if s.BackupFailAlert == 0 {
		s.BackupFailAlert = d.BackupFailAlert
	}
	if s.BeforeChangeKeep == 0 {
		s.BeforeChangeKeep = d.BeforeChangeKeep
	}
	if s.NotifyValues == nil {
		s.NotifyValues = []string{}
	}
	if s.ExternalKeep == 0 {
		s.ExternalKeep = d.ExternalKeep
	}
	if s.HoldDays == 0 {
		s.HoldDays = d.HoldDays
	}
	if s.PlanHours == 0 {
		s.PlanHours = d.PlanHours
	}
}

func (s Settings) validate() error {
	switch {
	case s.PollMinutes < 1 || s.PollMinutes > 60:
		return errors.New("CrowdSec is read every 1–60 minutes")
	case s.EventDays < 7 || s.EventDays > 365:
		return errors.New("History is kept 7–365 days")
	case s.SpikeMinimum < 1 || s.SpikeMinimum > 100000:
		return errors.New("A decision spike needs at least 1 decision")
	case s.SpikeFactor < 1 || s.SpikeFactor > 1000:
		return errors.New("The spike factor is 1–1000")
	case s.BouncerStaleMinutes < 5 || s.BouncerStaleMinutes > 10080 || s.MachineStaleMinutes < 5 || s.MachineStaleMinutes > 10080:
		return errors.New("Bouncers and machines are stale after 5–10,080 minutes")
	case s.Approval.Mode != "none" && s.Approval.Mode != "unban" && s.Approval.Mode != "all":
		return errors.New("Approvals are needed for none, unban or all requests")
	case s.Approval.ExpiresHours < 1 || s.Approval.ExpiresHours > 720 || len(s.Approval.Groups) > 20 || len(s.Approval.Workspace) > 64:
		return errors.New("Approvals wait 1–720 hours, with up to 20 groups")
	case s.BackupHours < 1 || s.BackupHours > 168:
		return errors.New("Backups are taken every 1–168 hours")
	case s.BackupKeep < 1 || s.BackupKeep > 100:
		return errors.New("Keep 1–100 backups per Server")
	case s.BackupFailAlert < 1 || s.BackupFailAlert > 50:
		return errors.New("Alert after 1–50 failed backups in a row")
	case s.BeforeChangeKeep < 1 || s.BeforeChangeKeep > 200:
		return errors.New("Keep 1–200 backups taken before changes per Server")
	case len(s.NotifyValues) > 100 || !validNames(s.NotifyValues):
		return errors.New("Notification Shared Values are up to 100 Shared Value names")
	case s.ExternalKeep < 1 || s.ExternalKeep > 1000:
		return errors.New("Keep 1–1000 copies per Server in the Backup Repository")
	case s.HoldDays < 1 || s.HoldDays > 365:
		return errors.New("Hold hub items for 1–365 days")
	case s.PlanHours < 1 || s.PlanHours > 72:
		return errors.New("Plans can be applied for 1–72 hours")
	}
	return nil
}

// Settings reads the settings, with defaults for what was never saved.
func (m *Module) Settings(ctx context.Context) (Settings, error) {
	s := defaultSettings()
	var raw []byte
	var version int
	err := m.DB.QueryRow(ctx, `SELECT value,version FROM crowdsec_settings WHERE id`).Scan(&raw, &version)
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
		platform.Error(w, 500, "Could not read the CrowdSec settings")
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
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	if err := m.checkRepository(ctx, in.BackupRepository); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the CrowdSec settings")
		return
	}
	defer tx.Rollback(ctx)
	before, _ := m.Settings(ctx)
	if before.Version != in.Version {
		platform.Error(w, 409, "The CrowdSec settings changed since you opened them; reload and try again")
		return
	}
	version := in.Version + 1
	in.Version = 0
	raw, _ := json.Marshal(in)
	tag, err := tx.Exec(ctx, `INSERT INTO crowdsec_settings(id,value,version) VALUES(true,$1,$2)
 ON CONFLICT(id) DO UPDATE SET value=EXCLUDED.value,version=EXCLUDED.version WHERE crowdsec_settings.version=$3`, raw, version, version-1)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The CrowdSec settings changed since you opened them; reload and try again")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "crowdsec.settings", "crowdsec", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the CrowdSec settings")
		return
	}
	in.Version = version
	platform.JSON(w, 200, in)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func validNames(names []string) bool {
	for _, n := range names {
		if !sharedvalues.ValidName(n) {
			return false
		}
	}
	return true
}

// notifySecrets lists the secret Shared Values an administrator may allow
// for notifications: names only (administrators).
func (m *Module) notifySecrets(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT name FROM stack_values WHERE secret ORDER BY name LIMIT 500`)
	if err != nil {
		platform.Error(w, 500, "Could not read the Shared Values")
		return
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	platform.JSON(w, 200, out)
}
