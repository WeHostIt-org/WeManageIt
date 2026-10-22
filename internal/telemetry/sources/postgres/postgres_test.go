package postgres

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

// testConfig reads TEST_DATABASE_URL into a source configuration.
func testConfig(t *testing.T) (sources.Config, string) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	settings := map[string]any{
		"host":     u.Hostname(),
		"port":     u.Port(),
		"database": strings.TrimPrefix(u.Path, "/"),
		"user":     u.User.Username(),
		"sslmode":  "disable",
	}
	cfg := sourcetest.Config("postgres", "", settings, map[string]string{"password": pw})
	return cfg, raw
}

// scratch creates a table directly (not through the source).
func scratch(t *testing.T, raw string) string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	name := fmt.Sprintf("obs_sql_test_%d", time.Now().UnixNano())
	from, _ := sourcetest.Range()
	stmts := []string{
		fmt.Sprintf(`CREATE TABLE %s (ts timestamptz, host text, cpu double precision, n int, note text)`, name),
		fmt.Sprintf(`INSERT INTO %s VALUES
			($1, 'a', 1.5, 1, 'x;y'), ($2, 'a', 2.5, 2, NULL), ($1, 'b', 10, 3, NULL), ($3, 'b', 30, 4, NULL), ($4, 'a', 99, 5, 'outside')`, name),
	}
	if _, err := conn.Exec(ctx, stmts[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, stmts[1], from.Add(1*time.Minute), from.Add(6*time.Minute), from.Add(21*time.Minute), from.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), raw)
		if err == nil {
			c.Exec(context.Background(), "DROP TABLE IF EXISTS "+name) //nolint:errcheck
			c.Close(context.Background())
		}
	})
	return name
}

func query(t *testing.T, s sources.Source, target map[string]any) ([]model.Frame, error) {
	t.Helper()
	return s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", target)))
}

