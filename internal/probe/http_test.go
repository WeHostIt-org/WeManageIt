package probe

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func httpRun(s *Spec, env *Env) Result {
	if s.TimeoutMs == 0 {
		s.TimeoutMs = 5000
	}
	return Run(context.Background(), s, env)
}

func intPtr(n int) *int { return &n }

func TestHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(r.URL.Query().Get("code"))
		w.WriteHeader(code)
	}))
	defer srv.Close()
	tests := []struct {
		code     int
		accepted []string
		up       bool
		msg      string
	}{
		{200, nil, true, "200 OK"},
		{204, nil, true, "204 No Content"},
		{503, nil, false, "HTTP 503 Service Unavailable"},
		{503, []string{"500-599"}, true, "503 Service Unavailable"},
		{404, []string{"200", "404"}, true, "404 Not Found"},
		{299, nil, true, "299"},
	}
	for _, tt := range tests {
		r := httpRun(&Spec{Type: "http", URL: fmt.Sprintf("%s/?code=%d", srv.URL, tt.code), AcceptedStatusCodes: tt.accepted}, nil)
		if r.Up != tt.up || !strings.HasPrefix(r.Message, tt.msg) {
			t.Fatalf("code %d accepted %v: got up=%v %q, want up=%v %q", tt.code, tt.accepted, r.Up, r.Message, tt.up, tt.msg)
		}
		if r.Cert != nil {
			t.Fatalf("plain HTTP got a certificate")
		}
	}
	r := httpRun(&Spec{Type: "http", URL: "http://127.0.0.1:1/"}, nil)
	if r.Up || r.Message != "connection refused" {
		t.Fatalf("closed port: got up=%v %q, want connection refused", r.Up, r.Message)
	}
}

func TestHTTPRequest(t *testing.T) {
	type seen struct{ method, ctype, ua, custom, body, host string }
	got := make(chan seen, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- seen{r.Method, r.Header.Get("Content-Type"), r.Header.Get("User-Agent"), r.Header.Get("X-Custom"), string(b), r.Host}
	}))
	defer srv.Close()
	tests := []struct {
		name string
		s    Spec
		want seen
	}{
		{"default GET", Spec{}, seen{method: "GET", ua: httpUserAgent}},
		{"json", Spec{Method: "post", Body: `{"a":1}`}, seen{method: "POST", ctype: "application/json", ua: httpUserAgent, body: `{"a":1}`}},
		{"form", Spec{Method: "PUT", BodyEncoding: "form", Body: `{"a":"b c","n":2}`},
			seen{method: "PUT", ctype: "application/x-www-form-urlencoded", ua: httpUserAgent, body: "a=b+c&n=2"}},
		{"xml", Spec{Method: "POST", BodyEncoding: "xml", Body: `<a/>`}, seen{method: "POST", ctype: "text/xml; charset=utf-8", ua: httpUserAgent, body: "<a/>"}},
		{"raw", Spec{Method: "POST", BodyEncoding: "raw", Body: `hi`}, seen{method: "POST", ua: httpUserAgent, body: "hi"}},
		{"headers win", Spec{Method: "POST", Body: `x`, Headers: map[string]string{"Content-Type": "text/plain", "User-Agent": "me", "X-Custom": "1", "Host": "example.test"}},
			seen{method: "POST", ctype: "text/plain", ua: "me", custom: "1", body: "x", host: "example.test"}},
	}
	for _, tt := range tests {
		s := tt.s
		s.Type, s.URL = "http", srv.URL
		if r := httpRun(&s, nil); !r.Up {
			t.Fatalf("%s: down: %s", tt.name, r.Message)
		}
		g := <-got
		if tt.want.host == "" {
			g.host = ""
		}
		if g != tt.want {
			t.Fatalf("%s: server saw %+v, want %+v", tt.name, g, tt.want)
		}
	}
}

func TestHTTPRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/r/"))
		if n > 0 {
			http.Redirect(w, r, fmt.Sprintf("/r/%d", n-1), http.StatusFound)
			return
		}
		io.WriteString(w, "done")
	}))
	defer srv.Close()
	tests := []struct {
		hops     int
		max      *int
		accepted []string
		up       bool
		msg      string
	}{
		{3, nil, nil, true, "200 OK"},
		{10, nil, nil, true, "200 OK"},
		{11, nil, nil, false, "stopped after 10 redirects"},
		{3, intPtr(3), nil, true, "200 OK"},
		{3, intPtr(2), nil, false, "stopped after 2 redirects"},
		{1, intPtr(0), nil, false, "HTTP 302 Found"},
		{1, intPtr(0), []string{"300-399"}, true, "302 Found"},
	}
	for _, tt := range tests {
		r := httpRun(&Spec{Type: "http", URL: fmt.Sprintf("%s/r/%d", srv.URL, tt.hops), MaxRedirects: tt.max, AcceptedStatusCodes: tt.accepted}, nil)
		if r.Up != tt.up || r.Message != tt.msg {
			t.Fatalf("%d hops, max %v: got up=%v %q, want up=%v %q", tt.hops, tt.max, r.Up, r.Message, tt.up, tt.msg)
		}
	}
}

func TestHTTPCacheBust(t *testing.T) {
	queries := make(chan url.Values, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries <- r.URL.Query()
	}))
	defer srv.Close()
	s := &Spec{Type: "http", URL: srv.URL + "/?keep=1", CacheBust: true}
	httpRun(s, nil)
	httpRun(s, nil)
	a, b := <-queries, <-queries
	if a.Get("keep") != "1" || a.Get(httpCacheBustParam) == "" || a.Get(httpCacheBustParam) == b.Get(httpCacheBustParam) {
		t.Fatalf("queries %v and %v: want keep=1 and differing %s", a, b, httpCacheBustParam)
	}
	httpRun(&Spec{Type: "http", URL: srv.URL}, nil)
	if q := <-queries; q.Has(httpCacheBustParam) {
		t.Fatalf("cache bust off but query is %v", q)
	}
}

func TestHTTPSaveResponse(t *testing.T) {
	body := strings.Repeat("abcdefghij", 10000) // 100000 bytes
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(500)
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()
	tests := []struct {
		path            string
		save, saveError bool
		max             int
		want            int
	}{
		{"/", true, false, 0, 1024},
		{"/", true, false, 10, 10},
		{"/", true, false, 100000, 65536},
		{"/", false, true, 0, 0},
		{"/fail", true, false, 0, 0},
		{"/fail", false, true, 20, 20},
	}
	for _, tt := range tests {
		r := httpRun(&Spec{Type: "http", URL: srv.URL + tt.path, SaveResponse: tt.save, SaveErrorResponse: tt.saveError, ResponseMaxLength: tt.max}, nil)
		if len(r.Response) != tt.want || string(r.Response) != body[:tt.want] {
			t.Fatalf("%s save=%v saveError=%v max=%d: kept %d bytes, want %d", tt.path, tt.save, tt.saveError, tt.max, len(r.Response), tt.want)
		}
	}
}

func TestHTTPTLSCert(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())

	r := httpRun(&Spec{Type: "http", URL: srv.URL}, &Env{Roots: roots})
	if !r.Up || r.Cert == nil || !r.Cert.Valid || r.Cert.NotAfter.IsZero() {
		t.Fatalf("trusted: got up=%v %q cert %+v", r.Up, r.Message, r.Cert)
	}
	r = httpRun(&Spec{Type: "http", URL: srv.URL}, nil)
	if r.Up || !strings.Contains(r.Message, "certificate") {
		t.Fatalf("untrusted: got up=%v %q, want a certificate error", r.Up, r.Message)
	}
	r = httpRun(&Spec{Type: "http", URL: srv.URL, IgnoreTLS: true}, nil)
	if !r.Up || r.Cert == nil || r.Cert.Valid || r.Cert.Error == "" {
		t.Fatalf("ignored: got up=%v %q cert %+v, want up with an invalid cert", r.Up, r.Message, r.Cert)
	}
}

