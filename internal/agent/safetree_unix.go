//go:build !windows

package agent

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// deviceOf is the file system a file is on.
func deviceOf(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// makeDirWritable opens p as a directory without following a link (a
// directory swapped for a link fails here) and changes it through that
// descriptor, only when it is on the expected file system.
func makeDirWritable(p string, dev uint64, checkDev bool) error {
	return chmodDir(p, 0o700, dev, checkDev)
}

// makeDirWritableMode sets a directory's mode without following a link.
func makeDirWritableMode(p string, mode fs.FileMode) error { return chmodDir(p, mode, 0, false) }

func chmodDir(p string, mode fs.FileMode, dev uint64, checkDev bool) error {
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), p)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("not a directory")
	}
	if checkDev {
		if d, ok := deviceOf(info); !ok || d != dev {
			return errors.New("on another file system")
		}
	}
	return f.Chmod(mode)
}

// ownedBySelf reports whether the agent's own user owns a file.
func ownedBySelf(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
