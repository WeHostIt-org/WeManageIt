package filechannel

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/terminal"
)

// MaxChannels is how many file channels an agent keeps open at once.
const MaxChannels = 8

// errReadOnly answers every change on a read-only channel.
var errReadOnly = &hostinfo.Error{Status: 403, Message: "This file channel is read-only"}

// NewSession starts the agent's end of a file channel: an SFTP server over
// hostRoot (the agent's -host-root) as spec allows, as a terminal session
// that terminal.Serve carries over the WebSocket. Every path is confined
// with os.Root; every change goes through package hostinfo.
func NewSession(hostRoot string, spec terminal.FilesSpec) (terminal.Session, error) {
	if hostRoot == "" {
		return nil, errors.New("Host access is not enabled on this server. Restart the agent with -host-root.")
	}
	if spec.Root != "" && spec.Root != "/" {
		return nil, errors.New("This agent serves file channels for the host root only")
	}
	root, err := hostinfo.OpenRoot(hostRoot)
	if err != nil {
		return nil, err
	}
	idle := time.Duration(spec.IdleSeconds) * time.Second
	if idle <= 0 {
		idle = 2 * time.Minute
	}
	if idle > 10*time.Minute {
		idle = 10 * time.Minute
	}
	h := &handlers{hostRoot: hostRoot, root: root, readOnly: spec.ReadOnly}
	rsIn, toRS := io.Pipe()
	out, outW := io.Pipe()
	s := &session{h: h, toRS: toRS, rsIn: rsIn, out: out, outW: outW, idle: idle, done: make(chan struct{}), ext: make(chan struct{}, 4)}
	s.in.emit = s.route
	s.active.Store(time.Now().UnixNano())
	fromRS := &framer{emit: s.send}
	s.rs = sftp.NewRequestServer(serverConn{Reader: rsIn, Writer: fromRS, close: func() error { return rsIn.Close() }},
		sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h}, sftp.WithStartDirectory("/"))
	go func() {
		_ = s.rs.Serve()
		s.Close()
	}()
	go s.watch()
	return s, nil
}

type serverConn struct {
	io.Reader
	io.Writer
	close func() error
}

func (c serverConn) Close() error { return c.close() }

// session is the agent's end of one file channel.
type session struct {
	h        *handlers
	rs       *sftp.RequestServer
	in       framer
	toRS     *io.PipeWriter
	rsIn     *io.PipeReader
	out      *io.PipeReader
	outW     *io.PipeWriter
	outMu    sync.Mutex
	idle     time.Duration
	active   atomic.Int64
	busy     atomic.Int32
	ext      chan struct{}
	done     chan struct{}
	closeOne sync.Once
}

// Write takes bytes from Core: SFTP packets, or WeManageIt's own extended
// requests, which the agent answers itself.
func (s *session) Write(p []byte) (int, error) {
	s.active.Store(time.Now().UnixNano())
	return s.in.Write(p)
}

func (s *session) route(pkt []byte) error {
	id, name, body, ok := parseExtended(pkt)
	if !ok {
		_, err := s.toRS.Write(pkt)
		return err
	}
	body = append([]byte(nil), body...)
	select {
	case s.ext <- struct{}{}:
	case <-s.done:
		return io.ErrClosedPipe
	}
	s.busy.Add(1)
	go func() {
		defer func() { <-s.ext; s.busy.Add(-1); s.active.Store(time.Now().UnixNano()) }()
		answer, _ := json.Marshal(s.h.extended(name, body))
		_ = s.send(extendedReply(id, answer))
	}()
	return nil
}

// send writes one whole packet towards Core.
func (s *session) send(pkt []byte) error {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	_, err := s.outW.Write(pkt)
	return err
}

// Read gives terminal.Serve the bytes for Core.
func (s *session) Read(p []byte) (int, error) { return s.out.Read(p) }

func (s *session) Resize(int, int) error { return nil }
func (s *session) ExitCode() int         { return 0 }

func (s *session) Close() error {
	s.closeOne.Do(func() {
		close(s.done)
		_ = s.toRS.Close()
		_ = s.rs.Close()
		_ = s.outW.Close()
		_ = s.h.root.Close()
	})
	return nil
}

// watch closes the channel after it has been idle (no request from Core
// and none being answered) for s.idle.
func (s *session) watch() {
	tick := time.NewTicker(s.idle / 8)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case now := <-tick.C:
			if s.busy.Load() == 0 && now.Sub(time.Unix(0, s.active.Load())) > s.idle {
				s.Close()
				return
			}
		}
	}
}

// handlers serve SFTP requests below the host root. Reads open paths with
// os.Root, which refuses ".." and links that leave the root; changes call
// package hostinfo, which also refuses the root itself and the kernel's
// pseudo-filesystems.
type handlers struct {
	hostRoot string
	root     *os.Root
	readOnly bool
}

