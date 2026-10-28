// Package releasekey checks WeManageIt releases: the release job signs a
// manifest naming the digest of each image and agent binary it published
// (scripts/release-sign.sh), and Core and agents verify it with the release
// signing key built in here before installing anything. It is small so the
// agent can carry it. See docs/security/04-release-integrity.md.
package releasekey

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// builtIn is the release signing key's public half (cosign.pub). A build
// without one cannot upgrade anything.
//
//go:embed release-signing.pub
var builtIn []byte

// Env overrides the built-in key, for builds of a fork that publishes its
// own releases.
const Env = "WMI_RELEASE_PUBLIC_KEY"

// Manifest is a release's signed list of image and agent binary digests.
// Binaries maps a platform, as Core serves the agent for it (linux-amd64,
// linux-arm64, linux-arm), to the binary's digest (sha256:…); releases
// signed before native agent upgrades have none.
type Manifest struct {
	Version  string            `json:"version"`
	Images   map[string]Image  `json:"images"`
	Binaries map[string]string `json:"binaries,omitempty"`
}

// Image is one published image: where it was pushed and the digest of its
// multi-platform index.
type Image struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
}

// DigestPattern is a SHA-256 digest as manifests give it.
var DigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ErrNoKey is returned by builds without a release signing key.
var ErrNoKey = errors.New("This build has no release signing key, so it cannot check that a release is genuine")

// Key reads the release public key: WMI_RELEASE_PUBLIC_KEY (PEM) when set,
// otherwise the one built in.
func Key() (crypto.PublicKey, error) {
	raw := builtIn
	if v := strings.TrimSpace(os.Getenv(Env)); v != "" {
		raw = []byte(v)
	}
	return Parse(raw)
}

// Parse reads a PEM public key: ECDSA (cosign) or Ed25519.
func Parse(raw []byte) (crypto.PublicKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, ErrNoKey
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("The release signing key cannot be read: " + err.Error())
	}
	switch key.(type) {
	case *ecdsa.PublicKey, ed25519.PublicKey:
		return key, nil
	}
	return nil, errors.New("The release signing key must be an ECDSA (cosign) or Ed25519 key")
}

// Verify checks a base64 manifest's base64 signature (cosign sign-blob:
// ECDSA over its SHA-256, or Ed25519) and reads it, with every digest it
// names well formed.
func Verify(key crypto.PublicKey, manifest, signature string) (Manifest, error) {
	if manifest == "" || signature == "" {
		return Manifest{}, errors.New("The release is not signed")
	}
	payload, err := base64.StdEncoding.DecodeString(manifest)
	if err != nil {
		return Manifest{}, errors.New("The release manifest is not valid base64")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return Manifest{}, errors.New("The release signature is not valid base64")
	}
	ok := false
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		sum := sha256.Sum256(payload)
		ok = ecdsa.VerifyASN1(k, sum[:], sig)
	case ed25519.PublicKey:
		ok = ed25519.Verify(k, payload, sig)
	}
	if !ok {
		return Manifest{}, errors.New("The release signature does not match the release signing key; the release was not installed")
	}
	var m Manifest
	if err = json.Unmarshal(payload, &m); err != nil {
		return Manifest{}, errors.New("The signed release manifest cannot be read")
	}
	if _, ok := Parse3(m.Version); !ok {
		return Manifest{}, errors.New("The signed release manifest has no valid version")
	}
	for name, img := range m.Images {
		if !DigestPattern.MatchString(img.Digest) {
			return Manifest{}, errors.New("The signed release manifest has an invalid digest for " + name)
		}
	}
	for name, d := range m.Binaries {
		if !DigestPattern.MatchString(d) {
			return Manifest{}, errors.New("The signed release manifest has an invalid digest for the " + name + " agent")
		}
	}
	return m, nil
}

// Parse3 reads X.Y.Z (with an optional v and pre-release); ok is false for
// development builds (dev, 0.0.0-git.*).
func Parse3(v string) ([3]int, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		if strings.HasPrefix(v, "0.0.0-git") {
			return [3]int{}, false
		}
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// Compare orders two versions: -1, 0 or 1, and false when either is a
// development build.
func Compare(a, b string) (int, bool) {
	x, ok1 := Parse3(a)
	y, ok2 := Parse3(b)
	if !ok1 || !ok2 {
		return 0, false
	}
	for i := range 3 {
		if x[i] != y[i] {
			if x[i] < y[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// BuiltIn is the built-in key (PEM), empty in builds without one.
func BuiltIn() []byte { return builtIn }
