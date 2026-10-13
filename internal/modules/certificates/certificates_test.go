package certificates

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

func testDB(t *testing.T) (*Module, func(Options) *Module) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "certificates_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	open := func(o Options) *Module {
		m, err := New(ctx, db, vault, o)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	return open(Options{Enabled: true, Hostnames: []string{"wmi.test", "127.0.0.1"}}), open
}

// serve starts an HTTPS server with m's configuration and returns a client
// that trusts roots.
// (httptest would add its own certificate, which Go prefers when the client
// sends no server name.)
func serve(t *testing.T, m *Module, roots *x509.CertPool) (*testServer, *http.Client) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }), TLSConfig: m.TLSConfig()}
	go srv.ServeTLS(l, "", "")
	t.Cleanup(func() { srv.Close() })
	return &testServer{URL: "https://" + l.Addr().String(), Listener: l}, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
}

type testServer struct {
	URL      string
	Listener net.Listener
}

func pool(t *testing.T, pemText string) *x509.CertPool {
	p := x509.NewCertPool()
	if !p.AppendCertsFromPEM([]byte(pemText)) {
		t.Fatal("no certificates")
	}
	return p
}

// selfSigned makes a certificate and key; parent nil signs it with itself.
func selfSigned(t *testing.T, cn string, notAfter time.Time, ca bool, parent *x509.Certificate, parentKey any) (*x509.Certificate, any, string, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: notAfter,
		DNSNames: []string{cn}, IsCA: ca, BasicConstraintsValid: ca, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	signer, signKey := tmpl, any(key)
	if parent != nil {
		signer, signKey = parent, parentKey
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signKey)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	kder, _ := x509.MarshalECPrivateKey(key)
	return c, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}))
}

