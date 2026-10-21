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
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

type Module struct {
	DB *pgxpool.Pool
	// Live holds the terminal sockets agents serve, and terminals they
	// carry, so revoking an agent closes them; nil uses platform.Live.
	Live      *platform.Registry
	ca        *x509.Certificate
	key       ed25519.PrivateKey
	mu        sync.Mutex
	controlMu sync.Mutex // Serializes revocation with new request registration.
	tasks     map[string]*pending
	Vault     *platform.Vault
	// polls and activity track asynchronous agents: the last long poll and
	// the last time Core had work for them.
	polls, activity map[string]time.Time
	// AwakeGrace and IdleSleep are shortened in tests.
	AwakeGrace, IdleSleep time.Duration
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
	// Uptime answers uptime agents' posts; nil refuses them.
	Uptime UptimeHandler
}

const schema = `
CREATE TABLE IF NOT EXISTS agent_ca (singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), certificate text NOT NULL, secret text NOT NULL);
CREATE TABLE IF NOT EXISTS agent_keys (id uuid PRIMARY KEY,name text NOT NULL,digest text UNIQUE NOT NULL,tags text[] NOT NULL,expires_at timestamptz NOT NULL,max_uses integer NOT NULL,uses integer NOT NULL DEFAULT 0,revoked boolean NOT NULL DEFAULT false);
CREATE TABLE IF NOT EXISTS agents (id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,last_seen timestamptz NOT NULL DEFAULT now(),revoked boolean NOT NULL DEFAULT false);
CREATE TABLE IF NOT EXISTS agent_certificates (serial text PRIMARY KEY,agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,expires_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS agent_nonces (nonce text PRIMARY KEY,expires_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS agent_nonce_expiry ON agent_nonces(expires_at);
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
`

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
		template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "WeManageIt agent CA"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
		der, e := x509.CreateCertificate(rand.Reader, template, template, pub, key)
		if e != nil {
			return nil, e
		}
		encoded = base64.StdEncoding.EncodeToString(der)
		secret = vault.Seal(base64.StdEncoding.EncodeToString(key))
		if _, err = tx.Exec(ctx, `INSERT INTO agent_ca(certificate,secret) VALUES($1,$2)`, encoded, secret); err != nil {
			return nil, err
		}
	} else if err = tx.QueryRow(ctx, `SELECT certificate,secret FROM agent_ca`).Scan(&encoded, &secret); err != nil {
		return nil, err
	}
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	raw, err := vault.Open(secret)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid agent CA key")
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, ca: ca, key: ed25519.PrivateKey(key), tasks: map[string]*pending{}, polls: map[string]time.Time{}, activity: map[string]time.Time{}}, nil
}
func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/agents", m.list)
	private.HandleFunc("PUT /api/agents/{id}", m.update)
	private.HandleFunc("POST /api/agents/{id}/revoke", m.revoke)
	private.HandleFunc("POST /api/agents/{id}/wake", m.wake)
	private.HandleFunc("GET /api/agent-keys", m.keys)
	private.HandleFunc("POST /api/agent-keys", m.createKey)
	private.HandleFunc("DELETE /api/agent-keys/{id}", m.revokeKey)
	private.HandleFunc("POST /api/agents/install", m.createInstall)
	public.HandleFunc("GET /agent/v1/install.sh", m.serveInstallScript)
	public.HandleFunc("GET /agent/v1/recovery-hook.sh", m.serveRecoveryHook)
	public.HandleFunc("GET /agent/v1/download/{platform}", m.serveAgentBinary)
	public.HandleFunc("POST /agent/v1/enroll", m.enroll)
	public.HandleFunc("POST /agent/v1/{action}", m.authenticated)
	public.HandleFunc("POST /agent/v1/uptime/{action}", m.uptimePost)
	public.HandleFunc("GET /agent/v1/terminal/{task}", m.terminalSocket)
	public.HandleFunc("GET /agent/v1/ca.pem", m.serveCoreCA)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT a.id,e.name,e.tags,a.last_seen,a.revoked,COALESCE((SELECT max(expires_at) FROM agent_certificates WHERE agent_id=a.id),now()),e.kind,a.mode,a.checkin_seconds,a.snapshot_at,a.transport FROM agents a JOIN environments e ON e.id=a.id ORDER BY e.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load servers")
		return
	}
	defer rows.Close()
	reach := platform.Reaching(r, "read")
	out := []map[string]any{}
	for rows.Next() {
		var id, name string
		var tags []string
		var seen, expiry time.Time
		var revoked bool
		var kind, mode, transport string
		var seconds int
		var snapshotAt *time.Time
		if rows.Scan(&id, &name, &tags, &seen, &revoked, &expiry, &kind, &mode, &seconds, &snapshotAt, &transport) != nil {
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
		out = append(out, map[string]any{"id": id, "name": name, "tags": tags, "lastSeen": seen, "revoked": revoked, "online": !revoked && time.Since(seen) < window, "certificateExpires": expiry, "kind": kind, "mode": mode, "checkinSeconds": seconds, "snapshotAt": snapshotAt, "asleep": m.asleep(c, id), "transport": transport})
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
	platform.Audit(m.DB, r, "agent.update", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) revoke(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	m.controlMu.Lock()
	defer m.controlMu.Unlock()
	tag, err := m.DB.Exec(r.Context(), `UPDATE agents SET revoked=true WHERE id=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Server not found")
		return
	}
	m.mu.Lock()
	for _, p := range m.tasks {
		if p.agent == id {
			p.cancel()
		}
	}
	m.mu.Unlock()
	// Terminals it serves end now, not when they are next used.
	m.live().CloseAgent(id, "The server's agent was revoked")
	platform.Audit(m.DB, r, "agent.revoke", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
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
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,tags,expires_at,max_uses,uses,revoked FROM agent_keys ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load keys")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name string
		var tags []string
		var expiry time.Time
		var max, uses int
		var revoked bool
		if rows.Scan(&id, &name, &tags, &expiry, &max, &uses, &revoked) != nil {
			platform.Error(w, 500, "Could not read keys")
			return
		}
		out = append(out, map[string]any{"id": id, "name": name, "tags": tags, "expiresAt": expiry, "maxUses": max, "uses": uses, "revoked": revoked})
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
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) < 1 || len(in.Name) > 80 || !validTags(in.Tags) || in.Days < 1 || in.Days > 365 || in.MaxUses < 0 {
		platform.Error(w, 400, "Use a name, valid tags, expiry of 1–365 days and nonnegative use limit")
		return
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		platform.Error(w, 500, "Could not generate key")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(key)
	id := platform.ID()
	_, err := m.DB.Exec(r.Context(), `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses) VALUES($1,$2,$3,$4,$5,$6)`, id, in.Name, digest(token), in.Tags, time.Now().Add(time.Duration(in.Days)*24*time.Hour), in.MaxUses)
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
func (m *Module) issue(id, csr string) (string, string, time.Time, error) {
	der, err := base64.StdEncoding.DecodeString(csr)
	if err != nil {
		return "", "", time.Time{}, err
	}
	req, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return "", "", time.Time{}, err
	}
	if err = req.CheckSignature(); err != nil {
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
	id := platform.ID()
	cert, serial, expiry, err := m.issue(id, in.CSR)
	if err != nil {
		platform.Error(w, 400, "Invalid certificate request")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Enrollment unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var keyID string
	var tags []string
	err = tx.QueryRow(r.Context(), `UPDATE agent_keys SET uses=uses+1 WHERE digest=$1 AND NOT revoked AND expires_at>now() AND (max_uses=0 OR uses<max_uses) RETURNING id,tags`, digest(in.Key)).Scan(&keyID, &tags)
	if err != nil {
		platform.Error(w, 401, "Enrollment key is invalid, expired, revoked or exhausted")
		return
	}
	kind := "docker"
	if in.Kind == "kubernetes" {
		kind = "kubernetes"
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO environments(id,name,endpoint,tags,kind) VALUES($1,$2,$3,$4,$5)`, id, in.Name, "agent://"+id, tags, kind); err != nil {
		platform.Error(w, 409, "Server name already exists; use a unique name")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO agents(id) VALUES($1)`, id); err != nil {
		platform.Error(w, 500, "Could not enroll server")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO agent_certificates VALUES($1,$2,$3)`, serial, id, expiry); err != nil {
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
	platform.JSON(w, 201, agentprotocol.Identity{ID: id, Certificate: cert, CoreCA: m.coreCA(r.Context())})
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

// ClientCAs is the authority that signs agent certificates, for verifying
// them in TLS handshakes.
func (m *Module) ClientCAs() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(m.ca)
	return p
}
