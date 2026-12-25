package webviews

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"wemanageit/internal/netguard"
	"wemanageit/internal/probe"
)

// Probe is what Core learns about a page from its own network: whether it
// answers, whether it allows being framed by WeManageIt, and its title and
// icon. The browser's network can differ, so it is advice, not a verdict.
type Probe struct {
	Reachable bool   `json:"reachable"`
	Status    int    `json:"status"`
	FinalURL  string `json:"finalUrl"`
	Title     string `json:"title"`
	// Icon is the page's icon as a data: URI, so it shows without loading
	// anything from the page's site.
	Icon string `json:"icon"`
	// Framing is allowed, refused or unknown; Reason says why in words.
	Framing string `json:"framing"`
	Reason  string `json:"reason"`
	Error   string `json:"error,omitempty"`
}

// checkURL validates an address to embed: http or https, a host, no
// credentials and no control characters.
func checkURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || !utf8.ValidString(raw) {
		return nil, errors.New("Enter a web address of up to 2048 characters")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return nil, errors.New("Web addresses cannot contain spaces or control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("Use an http:// or https:// address, such as https://grafana.example.com")
	}
	if u.User != nil {
		return nil, errors.New("Leave user names and passwords out of the address; sign in inside the page instead")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("Use a port from 1 to 65535")
		}
	}
	return u, nil
}

// errBlockedAddress refuses addresses Core must never fetch on someone's
// behalf: its own loopback, link-local and cloud metadata addresses, and
// unspecified or multicast ones. Private networks stay reachable, since
// that is where self-hosted apps live.
var errBlockedAddress = errors.New("Core does not check pages on loopback, link-local or metadata addresses")

func blockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.Equal(net.ParseIP("fd00:ec2::254")) || ip.Equal(net.ParseIP("100.100.100.200"))
}

// guard checks the address a connection is about to use, after DNS, so a
// name cannot resolve to a blocked address.
func guard(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || blockedIP(ip) {
		return errBlockedAddress
	}
	return nil
}

// errPrivateAddress refuses private addresses for people who may not
// reach them through Core (audit 2026-11 M-13).
var errPrivateAddress = errors.New("Core checks pages on private networks only for administrators, or for hosts the embed policy lists")

// privateKey marks a request whose connections may reach private networks.
type privateKey struct{}

// client fetches probed pages; Guard, when set, replaces the address check
// (tests use loopback servers). Private networks are reached only when the
// request's context allows it (policy.private), and every redirect is
// checked against the embed policy again.
func (m *Module) client(p policy) *http.Client {
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		allow := ctx.Value(privateKey{}) == true
		check := func(n, a string, c syscall.RawConn) error {
			if m.Guard != nil {
				return m.Guard(n, a, c)
			}
			if err := guard(n, a, c); err != nil {
				return err
			}
			host, _, _ := net.SplitHostPort(a)
			if ip, err := netip.ParseAddr(host); err == nil && !allow && probe.IsPrivate(ip) {
				return errPrivateAddress
			}
			return nil
		}
		return netguard.Guard(&net.Dialer{Timeout: 4 * time.Second, Control: check}).DialContext(ctx, network, address)
	}
	transport := &http.Transport{
		DialContext:            dial,
		TLSHandshakeTimeout:    4 * time.Second,
		ResponseHeaderTimeout:  6 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 {
				return errors.New("The page redirects too many times")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("The page redirects away from the web")
			}
			if why := p.allows(req.URL); why != "" {
				return errors.New("The page redirects to an address the embed policy refuses: " + why)
			}
			*req = *req.WithContext(context.WithValue(req.Context(), privateKey{}, p.private(req.URL)))
			return nil
		},
	}
}

