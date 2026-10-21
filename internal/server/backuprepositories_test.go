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
	other := filepath.Join(f.dir, "other")
	if out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + other, "RESTIC_PASSWORD=its-own"}, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	repo := func(name, path, password string) string {
		return idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": name, "kind": "local", "config": map[string]any{"path": path}, "password": password}, 200))
	}
	ready := repo("ready", existing, "right")
	empty := repo("empty", filepath.Join(f.dir, "empty"), "new")
	wrong := repo("wrong", other, "not-it")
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

// TestBackupRepositorySecrets takes a repository's password and a variable
// from shared values, never shows them, and refuses a second record of the
// same repository.
func TestBackupRepositorySecrets(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	path := filepath.Join(f.dir, "shared-repo")
	f.call("PUT", "/api/stack-values/BACKUP_PASSWORD", map[string]any{"value": "from-shared-config", "secret": true}, 200)
	f.call("PUT", "/api/stack-values/HELPER_VALUE", map[string]any{"value": "shared-variable-value", "secret": true}, 200)
	for _, bad := range []map[string]any{
		{"name": "x", "kind": "local", "config": map[string]any{"path": path}, "passwordSecret": "MISSING"},
		{"name": "x", "kind": "local", "config": map[string]any{"path": path}, "passwordSecret": "BACKUP_PASSWORD", "sharedEnv": map[string]string{"X": "HELPER_VALUE"}, "env": map[string]string{"X": "inline"}},
		{"name": "x", "kind": "local", "config": map[string]any{"path": path}, "passwordSecret": "BACKUP_PASSWORD", "sharedEnv": map[string]string{"RESTIC_PASSWORD": "HELPER_VALUE"}},
		// Variables the local backend does not use are refused (an allow-list per backend).
		{"name": "x", "kind": "local", "config": map[string]any{"path": path}, "passwordSecret": "BACKUP_PASSWORD", "sharedEnv": map[string]string{"HELPER_VALUE": "HELPER_VALUE"}},
		{"name": "x", "kind": "local", "config": map[string]any{"path": path}},
	} {
		f.call("POST", "/api/backup-repositories", bad, 400)
	}
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "shared", "kind": "local", "config": map[string]any{"path": path},
		"passwordSecret": "BACKUP_PASSWORD", "sharedEnv": map[string]string{"NO_PROXY": "HELPER_VALUE"}}, 200))
	// S3 keys can come from shared values too.
	f.call("POST", "/api/backup-repositories", map[string]any{"name": "s3-shared", "kind": "s3", "config": map[string]any{"provider": "aws", "bucket": "company-backups"},
		"passwordSecret": "BACKUP_PASSWORD", "sharedEnv": map[string]string{"AWS_ACCESS_KEY_ID": "HELPER_VALUE", "AWS_SECRET_ACCESS_KEY": "HELPER_VALUE"}}, 200)
	// The same location twice is refused: policies share one record.
	if msg := string(f.call("POST", "/api/backup-repositories", map[string]any{"name": "again", "kind": "restic", "url": path + "/", "password": "p"}, 409)); !strings.Contains(msg, "shared is already this location") {
		t.Fatal(msg)
	}
	listed := string(f.call("GET", "/api/backup-repositories", nil, 200))
	if strings.Contains(listed, "from-shared-config") || strings.Contains(listed, "shared-variable-value") || !strings.Contains(listed, `"passwordSecret":"BACKUP_PASSWORD"`) {
		t.Fatalf("listed %s", listed)
	}
	policy := f.policy("with-shared", []string{filepath.Join(src, "app")}, repo)
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" || strings.Contains(output, "from-shared-config") {
		t.Fatalf("%s:\n%s", state, output)
	}
	if out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + path, "RESTIC_PASSWORD=from-shared-config"}, "ls", "latest"); err != nil || !strings.Contains(out, "config.yml") {
		t.Fatalf("snapshot: %v\n%s", err, out)
	}
	// Switching to an inline password needs one.
	f.call("PUT", "/api/backup-repositories/"+repo, map[string]any{"name": "shared", "kind": "local", "config": map[string]any{"path": path}, "version": 1}, 400)
	f.call("PUT", "/api/backup-repositories/"+repo, map[string]any{"name": "shared", "kind": "local", "config": map[string]any{"path": path}, "password": "from-shared-config", "version": 1}, 200)
}

