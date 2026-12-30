// Package cloud is Cloud Provisioning (docs/CLOUD.md): connections to
// cloud and VPS providers, the servers in their accounts, creating and
// destroying servers that install the WeManageIt agent, pools of servers
// and the autoscaler that sizes them.
//
// Everything that spends money is off until an administrator turns it on
// for a connection, inside the budget rails set on it, and stops at once
// with the kill switch. WeManageIt only ever destroys servers it created
// itself, proved both by its own record and by the tags it wrote at the
// provider.
package cloud

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// Rights.
const (
	// ReadRight shows the Cloud page: connections (never their tokens),
	// the catalog, pools and activity, and the cloud servers linked to
	// Servers its holder may read.
	ReadRight = "cloud.read"
)

// tokenPurpose binds sealed provider tokens to their connection.
const tokenPurpose = "cloud-provider-token"

// schemaV1 is CP1: settings, provider connections, the catalog cache and
// the servers each account has.
const schemaV1 = `
CREATE TABLE cloud_settings(
 id boolean PRIMARY KEY DEFAULT true CHECK(id),
 installation text NOT NULL,
 paused boolean NOT NULL DEFAULT false, paused_by text NOT NULL DEFAULT '', paused_at timestamptz, pause_reason text NOT NULL DEFAULT '',
 approve_create boolean NOT NULL DEFAULT true, approve_destroy boolean NOT NULL DEFAULT true,
 self_approval boolean NOT NULL DEFAULT false, approval_groups text[] NOT NULL DEFAULT '{}',
 enrol_minutes integer NOT NULL DEFAULT 20 CHECK(enrol_minutes BETWEEN 5 AND 120),
 version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz);
CREATE TABLE cloud_providers(
 id uuid PRIMARY KEY, name text NOT NULL, provider text NOT NULL CHECK(provider IN ('hetzner','digitalocean')),
 token text NOT NULL, currency text NOT NULL,
 sync boolean NOT NULL DEFAULT true,
 actions boolean NOT NULL DEFAULT false, destroy boolean NOT NULL DEFAULT false,
 max_servers integer NOT NULL DEFAULT 0 CHECK(max_servers BETWEEN 0 AND 500),
 max_vcpus integer NOT NULL DEFAULT 0 CHECK(max_vcpus BETWEEN 0 AND 512),
 max_memory_gb integer NOT NULL DEFAULT 0 CHECK(max_memory_gb BETWEEN 0 AND 4096),
 max_monthly bigint NOT NULL DEFAULT 0 CHECK(max_monthly >= 0),
 state text NOT NULL DEFAULT 'unknown', message text NOT NULL DEFAULT '', checked_at timestamptz, ok_at timestamptz, failing_since timestamptz,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz);
CREATE UNIQUE INDEX cloud_providers_name ON cloud_providers(lower(name)) WHERE archived_at IS NULL;
CREATE TABLE cloud_catalog_cache(
 provider_id uuid NOT NULL REFERENCES cloud_providers(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('type','location','image')), item text NOT NULL, name text NOT NULL DEFAULT '',
 vcpus integer NOT NULL DEFAULT 0, memory_mb integer NOT NULL DEFAULT 0, disk_gb integer NOT NULL DEFAULT 0,
 monthly bigint NOT NULL DEFAULT 0, hourly bigint NOT NULL DEFAULT 0, prices jsonb NOT NULL DEFAULT '{}', deprecated boolean NOT NULL DEFAULT false,
 read_at timestamptz NOT NULL, PRIMARY KEY(provider_id,kind,item));
CREATE TABLE cloud_servers(
 id uuid PRIMARY KEY, provider_id uuid NOT NULL REFERENCES cloud_providers(id),
 external_id text NOT NULL DEFAULT '', name text NOT NULL,
 origin text NOT NULL CHECK(origin IN ('created','found')),
 ownership text NOT NULL DEFAULT 'untagged' CHECK(ownership IN ('this','other','claimed','untagged')),
 state text NOT NULL DEFAULT 'present',
 status text NOT NULL DEFAULT 'unknown', type text NOT NULL DEFAULT '', location text NOT NULL DEFAULT '', image text NOT NULL DEFAULT '',
 vcpus integer NOT NULL DEFAULT 0, memory_mb integer NOT NULL DEFAULT 0, disk_gb integer NOT NULL DEFAULT 0,
 monthly bigint NOT NULL DEFAULT 0, ipv4 text NOT NULL DEFAULT '', ipv6 text NOT NULL DEFAULT '',
 tags jsonb NOT NULL DEFAULT '{}', provider_protected boolean NOT NULL DEFAULT false, protected boolean NOT NULL DEFAULT false,
 volumes integer NOT NULL DEFAULT 0, environment_id uuid,
 provider_created timestamptz, first_seen timestamptz NOT NULL DEFAULT now(), seen_at timestamptz, gone_at timestamptz,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);
CREATE UNIQUE INDEX cloud_servers_external ON cloud_servers(provider_id, external_id) WHERE external_id <> '';
CREATE INDEX cloud_servers_env ON cloud_servers(environment_id) WHERE environment_id IS NOT NULL;
INSERT INTO module_migrations VALUES('cloud',1);`

