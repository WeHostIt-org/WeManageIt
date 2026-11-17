package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostResultRequiresConfiguredRoot(t *testing.T) {
	status, body := hostResult("", "list", "/")
	if status != 403 || !strings.Contains(string(body), "-host-root") {
		t.Fatalf("host access must be disabled by default: %d %s", status, body)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "motd"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	status, body = hostResult(root, "read", "/motd")
	var file struct {
		Name    string
		Content []byte
	}
	if status != 200 || json.Unmarshal(body, &file) != nil || file.Name != "motd" || string(file.Content) != "hello" {
		t.Fatalf("read failed: %d %s", status, body)
	}
	if status, body = hostResult(root, "read", "relative"); status != 400 || !strings.Contains(string(body), "absolute") {
		t.Fatalf("relative paths must be rejected: %d %s", status, body)
	}
	if status, _ = hostResult(root, "delete", "/motd"); status != 400 {
		t.Fatal("only read operations are supported")
	}
	if status, _ = hostResult(filepath.Join(root, "missing"), "list", "/"); status != 503 {
		t.Fatal("a missing host root must be reported")
	}
}

func TestHostRootMustBeAbsolute(t *testing.T) {
	dir := t.TempDir()
	_, err := New(Config{Core: "https://core.example", Socket: filepath.Join(dir, "docker.sock"), StateFile: filepath.Join(dir, "identity.json"), HostRoot: "host"})
	if err == nil {
		t.Fatal("relative host root accepted")
	}
}

func TestOwnFilesAreHostPaths(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		p, want string
		ok      bool
	}{
		{filepath.Join(root, "var", "lib", "x", "identity.json"), "/var/lib/x/identity.json", true},
		{root, "/", true},
		{filepath.Join(filepath.Dir(root), "elsewhere"), "", false},
		{"", "", false},
		{"relative", "", false},
	} {
		got, ok := hostPathOf(root, tc.p)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("%q: %q %v", tc.p, got, ok)
		}
	}
}
