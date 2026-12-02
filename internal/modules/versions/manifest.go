package versions

import (
	"context"
	"crypto"
	"errors"
	"regexp"
	"strings"

	"wemanageit/internal/releasekey"
)

// Release manifests. The release job signs a manifest that names the
// digest of each image and agent binary it published, and puts it with its signature in the
// release description (scripts/release-sign.sh). In-app upgrades only
// install an image whose digest a manifest signed with the release key
// names, pulled by that digest. See docs/security/04-release-integrity.md.
const (
	manifestMarker  = "wemanageit-release-manifest:"
	signatureMarker = "wemanageit-release-signature:"
)

// releaseKeyPEM is the release signing key's public half (cosign.pub),
// built into the releasekey package, which agents carry too.
var releaseKeyPEM = releasekey.BuiltIn()

// ReleaseKeyEnv overrides the built-in key, for builds of a fork that
// publishes its own releases.
const ReleaseKeyEnv = releasekey.Env

// Manifest is a release's signed list of image and agent binary digests.
type Manifest = releasekey.Manifest

// ManifestImage is one published image: where it was pushed and the digest
// of its multi-platform index.
type ManifestImage = releasekey.Image

var markerValue = regexp.MustCompile(`^[A-Za-z0-9+/=]+`)

var errNoKey = errors.New("This build of Core has no release signing key, so it cannot check that a release is genuine; upgrade where Core is deployed")

// releaseKey reads the release public key: WMI_RELEASE_PUBLIC_KEY (PEM)
// when set, otherwise the one built in.
func releaseKey() (crypto.PublicKey, error) {
	return keyOrNone(releasekey.Key())
}

func parseKey(raw []byte) (crypto.PublicKey, error) {
	return keyOrNone(releasekey.Parse(raw))
}

func keyOrNone(key crypto.PublicKey, err error) (crypto.PublicKey, error) {
	if errors.Is(err, releasekey.ErrNoKey) {
		return nil, errNoKey
	}
	return key, err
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

// verifyManifest checks a base64 manifest's base64 signature and reads it
// (releasekey.Verify).
func verifyManifest(key crypto.PublicKey, manifest, signature string) (Manifest, error) {
	if manifest == "" || signature == "" {
		return Manifest{}, errors.New("The release is not signed; upgrade where Core is deployed")
	}
	return releasekey.Verify(key, manifest, signature)
}

// signedRelease reads and verifies the latest release's signed manifest,
// which must be for version, with its base64 form and signature.
func (m *Module) signedRelease(ctx context.Context, version string) (man Manifest, manifest, signature string, err error) {
	key, err := releaseKey()
	if err != nil {
		return Manifest{}, "", "", err
	}
	if err = m.DB.QueryRow(ctx, `SELECT manifest,manifest_signature FROM version_settings`).Scan(&manifest, &signature); err != nil {
		return Manifest{}, "", "", err
	}
	if man, err = verifyManifest(key, manifest, signature); err != nil {
		return Manifest{}, "", "", err
	}
	if c, ok := Compare(man.Version, version); !ok || c != 0 {
		return Manifest{}, "", "", errors.New("The release feed has no signed release for " + version + "; check for releases again")
	}
	return man, manifest, signature, nil
}

// serverImage is Core's own image in the signed manifest: its edition's
// (ImageKey), or "server", the full edition's.
func (m *Module) serverImage() string {
	if m.ImageKey != "" {
		return m.ImageKey
	}
	return "server"
}

// signedImage returns the digest the latest release's signed manifest gives
// for image (Core's, see serverImage, or agent), which must be for version.
func (m *Module) signedImage(ctx context.Context, image, version string) (ManifestImage, error) {
	man, _, _, err := m.signedRelease(ctx, version)
	if err != nil {
		return ManifestImage{}, err
	}
	img, ok := man.Images[image]
	if !ok {
		return ManifestImage{}, errors.New("The signed release names no " + image + " image")
	}
	return img, nil
}