// migrations are applied in this order: version n is migrations[n-1].
var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6}

// Module is Cloud Provisioning.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Perf, when set, keeps providers' read answers for pages for a while
	// (docs/PERFORMANCE.md).
	Perf *perfcache.Layer
	// Client calls providers; tests replace it with their fake servers'.
	Client *http.Client
	// CanRead checks a person's read access to a Server.
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// HasRight checks a feature right.
	HasRight func(ctx context.Context, userID, right string) bool
	// ActiveUser reads a person again: whoever approved a Flow's change.
	ActiveUser func(ctx context.Context, userID string) (platform.User, bool)
	// StepUp asks for a recent sign-in, answering the request when there
	// was none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// KillRecorded notes a use of the kill switch in the Kill Switches log
	// (killswitches.Module), in the change's transaction.
	KillRecorded func(ctx context.Context, tx pgx.Tx, u platform.User, id string, stop bool, reason string) error
	// OpenApproval holds a change for Approvals.
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	// CloseApproval withdraws an approval whose change was cancelled.
	CloseApproval func(ctx context.Context, kind, run string)
	// ChangeGate asks the Change Calendar whether a change may go ahead;
	// automatic is set for the autoscaler's own changes.
	ChangeGate func(ctx context.Context, u platform.User, kind, label string, servers []string, automatic bool) error
	// Raise and Resolve open and close alerts.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// Install issues a single-use onboarding key bound to one Server name
	// and says how a new server reaches Core (agents.IssueMachineInstall).
	Install func(ctx context.Context, keyName, serverName string, ttl time.Duration, autoApprove bool) (MachineInstall, error)
	// Reinstall issues a key with which a rebuilt server enrols again as
	// the Server it was (agents.IssueMachineReinstall).
	Reinstall func(ctx context.Context, keyName, server string, ttl time.Duration) (MachineInstall, error)
	// RevokeKey revokes an onboarding key that was not used.
	RevokeKey func(ctx context.Context, id string) error
	// KeyUsed says whether an onboarding key enrolled its server.
	KeyUsed func(ctx context.Context, id string) bool
	// LinkFound finds the Server a cloud server found in an account is,
	// from the inventory (its cloud instance ID or public address).
	LinkFound func(ctx context.Context, provider, externalID, ipv4 string) string
	// Samples reads the host metrics of Servers since a time, for the
	// autoscaler (the monitoring module's host_metrics).
	Samples func(ctx context.Context, servers []string, since time.Time) (map[string][]Sample, error)
	// Workloads reads what a Server's engine runs and keeps, for scale-in
	// (the containers module's state). fresh asks the engine itself, not
	// the cache: the last check before a delete is sent.
	Workloads func(ctx context.Context, server string, fresh bool) (Workload, error)
	// Iac connects Cloud to Infrastructure as Code (see iacpool.go).
	Iac IacHooks
	// Flows runs the Flow that finishes a server and is told before it
	// leaves (lifecycleflow.go).
	Flows FlowHooks
	// Now is replaced in tests.
	Now func() time.Time

	mu      sync.Mutex
	syncing map[string]bool
	wake    chan struct{}
}

// MachineInstall is what a new server needs to install the agent: the
// key (returned once, never stored), Core's address and how to trust it.
type MachineInstall struct {
	KeyID       string
	Token       string
	Core        string
	CASHA256    string
	SystemRoots bool
	ExpiresAt   time.Time
}

