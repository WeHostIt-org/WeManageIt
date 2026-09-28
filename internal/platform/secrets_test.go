package platform

import (
	"bytes"
	"strings"
	"testing"
)

func TestVaultRoundTripAndTampering(t *testing.T) {
	v, err := NewVault(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	encrypted := v.Seal("private credential")
	if strings.Contains(encrypted, "private credential") {
		t.Fatal("plaintext leaked")
	}
	plain, err := v.Open(encrypted)
	if err != nil || plain != "private credential" {
		t.Fatal("round trip failed")
	}
	other, _ := NewVault(bytes.Repeat([]byte{8}, 32))
	if _, err = other.Open(encrypted); err == nil {
		t.Fatal("accepted wrong key")
	}
	if _, err = v.Open("invalid"); err == nil {
		t.Fatal("accepted malformed ciphertext")
	}
	if v.Seal("same") == v.Seal("same") {
		t.Fatal("nonce reused")
	}
}
func TestLoadKeyPersists(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadKey(dir)
	if err != nil || len(a) != 32 || !bytes.Equal(a, b) {
		t.Fatal("key did not persist")
	}
}
