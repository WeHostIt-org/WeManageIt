package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// testCA is a certificate authority for trust tests.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newTestCA(t *testing.T, name string) testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return testCA{cert, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

// serve issues a certificate for localhost.
func (ca testCA) serve(t *testing.T) *tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der, ca.cert.Raw}, PrivateKey: key}
}

// trustCore is a stand-in for Core that serves a switchable certificate,
// answers the trust operation with a mode and records trust problems.
type trustCore struct {
	url  string
	cert atomic.Pointer[tls.Certificate]
	mu   sync.Mutex
	mode string
	// ca is the authority Core's trust answer carries; taskKey signs
	// answers (Security 18) unless signer replaces it or unsigned is set;
	// nonce, when set, replaces the request's nonce in the signature (a
	// replayed answer).
	ca       string
	taskKey  string
	signer   ed25519.PrivateKey
	unsigned bool
	nonce    string
	problems []agentprotocol.TrustProblem
	trusts   []string // X-WMI-Agent-Trust of each signed request
}

func startTrustCore(t *testing.T, cert *tls.Certificate) *trustCore {
	t.Helper()
	core := &trustCore{}
	core.cert.Store(cert)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /agent/v1/{action}", func(w http.ResponseWriter, r *http.Request) {
		core.mu.Lock()
		defer core.mu.Unlock()
		core.trusts = append(core.trusts, r.Header.Get("X-WMI-Agent-Trust"))
		switch r.PathValue("action") {
		case "trust":
			answer := agentprotocol.Identity{ID: certCN(r), CoreTrust: core.mode, CoreCA: core.ca, TaskKey: core.taskKey}
			if !core.unsigned {
				signer, nonce := trustTaskKey, r.Header.Get("X-WMI-Nonce")
				if core.signer != nil {
					signer = core.signer
				}
				if core.nonce != "" {
					nonce = core.nonce
				}
				agentprotocol.SignTrust(answer.ID, nonce, &answer, signer)
			}
			json.NewEncoder(w).Encode(answer)
		case "trust-problem":
			var p agentprotocol.TrustProblem
			json.NewDecoder(r.Body).Decode(&p)
			core.problems = append(core.problems, p)
			w.WriteHeader(204)
		default:
			w.WriteHeader(204)
		}
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, TLSConfig: &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return core.cert.Load(), nil }}}
	go srv.ServeTLS(l, "", "")
	t.Cleanup(func() { srv.Close() })
	_, port, _ := net.SplitHostPort(l.Addr().String())
	core.url = "https://localhost:" + port
	return core
}

// trustTaskKey is the task key of the stand-in Core.
var _, trustTaskKey, _ = ed25519.GenerateKey(rand.Reader)

// certCN is the agent ID of a signed request.
func certCN(r *http.Request) string {
	der, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-WMI-Certificate"))
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return ""
	}
	return cert.Subject.CommonName
}

// savedIdentity is an enrolled identity (Core's authority, and a task key
// unless legacy) saved for core.
func savedIdentity(t *testing.T, core, coreCA string, legacy bool) string {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	id := "00000000-0000-0000-0000-000000000001"
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: id}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	identity := agentprotocol.Identity{ID: id, Certificate: base64.StdEncoding.EncodeToString(der), PrivateKey: base64.StdEncoding.EncodeToString(key), CoreCA: coreCA}
	if !legacy {
		identity.TaskKey = base64.StdEncoding.EncodeToString(trustTaskKey.Public().(ed25519.PublicKey))
	}
	file := filepath.Join(t.TempDir(), "identity.json")
	raw, _ := json.Marshal(storedIdentity{Core: core, Identity: identity})
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

// trustClients are the clients trustClient made, whose trust problem
// reports may still be under way.
var trustClients []*Client

func trustClient(t *testing.T, core, state string, public testCA, systemRoots bool) *Client {
	t.Helper()
	// A report still being sent reads the package's agent settings
	// (agentprotocol.Sign), which New writes: let earlier clients' reports
	// end first.
	for _, earlier := range trustClients {
		earlier.reports.Wait()
	}
	trustClients = nil
	c, err := New(Config{Core: core, StateFile: state, Socket: filepath.Join(t.TempDir(), "docker.sock"), SystemRoots: systemRoots})
	if err != nil {
		t.Fatal(err)
	}
	c.systemRoots = func() (*x509.CertPool, error) {
		pool := x509.NewCertPool()
		pool.AddCert(public.cert)
		return pool, nil
	}
	c.http.Transport.(*http.Transport).DisableKeepAlives = true
	trustClients = append(trustClients, c)
	t.Cleanup(c.reports.Wait)
	return c
}

