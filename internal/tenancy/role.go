package tenancy

import (
	"context"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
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
// role with CREATEROLE), makes Core's role a member of it, and gives it
// exactly the privileges confined work needs (AppGrants) and none on any
// other table of Core's schema. It refuses a role that can log in, is a
// member of another role, owns tables or gets default privileges. It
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
	var bypass, member, login, inherits, owns bool
	if err := db.QueryRow(ctx, `SELECT r.rolsuper OR r.rolbypassrls,pg_has_role(current_user,r.oid,'MEMBER'),r.rolcanlogin,
 EXISTS(SELECT 1 FROM pg_auth_members m WHERE m.member=r.oid),
 EXISTS(SELECT 1 FROM pg_class c WHERE c.relowner=r.oid AND c.relnamespace=current_schema()::regnamespace)
 FROM pg_roles r WHERE r.rolname=$1`, role).Scan(&bypass, &member, &login, &inherits, &owns); err != nil {
		return false, "Could not read the role: " + err.Error()
	}
	if bypass {
		return false, "The role is a superuser or bypasses row-level security, so policies would not apply to it"
	}
	// The role must have no other way in and nothing more than its grants:
	// a role that can log in is a door into the database, a member of
	// another role (Core's own above all, which owns the tables and so is
	// never filtered) may hold that role's privileges, and an owner is not
	// filtered by row-level security.
	if login {
		return false, "The role can log in. Run as a superuser: ALTER ROLE " + ident + " NOLOGIN;"
	}
	if inherits {
		return false, "The role is a member of another role and may hold its privileges. Revoke those memberships, so that it is a member of nothing"
	}
	if owns {
		return false, "The role owns tables of Core's schema, and owners are not filtered by row-level security. Give them back to Core's role"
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
	// Default privileges that grant the role anything would open every
	// table created later; closed by default means no such entry.
	var defaults bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_default_acl d, aclexplode(d.defaclacl) x WHERE x.grantee=(SELECT oid FROM pg_roles WHERE rolname=$1))`, role).Scan(&defaults); err != nil {
		return false, "Could not read the default privileges: " + err.Error()
	}
	if defaults {
		return false, "Default privileges grant the role access to tables created later. Remove them with ALTER DEFAULT PRIVILEGES ... REVOKE ALL ... FROM " + ident
	}
	if err := applyGrants(ctx, db, role); err != nil {
		return false, "Granting tables failed: " + err.Error()
	}
	return true, ""
}

// applyGrants makes the role's privileges on the relations of Core's
// schema exactly AppGrants: what confined work needs, and nothing on any
// other table, view or sequence. Only relations whose privileges differ
// are changed, so a start with nothing to change writes nothing.
func applyGrants(ctx context.Context, db *pgxpool.Pool, role string) error {
	want := map[string][]string{}
	dml := []string{}
	for t, p := range AppGrants() {
		want[t] = privilegeTokens(p)
		if strings.Contains(p, "INSERT") {
			dml = append(dml, t)
		}
	}
	// Column privileges name only columns this schema has (an edition or
	// an older schema may lack one).
	rows, err := db.Query(ctx, `SELECT c.relname::text||'.'||a.attname::text FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid
 WHERE c.relnamespace=current_schema()::regnamespace AND a.attnum>0 AND NOT a.attisdropped AND c.relname=ANY($1)`, slices.Collect(maps.Keys(want)))
	if err != nil {
		return err
	}
	columns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for t, tokens := range want {
		want[t] = slices.DeleteFunc(tokens, func(tok string) bool {
			_, col, ok := strings.Cut(tok, "(")
			return ok && !slices.Contains(columns, t+"."+strings.TrimSuffix(col, ")"))
		})
	}
	// The sequences of tables confined work inserts into: nextval only.
	// A default may also take its number from a sequence no column owns.
	rows, err = db.Query(ctx, `SELECT s.relname::text FROM pg_attrdef a JOIN pg_class t ON t.oid=a.adrelid JOIN pg_depend d ON d.classid='pg_attrdef'::regclass AND d.objid=a.oid AND d.refclassid='pg_class'::regclass
 JOIN pg_class s ON s.oid=d.refobjid AND s.relkind='S' WHERE t.relnamespace=current_schema()::regnamespace AND s.relnamespace=t.relnamespace AND t.relname=ANY($1)
 UNION SELECT s.relname::text FROM pg_class s JOIN pg_depend d ON d.classid='pg_class'::regclass AND d.objid=s.oid AND d.deptype IN ('a','i')
 JOIN pg_class t ON t.oid=d.refobjid WHERE s.relkind='S' AND t.relnamespace=current_schema()::regnamespace AND t.relname=ANY($1)`, dml)
	if err != nil {
		return err
	}
	seqs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, s := range seqs {
		want[s] = []string{"USAGE"}
	}
	type rel struct {
		name, kind string
		have       []string
	}
	rows, err = db.Query(ctx, `SELECT c.relname::text,c.relkind::text,ARRAY(
 SELECT x.privilege_type FROM aclexplode(c.relacl) x WHERE x.grantee=r.oid
 UNION SELECT x.privilege_type||'('||a.attname||')' FROM pg_attribute a, aclexplode(a.attacl) x WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped AND x.grantee=r.oid)
 FROM pg_class c, pg_roles r WHERE r.rolname=$1 AND c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p','v','m','f','S')`, role)
	if err != nil {
		return err
	}
	rels, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (rel, error) {
		var r rel
		err := row.Scan(&r.name, &r.kind, &r.have)
		return r, err
	})
	if err != nil {
		return err
	}
	ident := pgx.Identifier{role}.Sanitize()
	for _, r := range rels {
		w := want[r.name]
		slices.Sort(r.have)
		if slices.Equal(r.have, w) {
			continue
		}
		object := `TABLE `
		if r.kind == "S" {
			object = `SEQUENCE `
		}
		object += pgx.Identifier{r.name}.Sanitize()
		// Revoking a table's privileges revokes its columns' too.
		if len(r.have) > 0 {
			if _, err := db.Exec(ctx, `REVOKE ALL ON `+object+` FROM `+ident); err != nil {
				return err
			}
		}
		if len(w) > 0 {
			if _, err := db.Exec(ctx, `GRANT `+grantList(w)+` ON `+object+` TO `+ident); err != nil {
				return err
			}
		}
	}
	return nil
}

