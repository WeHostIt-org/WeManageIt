package fileshare

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/webdav"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// WebDAV (design §6, phase F5): golang.org/x/net/webdav at /dav/ on Core's
// own HTTPS address, over the same file sessions as SFTP: /dav/ lists the
// shares, /dav/slug/… is inside one. Basic authentication with the same
// passwords as SFTP; "anonymous" opens the shares that allow anonymous
// WebDAV, read-only. Cookies are ignored: a browser's web session never
// reaches /dav/.

const (
	davPrefix   = "/dav"
	davSessions = 5 * time.Minute
	davBodyMax  = 1 << 20
	davLockMax  = 600 // seconds
)

// davCache keeps signed-in sessions for a few minutes, keyed by an HMAC of
// the username, password and address, so a client's many requests do not
// each cost a password check.
type davCache struct {
	mu    sync.Mutex
	key   []byte
	items map[string]*davItem
	locks webdav.LockSystem
}

type davItem struct {
	s       *Session
	expires time.Time
}

func (m *Module) dav() *davCache {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.davCache == nil {
		key := make([]byte, 32)
		if m.Vault != nil {
			// Only names entries in this process's memory; it need not follow
			// the master key.
			key = m.Vault.Derive("fileshare.dav-cache")
		}
		m.davCache = &davCache{key: key, items: map[string]*davItem{}, locks: webdav.NewMemLS()}
	}
	return m.davCache
}

func (c *davCache) id(user, pass, ip string) string {
	h := hmac.New(sha256.New, c.key)
	_, _ = io.WriteString(h, user+"\x00"+pass+"\x00"+ip)
	return hex.EncodeToString(h.Sum(nil))
}

func (c *davCache) get(id string) *Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, it := range c.items {
		if now.After(it.expires) {
			it.s.End()
			delete(c.items, k)
		}
	}
	if it := c.items[id]; it != nil {
		return it.s
	}
	return nil
}

func (c *davCache) put(id string, s *Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.items[id]; old != nil {
		old.s.End()
	}
	c.items[id] = &davItem{s: s, expires: time.Now().Add(davSessions)}
}

func (c *davCache) drop(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if it := c.items[id]; it != nil {
		it.s.End()
		delete(c.items, id)
	}
}

func (m *Module) davOn(ctx context.Context) bool {
	m.mu.Lock()
	st := m.davState
	m.mu.Unlock()
	if time.Since(st.checked) < 5*time.Second && st.gen == m.settings.Load() {
		return st.on
	}
	p, err := m.loadProtocol(ctx, "webdav")
	on := err == nil && p.Enabled
	m.mu.Lock()
	m.davState = davStateGen{on: on, checked: time.Now(), gen: m.settings.Load()}
	m.mu.Unlock()
	return on
}

// davStateGen caches whether WebDAV is on, for a few seconds.
type davStateGen struct {
	on      bool
	checked time.Time
	gen     int64
}

// RegisterDAV adds /dav/ to mux. It sits outside the web session: it
// signs callers in itself.
func (m *Module) RegisterDAV(mux *http.ServeMux) {
	mux.HandleFunc(davPrefix+"/", m.serveDAV)
	mux.HandleFunc(davPrefix, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, davPrefix+"/", http.StatusMovedPermanently)
	})
}

