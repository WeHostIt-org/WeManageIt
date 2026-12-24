//go:build !probe_lean

package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeCDP is a DevTools browser endpoint that answers the calls a
// real-browser check makes and emits the page events.
type fakeCDP struct {
	status   int
	html     string
	navError string
	noLoad   bool
	shots    map[int][]byte // by JPEG quality
	// hang stops answering after Page.navigate until unblock is closed.
	hang    bool
	unblock chan struct{}

	mu       sync.Mutex
	methods  []string
	versionQ string
}

func (f *fakeCDP) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.methods)
}

func (f *fakeCDP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/json/version" {
		f.mu.Lock()
		f.versionQ = r.URL.RawQuery
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"webSocketDebuggerUrl": "ws://" + r.Host + "/devtools/browser/abc"})
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx := r.Context()
	f.serve(func() ([]byte, error) {
		_, b, err := c.Read(ctx)
		return b, err
	}, func(b []byte) {
		c.Write(ctx, websocket.MessageText, b)
	})
}

// serve answers the messages read until read fails.
func (f *fakeCDP) serve(read func() ([]byte, error), write func([]byte)) {
	send := func(v any) {
		b, _ := json.Marshal(v)
		write(b)
	}
	for {
		b, err := read()
		if err != nil {
			return
		}
		var m struct {
			ID        int64          `json:"id"`
			SessionID string         `json:"sessionId"`
			Method    string         `json:"method"`
			Params    map[string]any `json:"params"`
		}
		json.Unmarshal(b, &m)
		f.mu.Lock()
		f.methods = append(f.methods, m.Method)
		f.mu.Unlock()
		reply := func(result any) {
			send(map[string]any{"id": m.ID, "sessionId": m.SessionID, "result": result})
		}
		event := func(method string, params any) {
			send(map[string]any{"sessionId": "S1", "method": method, "params": params})
		}
		switch m.Method {
		case "Target.createTarget":
			reply(map[string]any{"targetId": "T1"})
		case "Target.attachToTarget":
			if m.Params["flatten"] != true {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "not flattened"}})
				continue
			}
			reply(map[string]any{"sessionId": "S1"})
		case "Page.navigate":
			if f.hang {
				<-f.unblock
				return
			}
			if m.SessionID != "S1" {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "no session"}})
				continue
			}
			if f.navError != "" {
				reply(map[string]any{"frameId": "T1", "errorText": f.navError})
				continue
			}
			// A subresource and a child frame's document must not count.
			event("Network.responseReceived", map[string]any{"type": "Script", "frameId": "T1", "response": map[string]any{"status": 404}})
			event("Network.responseReceived", map[string]any{"type": "Document", "frameId": "F2", "response": map[string]any{"status": 500}})
			reply(map[string]any{"frameId": "T1", "loaderId": "L1"})
			event("Network.responseReceived", map[string]any{"type": "Document", "frameId": "T1", "response": map[string]any{
				"status": f.status, "statusText": "whatever",
				"securityDetails": map[string]any{"subjectName": "example.test", "issuer": "Test CA", "sanList": []string{"example.test"}, "validFrom": 1700000000, "validTo": 1900000000}}})
			if !f.noLoad {
				event("Page.loadEventFired", map[string]any{"timestamp": 1})
			}
		case "Runtime.evaluate":
			reply(map[string]any{"result": map[string]any{"type": "string", "value": f.html}})
		case "Page.captureScreenshot":
			q := int(m.Params["quality"].(float64))
			reply(map[string]any{"data": base64.StdEncoding.EncodeToString(f.shots[q])})
		default:
			reply(map[string]any{})
		}
	}
}

