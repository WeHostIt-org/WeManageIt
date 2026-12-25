// Package remote is Remote Access's connection catalogue and launcher
// (docs/REMOTE-ACCESS.md). A connection is a target (an agent-managed
// server, or a host reached through one as its bastion), a protocol and a
// Credential reference; Core never stores or shows a secret here.
//
// Every agent-managed server has an automatic SSH connection in the
// Servers folder. Saved connections live in folders, carry tags, and can
// be starred per person. Launching one opens a Server terminal through
// the terminals module, so the Terminal permission, the server's
// restrictions, terminal settings, step-up and the terminal.create audit
// all apply as they do for any terminal; Connect access (remote.connect,
// granted here per connection or folder) is checked on top, and every
// launch is audited as remote.connection.launch.
//
// Every table is tenant-owned (internal/tenancy/registry.go) and queries
// filter by the request's tenant. Remote Access is closed inside tenants,
// like Terminals.
package remote

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
	"wemanageit/internal/terminal"
)

// The protocols a connection may use. RA1 launches SSH; the others are
// catalogued now and launch in later phases (RA4 and RA5).
// tcp (a port forward) has no default port: the connection names one.
var protocols = map[string]int{"ssh": 22, "sftp": 22, "rdp": 3389, "vnc": 5900, "telnet": 23, "tcp": 0}

// Launchable reports whether this version can launch a protocol.
func Launchable(protocol string) bool {
	return protocol == "ssh" || protocol == "rdp" || protocol == "vnc" || protocol == "sftp" || protocol == "tcp"
}

// ServersFolder is the automatic folder of every agent-managed server's
// SSH connection. Connect access granted on it covers all of them.
const ServersFolder = "servers"

// inventoryPrefix starts the ID of a server's automatic connection.
const inventoryPrefix = "server:"

