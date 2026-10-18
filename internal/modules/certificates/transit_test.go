package certificates

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestOnDemandAndHSTS: a device that trusts the local authority gets a
// valid certificate for any name it uses, and HSTS is only sent with a
// publicly trusted certificate.
func TestOnDemandAndHSTS(t *testing.T) {
	m, _ := testDB(t)
	ctx := context.Background()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	ca, _ := m.Authority(ctx)
	srv, _ := serve(t, m, nil)
	dial := func(name string) (*x509.Certificate, error) {
		conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{RootCAs: pool(t, ca), ServerName: name})
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates[0], nil
	}
	for _, name := range []string{"wmi.test", "nas.lan", "core.home.arpa"} {
		c, err := dial(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name != "wmi.test" && (c.Subject.CommonName != name || c.NotAfter.Sub(time.Now()) > 91*24*time.Hour) {
			t.Fatalf("%s: on-demand certificate %s until %s", name, c.Subject.CommonName, c.NotAfter)
		}
	}
	first, _ := dial("nas.lan")
	if again, _ := dial("nas.lan"); again.SerialNumber.Cmp(first.SerialNumber) != 0 {
		t.Fatal("on-demand certificate not reused")
	}
	for _, bad := range []string{"bad_name", "*.wild.test"} {
		if c, err := dial(bad); err == nil && c.Subject.CommonName == bad {
			t.Errorf("issued for %q", bad)
		}
	}

	req := func(name string) *http.Request {
		r := httptest.NewRequest("GET", "https://"+name+"/", nil)
		r.TLS = &tls.ConnectionState{ServerName: name}
		return r
	}
	if m.HSTSFor(req("wmi.test")) {
		t.Fatal("HSTS with the local authority's certificate")
	}
	m.HSTS = "true"
	if !m.HSTSFor(req("wmi.test")) || m.HSTSFor(httptest.NewRequest("GET", "http://wmi.test/", nil)) {
		t.Fatal("TLS_HSTS=true")
	}
	m.HSTS = ""
	s, _ := m.Status(ctx)
	if s.Trusted || s.HSTS != "auto" {
		t.Fatalf("status: trusted %v hsts %s", s.Trusted, s.HSTS)
	}

	// An uploaded certificate turns on-demand issuance off.
	root, rootKey, rootPEM, _ := selfSigned(t, "Test Root", time.Now().Add(48*time.Hour), true, nil, nil)
	_, _, leafPEM, leafKey := selfSigned(t, "wmi.test", time.Now().Add(24*time.Hour), false, root, rootKey)
	if _, err := m.Upload(ctx, Upload{Certificate: leafPEM + rootPEM, Key: leafKey, Version: s.Version}, "admin"); err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{InsecureSkipVerify: true, ServerName: "nas.lan"})
	if err != nil {
		t.Fatal(err)
	}
	if cn := conn.ConnectionState().PeerCertificates[0].Subject.CommonName; cn != "wmi.test" {
		t.Fatalf("custom certificate replaced on demand: %s", cn)
	}
	conn.Close()

	// Plain HTTP counts.
	m.Observe("redirected")
	m.Observe("redirected")
	if s, _ := m.Status(ctx); s.PlainHTTP["redirected"].Count != 2 || s.PlainHTTP["redirected"].Last == nil {
		t.Fatalf("plain HTTP: %+v", s.PlainHTTP)
	}
}

// agentCA makes an Ed25519 authority and a client certificate it signs,
// like the agents module.
func agentCA(t *testing.T) (*x509.CertPool, tls.Certificate) {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "agent CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	ca, _ := x509.ParseCertificate(der)
	apub, akey, _ := ed25519.GenerateKey(rand.Reader)
	ader, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "agent-1"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, ca, apub, key)
	if err != nil {
		t.Fatal(err)
	}
	p := x509.NewCertPool()
	p.AddCert(ca)
	return p, tls.Certificate{Certificate: [][]byte{ader}, PrivateKey: akey}
}

