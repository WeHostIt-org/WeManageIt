//go:build !probe_lean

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
	"net/url"
	"os"
	"os/exec"
	"runtime"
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
// looked for in the rendered DOM, and a screenshot is taken on request. The
// page reaches the network only through pageNet (journeynet.go), so its own
// address, its redirects and everything it loads pass the same guard as an
// HTTP check's connections.
func checkBrowser(ctx context.Context, s *Spec, env *Env) Result {
	select {
	case browserSlots <- struct{}{}:
		defer func() { <-browserSlots }()
	case <-ctx.Done():
		return fail("timed out waiting for a free browser")
	}

	at, err := url.Parse(s.URL)
	if err != nil {
		return fail("the address is not a URL")
	}
	way, err := newPageNet(ctx, s, env, nil, journeyLocal(s))
	if err != nil {
		return fail("%s", err)
	}
	defer way.close()
	way.any = true
	way.open(at.Hostname())
	c, err := browserConnect(ctx, s, env, journeyBrowserFlags(way.proxy)...)
	if err != nil {
		return fail("%s", err)
	}
	defer c.close(ctx)
	return browserVisit(ctx, c, s, way, at)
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
func browserVisit(ctx context.Context, c *cdpConn, s *Spec, way *pageNet, at *url.URL) Result {
	var window struct {
		BrowserContextID string `json:"browserContextId"`
	}
	if err := c.call(ctx, "", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true, "proxyServer": way.proxy, "proxyBypassList": "<-loopback>"}, &window); err != nil {
		return fail("browser: open a private window: %s", err)
	}
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": window.BrowserContextID}, &target); err != nil {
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
		// The window goes with its page, cookies and storage.
		c.call(cctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": window.BrowserContextID}, nil)
	}()

	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &att); err != nil {
		return fail("browser: attach to page: %s", err)
	}
	sess := att.SessionID
	page := &browserPage{frame: target.TargetID, loaded: make(chan struct{})}
	c.watch(sess, page.event)
	if !way.local {
		b := &browserWindow{c: c, net: way, page: page, url: at}
		if err := b.prepare(ctx, sess, page.event); err != nil {
			return fail("browser: %s", err)
		}
	}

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
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := c.call(ctx, sess, "Page.navigate", map[string]any{"url": s.URL}, &nav); err != nil {
		return fail("browser: navigate: %s", err)
	}
	if nav.ErrorText != "" {
		if page.madeHTTPS() {
			return fail("the remote browser changes http:// addresses to https://: start it with --disable-features=HttpsUpgrades,HttpsFirstModeIncognito,HttpsFirstBalancedMode")
		}
		// The browser sees its proxy fail, or no more than "failed".
		if why := way.reason(page.host()); why != "" {
			return fail("%s", why)
		}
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

// browserWindow answers for what a remote browser's page asks: Core makes
// its requests (pageNet). A local browser needs none of this, as it goes
// through the proxy.
type browserWindow struct {
	c    *cdpConn
	net  *pageNet
	page *browserPage
	// url is the address the monitor watches.
	url *url.URL
}

// prepare holds the requests of one session: the page's own, or a frame's in
// a process of its own.
func (b *browserWindow) prepare(ctx context.Context, sess string, more func(string, json.RawMessage)) error {
	b.c.watch(sess, func(method string, params json.RawMessage) {
		switch method {
		case "Fetch.requestPaused":
			go b.paused(ctx, sess, params)
		case "Target.attachedToTarget":
			go b.attached(ctx, params)
		default:
			more(method, params)
		}
	})
	for _, x := range []struct {
		method string
		params map[string]any
	}{
		{"Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}}},
		{"Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}},
		{"Network.enable", map[string]any{}},
		{"Network.setBypassServiceWorker", map[string]any{"bypass": true}},
	} {
		if err := b.c.call(ctx, sess, x.method, x.params, nil); err != nil {
			return fmt.Errorf("%s: %w", x.method, err)
		}
	}
	return nil
}

// attached has a frame's requests held before it runs. A worker's cannot be:
// it runs, and the window's proxy leads its requests nowhere.
func (b *browserWindow) attached(ctx context.Context, params json.RawMessage) {
	var ev struct {
		SessionID  string `json:"sessionId"`
		TargetInfo struct {
			Type string `json:"type"`
		} `json:"targetInfo"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.SessionID == "" {
		return
	}
	if ev.TargetInfo.Type == "iframe" && b.prepare(ctx, ev.SessionID, func(string, json.RawMessage) {}) != nil {
		return
	}
	_ = b.c.call(ctx, ev.SessionID, "Runtime.runIfWaitingForDebugger", map[string]any{}, nil)
}

func (b *browserWindow) paused(ctx context.Context, sess string, params json.RawMessage) {
	var ev pausedRequest
	var of struct {
		FrameID string `json:"frameId"`
		Type    string `json:"resourceType"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.RequestID == "" || json.Unmarshal(params, &of) != nil {
		return
	}
	u, err := url.Parse(ev.Request.URL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		// data: and blob: need no network, and the rest has none.
		_ = b.c.call(ctx, sess, "Fetch.continueRequest", map[string]any{"requestId": ev.RequestID}, nil)
		return
	}
	if b.url.User != nil && u.Scheme == b.url.Scheme && strings.EqualFold(u.Host, b.url.Host) && ev.Request.Headers["Authorization"] == "" {
		// The browser keeps an address's credentials to itself.
		pass, _ := b.url.User.Password()
		if ev.Request.Headers == nil {
			ev.Request.Headers = map[string]string{}
		}
		ev.Request.Headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(b.url.User.Username()+":"+pass))
	}
	main := of.Type == "Document" && of.FrameID == b.page.frame
	if main {
		b.page.opens(b.url.Scheme == "http" && u.Scheme == "https")
	}
	b.net.fulfil(ctx, b.c, sess, &ev, func(cs *tls.ConnectionState) {
		if main {
			b.page.met(certOf(cs, b.net.transport.TLSClientConfig, u.Hostname()))
		}
	})
}

// browserPage collects a page's events: the main document's response and
// the load event.
type browserPage struct {
	frame string

	mu       sync.Mutex
	status   int
	text     string
	security *cdpSecurity
	// cert is the certificate Core met, making the page's request.
	cert *Cert
	// asked is the host the main document was last asked from.
	asked string
	// opened is set by the first request for the main document; upgraded
	// says the browser made it https:// by itself.
	opened, upgraded bool
	once             sync.Once
	loaded           chan struct{}
}

func (p *browserPage) event(method string, params json.RawMessage) {
	switch method {
	case "Network.requestWillBeSent":
		var v struct {
			Type    string `json:"type"`
			FrameID string `json:"frameId"`
			Request struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(params, &v) != nil || v.Type != "Document" || v.FrameID != p.frame {
			return
		}
		if u, err := url.Parse(v.Request.URL); err == nil {
			p.mu.Lock()
			p.asked = u.Hostname()
			p.mu.Unlock()
		}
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

// met keeps the certificate of the main document's host.
func (p *browserPage) met(c *Cert) {
	p.mu.Lock()
	p.cert = c
	p.mu.Unlock()
}

// opens hears of each request for the main document.
func (p *browserPage) opens(upgraded bool) {
	p.mu.Lock()
	if !p.opened {
		p.opened, p.upgraded = true, upgraded
	}
	p.mu.Unlock()
}

func (p *browserPage) madeHTTPS() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.upgraded
}

func (p *browserPage) host() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked
}

// result is the main document's status and the certificate it was served
// with, when it came over TLS.
func (p *browserPage) result(s *Spec) (int, string, *Cert) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cert := p.cert
	if sd := p.security; sd != nil && cert == nil {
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
