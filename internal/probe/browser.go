package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

func init() {
	Register("real-browser", checkBrowser)
	RegisterValidator("real-browser", func(s *Spec) error {
		if err := need("url", s.URL); err != nil {
			return err
		}
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("url must be an http:// or https:// address")
		}
		if err := validRemoteBrowser(s.RemoteBrowser); err != nil {
			return err
		}
		if s.ScreenshotDelay < 0 || s.ScreenshotDelay > 30000 {
			return errors.New("screenshot delay must be between 0 and 30000 ms")
		}
		return ValidAccepted(s.AcceptedStatusCodes)
	})
}

func validRemoteBrowser(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !slices.Contains([]string{"ws", "wss", "http", "https"}, u.Scheme) {
		return errors.New("remote browser must be a ws://, wss://, http:// or https:// address")
	}
	return nil
}

// browserSlots limits concurrent real-browser checks: each one holds a
// browser page, which is heavy.
var browserSlots = make(chan struct{}, 2)

// browserShotMax is the largest screenshot kept.
const browserShotMax = 200 << 10

// checkBrowser loads the URL in Chromium over the DevTools protocol: a
// remote browser (browserless and the like) or a local headless one. The
// main document's status is judged like an HTTP check, the keyword is
// looked for in the rendered DOM, and a screenshot is taken on request.
func checkBrowser(ctx context.Context, s *Spec, env *Env) Result {
	select {
	case browserSlots <- struct{}{}:
		defer func() { <-browserSlots }()
	case <-ctx.Done():
		return fail("timed out waiting for a free browser")
	}

	c, err := browserConnect(ctx, s, env)
	if err != nil {
		return fail("%s", err)
	}
	defer c.close(ctx)
	return browserVisit(ctx, c, s, env)
}

// browserConnect connects to the remote browser over WebSocket, or starts
// a local one, with the given flags besides its usual ones, and speaks to it
// over pipes.
func browserConnect(ctx context.Context, s *Spec, env *Env, flags ...string) (*cdpConn, error) {
	if s.RemoteBrowser != "" {
		u, err := url.Parse(s.RemoteBrowser)
		if err != nil {
			return nil, errors.New("the remote browser address is not a URL")
		}
		wsURL := s.RemoteBrowser
		switch u.Scheme {
		case "ws", "wss":
		case "http", "https":
			if wsURL, err = browserVersionEndpoint(ctx, env, u); err != nil {
				return nil, err
			}
		default:
			return nil, errors.New("the remote browser address must be ws://, wss://, http:// or https://")
		}
		c, err := cdpDial(ctx, env, wsURL)
		if err != nil {
			return nil, fmt.Errorf("browser: %s", err)
		}
		return c, nil
	}
	if env.Chromium == "" {
		return nil, errors.New("no browser: set a remote browser or install Chromium on this server")
	}
	if !browserPipeSupported {
		// The DevTools pipe needs inherited file descriptors 3 and 4,
		// which Windows cannot pass; the TCP alternative would open the
		// browser to every local user.
		return nil, errors.New("local Chromium is not supported on Windows: use a remote browser on Windows")
	}
	if browserAsRoot() {
		// Chromium's sandbox does not run as root, and pages loaded
		// unsandboxed as root could take over the server.
		return nil, errors.New("local Chromium does not run as root: run WeManageIt as an unprivileged user, or use a remote browser")
	}
	return launchChromium(ctx, env.Chromium, flags...)
}

// browserAsRoot says whether this process runs as root (tests replace it).
var browserAsRoot = func() bool { return os.Geteuid() == 0 }

// ChromiumPaths are the browser executables a setting may name; the
// UPTIME_CHROMIUM environment variable may name any other.
var ChromiumPaths = []string{
	"/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/lib/chromium/chromium", "/snap/bin/chromium",
	"/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/opt/google/chrome/chrome",
	"/usr/bin/microsoft-edge", "/usr/bin/microsoft-edge-stable", "/usr/bin/brave-browser",
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium",
}

