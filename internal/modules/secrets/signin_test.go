package secrets

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"

	"wemanageit/internal/platform/scram"
)

// fakePostgres is a server that signs people in the way it is told to and
// remembers everything a client sent it.
type fakePostgres struct {
	password string
	mu       sync.Mutex
	mode     string
	saw      strings.Builder
}

func (f *fakePostgres) set(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = mode
	f.saw.Reset()
}

func (f *fakePostgres) heard() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saw.String()
}

func (f *fakePostgres) serve(conn net.Conn, certificate tls.Certificate) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	b := pgproto3.NewBackend(conn, conn)
	first, err := b.ReceiveStartupMessage()
	if err != nil {
		return
	}
	if _, ok := first.(*pgproto3.SSLRequest); ok {
		conn.Write([]byte("S"))
		secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}})
		b = pgproto3.NewBackend(secure, secure)
		if _, err = b.ReceiveStartupMessage(); err != nil {
			return
		}
	}
	f.mu.Lock()
	mode := f.mode
	f.mu.Unlock()
	send := func(kind uint32, m ...pgproto3.BackendMessage) bool {
		for _, x := range m {
			b.Send(x)
		}
		_ = b.SetAuthType(kind)
		return b.Flush() == nil
	}
	hear := func() (pgproto3.FrontendMessage, bool) {
		m, err := b.Receive()
		if err != nil {
			return nil, false
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch m := m.(type) {
		case *pgproto3.PasswordMessage:
			f.saw.WriteString("password " + m.Password + "\n")
		case *pgproto3.SASLInitialResponse:
			f.saw.WriteString("sasl " + string(m.Data) + "\n")
		case *pgproto3.SASLResponse:
			f.saw.WriteString("sasl " + string(m.Data) + "\n")
		}
		return m, true
	}
	switch mode {
	case "cleartext":
		send(pgproto3.AuthTypeCleartextPassword, &pgproto3.AuthenticationCleartextPassword{})
		if _, ok := hear(); !ok {
			return
		}
	case "md5":
		send(pgproto3.AuthTypeMD5Password, &pgproto3.AuthenticationMD5Password{Salt: [4]byte{1, 2, 3, 4}})
		if _, ok := hear(); !ok {
			return
		}
	case "scram", "scram then cleartext":
		send(pgproto3.AuthTypeSASL, &pgproto3.AuthenticationSASL{AuthMechanisms: []string{"SCRAM-SHA-256"}})
		m, ok := hear()
		start, is := m.(*pgproto3.SASLInitialResponse)
		if !ok || !is {
			return
		}
		if mode != "scram" {
			send(pgproto3.AuthTypeCleartextPassword, &pgproto3.AuthenticationCleartextPassword{})
			hear()
			return
		}
		bare := string(start.Data[3:]) // after "n,,"
		salt := []byte("0123456789abcdef")
		challenge := "r=" + bare[strings.Index(bare, "r=")+2:] + "server,s=" + base64.StdEncoding.EncodeToString(salt) + ",i=4096"
		send(pgproto3.AuthTypeSASLContinue, &pgproto3.AuthenticationSASLContinue{Data: []byte(challenge)})
		m, ok = hear()
		answer, is := m.(*pgproto3.SASLResponse)
		if !ok || !is {
			return
		}
		text := string(answer.Data)
		i := strings.LastIndex(text, ",p=")
		verifier, _ := scram.With(f.password, salt, 4096)
		_, keys, _ := strings.Cut(verifier[len("SCRAM-SHA-256$4096:"):], "$")
		stored64, server64, _ := strings.Cut(keys, ":")
		stored, _ := base64.StdEncoding.DecodeString(stored64)
		serverKey, _ := base64.StdEncoding.DecodeString(server64)
		proof, _ := base64.StdEncoding.DecodeString(text[i+3:])
		sign := func(key []byte) []byte {
			h := hmac.New(sha256.New, key)
			h.Write([]byte(bare + "," + challenge + "," + text[:i]))
			return h.Sum(nil)
		}
		for i, c := range sign(stored) {
			proof[i] ^= c
		}
		if got := sha256.Sum256(proof); string(got[:]) != string(stored) {
			send(0, &pgproto3.ErrorResponse{Severity: "FATAL", Code: "28P01", Message: "password authentication failed"})
			return
		}
		send(0, &pgproto3.AuthenticationSASLFinal{Data: []byte("v=" + base64.StdEncoding.EncodeToString(sign(serverKey)))})
	}
	if send(0, &pgproto3.AuthenticationOk{}, &pgproto3.ParameterStatus{Name: "server_version", Value: "17.0"}, &pgproto3.ReadyForQuery{TxStatus: 'I'}) {
		_, _ = b.Receive()
	}
}

// localhost is a certificate for localhost and who trusts it.
func localhost(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots
}

func startFakePostgres(t *testing.T, password string) (f *fakePostgres, port string, roots *x509.CertPool) {
	certificate, roots := localhost(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	f = &fakePostgres{password: password}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(conn, certificate)
		}
	}()
	_, port, _ = net.SplitHostPort(l.Addr().String())
	return f, port, roots
}

// TestPostgresSignIn: checking a password never hands it to the server the
// admin Credential names, whatever that server asks for.
func TestPostgresSignIn(t *testing.T) {
	const password = "Correct7Horse9Battery"
	server, port, roots := startFakePostgres(t, password)
	how := postgresPassword{roots: roots}
	try := func(mode, host, sslmode, value string) error {
		t.Helper()
		server.set(mode)
		dsn := "postgres://admin:admin-password@" + host + ":" + port + "/postgres"
		if sslmode != "" {
			dsn += "?sslmode=" + url.QueryEscape(sslmode)
		}
		err := how.works(context.Background(), Target{Config: map[string]string{"connection": "main", "role": "app"},
			Connect: func(context.Context, string, string) (string, error) { return dsn, nil }}, value)
		if heard := server.heard(); strings.Contains(heard, value) || strings.Contains(heard, "password ") || strings.Contains(heard, "admin-password") {
			t.Fatalf("%s, %s: the server was sent the password", mode, sslmode)
		}
		if err != nil && strings.Contains(err.Error(), value) {
			t.Fatalf("%s: an error holds the password", mode)
		}
		return err
	}
	if err := try("scram", "localhost", "verify-full", password); err != nil {
		t.Fatalf("SCRAM over verified TLS: %v", err)
	}
	if err := try("scram", "localhost", "verify-full", "another-password"); err == nil {
		t.Fatal("a wrong password was taken")
	}
	for _, mode := range []string{"cleartext", "md5", "scram then cleartext", "trust"} {
		if err := try(mode, "localhost", "verify-full", password); !errors.Is(err, errNotSCRAM) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	for _, sslmode := range []string{"", "disable", "allow", "prefer", "require", "verify-ca"} {
		if err := try("scram", "localhost", sslmode, password); !errors.Is(err, errNoVerifiedTLS) {
			t.Errorf("sslmode %q: %v", sslmode, err)
		}
		if server.heard() != "" {
			t.Errorf("sslmode %q signed in", sslmode)
		}
	}
	if err := try("scram", "127.0.0.1", "verify-full", password); err == nil {
		t.Error("a certificate for another name was taken")
	}
	how.roots = nil
	if err := try("scram", "localhost", "verify-full", password); err == nil {
		t.Error("a certificate nobody vouches for was taken")
	}
}
