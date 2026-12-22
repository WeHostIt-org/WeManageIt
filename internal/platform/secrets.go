package platform

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
		// Core writes 32 bytes; a shorter key (AES-128 or -192) is refused
		// rather than quietly weakening every sealed value (audit 2026-11
		// L-16).
		if len(b) != 32 {
			return nil, fmt.Errorf("%s must hold a 32-byte key; it holds %d bytes", p, len(b))
		}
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

// MasterKey loads the master key from MASTER_KEY_FILE when it is set (a
// Docker or Kubernetes secret, or a file on another volume than the
// database snapshots), and otherwise from dataDir/master.key, created on
// first start.
func MasterKey(dataDir string) ([]byte, error) {
	if path := os.Getenv("MASTER_KEY_FILE"); path != "" {
		return LoadKeyFile(path)
	}
	return LoadKey(dataDir)
}

// LoadKeyFile reads an existing master key: 32 raw bytes, or 64 hex digits
// or 44 base64 characters with an optional trailing newline. It never
// creates the file, so a missing secret fails startup instead of quietly
// starting with a new key that cannot open the stored secrets.
func LoadKeyFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("MASTER_KEY_FILE: %w", err)
	}
	if len(b) == 32 {
		return b, nil
	}
	text := strings.TrimSpace(string(b))
	if k, err := hex.DecodeString(text); err == nil && len(k) == 32 {
		return k, nil
	}
	if k, err := base64.StdEncoding.DecodeString(text); err == nil && len(k) == 32 {
		return k, nil
	}
	return nil, errors.New("MASTER_KEY_FILE must hold a 32-byte key: raw, 64 hex digits or base64")
}

func (v *Vault) Seal(s string) string {
	n := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(n); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(v.aead.Seal(n, n, []byte(s), nil))
}
func (v *Vault) Open(s string) (string, error) {
	if strings.HasPrefix(s, sealedV2) {
		return "", errors.New("value is bound to a purpose; open it with OpenFor")
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) < v.aead.NonceSize() {
		return "", errors.New("invalid encrypted value")
	}
	n := v.aead.NonceSize()
	p, err := v.aead.Open(nil, b[:n], b[n:], nil)
	return string(p), err
}

// sealedV2 prefixes values sealed with SealFor. Base64 never contains a
// colon, so older values (Seal) are told apart by its absence.
const sealedV2 = "v2:"

// associated binds a sealed value to what it is for and the row it is
// stored in.
func associated(purpose, id string) []byte {
	return bytes.Join([][]byte{[]byte("wemanageit:sealed"), []byte(purpose), []byte(id)}, []byte{0})
}

// SealFor seals s for one purpose (such as "agents.ca") and row ID, as GCM
// associated data: a sealed value copied into another column or row, or
// swapped between rows in a database the attacker can write, no longer
// opens.
func (v *Vault) SealFor(purpose, id, s string) string {
	n := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(n); err != nil {
		panic(err)
	}
	return sealedV2 + base64.StdEncoding.EncodeToString(v.aead.Seal(n, n, []byte(s), associated(purpose, id)))
}

// SealBytesFor is SealFor for bytes: no copy of the plain bytes as a
// string, for large values such as backups. OpenBytesFor opens it.
func (v *Vault) SealBytesFor(purpose, id string, b []byte) string {
	n := make([]byte, v.aead.NonceSize(), v.aead.NonceSize()+len(b)+v.aead.Overhead())
	if _, err := rand.Read(n); err != nil {
		panic(err)
	}
	return sealedV2 + base64.StdEncoding.EncodeToString(v.aead.Seal(n, n, b, associated(purpose, id)))
}

// OpenBytesFor opens a value sealed by SealBytesFor (or SealFor) for the
// same purpose and ID.
func (v *Vault) OpenBytesFor(purpose, id, s string) ([]byte, error) {
	if !strings.HasPrefix(s, sealedV2) {
		return nil, errors.New("value is not bound to a purpose")
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, sealedV2))
	n := v.aead.NonceSize()
	if err != nil || len(b) < n {
		return nil, errors.New("invalid encrypted value")
	}
	p, err := v.aead.Open(b[n:n], b[:n], b[n:], associated(purpose, id))
	if err != nil {
		return nil, errors.New("encrypted value does not belong here (wrong purpose or row) or the master key changed")
	}
	return p, nil
}

// OpenBound is OpenFor without the migration: it refuses a value that is
// not bound to a purpose and row. Tables made after SealFor existed never
// held such a value, so one found there was put in by somebody else.
func (v *Vault) OpenBound(purpose, id, s string) (string, error) {
	b, err := v.OpenBytesFor(purpose, id, s)
	return string(b), err
}

// OpenFor opens a value sealed by SealFor for the same purpose and ID. It
// also opens a value sealed by Seal (no associated data) and reports it as
// legacy, so the caller re-seals it with SealFor: that is the migration,
// row by row, as values are read.
func (v *Vault) OpenFor(purpose, id, s string) (plain string, legacy bool, err error) {
	if !strings.HasPrefix(s, sealedV2) {
		plain, err = v.Open(s)
		return plain, err == nil, err
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, sealedV2))
	n := v.aead.NonceSize()
	if err != nil || len(b) < n {
		return "", false, errors.New("invalid encrypted value")
	}
	p, err := v.aead.Open(nil, b[:n], b[n:], associated(purpose, id))
	if err != nil {
		return "", false, errors.New("encrypted value does not belong here (wrong purpose or row) or the master key changed")
	}
	return string(p), false, nil
}
