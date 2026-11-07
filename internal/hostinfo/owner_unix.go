//go:build unix

package hostinfo

import (
	"io/fs"
	"os"
	"syscall"
)

// keepOwner gives tmp the owner and group of the file it replaces.
func keepOwner(r *os.Root, tmp string, existing fs.FileInfo) {
	if st, ok := existing.Sys().(*syscall.Stat_t); ok {
		_ = r.Lchown(tmp, int(st.Uid), int(st.Gid))
	}
}