// httpTestPKI is a CA with a server certificate for 127.0.0.1 and a client
// certificate, PEM encoded.
type httpTestPKI struct {
	roots                 *x509.CertPool
	server                tls.Certificate
	clientCert, clientKey string
}

func newHTTPTestPKI(t *testing.T) *httpTestPKI {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	issue := func(serial int64, cn string, usage x509.ExtKeyUsage) ([]byte, *ecdsa.PrivateKey) {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"localhost"}}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return der, key
	}
	p := &httpTestPKI{roots: x509.NewCertPool()}
	p.roots.AddCert(ca)
	sDER, sKey := issue(2, "server", x509.ExtKeyUsageServerAuth)
	p.server = tls.Certificate{Certificate: [][]byte{sDER}, PrivateKey: sKey}
	cDER, cKey := issue(3, "client", x509.ExtKeyUsageClientAuth)
	keyDER, _ := x509.MarshalECPrivateKey(cKey)
	p.clientCert = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cDER}))
	p.clientKey = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	return p
}

func TestHTTPMutualTLSAndAlerts(t *testing.T) {
	pki := newHTTPTestPKI(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.TLS.PeerCertificates[0].Subject.CommonName)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pki.server}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pki.roots}
	srv.StartTLS()
	defer srv.Close()
	env := &Env{Roots: pki.roots}
	mtls := &Auth{Method: "mtls", TLSCert: pki.clientCert, TLSKey: pki.clientKey}
	tests := []struct {
		name  string
		auth  *Auth
		alert string
		up    bool
		msg   string
	}{
		{"client cert", mtls, "", true, "200 OK"},
		{"no client cert", nil, "", false, "TLS alert certificate_required"},
		{"alert expected", nil, "certificate_required", true, "TLS alert certificate_required as expected"},
		{"other alert expected", nil, "unknown_ca", false, "TLS alert certificate_required, expected unknown_ca"},
		{"alert expected but none", mtls, "certificate_required", false, "expected TLS alert certificate_required, but the request succeeded"},
		{"none means unset", mtls, "none", true, "200 OK"},
	}
	for _, tt := range tests {
		r := httpRun(&Spec{Type: "http", URL: srv.URL, Auth: tt.auth, ExpectedTLSAlert: tt.alert}, env)
		if r.Up != tt.up || !strings.HasPrefix(r.Message, tt.msg) {
			t.Fatalf("%s: got up=%v %q, want up=%v %q", tt.name, r.Up, r.Message, tt.up, tt.msg)
		}
		if tt.name == "client cert" && (r.Cert == nil || !r.Cert.Valid) {
			t.Fatalf("client cert: cert %+v, want a valid one", r.Cert)
		}
	}

	// TLS 1.2 servers send handshake_failure instead.
	srv12 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv12.TLS = &tls.Config{Certificates: []tls.Certificate{pki.server}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pki.roots, MaxVersion: tls.VersionTLS12}
	srv12.StartTLS()
	defer srv12.Close()
	r := httpRun(&Spec{Type: "http", URL: srv12.URL, ExpectedTLSAlert: "handshake_failure"}, env)
	if !r.Up {
		t.Fatalf("TLS 1.2: got %q, want handshake_failure as expected", r.Message)
	}
}

func TestHTTPAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Header.Get("Authorization"))
	}))
	defer srv.Close()
	tests := []struct {
		auth *Auth
		want string
	}{
		{&Auth{Method: "basic", Username: "u", Password: "p"}, "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p"))},
		{&Auth{Method: "bearer", Token: "tok"}, "Bearer tok"},
	}
	for _, tt := range tests {
		r := httpRun(&Spec{Type: "http", URL: srv.URL, Auth: tt.auth, SaveResponse: true}, nil)
		if string(r.Response) != tt.want {
			t.Fatalf("%s: server saw %q, want %q", tt.auth.Method, r.Response, tt.want)
		}
	}
}

