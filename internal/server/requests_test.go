package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/timing"
)

// requestLog is a captured log: what the request middleware wrote, as JSON
// lines. The default logger is the whole process's, so background work of
// other tests' Cores that is still winding down writes here too; it is
// written from those goroutines, so every use takes the lock, and only the
// middleware's own records ("Request", "Request handler panicked") are kept.
type requestLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *requestLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// The JSON handler writes each record in one call.
	if !bytes.Contains(p, []byte(`"msg":"Request"`)) && !bytes.Contains(p, []byte(`"msg":"Request handler panicked"`)) {
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *requestLog) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf.Reset()
}

func (l *requestLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// captureLog sends the default slog logger to a JSON log at level.
func captureLog(t *testing.T, level slog.Level) *requestLog {
	t.Helper()
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	l := &requestLog{}
	slog.SetDefault(slog.New(platform.NewLogHandler(platform.LogOptions{Level: level, JSON: true}, l)))
	return l
}

func logLines(t *testing.T, l *requestLog) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("not JSON: %q", line)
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

// TestRequestID gives every request an ID: its own X-Request-ID when that
// is safe, else a new one, in the context, the forwarded request, the
// response header (once), the log line and error responses.
func TestRequestID(t *testing.T) {
	buf := captureLog(t, slog.LevelInfo)
	var seen, forwarded string
	h := Requests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, forwarded = platform.RequestID(r.Context()), r.Header.Get("X-Request-ID")
		// A reverse proxy copies the upstream's header with Add.
		w.Header().Add("X-Request-ID", seen)
		platform.Error(w, 503, "Unavailable")
	}), nil)
	for inbound, keep := range map[string]bool{"proxy-id-12345678": true, "": false, "bad id\nlevel=ERROR": false, "short": false, strings.Repeat("x", 80): false} {
		buf.Reset()
		req := httptest.NewRequest("GET", "/api/x", nil)
		if inbound != "" {
			req.Header.Set("X-Request-ID", inbound)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		id := rec.Header().Get("X-Request-ID")
		if keep && id != inbound || !keep && (id == inbound || !platform.ValidRequestID(id)) {
			t.Errorf("inbound %q: response ID %q", inbound, id)
		}
		if len(rec.Header().Values("X-Request-ID")) != 1 {
			t.Errorf("inbound %q: header repeated: %v", inbound, rec.Header().Values("X-Request-ID"))
		}
		if seen != id || forwarded != id {
			t.Errorf("inbound %q: context %q, forwarded %q, response %q", inbound, seen, forwarded, id)
		}
		var body platform.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error != "Unavailable" || body.RequestID != id {
			t.Errorf("inbound %q: error body %s", inbound, rec.Body)
		}
		lines := logLines(t, buf)
		if len(lines) != 1 || lines[0]["request_id"] != id {
			t.Errorf("inbound %q: log %v", inbound, lines)
		}
		if strings.Contains(buf.String(), "level=ERROR\"") {
			t.Errorf("inbound %q reached the log", inbound)
		}
	}
}

// TestServerTiming sends the total with every API answer, also an empty or
// failed one, and names the parts only once the request's person is known.
func TestServerTiming(t *testing.T) {
	captureLog(t, slog.LevelError)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/anonymous", func(w http.ResponseWriter, r *http.Request) {
		timing.Begin(r.Context(), timing.Database).End(timing.Database)
		platform.Error(w, 401, "Sign in")
	})
	mux.HandleFunc("GET /api/person", func(w http.ResponseWriter, r *http.Request) {
		ctx := platform.WithUser(r.Context(), platform.User{ID: "u1"})
		timing.Begin(ctx, timing.Database).End(timing.Database)
		timing.Begin(ctx, timing.Cache).End(timing.Cache)
		platform.JSON(w, 200, map[string]string{})
	})
	mux.HandleFunc("GET /api/empty", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /api/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
	mux.HandleFunc("GET /api/forwarded", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Server-Timing", `total;desc="Total";dur=5.0, db;desc="Database";dur=1.0`)
		platform.JSON(w, 200, map[string]string{})
	})
	mux.HandleFunc("GET /page", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	srv := httptest.NewServer(Requests(mux, nil))
	defer srv.Close()
	for path, want := range map[string]string{
		"/api/anonymous": `^total;desc="Total";dur=\d+$`,
		"/api/person":    `^total;desc="Total";dur=[\d.]+, db;desc="Database";dur=[\d.]+, cache;desc="Cache";dur=[\d.]+$`,
		"/api/empty":     `^total;desc="Total";dur=\d+$`,
		"/api/panic":     `^total;desc="Total";dur=\d+$`,
		"/api/missing":   `^total;desc="Total";dur=\d+$`,
		"/api/forwarded": `^total;desc="Total";dur=5.0, db;desc="Database";dur=1.0, forwarded;desc="Forwarded";dur=\d+$`,
		"/page":          `^$`,
	} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Header.Get("Server-Timing"); !regexp.MustCompile(want).MatchString(got) || len(res.Header.Values("Server-Timing")) > 1 {
			t.Errorf("%s: Server-Timing %q", path, res.Header.Values("Server-Timing"))
		}
		if !platform.ValidRequestID(res.Header.Get("X-Request-ID")) {
			t.Errorf("%s: no request ID", path)
		}
	}
}
