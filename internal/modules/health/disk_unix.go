//go:build !windows

package health

import "syscall"

// disk reports the free and total bytes of the filesystem holding dir.
func disk(dir string) (free, total uint64, err error) {
	var s syscall.Statfs_t
	if err = syscall.Statfs(dir, &s); err != nil {
		return 0, 0, err
	}
	// Bavail is what an unprivileged process may use, as df reports it.
	return uint64(s.Bavail) * uint64(s.Bsize), uint64(s.Blocks) * uint64(s.Bsize), nil
}
