package fileshare

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func authorized(t *testing.T, key any) string {
	t.Helper()
	pub, err := ssh.NewPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
}

func TestParseKey(t *testing.T) {
	edPub, _, _ := ed25519.GenerateKey(rand.Reader)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	small, _ := rsa.GenerateKey(rand.Reader, 2048)
	ed := authorized(t, edPub)
	k, err := parseKey(KeyInput{PublicKey: ed + " alice@laptop"})
	if err != nil || k.name != "alice@laptop" || !strings.HasPrefix(k.fingerprint, "SHA256:") || strings.Contains(k.authorized, "alice") {
		t.Fatalf("ed25519 %+v %v", k, err)
	}
	if _, err := parseKey(KeyInput{PublicKey: authorized(t, &ec.PublicKey)}); err != nil {
		t.Fatalf("ecdsa: %v", err)
	}
	for _, bad := range []string{
		authorized(t, &small.PublicKey),
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----",
		`command="rm -rf /" ` + ed,
		ed + "\n" + ed,
		"ssh-dss AAAAB3NzaC1kc3MAAACB",
		"",
	} {
		if _, err := parseKey(KeyInput{PublicKey: bad}); err == nil {
			t.Errorf("accepted %.40q", bad)
		}
	}
}

func TestGeneratePassword(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p := GeneratePassword()
		if len(p) != 29 || strings.Count(p, "-") != 5 || strings.ContainsAny(p, "0O1lI") || seen[p] {
			t.Fatalf("password %q", p)
		}
		seen[p] = true
	}
}
