package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

// netTestCert is a self-signed certificate for localhost and 127.0.0.1
// and a pool trusting it.
func netTestCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

// netTestListen accepts TCP connections on 127.0.0.1 and hands each to
// serve.
func netTestListen(t *testing.T, serve func(net.Conn)) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				serve(c)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func netRun(t *testing.T, s *Spec, env *Env) Result {
	t.Helper()
	if s.TimeoutMs == 0 {
		s.TimeoutMs = 5000
	}
	if err := Validate(s); err != nil {
		t.Fatalf("Validate(%+v): %v", s, err)
	}
	return Run(context.Background(), s, env)
}

func TestPort(t *testing.T) {
	cert, pool := netTestCert(t)
	plain := netTestListen(t, func(c net.Conn) { time.Sleep(100 * time.Millisecond) })
	tlsPort := netTestListen(t, func(c net.Conn) {
		tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
		tc.Handshake()
		tc.Read(make([]byte, 1))
	})
	mtlsPort := netTestListen(t, func(c net.Conn) {
		tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13,
			ClientAuth: tls.RequireAnyClientCert})
		tc.Handshake()
	})
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	trusted := &Env{Roots: pool}
	tests := []struct {
		name      string
		spec      Spec
		env       *Env
		up        bool
		message   string
		wantCert  bool
		certValid bool
	}{
		{"open", Spec{Port: plain}, nil, true, "connected", false, false},
		{"closed", Spec{Port: closed}, nil, false, "connection refused", false, false},
		{"tls", Spec{Port: tlsPort, TLS: true}, trusted, true, "TLS handshake done", true, true},
		{"tls untrusted", Spec{Port: tlsPort, TLS: true}, nil, false, "certificate", true, false},
		{"tls ignored", Spec{Port: tlsPort, TLS: true, IgnoreTLS: true}, nil, true, "TLS handshake done", true, false},
		{"alert expected", Spec{Port: mtlsPort, TLS: true, ExpectedTLSAlert: "certificate_required"}, trusted, true, "as expected", true, true},
		{"alert missing", Spec{Port: tlsPort, TLS: true, ExpectedTLSAlert: "certificate_required"}, trusted, false, "succeeded", true, true},
		{"other alert", Spec{Port: mtlsPort, TLS: true, ExpectedTLSAlert: "access_denied"}, trusted, false, "certificate required", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.spec
			s.Type, s.Hostname = "port", "127.0.0.1"
			r := netRun(t, &s, tt.env)
			if r.Up != tt.up || !strings.Contains(r.Message, tt.message) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, tt.up, tt.message)
			}
			if (r.Cert != nil) != tt.wantCert || (r.Cert != nil && r.Cert.Valid != tt.certValid) {
				t.Fatalf("cert = %+v, want present=%v valid=%v", r.Cert, tt.wantCert, tt.certValid)
			}
		})
	}
}

func TestPortValidate(t *testing.T) {
	for _, tt := range []struct {
		spec Spec
		err  string
	}{
		{Spec{Port: 80}, "hostname is required"},
		{Spec{Hostname: "h"}, "port is required"},
		{Spec{Hostname: "h", Port: 70000}, "between 1 and 65535"},
		{Spec{Hostname: "h", Port: 443, ExpectedTLSAlert: "nope"}, "not a TLS alert"},
		{Spec{Hostname: "h", Port: 443, ExpectedTLSAlert: "none"}, ""},
	} {
		s := tt.spec
		s.Type = "port"
		err := Validate(&s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("Validate(%+v) = %v, want %q", tt.spec, err, tt.err)
		}
	}
}
