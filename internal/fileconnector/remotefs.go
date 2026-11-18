package fileconnector

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"sort"
	"sync"
	"time"

	billy "github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/helper/chroot"
	"github.com/pkg/sftp"
	nfs "github.com/willscott/go-nfs"
	nfsfile "github.com/willscott/go-nfs/file"
)

// errReadOnly refuses every change: connectors are read-only (Core caps
// the session to reading too).
var errReadOnly = &os.PathError{Op: "write", Err: os.ErrPermission}

// remoteFS is a read-only billy.Filesystem over Core's SFTP. NFS reads a
// file in many requests that each open and close it; open files are kept
// for a few seconds, so a burst of reads is one open (and one Activity
// entry) on Core.
type remoteFS struct {
	c        *sftp.Client
	uid, gid uint32

	mu    sync.Mutex
	files map[string]*cachedFile
	stats map[string]statEntry
	timer *time.Timer
}

type cachedFile struct {
	f    *sftp.File
	used time.Time
	refs int
}

type statEntry struct {
	fi  os.FileInfo
	err error
	at  time.Time
}

const (
	keepOpen  = 10 * time.Second
	keepStat  = 2 * time.Second
	maxOpen   = 128
	maxStats  = 4096
	sweepTick = 5 * time.Second
)

func newRemoteFS(c *sftp.Client, uid, gid uint32) *remoteFS {
	fs := &remoteFS{c: c, uid: uid, gid: gid, files: map[string]*cachedFile{}, stats: map[string]statEntry{}}
	fs.timer = time.AfterFunc(sweepTick, fs.sweep)
	return fs
}

func clean(name string) string { return path.Clean("/" + name) }

func (fs *remoteFS) sweep() {
	fs.mu.Lock()
	now := time.Now()
	var closing []*cachedFile
	for p, cf := range fs.files {
		if cf.refs == 0 && now.Sub(cf.used) > keepOpen {
			closing = append(closing, cf)
			delete(fs.files, p)
		}
	}
	for p, s := range fs.stats {
		if now.Sub(s.at) > keepStat {
			delete(fs.stats, p)
		}
	}
	if fs.timer != nil {
		fs.timer.Reset(sweepTick)
	}
	fs.mu.Unlock()
	for _, cf := range closing {
		cf.f.Close()
	}
}

func (fs *remoteFS) closeAll() {
	fs.mu.Lock()
	if fs.timer != nil {
		fs.timer.Stop()
		fs.timer = nil
	}
	files := fs.files
	fs.files = map[string]*cachedFile{}
	fs.mu.Unlock()
	for _, cf := range files {
		cf.f.Close()
	}
}

func (fs *remoteFS) Create(string) (billy.File, error) { return nil, errReadOnly }
func (fs *remoteFS) OpenFile(name string, flag int, _ os.FileMode) (billy.File, error) {
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		return nil, errReadOnly
	}
	return fs.Open(name)
}

// Open opens a file for reading, sharing a recently opened one.
func (fs *remoteFS) Open(name string) (billy.File, error) {
	p := clean(name)
	fs.mu.Lock()
	cf := fs.files[p]
	if cf != nil {
		cf.refs++
		cf.used = time.Now()
		fs.mu.Unlock()
		return &readFile{fs: fs, name: p, cf: cf}, nil
	}
	fs.mu.Unlock()
	f, err := fs.c.Open(p)
	if err != nil {
		return nil, mapErr(err)
	}
	fs.mu.Lock()
	if other := fs.files[p]; other != nil {
		other.refs++
		other.used = time.Now()
		fs.mu.Unlock()
		f.Close()
		return &readFile{fs: fs, name: p, cf: other}, nil
	}
	cf = &cachedFile{f: f, used: time.Now(), refs: 1}
	if len(fs.files) < maxOpen {
		fs.files[p] = cf
	} else {
		cf.refs = -1 << 30 // not cached: closed on Close
	}
	fs.mu.Unlock()
	return &readFile{fs: fs, name: p, cf: cf}, nil
}

func (fs *remoteFS) release(p string, cf *cachedFile) {
	fs.mu.Lock()
	cf.refs--
	cf.used = time.Now()
	uncached := cf.refs < 0
	fs.mu.Unlock()
	if uncached {
		cf.f.Close()
	}
}

func (fs *remoteFS) stat(name string, link bool) (os.FileInfo, error) {
	p := clean(name)
	key := p
	if link {
		key = "l:" + p
	}
	fs.mu.Lock()
	if s, ok := fs.stats[key]; ok && time.Since(s.at) < keepStat {
		fs.mu.Unlock()
		return s.fi, s.err
	}
	fs.mu.Unlock()
	var fi os.FileInfo
	var err error
	if link {
		fi, err = fs.c.Lstat(p)
	} else {
		fi, err = fs.c.Stat(p)
	}
	if err == nil {
		fi = fs.info(path.Base(p), fi)
	}
	err = mapErr(err)
	fs.mu.Lock()
	if len(fs.stats) < maxStats {
		fs.stats[key] = statEntry{fi: fi, err: err, at: time.Now()}
	}
	fs.mu.Unlock()
	return fi, err
}

