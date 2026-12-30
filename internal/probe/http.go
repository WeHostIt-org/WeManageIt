package probe

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Azure/go-ntlmssp"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

func init() {
	Register("http", checkHTTP)
	Register("keyword", checkKeyword)
	RegisterValidator("http", validateHTTP)
	RegisterValidator("keyword", func(s *Spec) error {
		if err := validateHTTP(s); err != nil {
			return err
		}
		if s.Keyword == "" {
			return errors.New("keyword is required")
		}
		return nil
	})
}

const (
	httpUserAgent = "WeManageIt-Uptime/1"
	// httpBodyLimit bounds how much of a response body is read.
	httpBodyLimit = 1 << 20
	// httpCacheBustParam is Uptime Kuma's cache-busting query parameter.
	httpCacheBustParam = "uptime_kuma_cachebuster"
)

// HTTPMethods are the request methods an HTTP check may use.
var HTTPMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

// TLSAlerts are the alert names ExpectedTLSAlert accepts, by alert code.
var TLSAlerts = map[uint8]string{
	10: "unexpected_message", 20: "bad_record_mac", 22: "record_overflow",
	40: "handshake_failure", 42: "bad_certificate", 43: "unsupported_certificate",
	44: "certificate_revoked", 45: "certificate_expired", 46: "certificate_unknown",
	47: "illegal_parameter", 48: "unknown_ca", 49: "access_denied", 50: "decode_error",
	51: "decrypt_error", 70: "protocol_version", 71: "insufficient_security",
	80: "internal_error", 86: "inappropriate_fallback", 90: "user_canceled",
	109: "missing_extension", 110: "unsupported_extension", 112: "unrecognized_name",
	113: "bad_certificate_status_response", 115: "unknown_psk_identity",
	116: "certificate_required", 120: "no_application_protocol",
}

func validateHTTP(s *Spec) error {
	if err := httpNeedURL(s.URL, "http", "https"); err != nil {
		return err
	}
	if err := oneOf("method", strings.ToUpper(s.Method), HTTPMethods...); err != nil {
		return err
	}
	if err := oneOf("body encoding", s.BodyEncoding, "json", "form", "xml", "raw"); err != nil {
		return err
	}
	if err := ValidAccepted(s.AcceptedStatusCodes); err != nil {
		return err
	}
	if s.MaxRedirects != nil && *s.MaxRedirects < 0 {
		return errors.New("max redirects cannot be negative")
	}
	if s.ResponseMaxLength < 0 {
		return errors.New("response max length cannot be negative")
	}
	if a := s.ExpectedTLSAlert; a != "" && a != "none" {
		known := false
		for _, n := range TLSAlerts {
			known = known || n == a
		}
		if !known {
			return fmt.Errorf("unknown TLS alert %q", a)
		}
	}
	return validateHTTPExtras(s)
}

// validateHTTPExtras checks the settings shared with WebSocket checks:
// IP family, authentication and proxy.
func validateHTTPExtras(s *Spec) error {
	if err := oneOf("IP family", s.IPFamily, "4", "6"); err != nil {
		return err
	}
	if a := s.Auth; a != nil {
		if err := oneOf("authentication method", a.Method, "basic", "bearer", "ntlm", "oauth2-cc", "mtls"); err != nil {
			return err
		}
		switch a.Method {
		case "basic", "ntlm":
			if err := need("username", a.Username); err != nil {
				return err
			}
		case "bearer":
			if err := need("token", a.Token); err != nil {
				return err
			}
		case "oauth2-cc":
			if err := need("token URL", a.TokenURL, "client ID", a.ClientID); err != nil {
				return err
			}
			if err := httpNeedURL(a.TokenURL, "http", "https"); err != nil {
				return fmt.Errorf("token URL: %w", err)
			}
			if err := oneOf("client authentication", a.ClientAuthMode, "client_secret_basic", "client_secret_post"); err != nil {
				return err
			}
		case "mtls":
			if err := need("client certificate", a.TLSCert, "client key", a.TLSKey); err != nil {
				return err
			}
		}
	}
	if p := s.Proxy; p != nil {
		if err := oneOf("proxy protocol", p.Protocol, "http", "https", "socks4", "socks5", "socks5h"); err != nil {
			return err
		}
		if err := need("proxy protocol", p.Protocol, "proxy host", p.Host); err != nil {
			return err
		}
		if p.Port <= 0 || p.Port > 65535 {
			return errors.New("proxy port must be between 1 and 65535")
		}
	}
	return nil
}

