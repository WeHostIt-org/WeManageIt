package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agent"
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
	// Both report to a health check: an interruption that recovers must not
	// fail it, nor succeed it early.
	hc, pings := fakeHealthchecks(t)
	f.call("PUT", "/api/backup-policies/"+resilient+"/healthcheck", map[string]string{"url": hc.URL + "/resilient"}, 200)
	f.call("PUT", "/api/backup-policies/"+plain+"/healthcheck", map[string]string{"url": hc.URL + "/plain"}, 200)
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
	if got := pings("/resilient"); strings.Join(got, ",") != "start,log,success" {
		t.Fatalf("resilient pings %v", got)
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
	if got := pings("/plain"); strings.Join(got, ",") != "start,fail" {
		t.Fatalf("plain pings %v", got)
	}
	f.startAgent()
}

// TestBackupCatalogSync keeps the snapshot catalog matching repositories:
// after runs, on request for one or every enabled repository, and
// periodically, without changing the repositories.
func TestBackupCatalogSync(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1", "other/notes.txt": "elsewhere"})
	path := filepath.Join(f.dir, "primary")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": path}, "password": "p"}, 200))
	f.call("POST", "/api/backup-repositories", map[string]any{"name": "orphan", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "orphan")}, "password": "p"}, 200)
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" || !strings.Contains(output, "Catalog of primary: 1 snapshots, 1 from this run.") {
		t.Fatalf("run %s:\n%s", state, output)
	}
	catalog := func() map[string]string {
		rows, err := f.db.Query(f.ctx, `SELECT snapshot,provenance||'/'||recorded_by||'/'||(run_id IS NOT NULL) FROM backup_snapshots WHERE repository_id::text=$1`, repo)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var id, what string
			rows.Scan(&id, &what)
			out[id] = what
		}
		return out
	}
	if c := catalog(); len(c) != 1 {
		t.Fatalf("after the run %v", c)
	} else {
		for _, what := range c {
			if what != "backup//true" {
				t.Fatalf("run snapshot %v", c)
			}
		}
	}

	// A snapshot made elsewhere is added; one forgotten elsewhere is removed.
	env := []string{"RESTIC_REPOSITORY=" + path, "RESTIC_PASSWORD=p"}
	if out, err := f.resticCmd(env, "backup", "--host", "laptop", filepath.Join(src, "other")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/sync", map[string]any{"environmentId": f.server}, 202))
	if state != "succeeded" || !strings.Contains(output, "Catalog of primary: 2 snapshots, 1 made elsewhere added.") {
		t.Fatalf("sync %s:\n%s", state, output)
	}
	c := catalog()
	external := ""
	for id, what := range c {
		if what == "imported/backup-admin/false" {
			external = id
		}
	}
	if len(c) != 2 || external == "" {
		t.Fatalf("after sync %v", c)
	}
	if out, err := f.resticCmd(env, "forget", external); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/sync", map[string]any{"environmentId": f.server}, 202))
	if state != "succeeded" || !strings.Contains(output, "1 no longer there removed") || len(catalog()) != 1 {
		t.Fatalf("sync after forget %s:\n%s\n%v", state, output, catalog())
	}
	var repos []struct {
		Name      string
		SyncedAt  *time.Time
		SyncError string
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[1].Name != "primary" || repos[1].SyncedAt == nil {
		t.Fatalf("synced %+v", repos)
	}

	// Every enabled repository, at once: those with no server are skipped.
	var all struct {
		Queued  []string
		Skipped []struct{ Name, Reason string }
	}
	json.Unmarshal(f.call("POST", "/api/backup-repositories/sync", nil, 202), &all)
	if len(all.Queued) != 1 || all.Queued[0] != "primary" || len(all.Skipped) != 1 || all.Skipped[0].Name != "orphan" || !strings.Contains(all.Skipped[0].Reason, "No server to read it from") {
		t.Fatalf("sync all %+v", all)
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].Name != "orphan" || !strings.Contains(repos[0].SyncError, "No server") {
		t.Fatalf("orphan %+v", repos[0])
	}

	// Periodically, as the administrator who turned it on.
	var settings map[string]any
	json.Unmarshal(f.call("GET", "/api/backup-repositories/settings", nil, 200), &settings)
	settings["syncHours"] = 200
	f.call("PUT", "/api/backup-repositories/settings", settings, 400)
	settings["syncHours"] = 6
	f.call("PUT", "/api/backup-repositories/settings", settings, 200)
	for start := time.Now(); ; time.Sleep(100 * time.Millisecond) {
		// One read: a job that starts between two reads would be in neither.
		var listed struct{ Items []struct{ State string } }
		json.Unmarshal(f.call("GET", "/api/jobs?kind=backup.maintenance", nil, 200), &listed)
		unfinished := 0
		for _, j := range listed.Items {
			if j.State == "pending" || j.State == "running" {
				unfinished++
			}
		}
		if unfinished == 0 {
			break
		}
		if time.Since(start) > time.Minute {
			t.Fatal("sync all did not finish")
		}
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE backup_repositories SET synced_at=now()-interval '7 hours' WHERE name='primary'`); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { defer close(done); f.app.Policies.Run(ctx) }()
	defer func() { stop(); <-done }()
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		var listed struct {
			Items []struct{ Label, Actor, State string }
		}
		json.Unmarshal(f.call("GET", "/api/jobs?kind=backup.maintenance", nil, 200), &listed)
		n := 0
		for _, j := range listed.Items {
			if j.Label == "Sync catalog of primary" && j.Actor == "backup-admin" && j.State == "succeeded" {
				n++
			}
		}
		// Two manual synchronizations, the one for every repository, and the periodic one.
		if n == 4 {
			break
		}
		if time.Since(start) > time.Minute {
			t.Fatalf("periodic sync: %+v", listed)
		}
	}
}

// TestBackupSnapshotList lists catalog snapshots newest first, filtered
// by policy, repository, host, time and provenance, a page at a time.
func TestBackupSnapshotList(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1", "db/dump.sql": "rows", "laptop/notes.txt": "elsewhere"})
	path := filepath.Join(f.dir, "primary")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": path}, "password": "p"}, 200))
	offsite := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "offsite", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "offsite")}, "password": "p"}, 200))
	app := f.policy("app", []string{filepath.Join(src, "app")}, repo, offsite)
	db := f.policy("db", []string{filepath.Join(src, "db")}, repo)
	for _, p := range []string{app, db, app} {
		if state, output := f.wait(f.call("POST", "/api/backup-policies/"+p+"/run", nil, 202)); state != "succeeded" {
			t.Fatalf("%s:\n%s", state, output)
		}
	}
	if out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + path, "RESTIC_PASSWORD=p"}, "backup", "--host", "laptop", filepath.Join(src, "laptop")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/sync", map[string]any{"environmentId": f.server}, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	type snap struct {
		Snapshot, RepositoryName, Host, PolicyID, PolicyName, Source, RunID, JobID, Provenance, RecordedBy string
		Time                                                                                               time.Time
		Paths, Tags                                                                                        []string
		Bytes, Files                                                                                       int64
	}
	type page struct {
		Items      []snap
		NextCursor string
		Hosts      []string
	}
	list := func(query string) page {
		t.Helper()
		var p page
		json.Unmarshal(f.call("GET", "/api/backup-snapshots"+query, nil, 200), &p)
		return p
	}
	all := list("")
	// app twice to two repositories, db once, and the laptop's.
	if len(all.Items) != 6 || strings.Join(all.Hosts, ",") != "laptop,storage-01" {
		t.Fatalf("all %+v", all)
	}
	for i := 1; i < len(all.Items); i++ {
		if all.Items[i].Time.After(all.Items[i-1].Time) {
			t.Fatal("not newest first")
		}
	}
	for _, s := range all.Items {
		if s.Host == "storage-01" && (s.Provenance != "backup" || s.RunID == "" || s.JobID == "" || s.Source != "files" || len(s.Paths) != 1 || s.Bytes == 0 || s.Files == 0 ||
			!strings.Contains(strings.Join(s.Tags, ","), "wmi:policy:"+s.PolicyID)) {
			t.Fatalf("backup snapshot %+v", s)
		}
		if s.Host == "laptop" && (s.Provenance != "imported" || s.RecordedBy != "backup-admin" || s.RunID != "" || s.PolicyID != "") {
			t.Fatalf("imported snapshot %+v", s)
		}
	}
	for query, want := range map[string]int{
		"?policy=" + app: 4, "?policy=" + db: 1, "?repository=" + offsite: 2, "?repository=" + repo: 4,
		"?host=laptop": 1, "?provenance=imported": 1, "?provenance=backup": 5, "?policy=" + app + "&repository=" + repo: 2,
		"?from=" + all.Items[2].Time.UTC().Format(time.RFC3339): 0, "?to=2000-01-01T00:00:00Z": 0,
	} {
		got := list(query)
		if strings.HasPrefix(query, "?from=") {
			// Whole seconds: at least the newest ones, at most all.
			if len(got.Items) < 1 || len(got.Items) > 6 {
				t.Errorf("%s: %d", query, len(got.Items))
			}
			continue
		}
		if len(got.Items) != want {
			t.Errorf("%s: %d, want %d", query, len(got.Items), want)
		}
	}
	// One at a time, the pages hold every snapshot once, in order.
	seen := []string{}
	cursor := ""
	for range 10 {
		p := list("?limit=2&cursor=" + cursor)
		for _, s := range p.Items {
			seen = append(seen, s.Snapshot+s.RepositoryName)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	want := []string{}
	for _, s := range all.Items {
		want = append(want, s.Snapshot+s.RepositoryName)
	}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("pages %v, want %v", seen, want)
	}
	for _, bad := range []string{"?limit=0", "?limit=500", "?from=yesterday", "?provenance=other", "?cursor=@@"} {
		f.call("GET", "/api/backup-snapshots"+bad, nil, 400)
	}
}

// TestBackupSnapshotRecordRemoval removes a catalog record only when
// confirmed, audits it, and leaves the snapshot in its repository.
func TestBackupSnapshotRecordRemoval(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	path := filepath.Join(f.dir, "primary")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": path}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	type snap struct{ ID, Snapshot, Provenance string }
	list := func() []snap {
		var p struct{ Items []snap }
		json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &p)
		return p.Items
	}
	s := list()[0]
	short := s.Snapshot[:8]
	f.call("DELETE", "/api/backup-snapshots/"+s.ID, map[string]any{}, 400)
	if msg := string(f.call("DELETE", "/api/backup-snapshots/"+s.ID, map[string]any{"confirm": "deadbeef"}, 400)); !strings.Contains(msg, "the snapshot stays in primary") {
		t.Fatal(msg)
	}
	f.call("DELETE", "/api/backup-snapshots/"+s.ID, map[string]any{"confirm": short}, 200)
	f.call("DELETE", "/api/backup-snapshots/"+s.ID, map[string]any{"confirm": short}, 404)
	if len(list()) != 0 {
		t.Fatal("record still listed")
	}
	var audited int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='backup.snapshot.record.remove' AND resource=$1 AND actor='backup-admin'`, "primary/"+short).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audited %d", audited)
	}
	// The snapshot is still in the repository, and synchronizing records it again.
	if out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + path, "RESTIC_PASSWORD=p"}, "snapshots", "--json"); err != nil || !strings.Contains(out, s.Snapshot) {
		t.Fatalf("restic: %v\n%s", err, out)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/sync", map[string]any{"environmentId": f.server}, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	if l := list(); len(l) != 1 || l[0].Snapshot != s.Snapshot || l[0].Provenance != "imported" {
		t.Fatalf("after sync %+v", l)
	}
}

