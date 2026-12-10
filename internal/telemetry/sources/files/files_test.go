package files

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const sample = "\xef\xbb\xbfTime;Host;Load;Up\n2026-10-01 11:10:00;web-1;0,5;true\n2026-10-01 11:20:00;web-2;1,25;false\n2026-09-01 00:00:00;web-1;;true\n"

func TestCSVFromURL(t *testing.T) {
	var gets atomic.Int32
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/exports/load.csv" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(sample))
	}))
	defer srv.Close()
	src := sourcetest.Open(t, sourcetest.Config("csv", srv.URL+"/exports/load.csv", map[string]any{"delimiter": ";"}, map[string]string{"token": "csv-token"}))
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"decimalSeparator": ",", "useTimeFilter": true})))
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer csv-token" {
		t.Fatalf("auth %q", auth)
	}
	f := frames[0]
	if f.Len() != 2 {
		t.Fatalf("time filter kept %d rows", f.Len())
	}
	for name, want := range map[string]model.FieldType{"Time": model.FieldTime, "Host": model.FieldString, "Load": model.FieldNumber, "Up": model.FieldBoolean} {
		if fd := sourcetest.Field(t, f, name); fd.Type != want {
			t.Errorf("%s is %s, want %s", name, fd.Type, want)
		}
	}
	if v := sourcetest.Field(t, f, "Load").Values[1]; v != 1.25 {
		t.Fatalf("load %v", v)
	}
	series, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"decimalSeparator": ",", "format": "time_series"})))
	if err != nil || len(series) == 0 {
		t.Fatalf("series %v %v", series, err)
	}
	if gets.Load() != 1 {
		t.Fatalf("the file was fetched %d times; the cache should hold it", gets.Load())
	}
	cols, err := src.Metadata(ctx, sources.MetaRequest{What: "columns"})
	if err != nil || strings.Join(cols, ",") != "Time,Host,Load,Up" {
		t.Fatalf("columns %v %v", cols, err)
	}
	sourcetest.RefusesPrivate(t, sourcetest.Config("csv", "", nil, nil), func(ctx context.Context, s sources.Source) error { return s.Health(ctx) })
}

