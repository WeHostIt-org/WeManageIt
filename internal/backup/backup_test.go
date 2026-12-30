package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
)

// connect returns a connection whose search_path is a new, empty schema.
func connect(t *testing.T, ctx context.Context) *pgx.Conn {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	root, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "backup_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		root.Close(context.Background())
	})
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

// describe returns the schema's structure and a digest of every table, so
// two schemas compare equal only when a restore reproduced everything.
func describe(t *testing.T, ctx context.Context, conn *pgx.Conn) string {
	t.Helper()
	rows, err := conn.Query(ctx, `SELECT 'column '||c.relname||'.'||a.attname||' '||format_type(a.atttypid,a.atttypmod)||' '||a.attnotnull||' '||COALESCE(pg_get_expr(d.adbin,d.adrelid),'')
 FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped LEFT JOIN pg_attrdef d ON d.adrelid=c.oid AND d.adnum=a.attnum
 WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r'
 UNION ALL SELECT 'constraint '||c.relname||' '||co.conname||' '||pg_get_constraintdef(co.oid) FROM pg_constraint co JOIN pg_class c ON c.oid=co.conrelid
 WHERE c.relnamespace=current_schema()::regnamespace AND co.contype<>'n'
 UNION ALL SELECT 'index '||replace(pg_get_indexdef(x.indexrelid),current_schema()||'.','') FROM pg_index x JOIN pg_class c ON c.oid=x.indrelid WHERE c.relnamespace=current_schema()::regnamespace
 UNION ALL SELECT 'sequence '||c.relname||' '||COALESCE(t.relname::text,'') FROM pg_class c
 LEFT JOIN pg_depend d ON d.objid=c.oid AND d.deptype='a' AND d.refclassid='pg_class'::regclass LEFT JOIN pg_class t ON t.oid=d.refobjid
 WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='S'
 ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"owners", "items", "events"} {
		var digest string
		if err = conn.QueryRow(ctx, `SELECT COALESCE(md5(string_agg(t::text, '|' ORDER BY t::text)),'') FROM `+table+` t`).Scan(&digest); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, "data "+table+" "+digest)
	}
	var last string
	if err = conn.QueryRow(ctx, `SELECT last_value||' '||is_called FROM events_id_seq`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	return strings.Join(append(lines, "events_id_seq "+last), "\n")
}

const fixture = `
CREATE TABLE owners(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, role text NOT NULL DEFAULT 'viewer' CHECK(role IN ('admin','viewer')), tags text[] NOT NULL DEFAULT '{}');
CREATE TABLE items(id uuid PRIMARY KEY, owner_id uuid REFERENCES owners(id) ON DELETE CASCADE, body jsonb NOT NULL DEFAULT '{}', note text, size real, created timestamptz NOT NULL DEFAULT now(), UNIQUE(owner_id, note));
CREATE TABLE events(id bigserial PRIMARY KEY, item_id uuid NOT NULL REFERENCES items(id) ON DELETE CASCADE, state text NOT NULL, resolved timestamptz);
CREATE TABLE routes(id int PRIMARY KEY, tenant_id bigint NOT NULL, owner_id uuid, platform_owner uuid GENERATED ALWAYS AS (CASE WHEN tenant_id=1 THEN owner_id END) STORED REFERENCES owners(id), label text);
CREATE UNIQUE INDEX events_open ON events(item_id) WHERE resolved IS NULL;
CREATE INDEX events_state ON events(state DESC);
-- A foreign key may rest on a unique index rather than a constraint.
ALTER TABLE owners ADD COLUMN ref uuid;
CREATE UNIQUE INDEX owners_ref ON owners(ref);
ALTER TABLE items ADD COLUMN owner_ref uuid REFERENCES owners(ref);
INSERT INTO owners VALUES ('11111111-1111-1111-1111-111111111111','alice','admin','{a,"b c"}'),('22222222-2222-2222-2222-222222222222','bob',DEFAULT,DEFAULT);
INSERT INTO items VALUES ('33333333-3333-3333-3333-333333333333','11111111-1111-1111-1111-111111111111','{"k":"tab\tnew\nline","q":"\\."}',E'back\\slash\nand\ttab and \\. alone','1.5','2026-01-02T03:04:05Z'),
 ('44444444-4444-4444-4444-444444444444',NULL,'[]',NULL,NULL,'2026-02-03T04:05:06Z'),
 ('55555555-5555-5555-5555-555555555555','22222222-2222-2222-2222-222222222222','{"u":"ünïcødé ✓"}',E'\\.','-0','2026-03-04T05:06:07Z');
INSERT INTO events(item_id,state,resolved) VALUES ('33333333-3333-3333-3333-333333333333','open',NULL),('44444444-4444-4444-4444-444444444444','closed',now()),('55555555-5555-5555-5555-555555555555','open',NULL);
DELETE FROM events WHERE state='closed';
INSERT INTO routes(id,tenant_id,owner_id,label) VALUES (1,1,'22222222-2222-2222-2222-222222222222','ours'),(2,2,'99999999-9999-9999-9999-999999999999','theirs');
`

func TestRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	source, target := connect(t, ctx), connect(t, ctx)
	if _, err := source.Exec(ctx, fixture); err != nil {
		t.Fatal(err)
	}
	// The target starts with unrelated tables, which restore replaces.
	if _, err := target.Exec(ctx, `CREATE TABLE leftovers(id serial PRIMARY KEY); CREATE TABLE owners(id int)`); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	summary, err := WriteGzip(ctx, source, &file, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Tables != 4 || summary.Rows != 9 || summary.Version != "1.2.3" || summary.Format != 1 {
		t.Fatalf("summary %+v", summary)
	}
	inspected, err := Inspect(bytes.NewReader(file.Bytes()))
	if err != nil || inspected != summary {
		t.Fatalf("inspect %+v %v", inspected, err)
	}
	want := describe(t, ctx, source)
	restored, err := Restore(ctx, target, bytes.NewReader(file.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if restored != summary {
		t.Fatalf("restore summary %+v", restored)
	}
	if got := describe(t, ctx, target); got != want {
		t.Fatalf("restored schema differs\nwant:\n%s\ngot:\n%s", want, got)
	}
	var leftovers bool
	if err = target.QueryRow(ctx, `SELECT to_regclass('leftovers') IS NOT NULL`).Scan(&leftovers); err != nil || leftovers {
		t.Fatalf("restore kept tables the snapshot does not have: %v", err)
	}
	// Constraints and indexes work after restore.
	if _, err = target.Exec(ctx, `INSERT INTO events(item_id,state) VALUES ('33333333-3333-3333-3333-333333333333','open')`); err == nil {
		t.Fatal("the partial unique index was not restored")
	}
	if _, err = target.Exec(ctx, `DELETE FROM owners WHERE name='alice'`); err != nil {
		t.Fatal(err)
	}
	var generated bool
	if err = target.QueryRow(ctx, `SELECT count(platform_owner)=1 AND bool_or(attgenerated='s') FROM routes,pg_attribute WHERE attrelid='routes'::regclass AND attname='platform_owner'`).Scan(&generated); err != nil || !generated {
		t.Fatalf("generated column missing: %v", err)
	}
	var cascaded int
	if err = target.QueryRow(ctx, `SELECT count(*) FROM items WHERE note LIKE 'back%'`).Scan(&cascaded); err != nil || cascaded != 0 {
		t.Fatalf("foreign key cascade missing: %d %v", cascaded, err)
	}

	// The plain script also loads with psql, which reads the same statements.
	plain, _ := gzip.NewReader(bytes.NewReader(file.Bytes()))
	script, _ := io.ReadAll(plain)
	if !strings.HasPrefix(string(script), Header+"\n") || !strings.Contains(string(script), "COPY \"items\"") || !strings.Contains(string(script), "\\.\n") {
		t.Fatalf("unexpected script:\n%s", script)
	}

	// A cut or damaged snapshot changes nothing.
	before := describe(t, ctx, target)
	for name, data := range map[string][]byte{
		"truncated":      script[:len(script)*2/3],
		"no summary":     []byte(strings.Replace(string(script), "-- summary:", "-- nothing:", 1)),
		"not a snapshot": []byte("SELECT 1;\n"),
	} {
		if _, err = Restore(ctx, target, bytes.NewReader(data)); err == nil {
			t.Fatalf("%s snapshot restored", name)
		}
		if got := describe(t, ctx, target); got != before {
			t.Fatalf("%s snapshot changed the database", name)
		}
	}
	if _, err = Inspect(bytes.NewReader(file.Bytes()[:file.Len()-20])); err == nil {
		t.Fatal("inspect accepted a truncated gzip file")
	}

	// Copy reproduces the source in another schema.
	other := connect(t, ctx)
	if _, err = Copy(ctx, source, other, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if got := describe(t, ctx, other); got != want {
		t.Fatalf("copy differs:\n%s", got)
	}
}

// TestRestoreGivesWayToADeadlock: a transaction that holds one table and
// then asks for one the restore already holds is let through, and the restore
// succeeds after it.
func TestRestoreGivesWayToADeadlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	source, target := connect(t, ctx), connect(t, ctx)
	if _, err := source.Exec(ctx, fixture); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if _, err := WriteGzip(ctx, source, &file, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	// The restore notices the deadlock, long before the other side would.
	if _, err := target.Exec(ctx, `CREATE TABLE a(id serial PRIMARY KEY); CREATE TABLE b(id int); CREATE SEQUENCE loose; SET deadlock_timeout='5s'`); err != nil {
		t.Fatal(err)
	}
	other, err := pgx.ConnectConfig(ctx, target.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(context.Background())
	watch, err := pgx.ConnectConfig(ctx, target.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close(context.Background())
	if _, err = other.Exec(ctx, `SET deadlock_timeout='2min'; BEGIN; LOCK TABLE b IN ACCESS SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	restored := make(chan error, 1)
	pid := target.PgConn().PID()
	go func() { _, err := Restore(ctx, target, &file); restored <- err }()
	for waiting := false; !waiting; time.Sleep(20 * time.Millisecond) {
		if err = watch.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE pid=$1 AND NOT granted)`, pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = other.Exec(ctx, `SELECT count(*) FROM a; COMMIT`); err != nil {
		t.Fatalf("the other transaction lost: %v", err)
	}
	if err = <-restored; err != nil {
		t.Fatal(err)
	}
	if got, want := describe(t, ctx, target), describe(t, ctx, source); got != want {
		t.Fatalf("restored schema differs\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestRefusesUncoveredObjects(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn := connect(t, ctx)
	if _, err := Dump(ctx, conn, io.Discard, "x"); err == nil || !strings.Contains(err.Error(), "no tables") {
		t.Fatalf("empty schema: %v", err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE a(id int); CREATE VIEW v AS SELECT * FROM a`); err != nil {
		t.Fatal(err)
	}
	if _, err := Dump(ctx, conn, io.Discard, "x"); err == nil || !strings.Contains(err.Error(), "view (v)") {
		t.Fatalf("view: %v", err)
	}
}

