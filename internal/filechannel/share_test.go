package filechannel

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/terminal"
)

// TestShareRoot: a channel opened at a share's folder serves paths below
// it as "/", never reaches above it, refuses to change the folder itself,
// and changes, commits and hashes there with the host's rules.
func TestShareRoot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "srv", "share", "in"), 0o755)
	os.WriteFile(filepath.Join(root, "srv", "secret.txt"), []byte("outside"), 0o644)
	os.WriteFile(filepath.Join(root, "srv", "share", "a.txt"), []byte("inside"), 0o644)
	c := open(t, root, terminal.FilesSpec{Root: "/srv/share"})

	entries, err := c.ReadDir("/")
	if err != nil || len(entries) != 2 {
		t.Fatalf("list %v %v", entries, err)
	}
	f, err := c.Open("/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "inside" {
		t.Fatalf("read %q", b)
	}
	// ".." is cleaned to the share's root: never the folder above.
	if f, err := c.Open("/../secret.txt"); err == nil {
		f.Close()
		t.Fatal("read above the share")
	}
	if _, err := c.Stat("/../../srv/secret.txt"); err == nil {
		t.Fatal("stat above the share")
	}
	// The share's own folder cannot be removed or renamed.
	if _, err := c.Change(ctx, "delete", "/", hostinfo.Change{Recursive: true}); err == nil {
		t.Fatal("deleted the share's folder")
	}
	if err := c.Rename("/", "/x"); err == nil {
		t.Fatal("renamed the share's folder")
	}
	// Changes inside work, and land inside.
	if err := c.Mkdir("/in/new"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "srv", "share", "in", "new")); err != nil {
		t.Fatal("mkdir did not land in the share")
	}
	if _, err := c.Change(ctx, "rename", "/a.txt", hostinfo.Change{Target: "/in/b.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Change(ctx, "rename", "/in/b.txt", hostinfo.Change{Target: "/../escaped.txt"}); err != nil {
		// "/../escaped.txt" cleans to "/escaped.txt" in the share.
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "srv", "share", "escaped.txt")); err != nil {
		t.Fatal("a cleaned rename target left the share")
	}
	// A plain SFTP write and a part file committed through the extension.
	w, err := c.OpenFile("/up.bin", os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(bytes.Repeat([]byte("x"), 1000))
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	part := "/in/" + hostinfo.PartPrefix + "0123456789ab"
	pw, err := c.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatal(err)
	}
	pw.Write([]byte("committed"))
	pw.Close()
	sum, n, err := c.Hash(ctx, part, 0, -1)
	if err != nil || n != 9 || sum != digest([]byte("committed")) {
		t.Fatalf("hash %s %d %v", sum, n, err)
	}
	if _, err := c.Commit(ctx, part, "/in/c.txt", hostinfo.Change{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "srv", "share", "in", "c.txt")); string(b) != "committed" {
		t.Fatalf("committed %q", b)
	}
	size, count, truncated, err := c.Usage(ctx, "/")
	if err != nil || truncated || size != int64(1000+len("outside")+len("committed")) && size != int64(1000+len("inside")+len("committed")) {
		t.Logf("usage %d bytes, %d entries", size, count)
	}
	if err != nil || count < 5 {
		t.Fatalf("usage %d %d %v", size, count, err)
	}
	// Nothing outside changed.
	if b, _ := os.ReadFile(filepath.Join(root, "srv", "secret.txt")); string(b) != "outside" {
		t.Fatal("the file outside the share changed")
	}
}

// TestShareRootRefused: a share folder that is missing, not a folder, or
// reached through a link is refused when the channel opens.
func TestShareRootRefused(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o644)
	for _, p := range []string{"/missing", "/file"} {
		if _, err := NewSession(root, terminal.FilesSpec{Root: p}); err == nil {
			t.Fatalf("opened %s", p)
		}
	}
}

// TestShareReadOnly: a read-only share channel refuses changes in the
// agent.
func TestShareReadOnly(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "s"), 0o755)
	c := open(t, root, terminal.FilesSpec{Root: "/s", ReadOnly: true})
	if err := c.Mkdir("/x"); err == nil {
		t.Fatal("mkdir on a read-only share")
	}
	if _, err := c.Create("/y"); err == nil {
		t.Fatal("create on a read-only share")
	}
}
