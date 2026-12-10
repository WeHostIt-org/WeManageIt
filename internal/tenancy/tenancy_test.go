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
	"time"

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
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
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
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE `+pgx.Identifier{AppRoleName()}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, of); err != nil {
		t.Fatal(err)
	}
	return fn(tx)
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
	if !rls || forced || !notNull || def != "1" {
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
	// A row written without naming its tenant takes the column's default
	// (the platform), which tenant 2 may not write either.
	err = asApp(t, db, "2", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES(gen_random_uuid(),'intruder','agent://x')`)
		return err
	})
	if !errors.As(err, &pg) || pg.Code != "42501" {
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
	var forced bool
	db.QueryRow(ctx, `SELECT relforcerowsecurity FROM pg_class WHERE oid='environments'::regclass`).Scan(&forced)
	if !forced {
		t.Fatal("enforcement did not force row-level security")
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
	if _, err := db.Exec(ctx, RollbackSQL); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND column_name='tenant_id' AND table_name<>'aci_connections'`); n != 0 {
		t.Fatalf("%d tenant_id columns left", n)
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
