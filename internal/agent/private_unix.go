//go:build !windows

package agent

import (
	"os"
	"syscall"
)

// privateFile reports whether a file or directory the agent keeps state in
// is its own and closed to everyone else: owned by the agent's user, with
// no permission for group or others.
func privateFile(info os.FileInfo) bool {
	if info.Mode().Perm()&0o077 != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

// keepOwner gives a file the owner and group of the one it replaces.
func keepOwner(f *os.File, like os.FileInfo) error {
	st, ok := like.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return f.Chown(int(st.Uid), int(st.Gid))
}
