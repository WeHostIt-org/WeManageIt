package agent

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// testClient is an enrolled client whose identity file is in a temporary
// directory, with Core's task key pinned when taskKey is set.
func testClient(t *testing.T, taskKey ed25519.PublicKey) *Client {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "agent-1"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	identity := agentprotocol.Identity{ID: "agent-1", Certificate: base64.StdEncoding.EncodeToString(der), PrivateKey: base64.StdEncoding.EncodeToString(key)}
	if taskKey != nil {
		identity.TaskKey = base64.StdEncoding.EncodeToString(taskKey)
	}
	c := &Client{config: Config{Core: "https://core.test", StateFile: filepath.Join(t.TempDir(), "identity.json")}, identity: identity, seen: map[string]time.Time{}, artifacts: map[string]string{}}
	return c
}

// TestAcceptTask: a pinned key requires valid signatures, refuses replays,
// and after the first signed task refuses unsigned ones for good.
func TestAcceptTask(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	c := testClient(t, pub)
	task := func(id string) agentprotocol.Task {
		return agentprotocol.Task{ID: id, Kind: "stats", Deadline: time.Now().Add(time.Hour)}
	}
	// Before Core has signed anything, unsigned tasks still run (older Core).
	if err := c.acceptTask(task("unsigned-1")); err != nil {
		t.Fatalf("unsigned task before enforcement: %v", err)
	}
	forged := task("forged")
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	agentprotocol.SignTask("agent-1", &forged, other)
	if err := c.acceptTask(forged); err == nil {
		t.Fatal("accepted a task signed with another key")
	}
	elsewhere := task("elsewhere")
	agentprotocol.SignTask("agent-2", &elsewhere, key)
	if err := c.acceptTask(elsewhere); err == nil {
		t.Fatal("accepted a task signed for another agent")
	}
	good := task("good")
	good.ArtifactSHA256 = "ab"
	agentprotocol.SignTask("agent-1", &good, key)
	if err := c.acceptTask(good); err != nil {
		t.Fatalf("signed task: %v", err)
	}
	if c.artifacts["good"] != "ab" {
		t.Fatal("artifact digest not kept for the download")
	}
	if err := c.acceptTask(good); err == nil {
		t.Fatal("accepted a replayed task")
	}
	if err := c.acceptTask(task("unsigned-2")); err == nil {
		t.Fatal("accepted an unsigned task after Core signed one")
	}
	raw, err := os.ReadFile(c.config.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	var saved storedIdentity
	if json.Unmarshal(raw, &saved) != nil || !saved.SignedTasks {
		t.Fatalf("enforcement not persisted: %s", raw)
	}

	// With -require-signed-tasks, even the first unsigned task is refused,
	// and without a pinned key nothing runs.
	strict := testClient(t, pub)
	strict.config.RequireSignedTasks = true
	if err := strict.acceptTask(task("unsigned")); err == nil {
		t.Fatal("-require-signed-tasks accepted an unsigned task")
	}
	unpinned := testClient(t, nil)
	unpinned.config.RequireSignedTasks = true
	if err := unpinned.acceptTask(good); err == nil {
		t.Fatal("accepted a task without a pinned key")
	}
}

// TestTaskKeyPinnedOnSave: a later answer cannot replace the pinned task key.
func TestTaskKeyPinnedOnSave(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	c := testClient(t, pub)
	next := c.identity
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	next.TaskKey = base64.StdEncoding.EncodeToString(other)
	if err := c.save(next); err != nil {
		t.Fatal(err)
	}
	if c.identity.TaskKey != base64.StdEncoding.EncodeToString(pub) {
		t.Fatal("pinned task key replaced")
	}
}

// TestPinnedRoots: with a pinned authority the system roots are not
// trusted, unless -system-roots.
func TestPinnedRoots(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Core CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	c := testClient(t, nil)
	system, err := x509.SystemCertPool()
	if err != nil || len(system.Subjects()) == 0 { //nolint:staticcheck // only a count
		t.Skip("no system roots to compare with")
	}
	if got := c.roots(); len(got.Subjects()) != len(system.Subjects()) { //nolint:staticcheck // only a count
		t.Fatal("without a pinned authority the system roots are trusted")
	}
	c.identity.CoreCA = ca
	if got := c.roots(); len(got.Subjects()) != 1 { //nolint:staticcheck // only a count
		t.Fatalf("pinned authority: %d roots", len(got.Subjects())) //nolint:staticcheck // only a count
	}
	c.config.SystemRoots = true
	if got := c.roots(); len(got.Subjects()) != len(system.Subjects())+1 { //nolint:staticcheck // only a count
		t.Fatal("-system-roots did not add the system roots")
	}
}
