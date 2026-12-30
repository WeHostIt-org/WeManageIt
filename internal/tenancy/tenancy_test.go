package tenancy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// testDB opens a pool on a schema of its own, with Core's base tables
// (users, environments, stacks, audit, settings…).
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// No limit of its own: on a busy machine making the base tables takes as
	// long as it takes, and go test's -timeout ends a test that hangs. The
	// root pool is a plain one, as OpenDatabase would prepare the shared
	// public schema too, one test package at a time.
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "tenancy_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// asApp runs fn in a transaction as the application role, with the
// session's tenant set to of ("" leaves it unset).
func asApp(t *testing.T, db *pgxpool.Pool, of string, fn func(tx pgx.Tx) error) error {
	t.Helper()
	ctx := context.Background()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	// These tests check the policies on tables the application role is not
	// granted in production (AppGrants): grant them for this transaction.
	grantAll(t, tx)
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE `+pgx.Identifier{AppRoleName()}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, of); err != nil {
		t.Fatal(err)
	}
	return fn(tx)
}

// grantAll gives the application role every table and sequence of the
// test's schema, as TN1 did, for tests of the policies themselves.
func grantAll(t *testing.T, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) {
	t.Helper()
	role := pgx.Identifier{AppRoleName()}.Sanitize()
	if _, err := q.Exec(context.Background(), `DO $$BEGIN EXECUTE format('GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA %I TO `+role+`', current_schema());
 EXECUTE format('GRANT USAGE ON ALL SEQUENCES IN SCHEMA %I TO `+role+`', current_schema()); END$$`); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, sql string) int {
	t.Helper()
	var n int
	if err := q.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func populate(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for _, sql := range []string{
		`INSERT INTO environments(id,name,endpoint) SELECT gen_random_uuid(),'env-'||g,'agent://'||g FROM generate_series(1,25) g`,
		`INSERT INTO stacks(id,environment_id,name,definition) SELECT gen_random_uuid(),e.id,'stack-'||e.name,'services: {}' FROM environments e`,
		`INSERT INTO audit(actor,action,resource,outcome) SELECT 'ada','stack.deploy','s-'||g,'success' FROM generate_series(1,20000) g`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
}

func filenode(t *testing.T, db *pgxpool.Pool, table string) uint32 {
	t.Helper()
	var n uint32
	if err := db.QueryRow(context.Background(), `SELECT pg_relation_filenode($1::regclass)::int8`, table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestAdopt adopts a populated single-tenant schema: every existing row
// belongs to the platform tenant, no table is rewritten, the policies are
// in audit mode, and a second start changes nothing.
func TestAdopt(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	populate(t, db)
	before := filenode(t, db, "audit")
	r, err := Adopt(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Skipped) != 0 {
		t.Fatalf("skipped: %v", r.Skipped)
	}
	for _, want := range []string{"audit", "environments", "stacks", "stack_values"} {
		if !slices.Contains(r.Changed, want) {
			t.Fatalf("%s not adopted: %v", want, r.Changed)
		}
	}
	for _, not := range []string{"users", "sessions", "settings"} {
		if slices.Contains(r.Changed, not) {
			t.Fatalf("platform table %s adopted", not)
		}
	}
	if after := filenode(t, db, "audit"); after != before {
		t.Fatalf("audit was rewritten: filenode %d -> %d", before, after)
	}
	if n := count(t, db, `SELECT count(*) FROM audit WHERE tenant_id<>1`); n != 0 {
		t.Fatalf("%d audit rows not owned by the platform", n)
	}
	if n := count(t, db, `SELECT count(*) FROM stacks WHERE tenant_id=1`); n != 25 {
		t.Fatalf("stacks owned by the platform: %d", n)
	}
	var rls, forced bool
	var notNull bool
	var def string
	if err := db.QueryRow(ctx, `SELECT c.relrowsecurity,c.relforcerowsecurity,a.attnotnull,pg_get_expr(d.adbin,d.adrelid) FROM pg_class c
 JOIN pg_attribute a ON a.attrelid=c.oid AND a.attname='tenant_id' JOIN pg_attrdef d ON d.adrelid=c.oid AND d.adnum=a.attnum WHERE c.oid='environments'::regclass`).Scan(&rls, &forced, &notNull, &def); err != nil {
		t.Fatal(err)
	}
	if !rls || forced || !notNull || !strings.Contains(def, defaultMark) {
		t.Fatalf("environments: rls %v forced %v not null %v default %q", rls, forced, notNull, def)
	}
	if n := count(t, db, `SELECT count(*) FROM pg_policy WHERE polrelid='environments'::regclass AND polname='tenant_audit'`); n != 1 {
		t.Fatal("environments has no audit policy")
	}
	var slug, status string
	if err := db.QueryRow(ctx, `SELECT slug,status FROM tenants WHERE id=1`).Scan(&slug, &status); err != nil || slug != "platform" || status != "active" {
		t.Fatalf("platform tenant: %q %q %v", slug, status, err)
	}
	var enabled bool
	if err := db.QueryRow(ctx, `SELECT enabled FROM tenancy_settings`).Scan(&enabled); err != nil || enabled {
		t.Fatalf("capability switch: %v %v", enabled, err)
	}
	if n := count(t, db, `SELECT count(*) FROM tenant_members`); n != 0 {
		t.Fatalf("tenant_members: %d", n)
	}
	again, err := Adopt(ctx, db)
	if err != nil || len(again.Changed) != 0 || again.Adopted != r.Adopted {
		t.Fatalf("second adoption: %+v %v", again, err)
	}
	// Nothing is foreign or orphaned in a single-tenant install.
	if findings, err := Check(ctx, db); err != nil || len(findings) != 0 {
		t.Fatalf("check: %v %v", findings, err)
	}
}

// TestRowLevelSecurity runs raw queries as the application role with the
// wrong tenant set: they see, change and delete nothing, and cannot write
// another tenant's rows. Core's own role is never filtered in audit mode.
func TestRowLevelSecurity(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	populate(t, db)
	r, err := Adopt(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if !r.AppRoleReady {
		t.Fatalf("application role not ready: %s", r.AppRoleProblem)
	}
	const total = 25
	for _, of := range []string{"2", "999"} {
		err := asApp(t, db, of, func(tx pgx.Tx) error {
			for _, table := range []string{"environments", "stacks"} {
				if n := count(t, tx, `SELECT count(*) FROM `+table); n != 0 {
					t.Fatalf("tenant %s sees %d rows of %s", of, n, table)
				}
			}
			if n := count(t, tx, `SELECT count(*) FROM audit`); n != 0 {
				t.Fatalf("tenant %s sees %d audit rows", of, n)
			}
			for _, sql := range []string{`UPDATE environments SET name=name||'x'`, `DELETE FROM stacks`, `DELETE FROM audit`} {
				tag, err := tx.Exec(ctx, sql)
				if err != nil || tag.RowsAffected() != 0 {
					t.Fatalf("tenant %s: %s changed %d rows (%v)", of, sql, tag.RowsAffected(), err)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Writing a row for another tenant is refused.
	err = asApp(t, db, "2", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tenant_id) VALUES(gen_random_uuid(),'intruder','agent://x',1)`)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "42501" {
		t.Fatalf("cross-tenant insert: %v", err)
	}
	// A row written without naming its tenant belongs to the session's
	// tenant (the column's default), never to the platform.
	err = asApp(t, db, "2", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES(gen_random_uuid(),'own','agent://x')`); err != nil {
			return err
		}
		if n := count(t, tx, `SELECT count(*) FROM environments WHERE tenant_id=2 AND name='own'`); n != 1 {
			t.Fatalf("defaulted insert as tenant 2 is not tenant 2's: %d", n)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("defaulted insert as tenant 2: %v", err)
	}
	// The right tenant sees everything; so does a session with no tenant
	// in audit mode (deny by default starts with enforcement).
	for _, of := range []string{"1", ""} {
		if err := asApp(t, db, of, func(tx pgx.Tx) error {
			if n := count(t, tx, `SELECT count(*) FROM environments`); n != total {
				t.Fatalf("tenant %q sees %d environments", of, n)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Core's own role (the owner) is never filtered, whatever is set.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	tx.Exec(ctx, `SELECT set_config('app.tenant_id','2',true)`)
	if n := count(t, tx, `SELECT count(*) FROM environments`); n != total {
		t.Fatalf("Core's role sees %d environments", n)
	}
}

// TestPoolSetsTenant checks the pool hook: every pooled connection's
// session carries the tenant of the context that took it.
func TestPoolSetsTenant(t *testing.T) {
	db := testDB(t)
	populate(t, db)
	if _, err := Adopt(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	setting := func(ctx context.Context) string {
		var v string
		if err := db.QueryRow(ctx, `SELECT current_setting('app.tenant_id')`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	start := tenant.Stats()
	if v := setting(context.Background()); v != "1" {
		t.Fatalf("ambient work runs as %q", v)
	}
	if v := setting(tenant.With(context.Background(), 2)); v != "2" {
		t.Fatalf("tenant 2 runs as %q", v)
	}
	if v := setting(context.Background()); v != "1" {
		t.Fatalf("a connection kept tenant 2: %q", v)
	}
	s := tenant.Stats()
	if s.Ambient-start.Ambient < 2 || s.Explicit-start.Explicit < 1 {
		t.Fatalf("counters: %+v -> %+v", start, s)
	}
	// Through the pool, as the application role, tenant 2 sees nothing.
	ctx := tenant.With(context.Background(), 2)
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	grantAll(t, tx)
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE `+pgx.Identifier{AppRoleName()}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, tx, `SELECT count(*) FROM environments`); n != 0 {
		t.Fatalf("tenant 2 through the pool sees %d environments", n)
	}
}