// TestTrustPinnedRefusesPublicCertificate: an agent that pins Core's
// private authority refuses a publicly trusted certificate for Core's name,
// says what to do instead of a bare x509 error, and tells Core.
func TestTrustPinnedRefusesPublicCertificate(t *testing.T) {
	private, public := newTestCA(t, "WeManageIt Local CA"), newTestCA(t, "Public Issuer R4")
	core := startTrustCore(t, public.serve(t))
	trustProblemEvery = time.Hour
	c := trustClient(t, core.url, savedIdentity(t, core.url, private.pem, false), public, false)
	ctx := context.Background()
	_, err := c.post(ctx, "lease", struct{}{}, nil, true)
	if err == nil {
		t.Fatal("a publicly trusted certificate was accepted while Core's authority is pinned")
	}
	for _, want := range []string{"Public Issuer R4", "publicly trusted", "WMI_SYSTEM_ROOTS=true", "--update-options --system-roots"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
	if _, msg := c.coreState(); !strings.Contains(msg, "WMI_SYSTEM_ROOTS") {
		t.Fatalf("watchers see %q", msg)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		core.mu.Lock()
		n := len(core.problems)
		core.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d trust problems reported", n)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if core.problems[0].Issuer != "Public Issuer R4" {
		t.Fatalf("reported %+v", core.problems[0])
	}
	// Reported once per period, however often the agent retries.
	c.post(ctx, "lease", struct{}{}, nil, true)
	time.Sleep(200 * time.Millisecond)
	core.mu.Lock()
	n := len(core.problems)
	core.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d reports, want 1", n)
	}

	// A certificate no one trusts gets another explanation, and no report.
	core.cert.Store(newTestCA(t, "Someone Else").serve(t))
	if _, err = c.post(ctx, "lease", struct{}{}, nil, true); err == nil || !strings.Contains(err.Error(), "neither") {
		t.Fatalf("unknown authority: %v", err)
	}

	// -system-roots trusts both.
	core.cert.Store(public.serve(t))
	both := trustClient(t, core.url, savedIdentity(t, core.url, private.pem, false), public, true)
	if _, err = both.post(ctx, "lease", struct{}{}, nil, true); err != nil {
		t.Fatal(err)
	}
	if got := both.effectiveTrust(); got != agentprotocol.TrustBoth {
		t.Fatalf("trust %q", got)
	}
}

// TestTrustLegacyIdentityKeepsSystemRoots: an identity saved before
// Security 12 (Core's authority, no task key) keeps trusting the system's
// authorities after an upgrade, as the old agent did; one saved later
// stays pinned.
func TestTrustLegacyIdentityKeepsSystemRoots(t *testing.T) {
	private, public := newTestCA(t, "WeManageIt Local CA"), newTestCA(t, "Public Issuer R4")
	core := startTrustCore(t, public.serve(t))
	ctx := context.Background()
	state := savedIdentity(t, core.url, private.pem, true)
	legacy := trustClient(t, core.url, state, public, false)
	if _, err := legacy.post(ctx, "lease", struct{}{}, nil, true); err != nil {
		t.Fatalf("the upgraded agent lost Core: %v", err)
	}
	var saved storedIdentity
	raw, _ := os.ReadFile(state)
	json.Unmarshal(raw, &saved)
	if saved.CoreTrust != agentprotocol.TrustBoth || saved.CoreCA != private.pem {
		t.Fatalf("saved trust %q", saved.CoreTrust)
	}
	// The private authority still works too.
	core.cert.Store(private.serve(t))
	if _, err := legacy.post(ctx, "lease", struct{}{}, nil, true); err != nil {
		t.Fatal(err)
	}
	core.cert.Store(public.serve(t))
	current := trustClient(t, core.url, savedIdentity(t, core.url, private.pem, false), public, false)
	if _, err := current.post(ctx, "lease", struct{}{}, nil, true); err == nil {
		t.Fatal("an identity from after Security 12 started trusting the system's authorities")
	}
}

