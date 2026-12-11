package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
)

// TestCredentialScope tries to get a Core-held credential (API 6, with a
// path per API 10) added to a request it is not for: another scheme, port
// or host spelling, a path that reaches the other part of the API only as
// the server reads it, or a longer prefix.
func TestCredentialScope(t *testing.T) {
	var mf pluginkit.Manifest
	if err := json.Unmarshal([]byte(api10Manifest), &mf); err != nil {
		t.Fatal(err)
	}
	m := &Module{}
	values := map[string]string{"url": "https://panel.example", "appKey": "APP", "clientKey": "CLIENT"}
	e := &egressFor{Plugin: &Installed{Manifest: mf}, Values: values}
	for _, c := range []struct {
		url, want, err string
	}{
		{"https://panel.example/api/application/servers", "Bearer APP", ""},
		{"https://panel.example/api/client/servers", "Bearer CLIENT", ""},
		{"https://panel.example/api/application/x?to=/api/client/", "Bearer APP", ""},
		{"https://PANEL.example/api/application/x", "Bearer APP", ""},
		// A downgrade to http never carries the key.
		{"http://panel.example/api/application/servers", "", "only to https"},
		// Another port, a trailing dot: another host.
		{"https://panel.example:8443/api/application/servers", "", ""},
		{"https://panel.example./api/application/servers", "", ""},
		// Paths a server may read as the other API, or as none of them.
		{"https://panel.example/api/client/..%2Fapplication/users", "", ""},
		{"https://panel.example/api/client/../application/users", "", ""},
		{"https://panel.example/api/client/%2e%2e/application/users", "", ""},
		{"https://panel.example//api/application/users", "", ""},
		{"https://panel.example/api/client/.%5C..%5Capplication/users", "", ""},
		{"https://panel.example/api/%61pplication/users", "", ""},
		{"https://panel.example/api/application-evil/users", "", ""},
		{"https://panel.example/API/application/users", "", ""},
	} {
		u, err := url.Parse(c.url)
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		req := &http.Request{Method: "GET", URL: u, Header: http.Header{}}
		_, err = m.authorizeRequest(context.Background(), e, req, false)
		got := req.Header.Get("Authorization")
		if got != c.want || (c.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: got %q, %v; want %q, %q", c.url, got, err, c.want, c.err)
		}
	}
	// An address an administrator typed as http keeps working over http.
	e.Values = map[string]string{"url": "http://10.0.0.5:8080", "appKey": "APP"}
	u, _ := url.Parse("http://10.0.0.5:8080/api/application/servers")
	req := &http.Request{Method: "GET", URL: u, Header: http.Header{}}
	if _, err := m.authorizeRequest(context.Background(), e, req, false); err != nil || req.Header.Get("Authorization") != "Bearer APP" {
		t.Fatalf("a typed http address: %v %q", err, req.Header.Get("Authorization"))
	}
}

// TestRelayPort: a host Core reaches for a handler is reached on its own
// port only.
func TestRelayPort(t *testing.T) {
	for raw, want := range map[string]bool{"https://h": true, "https://h:443": true, "http://h:80": true, "https://h:8443": false, "http://h:443": false, "https://h:5432": false} {
		u, _ := url.Parse(raw)
		if defaultPort(u) != want {
			t.Errorf("%s: %v", raw, !want)
		}
	}
}
