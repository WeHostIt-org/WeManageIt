package worker

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/workers"
)

func TestInsideRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	ok := []string{"main.ts", "lib/util.py", "a/../b.txt", "./c", "deep/er/x.json"}
	for _, name := range ok {
		full, good := inside(dir, name)
		if !good {
			t.Errorf("%q refused", name)
			continue
		}
		if rel, err := filepath.Rel(dir, full); err != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("%q resolved outside: %s", name, full)
		}
	}
	bad := []string{"", ".", "..", "../x", "a/../../x", "/etc/passwd", "../" + filepath.Base(dir) + "x/evil", `\windows\x`}
	// A sibling directory sharing dir's prefix was let through by the old
	// strings.HasPrefix check.
	bad = append(bad, "../"+filepath.Base(dir)+"-sibling/file")
	if runtime.GOOS == "windows" {
		bad = append(bad, `C:\x`, `C:x`, `..\x`, `a\..\..\x`, `\\server\share\x`)
	}
	for _, name := range bad {
		if full, good := inside(dir, name); good {
			t.Errorf("%q accepted as %s", name, full)
		}
	}
}

func TestSecretFileRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sub", "w.secret")
	if s, err := loadSecret(file); err != nil || s != "" {
		t.Fatalf("missing file: %q %v", s, err)
	}
	if err := saveSecret(file, "wms_abc"); err != nil {
		t.Fatal(err)
	}
	if s, err := loadSecret(file); err != nil || s != "wms_abc" {
		t.Fatalf("loaded %q %v", s, err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode())
		}
	}
	t.Setenv("WMI_WORKER_SECRET_FILE", "")
	a := defaultSecretFile(Options{URL: "https://core-a", Name: "../w1"})
	b := defaultSecretFile(Options{URL: "https://core-b", Name: "../w1"})
	if a == b || strings.Contains(filepath.Base(a), "..") || strings.ContainsAny(filepath.Base(a), `/\`) {
		t.Fatalf("default files %q %q", a, b)
	}
	t.Setenv("WMI_WORKER_SECRET_FILE", file)
	if defaultSecretFile(Options{}) != file {
		t.Fatal("WMI_WORKER_SECRET_FILE")
	}
}

// TestWorkerKeepsAndSendsSecret checks the protocol: the first heartbeat
// carries no secret and gets one, which is kept on disk and sent on every
// later request, also by a restarted worker.
func TestWorkerKeepsAndSendsSecret(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+" "+r.Header.Get(workers.SecretHeader))
		first := len(seen) == 1
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer wmw_group" {
			w.WriteHeader(401)
			return
		}
		c := workers.Config{WorkerID: "id1", Group: "g", Concurrency: 1}
		if first {
			c.WorkerSecret = "wms_issued"
		}
		_ = json.NewEncoder(w).Encode(c)
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "w.secret")
	o := Options{URL: srv.URL, Token: "wmw_group", Name: "w1", SecretFile: file, Log: io.Discard}
	w := New(o)
	ctx := context.Background()
	if err := w.heartbeat(ctx); err != nil {
		t.Fatal(err)
	}
	if w.config.WorkerSecret != "" {
		t.Fatal("the secret must not stay in the configuration")
	}
	if s, _ := loadSecret(file); s != "wms_issued" {
		t.Fatalf("kept %q", s)
	}
	if _, err := w.call(ctx, "/worker-api/claim", workers.ClaimInput{WorkerID: "id1"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := New(o).heartbeat(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"/worker-api/heartbeat ", "/worker-api/claim wms_issued", "/worker-api/heartbeat wms_issued"}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Fatalf("requests %q", seen)
	}
}