// TestTrustModeFromCore: Core moves an agent from its private authority to
// a publicly trusted certificate. The agent takes a mode only when Core's
// current certificate verifies under it, so Core cannot cut it off.
func TestTrustModeFromCore(t *testing.T) {
	private, public := newTestCA(t, "WeManageIt Local CA"), newTestCA(t, "Public Issuer R4")
	core := startTrustCore(t, private.serve(t))
	ctx := context.Background()
	c := trustClient(t, core.url, savedIdentity(t, core.url, private.pem, false), public, false)
	refresh := func(mode string) {
		t.Helper()
		core.mu.Lock()
		core.mode = mode
		core.mu.Unlock()
		c.trusted = time.Time{}
		c.refreshTrust(ctx)
	}
	refresh("")
	if got := c.trustMode(); got != "" {
		t.Fatalf("mode %q without one from Core", got)
	}
	// Asked for public while Core still serves its private certificate:
	// both, until the certificate is publicly trusted.
	refresh(agentprotocol.TrustPublic)
	if got := c.trustMode(); got != agentprotocol.TrustBoth {
		t.Fatalf("mode %q, want both", got)
	}
	core.mu.Lock()
	reported := core.trusts[len(core.trusts)-1]
	core.mu.Unlock()
	if reported != agentprotocol.TrustPinned {
		t.Fatalf("reported %q before the change", reported)
	}
	// The certificate changes: the agent keeps reaching Core.
	core.cert.Store(public.serve(t))
	if _, err := c.post(ctx, "lease", struct{}{}, nil, true); err != nil {
		t.Fatal(err)
	}
	refresh(agentprotocol.TrustPublic)
	if got := c.trustMode(); got != agentprotocol.TrustPublic {
		t.Fatalf("mode %q, want public", got)
	}
	if got := c.effectiveTrust(); got != agentprotocol.TrustPublic {
		t.Fatalf("effective %q", got)
	}
	// The mode survives a restart, and Core's authority is no longer
	// trusted.
	again := trustClient(t, core.url, c.config.StateFile, public, false)
	if again.trustMode() != agentprotocol.TrustPublic {
		t.Fatal("mode not saved")
	}
	core.cert.Store(private.serve(t))
	if _, err := again.post(ctx, "lease", struct{}{}, nil, true); err == nil {
		t.Fatal("Core's private authority is still trusted in public mode")
	}
	// Back to pinned is refused while Core's certificate would not verify
	// under it.
	core.cert.Store(public.serve(t))
	if _, err := c.post(ctx, "lease", struct{}{}, nil, true); err != nil {
		t.Fatal(err)
	}
	refresh(agentprotocol.TrustPinned)
	if got := c.trustMode(); got != agentprotocol.TrustPublic {
		t.Fatalf("mode %q: took pinned with a public certificate", got)
	}
}

// TestTrustAnswerMustBeSigned (Security 18): in both mode, a party with a
// publicly trusted certificate for Core's name cannot plant its own
// authority through the trust answer. Only an answer signed with the
// pinned task key for this very request changes what the agent trusts.
func TestTrustAnswerMustBeSigned(t *testing.T) {
	private, public, attacker := newTestCA(t, "WeManageIt Local CA"), newTestCA(t, "Public Issuer R4"), newTestCA(t, "Attacker CA")
	core := startTrustCore(t, public.serve(t))
	ctx := context.Background()
	c := trustClient(t, core.url, savedIdentity(t, core.url, private.pem, false), public, true)
	refresh := func() {
		t.Helper()
		c.trusted = time.Time{}
		c.refreshTrust(ctx)
	}
	core.mu.Lock()
	core.ca, core.mode = attacker.pem, agentprotocol.TrustBoth
	core.unsigned = true
	core.mu.Unlock()
	refresh()
	if c.identity.CoreCA != private.pem {
		t.Fatal("an unsigned trust answer replaced Core's authority")
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	core.mu.Lock()
	core.unsigned, core.signer = false, other
	core.mu.Unlock()
	refresh()
	if c.identity.CoreCA != private.pem {
		t.Fatal("a trust answer signed with another key replaced Core's authority")
	}
	// A validly signed answer to another request (replayed) is refused.
	core.mu.Lock()
	core.signer, core.nonce = nil, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	core.mu.Unlock()
	refresh()
	if c.identity.CoreCA != private.pem {
		t.Fatal("a replayed trust answer replaced Core's authority")
	}
	// Core itself rotates its authority: taken.
	core.mu.Lock()
	core.nonce = ""
	core.mu.Unlock()
	refresh()
	if c.identity.CoreCA != attacker.pem {
		t.Fatal("Core's signed trust answer was not taken")
	}
}

// TestTrustLegacyKeyNotFromInterceptor (Security 18): an agent without a
// task key does not pin one from a trust answer that arrives over a
// certificate its pinned authority does not issue.
func TestTrustLegacyKeyNotFromInterceptor(t *testing.T) {
	private, public := newTestCA(t, "WeManageIt Local CA"), newTestCA(t, "Public Issuer R4")
	core := startTrustCore(t, public.serve(t))
	ctx := context.Background()
	c := trustClient(t, core.url, savedIdentity(t, core.url, private.pem, true), public, false)
	_, evil, _ := ed25519.GenerateKey(rand.Reader)
	core.mu.Lock()
	core.taskKey = base64.StdEncoding.EncodeToString(evil.Public().(ed25519.PublicKey))
	core.signer = evil
	core.mu.Unlock()
	c.trusted = time.Time{}
	c.refreshTrust(ctx)
	if c.identity.TaskKey != "" {
		t.Fatal("pinned a task key from a publicly trusted interceptor")
	}
	// Over Core's own authority, the key is pinned as before.
	core.cert.Store(private.serve(t))
	good := base64.StdEncoding.EncodeToString(trustTaskKey.Public().(ed25519.PublicKey))
	core.mu.Lock()
	core.taskKey, core.signer = good, nil
	core.mu.Unlock()
	c.trusted = time.Time{}
	c.refreshTrust(ctx)
	if c.identity.TaskKey != good {
		t.Fatalf("task key %q not pinned from Core", c.identity.TaskKey)
	}
}
