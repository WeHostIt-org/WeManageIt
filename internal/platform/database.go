package platform

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform/tenant"
)

// PoolSize is the default size of Core's connection pool. Core also holds
// a few connections outside the pool (see LockConn) and its search reads
// use a pool of their own, so one Core can use about 20 more than this.
const PoolSize = 40

// maxConnsFromEnv reads DATABASE_MAX_CONNS (4 to 1000) and falls back to
// PoolSize when it is unset or invalid.
func maxConnsFromEnv() int32 {
	if n, err := strconv.Atoi(os.Getenv("DATABASE_MAX_CONNS")); err == nil && n >= 4 && n <= 1000 {
		return int32(n)
	}
	return PoolSize
}

// connectionLimitError turns PostgreSQL's "too many clients" refusal
// (SQLSTATE 53300) into an error that says what to raise.
func connectionLimitError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "53300" {
		return fmt.Errorf("PostgreSQL refused the connection because it is at its max_connections limit (100 by default). Core's pool opens up to %d connections, plus about 20 more for locks and search. Raise max_connections on the database server, lower DATABASE_MAX_CONNS (or pool_max_conns in DATABASE_URL), or stop other clients: %w", PoolSize, err)
	}
	return err
}

// LockConn takes a session advisory lock on a connection of its own,
// outside the pool, for loops that hold a lock for a long time (the jobs
// dispatcher, the uptime scheduler, reconciles): a pooled connection held
// that way is one fewer for everything else, and holders that also query
// through the pool could take every connection and wait on each other
// forever. It returns nil, nil when another session holds the lock and
// wait is false. Close the connection to release the lock.
func LockConn(ctx context.Context, db *pgxpool.Pool, key string, wait bool) (*pgx.Conn, error) {
	cfg := db.Config().ConnConfig.Copy()
	// Named after its lock, so pg_stat_activity shows who holds it.
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	if cfg.RuntimeParams["application_name"] == "" {
		cfg.RuntimeParams["application_name"] = "wemanageit" + key
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, err := pgx.ConnectConfig(cctx, cfg)
	cancel()
	if err != nil {
		return nil, err
	}
	// Without a schema (its search_path names one that was dropped) the
	// lock key is NULL: pg_try_advisory_lock answers NULL and
	// pg_advisory_lock returns without locking. Neither holds the lock.
	var schema bool
	if err = conn.QueryRow(ctx, `SELECT current_schema() IS NOT NULL`).Scan(&schema); err != nil || !schema {
		conn.Close(context.Background())
		if err == nil {
			err = errors.New("the database has no schema for this Core's search_path")
		}
		return nil, err
	}
	held := true
	if wait {
		_, err = conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext(current_schema() || $1))`, key)
	} else {
		err = conn.QueryRow(ctx, `SELECT COALESCE(pg_try_advisory_lock(hashtext(current_schema() || $1)),false)`, key).Scan(&held)
	}
	if err != nil || !held {
		conn.Close(context.Background())
		return nil, err
	}
	return conn, nil
}

// WatchPool logs, at most once a minute, when every pooled connection has
// been in use for 15 seconds, with how many requests wait for one, so a
// starved pool shows in Core's log before Core stops answering.
func WatchPool(ctx context.Context, db *pgxpool.Pool) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var since, warned time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s := db.Stat()
		if s.AcquiredConns() < s.MaxConns() {
			since = time.Time{}
			continue
		}
		if since.IsZero() {
			since = time.Now()
		}
		if time.Since(since) >= 15*time.Second && time.Since(warned) >= time.Minute {
			warned = time.Now()
			slog.WarnContext(ctx, "Database pool: all connections are in use; work waiting for one will time out (raise DATABASE_MAX_CONNS or pool_max_conns if the database is only busy)",
				"max_conns", s.MaxConns(), "busy_for", time.Since(since).Round(time.Second))
		}
	}
}

// PoolBusy says whether every pooled connection is in use, and how many
// there are, for readiness checks.
func PoolBusy(db *pgxpool.Pool) (busy bool, in, max int32) {
	s := db.Stat()
	return s.AcquiredConns() >= s.MaxConns(), s.AcquiredConns(), s.MaxConns()
}

var databaseName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// DatabaseURL reads DATABASE_URL, or builds the Docker Compose default from
// DATABASE_PASSWORD_FILE and DATABASE_HOST. Core and the wmi CLI share it.
//
// DATABASE_HOST is host:port, or the directory of PostgreSQL's Unix socket
// (such as /var/run/postgresql), which never touches a network.
// DATABASE_SSLMODE (disable, allow, prefer, require, verify-ca or
// verify-full) defaults to prefer over TCP, which uses TLS whenever the
// server offers it, and to disable on a socket; DATABASE_SSLROOTCERT names
// the CA file for verify-ca and verify-full. DATABASE_NAME is the database,
// wemanageit unless set.
func DatabaseURL() (string, error) {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v, nil
	}
	file, host := os.Getenv("DATABASE_PASSWORD_FILE"), os.Getenv("DATABASE_HOST")
	if file == "" {
		file = "/run/secrets/db_password"
	}
	if host == "" {
		host = "db:5432"
	}
	password, err := os.ReadFile(file)
	if err != nil {
		return "", passwordFileError(file, err)
	}
	socket := strings.HasPrefix(host, "/")
	mode := os.Getenv("DATABASE_SSLMODE")
	switch mode {
	case "":
		mode = "prefer"
		if socket {
			mode = "disable"
		}
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return "", errors.New("DATABASE_SSLMODE must be disable, allow, prefer, require, verify-ca or verify-full")
	}
	name := os.Getenv("DATABASE_NAME")
	if name == "" {
		name = "wemanageit"
	} else if !databaseName.MatchString(name) {
		return "", errors.New("DATABASE_NAME may only hold lower-case letters, digits and underscores")
	}
	q := url.Values{"sslmode": {mode}}
	if ca := os.Getenv("DATABASE_SSLROOTCERT"); ca != "" {
		q.Set("sslrootcert", ca)
	}
	u := &url.URL{Scheme: "postgres", User: url.UserPassword("wmi", strings.TrimSpace(string(password))), Host: host, Path: "/" + name}
	if socket {
		u.Host = ""
		q.Set("host", host)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// passwordFileError says which password file could not be read and how to
// fix it. Started as root, the image's entrypoint gives Core a copy it can
// read (scripts/wmi-entrypoint.sh); started as another user (Kubernetes,
// `--user`, Compose `user:`), the file itself must be readable by that user.
func passwordFileError(file string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		uid, gid := os.Getuid(), os.Getgid()
		return fmt.Errorf("Core runs as uid %d, which may not read DATABASE_PASSWORD_FILE %s. Make the file readable by that user (for a Compose secret, chown %d:%d the file on the host), set WMI_RUN_AS_ROOT=true, or provide DATABASE_URL",
			uid, file, uid, gid)
	}
	return fmt.Errorf("Provide DATABASE_URL or a readable DATABASE_PASSWORD_FILE: %w", err)
}

// DatabaseLink describes how Core reaches PostgreSQL right now.
type DatabaseLink struct {
	// Kind is socket (Unix socket), local (TCP on this machine), tls or
	// plain (TCP over a network).
	Kind string `json:"kind"`
	// Verified is set when TLS checks the server's certificate
	// (verify-ca or verify-full).
	Verified bool   `json:"verified"`
	Version  string `json:"version,omitempty"`
	Host     string `json:"host"`
}

// DatabaseTransport asks the server how this connection reached it.
func DatabaseTransport(ctx context.Context, db *pgxpool.Pool) (DatabaseLink, error) {
	var link DatabaseLink
	var ssl *bool
	var version, client *string
	err := db.QueryRow(ctx, `SELECT s.ssl, s.version, host(inet_client_addr()) FROM pg_stat_ssl s WHERE s.pid=pg_backend_pid()`).Scan(&ssl, &version, &client)
	if err != nil {
		return link, err
	}
	cfg := db.Config().ConnConfig
	link.Host = cfg.Host
	switch {
	case client == nil:
		link.Kind = "socket"
	case ssl != nil && *ssl:
		link.Kind = "tls"
		if version != nil {
			link.Version = *version
		}
		// pgx skips Go's own check for prefer and require; verify-ca adds
		// its own check, verify-full uses Go's.
		if t := cfg.TLSConfig; t != nil && (!t.InsecureSkipVerify || t.VerifyPeerCertificate != nil) {
			link.Verified = true
		}
	case net.ParseIP(*client) != nil && net.ParseIP(*client).IsLoopback():
		link.Kind = "local"
	default:
		link.Kind = "plain"
	}
	return link, nil
}

// tenantKey is where a pooled connection remembers the tenant its
// session is set to.
const tenantKey = "wmi.tenant"

// PrepareTenant is the pool's PrepareConn hook and the one place every
// pooled query passes through: it sets the session's app.tenant_id to the
// tenant the work taking the connection acts for (tenant.Of), so
// row-level security policies see the right tenant whichever module runs
// the query and however it was written. A connection keeps its setting
// between uses, so only a connection whose setting differs pays a round
// trip; in phase TN1 every connection is set once, to the platform tenant.
//
// The setting is made outside any transaction (the pool never hands out a
// connection inside one), so no rollback can undo it behind the record.
// A connection whose setting fails is closed, not reused.
//
// Confined work (tenant.Confine, a tenant other than the platform) also
// switches the session to the application role (SetAppRole), which owns
// nothing and cannot bypass row-level security, and everything else
// switches back to Core's own role; the role is tracked like the tenant,
// so it costs a round trip only when it changes. Scoped work (tenant.Scope)
// switches to the scoped role in the same way. Confined work with no
// application role ready fails rather than run unfiltered.
func PrepareTenant(ctx context.Context, c *pgx.Conn) (bool, error) {
	id := tenant.Note(ctx)
	role := ""
	if tenant.Confined(ctx) {
		if role = AppRole(); role == "" {
			return false, ErrNoAppRole
		}
	} else if tenant.Scoped(ctx) {
		// Without the role the work runs as before: Core is then not ready
		// for confined work either, so tenants write nothing to filter.
		role = ScopedRole()
	}
	data := c.PgConn().CustomData()
	currentRole, _ := data[roleKey].(string)
	// A demo's database is read-only (readonly.go); the session's setting is
	// tracked like the tenant.
	readOnly := DatabaseReadOnly(ctx)
	currentReadOnly, _ := data[readOnlyKey].(bool)
	if current, ok := data[tenantKey].(tenant.ID); ok && current == id && currentRole == role && currentReadOnly == readOnly {
		return true, nil
	}
	// The ID is an integer and the role a checked name, so both are written
	// into the statement: the simple protocol keeps it to one round trip and
	// no prepared statement.
	sql := `SELECT set_config('` + tenant.Setting + `','` + id.String() + `',false)`
	if role != currentRole {
		if role == "" {
			sql += `;RESET ROLE`
		} else {
			sql += `;SET ROLE ` + pgx.Identifier{role}.Sanitize()
		}
	}
	if readOnly != currentReadOnly {
		if readOnly {
			sql += `;SET default_transaction_read_only=on`
		} else {
			sql += `;SET default_transaction_read_only=off`
		}
	}
	if err := c.PgConn().Exec(ctx, sql).Close(); err != nil {
		delete(data, tenantKey)
		delete(data, roleKey)
		delete(data, readOnlyKey)
		return false, err
	}
	data[tenantKey], data[roleKey], data[readOnlyKey] = id, role, readOnly
	return true, nil
}

// roleKey is where a pooled connection remembers the role its session
// was switched to ("" for Core's own).
const roleKey = "wmi.role"

var appRole atomic.Pointer[string]

var scopedRole atomic.Pointer[string]

// SetScopedRole names the role scoped work runs as (tenant.Scope); "" until
// the tenancy module has prepared it.
func SetScopedRole(name string) { scopedRole.Store(&name) }

// ScopedRole is the role SetScopedRole named, "" when none.
func ScopedRole() string {
	if p := scopedRole.Load(); p != nil {
		return *p
	}
	return ""
}

// EachTenant runs work once for each tenant that query returns the ID of,
// seeing only that tenant's rows (tenant.Scope). It is how a module's
// background loop works for tenants when its queries do not name one. A
// tenant whose work fails does not hold up the others; the first error is
// returned. Archived tenants have no work.
func EachTenant(ctx context.Context, db *pgxpool.Pool, query string, work func(ctx context.Context) error) error {
	ids, first := ActiveTenants(ctx, db, query)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := work(tenant.Scope(tenant.With(ctx, id))); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// ActiveTenants are the tenants query returns the IDs of, without the
// archived ones. It is EachTenant's first half, for a loop that works for
// several tenants at a time.
func ActiveTenants(ctx context.Context, db *pgxpool.Pool, query string) ([]tenant.ID, error) {
	rows, err := db.Query(tenant.AsPlatform(ctx), query)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	out := make([]tenant.ID, 0, len(ids))
	var first error
	for _, id := range ids {
		if id != int64(tenant.Platform) {
			var archived bool
			if err := db.QueryRow(tenant.AsPlatform(ctx), tenant.ArchivedQuery, id).Scan(&archived); err != nil || archived {
				if first == nil {
					first = err
				}
				continue
			}
		}
		out = append(out, tenant.ID(id))
	}
	return out, first
}

// ErrNoAppRole refuses confined work while the application role is not
// ready (docs/TENANCY.md, "Database roles").
var ErrNoAppRole = errors.New("the database application role is not ready, so work inside a tenant cannot be confined")

// SetAppRole names the application role confined work runs as; "" until
// the tenancy module has prepared it.
func SetAppRole(name string) { appRole.Store(&name) }

// AppRole is the application role SetAppRole named, "" when none.
func AppRole() string {
	if p := appRole.Load(); p != nil {
		return *p
	}
	return ""
}

// migrationLock is the advisory lock key, per schema, held while Core's
// base tables are created there. Modules lock their own tables likewise.
const migrationLock = `hashtext(current_schema() || ':wmi.migrations')`

// OpenDatabase connects and creates Core's base tables. Their DDL runs
// under the schema's migration lock: CREATE ... IF NOT EXISTS is not safe
// when two sessions run it at once (both create the table's row type and
// one fails with a duplicate key in pg_type), as when two Core processes
// start together or test packages share one database.
func OpenDatabase(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	// pgxpool's default, max(4, CPUs), is too small for Core: its
	// background loops, executions, uptime checks and requests share the
	// pool, and a few of them waiting on each other used every connection
	// and stopped Core. pool_max_conns in the URL wins, then
	// DATABASE_MAX_CONNS, then PoolSize (40).
	if !strings.Contains(url, "pool_max_conns") {
		config.MaxConns = maxConnsFromEnv()
	}
	// Every connection the pool hands out runs as the tenant of the work
	// that takes it (docs/TENANCY.md).
	config.PrepareConn = PrepareTenant
	// A tenant quota's refusal becomes a clear answer (quota.go).
	if config.ConnConfig.Tracer == nil {
		config.ConnConfig.Tracer = QuotaTracer()
	}
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err = db.Ping(ctx); err != nil {
		db.Close()
		return nil, connectionLimitError(err)
	}
	if err = migrate(ctx, db, schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrate runs ddl under the migration lock. It polls for the lock rather
// than waiting in SQL: a transaction blocked on the lock keeps a snapshot,
// and search's CREATE INDEX CONCURRENTLY, run while another connection of
// the active Core holds the lock, waits for every older snapshot to end. A
// starting Core and the index build then waited on each other for ever, a
// cycle PostgreSQL cannot see because one side is two connections in Go.
func migrate(ctx context.Context, db *pgxpool.Pool, ddl string) error {
	for {
		done, err := migrateLocked(ctx, db, ddl)
		// ALTER TABLE ... IF NOT EXISTS takes an exclusive lock on each table
		// even when there is nothing to change, so a Core starting while
		// another one is serving can deadlock with that Core's own work.
		// PostgreSQL rolls the migration back; it is run again.
		if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "40P01" {
			slog.Warn("database migration deadlocked with another Core's work, retrying")
			err = nil
		}
		if done || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// migrateLocked runs ddl if the migration lock is free, and reports whether
// it did.
func migrateLocked(ctx context.Context, db *pgxpool.Pool, ddl string) (bool, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var locked bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(`+migrationLock+`)`).Scan(&locked); err != nil || !locked {
		return false, err
	}
	if _, err = tx.Exec(ctx, ddl); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

const schema = `
CREATE TABLE IF NOT EXISTS users (
 id uuid PRIMARY KEY, username text UNIQUE NOT NULL, password_hash text NOT NULL,
 role text NOT NULL CHECK(role IN ('admin','operator','viewer')), created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active' CHECK(status IN ('active','pending','disabled'));
CREATE TABLE IF NOT EXISTS sessions (
 token_hash text PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS environments (
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, endpoint text NOT NULL,
 tags text[] NOT NULL DEFAULT '{}', tls_secret text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE environments ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'docker' CHECK(kind IN ('docker','kubernetes'));
ALTER TABLE environments ADD COLUMN IF NOT EXISTS security jsonb NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS stacks (
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE RESTRICT,
 name text NOT NULL, definition text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(environment_id,name)
);
CREATE TABLE IF NOT EXISTS settings (
 key text PRIMARY KEY, value jsonb NOT NULL
);
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS configuration text NOT NULL DEFAULT '';
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS version integer NOT NULL DEFAULT 1;
-- Git Stacks: the repository (its foreign key is the git module's), the
-- commit deployed and the latest fetched, and the webhook's secret and owner.
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS repository_id uuid;
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS git_commit text NOT NULL DEFAULT '';
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS git_latest text NOT NULL DEFAULT '';
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS webhook_secret text NOT NULL DEFAULT '';
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS webhook_owner uuid REFERENCES users(id) ON DELETE SET NULL;
-- Where Relocate Stack moved a Stack, and the old directories still kept.
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS relocation jsonb NOT NULL DEFAULT '{}';
-- Who last changed what a Stack runs.
ALTER TABLE stacks ADD COLUMN IF NOT EXISTS saved_by text NOT NULL DEFAULT '';
-- The Shared Configuration values Core made a container with, by the ID its
-- engine gave it (containers/record.go).
CREATE TABLE IF NOT EXISTS container_bindings (
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, container_id text NOT NULL,
 name text NOT NULL, bindings jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(environment_id,container_id)
);
-- A Git Stack's deploys: commit, actor and a sealed record of its files,
-- env keys and rendered configuration (the last ten are kept).
CREATE TABLE IF NOT EXISTS stack_deployments (
 id bigserial PRIMARY KEY, stack_id uuid NOT NULL REFERENCES stacks(id) ON DELETE CASCADE,
 commit text NOT NULL, branch text NOT NULL DEFAULT '', actor text NOT NULL DEFAULT '',
 deployed_at timestamptz NOT NULL DEFAULT now(), record text NOT NULL
);
CREATE INDEX IF NOT EXISTS stack_deployments_stack ON stack_deployments(stack_id,id DESC);
-- Pull Images runs: each service's image before and after, per execution
-- (the last ten of each Stack are kept).
CREATE TABLE IF NOT EXISTS stack_image_pulls (
 job_id uuid PRIMARY KEY, stack_id uuid NOT NULL REFERENCES stacks(id) ON DELETE CASCADE,
 pulled_at timestamptz NOT NULL DEFAULT now(), result jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS stack_image_pulls_stack ON stack_image_pulls(stack_id,pulled_at DESC);
CREATE TABLE IF NOT EXISTS stack_values (
 name text PRIMARY KEY, value text NOT NULL, secret boolean NOT NULL DEFAULT false, version integer NOT NULL DEFAULT 1
);
-- A Reference Shared Value holds a bao:// reference read from OpenBao.
ALTER TABLE stack_values ADD COLUMN IF NOT EXISTS reference boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS audit (
 id bigserial PRIMARY KEY, actor text NOT NULL, action text NOT NULL, resource text NOT NULL,
 outcome text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS audit_time ON audit(created_at DESC);
ALTER TABLE audit ADD COLUMN IF NOT EXISTS actor_id text NOT NULL DEFAULT '';
ALTER TABLE audit ADD COLUMN IF NOT EXISTS category text NOT NULL DEFAULT '';
ALTER TABLE audit ADD COLUMN IF NOT EXISTS address text NOT NULL DEFAULT '';
ALTER TABLE audit ADD COLUMN IF NOT EXISTS details jsonb;
ALTER TABLE audit ADD COLUMN IF NOT EXISTS seq bigint;
ALTER TABLE audit ADD COLUMN IF NOT EXISTS digest text;
CREATE UNIQUE INDEX IF NOT EXISTS audit_seq ON audit(seq) WHERE seq IS NOT NULL;
CREATE INDEX IF NOT EXISTS audit_unsealed ON audit(id) WHERE seq IS NULL;
CREATE INDEX IF NOT EXISTS audit_actor ON audit(actor,id DESC);
CREATE INDEX IF NOT EXISTS audit_action ON audit(action,id DESC);
CREATE INDEX IF NOT EXISTS sessions_expiry ON sessions(expires_at);
INSERT INTO settings(key,value) VALUES ('general','{"instanceName":"WeManageIt","refreshSeconds":15,"allowContainerRemoval":false}') ON CONFLICT DO NOTHING;
`
