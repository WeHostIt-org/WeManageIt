// Package sampledata lets an administrator look around a complete
// WeManageIt over invented data without leaving their own installation
// (docs/SAMPLE-DATA.md).
//
// The sample data never mixes with the installation's: it lives in a
// database schema of its own (<schema>_sample), owned by a database role that
// may use nothing else (isolate.go), and is served by a second process of
// this same program running as the read-only, sealed demo (internal/demo).
// The process gets that role's address and never Core's, listens on a Unix
// socket in a directory only Core's user may open, and dials nothing but
// the database. Core passes a browser's API reads to it only while that
// browser holds the view's cookie, whose value is a secret made for each
// start and given only to platform administrators. Removing the sample data
// ends the process and drops the schema and the role; so do two hours
// without use and a restart of Core.
package sampledata

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

// Cookie holds the view's secret in the browser that opened it.
const Cookie = "wmi_sample"

const (
	startLimit = 10 * time.Minute
	idleLimit  = 2 * time.Hour
)

// States of the sample data.
const (
	Off      = "off"
	Starting = "starting"
	Ready    = "ready"
	Failed   = "failed"
)

// Module starts, serves and removes the sample data.
type Module struct {
	DB *pgxpool.Pool
	// Secure marks the cookie Secure.
	Secure bool
	// WebDir is the web app's directory, which the second process needs to
	// know its files.
	WebDir string
	// Unavailable says why this Core cannot offer sample data, "" when it can.
	Unavailable string
	// launch starts the second process; tests replace it.
	launch func(ctx context.Context, env []string) (wait func() error, err error)

	mu      sync.Mutex
	state   string
	problem string
	token   string
	proxy   http.Handler
	used    time.Time
	stop    context.CancelFunc
	done    chan struct{}
}

// New prepares the module. Clean removes what an earlier run of Core left
// behind.
func New(db *pgxpool.Pool, secure bool, webDir, unavailable string) *Module {
	return &Module{DB: db, Secure: secure, WebDir: webDir, Unavailable: unavailable, state: Off, launch: launch}
}

// Register adds the API. Every route is for administrators only.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sample-data", m.get)
	mux.HandleFunc("POST /api/sample-data", m.start)
	mux.HandleFunc("DELETE /api/sample-data", m.remove)
	mux.HandleFunc("POST /api/sample-data/enter", m.enter)
}

type status struct {
	State       string `json:"state"`
	Error       string `json:"error"`
	Unavailable string `json:"unavailable"`
}

func (m *Module) status() status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return status{State: m.state, Error: m.problem, Unavailable: m.Unavailable}
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if platform.RequirePlatformAdmin(w, r, "Only platform administrators can use sample data") {
		platform.JSON(w, 200, m.status())
	}
}

func (m *Module) start(w http.ResponseWriter, r *http.Request) {
	if !platform.RequirePlatformAdmin(w, r, "Only platform administrators can use sample data") {
		return
	}
	if m.Unavailable != "" {
		platform.Error(w, 409, m.Unavailable)
		return
	}
	m.mu.Lock()
	if m.state == Starting || m.state == Ready {
		m.mu.Unlock()
		platform.JSON(w, 202, m.status())
		return
	}
	if m.done != nil {
		select {
		case <-m.done:
		default:
			m.mu.Unlock()
			platform.Error(w, 409, "The sample data is still being removed. Try again in a moment.")
			return
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		m.mu.Unlock()
		platform.Error(w, 500, "Could not start the sample data")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.state, m.problem, m.token, m.stop, m.done, m.used, m.proxy = Starting, "", hex.EncodeToString(b), cancel, make(chan struct{}), time.Now(), nil
	done := m.done
	m.mu.Unlock()
	platform.Audit(m.DB, r, "sample-data.start", "sample data", "success")
	go m.run(ctx, done)
	platform.JSON(w, 202, m.status())
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequirePlatformAdmin(w, r, "Only platform administrators can use sample data") {
		return
	}
	m.Stop()
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-r.Context().Done():
			return
		case <-time.After(time.Minute):
			platform.Error(w, 504, "The sample data is still being removed. Look again in a moment.")
			return
		}
	}
	platform.Audit(m.DB, r, "sample-data.remove", "sample data", "success")
	platform.JSON(w, 200, m.status())
}