func TestBrowser(t *testing.T) {
	small := []byte("\xff\xd8small jpeg")
	big := bytes.Repeat([]byte{1}, browserShotMax+1)
	tests := []struct {
		name     string
		fake     *fakeCDP
		spec     Spec
		up       bool
		msg      string
		shot     []byte
		noShot   bool
		viaHTTP  bool
		timeoutM int
	}{
		{name: "ok", fake: &fakeCDP{status: 200}, up: true, msg: "200 OK"},
		{name: "keyword found", fake: &fakeCDP{status: 200, html: "<html><body>Welcome back</body></html>"},
			spec: Spec{Keyword: "Welcome"}, up: true, msg: `200 OK, keyword "Welcome" found`},
		{name: "keyword missing", fake: &fakeCDP{status: 200, html: "<html><body>Oops</body></html>"},
			spec: Spec{Keyword: "Welcome"}, msg: `keyword "Welcome" not found`},
		{name: "keyword inverted", fake: &fakeCDP{status: 200, html: "<p>Error</p>"},
			spec: Spec{Keyword: "Error", InvertKeyword: true}, msg: `keyword "Error" found`},
		{name: "status", fake: &fakeCDP{status: 503}, msg: "HTTP 503 Service Unavailable"},
		{name: "accepted status", fake: &fakeCDP{status: 404}, spec: Spec{AcceptedStatusCodes: []string{"404"}}, up: true, msg: "404 Not Found"},
		{name: "navigation error", fake: &fakeCDP{navError: "net::ERR_NAME_NOT_RESOLVED"}, msg: "net::ERR_NAME_NOT_RESOLVED"},
		{name: "screenshot", fake: &fakeCDP{status: 200, shots: map[int][]byte{60: small}},
			spec: Spec{Screenshot: true, ScreenshotDelay: 10}, up: true, msg: "200 OK", shot: small},
		{name: "screenshot smaller second try", fake: &fakeCDP{status: 200, shots: map[int][]byte{60: big, 30: small}},
			spec: Spec{Screenshot: true}, up: true, msg: "200 OK", shot: small},
		{name: "screenshot too big", fake: &fakeCDP{status: 200, shots: map[int][]byte{60: big, 30: big}},
			spec: Spec{Screenshot: true}, up: true, msg: "200 OK", noShot: true},
		{name: "json/version endpoint", fake: &fakeCDP{status: 200}, viaHTTP: true, up: true, msg: "200 OK"},
		{name: "never loads", fake: &fakeCDP{status: 200, noLoad: true}, timeoutM: 600, up: true, msg: "200 OK, page still loading"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.fake)
			defer srv.Close()
			s := tt.spec
			s.Type, s.URL, s.TimeoutMs = "real-browser", "https://example.test/", 5000
			if tt.timeoutM > 0 {
				s.TimeoutMs = tt.timeoutM
			}
			s.RemoteBrowser = "ws" + strings.TrimPrefix(srv.URL, "http") + "/devtools/browser/abc"
			if tt.viaHTTP {
				s.RemoteBrowser = srv.URL + "?token=t0k"
			}
			if err := Validate(&s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), &s, nil)
			if r.Up != tt.up || r.Message != tt.msg {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, tt.up, tt.msg)
			}
			if tt.shot != nil && !bytes.Equal(r.Screenshot, tt.shot) {
				t.Fatalf("screenshot %q, want %q", r.Screenshot, tt.shot)
			}
			if tt.noShot && r.Screenshot != nil {
				t.Fatalf("kept a %d byte screenshot over the limit", len(r.Screenshot))
			}
			if q := tt.fake.query(); tt.viaHTTP && q != "token=t0k" {
				t.Fatalf("/json/version query %q, want the token", q)
			}
			if tt.fake.navError == "" && (r.Cert == nil || r.Cert.Subject != "example.test" || !r.Cert.Valid) {
				t.Fatalf("cert %+v, want example.test from securityDetails", r.Cert)
			}
			// The page is closed once the connection is gone.
			srv.Close()
			if m := tt.fake.called(); !slices.Contains(m, "Target.closeTarget") {
				t.Fatalf("page not closed; calls %v", m)
			}
		})
	}
}

func TestBrowserNoBrowser(t *testing.T) {
	s := Spec{Type: "real-browser", URL: "https://example.test/"}
	r := Run(context.Background(), &s, &Env{})
	if r.Up || !strings.Contains(r.Message, "no browser") {
		t.Fatalf("got up=%v %q, want no browser", r.Up, r.Message)
	}
	bad := []Spec{
		{Type: "real-browser"},
		{Type: "real-browser", URL: "ftp://x"},
		{Type: "real-browser", URL: "https://x", RemoteBrowser: "tcp://x:1"},
	}
	for _, s := range bad {
		if Validate(&s) == nil {
			t.Fatalf("Validate(%+v) passed", s)
		}
	}
}

func (f *fakeCDP) query() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.versionQ
}

