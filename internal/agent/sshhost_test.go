package agent

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/agentprotocol"
)

func TestRenewDue(t *testing.T) {
	now := time.Now()
	cert := func(age, life time.Duration) *x509.Certificate {
		return &x509.Certificate{NotBefore: now.Add(-age), NotAfter: now.Add(life - age)}
	}
	day := 24 * time.Hour
	for _, c := range []struct {
		name      string
		cert      *x509.Certificate
		requested time.Time
		want      bool
	}{
		{"fresh", cert(day, 30*day), time.Time{}, false},
		{"last third", cert(21*day, 30*day), time.Time{}, true},
		{"under 7 days of a 14-day life", cert(8*day, 14*day), time.Time{}, true},
		{"requested after issue", cert(day, 30*day), now.Add(-time.Hour), true},
		{"requested before issue", cert(day, 30*day), now.Add(-2 * day), false},
		{"requested in the future", cert(day, 30*day), now.Add(time.Hour), false},
	} {
		if got := renewDue(c.cert, c.requested, now); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestSSHInstall(t *testing.T) {
	dir := t.TempDir()
	old := sshDir
	sshDir = dir
	t.Cleanup(func() { sshDir = old })
	hostPub, _, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, _ := ssh.NewPublicKey(hostPub)
	_, caPriv, _ := ed25519.GenerateKey(rand.Reader)
	caSigner, _ := ssh.NewSignerFromKey(caPriv)
	cert := &ssh.Certificate{Key: hostKey, CertType: ssh.HostCert, ValidPrincipals: []string{"web"}, ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, caSigner); err != nil {
		t.Fatal(err)
	}
	hostLine := string(ssh.MarshalAuthorizedKey(hostKey))
	userCA := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(caSigner.PublicKey())))
	in := agentprotocol.SSHHost{Certificate: string(ssh.MarshalAuthorizedKey(cert)), UserCAs: []string{userCA}, Logins: []string{"deploy", "root"}}
	if err := sshInstall(in, hostLine); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "principals", "deploy")); string(b) != "deploy\n" {
		t.Fatalf("principals: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "user_cas.pub")); strings.TrimSpace(string(b)) != userCA {
		t.Fatalf("user CAs: %q", b)
	}
	// A run certificate's principal names this Server: login@ServerID.
	in.ServerID = "6f1c2b9e-1d2a-4c3b-9e8f-0a1b2c3d4e5f"
	if err := sshInstall(in, hostLine); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "principals", "deploy")); string(b) != "deploy\ndeploy@"+in.ServerID+"\n" {
		t.Fatalf("principals with the Server ID: %q", b)
	}
	bad := in
	bad.ServerID = "x\nroot"
	if err := sshInstall(bad, hostLine); err == nil {
		t.Fatal("an invalid Server ID was accepted")
	}
	// A login no rule allows any more loses its principals file.
	in.Logins = []string{"deploy"}
	if err := sshInstall(in, hostLine); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "principals", "root")); !os.IsNotExist(err) {
		t.Fatal("root principals kept")
	}
	// Certificates for another key and odd logins are refused.
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	other, _ := ssh.NewPublicKey(otherPub)
	if err := sshInstall(in, string(ssh.MarshalAuthorizedKey(other))); err == nil {
		t.Fatal("certificate for another host key accepted")
	}
	if err := sshInstall(agentprotocol.SSHHost{Logins: []string{"../etc"}}, hostLine); err == nil {
		t.Fatal("path in login accepted")
	}
	// Removing empties the authorities and principals.
	if err := sshInstall(agentprotocol.SSHHost{}, hostLine); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "user_cas.pub")); len(b) != 0 {
		t.Fatal("user CAs kept after removal")
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "principals")); len(entries) != 0 {
		t.Fatal("principals kept after removal")
	}
}
