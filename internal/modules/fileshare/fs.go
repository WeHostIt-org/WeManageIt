package fileshare

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"sync"
	"time"

	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
)

// Entry is a file or folder in a share.
type Entry struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"` // file, directory, symlink or other
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Mode     string    `json:"mode,omitempty"`
}

func entryOf(info fs.FileInfo) Entry {
	e := Entry{Name: info.Name(), Type: "other", Size: info.Size(), Modified: info.ModTime().UTC(), Mode: info.Mode().String()}
	switch {
	case info.IsDir():
		e.Type, e.Size = "directory", 0
	case info.Mode().IsRegular():
		e.Type = "file"
	case info.Mode()&fs.ModeSymlink != 0:
		e.Type = "symlink"
	}
	return e
}

// File is a file open for reading.
type File interface {
	io.Reader
	io.ReaderAt
	io.Seeker
	io.WriterTo
	io.Closer
}

// Writer is a write in progress: WriteAt for protocols that write at
// offsets, Commit puts it in place, Abort drops it.
type Writer interface {
	io.WriterAt
	// Commit puts what was written in place of the target (never over an
	// existing file when the upload was created Exclusive).
	Commit(ctx context.Context) (Entry, error)
	// Abort drops what was written; it may be called after Commit.
	Abort()
}

// CreateOptions shape an upload.
type CreateOptions struct {
	// Exclusive refuses to replace an existing file.
	Exclusive bool
}

// FS is one share's files, without permissions: the backend (an agent's
// file channel, later a remote server). Paths are clean and absolute
// within the share. Permissions, quota and Activity are ShareFS's.
type FS interface {
	Stat(ctx context.Context, p string) (Entry, error)
	List(ctx context.Context, p string) ([]Entry, error)
	Open(ctx context.Context, p string) (File, int64, error)
	Create(ctx context.Context, p string, opts CreateOptions) (Writer, error)
	Mkdir(ctx context.Context, p string) error
	Rename(ctx context.Context, from, to string, overwrite bool) error
	Remove(ctx context.Context, p string, recursive bool) error
}

// agentFS is a share on an agent's host, through a file channel confined
// to the share's folder; the agent applies os.Root, the protected list
// and its read-only flag again.
type agentFS struct {
	m        *Module
	agent    string
	root     string
	readOnly bool
}

func (a *agentFS) channel(ctx context.Context) (*filechannel.Client, func(), error) {
	c, release, err := a.m.ChannelAt(ctx, a.agent, a.root, a.readOnly)
	if errors.Is(err, filechannel.ErrUnsupported) {
		err = filechannel.ErrAgentTooOld
	}
	if errors.Is(err, filechannel.ErrAgentTooOld) {
		return nil, nil, &hostinfo.Error{Status: 502, Message: err.Error()}
	}
	return c, release, err
}

func shareError(err error) error {
	err = filechannel.HostError(err)
	var h *hostinfo.Error
	if errors.As(err, &h) && h.Status != 400 && h.Status != 403 && h.Status != 404 && h.Status != 409 {
		return &hostinfo.Error{Status: 502, Message: h.Message}
	}
	return err
}