var (
	titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	linkTag  = regexp.MustCompile(`(?is)<link\s[^>]*>`)
	attr     = regexp.MustCompile(`(?is)([a-z-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	spaces   = regexp.MustCompile(`\s+`)
)

func attributes(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range attr.FindAllStringSubmatch(tag, -1) {
		out[strings.ToLower(m[1])] = html.UnescapeString(m[2] + m[3] + m[4])
	}
	return out
}

// pageTitle reads a document's title, collapsed to one line.
func pageTitle(doc string) string {
	m := titleTag.FindStringSubmatch(doc)
	if m == nil {
		return ""
	}
	t := strings.TrimSpace(spaces.ReplaceAllString(html.UnescapeString(m[1]), " "))
	if utf8.RuneCountInString(t) > 120 {
		t = string([]rune(t)[:119]) + "…"
	}
	return t
}

// iconHref picks a page's icon link: an icon, then a shortcut icon, then an
// Apple touch icon; empty when the page names none.
func iconHref(doc string) string {
	best, rank := "", 0
	for _, tag := range linkTag.FindAllString(doc, -1) {
		a := attributes(tag)
		rel := " " + strings.ToLower(a["rel"]) + " "
		r := 0
		switch {
		case strings.Contains(rel, " icon ") && !strings.Contains(rel, "mask"):
			r = 3
		case strings.Contains(rel, "apple-touch-icon"):
			r = 1
		}
		if r > rank && a["href"] != "" && !strings.HasPrefix(strings.ToLower(a["href"]), "data:") {
			best, rank = a["href"], r
		}
	}
	return best
}

var iconTypes = map[string]bool{"image/png": true, "image/x-icon": true, "image/vnd.microsoft.icon": true, "image/svg+xml": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// maxIcon is the largest icon kept, before base64.
const maxIcon = 48 << 10

// validIcon accepts a data: URI of an image type that is safe in an img
// element, of at most maxIcon bytes.
func validIcon(s string) bool {
	if s == "" {
		return true
	}
	kind, data, ok := strings.Cut(strings.TrimPrefix(s, "data:"), ";base64,")
	if !strings.HasPrefix(s, "data:") || !ok || !iconTypes[kind] || base64.StdEncoding.DecodedLen(len(data)) > maxIcon+3 {
		return false
	}
	_, err := base64.StdEncoding.DecodeString(data)
	return err == nil
}

// framing decides whether a response lets origin frame it. A CSP
// frame-ancestors directive wins over X-Frame-Options, as in browsers.
func framing(h http.Header, page *url.URL, origin string) (verdict, reason string) {
	for _, policy := range h.Values("Content-Security-Policy") {
		for _, directive := range strings.Split(policy, ";") {
			fields := strings.Fields(directive)
			if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
				continue
			}
			sources := fields[1:]
			if ancestorsAllow(sources, page, origin) {
				return "allowed", "Its Content-Security-Policy allows WeManageIt to frame it"
			}
			if len(sources) == 0 || (len(sources) == 1 && sources[0] == "'none'") {
				return "refused", "Its Content-Security-Policy says frame-ancestors 'none'"
			}
			return "refused", "Its Content-Security-Policy only allows framing by " + strings.Join(sources, " ")
		}
	}
	switch xfo := strings.ToUpper(strings.TrimSpace(h.Get("X-Frame-Options"))); {
	case xfo == "DENY":
		return "refused", "It sends X-Frame-Options: DENY"
	case xfo == "SAMEORIGIN":
		if o, err := url.Parse(origin); err == nil && sameOrigin(o, page) {
			return "allowed", "It allows framing by its own origin, which is WeManageIt's"
		}
		return "refused", "It sends X-Frame-Options: SAMEORIGIN"
	}
	return "allowed", "It sends no framing restrictions"
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// ancestorsAllow matches origin against frame-ancestors sources: *, 'self',
// schemes (https:) and hosts with an optional scheme, *. prefix and port.
func ancestorsAllow(sources []string, page *url.URL, origin string) bool {
	o, err := url.Parse(origin)
	if err != nil || o.Host == "" {
		return false
	}
	for _, s := range sources {
		s = strings.ToLower(strings.Trim(s, `"`))
		switch {
		case s == "*":
			if o.Scheme == "http" || o.Scheme == "https" {
				return true
			}
		case s == "'self'":
			if sameOrigin(o, page) {
				return true
			}
		case strings.HasSuffix(s, ":") && !strings.Contains(s, "/"):
			if strings.TrimSuffix(s, ":") == o.Scheme || (s == "http:" && o.Scheme == "https") {
				return true
			}
		case !strings.HasPrefix(s, "'"):
			scheme, rest, found := strings.Cut(s, "://")
			if !found {
				scheme, rest = "", s
			}
			if scheme != "" && scheme != o.Scheme && !(scheme == "http" && o.Scheme == "https") {
				continue
			}
			rest, _, _ = strings.Cut(rest, "/")
			host, port, err := net.SplitHostPort(rest)
			if err != nil {
				host, port = rest, ""
			}
			if port != "" && port != "*" && port != effectivePort(o) {
				continue
			}
			if port == "" && o.Port() != "" && o.Port() != effectivePort(&url.URL{Scheme: o.Scheme}) {
				continue
			}
			name := strings.ToLower(o.Hostname())
			if after, ok := strings.CutPrefix(host, "*."); ok {
				if strings.HasSuffix(name, "."+after) {
					return true
				}
			} else if host == name {
				return true
			}
		}
	}
	return false
}

