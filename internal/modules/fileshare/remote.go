package fileshare

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"github.com/studio-b12/gowebdav"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/probe"
	"wemanageit/internal/sshdial"
)

// Remote file systems (design §12.1–12.2): a File Connection opened as
// FS, rooted at its base folder (and a gateway share's path under it).
// Clients are kept for a few minutes per connection and identity.

const remoteIdle = 3 * time.Minute

// remoteClient is an open client to a connection, shared by the FSs that
// use it until it idles.
type remoteClient struct {
	key     string
	connID  string
	sftp    *sftp.Client
	ssh     *ssh.Client
	ftp     *ftpPool
	dav     *davClient
	used    time.Time
	failure error
}

func (c *remoteClient) close() {
	if c.sftp != nil {
		c.sftp.Close()
	}
	if c.ssh != nil {
		c.ssh.Close()
	}
	if c.ftp != nil {
		c.ftp.close()
	}
}

type remotePool struct {
	mu      sync.Mutex
	clients map[string]*remoteClient
}

func (m *Module) remotes() *remotePool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.remotePool == nil {
		m.remotePool = &remotePool{clients: map[string]*remoteClient{}}
		go m.remotePool.sweep()
	}
	return m.remotePool
}

func (p *remotePool) sweep() {
	for range time.Tick(30 * time.Second) {
		p.mu.Lock()
		for k, c := range p.clients {
			if time.Since(c.used) > remoteIdle {
				c.close()
				delete(p.clients, k)
			}
		}
		p.mu.Unlock()
	}
}

// dropRemote closes a connection's clients after it changed.
func (m *Module) dropRemote(connID string) {
	p := m.remotes()
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, c := range p.clients {
		if c.connID == connID {
			c.close()
			delete(p.clients, k)
		}
	}
}

func (m *Module) forget(c *remoteClient) {
	p := m.remotes()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clients[c.key] == c {
		c.close()
		delete(p.clients, c.key)
	}
}

// remoteShare opens a gateway share: the connection, as the person who
// saved it last (whose use of the Credential is checked).
func (m *Module) remoteShare(ctx context.Context, s Share) (FS, error) {
	c, err := m.connection(ctx, s.ConnectionID)
	if err != nil {
		return nil, &hostinfo.Error{Status: 502, Message: "The share's File Connection is not available"}
	}
	return m.openRemote(ctx, c, c.SavedByID, s.Path)
}

// openRemote opens a connection as userID, rooted at sub under its base
// folder.
func (m *Module) openRemote(ctx context.Context, c FileConnection, userID, sub string) (FS, error) {
	if m.Resources == nil {
		return nil, &hostinfo.Error{Status: 502, Message: "Credentials are unavailable"}
	}
	root := path.Join(c.BasePath, sub)
	key := fmt.Sprintf("%s/%d/%s", c.ID, c.Version, userID)
	p := m.remotes()
	p.mu.Lock()
	rc := p.clients[key]
	if rc != nil {
		rc.used = time.Now()
	}
	p.mu.Unlock()
	if rc == nil {
		var err error
		if rc, err = m.dialRemote(ctx, c, userID); err != nil {
			return nil, err
		}
		rc.key, rc.connID, rc.used = key, c.ID, time.Now()
		p.mu.Lock()
		if old := p.clients[key]; old != nil {
			old.close()
		}
		p.clients[key] = rc
		p.mu.Unlock()
	}
	switch {
	case rc.sftp != nil:
		return &sftpRemote{m: m, rc: rc, root: root}, nil
	case rc.ftp != nil:
		return &ftpRemote{m: m, rc: rc, root: root}, nil
	default:
		return &davRemote{m: m, rc: rc, root: root}, nil
	}
}

