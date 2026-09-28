package containers

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"wemanageit/internal/modules/environments"
)

func TestDockerLogs(t *testing.T) {
	b := make([]byte, 8)
	b[0] = 1
	binary.BigEndian.PutUint32(b[4:], 5)
	b = append(b, []byte("hello")...)
	if DecodeLogs(b) != "hello" {
		t.Fatal("multiplexed logs not decoded")
	}
	if DecodeLogs([]byte("plain tty")) != "plain tty" {
		t.Fatal("tty logs not preserved")
	}
	if !strings.Contains(DecodeLogs(b[:10]), "truncated") {
		t.Fatal("truncation not detected")
	}
}
func TestDockerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"message":"No such container"}`))
	}))
	defer srv.Close()
	e := &Engine{HTTP: srv.Client(), Base: srv.URL}
	if _, err := e.Call(context.Background(), "GET", "/containers/missing", nil); err == nil || !strings.Contains(err.Error(), "No such container") {
		t.Fatalf("unexpected error %v", err)
	}
}
func TestMutualTLSNegotiation(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/version" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"ApiVersion":"1.99"}`))
	}))
	s.StartTLS()
	cert := s.TLS.Certificates[0]
	s.Close()
	ca := x509.NewCertPool()
	parsed, _ := x509.ParseCertificate(cert.Certificate[0])
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientTemplate := &x509.Certificate{SerialNumber: big.NewInt(12), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, IsCA: true, BasicConstraintsValid: true}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, clientTemplate, &clientKey.PublicKey, clientKey)
	if err != nil {
		t.Fatal(err)
	}
	clientCert, _ := x509.ParseCertificate(clientDER)
	ca.AddCert(clientCert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"ApiVersion":"1.99"}`)) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()
	key, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	credentials := &environments.TLSCredentials{CA: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: parsed.Raw})), Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER})), Key: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	engine, err := NewEngine(ctx, environments.Environment{Endpoint: srv.URL}, credentials)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if engine.Prefix != "/v1.47" {
		t.Fatal("version not bounded")
	}
}
func TestContainerConfiguration(t *testing.T) {
	base := CreateInput{Name: "test", Image: "nginx:alpine", Restart: "unless-stopped", Ports: []Port{{Host: 8080, Container: 80, Protocol: "tcp", Bind: "127.0.0.1"}}}
	if _, err := BuildConfig(base); err != nil {
		t.Fatal(err)
	}
	base.Ports[0].Host = 70000
	if _, err := BuildConfig(base); err == nil {
		t.Fatal("accepted invalid port")
	}
	base.Ports = nil
	base.Mounts = []Mount{{Source: "/etc", Target: "/host"}}
	if _, err := BuildConfig(base); err == nil {
		t.Fatal("accepted bind mount")
	}
	base.Mounts = nil
	base.Network = "host"
	if _, err := BuildConfig(base); err == nil {
		t.Fatal("accepted host network")
	}
}
