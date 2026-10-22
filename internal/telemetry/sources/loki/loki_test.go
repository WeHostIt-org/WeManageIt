package loki

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const streamsResponse = `{"status":"success","data":{"resultType":"streams","result":[
 {"stream":{"app":"api","level":"error","env":"prod"},"values":[["1759320000000000000","GET /users 500"],["1759319999000000000","db timeout",{"trace_id":"abc123"}]]},
 {"stream":{"app":"web","env":"prod"},"values":[["1759320001000000000","started"]]}
],"stats":{}}}`

func TestLogQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/loki/api/v1/query_range" || r.Header.Get("X-Scope-OrgID") != "tenant-1" {
			t.Errorf("bad request %s %v", r.URL.Path, r.Header)
		}
		if q.Get("query") != `{app=~"api|web", env="prod"} |= "error" | json | line_format "{{.msg}}"` {
			t.Errorf("bad query %s", q.Get("query"))
		}
		if q.Get("limit") != "200" || q.Get("direction") != "backward" || q.Get("start") != "1790852400000000000" {
			t.Errorf("bad params %v", q)
		}
		_, _ = w.Write([]byte(streamsResponse))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("loki", srv.URL, map[string]any{"orgID": "tenant-1"}, nil))
	req := sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": `{app=~"api|web"} |= "error" | json | line_format "{{.msg}}"`, "maxLines": 200}))
	req.AdHoc = []sources.AdHocFilter{{Key: "env", Operator: "=", Value: "prod"}}
	frames, err := s.Query(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 || frames[0].Meta.Type != "logs" || frames[0].Len() != 3 {
		t.Fatalf("bad frames %+v", frames)
	}
	f := frames[0]
	body := sourcetest.Field(t, f, "body")
	if body.Values[0] != "started" || body.Values[2] != "db timeout" {
		t.Fatalf("not newest first: %v", body.Values)
	}
	if sourcetest.Field(t, f, "severity").Values[1] != "error" || sourcetest.Field(t, f, "traceId").Values[2] != "abc123" {
		t.Fatalf("bad severity or trace id %+v", f.Fields)
	}
	if sourcetest.Field(t, f, "timestamp").Values[0] != int64(1759320001000) {
		t.Fatal("bad timestamp")
	}
}

func TestMetricQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("query"); q != `sum by (app) (rate({app="api"}[36s]))` {
			t.Errorf("bad query %s", q)
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"app":"api"},"values":[[1759316400,"0.5"],[1759316436,"0.75"]]}]}}`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("loki", srv.URL, nil, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": `sum by (app) (rate({app="api"}[$__auto]))`, "legendFormat": "{{app}} rate"})))
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 || frames[0].Meta.Type != "timeseries-multi" || frames[0].Fields[1].Values[1] != 0.75 {
		t.Fatalf("bad frames %+v", frames)
	}
	if frames[0].Fields[1].Config["displayNameFromDS"] != "api rate" {
		t.Fatal("legend")
	}
}

func TestInject(t *testing.T) {
	f := []sources.AdHocFilter{{Key: "env", Operator: "!=", Value: "dev"}, {Key: "n", Operator: ">", Value: "1"}}
	out, skipped := Inject(`count_over_time({job="a"} | label_format x="{y}" [5m]) / count_over_time({}[5m])`, f)
	if out != `count_over_time({job="a", env!="dev"} | label_format x="{y}" [5m]) / count_over_time({env!="dev"}[5m])` || len(skipped) != 1 {
		t.Fatalf("%s %v", out, skipped)
	}
}

func TestErrorAndMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loki/api/v1/query_range":
			w.WriteHeader(400)
			_, _ = w.Write([]byte("parse error at line 1, col 2: syntax error: unexpected IDENTIFIER"))
		case "/loki/api/v1/labels":
			_, _ = w.Write([]byte(`{"status":"success","data":["job","app","env"]}`))
		case "/loki/api/v1/label/app/values":
			_, _ = w.Write([]byte(`{"status":"success","data":["web","api"]}`))
		case "/loki/api/v1/series":
			if r.URL.Query().Get("match[]") != `{app="api"}` {
				t.Errorf("match")
			}
			_, _ = w.Write([]byte(`{"status":"success","data":[{"app":"api","env":"prod"}]}`))
		}
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("loki", srv.URL, nil, nil))
	if _, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"expr": "{a"}))); err == nil || !strings.Contains(err.Error(), "syntax error") {
		t.Fatal(err)
	}
	ls, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "labels"})
	vs, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "values", Label: "app"})
	ss, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "series", Match: `{app="api"}`})
	if strings.Join(ls, ",") != "app,env,job" || strings.Join(vs, ",") != "api,web" || len(ss) != 1 || ss[0] != `{app="api", env="prod"}` {
		t.Fatal(ls, vs, ss)
	}
	if err := s.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("loki", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		return s.Health(ctx)
	})
}