// ChromiumAllowed says whether a setting may name path as the browser:
// one of ChromiumPaths or the environment's own choice. A setting changed
// over the API must not be able to start any other program.
func ChromiumAllowed(path string) bool {
	if path == "" {
		return true
	}
	if env := os.Getenv("UPTIME_CHROMIUM"); env != "" && path == env {
		return true
	}
	return slices.Contains(ChromiumPaths, path)
}

// browserPipeSupported is whether a local Chromium can be driven over
// --remote-debugging-pipe.
var browserPipeSupported = runtime.GOOS != "windows"

// browserVersionEndpoint asks a DevTools HTTP endpoint (/json/version) for
// its browser WebSocket address. The base's query (a token) is kept. The
// request goes straight to the address given, through the check's guarded
// dialer: no proxy from the environment, and no redirect, which would carry
// the token elsewhere.
func browserVersionEndpoint(ctx context.Context, env *Env, base *url.URL) (string, error) {
	u := *base
	u.Path = strings.TrimSuffix(u.Path, "/") + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	client := browserClient(env)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("remote browser: %s", browserErrText(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("remote browser answered %s", httpStatusText(resp))
	}
	var v struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v); err != nil || v.WebSocketDebuggerURL == "" {
		return "", errors.New("remote browser: /json/version has no webSocketDebuggerUrl")
	}
	ws, err := url.Parse(v.WebSocketDebuggerURL)
	if err != nil {
		return "", errors.New("remote browser: bad webSocketDebuggerUrl")
	}
	// Keep the token for services that check it on the WebSocket too.
	if ws.RawQuery == "" {
		ws.RawQuery = base.RawQuery
	}
	return ws.String(), nil
}

// browserClient talks to a remote browser: through the check's guarded
// dialer, with no proxy from the environment and no redirects, which would
// carry its token elsewhere.
func browserClient(env *Env) *http.Client {
	return &http.Client{
		Transport: &http.Transport{DialContext: env.dial, TLSClientConfig: &tls.Config{RootCAs: env.roots()}},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("the remote browser redirected; give its final address")
		},
	}
}

// browserErrText is err without the URL net/http adds, which may carry a
// token.
func browserErrText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return netErrText(err)
}

// launchChromium starts a headless Chromium with a throwaway profile and
// connects to it over --remote-debugging-pipe: no DevTools port is opened,
// so no other local user can drive the browser. Closing the connection
// kills the browser with all its child processes and removes the profile.
func launchChromium(ctx context.Context, exe string, flags ...string) (*cdpConn, error) {
	dir, err := os.MkdirTemp("", "wemanageit-chromium-")
	if err != nil {
		return nil, fmt.Errorf("browser profile: %v", err)
	}
	// The sandbox stays on: there is no --no-sandbox, which is why a root
	// service may not start a local browser at all (browserConnect).
	args := []string{"--headless=new", "--remote-debugging-pipe", "--user-data-dir=" + dir,
		"--no-first-run", "--no-default-browser-check", "--disable-gpu"}
	args = append(append(args, flags...), "about:blank")

	// Chromium reads commands on fd 3 and writes replies and events on
	// fd 4.
	toBrowser, toBrowserW, err := os.Pipe()
	if err != nil {
		browserRemoveProfile(dir)
		return nil, err
	}
	fromBrowserR, fromBrowser, err := os.Pipe()
	if err != nil {
		toBrowser.Close()
		toBrowserW.Close()
		browserRemoveProfile(dir)
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.ExtraFiles = []*os.File{toBrowser, fromBrowser}
	browserProcGroup(cmd)
	stderr, err := cmd.StderrPipe()
	if err == nil {
		err = cmd.Start()
	}
	// The browser's ends are its own now: with them closed here, its exit
	// shows as the end of the pipe.
	toBrowser.Close()
	fromBrowser.Close()
	if err != nil {
		toBrowserW.Close()
		fromBrowserR.Close()
		browserRemoveProfile(dir)
		return nil, fmt.Errorf("start Chromium: %v", err)
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			browserKill(cmd)
			cmd.Wait()
			browserRemoveProfile(dir)
		})
	}

	// The last line Chromium printed tells why it did not start.
	lastLine := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderr)
		var last string
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) != "" {
				last = sc.Text()
			}
		}
		lastLine <- last
		io.Copy(io.Discard, stderr)
	}()

	c := newCDPConn(newPipeTransport(toBrowserW, fromBrowserR), stop)
	if err := c.call(ctx, "", "Browser.getVersion", map[string]any{}, nil); err != nil {
		if ctx.Err() != nil {
			c.close(ctx)
			return nil, errors.New("Chromium did not start in time")
		}
		var last string
		select {
		case last = <-lastLine:
		case <-time.After(time.Second):
		}
		c.close(ctx)
		if last == "" {
			last = "it exited"
		}
		return nil, fmt.Errorf("Chromium did not start: %s", browserTrim(last, 200))
	}
	return c, nil
}