// TestBrowserDeadline drops the connection at once when the check's time
// is up instead of closing the page and waiting on the browser.
func TestBrowserDeadline(t *testing.T) {
	fake := &fakeCDP{status: 200, hang: true, unblock: make(chan struct{})}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	defer close(fake.unblock)
	s := Spec{Type: "real-browser", URL: "https://example.test/", TimeoutMs: 500,
		RemoteBrowser: "ws" + strings.TrimPrefix(srv.URL, "http") + "/devtools/browser/abc"}
	start := time.Now()
	r := Run(context.Background(), &s, nil)
	if r.Up {
		t.Fatalf("got up with %q", r.Message)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("took %v past a 500 ms timeout", took)
	}
	if m := fake.called(); slices.Contains(m, "Target.closeTarget") {
		t.Fatalf("closed the page after the deadline; calls %v", m)
	}
}

// TestBrowserLocalWindows refuses a local Chromium where the DevTools
// pipe is not available.
func TestBrowserLocalWindows(t *testing.T) {
	old := browserPipeSupported
	browserPipeSupported = false
	defer func() { browserPipeSupported = old }()
	s := Spec{Type: "real-browser", URL: "https://example.test/", TimeoutMs: 1000}
	r := Run(context.Background(), &s, &Env{Chromium: "chromium"})
	if r.Up || !strings.Contains(r.Message, "use a remote browser on Windows") {
		t.Fatalf("got up=%v %q, want a refusal", r.Up, r.Message)
	}
}

// TestBrowserRoot refuses to start a local Chromium as root, where its
// sandbox cannot run.
func TestBrowserRoot(t *testing.T) {
	oldPipe, oldRoot := browserPipeSupported, browserAsRoot
	browserPipeSupported, browserAsRoot = true, func() bool { return true }
	defer func() { browserPipeSupported, browserAsRoot = oldPipe, oldRoot }()
	s := Spec{Type: "real-browser", URL: "https://example.test/", TimeoutMs: 1000}
	r := Run(context.Background(), &s, &Env{Chromium: "/usr/bin/chromium"})
	if r.Up || !strings.Contains(r.Message, "does not run as root") {
		t.Fatalf("got up=%v %q, want a refusal", r.Up, r.Message)
	}
}

// TestChromiumAllowed accepts only the known browser paths and the
// environment's own choice.
func TestChromiumAllowed(t *testing.T) {
	t.Setenv("UPTIME_CHROMIUM", "/opt/custom/chrome")
	for path, want := range map[string]bool{"": true, "/usr/bin/chromium": true, "/opt/custom/chrome": true,
		"/bin/sh": false, "/tmp/evil": false, "/usr/bin/chromium ": false} {
		if got := ChromiumAllowed(path); got != want {
			t.Errorf("ChromiumAllowed(%q) = %v, want %v", path, got, want)
		}
	}
}

// TestBrowserGuard blocks page requests to metadata addresses, and to
// private ones once the page came from a public address.
func TestBrowserGuard(t *testing.T) {
	newGuard := func(allow bool) *browserGuard {
		return &browserGuard{env: &Env{}, g: &dialGuard{allowMetadata: allow}, seen: map[string][]netip.Addr{}}
	}
	ctx := context.Background()
	if newGuard(false).allowed(ctx, "http://169.254.169.254/latest/meta-data/") {
		t.Fatal("metadata allowed")
	}
	if !newGuard(true).allowed(ctx, "http://169.254.169.254/latest/meta-data/") {
		t.Fatal("metadata refused when the monitor allows it")
	}
	g := newGuard(false)
	if !g.allowed(ctx, "https://8.8.8.8/") || g.allowed(ctx, "http://10.0.0.5/admin") || g.allowed(ctx, "http://[::1]:8080/") {
		t.Fatal("a public page reached a private address")
	}
	if !g.allowed(ctx, "data:text/plain,hi") || !g.allowed(ctx, "https://1.1.1.1/x.js") {
		t.Fatal("a public subresource was refused")
	}
	g = newGuard(false)
	if !g.allowed(ctx, "http://192.168.1.10/") || !g.allowed(ctx, "http://192.168.1.11/next") {
		t.Fatal("a private page could not reach its own network")
	}
	if g.allowed(ctx, "http://[fd00:ec2::254]/") || g.allowed(ctx, "http://100.100.100.200/") {
		t.Fatal("metadata allowed from a private page")
	}
}

