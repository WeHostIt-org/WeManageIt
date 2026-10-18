//go:build !windows

package agent

import (
	"os"
	"syscall"
)

// fileInode is a file's inode number.
func fileInode(info os.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Ino), true
}
