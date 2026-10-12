package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestBackupRecovery applies retention after backups, checks a
// repository's integrity before and after damage, and restores.
func TestBackupRecovery(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "app")
	os.MkdirAll(src, 0700)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: filepath.Join(dir, "d.sock"), Backups: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	repo, locked := filepath.Join(dir, "repo"), filepath.Join(dir, "locked")
	spec := agentprotocol.Backup{Policy: "11111111-2222-4333-8444-555555555555", Name: "nightly", Host: "server-01",
		Sources: []agentprotocol.BackupSource{{Name: "files", Kind: "path", Paths: []string{src}}},
		Destinations: []agentprotocol.BackupDestination{
			{ID: "a", Name: "primary", Repository: repo, Password: "repository-password"},
			{ID: "b", Name: "vault", Repository: locked, Password: "repository-password", Immutability: "append-only"},
		},
		Retention: &agentprotocol.BackupRetention{Last: 2, Prune: true}}
	call := func(spec agentprotocol.Backup, action string) (string, []byte) {
		t.Helper()
		body, _ := json.Marshal(spec)
		var out bytes.Buffer
		if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &out, http.Header{}); err != nil {
			t.Fatal(err)
		}
		text, line, ok := strings.Cut(out.String(), agentprotocol.BackupResultMarker)
		if !ok {
			t.Fatalf("no result line:\n%s", out.String())
		}
		return text, []byte(line)
	}
	var result agentprotocol.BackupResult
	for i := range 3 {
		os.WriteFile(filepath.Join(src, "data.txt"), []byte(strings.Repeat("version ", i+1)), 0600)
		text, line := call(spec, "run")
		if err := json.Unmarshal(line, &result); err != nil || result.Status != "succeeded" {
			t.Fatalf("run %d: %+v %v\n%s", i, result, err, text)
		}
	}
	primary, vault := result.Destinations[0].Retention, result.Destinations[1].Retention
	if primary == nil || primary.Status != "applied" || primary.Kept != 2 || len(primary.Forgotten) != 1 || !primary.Pruned {
		t.Fatalf("primary retention %+v", primary)
	}
	if vault == nil || vault.Status != "skipped" || !strings.Contains(vault.Reason, "append-only") {
		t.Fatalf("vault retention %+v", vault)
	}

	one := spec
	one.Destinations, one.Retention = spec.Destinations[:1], nil
	var verified agentprotocol.BackupVerifyResult
	_, line := call(one, "verify")
	if json.Unmarshal(line, &verified); verified.Status != "ok" {
		t.Fatalf("verify %+v", verified)
	}

	// Restores go into an empty or new directory only. restic names a
	// Windows path C:\x as /C/x.
	tree := filepath.ToSlash(src)
	if vol := filepath.VolumeName(src); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	t.Cleanup(func() {
		// On Windows restic restores the access rules of ancestors such
		// as C:\Users; their owner takes access back to remove them.
		if runtime.GOOS == "windows" {
			exec.Command("icacls", dir, "/grant", os.Getenv("USERNAME")+":(OI)(CI)F", "/T", "/Q").Run()
		}
		filepath.Walk(dir, func(p string, _ os.FileInfo, _ error) error { os.Chmod(p, 0700); return nil })
	})
	restore := func(snapshot, from, target string) agentprotocol.BackupRestoreResult {
		r := one
		r.Restore = &agentprotocol.BackupRestore{Snapshot: snapshot, Path: from, Target: target}
		var res agentprotocol.BackupRestoreResult
		_, line := call(r, "restore")
		json.Unmarshal(line, &res)
		return res
	}
	target := filepath.Join(dir, "restored")
	res := restore("latest", tree, target)
	if res.Status != "restored" || res.Files != 1 {
		t.Fatalf("restore %+v", res)
	}
	if b, err := os.ReadFile(filepath.Join(target, "data.txt")); err != nil || string(b) != strings.Repeat("version ", 3) {
		t.Fatalf("restored %q %v", b, err)
	}
	// The whole snapshot lands under its full path. On Windows restic
	// cannot set the time of read-only ancestors such as C:\Users, and the
	// restore says so.
	whole := filepath.Join(dir, "whole")
	res = restore("latest", "", whole)
	if res.Status != "restored" && !(res.Status == "incomplete" && strings.Contains(res.Error, "items were not restored completely")) {
		t.Fatalf("whole restore %+v", res)
	}
	if b, err := os.ReadFile(filepath.Join(whole, filepath.FromSlash(tree), "data.txt")); err != nil || string(b) != strings.Repeat("version ", 3) {
		t.Fatalf("restored %q %v", b, err)
	}
	if res := restore("latest", "", target); res.Status != "failed" || !strings.Contains(res.Error, "not empty") {
		t.Fatalf("restore into a non-empty directory %+v", res)
	}
	if res := restore("../etc", "", filepath.Join(dir, "other")); res.Status != "failed" || !strings.Contains(res.Error, "snapshot") {
		t.Fatalf("restore of an invalid snapshot %+v", res)
	}
	if res := restore("latest", "/missing/dir", filepath.Join(dir, "other")); res.Status != "failed" || res.Error == "" || strings.Contains(res.Error, "message_type") {
		t.Fatalf("restore of a missing directory %+v", res)
	}

	// Damage: a data pack goes missing.
	packs, _ := filepath.Glob(filepath.Join(repo, "data", "*", "*"))
	if len(packs) == 0 {
		t.Fatal("no packs")
	}
	for _, p := range packs {
		os.Remove(p)
	}
	_, line = call(one, "verify")
	if json.Unmarshal(line, &verified); verified.Status != "damaged" || !strings.Contains(verified.Error, "errors") {
		t.Fatalf("verify after damage %+v", verified)
	}
}

