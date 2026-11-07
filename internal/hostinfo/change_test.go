package hostinfo

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func code(t *testing.T, err error) int {
	t.Helper()
	var h *Error
	if !errors.As(err, &h) {
		t.Fatalf("not a host error: %v", err)
	}
	return h.Status
}

func sum(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

func TestWrite(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "srv"), 0o755); err != nil {
		t.Fatal(err)
	}
	e, err := Write(root, "/srv/app.env", Change{Create: true}, strings.NewReader("A=1\n"))
	if err != nil || e.Type != "file" || e.Size != 4 {
		t.Fatalf("create: %+v %v", e, err)
	}
	if _, err = Write(root, "/srv/app.env", Change{Create: true}, strings.NewReader("x")); code(t, err) != 409 {
		t.Fatal("create over an existing file")
	}
	// An edit saves only over the content it opened.
	if _, err = Write(root, "/srv/app.env", Change{Expect: sum("other")}, strings.NewReader("A=2\n")); code(t, err) != 409 {
		t.Fatal("stale edit saved")
	}
	if _, err = Write(root, "/srv/app.env", Change{Expect: sum("A=1\n")}, strings.NewReader("A=2\n")); err != nil {
		t.Fatal(err)
	}
	f, err := Read(root, "/srv/app.env")
	if err != nil || string(f.Content) != "A=2\n" || f.SHA256 != sum("A=2\n") {
		t.Fatalf("read back %+v %v", f, err)
	}
	if _, err = Write(root, "/srv/gone.env", Change{Expect: sum("x")}, strings.NewReader("x")); code(t, err) != 409 {
		t.Fatal("edit of a deleted file saved")
	}
	// Too large: refused, and no temporary file is left behind.
	big := bytes.NewReader(make([]byte, MaxUploadBytes+1))
	if _, err = Write(root, "/srv/big.bin", Change{}, big); code(t, err) != 400 {
		t.Fatalf("oversized write: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "srv"))
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
	if _, err = Write(root, "/srv", Change{}, strings.NewReader("x")); code(t, err) != 400 {
		t.Fatal("wrote over a folder")
	}
	for _, p := range []string{"/", "/proc/sys/kernel/hostname", "/sys/x", "/dev/sda", "/../etc/passwd"} {
		if _, err = Write(root, p, Change{}, strings.NewReader("x")); err == nil {
			t.Errorf("wrote %s", p)
		}
	}
	if runtime.GOOS != "windows" {
		if _, err = Write(root, "/srv/run.sh", Change{Mode: "0750"}, strings.NewReader("#!/bin/sh\n")); err != nil {
			t.Fatal(err)
		}
		if info, _ := os.Stat(filepath.Join(root, "srv", "run.sh")); info.Mode().Perm() != 0o750 {
			t.Fatalf("mode %v", info.Mode())
		}
		// A replaced file keeps its mode.
		if _, err = Write(root, "/srv/run.sh", Change{Mode: "0600"}, strings.NewReader("#!/bin/sh\necho\n")); err != nil {
			t.Fatal(err)
		}
		if info, _ := os.Stat(filepath.Join(root, "srv", "run.sh")); info.Mode().Perm() != 0o750 {
			t.Fatalf("replaced mode %v", info.Mode())
		}
	}
}

func TestMkdirRenameDeleteChmod(t *testing.T) {
	root := t.TempDir()
	if _, err := Mkdir(root, "/a", Change{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Mkdir(root, "/a", Change{}); code(t, err) != 409 {
		t.Fatal("mkdir over an existing folder")
	}
	if _, err := Mkdir(root, "/x/y", Change{}); code(t, err) != 404 {
		t.Fatalf("mkdir without a parent: %v", err)
	}
	if _, err := Write(root, "/a/f.txt", Change{}, strings.NewReader("f")); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(root, "/g.txt", Change{}, strings.NewReader("g")); err != nil {
		t.Fatal(err)
	}
	if _, err := Rename(root, "/g.txt", Change{Target: "/a/f.txt"}); code(t, err) != 409 {
		t.Fatal("rename over an existing file")
	}
	if _, err := Rename(root, "/a", Change{Target: "/a/b"}); code(t, err) != 400 {
		t.Fatal("moved a folder into itself")
	}
	e, err := Rename(root, "/g.txt", Change{Target: "/a/g.txt"})
	if err != nil || e.Name != "g.txt" {
		t.Fatalf("rename %+v %v", e, err)
	}
	if err = Delete(root, "/a", Change{}); code(t, err) != 409 {
		t.Fatalf("deleted a folder that is not empty: %v", err)
	}
	if err = Delete(root, "/a/g.txt", Change{}); err != nil {
		t.Fatal(err)
	}
	if err = Delete(root, "/a", Change{Recursive: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Fatal("folder still there")
	}
	if err = Delete(root, "/", Change{Recursive: true}); code(t, err) != 400 {
		t.Fatal("deleted the root")
	}
	if _, err = Chmod(root, "/missing", Change{Mode: "0644"}); code(t, err) != 404 {
		t.Fatal("chmod of a missing file")
	}
	if _, err = Write(root, "/c.txt", Change{}, strings.NewReader("c")); err != nil {
		t.Fatal(err)
	}
	if _, err = Chmod(root, "/c.txt", Change{Mode: "9"}); code(t, err) != 400 {
		t.Fatal("accepted a mode that is not octal")
	}
	if runtime.GOOS != "windows" {
		if e, err = Chmod(root, "/c.txt", Change{Mode: "0640"}); err != nil || e.Mode != "-rw-r-----" {
			t.Fatalf("chmod %+v %v", e, err)
		}
	}
}

// A link that points outside the root is removed, never followed: deleting
// it leaves its target alone, and a write through it is refused.
func TestLinksStayInsideRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := Write(root, "/out/keep.txt", Change{}, strings.NewReader("x")); err == nil {
		t.Fatal("wrote through a link out of the root")
	}
	if err := Delete(root, "/out/keep.txt", Change{}); err == nil {
		t.Fatal("deleted through a link out of the root")
	}
	if err := Delete(root, "/out", Change{Recursive: true}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "keep" {
		t.Fatalf("target changed: %q %v", b, err)
	}
}