func (m *Module) dialRemote(ctx context.Context, c FileConnection, userID string) (*remoteClient, error) {
	use := credentials.Use{Workspace: c.WorkspaceID, UserID: userID, Flow: "File Connection " + c.Name, Node: "File Sharing", Credential: c.CredentialID}
	res, err := m.Resources.Resource(ctx, use, connectionProtocols[c.Protocol])
	if err != nil {
		return nil, &hostinfo.Error{Status: 502, Message: "The connection's Credential cannot be used: " + err.Error()}
	}
	rc, err := m.dialWith(ctx, c, res)
	if m.CredentialService != nil {
		m.CredentialService.Done(context.WithoutCancel(ctx), use, err)
	}
	if err != nil {
		m.noteCheck(context.WithoutCancel(ctx), c.ID, false, remoteMessage(err))
		return nil, err
	}
	return rc, nil
}

// dialRemoteHook replaces the dial in tests.
var remoteDialer = func(allowPrivate bool, timeout time.Duration) *net.Dialer {
	return probe.GuardedDialer(allowPrivate, timeout)
}

func (m *Module) dialWith(ctx context.Context, c FileConnection, res credentials.Resource) (*remoteClient, error) {
	if err := credentialAllows(res, c.Protocol, c.Host, c.Port); err != nil {
		return nil, &hostinfo.Error{Status: 502, Message: err.Error()}
	}
	address := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	unreachable := func(err error) error {
		return &hostinfo.Error{Status: 502, Message: fmt.Sprintf("Could not reach %s: %v", address, err)}
	}
	switch c.Protocol {
	case "sftp":
		login, err := sshdial.LoginOf(res.Name, res.AdminSaved, res.Values)
		if err != nil {
			return nil, &hostinfo.Error{Status: 502, Message: err.Error()}
		}
		cl, err := login.Dial(ctx, func(t time.Duration) *net.Dialer { return remoteDialer(c.AdminSaved, t) }, c.Host, c.Port, 20*time.Second)
		if err != nil {
			return nil, &hostinfo.Error{Status: 502, Message: err.Error()}
		}
		s, err := sftp.NewClient(cl, sftp.UseConcurrentWrites(true))
		if err != nil {
			cl.Close()
			return nil, unreachable(err)
		}
		return &remoteClient{ssh: cl, sftp: s}, nil
	case "ftps":
		pool := &ftpPool{c: c, user: fmt.Sprint(res.Values["user"]), pass: fmt.Sprint(res.Values["password"]), tls: tlsFor(c)}
		conn, err := pool.get(ctx)
		if err != nil {
			return nil, err
		}
		pool.put(conn)
		return &remoteClient{ftp: pool}, nil
	case "webdav":
		d := newDavClient(c, fmt.Sprint(res.Values["user"]), fmt.Sprint(res.Values["password"]))
		if _, err := d.cl.Stat(c.BasePath); err != nil {
			return nil, remoteError(err)
		}
		return &remoteClient{dav: d}, nil
	}
	return nil, badRequest("Unknown protocol")
}

// tlsFor is the TLS a connection checks: the pinned certificate, or the
// usual verification against the host name.
func tlsFor(c FileConnection) *tls.Config {
	cfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(8)}
	if c.Options.PinCertificate && c.Options.Certificate != "" {
		want := c.Options.Certificate
		cfg.InsecureSkipVerify = true
		cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 || certFingerprint(raw[0]) != want {
				return errors.New("the server's certificate changed since the connection was saved (pinned " + want + ")")
			}
			return nil
		}
	}
	return cfg
}

func certFingerprint(der []byte) string {
	h := sha256.Sum256(der)
	return "SHA256:" + hex.EncodeToString(h[:])
}

// fetchCertificate reads the certificate a server presents now, to pin.
func (m *Module) fetchCertificate(ctx context.Context, in FileConnectionInput, allowPrivate bool) (string, error) {
	var seen string
	cfg := &tls.Config{ServerName: in.Host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if len(raw) > 0 {
			seen = certFingerprint(raw[0])
		}
		return nil
	}}
	address := net.JoinHostPort(in.Host, strconv.Itoa(in.Port))
	d := remoteDialer(allowPrivate, 15*time.Second)
	if in.Protocol == "ftps" && in.Options.TLS == "explicit" {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		conn, err := ftp.Dial(address, ftp.DialWithContext(cctx), ftp.DialWithDialer(*d), ftp.DialWithExplicitTLS(cfg), ftp.DialWithTimeout(15*time.Second))
		if err != nil {
			return "", err
		}
		_ = conn.Quit()
	} else {
		conn, err := (&tls.Dialer{NetDialer: d, Config: cfg}).DialContext(ctx, "tcp", address)
		if err != nil {
			return "", err
		}
		conn.Close()
	}
	if seen == "" {
		return "", errors.New("the server presented no certificate")
	}
	return seen, nil
}