// fakeChromiumEnv makes the test binary act as Chromium: it writes its
// arguments to the file the variable names and speaks the DevTools
// protocol on fds 3 and 4, then hangs until killed.
const fakeChromiumEnv = "WEMANAGEIT_FAKE_CHROMIUM"

func TestMain(m *testing.M) {
	if args := os.Getenv(fakeChromiumEnv); args != "" {
		fakeChromium(args)
		return
	}
	os.Exit(m.Run())
}

func fakeChromium(argsFile string) {
	os.WriteFile(argsFile, []byte(strings.Join(os.Args[1:], " ")), 0o644)
	in, out := os.NewFile(3, "devtools-in"), os.NewFile(4, "devtools-out")
	r := bufio.NewReader(in)
	var wmu sync.Mutex
	(&fakeCDP{status: 200}).serve(func() ([]byte, error) {
		b, err := r.ReadBytes(0)
		if err != nil {
			return nil, err
		}
		return b[:len(b)-1], nil
	}, func(b []byte) {
		wmu.Lock()
		defer wmu.Unlock()
		out.Write(append(b, 0))
	})
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

// TestBrowserLaunch starts the test binary as a stand-in for Chromium
// that speaks the DevTools pipe; the check must use the pipe, kill the
// process and remove its profile.
func TestBrowserLaunch(t *testing.T) {
	if !browserPipeSupported {
		t.Skip("no DevTools pipe on this system")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// CI may run as root, which a real launch refuses (TestBrowserRoot).
	old := browserAsRoot
	browserAsRoot = func() bool { return false }
	defer func() { browserAsRoot = old }()
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	t.Setenv(fakeChromiumEnv, args)
	start := time.Now()
	s := Spec{Type: "real-browser", URL: "https://example.test/", TimeoutMs: 5000}
	r := Run(context.Background(), &s, &Env{Chromium: exe})
	if !r.Up || r.Message != "200 OK" {
		t.Fatalf("got up=%v %q, want 200 OK", r.Up, r.Message)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("took %v: the browser was not killed", took)
	}
	b, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	var profile string
	for _, a := range strings.Fields(string(b)) {
		if p, ok := strings.CutPrefix(a, "--user-data-dir="); ok {
			profile = p
		}
	}
	if !strings.Contains(string(b), "--headless=new") || !strings.Contains(string(b), "--remote-debugging-pipe") ||
		strings.Contains(string(b), "--remote-debugging-port") || strings.Contains(string(b), "--no-sandbox") || profile == "" {
		t.Fatalf("arguments %q", b)
	}
	if _, err := os.Stat(profile); !os.IsNotExist(err) {
		t.Fatalf("profile %s left behind: %v", profile, err)
	}

	// A browser that exits without speaking reports what it printed.
	bad := filepath.Join(dir, "broken")
	os.WriteFile(bad, []byte("#!/bin/sh\necho 'error while loading shared libraries: libnss3.so' >&2\nexit 127\n"), 0o755)
	r = Run(context.Background(), &s, &Env{Chromium: bad})
	if r.Up || !strings.Contains(r.Message, "libnss3.so") {
		t.Fatalf("got up=%v %q, want the start error", r.Up, r.Message)
	}
}

// slowConn holds each write back while slow is set.
type slowConn struct {
	net.Conn
	slow *atomic.Bool
}

func (c slowConn) Write(b []byte) (int, error) {
	if c.slow.Load() {
		time.Sleep(200 * time.Millisecond)
	}
	return c.Conn.Write(b)
}

// A check whose time ends while it writes to the browser keeps its
// connection, so what follows can still close the page.
func TestBrowserSendOutlastsDeadline(t *testing.T) {
	srv := httptest.NewServer(&fakeCDP{status: 200})
	defer srv.Close()
	var slow atomic.Bool
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		return slowConn{c, &slow}, err
	}}}
	ws, _, err := websocket.Dial(context.Background(), srv.URL+"/devtools", &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	c := newCDPConn(&wsTransport{ws}, nil)
	defer c.t.close(true)
	slow.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.call(ctx, "", "Runtime.enable", map[string]any{}, nil); err == nil {
		t.Fatal("the call was not held back past its deadline")
	}
	slow.Store(false)
	if err := c.call(context.Background(), "", "Target.disposeBrowserContext", map[string]any{}, nil); err != nil {
		t.Fatalf("the connection was dropped: %v", err)
	}
}
