package agents

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// fakeIssuer is a step-ca stand-in: a root and an intermediate that sign
// agent certificates.
type fakeIssuer struct {
	root, inter       *x509.Certificate
	interKey          ed25519.PrivateKey
	on, down          bool
	revoked           []string
	rootPEM, interPEM string
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	rootPub, rootKey, _ := ed25519.GenerateKey(rand.Reader)
	interPub, interKey, _ := ed25519.GenerateKey(rand.Reader)
	ca := func(cn string, pub ed25519.PublicKey, parent *x509.Certificate, key ed25519.PrivateKey) *x509.Certificate {
		tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(10 * 365 * 24 * time.Hour),
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
		if parent == nil {
			parent = tpl
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, parent, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := x509.ParseCertificate(der)
		return c
	}
	f := &fakeIssuer{interKey: interKey}
	f.root = ca("Test Root", rootPub, nil, rootKey)
	f.inter = ca("Test Intermediate", interPub, f.root, rootKey)
	f.rootPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.root.Raw}))
	f.interPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.inter.Raw}))
	return f
}

func (f *fakeIssuer) Issuing(context.Context) bool { return f.on }

func (f *fakeIssuer) Issue(_ context.Context, id string, csr []byte) (*x509.Certificate, []*x509.Certificate, error) {
	if f.down {
		return nil, nil, errors.New("step-ca is down")
	}
	req, err := x509.ParseCertificateRequest(csr)
	if err != nil {
		return nil, nil, err
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: id}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(30 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, f.inter, req.PublicKey, f.interKey)
	if err != nil {
		return nil, nil, err
	}
	c, _ := x509.ParseCertificate(der)
	return c, []*x509.Certificate{f.inter}, nil
}

func (f *fakeIssuer) Revoked(_ context.Context, serials []string) {
	f.revoked = append(f.revoked, serials...)
}

func issuerOf(t *testing.T, m *Module, identity agentprotocol.Identity) string {
	t.Helper()
	der, _ := base64.StdEncoding.DecodeString(identity.Certificate)
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	var issuer string
	if err = m.DB.QueryRow(context.Background(), `SELECT issuer FROM agent_certificates WHERE serial=$1`, c.SerialNumber.String()).Scan(&issuer); err != nil {
		t.Fatal(err)
	}
	return issuer
}

