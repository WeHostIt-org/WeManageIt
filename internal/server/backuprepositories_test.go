package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupRepositoryChecks tests repositories from a server: ready,
// uninitialized, wrong-password and unreachable, for saved repositories and
// ones being edited; policies refuse repositories that cannot be opened and
// note empty ones; and disabled repositories are left out of runs.
func TestBackupRepositoryChecks(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	existing := filepath.Join(f.dir, "existing")
	if out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + existing, "RESTIC_PASSWORD=right"}, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	repo := func(name, path, password string) string {
		return idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": name, "kind": "local", "config": map[string]any{"path": path}, "password": password}, 200))
	}
	ready := repo("ready", existing, "right")
	empty := repo("empty", filepath.Join(f.dir, "empty"), "new")
	wrong := repo("wrong", existing, "not-it")
	type check struct{ State, Message, Server string }
	test := func(body map[string]any) check {
		var c check
		body["environmentId"] = f.server
		json.Unmarshal(f.call("POST", "/api/backup-repositories/test", body, 200), &c)
		return c
	}
	for id, want := range map[string]string{ready: "ready", empty: "uninitialized", wrong: "wrong-password"} {
		if c := test(map[string]any{"id": id}); c.State != want || c.Server != "storage-01" {
			t.Fatalf("%s: %+v, want %s", id, c, want)
		}
	}
	// Testing does not create anything.
	if c := test(map[string]any{"id": empty}); c.State != "uninitialized" {
		t.Fatalf("the test created the repository: %+v", c)
	}
	// An unsaved edit, with the saved password: the corrected path opens.
	if c := test(map[string]any{"id": wrong, "repository": map[string]any{"name": "wrong", "kind": "local", "config": map[string]any{"path": existing}, "password": "right"}}); c.State != "ready" {
		t.Fatalf("draft %+v", c)
	}
	if c := test(map[string]any{"repository": map[string]any{"name": "x", "kind": "s3", "config": map[string]any{"provider": "minio", "endpoint": "http://127.0.0.1:1", "bucket": "nothing"},
		"password": "p", "env": map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}}}); c.State != "unreachable" || c.Message == "" {
		t.Fatalf("unreachable %+v", c)
	}
	f.call("POST", "/api/backup-repositories/test", map[string]any{"repository": map[string]any{"name": "x", "kind": "local", "config": map[string]any{"path": existing}}, "environmentId": f.server}, 400)
	var repos []struct {
		Name  string
		Check *check
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	for _, r := range repos {
		if r.Check == nil {
			t.Fatalf("no saved check for %s", r.Name)
		}
	}

	// Policies refuse a repository whose password is wrong, and note an
	// empty one.
	body := map[string]any{"name": "nightly", "environmentId": f.server, "enabled": true, "sources": []map[string]any{{"name": "files", "kind": "path", "paths": []string{filepath.Join(src, "app")}}}}
	body["destinations"] = []map[string]string{{"repositoryId": ready}, {"repositoryId": wrong}}
	if msg := string(f.call("POST", "/api/backup-policies", body, 400)); !strings.Contains(msg, "password does not open it") {
		t.Fatal(msg)
	}
	body["destinations"] = []map[string]string{{"repositoryId": ready}, {"repositoryId": empty}}
	var saved struct {
		ID       string
		Warnings []string
	}
	json.Unmarshal(f.call("POST", "/api/backup-policies", body, 200), &saved)
	if len(saved.Warnings) != 1 || !strings.Contains(saved.Warnings[0], "empty is empty") {
		t.Fatalf("warnings %v", saved.Warnings)
	}

	// A disabled repository is left out of runs (and of checks).
	f.call("PUT", "/api/backup-repositories/"+empty, map[string]any{"name": "empty", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "empty")}, "enabled": false, "version": 1}, 200)
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+saved.ID+"/run", nil, 202))
	if state != "succeeded" || !strings.Contains(output, "Disabled repositories left out: empty.") || strings.Contains(output, "Opening repository empty") {
		t.Fatalf("%s:\n%s", state, output)
	}
	f.call("PUT", "/api/backup-repositories/"+ready, map[string]any{"name": "ready", "kind": "local", "config": map[string]any{"path": existing}, "enabled": false, "version": 1}, 200)
	state, output = f.wait(f.call("POST", "/api/backup-policies/"+saved.ID+"/run", nil, 202))
	if state != "failed" || !strings.Contains(output, "Every repository of this policy is disabled") {
		t.Fatalf("%s:\n%s", state, output)
	}
}
