package platform

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The master key can be replaced (internal/keyring). A Vault then holds a
// ring of keys instead of one:
//
//   - the master key seals everything written from now on;
//   - the data key is the installation's first master key. Values bound to a
//     purpose stay encrypted with it on the inside, and once the master key
//     was replaced they get an outer layer with the master key. The binding
//     of such a value is only known to the module that owns it, so an outer
//     layer is what lets every value move to a new master key;
//   - retired keys only open what a rotation did not reach, such as a file
//     on another Core's disk. They are kept sealed by the master key.
//
// Whoever has an old master key and the database therefore opens nothing:
// every value has the new master key on the outside.

// layered prefixes the outer layer. It begins as sealedV2 does, because it
// is still a value bound to a purpose.
const layered = sealedV2 + "m:"

var layerData = []byte("wemanageit:layer")

type vaultKey struct {
	raw  []byte
	aead cipher.AEAD
}

func newVaultKey(raw []byte) (vaultKey, error) {
	if len(raw) != 32 {
		return vaultKey{}, errors.New("a master key has 32 bytes")
	}
	b, err := aes.NewCipher(raw)
	if err != nil {
		return vaultKey{}, err
	}
	a, err := cipher.NewGCM(b)
	return vaultKey{append([]byte{}, raw...), a}, err
}

type ring struct {
	master, data vaultKey
	// open are the other keys values may still be sealed with.
	open []vaultKey
	// partner is the other key of a rotation under way.
	partner []byte
}

func (r *ring) layered() bool { return !hmac.Equal(r.master.raw, r.data.raw) }

// openAny decrypts b (nonce first) with whichever key fits.
func (r *ring) openAny(b, extra []byte) ([]byte, bool, error) {
	n := r.master.aead.NonceSize()
	if len(b) < n+r.master.aead.Overhead() {
		return nil, false, errors.New("invalid encrypted value")
	}
	p, err := r.master.aead.Open(nil, b[:n], b[n:], extra)
	if err == nil {
		return p, true, nil
	}
	for _, k := range r.open {
		if p, e := k.aead.Open(nil, b[:n], b[n:], extra); e == nil {
			return p, false, nil
		}
	}
	return nil, false, err
}

func (k vaultKey) seal(p, extra []byte) []byte {
	n := make([]byte, k.aead.NonceSize(), k.aead.NonceSize()+len(p)+k.aead.Overhead())
	if _, err := rand.Read(n); err != nil {
		panic(err)
	}
	return k.aead.Seal(n, n, p, extra)
}

// KeyID names a master key without revealing it.
func KeyID(key []byte) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("wemanageit:master-key-id"))
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Keys are what a Vault works with after SetKeys.
type Keys struct {
	// Master seals; Data is the first master key; Partner is the other key
	// of a rotation under way; Retired are older ones that only open.
	Master, Data, Partner []byte
	Retired               [][]byte
}

// SetKeys replaces the ring. Every module shares one Vault, so all of them
// use the new keys from their next call on.
func (v *Vault) SetKeys(k Keys) error {
	var r ring
	var err error
	if r.master, err = newVaultKey(k.Master); err != nil {
		return err
	}
	if r.data, err = newVaultKey(k.Data); err != nil {
		return err
	}
	r.partner = append([]byte{}, k.Partner...)
	seen := map[string]bool{string(k.Master): true, "": true}
	for _, raw := range append([][]byte{k.Data, k.Partner}, k.Retired...) {
		if seen[string(raw)] {
			continue
		}
		seen[string(raw)] = true
		o, err := newVaultKey(raw)
		if err != nil {
			return err
		}
		r.open = append(r.open, o)
	}
	v.ring.Store(&r)
	return nil
}

// Master returns the master key, for the keyring package.
func (v *Vault) Master() []byte { return v.ring.Load().master.raw }

// DeriveLive is Derive for what does not outlive a master key: signatures
// of cookies, forms and calls between Cores. They end with the key they
// were made with, so an old master key cannot forge new ones.
func (v *Vault) DeriveLive(purpose string) []byte {
	return derive(v.ring.Load().master.raw, purpose)
}

// DeriveAccepted are the keys DeriveLive may have used on another Core
// while the master key is being replaced.
func (v *Vault) DeriveAccepted(purpose string) [][]byte {
	r := v.ring.Load()
	out := [][]byte{derive(r.master.raw, purpose)}
	if len(r.partner) > 0 {
		out = append(out, derive(r.partner, purpose))
	}
	return out
}

// sealedToken finds what may be a sealed value, on its own or inside a
// document. A nonce and a tag alone are 28 bytes: 38 characters.
var sealedToken = regexp.MustCompile(`(?:v2:(?:m:)?)?[A-Za-z0-9+/]{38,}={0,2}`)