// TestEnforceSwitch turns one table to enforcement and back.
func TestEnforceSwitch(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	populate(t, db)
	if _, err := Adopt(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := SetMode(ctx, db, "environments", Enforce); err != nil {
		t.Fatal(err)
	}
	// Enforcement filters the application role only: Core's own role runs
	// maintenance and snapshots, which must see every tenant.
	var forced bool
	db.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid='environments'::regclass`).Scan(&forced)
	if forced {
		t.Fatal("enforcement forced row-level security on Core's own role")
	}
	if n := count(t, db, `SELECT count(*) FROM environments`); n != 25 {
		t.Fatalf("Core's role sees %d environments under enforcement", n)
	}
	if n := count(t, db, `SELECT count(*) FROM pg_policy WHERE polrelid='environments'::regclass AND polname='tenant_enforce'`); n != 1 {
		t.Fatal("no enforcement policy")
	}
	// Deny by default: no tenant, nothing.
	asApp(t, db, "", func(tx pgx.Tx) error {
		if n := count(t, tx, `SELECT count(*) FROM environments`); n != 0 {
			t.Fatalf("no tenant sees %d environments under enforcement", n)
		}
		return nil
	})
	asApp(t, db, "1", func(tx pgx.Tx) error {
		if n := count(t, tx, `SELECT count(*) FROM environments`); n != 25 {
			t.Fatalf("the platform sees %d environments under enforcement", n)
		}
		return nil
	})
	// A restart keeps the mode.
	if r, err := Adopt(ctx, db); err != nil || len(r.Changed) != 0 {
		t.Fatalf("restart: %+v %v", r, err)
	}
	if err := SetMode(ctx, db, "environments", Audit); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid='environments'::regclass`).Scan(&forced)
	if forced || count(t, db, `SELECT count(*) FROM pg_policy WHERE polrelid='environments'::regclass`) != 1 {
		t.Fatal("back to audit left enforcement behind")
	}
	if err := SetMode(ctx, db, "users", Enforce); err == nil {
		t.Fatal("a platform table was given a mode")
	}
}