// remoteError maps a remote server's error to File Sharing's.
func remoteError(err error) error {
	if err == nil {
		return nil
	}
	var h *hostinfo.Error
	if errors.As(err, &h) {
		return err
	}
	var tp *textproto.Error
	switch {
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, fs.ErrNotExist) || gowebdav.IsErrNotFound(err):
		return errNotFound
	case errors.Is(err, os.ErrPermission) || gowebdav.IsErrCode(err, 403) || gowebdav.IsErrCode(err, 401):
		return &hostinfo.Error{Status: 403, Message: "The remote server refused this"}
	case errors.As(err, &tp) && tp.Code == ftp.StatusFileUnavailable:
		return errNotFound
	case errors.As(err, &tp):
		return &hostinfo.Error{Status: 502, Message: "The remote server answered: " + strings.TrimSpace(tp.Msg)}
	}
	var se *sftp.StatusError
	if errors.As(err, &se) {
		switch se.FxCode() {
		case sftp.ErrSSHFxNoSuchFile:
			return errNotFound
		case sftp.ErrSSHFxPermissionDenied:
			return &hostinfo.Error{Status: 403, Message: "The remote server refused this"}
		}
	}
	return &hostinfo.Error{Status: 502, Message: "The remote server failed: " + err.Error()}
}

func partName(p string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	// Not a dot name: servers that hide dot files (WeManageIt among them)
	// may refuse to write one.
	return path.Join(path.Dir(p), "~wmi-part-"+hex.EncodeToString(b))
}

var errExists = &hostinfo.Error{Status: 409, Message: "A file with that name exists"}

// rangeFile reads a remote file through streams opened at an offset:
// sequential reads use one stream; ReadAt and Seek reopen when needed.
type rangeFile struct {
	open   func(off int64) (io.ReadCloser, error)
	size   int64
	pos    int64
	cur    io.ReadCloser
	curPos int64
	done   func()
	mu     sync.Mutex
}

func (f *rangeFile) readAt(p []byte, off int64) (int, error) {
	if off >= f.size {
		return 0, io.EOF
	}
	if f.cur == nil || f.curPos != off {
		if f.cur != nil {
			f.cur.Close()
		}
		rc, err := f.open(off)
		if err != nil {
			f.cur = nil
			return 0, remoteError(err)
		}
		f.cur, f.curPos = rc, off
	}
	n, err := f.cur.Read(p)
	f.curPos += int64(n)
	if err == io.EOF && f.curPos < f.size {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (f *rangeFile) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.readAt(p, f.pos)
	f.pos += int64(n)
	return n, err
}

func (f *rangeFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for total < len(p) {
		n, err := f.readAt(p[total:], off+int64(total))
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			break
		}
	}
	return total, nil
}

func (f *rangeFile) Seek(off int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch whence {
	case io.SeekCurrent:
		off += f.pos
	case io.SeekEnd:
		off += f.size
	}
	if off < 0 {
		return 0, errors.New("negative position")
	}
	f.pos = off
	return off, nil
}

