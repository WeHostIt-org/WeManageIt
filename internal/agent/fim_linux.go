//go:build linux

package agent

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// fimOwner is a file's owner, group and inode change time (Unix seconds).
func fimOwner(fi os.FileInfo) (uid, gid int, ctime int64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, fi.ModTime().Unix()
	}
	return int(st.Uid), int(st.Gid), int64(st.Ctim.Sec) //nolint:unconvert // int32 on 32-bit platforms
}

// fimInode is a file's device, inode and link count.
func fimInode(fi os.FileInfo) (dev, ino, nlink uint64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 1
	}
	return uint64(st.Dev), uint64(st.Ino), uint64(st.Nlink)
}

// newFIMFS reads below root without following a symlink on any path
// component: every directory on the way is opened with O_NOFOLLOW from the
// one before it, so a directory swapped for a symlink between listing and
// reading is refused, not followed.
func newFIMFS(root string) fimFS { return fimAtFS{root: root} }

type fimAtFS struct{ root string }

var errFIMPath = errors.New("invalid path")

// parent opens the directory holding host path p and returns it with p's
// last name ("." for /).
func (f fimAtFS) parent(p string) (int, string, error) {
	fd, err := unix.Open(f.root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", err
	}
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return fd, ".", nil
	}
	segs := strings.Split(trimmed, "/")
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			unix.Close(fd)
			return -1, "", errFIMPath
		}
	}
	for _, s := range segs[:len(segs)-1] {
		next, err := unix.Openat(fd, s, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, "", err
		}
		fd = next
	}
	return fd, segs[len(segs)-1], nil
}

// at opens p itself with flags, never following a symlink.
func (f fimAtFS) at(p string, flags int) (*os.File, error) {
	dir, name, err := f.parent(p)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), f.root+p), nil
}

func (f fimAtFS) Lstat(p string) (os.FileInfo, error) {
	// O_PATH with O_NOFOLLOW opens a symlink itself, and opens devices,
	// FIFOs and sockets without any effect on them.
	h, err := f.at(p, unix.O_PATH)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	return h.Stat()
}

func (f fimAtFS) Readlink(p string) (string, error) {
	dir, name, err := f.parent(p)
	if err != nil {
		return "", err
	}
	defer unix.Close(dir)
	buf := make([]byte, 4097)
	n, err := unix.Readlinkat(dir, name, buf)
	if err != nil {
		return "", err
	}
	if n > 4096 {
		return "", errors.New("symlink target too long")
	}
	return string(buf[:n]), nil
}

func (f fimAtFS) OpenDir(p string) (*os.File, error) {
	h, err := f.at(p, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	if fimPseudo(h) {
		h.Close()
		return nil, errFIMPseudo
	}
	return h, nil
}

func (f fimAtFS) Open(p string) (*os.File, error) {
	// O_NONBLOCK: a FIFO put in a file's place never blocks the scan.
	h, err := f.at(p, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY)
	if err != nil {
		return nil, err
	}
	if fimPseudo(h) {
		h.Close()
		return nil, errFIMPseudo
	}
	return h, nil
}

var errFIMPseudo = errors.New("kernel file system")

// fimPseudo reports whether an open file is on a kernel file system (proc,
// sysfs and the like), reachable through a bind mount below a watched
// path: its files can stream without end or hold the kernel's secrets, so
// they are never read.
func fimPseudo(f *os.File) bool {
	var st unix.Statfs_t
	if unix.Fstatfs(int(f.Fd()), &st) != nil {
		return true
	}
	switch int64(st.Type) {
	case unix.PROC_SUPER_MAGIC, unix.SYSFS_MAGIC, unix.DEBUGFS_MAGIC, unix.TRACEFS_MAGIC, unix.SECURITYFS_MAGIC, unix.CGROUP_SUPER_MAGIC,
		unix.CGROUP2_SUPER_MAGIC, unix.BPF_FS_MAGIC, unix.EFIVARFS_MAGIC, unix.PSTOREFS_MAGIC, unix.DEVPTS_SUPER_MAGIC:
		return true
	}
	return false
}
