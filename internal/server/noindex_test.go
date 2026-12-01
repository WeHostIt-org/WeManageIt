package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"wemanageit/internal/pgmaint"
)

// TestNoIndex answers /robots.txt with a Disallow for every crawler and
// marks every response noindex, nofollow, errors included.
func TestNoIndex(t *testing.T) {
	h := NoIndex(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.Error(w, "no", 404)
			return
		}
		w.Write([]byte("page"))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/robots.txt", nil))
	if rec.Code != 200 || rec.Body.String() != "User-agent: *\nDisallow: /\n" || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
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
	for path, want := range map[string]string{"/robots.txt": "User-agent: *\nDisallow: /\n", "/": "<!doctype html><title>WeManageIt</title>"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || rec.Body.String() != want || rec.Header().Get("X-Robots-Tag") != "noindex, nofollow" || rec.Header().Get("X-Request-ID") == "" {
			t.Errorf("%s: %d %q %v", path, rec.Code, rec.Body, rec.Header())
		}
	}
}
