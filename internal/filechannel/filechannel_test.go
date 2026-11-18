package filechannel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/terminal"
)

// pipe connects Core's client straight to the agent's session, as
// terminal.Serve and terminal.Remote do over the WebSocket.
type pipe struct{ s terminal.Session }

func (p pipe) Read(b []byte) (int, error)  { return p.s.Read(b) }
func (p pipe) Write(b []byte) (int, error) { return p.s.Write(b) }
func (p pipe) Close() error                { return p.s.Close() }

func open(t *testing.T, root string, spec terminal.FilesSpec) *Client {
	t.Helper()
	s, err := NewSession(root, spec)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(pipe{s})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func status(t *testing.T, err error) int {
	t.Helper()
	var h *hostinfo.Error
	if !errors.As(HostError(err), &h) {
		t.Fatalf("not a host error: %v", err)
	}
	return h.Status
}

func digest(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// A part file is written in two pieces (the second at an offset, as a
// resumed upload), verified with the hash extension and committed; part
// files stay out of listings.
func TestResumeHashCommit(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "data"), 0o755)
	c := open(t, root, terminal.FilesSpec{Root: "/"})
	content := make([]byte, 3<<20+123)
	rand.Read(content)
	part := "/data/" + hostinfo.PartPrefix + "0123456789abcdef"
	f, err := c.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatal(err)
	}
	half := int64(len(content) / 2)
	if _, err = f.ReadFrom(bytes.NewReader(content[:half])); err != nil {
		t.Fatal(err)
	}
	f.Close()
	// The upload is interrupted; where does the part stand?
	info, err := c.Lstat(part)
	if err != nil || info.Size() != half {
		t.Fatalf("part %v %v", info, err)
	}
	if sum, n, err := c.Hash(ctx, part, 0, -1); err != nil || n != half || sum != digest(content[:half]) {
		t.Fatalf("hash of the first half %s %d %v", sum, n, err)
	}
	// Resumed: appended at the offset, without truncating.
	f, err = c.OpenFile(part, os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Seek(half, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err = f.ReadFrom(bytes.NewReader(content[half:])); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if sum, n, err := c.Hash(ctx, part, 0, -1); err != nil || n != int64(len(content)) || sum != digest(content) {
		t.Fatalf("hash %s %d %v", sum, n, err)
	}
	if sum, n, err := c.Hash(ctx, part, 10, 20); err != nil || n != 20 || sum != digest(content[10:30]) {
		t.Fatalf("range hash %s %d %v", sum, n, err)
	}
	list, err := c.ReadDir("/data")
	if err != nil || len(list) != 0 {
		t.Fatalf("listing shows the part: %v %v", list, err)
	}
	if _, err = c.Commit(ctx, part, "/data/sub/x.bin", hostinfo.Change{}); status(t, err) != 400 {
		t.Fatal("committed into another folder")
	}
	e, err := c.Commit(ctx, part, "/data/x.bin", hostinfo.Change{Create: true})
	if err != nil || e.Size != int64(len(content)) {
		t.Fatalf("commit %+v %v", e, err)
	}
	got, err := os.ReadFile(filepath.Join(root, "data", "x.bin"))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("content differs")
	}
	// Downloads read it back with concurrent reads.
	r, err := c.Open("/data/x.bin")
	if err != nil {
		t.Fatal(err)
	}
	var back bytes.Buffer
	if _, err = r.WriteTo(&back); err != nil || !bytes.Equal(back.Bytes(), content) {
		t.Fatalf("download differs: %v", err)
	}
	r.Close()
	// A second commit over it with Create is refused (the conflict check).
	f, _ = c.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	f.Write([]byte("new"))
	f.Close()
	if _, err = c.Commit(ctx, part, "/data/x.bin", hostinfo.Change{Create: true}); status(t, err) != 409 {
		t.Fatal("replaced a file with create")
	}
	if _, err = c.Commit(ctx, part, "/data/x.bin", hostinfo.Change{Expect: digest([]byte("stale"))}); status(t, err) != 409 {
		t.Fatal("replaced a file that changed")
	}
	if err = c.RemovePart(ctx, part); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "data", hostinfo.PartPrefix+"0123456789abcdef")); !os.IsNotExist(err) {
		t.Fatal("part not removed")
	}
}