func (f *rangeFile) WriteTo(w io.Writer) (int64, error) {
	buf := make([]byte, 256<<10)
	var total int64
	for {
		n, err := f.Read(buf)
		if n > 0 {
			k, werr := w.Write(buf[:n])
			total += int64(k)
			if werr != nil {
				return total, werr
			}
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

func (f *rangeFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur != nil {
		f.cur.Close()
		f.cur = nil
	}
	if f.done != nil {
		f.done()
		f.done = nil
	}
	return nil
}

// pipeWriter turns sequential WriteAt calls into a stream a goroutine
// sends; Commit waits for it and puts the part file in place.
type pipeWriter struct {
	pw      *io.PipeWriter
	off     int64
	result  chan error
	commit  func(ctx context.Context) (Entry, error)
	abort   func()
	mu      sync.Mutex
	settled bool
	pending map[int64][]byte
	held    int64
}

func newPipeWriter(send func(r io.Reader) error, commit func(ctx context.Context) (Entry, error), abort func()) *pipeWriter {
	pr, pw := io.Pipe()
	w := &pipeWriter{pw: pw, result: make(chan error, 1), commit: commit, abort: abort}
	go func() {
		err := send(pr)
		pr.CloseWithError(err)
		w.result <- err
	}()
	return w
}

// pipePending is how much a pipeWriter holds of pieces that arrived ahead
// of their turn (SFTP clients write several pieces at once).
const pipePending = 64 << 20

func (w *pipeWriter) WriteAt(p []byte, off int64) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case off < w.off:
		return 0, &hostinfo.Error{Status: 400, Message: "This remote server takes files in order only"}
	case off > w.off:
		if w.held+int64(len(p)) > pipePending {
			return 0, &hostinfo.Error{Status: 400, Message: "This remote server takes files in order only"}
		}
		if w.pending == nil {
			w.pending = map[int64][]byte{}
		}
		w.pending[off] = append([]byte(nil), p...)
		w.held += int64(len(p))
		return len(p), nil
	}
	n, err = w.pw.Write(p)
	w.off += int64(n)
	defer func() { err = remoteError(err) }()
	for err == nil {
		next, ok := w.pending[w.off]
		if !ok {
			break
		}
		delete(w.pending, w.off)
		w.held -= int64(len(next))
		var k int
		k, err = w.pw.Write(next)
		w.off += int64(k)
	}
	return n, err
}

func (w *pipeWriter) Commit(ctx context.Context) (Entry, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) > 0 {
		_ = w.pw.CloseWithError(errors.New("pieces missing"))
		<-w.result
		w.settled = true
		w.abort()
		return Entry{}, &hostinfo.Error{Status: 400, Message: "The upload has a gap; send the whole file again"}
	}
	_ = w.pw.Close()
	if err := <-w.result; err != nil {
		w.settled = true
		w.abort()
		return Entry{}, remoteError(err)
	}
	w.settled = true
	e, err := w.commit(ctx)
	if err != nil {
		w.abort()
	}
	return e, err
}

func (w *pipeWriter) Abort() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.settled {
		return
	}
	w.settled = true
	_ = w.pw.CloseWithError(errors.New("aborted"))
	<-w.result
	w.abort()
}

// sftpRemote is a connection over SFTP.
type sftpRemote struct {
	m    *Module
	rc   *remoteClient
	root string
}

func (s *sftpRemote) full(p string) string { return path.Join(s.root, p) }

func (s *sftpRemote) check(err error) error {
	if err != nil && (errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed)) {
		s.m.forget(s.rc)
	}
	return remoteError(err)
}

func (s *sftpRemote) Stat(_ context.Context, p string) (Entry, error) {
	info, err := s.rc.sftp.Lstat(s.full(p))
	if err != nil {
		return Entry{}, s.check(err)
	}
	e := entryOf(info)
	if p == "/" {
		e.Name = "/"
	}
	return e, nil
}

func (s *sftpRemote) List(_ context.Context, p string) ([]Entry, error) {
	list, err := s.rc.sftp.ReadDir(s.full(p))
	if err != nil {
		return nil, s.check(err)
	}
	out := make([]Entry, 0, len(list))
	for _, i := range list {
		out = append(out, entryOf(i))
	}
	return out, nil
}

