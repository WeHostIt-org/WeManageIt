//go:build !windows

package agent

import (
	"os"
	"syscall"
)

// owner is a file's user and group IDs.
func owner(info os.FileInfo) (int, int) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return -1, -1
}
