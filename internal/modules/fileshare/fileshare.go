// Package fileshare is File Sharing (docs/design/file-sharing.md). This
// version holds its first phase: the streaming file channel to agents
// (package filechannel) with a pool of open channels, and resumable
// uploads through it (file_upload_parts), which the Files tab uses.
package fileshare

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// migrations are the module's schema versions, applied in order and
// recorded in module_migrations as ('fileshare', n).
var migrations = []string{
	// 1: uploads in progress through the file channel. A part file
	// (part_name, beside path) is kept on the server for 24 hours so an
	// interrupted upload resumes; sha256_state is the digest of the bytes
	// received so far, checked against the agent's before the commit.
	// share_id, connection_id and link_id are for later phases.
	`CREATE TABLE file_upload_parts(
 id uuid PRIMARY KEY,
 share_id uuid,
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, connection_id uuid,
 user_id uuid, link_id uuid, path text NOT NULL, part_name text NOT NULL,
 size bigint, received bigint NOT NULL DEFAULT 0, sha256_state bytea,
 options jsonb NOT NULL DEFAULT '{}',
 started_at timestamptz NOT NULL DEFAULT now(), touched_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX file_upload_parts_one ON file_upload_parts(coalesce(share_id, environment_id, connection_id), path, coalesce(user_id, link_id));
CREATE INDEX file_upload_parts_touched ON file_upload_parts(touched_at);`,
	// 2 (F2): shares, grants and the transfers of each share (Activity).
	// A share on a server keeps the server: it is archived, not removed, so
	// the server cannot be removed while a share points at it.
	`CREATE TABLE file_shares(
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, slug text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
 description text NOT NULL DEFAULT '',
 source text NOT NULL CHECK (source IN ('folder','mount','volume','remote')),
 environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 path text NOT NULL DEFAULT '', mount_identity text NOT NULL DEFAULT '', volume text NOT NULL DEFAULT '',
 connection_id uuid,
 read_only boolean NOT NULL DEFAULT false, allow_system boolean NOT NULL DEFAULT false,
 quota_bytes bigint CHECK (quota_bytes IS NULL OR quota_bytes > 0), used_bytes bigint NOT NULL DEFAULT 0, used_at timestamptz,
 max_file_bytes bigint CHECK (max_file_bytes IS NULL OR max_file_bytes > 0),
 protocols text[] NOT NULL DEFAULT '{web,sftp,scp,webdav}', show_hidden boolean NOT NULL DEFAULT false,
 anonymous jsonb NOT NULL DEFAULT '{}',
 state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','archived')),
 mount_changed boolean NOT NULL DEFAULT false,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1,
 CHECK ((source IN ('folder','mount','volume')) = (environment_id IS NOT NULL) OR (state='archived' AND environment_id IS NULL)));
CREATE TABLE file_share_grants(
 id uuid PRIMARY KEY, share_id uuid NOT NULL REFERENCES file_shares(id) ON DELETE CASCADE,
 principal text NOT NULL CHECK (principal IN ('user','group','directory-group')),
 user_id uuid REFERENCES users(id) ON DELETE CASCADE, group_id uuid REFERENCES iam_groups(id) ON DELETE CASCADE,
 provider_id uuid REFERENCES auth_providers(id) ON DELETE CASCADE, directory_group text NOT NULL DEFAULT '',
 level text NOT NULL CHECK (level IN ('read','upload','write','manage')),
 expires_at timestamptz, allow_cidrs cidr[] NOT NULL DEFAULT '{}', protocols text[] NOT NULL DEFAULT '{}',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(), note text NOT NULL DEFAULT '',
 CHECK ((principal='user') = (user_id IS NOT NULL) AND (principal='group') = (group_id IS NOT NULL) AND (principal='directory-group') = (provider_id IS NOT NULL AND directory_group<>'')));
CREATE UNIQUE INDEX file_share_grants_one ON file_share_grants(share_id, principal, coalesce(user_id,group_id,provider_id), directory_group);
CREATE INDEX file_share_grants_user ON file_share_grants(user_id) WHERE user_id IS NOT NULL;
CREATE TABLE file_transfers(
 id bigserial PRIMARY KEY, at timestamptz NOT NULL DEFAULT now(), share_id uuid, user_id uuid, link_id uuid,
 protocol text NOT NULL, action text NOT NULL, path text NOT NULL, bytes bigint NOT NULL DEFAULT 0,
 outcome text NOT NULL, client_ip inet, session text NOT NULL DEFAULT '', who text NOT NULL DEFAULT '', detail text NOT NULL DEFAULT '');
CREATE INDEX file_transfers_share_at ON file_transfers(share_id, at DESC);
CREATE INDEX file_transfers_at ON file_transfers(at);
CREATE INDEX file_transfers_own ON file_transfers(share_id, user_id, at DESC) WHERE action='upload';`,
	// 3 (F3): Share Users and file access secrets. A Share User is an
	// account of kind share; its email and expiry are the account's own
	// (users.email, users.expires_at), which sign-in already checks.
	// file_share_pending holds an SSO Share User invitation's first grants
	// until the person first signs in.
	`CREATE TABLE share_users(
 user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 source text NOT NULL CHECK (source IN ('local','ldap','sso')), provider_id uuid REFERENCES auth_providers(id) ON DELETE SET NULL,
 self_service boolean NOT NULL DEFAULT true,
 sponsor_id uuid REFERENCES users(id) ON DELETE SET NULL, note text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE file_access_secrets(
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK (kind IN ('password','ssh-key')), name text NOT NULL DEFAULT '',
 password_hash text NOT NULL DEFAULT '', public_key text NOT NULL DEFAULT '', fingerprint text NOT NULL DEFAULT '',
 expires_at timestamptz, last_used timestamptz, last_ip inet, last_via text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(), revoked_at timestamptz,
 CHECK ((kind='password') = (password_hash<>'') AND (kind='ssh-key') = (public_key<>'' AND fingerprint<>'')));
CREATE UNIQUE INDEX file_access_keys_fp ON file_access_secrets(fingerprint) WHERE kind='ssh-key' AND revoked_at IS NULL;
CREATE UNIQUE INDEX file_access_one_password ON file_access_secrets(user_id) WHERE kind='password' AND revoked_at IS NULL;
CREATE TABLE file_share_pending(
 invitation_id uuid PRIMARY KEY REFERENCES auth_invitations(id) ON DELETE CASCADE, detail jsonb NOT NULL,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(), applied_at timestamptz);`,
	// 4 (F4): protocol settings and the File Share page. Host keys are
	// sealed (Vault.SealFor("fileshare.hostkey", protocol, pem)); a rotated
	// key keeps answering until old_key_until.
	`CREATE TABLE file_protocols(
 protocol text PRIMARY KEY CHECK (protocol IN ('sftp','webdav','ftps','smb','nfs')),
 enabled boolean NOT NULL DEFAULT false, listen text NOT NULL DEFAULT '', options jsonb NOT NULL DEFAULT '{}',
 host_key text NOT NULL DEFAULT '', old_host_key text NOT NULL DEFAULT '', old_key_until timestamptz, rsa_host_key text NOT NULL DEFAULT '',
 updated_by uuid REFERENCES users(id) ON DELETE SET NULL, updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);
INSERT INTO file_protocols(protocol,listen,options) VALUES ('sftp',':2222','{"scp":true}'),('webdav','','{}'),('ftps',':2121','{}');
CREATE TABLE file_page_settings(
 id boolean PRIMARY KEY DEFAULT true CHECK (id), path text NOT NULL DEFAULT '/files',
 hostname text NOT NULL DEFAULT '', token text NOT NULL DEFAULT '', state text NOT NULL DEFAULT 'none',
 title text NOT NULL DEFAULT 'File Share', logo_asset text NOT NULL DEFAULT '', help_text text NOT NULL DEFAULT '');
INSERT INTO file_page_settings DEFAULT VALUES;`,
	// 5 (F5): public links and anonymous access limits. A link stores the
	// SHA-256 of its token; failures and locked_until count wrong
	// passwords. file_settings holds the anonymous caps (0: unlimited).
	`CREATE TABLE file_share_links(
 id uuid PRIMARY KEY, share_id uuid NOT NULL REFERENCES file_shares(id) ON DELETE CASCADE,
 digest bytea NOT NULL UNIQUE, hint text NOT NULL,
 kind text NOT NULL CHECK (kind IN ('files','dropbox')),
 path text NOT NULL DEFAULT '/', target text NOT NULL DEFAULT 'folder' CHECK (target IN ('folder','file')),
 allow_upload boolean NOT NULL DEFAULT false, password_hash text NOT NULL DEFAULT '',
 expires_at timestamptz NOT NULL, max_downloads integer, downloads integer NOT NULL DEFAULT 0, uploads integer NOT NULL DEFAULT 0,
 max_upload_bytes bigint, notify_user boolean NOT NULL DEFAULT false, label text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 failures integer NOT NULL DEFAULT 0, locked_until timestamptz,
 created_by uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, created_at timestamptz NOT NULL DEFAULT now(),
 revoked_at timestamptz, revoked_by uuid);
CREATE INDEX file_share_links_share ON file_share_links(share_id);
CREATE TABLE file_settings(
 id boolean PRIMARY KEY DEFAULT true CHECK (id),
 anon_conn_mbps integer NOT NULL DEFAULT 10 CHECK (anon_conn_mbps >= 0),
 anon_share_mbps integer NOT NULL DEFAULT 50 CHECK (anon_share_mbps >= 0),
 anon_sessions integer NOT NULL DEFAULT 32 CHECK (anon_sessions >= 0),
 updated_by uuid REFERENCES users(id) ON DELETE SET NULL, updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO file_settings DEFAULT VALUES;
UPDATE file_shares SET anonymous=jsonb_set(anonymous,'{upload}','false') WHERE anonymous ? 'upload';`,
	// 6 (F6): File Connections. saved_by is whose use of the Credential a
	// gateway share relies on; admin_saved lets it reach private networks.
	`CREATE TABLE file_connections(
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE,
 protocol text NOT NULL CHECK (protocol IN ('sftp','ftps','webdav','smb','nfs')),
 host text NOT NULL, port integer NOT NULL CHECK (port BETWEEN 1 AND 65535), base_path text NOT NULL DEFAULT '/',
 workspace_id uuid NOT NULL, credential_id uuid,
 via_environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 options jsonb NOT NULL DEFAULT '{}', admin_saved boolean NOT NULL DEFAULT false,
 saved_by uuid REFERENCES users(id) ON DELETE SET NULL, created_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1,
 last_check timestamptz, last_ok boolean NOT NULL DEFAULT false, last_result text NOT NULL DEFAULT '');
ALTER TABLE file_shares ADD CONSTRAINT file_shares_connection FOREIGN KEY (connection_id) REFERENCES file_connections(id) ON DELETE RESTRICT;`,
	// 7 (F7): Transfer Jobs (§5.7): the form behind a Flow with one File
	// Transfer node. flow_version is the Flow's version this form saved
	// (another means it was edited in the Flow Builder); runs keeps the
	// last 20 runs' counts.
	`CREATE TABLE file_transfer_jobs(
 id uuid PRIMARY KEY, name text NOT NULL, workspace_id uuid NOT NULL, flow_id uuid NOT NULL UNIQUE, flow_version integer NOT NULL DEFAULT 1,
 mode text NOT NULL CHECK (mode IN ('copy','move','sync')),
 source jsonb NOT NULL, target jsonb NOT NULL, options jsonb NOT NULL DEFAULT '{}', schedule jsonb NOT NULL DEFAULT '{}',
 alerters text[] NOT NULL DEFAULT '{}', runs jsonb NOT NULL DEFAULT '[]',
 owner_id uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 version integer NOT NULL DEFAULT 1);
CREATE UNIQUE INDEX file_transfer_jobs_name ON file_transfer_jobs(lower(name));`,
	// 8 (F9): the File Share hostname's last check. (Design §5.8 numbered
	// LAN connectors 8; they are 9, as F9 came first.)
	`ALTER TABLE file_page_settings ADD COLUMN checked_at timestamptz, ADD COLUMN verified_at timestamptz,
 ADD COLUMN check_txt boolean NOT NULL DEFAULT false, ADD COLUMN check_routing boolean NOT NULL DEFAULT false,
 ADD COLUMN check_error text NOT NULL DEFAULT '', ADD COLUMN same_site boolean NOT NULL DEFAULT false;`,
	// 9 (F10): LAN connectors (design §5.8). listen holds ip:port; the
	// identity is the account whose grants the connector uses (NFS has no
	// per-person sign-in). SMB is refused by the API (FILE-SHARING.md#smb).
	`CREATE TABLE file_connectors(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 protocol text NOT NULL CHECK (protocol IN ('smb','nfs')),
 listen text[] NOT NULL, allow_cidrs cidr[] NOT NULL,
 shares uuid[] NOT NULL DEFAULT '{}', identity_id uuid REFERENCES users(id) ON DELETE SET NULL,
 enabled boolean NOT NULL DEFAULT false, options jsonb NOT NULL DEFAULT '{}',
 state text NOT NULL DEFAULT 'off', state_detail text NOT NULL DEFAULT '', seen_at timestamptz,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1,
 UNIQUE(environment_id, protocol));`,
}

