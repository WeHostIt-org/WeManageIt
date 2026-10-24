package victoriametrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

func TestMetricsQLPassthrough(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" {
			t.Errorf("path %s", r.URL.Path)
		}
		_ = r.ParseForm()
		got = r.PostForm
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"job":"vm"},"values":[[1759316400,"3.5"]]}]}}`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("victoriametrics", srv.URL, map[string]any{"extraLabel": "tenant=team-a"}, nil))
	expr := `WITH (f = foo{job="vm"}) rollup_rate(f)`
	req := sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": expr}))
	req.AdHoc = []sources.AdHocFilter{{Key: "env", Operator: "=", Value: "prod"}}
	frames, err := s.Query(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("query") != expr || got.Get("extra_label") != "tenant=team-a" || got.Get("extra_filters[]") != `{env="prod"}` {
		t.Fatalf("bad params %v", got)
	}
	if len(frames) != 1 || frames[0].Fields[1].Values[0] != 3.5 {
		t.Fatalf("bad frames %+v", frames)
	}
}

func TestPromQLInjected(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.PostForm
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("victoriametrics", srv.URL, nil, nil))
	req := sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": `rate(foo[5m])`}))
	req.AdHoc = []sources.AdHocFilter{{Key: "env", Operator: "!=", Value: "dev"}}
	if _, err := s.Query(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got.Get("query") != `rate(foo{env!="dev"}[5m])` || got.Get("extra_filters[]") != "" {
		t.Fatalf("bad params %v", got)
	}
}

func TestBadExtraLabel(t *testing.T) {
	if _, err := sources.Open(sourcetest.Config("victoriametrics", "http://vm:8428", map[string]any{"extraLabel": "nope"}, nil), sources.Deps{}); err == nil {
		t.Fatal("want error")
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("victoriametrics", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		return s.Health(ctx)
	})
}
