package tracing

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// collector records OTLP/HTTP JSON requests by path.
type collector struct {
	mu     sync.Mutex
	bodies map[string][]map[string]any
	header http.Header
	status int
}

func newCollector(t *testing.T) (*collector, *httptest.Server) {
	c := &collector{bodies: map[string][]map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.status != 0 {
			w.WriteHeader(c.status)
			io.WriteString(w, "collector down")
			return
		}
		var v map[string]any
		json.NewDecoder(r.Body).Decode(&v)
		c.bodies[r.URL.Path] = append(c.bodies[r.URL.Path], v)
		c.header = r.Header.Clone()
	}))
	t.Cleanup(srv.Close)
	return c, srv
}

// spans flattens exported spans.
func (c *collector) spans() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, b := range c.bodies["/v1/traces"] {
		for _, rs := range b["resourceSpans"].([]any) {
			for _, ss := range rs.(map[string]any)["scopeSpans"].([]any) {
				for _, s := range ss.(map[string]any)["spans"].([]any) {
					out = append(out, s.(map[string]any))
				}
			}
		}
	}
	return out
}

func spanAttr(span map[string]any, key string) any {
	for _, a := range span["attributes"].([]any) {
		m := a.(map[string]any)
		if m["key"] == key {
			for _, v := range m["value"].(map[string]any) {
				return v
			}
		}
	}
	return nil
}

func TestTraceparent(t *testing.T) {
	c, ok := Parse("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	if !ok || !c.Sampled || c.Traceparent() != "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01" {
		t.Fatalf("%+v %v", c, ok)
	}
	for _, bad := range []string{"", "00-00000000000000000000000000000000-00f067aa0ba902b7-01", "ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", "00-xyz-00f067aa0ba902b7-01"} {
		if _, ok := Parse(bad); ok {
			t.Fatalf("parsed %q", bad)
		}
	}
}

// TestExport sends server, client and internal spans with their parents,
// and log records with their trace, in the OTLP JSON encoding, with the
// configured headers; ratio 0 samples nothing new but follows a sampled
// caller; while off, outbound requests carry no traceparent.
func TestExport(t *testing.T) {
	col, srv := newCollector(t)
	defer Default.Configure(Config{})
	var seen string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Traceparent")
		w.WriteHeader(503)
	}))
	defer upstream.Close()
	client := &http.Client{Transport: Wrap(base())}
	// Off: nothing is recorded and nothing is sent onward.
	client.Get(upstream.URL + "/x?token=secret")
	if seen != "" {
		t.Fatalf("traceparent sent while off: %s", seen)
	}
	Default.Configure(Config{Enabled: true, Endpoint: srv.URL, Headers: map[string]string{"Authorization": "Bearer collector-key"}, Ratio: 1, Traces: true, Logs: true, Version: "1.2.3", Instance: "core-1"})
	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := Default.Start(r.Context(), "work", Internal)
		req, _ := http.NewRequestWithContext(ctx, "GET", upstream.URL+"/x?token=secret", nil)
		client.Do(req)
		Default.Log(ctx, time.Now(), "error", "core", "it broke")
		span.End()
		w.WriteHeader(201)
	}), func(r *http.Request) string { return "POST /api/things/{id}" })
	req := httptest.NewRequest("POST", "/api/things/7", nil)
	req.Header.Set("Traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if err := Default.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	spans := col.spans()
	if len(spans) != 3 {
		t.Fatalf("%d spans: %v", len(spans), spans)
	}
	byName := map[string]map[string]any{}
	for _, s := range spans {
		byName[s["name"].(string)] = s
		if s["traceId"] != "4bf92f3577b34da6a3ce929d0e0e4736" {
			t.Fatalf("trace not continued: %v", s)
		}
	}
	server, work, out := byName["POST /api/things/{id}"], byName["work"], byName["HTTP GET"]
	if server["parentSpanId"] != "00f067aa0ba902b7" || server["kind"] != 2.0 || spanAttr(server, "http.response.status_code") != "201" || spanAttr(server, "http.route") != "POST /api/things/{id}" {
		t.Fatalf("server span %v", server)
	}
	if work["parentSpanId"] != server["spanId"] || out["parentSpanId"] != work["spanId"] || out["kind"] != 3.0 {
		t.Fatalf("parents: %v %v", work, out)
	}
	if u := spanAttr(out, "url.full"); u != upstream.URL+"/x" || spanAttr(out, "http.response.status_code") != "503" || out["status"].(map[string]any)["code"] != 2.0 {
		t.Fatalf("client span %v", out)
	}
	if !strings.HasSuffix(seen, "-01") || !strings.Contains(seen, "4bf92f3577b34da6a3ce929d0e0e4736-"+out["spanId"].(string)) {
		t.Fatalf("traceparent sent %q", seen)
	}
	if col.header.Get("Authorization") != "Bearer collector-key" {
		t.Fatal("headers not sent")
	}
	logs := col.bodies["/v1/logs"][0]["resourceLogs"].([]any)[0].(map[string]any)
	record := logs["scopeLogs"].([]any)[0].(map[string]any)["logRecords"].([]any)[0].(map[string]any)
	if record["severityNumber"] != 17.0 || record["body"].(map[string]any)["stringValue"] != "it broke" || record["spanId"] != work["spanId"] {
		t.Fatalf("log %v", record)
	}
	resource := logs["resource"].(map[string]any)["attributes"].([]any)
	if len(resource) != 3 {
		t.Fatalf("resource %v", resource)
	}

	// Ratio 0: new traces are not sampled, sampled callers still are.
	Default.Configure(Config{Enabled: true, Endpoint: srv.URL, Ratio: 0, Traces: true})
	_, s := Default.Start(context.Background(), "unsampled", Internal)
	s.End()
	_, s = Default.Start(WithRemote(context.Background(), SpanContext{Trace: [16]byte{1}, Span: [8]byte{1}, Sampled: true}), "followed", Internal)
	s.End()
	Default.Flush(context.Background())
	names := map[string]bool{}
	for _, s := range col.spans() {
		names[s["name"].(string)] = true
	}
	if names["unsampled"] || !names["followed"] {
		t.Fatalf("sampling %v", names)
	}
	if st := Default.Stats(); st.Spans != 4 || st.Logs != 1 || st.LastExport == nil || st.LastError != "" {
		t.Fatalf("stats %+v", st)
	}

	// A collector that refuses drops the batch and says why.
	col.mu.Lock()
	col.status = 500
	col.mu.Unlock()
	Default.Configure(Config{Enabled: true, Endpoint: srv.URL, Ratio: 1, Traces: true})
	_, s = Default.Start(context.Background(), "lost", Internal)
	s.End()
	if err := Default.Flush(context.Background()); err == nil || !strings.Contains(Default.Stats().LastError, "HTTP 500") || Default.Stats().DroppedSpans != 1 {
		t.Fatalf("refused: %v %+v", err, Default.Stats())
	}
}

// TestBounded drops spans beyond MaxBuffered instead of growing.
func TestBounded(t *testing.T) {
	tr := New(http.DefaultClient)
	tr.Configure(Config{Enabled: true, Endpoint: "http://127.0.0.1:1", Ratio: 1, Traces: true})
	for range MaxBuffered + 10 {
		_, s := tr.Start(context.Background(), "x", Internal)
		s.End()
	}
	if len(tr.spans) != MaxBuffered || tr.Stats().DroppedSpans != 10 {
		t.Fatalf("%d buffered, %+v", len(tr.spans), tr.Stats())
	}
}
