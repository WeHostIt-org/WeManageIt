package agents

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

type Module struct {
	DB *pgxpool.Pool
	// TenantRules checks a tenant's prepared work against the operator's
	// deploy policies, after the tenant workload policy.
	TenantRules func(ctx context.Context, serverID string, t tenant.ID, task agentprotocol.Task) error
	// TenantAdmit checks the images of a tenant's prepared work by the supply
	// chain rules, after TenantRules, and returns the task to send: naming
	// exactly the content that was checked where a rule holds to it.
	TenantAdmit func(ctx context.Context, serverID string, t tenant.ID, task agentprotocol.Task) (agentprotocol.Task, error)
	// Perf, when set, holds agents' last-seen times in Valkey for batched
	// writes (docs/PERFORMANCE.md); seenWrites is what this Core last
	// wrote to the agents table for each agent.
	Perf       *perfcache.Layer
	seenWrites sync.Map
	// Live holds the terminal sockets agents serve, and terminals they
	// carry, so revoking an agent closes them; nil uses platform.Live.
	Live *platform.Registry
	// Simulate, when set, answers every task itself and nothing reaches an
	// agent: a demo's servers do not exist (internal/demo).
	Simulate func(ctx context.Context, id string, task agentprotocol.Task) (*http.Response, error)
	ca       *x509.Certificate
	key      ed25519.PrivateKey
	// taskKey signs every task delivered to agents.
	taskKey ed25519.PrivateKey
	// enrollments limits enrolment attempts per client address.
	enrollments *limiter
	// transport limits agents' check-ins, long polls and large bodies (limits.go).
	transport     *transportLimits
	transportOnce sync.Once
	mu            sync.Mutex
	controlMu     sync.Mutex // Serializes revocation with new request registration.
	tasks         map[string]*pending
	// queued holds, by agent, a channel closed (and replaced) when a task
	// is queued for it, so its waiting polls hand it over at once instead
	// of on their next check.
	queued map[string]chan struct{}
	// doubts are operations Core gave up on with their outcome unknown, by
	// doubtKey, until when the same operation waits; doubtOf their keys by
	// task ID.
	doubts  map[string]time.Time
	doubtOf map[string]string
	// handover overrides defaultHandover (tests).
	handover handover
	Vault    *platform.Vault
	// polls and activity track asynchronous agents: the last long poll and
	// the last time Core had work for them (a task queued, handed over or
	// ended); open counts the long polls waiting now, and waiting the
	// executions waiting for the agent to connect (Await).
	polls, activity map[string]time.Time
	open, waiting   map[string]int
	// started is each agent's last process; Connected is told of a new one.
	started   map[string]string
	Connected func(id string)
	// AwakeGrace and IdleSleep are shortened in tests.
	AwakeGrace, IdleSleep time.Duration
	// CheckinsPerMinute, when set, replaces each agent's check-in limit:
	// tests check in every second.
	CheckinsPerMinute int
	// EnableHost turns Host Management on for a server enrolled with a key
	// made for that (InstallRequest.EnableHost), in its transaction.
	EnableHost func(ctx context.Context, tx pgx.Tx, id string) error
	// OnEnroll runs inside an enrolment's transaction, with the new
	// server and the key it used.
	OnEnroll func(ctx context.Context, tx pgx.Tx, id, key string) error
	// BindTenant dedicates a server that enrolled with a tenant's key to
	// that tenant, inside the enrolment's transaction. A *TenantRefused is
	// told to the person installing the agent.
	BindTenant func(ctx context.Context, tx pgx.Tx, id, name string, t tenant.ID) error
	// Personal reports whether a server is somebody's own computer, which
	// is given little work (personal.go).
	Personal func(ctx context.Context, id string) (bool, error)
	// OnCheckin receives each asynchronous check-in's snapshot.
	OnCheckin func(ctx context.Context, id string, at time.Time, snapshot map[string]json.RawMessage)
	// CoreCA returns the authority (PEM) of Core's HTTPS certificate when
	// public roots do not trust it, or "". Enrolment and renewal send it to
	// agents, which then trust it, and /agent/v1/ca.pem serves it for
	// install commands and -ca-fingerprint.
	CoreCA func(context.Context) string
	// AgentDir holds the agent binaries the install script downloads;
	// AGENT_DIR when empty.
	AgentDir string
	// ReleaseManifest returns the signed manifest of the release Core runs
	// (JSON) and its base64 signature (the versions module's OwnRelease).
	// /agent/v1/download/manifest.json and manifest.sig serve them, and
	// install.sh checks the agent it downloads against them. Nil serves
	// neither.
	ReleaseManifest func(ctx context.Context) (manifest []byte, signature string, err error)
	// Images answers agents' posts about containers that start from images
	// the supply chain rules do not accept; nil refuses them.
	Images UptimeHandler
	// Uptime answers uptime agents' posts; nil refuses them.
	Uptime UptimeHandler
	// NetMesh answers network probe agents' posts; nil refuses them.
	NetMesh UptimeHandler
	// EnableVantage makes a server enrolled with an uptime key a vantage
	// point, inside the enrolment's transaction (the uptime module's
	// EnableVantage, wired by the server). Nil skips it.
	EnableVantage func(ctx context.Context, tx pgx.Tx, environmentID string) error
	// OnTelemetry receives what an agent collected (the observability
	// module's AgentPayload as JSON) from /agent/v1/telemetry and from
	// asynchronous check-ins; environmentID is the authenticated agent's.
	// Nil discards it.
	OnTelemetry func(ctx context.Context, environmentID string, raw []byte)
	// TelemetryConfig returns a server's collection settings (the
	// observability module's AgentConfig as JSON; empty when nothing is
	// collected). Core sends them as a signed "observe.config" task when
	// the agent connects or wakes and after PushTelemetryConfig. Nil sends
	// nothing.
	TelemetryConfig func(ctx context.Context, environmentID string) ([]byte, error)
	observe         observeState
	// StepUp asks for a recent sign-in (the auth module's Recent) before
	// agent trust changes; nil refuses them.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// StepCA issues agent certificates when the step-ca add-on is in use; nil
	// leaves the built-in authority as the only one.
	StepCA Issuer
	// CoreID names this Core (replicas.Module.ID) in agent_anchor_loads.
	CoreID     func() string
	anchors    atomic.Pointer[anchorSet]
	anchorKick chan struct{}
	// PublicURL is Core's address for agents and browsers, which Agent
	// Trust checks against the system's authorities; nil skips the check.
	PublicURL func(context.Context) string
	probe     trustProbe
	// RestrictionFindings finds what -docker-restricted would refuse on a
	// Docker server (the stacks module's RestrictionFindings); nil
	// leaves servers unchecked (restriction.go).
	RestrictionFindings func(ctx context.Context, environmentID string) (environments.RestrictionFindings, error)
}