// fail turns an error into one pkg/sftp answers with the right status code
// and the host error's message.
func fail(err error) error {
	if err == nil {
		return nil
	}
	var h *hostinfo.Error
	if !errors.As(err, &h) {
		h, _ = hostinfo.FileError(err).(*hostinfo.Error)
		if h == nil {
			return err
		}
	}
	code := sftp.ErrSSHFxFailure
	switch {
	case h.Status == 404:
		code = sftp.ErrSSHFxNoSuchFile
	case h.Status == 403, strings.Contains(h.Message, "leaves the host root"):
		code = sftp.ErrSSHFxPermissionDenied
	}
	return codedError{msg: h.Message, code: code}
}

type codedError struct {
	msg  string
	code error
}

func (e codedError) Error() string { return e.msg }
func (e codedError) Unwrap() error { return e.code }

func unsupported(what string) error {
	return codedError{msg: what + " is not supported on this channel", code: sftp.ErrSSHFxOpUnsupported}
}

func (h *handlers) rel(p string) (string, string, error) {
	clean, rel, err := hostinfo.Relative(p)
	return clean, rel, fail(err)
}

func (h *handlers) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	_, rel, err := h.rel(r.Filepath)
	if err != nil {
		return nil, err
	}
	f, err := h.root.Open(rel)
	if err != nil {
		return nil, fail(err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = &hostinfo.Error{Status: 400, Message: "Only regular files can be downloaded"}
		}
		return nil, fail(err)
	}
	return f, nil
}

// Filewrite writes a part file. A path named as a part file is written in
// place (Core's uploads, resumed at an offset and committed with
// ExtCommit); any other path gets a new part file beside it that replaces
// the file when the handle is closed after a complete transfer.
func (h *handlers) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	if h.readOnly {
		return nil, fail(errReadOnly)
	}
	clean, rel, err := hostinfo.Changeable(r.Filepath)
	if err != nil {
		return nil, fail(err)
	}
	flags := r.Pflags()
	if hostinfo.IsPart(path.Base(rel)) {
		if info, err := h.root.Lstat(rel); err == nil && !info.Mode().IsRegular() {
			return nil, fail(&hostinfo.Error{Status: 400, Message: "An upload part must be a regular file"})
		}
		mode := os.O_WRONLY | os.O_CREATE | noFollow
		if flags.Trunc {
			mode |= os.O_TRUNC
		}
		f, err := h.root.OpenFile(rel, mode, 0o600)
		if err != nil {
			return nil, fail(err)
		}
		return f, nil
	}
	// A new part starts empty, so it can only replace a file as a whole.
	if !flags.Trunc && !flags.Excl {
		if _, err := h.root.Lstat(rel); err == nil {
			return nil, unsupported("Writing into an existing file")
		}
	}
	var id [12]byte
	_, _ = rand.Read(id[:])
	part := path.Join(path.Dir(rel), hostinfo.PartPrefix+hex.EncodeToString(id[:]))
	f, err := h.root.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollow, 0o600)
	if err != nil {
		return nil, fail(err)
	}
	return &partWriter{File: f, h: h, part: "/" + part, target: clean, change: hostinfo.Change{Create: flags.Excl}}, nil
}

// partWriter commits its part file when pkg/sftp closes the handle, unless
// the transfer failed (the connection broke), when the part is removed.
type partWriter struct {
	*os.File
	h            *handlers
	part, target string
	change       hostinfo.Change
	failed       atomic.Bool
}

func (w *partWriter) TransferError(error) { w.failed.Store(true) }

func (w *partWriter) Close() error {
	err := w.File.Close()
	if err == nil && w.failed.Load() {
		err = errors.New("The upload was interrupted")
	}
	if err == nil {
		if _, err = hostinfo.Commit(w.h.hostRoot, w.part, w.target, w.change); err == nil {
			return nil
		}
	}
	_ = hostinfo.RemovePart(w.h.hostRoot, w.part)
	return fail(err)
}

func (h *handlers) Filecmd(r *sftp.Request) error {
	if h.readOnly {
		return fail(errReadOnly)
	}
	var err error
	switch r.Method {
	case "Setstat":
		flags := r.AttrFlags()
		if !flags.Permissions || flags.Size || flags.UidGid || flags.Acmodtime {
			return unsupported("Changing anything but permissions")
		}
		_, err = hostinfo.Chmod(h.hostRoot, r.Filepath, hostinfo.Change{Mode: fmt.Sprintf("%04o", r.Attributes().Mode&0o7777)})
	case "Rename":
		_, err = hostinfo.Rename(h.hostRoot, r.Filepath, hostinfo.Change{Target: r.Target})
	case "Mkdir":
		_, err = hostinfo.Mkdir(h.hostRoot, r.Filepath, hostinfo.Change{})
	case "Rmdir", "Remove":
		_, rel, rerr := h.rel(r.Filepath)
		if rerr != nil {
			return rerr
		}
		info, lerr := h.root.Lstat(rel)
		if lerr != nil {
			return fail(lerr)
		}
		if info.IsDir() != (r.Method == "Rmdir") {
			if info.IsDir() {
				return fail(&hostinfo.Error{Status: 400, Message: "This is a folder; remove it as one"})
			}
			return fail(&hostinfo.Error{Status: 400, Message: "This is not a folder"})
		}
		err = hostinfo.Delete(h.hostRoot, r.Filepath, hostinfo.Change{})
	default:
		return unsupported(r.Method)
	}
	return fail(err)
}