// New prepares the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.cloud.schema'))`); err != nil {
		return nil, err
	}
	for v, ddl := range migrations {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='cloud' AND version=$1)`, v+1).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			if _, err = tx.Exec(ctx, ddl); err != nil {
				return nil, err
			}
		}
	}
	// This Core's installation ID goes into every tag it writes, so two
	// WeManageIt installations sharing an account never claim each
	// other's servers.
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_settings(id,installation) VALUES(true,$1) ON CONFLICT(id) DO NOTHING`, hex.EncodeToString(b)); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, syncing: map[string]bool{}, wake: make(chan struct{}, 1)}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) client() *http.Client {
	if m.Client != nil {
		return m.Client
	}
	return guardedClient()
}

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cloud", m.overview)
	mux.HandleFunc("GET /api/cloud/provider-kinds", m.kinds)
	mux.HandleFunc("GET /api/cloud/providers", m.listProviders)
	mux.HandleFunc("POST /api/cloud/providers", m.addProvider)
	mux.HandleFunc("PUT /api/cloud/providers/{id}", m.saveProvider)
	mux.HandleFunc("POST /api/cloud/providers/{id}/archive", m.archiveProvider)
	mux.HandleFunc("POST /api/cloud/providers/{id}/refresh", m.refreshProvider)
	mux.HandleFunc("GET /api/cloud/providers/{id}/catalog", m.catalog)
	mux.HandleFunc("GET /api/cloud/servers", m.listServers)
	mux.HandleFunc("GET /api/cloud/servers/{id}", m.getServer)
	mux.HandleFunc("GET /api/cloud/settings", m.getSettings)
	mux.HandleFunc("PUT /api/cloud/settings", m.saveSettings)
	mux.HandleFunc("POST /api/cloud/servers", m.createServer)
	mux.HandleFunc("POST /api/cloud/servers/{id}/destroy", m.destroyServer)
	mux.HandleFunc("POST /api/cloud/servers/{id}/protect", m.protectServer)
	mux.HandleFunc("POST /api/cloud/servers/{id}/change", m.changeServer)
	mux.HandleFunc("PUT /api/cloud/servers/{id}/details", m.labelServer)
	m.registerResources(mux)
	mux.HandleFunc("GET /api/cloud/operations", m.listOperations)
	mux.HandleFunc("GET /api/cloud/findings", m.listFindings)
	mux.HandleFunc("POST /api/cloud/operations/{id}/cancel", m.cancelOperation)
	mux.HandleFunc("GET /api/cloud/pools", m.listPools)
	mux.HandleFunc("POST /api/cloud/pools", m.addPool)
	mux.HandleFunc("POST /api/cloud/pools/estimate", m.estimatePool)
	mux.HandleFunc("GET /api/cloud/pools/{id}", m.getPool)
	mux.HandleFunc("PUT /api/cloud/pools/{id}", m.changePool)
	mux.HandleFunc("POST /api/cloud/pools/{id}/archive", m.archivePool)
	mux.HandleFunc("GET /api/cloud/pools/{id}/events", m.poolEvents)
	mux.HandleFunc("POST /api/cloud/pools/{id}/resume", m.resumePool)
	mux.HandleFunc("POST /api/cloud/pools/{id}/pause", m.pausePool)
	mux.HandleFunc("POST /api/cloud/pools/{id}/hold", m.holdPool)
	mux.HandleFunc("GET /api/cloud/pools/{id}/windows", m.listWindows)
	mux.HandleFunc("POST /api/cloud/pools/{id}/windows", m.addWindow)
	mux.HandleFunc("DELETE /api/cloud/pools/{id}/windows/{window}", m.removeWindow)
	mux.HandleFunc("PUT /api/cloud/pools/{id}/queue", m.reportQueue)
	mux.HandleFunc("PUT /api/cloud/servers/{id}/report", m.reportServer)
	mux.HandleFunc("POST /api/cloud/servers/{id}/setup", m.runSetupAgain)
	m.registerCosts(mux)
}

// viewer is who reads: administrators see everything, holders of View
// Cloud the cloud servers linked to Servers they may read.
type viewer struct {
	user  platform.User
	admin bool
}

func (m *Module) viewerOf(w http.ResponseWriter, r *http.Request) (viewer, bool) {
	u := platform.CurrentUser(r)
	v := viewer{user: u, admin: u.Role == "admin"}
	if v.admin || (m.HasRight != nil && m.HasRight(r.Context(), u.ID, ReadRight)) {
		return v, true
	}
	platform.Error(w, 403, "This needs the View Cloud right")
	return v, false
}