// Module keeps file channels to agents and the uploads through them.
type Module struct {
	DB *pgxpool.Pool
	// Open opens a file channel to an agent (agents.Module.Files); nil
	// means Core has no channels and callers use the host task path.
	Open func(ctx context.Context, agent string, readOnly bool) (*filechannel.Client, error)
	// OpenAt opens a file channel confined to a share's folder
	// (agents.Module.FilesAt); nil means only the host root, through Open.
	OpenAt func(ctx context.Context, agent, root string, readOnly bool) (*filechannel.Client, error)

	// Flows saves and runs Transfer Jobs' Flows; nil makes Transfer Jobs
	// unavailable.
	Flows *flows.Module

	// HasRight reports whether a person holds a right (auth.HasRight);
	// administrators hold every right.
	HasRight func(ctx context.Context, userID, right string) bool
	// StepUp asks a person to confirm it's them (auth.Recent) before
	// Allow System Folder.
	StepUp func(http.ResponseWriter, *http.Request) bool
	// AgentHost runs a host task (list, read) on an agent, for the folders,
	// disks and mounts a server offers (environments.AgentHost).
	AgentHost func(ctx context.Context, agent, action, path string) (*http.Response, error)
	// Volumes lists a server's Docker volumes and finds one: name, driver
	// and mount point (from GET /volumes on its Docker).
	Volumes func(ctx context.Context, environmentID string) ([]Volume, error)

	// Accounts creates and changes Share Users' accounts (auth.Module).
	Accounts Accounts
	// SignIn checks file programs' sign-ins (auth.Module).
	SignIn SignIn

	// Remote opens a remote-location share; nil means File Connections
	// (remoteShare).
	Remote func(ctx context.Context, s Share) (FS, error)
	// Resources opens File Connections' Credentials; CredentialService
	// records each use (connresources.Module).
	Resources         credentials.Resources
	CredentialService credentials.Service
	remotePool        *remotePool

	// Vault seals the protocol servers' host keys.
	Vault *platform.Vault
	// PublicURL is Core's public address, for the names clients connect to.
	PublicURL func(ctx context.Context) string
	// Standby reports whether this Core is a standby, which forwards
	// protocol connections to the active Core through Tunnel.
	Standby func() bool
	Tunnel  func(ctx context.Context, path, client string) (net.Conn, error)
	// Forwarded reports whether a standby forwarded a request, with a
	// valid signature (replicas.Forwarded).
	Forwarded func(*http.Request) bool
	// Secure says Core is served over HTTPS (behind a proxy, too): WebDAV
	// refuses plain HTTP otherwise, and link cookies are __Host- ones.
	Secure bool
	// TLS is Core's TLS server configuration (certificates.TLSConfig), for
	// FTPS; nil leaves FTPS off.
	TLS func() *tls.Config
	// SetHostname gives the certificates module the verified File Share
	// hostname ("" for none); CoreNames are Core's own names; HostCert is
	// the hostname's certificate state. nil leaves each out.
	SetHostname func(host string)
	CoreNames   func() []string
	HostCert    func(host string) HostCertificate
	// HostTaken says another module (a public Docs site) proved a name.
	HostTaken func(ctx context.Context, host string) bool
	hosts     fileHosts

	// Connect opens a LAN connector's connection to an agent
	// (agents.Module.Terminal with mode "connector"); AgentCall runs a
	// short agent task (agents.Module.Call).
	Connect   func(ctx context.Context, agent string, spec terminal.Spec) (terminal.Session, error)
	AgentCall func(ctx context.Context, agent, kind string, body []byte) ([]byte, error)
	lan       lanRuns

	// anon counts anonymous sessions; shareLimits are the per-share
	// anonymous bandwidth limiters.
	anon        atomic.Int64
	shareLimits map[string]*shareLimit
	davCache    *davCache
	davState    davStateGen

	// listeners are the protocol listeners on this Core.
	listeners map[string]*listener
	// settings counts protocol setting changes, so listeners reload.
	settings atomic.Int64

	mu sync.Mutex
	// mountChecked is when each mount share's disk was last checked.
	mountChecked map[string]time.Time
	// epoch counts grant and share changes, so open file sessions
	// re-check their access at once.
	epoch       int64
	channels    map[channelKey]*channel
	opening     map[channelKey]chan struct{}
	unsupported map[string]time.Time
	uploading   map[string]bool
}

