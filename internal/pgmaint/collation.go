package pgmaint

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// collationSchema records the collation Core's text indexes were last built
// under.
const collationSchema = `CREATE TABLE IF NOT EXISTS core_collation (
 id int PRIMARY KEY DEFAULT 1 CHECK (id = 1),
 fingerprint text NOT NULL,
 libc text NOT NULL DEFAULT '',
 rebuilt_indexes int NOT NULL DEFAULT 0,
 rebuilt_at timestamptz,
 updated_at timestamptz NOT NULL DEFAULT now()
)`

// Collation is how the database orders text, and whether that depends on
// the C library or ICU at all.
type Collation struct {
	Provider string // c (libc), i (ICU) or b (builtin)
	Collate  string
	// Libc is musl or glibc (from version()), or what else it reports.
	Libc string
	// Recorded is pg_database.datcollversion, Actual what the library
	// reports now; musl reports none.
	Recorded, Actual string
	// Independent: C, POSIX or the builtin provider, which order by code
	// point everywhere.
	Independent bool
}

// Fingerprint is a comparable summary of the collation.
func (c Collation) Fingerprint() string {
	if c.Independent {
		return "independent"
	}
	return strings.Join([]string{c.Provider, c.Collate, c.Libc, c.Actual}, "/")
}

// libcOf reads the C library from version(), such as "… on
// x86_64-pc-linux-musl, compiled by gcc …".
func libcOf(version string) string {
	switch {
	case strings.Contains(version, "-musl"):
		return "musl"
	case strings.Contains(version, "-gnu"):
		return "glibc"
	}
	if i := strings.Index(version, " on "); i >= 0 {
		rest := version[i+4:]
		if j := strings.IndexAny(rest, ", "); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	return "unknown"
}

// ReadCollation reads the database's collation.
func ReadCollation(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (Collation, error) {
	var c Collation
	var version string
	var num int
	if err := q.QueryRow(ctx, `SELECT current_setting('server_version_num')::int, version()`).Scan(&num, &version); err != nil {
		return c, err
	}
	actual := `''`
	if num >= 150000 {
		actual = `coalesce(pg_database_collation_actual_version(d.oid),'')`
	}
	err := q.QueryRow(ctx, `SELECT d.datlocprovider::text, d.datcollate, coalesce(d.datcollversion,''), `+actual+`
 FROM pg_database d WHERE d.datname=current_database()`).Scan(&c.Provider, &c.Collate, &c.Recorded, &c.Actual)
	if err != nil {
		return c, err
	}
	c.Libc = libcOf(version)
	c.Independent = c.Provider == "b" || (c.Provider == "c" && (c.Collate == "C" || c.Collate == "POSIX"))
	return c, nil
}

// stored is the fingerprint the indexes were last built under, or "" when
// none was recorded.
func stored(ctx context.Context, db *pgxpool.Pool) (string, error) {
	if err := ensure(ctx, db, collationSchema); err != nil {
		return "", err
	}
	var f string
	err := db.QueryRow(ctx, `SELECT fingerprint FROM core_collation`).Scan(&f)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return f, err
}

// NeedsRebuild reports whether text indexes must be rebuilt: the collation
// changed since they were built. Without a record, a database created
// where the library reports no collation version (musl) and now opened
// where it does (glibc) needs one, and so does a version PostgreSQL
// recorded that no longer matches.
func NeedsRebuild(c Collation, recorded string) bool {
	if c.Independent {
		return recorded != "" && recorded != c.Fingerprint()
	}
	if recorded != "" {
		return recorded != c.Fingerprint()
	}
	if c.Actual == "" {
		return false
	}
	return c.Recorded == "" || c.Recorded != c.Actual
}

// Index is one index whose order depends on the collation.
type Index struct {
	Name  string // schema-qualified and quoted
	Bytes int64
}

// CollationIndexes lists the indexes in Core's schema whose order depends
// on the collation, smallest first: indexes with a key or expression in a
// collation other than C, POSIX or the builtin provider's (the database
// default counts unless it is one of those).
func CollationIndexes(ctx context.Context, db *pgxpool.Pool, c Collation) ([]Index, error) {
	rows, err := db.Query(ctx, `SELECT format('%I.%I', n.nspname, ic.relname), pg_relation_size(i.indexrelid)
 FROM pg_index i
 JOIN pg_class ic ON ic.oid=i.indexrelid
 JOIN pg_namespace n ON n.oid=ic.relnamespace
 WHERE n.nspname=current_schema() AND ic.relkind='i'
   AND EXISTS (SELECT 1 FROM unnest(i.indcollation::oid[]) k(coll) JOIN pg_collation co ON co.oid=k.coll
     WHERE co.collname NOT IN ('C','POSIX','ucs_basic') AND co.collprovider<>'b'
       AND NOT (co.collprovider='d' AND $1))
 ORDER BY 2, 1`, c.Independent)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Index, error) {
		var x Index
		return x, r.Scan(&x.Name, &x.Bytes)
	})
}

