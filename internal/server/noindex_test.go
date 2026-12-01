package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/pgmaint"
)

// TestNoIndex answers /robots.txt with a Disallow for everything but status
// pages and marks every response noindex, nofollow, errors included; what
// the caller names indexable is left alone, robots.txt too.
func TestNoIndex(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.Error(w, "no", 404)
			return
		}
		w.Write([]byte("page"))
	})
	open := NoIndex(inner, func(r *http.Request) bool {
		return r.Host == "status.example.org" || strings.HasPrefix(r.URL.Path, "/status/")
	})
	for _, c := range []struct{ host, path, tag, body string }{
		{"core.example.org", "/status/acme", "", "page"},
		{"status.example.org", "/", "", "page"},
		{"status.example.org", "/robots.txt", "", "page"},
		{"core.example.org", "/settings", "noindex, nofollow", "page"},
		{"core.example.org", "/robots.txt", "noindex, nofollow", robotsTxt},
	} {
		req := httptest.NewRequest("GET", c.path, nil)
		req.Host = c.host
		rec := httptest.NewRecorder()
		open.ServeHTTP(rec, req)
		if rec.Header().Get("X-Robots-Tag") != c.tag || rec.Body.String() != c.body {
			t.Errorf("%s%s: X-Robots-Tag %q, body %q", c.host, c.path, rec.Header().Get("X-Robots-Tag"), rec.Body)
		}
	}
	h := NoIndex(inner, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/robots.txt", nil))
	if rec.Code != 200 || rec.Body.String() != "User-agent: *\nAllow: /status/\nDisallow: /\n" || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("robots.txt: %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("HEAD", "/robots.txt", nil))
	if rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD robots.txt: %d %q", rec.Code, rec.Body)
	}
	for _, c := range []struct{ method, path string }{{"GET", "/"}, {"GET", "/settings"}, {"GET", "/missing"}, {"POST", "/robots.txt"}, {"GET", "/api/me"}, {"GET", "/robots.txt"}} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if got := rec.Header().Values("X-Robots-Tag"); len(got) != 1 || got[0] != "noindex, nofollow" {
			t.Errorf("%s %s: X-Robots-Tag %v", c.method, c.path, got)
		}
	}
}

// TestMaintenanceNoIndex: the progress page Core serves while it updates
// its database is kept out of search engines too, and has request IDs.
func TestMaintenanceNoIndex(t *testing.T) {
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>WeManageIt</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := Maintenance(pgmaint.NewState("pgvector", "1.0"), web)
	for path, want := range map[string]string{"/robots.txt": robotsTxt, "/": "<!doctype html><title>WeManageIt</title>"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || rec.Body.String() != want || rec.Header().Get("X-Robots-Tag") != "noindex, nofollow" || rec.Header().Get("X-Request-ID") == "" {
			t.Errorf("%s: %d %q %v", path, rec.Code, rec.Body, rec.Header())
		}
	}
}
