package probe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// A browser journey's page never connects to anything itself. What a page
// may reach is decided here, outside the browser, where its scripts cannot
// get at it:
//
//   - A local Chromium knows one way out: a proxy of this process, which
//     lives as long as the run. It takes requests, tunnels (HTTPS and
//     WebSockets) and nothing else.
//   - A remote browser cannot reach such a proxy, so its window is given
//     one that leads nowhere, and Core makes the page's requests in its
//     place (Fetch.fulfillRequest). WebSockets and event streams do not
//     work there.
//
// Either way the host has to be on the journey's list, and every connection
// is checked against the address it really goes to, after the name is
// resolved, so a name that changes its address between two lookups gains
// nothing.

// journeyNowhere is a proxy no window can reach anything through.
const journeyNowhere = "http://127.0.0.1:1"

// journeyBrowserFlags keep a local Chromium on its proxy: loopback
// addresses included, no names resolved by itself, no QUIC, no peer
// connections around the proxy, and no traffic of its own.
func journeyBrowserFlags(proxy string) []string {
	return []string{"--proxy-server=" + proxy, "--proxy-bypass-list=<-loopback>",
		"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1", "--dns-prefetch-disable", "--disable-quic",
		"--webrtc-ip-handling-policy=disable_non_proxied_udp", "--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-default-apps"}
}

// pageNet is a page's way to the network.
type pageNet struct {
	spec  *Spec
	env   *Env
	hosts []string
	// proxy is the address windows are given.
	proxy string
	// local says the browser goes through the proxy; otherwise Core makes
	// the requests.
	local bool
	// refused hears of a host whose address may not be used.
	refused   func(host string)
	transport *http.Transport
	srv       *http.Server
	ctx       context.Context
	stop      context.CancelFunc
	slots     chan struct{}

	mu sync.Mutex
	// opened are the hosts the journey's own steps open; first is the
	// first of them.
	opened map[string]*dialGuard
	first  *dialGuard
	why    map[string]error
	bytes  int64
}

func newPageNet(ctx context.Context, s *Spec, env *Env, hosts []string, local bool) (*pageNet, error) {
	cfg, err := s.tlsConfig(env, "")
	if err != nil {
		return nil, err
	}
	n := &pageNet{spec: s, env: env, hosts: hosts, proxy: journeyNowhere, local: local, refused: func(string) {}, slots: make(chan struct{}, 8),
		opened: map[string]*dialGuard{}, why: map[string]error{}}
	n.ctx, n.stop = context.WithCancel(ctx)
	n.transport = &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) { return n.dial(ctx, addr) },
		TLSClientConfig: cfg, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 6, DisableCompression: local}
	if !local {
		return n, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		n.stop()
		return nil, fmt.Errorf("the page's proxy: %w", err)
	}
	n.proxy = "http://" + ln.Addr().String()
	quiet := log.New(io.Discard, "", 0)
	n.srv = &http.Server{Handler: http.HandlerFunc(n.serve), ErrorLog: quiet, BaseContext: func(net.Listener) context.Context { return n.ctx }}
	go n.srv.Serve(ln)
	return n, nil
}

// close ends every connection.
func (n *pageNet) close() {
	n.stop()
	if n.srv != nil {
		n.srv.Close()
	}
	n.transport.CloseIdleConnections()
}

// open tells that a step opens host. Like an HTTP journey's, such a request
// may go to a private address: whoever wrote the journey chose the host.
func (n *pageNet) open(host string) {
	host = strings.ToLower(strings.Trim(host, "[]"))
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.opened[host] == nil {
		n.opened[host] = &dialGuard{allowMetadata: n.spec.AllowMetadata}
	}
	if n.first == nil {
		n.first = n.opened[host]
	}
}

// guard is what connections to host are checked by. A host a step opens
// stays public once it was; one only the page asks for may be private only
// when the journey began at a private address or lists that very address.
func (n *pageNet) guard(host string) *dialGuard {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if _, err := netip.ParseAddr(host); err == nil {
		return &dialGuard{allowMetadata: n.spec.AllowMetadata}
	}
	n.mu.Lock()
	g, first := n.opened[host], n.first
	n.mu.Unlock()
	if g != nil {
		return g
	}
	g = &dialGuard{allowMetadata: n.spec.AllowMetadata, redirected: true}
	if first != nil {
		first.mu.Lock()
		g.dialed, g.public = first.dialed, first.public
		first.mu.Unlock()
	}
	return g
}

