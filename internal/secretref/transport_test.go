package secretref

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// TestCloudProxy: a proxy is never asked for an address in a private
// network, however it is written, and nothing is sent to find out.
func TestCloudProxy(t *testing.T) {
	var mu sync.Mutex
	asked := []string{}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, r.Method+" "+r.Host)
		w.WriteHeader(502)
	}))
	defer proxy.Close()
	at, _ := url.Parse(proxy.URL)
	through := cloudHTTP(true, func(*http.Request) (*url.URL, error) { return at, nil })
	for _, host := range []string{"10.0.0.5", "192.168.1.1:8443", "127.0.0.1", "[::1]", "[fd12::1]", "[::ffff:10.0.0.5]", "10.0.0.5.", "localhost", "vault.localhost", "2130706433", "0x7f.1", "127.1", "0177.0.0.1",
		"\uff11\uff10.0.0.5", "10\u30020.0.5", "%EF%BC%91%EF%BC%90.0.0.5", "\u2460\u24ea.0.0.5", "\uff4cocalhost", "169.254.169.254", "169.254.170.2", "[fe80::1]", "[fd00:ec2::23]", "192.0.0.192", "100.100.100.200"} {
		_, err := through.Post("https://"+host+"/", "text/plain", strings.NewReader("value"))
		if err == nil || Blocked(err) == "" {
			t.Errorf("%s: %v", host, err)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("the proxy was asked for %v", asked)
	}
	for _, host := range []string{"vault.example.com", "192.0.2.10"} {
		if _, err := through.Get("https://" + host + "/"); err == nil || Blocked(err) != "" {
			t.Errorf("%s: %v", host, err)
		}
	}
	if len(asked) != 2 || asked[0] != "CONNECT vault.example.com:443" {
		t.Errorf("the proxy was asked for %v", asked)
	}

	// Without a proxy the address is the service's own.
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	defer secure.Close()
	if _, err := cloudHTTP(true, nil).Get(secure.URL); err == nil || Blocked(err) != "" {
		t.Errorf("a private endpoint: %v", err)
	}
	if _, err := cloudHTTP(false, nil).Get(secure.URL); err == nil || !strings.Contains(Blocked(err), "Allow Private Addresses") {
		t.Errorf("a private address nobody allowed: %v", err)
	}
	for _, host := range []string{"169.254.170.2", "[fe80::1]", "192.0.0.192", "[fd00:ec2::23]"} {
		if _, err := cloudHTTP(true, nil).Get("https://" + host + "/"); err == nil || Blocked(err) == "" {
			t.Errorf("%s: %v", host, err)
		}
	}
	// A Vault on Core's own network does not follow these rules.
	if _, err := OwnHTTP().Get(secure.URL); err == nil || Blocked(err) != "" {
		t.Errorf("OpenBao: %v", err)
	}
}
