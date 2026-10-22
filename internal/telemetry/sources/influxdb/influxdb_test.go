package influxdb

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const influxQLResponse = `{"results":[{"statement_id":0,"series":[
 {"name":"cpu","tags":{"host":"web-1"},"columns":["time","mean","max"],"values":[[1790852400000,12.5,40],[1790852436000,null,41]]},
 {"name":"cpu","tags":{"host":"web-2"},"columns":["time","mean","max"],"values":[[1790852400000,7,9]]}
]}]}`

func TestInfluxQLTimeSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/query" || q.Get("db") != "telegraf" || q.Get("epoch") != "ms" {
			t.Errorf("bad request %s %s", r.Method, r.URL)
		}
		if u, p, ok := r.BasicAuth(); !ok || u != "reader" || p != "pw" {
			t.Errorf("auth")
		}
		want := `SELECT mean("usage"), max("usage") FROM "cpu" WHERE time >= 1790852400000ms and time <= 1790856000000ms GROUP BY time(36s), "host"`
		if q.Get("q") != want {
			t.Errorf("query %s", q.Get("q"))
		}
		_, _ = w.Write([]byte(influxQLResponse))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("influxdb", srv.URL, map[string]any{"database": "telegraf", "user": "reader"}, map[string]string{"password": "pw"}))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"query": `SELECT mean("usage"), max("usage") FROM "cpu" WHERE $timeFilter GROUP BY time($__interval), "host"`, "alias": "$tag_host $col"})))
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 4 {
		t.Fatalf("want 4 frames, got %d", len(frames))
	}
	f := frames[0]
	if f.Fields[0].Values[1] != int64(1790852436000) || f.Fields[1].Values[0] != 12.5 || f.Fields[1].Values[1] != nil {
		t.Fatalf("bad values %+v", f.Fields)
	}
	if f.Fields[1].Config["displayNameFromDS"] != "web-1 mean" || f.Fields[1].Labels["host"] != "web-1" {
		t.Fatalf("bad name %+v", f.Fields[1])
	}
}

func TestInfluxQLTableAndReadOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token tok" {
			t.Errorf("token auth")
		}
		_, _ = w.Write([]byte(influxQLResponse))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("influxdb", srv.URL, map[string]any{"version": "2", "database": "b"}, map[string]string{"token": "tok"}))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"query": `SELECT * FROM cpu`, "resultFormat": "table"})))
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || strings.Join(sourcetest.Names(frames[0]), ",") != "time,mean,max,host" || frames[0].Fields[3].Values[0] != "web-1" {
		t.Fatalf("bad table %+v", frames)
	}
	for _, q := range []string{`SELECT * INTO "copy" FROM cpu`, `DROP MEASUREMENT cpu`, `SELECT 1; DELETE FROM cpu`} {
		if _, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"query": q}))); err == nil {
			t.Errorf("%s allowed", q)
		}
	}
	if _, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"query": `SELECT "into" FROM cpu WHERE x = 'into'`}))); err != nil {
		t.Errorf("quoted into refused: %v", err)
	}
}

func TestSQLv3(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v3/query_sql" || r.Header.Get("Authorization") != "Bearer tok3" {
			t.Errorf("bad request %s %s %s", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		b, _ := io.ReadAll(r.Body)
		var body map[string]string
		_ = json.Unmarshal(b, &body)
		if body["db"] != "metrics" || strings.Contains(body["q"], "date_bin") && (!strings.Contains(body["q"], "time >= '2026-10-01T11:00:00Z'") || !strings.Contains(body["q"], "INTERVAL '36 seconds'")) {
			t.Errorf("bad body %s", b)
		}
		_, _ = w.Write([]byte(`[{"time":"2026-10-01T11:00:00","host":"a","usage":1.5},{"time":"2026-10-01T11:00:36","host":"a","usage":2},{"time":"2026-10-01T11:00:00","host":"b","usage":3}]`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("influxdb", srv.URL, map[string]any{"version": "3", "database": "metrics"}, map[string]string{"token": "tok3"}))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"query": `SELECT date_bin(INTERVAL '$__interval', time) AS time, host, avg(usage) AS usage FROM cpu WHERE $__timeFilter GROUP BY 1, 2`})))
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Fields[1].Labels["host"] != "a" || frames[0].Len() != 2 {
		t.Fatalf("bad frames %+v", frames)
	}
	from, _ := sourcetest.Range()
	if frames[0].Fields[0].Values[0] != from.UnixMilli() || frames[0].Fields[1].Values[1] != 2.0 {
		t.Fatalf("bad values %+v", frames[0].Fields)
	}
	frames, _ = s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"query": `SELECT * FROM cpu`, "format": "table"})))
	if strings.Join(sourcetest.Names(frames[0]), ",") != "time,host,usage" {
		t.Fatal(sourcetest.Names(frames[0]))
	}
}

func TestMacros(t *testing.T) {
	from, to := sourcetest.Range()
	if got := Macros("GROUP BY time($__interval)", false, from, to, 90*time.Second); got != "GROUP BY time(90s)" {
		t.Fatal(got)
	}
	if got := Interval(2 * time.Minute); got != "2m" {
		t.Fatal(got)
	}
}

func TestMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("q"); q != `SHOW TAG VALUES FROM "cpu" WITH KEY = "host"` {
			t.Errorf("query %s", q)
		}
		_, _ = w.Write([]byte(`{"results":[{"statement_id":0,"series":[{"name":"cpu","columns":["key","value"],"values":[["host","web-2"],["host","web-1"]]}]}]}`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("influxdb", srv.URL, map[string]any{"database": "telegraf"}, nil))
	vals, err := s.Metadata(context.Background(), sources.MetaRequest{What: "tagValues", Label: "host", Params: map[string]string{"measurement": "cpu"}})
	if err != nil || strings.Join(vals, ",") != "web-1,web-2" {
		t.Fatal(vals, err)
	}
}

func TestErrorInResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"statement_id":0,"error":"database not found: nope"}]}`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("influxdb", srv.URL, map[string]any{"database": "nope"}, nil))
	if err := s.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "database not found") {
		t.Fatal(err)
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("influxdb", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		return s.Health(ctx)
	})
}
