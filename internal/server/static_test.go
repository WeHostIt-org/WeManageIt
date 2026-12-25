package server

import (
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/edition"
)

// TestStaticFiles compresses the web app's text files for clients that
// accept it (never images, range requests or API answers), says responses
// vary by Accept-Encoding, keeps Vite's hashed files for a year and has
// everything else revalidated.
func TestStaticFiles(t *testing.T) {
	web := t.TempDir()
	js := "console.log('" + strings.Repeat("WeManageIt ", 400) + "');\n"
	html := "<!doctype html><title>WeManageIt</title>" + strings.Repeat("<p>app</p>", 300)
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00\x01", 2000)
	for name, body := range map[string]string{"index.html": html, "files.html": html, "sw.js": js, "assets/index-B3x_9fQa.js": js,
		"assets/logo-AbCdEf12.png": png, "assets/plain.js": js} {
		p := filepath.Join(web, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := Security(webFiles(web, edition.Edition{}.Normalize()))
	get := func(path string, header ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	body := func(rec *httptest.ResponseRecorder) string {
		if rec.Header().Get("Content-Encoding") != "gzip" {
			return rec.Body.String()
		}
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(zr)
		return string(b)
	}
	varies := func(rec *httptest.ResponseRecorder) bool {
		return strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding")
	}

	for _, c := range []struct {
		path, encoding, cache, want string
	}{
		{"/assets/index-B3x_9fQa.js", "gzip", "public, max-age=31536000, immutable", js},
		{"/assets/plain.js", "gzip", "no-cache", js},
		{"/sw.js", "gzip", "no-cache", js},
		{"/", "gzip", "no-cache", html},
		{"/settings/people", "gzip", "no-cache", html},
		{"/files/shared", "gzip", "no-cache", html},
		{"/s/public-token", "gzip", "no-store", html},
		{"/assets/logo-AbCdEf12.png", "", "public, max-age=31536000, immutable", png},
		// A hashed name that does not exist is the app's page, never kept.
		{"/assets/gone-Zz99Zz99.js", "gzip", "no-cache", html},
	} {
		rec := get(c.path, "Accept-Encoding", "gzip, deflate, br")
		if rec.Code != 200 || rec.Header().Get("Content-Encoding") != c.encoding || rec.Header().Get("Cache-Control") != c.cache || !varies(rec) || body(rec) != c.want {
			t.Errorf("%s: %d encoding %q cache %q vary %v", c.path, rec.Code, rec.Header().Get("Content-Encoding"), rec.Header().Get("Cache-Control"), rec.Header().Values("Vary"))
		}
		if c.encoding == "gzip" && rec.Header().Get("Content-Length") == "" && rec.Body.Len() >= len(c.want) {
			t.Errorf("%s: not smaller compressed", c.path)
		}
	}

	// Without Accept-Encoding the file is sent as it is, still marked Vary.
	if rec := get("/assets/index-B3x_9fQa.js"); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != js || !varies(rec) {
		t.Errorf("identity: %q %v", rec.Header().Get("Content-Encoding"), rec.Header())
	}
	// Range requests get the file's own bytes.
	if rec := get("/assets/index-B3x_9fQa.js", "Accept-Encoding", "gzip", "Range", "bytes=0-9"); rec.Code != 206 || rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != js[:10] || !varies(rec) {
		t.Errorf("range: %d %q %q", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body)
	}
	// API answers are never compressed here, nor kept.
	if rec := get("/api/anything", "Accept-Encoding", "gzip"); rec.Code != 404 || rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("api: %d %v", rec.Code, rec.Header())
	}
}

func TestStaticCacheControl(t *testing.T) {
	for path, want := range map[string]string{
		"/assets/index-B3x_9fQa.js":          immutableCache,
		"/assets/vendor-monaco-a1b2c3d4.css": immutableCache,
		"/assets/font-Ab_-Cd12Ef.woff2":      immutableCache,
		"/assets/index.js":                   revalidate,
		"/assets/index-short.js":             revalidate,
		"/assets/sub/x-B3x_9fQa.js":          revalidate,
		"/index.html":                        revalidate,
		"/sw.js":                             revalidate,
		"/icons/icon-192x192.png":            revalidate,
	} {
		if got := staticCacheControl(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}
