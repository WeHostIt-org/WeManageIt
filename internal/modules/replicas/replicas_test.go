package replicas

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestAccept restores the client address of a correctly signed forwarded
// request and refuses forged, altered or old ones.
func TestAccept(t *testing.T) {
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m := &Module{ID: "standby", key: vault.Derive("core-replicas")}
	var seen *http.Request
	h := m.Accept(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r }))
	forward := func(method, uri, client, scheme string, at time.Time) string {
		ts := strconv.FormatInt(at.Unix(), 10)
		return strings.Join([]string{"standby", ts, client, scheme, m.sign("standby", ts, client, scheme, method, uri)}, " ")
	}
	send := func(method, uri, header string) int {
		seen = nil
		r := httptest.NewRequest(method, uri, nil)
		r.RemoteAddr = "10.1.1.1:5000"
		r.Header.Set(forwardedHeader, header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := send("POST", "/api/x?y=1", forward("POST", "/api/x?y=1", "203.0.113.9:40000", "https", time.Now())); code != 200 || seen == nil {
		t.Fatalf("signed request %d", code)
	}
	if seen.RemoteAddr != "203.0.113.9:40000" || seen.Header.Get(forwardedHeader) != "" || platform.ClientAddress(seen) != "203.0.113.9" {
		t.Fatalf("client %q header %q", seen.RemoteAddr, seen.Header.Get(forwardedHeader))
	}
	for name, header := range map[string]string{
		"other path":  forward("POST", "/api/other", "203.0.113.9:40000", "https", time.Now()),
		"old":         forward("POST", "/api/x?y=1", "203.0.113.9:40000", "https", time.Now().Add(-2*time.Minute)),
		"forged":      "standby 1 127.0.0.1:1 https 00",
		"malformed":   "nonsense",
		"other key":   (&Module{key: []byte("other")}).sign("standby", "1", "127.0.0.1:1", "https", "POST", "/api/x?y=1"),
		"other actor": strings.Replace(forward("POST", "/api/x?y=1", "203.0.113.9:40000", "https", time.Now()), "203.0.113.9", "127.0.0.1", 1),
	} {
		if code := send("POST", "/api/x?y=1", header); code == 200 || seen != nil {
			t.Fatalf("%s accepted: %d", name, code)
		}
	}
	// Without the header the request passes unchanged.
	r := httptest.NewRequest("GET", "/", nil)
	h.ServeHTTP(httptest.NewRecorder(), r)
	if seen == nil || seen.RemoteAddr != r.RemoteAddr {
		t.Fatal("plain request")
	}
}

func TestAdvertiseURL(t *testing.T) {
	if u, err := AdvertiseURL("https://10.0.0.5:9387/", "0.0.0.0:9387", true); err != nil || u != "https://10.0.0.5:9387" {
		t.Fatalf("%q %v", u, err)
	}
	if _, err := AdvertiseURL("10.0.0.5:9387", "", true); err == nil {
		t.Fatal("accepted a URL without a scheme")
	}
	if u, err := AdvertiseURL("", "192.0.2.4:8080", false); err != nil || u != "http://192.0.2.4:8080" {
		t.Fatalf("%q %v", u, err)
	}
}
