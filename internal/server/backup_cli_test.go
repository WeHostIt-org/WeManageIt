package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/cli"
)

// TestBackupCLI administers backups from the command line through Core's
// API, with real restic through the agent: policies, a backup, snapshots,
// an integrity check, a restore and the repository's keys.
func TestBackupCLI(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"cli/app.conf": "mode: cli\n"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "cli-repo", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "cli-repo")}, "password": "p"}, 200))
	f.policy("cli-policy", []string{filepath.Join(src, "cli")}, repo)
	var key struct{ Key string }
	json.Unmarshal(f.call("POST", "/api/me/api-keys", map[string]any{"name": "cli", "role": "admin", "days": 1}, 201), &key)
	env := map[string]string{"WMI_URL": f.srv.URL, "WMI_API_KEY": key.Key, "WMI_CA_FILE": filepath.Join(f.dir, "ca.pem"), "WMI_CONFIG": filepath.Join(t.TempDir(), "cli.json")}
	wmi := func(code int, contains string, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }, PollInterval: 100 * time.Millisecond}
		got := c.Run(f.ctx, args)
		out := stdout.String() + stderr.String()
		if got != code || !strings.Contains(out, contains) {
			t.Fatalf("wmi %v: exit %d (want %d), output lacks %q:\n%s", args, got, code, contains, out)
		}
		return out
	}
	wmi(0, "cli-policy", "backup-policies", "list")
	wmi(0, "Backup complete.", "backup-policies", "run", "cli-policy")
	wmi(0, "cli-repo", "repositories", "list")
	wmi(0, "storage-01", "repositories", "snapshots", "cli-repo")
	wmi(2, "--server", "repositories", "verify", "cli-repo")
	wmi(0, "cli-repo has no errors", "repositories", "verify", "cli-repo", "--server", "storage-01")
	tree := filepath.ToSlash(filepath.Join(src, "cli"))
	if vol := filepath.VolumeName(src); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	target := filepath.Join(f.dir, "cli-restored")
	wmi(2, "--target", "repositories", "restore", "cli-repo", "--server", "storage-01")
	wmi(0, "Restored 1 files", "repositories", "restore", "cli-repo", "--server", "storage-01", "--target", target, "--path", tree)
	if b, err := os.ReadFile(filepath.Join(target, "app.conf")); err != nil || string(b) != "mode: cli\n" {
		t.Fatalf("restored %q %v", b, err)
	}
	wmi(0, "in use", "repositories", "keys", "cli-repo", "--server", "storage-01")
	wmi(1, "no backup policy named", "backup-policies", "run", "no-such-policy")
}
