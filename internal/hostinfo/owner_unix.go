//go:build unix

package hostinfo

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"syscall"

	"golang.org/x/sys/unix"
)

// keepOwner gives the open file f the owner and group of the file it
// replaces, through its descriptor.
func keepOwner(_ *os.Root, f *os.File, _ string, existing fs.FileInfo) error {
	if st, ok := existing.Sys().(*syscall.Stat_t); ok {
		_ = f.Chown(int(st.Uid), int(st.Gid))
	}
	return nil
}

// soleOwn reports whether an open file is the agent's own, with no other
// name: owned by the user the agent runs as, with a single link. Another
// user who owns the folder can neither have planted it nor hard-linked it
// to a file elsewhere.
func soleOwn(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint64(st.Nlink) == 1 && int(st.Uid) == os.Geteuid()
}

// openNoFollow opens rel in r without following a link in its last
// component. os.Root follows links that stay inside the root even when
// O_NOFOLLOW is given, so the file is opened with openat(2) relative to its
// folder, which os.Root opened. O_NONBLOCK keeps a FIFO from blocking the
// open; the caller checks the type.
func openNoFollow(r *os.Root, rel string, flag int, perm fs.FileMode) (*os.File, error) {
	dir, err := r.Open(path.Dir(rel))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	sc, err := dir.SyscallConn()
	if err != nil {
		return nil, err
	}
	fd, oerr := -1, error(nil)
	if err = sc.Control(func(d uintptr) {
		for {
			fd, oerr = unix.Openat(int(d), path.Base(rel), flag|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, uint32(perm.Perm()))
			if !errors.Is(oerr, unix.EINTR) {
				return
			}
		}
	}); err == nil {
		err = oerr
	}
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK) {
			return nil, errLink
		}
		return nil, &fs.PathError{Op: "openat", Path: rel, Err: err}
	}
	return os.NewFile(uintptr(fd), path.Join(r.Name(), rel)), nil
}

// readFlag opens files to read without blocking on a FIFO or a device.
const readFlag = os.O_RDONLY | syscall.O_NONBLOCK
