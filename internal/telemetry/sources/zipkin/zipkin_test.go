package zipkin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const trace = `[
 {"traceId":"463ac35c9f6413ad48485a3953bb6124","id":"a2fb4a1d1a96d312","name":"get /orders","timestamp":1790852400000000,"duration":120000,"kind":"SERVER",
  "localEndpoint":{"serviceName":"web","ipv4":"10.0.0.2","port":8080},"tags":{"http.method":"GET"}},
 {"traceId":"463ac35c9f6413ad48485a3953bb6124","id":"b7ad6b7169203331","parentId":"a2fb4a1d1a96d312","name":"select","timestamp":1790852400010000,"duration":50000,"kind":"CLIENT",
  "localEndpoint":{"serviceName":"web"},"remoteEndpoint":{"serviceName":"db"},"tags":{"error":"timeout"},"annotations":[{"timestamp":1790852400020000,"value":"retry"}]}
]`

func TestTraceAndSearch(t *testing.T) {
	var q url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v2/trace/463ac35c9f6413ad48485a3953bb6124":
			_, _ = io.WriteString(w, trace)
		case r.URL.Path == "/api/v2/trace/0000000000000001":
			http.Error(w, "not found", 404)
		case r.URL.Path == "/api/v2/traces":
			q = r.URL.Query()
			_, _ = io.WriteString(w, "["+trace+"]")
		case r.URL.Path == "/api/v2/services":
			_, _ = io.WriteString(w, `["web","db"]`)
		case r.URL.Path == "/api/v2/spans":
			_, _ = io.WriteString(w, `["select","get /orders"]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := sourcetest.Open(t, sourcetest.Config("zipkin", srv.URL, nil, nil))
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "traceID", "query": "463AC35C9F6413AD48485A3953BB6124"})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if f.Meta.Type != "trace" || f.Len() != 2 {
		t.Fatalf("frame %+v", f.Meta)
	}
	if v := sourcetest.Field(t, f, "parentSpanID").Values[1]; v != "a2fb4a1d1a96d312" {
		t.Fatalf("parent %v", v)
	}
	if v := sourcetest.Field(t, f, "statusCode").Values[1]; v != 2.0 {
		t.Fatalf("status %v", v)
	}
	if v := sourcetest.Field(t, f, "duration").Values[0]; v != 120.0 {
		t.Fatalf("duration %v", v)
	}
	if _, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "traceID", "query": "1"}))); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing trace: %v", err)
	}
	frames, err = src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "search", "service": "web", "operation": "select",
		"tags": `http.method=GET region="eu west"`, "minDuration": "100ms", "limit": 5})))
	if err != nil {
		t.Fatal(err)
	}
	if q.Get("annotationQuery") != "http.method=GET and region=eu west" || q.Get("serviceName") != "web" || q.Get("spanName") != "select" || q.Get("minDuration") != "100000" || q.Get("limit") != "5" ||
		q.Get("endTs") != "1790856000000" || q.Get("lookback") != "3600000" {
		t.Fatalf("search params %v", q)
	}
	if f := frames[0]; f.Len() != 1 || f.Fields[1].Values[0] != "web" || f.Fields[4].Values[0] != 120.0 {
		t.Fatalf("search %+v", f.Fields)
	}
	svcs, err := src.Metadata(ctx, sources.MetaRequest{What: "services"})
	if err != nil || strings.Join(svcs, ",") != "db,web" {
		t.Fatalf("services %v %v", svcs, err)
	}
	ops, err := src.Metadata(ctx, sources.MetaRequest{What: "operations", Params: map[string]string{"service": "web"}})
	if err != nil || len(ops) != 2 {
		t.Fatalf("operations %v %v", ops, err)
	}
	sourcetest.RefusesPrivate(t, sourcetest.Config("zipkin", "", nil, nil), func(ctx context.Context, s sources.Source) error { return s.Health(ctx) })
}
