//go:build linux

package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A restored tree is removed without changing anything its links point at:
// absolute and relative links to files, a link to a directory and a hard
// link to a file outside all keep their modes and their contents, and the
// read-only directories of the tree itself still go.
func TestRemovingARestoredTreeNeverFollowsLinks(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	secretDir := filepath.Join(outside, "dir")
	secret := filepath.Join(outside, "secret")
	hard := filepath.Join(outside, "hard")
	must(t, os.MkdirAll(secretDir, 0o755))
	must(t, os.WriteFile(secret, []byte("keep"), 0o600))
	must(t, os.WriteFile(hard, []byte("keep"), 0o640))
	must(t, os.WriteFile(filepath.Join(secretDir, "inner"), []byte("keep"), 0o600))
	must(t, os.Chmod(secretDir, 0o555))
	defer os.Chmod(secretDir, 0o755)

	restored := filepath.Join(base, "restore-test-1")
	ro := filepath.Join(restored, "root", "srv", "app")
	must(t, os.MkdirAll(ro, 0o755))
	must(t, os.Symlink(secret, filepath.Join(ro, "absolute")))
	must(t, os.Symlink("../../../../outside/secret", filepath.Join(ro, "relative")))
	must(t, os.Symlink(secretDir, filepath.Join(ro, "dirlink")))
	must(t, os.Link(hard, filepath.Join(ro, "hardlink")))
	must(t, os.WriteFile(filepath.Join(ro, "data"), []byte("x"), 0o400))
	// Restored directories are often read-only.
	must(t, os.Chmod(ro, 0o500))
	must(t, os.Chmod(filepath.Dir(ro), 0o500))

	if err := removeRestored(restored); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(restored); !os.IsNotExist(err) {
		t.Fatalf("the restored tree is still there: %v", err)
	}
	for p, want := range map[string]os.FileMode{secret: 0o600, hard: 0o640, secretDir: 0o555} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("%s is gone: %v", p, err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s changed to %v through a link", p, info.Mode().Perm())
		}
	}
	for _, p := range []string{secret, hard, filepath.Join(secretDir, "inner")} {
		if b, err := os.ReadFile(p); err != nil || string(b) != "keep" {
			t.Fatalf("%s: %q %v", p, b, err)
		}
	}
	// A link as the tree itself is not removed through.
	link := filepath.Join(base, "restore-test-2")
	must(t, os.Symlink(outside, link))
	if err := removeRestored(link); err == nil {
		t.Fatal("removed through a link")
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatal(err)
	}
}

// Fixing up a restored system's directories never passes a link out of it.
func TestRestoredSystemDirectoriesAreReachedWithoutLinks(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	elsewhere := filepath.Join(base, "elsewhere")
	must(t, os.MkdirAll(filepath.Join(target, "run"), 0o755))
	must(t, os.MkdirAll(filepath.Join(elsewhere, "tmp"), 0o700))
	must(t, os.Symlink(elsewhere, filepath.Join(target, "var")))
	if !insideWithoutLinks(target, filepath.Join(target, "run")) {
		t.Fatal("a real directory counts as outside")
	}
	if insideWithoutLinks(target, filepath.Join(target, "var")) {
		t.Fatal("a link out of the tree counts as inside")
	}
	must(t, os.Symlink(filepath.Join(elsewhere, "tmp"), filepath.Join(target, "tmp")))
	if err := makeDirWritableMode(filepath.Join(target, "tmp"), 0o777); err == nil {
		t.Fatal("changed a directory through a link")
	}
	if info, _ := os.Stat(filepath.Join(elsewhere, "tmp")); info.Mode().Perm() != 0o700 {
		t.Fatalf("mode changed to %v", info.Mode().Perm())
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Stale restore test directories are swept: only the agent's own names,
// only real directories it owns, only old ones, and never through a link.
func TestStaleRestoreTestDirectoriesAreSweptSafely(t *testing.T) {
	state := t.TempDir()
	outside := t.TempDir()
	keep := filepath.Join(outside, "keep")
	must(t, os.WriteFile(keep, []byte("keep"), 0o600))
	old := filepath.Join(state, "restore-test-old")
	must(t, os.MkdirAll(filepath.Join(old, "root"), 0o700))
	must(t, os.Symlink(keep, filepath.Join(old, "link")))
	must(t, os.Chmod(filepath.Join(old, "root"), 0o500))
	young := filepath.Join(state, "restore-test-young")
	must(t, os.Mkdir(young, 0o700))
	other := filepath.Join(state, "backups")
	must(t, os.Mkdir(other, 0o700))
	must(t, os.Symlink(outside, filepath.Join(state, "restore-test-link")))
	past := time.Now().Add(-2 * time.Hour)
	must(t, os.Chtimes(old, past, past))
	must(t, os.Chtimes(other, past, past))
	removed := sweepRestoreTests(state, time.Hour)
	if len(removed) != 1 || removed[0] != old {
		t.Fatalf("removed %v", removed)
	}
	for _, p := range []string{young, other, keep, filepath.Join(state, "restore-test-link")} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s is gone: %v", p, err)
		}
	}
	if info, _ := os.Stat(keep); info.Mode().Perm() != 0o600 {
		t.Fatalf("a file outside changed to %v", info.Mode().Perm())
	}
}