// httpNeedURL checks raw is an absolute URL with one of the schemes and a host.
func httpNeedURL(raw string, schemes ...string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("URL: %v", err)
	}
	if !slices.Contains(schemes, strings.ToLower(u.Scheme)) || u.Host == "" {
		return fmt.Errorf("URL must start with %s://", strings.Join(schemes, ":// or "))
	}
	return nil
}

func checkHTTP(ctx context.Context, s *Spec, env *Env) Result {
	f := httpFetch(ctx, s, env)
	return f.finish(s, f.r)
}

func checkKeyword(ctx context.Context, s *Spec, env *Env) Result {
	f := httpFetch(ctx, s, env)
	if !f.passed {
		return f.finish(s, f.r)
	}
	found := strings.Contains(string(f.body), s.Keyword)
	var r Result
	switch {
	case found && !s.InvertKeyword:
		r = ok("%s, keyword %q found", f.r.Message, s.Keyword)
	case !found && s.InvertKeyword:
		r = ok("%s, keyword %q not found", f.r.Message, s.Keyword)
	case found:
		r = fail("keyword %q found", s.Keyword)
	default:
		// The response is not quoted: messages can be shown on status
		// pages. Saving error responses keeps it for the monitor's owners.
		r = fail("keyword %q not found", s.Keyword)
	}
	if !r.Up && s.RetryOnlyOnStatusCodeFailure {
		r.NoRetry = true
	}
	r.Cert = f.r.Cert
	return f.finish(s, r)
}

// httpFetched is one request's outcome.
type httpFetched struct {
	// r is the status verdict, with the certificate.
	r Result
	// passed is true when the status was accepted and the body read.
	passed bool
	body   []byte
}

// finish attaches the saved response to r when the monitor keeps them.
func (f *httpFetched) finish(s *Spec, r Result) Result {
	if f.body != nil && ((r.Up && s.SaveResponse) || (!r.Up && s.SaveErrorResponse)) {
		n := s.ResponseMaxLength
		if n <= 0 {
			n = 1024
		}
		n = min(n, 65536, len(f.body))
		r.Response = slices.Clone(f.body[:n])
	}
	return r
}

// httpFetch sends the monitor's request and judges the status code.
func httpFetch(ctx context.Context, s *Spec, env *Env) httpFetched {
	u, err := url.Parse(s.URL)
	if err != nil {
		return httpFetched{r: fail("bad URL: %v", err)}
	}
	if s.CacheBust {
		q := u.Query()
		q.Set(httpCacheBustParam, httpRandom(8))
		u.RawQuery = q.Encode()
	}
	ntlm := s.Auth != nil && s.Auth.Method == "ntlm"
	client, tlsCfg, err := httpClient(s, env, !ntlm)
	if err != nil {
		return httpFetched{r: fail("%v", err)}
	}
	defer client.CloseIdleConnections()
	req, err := httpRequest(ctx, s, u)
	if err != nil {
		return httpFetched{r: fail("%v", err)}
	}
	if err := httpAuthorize(ctx, s, env, req); err != nil {
		return httpFetched{r: fail("%v", err)}
	}
	if ntlm {
		// The handshake must stay on one HTTP/1.1 connection.
		client.Transport = httpNTLM{ntlmssp.Negotiator{RoundTripper: client.Transport, WorkstationName: s.Auth.Workstation}}
	}
	expectAlert := s.ExpectedTLSAlert != "" && s.ExpectedTLSAlert != "none"
	resp, err := client.Do(req)
	if expectAlert {
		if err == nil {
			cert := certOf(resp.TLS, tlsCfg, resp.Request.URL.Hostname())
			resp.Body.Close()
			r := fail("expected TLS alert %s, but the request succeeded", s.ExpectedTLSAlert)
			r.Cert = cert
			return httpFetched{r: r}
		}
		got := tlsAlertName(err)
		if got == s.ExpectedTLSAlert {
			return httpFetched{r: ok("TLS alert %s as expected", got)}
		}
		if got == "" {
			return httpFetched{r: fail("expected TLS alert %s: %s", s.ExpectedTLSAlert, httpErrMessage(err))}
		}
		return httpFetched{r: fail("TLS alert %s, expected %s", got, s.ExpectedTLSAlert)}
	}
	if err != nil {
		return httpFetched{r: fail("%s", httpErrMessage(err))}
	}
	defer resp.Body.Close()
	var f httpFetched
	f.r.Cert = certOf(resp.TLS, tlsCfg, resp.Request.URL.Hostname())
	f.body, err = io.ReadAll(io.LimitReader(resp.Body, httpBodyLimit))
	if f.body == nil {
		f.body = []byte{}
	}
	status := httpStatusText(resp)
	if limit := httpMaxRedirects(s); limit > 0 && httpIsRedirect(resp.StatusCode) && resp.Header.Get("Location") != "" {
		f.r.Message = fmt.Sprintf("stopped after %d redirects", limit)
		return f
	}
	if !AcceptedStatus(resp.StatusCode, s.AcceptedStatusCodes) {
		f.r.Message = "HTTP " + status
		return f
	}
	if err != nil {
		f.r.Message = "reading the response: " + httpErrMessage(err)
		return f
	}
	f.r.Up, f.r.Message, f.passed = true, status, true
	return f
}