func (s *sftpRemote) Open(_ context.Context, p string) (File, int64, error) {
	info, err := s.rc.sftp.Lstat(s.full(p))
	if err != nil {
		return nil, 0, s.check(err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, &hostinfo.Error{Status: 400, Message: "Only regular files can be read (links are not followed)"}
	}
	f, err := s.rc.sftp.Open(s.full(p))
	if err != nil {
		return nil, 0, s.check(err)
	}
	return f, info.Size(), nil
}

func (s *sftpRemote) Create(_ context.Context, p string, opts CreateOptions) (Writer, error) {
	target := s.full(p)
	if opts.Exclusive {
		if _, err := s.rc.sftp.Lstat(target); err == nil {
			return nil, errExists
		}
	}
	part := partName(target)
	f, err := s.rc.sftp.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, s.check(err)
	}
	return &sftpRemoteWriter{s: s, f: f, part: part, target: target, exclusive: opts.Exclusive}, nil
}

type sftpRemoteWriter struct {
	s         *sftpRemote
	f         *sftp.File
	part      string
	target    string
	exclusive bool
	once      sync.Once
}

func (w *sftpRemoteWriter) WriteAt(p []byte, off int64) (int, error) {
	n, err := w.f.WriteAt(p, off)
	return n, remoteError(err)
}

func (w *sftpRemoteWriter) Commit(context.Context) (Entry, error) {
	if err := w.f.Close(); err != nil {
		w.Abort()
		return Entry{}, remoteError(err)
	}
	var err error
	if w.exclusive {
		err = w.s.rc.sftp.Rename(w.part, w.target)
	} else {
		err = w.s.rc.sftp.PosixRename(w.part, w.target)
	}
	if err != nil {
		w.Abort()
		return Entry{}, remoteError(err)
	}
	w.once.Do(func() {})
	info, err := w.s.rc.sftp.Lstat(w.target)
	if err != nil {
		return Entry{Name: path.Base(w.target), Type: "file"}, nil
	}
	return entryOf(info), nil
}

func (w *sftpRemoteWriter) Abort() {
	w.once.Do(func() {
		_ = w.f.Close()
		_ = w.s.rc.sftp.Remove(w.part)
	})
}

func (s *sftpRemote) Mkdir(_ context.Context, p string) error {
	return s.check(s.rc.sftp.Mkdir(s.full(p)))
}

func (s *sftpRemote) Rename(_ context.Context, from, to string, overwrite bool) error {
	if overwrite {
		return s.check(s.rc.sftp.PosixRename(s.full(from), s.full(to)))
	}
	if _, err := s.rc.sftp.Lstat(s.full(to)); err == nil {
		return errExists
	}
	return s.check(s.rc.sftp.Rename(s.full(from), s.full(to)))
}

func (s *sftpRemote) Remove(_ context.Context, p string, recursive bool) error {
	full := s.full(p)
	info, err := s.rc.sftp.Lstat(full)
	if err != nil {
		return s.check(err)
	}
	if !info.IsDir() {
		return s.check(s.rc.sftp.Remove(full))
	}
	if recursive {
		return s.check(s.rc.sftp.RemoveAll(full))
	}
	return s.check(s.rc.sftp.RemoveDirectory(full))
}

// ftpPool keeps a few logged-in FTPS control connections: each carries
// one operation at a time.
type ftpPool struct {
	c          FileConnection
	user, pass string
	tls        *tls.Config
	mu         sync.Mutex
	idle       []*ftp.ServerConn
}

func (p *ftpPool) get(ctx context.Context) (*ftp.ServerConn, error) {
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		c := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		if c.NoOp() == nil {
			return c, nil
		}
		_ = c.Quit()
	} else {
		p.mu.Unlock()
	}
	address := net.JoinHostPort(p.c.Host, strconv.Itoa(p.c.Port))
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	opts := []ftp.DialOption{ftp.DialWithContext(cctx), ftp.DialWithDialer(*remoteDialer(p.c.AdminSaved, 15*time.Second)), ftp.DialWithTimeout(30 * time.Second)}
	if p.c.Options.TLS == "implicit" {
		opts = append(opts, ftp.DialWithTLS(p.tls))
	} else {
		opts = append(opts, ftp.DialWithExplicitTLS(p.tls))
	}
	conn, err := ftp.Dial(address, opts...)
	if err != nil {
		return nil, &hostinfo.Error{Status: 502, Message: fmt.Sprintf("Could not reach %s: %v", address, err)}
	}
	if err := conn.Login(p.user, p.pass); err != nil {
		_ = conn.Quit()
		return nil, &hostinfo.Error{Status: 502, Message: address + " refused the Credential's login"}
	}
	return conn, nil
}

