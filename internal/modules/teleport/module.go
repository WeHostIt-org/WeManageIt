// Package teleport connects WeManageIt to existing Teleport clusters, an
// opt-in access path beside Host Shell and container terminals: Teleport
// nodes are matched to Servers, Server terminals can run through Teleport's
// proxy as the signed-in user, pending access requests become Approvals,
// and Teleport's audit log reaches Audit and Observe. Nothing runs until an
// administrator connects a cluster, and every other feature keeps working
// while one is down. See docs/design/teleport.md.
package teleport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/puddle/v2"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	tp "wemanageit/internal/teleport"
)

const schema = `
CREATE TABLE IF NOT EXISTS teleport_connections(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, proxy_addr text NOT NULL,
 identity_mode text NOT NULL CHECK(identity_mode IN ('tbot','file')), identity_path text NOT NULL DEFAULT '', identity_sealed text NOT NULL DEFAULT '',
 approval_workspace uuid NOT NULL,
 use_servers boolean NOT NULL DEFAULT false, use_terminals boolean NOT NULL DEFAULT false,
 use_requests boolean NOT NULL DEFAULT false, use_events boolean NOT NULL DEFAULT false,
 connect_as text NOT NULL DEFAULT 'user' CHECK(connect_as IN ('user','wemanageit','both')),
 user_mapping text NOT NULL DEFAULT 'email' CHECK(user_mapping IN ('username','email')),
 service_logins text[] NOT NULL DEFAULT '{}', default_approvers text[] NOT NULL DEFAULT '{}',
 audit_level text NOT NULL DEFAULT 'curated' CHECK(audit_level IN ('curated','all','none')),
 cluster text NOT NULL DEFAULT '', version text NOT NULL DEFAULT '', identity_user text NOT NULL DEFAULT '', identity_expires timestamptz,
 checks jsonb NOT NULL DEFAULT '{}', checked_at timestamptz, healthy_at timestamptz, last_error text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 disconnected_at timestamptz, disconnected_by text NOT NULL DEFAULT '');
-- Teleport nodes and the Server each is matched to (server_id '' when
-- none); manual keeps an administrator's choice over automatic matching.
CREATE TABLE IF NOT EXISTS teleport_nodes(connection uuid NOT NULL REFERENCES teleport_connections(id), node_id text NOT NULL,
 hostname text NOT NULL DEFAULT '', addr text NOT NULL DEFAULT '', version text NOT NULL DEFAULT '', sub_kind text NOT NULL DEFAULT '',
 labels jsonb NOT NULL DEFAULT '{}', server_id text NOT NULL DEFAULT '',
 match text NOT NULL DEFAULT 'none' CHECK(match IN ('label','hostname','address','manual','ambiguous','none')),
 manual boolean NOT NULL DEFAULT false, candidates integer NOT NULL DEFAULT 0,
 first_seen timestamptz NOT NULL DEFAULT now(), last_seen timestamptz NOT NULL DEFAULT now(), gone_at timestamptz,
 PRIMARY KEY(connection, node_id));
CREATE INDEX IF NOT EXISTS teleport_nodes_server ON teleport_nodes(server_id) WHERE server_id<>'';
-- Who approves access requests: the first rule whose match (a glob over
-- the requested roles and resources) fits names the workspace groups.
CREATE TABLE IF NOT EXISTS teleport_rules(id uuid PRIMARY KEY, connection uuid NOT NULL REFERENCES teleport_connections(id),
 position integer NOT NULL, match text NOT NULL, groups text[] NOT NULL, suggested_only boolean NOT NULL DEFAULT false);
-- Access requests mirrored as Approvals, and answers still to apply in
-- Teleport (apply_state pending, retried at next_at).
CREATE TABLE IF NOT EXISTS teleport_requests(connection uuid NOT NULL REFERENCES teleport_connections(id), request_id text NOT NULL,
 user_name text NOT NULL, state text NOT NULL, suggested text[] NOT NULL DEFAULT '{}', suggested_only boolean NOT NULL DEFAULT false,
 approval_id uuid, apply_state text NOT NULL DEFAULT '' CHECK(apply_state IN ('','pending','applied','failed','conflict')),
 apply_approve boolean NOT NULL DEFAULT false, apply_reason text NOT NULL DEFAULT '', applied_by text NOT NULL DEFAULT '',
 attempts integer NOT NULL DEFAULT 0, next_at timestamptz, last_error text NOT NULL DEFAULT '',
 expires_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(connection, request_id));
-- Where reading Teleport's audit log continues: from from_time, skipping
-- the events already read at that time (recent).
CREATE TABLE IF NOT EXISTS teleport_event_cursor(connection uuid PRIMARY KEY REFERENCES teleport_connections(id),
 from_time timestamptz NOT NULL, recent text[] NOT NULL DEFAULT '{}', last_event_at timestamptz, read_total bigint NOT NULL DEFAULT 0,
 updated_at timestamptz NOT NULL DEFAULT now());
-- Teleport sessions on nodes, from session.start and session.end.
CREATE TABLE IF NOT EXISTS teleport_sessions(connection uuid NOT NULL REFERENCES teleport_connections(id), session_id text NOT NULL,
 node_id text NOT NULL DEFAULT '', server_id text NOT NULL DEFAULT '', user_name text NOT NULL DEFAULT '', login text NOT NULL DEFAULT '',
 impersonator text NOT NULL DEFAULT '', terminal_id text NOT NULL DEFAULT '', started_at timestamptz NOT NULL, ended_at timestamptz,
 PRIMARY KEY(connection, session_id));
CREATE INDEX IF NOT EXISTS teleport_sessions_server ON teleport_sessions(server_id, started_at DESC);
`

