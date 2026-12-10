//go:build linux

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// A symlink on any path component, not only the last, is refused.
func TestFIMAtFSNeverFollowsAComponent(t *testing.T) {
	root := t.TempDir()
	fimWrite(t, root, "var/secret/data", "secret")
	fimWrite(t, root, "etc/hosts", "x")
	if err := os.Symlink("../var/secret", filepath.Join(root, "etc", "sub")); err != nil {
		t.Fatal(err)
	}
	fsys := newFIMFS(root)
	if _, err := fsys.Lstat("/etc/sub/data"); err == nil {
		t.Fatal("Lstat followed a symlinked directory")
	}
	if f, err := fsys.Open("/etc/sub/data"); err == nil {
		f.Close()
		t.Fatal("Open followed a symlinked directory")
	}
	if f, err := fsys.OpenDir("/etc/sub"); err == nil {
		f.Close()
		t.Fatal("OpenDir followed a symlink")
	}
	if fi, err := fsys.Lstat("/etc/sub"); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link itself: %v %v", fi, err)
	}
	if tgt, err := fsys.Readlink("/etc/sub"); err != nil || tgt != "../var/secret" {
		t.Fatalf("readlink = %q %v", tgt, err)
	}
	if _, err := fsys.Lstat("/etc/../var/secret/data"); err == nil {
		t.Fatal("a .. component was accepted")
	}
}

// swapFS turns a directory into a symlink to a secret tree right after the
// scan lists it, as a user racing the scan in a directory they own would.
type swapFS struct {
	fimFS
	root, dir, target string
	done              bool
}

func (s *swapFS) OpenDir(p string) (*os.File, error) {
	f, err := s.fimFS.OpenDir(p)
	if p == s.dir && !s.done {
		s.done = true
		disk := filepath.Join(s.root, filepath.FromSlash(p))
		if err := os.Rename(disk, disk+".old"); err != nil {
			panic(err)
		}
		if err := os.Symlink(s.target, disk); err != nil {
			panic(err)
		}
	}
	return f, err
}

func TestFIMScanDirectorySwapIsNotFollowed(t *testing.T) {
	root := t.TempDir()
	fimWrite(t, root, "var/secret/id", "1234")
	fimWrite(t, root, "etc/app/id", "public")
	s := newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/etc"}})
	s.fs = &swapFS{fimFS: s.fs, root: root, dir: "/etc/app", target: "../var/secret"}
	res := s.scan(context.Background())
	for _, e := range res.Entries {
		if e.SHA256 == sum("1234") {
			t.Fatalf("a file outside the allowed paths was hashed through a swapped directory: %+v", e)
		}
	}
}

func TestFIMScanFIFOAndPseudoFiles(t *testing.T) {
	root := t.TempDir()
	fimWrite(t, root, "etc/hosts", "x")
	if err := syscall.Mkfifo(filepath.Join(root, "etc", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan agentprotocol.FIMScan, 1)
	go func() {
		done <- newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/etc"}}).scan(context.Background())
	}()
	select {
	case res := <-done:
		for _, e := range res.Entries {
			if e.Path == "/etc/pipe" && (e.Kind != agentprotocol.FIMOther || e.SHA256 != "") {
				t.Fatalf("pipe = %+v", e)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a FIFO blocked the scan")
	}
	// A FIFO in a file's place is opened without blocking.
	f, err := newFIMFS(root).Open("/etc/pipe")
	if err == nil {
		f.Close()
	}
	if p, err := os.Open("/proc/self/status"); err == nil {
		if !fimPseudo(p) {
			t.Fatal("proc is not a kernel file system")
		}
		p.Close()
	}
}

// A hard link a user made in their own .ssh to a file they cannot read is
// not hashed. Needs root to set owners.
func TestFIMScanHardLinkInUserDirectory(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	root := t.TempDir()
	fimWrite(t, root, "var/pin", "4711")
	if err := os.Chmod(filepath.Join(root, "var", "pin"), 0o600); err != nil {
		t.Fatal(err)
	}
	ssh := filepath.Join(root, "home", "alice", ".ssh")
	if err := os.MkdirAll(ssh, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(root, "home", "alice"), ssh} {
		if err := os.Chown(d, 1000, 1000); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(root, "var", "pin"), filepath.Join(ssh, "authorized_keys")); err != nil {
		t.Fatal(err)
	}
	fimWrite(t, root, "home/alice/.ssh/known_hosts", "host ssh-ed25519 AAAA")
	if err := os.Chown(filepath.Join(ssh, "known_hosts"), 1000, 1000); err != nil {
		t.Fatal(err)
	}
	res := newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/home/*/.ssh"}}).scan(context.Background())
	got := map[string]agentprotocol.FIMEntry{}
	for _, e := range res.Entries {
		got[e.Path] = e
	}
	if e := got["/home/alice/.ssh/authorized_keys"]; e.SHA256 != "" || e.Skipped != agentprotocol.FIMSkipSecret {
		t.Fatalf("hard link to root's file = %+v", e)
	}
	if e := got["/home/alice/.ssh/known_hosts"]; e.SHA256 != sum("host ssh-ed25519 AAAA") {
		t.Fatalf("the user's own file = %+v", e)
	}
	if !strings.Contains(strings.Join(func() []string {
		var p []string
		for k := range got {
			p = append(p, k)
		}
		return p
	}(), ","), "/home/alice/.ssh") {
		t.Fatal("the .ssh directory was not read")
	}
}
