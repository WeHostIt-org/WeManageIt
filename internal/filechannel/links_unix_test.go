//go:build unix

package filechannel

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/terminal"
)

// TestPartLinksInsideRoot: a part file named by a symlink or a hard link to
// another file inside the root (which os.Root would follow) is neither
// written nor committed, and that file keeps its content and mode.
func TestPartLinksInsideRoot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	victim := filepath.Join(root, "victim.txt")
	os.WriteFile(victim, []byte("keep"), 0o600)
	part := hostinfo.PartPrefix + "44444444"
	c := open(t, root, terminal.FilesSpec{Root: "/"})
	check := func(kind string) {
		t.Helper()
		if f, err := c.OpenFile("/"+part, os.O_WRONLY|os.O_CREATE); err == nil {
			_, err = f.Write([]byte("changed"))
			cerr := f.Close()
			if err == nil && cerr == nil {
				t.Fatalf("wrote through a %s", kind)
			}
		}
		if _, err := c.Commit(ctx, "/"+part, "/a.txt", hostinfo.Change{Mode: "0777"}); err == nil {
			t.Fatalf("committed a %s", kind)
		}
		info, err := os.Stat(victim)
		if b, _ := os.ReadFile(victim); err != nil || string(b) != "keep" || info.Mode().Perm() != 0o600 {
			t.Fatalf("victim changed through a %s: %q %v", kind, b, info.Mode())
		}
		os.Remove(filepath.Join(root, part))
	}
	if err := os.Symlink("victim.txt", filepath.Join(root, part)); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	check("symlink")
	if err := os.Link(victim, filepath.Join(root, part)); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	check("hard link")
}

// TestFIFONotRead: a FIFO is refused at once, also on a read-only channel.
func TestFIFONotRead(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Skip("FIFOs unavailable:", err)
	}
	c := open(t, root, terminal.FilesSpec{Root: "/", ReadOnly: true})
	done := make(chan error, 1)
	go func() {
		f, err := c.Open("/pipe")
		if err == nil {
			_, err = f.Read(make([]byte, 1))
			f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("read a FIFO")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}

// TestShareLinksStayInside: a link in a share that leads out of it (still
// inside the host root) is never followed for reads or changes, and a
// share whose own path passes through a link is refused.
func TestShareLinksStayInside(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "srv", "share"), 0o755)
	os.MkdirAll(filepath.Join(root, "srv", "other"), 0o755)
	os.WriteFile(filepath.Join(root, "srv", "other", "secret.txt"), []byte("outside"), 0o644)
	os.Symlink("../other", filepath.Join(root, "srv", "share", "out"))
	os.Symlink("/srv/other", filepath.Join(root, "srv", "share", "abs"))
	os.Symlink("share", filepath.Join(root, "srv", "via"))
	c := open(t, root, terminal.FilesSpec{Root: "/srv/share"})
	for _, p := range []string{"/out/secret.txt", "/abs/secret.txt"} {
		if f, err := c.Open(p); err == nil {
			f.Close()
			t.Fatalf("read %s through a link out of the share", p)
		}
		if _, _, err := c.Hash(ctx, p, 0, -1); err == nil {
			t.Fatalf("hashed %s through a link out of the share", p)
		}
	}
	for _, p := range []string{"/out/new", "/abs/new"} {
		if err := c.Mkdir(p); err == nil {
			t.Fatalf("mkdir %s through a link out of the share", p)
		}
		if f, err := c.Create(p + ".txt"); err == nil {
			f.Write([]byte("x"))
			if f.Close() == nil {
				t.Fatalf("wrote %s through a link out of the share", p)
			}
		}
	}
	if _, err := c.Change(ctx, "delete", "/out/secret.txt", hostinfo.Change{}); err == nil {
		t.Fatal("deleted through a link out of the share")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "srv", "other", "secret.txt")); string(b) != "outside" {
		t.Fatal("the file outside changed")
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "srv", "other")); len(entries) != 1 {
		t.Fatalf("something was created outside: %v", entries)
	}
	// Removing the link itself is a change inside the share.
	if _, err := c.Change(ctx, "delete", "/out", hostinfo.Change{}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSession(root, terminal.FilesSpec{Root: "/srv/via"}); err == nil {
		t.Fatal("opened a share through a link")
	}
}
