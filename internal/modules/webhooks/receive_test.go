package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// TestReceiveAuthenticatesBeforeSlot checks that an unknown trigger and a bad
// signature answer the same 404, and that neither waits for (or takes) an
// intake slot: with every slot taken they still get 404, not 429.
func TestReceiveAuthenticatesBeforeSlot(t *testing.T) {
	vault, _ := platform.NewVault(bytes.Repeat([]byte{4}, 32))
	const secret = "s3cret"
	known := target{Trigger: Trigger{ID: "known", Enabled: true}, Sealed: vault.Seal(secret), Repo: gitmodule.Repo{Provider: "github"}}
	saved := lookupTarget
	lookupTarget = func(_ *Module, _ context.Context, id string) (target, error) {
		if id == "known" {
			return known, nil
		}
		return target{}, errors.New("no rows")
	}
	t.Cleanup(func() { lookupTarget = saved })
	m := &Module{Vault: vault, slots: make(chan struct{}, 1)}
	m.slots <- struct{}{} // intake is full
	mux := http.NewServeMux()
	mux.HandleFunc("POST /hooks/automation/{id}", m.receive)
	send := func(id, key string) *httptest.ResponseRecorder {
		body := []byte(`{"ref":"refs/heads/main"}`)
		r := httptest.NewRequest("POST", "/hooks/automation/"+id, bytes.NewReader(body))
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(body)
		r.Header.Set("X-Github-Event", "push")
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	unknown, bad := send("missing", secret), send("known", "wrong")
	if unknown.Code != 404 || bad.Code != 404 || unknown.Body.String() != bad.Body.String() {
		t.Fatalf("unknown %d %q, bad signature %d %q", unknown.Code, unknown.Body.String(), bad.Code, bad.Body.String())
	}
	if len(m.slots) != 1 {
		t.Fatal("slot state changed")
	}
	// An authenticated delivery reaches the slot check.
	if w := send("known", secret); w.Code != 429 {
		t.Fatalf("authenticated delivery: %d %s", w.Code, w.Body.String())
	}
}