func TestHTTPOAuth2(t *testing.T) {
	var tokenCalls atomic.Int32
	var lastForm atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		r.ParseForm()
		id, secret, basic := r.BasicAuth()
		if !basic {
			id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
		}
		lastForm.Store(fmt.Sprintf("basic=%v grant=%s scope=%s audience=%s", basic, r.PostForm.Get("grant_type"), r.PostForm.Get("scope"), r.PostForm.Get("audience")))
		if secret != "s3cret" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"at-%s","token_type":"Bearer","expires_in":3600}`, id)
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer at-") {
			w.WriteHeader(401)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	auth := &Auth{Method: "oauth2-cc", TokenURL: srv.URL + "/token", ClientID: "basic-client", ClientSecret: "s3cret", Scopes: "read, write", Audience: "api"}
	for i := 0; i < 2; i++ {
		if r := httpRun(&Spec{Type: "http", URL: srv.URL + "/api", Auth: auth}, nil); !r.Up {
			t.Fatalf("run %d: %s", i, r.Message)
		}
	}
	if n := tokenCalls.Load(); n != 1 {
		t.Fatalf("token endpoint called %d times, want 1 (cached)", n)
	}
	if f := lastForm.Load(); f != "basic=true grant=client_credentials scope=read write audience=api" {
		t.Fatalf("token request %v", f)
	}

	post := &Auth{Method: "oauth2-cc", TokenURL: srv.URL + "/token", ClientID: "post-client", ClientSecret: "s3cret", ClientAuthMode: "client_secret_post"}
	if r := httpRun(&Spec{Type: "http", URL: srv.URL + "/api", Auth: post}, nil); !r.Up {
		t.Fatalf("client_secret_post: %s", r.Message)
	}
	if f := lastForm.Load(); !strings.HasPrefix(f.(string), "basic=false") {
		t.Fatalf("client_secret_post sent %v", f)
	}

	bad := &Auth{Method: "oauth2-cc", TokenURL: srv.URL + "/token", ClientID: "bad", ClientSecret: "wrong"}
	r := httpRun(&Spec{Type: "http", URL: srv.URL + "/api", Auth: bad}, nil)
	if r.Up || r.Message != "OAuth2 token request failed: invalid_client" || strings.Contains(r.Message, "wrong") {
		t.Fatalf("bad secret: got up=%v %q", r.Up, r.Message)
	}
}

func TestHTTPNTLMNegotiates(t *testing.T) {
	var negotiated atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if msg, found := strings.CutPrefix(h, "NTLM "); found {
			b, _ := base64.StdEncoding.DecodeString(msg)
			if len(b) >= 12 && string(b[:8]) == "NTLMSSP\x00" && binary.LittleEndian.Uint32(b[8:]) == 1 {
				negotiated.Store(true)
			}
		}
		w.Header().Set("WWW-Authenticate", "NTLM")
		w.WriteHeader(401)
	}))
	defer srv.Close()
	r := httpRun(&Spec{Type: "http", URL: srv.URL, Auth: &Auth{Method: "ntlm", Username: "user", Password: "pw", Domain: "CORP"}}, nil)
	if r.Up || r.Message != "HTTP 401 Unauthorized" || !negotiated.Load() {
		t.Fatalf("got up=%v %q negotiated=%v, want a negotiate message and 401", r.Up, r.Message, negotiated.Load())
	}
}

func TestHTTPIPFamily(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	var network string
	env := &Env{Dial: func(ctx context.Context, n, addr string) (net.Conn, error) {
		network = n
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}}
	for fam, want := range map[string]string{"": "tcp", "4": "tcp4", "6": "tcp6"} {
		httpRun(&Spec{Type: "http", URL: srv.URL, IPFamily: fam}, env)
		if network != want {
			t.Fatalf("family %q dialed %q, want %q", fam, network, want)
		}
	}
}

// httpTestConnectProxy is an HTTP proxy: CONNECT tunnels, and plain
// requests answered with the URL they asked for.
func httpTestConnectProxy(t *testing.T, wantAuth string) (addr string, seen chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	seen = make(chan string, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				seen <- req.Method + " " + req.RequestURI + " auth=" + req.Header.Get("Proxy-Authorization")
				if req.Header.Get("Proxy-Authorization") != wantAuth {
					io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
					return
				}
				if req.Method != http.MethodConnect {
					body := "via proxy " + req.URL.String()
					fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
					return
				}
				up, err := net.Dial("tcp", req.Host)
				if err != nil {
					io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer up.Close()
				io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
				go io.Copy(up, br)
				io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().String(), seen
}

func httpTestProxySpec(protocol, addr, user, pass string) *Proxy {
	host, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	return &Proxy{Protocol: protocol, Host: host, Port: p, Username: user, Password: pass}
}

func TestHTTPProxy(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "secure target") }))
	defer target.Close()
	roots := x509.NewCertPool()
	roots.AddCert(target.Certificate())
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("pu:pp"))
	addr, seen := httpTestConnectProxy(t, wantAuth)

	r := httpRun(&Spec{Type: "keyword", URL: target.URL, Keyword: "secure target", Proxy: httpTestProxySpec("http", addr, "pu", "pp")}, &Env{Roots: roots})
	if !r.Up || r.Cert == nil {
		t.Fatalf("https through CONNECT: got up=%v %q", r.Up, r.Message)
	}
	if s := <-seen; !strings.HasPrefix(s, "CONNECT "+strings.TrimPrefix(target.URL, "https://")) || !strings.HasSuffix(s, wantAuth) {
		t.Fatalf("proxy saw %q", s)
	}
	r = httpRun(&Spec{Type: "keyword", URL: "http://plain.test/x", Keyword: "via proxy http://plain.test/x", Proxy: httpTestProxySpec("http", addr, "pu", "pp")}, nil)
	if !r.Up {
		t.Fatalf("http through proxy: %s", r.Message)
	}
	<-seen
	r = httpRun(&Spec{Type: "http", URL: "http://plain.test/x", Proxy: httpTestProxySpec("http", addr, "pu", "wrong")}, nil)
	if r.Up || r.Message != "HTTP 407 Proxy Authentication Required" {
		t.Fatalf("wrong proxy password: got up=%v %q", r.Up, r.Message)
	}
}

// httpTestSOCKS is a SOCKS4/4a/5 server reaching "target.test" at target
// and anything else directly. It reports the address form each request
// used.
func httpTestSOCKS(t *testing.T, target, user, pass string) (addr string, seen chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	seen = make(chan string, 10)
	_, targetPort, _ := net.SplitHostPort(target)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				dest, kind, reply, err := httpTestSOCKSHandshake(c, user, pass)
				if err != nil {
					seen <- "error " + err.Error()
					return
				}
				host, port, _ := net.SplitHostPort(dest)
				if host == "target.test" {
					dest = net.JoinHostPort("127.0.0.1", port)
				}
				seen <- kind + " " + host
				if port != targetPort {
					return
				}
				up, err := net.Dial("tcp", dest)
				if err != nil {
					return
				}
				defer up.Close()
				c.Write(reply)
				c.SetDeadline(time.Time{})
				go io.Copy(up, c)
				io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().String(), seen
}

func httpTestSOCKSHandshake(c net.Conn, user, pass string) (dest, kind string, reply []byte, err error) {
	br := bufio.NewReader(c)
	ver, err := br.ReadByte()
	if err != nil {
		return
	}
	if ver == 4 {
		h := make([]byte, 7)
		if _, err = io.ReadFull(br, h); err != nil {
			return
		}
		port := binary.BigEndian.Uint16(h[1:3])
		ip := net.IP(h[3:7])
		id, _ := br.ReadString(0)
		if strings.TrimSuffix(id, "\x00") != user {
			c.Write([]byte{0, 0x5b, 0, 0, 0, 0, 0, 0})
			return "", "", nil, errors.New("bad user " + id)
		}
		kind, host := "socks4", ip.String()
		if ip[0] == 0 && ip[1] == 0 && ip[2] == 0 && ip[3] != 0 {
			d, _ := br.ReadString(0)
			kind, host = "socks4a", strings.TrimSuffix(d, "\x00")
		}
		return net.JoinHostPort(host, strconv.Itoa(int(port))), kind, []byte{0, 0x5a, 0, 0, 0, 0, 0, 0}, nil
	}
	n, _ := br.ReadByte()
	methods := make([]byte, n)
	io.ReadFull(br, methods)
	if user != "" {
		c.Write([]byte{5, 2})
		br.ReadByte()
		ul, _ := br.ReadByte()
		u := make([]byte, ul)
		io.ReadFull(br, u)
		pl, _ := br.ReadByte()
		p := make([]byte, pl)
		io.ReadFull(br, p)
		if string(u) != user || string(p) != pass {
			c.Write([]byte{1, 1})
			return "", "", nil, errors.New("bad credentials")
		}
		c.Write([]byte{1, 0})
	} else {
		c.Write([]byte{5, 0})
	}
	h := make([]byte, 4)
	if _, err = io.ReadFull(br, h); err != nil {
		return
	}
	var host string
	switch h[3] {
	case 1:
		b := make([]byte, 4)
		io.ReadFull(br, b)
		host, kind = net.IP(b).String(), "socks5-ip"
	case 4:
		b := make([]byte, 16)
		io.ReadFull(br, b)
		host, kind = net.IP(b).String(), "socks5-ip"
	case 3:
		l, _ := br.ReadByte()
		b := make([]byte, l)
		io.ReadFull(br, b)
		host, kind = string(b), "socks5-name"
	}
	pb := make([]byte, 2)
	io.ReadFull(br, pb)
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(pb)))), kind, []byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}, nil
}

func TestHTTPSOCKSProxies(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "socks target") }))
	defer target.Close()
	tAddr := strings.TrimPrefix(target.URL, "http://")
	_, tPort, _ := net.SplitHostPort(tAddr)
	// Lookups fail, so local resolution of target.test fails too.
	noDNS := &Env{Resolver: &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no DNS in tests")
	}}}
	tests := []struct {
		name, protocol, host, user, pass string
		up                               bool
		seen                             string
	}{
		{"socks5 ip", "socks5", "127.0.0.1", "", "", true, "socks5-ip 127.0.0.1"},
		{"socks5 auth", "socks5", "127.0.0.1", "u", "p", true, "socks5-ip 127.0.0.1"},
		{"socks5h name", "socks5h", "target.test", "", "", true, "socks5-name target.test"},
		{"socks5 resolves locally", "socks5", "target.test", "", "", false, ""},
		{"socks4 ip", "socks4", "127.0.0.1", "id", "", true, "socks4 127.0.0.1"},
		{"socks4a fallback", "socks4", "target.test", "id", "", true, "socks4a target.test"},
	}
	for _, tt := range tests {
		addr, seen := httpTestSOCKS(t, tAddr, tt.user, tt.pass)
		s := &Spec{Type: "keyword", Keyword: "socks target", URL: "http://" + net.JoinHostPort(tt.host, tPort) + "/",
			Proxy: httpTestProxySpec(tt.protocol, addr, tt.user, tt.pass)}
		r := httpRun(s, noDNS)
		if r.Up != tt.up {
			t.Fatalf("%s: got up=%v %q", tt.name, r.Up, r.Message)
		}
		if tt.seen != "" {
			if got := <-seen; got != tt.seen {
				t.Fatalf("%s: proxy saw %q, want %q", tt.name, got, tt.seen)
			}
		}
	}
}

func TestKeyword(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "<html>\n  <body>All systems Operational and a very long tail of text after that</body></html>")
	}))
	defer srv.Close()
	tests := []struct {
		keyword string
		invert  bool
		up      bool
		msg     string
	}{
		{"Operational", false, true, `200 OK, keyword "Operational" found`},
		{"operational", false, false, `keyword "operational" not found in "<html> <body>All systems Operational and a very lo..."`},
		{"Down", true, true, `200 OK, keyword "Down" not found`},
		{"Operational", true, false, `keyword "Operational" found`},
	}
	for _, tt := range tests {
		r := httpRun(&Spec{Type: "keyword", URL: srv.URL, Keyword: tt.keyword, InvertKeyword: tt.invert, RetryOnlyOnStatusCodeFailure: true}, nil)
		if r.Up != tt.up || r.Message != tt.msg {
			t.Fatalf("%q invert=%v: got up=%v %q, want up=%v %q", tt.keyword, tt.invert, r.Up, r.Message, tt.up, tt.msg)
		}
		if r.NoRetry == r.Up {
			t.Fatalf("%q invert=%v: NoRetry=%v", tt.keyword, tt.invert, r.NoRetry)
		}
	}
	r := httpRun(&Spec{Type: "keyword", URL: srv.URL + "/missing", Keyword: "x", RetryOnlyOnStatusCodeFailure: true}, &Env{Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("unreachable")
	}})
	if r.Up || r.NoRetry {
		t.Fatalf("status failure: got up=%v NoRetry=%v, want retries", r.Up, r.NoRetry)
	}
}

func TestHTTPValidate(t *testing.T) {
	tests := []struct {
		s   Spec
		err string
	}{
		{Spec{Type: "http", URL: "https://example.com"}, ""},
		{Spec{Type: "http"}, "URL is required"},
		{Spec{Type: "http", URL: "ftp://example.com"}, "URL must start with http:// or https://"},
		{Spec{Type: "http", URL: "https://x", Method: "BREW"}, "method must be one of"},
		{Spec{Type: "http", URL: "https://x", AcceptedStatusCodes: []string{"2xx"}}, "accepted status code"},
		{Spec{Type: "http", URL: "https://x", ExpectedTLSAlert: "nope"}, "unknown TLS alert"},
		{Spec{Type: "http", URL: "https://x", ExpectedTLSAlert: "certificate_required"}, ""},
		{Spec{Type: "http", URL: "https://x", Auth: &Auth{Method: "oauth2-cc", ClientID: "a"}}, "token URL is required"},
		{Spec{Type: "http", URL: "https://x", Proxy: &Proxy{Protocol: "socks5", Host: "p"}}, "proxy port"},
		{Spec{Type: "http", URL: "https://x", Proxy: &Proxy{Protocol: "gopher", Host: "p", Port: 1}}, "proxy protocol must be one of"},
		{Spec{Type: "keyword", URL: "https://x"}, "keyword is required"},
		{Spec{Type: "json-query", URL: "https://x"}, "JSON query is required"},
		{Spec{Type: "json-query", URL: "https://x", JSONQuery: "a", JSONOperator: "~"}, "operator must be one of"},
		{Spec{Type: "json-query", URL: "https://x", JSONQuery: "a", JSONOperator: ">="}, ""},
		{Spec{Type: "websocket-upgrade", URL: "https://x"}, "URL must start with ws:// or wss://"},
		{Spec{Type: "websocket-upgrade", URL: "wss://x"}, ""},
	}
	for _, tt := range tests {
		if !Known(tt.s.Type) {
			continue // left out of this build (probe_lean)
		}
		err := Validate(&tt.s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("%s %q: got %v, want %q", tt.s.Type, tt.s.URL, err, tt.err)
		}
	}
}