// TestAppGrants: the application role gets exactly AppGrants on Core's
// schema, whatever it had before (TN1 granted every table): nothing on
// closed modules' or platform tables, only some columns of users, and a
// second start changes nothing. A role that could log in is refused.
func TestAppGrants(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	populate(t, db)
	grantAll(t, db) // as TN1 left it
	r, err := Adopt(ctx, db)
	if err != nil || !r.AppRoleReady {
		t.Fatalf("adopt: %v %s", err, r.AppRoleProblem)
	}
	app := AppRoleName()
	has := func(sql string) bool {
		t.Helper()
		var ok bool
		if err := db.QueryRow(ctx, sql, app).Scan(&ok); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return ok
	}
	for _, c := range []struct {
		sql  string
		want bool
	}{
		{`SELECT has_table_privilege($1,'stacks','SELECT')`, false},
		{`SELECT has_table_privilege($1,'audit','SELECT') OR has_table_privilege($1,'audit','UPDATE') OR has_table_privilege($1,'audit','DELETE')`, false},
		{`SELECT has_table_privilege($1,'settings','SELECT')`, false},
		{`SELECT has_table_privilege($1,'environments','SELECT')`, true},
		{`SELECT has_table_privilege($1,'environments','INSERT') OR has_table_privilege($1,'environments','UPDATE') OR has_table_privilege($1,'environments','DELETE')`, false},
		{`SELECT has_table_privilege($1,'sessions','SELECT')`, true},
		{`SELECT has_table_privilege($1,'sessions','DELETE')`, false},
		{`SELECT has_column_privilege($1,'users','password_hash','SELECT')`, false},
		{`SELECT has_column_privilege($1,'users','username','SELECT')`, true},
		{`SELECT has_column_privilege($1,'users','role','UPDATE')`, false},
		{`SELECT EXISTS(SELECT 1 FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND CASE WHEN c.relkind='S' THEN has_sequence_privilege($1,c.oid,'UPDATE') END)`, false},
	} {
		if got := has(c.sql); got != c.want {
			t.Errorf("%s: %v, want %v", c.sql, got, c.want)
		}
	}
	// A tenant index waits at most 3 seconds for its locks, and on a busy
	// database it is skipped and built on a later start, which changes
	// the catalog: start again until every one is built before comparing.
	for i := 0; ; i++ {
		var missing int
		for _, ix := range TenantIndexes {
			var want bool
			if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass(quote_ident($1)) AND attname='tenant_id' AND NOT attisdropped)
 AND NOT COALESCE((SELECT indisvalid FROM pg_index WHERE indexrelid=to_regclass(quote_ident($2))),false)`, ix.Table, ix.Name).Scan(&want); err != nil {
				t.Fatal(err)
			}
			if want {
				missing++
			}
		}
		if missing == 0 {
			break
		}
		if i == 10 {
			t.Fatalf("%d tenant indexes were still not built after %d starts", missing, i+1)
		}
		if _, err := Adopt(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	var xmin string
	if err := db.QueryRow(ctx, `SELECT string_agg(xmin::text,',' ORDER BY oid) FROM pg_class WHERE relnamespace=current_schema()::regnamespace`).Scan(&xmin); err != nil {
		t.Fatal(err)
	}
	if again, err := Adopt(ctx, db); err != nil || !again.AppRoleReady {
		t.Fatalf("second adoption: %v %s", err, again.AppRoleProblem)
	}
	var xmin2 string
	if err := db.QueryRow(ctx, `SELECT string_agg(xmin::text,',' ORDER BY oid) FROM pg_class WHERE relnamespace=current_schema()::regnamespace`).Scan(&xmin2); err != nil {
		t.Fatal(err)
	}
	if xmin != xmin2 {
		t.Fatal("a second start changed the catalog")
	}
	// A role that can log in is not used.
	other := "wmi_test_login_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	if _, err := db.Exec(ctx, `CREATE ROLE `+other+` LOGIN`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(context.Background(), `DROP ROLE `+other) })
	t.Setenv("WMI_DB_APP_ROLE", other)
	if r, err := Adopt(ctx, db); err != nil || r.AppRoleReady || !strings.Contains(r.AppRoleProblem, "can log in") {
		t.Fatalf("a role that can log in: ready %v, %q (%v)", r.AppRoleReady, r.AppRoleProblem, err)
	}
}

// TestConfined drives confined work through the pool, as an opened
// module's request inside a tenant runs (phase TN3): it runs as the
// application role, sees and changes only its tenant's rows of an
// enforced table, writes rows that default to its tenant, cannot write
// another's, and leaves no role behind on the connection. Work that is
// not confined, and the platform's, runs as Core's own role as before.
func TestConfined(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	populate(t, db)
	r, err := Adopt(ctx, db)
	if err != nil || !r.AppRoleReady {
		t.Fatalf("adopt: %v %s", err, r.AppRoleProblem)
	}
	if err := SetMode(ctx, db, "environments", Enforce); err != nil {
		t.Fatal(err)
	}
	grantAll(t, db)
	for _, sql := range []string{
		`INSERT INTO tenants(id,slug,name) VALUES(2,'acme','Acme'),(3,'globex','Globex') ON CONFLICT DO NOTHING`,
		`INSERT INTO environments(id,name,endpoint,tenant_id) SELECT gen_random_uuid(),'acme-'||g,'agent://a'||g,2 FROM generate_series(1,3) g`,
		`INSERT INTO environments(id,name,endpoint,tenant_id) SELECT gen_random_uuid(),'globex-'||g,'agent://g'||g,3 FROM generate_series(1,4) g`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	platform.SetAppRole(r.AppRole)
	t.Cleanup(func() { platform.SetAppRole("") })
	acme := tenant.Confine(tenant.With(ctx, 2))
	whoami := func(c context.Context) string {
		var u string
		if err := db.QueryRow(c, `SELECT current_user::text`).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	for i := 0; i < 20; i++ {
		if u := whoami(acme); u != r.AppRole {
			t.Fatalf("confined work runs as %q", u)
		}
		if u := whoami(ctx); u == r.AppRole {
			t.Fatal("ambient work kept the application role")
		}
		if u := whoami(tenant.With(ctx, 2)); u == r.AppRole {
			t.Fatal("work in a tenant that is not confined runs as the application role")
		}
		if u := whoami(tenant.Confine(tenant.With(ctx, tenant.Platform))); u == r.AppRole {
			t.Fatal("the platform's work was confined")
		}
	}
	if n := count(t, db, `SELECT count(*) FROM environments`); n != 32 {
		t.Fatalf("Core's role sees %d environments", n)
	}
	var n int
	if err := db.QueryRow(acme, `SELECT count(*) FROM environments`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("acme sees %d environments (%v)", n, err)
	}
	if err := db.QueryRow(acme, `SELECT count(*) FROM environments WHERE name LIKE 'globex-%' OR tenant_id<>2`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("acme sees %d of the others' environments (%v)", n, err)
	}
	for _, sql := range []string{`UPDATE environments SET name=name||'x' WHERE tenant_id=3`, `DELETE FROM environments WHERE tenant_id IN (1,3)`} {
		if tag, err := db.Exec(acme, sql); err != nil || tag.RowsAffected() != 0 {
			t.Fatalf("acme: %s changed %d rows (%v)", sql, tag.RowsAffected(), err)
		}
	}
	if _, err := db.Exec(acme, `INSERT INTO environments(id,name,endpoint) VALUES(gen_random_uuid(),'acme-new','agent://n')`); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT count(*) FROM environments WHERE name='acme-new' AND tenant_id=2`); got != 1 {
		t.Fatal("a row acme wrote without naming its tenant is not acme's")
	}
	var pg *pgconn.PgError
	for _, other := range []string{"1", "3"} {
		_, err := db.Exec(acme, `INSERT INTO environments(id,name,endpoint,tenant_id) VALUES(gen_random_uuid(),'intruder','agent://i',`+other+`)`)
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Fatalf("acme wrote a row of tenant %s: %v", other, err)
		}
	}
	// A transaction is confined as a whole.
	tx, err := db.Begin(acme)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, tx, `SELECT count(*) FROM environments`); n != 4 {
		t.Fatalf("acme's transaction sees %d environments", n)
	}
	tx.Rollback(ctx)
	// Without the application role, confined work fails rather than run
	// unfiltered.
	platform.SetAppRole("")
	if err := db.QueryRow(acme, `SELECT 1`).Scan(&n); !errors.Is(err, platform.ErrNoAppRole) {
		t.Fatalf("confined work without the application role: %v", err)
	}
}