// browserRemoveProfile removes a browser profile, retrying while the
// browser's last processes may still hold files in it.
func browserRemoveProfile(dir string) {
	for range 5 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func browserTrim(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "..."
}

// browserVisit opens a page on the browser, loads the URL and judges it.
func browserVisit(ctx context.Context, c *cdpConn, s *Spec, env *Env) Result {
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &target); err != nil {
		return fail("browser: open page: %s", err)
	}
	defer func() {
		// Once the check's time is up, teardown must not outlast it: the
		// connection is dropped at once instead (a local browser is
		// killed with its pages).
		if ctx.Err() != nil {
			return
		}
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		c.call(cctx, "", "Target.closeTarget", map[string]any{"targetId": target.TargetID}, nil)
	}()

	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &att); err != nil {
		return fail("browser: attach to page: %s", err)
	}
	sess := att.SessionID
	page := &browserPage{frame: target.TargetID, loaded: make(chan struct{})}
	guard := &browserGuard{c: c, sess: sess, env: env, g: &dialGuard{allowMetadata: s.AllowMetadata}, seen: map[string][]netip.Addr{}}
	c.watch(sess, func(method string, params json.RawMessage) {
		page.event(method, params)
		if method == "Fetch.requestPaused" {
			go guard.paused(ctx, params)
		}
	})

	if s.IgnoreTLS {
		if err := c.call(ctx, sess, "Security.setIgnoreCertificateErrors", map[string]any{"ignore": true}, nil); err != nil {
			return fail("browser: %s", err)
		}
	}
	for _, m := range []string{"Network.enable", "Page.enable"} {
		if err := c.call(ctx, sess, m, map[string]any{}, nil); err != nil {
			return fail("browser: %s: %s", m, err)
		}
	}
	// Every request the page makes, redirects included, is held until
	// the guard has checked where it goes.
	if err := c.call(ctx, sess, "Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}}, nil); err != nil {
		return fail("browser: Fetch.enable: %s", err)
	}
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := c.call(ctx, sess, "Page.navigate", map[string]any{"url": s.URL}, &nav); err != nil {
		return fail("browser: navigate: %s", err)
	}
	if nav.ErrorText != "" {
		return fail("%s", nav.ErrorText)
	}

	// Wait for the load event, keeping time to read the page afterwards.
	wait := ctx
	if d, ok := ctx.Deadline(); ok {
		reserve := min(time.Until(d)/4, 3*time.Second)
		var cancel context.CancelFunc
		wait, cancel = context.WithDeadline(ctx, d.Add(-reserve))
		defer cancel()
	}
	loaded := true
	select {
	case <-page.loaded:
	case <-wait.Done():
		loaded = false
	}

	status, statusText, cert := page.result(s)
	if status == 0 {
		if !loaded {
			return fail("page did not load")
		}
		return fail("no response for the page")
	}
	text := fmt.Sprintf("%d %s", status, statusText)
	if t := http.StatusText(status); t != "" {
		text = fmt.Sprintf("%d %s", status, t)
	}
	if !AcceptedStatus(status, s.AcceptedStatusCodes) {
		r := fail("HTTP %s", text)
		r.Cert = cert
		return r
	}
	r := ok("%s", text)
	if !loaded {
		r.Message += ", page still loading"
	}
	if s.Keyword != "" {
		var ev struct {
			Result struct {
				Value any `json:"value"`
			} `json:"result"`
			ExceptionDetails *struct {
				Text string `json:"text"`
			} `json:"exceptionDetails"`
		}
		err := c.call(ctx, sess, "Runtime.evaluate", map[string]any{
			"expression": "document.documentElement.outerHTML", "returnByValue": true}, &ev)
		if err == nil && ev.ExceptionDetails != nil {
			err = errors.New(ev.ExceptionDetails.Text)
		}
		if err != nil {
			r = fail("read page: %s", err)
			r.Cert = cert
			return r
		}
		html, _ := ev.Result.Value.(string)
		found := strings.Contains(html, s.Keyword)
		switch {
		case found && !s.InvertKeyword:
			r = ok("%s, keyword %q found", r.Message, s.Keyword)
		case !found && s.InvertKeyword:
			r = ok("%s, keyword %q not found", r.Message, s.Keyword)
		case found:
			r = fail("keyword %q found", s.Keyword)
		default:
			r = fail("keyword %q not found", s.Keyword)
		}
		if !r.Up && s.RetryOnlyOnStatusCodeFailure {
			r.NoRetry = true
		}
	}
	r.Cert = cert
	if s.Screenshot {
		r.Screenshot = browserScreenshot(ctx, c, sess, s.ScreenshotDelay)
	}
	return r
}

