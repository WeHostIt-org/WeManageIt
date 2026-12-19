//go:build linux

package agent

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"time"

	"golang.org/x/sys/unix"
)

// idsDir is an open directory below the host root (see idsfs.go).
type idsDir struct {
	f    *os.File
	name string
	st   idsStat
}

func idsStatOf(s *unix.Stat_t) idsStat {
	return idsStat{regular: s.Mode&unix.S_IFMT == unix.S_IFREG, dir: s.Mode&unix.S_IFMT == unix.S_IFDIR, size: s.Size, ino: s.Ino, dev: uint64(s.Dev),
		nlink: uint64(s.Nlink), uid: int64(s.Uid), gid: int64(s.Gid), perm: s.Mode & 0o7777, mtime: time.Unix(s.Mtim.Unix())}
}

// openIDSDir opens root/rel, every component of rel without following a
// symlink. root is the agent's own -host-root.
func openIDSDir(root, rel string) (*idsDir, error) {
	segs, err := idsSegments(rel)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, s := range segs {
		next, err := unix.Openat(fd, s, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return newIDSDir(fd, path.Join(root, rel))
}

func newIDSDir(fd int, name string) (*idsDir, error) {
	var s unix.Stat_t
	if err := unix.Fstat(fd, &s); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &idsDir{f: os.NewFile(uintptr(fd), name), name: name, st: idsStatOf(&s)}, nil
}

func (d *idsDir) close() { d.f.Close() }

func (d *idsDir) fd() int { return int(d.f.Fd()) }

// sub opens a directory directly in d, never through a symlink.
func (d *idsDir) sub(name string) (*idsDir, error) {
	if !idsNameOK(name) {
		return nil, errIDSName
	}
	fd, err := unix.Openat(d.fd(), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return newIDSDir(fd, path.Join(d.name, name))
}

// names lists at most max names in d.
func (d *idsDir) names(max int) ([]string, error) {
	if _, err := d.f.Seek(0, 0); err != nil {
		return nil, err
	}
	names, err := d.f.Readdirnames(max)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}

// lstat is a name's own state: a symlink is a symlink.
func (d *idsDir) lstat(name string) (idsStat, error) {
	if !idsNameOK(name) {
		return idsStat{}, errIDSName
	}
	var s unix.Stat_t
	if err := unix.Fstatat(d.fd(), name, &s, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return idsStat{}, err
	}
	return idsStatOf(&s), nil
}

// openFile opens a file in d for reading: never a symlink, and kept only
// when it passes fileOK. O_NONBLOCK keeps a FIFO from blocking the open;
// the name is checked before the open so a FIFO or device is not opened at
// all unless it is swapped in between, and then refused after.
func (d *idsDir) openFile(name string) (*os.File, idsStat, error) {
	pre, err := d.lstat(name)
	if err != nil {
		return nil, idsStat{}, err
	}
	if !d.fileOK(pre) {
		return nil, pre, errIDSKind
	}
	fd, err := unix.Openat(d.fd(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, pre, err
	}
	var s unix.Stat_t
	if err := unix.Fstat(fd, &s); err != nil {
		unix.Close(fd)
		return nil, pre, err
	}
	st := idsStatOf(&s)
	if !d.fileOK(st) || st.ino != pre.ino {
		unix.Close(fd)
		return nil, st, errIDSKind
	}
	return os.NewFile(uintptr(fd), path.Join(d.name, name)), st, nil
}

// remove unlinks a file directly in d that passes fileOK. Should the name
// be swapped between the check and the unlink, unlinkat still removes only
// that name in d: never a link's target and never anything elsewhere.
func (d *idsDir) remove(name string) error {
	st, err := d.lstat(name)
	if err != nil {
		return err
	}
	if !d.fileOK(st) {
		return errIDSKind
	}
	return unix.Unlinkat(d.fd(), name, 0)
}

// removeAny unlinks a name directly in d whatever it is, except a
// directory: for WeManageIt's own files, which a link or other file must
// not keep in place.
func (d *idsDir) removeAny(name string) error {
	if !idsNameOK(name) {
		return errIDSName
	}
	err := unix.Unlinkat(d.fd(), name, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// writeFile replaces name in d atomically: a new file created exclusively
// (never through a link), written, synced and renamed over the name.
func (d *idsDir) writeFile(name string, b []byte, perm uint32) error {
	return d.writeFileAs(name, b, perm, -1, -1)
}

// writeFileAs is writeFile owned by uid and gid (-1 keeps the agent's).
func (d *idsDir) writeFileAs(name string, b []byte, perm uint32, uid, gid int) error {
	if !idsNameOK(name) {
		return errIDSName
	}
	if st, err := d.lstat(name); err == nil && st.dir {
		return errors.New(name + " is a directory")
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := "." + name + "-" + hex.EncodeToString(rnd[:])
	fd, err := unix.Openat(d.fd(), tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, perm)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	err = f.Chmod(os.FileMode(perm))
	if err == nil && (uid >= 0 || gid >= 0) {
		err = f.Chown(uid, gid)
	}
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = unix.Renameat(d.fd(), tmp, d.fd(), name)
	}
	if err != nil {
		_ = unix.Unlinkat(d.fd(), tmp, 0)
	}
	return err
}

// isNotExist reports a missing name.
func idsMissing(err error) bool { return errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENOENT) }