func (n *pageNet) dial(ctx context.Context, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	g := n.guard(host)
	c, err := n.env.dial(withGuard(ctx, g), n.spec.network("tcp"), addr)
	if err != nil {
		if blockedDial(err) {
			n.refused(host)
		}
		n.failed(host, err)
		return nil, err
	}
	g.redirect()
	return c, nil
}

func blockedDial(err error) bool {
	return errors.Is(err, errMetadata) || errors.Is(err, errPrivateRedirect)
}

func (n *pageNet) failed(host string, err error) {
	n.mu.Lock()
	n.why[strings.ToLower(host)] = err
	n.mu.Unlock()
}

// reason says why host could not be reached, or "".
func (n *pageNet) reason(host string) string {
	n.mu.Lock()
	err := n.why[strings.ToLower(host)]
	n.mu.Unlock()
	switch {
	case err == nil:
		return ""
	case blockedDial(err):
		return "the host leads to an address this journey may not reach"
	}
	return httpErrMessage(err)
}

// serve is the proxy a local browser goes through.
func (n *pageNet) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		n.tunnel(w, r)
		return
	}
	if r.URL.Scheme != "http" || !addressAllowed(n.hosts, r.URL) {
		http.Error(w, "This journey may not reach that host", http.StatusForbidden)
		return
	}
	(&httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.RawQuery, p.Out.Host = p.In.URL.RawQuery, p.In.Host
		},
		Transport: n.transport, FlushInterval: -1, ErrorLog: n.srv.ErrorLog,
		// The browser sees a connection that failed, not an answer.
		ErrorHandler: func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) },
	}).ServeHTTP(w, r)
}

func (n *pageNet) tunnel(w http.ResponseWriter, r *http.Request) {
	if !hostAllowed(n.hosts, r.Host) {
		http.Error(w, "This journey may not reach that host", http.StatusForbidden)
		return
	}
	up, err := n.dial(n.ctx, r.Host)
	if err != nil {
		http.Error(w, "The host cannot be reached", http.StatusBadGateway)
		return
	}
	defer up.Close()
	hj, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer down.Close()
	defer context.AfterFunc(n.ctx, func() { up.Close(); down.Close() })()
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, buf); done <- struct{}{} }()
	go func() { io.Copy(down, up); done <- struct{}{} }()
	<-done
}

// pausedRequest is a request the browser holds.
type pausedRequest struct {
	RequestID string `json:"requestId"`
	NetworkID string `json:"networkId"`
	Request   struct {
		URL         string            `json:"url"`
		Method      string            `json:"method"`
		Headers     map[string]string `json:"headers"`
		HasPostData bool              `json:"hasPostData"`
		PostData    string            `json:"postData"`
		Entries     []struct {
			Bytes string `json:"bytes"`
		} `json:"postDataEntries"`
	} `json:"request"`
}

// notForwarded are headers that belong to one connection, or that the
// transport sets itself.
var notForwarded = []string{"host", "connection", "accept-encoding", "proxy-connection", "keep-alive", "te", "trailer", "transfer-encoding", "upgrade", "content-length", "content-encoding", "alt-svc"}

