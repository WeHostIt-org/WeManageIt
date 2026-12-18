//go:build windows

package agent

import (
	"io/fs"
	"os"
)

// deviceOf is not known on Windows; directories are checked for links
// only.
func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }

// makeDirWritable clears the read-only attribute of a real directory: a
// link or junction is never changed, so nothing it points at is.
func makeDirWritable(p string, _ uint64, _ bool) error { return makeDirWritableMode(p, 0o700) }

// makeDirWritableMode sets a real directory's mode; links are left alone.
func makeDirWritableMode(p string, mode fs.FileMode) error {
	info, err := os.Lstat(p)
	if err != nil || !info.IsDir() || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return err
	}
	return os.Chmod(p, mode)
}

// ownedBySelf is true on Windows: the state directory is the agent's own.
func ownedBySelf(fs.FileInfo) bool { return true }
