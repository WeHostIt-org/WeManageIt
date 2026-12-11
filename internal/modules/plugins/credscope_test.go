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

// TestEgressDialer: with a private network switch on, Core still never
// connects to this machine or a link-local or metadata address that a name
// resolved to (however the address is written), and reaches loopback only
// for an address typed as loopback.
func TestEgressDialer(t *testing.T) {
	control := func(private, loopback bool, addr string) error {
		return egressDialer(private, loopback).Control("tcp", addr, nil)
	}
	for _, addr := range []string{"127.0.0.1:5432", "[::1]:8080", "[::ffff:127.0.0.1]:80", "[64:ff9b::7f00:1]:80", "[2002:7f00:1::]:80",
		"0.0.0.0:80", "[::]:80", "169.254.10.1:80", "[fe80::1]:80", "169.254.169.254:80", "[::ffff:169.254.169.254]:80",
		"[64:ff9b::a9fe:a9fe]:80", "[fd00:ec2::254]:80", "100.100.100.200:80"} {
		if control(true, false, addr) == nil {
			t.Errorf("%s reached with the private switch on", addr)
		}
	}
	for _, addr := range []string{"10.0.0.5:443", "192.168.1.2:443", "[fd12::5]:443", "100.64.0.1:443"} {
		if control(true, false, addr) != nil {
			t.Errorf("%s refused with the private switch on", addr)
		}
		if control(false, false, addr) == nil {
			t.Errorf("%s reached with the private switch off", addr)
		}
	}
	if control(true, true, "127.0.0.1:8080") != nil || control(true, true, "169.254.10.1:80") == nil || control(false, true, "127.0.0.1:8080") == nil {
		t.Error("an address typed as loopback reaches loopback only, and only with the switch on")
	}
	for host, want := range map[string]bool{"localhost:80": true, "127.0.0.1": true, "[::1]:8080": true, "panel.example": false, "10.0.0.1": false} {
		if typedLoopback(host) != want {
			t.Errorf("typedLoopback(%s) = %v", host, !want)
		}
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