const schema = `
CREATE TABLE IF NOT EXISTS agent_ca (singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), certificate text NOT NULL, secret text NOT NULL);
CREATE TABLE IF NOT EXISTS agent_keys (id uuid PRIMARY KEY,name text NOT NULL,digest text UNIQUE NOT NULL,tags text[] NOT NULL,expires_at timestamptz NOT NULL,max_uses integer NOT NULL,uses integer NOT NULL DEFAULT 0,revoked boolean NOT NULL DEFAULT false);
CREATE TABLE IF NOT EXISTS agents (id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,last_seen timestamptz NOT NULL DEFAULT now(),revoked boolean NOT NULL DEFAULT false);
CREATE TABLE IF NOT EXISTS agent_certificates (serial text PRIMARY KEY,agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,expires_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS agent_nonces (nonce text PRIMARY KEY,expires_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS agent_nonce_expiry ON agent_nonces(expires_at);
-- The Servers list and certificate renewal look up a server's newest certificate.
CREATE INDEX IF NOT EXISTS agent_certificates_agent ON agent_certificates(agent_id,expires_at DESC);
-- Connection mode: standard agents hold a long poll; async agents check in on an interval.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS mode text NOT NULL DEFAULT 'standard';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS checkin_seconds integer NOT NULL DEFAULT 0;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS snapshot text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS snapshot_at timestamptz;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS wake boolean NOT NULL DEFAULT false;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS version text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS platform text NOT NULL DEFAULT '';
-- For in-app upgrades: the container the agent runs in ('none' outside one) and its image.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS container text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS image text NOT NULL DEFAULT '';
-- How its last request reached Core: mtls, tls, proxy (HTTPS ended at a reverse proxy), local or plain.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS transport text NOT NULL DEFAULT '';
-- The key Core signs tasks with (sealed); agents pin its public half.
ALTER TABLE agent_ca ADD COLUMN IF NOT EXISTS task_secret text NOT NULL DEFAULT '';
-- New servers wait for an administrator's approval before they get work or
-- their key's tags; servers enrolled before this column existed count as
-- approved. fingerprint is the SHA-256 of the identity key the server
-- enrolled with, which the server prints, so the administrator can check it
-- is the machine they expect; purpose and restore_job come from the key.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS approved boolean NOT NULL DEFAULT true;
ALTER TABLE agents ALTER COLUMN approved SET DEFAULT false;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS pending_tags text[] NOT NULL DEFAULT '{}';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS fingerprint text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS purpose text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS restore_job text NOT NULL DEFAULT '';
-- With require_mtls, once a request with the agent's client certificate has
-- been seen (mtls_seen), requests without one are refused.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS require_mtls boolean NOT NULL DEFAULT false;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS mtls_seen timestamptz;
-- Onboarding keys: whether servers they enrol are approved at once (keys
-- created before this column keep doing so), and the one server name and
-- kind they may enrol, when set.
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS auto_approve boolean NOT NULL DEFAULT true;
ALTER TABLE agent_keys ALTER COLUMN auto_approve SET DEFAULT false;
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS server_name text NOT NULL DEFAULT '';
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS server_kind text NOT NULL DEFAULT '';
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS purpose text NOT NULL DEFAULT '';
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS restore_job text NOT NULL DEFAULT '';
-- Servers the key enrols become uptime vantage points (EnableVantage).
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS uptime boolean NOT NULL DEFAULT false;
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS profile text NOT NULL DEFAULT 'server';
-- A server Core rebuilt at its cloud provider enrols again as the Server it
-- was: replaces names it.
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS replaces text NOT NULL DEFAULT '';
-- Host Management is on from the start for servers the key enrols (EnableHost).
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS host_management boolean NOT NULL DEFAULT false;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS profile text NOT NULL DEFAULT 'server';
-- A key for a tenant enrols servers dedicated to it for good: the server and
-- every certificate it gets name the tenant (docs/TENANCY.md). null is the
-- platform's.
ALTER TABLE agent_keys ADD COLUMN IF NOT EXISTS for_tenant bigint;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS for_tenant bigint;
ALTER TABLE agent_certificates ADD COLUMN IF NOT EXISTS for_tenant bigint;
-- Agent Trust (Settings → HTTPS): which authorities agents trust for Core's
-- certificate ('' leaves each agent's choice), what each agent reports it
-- trusts, and the last time it could not verify Core's certificate.
CREATE TABLE IF NOT EXISTS agent_trust (singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),mode text NOT NULL DEFAULT '' CHECK(mode IN ('','pinned','both','public')),
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz);
ALTER TABLE agents ADD COLUMN IF NOT EXISTS trust_mode text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS trust_problem text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS trust_problem_at timestamptz;
-- 'systemd' for agents that run as the system service and upgrade
-- themselves (native upgrades), and the last native upgrade's outcome the
-- agent reports ('<upgrade id>:rolled-back').
ALTER TABLE agents ADD COLUMN IF NOT EXISTS install text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS upgrade_note text NOT NULL DEFAULT '';
-- Whether the agent runs with -docker-restricted, as it reports; NULL for
-- agents from before they reported it (Security 18, 2026-11-17).
ALTER TABLE agents ADD COLUMN IF NOT EXISTS docker_restricted boolean;
-- The opt-in options the agent runs with, as it reports them (flag names,
-- such as backups and host-root); NULL for agents from before they
-- reported them. Core only shows them: it cannot change them.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS options text[];
-- The address the agent last connected from when its request reached
-- Core's own TLS without a proxy, and when (Firewall Exposure's proof that
-- a public address routes to the server).
ALTER TABLE agents ADD COLUMN IF NOT EXISTS peer_address inet;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS peer_seen timestamptz;
-- The tenant workload policy version the agent enforces, as it reports it
-- (workload.Version); NULL for agents from before tenant work, which never
-- receive it (docs/TENANCY.md, TN5).
ALTER TABLE agents ADD COLUMN IF NOT EXISTS tenancy_policy integer;
-- The directory in memory the agent keeps files with secrets in, as it
-- reports it; NULL for agents that do not report it.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS secret_files text;
`

