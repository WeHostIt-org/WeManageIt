package server

import (
	"bytes"
	"context"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/api"
	"wemanageit/internal/platform"
	"wemanageit/internal/tenancy"
)

// coreTables lists the tables of Core's schema.
func coreTables(t *testing.T, db *pgxpool.Pool) []string {
	t.Helper()
	rows, err := db.Query(context.Background(), `SELECT relname::text FROM pg_class WHERE relnamespace=current_schema()::regnamespace AND relkind IN ('r','p') AND NOT relispartition ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func startCore(t *testing.T, db *pgxpool.Pool) *App {
	t.Helper()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{2}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// startCoreIdle starts Core without the active-Core work (inventory
// collection, exchange rates, cost rollups and the rest of StartLeader).
// Close cancels that work but does not wait for it, so a collection still
// running writes rows after Close returns; a Core that never starts it
// leaves the rows as New left them.
func startCoreIdle(t *testing.T, db *pgxpool.Pool) *App {
	t.Helper()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{2}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{HighAvailability: true})
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// TestTenancyInventory is the classification check: every table Core
// creates is in tenancy.Registry (platform-global, tenant-owned or
// shared-readable), every table the registry adopts exists, and every one
// has tenant_id and its audit-mode policies. A new table fails it until it
// is classified in internal/tenancy/registry.go and docs/TENANCY.md.
func TestTenancyInventory(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	db, done := editionTestDatabase(t, ctx, raw)
	defer done()
	app := startCore(t, db)
	defer app.Close()
	present := map[string]bool{}
	for _, name := range coreTables(t, db) {
		present[name] = true
		if _, ok := tenancy.Registry[name]; !ok {
			t.Errorf("table %s is not classified: add it to internal/tenancy/registry.go (platform, tenant or shared) and docs/TENANCY.md", name)
		}
	}
	for name, e := range tenancy.Registry {
		if !present[name] && !e.Pending && e.Class != tenancy.Platform {
			t.Errorf("tenancy.Registry adopts %s, which Core no longer creates", name)
		}
	}
	// docs/TENANCY.md gives no count; docs health prints the registry's.
	t.Logf("Core creates %d tables", len(present))
	if len(app.Tenancy.Report.Skipped) != 0 {
		t.Fatalf("tables skipped: %v", app.Tenancy.Report.Skipped)
	}
	// Adopted counts every table in tenancy_tables; Changed leaves out
	// those whose module already gave them tenant_id (tenancy.Own: jobs,
	// schedules), which Adopt only records.
	t.Logf("new install: %d tables adopted, %d changed by Adopt, in %v; application role ready %v %s", app.Tenancy.Report.Adopted, len(app.Tenancy.Report.Changed), app.Tenancy.Report.Took, app.Tenancy.Report.AppRoleReady, app.Tenancy.Report.AppRoleProblem)
	if r, err := tenancy.Adopt(ctx, db); err != nil || len(r.Changed) != 0 {
		t.Fatalf("restart: %+v %v", r, err)
	} else {
		t.Logf("restart: nothing to change, %v", r.Took)
	}
	var missing []string
	rows, err := db.Query(ctx, `SELECT t.name FROM tenancy_tables t WHERE NOT EXISTS(SELECT 1 FROM pg_policy p WHERE p.polrelid=to_regclass(quote_ident(t.name)) AND p.polname=CASE t.mode WHEN 'enforce' THEN 'tenant_enforce' ELSE 'tenant_audit' END)
 OR NOT EXISTS(SELECT 1 FROM information_schema.columns c WHERE c.table_schema=current_schema() AND c.table_name=t.name AND c.column_name='tenant_id' AND c.data_type='bigint' AND c.is_nullable='NO')`)
	if err != nil {
		t.Fatal(err)
	}
	if missing, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(missing) != 0 {
		t.Fatalf("adopted tables without tenant_id or policies: %v %v", missing, err)
	}
	adopted := 0
	for _, name := range tenancy.Adopted() {
		if present[name] {
			adopted++
		}
	}
	if app.Tenancy.Report.Adopted != adopted || app.Tenancy.Enabled(ctx) {
		t.Fatalf("adopted %d of %d; switch on %v", app.Tenancy.Report.Adopted, adopted, app.Tenancy.Enabled(ctx))
	}
	if findings, err := tenancy.Check(ctx, db); err != nil || len(findings) != 0 {
		t.Fatalf("rows outside the platform tenant after a start: %v %v", findings, err)
	}
}

// contents digests each table's rows, leaving tenant_id and the tenancy
// module's own migration record out.
func contents(t *testing.T, db *pgxpool.Pool) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range coreTables(t, db) {
		// The search index is rebuilt in the background after each start,
		// so its rows depend on timing, not on the upgrade.
		if strings.HasPrefix(name, "tenan") || strings.HasPrefix(name, "search_") {
			continue
		}
		var sum string
		q := pgx.Identifier{name}.Sanitize()
		if err := db.QueryRow(context.Background(), `SELECT COALESCE(md5(string_agg(h,',' ORDER BY h)),'') FROM (SELECT md5((to_jsonb(t)-'tenant_id')::text) h FROM `+q+` t WHERE to_jsonb(t)->>'module' IS DISTINCT FROM 'tenancy') x`).Scan(&sum); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out[name] = sum
	}
	return out
}

func changed(a, b map[string]string) []string {
	var out []string
	for k, v := range a {
		if b[k] != v {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// TestTenancyUpgrade upgrades a populated single-tenant database: the
// database is rolled back to the schema before TN1 (RollbackSQL), then
// Core starts on it. Every row is still there and unchanged apart from
// the new tenant_id, which is the platform for all of them; a table whose
// rows a plain restart changes anyway (timestamps of health checks and
// the like) is the only exception allowed.
func TestTenancyUpgrade(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	db, done := editionTestDatabase(t, ctx, raw)
	defer done()
	startCoreIdle(t, db).Close()
	for _, sql := range []string{
		`INSERT INTO environments(id,name,endpoint) SELECT gen_random_uuid(),'env-'||g,'agent://'||g FROM generate_series(1,20) g`,
		`INSERT INTO stacks(id,environment_id,name,definition) SELECT gen_random_uuid(),e.id,'stack-'||e.name,'services: {}' FROM environments e`,
		`INSERT INTO audit(actor,action,resource,outcome) SELECT 'ada','stack.deploy','s-'||g,'success' FROM generate_series(1,500) g`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	first := contents(t, db)
	startCoreIdle(t, db).Close()
	second := contents(t, db)
	noisy := map[string]bool{}
	for _, name := range changed(first, second) {
		noisy[name] = true
	}
	if _, err := db.Exec(ctx, tenancy.RollbackSQL); err != nil {
		t.Fatal(err)
	}
	// Tables whose own keys hold tenant_id (Recovery, Docs, IaC, Remote and
	// the like) keep it; every other one loses it, and no policy is left.
	keys, err := tenantKeys(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, err := db.Query(ctx, `SELECT table_name FROM information_schema.columns WHERE table_schema=current_schema() AND column_name='tenant_id' AND table_name<>'aci_connections' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if !keys[name] {
			left = append(left, name)
		}
	}
	if len(left) != 0 {
		t.Fatalf("rollback left tenant_id on %v", left)
	}
	if !keys["recovery_plan_versions"] || !keys["recovery_runs"] {
		t.Fatalf("Recovery's tables lost their tenant keys: %v", keys)
	}
	var policies int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM pg_policy p JOIN pg_class c ON c.oid=p.polrelid WHERE c.relnamespace=current_schema()::regnamespace AND p.polname LIKE 'tenant\_%'`).Scan(&policies); err != nil || policies != 0 {
		t.Fatalf("rollback left %d tenant policies (%v)", policies, err)
	}
	before := contents(t, db)
	// The upgrade runs inside New, before the leader's background work
	// starts. That work (inventory collection, exchange rates, cost
	// rollups) writes on its own timer and is not waited for by Close, so
	// it never starts here, as for the restart that found the noisy tables
	// above; otherwise the result depends on how long it runs.
	app := startCoreIdle(t, db)
	app.Close()
	after := contents(t, db)
	for _, name := range changed(before, after) {
		if !noisy[name] {
			t.Errorf("upgrading changed the rows of %s", name)
		}
	}
	if app.Tenancy.Report.Adopted == 0 || len(app.Tenancy.Report.Skipped) != 0 {
		t.Fatalf("upgrade: %+v", app.Tenancy.Report)
	}
	t.Logf("upgrade: %d tables adopted, %d changed by Adopt, in %v", app.Tenancy.Report.Adopted, len(app.Tenancy.Report.Changed), app.Tenancy.Report.Took)
	if findings, err := tenancy.Check(ctx, db); err != nil || len(findings) != 0 {
		t.Fatalf("rows outside the platform tenant after the upgrade: %v %v", findings, err)
	}
	var stacks int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM stacks WHERE tenant_id=1`).Scan(&stacks); err != nil || stacks != 20 {
		t.Fatalf("stacks owned by the platform: %d %v", stacks, err)
	}
	again, err := tenantKeys(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for name := range keys {
		if !again[name] {
			t.Errorf("%s lost its tenant keys in the upgrade", name)
		}
	}
}