// browserGuard checks the page's requests as httpClient checks an HTTP
// check's connections: no cloud metadata address unless the monitor allows
// it, and nothing private once a page loaded from a public address. Names
// are resolved here, which the browser may do differently; the guard keeps
// a page from reaching those addresses by ordinary links, redirects and
// subresources.
type browserGuard struct {
	c    *cdpConn
	sess string
	env  *Env
	g    *dialGuard

	mu   sync.Mutex
	seen map[string][]netip.Addr
}

// paused answers a Fetch.requestPaused event: the request goes on, or
// fails as blocked by the client.
func (b *browserGuard) paused(ctx context.Context, params json.RawMessage) {
	var ev struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL string `json:"url"`
		} `json:"request"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.RequestID == "" {
		return
	}
	if b.allowed(ctx, ev.Request.URL) {
		_ = b.c.call(ctx, b.sess, "Fetch.continueRequest", map[string]any{"requestId": ev.RequestID}, nil)
		return
	}
	_ = b.c.call(ctx, b.sess, "Fetch.failRequest", map[string]any{"requestId": ev.RequestID, "errorReason": "BlockedByClient"}, nil)
}

// allowed says whether a request to raw may go on. The first one checked
// is the page itself, which sets whether the check started at a public
// address.
func (b *browserGuard) allowed(ctx context.Context, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss" {
		return true
	}
	host := strings.Trim(u.Hostname(), "[]")
	b.mu.Lock()
	defer b.mu.Unlock()
	ips, ok := b.seen[host]
	if !ok {
		if ip, err := netip.ParseAddr(host); err == nil {
			ips = []netip.Addr{ip}
		} else {
			ips, _ = b.env.resolver().LookupNetIP(ctx, "ip", host)
		}
		b.seen[host] = ips
	}
	for _, ip := range ips {
		if b.g.check(ip) != nil {
			return false
		}
	}
	if len(ips) > 0 {
		b.g.redirect()
	}
	return true
}

// browserScreenshot is a JPEG of the page after delayMs, or nil when it
// cannot be taken within the size limit.
func browserScreenshot(ctx context.Context, c *cdpConn, sess string, delayMs int) []byte {
	if delayMs > 0 {
		t := time.NewTimer(time.Duration(delayMs) * time.Millisecond)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return nil
		}
	}
	for _, q := range []int{60, 30} {
		var shot struct {
			Data string `json:"data"`
		}
		if err := c.call(ctx, sess, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": q}, &shot); err != nil {
			return nil
		}
		b, err := base64.StdEncoding.DecodeString(shot.Data)
		if err != nil {
			return nil
		}
		if len(b) <= browserShotMax {
			return b
		}
	}
	return nil
}

// browserPage collects a page's events: the main document's response and
// the load event.
type browserPage struct {
	frame string

	mu       sync.Mutex
	status   int
	text     string
	security *cdpSecurity
	once     sync.Once
	loaded   chan struct{}
}

type cdpSecurity struct {
	SubjectName string   `json:"subjectName"`
	Issuer      string   `json:"issuer"`
	SanList     []string `json:"sanList"`
	ValidFrom   float64  `json:"validFrom"`
	ValidTo     float64  `json:"validTo"`
}

func (p *browserPage) event(method string, params json.RawMessage) {
	switch method {
	case "Network.responseReceived":
		var v struct {
			Type     string `json:"type"`
			FrameID  string `json:"frameId"`
			Response struct {
				Status          int          `json:"status"`
				StatusText      string       `json:"statusText"`
				SecurityDetails *cdpSecurity `json:"securityDetails"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &v) != nil || v.Type != "Document" || v.FrameID != p.frame {
			return
		}
		p.mu.Lock()
		p.status, p.text, p.security = v.Response.Status, v.Response.StatusText, v.Response.SecurityDetails
		p.mu.Unlock()
	case "Page.loadEventFired":
		p.once.Do(func() { close(p.loaded) })
	}
}

