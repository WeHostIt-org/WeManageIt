package probe

// The connection to a browser, shared by everything that drives one: the
// DevTools protocol over a remote browser's WebSocket. What starts a
// browser on this server is in browser.go, which agents leave out.

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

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
	return localBrowser(ctx, env, flags...)
}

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

func browserTrim(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "..."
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

type cdpSecurity struct {
	SubjectName string   `json:"subjectName"`
	Issuer      string   `json:"issuer"`
	SanList     []string `json:"sanList"`
	ValidFrom   float64  `json:"validFrom"`
	ValidTo     float64  `json:"validTo"`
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

// cdpSendGrace is how long a message being written may take once the check's
// time is up.
const cdpSendGrace = time.Second

// send finishes a message it began when ctx ends meanwhile: the WebSocket
// drops the whole connection for a write cut short, and the page and its
// private window could then not be closed.
func (t *wsTransport) send(ctx context.Context, msg []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	wctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		late := time.NewTimer(cdpSendGrace)
		defer late.Stop()
		select {
		case <-late.C:
			cancel()
		case <-wctx.Done():
		}
	})
	defer stop()
	return t.ws.Write(wctx, websocket.MessageText, msg)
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