func (m *Module) serveDAV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	ctx := r.Context()
	if !m.davOn(ctx) {
		http.Error(w, "WebDAV is turned off", http.StatusNotFound)
		return
	}
	if r.TLS == nil && !m.Secure {
		http.Error(w, "WebDAV needs HTTPS", http.StatusForbidden)
		return
	}
	// Never a browser's cookies.
	r.Header.Del("Cookie")
	user, pass, ok := r.BasicAuth()
	if !ok || user == "" {
		davChallenge(w)
		return
	}
	ip := platform.ClientIP(r)
	addr, _ := netip.ParseAddr(ip)
	cache := m.dav()
	id := cache.id(user, pass, ip)
	s := cache.get(id)
	if s != nil && s.refresh(ctx, false) != nil {
		cache.drop(id)
		s = nil
	}
	if s == nil {
		var err error
		s, err = m.davSignIn(ctx, user, pass, ip, addr)
		if err != nil {
			var h *hostinfo.Error
			if errors.As(err, &h) && h.Status == 503 {
				http.Error(w, h.Message, http.StatusServiceUnavailable)
				return
			}
			davChallenge(w)
			return
		}
		cache.put(id, s)
	}
	depth := strings.ToLower(strings.TrimSpace(r.Header.Get("Depth")))
	switch r.Method {
	case "PROPFIND":
		// A whole tree in one answer is refused (RFC 4918 §9.1 allows it);
		// no Depth means 1 here, not infinity.
		if depth == "infinity" {
			http.Error(w, "Depth: infinity is not supported", http.StatusForbidden)
			return
		}
		if depth == "" {
			r.Header.Set("Depth", "1")
		}
		r.Body = http.MaxBytesReader(w, r.Body, davBodyMax)
	case "PROPPATCH", "LOCK":
		r.Body = http.MaxBytesReader(w, r.Body, davBodyMax)
	case "COPY":
		// Copying a folder would copy a whole tree file by file.
		if depth != "0" {
			if fi, err := (&davFS{s: s}).Stat(ctx, strings.TrimPrefix(r.URL.Path, davPrefix)); err == nil && fi.IsDir() {
				http.Error(w, "Copying folders is not supported; copy files", http.StatusForbidden)
				return
			}
		}
	}
	if r.Method == "LOCK" {
		capLockTimeout(r)
	}
	rc := http.NewResponseController(w)
	if r.Method == http.MethodPut {
		r.Body = io.NopCloser(&deadlineReader{r: r.Body, rc: rc})
		ctx = context.WithValue(ctx, davLength{}, r.ContentLength)
	}
	h := &webdav.Handler{
		Prefix:     davPrefix,
		FileSystem: &davFS{s: s},
		LockSystem: cache.locks,
		Logger: func(r *http.Request, err error) {
			if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrPermission) {
				slog.ErrorContext(r.Context(), "File Sharing WebDAV request failed", "method", r.Method, "path", r.URL.Path, "request_id", platform.RequestID(r.Context()), "error", err)
			}
		},
	}
	h.ServeHTTP(&davWriter{ResponseWriter: w, d: extending(w)}, r.WithContext(ctx))
}

type davLength struct{}

// davWriter extends deadlines while a long download is written.
type davWriter struct {
	http.ResponseWriter
	d io.Writer
}

func (w *davWriter) Write(p []byte) (int, error) { return w.d.Write(p) }

func davChallenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="WeManageIt File Share", charset="UTF-8"`)
	http.Error(w, "Sign in with your username and file access password", http.StatusUnauthorized)
}

// capLockTimeout keeps locks short: at most ten minutes.
func capLockTimeout(r *http.Request) {
	t := r.Header.Get("Timeout")
	if t == "" || strings.Contains(strings.ToLower(t), "infinite") {
		r.Header.Set("Timeout", "Second-600")
		return
	}
	var n int
	for _, part := range strings.Split(t, ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "Second-"); ok {
			for _, c := range v {
				if c < '0' || c > '9' {
					n = davLockMax
					break
				}
				n = n*10 + int(c-'0')
				if n > davLockMax {
					n = davLockMax
					break
				}
			}
			break
		}
	}
	if n <= 0 || n > davLockMax {
		n = davLockMax
	}
	r.Header.Set("Timeout", "Second-"+strconv.Itoa(n))
}

// davSignIn checks a WebDAV client's Basic credentials.
func (m *Module) davSignIn(ctx context.Context, user, pass, ip string, addr netip.Addr) (*Session, error) {
	if strings.EqualFold(user, anonymousName) {
		var any bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM file_shares WHERE state='active' AND anonymous->'protocols' ? 'webdav')`).Scan(&any)
		if !any {
			return nil, errors.New("anonymous access is off")
		}
		return m.NewAnonymousSession(ctx, Caller{Protocol: "webdav", Addr: addr})
	}
	if m.SignIn == nil {
		return nil, errors.New("sign-in is unavailable")
	}
	var secret string
	a, err := m.SignIn.ProtocolPassword(ctx, user, pass, ip, "webdav", func(ctx context.Context, userID, password string) bool {
		id, ok := m.fileAccessPassword(ctx, userID, password, "webdav", addr)
		secret = id
		return ok
	})
	if err != nil {
		return nil, err
	}
	if a.Method != "file-access-password" {
		secret = ""
	}
	return m.NewSession(ctx, Caller{UserID: a.UserID, Username: a.Username, Protocol: "webdav", Addr: addr}, a.Method, secret)
}

// davFS is a file session as webdav.FileSystem.
type davFS struct {
	s *Session
}