// Purpose an uploaded identity file is sealed for.
const identityPurpose = "teleport.identity"

// ServerFacts is what node matching knows of a Server: its name, the
// host names (hostname, FQDN) and addresses the inventory has for it.
type ServerFacts struct {
	ID, Name  string
	Hostnames []string
	Addresses []string
}

// Log is one Observe log line about a Teleport event.
type Log struct {
	T        time.Time
	Labels   map[string]string
	Severity string
	Body     string
}

// Module is the Teleport integration.
type Module struct {
	DB        *pgxpool.Pool
	Vault     *platform.Vault
	Approvals *approvals.Module
	// StepUp asks for a recent sign-in before connection changes.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Connect opens a cluster with an identity file; tests replace it.
	Connect func(ctx context.Context, proxyAddr, identity string) (tp.Cluster, error)
	// Servers lists the Servers nodes may match.
	Servers func(ctx context.Context) ([]ServerFacts, error)
	// Write sends Teleport events to Observe logs as source, labelled with
	// the Server (environment) they happened on, or "".
	Write func(ctx context.Context, source, environment string, logs []Log) error
	// Raise and Resolve open and close Core alerts (instance health).
	Raise   func(ctx context.Context, key, level, title, message string) error
	Resolve func(ctx context.Context, key, message string) error

	mu      sync.Mutex
	clients map[string]*client
	// opened are Teleport terminals waiting for their session.start, and
	// sessions the Teleport session IDs found for terminals.
	opened   map[string]opened
	sessions map[string]string
	// due is when each connection's periodic work runs next.
	due  map[string]map[string]time.Time
	kick chan struct{}
}

type client struct {
	key string
	c   tp.Cluster
}

type opened struct {
	connection, node, login, user string
	at                            time.Time
}

// New creates the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.teleport.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Connect: tp.Connect, clients: map[string]*client{}, opened: map[string]opened{}, sessions: map[string]string{},
		due: map[string]map[string]time.Time{}, kick: make(chan struct{}, 1)}, nil
}

// The identity file is write-only: the audit trail stores it redacted.
var (
	_ = platform.AuditSecrets("POST /api/teleport/connections", "identity")
	_ = platform.AuditSecrets("PUT /api/teleport/connections/{id}", "identity")
)

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/teleport/connections", m.listConnections)
	mux.HandleFunc("POST /api/teleport/connections", m.createConnection)
	mux.HandleFunc("GET /api/teleport/connections/{id}", m.getConnection)
	mux.HandleFunc("PUT /api/teleport/connections/{id}", m.updateConnection)
	mux.HandleFunc("POST /api/teleport/connections/{id}/{action}", m.connectionAction)
	mux.HandleFunc("GET /api/teleport/connections/{id}/nodes", m.listNodes)
	mux.HandleFunc("PUT /api/teleport/connections/{id}/nodes/{node}", m.mapNode)
	mux.HandleFunc("DELETE /api/teleport/connections/{id}/nodes/{node}", m.unmapNode)
	mux.HandleFunc("GET /api/teleport/connections/{id}/rules", m.listRules)
	mux.HandleFunc("PUT /api/teleport/connections/{id}/rules", m.saveRules)
	mux.HandleFunc("GET /api/teleport/setup", m.setup)
	mux.HandleFunc("GET /api/teleport/approvals/{id}", m.approvalStatus)
	mux.HandleFunc("GET /api/servers/{id}/teleport", m.serverAccess)
	mux.HandleFunc("GET /api/servers/{id}/teleport/logins", m.serverLogins)
}

// RegisterApprovals lets the approvals module decide who may answer
// Teleport access requests and tell this module when one is answered.
func (m *Module) RegisterApprovals(a *approvals.Module) {
	m.Approvals = a
	a.RegisterKind(approvalKind, approvals.Kind{StepUp: true, Permit: m.permitApproval, Resolved: m.approvalResolved})
}

