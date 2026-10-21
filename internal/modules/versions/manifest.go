package versions

import (
	"context"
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
	"strings"
)

// Release manifests. The release job signs a manifest that names the
// digest of each image it published, and puts it with its signature in the
// release description (scripts/release-sign.sh). In-app upgrades only
// install an image whose digest a manifest signed with the release key
// names, pulled by that digest. See docs/security/04-release-integrity.md.
const (
	manifestMarker  = "wemanageit-release-manifest:"
	signatureMarker = "wemanageit-release-signature:"
)

// releaseKeyPEM is the release signing key's public half (cosign.pub). A
// build without one cannot upgrade itself.
//
//go:embed release-signing.pub
var releaseKeyPEM []byte

// ReleaseKeyEnv overrides the built-in key, for builds of a fork that
// publishes its own releases.
const ReleaseKeyEnv = "WMI_RELEASE_PUBLIC_KEY"

// Manifest is a release's signed list of image digests.
type Manifest struct {
	Version string                   `json:"version"`
	Images  map[string]ManifestImage `json:"images"`
}

// ManifestImage is one published image: where it was pushed and the digest
// of its multi-platform index.
type ManifestImage struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
}

var (
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	markerValue   = regexp.MustCompile(`^[A-Za-z0-9+/=]+`)
)

var errNoKey = errors.New("This build of Core has no release signing key, so it cannot check that a release is genuine; upgrade where Core is deployed")

// releaseKey reads the release public key: WMI_RELEASE_PUBLIC_KEY (PEM)
// when set, otherwise the one built in.
func releaseKey() (crypto.PublicKey, error) {
	raw := releaseKeyPEM
	if v := strings.TrimSpace(os.Getenv(ReleaseKeyEnv)); v != "" {
		raw = []byte(v)
	}
	return parseKey(raw)
}

func parseKey(raw []byte) (crypto.PublicKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errNoKey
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

// extractManifest finds the base64 manifest and signature in a release
// description; both are empty when it has none.
func extractManifest(text string) (manifest, signature string) {
	find := func(marker string) string {
		i := strings.Index(text, marker)
		if i < 0 {
			return ""
		}
		return markerValue.FindString(strings.TrimLeft(text[i+len(marker):], " "))
	}
	return find(manifestMarker), find(signatureMarker)
}

// verifyManifest checks a base64 manifest's base64 signature (cosign
// sign-blob: ECDSA over its SHA-256, or Ed25519) and reads it.
func verifyManifest(key crypto.PublicKey, manifest, signature string) (Manifest, error) {
	if manifest == "" || signature == "" {
		return Manifest{}, errors.New("The release is not signed; upgrade where Core is deployed")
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
	if _, ok := parse(m.Version); !ok {
		return Manifest{}, errors.New("The signed release manifest has no valid version")
	}
	for name, img := range m.Images {
		if !digestPattern.MatchString(img.Digest) {
			return Manifest{}, errors.New("The signed release manifest has an invalid digest for " + name)
		}
	}
	return m, nil
}

// signedImage returns the digest the latest release's signed manifest gives
// for image (server or agent), which must be for version.
func (m *Module) signedImage(ctx context.Context, image, version string) (ManifestImage, error) {
	key, err := releaseKey()
	if err != nil {
		return ManifestImage{}, err
	}
	var manifest, signature string
	if err = m.DB.QueryRow(ctx, `SELECT manifest,manifest_signature FROM version_settings`).Scan(&manifest, &signature); err != nil {
		return ManifestImage{}, err
	}
	man, err := verifyManifest(key, manifest, signature)
	if err != nil {
		return ManifestImage{}, err
	}
	if c, ok := Compare(man.Version, version); !ok || c != 0 {
		return ManifestImage{}, errors.New("The release feed has no signed release for " + version + "; check for releases again")
	}
	img, ok := man.Images[image]
	if !ok {
		return ManifestImage{}, errors.New("The signed release names no " + image + " image")
	}
	return img, nil
}