// SealedPattern is sealedToken for a database query.
const SealedPattern = `[A-Za-z0-9+/]{38}`

// Resealed is what Reseal found in one text.
type Resealed struct {
	// Moved values were sealed with another key and are now under the
	// master key.
	Moved int
	// Unknown values look bound to a purpose but are not this Core's.
	Unknown int
}

// Reseal returns s with every value in it sealed by the master key, also
// the values inside other sealed values. A text without any is returned as
// it is.
func (v *Vault) Reseal(s string) (string, Resealed) {
	return v.ring.Load().reseal(s, 0)
}

func (r *ring) reseal(s string, depth int) (string, Resealed) {
	var out Resealed
	if len(s) < 38 || depth > 4 {
		return s, out
	}
	moved := sealedToken.ReplaceAllStringFunc(s, func(t string) string {
		next, found := r.resealOne(t, depth)
		out.Moved += found.Moved
		out.Unknown += found.Unknown
		return next
	})
	return moved, out
}

func (r *ring) resealOne(t string, depth int) (string, Resealed) {
	switch {
	case strings.HasPrefix(t, layered):
		b, err := base64.StdEncoding.DecodeString(t[len(layered):])
		if err != nil {
			return t, Resealed{Unknown: 1}
		}
		inner, current, err := r.openAny(b, layerData)
		if err != nil {
			return t, Resealed{Unknown: 1}
		}
		if current && r.layered() {
			return t, Resealed{}
		}
		return r.layer(inner), Resealed{Moved: 1}
	case strings.HasPrefix(t, sealedV2):
		b, err := base64.StdEncoding.DecodeString(t[len(sealedV2):])
		if err != nil || !r.data.plausible(b) {
			return t, Resealed{Unknown: 1}
		}
		if !r.layered() {
			return t, Resealed{}
		}
		return r.layer(b), Resealed{Moved: 1}
	}
	b, err := base64.StdEncoding.DecodeString(t)
	if err != nil {
		return t, Resealed{}
	}
	plain, current, err := r.openAny(b, nil)
	if err != nil {
		return t, Resealed{} // Not a sealed value.
	}
	// A document that is sealed as a whole can hold sealed values too.
	next, found := r.reseal(string(plain), depth+1)
	if current && found.Moved == 0 {
		return t, found
	}
	if !current {
		found.Moved++
	}
	return base64.StdEncoding.EncodeToString(r.master.seal([]byte(next), nil)), found
}

// layer writes a bound value's bytes for storage: with the master key
// around them, or as they are when the master key is still the data key.
func (r *ring) layer(inner []byte) string {
	if !r.layered() {
		return sealedV2 + base64.StdEncoding.EncodeToString(inner)
	}
	return layered + base64.StdEncoding.EncodeToString(r.master.seal(inner, layerData))
}

// peel returns a stored bound value's inner bytes.
func (r *ring) peel(s string) ([]byte, error) {
	if rest, ok := strings.CutPrefix(s, layered); ok {
		b, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return nil, errors.New("invalid encrypted value")
		}
		b, _, err = r.openAny(b, layerData)
		if err != nil {
			return nil, errors.New("encrypted value was changed or the master key changed")
		}
		return b, nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, sealedV2))
	if err != nil {
		return nil, errors.New("invalid encrypted value")
	}
	return b, nil
}

// plausible tells a value of this key from a text that only looks like one.
// Its binding is not known here, so the tag cannot be checked; what the
// bytes decrypt to is only looked at to classify them, never used.
func (k vaultKey) plausible(b []byte) bool {
	n := k.aead.NonceSize()
	if len(b) < n+k.aead.Overhead() {
		return false
	}
	c, err := aes.NewCipher(k.raw)
	if err != nil {
		return false
	}
	body := b[n : len(b)-k.aead.Overhead()]
	if len(body) > 64 {
		body = body[:64]
	}
	iv := append(append([]byte{}, b[:n]...), 0, 0, 0, 2)
	p := make([]byte, len(body))
	cipher.NewCTR(c, iv).XORKeyStream(p, body)
	if strings.HasPrefix(string(p), "PK\x03\x04") || strings.HasPrefix(string(p), "\x1f\x8b") {
		return true
	}
	// The cut can split the last character.
	for i := 0; i < utf8.UTFMax && !utf8.Valid(p); i++ {
		if len(p) < 64-i {
			return false
		}
		p = p[:len(p)-1]
	}
	for _, c := range p {
		if c < 0x20 && c != '\n' && c != '\r' && c != '\t' {
			return false
		}
	}
	return true
}
