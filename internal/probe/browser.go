package probe

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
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
		if s.RemoteBrowser != "" {
			r, err := url.Parse(s.RemoteBrowser)
			if err != nil || r.Host == "" {
				return errors.New("remote browser must be a ws://, wss://, http:// or https:// address")
			}
			switch r.Scheme {
			case "ws", "wss", "http", "https":
			default:
				return errors.New("remote browser must be a ws://, wss://, http:// or https:// address")
			}
		}
		if s.ScreenshotDelay < 0 || s.ScreenshotDelay > 30000 {
			return errors.New("screenshot delay must be between 0 and 30000 ms")
		}
		return ValidAccepted(s.AcceptedStatusCodes)
	})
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

	wsURL, stop, err := browserEndpoint(ctx, s, env)
	if err != nil {
		return fail("%s", err)
	}
	defer stop()

	c, err := cdpDial(ctx, wsURL)
	if err != nil {
		return fail("browser: %s", err)
	}
	defer c.close()
	return browserVisit(ctx, c, s)
}

// browserEndpoint is the DevTools browser WebSocket address to use, and a
// function releasing the browser.
func browserEndpoint(ctx context.Context, s *Spec, env *Env) (string, func(), error) {
	if s.RemoteBrowser != "" {
		u, err := url.Parse(s.RemoteBrowser)
		if err != nil {
			return "", nil, errors.New("the remote browser address is not a URL")
		}
		switch u.Scheme {
		case "ws", "wss":
			return s.RemoteBrowser, func() {}, nil
		case "http", "https":
			ws, err := browserVersionEndpoint(ctx, u)
			return ws, func() {}, err
		}
		return "", nil, errors.New("the remote browser address must be ws://, wss://, http:// or https://")
	}
	if env.Chromium == "" {
		return "", nil, errors.New("no browser: set a remote browser or install Chromium on this server")
	}
	return launchChromium(ctx, env.Chromium)
}

// browserVersionEndpoint asks a DevTools HTTP endpoint (/json/version) for
// its browser WebSocket address. The base's query (a token) is kept.
func browserVersionEndpoint(ctx context.Context, base *url.URL) (string, error) {
	u := *base
	u.Path = strings.TrimSuffix(u.Path, "/") + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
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
// returns its DevTools address. The stop function kills the browser with
// all its child processes and removes the profile.
func launchChromium(ctx context.Context, exe string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "wemanageit-chromium-")
	if err != nil {
		return "", nil, fmt.Errorf("browser profile: %v", err)
	}
	args := []string{"--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + dir,
		"--no-first-run", "--no-default-browser-check", "--disable-gpu"}
	// Chromium refuses to start its sandbox as root; a root service has
	// no other choice than running without it.
	if os.Geteuid() == 0 {
		args = append(args, "--no-sandbox")
	}
	args = append(args, "about:blank")
	cmd := exec.Command(exe, args...)
	browserProcGroup(cmd)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return "", nil, fmt.Errorf("start Chromium: %v", err)
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			browserKill(cmd)
			cmd.Wait()
			os.RemoveAll(dir)
		})
	}

	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderr)
		sent := false
		var last string
		for sc.Scan() {
			if ws, ok := devToolsEndpoint(sc.Text()); ok && !sent {
				found <- ws
				sent = true
			} else if !sent && strings.TrimSpace(sc.Text()) != "" {
				last = sc.Text()
			}
		}
		if !sent {
			found <- "!" + last
		}
		io.Copy(io.Discard, stderr)
	}()
	select {
	case ws := <-found:
		if rest, failed := strings.CutPrefix(ws, "!"); failed {
			stop()
			if rest == "" {
				rest = "it exited"
			}
			return "", nil, fmt.Errorf("Chromium did not start: %s", browserTrim(rest, 200))
		}
		return ws, stop, nil
	case <-ctx.Done():
		stop()
		return "", nil, errors.New("Chromium did not start in time")
	}
}

// devToolsEndpoint finds the browser address Chromium prints on stderr:
// "DevTools listening on ws://127.0.0.1:port/devtools/browser/id".
func devToolsEndpoint(line string) (string, bool) {
	_, after, ok := strings.Cut(line, "DevTools listening on ")
	if !ok {
		return "", false
	}
	ws := strings.TrimSpace(after)
	if !strings.HasPrefix(ws, "ws://") && !strings.HasPrefix(ws, "wss://") {
		return "", false
	}
	if i := strings.IndexAny(ws, " \t"); i >= 0 {
		ws = ws[:i]
	}
	return ws, true
}

func browserTrim(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "..."
}

// browserVisit opens a page on the browser, loads the URL and judges it.
func browserVisit(ctx context.Context, c *cdpConn, s *Spec) Result {
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &target); err != nil {
		return fail("browser: open page: %s", err)
	}
	defer func() {
		// The check's context may be over; closing the page must still
		// happen.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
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
	c.watch(sess, page.event)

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
			r = fail("keyword %q not found in %q", s.Keyword, httpExcerpt([]byte(html), 50))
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

// cdpConn is a Chrome DevTools Protocol connection with flattened
// sessions.
type cdpConn struct {
	ws     *websocket.Conn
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

func cdpDial(ctx context.Context, wsURL string) (*cdpConn, error) {
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("connect: %s", netErrText(err))
	}
	// Screenshots and large pages come back in one message.
	ws.SetReadLimit(64 << 20)
	c := &cdpConn{ws: ws, pending: map[int64]chan cdpMessage{},
		watchers: map[string]func(string, json.RawMessage){}, done: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *cdpConn) read() {
	ctx := context.Background()
	for {
		_, b, err := c.ws.Read(ctx)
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
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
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

func (c *cdpConn) close() {
	c.ws.Close(websocket.StatusNormalClosure, "")
}