// TestBackupHistoryAfterDeletion keeps snapshot history when the policy
// and the repository record are deleted, and reattaches it when the
// repository is added again with its password, to restore from it.
func TestBackupHistoryAfterDeletion(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	path := filepath.Join(f.dir, "primary")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": path}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	type page struct {
		Items []struct {
			Snapshot, RepositoryID, RepositoryName, RepositoryURL, PolicyID, PolicyName, Host string
			Paths                                                                             []string
		}
		Detached []struct {
			Key, Name, URL string
			Snapshots      int
		}
	}
	list := func() page {
		var p page
		json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &p)
		return p
	}
	f.call("DELETE", "/api/backup-policies/"+policy, nil, 200)
	if p := list(); len(p.Items) != 1 || p.Items[0].PolicyID != "" || p.Items[0].PolicyName != "nightly" || p.Items[0].RepositoryID != repo {
		t.Fatalf("after deleting the policy %+v", p)
	}
	var removed struct{ SnapshotsKept int }
	json.Unmarshal(f.call("DELETE", "/api/backup-repositories/"+repo, nil, 200), &removed)
	p := list()
	if removed.SnapshotsKept != 1 || len(p.Items) != 1 || p.Items[0].RepositoryID != "" || p.Items[0].RepositoryName != "primary" || p.Items[0].RepositoryURL != path ||
		len(p.Detached) != 1 || p.Detached[0].Name != "primary" || p.Detached[0].URL != path || p.Detached[0].Snapshots != 1 {
		t.Fatalf("after deleting the repository %+v %+v", removed, p)
	}
	snapshot, tree := p.Items[0].Snapshot, p.Items[0].Paths[0]

	// Added again at the same location, with its password: the history is
	// its own again, and restores work.
	var again struct {
		ID         string
		Reattached int
	}
	json.Unmarshal(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary-again", "kind": "restic", "url": path + "/", "password": "p"}, 200), &again)
	p = list()
	if again.Reattached != 1 || len(p.Detached) != 0 || p.Items[0].RepositoryID != again.ID || p.Items[0].RepositoryName != "primary-again" {
		t.Fatalf("reattached %+v %+v", again, p)
	}
	if vol := filepath.VolumeName(tree); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + filepath.ToSlash(tree[len(vol):])
	}
	target := filepath.Join(f.dir, "restored")
	state, output := f.wait(f.call("POST", "/api/backup-repositories/"+again.ID+"/restore", map[string]any{"environmentId": f.server, "snapshot": snapshot[:8], "path": tree, "target": target}, 202))
	if state != "succeeded" {
		t.Fatalf("restore %s:\n%s", state, output)
	}
	if b, err := os.ReadFile(filepath.Join(target, "config.yml")); err != nil || string(b) != "setting: 1" {
		t.Fatalf("restored %q %v", b, err)
	}
}