func (a *agentFS) Stat(ctx context.Context, p string) (Entry, error) {
	c, release, err := a.channel(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer release()
	info, err := c.Lstat(p)
	if err != nil {
		return Entry{}, shareError(err)
	}
	e := entryOf(info)
	if p == "/" {
		e.Name = "/"
	}
	return e, nil
}

func (a *agentFS) List(ctx context.Context, p string) ([]Entry, error) {
	c, release, err := a.channel(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	infos, err := c.ReadDir(p)
	if err != nil {
		return nil, shareError(err)
	}
	out := make([]Entry, 0, len(infos))
	for _, i := range infos {
		out = append(out, entryOf(i))
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Type == "directory") != (out[j].Type == "directory") {
			return out[i].Type == "directory"
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// channelFile releases its channel when closed.
type channelFile struct {
	File
	release func()
	once    sync.Once
}

func (f *channelFile) Close() error {
	err := f.File.Close()
	f.once.Do(f.release)
	return err
}

func (a *agentFS) Open(ctx context.Context, p string) (File, int64, error) {
	c, release, err := a.channel(ctx)
	if err != nil {
		return nil, 0, err
	}
	f, err := c.Open(p)
	if err != nil {
		release()
		return nil, 0, shareError(err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		release()
		if err == nil {
			err = &hostinfo.Error{Status: 400, Message: "Only files can be downloaded"}
		}
		return nil, 0, shareError(err)
	}
	return &channelFile{File: f, release: release}, info.Size(), nil
}

// agentUpload writes a hidden part file beside the target and commits it
// (or removes it) through the channel's extensions, so an interrupted
// transfer never replaces a file.
type agentUpload struct {
	a       *agentFS
	c       *filechannel.Client
	release func()
	f       interface {
		io.WriterAt
		io.Closer
	}
	part, target string
	exclusive    bool
	done         bool
	mu           sync.Mutex
}

func (a *agentFS) Create(ctx context.Context, p string, opts CreateOptions) (Writer, error) {
	if p == "/" {
		return nil, &hostinfo.Error{Status: 400, Message: "The share's folder itself cannot be written"}
	}
	c, release, err := a.channel(ctx)
	if err != nil {
		return nil, err
	}
	if opts.Exclusive {
		if _, err := c.Lstat(p); err == nil {
			release()
			return nil, &hostinfo.Error{Status: 409, Message: "A file or folder with that name already exists"}
		}
	}
	part := path.Join(path.Dir(p), newPartName())
	f, err := c.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		release()
		return nil, shareError(err)
	}
	return &agentUpload{a: a, c: c, release: release, f: f, part: part, target: p, exclusive: opts.Exclusive}, nil
}

func (u *agentUpload) WriteAt(b []byte, off int64) (int, error) { return u.f.WriteAt(b, off) }

func (u *agentUpload) Commit(ctx context.Context) (Entry, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.done {
		return Entry{}, errors.New("The upload already ended")
	}
	u.done = true
	defer u.release()
	if err := u.f.Close(); err != nil {
		u.remove()
		return Entry{}, shareError(err)
	}
	e, err := u.c.Commit(ctx, u.part, u.target, hostinfo.Change{Create: u.exclusive})
	if err != nil {
		u.remove()
		return Entry{}, shareError(err)
	}
	out := Entry{Name: path.Base(u.target), Type: "file"}
	if e != nil {
		out = Entry{Name: e.Name, Type: e.Type, Size: e.Size, Modified: e.Modified, Mode: e.Mode}
	}
	return out, nil
}

func (u *agentUpload) remove() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = u.c.RemovePart(ctx, u.part)
}

func (u *agentUpload) Abort() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.done {
		return
	}
	u.done = true
	_ = u.f.Close()
	u.remove()
	u.release()
}

func (a *agentFS) change(ctx context.Context, action, p string, ch hostinfo.Change) error {
	c, release, err := a.channel(ctx)
	if err != nil {
		return err
	}
	defer release()
	_, err = c.Change(ctx, action, p, ch)
	return shareError(err)
}

func (a *agentFS) Mkdir(ctx context.Context, p string) error {
	return a.change(ctx, "mkdir", p, hostinfo.Change{})
}

func (a *agentFS) Rename(ctx context.Context, from, to string, overwrite bool) error {
	return a.change(ctx, "rename", from, hostinfo.Change{Target: to, Overwrite: overwrite})
}

func (a *agentFS) Remove(ctx context.Context, p string, recursive bool) error {
	return a.change(ctx, "delete", p, hostinfo.Change{Recursive: recursive})
}

// usage measures a share's folder (the agent walks it).
func (a *agentFS) usage(ctx context.Context) (int64, bool, error) {
	c, release, err := a.channel(ctx)
	if err != nil {
		return 0, false, err
	}
	defer release()
	size, _, truncated, err := c.Usage(ctx, "/")
	return size, truncated, shareError(err)
}

// backend is the FS of a share: its agent's channel, read-only when the
// share cannot be written (the agent then refuses changes too).
func (m *Module) backend(ctx context.Context, s Share) (FS, error) {
	switch s.Source {
	case "folder", "mount", "volume":
		agent, err := m.agentOf(ctx, s.EnvironmentID)
		if err != nil {
			return nil, err
		}
		if s.Source == "mount" {
			if err := m.checkMount(ctx, s, agent); err != nil {
				return nil, err
			}
		}
		return &agentFS{m: m, agent: agent, root: s.Path, readOnly: !s.Writable}, nil
	}
	if m.Remote != nil {
		return m.Remote(ctx, s)
	}
	if s.Source == "remote" {
		return m.remoteShare(ctx, s)
	}
	return nil, &hostinfo.Error{Status: 502, Message: "This share's source is not available on this Core"}
}

func (m *Module) agentOf(ctx context.Context, env string) (string, error) {
	var endpoint string
	if err := m.DB.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id=$1`, env).Scan(&endpoint); err != nil {
		return "", &hostinfo.Error{Status: 502, Message: "The share's server is not available"}
	}
	if len(endpoint) <= len("agent://") || endpoint[:len("agent://")] != "agent://" {
		return "", &hostinfo.Error{Status: 502, Message: "The share's server has no agent"}
	}
	return endpoint[len("agent://"):], nil
}

// mountRecheck is how long a mount share's disk is trusted unchecked.
const mountRecheck = 5 * time.Minute

// checkMount refuses a mount share whose disk changed: a different
// filesystem mounted at its path, or nothing mounted there (the folder
// would then be the empty mount point on the parent disk). The share is
// marked Mount Changed until an administrator confirms it.
func (m *Module) checkMount(ctx context.Context, s Share, agent string) error {
	if s.MountChanged {
		return &hostinfo.Error{Status: 409, Message: "Mount Changed: a different disk is mounted at the share's folder; an administrator must confirm it"}
	}
	m.mu.Lock()
	at, ok := m.mountChecked[s.ID]
	m.mu.Unlock()
	if ok && time.Since(at) < mountRecheck {
		return nil
	}
	mounts, err := m.mounts(ctx, agent)
	if err != nil {
		return err
	}
	changed := true
	for _, mt := range mounts {
		if mt.Path == s.Path && (s.MountIdentity == "" || mt.Identity == s.MountIdentity) {
			changed = false
		}
	}
	if changed {
		_, _ = m.DB.Exec(ctx, `UPDATE file_shares SET mount_changed=true,updated_at=now() WHERE id=$1`, s.ID)
		return &hostinfo.Error{Status: 409, Message: "Mount Changed: a different disk is mounted at the share's folder; an administrator must confirm it"}
	}
	m.mu.Lock()
	if m.mountChecked == nil {
		m.mountChecked = map[string]time.Time{}
	}
	m.mountChecked[s.ID] = time.Now()
	m.mu.Unlock()
	return nil
}
