package platform

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
)

type Vault struct {
	aead cipher.AEAD
	key  []byte
}

func NewVault(key []byte) (*Vault, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(b)
	return &Vault{aead: a, key: append([]byte{}, key...)}, err
}

// Derive returns a key for one purpose, such as signing the audit chain,
// derived from the master key so it cannot be recomputed without it.
func (v *Vault) Derive(purpose string) []byte {
	h := hmac.New(sha256.New, v.key)
	h.Write([]byte("wemanageit:" + purpose))
	return h.Sum(nil)
}
func LoadKey(dir string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "master.key")
	b, err := os.ReadFile(p)
	if err == nil {
		return b, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	b = make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	_, err = f.Write(b)
	return b, err
}
func (v *Vault) Seal(s string) string {
	n := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(n); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(v.aead.Seal(n, n, []byte(s), nil))
}
func (v *Vault) Open(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) < v.aead.NonceSize() {
		return "", errors.New("invalid encrypted value")
	}
	n := v.aead.NonceSize()
	p, err := v.aead.Open(nil, b[:n], b[n:], nil)
	return string(p), err
}
