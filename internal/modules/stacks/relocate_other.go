//go:build !linux

package stacks

import (
	"errors"
	"io/fs"
	"os"
)

const relocateKeepsOwners = false

func freeSpace(string) (int64, bool) { return 0, false }

func fileID(fs.FileInfo) (id [2]uint64, links uint64, ok bool) { return id, 1, false }

func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }

func sameOwner(_, _ fs.FileInfo) bool { return true }

func copyFIFO(string, fs.FileInfo) error {
	return errors.New("named pipes cannot be copied on this platform")
}

// copyMetadata keeps modes and times; owners and extended attributes are
// kept on Linux only.
func copyMetadata(_, to string, info fs.FileInfo) (string, error) {
	if info.Mode()&fs.ModeSymlink != 0 {
		return "", nil
	}
	if err := os.Chmod(to, info.Mode()); err != nil {
		return "", err
	}
	return "", os.Chtimes(to, info.ModTime(), info.ModTime())
}