// TestShared checks a shared-readable table: a tenant reads the
// platform's rows and its own, and changes only its own.
func TestShared(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `CREATE TABLE cost_rates(day date NOT NULL,currency text NOT NULL,per_eur numeric NOT NULL,PRIMARY KEY(day,currency))`); err != nil {
		t.Fatal(err)
	}
	if _, err := Adopt(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO cost_rates VALUES('2026-01-01','USD',1.1,1),('2026-01-01','CAD',1.5,2),('2026-01-01','GBP',0.8,3)`); err != nil {
		t.Fatal(err)
	}
	asApp(t, db, "2", func(tx pgx.Tx) error {
		if n := count(t, tx, `SELECT count(*) FROM cost_rates`); n != 2 {
			t.Fatalf("tenant 2 reads %d rates, want the platform's and its own", n)
		}
		if tag, _ := tx.Exec(ctx, `UPDATE cost_rates SET per_eur=0`); tag.RowsAffected() != 1 {
			t.Fatalf("tenant 2 changed %d rates", tag.RowsAffected())
		}
		return nil
	})
}

// TestOwn is the helper a module calls for a table it reads tenant_id of.
func TestOwn(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `CREATE TABLE widgets(id int PRIMARY KEY); INSERT INTO widgets VALUES(1),(2)`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Own(ctx, db, "widgets"); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM widgets WHERE tenant_id=1`); n != 2 {
		t.Fatalf("widgets owned by the platform: %d", n)
	}
	if n := count(t, db, `SELECT count(*) FROM pg_policy WHERE polrelid='widgets'::regclass AND polname='tenant_audit'`); n != 1 {
		t.Fatal("no policy")
	}
	if _, err := db.Exec(ctx, `CREATE TABLE azure(id int, tenant_id text)`); err != nil {
		t.Fatal(err)
	}
	if err := Own(ctx, db, "azure"); !errors.Is(err, ErrColumnTaken) {
		t.Fatalf("a taken column: %v", err)
	}
	if err := Own(ctx, db, "missing"); err == nil {
		t.Fatal("a missing table was owned")
	}
}

