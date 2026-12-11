//go:build !linux

package agent

import (
	"os"
	"path/filepath"
	"strings"
)

// fimOwner is a file's owner, group and change time; outside Linux the
// owner is not read and the change time is the modification time.
func fimOwner(fi os.FileInfo) (uid, gid int, ctime int64) {
	return 0, 0, fi.ModTime().Unix()
}

// fimInode is a file's device, inode and link count; outside Linux they
// are not read.
func fimInode(fi os.FileInfo) (dev, ino, nlink uint64) { return 0, 0, 1 }

// newFIMFS reads below root by path. The agent's file integrity scans run
// on Linux, where each path component is opened without following
// symlinks (fim_linux.go); this is for development elsewhere.
func newFIMFS(root string) fimFS { return fimPathFS{root: root} }

type fimPathFS struct{ root string }

func (f fimPathFS) disk(p string) string {
	return filepath.Join(f.root, filepath.FromSlash(strings.TrimPrefix(p, "/")))
}

func (f fimPathFS) Lstat(p string) (os.FileInfo, error) { return os.Lstat(f.disk(p)) }

func (f fimPathFS) Readlink(p string) (string, error) {
	t, err := os.Readlink(f.disk(p))
	return filepath.ToSlash(t), err
}

func (f fimPathFS) OpenDir(p string) (*os.File, error) { return os.Open(f.disk(p)) }

func (f fimPathFS) Open(p string) (*os.File, error) { return os.Open(f.disk(p)) }