// Module serves the catalogue.
type Module struct {
	DB *pgxpool.Pool
	// Principals are a person's principal names (user:<id>, the Everyone
	// group and their groups): auth.Module.PrincipalsChecked. A failed
	// lookup is an error: a group can take access away through a policy,
	// so a shorter list is never used in its place.
	Principals func(ctx context.Context, userID string) ([]string, error)
	// Permits re-checks a resource grant such as
	// server:<id>:execute:terminal: auth.Module.Permits.
	Permits func(ctx context.Context, userID, grant string) bool
	// Jump connects through a server's agent to a host on its network:
	// agents.Module.Jump.
	Jump func(ctx context.Context, agentID, host string, port int) (net.Conn, error)
	// Assist finds an active assistance session of the person (assist.go),
	// with its password only as Open needs it; Tunnel reaches a port on an
	// agent's own loopback: agents.Module.Tunnel.
	Assist func(ctx context.Context, u platform.User, id string) (Assistance, bool, error)
	Tunnel func(ctx context.Context, agentID string, port int) (net.Conn, error)
	// Wake sends a Wake-on-LAN packet for a MAC address on a server's
	// networks through its agent: agents.Module.WakeOnLAN.
	Wake func(ctx context.Context, agentID, mac string) ([]string, error)
	// Calendar is the Change Calendar (changes.Module): the windows a
	// policy may use as its hours, and the freezes that may close
	// connections. Nil: a policy naming windows is closed, and one closing
	// for freezes refuses (fail closed).
	Calendar Calendar
	// Gateways lists the installed guacd add-ons graphical sessions may use:
	// addons.Module.Gateways.
	Gateways func(ctx context.Context) ([]Gateway, error)
	// Resources and Service read a connection's Credential as the person
	// launching it, and record the use: the connresources module.
	Resources credentials.Resources
	Service   credentials.Service
	// Now is the clock; tests replace it.
	Now func() time.Time
	// Running, Terminate and Watch reach live terminals (terminals.Module):
	// whether one is open, ending one, and watching one read only.
	Running   func(terminalID string) bool
	Terminate func(terminalID, reason string) bool
	Watch     func(w http.ResponseWriter, r *http.Request, terminalID string, check func(context.Context) error, started func() error, feed func() (terminals.WatchFeed, error))
	// Invite, Uninvite, Typing and Typists share typing in a live terminal
	// session (terminals.Module): letting a person type, taking it back,
	// whether a person types now, and who may.
	Invite   func(terminalID, ownerID string, t terminals.Typist) error
	Uninvite func(terminalID, ownerID, userID string) error
	Typing   func(terminalID, userID string) bool
	Typists  func(terminalID string) []terminals.Typist
	// Backend finds the caller's own files or forward session
	// (terminals.Module.Backend), and Scanner checks downloads for malware
	// when a policy asks (docs.Module).
	Backend func(terminalID, ownerID string) (terminal.Session, func(), bool)
	Scanner Scanner
	// Secure is set when Core serves HTTPS (WebSocket origin checks).
	Secure bool
	// Teleport lists Teleport sessions for the Sessions page; nil lists none.
	Teleport TeleportSessions
	// CoreID names this Core among the replicas sharing the database
	// (replicas.Module.ID); sessions record the Core that runs them.
	CoreID func() string
	// Approvals answers access requests (RegisterApprovals); nil refuses
	// them.
	Approvals *approvals.Module
	// Notify delivers a one-time alert, such as a break-glass use
	// (alerts.Module.Notify); called outside any database transaction.
	Notify func(ctx context.Context, e alerts.Event) error
	// StepUp asks for a recent sign-in in a browser or desktop session
	// (auth.Module.Recent): break-glass needs one, and refuses API keys
	// and AI clients.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// gates caches people's access for live checks (liveGate).
	gateMu sync.Mutex
	gates  map[string]cachedGate
	// vault seals recordings (UseVault); nil when Core has no master key,
	// and then nothing is recorded.
	vault *platform.Vault
	// tenantCols remembers other modules' tables that have tenant_id.
	tenantCols sync.Map

	// live holds the terminals this Core runs (follow); watchers counts
	// each person's watches.
	liveMu   sync.Mutex
	live     map[string]*recording
	watchers map[string]int
	// desktops are the graphical sessions this Core runs, for watchers.
	desktops map[string]*liveDesktop
}

func (m *Module) coreID() string {
	if m.CoreID != nil {
		return m.CoreID()
	}
	return ""
}