// TestRollback runs the rollback in docs/TENANCY.md: the schema is as it
// was, the data is untouched, and the next start adopts it again.
func TestRollback(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `CREATE TABLE aci_connections(id uuid PRIMARY KEY,tenant_id text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	populate(t, db)
	r, err := Adopt(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, skipped := r.Skipped["aci_connections"]; skipped {
		t.Fatal("aci_connections is not in the registry's adopted tables, so it is never tried")
	}
	// A module's own tables with tenant_id in their keys, one referring to
	// the other as Recovery's do: the rollback keeps their column and keys.
	for _, sql := range []string{
		`CREATE TABLE keyed_parent(tenant_id bigint NOT NULL DEFAULT 1, id int, PRIMARY KEY(tenant_id,id))`,
		`CREATE TABLE keyed_child(tenant_id bigint NOT NULL DEFAULT 1, id int PRIMARY KEY, parent int NOT NULL, FOREIGN KEY(tenant_id,parent) REFERENCES keyed_parent(tenant_id,id))`,
		`CREATE TABLE keyed_index(tenant_id bigint NOT NULL DEFAULT 1, name text NOT NULL)`,
		`CREATE UNIQUE INDEX keyed_index_name ON keyed_index(tenant_id,lower(name))`,
		`INSERT INTO keyed_parent(id) VALUES(1)`,
		`INSERT INTO keyed_child(id,parent) VALUES(1,1)`,
		`INSERT INTO tenancy_tables(name,class) VALUES('keyed_parent','tenant'),('keyed_child','tenant'),('keyed_index','tenant')`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"keyed_parent", "keyed_child", "keyed_index"} {
		if err := Own(ctx, db, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, RollbackSQL); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND column_name='tenant_id' AND table_name NOT IN ('aci_connections','keyed_parent','keyed_child','keyed_index')`); n != 0 {
		t.Fatalf("%d tenant_id columns left", n)
	}
	if n := count(t, db, `SELECT count(*) FROM pg_constraint WHERE conrelid IN ('keyed_parent'::regclass,'keyed_child'::regclass) AND contype IN ('p','f')`); n != 3 {
		t.Fatalf("the keyed tables have %d of their 3 keys", n)
	}
	if n := count(t, db, `SELECT count(*) FROM pg_index WHERE indexrelid='keyed_index_name'::regclass`); n != 1 {
		t.Fatal("the rollback dropped a unique index on tenant_id")
	}
	if n := count(t, db, `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='aci_connections' AND column_name='tenant_id'`); n != 1 {
		t.Fatal("the rollback dropped aci_connections' own tenant_id")
	}
	if n := count(t, db, `SELECT count(*) FROM pg_policy p JOIN pg_class c ON c.oid=p.polrelid WHERE c.relnamespace=current_schema()::regnamespace`); n != 0 {
		t.Fatalf("%d policies left", n)
	}
	if n := count(t, db, `SELECT count(*) FROM pg_class WHERE relnamespace=current_schema()::regnamespace AND relrowsecurity`); n != 0 {
		t.Fatalf("%d tables keep row-level security", n)
	}
	if n := count(t, db, `SELECT count(*) FROM audit`); n != 20000 {
		t.Fatalf("audit has %d rows after the rollback", n)
	}
	again, err := Adopt(ctx, db)
	if err != nil || again.Adopted != r.Adopted {
		t.Fatalf("adopting again: %+v %v", again, err)
	}
}