func httpIsRedirect(code int) bool {
	switch code {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}

func httpMaxRedirects(s *Spec) int {
	if s.MaxRedirects == nil {
		return 10
	}
	return *s.MaxRedirects
}

// httpStatusText is "200 OK", using the server's reason when Go has none.
func httpStatusText(resp *http.Response) string {
	if t := http.StatusText(resp.StatusCode); t != "" {
		return fmt.Sprintf("%d %s", resp.StatusCode, t)
	}
	if resp.Status != "" {
		return resp.Status
	}
	return fmt.Sprint(resp.StatusCode)
}

// httpClient is a client for the spec's request: its TLS settings, IP
// family, proxy and redirect limit. The TLS config is returned for
// certificate checks. Redirects past the limit return the redirect itself.
//
// Every connection is checked where it is dialed, against the address it
// resolved to: cloud metadata endpoints are refused unless the monitor
// allows them, and once a request starting at a public address follows a
// redirect, it may not reach a private one. Through a proxy, which resolves
// names itself, redirects to literal addresses are checked the same way.
func httpClient(s *Spec, env *Env, http2 bool) (*http.Client, *tls.Config, error) {
	cfg, err := s.tlsConfig(env, "")
	if err != nil {
		return nil, nil, err
	}
	g := guardFor(s)
	proxied := s.Proxy != nil
	tr := &http.Transport{
		Proxy:               httpProxyFunc(s),
		DialContext:         httpDialer(s, env, g),
		TLSClientConfig:     cfg,
		ForceAttemptHTTP2:   http2,
		MaxIdleConnsPerHost: 1,
		IdleConnTimeout:     time.Second,
	}
	limit := httpMaxRedirects(s)
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > limit {
				return http.ErrUseLastResponse
			}
			if proxied && len(via) == 1 {
				// The first hop's address, so a public start is known.
				_ = g.checkHost(via[0].URL.Hostname())
			}
			g.redirect()
			if err := g.allowed(req.URL.Hostname()); err != nil {
				return err
			}
			if proxied {
				return g.checkHost(req.URL.Hostname())
			}
			return nil
		},
	}
	return client, cfg, nil
}

// httpNTLM lets the client close the wrapped transport's connections.
type httpNTLM struct{ ntlmssp.Negotiator }