func (p *ftpPool) put(c *ftp.ServerConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.idle) < 4 {
		p.idle = append(p.idle, c)
		return
	}
	_ = c.Quit()
}

func (p *ftpPool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.idle {
		_ = c.Quit()
	}
	p.idle = nil
}

type ftpRemote struct {
	m    *Module
	rc   *remoteClient
	root string
}

func (f *ftpRemote) full(p string) string { return path.Join(f.root, p) }

func (f *ftpRemote) with(ctx context.Context, op func(c *ftp.ServerConn) error) error {
	c, err := f.rc.ftp.get(ctx)
	if err != nil {
		return err
	}
	err = op(c)
	var tp *textproto.Error
	if err == nil || errors.As(err, &tp) {
		f.rc.ftp.put(c)
	} else {
		_ = c.Quit()
	}
	return err
}

func ftpEntry(e *ftp.Entry) Entry {
	out := Entry{Name: e.Name, Size: int64(e.Size), Modified: e.Time.UTC(), Type: "other"}
	switch e.Type {
	case ftp.EntryTypeFile:
		out.Type = "file"
	case ftp.EntryTypeFolder:
		out.Type, out.Size = "directory", 0
	case ftp.EntryTypeLink:
		out.Type = "symlink"
	}
	return out
}

func (f *ftpRemote) Stat(ctx context.Context, p string) (Entry, error) {
	full := f.full(p)
	var out Entry
	err := f.with(ctx, func(c *ftp.ServerConn) error {
		if e, err := c.GetEntry(full); err == nil {
			out = ftpEntry(e)
			return nil
		}
		// No MLST: find it in its folder's listing.
		if full == "/" {
			out = Entry{Name: "/", Type: "directory"}
			return nil
		}
		list, err := c.List(path.Dir(full))
		if err != nil {
			return err
		}
		for _, e := range list {
			if e.Name == path.Base(full) {
				out = ftpEntry(e)
				return nil
			}
		}
		return os.ErrNotExist
	})
	if p == "/" {
		out.Name = "/"
	} else {
		out.Name = path.Base(full)
	}
	return out, remoteError(err)
}

func (f *ftpRemote) List(ctx context.Context, p string) ([]Entry, error) {
	var out []Entry
	err := f.with(ctx, func(c *ftp.ServerConn) error {
		list, err := c.List(f.full(p))
		if err != nil {
			return err
		}
		out = make([]Entry, 0, len(list))
		for _, e := range list {
			if e.Name != "." && e.Name != ".." && e.Name != "" {
				out = append(out, ftpEntry(e))
			}
		}
		return nil
	})
	return out, remoteError(err)
}

func (f *ftpRemote) Open(ctx context.Context, p string) (File, int64, error) {
	e, err := f.Stat(ctx, p)
	if err != nil {
		return nil, 0, err
	}
	if e.Type != "file" {
		return nil, 0, &hostinfo.Error{Status: 400, Message: "Only regular files can be read"}
	}
	c, err := f.rc.ftp.get(ctx)
	if err != nil {
		return nil, 0, err
	}
	full := f.full(p)
	var resp *ftp.Response
	rf := &rangeFile{size: e.Size}
	rf.open = func(off int64) (io.ReadCloser, error) {
		if resp != nil {
			// A transfer in progress: close it before another.
			_ = resp.Close()
			resp = nil
		}
		r, err := c.RetrFrom(full, uint64(off))
		if err != nil {
			return nil, err
		}
		resp = r
		return &ftpBody{r: r, clear: func() { resp = nil }}, nil
	}
	rf.done = func() {
		if resp != nil {
			_ = resp.Close()
		}
		f.rc.ftp.put(c)
	}
	return rf, e.Size, nil
}