// TestRefusesUnmanagedPolicies: a snapshot leaves row-level security
// policies out, and Core puts back only the tenant policies of the tables
// internal/tenancy registers; any other policy fails the snapshot by name
// instead of being lost on restore.
func TestRefusesUnmanagedPolicies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn := connect(t, ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	dump := func() error {
		_, err := Dump(ctx, conn, io.Discard, "x")
		return err
	}
	exec(`CREATE TABLE a(id int, tenant_id bigint); ALTER TABLE a ENABLE ROW LEVEL SECURITY`)
	exec(`CREATE POLICY own_rows ON a USING (id>0)`)
	if err := dump(); err == nil || !strings.Contains(err.Error(), "policy (own_rows on a)") {
		t.Fatalf("a module's own policy: %v", err)
	}
	exec(`DROP POLICY own_rows ON a; CREATE POLICY tenant_audit ON a USING (true)`)
	if err := dump(); err != nil {
		t.Fatalf("a tenant policy without the tenancy registry: %v", err)
	}
	exec(`CREATE TABLE tenancy_tables(name text PRIMARY KEY)`)
	if err := dump(); err == nil || !strings.Contains(err.Error(), "policy (tenant_audit on a)") {
		t.Fatalf("a tenant policy on a table tenancy does not register: %v", err)
	}
	exec(`INSERT INTO tenancy_tables VALUES('a')`)
	if err := dump(); err != nil {
		t.Fatalf("a registered table's tenant policy: %v", err)
	}
}

