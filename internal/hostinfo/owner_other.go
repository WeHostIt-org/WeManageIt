//go:build !unix && !windows

package hostinfo

import (
	"io/fs"
	"os"
)

func keepOwner(*os.Root, *os.File, string, fs.FileInfo) error { return nil }

func soleOwn(fs.FileInfo) bool { return true }

// openNoFollow refuses a link with Lstat first. Host management runs on
// Linux; this is for development and tests.
func openNoFollow(r *os.Root, rel string, flag int, perm fs.FileMode) (*os.File, error) {
	if info, err := r.Lstat(rel); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return nil, errLink
	}
	return r.OpenFile(rel, flag, perm)
}

const readFlag = os.O_RDONLY
