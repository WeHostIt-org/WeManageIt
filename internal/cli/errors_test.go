package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestSourceMapUpload sends a build's source maps, named after the files the
// website serves, waits when Core is busy and goes on after one is refused.
func TestSourceMapUpload(t *testing.T) {
	uploadPause = time.Millisecond
	defer func() { uploadPause = 5 * time.Second }()
	dir := t.TempDir()
	write := func(name, text string) {
		p := filepath.Join(dir, "dist", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.js", "x")
	write("app.js.map", "{one}")
	write("assets/chunk one.js.map", "{two}")
	write("assets/style.css.map", "{css}")
	secret := filepath.Join(dir, "outside.js.map")
	if err := os.WriteFile(secret, []byte("{outside}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "dist", "link.js.map")); err != nil {
		t.Skip(err)
	}
	var got []string
	busy, refuse, status := 1, "", 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method == "GET" {
			io.WriteString(w, `{"projects":[{"id":"p1","name":"Shop","events":7},{"id":"p2","name":"Twin"},{"id":"p3","name":"twin"}]}`)
			return
		}
		if busy > 0 {
			busy--
			w.WriteHeader(429)
			return
		}
		q := r.URL.Query()
		if q.Get("file") == refuse {
			w.WriteHeader(status)
			io.WriteString(w, `{"error":"This is not a source map"}`)
			return
		}
		got = append(got, r.URL.Path+" "+q.Get("release")+" "+q.Get("file")+" "+string(body))
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": dir + "/cli.json"}
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }}
		code := c.Run(context.Background(), args)
		return code, out.String(), errOut.String()
	}
	dist := filepath.Join(dir, "dist")
	upload := func(more ...string) (int, string, string) {
		return run(append([]string{"errors", "sourcemaps", "upload", dist}, more...)...)
	}
	if code, out, _ := run("errors", "projects"); code != 0 || !strings.Contains(out, "Shop") {
		t.Fatal(code, out)
	}
	if code, out, errOut := upload("--project", "Shop", "--prefix", "shop", "--dry-run"); code != 0 || len(got) != 0 || !strings.Contains(out, "/shop/assets/chunk one.js\n") || !strings.Contains(out, "2 source maps") {
		t.Fatal(code, out, errOut)
	}
	if code, out, errOut := upload("--project", "shop", "--release", "shop@1.4.0"); code != 0 || !strings.Contains(out, "2 of 2") {
		t.Fatal(code, out, errOut)
	}
	if want := []string{"/api/errors/projects/p1/sourcemaps shop@1.4.0 /app.js {one}", "/api/errors/projects/p1/sourcemaps shop@1.4.0 /assets/chunk one.js {two}"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	got, refuse, status = nil, "/app.js", 400
	if code, out, errOut := upload("--project", "p1"); code != 1 || len(got) != 1 || !strings.Contains(errOut, "/app.js: This is not a source map") || !strings.Contains(out, "1 of 2") {
		t.Fatal(code, out, errOut, got)
	}
	got, status = nil, 403
	if code, _, _ := upload("--project", "p1"); code != 1 || len(got) != 0 {
		t.Fatal(code, got)
	}
	for _, args := range [][]string{{}, {"--project", "Twin"}, {"--project", "Nowhere"}} {
		if code, _, errOut := upload(args...); code == 0 || errOut == "" {
			t.Error(args, code, errOut)
		}
	}
}