// New applies the module's schema.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fileshare.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return nil, err
	}
	for i, ddl := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='fileshare' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, ddl); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('fileshare',$1)`, i+1); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

type channelKey struct {
	agent    string
	root     string
	readOnly bool
}

type channel struct {
	c     *filechannel.Client
	users int
	last  time.Time
}

const (
	// idleChannel closes a pooled channel nobody used for that long (the
	// agent closes its end after two minutes).
	idleChannel = 90 * time.Second
	// recheck is how long an agent that predates file channels is not
	// asked again.
	recheck = time.Minute
)

// Channel returns an open file channel to an agent, shared with other
// requests; release hands it back. A read-only channel serves downloads,
// a writable one changes. It returns filechannel.ErrUnsupported for agents
// that predate channels (and when Core has none), and callers fall back
// to the host task path.
func (m *Module) Channel(ctx context.Context, agent string, readOnly bool) (*filechannel.Client, func(), error) {
	return m.ChannelAt(ctx, agent, "/", readOnly)
}

// ChannelAt is Channel for a channel confined to root, a share's folder
// on the server. Channels are pooled per agent, root and read-only flag.
func (m *Module) ChannelAt(ctx context.Context, agent, root string, readOnly bool) (*filechannel.Client, func(), error) {
	open := m.OpenAt
	if open == nil {
		if m.Open == nil || root != "/" {
			return nil, nil, filechannel.ErrUnsupported
		}
		open = func(ctx context.Context, agent, _ string, readOnly bool) (*filechannel.Client, error) {
			return m.Open(ctx, agent, readOnly)
		}
	} else if root == "/" && m.Open != nil {
		open = func(ctx context.Context, agent, _ string, readOnly bool) (*filechannel.Client, error) {
			return m.Open(ctx, agent, readOnly)
		}
	}
	key := channelKey{agent, root, readOnly}
	m.mu.Lock()
	if m.channels == nil {
		m.channels, m.opening, m.unsupported, m.uploading = map[channelKey]*channel{}, map[channelKey]chan struct{}{}, map[string]time.Time{}, map[string]bool{}
	}
	if at, ok := m.unsupported[agent]; ok && time.Since(at) < recheck {
		m.mu.Unlock()
		if root != "/" {
			return nil, nil, filechannel.ErrAgentTooOld
		}
		return nil, nil, filechannel.ErrUnsupported
	}
	lock := m.opening[key]
	if lock == nil {
		lock = make(chan struct{}, 1)
		m.opening[key] = lock
	}
	m.mu.Unlock()
	// One request opens a channel while the others wait for it, each only
	// as long as its own context allows.
	select {
	case lock <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, &hostinfo.Error{Status: 502, Message: "The server's agent did not open a file channel in time"}
	}
	defer func() { <-lock }()
	m.mu.Lock()
	if ch := m.channels[key]; ch != nil && alive(ch.c) {
		ch.users++
		m.mu.Unlock()
		return ch.c, m.release(ch), nil
	}
	m.mu.Unlock()
	c, err := open(ctx, agent, root, readOnly)
	if err != nil {
		if errors.Is(err, filechannel.ErrUnsupported) {
			m.mu.Lock()
			m.unsupported[agent] = time.Now()
			m.mu.Unlock()
		}
		return nil, nil, err
	}
	ch := &channel{c: c, users: 1, last: time.Now()}
	m.mu.Lock()
	if old := m.channels[key]; old != nil && old.users == 0 {
		old.c.Close()
	}
	m.channels[key] = ch
	m.mu.Unlock()
	return c, m.release(ch), nil
}

func alive(c *filechannel.Client) bool {
	select {
	case <-c.Done():
		return false
	default:
		return true
	}
}

func (m *Module) release(ch *channel) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			ch.users--
			ch.last = time.Now()
			m.mu.Unlock()
		})
	}
}

// prune closes channels that ended or sat unused.
func (m *Module) prune(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, ch := range m.channels {
		if !alive(ch.c) || (ch.users == 0 && now.Sub(ch.last) > idleChannel) {
			if ch.users == 0 {
				ch.c.Close()
			}
			delete(m.channels, key)
		}
	}
}

// Close ends every open channel.
func (m *Module) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, ch := range m.channels {
		ch.c.Close()
		delete(m.channels, key)
	}
}

// Start prunes idle channels and, every hour, removes upload parts left
// for more than a day. Channels live on the active Core, so it runs in
// leader work.
func (m *Module) Start(ctx context.Context) {
	m.StartConnectors(ctx)
	go func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		sweep := time.Now()
		scan := time.Now().Add(-9 * time.Minute)
		var expire time.Time
		var sweeping, scanning atomic.Bool
		for {
			select {
			case <-ctx.Done():
				m.Close()
				return
			case now := <-tick.C:
				m.prune(now)
				m.superviseConnectors(ctx)
				if now.Sub(expire) >= time.Minute {
					expire = now
					m.ExpireShareUsers(ctx)
					m.applyPending(ctx)
				}
				// Shares' usage, each at most hourly, checked every 10
				// minutes; Activity older than 90 days is pruned with it.
				if now.Sub(scan) >= 10*time.Minute && scanning.CompareAndSwap(false, true) {
					scan = now
					go func() {
						defer scanning.Store(false)
						m.scanAll(ctx)
					}()
				}
				// The sweep runs on its own, so a slow server never holds
				// up pruning, and never twice at once.
				if now.Sub(sweep) >= time.Hour && sweeping.CompareAndSwap(false, true) {
					sweep = now
					go func() {
						defer sweeping.Store(false)
						if err := m.Sweep(ctx); err != nil && ctx.Err() == nil {
							slog.ErrorContext(ctx, "File upload sweep failed", "error", err)
						}
					}()
				}
			}
		}
	}()
}