type ftpBody struct {
	r     *ftp.Response
	clear func()
}

func (b *ftpBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *ftpBody) Close() error {
	b.clear()
	return b.r.Close()
}

func (f *ftpRemote) exists(ctx context.Context, full string) bool {
	_, err := f.Stat(ctx, strings.TrimPrefix(full, strings.TrimSuffix(f.root, "/")))
	return err == nil
}

func (f *ftpRemote) Create(ctx context.Context, p string, opts CreateOptions) (Writer, error) {
	target := f.full(p)
	if opts.Exclusive && f.exists(ctx, target) {
		return nil, errExists
	}
	c, err := f.rc.ftp.get(ctx)
	if err != nil {
		return nil, err
	}
	part := partName(target)
	var released bool
	release := func(ok bool) {
		if released {
			return
		}
		released = true
		if ok {
			f.rc.ftp.put(c)
		} else {
			_ = c.Quit()
		}
	}
	return newPipeWriter(
		func(r io.Reader) error { return c.Stor(part, r) },
		func(context.Context) (Entry, error) {
			if opts.Exclusive && f.exists(ctx, target) {
				return Entry{}, errExists
			}
			if !opts.Exclusive {
				_ = c.Delete(target)
			}
			if err := c.Rename(part, target); err != nil {
				return Entry{}, remoteError(err)
			}
			release(true)
			return Entry{Name: path.Base(target), Type: "file", Modified: time.Now().UTC()}, nil
		},
		func() {
			if !released {
				_ = c.Delete(part)
				release(true)
			}
		}), nil
}

func (f *ftpRemote) Mkdir(ctx context.Context, p string) error {
	return remoteError(f.with(ctx, func(c *ftp.ServerConn) error { return c.MakeDir(f.full(p)) }))
}

func (f *ftpRemote) Rename(ctx context.Context, from, to string, overwrite bool) error {
	if !overwrite && f.exists(ctx, f.full(to)) {
		return errExists
	}
	return remoteError(f.with(ctx, func(c *ftp.ServerConn) error {
		if overwrite {
			_ = c.Delete(f.full(to))
		}
		return c.Rename(f.full(from), f.full(to))
	}))
}

func (f *ftpRemote) Remove(ctx context.Context, p string, recursive bool) error {
	e, err := f.Stat(ctx, p)
	if err != nil {
		return err
	}
	return remoteError(f.with(ctx, func(c *ftp.ServerConn) error {
		switch {
		case e.Type != "directory":
			return c.Delete(f.full(p))
		case recursive:
			return c.RemoveDirRecur(f.full(p))
		}
		return c.RemoveDir(f.full(p))
	}))
}

// davClient is a WebDAV server: gowebdav for properties and changes, and
// plain requests for ranged reads and streamed writes (gowebdav buffers
// writes of unknown length in memory).
type davClient struct {
	cl   *gowebdav.Client
	http *http.Client
	base string
	user string
	pass string
}

func newDavClient(c FileConnection, user, pass string) *davClient {
	base := "https://" + net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	tr := &http.Transport{DialContext: remoteDialer(c.AdminSaved, 15*time.Second).DialContext, TLSClientConfig: tlsFor(c), ForceAttemptHTTP2: true,
		MaxIdleConnsPerHost: 4, IdleConnTimeout: remoteIdle, ResponseHeaderTimeout: time.Minute}
	cl := gowebdav.NewClient(base+"/", user, pass)
	cl.SetTransport(tr)
	cl.SetTimeout(5 * time.Minute)
	hc := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &davClient{cl: cl, http: hc, base: base, user: user, pass: pass}
}

func (d *davClient) url(p string) string {
	u := url.URL{Path: p}
	return d.base + u.EscapedPath()
}

type davRemote struct {
	m    *Module
	rc   *remoteClient
	root string
}

func (d *davRemote) full(p string) string { return path.Join(d.root, p) }

