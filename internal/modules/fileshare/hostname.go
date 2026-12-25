package fileshare

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

// The File Share hostname (design §10.4): an administrator enters a name,
// proves it (a TXT record _wemanageit-files.<name> holding the token, and
// the name reaching this Core, which answers the token at
// /.well-known/wemanageit-files/<token>), and Core then serves only the
// File Share page, its API, links and WebDAV there (FileHosts), with a
// certificate from the certificates module.

const (
	wellKnownFiles = "/.well-known/wemanageit-files/"
	wellKnownACME  = "/.well-known/acme-challenge/"
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// normalizeHost checks a host name and returns it in lower-case ASCII.
func normalizeHost(raw string) (string, error) {
	h := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	switch {
	case h == "":
		return "", errors.New("Give a host name, such as files.example.com")
	case strings.Contains(h, "*"):
		return "", errors.New("Wildcard names are not supported")
	case net.ParseIP(strings.Trim(h, "[]")) != nil:
		return "", errors.New("Give a DNS name, not an IP address")
	case strings.ContainsAny(h, "/:@ \\?#[]"):
		return "", errors.New("Give the name only, without a scheme, port or path")
	}
	a, err := idna.Lookup.ToASCII(h)
	if err != nil {
		return "", fmt.Errorf("%q is not a valid DNS name", raw)
	}
	a = strings.ToLower(a)
	labels := strings.Split(a, ".")
	if len(a) > 253 || len(labels) < 2 {
		return "", errors.New("Give a full name with at least one dot, such as files.example.com")
	}
	for _, l := range labels {
		if !dnsLabel.MatchString(l) {
			return "", fmt.Errorf("%q is not a valid DNS name", raw)
		}
	}
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", errors.New("Give a DNS name, not an IP address")
	}
	return a, nil
}

// requestHostName is a request's host without port, lower case.
func requestHostName(host string) string {
	if strings.HasPrefix(host, "[") {
		return ""
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// sameSite reports whether two names share a registrable domain, so
// cookies and requests between them count as same-site.
func sameSite(a, b string) bool {
	ea, err1 := publicsuffix.EffectiveTLDPlusOne(a)
	eb, err2 := publicsuffix.EffectiveTLDPlusOne(b)
	return err1 == nil && err2 == nil && ea == eb
}

// HostCheck is the last verification of the hostname.
type HostCheck struct {
	TXT     bool      `json:"txt"`
	Routing bool      `json:"routing"`
	Error   string    `json:"error,omitempty"`
	At      time.Time `json:"at"`
}

// HostCertificate is the hostname's certificate as Core knows it.
type HostCertificate struct {
	Mode     string     `json:"mode"`
	State    string     `json:"state"`
	Error    string     `json:"error,omitempty"`
	NotAfter *time.Time `json:"notAfter,omitempty"`
}

// fileHosts caches the verified hostname and token for FileHosts.
type fileHosts struct {
	mu     sync.RWMutex
	host   string
	token  string
	state  string
	at     time.Time
	pushed string
	sent   bool
}

func (m *Module) hostState(ctx context.Context, fresh bool) (host, token, state string) {
	h := &m.hosts
	h.mu.RLock()
	host, token, state, at := h.host, h.token, h.state, h.at
	h.mu.RUnlock()
	if !fresh && time.Since(at) < 15*time.Second {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := m.DB.QueryRow(ctx, `SELECT hostname,token,state FROM file_page_settings`).Scan(&host, &token, &state); err != nil {
		return
	}
	h.mu.Lock()
	h.host, h.token, h.state, h.at = host, token, state, time.Now()
	h.mu.Unlock()
	return
}

// syncHostname tells the certificates module about a verified hostname;
// every Core runs it (RunListeners), as each serves the name.
func (m *Module) syncHostname(ctx context.Context) {
	host, _, state := m.hostState(ctx, true)
	want := ""
	if state == "verified" {
		want = host
	}
	h := &m.hosts
	h.mu.Lock()
	push := !h.sent || h.pushed != want
	h.pushed, h.sent = want, true
	h.mu.Unlock()
	if push && m.SetHostname != nil {
		m.SetHostname(want)
	}
}

// FileHosts serves the File Share hostname: the File Share page and its
// API, sign-in, links, WebDAV, the page's assets and the two well-known
// paths; everything else (the main app, /api/, agents, SCIM, webhooks) is
// not found there. Other hosts go to next unchanged.
func (m *Module) FileHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := requestHostName(r.Host)
		if name == "" || !strings.Contains(name, ".") {
			next.ServeHTTP(w, r)
			return
		}
		host, token, state := m.hostState(r.Context(), false)
		if host == "" || name != host || state == "none" {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		if tok, ok := strings.CutPrefix(p, wellKnownFiles); ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			if token != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(token)) == 1 {
				_, _ = io.WriteString(w, token)
				return
			}
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(p, wellKnownACME) {
			next.ServeHTTP(w, r)
			return
		}
		if state != "verified" {
			http.NotFound(w, r)
			return
		}
		if p == "/" || p == "" {
			http.Redirect(w, r, "/files/", http.StatusFound)
			return
		}
		if fileHostPath(r.Method, p) {
			next.ServeHTTP(w, r)
			return
		}
		platform.Error(w, 404, "Not found")
	})
}

