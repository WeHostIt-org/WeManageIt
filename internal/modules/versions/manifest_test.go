package versions

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
)

const testDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func signed(t *testing.T, payload string) (pub []byte, manifest, signature string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	sum := sha256.Sum256([]byte(payload))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), base64.StdEncoding.EncodeToString([]byte(payload)), base64.StdEncoding.EncodeToString(sig)
}

func TestVerifyManifest(t *testing.T) {
	// The shape scripts/release-sign.sh writes, with the bundled runner.
	payload := `{"version":"1.4.0","images":{"server":{"repository":"r/server","digest":"` + testDigest + `"},"runner":{"repository":"r/runner","digest":"` + testDigest + `"}}}`
	pub, manifest, signature := signed(t, payload)
	key, err := parseKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	notes := "Notes\n\n<!-- " + manifestMarker + manifest + " -->\n<!-- " + signatureMarker + signature + " -->\n"
	gotManifest, gotSignature := extractManifest(notes)
	if gotManifest != manifest || gotSignature != signature {
		t.Fatalf("extract: %q %q", gotManifest, gotSignature)
	}
	m, err := verifyManifest(key, gotManifest, gotSignature)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.4.0" || m.Images["server"].Digest != testDigest || m.Images["runner"].Repository != "r/runner" {
		t.Fatalf("manifest: %+v", m)
	}

	// Another payload under the same signature.
	forged := base64.StdEncoding.EncodeToString([]byte(strings.Replace(payload, "1.4.0", "1.5.0", 1)))
	if _, err := verifyManifest(key, forged, signature); err == nil {
		t.Fatal("a changed manifest verified")
	}
	// Another key.
	otherPub, _, _ := signed(t, payload)
	other, _ := parseKey(otherPub)
	if _, err := verifyManifest(other, manifest, signature); err == nil {
		t.Fatal("verified with another key")
	}
	// Unsigned releases.
	if _, err := verifyManifest(key, "", ""); err == nil {
		t.Fatal("an unsigned release verified")
	}
}

func TestVerifyManifestChecksContent(t *testing.T) {
	for _, payload := range []string{
		`{"version":"","images":{}}`,
		`{"version":"0.0.0-git.abc","images":{}}`,
		`{"version":"1.0.0","images":{"server":{"digest":"sha256:abc"}}}`,
		`{"version":"1.0.0","images":{"server":{"digest":"latest"}}}`,
	} {
		pub, manifest, signature := signed(t, payload)
		key, _ := parseKey(pub)
		if _, err := verifyManifest(key, manifest, signature); err == nil {
			t.Errorf("%s verified", payload)
		}
	}
}

func TestEd25519Key(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	key, err := parseKey(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"version":"2.0.0","images":{"agent":{"digest":"` + testDigest + `"}}}`)
	sig := ed25519.Sign(priv, payload)
	if _, err := verifyManifest(key, base64.StdEncoding.EncodeToString(payload), base64.StdEncoding.EncodeToString(sig)); err != nil {
		t.Fatal(err)
	}
}

func TestNoKey(t *testing.T) {
	// The placeholder file has no PEM block.
	if _, err := parseKey([]byte("no key yet\n")); err != errNoKey {
		t.Fatalf("got %v", err)
	}
	t.Setenv(ReleaseKeyEnv, "")
	if _, err := parseKey(releaseKeyPEM); err != nil && err != errNoKey {
		t.Fatalf("built-in key: %v", err)
	}
}

func TestForDesktop(t *testing.T) {
	pub, manifest, signature := signed(t, `{"version":"1.4.0","images":{}}`)
	key, err := parseKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if got := forDesktop(key, "1.4.0", manifest, signature); got.Manifest != manifest || got.Signature != signature || got.Version != "1.4.0" {
		t.Fatalf("verified manifest not passed on: %+v", got)
	}
	otherPub, _, _ := signed(t, "{}")
	other, _ := parseKey(otherPub)
	if got := forDesktop(other, "1.4.0", manifest, signature); got.Manifest != "" || got.Signature != "" || got.Version != "1.4.0" {
		t.Fatalf("manifest signed by another key passed on: %+v", got)
	}
	if got := forDesktop(nil, "", manifest, signature); got.Manifest != "" {
		t.Fatalf("passed on without a key: %+v", got)
	}
}

func TestDesktopFileFor(t *testing.T) {
	payload := `{"version":"1.4.0","images":{},"desktop":{"files":{"windows-x86_64-msi":{"name":"WeManageIt-Desktop-1.4.0-x64.msi","url":"https://git.example/p/msi","sha256":"ab"},"linux-x86_64-appimage":{"name":"x","url":"http://git.example/p/x","sha256":"ab"}}}}`
	pub, manifest, signature := signed(t, payload)
	key, _ := parseKey(pub)
	f, err := desktopFileFor(key, manifest, signature, "windows-x86_64-msi")
	if err != nil || f.URL != "https://git.example/p/msi" {
		t.Fatalf("file: %+v %v", f, err)
	}
	if _, err = desktopFileFor(key, manifest, signature, "linux-x86_64-appimage"); err == nil {
		t.Fatal("an http address was accepted")
	}
	if _, err = desktopFileFor(key, manifest, signature, "macos-universal-dmg"); err == nil {
		t.Fatal("a missing platform was found")
	}
	otherPub, _, _ := signed(t, "{}")
	other, _ := parseKey(otherPub)
	if _, err = desktopFileFor(other, manifest, signature, "windows-x86_64-msi"); err == nil {
		t.Fatal("a manifest signed by another key was used")
	}
	if !sameHost("https://git.example/api/v4/x", "https://git.example/p/msi") || sameHost("https://git.example/x", "https://other.example/x") || sameHost("https://git.example/x", "http://git.example/x") {
		t.Fatal("sameHost")
	}
}