// TestQuotaTriggers: the tenant quota functions and triggers Core installs
// on every start (internal/tenancy) neither stop a snapshot nor make a
// restore count rows against a limit: the snapshot leaves them out, the
// restore loads every row, and Core puts the triggers back when it starts.
func TestQuotaTriggers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	quota := `CREATE TABLE things(id int PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT 1);
CREATE FUNCTION wmi_quota_limit(t bigint, k text, which text) RETURNS bigint LANGUAGE sql STABLE AS $f$ SELECT 1::bigint $f$;
CREATE FUNCTION wmi_quota_things() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $f$
BEGIN IF (SELECT count(*) FROM things WHERE tenant_id=NEW.tenant_id)+1>wmi_quota_limit(NEW.tenant_id,'things','hard') THEN
 RAISE EXCEPTION 'limit' USING ERRCODE='WQ001'; END IF; RETURN NEW; END $f$;
CREATE TRIGGER wmi_quota_things BEFORE INSERT ON things FOR EACH ROW WHEN (NEW.tenant_id<>1) EXECUTE FUNCTION wmi_quota_things();`
	source, target := connect(t, ctx), connect(t, ctx)
	for _, c := range []*pgx.Conn{source, target} {
		if _, err := c.Exec(ctx, quota); err != nil {
			t.Fatal(err)
		}
	}
	// Two rows of tenant 2 against a limit of one: the limit was lowered
	// after they were made.
	if _, err := source.Exec(ctx, `ALTER TABLE things DISABLE TRIGGER wmi_quota_things; INSERT INTO things VALUES(1,2),(2,2); ALTER TABLE things ENABLE TRIGGER wmi_quota_things`); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if _, err := Dump(ctx, source, &file, "x"); err != nil {
		t.Fatalf("a schema with quota triggers is not backed up: %v", err)
	}
	if strings.Contains(file.String(), "wmi_quota") {
		t.Fatal("the snapshot carries the quota triggers")
	}
	if _, err := Restore(ctx, target, bytes.NewReader(file.Bytes())); err != nil {
		t.Fatalf("restore over quota triggers: %v", err)
	}
	var n int
	if err := target.QueryRow(ctx, `SELECT count(*) FROM things WHERE tenant_id=2`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("restored rows %d %v", n, err)
	}
	// Other functions are still refused.
	if _, err := source.Exec(ctx, `CREATE FUNCTION wmi_other() RETURNS int LANGUAGE sql AS 'SELECT 1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := Dump(ctx, source, io.Discard, "x"); err == nil || !strings.Contains(err.Error(), "wmi_other") {
		t.Fatalf("an unknown function: %v", err)
	}
}

func TestTooManyLocks(t *testing.T) {
	locks := &pgconn.PgError{Code: "53200", Message: "out of shared memory", Hint: "You might need to increase \"max_locks_per_transaction\"."}
	if !tooManyLocks(fmt.Errorf("ALTER TABLE ONLY x: %w", locks)) {
		t.Fatal("the lock table running out is not recognised")
	}
	if tooManyLocks(&pgconn.PgError{Code: "53200", Message: "out of memory"}) || tooManyLocks(errors.New("out of shared memory")) || tooManyLocks(nil) {
		t.Fatal("another error is taken for the lock table running out")
	}
}
