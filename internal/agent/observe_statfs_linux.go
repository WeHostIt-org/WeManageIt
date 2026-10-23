package agent

import "syscall"

// statfsSpace returns a filesystem's size, free and available bytes (as
// node_exporter reports them) and its inode counts.
func statfsSpace(path string) (size, free, avail, files, filesFree float64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(path, &st); err != nil {
		return
	}
	bs := float64(st.Bsize)
	return float64(st.Blocks) * bs, float64(st.Bfree) * bs, float64(st.Bavail) * bs, float64(st.Files), float64(st.Ffree), nil
}
