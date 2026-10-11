package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupRecoveryHandlers applies a policy's retention after its runs,
// checks a repository's integrity and restores from it, each as an
// execution with its output.
func TestBackupRecoveryHandlers(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	body := map[string]any{"name": "kept", "environmentId": f.server, "enabled": true,
		"sources":      []map[string]any{{"name": "files", "kind": "path", "paths": []string{filepath.Join(src, "app")}}},
		"destinations": []map[string]string{{"repositoryId": repo}}}
	body["retention"] = map[string]any{"last": -1}
	f.call("POST", "/api/backup-policies", body, 400)
	body["retention"] = map[string]any{"last": 1, "prune": true}
	policy := idFrom(f.call("POST", "/api/backup-policies", body, 200))
	var saved struct{ Retention map[string]any }
	json.Unmarshal(f.call("GET", "/api/backup-policies/"+policy, nil, 200), &saved)
	if saved.Retention["last"] != float64(1) || saved.Retention["prune"] != true {
		t.Fatalf("retention %v", saved.Retention)
	}
	for i := range 2 {
		os.WriteFile(filepath.Join(src, "app", "config.yml"), []byte(strings.Repeat("setting: 2\n", i+1)), 0600)
		state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
		if state != "succeeded" || !strings.Contains(output, "primary: retention kept 1 snapshots and forgot "+[]string{"0.", "1, pruned."}[i]) {
			t.Fatalf("run %d %s:\n%s", i, state, output)
		}
	}
	// The forgotten snapshot leaves the catalog.
	f.call("POST", "/api/backup-repositories/"+repo+"/import", map[string]any{"environmentId": f.server}, 200)
	var repos []struct{ Snapshots int }
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].Snapshots != 1 {
		t.Fatalf("catalog %+v", repos)
	}

	state, output := f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/verify", map[string]any{"environmentId": f.server}, 202))
	if state != "succeeded" || !strings.Contains(output, "primary has no errors") {
		t.Fatalf("verify %s:\n%s", state, output)
	}

	// Restore the source directory of the latest snapshot.
	tree := filepath.ToSlash(filepath.Join(src, "app"))
	if vol := filepath.VolumeName(src); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	target := filepath.Join(f.dir, "restored")
	for _, bad := range []map[string]any{
		{"environmentId": f.server, "snapshot": "../x", "target": target},
		{"environmentId": f.server, "target": "relative/dir"},
		{"environmentId": f.server, "target": target, "path": "/a/../b"},
		{"environmentId": "nope", "target": target},
	} {
		f.call("POST", "/api/backup-repositories/"+repo+"/restore", bad, 400)
	}
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/restore", map[string]any{"environmentId": f.server, "path": tree, "target": target}, 202))
	if state != "succeeded" || !strings.Contains(output, "Restored 1 files") {
		t.Fatalf("restore %s:\n%s", state, output)
	}
	if b, err := os.ReadFile(filepath.Join(target, "config.yml")); err != nil || string(b) != strings.Repeat("setting: 2\n", 2) {
		t.Fatalf("restored %q %v", b, err)
	}
	// A directory that is not empty is refused, and the execution says why.
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/restore", map[string]any{"environmentId": f.server, "snapshot": "latest", "target": target}, 202))
	if state != "failed" || !strings.Contains(output, "is not empty") {
		t.Fatalf("restore into a full directory %s:\n%s", state, output)
	}

	// Damage is reported with what to do.
	packs, _ := filepath.Glob(filepath.Join(f.dir, "primary", "data", "*", "*"))
	for _, p := range packs {
		os.Remove(p)
	}
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/verify", map[string]any{"environmentId": f.server}, 202))
	if state != "failed" || !strings.Contains(output, "restic repair index") {
		t.Fatalf("verify after damage %s:\n%s", state, output)
	}
}