// fileHostPath reports whether a path answers on the File Share hostname.
func fileHostPath(method, p string) bool {
	for _, prefix := range []string{"/files/", "/files-api/", "/s/", "/dav/", "/assets/", "/icons/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	switch p {
	case "/files", "/dav", "/robots.txt", "/favicon.ico":
		return true
	case "/api/auth/login", "/api/auth/logout":
		return method == "POST"
	}
	return false
}

// newHostToken is a hostname's proof token.
func newHostToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "wmi-files-" + hex.EncodeToString(b)
}

// HostResolver looks up TXT records; tests replace it.
var HostResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
} = net.DefaultResolver

// HostProofDial dials for the routing proof; tests replace it.
var HostProofDial = netguard.Guard(&net.Dialer{Timeout: 5 * time.Second}).DialContext

// checkHostname checks the TXT record and that the name reaches this Core.
func (m *Module) checkHostname(ctx context.Context, host, token string) HostCheck {
	c := HostCheck{At: time.Now().UTC()}
	tctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	list, err := HostResolver.LookupTXT(tctx, "_wemanageit-files."+host)
	cancel()
	if err == nil {
		for _, v := range list {
			if strings.TrimSpace(v) == token {
				c.TXT = true
			}
		}
	}
	var routeErr error
	for _, scheme := range []string{"https", "http"} {
		if routeErr = proveHost(ctx, scheme, host, token); routeErr == nil {
			c.Routing = true
			break
		}
	}
	switch {
	case !c.TXT && err != nil:
		c.Error = "No TXT record _wemanageit-files." + host + " was found"
	case !c.TXT:
		c.Error = "The TXT record _wemanageit-files." + host + " does not hold the token"
	case !c.Routing:
		c.Error = "The name does not reach this Core: " + routeErr.Error()
	}
	return c
}

// proveHost fetches the token from the name, following up to three
// redirects on the same name (the certificate is not checked: the token
// is public).
func proveHost(ctx context.Context, scheme, host, token string) error {
	tr := &http.Transport{Proxy: nil, DialContext: HostProofDial, TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host},
		DisableKeepAlives: true, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return errors.New("more than 3 redirects")
		}
		if !strings.EqualFold(req.URL.Hostname(), host) {
			return fmt.Errorf("redirected to another host (%s)", req.URL.Hostname())
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", scheme+"://"+host+wellKnownFiles+url.PathEscape(token), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "WeManageIt File Share hostname check")
	res, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode != 200 || strings.TrimSpace(string(body)) != token {
		return fmt.Errorf("answered HTTP %d without the token", res.StatusCode)
	}
	return nil
}

// checkNewHostname refuses a name Core or a status page already uses, and
// a name same-site with Core unless confirmed.
func (m *Module) checkNewHostname(ctx context.Context, host string, confirmSameSite bool) error {
	if m.CoreNames != nil && slices.Contains(m.CoreNames(), host) {
		return errors.New("That is one of Core's own names; give a separate name for the File Share page")
	}
	var used bool
	_ = m.DB.QueryRow(ctx, `SELECT to_regclass('uptime_domains') IS NOT NULL AND EXISTS(SELECT 1 FROM uptime_domains WHERE hostname=$1)`, host).Scan(&used)
	if used {
		return errors.New("A status page uses that name")
	}
	if m.HostTaken != nil && m.HostTaken(ctx, host) {
		return errors.New("A public Docs site uses that name")
	}
	if m.PublicURL != nil {
		if u, err := url.Parse(m.PublicURL(ctx)); err == nil && u.Hostname() != "" && sameSite(host, strings.ToLower(u.Hostname())) && !confirmSameSite {
			return &sameSiteError{core: u.Hostname()}
		}
	}
	return nil
}

type sameSiteError struct{ core string }

func (e *sameSiteError) Error() string {
	return "The name is on the same site as Core (" + e.core + "): pages there could send requests that count as same-site to Core. Tick Same Site As Core to use it anyway"
}

// verifyHostname is POST /api/file-page/domain/verify.
func (m *Module) verifyHostname(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	var host, token string
	if err := m.DB.QueryRow(ctx, `SELECT hostname,token FROM file_page_settings`).Scan(&host, &token); err != nil {
		fail(w, err)
		return
	}
	if host == "" {
		platform.Error(w, 409, "Set a hostname first")
		return
	}
	c := m.checkHostname(ctx, host, token)
	state := "failed"
	if c.TXT && c.Routing {
		state = "verified"
	}
	if _, err := m.DB.Exec(ctx, `UPDATE file_page_settings SET state=CASE WHEN $1='verified' OR state<>'verified' THEN $1 ELSE state END,checked_at=now(),
 check_txt=$2,check_routing=$3,check_error=$4,verified_at=CASE WHEN $1='verified' AND state<>'verified' THEN now() ELSE verified_at END WHERE hostname=$5`,
		state, c.TXT, c.Routing, c.Error, host); err != nil {
		fail(w, err)
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "fileshare.hostname.verify", host, map[bool]string{true: "success", false: "failed"}[state == "verified"],
		map[string]any{"txt": c.TXT, "routing": c.Routing}))
	m.hostState(ctx, true)
	m.syncHostname(ctx)
	p, err := m.filePage(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	if state != "verified" {
		slog.WarnContext(ctx, "File Sharing: hostname not verified", "hostname", host, "check_error", c.Error, "request_id", platform.RequestID(r.Context()))
	}
	platform.JSON(w, 200, p)
}