// davErr maps File Sharing errors to the os errors webdav turns into
// status codes (404, 403, 405), keeping the message for the log.
func davErr(op, name string, err error) error {
	if err == nil {
		return nil
	}
	var h *hostinfo.Error
	status := 0
	if errors.As(err, &h) {
		status = h.Status
	} else {
		var he *httpError
		if errors.As(err, &he) {
			status = he.status
		}
	}
	switch status {
	case 404:
		return &os.PathError{Op: op, Path: name, Err: os.ErrNotExist}
	case 403:
		return &os.PathError{Op: op, Path: name, Err: os.ErrPermission}
	case 409:
		return &os.PathError{Op: op, Path: name, Err: os.ErrExist}
	}
	return &os.PathError{Op: op, Path: name, Err: err}
}

func (d *davFS) resolve(ctx context.Context, op, name string) (*ShareFS, string, error) {
	fs, rest, err := d.s.Resolve(ctx, name)
	return fs, rest, davErr(op, name, err)
}

func (d *davFS) Mkdir(ctx context.Context, name string, _ os.FileMode) error {
	fs, rest, err := d.resolve(ctx, "mkdir", name)
	if err != nil {
		return err
	}
	if fs == nil || rest == "/" {
		return davErr("mkdir", name, errRootReadOnly)
	}
	return davErr("mkdir", name, fs.Mkdir(ctx, rest))
}

func (d *davFS) RemoveAll(ctx context.Context, name string) error {
	fs, rest, err := d.resolve(ctx, "remove", name)
	if err != nil {
		return err
	}
	if fs == nil || rest == "/" {
		return davErr("remove", name, errRootReadOnly)
	}
	return davErr("remove", name, fs.Remove(ctx, rest, true))
}

func (d *davFS) Rename(ctx context.Context, oldName, newName string) error {
	fs, from, err := d.resolve(ctx, "rename", oldName)
	if err != nil {
		return err
	}
	to, dst, err := d.resolve(ctx, "rename", newName)
	if err != nil {
		return err
	}
	if fs == nil || to == nil || from == "/" || dst == "/" {
		return davErr("rename", oldName, errRootReadOnly)
	}
	if fs.Access.Share.ID != to.Access.Share.ID {
		return davErr("rename", oldName, &hostinfo.Error{Status: 403, Message: "Moving between shares is not supported"})
	}
	// webdav removes an existing target first when Overwrite is T.
	return davErr("rename", oldName, fs.Rename(ctx, from, dst, false))
}

func (d *davFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	fs, rest, err := d.resolve(ctx, "stat", name)
	if err != nil {
		return nil, err
	}
	if fs == nil {
		return fileInfo{e: Entry{Name: "/", Type: "directory", Modified: time.Now().UTC()}, readOnly: true}, nil
	}
	if rest == "/" {
		return fileInfo{e: rootEntry(fs.Access), readOnly: !fs.Access.Caps.Create}, nil
	}
	e, err := fs.Stat(ctx, rest)
	if err != nil {
		return nil, davErr("stat", name, err)
	}
	e.Name = path.Base(rest)
	return fileInfo{e: e, readOnly: !fs.Access.Caps.Modify}, nil
}

func (d *davFS) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	fs, rest, err := d.resolve(ctx, "open", name)
	if err != nil {
		return nil, err
	}
	write := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
	if write {
		if fs == nil || rest == "/" {
			return nil, davErr("open", name, errRootReadOnly)
		}
		if flag&os.O_APPEND != 0 {
			return nil, davErr("open", name, &hostinfo.Error{Status: 403, Message: "Appending is not supported"})
		}
		size := int64(-1)
		if n, ok := ctx.Value(davLength{}).(int64); ok {
			size = n
		}
		up, err := fs.Create(ctx, rest, size, CreateOptions{Exclusive: flag&os.O_EXCL != 0})
		if err != nil {
			return nil, davErr("open", name, err)
		}
		return &davWrite{ctx: ctx, up: up, name: path.Base(rest), size: size}, nil
	}
	info, err := d.Stat(ctx, name)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return &davDir{d: d, ctx: ctx, name: name, info: info}, nil
	}
	f, _, clean, err := fs.Open(ctx, rest)
	if err != nil {
		return nil, davErr("open", name, err)
	}
	return &davRead{ctx: ctx, fs: fs, f: f, path: clean, info: info}, nil
}

// davDir is a folder: its listing.
type davDir struct {
	d    *davFS
	ctx  context.Context
	name string
	info os.FileInfo
	list []os.FileInfo
	read bool
}

