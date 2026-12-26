package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/edition"
)

// TestEditionIcons serves the repository's own icons and manifest: every
// edition answers the same addresses with its own files and name.
func TestEditionIcons(t *testing.T) {
	web := filepath.Join("..", "..", "web", "public")
	files := []string{"favicon.svg", "favicon.ico", "icon.svg", "logo-light.svg", "logo-dark.svg", "icon-192.png", "icon-512.png", "apple-touch-icon.png", "maskable-512.png"}
	types := map[string]string{".svg": "image/svg+xml", ".ico": "image/x-icon", ".png": "image/png"}
	seen := map[string]string{}
	tags := map[string]string{}
	for _, id := range edition.IDs() {
		ed, err := edition.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		h := Security(webFiles(web, ed))
		get := func(path string, header ...string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("GET", path, nil)
			for i := 0; i+1 < len(header); i += 2 {
				req.Header.Set(header[i], header[i+1])
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		// The built page is beside the icons; here it is in web/ itself.
		built := Security(webFiles(filepath.Dir(web), ed))
		page := func(path string) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			built.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
			return rec
		}
		dir := filepath.Join(web, "icons")
		if id != edition.Full {
			dir = filepath.Join(dir, id)
		}
		for _, name := range files {
			want, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("%s has no %s: %v", id, name, err)
			}
			rec := get("/icons/" + name)
			if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), want) || rec.Header().Get("Content-Type") != types[filepath.Ext(name)] || rec.Header().Get("Cache-Control") != revalidate {
				t.Errorf("%s /icons/%s: %d %v", id, name, rec.Code, rec.Header())
			}
			if other, dup := seen[string(want)]; dup {
				t.Errorf("%s's %s is the same picture as %s", id, name, other)
			}
			seen[string(want)] = id + "/" + name
		}
		if rec := get("/favicon.ico"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/x-icon" {
			t.Errorf("%s /favicon.ico: %d %v", id, rec.Code, rec.Header())
		}

		// The same file is not sent twice, but another edition's is.
		tag := get("/icons/icon.svg").Header().Get("ETag")
		if rec := get("/icons/icon.svg", "If-None-Match", tag); tag == "" || rec.Code != 304 {
			t.Errorf("%s: tag %q answered %d", id, tag, rec.Code)
		}
		for other, old := range tags {
			if rec := get("/icons/icon.svg", "If-None-Match", old); rec.Code != 200 {
				t.Errorf("%s kept %s's icon: %d", id, other, rec.Code)
			}
		}
		tags[id] = tag

		// The page itself: the tab has the edition's name before any script
		// runs, on every path the app answers.
		title := "<title>" + ed.Product + "</title>"
		if id == edition.Full {
			title = "<title>WeManageIt · Infrastructure, together</title>"
		}
		for _, path := range []string{"/", "/settings/people"} {
			rec := page(path)
			body := rec.Body.String()
			if rec.Code != 200 || !strings.Contains(body, title) || !strings.Contains(body, `-app-title" content="`+ed.Product+`"`) || !strings.Contains(body, `og:title" content="`+ed.Product+`"`) ||
				rec.Header().Get("Cache-Control") != revalidate || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
				t.Errorf("%s %s: %d %v %.900s", id, path, rec.Code, rec.Header(), body)
			}
		}

		rec := get("/manifest.webmanifest")
		var manifest struct {
			Name      string `json:"name"`
			ShortName string `json:"short_name"`
			StartURL  string `json:"start_url"`
			Icons     []struct {
				Src string `json:"src"`
			} `json:"icons"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil || rec.Header().Get("Content-Type") != "application/manifest+json" {
			t.Fatalf("%s manifest: %v %v", id, err, rec.Header())
		}
		if manifest.Name != ed.Product || manifest.ShortName != ed.Product || manifest.StartURL != "/" || len(manifest.Icons) != 4 {
			t.Errorf("%s manifest: %+v", id, manifest)
		}
		for _, icon := range manifest.Icons {
			if iconFile(web, ed, icon.Src) == "" {
				t.Errorf("%s manifest names %s, which is missing", id, icon.Src)
			}
		}
	}

	// Only an icon's own name is looked up in the edition's folder.
	status, _ := edition.Get(edition.Status)
	for _, path := range []string{"/icons/", "/icons/backup/icon.svg", `/icons/..\sw.js`, "/icons/C:icon.svg", "/icons/none.png", "/sw.js", "/"} {
		if got := iconFile(web, status, path); got != "" {
			t.Errorf("%s found %s", path, got)
		}
	}
}
