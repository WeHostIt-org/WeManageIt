//go:build !probe_lean

package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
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
	// asks are the addresses the page asks for, its own first, each held as
	// Fetch.enable has it; answers are what became of them.
	asks    []string
	answers []string
	proxy   string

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
	var finish func(failed string)
	next := func() {
		i := len(f.answers)
		send(map[string]any{"sessionId": "S1", "method": "Fetch.requestPaused", "params": map[string]any{"requestId": fmt.Sprint("R", i), "frameId": "T1",
			"resourceType": "Document", "request": map[string]any{"url": f.asks[i], "method": "GET", "headers": map[string]string{}}}})
	}
	answered := func(what string) {
		f.mu.Lock()
		f.answers = append(f.answers, what)
		n := len(f.answers)
		f.mu.Unlock()
		if n == 1 && what != "200" {
			finish("net::ERR_FAILED")
		} else if n == len(f.asks) {
			finish("")
		} else {
			next()
		}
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
		case "Target.createBrowserContext":
			f.mu.Lock()
			f.proxy, _ = m.Params["proxyServer"].(string)
			f.mu.Unlock()
			reply(map[string]any{"browserContextId": "C1"})
		case "Fetch.continueRequest":
			reply(map[string]any{})
			answered("on")
		case "Fetch.fulfillRequest":
			reply(map[string]any{})
			answered(fmt.Sprint(m.Params["responseCode"]))
		case "Fetch.failRequest":
			reply(map[string]any{})
			answered(m.Params["errorReason"].(string))
		case "Target.createTarget":
			if m.Params["browserContextId"] != "C1" {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "not in a private window"}})
				continue
			}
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
			if len(f.asks) > 0 {
				event("Network.requestWillBeSent", map[string]any{"type": "Document", "frameId": "T1", "request": map[string]any{"url": f.asks[0]}})
				finish = func(failed string) {
					if failed != "" {
						reply(map[string]any{"frameId": "T1", "errorText": failed})
						return
					}
					reply(map[string]any{"frameId": "T1", "loaderId": "L1"})
					event("Network.responseReceived", map[string]any{"type": "Document", "frameId": "T1", "response": map[string]any{"status": f.status}})
					event("Page.loadEventFired", map[string]any{"timestamp": 1})
				}
				next()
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
			if m := tt.fake.called(); !slices.Contains(m, "Target.disposeBrowserContext") {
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
	if m := fake.called(); slices.Contains(m, "Target.disposeBrowserContext") {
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

// TestBrowserNetwork has a remote browser's page ask for its document and
// what it loads: Core makes each request, and none reaches a private or
// metadata address from a public page, by address, name or redirect.
func TestBrowserNetwork(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every request connects, and so is checked, anew.
		w.Header().Set("Connection", "close")
		if r.URL.Path == "/auth" {
			if u, p, _ := r.BasicAuth(); u != "ada" || p != "pw" {
				w.WriteHeader(401)
			}
		}
	}))
	defer site.Close()
	hosts := func() map[string][]string {
		return map[string][]string{"www.example.com": {"203.0.113.9"}, "cdn.example.com": {"203.0.113.10"}, "in.example.com": {"10.0.0.5"},
			"meta.example.com": {"169.254.169.254"}, "turn.example.com": {"203.0.113.9", "127.0.0.1"}}
	}
	for _, tt := range []struct {
		name string
		asks []string
		want []string
		spec Spec
		up   bool
		msg  string
	}{
		{name: "public page", up: true, msg: "200 OK",
			asks: []string{"http://www.example.com/", "http://cdn.example.com/x.js", "http://in.example.com/admin", "http://10.0.0.5/admin", "http://127.0.0.1/", "http://meta.example.com/latest", "http://169.254.169.254/latest", "data:text/plain,hi", "ws://in.example.com/"},
			want: []string{"200", "200", "BlockedByClient", "BlockedByClient", "BlockedByClient", "BlockedByClient", "BlockedByClient", "on", "on"}},
		{name: "private page", up: true, msg: "200 OK",
			asks: []string{"http://in.example.com/", "http://192.168.1.11/next", "http://169.254.169.254/latest"}, want: []string{"200", "200", "BlockedByClient"}},
		{name: "metadata page", asks: []string{"http://meta.example.com/"}, want: []string{"BlockedByClient"}, msg: "the host leads to an address this check may not reach"},
		{name: "metadata allowed", spec: Spec{AllowMetadata: true}, asks: []string{"http://meta.example.com/"}, want: []string{"200"}, up: true, msg: "200 OK"},
		{name: "a name that turns inward", up: true, msg: "200 OK",
			asks: []string{"http://turn.example.com/", "http://turn.example.com/again"}, want: []string{"200", "BlockedByClient"}},
		{name: "no such host", asks: []string{"http://none.example.com/"}, want: []string{"NameNotResolved"}, msg: "none.example.com"},
		{name: "a browser that insists on https", spec: Spec{URL: "http://none.example.com/"}, asks: []string{"https://none.example.com/"}, want: []string{"NameNotResolved"},
			msg: "changes http:// addresses to https://"},
		{name: "credentials in the address", spec: Spec{URL: "http://ada:pw@www.example.com/auth"}, asks: []string{"http://www.example.com/auth", "http://cdn.example.com/auth"},
			want: []string{"200", "401"}, up: true, msg: "200 OK"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeCDP{status: 200, asks: tt.asks}
			srv := httptest.NewServer(fake)
			defer srv.Close()
			n := &names{srv: site.Listener.Addr().String(), hosts: hosts()}
			env := &Env{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr == srv.Listener.Addr().String() {
					return (&net.Dialer{}).DialContext(ctx, network, addr)
				}
				return n.dial(ctx, network, addr)
			}}
			s := tt.spec
			s.Type, s.TimeoutMs, s.RemoteBrowser = "real-browser", 10000, "ws"+strings.TrimPrefix(srv.URL, "http")+"/devtools/browser/abc"
			if s.URL == "" {
				s.URL = tt.asks[0]
			}
			r := Run(context.Background(), &s, env)
			if r.Up != tt.up || !strings.Contains(r.Message, tt.msg) {
				t.Errorf("up=%v %q", r.Up, r.Message)
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if !slices.Equal(fake.answers, tt.want) {
				t.Errorf("%q, want %q", fake.answers, tt.want)
			}
			if fake.proxy != journeyNowhere {
				t.Errorf("window proxy %q", fake.proxy)
			}
		})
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
		strings.Contains(string(b), "--remote-debugging-port") || strings.Contains(string(b), "--no-sandbox") || profile == "" ||
		!strings.Contains(string(b), "--proxy-server=http://127.0.0.1:") || !strings.Contains(string(b), "--proxy-bypass-list=<-loopback>") {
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

// heldConn ends a check's time as a write begins, when expire is set, and
// holds the write long enough for one tied to that time to be cut short.
type heldConn struct {
	net.Conn
	expire *atomic.Pointer[context.CancelFunc]
}

func (c heldConn) Write(b []byte) (int, error) {
	if expire := c.expire.Load(); expire != nil {
		(*expire)()
		time.Sleep(50 * time.Millisecond)
	}
	return c.Conn.Write(b)
}

// A check whose time ends while it writes to the browser keeps its
// connection, so what follows can still close the page.
func TestBrowserSendOutlastsDeadline(t *testing.T) {
	srv := httptest.NewServer(&fakeCDP{status: 200})
	defer srv.Close()
	var expire atomic.Pointer[context.CancelFunc]
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		return heldConn{c, &expire}, err
	}}}
	ws, _, err := websocket.Dial(context.Background(), srv.URL+"/devtools", &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	c := newCDPConn(&wsTransport{ws}, nil)
	defer c.t.close(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	expire.Store(&cancel)
	// The message is sent without waiting for its answer: that can arrive
	// before a call looks at the deadline, and the call then succeeds.
	if err := c.t.send(ctx, []byte(`{"id":1000,"method":"Runtime.enable","params":{}}`)); err != nil {
		t.Fatalf("the message was cut short: %v", err)
	}
	if ctx.Err() == nil {
		t.Fatal("the message was not held back past its deadline")
	}
	expire.Store(nil)
	if err := c.call(context.Background(), "", "Target.disposeBrowserContext", map[string]any{}, nil); err != nil {
		t.Fatalf("the connection was dropped: %v", err)
	}
}