// Purposes and the row the agent authority's secrets are sealed for.
const (
	caPurpose      = "agents.ca"
	taskKeyPurpose = "agents.task-key"
	caRow          = "agent_ca"
)

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.agents.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	var encoded, secret string
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_ca)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return nil, e
		}
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			return nil, e
		}
		template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "WeManageIt agent CA"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().AddDate(5, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
		der, e := x509.CreateCertificate(rand.Reader, template, template, pub, key)
		if e != nil {
			return nil, e
		}
		encoded = base64.StdEncoding.EncodeToString(der)
		secret = vault.SealFor(caPurpose, caRow, base64.StdEncoding.EncodeToString(key))
		if _, err = tx.Exec(ctx, `INSERT INTO agent_ca(certificate,secret) VALUES($1,$2)`, encoded, secret); err != nil {
			return nil, err
		}
	} else if err = tx.QueryRow(ctx, `SELECT certificate,secret FROM agent_ca`).Scan(&encoded, &secret); err != nil {
		return nil, err
	}
	var taskSecret string
	if err = tx.QueryRow(ctx, `SELECT task_secret FROM agent_ca`).Scan(&taskSecret); err != nil {
		return nil, err
	}
	if taskSecret == "" {
		_, taskKey, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return nil, e
		}
		taskSecret = vault.SealFor(taskKeyPurpose, caRow, base64.StdEncoding.EncodeToString(taskKey))
		if _, err = tx.Exec(ctx, `UPDATE agent_ca SET task_secret=$1`, taskSecret); err != nil {
			return nil, err
		}
	}
	rawTask, _, err := vault.OpenFor(taskKeyPurpose, caRow, taskSecret)
	if err != nil {
		return nil, err
	}
	taskKey, err := base64.StdEncoding.DecodeString(rawTask)
	if err != nil || len(taskKey) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid agent task key")
	}
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	raw, legacy, err := vault.OpenFor(caPurpose, caRow, secret)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid agent CA key")
	}
	// Re-seal a key sealed before values were bound to their purpose.
	if legacy {
		if _, err = tx.Exec(ctx, `UPDATE agent_ca SET secret=$1`, vault.SealFor(caPurpose, caRow, raw)); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, anchorSchema); err != nil {
		return nil, err
	}
	if err = seedAnchors(ctx, tx, ca); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, ca: ca, key: ed25519.PrivateKey(key), taskKey: ed25519.PrivateKey(taskKey), tasks: map[string]*pending{}, polls: map[string]time.Time{}, activity: map[string]time.Time{}, open: map[string]int{}, waiting: map[string]int{}, enrollments: newLimiter(20, time.Minute), anchorKick: make(chan struct{}, 1)}, nil
}