func (m *Module) enter(w http.ResponseWriter, r *http.Request) {
	if !platform.RequirePlatformAdmin(w, r, "Only platform administrators can use sample data") {
		return
	}
	m.mu.Lock()
	state, token := m.state, m.token
	m.mu.Unlock()
	if state != Ready {
		platform.Error(w, 409, "The sample data is not ready")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: Cookie, Value: token, Path: "/", HttpOnly: true, Secure: m.Secure, SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Stop ends the second process; run then drops the schema.
func (m *Module) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop != nil {
		m.stop()
	}
	if m.state == Failed {
		m.state, m.problem = Off, ""
	}
}

func (m *Module) set(state, problem string, proxy http.Handler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state, m.problem, m.proxy = state, problem, proxy
}

// Shut ends the sample data and waits a little for it to be gone.
func (m *Module) Shut(ctx context.Context) {
	m.Stop()
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
}

// run is one life of the sample data: make the schema, start the second
// process, serve until told to stop or unused, and drop the schema.
func (m *Module) run(ctx context.Context, done chan struct{}) {
	defer close(done)
	problem := m.serve(ctx)
	clean, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := m.Clean(clean); err != nil {
		slog.Error("The sample data's schema could not be removed", "error", err)
		if problem == "" {
			problem = "The sample data's schema could not be removed: " + err.Error()
		}
	}
	if problem != "" {
		m.set(Failed, problem, nil)
		return
	}
	m.set(Off, "", nil)
}

func (m *Module) serve(ctx context.Context) string {
	fail := func(what string, err error) string {
		if ctx.Err() != nil {
			return ""
		}
		slog.Error("Sample data: "+what, "error", err)
		return what
	}
	if err := m.Clean(ctx); err != nil {
		return fail("An earlier copy could not be removed", err)
	}
	address, err := m.Isolate(ctx)
	if errors.Is(err, ErrNoRoles) {
		return fail(err.Error(), err)
	}
	if err != nil {
		return fail("The database refused a place for it", err)
	}
	// Only Core's own user can open the directory, so no other user of the
	// host, and no page in a browser, can talk to the second process.
	dir, err := os.MkdirTemp("", "wmi-sample-")
	if err != nil {
		return fail("A directory for it could not be made", err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s")
	process, end := context.WithCancel(ctx)
	defer end()
	wait, err := m.launch(process, environment(address, "unix:"+socket, m.WebDir))
	if err != nil {
		return fail("It could not be started", err)
	}
	gone := make(chan error, 1)
	go func() { gone <- wait() }()
	transport := socketTransport(socket)
	defer transport.CloseIdleConnections()
	limit := time.NewTimer(startLimit)
	defer limit.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	ready := false
	client := &http.Client{Timeout: 3 * time.Second, Transport: transport}
	for {
		select {
		case <-ctx.Done():
			end()
			<-gone
			return ""
		case err := <-gone:
			return fail("It stopped by itself. Core's log says why", err)
		case <-limit.C:
			if !ready {
				end()
				<-gone
				return fail("It did not start within ten minutes", errors.New("timeout"))
			}
		case <-tick.C:
			if !ready {
				res, err := client.Get("http://sample-data/healthz")
				if err != nil {
					continue
				}
				_ = res.Body.Close()
				if res.StatusCode == 200 {
					ready = true
					m.set(Ready, "", newProxy(transport))
				}
				continue
			}
			m.mu.Lock()
			idle := time.Since(m.used) > idleLimit
			m.mu.Unlock()
			if idle {
				slog.Info("The sample data was not used for two hours and is removed")
				end()
				<-gone
				return ""
			}
		}
	}
}

// socketTransport reaches the second process, whatever a request's address says.
func socketTransport(socket string) *http.Transport {
	d := netguard.Guard(&net.Dialer{Timeout: 3 * time.Second})
	return &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute, ResponseHeaderTimeout: time.Minute,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return d.DialContext(ctx, "unix", socket) }}
}

func newProxy(transport http.RoundTripper) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: "http", Host: "sample-data"})
			// Nothing that identifies the person or their session leaves Core.
			for _, h := range []string{"Cookie", "Authorization", "X-Api-Key", "X-Forwarded-For", "X-Real-Ip", "Forwarded"} {
				r.Out.Header.Del(h)
			}
		},
		Transport:      transport,
		ModifyResponse: func(res *http.Response) error { res.Header.Del("Set-Cookie"); return nil },
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			platform.Error(w, 502, "The sample data does not answer. Leave it and open it again.")
		},
	}
}

// Wrap passes the API requests of browsers that opened the sample data to
// it. Everything else, and every request without the right cookie, goes to
// next untouched. The web app's own files are the same in both.
func (m *Module) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sample-data/leave" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			http.SetCookie(w, &http.Cookie{Name: Cookie, Path: "/", HttpOnly: true, Secure: m.Secure, SameSite: http.SameSiteStrictMode, MaxAge: -1})
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(Cookie)
		if err != nil || !(strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/status/")) {
			next.ServeHTTP(w, r)
			return
		}
		m.mu.Lock()
		proxy := m.proxy
		mine := m.state == Ready && m.token != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(m.token)) == 1
		if mine {
			m.used = time.Now()
		}
		m.mu.Unlock()
		if !mine || proxy == nil {
			// An ended view: forget it and answer as the real Core.
			http.SetCookie(w, &http.Cookie{Name: Cookie, Path: "/", HttpOnly: true, Secure: m.Secure, SameSite: http.SameSiteStrictMode, MaxAge: -1})
			next.ServeHTTP(w, r)
			return
		}
		// Changes are refused here too, so a request meant for the real Core
		// can never be mistaken for one.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			platform.JSON(w, http.StatusForbidden, map[string]any{"error": "This is sample data, so nothing can be changed here. Choose Leave Sample Data to work on your own servers.", "demo": true})
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

// environment is everything the second process is told. Nothing of Core's
// own environment is passed on but what a program needs to run at all, and
// whether to offer the guided tour.
func environment(database, listen, webDir string) []string {
	env := []string{"WMI_DEMO=on", "WMI_DEMO_SANDBOX=on", "WMI_DEMO_RESET_HOURS=0", "WMI_DEMO_RATE=6000", "DATABASE_URL=" + database, "LISTEN_ADDR=" + listen, "WEB_DIR=" + webDir}
	for _, k := range []string{"WMI_GUIDED_TOUR", "TMPDIR", "TMP", "TEMP", "SYSTEMROOT", "SystemRoot", "TZ", "ZONEINFO"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func launch(ctx context.Context, env []string) (func() error, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self)
	cmd.Env = env
	cmd.WaitDelay = 10 * time.Second
	// The process ends when Core does, however Core ends: it reads this pipe,
	// which nothing is ever written to, until it closes.
	if _, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	if err = cmd.Start(); err != nil {
		_ = w.Close()
		return nil, err
	}
	go func() {
		s := bufio.NewScanner(r)
		for s.Scan() {
			slog.Debug("sample data: " + s.Text())
		}
		_, _ = io.Copy(io.Discard, r)
	}()
	return func() error { defer w.Close(); return cmd.Wait() }, nil
}