// TestRegistry checks the classification lists do not overlap.
func TestRegistry(t *testing.T) {
	seen := map[string]string{}
	for list, text := range map[string]string{"platform": platformTables, "shared": sharedTables, "tenant": tenantTables, "pending": pendingTables} {
		for _, n := range strings.Fields(text) {
			if other, dup := seen[n]; dup {
				t.Errorf("%s is listed as %s and %s", n, other, list)
			}
			seen[n] = list
		}
	}
	for n := range notAdopted {
		if other, dup := seen[n]; dup {
			t.Errorf("%s is listed as %s and not adopted", n, other)
		}
	}
	for n, e := range Registry {
		if e.Class == Platform && e.Adopt {
			t.Errorf("platform table %s is adopted", n)
		}
		if e.Class != Platform && !e.Adopt && e.Note == "" {
			t.Errorf("%s is not adopted and says nothing about why", n)
		}
	}
}

// TestMiddleware gives requests the platform tenant and keeps a tenant an
// in-process caller already set.
func TestMiddleware(t *testing.T) {
	var got tenant.ID
	var set bool
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got, set = tenant.From(r.Context()) }))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/stacks", nil))
	if !set || got != tenant.Platform {
		t.Fatalf("request tenant %d %v", got, set)
	}
	r := httptest.NewRequest("GET", "/api/stacks", nil)
	r.Header.Set("X-WMI-Tenant", "7")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if got != tenant.Platform {
		t.Fatalf("a header chose tenant %d", got)
	}
	h.ServeHTTP(httptest.NewRecorder(), r.WithContext(tenant.With(r.Context(), 3)))
	if got != 3 {
		t.Fatalf("in-process tenant replaced: %d", got)
	}
}

