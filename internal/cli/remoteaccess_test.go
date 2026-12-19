package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestRemoteFiles: a files command opens an SFTP files session, waits for
// it, uses it and closes it; an upload sends the raw file.
func TestRemoteFiles(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var uploaded []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/api/remote/connections":
			json.NewEncoder(w).Encode(map[string]any{"connections": []map[string]any{
				{"id": "c1", "name": "files", "protocol": "sftp", "environmentId": "e1", "launchable": true},
				{"id": "c2", "name": "shell", "protocol": "ssh", "environmentId": "e1", "launchable": true}}})
		case r.Method == "POST" && r.URL.Path == "/api/terminals":
			json.NewEncoder(w).Encode(map[string]any{"id": "t1", "state": "starting"})
		case r.Method == "GET" && r.URL.Path == "/api/terminals/t1":
			json.NewEncoder(w).Encode(map[string]any{"id": "t1", "state": "running"})
		case r.URL.Path == "/api/remote/files/t1":
			json.NewEncoder(w).Encode(map[string]any{"path": "/home/ops", "entries": []map[string]any{{"name": "notes.txt", "size": 5, "mode": "-rw-r--r--"}}})
		case r.URL.Path == "/api/remote/files/t1/upload":
			uploaded, _ = io.ReadAll(r.Body)
			json.NewEncoder(w).Encode(map[string]any{"bytes": len(uploaded), "sha256": "abc"})
		case r.URL.Path == "/api/remote/files/t1/download":
			w.Write([]byte("hello"))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(dir, "c.json")}
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	if code, out, errs := run("remote", "files", "files", "ls"); code != 0 || !strings.Contains(out, "notes.txt") {
		t.Fatalf("ls %d %q %q", code, out, errs)
	}
	local := filepath.Join(dir, "up.txt")
	os.WriteFile(local, []byte("upload me"), 0o600)
	if code, out, errs := run("remote", "files", "files", "put", local, "/tmp/up.txt"); code != 0 || string(uploaded) != "upload me" || !strings.Contains(out, "9 bytes") {
		t.Fatalf("put %d %q %q %q", code, out, errs, uploaded)
	}
	got := filepath.Join(dir, "got.txt")
	if code, _, errs := run("remote", "files", "files", "get", "/home/ops/notes.txt", "-o", got); code != 0 {
		t.Fatalf("get %d %q", code, errs)
	}
	if b, _ := os.ReadFile(got); string(b) != "hello" {
		t.Fatalf("downloaded %q", b)
	}
	mu.Lock()
	closed := strings.Count(strings.Join(calls, "\n"), "DELETE /api/terminals/t1")
	mu.Unlock()
	if closed != 3 {
		t.Fatalf("each command closes its session: %d closes in %v", closed, calls)
	}
	if code, _, errs := run("remote", "files", "shell", "ls"); code == 0 || !strings.Contains(errs, "not SFTP") {
		t.Fatalf("an SSH connection is not a files connection: %d %q", code, errs)
	}
	// A forward never listens beyond loopback.
	if code, _, errs := run("remote", "forward", "db", "--listen", "0.0.0.0:15432"); code == 0 || !strings.Contains(errs, "loopback") {
		t.Fatalf("forward on every address %d %q", code, errs)
	}
	// Only an IP literal: a name could resolve to another address.
	for _, addr := range []string{"localhost:15432", "evil.example.com:15432"} {
		if code, _, errs := run("remote", "forward", "db", "--listen", addr); code == 0 || !strings.Contains(errs, "loopback IP") {
			t.Fatalf("forward on %s: %d %q", addr, code, errs)
		}
	}
}