// UseVault lets the module seal recordings with keys derived from Core's
// master key.
func (m *Module) UseVault(v *platform.Vault) error {
	if v == nil {
		return errors.New("no master key")
	}
	m.vault = v
	return nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// The module's tables, all tenant-owned.
var tables = []string{"remote_connection_folders", "remote_connections", "remote_connection_access", "remote_favourites",
	"remote_sessions", "remote_recordings", "remote_recording_chunks", "remote_recording_shares", "remote_recording_settings",
	"remote_policies", "remote_access_settings", "remote_access_requests", "remote_gateway_settings"}

const schema = `
CREATE TABLE IF NOT EXISTS remote_connection_folders(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,
 parent_id uuid REFERENCES remote_connection_folders(id) ON DELETE RESTRICT,created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS remote_connections(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,
 folder_id uuid REFERENCES remote_connection_folders(id) ON DELETE RESTRICT,
 protocol text NOT NULL CHECK(protocol IN ('ssh','sftp','rdp','vnc','telnet')),
 environment_id text NOT NULL,host text NOT NULL DEFAULT '',port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),
 login text NOT NULL DEFAULT '',workspace_id text NOT NULL DEFAULT '',credential_id text NOT NULL DEFAULT '',
 tags text[] NOT NULL DEFAULT '{}',description text NOT NULL DEFAULT '',created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS remote_connections_environment ON remote_connections(environment_id);
CREATE TABLE IF NOT EXISTS remote_connection_access(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 scope text NOT NULL CHECK(scope IN ('connection','folder')),scope_id text NOT NULL,principal text NOT NULL,
 created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS remote_favourites(user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 connection_id text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
` + recordingSchema + accessSchema + gatewaySchema

// accessSchema is RA3's: access policies, the access request settings,
// requests (approved ones are time-boxed grants; break-glass uses are
// requests too) and what access reviews keep on standing grants
// (docs/REMOTE-ACCESS.md, "Access policies").
const accessSchema = `
CREATE TABLE IF NOT EXISTS remote_policies(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,description text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT true,principals text[] NOT NULL DEFAULT '{}',connections text[] NOT NULL DEFAULT '{}',folders text[] NOT NULL DEFAULT '{}',
 tags text[] NOT NULL DEFAULT '{}',days integer[] NOT NULL DEFAULT '{}',start_minute integer NOT NULL DEFAULT 0 CHECK(start_minute BETWEEN 0 AND 1439),
 end_minute integer NOT NULL DEFAULT 0 CHECK(end_minute BETWEEN 0 AND 1439),time_zone text NOT NULL DEFAULT 'UTC',protocols text[] NOT NULL DEFAULT '{}',
 clipboard boolean NOT NULL DEFAULT false,clipboard_kb integer NOT NULL DEFAULT 0 CHECK(clipboard_kb BETWEEN 0 AND 1024),
 file_transfer boolean NOT NULL DEFAULT false,transfer_mb integer NOT NULL DEFAULT 0 CHECK(transfer_mb BETWEEN 0 AND 10240),
 recording_required boolean NOT NULL DEFAULT false,step_up boolean NOT NULL DEFAULT false,approval_required boolean NOT NULL DEFAULT false,
 break_glass boolean NOT NULL DEFAULT false,max_minutes integer NOT NULL DEFAULT 0 CHECK(max_minutes BETWEEN 0 AND 1440),
 idle_minutes integer NOT NULL DEFAULT 0 CHECK(idle_minutes BETWEEN 0 AND 1440),approver_groups text[] NOT NULL DEFAULT '{}',
 created_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS remote_access_settings(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),approval_workspace text NOT NULL DEFAULT '',
 request_max_minutes integer NOT NULL DEFAULT 240 CHECK(request_max_minutes BETWEEN 5 AND 1440),
 request_wait_hours integer NOT NULL DEFAULT 24 CHECK(request_wait_hours BETWEEN 1 AND 168),
 break_glass_minutes integer NOT NULL DEFAULT 60 CHECK(break_glass_minutes BETWEEN 5 AND 480),
 review_days integer NOT NULL DEFAULT 90 CHECK(review_days BETWEEN 7 AND 365),updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS remote_access_requests(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),user_id text NOT NULL,username text NOT NULL DEFAULT '',
 connection_id text NOT NULL,connection_name text NOT NULL DEFAULT '',minutes integer NOT NULL CHECK(minutes BETWEEN 1 AND 1440),reason text NOT NULL,
 break_glass boolean NOT NULL DEFAULT false,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','approved','rejected','cancelled','failed')),
 approval_id text NOT NULL DEFAULT '',responder text NOT NULL DEFAULT '',response text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),wait_until timestamptz NOT NULL,resolved_at timestamptz,expires_at timestamptz,
 revoked_at timestamptz,revoked_by text NOT NULL DEFAULT '',revoke_reason text NOT NULL DEFAULT '',
 review_state text NOT NULL DEFAULT '' CHECK(review_state IN ('','pending','reviewed')),reviewed_by text NOT NULL DEFAULT '',
 reviewed_at timestamptz,review_note text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS remote_access_requests_user ON remote_access_requests(user_id,created_at DESC);
CREATE INDEX IF NOT EXISTS remote_access_requests_active ON remote_access_requests(user_id,expires_at) WHERE state='approved' AND revoked_at IS NULL;
ALTER TABLE remote_connection_access ADD COLUMN IF NOT EXISTS reviewed_at timestamptz;
ALTER TABLE remote_connection_access ADD COLUMN IF NOT EXISTS reviewed_by text NOT NULL DEFAULT '';
ALTER TABLE remote_connection_access ADD COLUMN IF NOT EXISTS last_used_at timestamptz;
ALTER TABLE remote_connection_access ADD COLUMN IF NOT EXISTS use_tracked_since timestamptz NOT NULL DEFAULT now();
ALTER TABLE remote_access_requests ADD COLUMN IF NOT EXISTS fingerprint text NOT NULL DEFAULT '';
ALTER TABLE remote_access_requests ADD COLUMN IF NOT EXISTS approval_keys text[] NOT NULL DEFAULT '{}';
ALTER TABLE remote_access_requests ADD COLUMN IF NOT EXISTS approved_keys text[] NOT NULL DEFAULT '{}';
ALTER TABLE remote_access_requests ADD COLUMN IF NOT EXISTS alert_sent_at timestamptz;
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS audio boolean NOT NULL DEFAULT false;
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS drive boolean NOT NULL DEFAULT false;
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS vnc_without_credential boolean NOT NULL DEFAULT false;
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS shared_typing boolean NOT NULL DEFAULT false;
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS commands jsonb NOT NULL DEFAULT '[]';
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS blocked_extensions text[] NOT NULL DEFAULT '{}';
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS scan_files boolean NOT NULL DEFAULT false;
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS change_windows text[] NOT NULL DEFAULT '{}';
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS change_freezes boolean NOT NULL DEFAULT false;
ALTER TABLE remote_policies ADD COLUMN IF NOT EXISTS fixed_size boolean NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS remote_access_requests_alerts ON remote_access_requests(created_at) WHERE break_glass AND alert_sent_at IS NULL;
`

// recordingSchema is RA2's: the Watch right and a connection's own
// recording rule, sessions, recordings with their sealed chunks, shares,
// and the recording settings (docs/REMOTE-ACCESS.md, "Recording").
const recordingSchema = `
ALTER TABLE remote_connection_access ADD COLUMN IF NOT EXISTS access text NOT NULL DEFAULT 'connect' CHECK(access IN ('connect','watch'));
ALTER TABLE remote_connections ADD COLUMN IF NOT EXISTS recording text NOT NULL DEFAULT '' CHECK(recording IN ('','required'));
ALTER TABLE remote_connections ADD COLUMN IF NOT EXISTS rdp_security text NOT NULL DEFAULT '' CHECK(rdp_security IN ('','nla','tls'));
ALTER TABLE remote_connections ADD COLUMN IF NOT EXISTS certificate text NOT NULL DEFAULT '' CHECK(certificate IN ('','verify','pin','tofu','ignore'));
ALTER TABLE remote_connections ADD COLUMN IF NOT EXISTS fingerprints text[] NOT NULL DEFAULT '{}';
ALTER TABLE IF EXISTS remote_sessions ADD COLUMN IF NOT EXISTS replica text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS remote_sessions(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),terminal_id text NOT NULL,
 connection_id text NOT NULL DEFAULT '',name text NOT NULL DEFAULT '',environment_id text NOT NULL DEFAULT '',target text NOT NULL DEFAULT '',
 protocol text NOT NULL DEFAULT '',user_id text NOT NULL DEFAULT '',username text NOT NULL DEFAULT '',started_at timestamptz NOT NULL DEFAULT now(),
 ended_at timestamptz,end_reason text NOT NULL DEFAULT '',exit_code integer,recording_id uuid,replica text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS remote_sessions_started ON remote_sessions(started_at DESC);
CREATE INDEX IF NOT EXISTS remote_sessions_open ON remote_sessions(started_at) WHERE ended_at IS NULL;
CREATE TABLE IF NOT EXISTS remote_recordings(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 session_id uuid NOT NULL REFERENCES remote_sessions(id) ON DELETE CASCADE,
 state text NOT NULL DEFAULT 'recording' CHECK(state IN ('recording','complete','stopped','interrupted')),stop_reason text NOT NULL DEFAULT '',
 required boolean NOT NULL DEFAULT false,input_recorded boolean NOT NULL DEFAULT false,
 bytes bigint NOT NULL DEFAULT 0,raw_bytes bigint NOT NULL DEFAULT 0,events bigint NOT NULL DEFAULT 0,chunks integer NOT NULL DEFAULT 0,
 chain_head bytea NOT NULL DEFAULT '',duration_ms bigint NOT NULL DEFAULT 0,cols integer NOT NULL DEFAULT 0,rows integer NOT NULL DEFAULT 0,
 legal_hold boolean NOT NULL DEFAULT false,hold_reason text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),ended_at timestamptz);
CREATE INDEX IF NOT EXISTS remote_recordings_created ON remote_recordings(created_at DESC);
CREATE INDEX IF NOT EXISTS remote_recordings_session ON remote_recordings(session_id);
CREATE INDEX IF NOT EXISTS remote_recordings_ended ON remote_recordings(ended_at) WHERE NOT legal_hold;
CREATE TABLE IF NOT EXISTS remote_recording_chunks(recording_id uuid NOT NULL REFERENCES remote_recordings(id) ON DELETE CASCADE,
 seq integer NOT NULL,data bytea NOT NULL,mac bytea NOT NULL,events integer NOT NULL,raw_bytes integer NOT NULL,first_ms bigint NOT NULL,
 PRIMARY KEY(recording_id,seq));
CREATE TABLE IF NOT EXISTS remote_recording_shares(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 recording_id uuid NOT NULL REFERENCES remote_recordings(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires_at timestamptz NOT NULL,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS remote_recording_shares_recording ON remote_recording_shares(recording_id);
CREATE TABLE IF NOT EXISTS remote_recording_settings(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 mode text NOT NULL DEFAULT 'off' CHECK(mode IN ('off','on','required')),all_terminals boolean NOT NULL DEFAULT false,
 record_input boolean NOT NULL DEFAULT false,retention_days integer NOT NULL DEFAULT 90 CHECK(retention_days BETWEEN 1 AND 3650),
 max_size_mb integer NOT NULL DEFAULT 64 CHECK(max_size_mb BETWEEN 1 AND 1024),max_hours integer NOT NULL DEFAULT 12 CHECK(max_hours BETWEEN 1 AND 72),
 storage_gb integer NOT NULL DEFAULT 20 CHECK(storage_gb BETWEEN 1 AND 4096),updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE remote_recordings ADD COLUMN IF NOT EXISTS key_id text NOT NULL DEFAULT '';
ALTER TABLE remote_connections ADD COLUMN IF NOT EXISTS wake_mac text NOT NULL DEFAULT '';
ALTER TABLE remote_connections ADD COLUMN IF NOT EXISTS woken_at timestamptz;
ALTER TABLE remote_connections ADD COLUMN IF NOT EXISTS prev_woken_at timestamptz;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='remote_sessions_recording') THEN
  ALTER TABLE remote_sessions ADD CONSTRAINT remote_sessions_recording FOREIGN KEY(recording_id) REFERENCES remote_recordings(id) ON DELETE SET NULL;
 END IF;
END $$;
`

// keys are the unique keys, made once tenant_id is there: a grant or a
// favourite is unique within its tenant.
const keys = `
DROP INDEX IF EXISTS remote_connection_access_key;
CREATE UNIQUE INDEX IF NOT EXISTS remote_connection_access_right_key ON remote_connection_access(tenant_id,scope,scope_id,principal,access);
CREATE UNIQUE INDEX IF NOT EXISTS remote_recording_settings_tenant ON remote_recording_settings(tenant_id);
CREATE INDEX IF NOT EXISTS remote_sessions_tenant ON remote_sessions(tenant_id,started_at DESC);
CREATE INDEX IF NOT EXISTS remote_recordings_tenant ON remote_recordings(tenant_id,created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS remote_favourites_key ON remote_favourites(tenant_id,user_id,connection_id);
CREATE UNIQUE INDEX IF NOT EXISTS remote_access_settings_tenant ON remote_access_settings(tenant_id);
CREATE INDEX IF NOT EXISTS remote_policies_tenant ON remote_policies(tenant_id);
CREATE INDEX IF NOT EXISTS remote_access_requests_tenant ON remote_access_requests(tenant_id,created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS remote_gateway_settings_tenant ON remote_gateway_settings(tenant_id);
`

// New creates the tables on first start and makes them tenant-owned.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.remote.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	// RA5 adds port forwards (tcp) to the protocols a connection may use:
	// the check is replaced once, when it does not name tcp yet.
	var check string
	_ = tx.QueryRow(ctx, `SELECT pg_get_constraintdef(c.oid) FROM pg_constraint c WHERE c.conrelid='remote_connections'::regclass AND c.conname='remote_connections_protocol_check'`).Scan(&check)
	if !strings.Contains(check, "'tcp'") {
		if _, err = tx.Exec(ctx, `ALTER TABLE remote_connections DROP CONSTRAINT IF EXISTS remote_connections_protocol_check;
 ALTER TABLE remote_connections ADD CONSTRAINT remote_connections_protocol_check CHECK(protocol IN ('ssh','sftp','rdp','vnc','telnet','tcp'))`); err != nil {
			return nil, err
		}
	}
	// The module filters every query by tenant_id, so it needs the column
	// from the first start.
	for _, t := range tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, keys); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Now: time.Now}, nil
}

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/remote/connections", m.list)
	mux.HandleFunc("POST /api/remote/connections", m.create)
	mux.HandleFunc("GET /api/remote/connections/{id}", m.get)
	mux.HandleFunc("PUT /api/remote/connections/{id}", m.update)
	mux.HandleFunc("DELETE /api/remote/connections/{id}", m.remove)
	mux.HandleFunc("PUT /api/remote/connections/{id}/favourite", m.star)
	mux.HandleFunc("DELETE /api/remote/connections/{id}/favourite", m.unstar)
	mux.HandleFunc("POST /api/remote/connections/{id}/wake", m.wake)
	mux.HandleFunc("POST /api/remote/folders", m.createFolder)
	mux.HandleFunc("PUT /api/remote/folders/{id}", m.updateFolder)
	mux.HandleFunc("DELETE /api/remote/folders/{id}", m.removeFolder)
	mux.HandleFunc("GET /api/remote/access", m.listAccess)
	mux.HandleFunc("POST /api/remote/access", m.grant)
	mux.HandleFunc("DELETE /api/remote/access/{id}", m.revoke)
	mux.HandleFunc("GET /api/remote/sessions", m.listSessions)
	mux.HandleFunc("POST /api/remote/sessions/{id}/terminate", m.terminate)
	mux.HandleFunc("GET /api/remote/sessions/{id}/watch", m.watchSession)
	mux.HandleFunc("GET /api/remote/teleport-sessions", m.listTeleportSessions)
	mux.HandleFunc("GET /api/remote/change-windows", m.listChangeWindows)
	mux.HandleFunc("GET /api/remote/files/{terminal}", m.listFiles)
	mux.HandleFunc("GET /api/remote/files/{terminal}/download", m.downloadFile)
	mux.HandleFunc("PUT /api/remote/files/{terminal}/upload", m.uploadFile)
	mux.HandleFunc("POST /api/remote/files/{terminal}/folders", m.makeFolder)
	mux.HandleFunc("GET /api/remote/forwards/{terminal}/connect", m.connectForward)
	mux.HandleFunc("POST /api/remote/sessions/{id}/typists", m.addTypist)
	mux.HandleFunc("DELETE /api/remote/sessions/{id}/typists/{user}", m.removeTypist)
	mux.HandleFunc("GET /api/remote/recordings", m.listRecordings)
	mux.HandleFunc("GET /api/remote/recordings/{id}", m.getRecording)
	mux.HandleFunc("DELETE /api/remote/recordings/{id}", m.removeRecording)
	mux.HandleFunc("GET /api/remote/recordings/{id}/verify", m.verifyRecording)
	mux.HandleFunc("GET /api/remote/recordings/{id}/cast", m.cast)
	mux.HandleFunc("GET /api/remote/recordings/{id}/export", m.export)
	mux.HandleFunc("PUT /api/remote/recordings/{id}/hold", m.hold)
	mux.HandleFunc("GET /api/remote/recordings/{id}/shares", m.listShares)
	mux.HandleFunc("POST /api/remote/recordings/{id}/shares", m.share)
	mux.HandleFunc("DELETE /api/remote/recordings/{id}/shares/{share}", m.unshare)
	mux.HandleFunc("GET /api/remote/recording-settings", m.readRecordingSettings)
	mux.HandleFunc("PUT /api/remote/recording-settings", m.saveRecordingSettings)
	mux.HandleFunc("GET /api/remote/policies", m.listPolicies)
	mux.HandleFunc("POST /api/remote/policies", m.savePolicy)
	mux.HandleFunc("PUT /api/remote/policies/{id}", m.savePolicy)
	mux.HandleFunc("DELETE /api/remote/policies/{id}", m.removePolicy)
	mux.HandleFunc("GET /api/remote/access-settings", m.readAccessSettings)
	mux.HandleFunc("PUT /api/remote/access-settings", m.saveAccessSettings)
	mux.HandleFunc("GET /api/remote/requests", m.listRequests)
	mux.HandleFunc("POST /api/remote/requests", m.createRequest)
	mux.HandleFunc("POST /api/remote/requests/{id}/cancel", m.cancelRequest)
	mux.HandleFunc("POST /api/remote/requests/{id}/revoke", m.revokeRequest)
	mux.HandleFunc("POST /api/remote/requests/{id}/review", m.reviewRequest)
	mux.HandleFunc("GET /api/remote/reviews", m.listReviews)
	mux.HandleFunc("POST /api/remote/access/{id}/review", m.confirmAccess)
	mux.HandleFunc("GET /api/remote/gateway", m.readGateway)
	mux.HandleFunc("PUT /api/remote/gateway", m.saveGateway)
}