// probe fetches a page as Core sees it.
func (m *Module) probe(ctx context.Context, page *url.URL, origin string, p policy) Probe {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, privateKey{}, p.private(page))
	out := Probe{Framing: "unknown"}
	c := m.client(p)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, page.String(), nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5")
	req.Header.Set("User-Agent", "WeManageIt web view check")
	res, err := c.Do(req)
	if err != nil {
		out.Error = describe(err)
		out.Reason = "Core could not reach it: " + out.Error + ". Your browser may still reach it."
		return out
	}
	defer res.Body.Close()
	out.Reachable, out.Status, out.FinalURL = true, res.StatusCode, res.Request.URL.String()
	out.Framing, out.Reason = framing(res.Header, res.Request.URL, origin)
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if media == "text/html" || media == "application/xhtml+xml" {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 512<<10))
		doc := string(b)
		if i := strings.Index(strings.ToLower(doc), "</head>"); i >= 0 {
			doc = doc[:i]
		}
		out.Title = pageTitle(doc)
		if href := iconHref(doc); href != "" {
			if ref, err := res.Request.URL.Parse(href); err == nil {
				out.Icon = m.icon(ctx, c, ref)
			}
		}
	}
	if out.Icon == "" {
		ref := &url.URL{Scheme: res.Request.URL.Scheme, Host: res.Request.URL.Host, Path: "/favicon.ico"}
		out.Icon = m.icon(ctx, c, ref)
	}
	return out
}

// icon fetches an image and returns it as a data: URI, or "".
func (m *Module) icon(ctx context.Context, c *http.Client, ref *url.URL) string {
	if ref.Scheme != "http" && ref.Scheme != "https" {
		return ""
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ref.String(), nil)
	req.Header.Set("Accept", "image/*")
	res, err := c.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	b, _ := io.ReadAll(io.LimitReader(res.Body, maxIcon+1))
	if res.StatusCode != 200 || len(b) == 0 || len(b) > maxIcon {
		return ""
	}
	if !iconTypes[media] {
		// Servers often send favicons as octet streams.
		sniffed := http.DetectContentType(b)
		switch {
		case strings.HasPrefix(sniffed, "image/") && iconTypes[sniffed]:
			media = sniffed
		case len(b) > 4 && b[0] == 0 && b[1] == 0 && b[2] == 1 && b[3] == 0:
			media = "image/x-icon"
		default:
			return ""
		}
	}
	return "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// describe says why a fetch failed, without Go's wrapping.
func describe(err error) string {
	var dns *net.DNSError
	var unknownCA x509.UnknownAuthorityError
	var hostname x509.HostnameError
	switch {
	case errors.Is(err, errBlockedAddress):
		return errBlockedAddress.Error()
	case errors.As(err, &unknownCA):
		return "its certificate is not trusted by Core"
	case errors.As(err, &hostname):
		return "its certificate is for another name"
	case errors.As(err, &dns):
		return "its name does not resolve from Core"
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout"):
		return "it did not answer within 10 seconds"
	case strings.Contains(err.Error(), "connection refused"):
		return "the connection was refused"
	case strings.Contains(err.Error(), "redirects"):
		var u *url.Error
		if errors.As(err, &u) {
			return u.Err.Error()
		}
	}
	return "the connection failed"
}
