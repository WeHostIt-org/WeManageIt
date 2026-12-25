// Package supporter reads supporter keys: an optional thank-you that shows
// a badge and unlocks nothing (docs/SUPPORTER-KEY.md). A key is a small
// signed note, checked offline against a public key built in here. Nothing
// else in WeManageIt may depend on whether an installation has one.
package supporter

import (
	"crypto/ed25519"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// builtIn is the public half of the key supporter keys are signed with. A
// build without one accepts none.
//
//go:embed supporter-signing.pub
var builtIn []byte

// Env overrides the built-in public key (PEM), for forks and tests.
const Env = "WMI_SUPPORTER_PUBLIC_KEY"

const (
	prefix = "WMI-SUPPORTER-1."
	// signedFor keeps a signature made for a supporter key from standing
	// for anything else signed with the same key, and the other way round.
	signedFor = "wemanageit supporter key 1\n"
	maxKey    = 1024
	maxName   = 80
)

// Key is what a supporter key says.
type Key struct {
	// ID tells keys apart; Name is who it thanks, as they asked to be shown.
	ID    string `json:"id"`
	Name  string `json:"name"`
	Since string `json:"since"`
}

// ErrNoKey is returned by builds without a supporter signing key.
var ErrNoKey = errors.New("This build has no key to check supporter keys with")

var errInvalid = errors.New("This is not a valid supporter key. Copy the whole key, from WMI-SUPPORTER to its end")

// PublicKey reads the key supporter keys are checked with.
func PublicKey() (ed25519.PublicKey, error) {
	raw := builtIn
	if v := strings.TrimSpace(os.Getenv(Env)); v != "" {
		raw = []byte(v)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, ErrNoKey
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("The supporter public key cannot be read")
	}
	key, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("The supporter public key must be an Ed25519 key")
	}
	return key, nil
}

func (k Key) check() error {
	if k.ID == "" || len(k.ID) > 64 {
		return errors.New("A supporter key needs an ID of at most 64 characters")
	}
	if k.Name == "" || utf8.RuneCountInString(k.Name) > maxName || strings.TrimSpace(k.Name) != k.Name {
		return errors.New("A supporter key needs a name of at most 80 characters")
	}
	for _, r := range k.Name {
		if !unicode.IsPrint(r) {
			return errors.New("The name has a character that cannot be shown")
		}
	}
	if _, err := time.Parse(time.DateOnly, k.Since); err != nil {
		return errors.New("The date must look like 2027-01-31")
	}
	return nil
}

func signed(payload []byte) []byte { return append([]byte(signedFor), payload...) }

// Sign makes a supporter key.
func Sign(private ed25519.PrivateKey, k Key) (string, error) {
	if err := k.check(); err != nil {
		return "", err
	}
	payload, err := json.Marshal(k)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return prefix + enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(private, signed(payload))), nil
}

// Read checks a supporter key and says what is in it. Spaces and line
// breaks from copying are ignored.
func Read(public ed25519.PublicKey, text string) (Key, error) {
	if len(text) > 2*maxKey {
		return Key{}, errInvalid
	}
	text = strings.Join(strings.Fields(text), "")
	body, ok := strings.CutPrefix(text, prefix)
	if !ok || len(text) > maxKey {
		return Key{}, errInvalid
	}
	head, tail, ok := strings.Cut(body, ".")
	if !ok {
		return Key{}, errInvalid
	}
	enc := base64.RawURLEncoding.Strict()
	payload, err := enc.DecodeString(head)
	if err != nil {
		return Key{}, errInvalid
	}
	sig, err := enc.DecodeString(tail)
	if err != nil || !ed25519.Verify(public, signed(payload), sig) {
		return Key{}, errInvalid
	}
	var k Key
	if json.Unmarshal(payload, &k) != nil || k.check() != nil {
		return Key{}, errInvalid
	}
	return k, nil
}