// TestBackupDashboard reports backup totals, the daily trend, recent runs
// and the policies needing attention, and their count in the workspace
// status.
func TestBackupDashboard(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	good := f.policy("good", []string{filepath.Join(src, "app")}, repo)
	bad := f.policy("bad", []string{filepath.Join(src, "missing")}, repo)
	f.policy("never", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+good+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	if state, _ := f.wait(f.call("POST", "/api/backup-policies/"+bad+"/run", nil, 202)); state != "failed" {
		t.Fatalf("bad %s", state)
	}
	var d struct {
		Policies, EnabledPolicies, Servers, Repositories, Snapshots int
		Trend                                                       []struct {
			Day                        string
			Succeeded, Partial, Failed int
			BytesAdded                 int64
		}
		Recent []struct {
			PolicyName, Status, JobID, Server string
			BytesAdded                        int64
		}
		Attention []struct {
			PolicyName, Reason, Status, Error string
			Recoverable                       *struct{ Repository string }
		}
	}
	json.Unmarshal(f.call("GET", "/api/backup-dashboard", nil, 200), &d)
	today := d.Trend[len(d.Trend)-1]
	if d.Policies != 3 || d.EnabledPolicies != 3 || d.Servers != 1 || d.Repositories != 1 || d.Snapshots != 1 || len(d.Trend) != 30 ||
		today.Day != time.Now().UTC().Format("2006-01-02") || today.Succeeded != 1 || today.Failed != 1 || today.BytesAdded <= 0 {
		t.Fatalf("dashboard %+v", d)
	}
	if len(d.Recent) != 2 || d.Recent[0].PolicyName != "bad" || d.Recent[0].Status != "failed" || d.Recent[1].PolicyName != "good" ||
		d.Recent[1].BytesAdded != today.BytesAdded || d.Recent[1].JobID == "" || d.Recent[1].Server != "storage-01" {
		t.Fatalf("recent %+v", d.Recent)
	}
	if len(d.Attention) != 2 || d.Attention[0].PolicyName != "bad" || !strings.HasPrefix(d.Attention[0].Reason, "Last run failed: ") ||
		d.Attention[0].Status != "failed" || d.Attention[0].Error == "" || d.Attention[0].Recoverable != nil ||
		d.Attention[1].PolicyName != "never" || d.Attention[1].Reason != "Never ran" {
		t.Fatalf("attention %+v", d.Attention)
	}
	// Recovery points: each destination's newest snapshot per policy.
	var points struct {
		Policies []struct {
			Name, LastStatus string
			Copies           []struct {
				Repository string
				Snapshots  int
				Latest     *time.Time
			}
			Runs []struct{ Status string }
		}
	}
	json.Unmarshal(f.call("GET", "/api/backup-recovery-points", nil, 200), &points)
	byName := map[string]int{}
	for i, p := range points.Policies {
		byName[p.Name] = i
	}
	gp, np := points.Policies[byName["good"]], points.Policies[byName["never"]]
	if len(points.Policies) != 3 || gp.LastStatus != "succeeded" || len(gp.Copies) != 1 || gp.Copies[0].Snapshots != 1 || gp.Copies[0].Latest == nil ||
		np.LastStatus != "" || len(np.Copies) != 1 || np.Copies[0].Latest != nil || points.Policies[byName["bad"]].LastStatus != "failed" ||
		len(gp.Runs) == 0 || gp.Runs[len(gp.Runs)-1].Status != "succeeded" || len(np.Runs) != 0 {
		t.Fatalf("recovery points %+v", points)
	}
	var summary struct {
		Backups struct{ Policies, Attention, Failing int }
	}
	json.Unmarshal(f.call("GET", "/api/summary", nil, 200), &summary)
	if summary.Backups.Policies != 3 || summary.Backups.Attention != 2 || summary.Backups.Failing != 1 {
		t.Fatalf("summary %+v", summary)
	}
	// A failure after a good backup still names the snapshot to restore,
	// until its repository fails an integrity check.
	if _, err := f.app.Auth.DB.Exec(context.Background(), `INSERT INTO backup_runs(id,policy_id,trigger,status,error,started_at) SELECT gen_random_uuid(),$1::uuid,'manual','failed','repository is already locked by PID 7',now()+interval '1 second'`, good); err != nil {
		t.Fatal(err)
	}
	for _, verify := range []string{"ok", "damaged"} {
		if _, err := f.app.Auth.DB.Exec(context.Background(), `UPDATE backup_repositories SET verify_status=$1`, verify); err != nil {
			t.Fatal(err)
		}
		var after struct {
			Attention []struct {
				PolicyName  string
				Explained   *struct{ Code string }
				Recoverable *struct{ Repository string }
			}
		}
		json.Unmarshal(f.call("GET", "/api/backup-dashboard", nil, 200), &after)
		a := after.Attention[1]
		if a.PolicyName != "good" || a.Explained == nil || a.Explained.Code != "repository-locked" ||
			(a.Recoverable != nil) != (verify == "ok") || a.Recoverable != nil && a.Recoverable.Repository != "primary" {
			t.Fatalf("%s: %+v", verify, after.Attention)
		}
	}
}

// TestBackupRepositoryVerifyModes checks repositories in metadata, sampled
// and full modes, records the last result with the damaged packs and
// repair steps, and checks on a schedule of the repository's own.
func TestBackupRepositoryVerifyModes(t *testing.T) {
	f := newBackupFixture(t)
	// Data that does not compress, so the data pack is the largest.
	random := make([]byte, 300000)
	rand.Read(random)
	src := f.files(map[string]string{"app/data.bin": string(random)})
	path := filepath.Join(f.dir, "primary")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": path}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	type verification struct {
		Status, Mode, Message, Server string
		Packs, Guidance               []string
	}
	type repoView struct {
		Verify         *verification
		VerifySchedule *struct {
			Schedule, Timezone, Mode, EnvironmentID string
			Sample                                  int
			NextRun                                 *time.Time
		}
	}
	get := func() repoView {
		var repos []repoView
		json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
		return repos[0]
	}
	verify := func(body map[string]any) (string, string) {
		body["environmentId"] = f.server
		return f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/verify", body, 202))
	}
	for _, bad := range []map[string]any{{"mode": "deep"}, {"mode": "sampled", "sample": 0}, {"mode": "sampled", "sample": 101}} {
		bad["environmentId"] = f.server
		f.call("POST", "/api/backup-repositories/"+repo+"/verify", bad, 400)
	}
	if state, output := verify(map[string]any{}); state != "succeeded" || !strings.Contains(output, "reading metadata") {
		t.Fatalf("metadata %s:\n%s", state, output)
	}
	if v := get().Verify; v == nil || v.Status != "ok" || v.Mode != "metadata" || v.Server != "storage-01" || len(v.Guidance) != 0 {
		t.Fatalf("after metadata %+v", v)
	}
	if state, output := verify(map[string]any{"mode": "sampled", "sample": 50}); state != "succeeded" || !strings.Contains(output, "--read-data-subset=50%") && !strings.Contains(output, "50% of its data") {
		t.Fatalf("sampled %s:\n%s", state, output)
	}
	if v := get().Verify; v.Mode != "50% of the data" {
		t.Fatalf("after sampled %+v", v)
	}

	// A damaged pack: only reading the data finds it.
	packs, _ := filepath.Glob(filepath.Join(path, "data", "*", "*"))
	var damaged string
	var largest int64
	for _, p := range packs {
		if info, _ := os.Stat(p); info.Size() > largest {
			damaged, largest = p, info.Size()
		}
	}
	file, err := os.OpenFile(damaged, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	file.WriteAt([]byte("garbage-garbage-garbage"), largest/3)
	file.Close()
	if state, _ := verify(map[string]any{"mode": "metadata"}); state != "succeeded" {
		t.Fatalf("metadata after damage %s", state)
	}
	state, output := verify(map[string]any{"mode": "full"})
	pack := filepath.Base(damaged)
	if state != "failed" || !strings.Contains(output, "To repair it:") || !strings.Contains(output, "Affected packs: "+pack) {
		t.Fatalf("full %s:\n%s", state, output)
	}
	v := get().Verify
	if v.Status != "damaged" || v.Mode != "all data" || len(v.Packs) != 1 || v.Packs[0] != pack || !strings.Contains(strings.Join(v.Guidance, "\n"), "restic repair packs "+pack) {
		t.Fatalf("after full %+v", v)
	}

	// A schedule of its own runs a managed Procedure in its mode.
	f.call("PUT", "/api/backup-repositories/"+repo+"/verify-schedule", map[string]any{"schedule": "0 4 * * 0", "mode": "sampled", "sample": 0, "environmentId": f.server}, 400)
	f.call("PUT", "/api/backup-repositories/"+repo+"/verify-schedule", map[string]any{"schedule": "not cron", "mode": "full", "environmentId": f.server}, 400)
	f.call("PUT", "/api/backup-repositories/"+repo+"/verify-schedule", map[string]any{"schedule": "0 4 * * 0", "timezone": "UTC", "mode": "sampled", "sample": 100, "environmentId": f.server}, 200)
	s := get().VerifySchedule
	if s == nil || s.Schedule != "0 4 * * 0" || s.Mode != "sampled" || s.Sample != 100 || s.EnvironmentID != f.server || s.NextRun == nil || s.NextRun.UTC().Weekday() != time.Sunday {
		t.Fatalf("schedule %+v", s)
	}
	var procs []struct {
		ID, Name string
		Version  int
	}
	json.Unmarshal(f.call("GET", "/api/procedures", nil, 200), &procs)
	var managed string
	version := 0
	for _, p := range procs {
		if p.Name == "Repository check: primary" {
			managed, version = p.ID, p.Version
		}
	}
	if managed == "" {
		t.Fatalf("procedures %+v", procs)
	}
	var run struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/procedures/"+managed+"/run", map[string]any{"version": version}, 202), &run)
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		if v := get().Verify; v.Mode == "100% of the data" {
			if v.Status != "damaged" {
				t.Fatalf("scheduled check %+v", v)
			}
			break
		}
		if time.Since(start) > 2*time.Minute {
			t.Fatalf("the scheduled check did not run: %+v", get().Verify)
		}
	}
	// Clearing the schedule removes its Procedure.
	f.call("PUT", "/api/backup-repositories/"+repo+"/verify-schedule", map[string]any{"schedule": ""}, 200)
	if get().VerifySchedule != nil {
		t.Fatal("schedule kept")
	}
	json.Unmarshal(f.call("GET", "/api/procedures", nil, 200), &procs)
	for _, p := range procs {
		if p.Name == "Repository check: primary" {
			t.Fatal("procedure kept")
		}
	}
}

// TestBackupSnapshotBrowse lists snapshot directories with their metadata
// through an online agent, another one when the snapshot's host is lost.
func TestBackupSnapshotBrowse(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1", "app/sub/nested.txt": "nested"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	var p struct {
		Items []struct{ ID, Snapshot string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &p)
	id := p.Items[0].ID
	type listing struct {
		ID, Path, Server, EnvironmentID string
		Origin, Truncated               bool
		Entries                         []struct {
			Name, Type, Path, Mode, ModTime string
			Size                            int64
		}
	}
	browse := func(query string) listing {
		t.Helper()
		var l listing
		json.Unmarshal(f.call("GET", "/api/backup-snapshots/"+id+"/browse"+query, nil, 200), &l)
		return l
	}
	tree := filepath.ToSlash(filepath.Join(src, "app"))
	if vol := filepath.VolumeName(src); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	root := browse("")
	if root.Path != "/" || root.Server != "storage-01" || !root.Origin || root.EnvironmentID != f.server || root.ID != p.Items[0].Snapshot || len(root.Entries) != 1 || root.Entries[0].Type != "dir" {
		t.Fatalf("root %+v", root)
	}
	app := browse("?path=" + url.QueryEscape(tree))
	byName := map[string]string{}
	for _, e := range app.Entries {
		byName[e.Name] = fmt.Sprintf("%s %d %t %t", e.Type, e.Size, e.Mode != "", e.ModTime != "")
	}
	if len(app.Entries) != 2 || byName["config.yml"] != "file 10 true true" || !strings.HasPrefix(byName["sub"], "dir ") {
		t.Fatalf("app %+v", app)
	}
	if sub := browse("?path=" + url.QueryEscape(tree+"/sub")); len(sub.Entries) != 1 || sub.Entries[0].Name != "nested.txt" {
		t.Fatalf("sub %+v", sub)
	}
	// The snapshot's host is gone: another agent reads it only when named and confirmed.
	f.db.Exec(f.ctx, `UPDATE backup_snapshots SET host='lost-host'`)
	f.call("GET", "/api/backup-snapshots/"+id+"/browse?path="+url.QueryEscape(tree), nil, 409)
	f.call("GET", "/api/backup-snapshots/"+id+"/browse?environmentId="+f.server+"&path="+url.QueryEscape(tree), nil, 400)
	if l := browse("?environmentId=" + f.server + "&confirmServer=storage-01&path=" + url.QueryEscape(tree)); l.Origin || l.Server != "storage-01" || len(l.Entries) != 2 {
		t.Fatalf("alternate %+v", l)
	}
	for _, bad := range []string{"?path=relative", "?path=" + url.QueryEscape("/a/../b"), "?environmentId=nope"} {
		f.call("GET", "/api/backup-snapshots/"+id+"/browse"+bad, nil, 400)
	}
	alternate := "?environmentId=" + f.server + "&confirmServer=storage-01&path="
	f.call("GET", "/api/backup-snapshots/"+id+"/browse"+alternate+url.QueryEscape(tree+"/missing"), nil, 404)
	f.call("GET", "/api/backup-snapshots/"+id+"/browse"+alternate+url.QueryEscape(tree+"/config.yml"), nil, 404)
	// The snapshot's server is offline: another is never chosen for it.
	f.db.Exec(f.ctx, `UPDATE backup_snapshots SET host='storage-01'`)
	f.stopAgent()
	f.db.Exec(f.ctx, `UPDATE agents SET last_seen=now()-interval '5 minutes'`)
	if msg := string(f.call("GET", "/api/backup-snapshots/"+id+"/browse", nil, 409)); !strings.Contains(msg, "storage-01 made this snapshot and is offline") {
		t.Fatal(msg)
	}
	f.startAgent()
}