// readable is the Servers a viewer may read, for the queries' filter; nil
// for administrators, who read every cloud server.
func (m *Module) readable(ctx context.Context, v viewer) []string {
	if v.admin {
		return nil
	}
	out := []string{}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT environment_id::text FROM cloud_servers WHERE environment_id IS NOT NULL`)
	if err != nil {
		return out
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if m.CanRead != nil && m.CanRead(ctx, v.user.ID, "server", id) {
			out = append(out, id)
		}
	}
	return out
}

// Settings are the module's own settings.
type Settings struct {
	// Paused is the kill switch: nothing is created, resized, stopped or
	// destroyed while it is on, by anyone or the autoscaler.
	Paused      bool       `json:"paused"`
	PausedBy    string     `json:"pausedBy"`
	PausedAt    *time.Time `json:"pausedAt"`
	PauseReason string     `json:"pauseReason"`
	// ApproveCreate and ApproveDestroy send each manual create and
	// destroy to Approvals.
	ApproveCreate  bool `json:"approveCreate"`
	ApproveDestroy bool `json:"approveDestroy"`
	// ApproveChange sends each resize, stop and start to Approvals.
	ApproveChange  bool     `json:"approveChange"`
	SelfApproval   bool     `json:"selfApproval"`
	ApprovalGroups []string `json:"approvalGroups"`
	// EnrolMinutes is how long a new server has to install the agent.
	EnrolMinutes int `json:"enrolMinutes"`
	// Baseline hardens a new server on its first boot (userdata.go).
	Baseline bool `json:"baseline"`
	// EnrolCleanup is what happens to a server whose agent never enrolled:
	// leave it, ask to destroy it, or destroy it.
	EnrolCleanup string `json:"enrolCleanup"`
	// FinalSnapshotMax is the most a last snapshot before a destroy may
	// cost a month, in the connection's currency.
	FinalSnapshotMax string `json:"finalSnapshotMax"`
	Version          int    `json:"version"`
}

func (m *Module) settings(ctx context.Context) (Settings, string, error) {
	var s Settings
	var installation string
	var finalMax int64
	err := m.DB.QueryRow(ctx, `SELECT installation,paused,paused_by,paused_at,pause_reason,approve_create,approve_destroy,approve_change,self_approval,approval_groups,enrol_minutes,version,baseline,enrol_cleanup,final_snapshot_max FROM cloud_settings WHERE id`).
		Scan(&installation, &s.Paused, &s.PausedBy, &s.PausedAt, &s.PauseReason, &s.ApproveCreate, &s.ApproveDestroy, &s.ApproveChange, &s.SelfApproval, &s.ApprovalGroups, &s.EnrolMinutes, &s.Version, &s.Baseline, &s.EnrolCleanup, &finalMax)
	s.FinalSnapshotMax = formatMicros(finalMax)
	if s.ApprovalGroups == nil {
		s.ApprovalGroups = []string{}
	}
	return s, installation, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	s, _, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the Cloud settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	// The later settings are read apart: a client that does not know one
	// leaves it as it is, rather than turning it off.
	var raw struct {
		Settings
		ApproveChange    *bool   `json:"approveChange"`
		Baseline         *bool   `json:"baseline"`
		EnrolCleanup     *string `json:"enrolCleanup"`
		FinalSnapshotMax *string `json:"finalSnapshotMax"`
	}
	if !platform.Decode(w, r, &raw) {
		return
	}
	in := raw.Settings
	if in.EnrolMinutes < 5 || in.EnrolMinutes > 120 {
		platform.Error(w, 400, "A new server has 5 to 120 minutes to install the agent")
		return
	}
	if len(in.ApprovalGroups) > 20 {
		platform.Error(w, 400, "Name at most 20 approval groups")
		return
	}
	for i, g := range in.ApprovalGroups {
		in.ApprovalGroups[i] = clip(g, 100)
	}
	if in.ApprovalGroups == nil {
		in.ApprovalGroups = []string{}
	}
	in.PauseReason = clip(in.PauseReason, 300)
	ctx, u := r.Context(), platform.CurrentUser(r)
	before, _, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the Cloud settings")
		return
	}
	in.ApproveChange = before.ApproveChange
	if raw.ApproveChange != nil {
		in.ApproveChange = *raw.ApproveChange
	}
	in.Baseline, in.EnrolCleanup, in.FinalSnapshotMax = before.Baseline, before.EnrolCleanup, before.FinalSnapshotMax
	if raw.Baseline != nil {
		in.Baseline = *raw.Baseline
	}
	if raw.EnrolCleanup != nil {
		in.EnrolCleanup = *raw.EnrolCleanup
	}
	if raw.FinalSnapshotMax != nil {
		in.FinalSnapshotMax = *raw.FinalSnapshotMax
	}
	if !slicesContains([]string{"leave", "ask", "destroy"}, in.EnrolCleanup) {
		platform.Error(w, 400, "A server that never enrolled is left, asked about or destroyed")
		return
	}
	finalMax, err := parseMicros(in.FinalSnapshotMax)
	if err != nil || finalMax < 0 || finalMax > 1_000_000*1_000_000 {
		platform.Error(w, 400, "The most a last snapshot may cost is an amount such as 5 or 2.50")
		return
	}
	if in.EnrolCleanup == "destroy" && before.EnrolCleanup != "destroy" && !m.may(ctx, u, DestroyRight) {
		platform.Error(w, 403, "Destroying servers by itself needs the Destroy Cloud Servers right")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	}
	// Loosening a guard (turning the kill switch off, or an approval off)
	// asks for a recent sign-in; turning the kill switch on never waits.
	loosens := (before.Paused && !in.Paused) || (before.ApproveCreate && !in.ApproveCreate) || (before.ApproveDestroy && !in.ApproveDestroy) || (before.ApproveChange && !in.ApproveChange) || (!before.SelfApproval && in.SelfApproval) ||
		(before.Baseline && !in.Baseline) || (in.EnrolCleanup == "destroy" && before.EnrolCleanup != "destroy")
	if loosens && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Cloud settings")
		return
	}
	defer tx.Rollback(ctx)
	pausedBy, pausedAt := before.PausedBy, before.PausedAt
	if in.Paused && !before.Paused {
		now := m.now().UTC()
		pausedBy, pausedAt = u.Username, &now
	}
	if !in.Paused {
		pausedBy, pausedAt, in.PauseReason = "", nil, ""
	}
	tag, err := tx.Exec(ctx, `UPDATE cloud_settings SET paused=$1,paused_by=$2,paused_at=$3,pause_reason=$4,approve_create=$5,approve_destroy=$6,self_approval=$7,approval_groups=$8,enrol_minutes=$9,
 approve_change=$12,baseline=$13,enrol_cleanup=$14,final_snapshot_max=$15,version=version+1,updated_by=$10,updated_at=now() WHERE id AND version=$11`,
		in.Paused, pausedBy, pausedAt, in.PauseReason, in.ApproveCreate, in.ApproveDestroy, in.SelfApproval, in.ApprovalGroups, in.EnrolMinutes, u.Username, in.Version, in.ApproveChange, in.Baseline, in.EnrolCleanup, finalMax)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	}
	action := "cloud.settings.change"
	if in.Paused != before.Paused {
		action = "cloud.killswitch.off"
		if in.Paused {
			action = "cloud.killswitch.on"
		}
		if m.KillRecorded != nil {
			if err = m.KillRecorded(ctx, tx, u, "cloud", in.Paused, in.PauseReason); err != nil {
				platform.Error(w, 500, "Could not save the Cloud settings")
				return
			}
		}
	}
	if err = platform.AuditTx(ctx, tx, r, action, "cloud", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the Cloud settings")
		return
	}
	s, _, _ := m.settings(ctx)
	platform.JSON(w, 200, s)
}

// Paused says whether the kill switch is on, and Changing counts the
// changes being made now.
func (m *Module) Paused(ctx context.Context) (bool, error) {
	s, _, err := m.settings(ctx)
	return s.Paused, err
}

func (m *Module) Changing(ctx context.Context) (int, error) {
	var n int
	err := m.DB.QueryRow(ctx, `SELECT count(*) FROM cloud_operations WHERE state='sending'`).Scan(&n)
	return n, err
}

// SetPausedTx turns the kill switch on or off in tx.
func (m *Module) SetPausedTx(ctx context.Context, tx pgx.Tx, u platform.User, on bool, reason string) error {
	if !on {
		_, err := tx.Exec(ctx, `UPDATE cloud_settings SET paused=false,paused_by='',paused_at=NULL,pause_reason='',version=version+1,updated_by=$1,updated_at=now() WHERE id`, u.Username)
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE cloud_settings SET paused=true,paused_by=$1,paused_at=$2,pause_reason=$3,version=version+1,updated_by=$1,updated_at=now() WHERE id AND NOT paused`, u.Username, m.now().UTC(), clip(reason, 300))
	return err
}

// ExplainPauseTx says why the kill switch is on, in tx.
func (m *Module) ExplainPauseTx(ctx context.Context, tx pgx.Tx, u platform.User, reason string) error {
	_, err := tx.Exec(ctx, `UPDATE cloud_settings SET pause_reason=$1,version=version+1,updated_by=$2,updated_at=now() WHERE id AND paused`, clip(reason, 300), u.Username)
	return err
}

// errPaused is the kill switch's answer.
var errPaused = errors.New("Cloud changes are stopped by the kill switch in Cloud settings")
