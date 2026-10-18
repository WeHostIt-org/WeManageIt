package platform

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"net"
	"net/url"
	"os"
	"strings"
)

// DatabaseURL reads DATABASE_URL, or builds the Docker Compose default from
// DATABASE_PASSWORD_FILE and DATABASE_HOST. Core and the wmi CLI share it.
//
// DATABASE_HOST is host:port, or the directory of PostgreSQL's Unix socket
// (such as /var/run/postgresql), which never touches a network.
// DATABASE_SSLMODE (disable, allow, prefer, require, verify-ca or
// verify-full) defaults to prefer over TCP, which uses TLS whenever the
// server offers it, and to disable on a socket; DATABASE_SSLROOTCERT names
// the CA file for verify-ca and verify-full.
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
		return "", errors.New("Provide DATABASE_URL or a readable DATABASE_PASSWORD_FILE")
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
	q := url.Values{"sslmode": {mode}}
	if ca := os.Getenv("DATABASE_SSLROOTCERT"); ca != "" {
		q.Set("sslrootcert", ca)
	}
	u := &url.URL{Scheme: "postgres", User: url.UserPassword("wmi", strings.TrimSpace(string(password))), Host: host, Path: "/wemanageit"}
	if socket {
		u.Host = ""
		q.Set("host", host)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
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

// migrationLock is the advisory lock key, per schema, held while Core's
// base tables are created there. Modules lock their own tables likewise.
const migrationLock = `hashtext(current_schema() || ':wmi.migrations')`

// OpenDatabase connects and creates Core's base tables. Their DDL runs
// under the schema's migration lock: CREATE ... IF NOT EXISTS is not safe
// when two sessions run it at once (both create the table's row type and
// one fails with a duplicate key in pg_type), as when two Core processes
// start together or test packages share one database.
func OpenDatabase(ctx context.Context, url string) (*pgxpool.Pool, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err = db.Ping(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if err = migrate(ctx, db, schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(ctx context.Context, db *pgxpool.Pool, ddl string) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(`+migrationLock+`)`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, ddl); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
CREATE TABLE IF NOT EXISTS stack_values (
 name text PRIMARY KEY, value text NOT NULL, secret boolean NOT NULL DEFAULT false, version integer NOT NULL DEFAULT 1
);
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