func (fs *remoteFS) Stat(name string) (os.FileInfo, error)  { return fs.stat(name, false) }
func (fs *remoteFS) Lstat(name string) (os.FileInfo, error) { return fs.stat(name, true) }
func (fs *remoteFS) Rename(string, string) error            { return errReadOnly }
func (fs *remoteFS) Remove(string) error                    { return errReadOnly }
func (fs *remoteFS) Join(elem ...string) string             { return path.Join(elem...) }
func (fs *remoteFS) TempFile(string, string) (billy.File, error) {
	return nil, errReadOnly
}

func (fs *remoteFS) ReadDir(name string) ([]os.FileInfo, error) {
	list, err := fs.c.ReadDir(clean(name))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]os.FileInfo, 0, len(list))
	for _, fi := range list {
		out = append(out, fs.info(fi.Name(), fi))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

func (fs *remoteFS) MkdirAll(string, os.FileMode) error { return errReadOnly }
func (fs *remoteFS) Symlink(string, string) error       { return errReadOnly }
func (fs *remoteFS) Readlink(string) (string, error) {
	return "", &os.PathError{Op: "readlink", Err: os.ErrInvalid}
}
func (fs *remoteFS) Chroot(p string) (billy.Filesystem, error) { return chroot.New(fs, clean(p)), nil }
func (fs *remoteFS) Root() string                              { return "/" }

// Capabilities says read-only, so the NFS server answers ROFS to writes.
func (fs *remoteFS) Capabilities() billy.Capability {
	return billy.ReadCapability | billy.SeekCapability
}

// info shows every entry as owned by the squashed identity, with modes
// that say read-only, and no special files.
func (fs *remoteFS) info(name string, fi os.FileInfo) os.FileInfo {
	mode := os.FileMode(0o444)
	if fi.IsDir() {
		mode = os.ModeDir | 0o555
	}
	return fileInfo{name: name, size: fi.Size(), mod: fi.ModTime(), mode: mode, sys: nfsfile.FileInfo{Nlink: 1, UID: fs.uid, GID: fs.gid}}
}

type fileInfo struct {
	name string
	size int64
	mod  time.Time
	mode os.FileMode
	sys  nfsfile.FileInfo
}

func (f fileInfo) Name() string       { return f.name }
func (f fileInfo) Size() int64        { return f.size }
func (f fileInfo) Mode() os.FileMode  { return f.mode }
func (f fileInfo) ModTime() time.Time { return f.mod }
func (f fileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fileInfo) Sys() any           { return f.sys }

// readFile is one NFS request's view of a shared open file.
type readFile struct {
	fs     *remoteFS
	name   string
	cf     *cachedFile
	offset int64
	closed bool
}

func (f *readFile) Name() string { return f.name }
func (f *readFile) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.cf.f.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) {
		err = mapErr(err)
	}
	return n, err
}
func (f *readFile) Read(p []byte) (int, error) {
	n, err := f.ReadAt(p, f.offset)
	f.offset += int64(n)
	return n, err
}
func (f *readFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		f.offset = offset
	case io.SeekCurrent:
		f.offset += offset
	default:
		fi, err := f.fs.Stat(f.name)
		if err != nil {
			return 0, err
		}
		f.offset = fi.Size() + offset
	}
	return f.offset, nil
}
func (f *readFile) Write([]byte) (int, error) { return 0, errReadOnly }
func (f *readFile) Truncate(int64) error      { return errReadOnly }
func (f *readFile) Lock() error               { return nil }
func (f *readFile) Unlock() error             { return nil }
func (f *readFile) Close() error {
	if !f.closed {
		f.closed = true
		f.fs.release(f.name, f.cf)
	}
	return nil
}

// mapErr turns SFTP status errors into the os errors go-nfs maps to NFS
// status codes.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var st *sftp.StatusError
	if errors.As(err, &st) {
		switch st.FxCode() {
		case sftp.ErrSSHFxNoSuchFile:
			return os.ErrNotExist
		case sftp.ErrSSHFxPermissionDenied:
			return os.ErrPermission
		}
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		return err
	}
	return err
}

// handler is the NFS handler: mounts of / (every presented share) or of
// one share's folder; clients outside the allowed networks never get here.
type handler struct {
	fs *remoteFS
}

func (h *handler) Mount(_ context.Context, _ net.Conn, req nfs.MountRequest) (nfs.MountStatus, billy.Filesystem, []nfs.AuthFlavor) {
	p := clean(string(req.Dirpath))
	if p == "/" {
		return nfs.MountStatusOk, h.fs, []nfs.AuthFlavor{nfs.AuthFlavorNull}
	}
	fi, err := h.fs.Stat(p)
	if err != nil || !fi.IsDir() {
		return nfs.MountStatusErrNoEnt, nil, nil
	}
	sub, _ := h.fs.Chroot(p)
	return nfs.MountStatusOk, sub, []nfs.AuthFlavor{nfs.AuthFlavorNull}
}

func (h *handler) Change(billy.Filesystem) billy.Change { return nil }
func (h *handler) FSStat(context.Context, billy.Filesystem, *nfs.FSStat) error {
	return nil
}
func (h *handler) ToHandle(billy.Filesystem, []string) []byte            { return []byte{} }
func (h *handler) FromHandle([]byte) (billy.Filesystem, []string, error) { return nil, nil, nil }
func (h *handler) InvalidateHandle(billy.Filesystem, []byte) error       { return nil }
func (h *handler) HandleLimit() int                                      { return -1 }