// TestPacksIn reads the packs restic check reports, and not the hashes it
// quotes in passing.
func TestPacksIn(t *testing.T) {
	output := `check all packs
pack 12c68ecd25c5083b64c6d6b4fcdadb948a965c57bd9a789c9418b5e865fdbe67 contains 2 errors: [blob 714dca48f6cdaeed7eba073da1927a30f5831dbab628549db0c03834cc6c8e9b: decrypting blob <data/714dca48> from 12c68ecd failed: ciphertext verification failed unexpected pack id 370773c6d0d80feec35e165c86e67e38bb71a0354fa7e3c54da96e9f3c92a89f]
pack 82164e7a0b7fb30ddf2b9efc2a463f1fb68f3c4430a6effcd10457344057f101: does not exist
The repository contains damaged pack files.
restic repair packs 12c68ecd25c5083b64c6d6b4fcdadb948a965c57bd9a789c9418b5e865fdbe67 204e0cc134c5633a4982d504e87515b2f99e4031c2d0e0ae85e85ab37c3d6d88
restic repair snapshots --forget`
	got := strings.Join(packsIn(output), " ")
	want := "12c68ecd25c5083b64c6d6b4fcdadb948a965c57bd9a789c9418b5e865fdbe67 82164e7a0b7fb30ddf2b9efc2a463f1fb68f3c4430a6effcd10457344057f101 204e0cc134c5633a4982d504e87515b2f99e4031c2d0e0ae85e85ab37c3d6d88"
	if got != want {
		t.Fatalf("packs %s", got)
	}
	if len(packsIn("no errors were found")) != 0 {
		t.Fatal("packs in a clean check")
	}
}

