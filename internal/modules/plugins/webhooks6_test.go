package plugins

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"wemanageit/internal/pluginkit"
)

// TestWebhooks6 checks API 6's signature formats: a prefixed base64 HMAC
// and a timestamped one within five minutes.
func TestWebhooks6(t *testing.T) {
	body := []byte(`{"ok":true}`)
	sign := func(text []byte) []byte {
		mac := hmac.New(sha256.New, []byte("s3"))
		mac.Write(text)
		return mac.Sum(nil)
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("X-Sig", "v1="+base64.StdEncoding.EncodeToString(sign(body)))
	h := &pluginkit.Webhook{Verify: "hmac-sha256", Header: "X-Sig", Prefix: "v1=", Encoding: "base64"}
	if !verifyWebhook(h, "s3", r, body) || verifyWebhook(h, "other", r, body) {
		t.Fatal("prefixed base64 signature")
	}
	now := time.Unix(1_800_000_000, 0)
	ts := fmt.Sprint(now.Unix())
	header := "t=" + ts + ",v1=" + hex.EncodeToString(sign([]byte(ts+"."+string(body))))
	th := &pluginkit.Webhook{Verify: "timestamped-hmac-sha256", Header: "Tailscale-Webhook-Signature"}
	if !verifyTimestamped(th, "s3", header, body, now) {
		t.Fatal("timestamped signature")
	}
	if verifyTimestamped(th, "s3", header, body, now.Add(6*time.Minute)) || verifyTimestamped(th, "s3", header, []byte("changed"), now) {
		t.Fatal("a stale or changed request must fail")
	}
}
