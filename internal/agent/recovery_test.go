package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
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