// Remote Access stays closed inside tenants: no tenant route may launch a
// connection or list the catalogue until it is opened on purpose.
func TestRemoteAccessClosedInTenants(t *testing.T) {
	for _, r := range OpenRoutes() {
		if strings.Contains(r, "/api/remote") {
			t.Errorf("tenant route %q opens Remote Access", r)
		}
	}
}

// Work stays closed inside tenants: no tenant route may read projects or
// issues until the service desk opens it on purpose.
func TestWorkClosedInTenants(t *testing.T) {
	for _, r := range OpenRoutes() {
		if strings.Contains(r, "/api/work") {
			t.Errorf("tenant route %q opens Work", r)
		}
	}
	for _, table := range []string{"work_projects", "work_issues", "work_comments", "work_attachments", "work_field_values", "work_history"} {
		if e, ok := Registry[table]; !ok || e.Class != Tenant {
			t.Errorf("%s is not a tenant-owned table", table)
		}
	}
}

// Infrastructure as code stays closed inside tenants: no tenant route may
// read projects, start plans or reach the webhook until it is opened on
// purpose.
func TestInfrastructureCodeClosedInTenants(t *testing.T) {
	for _, r := range OpenRoutes() {
		if strings.Contains(r, "/api/iac") || strings.Contains(r, "/hooks/iac") {
			t.Errorf("tenant route %q opens infrastructure as code", r)
		}
	}
	for _, table := range []string{"iac_settings", "iac_runner_images", "iac_projects", "iac_environments", "iac_variables", "iac_runs", "iac_plan_files", "iac_networks", "iac_deliveries", "iac_state_versions", "iac_state_locks", "iac_state_tokens", "iac_policies", "iac_policy_results", "iac_policy_waivers", "iac_drift_reports", "iac_resources"} {
		if e, ok := Registry[table]; !ok || e.Class != Tenant {
			t.Errorf("%s is not a tenant-owned table", table)
		}
	}
}