// A plain SFTP write goes to a part file that replaces the target when it
// is closed, so a broken transfer never leaves half a file.
func TestPlainWrite(t *testing.T) {
	root := t.TempDir()
	c := open(t, root, terminal.FilesSpec{})
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("old"), 0o640)
	f, err := c.OpenFile("/a.txt", os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("new content"))
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "old" {
		t.Fatal("changed before close")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "new content" {
		t.Fatalf("content %q", b)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(root, "a.txt")); info.Mode().Perm() != 0o640 {
			t.Fatalf("mode not kept: %v", info.Mode())
		}
	}
	// An exclusive create is refused when the handle closes.
	if f, err = c.OpenFile("/a.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL); err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("other"))
	if err = f.Close(); status(t, err) != 400 && status(t, err) != 409 {
		t.Fatalf("exclusive create over a file: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "new content" {
		t.Fatalf("replaced by an exclusive create: %q", b)
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if hostinfo.IsPart(e.Name()) {
			t.Fatalf("part left: %s", e.Name())
		}
	}
	// Writing into the middle of an existing file is not offered.
	if _, err = c.OpenFile("/a.txt", os.O_WRONLY); err == nil {
		t.Fatal("opened an existing file for a partial write")
	}
	// mkdir, rename, chmod and remove through SFTP use hostinfo.
	if err = c.Mkdir("/d"); err != nil {
		t.Fatal(err)
	}
	if err = c.Rename("/a.txt", "/d/a.txt"); err != nil {
		t.Fatal(err)
	}
	if err = c.Remove("/d"); err == nil {
		t.Fatal("removed a folder that is not empty")
	}
	if err = c.Remove("/d/a.txt"); err != nil {
		t.Fatal(err)
	}
	if err = c.RemoveDirectory("/d"); err != nil {
		t.Fatal(err)
	}
	if err = c.Symlink("/etc/passwd", "/link"); err == nil {
		t.Fatal("made a link")
	}
}

// The hostinfo refusals apply to every change on the channel.
func TestRefusals(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, d := range []string{"proc", "sys", "dev", "srv"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	c := open(t, root, terminal.FilesSpec{Root: "/"})
	for _, p := range []string{"/", "/proc/x", "/sys/kernel/x", "/dev/sda"} {
		if _, err := c.Change(ctx, "mkdir", p, hostinfo.Change{}); err == nil {
			t.Errorf("mkdir %s", p)
		}
		if _, err := c.OpenFile(p+"/f", os.O_WRONLY|os.O_CREATE|os.O_TRUNC); err == nil && p != "/" {
			t.Errorf("write below %s", p)
		}
		if err := c.Mkdir(p + "/new"); err == nil && p != "/" {
			t.Errorf("sftp mkdir below %s", p)
		}
	}
	if err := c.RemoveDirectory("/srv"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveDirectory("/"); err == nil {
		t.Fatal("removed the root")
	}
	if _, err := c.Change(ctx, "write", "/srv/x", hostinfo.Change{}); status(t, err) != 400 {
		t.Fatal("write through the change request")
	}
	if _, err := c.Change(ctx, "delete", "/missing", hostinfo.Change{}); status(t, err) != 404 {
		t.Fatal("delete of a missing file")
	}
	// ".." cannot leave the root.
	if _, err := c.Stat("/../../../../etc/passwd"); err == nil {
		if _, err := os.Stat(filepath.Join(root, "etc", "passwd")); err != nil {
			t.Fatal("read outside the root")
		}
	}
	if _, err := NewSession(root, terminal.FilesSpec{Root: "/srv"}); err == nil {
		t.Fatal("served another root")
	}
	if _, err := NewSession("", terminal.FilesSpec{}); err == nil || !strings.Contains(err.Error(), "-host-root") {
		t.Fatalf("served without a host root: %v", err)
	}
}

// A read-only channel refuses every change in the agent itself.
func TestReadOnly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644)
	c := open(t, root, terminal.FilesSpec{Root: "/", ReadOnly: true})
	if _, err := c.OpenFile("/b.txt", os.O_WRONLY|os.O_CREATE|os.O_TRUNC); status(t, err) != 403 {
		t.Fatalf("write: %v", err)
	}
	if _, err := c.OpenFile("/"+hostinfo.PartPrefix+"00000000", os.O_WRONLY|os.O_CREATE); status(t, err) != 403 {
		t.Fatalf("part write: %v", err)
	}
	if err := c.Mkdir("/d"); status(t, err) != 403 {
		t.Fatalf("mkdir: %v", err)
	}
	if err := c.Remove("/a.txt"); status(t, err) != 403 {
		t.Fatalf("remove: %v", err)
	}
	if err := c.Chmod("/a.txt", 0o600); status(t, err) != 403 {
		t.Fatalf("chmod: %v", err)
	}
	if err := c.PosixRename("/a.txt", "/b.txt"); status(t, err) != 403 {
		t.Fatalf("rename: %v", err)
	}
	for _, f := range []func() error{
		func() error { _, err := c.Change(ctx, "mkdir", "/d", hostinfo.Change{}); return err },
		func() error {
			_, err := c.Commit(ctx, "/"+hostinfo.PartPrefix+"00000000", "/a.txt", hostinfo.Change{})
			return err
		},
		func() error { return c.RemovePart(ctx, "/"+hostinfo.PartPrefix+"00000000") },
	} {
		if err := f(); status(t, err) != 403 {
			t.Fatalf("extended change on a read-only channel: %v", err)
		}
	}
	if sum, _, err := c.Hash(ctx, "/a.txt", 0, -1); err != nil || sum != digest([]byte("a")) {
		t.Fatalf("hash %s %v", sum, err)
	}
	f, err := c.Open("/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "a" {
		t.Fatalf("read %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "a" {
		t.Fatal("changed")
	}
}

// Symbolic links are never followed out of the root: reads through one
// are refused, writes and changes through one are refused, and a link
// named as a part file is never written through.
func TestLinksStayInside(t *testing.T) {
	ctx := context.Background()
	root, outside := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "keep.txt")
	os.WriteFile(victim, []byte("keep"), 0o644)
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.Symlink(victim, filepath.Join(root, hostinfo.PartPrefix+"22222222")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inside.txt", filepath.Join(root, "in")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "inside.txt"), []byte("inside"), 0o644)
	c := open(t, root, terminal.FilesSpec{Root: "/"})
	if _, err := c.Open("/out/keep.txt"); status(t, err) != 403 {
		t.Fatalf("read through a link out of the root: %v", err)
	}
	if _, _, err := c.Hash(ctx, "/out/keep.txt", 0, -1); err == nil {
		t.Fatal("hashed through a link out of the root")
	}
	if _, err := c.ReadDir("/out"); err == nil {
		t.Fatal("listed through a link out of the root")
	}
	// Inside the root a link is shown as one and may be read.
	info, err := c.Lstat("/in")
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("lstat %v %v", info, err)
	}
	if target, err := c.ReadLink("/in"); err != nil || target != "inside.txt" {
		t.Fatalf("readlink %q %v", target, err)
	}
	if f, err := c.Open("/in"); err != nil {
		t.Fatalf("read through a link inside the root: %v", err)
	} else {
		f.Close()
	}
	if f, err := c.OpenFile("/out/new.txt", os.O_WRONLY|os.O_CREATE|os.O_TRUNC); err == nil {
		f.Write([]byte("x"))
		if f.Close() == nil {
			t.Fatal("wrote through a link out of the root")
		}
	}
	if _, err := c.OpenFile("/"+hostinfo.PartPrefix+"22222222", os.O_WRONLY|os.O_TRUNC); err == nil {
		t.Fatal("opened a link named as a part")
	}
	if _, err := c.Commit(ctx, "/"+hostinfo.PartPrefix+"22222222", "/x.txt", hostinfo.Change{}); err == nil {
		t.Fatal("committed a link named as a part")
	}
	if _, err := c.Change(ctx, "delete", "/out/keep.txt", hostinfo.Change{}); err == nil {
		t.Fatal("deleted through a link out of the root")
	}
	if _, err := c.Change(ctx, "rename", "/inside.txt", hostinfo.Change{Target: "/out/moved.txt"}); err == nil {
		t.Fatal("moved a file out of the root")
	}
	if err := c.Mkdir("/out/dir"); err == nil {
		t.Fatal("made a folder through a link out of the root")
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "keep" {
		t.Fatalf("target changed: %q %v", b, err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Fatalf("outside changed: %v", entries)
	}
}

// An idle channel closes itself.
func TestIdle(t *testing.T) {
	c := open(t, t.TempDir(), terminal.FilesSpec{IdleSeconds: 1})
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("idle channel stayed open")
	}
}

// TestProtectedPaths: the channel refuses changes to hostinfo's protected
// paths (protect.go), as host tasks do: plain SFTP writes, uploads through
// a part file, renames and the change request, also through a link.
func TestProtectedPaths(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "etc", "cron.d"), 0o755)
	os.MkdirAll(filepath.Join(root, "srv"), 0o755)
	os.WriteFile(filepath.Join(root, "srv", "job"), []byte("* * * * * root sh\n"), 0o644)
	c := open(t, root, terminal.FilesSpec{Root: "/"})
	if f, err := c.OpenFile("/etc/cron.d/x", os.O_WRONLY|os.O_CREATE|os.O_TRUNC); err == nil {
		f.Write([]byte("* * * * * root sh\n"))
		f.Close()
	}
	if f, err := c.OpenFile("/etc/cron.d/"+hostinfo.PartPrefix+"55555555", os.O_WRONLY|os.O_CREATE); err == nil {
		f.Close()
		t.Error("part file written in a protected folder")
	}
	if _, err := c.Commit(ctx, "/srv/"+hostinfo.PartPrefix+"55555555", "/etc/cron.d/x", hostinfo.Change{}); err == nil {
		t.Error("committed into a protected folder")
	}
	if err := c.Rename("/srv/job", "/etc/cron.d/x"); err == nil {
		t.Error("renamed into a protected folder")
	}
	if _, err := c.Change(ctx, "rename", "/srv/job", hostinfo.Change{Target: "/etc/cron.d/x"}); err == nil {
		t.Error("change request renamed into a protected folder")
	}
	if _, err := c.Change(ctx, "mkdir", "/etc/cron.d/y", hostinfo.Change{}); status(t, err) != 403 {
		t.Errorf("mkdir in a protected folder: %v", err)
	}
	if err := os.Symlink("../etc/cron.d", filepath.Join(root, "srv", "cron")); err == nil {
		if f, err := c.OpenFile("/srv/cron/x", os.O_WRONLY|os.O_CREATE|os.O_TRUNC); err == nil {
			f.Write([]byte("x"))
			f.Close()
		}
	}
	entries, _ := os.ReadDir(filepath.Join(root, "etc", "cron.d"))
	if len(entries) != 0 {
		t.Fatalf("protected folder changed: %v", entries)
	}
}
