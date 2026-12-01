package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// captureLog sends the default slog logger to a JSON buffer at level.
func captureLog(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	var buf bytes.Buffer
	slog.SetDefault(slog.New(platform.NewLogHandler(platform.LogOptions{Level: level, JSON: true}, &buf)))
	return &buf
}

func logLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		out = append(out, m)
	}
	return out
}

// TestRequestLog logs failed requests at info and error with their route,
// answered ones only at debug, and never the query string or headers.
func TestRequestLog(t *testing.T) {
	buf := captureLog(t, slog.LevelInfo)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/jobs/{id}", func(w http.ResponseWriter, r *http.Request) { platform.JSON(w, 200, map[string]string{"ok": "yes"}) })
	mux.HandleFunc("GET /api/broken", func(w http.ResponseWriter, r *http.Request) { platform.Error(w, 502, "Engine failed") })
	mux.HandleFunc("GET /api/missing", func(w http.ResponseWriter, r *http.Request) { platform.Error(w, 404, "Not found") })
	route := func(r *http.Request) string { _, p := mux.Handler(r); return p }
	h := Requests(mux, route)
	for _, path := range []string{"/api/jobs/42?token=secret-query", "/api/broken?password=x", "/api/missing"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer wmi_secret")
		req.Header.Set("Cookie", "wmi_session=secret-cookie")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	lines := logLines(t, buf)
	if len(lines) != 2 {
		t.Fatalf("want the 502 and 404 only at info, got %v", lines)
	}
	if lines[0]["level"] != "ERROR" || lines[0]["route"] != "GET /api/broken" || lines[0]["status"] != float64(502) || lines[0]["method"] != "GET" {
		t.Errorf("502 line: %v", lines[0])
	}
	if lines[1]["level"] != "INFO" || lines[1]["status"] != float64(404) {
		t.Errorf("404 line: %v", lines[1])
	}
	for _, secret := range []string{"secret-query", "password=x", "wmi_secret", "secret-cookie"} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("logged %q", secret)
		}
	}

	buf = captureLog(t, slog.LevelDebug)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/jobs/42", nil))
	if lines = logLines(t, buf); len(lines) != 1 || lines[0]["level"] != "DEBUG" || lines[0]["route"] != "GET /api/jobs/{id}" || lines[0]["status"] != float64(200) {
		t.Errorf("debug line: %v", lines)
	}

	// Unrouted paths are logged, with public link tokens cut off.
	buf = captureLog(t, slog.LevelDebug)
	Requests(http.NotFoundHandler(), nil).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/s/share-token-123", nil))
	if lines = logLines(t, buf); len(lines) != 1 || lines[0]["path"] != "/s/…" || strings.Contains(buf.String(), "share-token-123") {
		t.Errorf("public link line: %v", lines)
	}
}

// TestRequestPanic answers a panicking handler with a logged 500.
func TestRequestPanic(t *testing.T) {
	buf := captureLog(t, slog.LevelInfo)
	h := Requests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("boom") }), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/x", nil))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), `"error":"Internal server error"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	lines := logLines(t, buf)
	if len(lines) != 1 || lines[0]["level"] != "ERROR" || lines[0]["panic"] != "boom" || !strings.Contains(lines[0]["stack"].(string), "requests_test.go") {
		t.Errorf("panic line: %v", lines)
	}
}