// result is the main document's status and the certificate it was served
// with, when it came over TLS.
func (p *browserPage) result(s *Spec) (int, string, *Cert) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var cert *Cert
	if sd := p.security; sd != nil {
		to := time.Unix(int64(sd.ValidTo), 0).UTC()
		cert = &Cert{Subject: sd.SubjectName, Issuer: sd.Issuer, Names: sd.SanList,
			NotBefore: time.Unix(int64(sd.ValidFrom), 0).UTC(), NotAfter: to, ChainNotAfter: to,
			// The browser accepted it unless told to ignore errors.
			Valid: !s.IgnoreTLS}
	}
	return p.status, p.text, cert
}

// cdpTransport carries whole DevTools protocol messages.
type cdpTransport interface {
	send(ctx context.Context, msg []byte) error
	recv() ([]byte, error)
	// close ends the connection, at once when now is set rather than
	// waiting on the other side.
	close(now bool)
}

// cdpMessageMax is the largest message read: screenshots and large pages
// come back in one message.
const cdpMessageMax = 64 << 20

// wsTransport is a remote browser's DevTools WebSocket.
type wsTransport struct{ ws *websocket.Conn }

func (t *wsTransport) send(ctx context.Context, msg []byte) error {
	return t.ws.Write(ctx, websocket.MessageText, msg)
}

func (t *wsTransport) recv() ([]byte, error) {
	_, b, err := t.ws.Read(context.Background())
	return b, err
}

func (t *wsTransport) close(now bool) {
	if now {
		t.ws.CloseNow()
		return
	}
	t.ws.Close(websocket.StatusNormalClosure, "")
}

// pipeTransport is a local Chromium's --remote-debugging-pipe: JSON
// messages each ended by a NUL byte, written to the browser's fd 3 and
// read from its fd 4.
type pipeTransport struct {
	w   *os.File
	rf  *os.File
	r   *bufio.Reader
	wmu sync.Mutex
}