func (f *davDir) Close() error { return nil }
func (f *davDir) Read([]byte) (int, error) {
	return 0, &os.PathError{Op: "read", Path: f.name, Err: errors.New("is a folder")}
}
func (f *davDir) Seek(int64, int) (int64, error) { return 0, nil }
func (f *davDir) Write([]byte) (int, error)      { return 0, os.ErrPermission }
func (f *davDir) Stat() (os.FileInfo, error)     { return f.info, nil }
func (f *davDir) Readdir(count int) ([]fs.FileInfo, error) {
	if !f.read {
		f.read = true
		sfs, rest, err := f.d.resolve(f.ctx, "readdir", f.name)
		if err != nil {
			return nil, err
		}
		if sfs == nil {
			shares, err := f.d.s.Shares(f.ctx)
			if err != nil {
				return nil, davErr("readdir", f.name, err)
			}
			for _, a := range shares {
				f.list = append(f.list, fileInfo{e: rootEntry(a), readOnly: true})
			}
		} else {
			entries, err := sfs.List(f.ctx, rest)
			if err != nil {
				return nil, davErr("readdir", f.name, err)
			}
			ro := !sfs.Access.Caps.Modify
			for _, e := range entries {
				f.list = append(f.list, fileInfo{e: e, readOnly: ro})
			}
		}
	}
	if count <= 0 {
		out := f.list
		f.list = nil
		return out, nil
	}
	if len(f.list) == 0 {
		return nil, io.EOF
	}
	n := min(count, len(f.list))
	out := f.list[:n]
	f.list = f.list[n:]
	return out, nil
}

// davRead is a file being read; the download is recorded when it closes.
type davRead struct {
	ctx   context.Context
	fs    *ShareFS
	f     File
	path  string
	info  os.FileInfo
	bytes atomic.Int64
	once  sync.Once
}

func (f *davRead) Read(p []byte) (int, error) {
	n, err := f.f.Read(p)
	f.bytes.Add(int64(n))
	return n, err
}
func (f *davRead) Seek(off int64, whence int) (int64, error) { return f.f.Seek(off, whence) }
func (f *davRead) Write([]byte) (int, error)                 { return 0, os.ErrPermission }
func (f *davRead) Readdir(int) ([]fs.FileInfo, error)        { return nil, os.ErrInvalid }
func (f *davRead) Stat() (os.FileInfo, error)                { return f.info, nil }
func (f *davRead) Close() error {
	f.once.Do(func() {
		_ = f.f.Close()
		// webdav opens files for ETags and properties too: only reads
		// that moved bytes are downloads.
		if n := f.bytes.Load(); n > 0 {
			result := "success"
			if f.ctx.Err() != nil {
				result = "partial: the connection ended"
			}
			f.fs.Record(context.WithoutCancel(f.ctx), "download", f.path, n, result)
		}
	})
	return nil
}

// davWrite is a PUT: written in order, put in place on Close when all the
// bytes the client announced arrived.
type davWrite struct {
	ctx  context.Context
	up   *ShareUpload
	name string
	size int64
	off  int64
	once sync.Once
	err  error
}

func (f *davWrite) Write(p []byte) (int, error) {
	n, err := f.up.WriteAt(p, f.off)
	f.off += int64(n)
	if err != nil {
		return n, davErr("write", f.name, err)
	}
	return n, nil
}
func (f *davWrite) Read([]byte) (int, error)           { return 0, os.ErrPermission }
func (f *davWrite) Seek(int64, int) (int64, error)     { return f.off, nil }
func (f *davWrite) Readdir(int) ([]fs.FileInfo, error) { return nil, os.ErrInvalid }
func (f *davWrite) Stat() (os.FileInfo, error) {
	return fileInfo{e: Entry{Name: f.name, Type: "file", Size: f.off, Modified: time.Now().UTC()}}, nil
}
func (f *davWrite) Close() error {
	f.once.Do(func() {
		ctx := context.WithoutCancel(f.ctx)
		switch {
		case f.ctx.Err() != nil:
			f.up.Abort(ctx, "the connection ended")
			f.err = errors.New("the upload was interrupted")
		case f.size >= 0 && f.off != f.size:
			f.up.Abort(ctx, "the upload was shorter than announced")
			f.err = errors.New("the upload was incomplete")
		default:
			_, err := f.up.Commit(ctx)
			f.err = davErr("close", f.name, err)
		}
	})
	return f.err
}