func (d *davRemote) Stat(_ context.Context, p string) (Entry, error) {
	info, err := d.rc.dav.cl.Stat(d.full(p))
	if err != nil {
		return Entry{}, remoteError(err)
	}
	e := entryOf(info)
	e.Name = path.Base(d.full(p))
	if p == "/" {
		e.Name = "/"
	}
	return e, nil
}

func (d *davRemote) List(_ context.Context, p string) ([]Entry, error) {
	list, err := d.rc.dav.cl.ReadDir(d.full(p))
	if err != nil {
		return nil, remoteError(err)
	}
	out := make([]Entry, 0, len(list))
	for _, i := range list {
		out = append(out, entryOf(i))
	}
	return out, nil
}

func (d *davRemote) Open(ctx context.Context, p string) (File, int64, error) {
	e, err := d.Stat(ctx, p)
	if err != nil {
		return nil, 0, err
	}
	if e.Type != "file" {
		return nil, 0, &hostinfo.Error{Status: 400, Message: "Only files can be read"}
	}
	full := d.full(p)
	rf := &rangeFile{size: e.Size}
	rf.open = func(off int64) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", d.rc.dav.url(full), nil)
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(d.rc.dav.user, d.rc.dav.pass)
		if off > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
		}
		res, err := d.rc.dav.http.Do(req)
		if err != nil {
			return nil, err
		}
		switch {
		case res.StatusCode == http.StatusPartialContent || (res.StatusCode == 200 && off == 0):
			return res.Body, nil
		case res.StatusCode == 200:
			if _, err := io.CopyN(io.Discard, res.Body, off); err != nil {
				res.Body.Close()
				return nil, err
			}
			return res.Body, nil
		}
		res.Body.Close()
		return nil, gowebdav.NewPathError("GET", full, res.StatusCode)
	}
	return rf, e.Size, nil
}

func (d *davRemote) Create(ctx context.Context, p string, opts CreateOptions) (Writer, error) {
	target := d.full(p)
	if opts.Exclusive {
		if _, err := d.rc.dav.cl.Stat(target); err == nil {
			return nil, errExists
		}
	}
	part := partName(target)
	return newPipeWriter(
		func(r io.Reader) error {
			req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), "PUT", d.rc.dav.url(part), r)
			if err != nil {
				return err
			}
			req.SetBasicAuth(d.rc.dav.user, d.rc.dav.pass)
			req.ContentLength = -1
			res, err := d.rc.dav.http.Do(req)
			if err != nil {
				return err
			}
			io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
			res.Body.Close()
			if res.StatusCode != 200 && res.StatusCode != 201 && res.StatusCode != 204 {
				return gowebdav.NewPathError("PUT", part, res.StatusCode)
			}
			return nil
		},
		func(context.Context) (Entry, error) {
			if err := d.rc.dav.cl.Rename(part, target, !opts.Exclusive); err != nil {
				if gowebdav.IsErrCode(err, 412) {
					return Entry{}, errExists
				}
				return Entry{}, remoteError(err)
			}
			return Entry{Name: path.Base(target), Type: "file", Modified: time.Now().UTC()}, nil
		},
		func() { _ = d.rc.dav.cl.Remove(part) }), nil
}

func (d *davRemote) Mkdir(_ context.Context, p string) error {
	return remoteError(d.rc.dav.cl.Mkdir(d.full(p), 0o755))
}

func (d *davRemote) Rename(_ context.Context, from, to string, overwrite bool) error {
	err := d.rc.dav.cl.Rename(d.full(from), d.full(to), overwrite)
	if gowebdav.IsErrCode(err, 412) {
		return errExists
	}
	return remoteError(err)
}

func (d *davRemote) Remove(ctx context.Context, p string, recursive bool) error {
	e, err := d.Stat(ctx, p)
	if err != nil {
		return err
	}
	if e.Type == "directory" && !recursive {
		if list, err := d.List(ctx, p); err == nil && len(list) > 0 {
			return &hostinfo.Error{Status: 409, Message: "The folder is not empty"}
		}
	}
	return remoteError(d.rc.dav.cl.RemoveAll(d.full(p)))
}
