package prometheus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const matrixResponse = `{"status":"success","data":{"resultType":"matrix","result":[
 {"metric":{"__name__":"up","instance":"web-1:9100","job":"node"},"values":[[1759316400,"1"],[1759316460,"0"]]},
 {"metric":{"__name__":"up","instance":"web-2:9100","job":"node"},"values":[[1759316400,"1"],[1759316460,"NaN"]]}
]},"warnings":["result truncated"]}`

func TestRangeQueryAdHocAndAuth(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prom/api/v1/query_range" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if u, p, ok := r.BasicAuth(); !ok || u != "grafana" || p != "s3cret" {
			t.Errorf("basic auth missing")
		}
		if r.Header.Get("X-Org") != "acme" {
			t.Errorf("custom header missing")
		}
		_ = r.ParseForm()
		got = r.PostForm
		_, _ = w.Write([]byte(matrixResponse))
	}))
	defer srv.Close()
	cfg := sourcetest.Config("prometheus", srv.URL+"/prom", map[string]any{"basicAuthUser": "grafana", "httpHeaderName1": "X-Org"},
		map[string]string{"basicAuthPassword": "s3cret", "httpHeaderValue1": "acme"})
	s := sourcetest.Open(t, cfg)
	req := sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": `sum by (instance) (rate(http_requests_total{job="api"}[$__rate_interval])) / on(instance) up`, "legendFormat": "{{instance}}"}))
	req.AdHoc = []sources.AdHocFilter{{Key: "env", Operator: "=", Value: "prod"}}
	frames, err := s.Query(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	q := got.Get("query")
	if strings.Count(q, `env="prod"`) != 2 || strings.Contains(q, "$__") {
		t.Fatalf("ad hoc filter not on every selector or macro left: %s", q)
	}
	if got.Get("step") != "36" || got.Get("start") == "" || got.Get("end") == "" {
		t.Fatalf("bad params %v", got)
	}
	if len(frames) != 2 {
		t.Fatalf("want 2 frames, got %d", len(frames))
	}
	f := frames[0]
	if f.Meta.Type != "timeseries-multi" || f.RefID != "A" || f.Fields[0].Values[0] != int64(1759316400000) {
		t.Fatalf("bad frame %+v", f)
	}
	if f.Fields[1].Config["displayNameFromDS"] != "web-1:9100" || f.Fields[1].Labels["job"] != "node" {
		t.Fatalf("bad legend %+v", f.Fields[1])
	}
	if frames[1].Fields[1].Values[1] != nil {
		t.Fatal("NaN should be null")
	}
	if len(f.Meta.Notices) != 1 || f.Meta.ExecutedQuery != q {
		t.Fatalf("meta %+v", f.Meta)
	}
}

func TestRewriteUnparsable(t *testing.T) {
	out, parsed, skipped, err := Rewrite(`rollup_rate(foo) WITH (x = 1)`, []sources.AdHocFilter{{Key: "a", Operator: "=", Value: "b"}})
	if err != nil || parsed || out != `rollup_rate(foo) WITH (x = 1)` || len(skipped) != 1 {
		t.Fatalf("%q %v %v %v", out, parsed, skipped, err)
	}
	out, parsed, _, _ = Rewrite(`up{job="x"}`, nil)
	if !parsed || out != `up{job="x"}` {
		t.Fatal(out)
	}
}

func TestInstantTableBearer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok123" {
			t.Errorf("bearer missing")
		}
		if r.URL.Path != "/api/v1/query" || r.URL.Query().Get("query") != "up" {
			t.Errorf("unexpected %s %s", r.URL.Path, r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"up","job":"a"},"value":[1759320000.5,"1"]},{"metric":{"__name__":"up","job":"b","zone":"z1"},"value":[1759320000.5,"0"]}]}}`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("prometheus", srv.URL, map[string]any{"httpMethod": "GET"}, map[string]string{"token": "tok123"}))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("B", map[string]any{"expr": "up", "instant": true, "format": "table"})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if f.Meta.Type != "table" || strings.Join(sourcetest.Names(f), ",") != "Time,__name__,job,zone,Value" || f.Len() != 2 {
		t.Fatalf("bad table %v %d", sourcetest.Names(f), f.Len())
	}
	if f.Fields[0].Values[0] != int64(1759320000500) || f.Fields[4].Values[1] != 0.0 {
		t.Fatalf("bad values %+v", f.Fields)
	}
}

func TestHeatmap(t *testing.T) {
	series := []model.Series{
		{Labels: model.FromMap(map[string]string{"le": "+Inf"}), Samples: []model.Sample{{T: 1, V: 10}}},
		{Labels: model.FromMap(map[string]string{"le": "0.1"}), Samples: []model.Sample{{T: 1, V: 4}}},
		{Labels: model.FromMap(map[string]string{"le": "1"}), Samples: []model.Sample{{T: 1, V: 7}}},
	}
	f := HeatmapFrame("A", series)
	if strings.Join(sourcetest.Names(f), ",") != "Time,0.1,1,+Inf" {
		t.Fatal(sourcetest.Names(f))
	}
	if f.Fields[1].Values[0] != 4.0 || f.Fields[2].Values[0] != 3.0 || f.Fields[3].Values[0] != 3.0 {
		t.Fatalf("%+v", f.Fields)
	}
}

func TestErrorAndMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/query_range":
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"parse error: unexpected end of input"}`))
		case "/api/v1/label/job/values":
			if r.URL.Query().Get("match[]") != `up` {
				t.Errorf("match missing")
			}
			_, _ = w.Write([]byte(`{"status":"success","data":["node","api","db"]}`))
		case "/api/v1/series":
			_, _ = w.Write([]byte(`{"status":"success","data":[{"__name__":"up","job":"api"}]}`))
		case "/api/v1/metadata":
			_, _ = w.Write([]byte(`{"status":"success","data":{"up":[{"type":"gauge","help":"Target is up","unit":""}]}}`))
		case "/api/v1/status/buildinfo":
			w.WriteHeader(404)
		case "/-/ready":
			_, _ = w.Write([]byte("Prometheus Server is Ready."))
		}
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("prometheus", srv.URL, nil, nil))
	_, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": "sum("})))
	if err == nil || !strings.Contains(err.Error(), "unexpected end of input") {
		t.Fatalf("error not surfaced: %v", err)
	}
	vals, err := s.Metadata(context.Background(), sources.MetaRequest{What: "values", Label: "job", Match: "up"})
	if err != nil || strings.Join(vals, ",") != "api,db,node" {
		t.Fatal(vals, err)
	}
	ser, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "series", Match: "up"})
	if len(ser) != 1 || ser[0] != `up{job="api"}` {
		t.Fatal(ser)
	}
	md, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "metadata"})
	if len(md) != 1 || md[0] != "up\tgauge\tTarget is up" {
		t.Fatal(md)
	}
	if err := s.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSecretsNotInErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":"bad token tok-very-secret"}`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("prometheus", srv.URL, nil, map[string]string{"token": "tok-very-secret"}))
	err := s.Health(context.Background())
	if err == nil || strings.Contains(err.Error(), "tok-very-secret") {
		t.Fatalf("secret leaked or no error: %v", err)
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("prometheus", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		_, err := s.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": "up"})))
		return err
	})
}
