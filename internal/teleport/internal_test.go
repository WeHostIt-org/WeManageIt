package teleport

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Teleport hands host authorities back as authorized_keys or known_hosts
// lines.
func TestHostCAKeys(t *testing.T) {
	a, b := key(t), key(t)
	raw := string(ssh.MarshalAuthorizedKey(a)) + "\n@cert-authority *.example.org,example.org " + string(ssh.MarshalAuthorizedKey(b)) + "\ngarbage\n"
	keys := hostCAKeys([]byte(raw))
	if len(keys) != 2 || string(keys[0].Marshal()) != string(a.Marshal()) || string(keys[1].Marshal()) != string(b.Marshal()) {
		t.Fatalf("keys = %v", keys)
	}
}

func key(t *testing.T) ssh.PublicKey {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
