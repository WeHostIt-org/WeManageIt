package tenancy

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultAppRole is the database role Core will run its requests and jobs
// as once row-level security is enforced. It cannot log in, owns nothing
// and cannot bypass row-level security; Core's own login role (the one in
// DATABASE_URL, which owns the tables and runs migrations and maintenance)
// is a member of it, so Core can switch to it with SET ROLE.
const DefaultAppRole = "wemanageit_app"

var roleName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// AppRoleName is WMI_DB_APP_ROLE, or DefaultAppRole when it is unset or
// not a plain lower-case role name.
func AppRoleName() string {
	if v := strings.TrimSpace(os.Getenv("WMI_DB_APP_ROLE")); roleName.MatchString(v) {
		return v
	}
	return DefaultAppRole
}

// ensureAppRole creates the application role when Core's login role may
// create roles (a superuser, as in the bundled Compose database, or a
// role with CREATEROLE), makes Core's role a member of it, and grants it
// the use of every table and sequence of Core's schema that it lacks. It
// reports whether the role is ready and, if not, why. Nothing here fails
// Core's start: enforcement stays off until the role is ready.
func ensureAppRole(ctx context.Context, db *pgxpool.Pool, role string) (bool, string) {
	ident := pgx.Identifier{role}.Sanitize()
	var exists, mayCreate bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$1),(SELECT rolsuper OR rolcreaterole FROM pg_roles WHERE rolname=current_user)`, role).Scan(&exists, &mayCreate); err != nil {
		return false, "Could not read the database roles: " + err.Error()
	}
	if !exists {
		if !mayCreate {
			return false, "Core's database role may not create roles. Create the role once as a superuser: CREATE ROLE " + ident + " NOLOGIN NOINHERIT; GRANT " + ident + " TO <Core's role>;"
		}
		if _, err := db.Exec(ctx, `CREATE ROLE `+ident+` NOLOGIN NOINHERIT NOBYPASSRLS`); err != nil && !duplicate(err) {
			return false, "Creating the role failed: " + err.Error()
		}
	}
	var bypass, member bool
	if err := db.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls,pg_has_role(current_user,oid,'MEMBER') FROM pg_roles WHERE rolname=$1`, role).Scan(&bypass, &member); err != nil {
		return false, "Could not read the role: " + err.Error()
	}
	if bypass {
		return false, "The role is a superuser or bypasses row-level security, so policies would not apply to it"
	}
	if !member {
		if _, err := db.Exec(ctx, `GRANT `+ident+` TO CURRENT_USER`); err != nil && !duplicate(err) {
			return false, "Core's role is not a member of the role and could not be made one: " + err.Error()
		}
	}
	var schema string
	var usage bool
	if err := db.QueryRow(ctx, `SELECT current_schema(),has_schema_privilege($1,current_schema(),'USAGE')`, role).Scan(&schema, &usage); err != nil {
		return false, "Could not read the schema's privileges: " + err.Error()
	}
	if !usage {
		if _, err := db.Exec(ctx, `GRANT USAGE ON SCHEMA `+pgx.Identifier{schema}.Sanitize()+` TO `+ident); err != nil {
			return false, "Granting the schema failed: " + err.Error()
		}
	}
	if err := grantMissing(ctx, db, role, `relkind IN ('r','p') AND NOT (has_table_privilege($1,c.oid,'SELECT') AND has_table_privilege($1,c.oid,'INSERT')
 AND has_table_privilege($1,c.oid,'UPDATE') AND has_table_privilege($1,c.oid,'DELETE'))`, `SELECT,INSERT,UPDATE,DELETE ON TABLE`); err != nil {
		return false, "Granting tables failed: " + err.Error()
	}
	if err := grantMissing(ctx, db, role, `relkind='S' AND NOT (has_sequence_privilege($1,c.oid,'USAGE') AND has_sequence_privilege($1,c.oid,'SELECT') AND has_sequence_privilege($1,c.oid,'UPDATE'))`,
		`USAGE,SELECT,UPDATE ON SEQUENCE`); err != nil {
		return false, "Granting sequences failed: " + err.Error()
	}
	return true, ""
}

// grantMissing grants privileges on the relations of Core's schema that
// match where, in one statement.
func grantMissing(ctx context.Context, db *pgxpool.Pool, role, where, privileges string) error {
	rows, err := db.Query(ctx, `SELECT c.relname::text FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND `+where+` ORDER BY 1`, role)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) == 0 {
		return err
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = pgx.Identifier{n}.Sanitize()
	}
	_, err = db.Exec(ctx, `GRANT `+privileges+` `+strings.Join(quoted, ",")+` TO `+pgx.Identifier{role}.Sanitize())
	return err
}

// duplicate reports a role or membership that another Core (or test
// package) created at the same moment.
func duplicate(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "42710" || pg.Code == "23505" || pg.Code == "XX000" && strings.Contains(pg.Message, "tuple concurrently updated"))
}