// PosixRename replaces an existing target, as posix-rename@openssh.com asks.
func (h *handlers) PosixRename(r *sftp.Request) error {
	if h.readOnly {
		return fail(errReadOnly)
	}
	_, err := hostinfo.Rename(h.hostRoot, r.Filepath, hostinfo.Change{Target: r.Target, Overwrite: true})
	return fail(err)
}

func (h *handlers) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	_, rel, err := h.rel(r.Filepath)
	if err != nil {
		return nil, err
	}
	switch r.Method {
	case "List":
		f, err := h.root.Open(rel)
		if err != nil {
			return nil, fail(err)
		}
		defer f.Close()
		infos, err := f.Readdir(-1)
		if err != nil {
			return nil, fail(err)
		}
		// Part files are uploads in progress; they stay hidden.
		shown := infos[:0]
		for _, i := range infos {
			if !hostinfo.IsPart(i.Name()) {
				shown = append(shown, i)
			}
		}
		return lister(shown), nil
	case "Stat":
		info, err := h.root.Stat(rel)
		if err != nil {
			return nil, fail(err)
		}
		return lister{info}, nil
	}
	return nil, unsupported(r.Method)
}

// Lstat describes a link itself rather than what it points to.
func (h *handlers) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	_, rel, err := h.rel(r.Filepath)
	if err != nil {
		return nil, err
	}
	info, err := h.root.Lstat(rel)
	if err != nil {
		return nil, fail(err)
	}
	return lister{info}, nil
}

// Readlink shows where a link points; it is never followed out of the root.
func (h *handlers) Readlink(p string) (string, error) {
	_, rel, err := h.rel(p)
	if err != nil {
		return "", err
	}
	target, err := h.root.Readlink(rel)
	return target, fail(err)
}

var (
	_ sftp.LstatFileLister      = (*handlers)(nil)
	_ sftp.ReadlinkFileLister   = (*handlers)(nil)
	_ sftp.RealPathFileLister   = (*handlers)(nil)
	_ sftp.PosixRenameFileCmder = (*handlers)(nil)
	_ sftp.TransferError        = (*partWriter)(nil)
)

func (h *handlers) RealPath(p string) (string, error) {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	clean, err := hostinfo.CleanPath(p)
	return clean, fail(err)
}

type lister []os.FileInfo

func (l lister) ListAt(out []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(out, l[offset:])
	if n < len(out) {
		return n, io.EOF
	}
	return n, nil
}

// extended answers WeManageIt's own requests.
func (h *handlers) extended(name string, body []byte) Reply {
	var req Request
	if json.Unmarshal(body, &req) != nil {
		return Reply{Status: 400, Message: "Invalid file channel request"}
	}
	var r Reply
	var err error
	switch name {
	case ExtHash:
		r.SHA256, r.Size, err = hostinfo.Hash(h.hostRoot, req.Path, req.Offset, req.Length)
	case ExtChange, ExtCommit, ExtAbort:
		if h.readOnly {
			err = errReadOnly
			break
		}
		switch name {
		case ExtChange:
			// Writes come as part files; every other change is the host
			// task's own.
			if !hostinfo.IsChange(req.Action) || req.Action == "write" {
				err = &hostinfo.Error{Status: 400, Message: "Action must be mkdir, rename, delete or chmod"}
				break
			}
			r.Entry, err = hostinfo.HandleChange(h.hostRoot, req.Action, req.Path, req.Change, strings.NewReader(""))
		case ExtCommit:
			r.Entry, err = hostinfo.Commit(h.hostRoot, req.Part, req.Path, req.Change)
		case ExtAbort:
			err = hostinfo.RemovePart(h.hostRoot, req.Part)
		}
	default:
		return Reply{Status: 400, Message: "Unknown file channel request"}
	}
	var hostErr *hostinfo.Error
	switch {
	case errors.As(err, &hostErr):
		return Reply{Status: hostErr.Status, Message: hostErr.Message}
	case err != nil:
		if fe, ok := hostinfo.FileError(err).(*hostinfo.Error); ok {
			return Reply{Status: fe.Status, Message: fe.Message}
		}
		return Reply{Status: 500, Message: "The agent could not complete the request: " + err.Error()}
	}
	return r
}
