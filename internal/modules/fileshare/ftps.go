package fileshare

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ftpserver "github.com/fclairamb/ftpserverlib"
	"github.com/spf13/afero"

	"wemanageit/internal/hostinfo"
)

// The FTPS server (design §6.1–6.3, §16.3): github.com/fclairamb/ftpserverlib
// with a driver over file sessions, like SFTP. Explicit TLS (AUTH TLS) on
// the listen address and, when set, implicit TLS on its own address. TLS
// is required on the control and data connections for everyone, except
// that with Allow Plain FTP anonymous read-only access also works without
// it (as protocol ftp). Passive mode only (active mode would let a client
// make Core connect anywhere); the data connection must come from the
// control connection's address. FTPS listens on the active Core only.

const (
	defaultFTPSListen = ":2121"
	ftpsPassiveStart  = 50000
	ftpsPassiveEnd    = 50099
)

// ftpServers are the FTPS servers this Core runs, for one set of settings.
type ftpServers struct {
	key     string
	servers []*ftpserver.FtpServer
}

func (fs *ftpServers) stop() {
	for _, s := range fs.servers {
		_ = s.Stop()
	}
	fs.servers, fs.key = nil, ""
}

// applyFTPS starts, restarts or stops the FTPS servers for their settings.
func (m *Module) applyFTPS(ctx context.Context, l *listener, run *ftpServers) {
	p, err := m.loadProtocol(ctx, "ftps")
	if err != nil {
		return
	}
	o := p.Options
	standby := m.Standby != nil && m.Standby()
	want := ""
	if p.Enabled && !standby {
		want = fmt.Sprintf("%s|%s|%d-%d|%s|%v|%d", p.Listen, o.ImplicitListen, o.PassiveStart, o.PassiveEnd, o.PassiveHost, o.AllowPlain, o.IdleMinutes)
	}
	l.mu.Lock()
	l.opts = o
	l.mu.Unlock()
	if want == run.key {
		return
	}
	if run.key != "" {
		run.stop()
		l.mu.Lock()
		l.ln, l.addr = nil, ""
		l.mu.Unlock()
		slog.InfoContext(ctx, "File Sharing FTPS: stopped")
	}
	if want == "" {
		l.mu.Lock()
		if !p.Enabled || standby {
			l.err = ""
		}
		l.mu.Unlock()
		return
	}
	if m.TLS == nil {
		l.mu.Lock()
		l.err = "Core has no TLS certificate for FTPS"
		l.mu.Unlock()
		return
	}
	var first net.Listener
	start := func(addr string, implicit bool) error {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("Cannot listen on %s: %w", addr, err)
		}
		if first == nil {
			first = ln
		}
		d := &ftpDriver{m: m, ctx: ctx, l: l, opts: o, implicit: implicit, ln: &cappedListener{Listener: ln, l: l}}
		s := ftpserver.NewFtpServer(d)
		if err := s.Listen(); err != nil {
			_ = ln.Close()
			return err
		}
		go func() { _ = s.Serve() }()
		run.servers = append(run.servers, s)
		return nil
	}
	err = start(p.Listen, false)
	if err == nil && o.ImplicitListen != "" {
		err = start(o.ImplicitListen, true)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err != nil {
		run.stop()
		l.err = err.Error()
		slog.ErrorContext(ctx, "File Sharing FTPS: could not start", "error", err)
		return
	}
	run.key, l.addr, l.err = want, p.Listen, ""
	l.ln = first
	slog.InfoContext(ctx, "File Sharing FTPS: listening", "addr", p.Listen)
}

// cappedListener applies the connection caps to accepted connections.
type cappedListener struct {
	net.Listener
	l *listener
}

func (c *cappedListener) Accept() (net.Conn, error) {
	for {
		conn, err := c.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ap, _ := netip.ParseAddrPort(conn.RemoteAddr().String())
		a := ap.Addr().Unmap()
		if !c.l.admit(a) {
			_ = conn.Close()
			continue
		}
		return &releasedConn{Conn: conn, release: func() { c.l.release(a) }}, nil
	}
}

type releasedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *releasedConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