// TestBackupSnapshotDownload streams files and directories (as ZIP) from
// snapshots through single-use, short-lived tickets.
func TestBackupSnapshotDownload(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1", "app/sub/nested.txt": "nested"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	var p struct{ Items []struct{ ID string } }
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &p)
	id := p.Items[0].ID
	tree := filepath.ToSlash(filepath.Join(src, "app"))
	if vol := filepath.VolumeName(src); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	type ticket struct {
		URL, Server, Filename string
		ExpiresAt             time.Time
	}
	issue := func(body map[string]any) ticket {
		t.Helper()
		var tk ticket
		json.Unmarshal(f.call("POST", "/api/backup-snapshots/"+id+"/download", body, 200), &tk)
		return tk
	}
	get := func(url string) (int, http.Header, []byte) {
		t.Helper()
		resp, err := f.admin.Get(f.srv.URL + url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, b
	}
	file := issue(map[string]any{"path": tree + "/config.yml"})
	if file.Server != "storage-01" || file.Filename != "config.yml" || time.Until(file.ExpiresAt) > time.Minute || !strings.HasPrefix(file.URL, "/api/backup-downloads/") {
		t.Fatalf("ticket %+v", file)
	}
	code, header, body := get(file.URL)
	if code != 200 || string(body) != "setting: 1" || header.Get("Content-Disposition") != `attachment; filename=config.yml` || header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("file %d %v %q", code, header, body)
	}
	// A ticket works once.
	if code, _, _ := get(file.URL); code != 410 {
		t.Fatalf("reused ticket %d", code)
	}

	dir := issue(map[string]any{"path": tree, "archive": true})
	code, header, body = get(dir.URL)
	if code != 200 || header.Get("Content-Type") != "application/zip" || dir.Filename != "app.zip" {
		t.Fatalf("archive %d %v", code, header)
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	contents := map[string]string{}
	for _, e := range archive.File {
		if e.FileInfo().IsDir() {
			continue
		}
		r, _ := e.Open()
		b, _ := io.ReadAll(r)
		r.Close()
		contents[path.Base(e.Name)] = string(b)
	}
	if contents["config.yml"] != "setting: 1" || contents["nested.txt"] != "nested" {
		t.Fatalf("archive entries %v", contents)
	}

	// Expired tickets, bad paths and missing files.
	late := issue(map[string]any{"path": tree + "/config.yml"})
	f.db.Exec(f.ctx, `UPDATE backup_download_tickets SET expires_at=now()-interval '1 second' WHERE used_at IS NULL`)
	if code, _, _ := get(late.URL); code != 410 {
		t.Fatalf("expired ticket %d", code)
	}
	for _, bad := range []string{"relative/config.yml", tree + "/../etc", ""} {
		f.call("POST", "/api/backup-snapshots/"+id+"/download", map[string]any{"path": bad}, 400)
	}
	missing := issue(map[string]any{"path": tree + "/missing.txt"})
	if code, _, body := get(missing.URL); code != 502 || !strings.Contains(string(body), "Could not download") {
		t.Fatalf("missing %d %s", code, body)
	}
	if code, _, _ := get("/api/backup-downloads/not-a-ticket"); code != 410 {
		t.Fatalf("unknown ticket %d", code)
	}
}

