//go:build !linux

package agent

import "os"

// fimOwner is a file's owner, group and change time; outside Linux the
// owner is not read and the change time is the modification time.
func fimOwner(fi os.FileInfo) (uid, gid int, ctime int64) {
	return 0, 0, fi.ModTime().Unix()
}

// fimOpen opens a file for hashing. The scan compares what it opened with
// what it listed, so a file swapped for a symlink is not hashed.
func fimOpen(name string) (*os.File, error) { return os.Open(name) }