func TestPostgres(t *testing.T) {
	cfg, raw := testConfig(t)
	table := scratch(t, raw)
	src := sourcetest.Open(t, cfg)
	defer src.(*Source).Close()
	ctx := context.Background()

	if err := src.Health(ctx); err != nil {
		t.Fatalf("health: %v", err)
	}

	t.Run("time series with metric", func(t *testing.T) {
		frames, err := query(t, src, map[string]any{"rawSql": fmt.Sprintf(
			`SELECT $__timeGroupAlias(ts, '5m'), host AS metric, avg(cpu) AS cpu FROM %s WHERE $__timeFilter(ts) GROUP BY 1, 2 ORDER BY 1`, table)})
		if err != nil {
			t.Fatal(err)
		}
		if len(frames) != 2 || frames[0].Name != "a" || frames[1].Name != "b" {
			t.Fatalf("frames: %+v", frames)
		}
		a := frames[0]
		from, _ := sourcetest.Range()
		if a.Len() != 2 || a.Fields[0].Values[0] != from.UnixMilli() || a.Fields[1].Values[0] != 1.5 || a.Fields[0].Values[1] != from.Add(5*time.Minute).UnixMilli() {
			t.Fatalf("series a: %+v", a.Fields)
		}
		if !strings.Contains(a.Meta.ExecutedQuery, "floor(extract(epoch from ts)/300)*300") || strings.Contains(a.Meta.ExecutedQuery, "$__") {
			t.Fatalf("executed query: %s", a.Meta.ExecutedQuery)
		}
	})

	t.Run("time series with fill", func(t *testing.T) {
		frames, err := query(t, src, map[string]any{"rawSql": fmt.Sprintf(
			`SELECT $__timeGroupAlias(ts, 5m, 0), sum(n) AS n FROM %s WHERE $__timeFilter(ts) GROUP BY 1 ORDER BY 1`, table)})
		if err != nil {
			t.Fatal(err)
		}
		if len(frames) != 1 {
			t.Fatalf("frames: %d", len(frames))
		}
		vs := frames[0].Fields[1].Values
		// 13 buckets from 11:00 to 12:00; 11:00 has 1+3, 11:05 has 2, 11:20 has 4.
		if len(vs) != 13 || vs[0] != 4.0 || vs[1] != 2.0 || vs[2] != 0.0 || vs[4] != 4.0 {
			t.Fatalf("filled values: %v", vs)
		}
	})

	t.Run("table", func(t *testing.T) {
		frames, err := query(t, src, map[string]any{"format": "table", "rawSql": fmt.Sprintf(
			`SELECT ts, host, cpu, n, note, ts IS NOT NULL AS ok, 'x;y' AS semi FROM %s WHERE note = 'x;y';`, table)})
		if err != nil {
			t.Fatal(err)
		}
		f := frames[0]
		if f.Meta.Type != "table" || f.Len() != 1 {
			t.Fatalf("frame %+v", f)
		}
		types := map[string]model.FieldType{"ts": model.FieldTime, "host": model.FieldString, "cpu": model.FieldNumber, "n": model.FieldNumber, "ok": model.FieldBoolean}
		for name, want := range types {
			if fd := sourcetest.Field(t, f, name); fd.Type != want {
				t.Errorf("%s: type %s, want %s", name, fd.Type, want)
			}
		}
		if v := sourcetest.Field(t, f, "n").Values[0]; v != 1.0 {
			t.Errorf("n = %#v", v)
		}
		if v := sourcetest.Field(t, f, "ts").Values[0]; v != time.Date(2026, 10, 1, 11, 1, 0, 0, time.UTC).UnixMilli() {
			t.Errorf("ts = %#v", v)
		}
	})

	t.Run("read only", func(t *testing.T) {
		for _, sql := range []string{
			fmt.Sprintf("INSERT INTO %s (host) VALUES ('evil')", table),
			"CREATE TABLE obs_sql_evil (x int)",
			fmt.Sprintf("SELECT 1; DROP TABLE %s", table),
			fmt.Sprintf("WITH d AS (DELETE FROM %s RETURNING 1) SELECT * FROM d", table),
		} {
			if _, err := query(t, src, map[string]any{"format": "table", "rawSql": sql}); err == nil {
				t.Errorf("%s: want a refusal", sql)
			}
		}
		frames, err := query(t, src, map[string]any{"format": "table", "rawSql": fmt.Sprintf("SELECT count(*) AS c FROM %s; ", table)})
		if err != nil {
			t.Fatal(err)
		}
		if v := frames[0].Fields[0].Values[0]; v != 5.0 {
			t.Fatalf("rows changed: count %v", v)
		}
	})

	t.Run("row limit", func(t *testing.T) {
		frames, err := query(t, src, map[string]any{"format": "table", "rawSql": "SELECT g FROM generate_series(1, 200000) g"})
		if err != nil {
			t.Fatal(err)
		}
		f := frames[0]
		if f.Len() != sqlsource.MaxRows || len(f.Meta.Notices) != 1 || f.Meta.Notices[0].Severity != "warning" {
			t.Fatalf("rows %d notices %+v", f.Len(), f.Meta.Notices)
		}
		// The pool still works after the cut.
		if err := src.Health(ctx); err != nil {
			t.Fatalf("health after cut: %v", err)
		}
	})

	t.Run("metadata", func(t *testing.T) {
		tables, err := src.Metadata(ctx, sources.MetaRequest{What: "tables", Search: table})
		if err != nil || len(tables) != 1 || tables[0] != table {
			t.Fatalf("tables %v %v", tables, err)
		}
		cols, err := src.Metadata(ctx, sources.MetaRequest{What: "columns", Params: map[string]string{"table": table}})
		if err != nil || strings.Join(cols, ",") != "ts,host,cpu,n,note" {
			t.Fatalf("columns %v %v", cols, err)
		}
		cols, err = src.Metadata(ctx, sources.MetaRequest{What: "columns", Params: map[string]string{"table": "x' OR '1'='1"}})
		if err != nil || len(cols) != 0 {
			t.Fatalf("injected columns %v %v", cols, err)
		}
		schemas, err := src.Metadata(ctx, sources.MetaRequest{What: "schemas"})
		if err != nil || len(schemas) == 0 {
			t.Fatalf("schemas %v %v", schemas, err)
		}
		for _, s := range schemas {
			if s == "pg_catalog" || s == "information_schema" {
				t.Fatalf("system schema listed: %v", schemas)
			}
		}
	})

	t.Run("write capable", func(t *testing.T) {
		can, err := WriteCapable(ctx, cfg)
		if err != nil || !can {
			t.Fatalf("superuser: %v %v", can, err)
		}
	})
}

func TestPostgresErrorsHidePassword(t *testing.T) {
	cfg, _ := testConfig(t)
	cfg.Secrets = map[string]string{"password": "s3cret-pass"}
	cfg.Settings["user"] = "no_such_user_s3cret-pass"
	src := sourcetest.Open(t, cfg)
	defer src.(*Source).Close()
	err := src.Health(context.Background())
	if err == nil {
		t.Skip("the test server accepts any user")
	}
	if strings.Contains(err.Error(), "s3cret-pass") {
		t.Fatalf("password in error: %v", err)
	}
}

func TestPostgresRefusesPrivate(t *testing.T) {
	cfg := sourcetest.Config("postgres", "", map[string]any{"host": "127.0.0.1", "port": 5432, "sslmode": "disable", "user": "postgres"}, nil)
	cfg.AllowPrivate = false
	src, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	defer src.(*Source).Close()
	err = src.Health(context.Background())
	if err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("want a private network refusal, got %v", err)
	}
	if _, err := WriteCapable(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("write check: want a private network refusal, got %v", err)
	}
}

func TestConfigValidation(t *testing.T) {
	for _, settings := range []map[string]any{{}, {"host": "a,b"}, {"host": "db", "sslmode": "allow"}} {
		if _, err := New(sourcetest.Config("postgres", "", settings, nil)); err == nil {
			t.Errorf("%v: want an error", settings)
		}
	}
	k, ok := sources.Lookup("postgres")
	if !ok || k.URLRequired || k.QueryLanguage != "sql" || len(k.SecretFields) != 1 {
		t.Fatalf("kind %+v", k)
	}
}
