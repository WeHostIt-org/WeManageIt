//go:build !probe_lean

package probe

import (
	"bufio"
	"context"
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
	"time"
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

// localBrowser starts this server's Chromium.
func localBrowser(ctx context.Context, env *Env, flags ...string) (*cdpConn, error) {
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