// answer makes a held request in the browser's place. reason is Fetch's
// word for why it failed.
func (n *pageNet) answer(ctx context.Context, ev *pausedRequest) (reply map[string]any, resp *http.Response, reason string) {
	select {
	case n.slots <- struct{}{}:
		defer func() { <-n.slots }()
	case <-ctx.Done():
		return nil, nil, "TimedOut"
	}
	var body io.Reader
	if q := ev.Request; len(q.Entries) > 0 {
		var all []byte
		for _, e := range q.Entries {
			b, err := base64.StdEncoding.DecodeString(e.Bytes)
			if err != nil {
				return nil, nil, "Failed"
			}
			all = append(all, b...)
		}
		body = bytes.NewReader(all)
	} else if q.PostData != "" {
		body = strings.NewReader(q.PostData)
	}
	u, err := url.Parse(ev.Request.URL)
	if err != nil {
		return nil, nil, "Failed"
	}
	u.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, ev.Request.Method, u.String(), body)
	if err != nil {
		return nil, nil, "Failed"
	}
	for k, v := range ev.Request.Headers {
		if !slices.Contains(notForwarded, strings.ToLower(k)) {
			req.Header.Set(k, v)
		}
	}
	// Not a client: redirects go back to the browser, which asks again.
	resp, err = n.transport.RoundTrip(req)
	if err != nil {
		n.failed(u.Hostname(), err)
		return nil, nil, fetchReason(err)
	}
	defer resp.Body.Close()
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return nil, nil, "BlockedByClient"
	}
	b, err := io.ReadAll(&countedReader{n: n, r: resp.Body})
	if err != nil {
		n.failed(u.Hostname(), err)
		return nil, nil, fetchReason(err)
	}
	headers := []map[string]string{}
	for k, list := range resp.Header {
		if slices.Contains(notForwarded, strings.ToLower(k)) {
			continue
		}
		for _, v := range list {
			headers = append(headers, map[string]string{"name": k, "value": v})
		}
	}
	reply = map[string]any{"requestId": ev.RequestID, "responseCode": resp.StatusCode, "responseHeaders": headers}
	if len(b) > 0 {
		reply["body"] = base64.StdEncoding.EncodeToString(b)
	}
	return reply, resp, ""
}

var errPageTooLarge = errors.New("the page is too large")

// countedReader stops at what a page may load in one run.
type countedReader struct {
	n *pageNet
	r io.Reader
}

func (c *countedReader) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	c.n.mu.Lock()
	c.n.bytes += int64(k)
	over := c.n.bytes > journeyPageBytes
	c.n.mu.Unlock()
	if over {
		return 0, errPageTooLarge
	}
	return k, err
}

func fetchReason(err error) string {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case blockedDial(err) || errors.Is(err, errPageTooLarge):
		return "BlockedByClient"
	case errors.As(err, &dns):
		return "NameNotResolved"
	case isErrno(err, syscall.ECONNREFUSED, wsaConnRefused):
		return "ConnectionRefused"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		return "TimedOut"
	}
	return "Failed"
}

// paused answers a request the browser holds: a local one goes on to the
// proxy, a remote one gets Core's answer.
func (p *journeyPage) paused(ctx context.Context, sess string, params json.RawMessage) {
	var ev pausedRequest
	if json.Unmarshal(params, &ev) != nil || ev.RequestID == "" {
		return
	}
	fail := func(reason string) {
		_ = p.c.call(ctx, sess, "Fetch.failRequest", map[string]any{"requestId": ev.RequestID, "errorReason": reason}, nil)
	}
	if !p.allowed(ev.Request.URL) {
		fail("BlockedByClient")
		return
	}
	scheme, _, _ := strings.Cut(strings.ToLower(ev.Request.URL), ":")
	if p.net.local || scheme != "http" && scheme != "https" {
		_ = p.c.call(ctx, sess, "Fetch.continueRequest", map[string]any{"requestId": ev.RequestID}, nil)
		return
	}
	if q := &ev.Request; q.HasPostData && q.PostData == "" && len(q.Entries) == 0 {
		var v struct {
			PostData string `json:"postData"`
		}
		if p.c.call(ctx, sess, "Network.getRequestPostData", map[string]any{"requestId": ev.NetworkID}, &v) != nil {
			fail("Failed")
			return
		}
		q.PostData = v.PostData
	}
	reply, resp, reason := p.net.answer(ctx, &ev)
	if reason != "" {
		fail(reason)
		return
	}
	if resp.TLS != nil {
		p.mu.Lock()
		if p.cert == nil {
			p.cert = certOf(resp.TLS, p.net.transport.TLSClientConfig, resp.Request.URL.Hostname())
		}
		p.mu.Unlock()
	}
	_ = p.c.call(ctx, sess, "Fetch.fulfillRequest", reply, nil)
}
