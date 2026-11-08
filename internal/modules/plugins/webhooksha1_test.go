package plugins

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/pluginkit"
)

// TestWebhookSHA1 checks hmac-sha1 signatures, as Taiga sends them: a
// hex HMAC-SHA1 of the body in X-TAIGA-WEBHOOK-SIGNATURE.
func TestWebhookSHA1(t *testing.T) {
	body := []byte(`{"action":"create"}`)
	mac := hmac.New(sha1.New, []byte("s3"))
	mac.Write(body)
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("X-Taiga-Webhook-Signature", hex.EncodeToString(mac.Sum(nil)))
	h := &pluginkit.Webhook{Verify: "hmac-sha1", Header: "X-Taiga-Webhook-Signature"}
	if !verifyWebhook(h, "s3", r, body) || verifyWebhook(h, "other", r, body) || verifyWebhook(h, "s3", r, []byte("changed")) {
		t.Fatal("hmac-sha1 signature")
	}
	sha := hmac.New(sha256.New, []byte("s3"))
	sha.Write(body)
	r.Header.Set("X-Taiga-Webhook-Signature", hex.EncodeToString(sha.Sum(nil)))
	if verifyWebhook(h, "s3", r, body) {
		t.Fatal("a SHA-256 signature is not a SHA-1 one")
	}
	r.Header.Set("X-Taiga-Webhook-Signature", "sha1="+hex.EncodeToString(mac.Sum(nil)))
	if !verifyWebhook(h, "s3", r, body) {
		t.Fatal("a sha1= prefix")
	}
}