func renewWith(t *testing.T, mux http.Handler, identity agentprotocol.Identity, key ed25519.PrivateKey, want int) (agentprotocol.Identity, ed25519.PrivateKey) {
	t.Helper()
	csr, next := newCSR(t)
	var out agentprotocol.Identity
	raw := signed(t, mux, identity, key, "renew", map[string]string{"CSR": csr}, want)
	if want == 200 {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, next
}

func anchorID(t *testing.T, m *Module, source, role string) string {
	t.Helper()
	var id string
	if err := m.DB.QueryRow(context.Background(), `SELECT id::text FROM agent_trust_anchors WHERE source=$1 AND role=$2`, source, role).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Servers move from the built-in authority to step-ca as they renew; both
// are trusted until the built-in one is retired, which waits for the last
// Server, after which a renewal while step-ca is down fails.
func TestTrustAnchorsMigration(t *testing.T) {
	m, mux := fixture(t)
	ctx := context.Background()
	f := newFakeIssuer(t)
	m.StepCA = f
	_, token := key(t, mux, 0)
	old, oldKey := enroll(t, mux, token, "old")
	moved, movedKey := enroll(t, mux, token, "moved")
	if issuerOf(t, m, old) != "built-in" {
		t.Fatal("enrolled before step-ca issues, from the built-in authority")
	}

	// step-ca on but its anchors not trusted: a certificate from it would not
	// verify, so Core falls back to the built-in authority.
	f.on = true
	next, nextKey := renewWith(t, mux, moved, movedKey, 200)
	if issuerOf(t, m, next) != "built-in" {
		t.Fatal("step-ca used before its anchors were trusted")
	}
	if err := m.AddAnchors(ctx, "step-ca", f.rootPEM, f.interPEM, "tester"); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadAnchors(ctx); err != nil {
		t.Fatal(err)
	}
	moved, movedKey = renewWith(t, mux, next, nextKey, 200)
	if issuerOf(t, m, moved) != "step-ca" {
		t.Fatal("renewal after trusting step-ca did not move the Server")
	}
	// Dual trust: both Servers still connect.
	signed(t, mux, moved, movedKey, "lease", map[string]string{"ID": "missing"}, 410)
	signed(t, mux, old, oldKey, "lease", map[string]string{"ID": "missing"}, 410)

	// Step-ca failing while the built-in authority is active: fallback.
	f.down = true
	fallback, fallbackKey := renewWith(t, mux, moved, movedKey, 200)
	if issuerOf(t, m, fallback) != "built-in" {
		t.Fatal("no fallback while the built-in authority is active")
	}
	f.down = false

	// Asking for renewal reaches the Server in its trust answer.
	if n, err := m.RequestRenewal(ctx, []string{old.ID}, ""); err != nil || n != 1 {
		t.Fatal("renewal request", n, err)
	}
	var trust agentprotocol.Identity
	json.Unmarshal(signed(t, mux, old, oldKey, "trust", struct{}{}, 200), &trust)
	if trust.RenewBy == nil {
		t.Fatal("trust answer has no RenewBy")
	}
	status, _ := m.MigrationStatus(ctx)
	if status.Requested != 1 {
		t.Fatalf("migration %+v", status)
	}
	old, oldKey = renewWith(t, mux, old, oldKey, 200)
	trust = agentprotocol.Identity{}
	json.Unmarshal(signed(t, mux, old, oldKey, "trust", struct{}{}, 200), &trust)
	if trust.RenewBy != nil || issuerOf(t, m, old) != "step-ca" {
		t.Fatal("renewed Server still asked to renew", trust.RenewBy, issuerOf(t, m, old))
	}

	// The built-in root cannot be retired while a Server holds an unexpired
	// certificate from it.
	builtIn := anchorID(t, m, "built-in", "root")
	var inUse errAnchorInUse
	if err := m.RetireAnchor(ctx, builtIn, "tester"); !errors.As(err, &inUse) {
		t.Fatal("retired an anchor in use", err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE agent_certificates SET expires_at=now()-interval '1 second' WHERE issuer='built-in'`); err != nil {
		t.Fatal(err)
	}
	if err := m.RetireAnchor(ctx, builtIn, "tester"); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadAnchors(ctx); err != nil || m.BuiltInActive() {
		t.Fatal("built-in authority still active", err)
	}
	// Its certificates no longer verify.
	signed(t, mux, fallback, fallbackKey, "lease", map[string]string{"ID": "missing"}, 401)
	// The last root cannot be retired.
	if err := m.RetireAnchor(ctx, anchorID(t, m, "step-ca", "root"), "tester"); err == nil {
		t.Fatal("retired the last root")
	}
	// No break-glass issuer: step-ca down means 503.
	f.down = true
	renewWith(t, mux, old, oldKey, 503)
	f.down = false
	old, oldKey = renewWith(t, mux, old, oldKey, 200)
	signed(t, mux, old, oldKey, "lease", map[string]string{"ID": "missing"}, 410)

	// Revoking a Server reports its certificates to step-ca.
	request(t, mux, "POST", "/api/agents/"+old.ID+"/revoke", nil, "admin", 200)
	if len(f.revoked) == 0 {
		t.Fatal("revocation not reported to step-ca")
	}
	// Reactivating the built-in root trusts it again.
	if err := m.ReactivateAnchor(ctx, builtIn); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadAnchors(ctx); err != nil || !m.BuiltInActive() {
		t.Fatal("built-in authority not reactivated", err)
	}
}