// tenantKeys lists the tables whose tenant_id is part of a key: a primary
// or unique key, a unique index or a foreign key either way. The rollback
// leaves their column in place.
func tenantKeys(ctx context.Context, db *pgxpool.Pool) (map[string]bool, error) {
	rows, err := db.Query(ctx, `SELECT DISTINCT c.relname FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid
 WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r' AND a.attname='tenant_id' AND NOT a.attisdropped
 AND (EXISTS(SELECT 1 FROM pg_index i WHERE i.indrelid=a.attrelid AND i.indisunique AND a.attnum=ANY(i.indkey::int2[]))
  OR EXISTS(SELECT 1 FROM pg_constraint k WHERE k.contype IN ('p','u','f','x') AND ((k.conrelid=a.attrelid AND a.attnum=ANY(k.conkey)) OR (k.confrelid=a.attrelid AND a.attnum=ANY(k.confkey)))))`)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := map[string]bool{}
	for _, n := range names {
		out[n] = true
	}
	return out, err
}

// TestTenancyRouteIsolation is the per-route isolation index, generated
// from the API catalog the OpenAPI document is built from: one subtest per
// route the clients call, so a new route appears here by itself (routes for
// browser sessions only are not in it). A route opened inside
// tenants (internal/tenancy/open.go) is tried by TestTenancyOpenModules,
// which fails when one is not; every other route is closed inside tenants,
// where the gate answers 404 (TestTenancyIdentity and
// TestTenancyOpenModules check that), and is skipped here.
func TestTenancyRouteIsolation(t *testing.T) {
	ops := api.Operations()
	if len(ops) < 100 {
		t.Fatalf("only %d operations in the API catalog", len(ops))
	}
	open := map[string]bool{}
	for _, r := range tenancy.OpenRoutes() {
		open[r] = true
	}
	// Cloud is installation-wide and its rights are platform-only: none of
	// its routes may open inside a tenant.
	cloudRoutes := 0
	for _, op := range ops {
		if strings.HasPrefix(op.Path, "/api/cloud") {
			cloudRoutes++
			if open[op.Method+" "+op.Path] {
				t.Errorf("Cloud route %s %s is open inside tenants", op.Method, op.Path)
			}
		}
	}
	if cloudRoutes == 0 {
		t.Error("no Cloud routes in the API catalog")
	}
	// A plugin's live console reaches a plugin's servers with the platform's
	// connection: its ticket and socket routes stay closed inside tenants,
	// which have their own (TestTenantConsoles).
	for _, key := range []string{
		"POST /api/plugins/{id}/consoles/{console}/tickets",
		"GET /api/plugins/{id}/consoles/{console}/socket/{ticket}",
	} {
		if open[key] {
			t.Errorf("plugin console route %s is open inside tenants", key)
		}
	}
	for _, op := range ops {
		key := op.Method + " " + op.Path
		t.Run(key, func(t *testing.T) {
			if !open[key] {
				t.Skip("closed inside tenants: the gate answers 404 (docs/TENANCY.md, Open and closed modules)")
			}
			t.Log("open inside tenants; isolation is tried by TestTenancyOpenModules")
		})
	}
}