// privilegeTokens splits a GRANT privilege list ("SELECT(a,b),UPDATE(c)",
// "SELECT,DELETE") into sorted tokens, one per privilege and column, as
// applyGrants reads them from the catalog.
func privilegeTokens(list string) []string {
	out := []string{}
	for list != "" {
		list = strings.TrimLeft(list, ", ")
		i := strings.IndexAny(list, ",(")
		if i < 0 {
			out = append(out, strings.TrimSpace(list))
			break
		}
		name := strings.TrimSpace(list[:i])
		if list[i] == ',' {
			out = append(out, name)
			list = list[i+1:]
			continue
		}
		end := strings.IndexByte(list, ')')
		for _, col := range strings.Split(list[i+1:end], ",") {
			out = append(out, name+"("+strings.TrimSpace(col)+")")
		}
		list = list[end+1:]
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// grantList is tokens as a GRANT privilege list.
func grantList(tokens []string) string {
	cols := map[string][]string{}
	var order, out []string
	for _, t := range tokens {
		name, col, ok := strings.Cut(t, "(")
		if !ok {
			out = append(out, name)
			continue
		}
		if _, seen := cols[name]; !seen {
			order = append(order, name)
		}
		cols[name] = append(cols[name], pgx.Identifier{strings.TrimSuffix(col, ")")}.Sanitize())
	}
	for _, name := range order {
		out = append(out, name+"("+strings.Join(cols[name], ",")+")")
	}
	return strings.Join(out, ",")
}

// duplicate reports a role or membership that another Core (or test
// package) created at the same moment.
func duplicate(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "42710" || pg.Code == "23505" || pg.Code == "XX000" && strings.Contains(pg.Message, "tuple concurrently updated"))
}

// ScopedRoleName is the role scoped work runs as (tenant.Scope), named
// after the application role.
func ScopedRoleName() string {
	name := AppRoleName()
	if len(name) > 55 {
		name = name[:55]
	}
	return name + "_scoped"
}

// ensureScopedRole prepares the scoped role as ensureAppRole does the
// application role: it cannot log in, is a member of nothing, owns nothing
// and cannot bypass row-level security. It may read and change rows of
// every table of Core's schema, those created later included, so what
// scoped work can do differs from Core's own role only in which rows it
// sees.
func ensureScopedRole(ctx context.Context, db *pgxpool.Pool, role string) (bool, string) {
	ident := pgx.Identifier{role}.Sanitize()
	var exists bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$1)`, role).Scan(&exists); err != nil {
		return false, err.Error()
	}
	if !exists {
		if _, err := db.Exec(ctx, `CREATE ROLE `+ident+` NOLOGIN NOINHERIT NOBYPASSRLS`); err != nil && !duplicate(err) {
			return false, "Creating the role failed: " + err.Error()
		}
	}
	var safe, member bool
	if err := db.QueryRow(ctx, `SELECT NOT r.rolsuper AND NOT r.rolbypassrls AND NOT r.rolcanlogin AND NOT EXISTS(SELECT 1 FROM pg_auth_members m WHERE m.member=r.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_class c WHERE c.relowner=r.oid AND c.relnamespace=current_schema()::regnamespace),pg_has_role(current_user,r.oid,'MEMBER') FROM pg_roles r WHERE r.rolname=$1`, role).Scan(&safe, &member); err != nil {
		return false, err.Error()
	}
	if !safe {
		return false, "The role can log in, bypasses row-level security, owns tables or is a member of another role"
	}
	if !member {
		if _, err := db.Exec(ctx, `GRANT `+ident+` TO CURRENT_USER`); err != nil && !duplicate(err) {
			return false, err.Error()
		}
	}
	var schema string
	var tables, sequences, defaults bool
	if err := db.QueryRow(ctx, `SELECT current_schema(),
 has_schema_privilege($1,current_schema(),'USAGE') AND NOT EXISTS(SELECT 1 FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p','v','m') AND NOT has_table_privilege($1,c.oid,'INSERT')),
 NOT EXISTS(SELECT 1 FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND CASE WHEN c.relkind='S' THEN NOT has_sequence_privilege($1,c.oid,'USAGE') ELSE false END),
 (SELECT count(*)=2 FROM pg_default_acl d WHERE d.defaclnamespace=current_schema()::regnamespace AND d.defaclrole=(SELECT oid FROM pg_roles WHERE rolname=current_user)
  AND d.defaclobjtype IN ('r','S') AND EXISTS(SELECT 1 FROM aclexplode(d.defaclacl) x WHERE x.grantee=(SELECT oid FROM pg_roles WHERE rolname=$1)))`, role).Scan(&schema, &tables, &sequences, &defaults); err != nil {
		return false, err.Error()
	}
	in := ` IN SCHEMA ` + pgx.Identifier{schema}.Sanitize()
	var grants []string
	if !tables {
		grants = append(grants, `GRANT USAGE ON SCHEMA `+pgx.Identifier{schema}.Sanitize()+` TO `+ident, `GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES`+in+` TO `+ident)
	}
	if !sequences {
		grants = append(grants, `GRANT USAGE,SELECT,UPDATE ON ALL SEQUENCES`+in+` TO `+ident)
	}
	if !defaults {
		grants = append(grants, `ALTER DEFAULT PRIVILEGES`+in+` GRANT SELECT,INSERT,UPDATE,DELETE ON TABLES TO `+ident, `ALTER DEFAULT PRIVILEGES`+in+` GRANT USAGE,SELECT,UPDATE ON SEQUENCES TO `+ident)
	}
	for _, g := range grants {
		if _, err := db.Exec(ctx, g); err != nil && !duplicate(err) {
			return false, "Granting tables failed: " + err.Error()
		}
	}
	return true, ""
}