func TestGeneratedUploadedAndRenewed(t *testing.T) {
	m, open := testDB(t)
	ctx := context.Background()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := m.Status(ctx)
	if err != nil || s.Source != "generated" || s.Certificate == nil || s.Authority == nil || !s.Certificate.SelfSigned || s.Certificate.Chain != 2 {
		t.Fatalf("first start: %+v %v", s, err)
	}
	if strings.Join(s.Certificate.DNSNames, ",") != "wmi.test" || strings.Join(s.Certificate.IPAddresses, ",") != "127.0.0.1" {
		t.Fatalf("names: %+v", s.Certificate)
	}
	ca, err := m.Authority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	srv, client := serve(t, m, pool(t, ca))
	if res, err := client.Get(srv.URL); err != nil || res.StatusCode != 200 {
		t.Fatalf("trusting the authority: %v", err)
	}
	// The private key never leaves the vault.
	var stored string
	m.DB.QueryRow(ctx, `SELECT key||ca_key FROM core_tls`).Scan(&stored)
	if strings.Contains(stored, "PRIVATE KEY") {
		t.Fatal("key stored unencrypted")
	}

	// A second process start keeps the stored certificate.
	again := open(Options{Enabled: true})
	if err = again.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if s2, _ := again.Status(ctx); s2.Certificate.Fingerprint != s.Certificate.Fingerprint {
		t.Fatal("restart replaced the certificate")
	}

	// Uploads are validated.
	_, _, expiredCert, expiredKey := selfSigned(t, "old.test", time.Now().Add(-time.Hour), false, nil, nil)
	_, _, otherCert, _ := selfSigned(t, "other.test", time.Now().Add(time.Hour), false, nil, nil)
	rootCA, rootKey, rootPEM, _ := selfSigned(t, "Test Root", time.Now().Add(48*time.Hour), true, nil, nil)
	_, _, leafPEM, leafKey := selfSigned(t, "wmi.test", time.Now().Add(24*time.Hour), false, rootCA, rootKey)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 1024)
	rsaDER, _ := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: serial(), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}, &x509.Certificate{SerialNumber: serial()}, &rsaKey.PublicKey, rsaKey)
	weak := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rsaDER}))
	weakKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}))
	for name, in := range map[string]Upload{
		"expired":     {Certificate: expiredCert, Key: expiredKey, Version: s.Version},
		"wrong key":   {Certificate: otherCert, Key: expiredKey, Version: s.Version},
		"wrong order": {Certificate: rootPEM + leafPEM, Key: leafKey, Version: s.Version},
		"weak key":    {Certificate: weak, Key: weakKey, Version: s.Version},
		"not PEM":     {Certificate: "hello", Key: "world", Version: s.Version},
	} {
		if _, err := m.Upload(ctx, in, "admin"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err = m.Upload(ctx, Upload{Certificate: leafPEM + rootPEM, Key: leafKey, Version: s.Version + 5}, "admin"); err != errVersion {
		t.Fatalf("stale version: %v", err)
	}
	up, err := m.Upload(ctx, Upload{Certificate: leafPEM + rootPEM, Key: leafKey, Version: s.Version}, "admin")
	if err != nil || up.Source != "custom" || up.Certificate.Chain != 2 || up.Certificate.SelfSigned || up.Version != s.Version+1 || up.Authority == nil {
		t.Fatalf("upload: %+v %v", up, err)
	}
	// New connections get the uploaded certificate without a restart.
	if res, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool(t, rootPEM), ServerName: "wmi.test"}}}).Get(srv.URL); err != nil || res.StatusCode != 200 {
		t.Fatalf("uploaded certificate not served: %v", err)
	}
	if !strings.Contains(strings.Join(up.Warnings, ";"), "not valid for 127.0.0.1") {
		t.Fatalf("hostname warning missing: %v", up.Warnings)
	}

	// Generating again reuses the authority devices already trust.
	if _, err = m.Generate(ctx, Generate{Hostnames: []string{"bad host"}, Version: up.Version}, "admin"); err == nil {
		t.Fatal("invalid hostname accepted")
	}
	if _, err = m.Generate(ctx, Generate{Hostnames: []string{"wmi.test"}, Days: 900, Version: up.Version}, "admin"); err == nil {
		t.Fatal("over-long validity accepted")
	}
	gen, err := m.Generate(ctx, Generate{Hostnames: []string{"*.wmi.test", "::1"}, Days: 30, Version: up.Version}, "admin")
	if err != nil || gen.Authority.Fingerprint != s.Authority.Fingerprint || strings.Join(gen.Hostnames, ",") != "*.wmi.test,::1" {
		t.Fatalf("regenerate: %+v %v", gen, err)
	}
	if res, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool(t, ca), ServerName: "api.wmi.test"}}}).Get(srv.URL); err != nil || res.StatusCode != 200 {
		t.Fatalf("wildcard certificate not served: %v", err)
	}

	// A generated certificate near expiry renews itself; the expiry feeds the
	// attention queue only while Core serves HTTPS.
	if exp := m.Expiry(); exp == nil || exp.Sub(time.Now()) > 31*24*time.Hour {
		t.Fatalf("expiry: %v", exp)
	}
	m.Renew(ctx)
	if exp := m.Expiry(); exp.Sub(time.Now()) < 300*24*time.Hour {
		t.Fatalf("not renewed: %v", exp)
	}
	if open(Options{}).Expiry() != nil {
		t.Fatal("plain HTTP reports a certificate expiry")
	}
	if st, _ := open(Options{}).Status(ctx); !strings.Contains(strings.Join(st.Warnings, ";"), "plain HTTP") {
		t.Fatalf("plain HTTP warning missing: %v", st.Warnings)
	}
}

