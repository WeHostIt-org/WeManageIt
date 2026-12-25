package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNetworkCommands(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/ipam/search?q=192.0.2.1":
			w.Write([]byte(`[{"name":"192.0.2.1","kind":"addresses","where":"web\u001b[2J"}]`))
		case "GET /api/ipam/tree?routingDomain=":
			w.Write([]byte(`[{"name":"192.0.2.0/24","depth":1,"used":42.4,"next":"192.0.2.7","values":{"role":"Production"}}]`))
		case "POST /api/ipam/reservations":
			if in["prefix"] != "192.0.2.0/24" || in["key"] != "k1" || in["count"] != float64(2) || in["minutes"] != float64(5) {
				w.WriteHeader(400)
				return
			}
			w.Write([]byte(`{"key":"k1","created":true,"addresses":[{"name":"192.0.2.7"},{"name":"192.0.2.8"}]}`))
		case "DELETE /api/ipam/reservations?key=k1":
			w.Write([]byte(`{"released":2}`))
		case "POST /api/ipam/import":
			if in["preview"] != true || in["format"] != "csv" || in["kind"] != "vlans" || in["content"] != "vid,name" {
				w.WriteHeader(400)
				return
			}
			w.Write([]byte(`{"created":3,"skipped":["a row"]}`))
		case "GET /api/ipam/export?format=csv&kind=vlans":
			w.Write([]byte("vid,name\n20,servers\n"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": t.TempDir() + "/c.json"}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"network", "search", "192.0.2.1"}, 0, "addresses"},
		{[]string{"network", "prefixes"}, 0, "192.0.2.7"},
		{[]string{"network", "reserve", "192.0.2.0/24", "--key", "k1", "--count", "2", "--minutes", "5"}, 0, "192.0.2.7\n192.0.2.8\n"},
		{[]string{"network", "reserve", "192.0.2.0/24"}, 2, ""},
		{[]string{"network", "release", "k1"}, 0, "Released 2"},
		{[]string{"network", "import", "-", "--format", "csv", "--kind", "vlans", "--preview"}, 0, "Would import: 3 new"},
		{[]string{"network", "export", "--format", "csv", "--kind", "vlans"}, 0, "20,servers"},
		{[]string{"network"}, 2, ""},
	} {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader("vid,name"), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		if code := c.Run(context.Background(), tc.args); code != tc.code || !strings.Contains(stdout.String(), tc.want) || strings.Contains(stdout.String(), "\x1b") {
			t.Fatalf("%v: %d %q %q", tc.args, code, stdout.String(), stderr.String())
		}
	}
}