// TestBackupRepositoryImport imports a repository another tool wrote, with
// its history, from the agent's server, and keeps its provenance.
func TestBackupRepositoryImport(t *testing.T) {
	f := newBackupFixture(t)
	legacy := filepath.Join(f.dir, "legacy")
	data := f.files(map[string]string{"old/a.txt": "a", "old/b.txt": "b"})
	env := []string{"RESTIC_REPOSITORY=" + legacy, "RESTIC_PASSWORD=legacy-password"}
	for _, args := range [][]string{{"init"}, {"backup", "--host", "legacy-server", "--tag", "nightly", filepath.Join(data, "old")},
		{"backup", "--host", "legacy-server", "--tag", "weekly", filepath.Join(data, "old", "a.txt")}} {
		if out, err := f.resticCmd(env, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "legacy", "kind": "local", "config": map[string]any{"path": legacy}, "password": "legacy-password"}, 200))
	f.call("POST", "/api/backup-repositories/"+repo+"/import", map[string]any{"environmentId": "not-a-server"}, 400)
	var res struct {
		Snapshots, Added int
		Hosts            []string
	}
	json.Unmarshal(f.call("POST", "/api/backup-repositories/"+repo+"/import", map[string]any{"environmentId": f.server}, 200), &res)
	if res.Snapshots != 2 || res.Added != 2 || len(res.Hosts) != 1 || res.Hosts[0] != "legacy-server" {
		t.Fatalf("import %+v", res)
	}
	// Importing again adds nothing.
	json.Unmarshal(f.call("POST", "/api/backup-repositories/"+repo+"/import", map[string]any{"environmentId": f.server}, 200), &res)
	if res.Added != 0 {
		t.Fatalf("reimport %+v", res)
	}
	var repos []struct {
		Snapshots  int
		ImportedBy string
		ImportedAt *string
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].Snapshots != 2 || repos[0].ImportedBy != "backup-admin" || repos[0].ImportedAt == nil {
		t.Fatalf("repositories %+v", repos)
	}
	var host, provenance, by, tags string
	var bytes int64
	if err := f.db.QueryRow(f.ctx, `SELECT host,provenance,recorded_by,tags::text,bytes FROM backup_snapshots WHERE tags ? 'nightly'`).Scan(&host, &provenance, &by, &tags, &bytes); err != nil {
		t.Fatal(err)
	}
	if host != "legacy-server" || provenance != "imported" || by != "backup-admin" || bytes == 0 {
		t.Fatalf("catalog row %s %s %s %s %d", host, provenance, by, tags, bytes)
	}
	// A wrong password says so instead of importing nothing.
	wrong := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "legacy-wrong", "kind": "restic", "url": legacy + "/../legacy", "password": "nope"}, 200))
	if msg := string(f.call("POST", "/api/backup-repositories/"+wrong+"/import", map[string]any{"environmentId": f.server}, 400)); !strings.Contains(msg, "Could not list") {
		t.Fatal(msg)
	}
}

// TestBackupRepositoryMeasure measures a repository's stored size as
// maintenance, and shows the maintenance while it waits.
func TestBackupRepositoryMeasure(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/a.bin": strings.Repeat("abcdefgh", 4096), "app/b.bin": strings.Repeat("abcdefgh", 4096)})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "measured", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "measured")}, "password": "p"}, 200))
	policy := f.policy("measure-me", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	type repoView struct {
		Policies int
		Size     *struct {
			Bytes, Uncompressed int64
			Snapshots           int
			Server              string
		}
		Active *struct{ ID, Label, State string }
	}
	get := func() repoView {
		var repos []repoView
		json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
		return repos[0]
	}
	if r := get(); r.Size != nil || r.Policies != 1 {
		t.Fatalf("before measuring %+v", r)
	}
	// While the queue is paused the measurement waits, and shows.
	var settings map[string]any
	json.Unmarshal(f.call("GET", "/api/jobs/settings", nil, 200), &settings)
	settings["paused"] = true
	f.call("PUT", "/api/jobs/settings", settings, 200)
	f.call("POST", "/api/backup-repositories/"+repo+"/measure", map[string]any{"environmentId": "nope"}, 400)
	job := f.call("POST", "/api/backup-repositories/"+repo+"/measure", map[string]any{"environmentId": f.server}, 202)
	if r := get(); r.Active == nil || r.Active.State != "pending" || r.Active.Label != "Measure measured" {
		t.Fatalf("active %+v", r.Active)
	}
	settings["paused"] = false
	f.call("PUT", "/api/jobs/settings", settings, 200)
	state, output := f.wait(job)
	if state != "succeeded" || !strings.Contains(output, "in 1 snapshots") {
		t.Fatalf("%s:\n%s", state, output)
	}
	r := get()
	// Two identical files deduplicate: far less is stored than was read.
	if r.Size == nil || r.Size.Snapshots != 1 || r.Size.Bytes <= 0 || r.Size.Bytes >= 2*32768 || r.Size.Server != "storage-01" || r.Active != nil {
		t.Fatalf("measured %+v", r)
	}
}

func TestBackupRepositoryImmutability(t *testing.T) {
	f := newBackupFixture(t)
	f.call("POST", "/api/backup-repositories", map[string]any{"name": "x", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "x")}, "password": "p", "immutability": "forever"}, 400)
	locked := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "locked", "kind": "s3",
		"config": map[string]any{"provider": "aws", "bucket": "worm-backups"}, "password": "p", "immutability": "object-lock",
		"env": map[string]string{"AWS_ACCESS_KEY_ID": "id", "AWS_SECRET_ACCESS_KEY": "key"}}, 200))
	f.call("POST", "/api/backup-repositories", map[string]any{"name": "vault", "kind": "rest",
		"config": map[string]any{"url": "https://vault.example.org/", "appendOnly": true}, "password": "p",
		"env": map[string]string{"RESTIC_REST_USERNAME": "u", "RESTIC_REST_PASSWORD": "pw"}}, 200)
	plain := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "plain", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "plain")}, "password": "p"}, 200))
	list := func() map[string]string {
		var repos []struct{ Name, Immutability string }
		json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
		out := map[string]string{}
		for _, r := range repos {
			out[r.Name] = r.Immutability
		}
		return out
	}
	if got := list(); got["locked"] != "object-lock" || got["vault"] != "append-only" || got["plain"] != "" {
		t.Fatalf("immutability %v", got)
	}
	// Changing it takes effect; maintenance that does not delete still runs.
	f.call("PUT", "/api/backup-repositories/"+plain, map[string]any{"name": "plain", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "plain")}, "immutability": "append-only", "version": 1}, 200)
	if got := list(); got["plain"] != "append-only" {
		t.Fatalf("after update %v", got)
	}
	f.call("POST", "/api/backup-repositories/"+locked+"/measure", map[string]any{"environmentId": f.server}, 202)
}