func TestFilesReloadAndHandlers(t *testing.T) {
	_, open := testDB(t)
	ctx := context.Background()
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	_, _, c1, k1 := selfSigned(t, "one.test", time.Now().Add(24*time.Hour), false, nil, nil)
	os.WriteFile(certFile, []byte(c1), 0600)
	os.WriteFile(keyFile, []byte(k1), 0600)
	if err := open(Options{Enabled: true, CertFile: certFile}).Start(ctx); err == nil {
		t.Fatal("a certificate file without a key was accepted")
	}
	clock := time.Now()
	m := open(Options{Enabled: true, CertFile: certFile, KeyFile: keyFile})
	m.Now = func() time.Time { return clock }
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv, _ := serve(t, m, nil)
	served := func() string {
		conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates[0].Subject.CommonName
	}
	if served() != "one.test" {
		t.Fatal("file certificate not served")
	}
	_, _, c2, k2 := selfSigned(t, "two.test", time.Now().Add(24*time.Hour), false, nil, nil)
	os.WriteFile(certFile, []byte(c2), 0600)
	os.WriteFile(keyFile, []byte(k2), 0600)
	later := time.Now().Add(time.Minute)
	os.Chtimes(certFile, later, later)
	clock = clock.Add(time.Minute)
	if served() != "two.test" {
		t.Fatal("changed files not reloaded")
	}
	// A broken file keeps the last good certificate and reports the error.
	os.WriteFile(keyFile, []byte("broken"), 0600)
	os.Chtimes(keyFile, later.Add(time.Minute), later.Add(time.Minute))
	clock = clock.Add(time.Minute)
	if served() != "two.test" {
		t.Fatal("a broken file replaced the certificate")
	}
	s, _ := m.Status(ctx)
	if s.Source != "files" || s.Error == "" || s.CertFile != certFile {
		t.Fatalf("files status: %+v", s)
	}
	if _, err := m.Upload(ctx, Upload{}, "admin"); err != errFiles {
		t.Fatalf("upload with files: %v", err)
	}

	mux := http.NewServeMux()
	m.Register(mux)
	call := func(role, method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{Username: role, Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call("operator", "GET", "/api/tls", nil); w.Code != 403 {
		t.Fatalf("operator read TLS status: %d", w.Code)
	}
	if w := call("admin", "GET", "/api/tls", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"source":"files"`) {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
	if w := call("admin", "POST", "/api/tls/generate", Generate{Hostnames: []string{"x.test"}}); w.Code != 409 {
		t.Fatalf("generate with files: %d", w.Code)
	}
	if w := call("viewer", "GET", "/api/tls/authority", nil); w.Code != 404 {
		t.Fatalf("authority before one exists: %d", w.Code)
	}

	// Without files, the authority downloads as PEM for any signed-in user.
	g := open(Options{Enabled: true})
	if err := g.Start(ctx); err != nil {
		t.Fatal(err)
	}
	gm := http.NewServeMux()
	g.Register(gm)
	r := httptest.NewRequest("GET", "/api/tls/authority", nil)
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{Username: "v", Role: "viewer"}))
	w := httptest.NewRecorder()
	gm.ServeHTTP(w, r)
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "-----BEGIN CERTIFICATE-----") {
		t.Fatalf("authority: %d %s", w.Code, w.Body)
	}
	if b, _ := pem.Decode(w.Body.Bytes()); b == nil {
		t.Fatal("authority is not PEM")
	} else if c, _ := x509.ParseCertificate(b.Bytes); c == nil || !c.IsCA {
		t.Fatal("authority is not a CA")
	}
}

func TestHostnames(t *testing.T) {
	got, err := Hostnames([]string{" WMI.Example.com ", "wmi.example.com", "10.0.0.1", "*.apps.test", "fe80::1"})
	if err != nil || strings.Join(got, ",") != "wmi.example.com,10.0.0.1,*.apps.test,fe80::1" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range [][]string{{}, {"under_score.test"}, {"a..b"}, {"*.*.test"}, {"-lead.test"}} {
		if _, err := Hostnames(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if d := DefaultHostnames(); len(d) < 3 || net.ParseIP(d[len(d)-1]) == nil {
		t.Fatalf("defaults: %v", d)
	}
}