// TestBackupReviewedRestore plans restores, runs them only as reviewed,
// and refuses when the destination changed after the review.
func TestBackupReviewedRestore(t *testing.T) {
	// restic names a Windows path C:\x /C/x; the agent takes it back
	// through a backup mount.
	vol := filepath.VolumeName(os.TempDir())
	f := newBackupFixture(t, func(c *agent.Config) {
		if vol != "" {
			c.BackupMounts = []agent.BackupMount{{Host: vol + `\`, Agent: vol + `\`}, {Host: "/" + strings.TrimSuffix(vol, ":"), Agent: vol + `\`}}
		}
	})
	src := f.files(map[string]string{"app/a.txt": "one", "app/sub/b.txt": "two"})
	app := filepath.Join(src, "app")
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(app, name)); return string(b) }
	write := func(name, content string) { os.WriteFile(filepath.Join(app, name), []byte(content), 0600) }
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{app}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	var page struct {
		Items []struct{ ID, Snapshot string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	snapshot := page.Items[0].ID
	short := page.Items[0].Snapshot[:8]
	tree := filepath.ToSlash(app)
	if vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	type plan struct {
		ID, Digest, Confirm, Server, Destination, Status, JobID string
		Origin                                                  bool
		Paths                                                   []string
		Plan                                                    struct {
			Restored, Updated, Unchanged int
			Items                        []struct{ Action, Path string }
		}
	}
	makePlan := func(body map[string]any) plan {
		t.Helper()
		body["snapshotId"] = snapshot
		var p plan
		json.Unmarshal(f.call("POST", "/api/backup-restores/plan", body, 200), &p)
		return p
	}
	for _, bad := range []map[string]any{
		{"snapshotId": snapshot, "destination": "elsewhere"},
		{"snapshotId": snapshot, "destination": "original", "overwrite": "sometimes"},
		{"snapshotId": snapshot, "destination": "directory"},
		{"snapshotId": snapshot, "destination": "original", "paths": []string{"relative"}},
	} {
		f.call("POST", "/api/backup-restores/plan", bad, 400)
	}

	// Since the backup: a.txt changed, sub/b.txt is gone, c.txt is new.
	write("a.txt", "changed")
	os.Remove(filepath.Join(app, "sub", "b.txt"))
	write("c.txt", "new")
	p := makePlan(map[string]any{"destination": "original"})
	actions := map[string]string{}
	for _, i := range p.Plan.Items {
		actions[path.Base(i.Path)] = i.Action
	}
	if p.Destination != "original" || !p.Origin || p.Server != "storage-01" || p.Confirm != short || len(p.Paths) != 1 || p.Paths[0] != tree ||
		p.Plan.Updated != 1 || actions["a.txt"] != "updated" || actions["b.txt"] != "restored" || read("a.txt") != "changed" {
		t.Fatalf("plan %+v", p)
	}
	f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": "other", "confirm": short}, 409)
	f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": p.Digest}, 400)
	state, output := f.wait(f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": p.Digest, "confirm": short}, 202))
	if state != "succeeded" || !strings.Contains(output, "is still as reviewed") || read("a.txt") != "one" || read("sub/b.txt") != "two" || read("c.txt") != "new" {
		t.Fatalf("run %s: %q %q %q\n%s", state, read("a.txt"), read("sub/b.txt"), read("c.txt"), output)
	}
	f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": p.Digest, "confirm": short}, 409)
	var stored plan
	json.Unmarshal(f.call("GET", "/api/backup-restores/"+p.ID, nil, 200), &stored)
	if stored.Status != "restored" || stored.JobID == "" {
		t.Fatalf("stored %+v", stored)
	}

	// A change after the review stops the restore.
	write("a.txt", "edited")
	p = makePlan(map[string]any{"destination": "original", "paths": []string{tree + "/a.txt"}, "overwrite": "always"})
	write("a.txt", "edited again, after the review")
	state, output = f.wait(f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": p.Digest, "confirm": short}, 202))
	if state != "failed" || !strings.Contains(output, "changed since the plan was reviewed") || read("a.txt") != "edited again, after the review" {
		t.Fatalf("changed %s: %q\n%s", state, read("a.txt"), output)
	}
	json.Unmarshal(f.call("GET", "/api/backup-restores/"+p.ID, nil, 200), &stored)
	if stored.Status != "changed" {
		t.Fatalf("stored %+v", stored)
	}

	// Selected paths into a new directory need no confirmation.
	target := filepath.Join(f.dir, "copy")
	p = makePlan(map[string]any{"destination": "directory", "target": target, "paths": []string{tree + "/sub"}})
	if p.Confirm != "" || p.Plan.Restored < 1 {
		t.Fatalf("directory plan %+v", p)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": p.Digest}, 202)); state != "succeeded" {
		t.Fatalf("directory %s:\n%s", state, output)
	}
	// One selected directory: its contents land in the target.
	if b, err := os.ReadFile(filepath.Join(target, "b.txt")); err != nil || string(b) != "two" {
		t.Fatalf("copied %q %v", b, err)
	}
}

// TestBackupVolumeRestoreGuard keeps an in-place volume restore off a
// volume running containers use, says which, and restores it once they
// stop.
func TestBackupVolumeRestoreGuard(t *testing.T) {
	vol := filepath.VolumeName(os.TempDir())
	f := newBackupFixture(t, func(c *agent.Config) {
		if vol != "" {
			c.BackupMounts = []agent.BackupMount{{Host: vol + `\`, Agent: vol + `\`}, {Host: "/" + strings.TrimSuffix(vol, ":"), Agent: vol + `\`}}
		}
	})
	data := filepath.Join(f.dir, "volumes", "db", "_data")
	os.MkdirAll(data, 0700)
	os.WriteFile(filepath.Join(data, "table"), []byte("rows"), 0600)
	f.mu.Lock()
	f.vols = []map[string]string{{"Name": "db", "Driver": "local", "Mountpoint": data}}
	f.mu.Unlock()
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	policy := idFrom(f.call("POST", "/api/backup-policies", map[string]any{"name": "database", "environmentId": f.server, "enabled": true,
		"sources": []map[string]any{{"name": "db", "kind": "volume", "volume": "db"}}, "destinations": []map[string]string{{"repositoryId": repo}}}, 200))
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	var page struct {
		Items []struct{ ID, Snapshot, Volume string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	if len(page.Items) != 1 || page.Items[0].Volume != "db" {
		t.Fatalf("snapshots %+v", page.Items)
	}
	os.WriteFile(filepath.Join(data, "table"), []byte("damaged"), 0600)
	f.mu.Lock()
	f.containers = []any{map[string]any{"Names": []string{"/postgres"}, "Mounts": []map[string]string{{"Type": "volume", "Name": "db", "Source": data, "Destination": "/var/lib/postgresql/data"}}}}
	f.mu.Unlock()
	type plan struct {
		ID, Digest, Confirm string
		Sources             []struct{ Path, Status, Reason string }
	}
	makePlan := func() plan {
		var p plan
		json.Unmarshal(f.call("POST", "/api/backup-restores/plan", map[string]any{"snapshotId": page.Items[0].ID, "destination": "original", "overwrite": "always"}, 200), &p)
		return p
	}
	p := makePlan()
	if len(p.Sources) != 1 || p.Sources[0].Status != "skipped" || !strings.Contains(p.Sources[0].Reason, "running containers: postgres") {
		t.Fatalf("plan %+v", p)
	}
	state, output := f.wait(f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": p.Digest, "confirm": p.Confirm}, 202))
	b, _ := os.ReadFile(filepath.Join(data, "table"))
	if state != "failed" || !strings.Contains(output, "Skipping") || !strings.Contains(output, "postgres") || string(b) != "damaged" {
		t.Fatalf("guarded %s %q:\n%s", state, b, output)
	}
	// Stopped, the volume is restored.
	f.mu.Lock()
	f.containers = nil
	f.mu.Unlock()
	p = makePlan()
	if p.Sources[0].Status != "planned" {
		t.Fatalf("plan after stopping %+v", p)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-restores/"+p.ID+"/run", map[string]any{"digest": p.Digest, "confirm": p.Confirm}, 202)); state != "succeeded" {
		t.Fatalf("restore %s:\n%s", state, output)
	}
	if b, _ := os.ReadFile(filepath.Join(data, "table")); string(b) != "rows" {
		t.Fatalf("restored %q", b)
	}
}

// TestBackupRestoreTests tests restoring snapshots on request and from
// Procedures, records the outcomes, and fails when the data does not come
// back intact.
func TestBackupRestoreTests(t *testing.T) {
	f := newBackupFixture(t)
	random := make([]byte, 200000)
	rand.Read(random)
	src := f.files(map[string]string{"app/config.yml": "setting: 1", "app/data.bin": string(random)})
	path := filepath.Join(f.dir, "primary")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": path}, "password": "p"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	var page struct {
		Items []struct {
			ID       string
			LastTest *struct{ Status string }
		}
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	snapshot := page.Items[0].ID
	if page.Items[0].LastTest != nil {
		t.Fatal("tested before any test")
	}
	state, output := f.wait(f.call("POST", "/api/backup-snapshots/"+snapshot+"/restore-test", map[string]any{}, 202))
	if state != "succeeded" || !strings.Contains(output, "Passed: 2 files") || !strings.Contains(output, "Removed ") {
		t.Fatalf("test %s:\n%s", state, output)
	}
	type outcome struct {
		Status, Trigger, Server, Policy, Repository string
		Verified, ProblemCount                      int
		VerifiedBytes                               int64
		CleanedUp                                   bool
		Problems                                    []string
	}
	tests := func(query string) []outcome {
		var out []outcome
		json.Unmarshal(f.call("GET", "/api/backup-restore-tests"+query, nil, 200), &out)
		return out
	}
	if l := tests("?snapshot=" + snapshot); len(l) != 1 || l[0].Status != "passed" || l[0].Verified != 2 || l[0].VerifiedBytes != 200010 || !l[0].CleanedUp ||
		l[0].Trigger != "manual" || l[0].Server != "storage-01" || l[0].Policy != "nightly" || l[0].Repository != "primary" {
		t.Fatalf("outcomes %+v", l)
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	if page.Items[0].LastTest == nil || page.Items[0].LastTest.Status != "passed" {
		t.Fatalf("last test %+v", page.Items[0].LastTest)
	}

	// From a Procedure: the policy's latest snapshot.
	var proc struct {
		ID      string
		Version int
	}
	json.Unmarshal(f.call("POST", "/api/procedures", map[string]any{"name": "restore drill", "description": "",
		"stages": []map[string]any{{"name": "Test", "steps": []map[string]any{{"action": "backup.restoretest", "targets": []string{policy}, "tags": []string{}}}}}}, 200), &proc)
	if state, output := f.wait(f.call("POST", "/api/procedures/"+proc.ID+"/run", map[string]any{"version": proc.Version}, 202)); state != "succeeded" {
		t.Fatalf("procedure %s:\n%s", state, output)
	}
	if l := tests("?policy=" + policy); len(l) != 2 || l[0].Trigger != "procedure" || l[0].Status != "passed" {
		t.Fatalf("procedure outcomes %+v", l)
	}

	// Damaged data fails the test, and says what.
	packs, _ := filepath.Glob(filepath.Join(path, "data", "*", "*"))
	var largest string
	var most int64
	for _, p := range packs {
		if info, _ := os.Stat(p); info.Size() > most {
			largest, most = p, info.Size()
		}
	}
	file, _ := os.OpenFile(largest, os.O_WRONLY, 0)
	file.WriteAt([]byte("garbage-garbage-garbage"), most/3)
	file.Close()
	if state, output := f.wait(f.call("POST", "/api/backup-snapshots/"+snapshot+"/restore-test", map[string]any{}, 202)); state != "failed" || !strings.Contains(output, "The restore test failed") {
		t.Fatalf("damaged %s:\n%s", state, output)
	}
	if l := tests("?snapshot=" + snapshot); l[0].Status != "failed" || l[0].ProblemCount == 0 || len(l[0].Problems) == 0 || !l[0].CleanedUp {
		t.Fatalf("damaged outcome %+v", l[0])
	}
	f.call("POST", "/api/backup-snapshots/"+snapshot+"/restore-test", map[string]any{"paths": []string{"relative"}}, 400)
}

// TestBackupRecoveryEvidence runs a policy's recovery checks on restored
// data and keeps the evidence, tied to the snapshot.
func TestBackupRecoveryEvidence(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	tree := filepath.ToSlash(filepath.Join(src, "app"))
	if vol := filepath.VolumeName(src); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	body := func(want string, version int) map[string]any {
		return map[string]any{"name": "nightly", "environmentId": f.server, "enabled": true, "version": version,
			"sources":      []map[string]any{{"name": "files", "kind": "path", "paths": []string{filepath.Join(src, "app")}}},
			"destinations": []map[string]string{{"repositoryId": repo}},
			"hooks":        []map[string]any{{"name": "config-intact", "phase": "check", "command": os.Args[0], "args": []string{"-test.run=^TestBackupPolicyHelperProcess$"}, "timeout": 60}},
			"env":          map[string]string{"BACKUP_HELPER": "1", "HELPER_CHECK": strings.TrimPrefix(tree, "/") + "/config.yml=" + want}}
	}
	bad := body("x", 0)
	bad["hooks"].([]map[string]any)[0]["phase"] = "during"
	f.call("POST", "/api/backup-policies", bad, 400)
	policy := idFrom(f.call("POST", "/api/backup-policies", body("setting: 1", 0), 200))
	// The check runs only in restore tests, not in backups.
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" || strings.Contains(output, "config-intact") {
		t.Fatalf("%s:\n%s", state, output)
	}
	var page struct {
		Items []struct{ ID, Snapshot string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	snapshot := page.Items[0]
	state, output := f.wait(f.call("POST", "/api/backup-snapshots/"+snapshot.ID+"/restore-test", map[string]any{}, 202))
	if state != "succeeded" || !strings.Contains(output, "Running the recovery check config-intact") || !strings.Contains(output, "Recovered in ") {
		t.Fatalf("test %s:\n%s", state, output)
	}
	type outcome struct {
		ID, Status, Snapshot string
		Checks               []struct{ Name, Status, Output string }
		Evidence             *struct {
			ManifestDigest string
			Files          int
			TotalSeconds   float64
		}
	}
	var tests []outcome
	json.Unmarshal(f.call("GET", "/api/backup-restore-tests?snapshot="+snapshot.ID, nil, 200), &tests)
	o := tests[0]
	if o.Status != "passed" || len(o.Checks) != 1 || o.Checks[0].Status != "passed" || !strings.Contains(o.Checks[0].Output, "config.yml intact") ||
		o.Evidence == nil || len(o.Evidence.ManifestDigest) != 64 || o.Evidence.Files != 1 || o.Evidence.TotalSeconds <= 0 {
		t.Fatalf("outcome %+v", o)
	}
	// The evidence document names the exact snapshot.
	resp, err := f.admin.Get(f.srv.URL + "/api/backup-restore-tests/" + o.ID + "/evidence")
	if err != nil {
		t.Fatal(err)
	}
	var doc outcome
	json.NewDecoder(resp.Body).Decode(&doc)
	resp.Body.Close()
	if resp.StatusCode != 200 || doc.Snapshot != snapshot.Snapshot || doc.Evidence.ManifestDigest != o.Evidence.ManifestDigest ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment; filename=restore-test-"+snapshot.Snapshot[:8]+"-") {
		t.Fatalf("evidence %d %v %+v", resp.StatusCode, resp.Header, doc)
	}
	// A failing check fails the test.
	f.call("PUT", "/api/backup-policies/"+policy, body("something else", 1), 200)
	if state, output := f.wait(f.call("POST", "/api/backup-snapshots/"+snapshot.ID+"/restore-test", map[string]any{}, 202)); state != "failed" || !strings.Contains(output, "check config-intact") {
		t.Fatalf("failing check %s:\n%s", state, output)
	}
}

// TestBackupCoverage maps a server, its volumes and its containers to the
// policies that cover them, their latest copies and restore tests.
func TestBackupCoverage(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	volume := func(name string) string {
		p := filepath.Join(f.dir, "volumes", name, "_data")
		os.MkdirAll(p, 0700)
		os.WriteFile(filepath.Join(p, "data"), []byte(name), 0600)
		return p
	}
	db, cache := volume("db"), volume("cache")
	f.mu.Lock()
	f.vols = []map[string]string{{"Name": "cache", "Driver": "local", "Mountpoint": cache}, {"Name": "db", "Driver": "local", "Mountpoint": db}}
	f.containers = []any{
		map[string]any{"Names": []string{"/postgres"}, "Image": "postgres:16", "Mounts": []map[string]string{{"Type": "volume", "Name": "db", "Source": db, "Destination": "/var/lib/postgresql/data"}}},
		map[string]any{"Names": []string{"/web"}, "Image": "nginx", "Mounts": []map[string]string{{"Type": "bind", "Source": filepath.Join(src, "app"), "Destination": "/usr/share/nginx/html"}}},
		map[string]any{"Names": []string{"/worker"}, "Image": "busybox", "Mounts": []map[string]string{}},
		map[string]any{"Names": []string{"/redis"}, "Image": "redis", "Mounts": []map[string]string{{"Type": "volume", "Name": "cache", "Source": cache, "Destination": "/data"},
			{"Type": "volume", "Name": "db", "Source": db, "Destination": "/backup"}}},
	}
	f.mu.Unlock()
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	database := idFrom(f.call("POST", "/api/backup-policies", map[string]any{"name": "database", "environmentId": f.server, "enabled": true,
		"sources": []map[string]any{{"name": "db", "kind": "volume", "volume": "db"}}, "destinations": []map[string]string{{"repositoryId": repo}}}, 200))
	files := f.policy("files", []string{filepath.Join(src, "app")}, repo)
	for _, p := range []string{database, files} {
		if state, output := f.wait(f.call("POST", "/api/backup-policies/"+p+"/run", nil, 202)); state != "succeeded" {
			t.Fatalf("%s:\n%s", state, output)
		}
	}
	var page struct{ Items []struct{ ID, Volume string } }
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	for _, s := range page.Items {
		if s.Volume == "db" {
			if state, output := f.wait(f.call("POST", "/api/backup-snapshots/"+s.ID+"/restore-test", map[string]any{}, 202)); state != "succeeded" {
				t.Fatalf("restore test %s:\n%s", state, output)
			}
		}
	}
	type coverage struct {
		Totals  map[string]int
		Servers []struct {
			Name, Error string
			Resources   []struct {
				Kind, Name, Status, Reason string
				Policies                   []string
				LastCopy, LastVerified     *time.Time
			}
		}
	}
	get := func(query string) map[string]string {
		t.Helper()
		var c coverage
		json.Unmarshal(f.call("GET", "/api/backup-coverage"+query, nil, 200), &c)
		if len(c.Servers) != 1 || c.Servers[0].Error != "" {
			t.Fatalf("coverage %+v", c)
		}
		out := map[string]string{}
		for _, r := range c.Servers[0].Resources {
			out[r.Kind+" "+r.Name] = r.Status + " " + strings.Join(r.Policies, ",")
		}
		return out
	}
	got := get("")
	for key, want := range map[string]string{
		"host storage-01":    "unverified files",
		"volume db":          "protected database",
		"volume cache":       "unprotected ",
		"container postgres": "protected database",
		"container web":      "unverified files",
		"container worker":   "stateless ",
		"container redis":    "unprotected database",
	} {
		if got[key] != want {
			t.Errorf("%s: %q, want %q", key, got[key], want)
		}
	}
	// Copies older than the limit are stale.
	f.db.Exec(f.ctx, `UPDATE backup_snapshots SET time=time-interval '3 days'`)
	if got := get("?staleHours=48"); got["volume db"] != "stale database" || got["container postgres"] != "stale database" {
		t.Fatalf("stale %v", got)
	}
	if got := get("?staleHours=100"); got["volume db"] != "protected database" {
		t.Fatalf("within 100 hours %v", got)
	}
	f.call("GET", "/api/backup-coverage?staleHours=0", nil, 400)
}

// TestBackupGate judges updates by the backups of exactly the data they
// affect: recent, in enough repositories, and verified.
func TestBackupGate(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	db := filepath.Join(f.dir, "volumes", "db", "_data")
	os.MkdirAll(db, 0700)
	os.WriteFile(filepath.Join(db, "table"), []byte("rows"), 0600)
	f.mu.Lock()
	f.vols = []map[string]string{{"Name": "db", "Driver": "local", "Mountpoint": db}}
	f.containers = []any{
		map[string]any{"Names": []string{"/postgres"}, "Image": "postgres:16", "Mounts": []map[string]string{{"Type": "volume", "Name": "db", "Source": db, "Destination": "/var/lib/postgresql/data"}}},
		map[string]any{"Names": []string{"/worker"}, "Image": "busybox", "Mounts": []map[string]string{}},
	}
	f.mu.Unlock()
	type gate struct {
		Mode            string
		Passed, Blocked bool
		Message         string
		Resources       []struct {
			Name, Data, Reason string
			Passed             bool
			Copies             int
		}
	}
	check := func(kind, target string) gate {
		t.Helper()
		var g gate
		json.Unmarshal(f.call("POST", "/api/backup-gate/check", map[string]any{"environmentId": f.server, "kind": kind, "target": target}, 200), &g)
		return g
	}
	if g := check("container", "postgres"); g.Mode != "off" || !g.Passed {
		t.Fatalf("off %+v", g)
	}
	var settings map[string]any
	json.Unmarshal(f.call("GET", "/api/backup-gate", nil, 200), &settings)
	settings["mode"] = "sometimes"
	f.call("PUT", "/api/backup-gate", settings, 400)
	settings["mode"], settings["copies"] = "block", 1
	json.Unmarshal(f.call("PUT", "/api/backup-gate", settings, 200), &settings)
	if g := check("container", "postgres"); !g.Blocked || g.Resources[0].Reason != "No enabled policy backs it up" {
		t.Fatalf("uncovered %+v", g)
	}
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	database := idFrom(f.call("POST", "/api/backup-policies", map[string]any{"name": "database", "environmentId": f.server, "enabled": true,
		"sources": []map[string]any{{"name": "db", "kind": "volume", "volume": "db"}}, "destinations": []map[string]string{{"repositoryId": repo}}}, 200))
	if g := check("container", "postgres"); !g.Blocked || g.Resources[0].Reason != "Never backed up successfully" {
		t.Fatalf("never %+v", g)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+database+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	// Backed up, but an unverified backup does not satisfy the gate.
	if g := check("container", "postgres"); !g.Blocked || g.Resources[0].Copies != 1 || !strings.Contains(g.Resources[0].Reason, "Not verified") {
		t.Fatalf("unverified %+v", g)
	}
	var page struct{ Items []struct{ ID string } }
	json.Unmarshal(f.call("GET", "/api/backup-snapshots", nil, 200), &page)
	if state, output := f.wait(f.call("POST", "/api/backup-snapshots/"+page.Items[0].ID+"/restore-test", map[string]any{}, 202)); state != "succeeded" {
		t.Fatalf("restore test %s:\n%s", state, output)
	}
	if g := check("container", "postgres"); !g.Passed || g.Blocked || !strings.Contains(g.Message, "passed") {
		t.Fatalf("verified %+v", g)
	}
	// Two copies are required: one repository is not enough.
	settings["copies"] = 2
	json.Unmarshal(f.call("PUT", "/api/backup-gate", settings, 200), &settings)
	if g := check("container", "postgres"); !g.Blocked || !strings.Contains(g.Resources[0].Reason, "Only 1 of 2 required copies") {
		t.Fatalf("copies %+v", g)
	}
	// Stateless containers have nothing to back up; the server's files do.
	if g := check("container", "worker"); !g.Passed {
		t.Fatalf("stateless %+v", g)
	}
	if g := check("host", ""); !g.Blocked || g.Resources[0].Reason != "No enabled policy backs it up" {
		t.Fatalf("host %+v", g)
	}
	f.policy("files", []string{filepath.Join(src, "app")}, repo)
	// Warn lets the update go ahead, saying what is missing.
	settings["mode"] = "warn"
	json.Unmarshal(f.call("PUT", "/api/backup-gate", settings, 200), &settings)
	if g := check("host", ""); g.Passed || g.Blocked || !strings.HasPrefix(g.Message, "The backup gate warns") {
		t.Fatalf("warn %+v", g)
	}
	f.call("POST", "/api/backup-gate/check", map[string]any{"environmentId": f.server, "kind": "container", "target": "missing"}, 400)
}

// TestBackupBandwidthLimits sets limits for a server, a policy and a
// repository; the lowest applies to each direction, shows as effective,
// and real restic runs with it through the agent.
func TestBackupBandwidthLimits(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"limited/data.txt": strings.Repeat("data\n", 1000)})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "slow-link", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "slow")}, "password": "p"}, 200))
	policy := f.policy("limited", []string{filepath.Join(src, "limited")}, repo)
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "server", "target": f.server, "uploadKiB": -1}, 400)
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "server", "target": f.server, "uploadKiB": 20_000_000}, 400)
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "galaxy", "target": f.server, "uploadKiB": 1}, 400)
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "policy", "target": "00000000-0000-4000-8000-000000000000", "uploadKiB": 1}, 404)
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "server", "target": f.server, "uploadKiB": 4096, "downloadKiB": 8192}, 200)
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "policy", "target": policy, "uploadKiB": 2048}, 200)
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "repository", "target": repo, "uploadKiB": 3000, "downloadKiB": 1024}, 200)
	type listing struct {
		Limits []struct {
			Scope, Name            string
			UploadKiB, DownloadKiB int
		}
		Effective []struct {
			Repository               string
			UploadKiB, DownloadKiB   int
			UploadFrom, DownloadFrom string
		}
	}
	var l listing
	json.Unmarshal(f.call("GET", "/api/backup-limits?environmentId="+f.server+"&policyId="+policy, nil, 200), &l)
	if len(l.Limits) != 3 || len(l.Effective) != 1 {
		t.Fatalf("limits %+v", l)
	}
	if e := l.Effective[0]; e.Repository != "slow-link" || e.UploadKiB != 2048 || e.UploadFrom != "policy" || e.DownloadKiB != 1024 || e.DownloadFrom != "repository" {
		t.Fatalf("effective %+v", e)
	}
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" || !strings.Contains(output, "Bandwidth to slow-link: upload at most 2048 KiB/s (policy limit), download at most 1024 KiB/s (repository limit).") {
		t.Fatalf("run %s:\n%s", state, output)
	}
	// Without the policy, the server's upload limit is lower than the
	// repository's; clearing both directions removes a limit.
	f.call("PUT", "/api/backup-limits", map[string]any{"scope": "repository", "target": repo, "uploadKiB": 0, "downloadKiB": 0}, 200)
	json.Unmarshal(f.call("GET", "/api/backup-limits?environmentId="+f.server, nil, 200), &l)
	if e := l.Effective[0]; len(l.Limits) != 2 || e.UploadKiB != 4096 || e.UploadFrom != "server" || e.DownloadKiB != 8192 || e.DownloadFrom != "server" {
		t.Fatalf("without the policy %+v", l)
	}
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/verify", map[string]any{"environmentId": f.server}, 202))
	if state != "succeeded" || !strings.Contains(output, "Bandwidth to slow-link: upload at most 4096 KiB/s (server limit), download at most 8192 KiB/s (server limit).") {
		t.Fatalf("verify %s:\n%s", state, output)
	}
}

// TestBackupKeyRotation rotates a repository's key to a brought and a
// generated password through the agent with real restic, keeps versions,
// reveals the password for recovery after a recent sign-in, and revokes a
// key added outside WeManageIt.
func TestBackupKeyRotation(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"keyed/data.txt": "secret data"})
	path := filepath.Join(f.dir, "keyed-repo")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "keyed", "kind": "local", "config": map[string]any{"path": path}, "password": "first-password"}, 200))
	policy := f.policy("keyed", []string{filepath.Join(src, "keyed")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("first backup %s:\n%s", state, output)
	}
	type keys struct {
		Versions []struct {
			Version          int
			State, ResticKey string
		}
		Reveals []struct{ RevealedBy, Reason string }
		Keys    []struct {
			ID      string
			Current bool
		}
		Error string
	}
	var k keys
	json.Unmarshal(f.call("GET", "/api/backup-repositories/"+repo+"/keys?environmentId="+f.server, nil, 200), &k)
	if len(k.Keys) != 1 || !k.Keys[0].Current || k.Error != "" {
		t.Fatalf("keys %+v", k)
	}
	first := k.Keys[0].ID
	rotate := "/api/backup-repositories/" + repo + "/keys/rotate"
	f.call("POST", rotate, map[string]any{"environmentId": f.server, "newPassword": "short"}, 400)
	f.call("POST", rotate, map[string]any{"environmentId": f.server, "newPassword": "first-password"}, 400)
	var rotated struct {
		Version        int
		Added, Removed string
	}
	json.Unmarshal(f.call("POST", rotate, map[string]any{"environmentId": f.server, "newPassword": "brought-my-own-key-1"}, 200), &rotated)
	if rotated.Version != 2 || rotated.Removed != first || rotated.Added == "" || rotated.Added == first {
		t.Fatalf("rotated %+v", rotated)
	}
	repoEnv := func(password string) []string {
		return []string{"RESTIC_REPOSITORY=" + path, "RESTIC_PASSWORD=" + password}
	}
	if _, err := f.resticCmd(repoEnv("first-password"), "snapshots", "--no-lock"); err == nil {
		t.Fatal("the old password still opens the repository")
	}
	if out, err := f.resticCmd(repoEnv("brought-my-own-key-1"), "snapshots", "--no-lock"); err != nil {
		t.Fatalf("the new password: %v %s", err, out)
	}
	// Backups use the new password.
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("backup after rotation %s:\n%s", state, output)
	}
	// A generated password, revealed for recovery.
	json.Unmarshal(f.call("POST", rotate, map[string]any{"environmentId": f.server}, 200), &rotated)
	if rotated.Version != 3 {
		t.Fatalf("generated %+v", rotated)
	}
	reveal := "/api/backup-repositories/" + repo + "/keys/reveal"
	f.call("POST", reveal, map[string]any{"reason": "no"}, 400)
	var revealed struct {
		Repository, Password string
		Version              int
	}
	json.Unmarshal(f.call("POST", reveal, map[string]any{"reason": "Offline recovery drill"}, 200), &revealed)
	if revealed.Version != 3 || len(revealed.Password) < 40 || revealed.Repository == "" {
		t.Fatalf("revealed %+v", revealed)
	}
	if out, err := f.resticCmd(repoEnv(revealed.Password), "snapshots", "--no-lock"); err != nil {
		t.Fatalf("the revealed password: %v %s", err, out)
	}
	// A key added outside WeManageIt is revoked; the key in use is not.
	pwFile := filepath.Join(f.dir, "foreign")
	os.WriteFile(pwFile, []byte("someone-elses-key"), 0600)
	if out, err := f.resticCmd(repoEnv(revealed.Password), "key", "add", "--new-password-file", pwFile); err != nil {
		t.Fatalf("key add: %v %s", err, out)
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories/"+repo+"/keys?environmentId="+f.server, nil, 200), &k)
	if len(k.Keys) != 2 {
		t.Fatalf("keys with a foreign one %+v", k)
	}
	var foreign, current string
	for _, key := range k.Keys {
		if key.Current {
			current = key.ID
		} else {
			foreign = key.ID
		}
	}
	f.call("POST", "/api/backup-repositories/"+repo+"/keys/"+current[:8]+"/remove", map[string]any{"environmentId": f.server}, 409)
	f.call("POST", "/api/backup-repositories/"+repo+"/keys/"+foreign[:8]+"/remove", map[string]any{"environmentId": f.server}, 200)
	if _, err := f.resticCmd(repoEnv("someone-elses-key"), "snapshots", "--no-lock"); err == nil {
		t.Fatal("the revoked key still opens the repository")
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories/"+repo+"/keys?environmentId="+f.server, nil, 200), &k)
	states := []string{}
	for _, v := range k.Versions {
		states = append(states, fmt.Sprintf("%d:%s", v.Version, v.State))
	}
	if strings.Join(states, ",") != "3:active,2:retired,1:retired" || len(k.Keys) != 1 || len(k.Reveals) != 1 || k.Reveals[0].Reason != "Offline recovery drill" || k.Reveals[0].RevealedBy != "backup-admin" {
		t.Fatalf("versions %v keys %+v reveals %+v", states, k.Keys, k.Reveals)
	}
	if listed := string(f.call("GET", "/api/backup-repositories/"+repo+"/keys", nil, 200)); strings.Contains(listed, revealed.Password) || strings.Contains(listed, "brought-my-own") {
		t.Fatal("a password was listed")
	}
}

// TestBackupNotifications sends backup runs and repository maintenance to
// a webhook Alerter with the policy, execution, repository and error: a
// failed run opens an alert that the next success resolves, and a damaged
// repository opens one too.
func TestBackupNotifications(t *testing.T) {
	f := newBackupFixture(t)
	var mu sync.Mutex
	payloads := []map[string]any{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		payloads = append(payloads, p)
		mu.Unlock()
	}))
	defer receiver.Close()
	f.call("POST", "/api/alerters", map[string]any{"name": "backups", "kind": "webhook", "enabled": true, "minLevel": "info", "sendResolved": true,
		"types": []string{"backup_run", "backup_maintenance"}, "destination": map[string]any{"url": receiver.URL}}, 200)
	deliver := func() []map[string]any {
		t.Helper()
		if err := f.app.Alerts.Deliver(f.ctx); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		got := payloads
		payloads = nil
		return got
	}
	alertOf := func(p map[string]any) (string, map[string]any) {
		a, _ := p["alert"].(map[string]any)
		return fmt.Sprint(p["event"]), a
	}
	src := filepath.Join(f.dir, "notified")
	repoPath := filepath.Join(f.dir, "notify-repo")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "nightly", "kind": "local", "config": map[string]any{"path": repoPath}, "password": "p"}, 200))
	policy := f.policy("notified", []string{src}, repo)

	// The source is missing: the run fails, and the alert opens.
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "failed" {
		t.Fatalf("run without its source %s:\n%s", state, output)
	}
	got := deliver()
	if len(got) != 1 {
		t.Fatalf("failure payloads %v", got)
	}
	event, a := alertOf(got[0])
	details, _ := a["details"].(map[string]any)
	if event != "open" || a["type"] != "backup_run" || a["level"] != "critical" || a["title"] != "Backup failed: notified" || details["Policy"] != "notified" ||
		details["Execution"] == "" || details["Error"] != "Nothing to back up: every source was skipped" || !strings.Contains(fmt.Sprint(got[0]["body"]), "Policy: notified") {
		t.Fatalf("failure %v", got[0])
	}

	// The next run succeeds: the alert resolves, and the success is sent.
	os.MkdirAll(src, 0700)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0600)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("run %s:\n%s", state, output)
	}
	got = deliver()
	events := []string{}
	for _, p := range got {
		event, a := alertOf(p)
		events = append(events, event+" "+fmt.Sprint(a["title"]))
		if d, _ := a["details"].(map[string]any); a["title"] == "Backup succeeded: notified" && !strings.HasPrefix(fmt.Sprint(d["Repositories"]), "nightly succeeded") {
			t.Fatalf("success details %v", d)
		}
	}
	slices.Sort(events)
	if strings.Join(events, "|") != "open Backup succeeded: notified|resolve Backup failed: notified" {
		t.Fatalf("success events %v", events)
	}

	// Integrity checks: a pass is an event; damage opens an alert.
	if state, output := f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/verify", map[string]any{"environmentId": f.server}, 202)); state != "succeeded" {
		t.Fatalf("verify %s:\n%s", state, output)
	}
	got = deliver()
	if len(got) != 1 {
		t.Fatalf("verify payloads %v", got)
	}
	_, a = alertOf(got[0])
	details, _ = a["details"].(map[string]any)
	if a["type"] != "backup_maintenance" || a["title"] != "Integrity check done: nightly" || details["Mode"] != "metadata" || details["Repository"] != "nightly" {
		t.Fatalf("verify %v", a)
	}
	packs, _ := filepath.Glob(filepath.Join(repoPath, "data", "*", "*"))
	for _, p := range packs {
		os.Remove(p)
	}
	if state, _ := f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/verify", map[string]any{"environmentId": f.server}, 202)); state != "failed" {
		t.Fatal("verify after damage did not fail")
	}
	got = deliver()
	titles := []string{}
	for _, p := range got {
		_, a := alertOf(p)
		titles = append(titles, fmt.Sprint(a["level"])+" "+fmt.Sprint(a["title"]))
	}
	if len(got) != 1 || titles[0] != "critical Repository damaged: nightly" {
		t.Fatalf("damage %v", titles)
	}
}

// fakeHealthchecks is a Healthchecks.io-compatible ping endpoint. pings
// lists the events one check received (start, log, fail or success), each
// required to carry the same run ID.
func fakeHealthchecks(t *testing.T) (*httptest.Server, func(check string) []string) {
	var mu sync.Mutex
	got := map[string][]string{}
	rids := map[string]map[string]bool{}
	bodies := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		check, event := r.URL.Path, "success"
		for _, e := range []string{"/start", "/fail", "/log"} {
			if strings.HasSuffix(check, e) {
				check, event = strings.TrimSuffix(check, e), e[1:]
			}
		}
		mu.Lock()
		got[check] = append(got[check], event)
		bodies[check] = append(bodies[check], string(b))
		if rids[check] == nil {
			rids[check] = map[string]bool{}
		}
		rids[check][r.URL.Query().Get("rid")] = true
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	return srv, func(check string) []string {
		mu.Lock()
		defer mu.Unlock()
		if len(rids[check]) > 1 {
			t.Fatalf("%s pings had several run IDs: %v (bodies %q)", check, rids[check], bodies[check])
		}
		out := got[check]
		got[check], rids[check] = nil, nil
		return out
	}
}

// TestBackupHealthchecks sets a policy's ping URL (never listed), tests it
// with a log ping, and reports runs: start, then success or failure with a
// summary, under the execution's run ID.
func TestBackupHealthchecks(t *testing.T) {
	f := newBackupFixture(t)
	hc, pings := fakeHealthchecks(t)
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "pinged", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "pinged")}, "password": "p"}, 200))
	src := filepath.Join(f.dir, "pinged-src")
	policy := f.policy("pinged", []string{src}, repo)
	for _, bad := range []string{"ftp://hc/x", hc.URL + "/x/start", hc.URL + "/x?rid=1", "https://user:pw@hc-ping.com/x"} {
		f.call("PUT", "/api/backup-policies/"+policy+"/healthcheck", map[string]string{"url": bad}, 400)
	}
	f.call("PUT", "/api/backup-policies/"+policy+"/healthcheck", map[string]string{"url": hc.URL + "/ping/0f6a"}, 200)
	if listed := string(f.call("GET", "/api/backup-policies/"+policy, nil, 200)); strings.Contains(listed, "/ping/0f6a") || !strings.Contains(listed, `"configured":true`) {
		t.Fatalf("policy %s", listed)
	}
	f.call("POST", "/api/backup-policies/"+policy+"/healthcheck/test", nil, 200)
	if got := pings("/ping/0f6a"); strings.Join(got, ",") != "log" {
		t.Fatalf("test pings %v", got)
	}
	// The source is missing: the run fails the check.
	f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if got := pings("/ping/0f6a"); strings.Join(got, ",") != "start,fail" {
		t.Fatalf("failing run pings %v", got)
	}
	os.MkdirAll(src, 0700)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0600)
	if state, _ := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatal("run failed")
	}
	if got := pings("/ping/0f6a"); strings.Join(got, ",") != "start,success" {
		t.Fatalf("run pings %v", got)
	}
	var detail struct {
		Healthcheck struct {
			Configured      bool
			Host, LastEvent string
			LastError       string
		}
	}
	json.Unmarshal(f.call("GET", "/api/backup-policies/"+policy, nil, 200), &detail)
	if !detail.Healthcheck.Configured || detail.Healthcheck.LastEvent != "success" || detail.Healthcheck.LastError != "" || detail.Healthcheck.Host == "" {
		t.Fatalf("health check %+v", detail.Healthcheck)
	}
	// Removing it stops the pings.
	f.call("PUT", "/api/backup-policies/"+policy+"/healthcheck", map[string]string{"url": ""}, 200)
	f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if got := pings("/ping/0f6a"); len(got) != 0 {
		t.Fatalf("pings after removal %v", got)
	}
}
