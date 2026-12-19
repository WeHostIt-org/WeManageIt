//go:build !linux

package agent

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// idsDir off Linux, where the add-ons do not run: the same checks by path,
// every component checked with Lstat and each opened file compared with
// what Lstat saw (os.SameFile). Linux uses openat (idsfs_linux.go).
type idsDir struct {
	path string
	st   idsStat
	fi   os.FileInfo
}

func idsStatFrom(fi os.FileInfo) idsStat {
	ino, _ := fileInode(fi)
	return idsStat{regular: fi.Mode().IsRegular(), dir: fi.IsDir(), size: fi.Size(), ino: ino, nlink: fileLinks(fi), uid: -1, gid: -1, perm: uint32(fi.Mode().Perm()), mtime: fi.ModTime()}
}

func openIDSDir(root, rel string) (*idsDir, error) {
	segs, err := idsSegments(rel)
	if err != nil {
		return nil, err
	}
	p := root
	fi, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	for _, s := range segs {
		p = filepath.Join(p, s)
		if fi, err = os.Lstat(p); err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			return nil, errors.New(p + " is not a directory")
		}
	}
	return &idsDir{path: p, st: idsStatFrom(fi), fi: fi}, nil
}

func (d *idsDir) close() {}

func (d *idsDir) sub(name string) (*idsDir, error) {
	if !idsNameOK(name) {
		return nil, errIDSName
	}
	p := filepath.Join(d.path, name)
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New(p + " is not a directory")
	}
	return &idsDir{path: p, st: idsStatFrom(fi), fi: fi}, nil
}

func (d *idsDir) names(max int) ([]string, error) {
	f, err := os.Open(d.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(max)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}

func (d *idsDir) lstat(name string) (idsStat, error) {
	if !idsNameOK(name) {
		return idsStat{}, errIDSName
	}
	fi, err := os.Lstat(filepath.Join(d.path, name))
	if err != nil {
		return idsStat{}, err
	}
	return idsStatFrom(fi), nil
}

func (d *idsDir) openFile(name string) (*os.File, idsStat, error) {
	if !idsNameOK(name) {
		return nil, idsStat{}, errIDSName
	}
	p := filepath.Join(d.path, name)
	pre, err := os.Lstat(p)
	if err != nil {
		return nil, idsStat{}, err
	}
	if !d.fileOK(idsStatFrom(pre)) {
		return nil, idsStatFrom(pre), errIDSKind
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, idsStat{}, err
	}
	post, err := f.Stat()
	if err != nil || !os.SameFile(pre, post) || !d.fileOK(idsStatFrom(post)) {
		f.Close()
		return nil, idsStat{}, errIDSKind
	}
	return f, idsStatFrom(post), nil
}

func (d *idsDir) remove(name string) error {
	st, err := d.lstat(name)
	if err != nil {
		return err
	}
	if !d.fileOK(st) {
		return errIDSKind
	}
	return os.Remove(filepath.Join(d.path, name))
}

func (d *idsDir) removeAny(name string) error {
	if !idsNameOK(name) {
		return errIDSName
	}
	if st, err := d.lstat(name); err == nil && st.dir {
		return errors.New(name + " is a directory")
	}
	err := os.Remove(filepath.Join(d.path, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (d *idsDir) writeFile(name string, b []byte, perm uint32) error {
	return d.writeFileAs(name, b, perm, -1, -1)
}

// writeFileAs is writeFile; off Linux ownership is left as it is.
func (d *idsDir) writeFileAs(name string, b []byte, perm uint32, _, _ int) error {
	if !idsNameOK(name) {
		return errIDSName
	}
	if st, err := d.lstat(name); err == nil && st.dir {
		return errors.New(name + " is a directory")
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(d.path, "."+name+"-"+hex.EncodeToString(rnd[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(perm))
	if err != nil {
		return err
	}
	err = f.Chmod(os.FileMode(perm))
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
		err = os.Rename(tmp, filepath.Join(d.path, name))
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func idsMissing(err error) bool { return errors.Is(err, os.ErrNotExist) }
