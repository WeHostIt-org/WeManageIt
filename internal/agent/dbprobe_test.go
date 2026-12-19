package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// sqliteFile is a database file of pages pages with a consistent header.
func sqliteFile(pages int, headerPages uint32) []byte {
	b := make([]byte, pages*4096)
	copy(b, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(b[16:], 4096)
	binary.BigEndian.PutUint32(b[24:], 7)
	binary.BigEndian.PutUint32(b[28:], headerPages)
	binary.BigEndian.PutUint32(b[92:], 7)
	return b
}

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

// TestDatabaseProbes runs each probe on restored files, without the
// databases' own tools (PATH is empty), so only the built-in checks
// decide.
func TestDatabaseProbes(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	write := func(p string, data []byte) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(p, "/")))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("/srv/app/good.db", sqliteFile(3, 3))
	write("/srv/app/short.db", sqliteFile(3, 3)[:9000])
	write("/srv/app/lost.db", sqliteFile(2, 3))
	write("/srv/app/text.db", []byte("not a database"))
	write("/srv/dumps/pg.sql", []byte("--\n-- PostgreSQL database dump\n--\nCREATE TABLE t();\n--\n-- PostgreSQL database dump complete\n--\n"))
	write("/srv/dumps/pg-cut.sql", []byte("--\n-- PostgreSQL database dump\n--\nCREATE TABLE t();\nCOPY t FROM stdin;\n"))
	write("/srv/dumps/pg.dump", append([]byte("PGDMP\x01\x0e\x00"), make([]byte, 100)...))
	write("/srv/dumps/dir/toc.dat", append([]byte("PGDMP"), make([]byte, 10)...))
	write("/srv/dumps/my.sql.gz", gz("-- MySQL dump 10.13\nINSERT INTO t VALUES (1);\n-- Dump completed on 2026-12-19 10:00:00\n"))
	write("/srv/dumps/my-cut.sql", []byte("-- MySQL dump 10.13\nINSERT INTO t VALUES (1"))
	write("/var/lib/postgresql/16/main/PG_VERSION", []byte("16\n"))
	write("/var/lib/postgresql/16/main/global/pg_control", make([]byte, 8192))
	write("/var/lib/postgresql/15/main/PG_VERSION", []byte("15\n"))

	for _, c := range []struct {
		engine, path string
		pass         bool
		says         string
	}{
		{"sqlite", "/srv/app/good.db", true, "pages themselves were not checked"},
		{"sqlite", "/srv/app/short.db", false, "cut short"},
		{"sqlite", "/srv/app/lost.db", false, "header counts 3 pages"},
		{"sqlite", "/srv/app/text.db", false, "Not an SQLite database"},
		{"sqlite", "/srv/app/missing.db", false, "was not restored"},
		{"postgres-dump", "/srv/dumps/pg.sql", true, "completion line"},
		{"postgres-dump", "/srv/dumps/pg-cut.sql", false, "cut short"},
		{"postgres-dump", "/srv/dumps/pg.dump", true, "table of contents was not read"},
		{"postgres-dump", "/srv/dumps/dir", true, "pg_dump's header"},
		{"mysql-dump", "/srv/dumps/my.sql.gz", true, "gzip stream was read whole"},
		{"mysql-dump", "/srv/dumps/my-cut.sql", false, "Dump completed"},
		{"postgres-data", "/var/lib/postgresql/16/main", true, "PostgreSQL 16 data directory"},
		{"postgres-data", "/var/lib/postgresql/15/main", false, "pg_control"},
		{"postgres-data", "/srv/app/good.db", false, "Not a PostgreSQL data directory"},
		{"oracle", "/srv/app/good.db", false, "does not know the probe"},
		{"sqlite", "/srv/app/../app/good.db", false, "not an absolute path"},
	} {
		r := runProbe(context.Background(), agentprotocol.BackupProbe{Engine: c.engine, Path: c.path}, root, io.Discard)
		if (r.Status == "passed") != c.pass || !strings.Contains(r.Output+r.Error, c.says) {
			t.Errorf("%s %s: %s (%q, %q); want pass=%v saying %q", c.engine, c.path, r.Status, r.Output, r.Error, c.pass, c.says)
		}
		if r.Name != "Database probe "+c.engine+" "+c.path {
			t.Errorf("name %q", r.Name)
		}
	}

	// A link is never followed, not even inside the restore directory.
	if err := os.Symlink(filepath.Join(root, "srv", "app", "good.db"), filepath.Join(root, "srv", "app", "link.db")); err == nil {
		r := runProbe(context.Background(), agentprotocol.BackupProbe{Engine: "sqlite", Path: "/srv/app/link.db"}, root, io.Discard)
		if r.Status == "passed" || !strings.Contains(r.Error, "link") {
			t.Errorf("link: %s %q", r.Status, r.Error)
		}
	}
}

// TestDatabaseProbeLimits: a dump probe stops when its context ends and
// refuses a stream that expands past its cap; an SQLite file whose -wal
// beside it is a link is not opened.
func TestDatabaseProbeLimits(t *testing.T) {
	dir := t.TempDir()
	dump := filepath.Join(dir, "my.sql.gz")
	if err := os.WriteFile(dump, gz(strings.Repeat("INSERT INTO t VALUES (1);\n", 4000)+"-- Dump completed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := probeTrailer(ctx, dump, "-- Dump completed", "ok"); err == nil {
		t.Fatal("read on after its context ended")
	}
	old := maxProbeBytes
	maxProbeBytes = 1000
	_, err := probeTrailer(context.Background(), dump, "-- Dump completed", "ok")
	maxProbeBytes = old
	if err == nil || !strings.Contains(err.Error(), "expands past") {
		t.Fatalf("no cap: %v", err)
	}
	if _, err := probeTrailer(context.Background(), dump, "-- Dump completed", "ok"); err != nil {
		t.Fatalf("under the cap: %v", err)
	}
	db := filepath.Join(dir, "app.db")
	if err := os.WriteFile(db, sqliteFile(3, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), db+"-wal"); err != nil {
		t.Skip("symbolic links are not available here:", err)
	}
	if _, err := probeSQLite(context.Background(), db, 3*4096); err == nil || !strings.Contains(err.Error(), "not a plain file") {
		t.Fatalf("followed a linked -wal: %v", err)
	}
}