// TestBackupRestoreInPlace plans and restores selected paths back where
// they were backed up, overwriting as asked, without touching files the
// snapshot does not hold.
func TestBackupRestoreInPlace(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "app")
	os.MkdirAll(filepath.Join(src, "sub"), 0700)
	write := func(name, content string) { os.WriteFile(filepath.Join(src, name), []byte(content), 0600) }
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(src, name)); return string(b) }
	write("a.txt", "one")
	write("sub/b.txt", "two")
	// restic names a Windows path C:\x /C/x; a backup mount takes it back.
	tree := filepath.ToSlash(src)
	var mounts []BackupMount
	if vol := filepath.VolumeName(src); vol != "" {
		letter := strings.TrimSuffix(vol, ":")
		tree = "/" + letter + tree[len(vol):]
		mounts = []BackupMount{{Host: vol + `\`, Agent: vol + `\`}, {Host: "/" + letter, Agent: vol + `\`}}
	}
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: filepath.Join(dir, "d.sock"), Backups: true, Restic: restic, BackupMounts: mounts})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dest := agentprotocol.BackupDestination{ID: "a", Name: "primary", Repository: filepath.Join(dir, "repo"), Password: "p"}
	call := func(spec agentprotocol.Backup, action string) []byte {
		t.Helper()
		body, _ := json.Marshal(spec)
		var out bytes.Buffer
		if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &out, http.Header{}); err != nil {
			t.Fatal(err)
		}
		_, line, ok := strings.Cut(out.String(), agentprotocol.BackupResultMarker)
		if !ok {
			t.Fatalf("no result:\n%s", out.String())
		}
		return []byte(line)
	}
	var run agentprotocol.BackupResult
	json.Unmarshal(call(agentprotocol.Backup{Policy: "p", Name: "app", Host: "server-01", Sources: []agentprotocol.BackupSource{{Name: "files", Kind: "path", Paths: []string{src}}},
		Destinations: []agentprotocol.BackupDestination{dest}}, "run"), &run)
	if run.Status != "succeeded" {
		t.Fatalf("backup %+v", run)
	}
	snapshot := run.Destinations[0].Snapshots[0].ID
	restore := func(r agentprotocol.BackupRestore) agentprotocol.BackupRestoreResult {
		t.Helper()
		r.Snapshot = snapshot
		var res agentprotocol.BackupRestoreResult
		json.Unmarshal(call(agentprotocol.Backup{Name: "restore", Destinations: []agentprotocol.BackupDestination{dest}, Restore: &r}, "restore"), &res)
		return res
	}
	// Since the backup: a.txt changed, sub/b.txt is gone, c.txt is new.
	write("a.txt", "changed")
	os.Remove(filepath.Join(src, "sub", "b.txt"))
	write("c.txt", "new")

	plan := restore(agentprotocol.BackupRestore{Paths: []string{tree}, InPlace: true, Overwrite: "if-changed", DryRun: true})
	if plan.Status != "planned" || plan.Plan == nil || plan.Plan.Updated != 1 || plan.Plan.Restored < 1 || plan.Plan.Digest == "" {
		t.Fatalf("plan %+v %+v", plan, plan.Plan)
	}
	actions := map[string]string{}
	for _, i := range plan.Plan.Items {
		actions[path.Base(i.Path)] = i.Action
	}
	if actions["a.txt"] != "updated" || actions["b.txt"] != "restored" || read("a.txt") != "changed" {
		t.Fatalf("plan items %v, a.txt %q", actions, read("a.txt"))
	}
	// The same destination plans the same; a change shows in the digest.
	if again := restore(agentprotocol.BackupRestore{Paths: []string{tree}, InPlace: true, Overwrite: "if-changed", DryRun: true}); again.Plan.Digest != plan.Plan.Digest {
		t.Fatal("digest differs for the same destination")
	}
	write("a.txt", "changed again")
	if changed := restore(agentprotocol.BackupRestore{Paths: []string{tree}, InPlace: true, Overwrite: "if-changed", DryRun: true}); changed.Plan.Digest == plan.Plan.Digest {
		t.Fatal("digest kept after a change")
	}

	// Never overwrite: only what is missing comes back.
	res := restore(agentprotocol.BackupRestore{Paths: []string{tree}, InPlace: true, Overwrite: "never"})
	if res.Status != "restored" || read("a.txt") != "changed again" || read("sub/b.txt") != "two" || read("c.txt") != "new" {
		t.Fatalf("never %+v: %q %q %q", res, read("a.txt"), read("sub/b.txt"), read("c.txt"))
	}
	// One file, overwritten when changed.
	res = restore(agentprotocol.BackupRestore{Paths: []string{tree + "/a.txt"}, InPlace: true, Overwrite: "if-changed"})
	if res.Status != "restored" || read("a.txt") != "one" || read("c.txt") != "new" {
		t.Fatalf("file %+v: %q", res, read("a.txt"))
	}
	for _, bad := range []agentprotocol.BackupRestore{
		{InPlace: true},
		{Paths: []string{"relative"}, InPlace: true},
		{Paths: []string{tree + "/missing"}, InPlace: true},
		{Paths: []string{tree}, InPlace: true, Overwrite: "sometimes"},
	} {
		if res := restore(bad); res.Status != "failed" {
			t.Errorf("%+v: %+v", bad, res)
		}
	}
	// A read-only mount is refused before anything is written.
	if len(mounts) > 0 {
		c.config.BackupMounts = []BackupMount{mounts[0], {Host: mounts[1].Host, Agent: mounts[1].Agent, ReadOnly: true}}
		write("a.txt", "kept")
		if res := restore(agentprotocol.BackupRestore{Paths: []string{tree}, InPlace: true, Overwrite: "always"}); res.Status != "failed" || !strings.Contains(res.Error, "read-only") || read("a.txt") != "kept" {
			t.Fatalf("read-only %+v", res)
		}
	}
}

// TestBackupRestoreTest restores into a temporary directory, verifies and
// reads every file back, removes the directory, and fails when the data
// does not come back intact.
func TestBackupRestoreTest(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "app")
	os.MkdirAll(filepath.Join(src, "sub"), 0700)
	random := make([]byte, 200000)
	rand.Read(random)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("one"), 0600)
	os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("two"), 0600)
	os.WriteFile(filepath.Join(src, "data.bin"), random, 0600)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: filepath.Join(dir, "d.sock"), Backups: true, BackupCommands: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	repo := filepath.Join(dir, "repo")
	dest := agentprotocol.BackupDestination{ID: "a", Name: "primary", Repository: repo, Password: "p"}
	var checks []agentprotocol.BackupHook
	call := func(spec agentprotocol.Backup, action string) []byte {
		t.Helper()
		body, _ := json.Marshal(spec)
		var out bytes.Buffer
		if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &out, http.Header{}); err != nil {
			t.Fatal(err)
		}
		_, line, _ := strings.Cut(out.String(), agentprotocol.BackupResultMarker)
		return []byte(line)
	}
	var run agentprotocol.BackupResult
	json.Unmarshal(call(agentprotocol.Backup{Policy: "p", Name: "app", Host: "server-01", Sources: []agentprotocol.BackupSource{{Name: "files", Kind: "path", Paths: []string{src}}},
		Destinations: []agentprotocol.BackupDestination{dest}}, "run"), &run)
	snapshot := run.Destinations[0].Snapshots[0].ID
	test := func(paths ...string) agentprotocol.BackupRestoreTestResult {
		t.Helper()
		var res agentprotocol.BackupRestoreTestResult
		json.Unmarshal(call(agentprotocol.Backup{Name: "restore-test", Destinations: []agentprotocol.BackupDestination{dest}, Hooks: checks,
			Env: map[string]string{"BACKUP_HELPER": "1"}, Restore: &agentprotocol.BackupRestore{Snapshot: snapshot, Paths: paths}}, "restore-test"), &res)
		return res
	}
	res := test()
	if res.Status != "passed" || res.Verified != 3 || res.VerifiedBytes != 200006 || !res.CleanedUp || res.ProblemCount != 0 {
		t.Fatalf("intact %+v", res)
	}
	if _, err := os.Stat(res.Target); !os.IsNotExist(err) {
		t.Fatalf("%s kept: %v", res.Target, err)
	}
	// Evidence: the same snapshot restores to the same manifest, and the
	// recovery is timed.
	e := res.Evidence
	if e == nil || len(e.ManifestDigest) != 64 || e.Files != 3 || e.Bytes != 200006 || e.RestoreSeconds <= 0 || e.TotalSeconds < e.RestoreSeconds {
		t.Fatalf("evidence %+v", e)
	}
	if again := test(); again.Evidence.ManifestDigest != e.ManifestDigest {
		t.Fatal("the manifest differs for the same snapshot")
	}
	// Recovery checks run on the restored data, at its own paths.
	helper := func(args ...string) agentprotocol.BackupHook {
		return agentprotocol.BackupHook{Name: "config", Phase: "check", Command: os.Args[0], Args: append([]string{"-test.run=^TestBackupHelperProcess$", "--", "check"}, args...), Timeout: 60}
	}
	appPath := strings.TrimPrefix(treePath(src), "/") + "/a.txt"
	checks = []agentprotocol.BackupHook{helper(appPath, "one")}
	if res := test(); res.Status != "passed" || len(res.Checks) != 1 || res.Checks[0].Status != "passed" || !strings.Contains(res.Checks[0].Output, "is intact in snapshot "+snapshot[:8]) ||
		res.Evidence.CheckSeconds <= 0 {
		t.Fatalf("check %+v", res)
	}
	checks = []agentprotocol.BackupHook{helper(appPath, "something else")}
	if res := test(); res.Status != "failed" || res.Checks[0].Status != "failed" || res.Checks[0].ExitCode != 1 || !strings.Contains(res.Problems[0], "check config") {
		t.Fatalf("failing check %+v", res)
	}
	checks = nil
	if res := test(treePath(filepath.Join(src, "sub"))); res.Status != "passed" || res.Verified != 1 {
		t.Fatalf("one directory %+v", res)
	}
	// A damaged data pack: the snapshot no longer restores intact.
	packs, _ := filepath.Glob(filepath.Join(repo, "data", "*", "*"))
	var largest string
	var most int64
	for _, p := range packs {
		if info, _ := os.Stat(p); info.Size() > most {
			largest, most = p, info.Size()
		}
	}
	f, _ := os.OpenFile(largest, os.O_WRONLY, 0)
	f.WriteAt([]byte("garbage-garbage-garbage"), most/3)
	f.Close()
	res = test()
	if res.Status != "failed" || res.ProblemCount == 0 || len(res.Problems) == 0 || !res.CleanedUp {
		t.Fatalf("damaged %+v", res)
	}
	if res := (func() agentprotocol.BackupRestoreTestResult { snapshot = "latest"; return test() })(); res.Status != "failed" {
		t.Fatalf("latest %+v", res)
	}
}