// identity reads a connection's identity file: tbot's output file, read
// each time so renewals are picked up, or the sealed upload.
func (m *Module) identity(c Connection) (string, error) {
	if c.IdentityMode == "tbot" {
		info, err := os.Stat(c.IdentityPath)
		if err != nil {
			return "", errors.New("Core cannot read tbot's identity file at " + c.IdentityPath + "; check tbot's output and the volume Core shares with it")
		}
		if info.Size() > 1<<20 {
			return "", errors.New("The file at " + c.IdentityPath + " is not a Teleport identity file")
		}
		raw, err := os.ReadFile(c.IdentityPath)
		if err != nil {
			return "", errors.New("Core cannot read tbot's identity file at " + c.IdentityPath)
		}
		return string(raw), nil
	}
	if c.identitySealed == "" {
		return "", errors.New("Upload an identity file for " + c.Name)
	}
	plain, _, err := m.Vault.OpenFor(identityPurpose, c.ID, c.identitySealed)
	if err != nil {
		return "", errors.New("Core could not open the stored identity file; upload it again")
	}
	return plain, nil
}

// cluster returns a client for a connection, made again when its proxy
// or identity changes (tbot renews the file about every 20 minutes).
func (m *Module) cluster(ctx context.Context, c Connection) (tp.Cluster, error) {
	id, err := m.identity(c)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(c.ProxyAddress + "\x00" + id))
	key := hex.EncodeToString(sum[:])
	m.mu.Lock()
	cached := m.clients[c.ID]
	m.mu.Unlock()
	if cached != nil && cached.key == key {
		return cached.c, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cl, err := m.Connect(cctx, c.ProxyAddress, id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if old := m.clients[c.ID]; old != nil {
		go old.c.Close()
	}
	m.clients[c.ID] = &client{key: key, c: cl}
	m.mu.Unlock()
	return cl, nil
}

// drop forgets a connection's client.
func (m *Module) drop(id string) {
	m.mu.Lock()
	old := m.clients[id]
	delete(m.clients, id)
	m.mu.Unlock()
	if old != nil {
		old.c.Close()
	}
}

func (m *Module) wake() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// publish tells open views that path changed.
func (m *Module) publish(ctx context.Context, paths ...string) {
	for _, p := range paths {
		if err := live.Publish(ctx, m.DB, p); err != nil {
			slog.ErrorContext(ctx, "Teleport: could not publish a live update", "path", p, "error", err)
		}
	}
}

// Intervals of the background work, per connection.
const (
	healthEvery   = time.Minute
	checksEvery   = 10 * time.Minute
	nodesEvery    = 5 * time.Minute
	requestsEvery = 15 * time.Second
	eventsEvery   = 15 * time.Second
	tick          = 5 * time.Second
)

// Run is the active Core's loop: health, node matching, access requests,
// answers to apply and the audit log, for each connected cluster.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if !m.Step(ctx) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.kick:
		}
	}
}

// Step runs whatever is due for every connection once; tests call it.
// It reports false once the database is closed, when the loop ends.
func (m *Module) Step(ctx context.Context) bool {
	list, err := m.connections(ctx, true)
	if errors.Is(err, puddle.ErrClosedPool) {
		return false
	}
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "Teleport: could not list connections", "error", err)
		}
		return true
	}
	for _, c := range list {
		m.step(ctx, c)
	}
	return true
}

// dueNow reports whether job is due for connection id and schedules it.
func (m *Module) dueNow(id, job string, every time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.due[id] == nil {
		m.due[id] = map[string]time.Time{}
	}
	if time.Now().Before(m.due[id][job]) {
		return false
	}
	m.due[id][job] = time.Now().Add(every)
	return true
}

// soon makes job run at the next step.
func (m *Module) soon(id string, jobs ...string) {
	m.mu.Lock()
	for _, job := range jobs {
		if m.due[id] != nil {
			delete(m.due[id], job)
		}
	}
	m.mu.Unlock()
	m.wake()
}

func (m *Module) step(ctx context.Context, c Connection) {
	if m.dueNow(c.ID, "health", healthEvery) {
		m.health(ctx, c, m.dueNow(c.ID, "checks", checksEvery))
		if fresh, err := m.load(ctx, c.ID); err == nil {
			c = fresh
		}
	}
	if c.HealthyAt == nil || c.LastError != "" {
		return
	}
	if (c.UseServers || c.UseTerminals) && m.dueNow(c.ID, "nodes", nodesEvery) {
		m.syncNodes(ctx, c)
	}
	if c.UseRequests {
		if m.dueNow(c.ID, "requests", requestsEvery) {
			m.syncRequests(ctx, c)
		}
		m.applyDue(ctx, c)
	}
	if c.UseEvents && m.dueNow(c.ID, "events", eventsEvery) {
		m.readEvents(ctx, c)
	}
}
