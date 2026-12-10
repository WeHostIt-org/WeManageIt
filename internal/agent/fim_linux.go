//go:build linux

package agent

import (
	"os"
	"syscall"
)

// fimOwner is a file's owner, group and inode change time (Unix seconds).
func fimOwner(fi os.FileInfo) (uid, gid int, ctime int64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, fi.ModTime().Unix()
	}
	return int(st.Uid), int(st.Gid), st.Ctim.Sec
}

// fimOpen opens a file for hashing without following a symlink put in its
// place since it was listed, and without blocking on a FIFO.
func fimOpen(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
}
