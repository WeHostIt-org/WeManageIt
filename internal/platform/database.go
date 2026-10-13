package platform

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/url"
	"os"
	"strings"
)

// DatabaseURL reads DATABASE_URL, or builds the Docker Compose default from
// DATABASE_PASSWORD_FILE and DATABASE_HOST. Core and the wmi CLI share it.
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
	u := &url.URL{Scheme: "postgres", User: url.UserPassword("wmi", strings.TrimSpace(string(password))), Host: host, Path: "/wemanageit", RawQuery: "sslmode=disable"}
	return u.String(), nil
}

func OpenDatabase(ctx context.Context, url string) (*pgxpool.Pool, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err = db.Ping(ctx); err != nil {
		db.Close()
		return nil, err
	}
	_, err = db.Exec(ctx, schema)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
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
