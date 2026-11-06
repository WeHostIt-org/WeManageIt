package pgmaint

import (
	"context"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

func TestNeedsRebuild(t *testing.T) {
	musl := Collation{Provider: "c", Collate: "en_US.utf8", Libc: "musl"}
	glibc := Collation{Provider: "c", Collate: "en_US.utf8", Libc: "glibc", Recorded: "2.36", Actual: "2.36"}
	// A database initialised under musl, opened under glibc: PostgreSQL
	// recorded no version.
	moved := glibc
	moved.Recorded = ""
	upgraded := glibc
	upgraded.Actual = "2.41"
	c := Collation{Provider: "c", Collate: "C", Libc: "glibc", Independent: true}
	for _, tc := range []struct {
		name     string
		c        Collation
		recorded string
		want     bool
	}{
		{"musl, first start", musl, "", false},
		{"glibc, first start", glibc, "", false},
		{"musl database opened under glibc, first start", moved, "", true},
		{"glibc upgraded under PostgreSQL, first start", upgraded, "", true},
		{"musl to glibc", glibc, musl.Fingerprint(), true},
		{"glibc back to musl", musl, glibc.Fingerprint(), true},
		{"unchanged", glibc, glibc.Fingerprint(), false},
		{"a rebuild was cut short", glibc, "rebuilding", true},
		{"C locale everywhere", c, "", false},
		{"C locale after a cut-short rebuild", c, "rebuilding", true},
	} {
		if got := NeedsRebuild(tc.c, tc.recorded); got != tc.want {
			t.Errorf("%s: NeedsRebuild = %v, want %v", tc.name, got, tc.want)
		}
	}
	if musl.Fingerprint() == glibc.Fingerprint() {
		t.Fatal("musl and glibc share a fingerprint")
	}
}

func TestLibcOf(t *testing.T) {
	for v, want := range map[string]string{
		"PostgreSQL 18.6 on x86_64-pc-linux-musl, compiled by gcc (Alpine 14.2.0) 14.2.0, 64-bit":        "musl",
		"PostgreSQL 18.6 (Debian 18.6-1.pgdg12+1) on aarch64-unknown-linux-gnu, compiled by gcc, 64-bit": "glibc",
		"PostgreSQL 18.6 on x86_64-windows, compiled by msvc-19.43.34808, 64-bit":                        "x86_64-windows",
	} {
		if got := libcOf(v); got != want {
			t.Errorf("libcOf(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestBuildFraction(t *testing.T) {
	if f := buildFraction("building index: scanning table", 50, 100, 0, 0); f != 0.25 {
		t.Errorf("scanning half the table: %v", f)
	}
	if f := buildFraction("building index: sorting live tuples", 100, 100, 0, 0); f != 0.5 {
		t.Errorf("sorting: %v", f)
	}
	if f := buildFraction("building index: loading tuples in tree", 100, 100, 30, 40); f != 0.875 {
		t.Errorf("loading three quarters: %v", f)
	}
	if f := buildFraction("initializing", 0, 0, 0, 0); f != 0 {
		t.Errorf("initializing: %v", f)
	}
}

func TestReadPull(t *testing.T) {
	stream := `{"status":"Pulling from pgvector/pgvector","id":"0.8.6-pg18-bookworm"}
{"status":"Pulling fs layer","progressDetail":{},"id":"a"}
{"status":"Downloading","progressDetail":{"current":10,"total":100},"id":"a"}
{"status":"Downloading","progressDetail":{"current":5,"total":50},"id":"b"}
{"status":"Download complete","progressDetail":{},"id":"a"}
{"status":"Already exists","progressDetail":{},"id":"c"}
{"status":"Downloading","progressDetail":{"current":50,"total":50},"id":"b"}
`
	var last PullProgress
	if err := readPull(strings.NewReader(stream), "x", func(p PullProgress) { last = p }); err != nil {
		t.Fatal(err)
	}
	// Reports are throttled, so only the first is certain.
	if last.BytesTotal != 100 || last.BytesDone != 10 {
		t.Errorf("first report = %+v", last)
	}
	err := readPull(strings.NewReader(`{"error":"toomanyrequests: rate limit"}`+"\n"), "x", func(PullProgress) {})
	if err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("error event: %v", err)
	}
}

func TestOfficialPostgres18(t *testing.T) {
	for image, want := range map[string]bool{
		"postgres:18-alpine":                         true,
		"docker.io/library/postgres:18.6-alpine3.22": true,
		"postgres:17-alpine":                         false,
		"pgvector/pgvector:0.8.6-pg18-bookworm":      false,
		"registry.example.com/postgres:18":           false,
	} {
		if got := officialPostgres18(image); got != want {
			t.Errorf("officialPostgres18(%q) = %v", image, got)
		}
	}
}

func TestState(t *testing.T) {
	st := NewState("pgvector", "1.0", Step{Key: "a", Label: "A"}, Step{Key: "b", Label: "B"}, Step{Key: "c", Label: "C"})
	st.Set("a", Running, "")
	st.Report("a", Progress{Done: 1, Total: 2})
	snap := st.Snapshot()
	st.Report("a", Progress{Done: 2, Total: 2})
	if snap.Steps[0].Progress.Done != 1 {
		t.Error("a snapshot shares its progress with the state")
	}
	st.Set("a", Done, "ok")
	st.Drop("b")
	snap = st.Snapshot()
	if len(snap.Steps) != 2 || snap.Steps[1].Key != "c" || snap.Steps[0].Progress != nil || snap.Steps[2-1].Status != Waiting {
		t.Errorf("steps = %+v", snap.Steps)
	}
	st.Finish(OutcomeDone, "")
	if s := st.Snapshot(); s.FinishedAt == nil || s.Outcome != OutcomeDone || !s.Active {
		t.Errorf("finished = %+v", s)
	}
	var none *State
	none.Set("a", Done, "") // Rebuild without a page reports nowhere.
}

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := "pgmaint_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); root.Close() })
	return db
}

// Only indexes whose order depends on the collation are rebuilt, and the
// collation they now match is recorded.
func TestRebuild(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	_, err := db.Exec(ctx, `CREATE TABLE names (id bigint PRIMARY KEY, name text UNIQUE, code text COLLATE "C", at timestamptz);
CREATE UNIQUE INDEX names_lower ON names (lower(name));
CREATE INDEX names_code ON names (code);
CREATE INDEX names_at ON names (at);
INSERT INTO names SELECT g, 'Name ' || g, 'c' || g, now() FROM generate_series(1, 2000) g`)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ReadCollation(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	indexes, err := CollationIndexes(ctx, db, c)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range indexes {
		names = append(names, x.Name[strings.Index(x.Name, ".")+1:])
	}
	slices.Sort(names)
	want := []string{"names_lower", "names_name_key"}
	if c.Independent {
		want = nil
	}
	if !slices.Equal(names, want) {
		t.Fatalf("collation indexes = %v, want %v", names, want)
	}
	// First start: the current collation is recorded, nothing rebuilt.
	run, err := Plan(ctx, db, Options{Version: "1.0"})
	if err != nil || run != nil {
		t.Fatalf("Plan on an unchanged database = %v, %v", run, err)
	}
	// The indexes were built under another C library.
	if _, err = db.Exec(ctx, `UPDATE core_collation SET fingerprint='c/en_US.utf8/musl/'`); err != nil {
		t.Fatal(err)
	}
	run, err = Plan(ctx, db, Options{Version: "1.0"})
	if err != nil || run == nil {
		t.Fatalf("Plan after a change = %v, %v", run, err)
	}
	snap := run.State().Snapshot()
	if snap.Reason != "collation" || len(snap.Steps) != 3 {
		t.Fatalf("a rebuild-only run = %+v", snap)
	}
	if err = run.Do(ctx); err != nil {
		t.Fatal(err)
	}
	snap = run.State().Snapshot()
	if snap.Outcome != OutcomeDone || snap.Steps[1].Status != map[bool]string{true: Done, false: Skipped}[len(want) > 0] {
		t.Fatalf("after the run: %+v", snap)
	}
	var fingerprint string
	var rebuilt int
	if err = db.QueryRow(ctx, `SELECT fingerprint, rebuilt_indexes FROM core_collation`).Scan(&fingerprint, &rebuilt); err != nil {
		t.Fatal(err)
	}
	if fingerprint != c.Fingerprint() || rebuilt != len(want) {
		t.Errorf("recorded %q after %d rebuilt, want %q after %d", fingerprint, rebuilt, c.Fingerprint(), len(want))
	}
	if run, err = Plan(ctx, db, Options{Version: "1.0"}); err != nil || run != nil {
		t.Errorf("Plan after the rebuild = %v, %v", run, err)
	}
}
