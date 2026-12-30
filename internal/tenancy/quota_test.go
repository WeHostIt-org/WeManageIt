package tenancy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// quotaDB is testDB adopted, with the quota triggers installed and tenant
// 2 (acme) on a plan of at most three servers and two stacks.
func quotaDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := testDB(t)
	ctx := context.Background()
	if _, err := Adopt(ctx, db); err != nil {
		t.Fatal(err)
	}
	have := installQuotas(ctx, db)
	if !have["servers"] || !have["stacks"] || !have["members"] {
		t.Fatalf("kinds available: %v", have)
	}
	for _, sql := range []string{
		`INSERT INTO tenants(id,slug,name) VALUES(2,'acme','Acme'),(3,'globex','Globex')`,
		`INSERT INTO tenant_plans(id,name,limits) VALUES(1,'Small','{"servers":{"soft":2,"hard":3},"stacks":{"hard":2},"members":{"hard":1}}')`,
		`INSERT INTO tenant_quotas(tenant_id,plan_id) VALUES(2,1)`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	return db
}

func addServers(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgxConnTag, error)
}, tenantID, n int) error {
	_, err := q.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tenant_id) SELECT gen_random_uuid(),'env-'||gen_random_uuid(),'agent://x',$1 FROM generate_series(1,$2)`, tenantID, n)
	return err
}

func refused(t *testing.T, err error, kind string, limit int64) {
	t.Helper()
	hit, ok := platform.QuotaError(err)
	if !ok || hit.Kind != kind || hit.Limit != limit {
		t.Fatalf("want a refusal of %s at %d, got %+v %v", kind, limit, hit, err)
	}
	if !strings.Contains(hit.Message, "limit of") {
		t.Fatalf("message %q", hit.Message)
	}
}

// TestQuotaTrigger: a tenant's hard limit refuses the row that would pass
// it, from a single insert, a bulk insert, a move between tenants and the
// application role alike; the platform and tenants without limits are
// never refused; usage counts rows.
func TestQuotaTrigger(t *testing.T) {
	db := quotaDB(t)
	ctx := context.Background()
	if err := addServers(ctx, poolExec{db}, 2, 3); err != nil {
		t.Fatalf("within the limit: %v", err)
	}
	refused(t, addServers(ctx, poolExec{db}, 2, 1), "servers", 3)
	// A bulk insert that starts within the limit is refused as a whole.
	if _, err := db.Exec(ctx, `DELETE FROM environments WHERE tenant_id=2`); err != nil {
		t.Fatal(err)
	}
	refused(t, addServers(ctx, poolExec{db}, 2, 5), "servers", 3)
	if n := count(t, db, `SELECT count(*) FROM environments WHERE tenant_id=2`); n != 0 {
		t.Fatalf("a refused bulk insert left %d rows", n)
	}
	// The platform and a tenant without a plan have no limit.
	if err := addServers(ctx, poolExec{db}, 1, 10); err != nil {
		t.Fatal(err)
	}
	if err := addServers(ctx, poolExec{db}, 3, 10); err != nil {
		t.Fatal(err)
	}
	// Moving rows into a tenant counts as creating them there.
	if err := addServers(ctx, poolExec{db}, 2, 3); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(ctx, `UPDATE environments SET tenant_id=2 WHERE id=(SELECT id FROM environments WHERE tenant_id=3 LIMIT 1)`)
	refused(t, err, "servers", 3)
	// An update within the tenant is not a new row.
	if _, err := db.Exec(ctx, `UPDATE environments SET name=name||'-x' WHERE tenant_id=2`); err != nil {
		t.Fatalf("an update within the tenant: %v", err)
	}
	// Confined work (the application role) is counted against every row of
	// its tenant, which it cannot see all of.
	err = asApp(t, db, "2", func(tx pgx.Tx) error { return addServers(ctx, txExec{tx}, 2, 1) })
	refused(t, err, "servers", 3)
	// An override replaces the plan's limit; null removes it.
	if _, err := db.Exec(ctx, `UPDATE tenant_quotas SET overrides='{"servers":{"hard":null}}' WHERE tenant_id=2`); err != nil {
		t.Fatal(err)
	}
	if err := addServers(ctx, poolExec{db}, 2, 2); err != nil {
		t.Fatalf("override without a limit: %v", err)
	}
	// Lowering a limit below use removes nothing.
	if _, err := db.Exec(ctx, `UPDATE tenant_quotas SET overrides='{"servers":{"hard":1}}' WHERE tenant_id=2`); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM environments WHERE tenant_id=2`); n != 5 {
		t.Fatalf("servers after lowering the limit: %d", n)
	}
	refused(t, addServers(ctx, poolExec{db}, 2, 1), "servers", 1)
	// A removed member coming back counts again.
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,role,password_hash) VALUES('00000000-0000-0000-0000-00000000000a','ada','viewer','x'),('00000000-0000-0000-0000-00000000000b','bob','viewer','x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) VALUES(2,'00000000-0000-0000-0000-00000000000a','owner','t'),(3,'00000000-0000-0000-0000-00000000000b','owner','t')`); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) VALUES(2,'00000000-0000-0000-0000-00000000000b','viewer','t')`)
	refused(t, err, "members", 1)
	if _, err := db.Exec(ctx, `UPDATE tenant_members SET removed_at=now() WHERE tenant_id=2`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) VALUES(2,'00000000-0000-0000-0000-00000000000b','viewer','t')`); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `UPDATE tenant_members SET removed_at=NULL WHERE tenant_id=2 AND user_id='00000000-0000-0000-0000-00000000000a'`)
	refused(t, err, "members", 1)
	// Usage is counted from the rows.
	m := &Module{DB: db, kinds: map[string]bool{"servers": true, "stacks": true, "members": true}}
	used, err := m.usage(ctx, 2)
	if err != nil || used["servers"] != 5 || used["members"] != 1 {
		t.Fatalf("usage %v %v", used, err)
	}
}

// TestQuotaConcurrent: creations at once cannot both pass the last slot.
func TestQuotaConcurrent(t *testing.T) {
	db := quotaDB(t)
	ctx := context.Background()
	if err := addServers(ctx, poolExec{db}, 2, 2); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	start := make(chan struct{})
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = addServers(ctx, poolExec{db}, 2, 1)
		}(i)
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if _, q := platform.QuotaError(err); !q {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d creations passed the last slot", ok)
	}
	if n := count(t, db, `SELECT count(*) FROM environments WHERE tenant_id=2`); n != 3 {
		t.Fatalf("servers: %d", n)
	}
}

// TestQuotaFunctionsHardened: the quota functions run with Core's schema
// and the session's temporary schema last, so a temporary table cannot
// stand in for the limits or the rows they count; nobody but their owner
// may call them, yet the triggers still fire for every writer; a limited
// tenant's row is refused outside read committed, where counting after the
// lock would miss creations committed meanwhile.
func TestQuotaFunctionsHardened(t *testing.T) {
	db := quotaDB(t)
	ctx := context.Background()
	var schema string
	if err := db.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(ctx, `SELECT p.proname::text,COALESCE(array_to_string(p.proconfig,';'),''),
 has_function_privilege('public',p.oid,'EXECUTE') OR has_function_privilege($1,p.oid,'EXECUTE')
 FROM pg_proc p WHERE p.pronamespace=current_schema()::regnamespace AND p.proname LIKE 'wmi\_quota\_%'`, AppRoleName())
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for rows.Next() {
		var name, config string
		var open bool
		if err := rows.Scan(&name, &config, &open); err != nil {
			t.Fatal(err)
		}
		seen++
		if config != "search_path="+schema+", pg_temp" {
			t.Errorf("%s runs with %q", name, config)
		}
		if open {
			t.Errorf("%s may be called by others than its owner", name)
		}
	}
	rows.Close()
	if seen < 4 {
		t.Fatalf("%d quota functions", seen)
	}
	if err := asApp(t, db, "3", func(tx pgx.Tx) error {
		var v *int64
		return tx.QueryRow(ctx, `SELECT wmi_quota_limit(2,'servers','hard')`).Scan(&v)
	}); err == nil || !strings.Contains(err.Error(), "permission denied for function") {
		t.Fatalf("the application role read another tenant's limit: %v", err)
	}
	if err := addServers(ctx, poolExec{db}, 2, 3); err != nil {
		t.Fatal(err)
	}
	// Temporary tables named like the tables the trigger reads.
	for _, shadow := range []string{
		`CREATE TEMP TABLE tenant_quotas(tenant_id bigint,plan_id bigint,overrides jsonb) ON COMMIT DROP`,
		`CREATE TEMP TABLE environments(tenant_id bigint) ON COMMIT DROP`,
	} {
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, shadow); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO `+pgx.Identifier{schema, "environments"}.Sanitize()+`(id,name,endpoint,tenant_id) VALUES(gen_random_uuid(),'shadow','agent://x',2)`)
		_ = tx.Rollback(ctx)
		refused(t, err, "servers", 3)
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition,tenant_id) SELECT gen_random_uuid(),id,'rr','x',2 FROM environments WHERE tenant_id=2 LIMIT 1`)
	_ = tx.Rollback(ctx)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "0A000" {
		t.Fatalf("a limited tenant's row in a repeatable read transaction: %v", err)
	}
	// The platform's rows and an unlimited tenant's are not affected.
	tx, err = db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := addServers(ctx, txExec{tx}, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := addServers(ctx, txExec{tx}, 3, 1); err != nil {
		t.Fatal(err)
	}
}

// TestQuotaInstall: installing again changes nothing; a disabled trigger
// is enabled again on the next start; rollback removes the triggers.
func TestQuotaInstall(t *testing.T) {
	db := quotaDB(t)
	ctx := context.Background()
	oid := func() uint32 {
		var n uint32
		if err := db.QueryRow(ctx, `SELECT oid::int8 FROM pg_trigger WHERE tgname='wmi_quota_servers' AND tgrelid='environments'::regclass`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := oid()
	installQuotas(ctx, db)
	if oid() != before {
		t.Fatal("an unchanged trigger was replaced")
	}
	if _, err := db.Exec(ctx, `ALTER TABLE environments DISABLE TRIGGER wmi_quota_servers`); err != nil {
		t.Fatal(err)
	}
	installQuotas(ctx, db)
	var enabled string
	if err := db.QueryRow(ctx, `SELECT tgenabled::text FROM pg_trigger WHERE tgname='wmi_quota_servers' AND tgrelid='environments'::regclass`).Scan(&enabled); err != nil || enabled != "O" {
		t.Fatalf("trigger state %q %v", enabled, err)
	}
	if _, err := db.Exec(ctx, RollbackSQL); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	// This test's schema only: the shared test database may hold others.
	if n := count(t, db, `SELECT count(*) FROM pg_trigger g JOIN pg_class c ON c.oid=g.tgrelid WHERE c.relnamespace=current_schema()::regnamespace AND g.tgname LIKE 'wmi\_quota\_%'`); n != 0 {
		t.Fatalf("%d quota triggers left", n)
	}
	if n := count(t, db, `SELECT count(*) FROM pg_proc WHERE proname LIKE 'wmi\_quota\_%' AND pronamespace=current_schema()::regnamespace`); n != 0 {
		t.Fatalf("%d quota functions left", n)
	}
}

// TestNothingDisablesQuotas: no code outside tests turns triggers off, so
// no creation path (restore, import, bulk copy) can skip a quota.
func TestNothingDisablesQuotas(t *testing.T) {
	bad := regexp.MustCompile(`(?i)DISABLE\s+TRIGGER|session_replication_role|DROP\s+TRIGGER[^;` + "`" + `]*wmi_quota`)
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if m := bad.FindString(string(b)); m != "" {
			return errors.New(path + " uses " + m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestQuotaKinds: every enforced kind has a table, a live predicate, a
// count of one tenant and a grouped count; limits are checked.
func TestQuotaKinds(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range Kinds {
		if seen[k.Key] {
			t.Fatalf("%s twice", k.Key)
		}
		seen[k.Key] = true
		if k.Enforced && (k.Table == "" || k.Used == "" || k.Group == "" || !strings.Contains(k.Used, "$T")) {
			t.Fatalf("%s: incomplete", k.Key)
		}
		if k.PerServer && (k.Enforced || k.Used != "" || k.Group != "" || k.Period != "") {
			t.Fatalf("%s: a per-server cap is counted on the server, not from rows", k.Key)
		}
		if k.Refuses != "" && (k.Enforced || !strings.HasSuffix(k.Refuses, ".")) {
			t.Fatalf("%s: Refuses is a sentence for kinds no trigger guards", k.Key)
		}
		if k.LimitOnly && (k.Enforced || k.Used != "" || k.Period != "") {
			t.Fatalf("%s: an upper bound is not counted", k.Key)
		}
		if k.Period != "minute" && !k.unmetered() && (k.Used == "" || k.Group == "") {
			t.Fatalf("%s: not metered", k.Key)
		}
	}
	one, two := int64(1), int64(2)
	if _, p := (Limits{"servers": {Soft: &two, Hard: &one}}).clean(); p == "" {
		t.Fatal("soft above hard accepted")
	}
	if _, p := (Limits{"widgets": {Hard: &one}}).clean(); p == "" {
		t.Fatal("unknown kind accepted")
	}
	if _, p := (Limits{"api_requests": {Soft: &one}}).clean(); p == "" {
		t.Fatal("a warning level on the API rate accepted")
	}
	eff := effective(Limits{"servers": {Hard: &two}, "stacks": {Hard: &two}}, Limits{"servers": {}})
	if eff["servers"].Hard != nil || *eff["stacks"].Hard != 2 {
		t.Fatalf("effective %v", eff)
	}
	// The web app lists the same kinds, in the same order.
	web, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "modules", "tenancy", "quotas.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	var keys, want []string
	for _, m := range regexp.MustCompile(`key: "([a-z_]+)"`).FindAllStringSubmatch(string(web), -1) {
		keys = append(keys, m[1])
	}
	for _, k := range Kinds {
		want = append(want, k.Key)
	}
	for i, m := range regexp.MustCompile(`(?s)key: "[a-z_]+".*?enforced: (true|false)`).FindAllStringSubmatch(string(web), -1) {
		if i < len(Kinds) && (m[1] == "true") != Kinds[i].refuses() {
			t.Fatalf("web quotaKinds %s: enforced %s", Kinds[i].Key, m[1])
		}
	}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("web quotaKinds %v, want %v", keys, want)
	}
}

type pgxConnTag = interface{ RowsAffected() int64 }

type poolExec struct{ db *pgxpool.Pool }

func (p poolExec) Exec(ctx context.Context, sql string, args ...any) (pgxConnTag, error) {
	return p.db.Exec(ctx, sql, args...)
}

type txExec struct{ tx pgx.Tx }

func (p txExec) Exec(ctx context.Context, sql string, args ...any) (pgxConnTag, error) {
	return p.tx.Exec(ctx, sql, args...)
}

// TestDiskCache: a tenant's disk use on a server is read once per
// diskFresh while it is under the cap; a reading at or over the cap, a
// stale one and another tenant or server are read again.
func TestDiskCache(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	c := &diskCache{now: func() time.Time { return now }}
	reads := 0
	used := int64(100)
	measure := func(context.Context, string, tenant.ID) (int64, error) { reads++; return used, nil }
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if got, err := c.read(ctx, "s1", 7, 200, measure); err != nil || got != 100 {
			t.Fatalf("read %d: %d %v", i, got, err)
		}
	}
	if reads != 1 {
		t.Fatalf("Docker asked %d times within the cache window", reads)
	}
	c.read(ctx, "s2", 7, 200, measure)
	c.read(ctx, "s1", 8, 200, measure)
	if reads != 3 {
		t.Fatalf("another server or tenant shared a reading: %d", reads)
	}
	// At or over the cap: always read again, so freeing space counts now.
	used = 300
	now = now.Add(diskFresh)
	c.read(ctx, "s1", 7, 200, measure)
	used = 50
	if got, _ := c.read(ctx, "s1", 7, 200, measure); got != 50 || reads != 5 {
		t.Fatalf("a reading over the cap was kept: %d after %d reads", got, reads)
	}
	if _, err := c.read(ctx, "s3", 7, 200, func(context.Context, string, tenant.ID) (int64, error) { return 0, errors.New("agent offline") }); err == nil {
		t.Fatal("a failed reading was not an error")
	}
}
