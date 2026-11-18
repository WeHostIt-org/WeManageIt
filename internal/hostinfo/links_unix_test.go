//go:build unix

package hostinfo

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestPartLinksInsideRoot: a part file's name swapped for a link to a file
// inside the root (which os.Root would follow) or a hard link to one is
// refused, and the other file keeps its mode and content.
func TestPartLinksInsideRoot(t *testing.T) {
	root := t.TempDir()
	victim := filepath.Join(root, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	unchanged := func() {
		t.Helper()
		info, err := os.Stat(victim)
		if b, _ := os.ReadFile(victim); err != nil || string(b) != "keep" || info.Mode().Perm() != 0o600 {
			t.Fatalf("victim changed: %q %v %v", b, info.Mode(), err)
		}
		if _, err := os.Stat(filepath.Join(root, "a.txt")); err == nil {
			t.Fatal("a link was put in place")
		}
	}
	part := filepath.Join(root, PartPrefix+"33333333")
	if err := os.Symlink("victim.txt", part); err != nil {
		t.Fatal(err)
	}
	if _, err := Commit(root, "/"+PartPrefix+"33333333", "/a.txt", Change{Mode: "0777"}); code(t, err) != 400 {
		t.Fatalf("committed a link inside the root: %v", err)
	}
	r, _ := os.OpenRoot(root)
	defer r.Close()
	if _, err := OpenPart(r, PartPrefix+"33333333", os.O_WRONLY|os.O_CREATE); code(t, err) != 400 {
		t.Fatalf("opened a link inside the root as a part: %v", err)
	}
	unchanged()
	os.Remove(part)
	if err := os.Link(victim, part); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	if _, err := Commit(root, "/"+PartPrefix+"33333333", "/a.txt", Change{Mode: "0777"}); code(t, err) != 400 {
		t.Fatalf("committed a hard link: %v", err)
	}
	if _, err := OpenPart(r, PartPrefix+"33333333", os.O_WRONLY); code(t, err) != 400 {
		t.Fatalf("opened a hard link as a part: %v", err)
	}
	unchanged()
}

// TestPlaceSwapped: a temporary file's name swapped for a link after it
// was written gets no mode from the agent, and the swap is reported.
func TestPlaceSwapped(t *testing.T) {
	root := t.TempDir()
	victim := filepath.Join(root, "victim.txt")
	os.WriteFile(victim, []byte("keep"), 0o600)
	r, _ := os.OpenRoot(root)
	defer r.Close()
	f, err := openNoFollow(r, "tmp", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, "tmp"))
	os.Symlink("victim.txt", filepath.Join(root, "tmp"))
	if err := place(r, f, "tmp", "a.txt", 0o777, nil); code(t, err) != 409 {
		t.Fatalf("swap not noticed: %v", err)
	}
	if info, _ := os.Stat(victim); info.Mode().Perm() != 0o600 {
		t.Fatalf("victim mode %v", info.Mode())
	}
}

// TestReadRefusesFIFO: reading or hashing a FIFO is refused at once rather
// than blocking.
func TestReadRefusesFIFO(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Skip("FIFOs unavailable:", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := Read(root, "/pipe"); code(t, err) != 400 {
			t.Errorf("read a FIFO: %v", err)
		}
		if _, _, err := Hash(root, "/pipe", 0, -1); code(t, err) != 400 {
			t.Errorf("hashed a FIFO: %v", err)
		}
		r, _ := os.OpenRoot(root)
		defer r.Close()
		if _, _, err := OpenRead(r, "pipe"); err == nil {
			t.Error("opened a FIFO")
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}