// TestScopedWork checks work whose queries name no tenant: it sees and
// changes one tenant's rows only, the platform's included, and a loop runs
// once for each tenant but an archived one.
func TestScopedWork(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	r, err := Adopt(ctx, db)
	if err != nil || r.ScopedRole == "" {
		t.Fatalf("adopt: %v %s", err, r.AppRoleProblem)
	}
	platform.SetScopedRole(r.ScopedRole)
	t.Cleanup(func() { platform.SetScopedRole("") })
	for _, sql := range []string{
		`CREATE TABLE later(id bigserial PRIMARY KEY,note text)`, // made after the role
		`INSERT INTO tenants(id,slug,name,status) VALUES(2,'acme','Acme','active'),(3,'globex','Globex','active'),(4,'gone','Gone','archived') ON CONFLICT DO NOTHING`,
		`INSERT INTO environments(id,name,endpoint,tenant_id) SELECT gen_random_uuid(),'t'||t||'-'||g,'agent://'||t||g,t FROM generate_series(2,4) t,generate_series(1,3) g`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	all := count(t, db, `SELECT count(*) FROM environments`)
	sees := func(c context.Context) (n int) {
		if err := db.QueryRow(c, `SELECT count(*) FROM environments`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := sees(tenant.Scope(ctx)); n != all-9 {
		t.Fatalf("the platform's scoped work sees %d of %d", n, all)
	}
	acme := tenant.Scope(tenant.With(ctx, 2))
	if n := sees(acme); n != 3 {
		t.Fatalf("acme's scoped work sees %d", n)
	}
	if n := sees(tenant.AsPlatform(acme)); n != all {
		t.Fatalf("work as the platform is still scoped: %d of %d", n, all)
	}
	if tag, err := db.Exec(acme, `UPDATE environments SET name=name||'!' WHERE name NOT LIKE '%!'`); err != nil || tag.RowsAffected() != 3 {
		t.Fatalf("a change without a tenant reached %d rows (%v)", tag.RowsAffected(), err)
	}
	if _, err := db.Exec(acme, `INSERT INTO later(note) VALUES('x')`); err != nil {
		t.Fatalf("a table made later: %v", err)
	}
	var visited []tenant.ID
	err = platform.EachTenant(ctx, db, `SELECT DISTINCT tenant_id FROM environments WHERE tenant_id>1 ORDER BY 1`, func(c context.Context) error {
		visited = append(visited, tenant.Of(c))
		if n := sees(c); n != 3 {
			t.Errorf("tenant %d's turn sees %d", tenant.Of(c), n)
		}
		if tenant.Of(c) == 2 {
			return errors.New("acme's work failed")
		}
		return nil
	})
	if err == nil || len(visited) != 2 || visited[1] != 3 {
		t.Fatalf("visited %v (%v)", visited, err)
	}
}
