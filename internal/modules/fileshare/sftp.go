package fileshare

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"wemanageit/internal/hostinfo"
)

// The SFTP subsystem (design §6.1): pkg/sftp's RequestServer with handlers
// over a file session. Every operation goes through ShareFS, so levels,
// quota, hidden files and Activity apply as on the File Share page.

type sftpHandlers struct {
	s   *Session
	ctx context.Context
}

func (m *Module) sftpServer(ctx context.Context, s *Session, rwc io.ReadWriteCloser) *sftp.RequestServer {
	h := &sftpHandlers{s: s, ctx: ctx}
	return sftp.NewRequestServer(rwc, sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h})
}

var (
	_ sftp.LstatFileLister      = (*sftpHandlers)(nil)
	_ sftp.RealPathFileLister   = (*sftpHandlers)(nil)
	_ sftp.PosixRenameFileCmder = (*sftpHandlers)(nil)
	_ sftp.TransferError        = (*sftpWriter)(nil)
	_ sftp.TransferError        = (*sftpReader)(nil)
)

// sftpError turns a File Sharing error into an SFTP status the client
// shows: no such file, permission denied, or failure with the message.
func sftpError(err error) error {
	if err == nil {
		return nil
	}
	var h *hostinfo.Error
	if !errors.As(err, &h) {
		var he *httpError
		if errors.As(err, &he) {
			h = &hostinfo.Error{Status: he.status, Message: he.msg}
		} else {
			return sftpCoded{msg: "The operation failed", code: sftp.ErrSSHFxFailure}
		}
	}
	code := sftp.ErrSSHFxFailure
	switch h.Status {
	case 404:
		code = sftp.ErrSSHFxNoSuchFile
	case 403:
		code = sftp.ErrSSHFxPermissionDenied
	}
	return sftpCoded{msg: h.Message, code: code}
}

type sftpCoded struct {
	msg  string
	code error
}

func (e sftpCoded) Error() string { return e.msg }
func (e sftpCoded) Unwrap() error { return e.code }

func unsupportedOp(what string) error {
	return sftpCoded{msg: what + " is not supported", code: sftp.ErrSSHFxOpUnsupported}
}

func (h *sftpHandlers) resolve(p string) (*ShareFS, string, error) {
	fs, rest, err := h.s.Resolve(h.ctx, p)
	return fs, rest, sftpError(err)
}

func (h *sftpHandlers) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	fs, rest, err := h.resolve(r.Filepath)
	if err != nil {
		return nil, err
	}
	if fs == nil {
		return nil, sftpError(&hostinfo.Error{Status: 400, Message: "This is a folder"})
	}
	f, _, clean, err := fs.Open(h.ctx, rest)
	if err != nil {
		return nil, sftpError(err)
	}
	return &sftpReader{fs: fs, f: f, path: clean, ctx: h.ctx}, nil
}

// sftpReader records the download when the client closes the file.
type sftpReader struct {
	ctx    context.Context
	fs     *ShareFS
	f      File
	path   string
	bytes  atomic.Int64
	failed atomic.Bool
	once   sync.Once
}

func (r *sftpReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.f.ReadAt(p, off)
	r.bytes.Add(int64(n))
	return n, err
}

func (r *sftpReader) TransferError(error) { r.failed.Store(true) }

func (r *sftpReader) Close() error {
	r.once.Do(func() {
		_ = r.f.Close()
		result := "success"
		if r.failed.Load() {
			result = "partial: the connection ended"
		}
		r.fs.Record(context.WithoutCancel(r.ctx), "download", r.path, r.bytes.Load(), result)
	})
	return nil
}

func (h *sftpHandlers) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	fs, rest, err := h.resolve(r.Filepath)
	if err != nil {
		return nil, err
	}
	if fs == nil || rest == "/" {
		return nil, sftpError(errRootReadOnly)
	}
	flags := r.Pflags()
	if flags.Append {
		return nil, unsupportedOp("Appending to a file")
	}
	up, err := fs.Create(h.ctx, rest, -1, CreateOptions{Exclusive: flags.Excl})
	if err != nil {
		return nil, sftpError(err)
	}
	w := &sftpWriter{up: up, ctx: h.ctx}
	w.first.Store(-1)
	return w, nil
}

// sftpWriter writes to a part file and puts it in place when the client
// closes the file. A client resuming by writing past the start of a file
// it did not send from the beginning is refused at close: the part file
// would have a hole.
type sftpWriter struct {
	up     *ShareUpload
	ctx    context.Context
	first  atomic.Int64
	failed atomic.Bool
	once   sync.Once
	err    error
}

func (w *sftpWriter) WriteAt(p []byte, off int64) (int, error) {
	for {
		cur := w.first.Load()
		if (cur >= 0 && cur <= off) || w.first.CompareAndSwap(cur, off) {
			break
		}
	}
	n, err := w.up.WriteAt(p, off)
	return n, sftpError(err)
}

func (w *sftpWriter) TransferError(error) { w.failed.Store(true) }

func (w *sftpWriter) Close() error {
	w.once.Do(func() {
		ctx := context.WithoutCancel(w.ctx)
		switch {
		case w.failed.Load():
			w.up.Abort(ctx, "the connection ended")
			w.err = errors.New("the transfer was interrupted")
		case w.first.Load() > 0:
			w.up.Abort(ctx, "resume by offset")
			w.err = sftpError(&hostinfo.Error{Status: 400, Message: "Resuming an upload part-way through is not supported; upload the whole file again"})
		default:
			_, err := w.up.Commit(ctx)
			w.err = sftpError(err)
		}
	})
	return w.err
}

