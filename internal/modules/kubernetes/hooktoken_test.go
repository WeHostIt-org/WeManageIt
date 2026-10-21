package kubernetes

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
)

func TestHookTokenPrefersHeaders(t *testing.T) {
	h := http.Header{}
	if got := hookToken(h, "q", true); got != "q" {
		t.Fatalf("query fallback: %q", got)
	}
	h.Set("X-Gitlab-Token", "gl")
	if got := hookToken(h, "q", true); got != "gl" {
		t.Fatalf("gitlab header should win over query: %q", got)
	}
	if got := hookToken(h, "q", false); got != "q" {
		t.Fatalf("gitlab header used where it is not accepted: %q", got)
	}
	h.Set("X-WMI-Token", "wmi")
	if got := hookToken(h, "q", true); got != "wmi" {
		t.Fatalf("X-WMI-Token: %q", got)
	}
	h.Set("Authorization", "Bearer  bear ")
	if got := hookToken(h, "q", true); got != "bear" {
		t.Fatalf("bearer: %q", got)
	}
	h.Set("Authorization", "Basic abc")
	if got := hookToken(h, "q", true); got != "wmi" {
		t.Fatalf("non-bearer authorization used: %q", got)
	}
}

func TestCheckHookHeaderWinsOverQuery(t *testing.T) {
	secret := "s3cret"
	h := http.Header{}
	if !checkHook(secret, nil, h, secret) {
		t.Fatal("query token (legacy) rejected")
	}
	h.Set("Authorization", "Bearer "+secret)
	if !checkHook(secret, nil, h, "") {
		t.Fatal("bearer token rejected")
	}
	// A wrong header token is not rescued by a right query token.
	h.Set("Authorization", "Bearer wrong")
	if checkHook(secret, nil, h, secret) {
		t.Fatal("query token used although a header token was sent")
	}
	if checkHook("", nil, http.Header{}, "") {
		t.Fatal("empty secret accepted")
	}
	body := []byte(`{"ref":"refs/heads/main"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig := http.Header{}
	sig.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	if !checkHook(secret, body, sig, "") {
		t.Fatal("signature rejected")
	}
}

func TestClaimQueriesAreConditional(t *testing.T) {
	for table, q := range claimQueries {
		if !strings.HasPrefix(q, "UPDATE "+table+" SET") || !strings.Contains(q, " IS NULL OR ") {
			t.Fatalf("%s: claim is not a single conditional UPDATE: %s", table, q)
		}
	}
}
