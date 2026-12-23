package versions

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/releasekey"
)

func TestTagFeed(t *testing.T) {
	for feed, want := range map[string]string{
		"https://git.example.org/api/v4/projects/group%2Fproject/releases/permalink/latest": "https://git.example.org/api/v4/projects/group%2Fproject/releases/v1.22.0",
		"https://api.github.com/repos/o/r/releases/latest":                                  "https://api.github.com/repos/o/r/releases/tags/v1.22.0",
		"https://git.example.org/releases/permalink/latest?x=1":                             "https://git.example.org/releases/v1.22.0?x=1",
		"https://example.org/feed.json":                                                     "",
		"":                                                                                  "",
	} {
		if got := tagFeed(feed, "v1.22.0"); got != want {
			t.Errorf("tagFeed(%q) = %q, want %q", feed, got, want)
		}
	}
}

// TestOwnRelease: Core serves install.sh the signed manifest of the release
// it runs: the newest release it checked when that is its own, else the one
// it kept, else its own release fetched by tag from the feed (not more
// than once per retry period after a failure). Development builds, other
// versions and bad signatures give nothing.
func TestOwnRelease(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schemaName := "versions_own_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }

	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	t.Setenv(releasekey.Env, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	_, otherKey, _ := ed25519.GenerateKey(rand.Reader)
	sign := func(version string, k ed25519.PrivateKey) (string, string, []byte) {
		payload, _ := json.Marshal(releasekey.Manifest{Version: version, Images: map[string]releasekey.Image{"agent": {Repository: "r/agent", Digest: "sha256:" + strings.Repeat("a", 64)}},
			Binaries: map[string]string{"linux-amd64": "sha256:" + strings.Repeat("b", 64)}})
		return base64.StdEncoding.EncodeToString(payload), base64.StdEncoding.EncodeToString(ed25519.Sign(k, payload)), payload
	}
	setLatest := func(manifest, signature string) {
		t.Helper()
		if _, err := db.Exec(ctx, `UPDATE version_settings SET manifest=$1,manifest_signature=$2`, manifest, signature); err != nil {
			t.Fatal(err)
		}
	}

	// The feed: its own release by tag, counted.
	var asked atomic.Int32
	tagged := map[string]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/releases/{tag}", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		body, ok := tagged[r.PathValue("tag")]
		if !ok {
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"404 Not found"}`))
			return
		}
		w.Write([]byte(body))
	})
	feed := httptest.NewTLSServer(mux)
	defer feed.Close()
	m.Client = feed.Client()
	if _, err = db.Exec(ctx, `UPDATE version_settings SET feed=$1`, feed.URL+"/api/releases/permalink/latest"); err != nil {
		t.Fatal(err)
	}

	// A development build has no release.
	m.Current = "dev"
	if _, _, err = m.OwnRelease(ctx); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Fatalf("dev: %v", err)
	}
	if asked.Load() != 0 {
		t.Fatal("a development build asked the feed")
	}

	// The newest release checked is Core's own: served, and kept.
	m.Current = "1.22.0"
	manifest, signature, payload := sign("1.22.0", key)
	setLatest(manifest, signature)
	got, sig, err := m.OwnRelease(ctx)
	if err != nil || string(got) != string(payload) || sig != signature {
		t.Fatalf("latest: %v %q %q", err, got, sig)
	}
	// A newer release replaces the newest one; Core still has its own.
	newer, newerSig, _ := sign("1.23.0", key)
	setLatest(newer, newerSig)
	if got, _, err = m.OwnRelease(ctx); err != nil || string(got) != string(payload) {
		t.Fatalf("kept: %v %q", err, got)
	}
	if asked.Load() != 0 {
		t.Fatal("Core asked the feed for a release it kept")
	}

	// A manifest for another version, or not signed with the release key,
	// is never served. Core asks the feed for its own release, which has
	// none yet, and does not ask again within the retry period.
	if _, err = db.Exec(ctx, `UPDATE version_settings SET own_manifest='',own_manifest_signature=''`); err != nil {
		t.Fatal(err)
	}
	forged, forgedSig, _ := sign("1.22.0", otherKey)
	setLatest(forged, forgedSig)
	if _, _, err = m.OwnRelease(ctx); err == nil {
		t.Fatal("a manifest signed with another key was served")
	}
	if asked.Load() != 1 {
		t.Fatalf("asked the feed %d times", asked.Load())
	}
	tagged["v1.22.0"] = `{"tag_name":"v1.22.0","description":"Notes\n<!-- ` + manifestMarker + manifest + ` -->\n<!-- ` + signatureMarker + signature + ` -->"}`
	if _, _, err = m.OwnRelease(ctx); err != ErrNoOwnRelease || asked.Load() != 1 {
		t.Fatalf("within the retry period: %v, asked %d", err, asked.Load())
	}
	// After it, Core fetches its release by tag, checks it and keeps it.
	now = now.Add(ownRetry + time.Second)
	if got, sig, err = m.OwnRelease(ctx); err != nil || string(got) != string(payload) || sig != signature || asked.Load() != 2 {
		t.Fatalf("by tag: %v %q, asked %d", err, got, asked.Load())
	}
	now = now.Add(ownRetry + time.Second)
	if _, _, err = m.OwnRelease(ctx); err != nil || asked.Load() != 2 {
		t.Fatalf("kept from the feed: %v, asked %d", err, asked.Load())
	}

	// A release by tag whose manifest names another version is refused.
	m.Current = "1.21.0"
	tagged["v1.21.0"] = `{"tag_name":"v1.21.0","description":"<!-- ` + manifestMarker + newer + ` -->\n<!-- ` + signatureMarker + newerSig + ` -->"}`
	if _, _, err = m.OwnRelease(ctx); err == nil || !strings.Contains(err.Error(), "no signed manifest for 1.21.0") {
		t.Fatalf("other version by tag: %v", err)
	}
}