func (h *sftpHandlers) Filecmd(r *sftp.Request) error {
	switch r.Method {
	case "Setstat":
		// Times and permissions are the share's server's business: they are
		// accepted and not changed, so clients that set them after an upload
		// do not report a failure. Truncating is refused.
		if r.AttrFlags().Size {
			return unsupportedOp("Changing a file's size")
		}
		_, _, err := h.resolve(r.Filepath)
		return err
	case "Rename":
		return h.rename(r, false)
	case "Mkdir":
		fs, rest, err := h.resolve(r.Filepath)
		if err != nil {
			return err
		}
		if fs == nil || rest == "/" {
			return sftpError(errRootReadOnly)
		}
		return sftpError(fs.Mkdir(h.ctx, rest))
	case "Rmdir", "Remove":
		fs, rest, err := h.resolve(r.Filepath)
		if err != nil {
			return err
		}
		if fs == nil || rest == "/" {
			return sftpError(errRootReadOnly)
		}
		e, err := fs.Stat(h.ctx, rest)
		if err != nil {
			return sftpError(err)
		}
		if (e.Type == "directory") != (r.Method == "Rmdir") {
			if e.Type == "directory" {
				return sftpError(&hostinfo.Error{Status: 400, Message: "This is a folder; remove it as one"})
			}
			return sftpError(&hostinfo.Error{Status: 400, Message: "This is not a folder"})
		}
		if r.Method == "Rmdir" {
			if list, err := fs.List(h.ctx, rest); err == nil && len(list) > 0 {
				return sftpCoded{msg: "The folder is not empty", code: sftp.ErrSSHFxFailure}
			}
		}
		return sftpError(fs.Remove(h.ctx, rest, false))
	case "Symlink", "Link":
		return unsupportedOp("Making links")
	}
	return unsupportedOp(r.Method)
}

// PosixRename replaces an existing target (posix-rename@openssh.com).
func (h *sftpHandlers) PosixRename(r *sftp.Request) error { return h.rename(r, true) }

func (h *sftpHandlers) rename(r *sftp.Request, overwrite bool) error {
	fs, from, err := h.resolve(r.Filepath)
	if err != nil {
		return err
	}
	to, dst, err := h.resolve(r.Target)
	if err != nil {
		return err
	}
	if fs == nil || to == nil || from == "/" || dst == "/" {
		return sftpError(errRootReadOnly)
	}
	if fs.Access.Share.ID != to.Access.Share.ID {
		return sftpError(&hostinfo.Error{Status: 400, Message: "Moving between shares is not supported; copy, then delete"})
	}
	return sftpError(fs.Rename(h.ctx, from, dst, overwrite))
}

func (h *sftpHandlers) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	fs, rest, err := h.resolve(r.Filepath)
	if err != nil {
		return nil, err
	}
	switch r.Method {
	case "List":
		if fs == nil {
			shares, err := h.s.Shares(h.ctx)
			if err != nil {
				return nil, sftpError(err)
			}
			out := make(listing, 0, len(shares))
			for _, a := range shares {
				out = append(out, fileInfo{e: rootEntry(a), readOnly: true})
			}
			return out, nil
		}
		entries, err := fs.List(h.ctx, rest)
		if err != nil {
			return nil, sftpError(err)
		}
		ro := !fs.Access.Caps.Create
		out := make(listing, 0, len(entries))
		for _, e := range entries {
			out = append(out, fileInfo{e: e, readOnly: ro})
		}
		return out, nil
	case "Stat", "Lstat":
		return h.stat(fs, r.Filepath, rest)
	case "Readlink":
		return nil, unsupportedOp("Reading links")
	}
	return nil, unsupportedOp(r.Method)
}

func (h *sftpHandlers) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	fs, rest, err := h.resolve(r.Filepath)
	if err != nil {
		return nil, err
	}
	return h.stat(fs, r.Filepath, rest)
}

func (h *sftpHandlers) stat(fs *ShareFS, full, rest string) (sftp.ListerAt, error) {
	if fs == nil {
		return listing{fileInfo{e: Entry{Name: "/", Type: "directory", Modified: time.Now().UTC()}, readOnly: true}}, nil
	}
	if rest == "/" {
		e := rootEntry(fs.Access)
		return listing{fileInfo{e: e, readOnly: !fs.Access.Caps.Create}}, nil
	}
	e, err := fs.Stat(h.ctx, rest)
	if err != nil {
		return nil, sftpError(err)
	}
	e.Name = path.Base(full)
	return listing{fileInfo{e: e, readOnly: !fs.Access.Caps.Modify}}, nil
}

// RealPath makes a path absolute: clients start in /.
func (h *sftpHandlers) RealPath(p string) (string, error) {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	clean, err := CleanPath(p)
	return clean, sftpError(err)
}

type listing []os.FileInfo

func (l listing) ListAt(out []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(out, l[offset:])
	if n < len(out) {
		return n, io.EOF
	}
	return n, nil
}

// fileInfo is an Entry as os.FileInfo. Modes are what the caller may do,
// not the file's mode on its server.
type fileInfo struct {
	e        Entry
	readOnly bool
}

func (f fileInfo) Name() string       { return f.e.Name }
func (f fileInfo) Size() int64        { return f.e.Size }
func (f fileInfo) ModTime() time.Time { return f.e.Modified }
func (f fileInfo) IsDir() bool        { return f.e.Type == "directory" }
func (f fileInfo) Sys() any           { return nil }
func (f fileInfo) Mode() os.FileMode {
	switch {
	case f.IsDir() && f.readOnly:
		return os.ModeDir | 0o555
	case f.IsDir():
		return os.ModeDir | 0o755
	case f.readOnly:
		return 0o444
	}
	return 0o644
}
