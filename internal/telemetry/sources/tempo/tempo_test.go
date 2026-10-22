package tempo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

// A /api/traces response as Tempo 2.x writes it: IDs in base64.
const traceResponse = `{"batches":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"host.name","value":{"stringValue":"web-1"}}]},
 "scopeSpans":[{"scope":{"name":"otel"},"spans":[
  {"traceId":"W4qlotLIcugyHPNzCNad8g==","spanId":"BRWBvzy1XBM=","name":"POST /pay","kind":"SPAN_KIND_SERVER","startTimeUnixNano":"1790852400000000000","endTimeUnixNano":"1790852400300000000",
   "attributes":[{"key":"http.status_code","value":{"intValue":"500"}}],"status":{"code":"STATUS_CODE_ERROR"}},
  {"traceId":"W4qlotLIcugyHPNzCNad8g==","spanId":"W4qlotLIcug=","parentSpanId":"BRWBvzy1XBM=","name":"charge","kind":3,"startTimeUnixNano":"1790852400100000000","endTimeUnixNano":"1790852400200000000",
   "events":[{"timeUnixNano":"1790852400150000000","name":"retry","attributes":[{"key":"attempt","value":{"intValue":"2"}}]}]}]}]}]}`

func TestTraceLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/traces/5b8aa5a2d2c872e8321cf37308d69df2" || r.Header.Get("X-Scope-OrgID") != "t1" {
			t.Errorf("bad request %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(traceResponse))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("tempo", srv.URL, map[string]any{"orgID": "t1"}, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"query": "5b8aa5a2d2c872e8321cf37308d69df2"})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if f.Meta.Type != "trace" || f.Len() != 2 {
		t.Fatalf("%+v", f)
	}
	if sourcetest.Field(t, f, "traceID").Values[0] != "5b8aa5a2d2c872e8321cf37308d69df2" || sourcetest.Field(t, f, "spanID").Values[0] != "051581bf3cb55c13" ||
		sourcetest.Field(t, f, "parentSpanID").Values[1] != "051581bf3cb55c13" {
		t.Fatalf("bad ids %+v", f.Fields[:3])
	}
	if sourcetest.Field(t, f, "duration").Values[0] != 300.0 || sourcetest.Field(t, f, "startTime").Values[1] != 1790852400100.0 {
		t.Fatal("bad times")
	}
	if sourcetest.Field(t, f, "serviceName").Values[1] != "checkout" || sourcetest.Field(t, f, "kind").Values[1] != "client" || sourcetest.Field(t, f, "statusCode").Values[0] != 2.0 {
		t.Fatal("bad service/kind/status")
	}
}

func TestSearchAndTraceQL(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/search":
			seen = append(seen, q.Get("q")+"|"+q.Get("tags")+"|"+q.Get("start")+"|"+q.Get("minDuration"))
			_, _ = w.Write([]byte(`{"traces":[{"traceID":"2f3e0cee77ae5dc9c17ade3689eb2e54","rootServiceName":"checkout","rootTraceName":"POST /pay","startTimeUnixNano":"1790852400000000000","durationMs":300}],"metrics":{}}`))
		case "/api/search/tag/service.name/values":
			_, _ = w.Write([]byte(`{"tagValues":["checkout","cart"]}`))
		case "/api/search/tags":
			_, _ = w.Write([]byte(`{"tagNames":["http.method"]}`))
		}
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("tempo", srv.URL, nil, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(
		sourcetest.Query("A", map[string]any{"query": `{ resource.service.name = "checkout" && duration > 100ms }`}),
		sourcetest.Query("B", map[string]any{"queryType": "search", "service": "checkout", "operation": "POST /pay", "minDuration": "100ms"})))
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != `{ resource.service.name = "checkout" && duration > 100ms }||1790852400|` || seen[1] != `|name="POST /pay" service.name=checkout|1790852400|100ms` {
		t.Fatalf("%q", seen)
	}
	f := frames[0]
	if f.Meta.Type != "table" || f.Fields[0].Values[0] != "2f3e0cee77ae5dc9c17ade3689eb2e54" || f.Fields[3].Values[0] != int64(1790852400000) || f.Fields[4].Values[0] != 300.0 {
		t.Fatalf("%+v", f.Fields)
	}
	sv, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "services"})
	if strings.Join(sv, ",") != "cart,checkout" {
		t.Fatal(sv)
	}
	if err := s.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("tempo", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		return s.Health(ctx)
	})
}