// TestAgentMutualTLS: agents offering AgentALPN are asked for their
// certificate and verified; browsers are never asked.
func TestAgentMutualTLS(t *testing.T) {
	m, _ := testDB(t)
	ctx := context.Background()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	agents, agentCert := agentCA(t)
	m.ClientCAs = func() *x509.CertPool { return agents }
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{TLSConfig: m.TLSConfig(), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Proto)
		if len(r.TLS.VerifiedChains) > 0 {
			io.WriteString(w, " "+r.TLS.PeerCertificates[0].Subject.CommonName)
		}
	})}
	go srv.ServeTLS(l, "", "")
	defer srv.Close()
	addr := "https://" + l.Addr().String()
	get := func(c *tls.Config, h2 bool) (string, error) {
		res, err := (&http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: c, ForceAttemptHTTP2: h2}}).Get(addr)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b), nil
	}
	if got, err := get(&tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1", AgentALPN}, Certificates: []tls.Certificate{agentCert}}, false); err != nil || got != "HTTP/1.1 agent-1" {
		t.Fatalf("agent: %q %v", got, err)
	}
	// An older agent without the protocol name still connects.
	if got, err := get(&tls.Config{InsecureSkipVerify: true}, false); err != nil || got != "HTTP/1.1" {
		t.Fatalf("older agent: %q %v", got, err)
	}
	// A browser is never asked for a client certificate.
	var mu sync.Mutex
	asked := false
	browser := &tls.Config{InsecureSkipVerify: true, GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		mu.Lock()
		asked = true
		mu.Unlock()
		return &tls.Certificate{}, nil
	}}
	if got, err := get(browser, true); err != nil || got != "HTTP/2.0" {
		t.Fatalf("browser: %q %v", got, err)
	}
	if asked {
		t.Fatal("a browser was asked for a client certificate")
	}
	// A certificate from another authority is refused at the handshake.
	_, stranger := agentCA(t)
	if _, err := get(&tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1", AgentALPN}, Certificates: []tls.Certificate{stranger}}, false); err == nil {
		t.Fatal("a certificate from another authority was accepted")
	}
}