func TestParseCSVOptions(t *testing.T) {
	no := false
	f, err := ParseCSV("A", []byte("# generated\na,b,c\n1,x,2026-10-01T11:00:00Z\n"), CSVTarget{SkipRows: 1, Header: &no,
		Schema: []SchemaField{{Name: "Field 1", Type: "string"}, {Name: "Field 3", Type: "time"}}, IgnoreUnknown: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Fields) != 2 || f.Fields[0].Name != "Field 1" || f.Fields[0].Values[1] != "1" || f.Fields[1].Type != model.FieldTime {
		t.Fatalf("%+v", f.Fields)
	}
	if _, err := ParseCSV("A", []byte("a"), CSVTarget{Delimiter: ";;"}); err == nil {
		t.Fatal("a two-character delimiter was accepted")
	}
	tab, _ := ParseCSV("A", []byte("a\tb\n1\t2\n"), CSVTarget{Delimiter: `\t`})
	if len(tab.Fields) != 2 {
		t.Fatalf("tab %+v", tab.Fields)
	}
}

func TestShareLocation(t *testing.T) {
	cfg := sourcetest.Config("csv", "", map[string]any{"location": "share", "share": "reports", "path": "/q4/sales.csv"}, nil)
	var gotShare, gotPath string
	src, err := sources.Open(cfg, sources.Deps{Files: func(_ context.Context, share, path string, max int64) ([]byte, error) {
		gotShare, gotPath = share, path
		if max != MaxBytes {
			t.Errorf("max %d", max)
		}
		return []byte("a,b\n1,2\n"), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := src.Health(context.Background()); err != nil || gotShare != "reports" || gotPath != "/q4/sales.csv" {
		t.Fatalf("%v %s %s", err, gotShare, gotPath)
	}
	// Without File Sharing, or when the grant refuses, the source says so.
	src2, _ := sources.Open(cfg, sources.Deps{})
	if err := src2.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "File Sharing") {
		t.Fatalf("health %v", err)
	}
	src3, _ := sources.Open(cfg, sources.Deps{Files: func(context.Context, string, string, int64) ([]byte, error) {
		return nil, errors.New("Share not found")
	}})
	if err := src3.Health(context.Background()); err == nil {
		t.Fatal("a refused read passed")
	}
	for _, s := range []map[string]any{{"location": "share"}, {"location": "disk", "path": "/etc/passwd"}} {
		if _, err := sources.Open(sourcetest.Config("csv", "", s, nil), sources.Deps{}); err == nil {
			t.Errorf("%v: want an error", s)
		}
	}
}

// makeDB builds a small SQLite database file and returns its bytes.
func makeDB(t *testing.T) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "m.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE metrics(ts DATETIME, host TEXT, value REAL)`,
		`INSERT INTO metrics VALUES('2026-10-01 11:00:30','web-1',1.5),('2026-10-01 11:01:10','web-1',2.5),('2026-10-01 11:00:40','web-2',4)`,
		`CREATE VIEW hosts AS SELECT DISTINCT host FROM metrics`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSQLite(t *testing.T) {
	data := makeDB(t)
	cfg := sourcetest.Config("sqlite", "", map[string]any{"location": "share", "share": "data", "path": "/m.db"}, nil)
	src, err := sources.Open(cfg, sources.Deps{Files: func(context.Context, string, string, int64) ([]byte, error) { return data, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer src.(*SQLite).Close()
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"format": "time_series",
		"rawSql": "SELECT $__timeGroupAlias(ts, 1m), host AS metric, avg(value) AS value FROM metrics WHERE $__timeFilter(ts) GROUP BY 1, 2 ORDER BY 1"})))
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 {
		t.Fatalf("frames %+v", frames)
	}
	// An imported plugin target: rawQueryText and queryType.
	frames, err = src.Query(ctx, sourcetest.Request(sourcetest.Query("B", map[string]any{"queryType": "table", "rawQueryText": "SELECT host, count(*) AS n FROM metrics GROUP BY host"})))
	if err != nil || len(frames) != 1 || frames[0].Len() != 2 {
		t.Fatalf("plugin target %+v %v", frames, err)
	}
	tables, err := src.Metadata(ctx, sources.MetaRequest{What: "tables"})
	if err != nil || strings.Join(tables, ",") != "hosts,metrics" {
		t.Fatalf("tables %v %v", tables, err)
	}
	cols, err := src.Metadata(ctx, sources.MetaRequest{What: "columns", Params: map[string]string{"table": "metrics"}})
	if err != nil || strings.Join(cols, ",") != "ts,host,value" {
		t.Fatalf("columns %v %v", cols, err)
	}
	dir := t.TempDir()
	for _, q := range []string{
		"ATTACH DATABASE '" + filepath.ToSlash(filepath.Join(dir, "x.db")) + "' AS x",
		"DELETE FROM metrics",
		"PRAGMA writable_schema=1",
		"SELECT * FROM pragma_database_list",
		"SELECT 1; DROP TABLE metrics",
	} {
		_, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"format": "table", "rawSql": q})))
		if err == nil {
			t.Errorf("%q ran", q)
		} else if strings.Contains(err.Error(), os.TempDir()) {
			t.Errorf("%q: the error shows the temporary path: %v", q, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "x.db")); err == nil {
		t.Fatal("ATTACH created a file")
	}
	bad, _ := sources.Open(cfg, sources.Deps{Files: func(context.Context, string, string, int64) ([]byte, error) { return []byte("not a db"), nil }})
	if err := bad.Health(ctx); err == nil || !strings.Contains(err.Error(), "not a SQLite database") {
		t.Fatalf("health %v", err)
	}
}

func TestSQLiteFromURLAndGuard(t *testing.T) {
	data := makeDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer srv.Close()
	src := sourcetest.Open(t, sourcetest.Config("sqlite", srv.URL+"/m.db", nil, nil))
	defer src.(*SQLite).Close()
	start := time.Now()
	if err := src.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Logf("read and opened in %v", time.Since(start))
	sourcetest.RefusesPrivate(t, sourcetest.Config("sqlite", "", nil, nil), func(ctx context.Context, s sources.Source) error { return s.Health(ctx) })
}
