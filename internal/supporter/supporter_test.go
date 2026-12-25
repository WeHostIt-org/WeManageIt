package supporter

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupporterKey(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	want := Key{ID: "k-1", Name: "Example Games", Since: "2027-01-31"}
	text, err := Sign(private, want)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Read(public, text); err != nil || got != want {
		t.Fatalf("read %+v, %v", got, err)
	}
	// A key broken over lines by a mail program still reads.
	if _, err := Read(public, "  "+text[:40]+"\r\n "+text[40:]+"\n"); err != nil {
		t.Fatal(err)
	}

	other, _, _ := ed25519.GenerateKey(nil)
	if _, err := Read(other, text); err == nil {
		t.Fatal("a key signed by somebody else was accepted")
	}
	head, sig, _ := strings.Cut(strings.TrimPrefix(text, prefix), ".")
	forged := base64.RawURLEncoding.EncodeToString([]byte(`{"id":"k-1","name":"Somebody Else","since":"2027-01-31"}`))
	// A signature over the same words for no stated purpose is not a key.
	plain, _ := base64.RawURLEncoding.DecodeString(head)
	loose := base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, plain))
	for name, bad := range map[string]string{
		"empty": "", "prefix only": prefix, "no signature": prefix + head, "another name": prefix + forged + "." + sig,
		"no purpose": prefix + head + "." + loose, "cut short": text[:len(text)-4], "too long": text + strings.Repeat("A", 4096),
	} {
		if _, err := Read(public, bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, bad := range []Key{
		{Name: "A", Since: "2027-01-31"},
		{ID: "a", Since: "2027-01-31"},
		{ID: "a", Name: "A", Since: "yesterday"},
		{ID: "a", Name: "A\nB", Since: "2027-01-31"},
		{ID: "a", Name: strings.Repeat("n", 81), Since: "2027-01-31"},
	} {
		if _, err := Sign(private, bad); err == nil {
			t.Errorf("signed %+v", bad)
		}
	}
}

func TestPublicKey(t *testing.T) {
	t.Setenv(Env, "")
	if key, err := PublicKey(); err != nil && err != ErrNoKey || err == nil && len(key) != ed25519.PublicKeySize {
		t.Fatalf("the built-in key: %v", err)
	}
	public, _, _ := ed25519.GenerateKey(nil)
	der, _ := x509.MarshalPKIXPublicKey(public)
	t.Setenv(Env, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	if got, err := PublicKey(); err != nil || !got.Equal(public) {
		t.Fatalf("%v %v", got, err)
	}
	t.Setenv(Env, "nonsense")
	if _, err := PublicKey(); err != ErrNoKey {
		t.Fatal(err)
	}
}

// TestUnlocksNothing keeps the promise in docs/SUPPORTER-KEY.md: only the
// badge knows about supporter keys, so no feature can depend on one, and
// reading one needs no network.
func TestUnlocksNothing(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := map[string]bool{"internal/modules/versions/supporter.go": true, "cmd/supporterkey/main.go": true}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			src := string(raw)
			// The tenancy registry classifies every table by name, this one too.
			named := strings.Contains(src, "supporter_key") && rel != "internal/tenancy/registry.go"
			if !allowed[rel] && !strings.HasPrefix(rel, "internal/supporter/") && (strings.Contains(src, `"wemanageit/internal/supporter"`) || named) {
				t.Errorf("%s uses supporter keys; they may only show a badge", rel)
			}
			if strings.HasPrefix(rel, "internal/supporter/") && (strings.Contains(src, "\"net\"") || strings.Contains(src, "\"net/")) {
				t.Errorf("%s uses the network; supporter keys are read offline", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
