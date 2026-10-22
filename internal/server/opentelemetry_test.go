package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/tracing"
)

// TestOpenTelemetryExport sends nothing until an administrator turns
// export on, keeps the collector's header values sealed and never shows
// them, sends a test span and log on request, and traces requests (as a
// continuation of their caller's trace) and executions.
func TestOpenTelemetryExport(t *testing.T) {
	f := newInfraFixture(t, "otel", nil)
	t.Cleanup(func() { tracing.Default.Configure(tracing.Config{}) })
	var mu sync.Mutex
	got := map[string][]string{}
	var auth string
	col := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[r.URL.Path] = append(got[r.URL.Path], string(b))
		auth = r.Header.Get("Authorization")
		mu.Unlock()
	}))
	defer col.Close()
	type settings struct {
		Enabled, Traces, Logs bool
		Endpoint, ServiceName string
		SampleRatio           float64
		Headers               []struct {
			Name     string
			HasValue bool
		}
		Version int
		Stats   struct{ Spans, Logs int }
	}
	var s settings
	f.decode(f.call(f.admin, "GET", "/api/opentelemetry", nil, 200), &s)
	if s.Enabled || s.ServiceName != "wemanageit" || s.SampleRatio != 1 || !s.Traces || !s.Logs {
		t.Fatalf("defaults %+v", s)
	}
	f.call(f.admin, "POST", "/api/opentelemetry/test", nil, 409)
	input := func(over map[string]any) map[string]any {
		in := map[string]any{"enabled": true, "endpoint": col.URL, "headers": []map[string]string{{"name": "Authorization", "value": "Bearer collector-key"}},
			"serviceName": "wmi-prod", "sampleRatio": 1, "traces": true, "logs": true, "version": s.Version}
		for k, v := range over {
			in[k] = v
		}
		return in
	}
	for _, bad := range []map[string]any{{"endpoint": "ftp://x"}, {"endpoint": col.URL + "?k=v"}, {"sampleRatio": 2}, {"traces": false, "logs": false},
		{"headers": []map[string]string{{"name": "Bad Header", "value": "x"}}}, {"headers": []map[string]string{{"name": "X-Key", "value": "a\r\nb"}}},
		{"headers": []map[string]string{{"name": "X-Key", "value": ""}}}} {
		f.call(f.admin, "PUT", "/api/opentelemetry", input(bad), 400)
	}
	f.decode(f.call(f.admin, "PUT", "/api/opentelemetry", input(nil), 200), &s)
	if !s.Enabled || len(s.Headers) != 1 || !s.Headers[0].HasValue || s.Version != 2 {
		t.Fatalf("saved %+v", s)
	}
	var raw string
	f.app.OpenTelemetry.DB.QueryRow(f.ctx, `SELECT value::text FROM settings WHERE key='opentelemetry'`).Scan(&raw)
	if strings.Contains(raw, "collector-key") || strings.Contains(string(f.call(f.admin, "GET", "/api/opentelemetry", nil, 200)), "collector-key") {
		t.Fatal("header value stored or shown in the clear")
	}
	f.call(f.admin, "PUT", "/api/opentelemetry", input(map[string]any{"version": 1}), 409)

	f.decode(f.call(f.admin, "POST", "/api/opentelemetry/test", nil, 200), &s)
	mu.Lock()
	if len(got["/v1/traces"]) != 1 || len(got["/v1/logs"]) != 1 || auth != "Bearer collector-key" || !strings.Contains(got["/v1/traces"][0], `"wemanageit.test"`) || !strings.Contains(got["/v1/traces"][0], `"wmi-prod"`) {
		t.Fatalf("test export %v %q", got, auth)
	}
	mu.Unlock()

	// A request continues its caller's trace; an execution gets a span.
	req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/api/opentelemetry", nil)
	req.Header.Set("Traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	res, err := f.admin.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	_, end := f.app.Jobs.Trace(context.Background(), "stack.deploy", "job-1")
	end("failed")
	if err := f.app.OpenTelemetry.Tracer.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	all := strings.Join(got["/v1/traces"], "\n")
	mu.Unlock()
	if !strings.Contains(all, `"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"`) || !strings.Contains(all, `"name":"GET /api/opentelemetry"`) || !strings.Contains(all, `"parentSpanId":"00f067aa0ba902b7"`) {
		t.Fatalf("request span missing: %s", all)
	}
	if !strings.Contains(all, `"name":"execution stack.deploy"`) || !strings.Contains(all, `"message":"Execution failed"`) {
		t.Fatalf("execution span missing: %s", all)
	}

	// Leaving a header out removes it; an empty value keeps it.
	f.decode(f.call(f.admin, "PUT", "/api/opentelemetry", input(map[string]any{"version": s.Version, "headers": []map[string]string{{"name": "Authorization", "value": ""}}}), 200), &s)
	if len(s.Headers) != 1 || !s.Headers[0].HasValue {
		t.Fatalf("kept %+v", s)
	}
	f.decode(f.call(f.admin, "PUT", "/api/opentelemetry", input(map[string]any{"version": s.Version, "enabled": false, "headers": []map[string]string{}}), 200), &s)
	if len(s.Headers) != 0 || s.Enabled {
		t.Fatalf("removed %+v", s)
	}
	viewer := f.user("otel-viewer", "viewer")
	f.call(viewer, "GET", "/api/opentelemetry", nil, 403)
	var audited int
	f.app.OpenTelemetry.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='opentelemetry.settings'`).Scan(&audited)
	if audited != 3 {
		t.Fatalf("%d audit entries", audited)
	}
}
