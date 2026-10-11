package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// TestBackupRepositoryQueue runs work on one repository one at a time:
// executions wait for the one holding it, say so, give up at the queue
// deadline, and check their policy again after waiting.
func TestBackupRepositoryQueue(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	paths := []string{filepath.Join(src, "app")}
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "shared", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "shared")}, "password": "p"}, 200))
	second := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "second", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "second")}, "password": "p"}, 200))
	var jobSettings map[string]any
	json.Unmarshal(f.call("GET", "/api/jobs/settings", nil, 200), &jobSettings)
	jobSettings["concurrency"] = 4
	f.call("PUT", "/api/jobs/settings", jobSettings, 200)

	var queue struct{ DeadlineSeconds, Version int }
	json.Unmarshal(f.call("GET", "/api/backup-repositories/settings", nil, 200), &queue)
	if queue.DeadlineSeconds != 3600 {
		t.Fatalf("default deadline %+v", queue)
	}
	f.call("PUT", "/api/backup-repositories/settings", map[string]any{"deadlineSeconds": 2, "version": queue.Version}, 400)

	// A pre hook keeps the slow policy on the repository for a while.
	slowBody := func(sleep string, version int) map[string]any {
		return map[string]any{"name": "slow", "environmentId": f.server, "enabled": true, "version": version,
			"sources":      []map[string]any{{"name": "files", "kind": "path", "paths": paths}},
			"destinations": []map[string]string{{"repositoryId": repo}},
			"hooks":        []map[string]any{{"name": "hold", "phase": "pre", "command": os.Args[0], "args": []string{"-test.run=^TestBackupPolicyHelperProcess$"}, "timeout": 120, "onFailure": "fail"}},
			"env":          map[string]string{"BACKUP_HELPER": "1", "HELPER_SLEEP": sleep}}
	}
	slow := idFrom(f.call("POST", "/api/backup-policies", slowBody("5s", 0), 200))
	quick := f.policy("quick", paths, repo)
	type job struct{ ID, Label, State, Reason string }
	type repoView struct {
		Name   string
		Active *job
		Queue  []job
	}
	shared := func() repoView {
		var repos []repoView
		json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
		for _, r := range repos {
			if r.Name == "shared" {
				return r
			}
		}
		return repoView{}
	}
	until := func(what string, ok func(repoView) bool) {
		t.Helper()
		for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(100 * time.Millisecond) {
			if ok(shared()) {
				return
			}
		}
		t.Fatalf("%s: %+v", what, shared())
	}

	slowJob := f.call("POST", "/api/backup-policies/"+slow+"/run", nil, 202)
	until("slow holds the repository", func(r repoView) bool { return r.Active != nil && r.Active.Label == "Back up slow" })
	measureJob := f.call("POST", "/api/backup-repositories/"+repo+"/measure", map[string]any{"environmentId": f.server}, 202)
	quickJob := f.call("POST", "/api/backup-policies/"+quick+"/run", nil, 202)
	until("both wait for slow", func(r repoView) bool {
		return len(r.Queue) == 2 && r.Queue[0].Reason == "Waiting for Back up slow" && r.Queue[1].Reason == "Waiting for Back up slow"
	})
	// While quick waits, it gains a second repository.
	f.call("PUT", "/api/backup-policies/"+quick, map[string]any{"name": "quick", "environmentId": f.server, "enabled": true, "version": 1,
		"sources":      []map[string]any{{"name": "files", "kind": "path", "paths": paths}},
		"destinations": []map[string]string{{"repositoryId": repo}, {"repositoryId": second}}}, 200)
	if state, output := f.wait(slowJob); state != "succeeded" {
		t.Fatalf("slow %s:\n%s", state, output)
	}
	state, output := f.wait(measureJob)
	if state != "succeeded" || !strings.Contains(output, "Waiting for Back up slow to finish with the repository shared") {
		t.Fatalf("measure %s:\n%s", state, output)
	}
	state, output = f.wait(quickJob)
	if state != "succeeded" || !strings.Contains(output, "Waiting for Back up slow") || !strings.Contains(output, "holding the new ones too") ||
		!strings.Contains(output, "(version 1, now 2)") || !strings.Contains(output, "to shared, second") {
		t.Fatalf("quick %s:\n%s", state, output)
	}
	until("the queue is empty", func(r repoView) bool { return r.Active == nil && len(r.Queue) == 0 })

	// At the deadline a waiting run gives up, and its policy says why.
	json.Unmarshal(f.call("GET", "/api/backup-repositories/settings", nil, 200), &queue)
	f.call("PUT", "/api/backup-repositories/settings", map[string]any{"deadlineSeconds": 5, "version": queue.Version}, 200)
	f.call("PUT", "/api/backup-policies/"+slow, slowBody("12s", 1), 200)
	slowJob = f.call("POST", "/api/backup-policies/"+slow+"/run", nil, 202)
	until("slow holds the repository again", func(r repoView) bool { return r.Active != nil && r.Active.Label == "Back up slow" })
	state, output = f.wait(f.call("POST", "/api/backup-policies/"+quick+"/run", nil, 202))
	if state != "failed" || !strings.Contains(output, "Waited 5s for the repository shared, which Back up slow is still using") {
		t.Fatalf("deadline %s:\n%s", state, output)
	}
	var detail struct {
		Runs []struct{ Status, Error string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-policies/"+quick, nil, 200), &detail)
	if len(detail.Runs) == 0 || detail.Runs[0].Status != "failed" || !strings.Contains(detail.Runs[0].Error, "Waited 5s") {
		t.Fatalf("history %+v", detail.Runs)
	}
	f.wait(slowJob)
}

// TestBackupInterruptedRecovery tries a backup interrupted by a lost
// connection to its server again after the server reconnects, when its
// policy opts in, and otherwise fails it as interrupted.
func TestBackupInterruptedRecovery(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	body := func(name, sleep string, recovery map[string]any, version int) map[string]any {
		b := map[string]any{"name": name, "environmentId": f.server, "enabled": true, "version": version,
			"sources":      []map[string]any{{"name": "files", "kind": "path", "paths": []string{filepath.Join(src, "app")}}},
			"destinations": []map[string]string{{"repositoryId": repo}},
			"hooks":        []map[string]any{{"name": "hold", "phase": "pre", "command": os.Args[0], "args": []string{"-test.run=^TestBackupPolicyHelperProcess$"}, "timeout": 120, "onFailure": "fail"}},
			"env":          map[string]string{"BACKUP_HELPER": "1", "HELPER_SLEEP": sleep}}
		if recovery != nil {
			b["recovery"] = recovery
		}
		return b
	}
	for _, bad := range []map[string]any{{"attempts": 0, "waitMinutes": 5}, {"attempts": 6, "waitMinutes": 5}, {"attempts": 1, "waitMinutes": 0}} {
		f.call("POST", "/api/backup-policies", body("bad", "0s", bad, 0), 400)
	}
	resilient := idFrom(f.call("POST", "/api/backup-policies", body("resilient", "60s", map[string]any{"attempts": 1, "waitMinutes": 5}, 0), 200))
	plain := idFrom(f.call("POST", "/api/backup-policies", body("plain", "60s", nil, 0), 200))
	output := func(accepted []byte) string {
		var j struct{ Output string }
		json.Unmarshal(f.call("GET", "/api/jobs/"+idFrom(accepted), nil, 200), &j)
		return j.Output
	}
	until := func(accepted []byte, text string) {
		t.Helper()
		for start := time.Now(); time.Since(start) < 90*time.Second; time.Sleep(200 * time.Millisecond) {
			if strings.Contains(output(accepted), text) {
				return
			}
		}
		t.Fatalf("no %q in:\n%s", text, output(accepted))
	}
	// The server goes away mid-backup: Core notices once it stops checking in.
	lose := func() {
		f.stopAgent()
		if _, err := f.db.Exec(f.ctx, `UPDATE agents SET last_seen=now()-interval '5 minutes'`); err != nil {
			t.Fatal(err)
		}
	}

	job := f.call("POST", "/api/backup-policies/"+resilient+"/run", nil, 202)
	until(job, "Running the pre hook hold")
	lose()
	until(job, "Waiting up to 5m0s for storage-01 to reconnect, then trying again (attempt 2 of 2)")
	// The next attempt uses the policy as it is then.
	f.call("PUT", "/api/backup-policies/"+resilient, body("resilient", "0s", map[string]any{"attempts": 1, "waitMinutes": 5}, 1), 200)
	f.startAgent()
	state, out := f.wait(job)
	if state != "succeeded" || !strings.Contains(out, "The connection to storage-01 was lost during the backup") || !strings.Contains(out, "storage-01 reconnected") {
		t.Fatalf("resilient %s:\n%s", state, out)
	}
	var detail struct {
		Runs []struct{ Status, Error string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-policies/"+resilient, nil, 200), &detail)
	if len(detail.Runs) != 2 || detail.Runs[0].Status != "succeeded" || detail.Runs[1].Status != "interrupted" {
		t.Fatalf("history %+v", detail.Runs)
	}

	// Without recovery an interrupted backup fails, and is not tried again.
	job = f.call("POST", "/api/backup-policies/"+plain+"/run", nil, 202)
	until(job, "Running the pre hook hold")
	lose()
	state, out = f.wait(job)
	if state != "failed" || !strings.Contains(out, "The connection to storage-01 was lost during the backup") || strings.Contains(out, "trying again") {
		t.Fatalf("plain %s:\n%s", state, out)
	}
	json.Unmarshal(f.call("GET", "/api/backup-policies/"+plain, nil, 200), &detail)
	if len(detail.Runs) != 1 || detail.Runs[0].Status != "interrupted" {
		t.Fatalf("plain history %+v", detail.Runs)
	}
	f.startAgent()
}