func (n httpNTLM) CloseIdleConnections() {
	if c, ok := n.RoundTripper.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// httpRequest builds the request with the spec's method, headers and body.
func httpRequest(ctx context.Context, s *Spec, u *url.URL) (*http.Request, error) {
	method := strings.ToUpper(s.Method)
	if method == "" {
		method = http.MethodGet
	}
	body, ctype := s.Body, ""
	if body != "" {
		switch s.BodyEncoding {
		case "", "json":
			ctype = "application/json"
		case "form":
			ctype = "application/x-www-form-urlencoded"
			body = httpFormBody(body)
		case "xml":
			ctype = "text/xml; charset=utf-8"
		}
	}
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, fmt.Errorf("bad request: %v", err)
	}
	req.Header.Set("User-Agent", httpUserAgent)
	req.Header.Set("Accept", "*/*")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range s.Headers {
		if strings.EqualFold(k, "host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	return req, nil
}

// httpFormBody encodes a JSON object body as a form; other bodies are sent as
// they are.
func httpFormBody(body string) string {
	var m map[string]any
	if json.Unmarshal([]byte(body), &m) != nil {
		return body
	}
	v := url.Values{}
	for k, x := range m {
		if str, isStr := x.(string); isStr {
			v.Set(k, str)
		} else {
			b, _ := json.Marshal(x)
			v.Set(k, string(b))
		}
	}
	return v.Encode()
}

// httpAuthorize adds the spec's credentials to req. NTLM sets them as basic
// credentials that the negotiator turns into an NTLM handshake.
func httpAuthorize(ctx context.Context, s *Spec, env *Env, req *http.Request) error {
	a := s.Auth
	if a == nil {
		return nil
	}
	switch a.Method {
	case "basic":
		req.SetBasicAuth(a.Username, a.Password)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+a.Token)
	case "ntlm":
		user := a.Username
		if a.Domain != "" && !strings.ContainsAny(user, `\@`) {
			user = a.Domain + `\` + user
		}
		req.SetBasicAuth(user, a.Password)
	case "oauth2-cc":
		tok, err := oauthToken(ctx, s, env)
		if err != nil {
			return err
		}
		tok.SetAuthHeader(req)
	}
	return nil
}

var oauthCache = struct {
	sync.Mutex
	m map[string]*oauth2.Token
}{m: map[string]*oauth2.Token{}}

// oauthToken fetches a client-credentials token, reusing a cached one until
// it expires.
func oauthToken(ctx context.Context, s *Spec, env *Env) (*oauth2.Token, error) {
	a := s.Auth
	h := sha256.Sum256([]byte(strings.Join([]string{a.TokenURL, a.ClientID, a.ClientSecret, a.Scopes, a.Audience, a.ClientAuthMode}, "\x00")))
	key := hex.EncodeToString(h[:])
	oauthCache.Lock()
	tok := oauthCache.m[key]
	oauthCache.Unlock()
	if tok.Valid() {
		return tok, nil
	}
	cfg := clientcredentials.Config{
		ClientID:     a.ClientID,
		ClientSecret: a.ClientSecret,
		TokenURL:     a.TokenURL,
		Scopes:       strings.FieldsFunc(a.Scopes, func(r rune) bool { return r == ',' || r == ' ' }),
		AuthStyle:    oauth2.AuthStyleInHeader,
	}
	if a.ClientAuthMode == "client_secret_post" {
		cfg.AuthStyle = oauth2.AuthStyleInParams
	}
	if a.Audience != "" {
		cfg.EndpointParams = url.Values{"audience": {a.Audience}}
	}
	client, _, err := httpClient(s, env, true)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	tok, err = cfg.Token(context.WithValue(ctx, oauth2.HTTPClient, client))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			msg := re.ErrorCode
			if msg == "" && re.Response != nil {
				msg = re.Response.Status
			}
			return nil, fmt.Errorf("OAuth2 token request failed: %s", msg)
		}
		return nil, fmt.Errorf("OAuth2 token request failed: %s", httpErrMessage(err))
	}
	oauthCache.Lock()
	for k, t := range oauthCache.m {
		if !t.Valid() {
			delete(oauthCache.m, k)
		}
	}
	oauthCache.m[key] = tok
	oauthCache.Unlock()
	return tok, nil
}

// tlsAlertName is the name of the TLS alert the server sent, found in err,
// or "".
func tlsAlertName(err error) string {
	// crypto/tls reports a received alert as a net.OpError "remote error"
	// around its unexported uint8 alert type.
	var op *net.OpError
	for e := err; e != nil && errors.As(e, &op); e = op.Err {
		if op.Op != "remote error" || op.Err == nil {
			continue
		}
		if v := reflect.ValueOf(op.Err); v.Kind() == reflect.Uint8 {
			if n, ok := TLSAlerts[uint8(v.Uint())]; ok {
				return n
			}
			return fmt.Sprintf("alert_%d", v.Uint())
		}
	}
	return ""
}

// httpErrMessage is a short operator-facing reason for a request error.
func httpErrMessage(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var dns *net.DNSError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case isErrno(err, syscall.ECONNREFUSED, wsaConnRefused):
		return "connection refused"
	case isErrno(err, syscall.ECONNRESET, wsaConnReset):
		return "connection reset"
	case errors.As(err, &dns):
		if dns.IsNotFound {
			return "host " + dns.Name + " not found"
		}
		return "DNS lookup failed: " + dns.Err
	}
	if a := tlsAlertName(err); a != "" {
		return "TLS alert " + a
	}
	var cv *tls.CertificateVerificationError
	if errors.As(err, &cv) {
		return "certificate error: " + cv.Err.Error()
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err.Error()
	}
	return err.Error()
}

// httpRandom is n random bytes in hex.
func httpRandom(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
