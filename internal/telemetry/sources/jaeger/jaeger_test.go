package jaeger

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
	"wemanageit/internal/telemetry/sources/internal/tracing"
)

const traceResponse = `{"data":[{"traceID":"5b8aa5a2d2c872e8321cf37308d69df2","spans":[
 {"traceID":"5b8aa5a2d2c872e8321cf37308d69df2","spanID":"051581bf3cb55c13","operationName":"GET /api","references":[],"startTime":1790852400000000,"duration":250000,
  "tags":[{"key":"span.kind","type":"string","value":"server"},{"key":"http.status_code","type":"int64","value":200}],"logs":[],"processID":"p1"},
 {"traceID":"5b8aa5a2d2c872e8321cf37308d69df2","spanID":"5b8aa5a2d2c872e8","operationName":"SELECT","references":[{"refType":"CHILD_OF","traceID":"5b8aa5a2d2c872e8321cf37308d69df2","spanID":"051581bf3cb55c13"}],
  "startTime":1790852400050000,"duration":100000,"tags":[{"key":"error","type":"bool","value":true}],"logs":[{"timestamp":1790852400060000,"fields":[{"key":"event","type":"string","value":"timeout"}]}],"processID":"p2"}],
 "processes":{"p1":{"serviceName":"frontend","tags":[{"key":"hostname","type":"string","value":"web-1"}]},"p2":{"serviceName":"db","tags":[]}}}],"errors":null}`

func TestTraceLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jaeger/api/traces/5b8aa5a2d2c872e8321cf37308d69df2" || r.Header.Get("Authorization") != "Bearer t" {
			t.Errorf("bad request %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(traceResponse))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("jaeger", srv.URL+"/jaeger", nil, map[string]string{"token": "t"}))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"query": "5B8AA5A2D2C872E8321CF37308D69DF2"})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if f.Meta.Type != "trace" || f.Len() != 2 {
		t.Fatalf("%+v", f)
	}
	if sourcetest.Field(t, f, "parentSpanID").Values[1] != "051581bf3cb55c13" || sourcetest.Field(t, f, "serviceName").Values[1] != "db" {
		t.Fatal("bad span links")
	}
	if sourcetest.Field(t, f, "startTime").Values[0] != 1790852400000.0 || sourcetest.Field(t, f, "duration").Values[0] != 250.0 {
		t.Fatal("bad times")
	}
	if sourcetest.Field(t, f, "statusCode").Values[1] != 2.0 || sourcetest.Field(t, f, "kind").Values[0] != "server" {
		t.Fatal("bad kind/status")
	}
	b, _ := json.Marshal(sourcetest.Field(t, f, "logs").Values[1])
	if !strings.Contains(string(b), `"timeout"`) || !strings.Contains(string(b), `1790852400060`) {
		t.Fatal(string(b))
	}
	st := sourcetest.Field(t, f, "serviceTags").Values[0].([]tracing.KV)
	if st[0].Value != "web-1" {
		t.Fatal(st)
	}
	if _, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "traceId", "query": "../services"}))); err == nil {
		t.Fatal("bad trace id accepted")
	}
}

func TestSearchAndMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/traces":
			q := r.URL.Query()
			if q.Get("service") != "frontend" || q.Get("operation") != "GET /api" || q.Get("tags") != `{"http.status_code":"500"}` ||
				q.Get("minDuration") != "100ms" || q.Get("limit") != "20" || q.Get("start") != "1790852400000000" {
				t.Errorf("bad search %v", q)
			}
			_, _ = w.Write([]byte(traceResponse))
		case "/api/services":
			_, _ = w.Write([]byte(`{"data":["frontend","db"],"total":2}`))
		case "/api/services/frontend/operations":
			_, _ = w.Write([]byte(`{"data":["GET /api"],"total":1}`))
		}
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("jaeger", srv.URL, nil, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "search", "service": "frontend",
		"operation": "GET /api", "tags": "http.status_code=500", "minDuration": "100ms"})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if f.Meta.Type != "table" || f.Len() != 1 || f.Fields[1].Values[0] != "frontend" || f.Fields[2].Values[0] != "GET /api" || f.Fields[4].Values[0] != 250.0 {
		t.Fatalf("%+v", f.Fields)
	}
	sv, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "services"})
	ops, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "operations", Params: map[string]string{"service": "frontend"}})
	if strings.Join(sv, ",") != "db,frontend" || len(ops) != 1 {
		t.Fatal(sv, ops)
	}
	if err := s.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("jaeger", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		return s.Health(ctx)
	})
}