// TaskKey is the public half of the key Core signs tasks with (base64), as
// agents pin it.
func (m *Module) TaskKey() string {
	return base64.StdEncoding.EncodeToString(m.taskKey.Public().(ed25519.PublicKey))
}

// fingerprint is the SHA-256 (hex) of an agent's Ed25519 identity key, as
// the agent prints it at enrolment.
func fingerprint(pub ed25519.PublicKey) string { return digest(string(pub)) }
func digest(s string) string                   { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/agents", m.list)
	private.HandleFunc("GET /api/agents/trust", m.getTrust)
	private.HandleFunc("GET /api/agents/docker-restriction", m.dockerRestriction)
	private.HandleFunc("GET /api/agents/{id}/docker-restriction", m.checkDockerRestriction)
	private.HandleFunc("PUT /api/agents/trust", m.setTrust)
	private.HandleFunc("GET /api/agents/trust-anchors", m.listAnchors)
	private.HandleFunc("POST /api/agents/trust-anchors/{id}/{action}", m.anchorAction)
	private.HandleFunc("POST /api/agents/renewals", m.renewalRequest)
	private.HandleFunc("PUT /api/agents/renew-grace", m.setRenewGrace)
	private.HandleFunc("PUT /api/agents/{id}", m.update)
	private.HandleFunc("POST /api/agents/{id}/revoke", m.revoke)
	private.HandleFunc("POST /api/agents/{id}/wake", m.wake)
	private.HandleFunc("POST /api/agents/{id}/approve", m.approve)
	private.HandleFunc("GET /api/agent-keys", m.keys)
	private.HandleFunc("POST /api/agent-keys", m.createKey)
	private.HandleFunc("DELETE /api/agent-keys/{id}", m.revokeKey)
	private.HandleFunc("POST /api/agents/install", m.createInstall)
	private.HandleFunc("POST /api/agents/install/review", m.reviewInstall)
	private.HandleFunc("POST /api/agents/{id}/options-command", m.optionsCommand)
	public.HandleFunc("GET /agent/v1/install.sh", m.serveInstallScript)
	public.HandleFunc("GET /agent/v1/install.ps1", m.serveWindowsScript)
	public.HandleFunc("GET /agent/v1/recovery-hook.sh", m.serveRecoveryHook)
	public.HandleFunc("GET /agent/v1/download/{platform}", m.serveAgentBinary)
	public.HandleFunc("POST /agent/v1/enroll", m.enroll)
	public.HandleFunc("POST /agent/v1/{action}", m.authenticated)
	public.HandleFunc("POST /agent/v1/uptime/{action}", m.uptimePost)
	public.HandleFunc("POST /agent/v1/netmesh/{action}", m.netmeshPost)
	public.HandleFunc("POST /agent/v1/images/{action}", m.imagesPost)
	public.HandleFunc("GET /agent/v1/terminal/{task}", m.terminalSocket)
	public.HandleFunc("GET /agent/v1/ca.pem", m.serveCoreCA)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT a.id,e.name,e.tags,a.last_seen,a.revoked,COALESCE((SELECT max(expires_at) FROM agent_certificates WHERE agent_id=a.id),now()),e.kind,a.mode,a.checkin_seconds,a.snapshot_at,a.transport,
 a.approved,a.pending_tags,a.fingerprint,a.purpose,a.require_mtls,a.mtls_seen,a.trust_mode,a.trust_problem,a.trust_problem_at,a.install,a.docker_restricted,a.options,a.container FROM agents a JOIN environments e ON e.id=a.id ORDER BY e.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load servers")
		return
	}
	defer rows.Close()
	reach := platform.Reaching(r, "read")
	out := []map[string]any{}
	for rows.Next() {
		var id, name string
		var tags, pendingTags []string
		var seen, expiry time.Time
		var revoked, approved, requireMTLS bool
		var kind, mode, transport, fp, purpose, trust, problem, install string
		var seconds int
		var snapshotAt, mtlsSeen, problemAt *time.Time
		var dockerRestricted *bool
		var options []string
		var container string
		if rows.Scan(&id, &name, &tags, &seen, &revoked, &expiry, &kind, &mode, &seconds, &snapshotAt, &transport, &approved, &pendingTags, &fp, &purpose, &requireMTLS, &mtlsSeen, &trust, &problem, &problemAt, &install, &dockerRestricted, &options, &container) != nil {
			platform.Error(w, 500, "Could not read servers")
			return
		}
		if !reach("server", id) {
			continue
		}
		// Asynchronous servers count as online until a check-in is overdue.
		window := 60 * time.Second
		if mode == "async" {
			window = time.Duration(seconds*2+60) * time.Second
		}
		c := connection{name: name, mode: mode}
		out = append(out, map[string]any{"id": id, "name": name, "tags": tags, "lastSeen": seen, "revoked": revoked, "online": !revoked && time.Since(seen) < window, "certificateExpires": expiry, "kind": kind, "mode": mode, "checkinSeconds": seconds, "snapshotAt": snapshotAt, "asleep": m.asleep(c, id), "transport": transport,
			"approved": approved, "pendingTags": pendingTags, "fingerprint": fp, "recovery": purpose == "recovery", "requireMtls": requireMTLS, "mtlsSeen": mtlsSeen,
			"trustMode": trust, "trustProblem": currentProblem(problem, problemAt, seen), "install": install, "dockerRestricted": dockerRestricted,
			"options": options, "method": installMethod(kind, install, container)})
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load servers")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Name string
		Tags []string
		// RequireMTLS, when given, turns on or off refusing requests
		// without the agent's client certificate once one has been seen.
		RequireMTLS *bool `json:"requireMtls"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) < 1 || len(in.Name) > 80 || !validTags(in.Tags) {
		platform.Error(w, 400, "Use a name of 1–80 characters and up to 20 tags of 40 characters")
		return
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE environments SET name=$2,tags=$3 WHERE id=$1 AND EXISTS(SELECT 1 FROM agents WHERE id=$1)`, r.PathValue("id"), in.Name, in.Tags)
	if err != nil {
		platform.Error(w, 409, "Server name must be unique")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Server not found")
		return
	}
	if in.RequireMTLS != nil {
		if _, err = m.DB.Exec(r.Context(), `UPDATE agents SET require_mtls=$2 WHERE id=$1`, r.PathValue("id"), *in.RequireMTLS); err != nil {
			platform.Error(w, 500, "Could not save the server")
			return
		}
	}
	platform.Audit(m.DB, r, "agent.update", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) revoke(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if err := m.Revoke(r.Context(), id); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	platform.Audit(m.DB, r, "agent.revoke", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Revoke ends a server's identity, its tasks and its terminals.
func (m *Module) Revoke(ctx context.Context, id string) error {
	m.controlMu.Lock()
	defer m.controlMu.Unlock()
	tag, err := m.DB.Exec(ctx, `UPDATE agents SET revoked=true WHERE id::text=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNoServer
	}
	// step-ca records the revocation too, for anything else that relies on it.
	m.reportRevoked(ctx, id)
	m.mu.Lock()
	for _, p := range m.tasks {
		if p.agent == id {
			p.cancel()
		}
	}
	m.mu.Unlock()
	// Terminals it serves end now, not when they are next used.
	m.live().CloseAgent(id, "The server's agent was revoked")
	return nil
}

// approve lets a server that enrolled with a key without auto-approval
// receive work, and gives it its key's tags. Fingerprint is what the server
// printed at enrolment (at least its first 8 hex digits); it is required
// for recovery servers, which are sent restore secrets, and checked
// whenever it is given.
func (m *Module) approve(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct{ Fingerprint string }
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not approve the server")
		return
	}
	defer tx.Rollback(r.Context())
	var fp, purpose string
	var approved, revoked bool
	if err = tx.QueryRow(r.Context(), `SELECT fingerprint,purpose,approved,revoked FROM agents WHERE id=$1 FOR UPDATE`, id).Scan(&fp, &purpose, &approved, &revoked); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if revoked {
		platform.Error(w, 409, "The server is revoked")
		return
	}
	given := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(in.Fingerprint))
	if (purpose == "recovery" || given != "") && (len(given) < 8 || fp == "" || !strings.HasPrefix(fp, given)) {
		platform.Error(w, 400, "The fingerprint does not match the one this server enrolled with; compare it with the fingerprint the server printed (at least its first 8 characters)")
		return
	}
	if !approved {
		if _, err = tx.Exec(r.Context(), `UPDATE environments e SET tags=ARRAY(SELECT DISTINCT unnest(e.tags || a.pending_tags)) FROM agents a WHERE a.id=e.id AND e.id=$1`, id); err != nil {
			platform.Error(w, 500, "Could not approve the server")
			return
		}
		if _, err = tx.Exec(r.Context(), `UPDATE agents SET approved=true,pending_tags='{}' WHERE id=$1`, id); err != nil {
			platform.Error(w, 500, "Could not approve the server")
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not approve the server")
		return
	}
	platform.Audit(m.DB, r, "agent.approve", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// RestoreJob is the restore job a recovery server's onboarding key was
// created for, or "" (any job, or not a recovery server). Restores check
// it before sending a recovery server restore secrets.
func (m *Module) RestoreJob(ctx context.Context, id string) (string, error) {
	var job string
	err := m.DB.QueryRow(ctx, `SELECT restore_job FROM agents WHERE id=$1`, id).Scan(&job)
	return job, err
}

// Approved reports whether a server may receive work: an administrator
// approved it, or its onboarding key approves servers at once.
func (m *Module) Approved(ctx context.Context, id string) bool {
	var approved bool
	return m.DB.QueryRow(ctx, `SELECT approved AND NOT revoked FROM agents WHERE id=$1`, id).Scan(&approved) == nil && approved
}

func validTags(tags []string) bool {
	if len(tags) > 20 {
		return false
	}
	for _, t := range tags {
		if len(t) > 40 {
			return false
		}
	}
	return true
}
func (m *Module) keys(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,tags,expires_at,max_uses,uses,revoked,auto_approve,server_name,server_kind,purpose,uptime,COALESCE(for_tenant,0) FROM agent_keys ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load keys")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, serverName, serverKind, purpose string
		var tags []string
		var expiry time.Time
		var max, uses int
		var revoked, autoApprove, uptime bool
		var forTenant int64
		if rows.Scan(&id, &name, &tags, &expiry, &max, &uses, &revoked, &autoApprove, &serverName, &serverKind, &purpose, &uptime, &forTenant) != nil {
			platform.Error(w, 500, "Could not read keys")
			return
		}
		out = append(out, map[string]any{"id": id, "name": name, "tags": tags, "expiresAt": expiry, "maxUses": max, "uses": uses, "revoked": revoked,
			"autoApprove": autoApprove, "serverName": serverName, "serverKind": serverKind, "purpose": purpose, "uptime": uptime, "forTenant": forTenant})
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load keys")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) createKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Name          string
		Tags          []string
		Days, MaxUses int
		// AutoApprove lets servers enrolled with the key receive work and
		// its tags at once; otherwise each waits for approval.
		AutoApprove bool
		// ServerName and ServerKind, when set, are the only server name and
		// kind (docker or kubernetes) the key enrols.
		ServerName, ServerKind string
		// Uptime makes servers the key enrols uptime vantage points.
		Uptime bool
		// ForTenant dedicates the servers the key enrols to one tenant, for
		// good; 0 is the platform's own.
		ForTenant int64
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.ServerName = strings.TrimSpace(in.Name), strings.TrimSpace(in.ServerName)
	if len(in.Name) < 1 || len(in.Name) > 80 || !validTags(in.Tags) || in.Days < 1 || in.Days > 365 || in.MaxUses < 0 {
		platform.Error(w, 400, "Use a name, valid tags, expiry of 1–365 days and nonnegative use limit")
		return
	}
	if len(in.ServerName) > 80 || !printable(in.ServerName) || (in.ServerKind != "" && in.ServerKind != "docker" && in.ServerKind != "kubernetes") {
		platform.Error(w, 400, "Use a server name of up to 80 characters and the docker or kubernetes kind")
		return
	}
	if in.ServerName != "" && in.MaxUses != 1 {
		platform.Error(w, 400, "A key for one named server enrols it once; set the use limit to 1")
		return
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	if err := m.keyTenant(r.Context(), in.ForTenant); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		platform.Error(w, 500, "Could not generate key")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(key)
	id := platform.ID()
	_, err := m.DB.Exec(r.Context(), `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses,auto_approve,server_name,server_kind,uptime,for_tenant) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11::bigint,0))`,
		id, in.Name, digest(token), in.Tags, time.Now().Add(time.Duration(in.Days)*24*time.Hour), in.MaxUses, in.AutoApprove, in.ServerName, in.ServerKind, in.Uptime, in.ForTenant)
	if err != nil {
		platform.Error(w, 500, "Could not save key")
		return
	}
	platform.Audit(m.DB, r, "agent.key.create", id, "success")
	platform.JSON(w, 201, map[string]string{"id": id, "key": token})
}
func (m *Module) revokeKey(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE agent_keys SET revoked=true WHERE id=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Key not found")
		return
	}
	platform.Audit(m.DB, r, "agent.key.revoke", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// issueBuiltIn signs a checked certificate request (DER) with the built-in
// agent authority.
func (m *Module) issueBuiltIn(id string, owner int64, der []byte) (string, string, time.Time, error) {
	req, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return "", "", time.Time{}, err
	}
	pub, ok := req.PublicKey.(ed25519.PublicKey)
	if !ok {
		return "", "", time.Time{}, errors.New("Ed25519 CSR required")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", "", time.Time{}, err
	}
	expiry := time.Now().Add(30 * 24 * time.Hour)
	if expiry.After(m.ca.NotAfter) {
		return "", "", time.Time{}, errors.New("agent CA requires replacement")
	}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: id}, NotBefore: time.Now().Add(-time.Minute), NotAfter: expiry, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if owner != 0 {
		// Which tenant the server belongs to can be read from its identity.
		template.Subject.OrganizationalUnit = []string{"tenant:" + strconv.FormatInt(owner, 10)}
	}
	der, err = x509.CreateCertificate(rand.Reader, template, m.ca, pub, m.key)
	return base64.StdEncoding.EncodeToString(der), serial.String(), expiry, err
}
func (m *Module) enroll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in agentprotocol.Enrollment
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Key) != 43 || len(in.Name) < 1 || len(in.Name) > 80 {
		platform.Error(w, 400, "Enrollment requires a key and server name")
		return
	}
	// Control and bidirectional characters (Unicode format characters are
	// not printable) could disguise which server an operator approves
	// (Security 18).
	if !printable(in.Name) {
		platform.Error(w, 400, "The server name may contain only printable characters")
		return
	}
	if m.enrollments != nil && !m.enrollments.allow(platform.ClientIP(r), time.Now()) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many enrolment attempts from this address; try again in a minute")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Enrollment unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	// The key is checked (and a use taken, returned on any later failure by
	// the rollback) before Core signs anything.
	var keyID, serverName, serverKind, purpose, restoreJob, profile, replaces string
	var tags []string
	var autoApprove, uptime, hostManagement bool
	var owner int64
	err = tx.QueryRow(r.Context(), `UPDATE agent_keys SET uses=uses+1 WHERE digest=$1 AND NOT revoked AND expires_at>now() AND (max_uses=0 OR uses<max_uses)
 RETURNING id,tags,auto_approve,server_name,server_kind,purpose,restore_job,uptime,profile,replaces,COALESCE(for_tenant,0),host_management`, digest(in.Key)).Scan(&keyID, &tags, &autoApprove, &serverName, &serverKind, &purpose, &restoreJob, &uptime, &profile, &replaces, &owner, &hostManagement)
	if err != nil {
		platform.Error(w, 401, "Enrollment key is invalid, expired, revoked or exhausted")
		return
	}
	kind := "docker"
	if in.Kind == "kubernetes" {
		kind = "kubernetes"
	}
	if (serverName != "" && in.Name != serverName) || (serverKind != "" && kind != serverKind) {
		platform.Error(w, 403, "This enrollment key is for another server name or kind")
		return
	}
	id := platform.ID()
	if replaces != "" {
		// The Server keeps its ID, and with it its Stacks, history and
		// permissions; its earlier identity ends below.
		id = replaces
		if err = tx.QueryRow(r.Context(), `SELECT COALESCE(for_tenant,0) FROM agents WHERE id::text=$1`, id).Scan(&owner); err != nil {
			platform.Error(w, 409, "The Server this key was made for is gone or was revoked")
			return
		}
	}
	is, err := m.issue(r.Context(), id, owner, in.CSR)
	if errors.Is(err, ErrIssuerUnavailable) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 503, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 400, "Invalid certificate request")
		return
	}
	cert := is.cert
	fp := ""
	if der, e := base64.StdEncoding.DecodeString(cert); e == nil {
		if c, e := x509.ParseCertificate(der); e == nil {
			if pub, ok := c.PublicKey.(ed25519.PublicKey); ok {
				fp = fingerprint(pub)
			}
		}
	}
	// Until approved, a server gets no tags (so no tag-matched work) and
	// only read requests (see start). Recovery servers always wait: they are
	// sent restore secrets.
	approved := autoApprove && purpose != "recovery"
	envTags, pendingTags := tags, []string{}
	if !approved {
		envTags, pendingTags = []string{}, tags
	}
	if replaces != "" {
		if err := replaceIdentity(r.Context(), tx, id, in.Name, fp); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	} else if err = m.freeName(r.Context(), tx, &in.Name, owner); err != nil {
		platform.Error(w, 500, "Could not enroll server")
		return
	} else if _, err = tx.Exec(r.Context(), `INSERT INTO environments(id,name,endpoint,tags,kind) VALUES($1,$2,$3,$4,$5)`, id, in.Name, "agent://"+id, envTags, kind); err != nil {
		platform.Error(w, 409, "Server name already exists; use a unique name")
		return
	} else if _, err = tx.Exec(r.Context(), `INSERT INTO agents(id,approved,pending_tags,fingerprint,purpose,restore_job,profile,for_tenant) VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8::bigint,0))`, id, approved, pendingTags, fp, purpose, restoreJob, profile, owner); err != nil {
		platform.Error(w, 500, "Could not enroll server")
		return
	}
	if owner != 0 && replaces == "" {
		err := errors.New("tenants are not available")
		if m.BindTenant != nil {
			err = m.BindTenant(r.Context(), tx, id, in.Name, tenant.ID(owner))
		}
		var refused *TenantRefused
		if errors.As(err, &refused) {
			platform.Error(w, 403, refused.Reason)
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "A tenant's server could not be enrolled", "tenant", owner, "error", err)
			platform.Error(w, 500, "Could not enroll server")
			return
		}
	}
	// A key with the uptime capability makes the server a vantage point;
	// a server waiting for approval still gets no uptime plan (see start).
	if uptime && m.EnableVantage != nil {
		if err = m.EnableVantage(r.Context(), tx, id); err != nil {
			platform.Error(w, 500, "Could not enroll server")
			return
		}
	}
	// The switch alone gives nothing: until approved, the server gets no work.
	if hostManagement && m.EnableHost != nil {
		if err = m.EnableHost(r.Context(), tx, id); err != nil {
			platform.Error(w, 500, "Could not enroll server")
			return
		}
	}
	if m.OnEnroll != nil && replaces == "" {
		if err = m.OnEnroll(r.Context(), tx, id, keyID); err != nil {
			platform.Error(w, 500, "Could not enroll server")
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO agent_certificates(serial,agent_id,expires_at,issuer,anchors,issued_at,for_tenant) VALUES($1,$2,$3,$4,$5,now(),NULLIF($6::bigint,0))`, is.serial, id, is.expiry, is.issuer, is.anchors, owner); err != nil {
		platform.Error(w, 500, "Could not save certificate")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'agent.enroll',$2,'success')`, "enrollment-key:"+keyID, id); err != nil {
		platform.Error(w, 500, "Could not record enrollment")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Enrollment unavailable")
		return
	}
	platform.JSON(w, 201, agentprotocol.Identity{ID: id, Certificate: cert, CoreCA: m.coreCA(r.Context()), TaskKey: m.TaskKey()})
}

// coreCA is the authority agents should trust for Core, or "".
func (m *Module) coreCA(ctx context.Context) string {
	if m.CoreCA == nil {
		return ""
	}
	return m.CoreCA(ctx)
}

// serveCoreCA serves Core's certificate authority to install commands and
// agents started with -ca-fingerprint, which check its fingerprint before
// trusting it. It is public data. 404 when Core's certificate is publicly
// trusted, so there is nothing to pin.
func (m *Module) serveCoreCA(w http.ResponseWriter, r *http.Request) {
	ca := m.coreCA(r.Context())
	if ca == "" {
		platform.Error(w, 404, "Core's certificate is trusted by public authorities; no authority to pin")
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(ca))
}

// ClientCAs are the authorities agent certificates chain to (the active
// trust anchors, intermediates included), for verifying
// them in TLS handshakes.
func (m *Module) ClientCAs() *x509.CertPool {
	return m.anchorSet().client
}
