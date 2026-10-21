package delivery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

func TestHookAuthorizedPrefersHeaders(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef01234567"
	body := []byte(`{"ref":"refs/heads/main"}`)
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))
	cases := []struct {
		name  string
		h     http.Header
		query string
		want  bool
	}{
		{"legacy query", h(), secret, true},
		{"no secret", h(), "", false},
		{"wrong query", h(), "nope", false},
		{"bearer", h("Authorization", "Bearer "+secret), "", true},
		{"wmi token", h("X-WMI-Token", secret), "", true},
		{"gitlab token", h("X-Gitlab-Token", secret), "", true},
		{"github signature", h("X-Hub-Signature-256", "sha256="+sig), "", true},
		{"gitea signature", h("X-Gitea-Signature", sig), "", true},
		{"forgejo signature", h("X-Forgejo-Signature", sig), "", true},
		{"bad signature", h("X-Hub-Signature-256", "sha256="+sig[:62]+"00"), "", false},
		{"header wins over query", h("X-Gitlab-Token", "wrong"), secret, false},
		{"bad bearer wins over query", h("Authorization", "Bearer wrong"), secret, false},
	}
	for _, c := range cases {
		if got := hookAuthorized(secret, c.h, c.query, body); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	if hookAuthorized("", http.Header{}, "", body) {
		t.Fatal("empty secret accepted")
	}
}

func TestGitSecretSealedAndLegacy(t *testing.T) {
	v, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	m := &Module{Vault: v}
	legacy := "0123456789abcdef0123456789abcdef01234567"
	s, isLegacy, err := m.openGitSecret(legacy)
	if err != nil || !isLegacy || s != legacy {
		t.Fatalf("legacy: %q %v %v", s, isLegacy, err)
	}
	sealed, err := m.sealedGitSecret(legacy)
	if err != nil || sealed == legacy {
		t.Fatalf("legacy not sealed: %v", err)
	}
	if s, isLegacy, err = m.openGitSecret(sealed); err != nil || isLegacy || s != legacy {
		t.Fatalf("sealed: %q %v %v", s, isLegacy, err)
	}
	if again, _ := m.sealedGitSecret(sealed); again != sealed {
		t.Fatal("a sealed secret should be kept")
	}
	fresh, err := m.sealedGitSecret("")
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err = m.openGitSecret(fresh); err != nil || !legacySecret.MatchString(s) {
		t.Fatalf("new secret: %q %v", s, err)
	}
	if _, _, err = m.openGitSecret("not-a-secret"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestPullSoonCoalesces(t *testing.T) {
	m := &Module{}
	release := make(chan struct{})
	var mu sync.Mutex
	runs := 0
	done := make(chan struct{}, 4)
	pull := func(ctx context.Context, ws string) error {
		mu.Lock()
		runs++
		first := runs == 1
		mu.Unlock()
		if first {
			<-release
		}
		done <- struct{}{}
		return nil
	}
	m.pullSoon("ws-coalesce", pull)
	for i := 0; i < 5; i++ {
		m.pullSoon("ws-coalesce", pull)
	}
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("pull did not run")
		}
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if runs != 2 {
		t.Fatalf("runs = %d, want 2 (one, then one more for the deliveries meanwhile)", runs)
	}
}