// Rebuild rebuilds the indexes one at a time, reporting progress on step,
// then has PostgreSQL record the collation version and stores the new
// fingerprint. It holds an advisory lock: other Cores sharing the database
// wait, then find nothing left to do.
func Rebuild(ctx context.Context, db *pgxpool.Pool, st *State, step string) (int, error) {
	conn, err := platform.LockConn(ctx, db, "wmi.pgmaint.collation", true)
	if err != nil {
		return 0, err
	}
	defer conn.Close(context.Background())
	c, err := ReadCollation(ctx, conn)
	if err != nil {
		return 0, err
	}
	recorded, err := stored(ctx, db)
	if err != nil {
		return 0, err
	}
	if !NeedsRebuild(c, recorded) {
		return 0, record(ctx, db, c, 0)
	}
	indexes, err := CollationIndexes(ctx, db, c)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, x := range indexes {
		total += x.Bytes
	}
	slog.InfoContext(ctx, "Database: text is ordered differently than when the indexes were built; rebuilding indexes", "collation", c.Fingerprint(), "was", orNone(recorded), "indexes", len(indexes), "size", bytesText(total))
	// Until every index is rebuilt, no collation matches them all: a
	// rebuild cut short, here or under another image, starts over.
	if _, err = db.Exec(ctx, `INSERT INTO core_collation (id,fingerprint) VALUES (1,'rebuilding') ON CONFLICT (id) DO UPDATE SET fingerprint='rebuilding', updated_at=now()`); err != nil {
		return 0, err
	}
	pid := conn.PgConn().PID()
	start := time.Now()
	var done int64
	for i, x := range indexes {
		report := func(frac float64) {
			now := done + int64(frac*float64(x.Bytes))
			fraction := float64(i) / float64(max(len(indexes), 1))
			if total > 0 {
				fraction = float64(now) / float64(total)
			}
			st.Report(step, Progress{Done: int64(i), Total: int64(len(indexes)), BytesDone: now, BytesTotal: total, ETASeconds: eta(time.Since(start), fraction)})
		}
		report(0)
		watch, stop := context.WithCancel(ctx)
		go watchIndexBuild(watch, db, pid, report)
		_, err := conn.Exec(ctx, `REINDEX INDEX `+x.Name)
		stop()
		if err != nil {
			return i, fmt.Errorf("Rebuilding index %s failed: %w", x.Name, err)
		}
		done += x.Bytes
	}
	st.Report(step, Progress{Done: int64(len(indexes)), Total: int64(len(indexes)), BytesDone: total, BytesTotal: total})
	var name string
	if err = conn.QueryRow(ctx, `SELECT current_database()`).Scan(&name); err == nil {
		// Only the database's owner may; without it PostgreSQL keeps
		// warning about the old version, which changes nothing here.
		if _, err = conn.Exec(ctx, `ALTER DATABASE `+pgx.Identifier{name}.Sanitize()+` REFRESH COLLATION VERSION`); err != nil {
			slog.WarnContext(ctx, "Database: the collation version could not be recorded", "error", err)
		}
	}
	if c, err = ReadCollation(ctx, conn); err != nil {
		return len(indexes), err
	}
	slog.InfoContext(ctx, "Database: rebuilt indexes", "indexes", len(indexes), "took", time.Since(start).Round(time.Second))
	return len(indexes), record(ctx, db, c, len(indexes))
}

// record stores the fingerprint the indexes are now built under.
func record(ctx context.Context, db *pgxpool.Pool, c Collation, rebuilt int) error {
	at := "NULL"
	if rebuilt > 0 {
		at = "now()"
	}
	_, err := db.Exec(ctx, `INSERT INTO core_collation (id,fingerprint,libc,rebuilt_indexes,rebuilt_at) VALUES (1,$1,$2,$3,`+at+`)
 ON CONFLICT (id) DO UPDATE SET fingerprint=EXCLUDED.fingerprint, libc=EXCLUDED.libc, updated_at=now(),
   rebuilt_indexes=CASE WHEN $3>0 THEN EXCLUDED.rebuilt_indexes ELSE core_collation.rebuilt_indexes END,
   rebuilt_at=coalesce(EXCLUDED.rebuilt_at, core_collation.rebuilt_at)`, c.Fingerprint(), c.Libc, rebuilt)
	return err
}

// watchIndexBuild reports the fraction of the index build on pid done,
// every second, from pg_stat_progress_create_index: the table scan is the
// first half, loading the sorted tuples the second.
func watchIndexBuild(ctx context.Context, db *pgxpool.Pool, pid uint32, report func(float64)) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var phase string
		var blocksDone, blocksTotal, tuplesDone, tuplesTotal int64
		err := db.QueryRow(ctx, `SELECT phase, blocks_done, blocks_total, tuples_done, tuples_total FROM pg_stat_progress_create_index WHERE pid=$1`, int32(pid)).
			Scan(&phase, &blocksDone, &blocksTotal, &tuplesDone, &tuplesTotal)
		if err != nil {
			continue
		}
		report(buildFraction(phase, blocksDone, blocksTotal, tuplesDone, tuplesTotal))
	}
}

func buildFraction(phase string, blocksDone, blocksTotal, tuplesDone, tuplesTotal int64) float64 {
	ratio := func(a, b int64) float64 {
		if b <= 0 {
			return 0
		}
		return min(1, float64(a)/float64(b))
	}
	switch {
	case strings.Contains(phase, "loading tuples"):
		return 0.5 + 0.5*ratio(tuplesDone, tuplesTotal)
	case strings.Contains(phase, "sorting"):
		return 0.5
	case strings.Contains(phase, "scanning"), strings.Contains(phase, "building"):
		return 0.5 * ratio(blocksDone, blocksTotal)
	}
	return 0
}

// ensure runs ddl (CREATE … IF NOT EXISTS), once more if it fails: Cores
// starting together can race to create the same table, and the loser
// sees a duplicate in the catalog.
func ensure(ctx context.Context, db *pgxpool.Pool, ddl string) error {
	if _, err := db.Exec(ctx, ddl); err == nil {
		return nil
	}
	time.Sleep(200 * time.Millisecond)
	_, err := db.Exec(ctx, ddl)
	return err
}

func orNone(s string) string {
	if s == "" {
		return "not recorded"
	}
	return s
}

func bytesText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n/1024)
}
