package clickhouse

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

type seen struct {
	mu     sync.Mutex
	query  string
	params map[string]string
	user   string
	key    string
}

func fake(t *testing.T, s *seen, answer func(q string) (int, string)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.query = string(b)
		s.params = map[string]string{}
		for k := range r.URL.Query() {
			s.params[k] = r.URL.Query().Get(k)
		}
		s.user, s.key = r.Header.Get("X-ClickHouse-User"), r.Header.Get("X-ClickHouse-Key")
		s.mu.Unlock()
		code, body := answer(string(b))
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestQueryTimeSeriesAndTable(t *testing.T) {
	var s seen
	srv := fake(t, &s, func(q string) (int, string) {
		if strings.Contains(q, "system.tables") {
			return 200, `{"meta":[{"name":"name","type":"String"}],"data":[["events"],["logs"]]}`
		}
		return 200, `{"meta":[{"name":"time","type":"DateTime('UTC')"},{"name":"host","type":"LowCardinality(String)"},{"name":"v","type":"Nullable(Float64)"}],
			"data":[["2026-10-01T11:05:00Z","a",1.5],["2026-10-01T11:10:00Z","a",null],["2026-10-01T11:05:00Z","b",7]],"rows":3}`
	})
	cfg := sourcetest.Config("clickhouse", srv.URL, map[string]any{"user": "reader", "database": "metrics"}, map[string]string{"password": "ch-secret"})
	src := sourcetest.Open(t, cfg)
	frames, err := src.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"rawSql": "SELECT $__timeInterval(ts) AS time, host AS metric, avg(v) AS v FROM events WHERE $__timeFilter(ts) GROUP BY 1, 2 ORDER BY 1", "format": 0})))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.query, "toStartOfInterval(toDateTime(ts), INTERVAL 36 second)") || !strings.Contains(s.query, "ts >= toDateTime(1790852400)") {
		t.Fatalf("query sent %s", s.query)
	}
	if s.params["readonly"] != "2" || s.params["max_execution_time"] != "30" || s.params["database"] != "metrics" || s.params["default_format"] != "JSONCompact" {
		t.Fatalf("params %v", s.params)
	}
	if s.user != "reader" || s.key != "ch-secret" {
		t.Fatalf("auth %q %q", s.user, s.key)
	}
	// "host AS metric" is not named metric in the result (the fake answers
	// host), so each value column is a series.
	if len(frames) != 1 || frames[0].Fields[0].Type != model.FieldTime || frames[0].Fields[0].Values[0] != int64(1790852700000) {
		t.Fatalf("frames %+v", frames)
	}

	frames, err = src.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"rawSql": "SELECT * FROM events", "format": 1})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if f.Meta.Type != "table" || f.Len() != 3 || sourcetest.Field(t, f, "host").Type != model.FieldString || sourcetest.Field(t, f, "v").Values[1] != nil {
		t.Fatalf("table %+v", f)
	}

	tables, err := src.Metadata(context.Background(), sources.MetaRequest{What: "tables"})
	if err != nil || strings.Join(tables, ",") != "events,logs" {
		t.Fatalf("tables %v %v", tables, err)
	}
	if _, err := src.Metadata(context.Background(), sources.MetaRequest{What: "columns", Params: map[string]string{"table": "db.t' OR 1"}}); err != nil {
		t.Fatal(err)
	}
	if s.params["param_t"] != "t' OR 1" || strings.Contains(s.query, "OR 1") {
		t.Fatalf("columns are not parameterised: %s %v", s.query, s.params)
	}
}

func TestRefusals(t *testing.T) {
	var s seen
	srv := fake(t, &s, func(string) (int, string) {
		return 500, "Code: 164. DB::Exception: ch-secret: Cannot execute query in readonly mode. (READONLY) (version 24.8.1.1)\nstack"
	})
	cfg := sourcetest.Config("clickhouse", srv.URL, nil, map[string]string{"password": "ch-secret"})
	src := sourcetest.Open(t, cfg)
	_, err := src.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"rawSql": "INSERT INTO t VALUES (1)", "format": "table"})))
	if err == nil || !strings.Contains(err.Error(), "readonly mode") || strings.Contains(err.Error(), "ch-secret") {
		t.Fatalf("error %v", err)
	}
	s.query = ""
	if _, err := src.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"rawSql": "SELECT 1; DROP TABLE t", "format": "table"}))); err == nil {
		t.Fatal("two statements ran")
	}
	if s.query != "" {
		t.Fatalf("a refused query was sent: %s", s.query)
	}
	sourcetest.RefusesPrivate(t, sourcetest.Config("clickhouse", "", nil, map[string]string{"password": "x"}), func(ctx context.Context, s sources.Source) error {
		return s.Health(ctx)
	})
}

func TestReadOnlyUserSendsNoSettings(t *testing.T) {
	var s seen
	srv := fake(t, &s, func(string) (int, string) { return 200, `{"meta":[{"name":"1","type":"UInt8"}],"data":[[1]]}` })
	src := sourcetest.Open(t, sourcetest.Config("clickhouse", srv.URL, map[string]any{"serverReadOnly": true}, nil))
	if err := src.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.params["readonly"]; ok || s.user != "default" {
		t.Fatalf("params %v user %q", s.params, s.user)
	}
}

func TestFieldType(t *testing.T) {
	for typ, want := range map[string]model.FieldType{"DateTime64(3, 'UTC')": model.FieldTime, "Nullable(Date32)": model.FieldTime, "UInt64": model.FieldNumber,
		"Decimal(10, 2)": model.FieldNumber, "LowCardinality(Nullable(String))": model.FieldString, "Bool": model.FieldBoolean, "Array(String)": model.FieldOther} {
		if got := FieldType(typ); got != want {
			t.Errorf("%s: %s", typ, got)
		}
	}
}