// TestACMESettings: validation, backoff against a failing authority, the
// challenge route and the sealed cache.
func TestACMESettings(t *testing.T) {
	var hits atomic.Int64
	directory := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// A final error: the ACME client retries 5xx responses itself.
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(400)
		io.WriteString(w, `{"type":"urn:ietf:params:acme:error:malformed","detail":"down"}`)
	}))
	defer directory.Close()
	_, open := testDB(t)
	ctx := context.Background()
	m := open(Options{Enabled: true, Hostnames: []string{"wmi.example.com"}, ACMEDirectory: directory.URL})
	clock := time.Now()
	var clockMu sync.Mutex
	m.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	m.PublicURL = func(context.Context) string { return "https://wmi.example.com:9387" }
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s := m.ACMEStatus(ctx)
	if s.Enabled || s.Source != "settings" || s.Suggested != "wmi.example.com" || s.Directory != directory.URL {
		t.Fatalf("initial: %+v", s)
	}
	for name, in := range map[string]ACMEInput{
		"local name": {Enabled: true, Domains: []string{"nas.lan"}, AcceptTerms: true},
		"IP address": {Enabled: true, Domains: []string{"203.0.113.9"}, AcceptTerms: true},
		"no terms":   {Enabled: true, Domains: []string{"wmi.example.com"}},
		"bad email":  {Enabled: true, Domains: []string{"wmi.example.com"}, AcceptTerms: true, Email: "nope"},
	} {
		if _, err := m.SetACME(ctx, in, "admin"); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := m.SetACME(ctx, ACMEInput{Enabled: true, Domains: []string{"WMI.example.com"}, AcceptTerms: true, Email: "ops@example.com"}, "admin"); err != nil {
		t.Fatal(err)
	}
	failed := func() ACMEName {
		for i := 0; i < 100; i++ {
			if s := m.ACMEStatus(ctx); len(s.Names) == 1 && s.Names[0].State == "failed" {
				return s.Names[0]
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("never failed: %+v", m.ACMEStatus(ctx))
		return ACMEName{}
	}
	n := failed()
	if n.Domain != "wmi.example.com" || n.Error == "" || n.NextAttempt.Sub(clock) != time.Hour {
		t.Fatalf("first failure: %+v", n)
	}
	if st, _ := m.Status(ctx); !strings.Contains(strings.Join(st.Warnings, ";"), "has not issued a certificate for wmi.example.com") {
		t.Fatalf("warning missing: %v", st.Warnings)
	}
	// Nothing is asked again before the backoff ends; then it doubles.
	before := hits.Load()
	m.RenewACME(ctx)
	if hits.Load() != before {
		t.Fatal("asked again during backoff")
	}
	clockMu.Lock()
	clock = clock.Add(61 * time.Minute)
	clockMu.Unlock()
	m.RenewACME(ctx)
	// (autocert itself answers a repeat within a minute of a failure from
	// memory, so the directory may not see it; the new backoff shows the
	// attempt.)
	if n := m.ACMEStatus(ctx).Names[0]; n.NextAttempt.Sub(clock) != 2*time.Hour {
		t.Fatalf("second backoff: %+v", n)
	}
	// Until a certificate arrives, the configured one is served.
	if c, err := m.certificate(&tls.ClientHelloInfo{ServerName: "wmi.example.com"}); err != nil || c.Leaf.Subject.CommonName != "wmi.example.com" || !strings.HasPrefix(c.Leaf.Issuer.CommonName, authorityName) {
		t.Fatalf("fallback certificate: %v", err)
	}
	// http-01 challenges are answered by the manager; other paths pass.
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(299) })
	w := httptest.NewRecorder()
	m.ACMEHTTP(next).ServeHTTP(w, httptest.NewRequest("GET", "http://wmi.example.com/.well-known/acme-challenge/x", nil))
	if w.Code == 299 {
		t.Fatal("challenge path not handled")
	}
	w = httptest.NewRecorder()
	m.ACMEHTTP(next).ServeHTTP(w, httptest.NewRequest("GET", "http://wmi.example.com/", nil))
	if w.Code != 299 {
		t.Fatal("ordinary request not passed on")
	}
	// The cache is sealed.
	c := acmeCache{m}
	if err := c.Put(ctx, "k", []byte("-----BEGIN EC PRIVATE KEY-----")); err != nil {
		t.Fatal(err)
	}
	var raw string
	m.DB.QueryRow(ctx, `SELECT data FROM core_acme_cache WHERE key='k'`).Scan(&raw)
	if strings.Contains(raw, "PRIVATE") {
		t.Fatal("cache stored unencrypted")
	}
	if got, err := c.Get(ctx, "k"); err != nil || string(got) != "-----BEGIN EC PRIVATE KEY-----" {
		t.Fatalf("cache: %q %v", got, err)
	}
	// Turning it off stops asking.
	v := m.ACMEStatus(ctx).Version
	if s, err := m.SetACME(ctx, ACMEInput{Enabled: false, Version: v}, "admin"); err != nil || s.Enabled || len(s.Names) != 0 {
		t.Fatalf("off: %+v %v", s, err)
	}
	if _, err := m.SetACME(ctx, ACMEInput{Enabled: false, Version: v}, "admin"); err != errVersion {
		t.Fatalf("stale version: %v", err)
	}

	// The environment wins over Settings.
	env := open(Options{Enabled: true, ACMEDomains: []string{"wmi.example.com"}, ACMEDirectory: directory.URL})
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if s := env.ACMEStatus(ctx); !s.Enabled || s.Source != "environment" || len(s.Names) != 1 {
		t.Fatalf("environment: %+v", s)
	}
	if _, err := env.SetACME(ctx, ACMEInput{}, "admin"); err != errACMEEnvironment {
		t.Fatalf("settings over environment: %v", err)
	}
	// Without HTTPS there is nothing to configure.
	if _, err := open(Options{}).SetACME(ctx, ACMEInput{Enabled: true, Domains: []string{"wmi.example.com"}, AcceptTerms: true}, "admin"); err == nil {
		t.Fatal("ACME accepted with TLS off")
	}
}

func TestPublicName(t *testing.T) {
	for name, want := range map[string]bool{"wmi.example.com": true, "a.b.example.org.": true, "nas.lan": false, "core.home.arpa": false,
		"localhost": false, "10.0.0.1": false, "intranet": false, "*.example.com": false, "x.internal": false} {
		if PublicName(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