// ftpDriver is ftpserverlib's main driver for one listener.
type ftpDriver struct {
	m        *Module
	ctx      context.Context
	l        *listener
	opts     ProtocolOptions
	implicit bool
	ln       net.Listener
}

func (d *ftpDriver) GetSettings() (*ftpserver.Settings, error) {
	tlsMode := ftpserver.MandatoryEncryption
	switch {
	case d.implicit:
		tlsMode = ftpserver.ImplicitEncryption
	case d.opts.AllowPlain:
		// Plain connections only for anonymous: PreAuthUser refuses others.
		tlsMode = ftpserver.ClearOrEncrypted
	}
	ln := d.ln
	if d.implicit {
		tc, err := d.GetTLSConfig()
		if err != nil {
			return nil, err
		}
		ln = tls.NewListener(ln, tc)
	}
	s := &ftpserver.Settings{
		Listener:                 ln,
		Banner:                   "WeManageIt File Sharing",
		PassiveTransferPortRange: ftpserver.PortRange{Start: d.opts.PassiveStart, End: d.opts.PassiveEnd},
		IdleTimeout:              d.opts.IdleMinutes * 60,
		ConnectionTimeout:        30,
		TLSRequired:              tlsMode,
		DisableActiveMode:        true,
		DisableSite:              true,
		DisableMFMT:              true,
		DisableSTAT:              true,
		DisableSYST:              true,
		DisableASCIIConversion:   true,
		ActiveConnectionsCheck:   ftpserver.IPMatchRequired,
		PasvConnectionsCheck:     ftpserver.IPMatchRequired,
		DefaultTransferType:      ftpserver.TransferTypeBinary,
	}
	host := d.opts.PassiveHost
	s.PublicIPResolver = func(cc ftpserver.ClientContext) (string, error) {
		if host != "" {
			return host, nil
		}
		ap, err := netip.ParseAddrPort(cc.LocalAddr().String())
		if err != nil || !ap.Addr().Unmap().Is4() {
			return "", errors.New("set the passive address for IPv6 clients")
		}
		return ap.Addr().Unmap().String(), nil
	}
	return s, nil
}

func (d *ftpDriver) GetTLSConfig() (*tls.Config, error) {
	if d.m.TLS == nil {
		return nil, errors.New("no certificate")
	}
	c := d.m.TLS()
	if c == nil {
		return nil, errors.New("no certificate")
	}
	c = c.Clone()
	c.NextProtos, c.GetConfigForClient = []string{"ftp"}, nil
	c.MinVersion = tls.VersionTLS12
	return c, nil
}

func (d *ftpDriver) ClientConnected(ftpserver.ClientContext) (string, error) {
	return "WeManageIt File Sharing", nil
}

func (d *ftpDriver) ClientDisconnected(cc ftpserver.ClientContext) {
	if c, ok := cc.Extra().(*ftpClient); ok && c != nil {
		c.end()
	}
}

func isAnonymousFTP(user string) bool {
	return strings.EqualFold(user, anonymousName) || strings.EqualFold(user, "ftp")
}

// PreAuthUser refuses a named account on a plain connection before it
// sends a password, and requires TLS for data on TLS connections.
func (d *ftpDriver) PreAuthUser(cc ftpserver.ClientContext, user string) error {
	if cc.HasTLSForControl() {
		return cc.SetTLSRequirement(ftpserver.MandatoryEncryption)
	}
	if !isAnonymousFTP(user) {
		return errors.New("use FTPS (AUTH TLS): plain FTP is for anonymous access only")
	}
	return nil
}

func ftpAddr(cc ftpserver.ClientContext) netip.Addr {
	ap, _ := netip.ParseAddrPort(cc.RemoteAddr().String())
	return ap.Addr().Unmap()
}