func newPipeTransport(w, r *os.File) *pipeTransport {
	return &pipeTransport{w: w, rf: r, r: bufio.NewReaderSize(r, 64<<10)}
}

func (t *pipeTransport) send(ctx context.Context, msg []byte) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	d, _ := ctx.Deadline()
	t.w.SetWriteDeadline(d)
	stop := context.AfterFunc(ctx, func() { t.w.SetWriteDeadline(time.Now()) })
	defer stop()
	_, err := t.w.Write(append(msg, 0))
	return err
}

func (t *pipeTransport) recv() ([]byte, error) {
	var msg []byte
	for {
		frag, err := t.r.ReadSlice(0)
		if len(msg)+len(frag) > cdpMessageMax {
			return nil, errors.New("browser message too large")
		}
		msg = append(msg, frag...)
		switch {
		case err == nil:
			return msg[:len(msg)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
		default:
			return nil, err
		}
	}
}

func (t *pipeTransport) close(bool) {
	t.w.Close()
	t.rf.Close()
}

// cdpConn is a Chrome DevTools Protocol connection with flattened
// sessions.
type cdpConn struct {
	t      cdpTransport
	stop   func() // releases the browser after the connection is closed
	nextID atomic.Int64

	mu       sync.Mutex
	pending  map[int64]chan cdpMessage
	watchers map[string]func(method string, params json.RawMessage)
	err      error
	done     chan struct{}
}

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func cdpDial(ctx context.Context, env *Env, wsURL string) (*cdpConn, error) {
	client := browserClient(env)
	defer client.CloseIdleConnections()
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("connect: %s", netErrText(err))
	}
	ws.SetReadLimit(cdpMessageMax)
	return newCDPConn(&wsTransport{ws}, nil), nil
}

// newCDPConn starts reading t; stop, when set, is called after closing.
func newCDPConn(t cdpTransport, stop func()) *cdpConn {
	c := &cdpConn{t: t, stop: stop, pending: map[int64]chan cdpMessage{},
		watchers: map[string]func(string, json.RawMessage){}, done: make(chan struct{})}
	go c.read()
	return c
}

func (c *cdpConn) read() {
	for {
		b, err := c.t.recv()
		if err != nil {
			c.mu.Lock()
			c.err = errors.New("browser connection closed")
			c.mu.Unlock()
			close(c.done)
			return
		}
		var m cdpMessage
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		c.mu.Lock()
		if m.ID != 0 {
			if ch, ok := c.pending[m.ID]; ok {
				delete(c.pending, m.ID)
				ch <- m
			}
			c.mu.Unlock()
			continue
		}
		w := c.watchers[m.SessionID]
		c.mu.Unlock()
		if w != nil && m.Method != "" {
			w(m.Method, m.Params)
		}
	}
}

// watch passes a session's events to fn.
func (c *cdpConn) watch(session string, fn func(method string, params json.RawMessage)) {
	c.mu.Lock()
	c.watchers[session] = fn
	c.mu.Unlock()
}

// call sends a command (to a session when given) and decodes its result
// into out.
func (c *cdpConn) call(ctx context.Context, session, method string, params, out any) error {
	id := c.nextID.Add(1)
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	b, err := json.Marshal(cdpMessage{ID: id, SessionID: session, Method: method, Params: p})
	if err != nil {
		return err
	}
	ch := make(chan cdpMessage, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return c.err
	}
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	if err := c.t.send(ctx, b); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("browser connection closed")
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return errors.New(m.Error.Message)
		}
		if out != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-c.done:
		return errors.New("browser connection closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// close ends the connection — without a closing handshake when the
// check's time is up — and releases the browser.
func (c *cdpConn) close(ctx context.Context) {
	c.t.close(ctx.Err() != nil)
	if c.stop != nil {
		c.stop()
	}
}
