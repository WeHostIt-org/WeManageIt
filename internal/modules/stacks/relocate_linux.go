package stacks

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// relocateKeepsOwners says this platform keeps owners and extended
// attributes when a directory is copied.
const relocateKeepsOwners = true

// freeSpace is the space free to this process at p.
func freeSpace(p string) (int64, bool) {
	var st unix.Statfs_t
	if unix.Statfs(p, &st) != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}

// fileID identifies a file's content: files with the same one are hard
// links of each other. links is how many names it has.
func fileID(info fs.FileInfo) (id [2]uint64, links uint64, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return id, 1, false
	}
	return [2]uint64{uint64(st.Dev), st.Ino}, uint64(st.Nlink), true
}

// deviceOf is the file system a file is on.
func deviceOf(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// sameOwner reports whether two files have the same owner and group.
func sameOwner(a, b fs.FileInfo) bool {
	x, ok1 := a.Sys().(*syscall.Stat_t)
	y, ok2 := b.Sys().(*syscall.Stat_t)
	return !ok1 || !ok2 || x.Uid == y.Uid && x.Gid == y.Gid
}

// copyFIFO makes a named pipe like the one info describes.
func copyFIFO(to string, info fs.FileInfo) error {
	return unix.Mkfifo(to, uint32(info.Mode().Perm()))
}

// copyMetadata gives to the owner, extended attributes, mode and times of
// from, without following symbolic links. skipped names an extended
// attribute the destination does not take.
func copyMetadata(from, to string, info fs.FileInfo) (skipped string, err error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("could not read the owner of " + from)
	}
	// Changing the owner clears set-user-ID bits and capabilities, so it
	// comes first.
	if err := os.Lchown(to, int(st.Uid), int(st.Gid)); err != nil {
		return "", err
	}
	if skipped, err = copyXattrs(from, to); err != nil {
		return skipped, err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		if err := os.Chmod(to, info.Mode()); err != nil {
			return skipped, err
		}
	}
	times := []unix.Timespec{{Sec: st.Atim.Sec, Nsec: st.Atim.Nsec}, {Sec: st.Mtim.Sec, Nsec: st.Mtim.Nsec}}
	return skipped, unix.UtimesNanoAt(unix.AT_FDCWD, to, times, unix.AT_SYMLINK_NOFOLLOW)
}

func copyXattrs(from, to string) (string, error) {
	size, err := unix.Llistxattr(from, nil)
	if errors.Is(err, unix.ENOTSUP) || err == nil && size == 0 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	names := make([]byte, size)
	if size, err = unix.Llistxattr(from, names); err != nil {
		return "", err
	}
	skipped := ""
	for _, name := range strings.Split(string(names[:size]), "\x00") {
		if name == "" {
			continue
		}
		n, err := unix.Lgetxattr(from, name, nil)
		if err != nil {
			skipped = name
			continue
		}
		value := make([]byte, n)
		if n > 0 {
			if n, err = unix.Lgetxattr(from, name, value); err != nil {
				skipped = name
				continue
			}
		}
		err = unix.Lsetxattr(to, name, value[:n], 0)
		switch {
		case err == nil:
		case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EPERM), errors.Is(err, unix.EACCES), errors.Is(err, unix.EINVAL):
			// Security labels and attributes another file system keeps.
			skipped = name
		default:
			return skipped, err
		}
	}
	return skipped, nil
}