func (d *ftpDriver) AuthUser(cc ftpserver.ClientContext, user, pass string) (ftpserver.ClientDriver, error) {
	m, ctx, addr := d.m, d.ctx, ftpAddr(cc)
	if m.SignIn == nil {
		return nil, errors.New("sign-in is unavailable")
	}
	var s *Session
	var err error
	if isAnonymousFTP(user) {
		protocol := "ftp"
		if cc.HasTLSForControl() {
			protocol = "ftps"
		}
		var any bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM file_shares WHERE state='active' AND anonymous->'protocols' ? $1)`, protocol).Scan(&any)
		if !any {
			time.Sleep(200 * time.Millisecond)
			return nil, errors.New("anonymous access is off")
		}
		s, err = m.NewAnonymousSession(ctx, Caller{Protocol: protocol, Addr: addr})
	} else {
		if !cc.HasTLSForControl() {
			return nil, errors.New("use FTPS")
		}
		var secret string
		a, aerr := m.SignIn.ProtocolPassword(ctx, user, pass, addr.String(), "ftps", func(ctx context.Context, userID, password string) bool {
			id, ok := m.fileAccessPassword(ctx, userID, password, "ftps", addr)
			secret = id
			return ok
		})
		if aerr != nil {
			return nil, errors.New("sign-in failed")
		}
		if a.Method != "file-access-password" {
			secret = ""
		}
		s, err = m.NewSession(ctx, Caller{UserID: a.UserID, Username: a.Username, Protocol: "ftps", Addr: addr}, a.Method, secret)
	}
	if err != nil {
		var h *hostinfo.Error
		if errors.As(err, &h) {
			return nil, errors.New(h.Message)
		}
		return nil, errors.New("the file session could not start")
	}
	sctx, cancel := context.WithCancel(ctx)
	c := &ftpClient{s: s, ctx: sctx, cancel: cancel, l: d.l}
	d.l.session(1)
	cc.SetExtra(c)
	go s.Watch(sctx)
	s.OnEnd(func(error) { _ = cc.Close() })
	return c, nil
}

// ftpClient is one signed-in FTP connection: an afero.Fs over its file
// session, with ftpserverlib's listing and transfer extensions.
type ftpClient struct {
	s      *Session
	ctx    context.Context
	cancel context.CancelFunc
	l      *listener
	ended  atomic.Bool
}

func (c *ftpClient) end() {
	if c.ended.CompareAndSwap(false, true) {
		c.cancel()
		c.s.End()
		c.l.session(-1)
	}
}

var (
	_ ftpserver.ClientDriverExtensionFileList     = (*ftpClient)(nil)
	_ ftpserver.ClientDriverExtentionFileTransfer = (*ftpClient)(nil)
	_ ftpserver.ClientDriverExtensionRemoveDir    = (*ftpClient)(nil)
	_ ftpserver.MainDriverExtensionUserVerifier   = (*ftpDriver)(nil)
	_ ftpserver.FileTransferError                 = (*ftpWriter)(nil)
	_ ftpserver.FileTransferError                 = (*ftpReader)(nil)
)

// ftpError keeps File Sharing's message, as an os error where one fits.
func ftpError(err error) error {
	if err == nil {
		return nil
	}
	var h *hostinfo.Error
	if errors.As(err, &h) {
		switch h.Status {
		case 404:
			return &fs.PathError{Op: "open", Path: "", Err: fmt.Errorf("%s: %w", h.Message, os.ErrNotExist)}
		case 403:
			return fmt.Errorf("%s: %w", h.Message, os.ErrPermission)
		}
		return errors.New(h.Message)
	}
	return errors.New("the operation failed")
}

func (c *ftpClient) resolve(p string) (*ShareFS, string, error) {
	fs, rest, err := c.s.Resolve(c.ctx, p)
	return fs, rest, ftpError(err)
}

// ftpInfo is an Entry as a FileInfo.
type ftpInfo struct{ e Entry }

func (i ftpInfo) Name() string { return i.e.Name }
func (i ftpInfo) Size() int64  { return i.e.Size }
func (i ftpInfo) Mode() os.FileMode {
	if i.e.Type == "directory" {
		return os.ModeDir | 0o755
	}
	return 0o644
}
func (i ftpInfo) ModTime() time.Time { return i.e.Modified }
func (i ftpInfo) IsDir() bool        { return i.e.Type == "directory" }
func (i ftpInfo) Sys() any           { return nil }

func (c *ftpClient) Name() string { return "WeManageIt" }

func (c *ftpClient) Stat(name string) (os.FileInfo, error) {
	fs, rest, err := c.resolve(name)
	if err != nil {
		return nil, err
	}
	if fs == nil {
		return ftpInfo{Entry{Name: "/", Type: "directory", Modified: time.Now().UTC()}}, nil
	}
	if rest == "/" {
		return ftpInfo{rootEntry(fs.Access)}, nil
	}
	e, err := fs.Stat(c.ctx, rest)
	if err != nil {
		return nil, ftpError(err)
	}
	return ftpInfo{e}, nil
}

func (c *ftpClient) ReadDir(name string) ([]os.FileInfo, error) {
	fs, rest, err := c.resolve(name)
	if err != nil {
		return nil, err
	}
	var list []Entry
	if fs == nil {
		shares, err := c.s.Shares(c.ctx)
		if err != nil {
			return nil, ftpError(err)
		}
		for _, a := range shares {
			list = append(list, rootEntry(a))
		}
	} else if list, err = fs.List(c.ctx, rest); err != nil {
		return nil, ftpError(err)
	}
	out := make([]os.FileInfo, 0, len(list))
	for _, e := range list {
		if e.Type == "file" || e.Type == "directory" {
			out = append(out, ftpInfo{e})
		}
	}
	return out, nil
}

func (c *ftpClient) Mkdir(name string, _ os.FileMode) error {
	fs, rest, err := c.resolve(name)
	if err != nil {
		return err
	}
	if fs == nil || rest == "/" {
		return ftpError(errRootReadOnly)
	}
	return ftpError(fs.Mkdir(c.ctx, rest))
}

func (c *ftpClient) MkdirAll(name string, perm os.FileMode) error {
	if _, err := c.Stat(name); err == nil {
		return nil
	}
	return c.Mkdir(name, perm)
}

func (c *ftpClient) Remove(name string) error {
	fs, rest, err := c.resolve(name)
	if err != nil {
		return err
	}
	if fs == nil || rest == "/" {
		return ftpError(errRootReadOnly)
	}
	return ftpError(fs.Remove(c.ctx, rest, false))
}

func (c *ftpClient) RemoveDir(name string) error { return c.Remove(name) }

func (c *ftpClient) RemoveAll(string) error {
	return errors.New("removing a folder with its contents is not supported; remove the files first")
}

func (c *ftpClient) Rename(from, to string) error {
	src, a, err := c.resolve(from)
	if err != nil {
		return err
	}
	dst, b, err := c.resolve(to)
	if err != nil {
		return err
	}
	if src == nil || dst == nil || a == "/" || b == "/" {
		return ftpError(errRootReadOnly)
	}
	// By share, not by pointer: each resolve may hand back its own copy.
	if src.Access.Share.ID != dst.Access.Share.ID {
		return errors.New("moving between shares is not supported; copy the file instead")
	}
	return ftpError(src.Rename(c.ctx, a, b, true))
}

func (c *ftpClient) Chmod(string, os.FileMode) error            { return nil }
func (c *ftpClient) Chown(string, int, int) error               { return nil }
func (c *ftpClient) Chtimes(string, time.Time, time.Time) error { return nil }
func (c *ftpClient) Create(string) (afero.File, error)          { return nil, errFTPDirect }
func (c *ftpClient) Open(string) (afero.File, error)            { return nil, errFTPDirect }
func (c *ftpClient) OpenFile(string, int, os.FileMode) (afero.File, error) {
	return nil, errFTPDirect
}

var errFTPDirect = errors.New("not supported")

// GetHandle opens a file to send (RETR, the server seeks for REST) or to
// receive (STOR). Uploads always start at the beginning: APPE and REST
// before STOR are refused.
func (c *ftpClient) GetHandle(name string, flags int, offset int64) (ftpserver.FileTransfer, error) {
	fs, rest, err := c.resolve(name)
	if err != nil {
		return nil, err
	}
	if fs == nil || rest == "/" {
		return nil, ftpError(errRootReadOnly)
	}
	if flags&(os.O_WRONLY|os.O_RDWR) == 0 {
		f, _, clean, err := fs.Open(c.ctx, rest)
		if err != nil {
			return nil, ftpError(err)
		}
		return &ftpReader{c: c, fs: fs, f: f, path: clean}, nil
	}
	if offset > 0 || flags&os.O_APPEND != 0 {
		return nil, errors.New("resuming or appending to an upload is not supported; send the whole file")
	}
	u, err := fs.Create(c.ctx, rest, -1, CreateOptions{})
	if err != nil {
		return nil, ftpError(err)
	}
	return &ftpWriter{c: c, u: u}, nil
}

// ftpReader records the download when the transfer ends.
type ftpReader struct {
	c      *ftpClient
	fs     *ShareFS
	f      File
	path   string
	n      int64
	failed error
	once   sync.Once
}

func (r *ftpReader) Read(b []byte) (int, error) {
	n, err := r.f.Read(b)
	r.n += int64(n)
	return n, err
}
func (r *ftpReader) Write([]byte) (int, error)                 { return 0, errors.New("read only") }
func (r *ftpReader) Seek(off int64, whence int) (int64, error) { return r.f.Seek(off, whence) }
func (r *ftpReader) TransferError(err error)                   { r.failed = err }
func (r *ftpReader) Close() error {
	r.once.Do(func() {
		_ = r.f.Close()
		result := "success"
		if r.failed != nil {
			result = "partial: " + r.failed.Error()
		}
		r.fs.Record(r.c.ctx, "download", r.path, r.n, result)
	})
	return nil
}

// ftpWriter writes an upload in order and commits it when the transfer
// ends; an interrupted one is dropped. FTP sends no length, so a client
// that drops the data connection without ABOR looks complete.
type ftpWriter struct {
	c      *ftpClient
	u      *ShareUpload
	off    int64
	failed error
	once   sync.Once
}

func (w *ftpWriter) Write(b []byte) (int, error) {
	n, err := w.u.WriteAt(b, w.off)
	w.off += int64(n)
	return n, ftpError(err)
}
func (w *ftpWriter) Read([]byte) (int, error) { return 0, io.EOF }
func (w *ftpWriter) Seek(off int64, whence int) (int64, error) {
	if off == 0 && whence == io.SeekStart && w.off == 0 {
		return 0, nil
	}
	return 0, errors.New("uploads cannot seek")
}
func (w *ftpWriter) TransferError(err error) { w.failed = err }
func (w *ftpWriter) Close() error {
	var err error
	w.once.Do(func() {
		if w.failed != nil {
			w.u.Abort(context.WithoutCancel(w.c.ctx), w.failed.Error())
			err = w.failed
			return
		}
		_, err = w.u.Commit(w.c.ctx)
		err = ftpError(err)
	})
	return err
}

// checkFTPSOptions checks FTPS's own settings.
func checkFTPSOptions(in *FileProtocolInput) error {
	o := &in.Options
	o.ftpsDefaults()
	o.ImplicitListen, o.PassiveHost = strings.TrimSpace(o.ImplicitListen), strings.TrimSpace(o.PassiveHost)
	switch {
	case o.PassiveStart < 1024 || o.PassiveEnd > 65535 || o.PassiveEnd < o.PassiveStart:
		return errors.New("Passive ports: a range from 1024 to 65535")
	case o.PassiveEnd-o.PassiveStart >= 1000:
		return errors.New("Passive ports: at most 1000 ports")
	}
	if o.ImplicitListen != "" {
		if err := validListen(o.ImplicitListen); err != nil {
			return errors.New("Implicit TLS: " + err.Error())
		}
		if o.ImplicitListen == in.Listen {
			return errors.New("Implicit TLS needs its own port")
		}
	}
	for _, addr := range []string{in.Listen, o.ImplicitListen} {
		if p := listenPort(addr, 0); p >= o.PassiveStart && p <= o.PassiveEnd {
			return errors.New("The passive ports must not include the listen ports")
		}
	}
	if o.PassiveHost != "" {
		if a, err := netip.ParseAddr(o.PassiveHost); err != nil || !a.Is4() {
			return errors.New("Passive address: an IPv4 address")
		}
	}
	return nil
}
