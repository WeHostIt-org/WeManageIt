package hoststats

import "syscall"

func statfs(path string) (int64, int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	size := uint64(st.Bsize)
	used := (st.Blocks - st.Bfree) * size
	return int64(used + st.Bavail*size), int64(used), nil
}