var _ terminals.Recorder = (*Module)(nil)

var _ terminals.RemoteConnections = (*Module)(nil)

// usersHere is the filter for users of the caller's tenant: every user
// on the platform, members (not removed) in a tenant. col names the user
// ID column, arg the tenant's argument.
func (m *Module) usersHere(ctx context.Context, col string, arg int) string {
	a := "$" + strconv.Itoa(arg) + "::bigint"
	if v, ok := m.tenantCols.Load("tenant_members"); !ok || !v.(bool) {
		var has bool
		_ = m.DB.QueryRow(ctx, `SELECT to_regclass('tenant_members') IS NOT NULL`).Scan(&has)
		if !has {
			return " AND " + a + " IS NOT NULL"
		}
		m.tenantCols.Store("tenant_members", true)
	}
	return " AND (" + a + "=" + tenant.Platform.String() + " OR " + col + " IN (SELECT x.user_id FROM tenant_members x WHERE x.tenant_id=" + a + " AND x.removed_at IS NULL))"
}

// ownedBy is the tenant filter for another module's table, " AND
// <alias>.tenant_id=$<arg>", or "" while that table has no tenant_id yet
// (tenancy adopts it when Core starts, after this module's migration).
// Its own tables always have the column.
func (m *Module) ownedBy(ctx context.Context, table, alias string, arg int) string {
	if v, ok := m.tenantCols.Load(table); !ok || !v.(bool) {
		var has bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name='tenant_id' AND data_type='bigint')`, table).Scan(&has)
		if !has {
			// Asked again next time: adoption may add it meanwhile. The
			// argument is still used, so the query's parameters match.
			return " AND $" + strconv.Itoa(arg) + "::bigint IS NOT NULL"
		}
		m.tenantCols.Store(table, true)
	}
	if alias != "" {
		alias += "."
	}
	return " AND " + alias + "tenant_id=$" + strconv.Itoa(arg)
}
