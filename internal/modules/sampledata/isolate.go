package sampledata

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
)

// roleComment marks a database role sample data made, so that Clean never
// drops anybody else's.
const roleComment = "WeManageIt sample data: made and removed by Core"

// ErrNoRoles says that Core's database role cannot make another.
var ErrNoRoles = errors.New("Core's database user may not create roles, so the sample data cannot get one of its own. Give it CREATEROLE (docs/SAMPLE-DATA.md)")

// names are what the sample data owns in the database. Roles belong to
// the whole server, so the role's name comes from the database and schema.
type names struct{ schema, telemetry, role string }

func (m *Module) names(ctx context.Context) (names, error) {
	var own, database string
	if err := m.DB.QueryRow(ctx, `SELECT current_schema(),current_database()`).Scan(&own, &database); err != nil {
		return names{}, err
	}
	if len(own) > 40 {
		return names{}, errors.New("the database schema's name is too long for a sample data schema beside it")
	}
	sum := sha256.Sum256([]byte(database + "\x00" + own))
	return names{own + "_sample", own + "_sample_telemetry", "wmi_sample_" + hex.EncodeToString(sum[:8])}, nil
}

// Isolate makes the sample data's schemas and a database role that owns
// them and holds no other privilege, and returns the database's address
// for that role. The role is no superuser, is a member of no role, can
// make neither roles nor databases nor schemas, and its password is new
// each time and kept nowhere.
func (m *Module) Isolate(ctx context.Context) (string, error) {
	n, err := m.names(ctx)
	if err != nil {
		return "", err
	}
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", err
	}
	password := hex.EncodeToString(b)
	role := pgx.Identifier{n.role}.Sanitize()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	// The password is hexadecimal and the names are quoted: CREATE ROLE
	// takes no parameters. Statement logging is off for this transaction
	// where Core may turn it off, so the password stays out of the
	// database's log.
	if _, err = tx.Exec(ctx, `SAVEPOINT quiet`); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `SET LOCAL log_statement='none'`); err != nil {
		if _, err = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT quiet`); err != nil {
			return "", err
		}
	}
	for _, q := range []string{
		`CREATE ROLE ` + role + ` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 16 PASSWORD '` + password + `'`,
		`COMMENT ON ROLE ` + role + ` IS '` + roleComment + `'`,
		// Core's role becomes a member, so it can give it the schemas and
		// remove what it owns.
		`GRANT ` + role + ` TO CURRENT_USER`,
		`CREATE SCHEMA ` + pgx.Identifier{n.schema}.Sanitize() + ` AUTHORIZATION ` + role,
		`CREATE SCHEMA ` + pgx.Identifier{n.telemetry}.Sanitize() + ` AUTHORIZATION ` + role,
	} {
		if _, err = tx.Exec(ctx, q); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "42501" && strings.HasPrefix(q, "CREATE ROLE") {
				return "", ErrNoRoles
			}
			// The statement may hold the password, so only the database's
			// answer is passed on.
			if pg != nil {
				return "", errors.New(pg.Message)
			}
			return "", errors.New("the database did not answer")
		}
	}
	address, err := addressFor(m.DB.Config().ConnString(), n.schema, n.role, password)
	if err != nil {
		return "", err
	}
	return address, tx.Commit(ctx)
}

// Clean drops the sample data's schemas and role, only when they carry
// its marks (or the schemas are empty).
func (m *Module) Clean(ctx context.Context) error {
	n, err := m.names(ctx)
	if err != nil {
		return err
	}
	var exists, marked, used, role, ours bool
	if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname IN ($1,$4)),
 EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname=$2),
 EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ($1,$4)),
 EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$3),
 COALESCE((SELECT shobj_description(oid,'pg_authid')=$5 FROM pg_roles WHERE rolname=$3),false)`,
		n.schema, platform.DemoMarker, n.role, n.telemetry, roleComment).Scan(&exists, &marked, &used, &role, &ours); err != nil {
		return err
	}
	if used && !marked {
		return fmt.Errorf("the schema %s was not made by sample data, so it was left alone", n.schema)
	}
	if role && !ours {
		return fmt.Errorf("the database role %s was not made by sample data, so it was left alone", n.role)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ident := pgx.Identifier{n.role}.Sanitize()
	if role {
		// Nobody signs in as it again, and whoever still is goes.
		if _, err = tx.Exec(ctx, `ALTER ROLE `+ident+` NOLOGIN`); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename=$1 AND pid<>pg_backend_pid()`, n.role); err != nil {
			return err
		}
	}
	if exists {
		if _, err = tx.Exec(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE; DROP SCHEMA IF EXISTS %s CASCADE`,
			pgx.Identifier{n.telemetry}.Sanitize(), pgx.Identifier{n.schema}.Sanitize())); err != nil {
			return err
		}
	}
	if role {
		if _, err = tx.Exec(ctx, `DROP OWNED BY `+ident+`; DROP ROLE `+ident); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// addressFor is Core's database address for role, in schema only: Core's
// own name, password and client certificate are taken out.
func addressFor(address, schema, role, password string) (string, error) {
	if !strings.HasPrefix(address, "postgres://") && !strings.HasPrefix(address, "postgresql://") {
		// The last of a repeated keyword counts, but Core's password would
		// still be in the text: rebuild it from what was read.
		c, err := pgx.ParseConfig(address)
		if err != nil {
			return "", errors.New("the database's address could not be read")
		}
		keep := []string{}
		for _, k := range []string{"sslmode", "sslrootcert", "sslnegotiation", "connect_timeout"} {
			if v, ok := keyword(address, k); ok {
				keep = append(keep, k+"="+quote(v))
			}
		}
		return strings.Join(append(keep, "host="+quote(c.Host), fmt.Sprintf("port=%d", c.Port), "dbname="+quote(c.Database),
			"user="+quote(role), "password="+quote(password), "search_path="+quote(schema), "pool_max_conns=8"), " "), nil
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", errors.New("the database's address could not be read")
	}
	u.User = url.UserPassword(role, password)
	q := u.Query()
	for _, k := range []string{"user", "password", "passfile", "service", "servicefile", "sslcert", "sslkey", "sslpassword", "options"} {
		q.Del(k)
	}
	q.Set("search_path", schema)
	q.Set("pool_max_conns", "8")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// keyword finds an unquoted or quoted value in a keyword=value address.
func keyword(address, key string) (string, bool) {
	for _, f := range strings.Fields(address) {
		if k, v, ok := strings.Cut(f, "="); ok && k == key {
			return strings.Trim(v, "'"), true
		}
	}
	return "", false
}
