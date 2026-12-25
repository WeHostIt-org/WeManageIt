package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupplyChainCommands(t *testing.T) {
	image := "registry.example.com/team/web@sha256:" + strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/supply-chain/components?q=openssl", "GET /api/supply-chain/components?purl=pkg%3Adeb%2Fdebian%2Fopenssl%403.0":
			w.Write([]byte(`{"total":1,"items":[{"name":"openssl","version":"3.0\u001b[2J","uses":[{"serverName":"production","resource":"web"}]}]}`))
		case "GET /api/supply-chain/images":
			w.Write([]byte(`[{"reference":"web:1","servers":["production"],"check":{"state":"unsigned"},"base":{"retired":true}}]`))
		case "POST /api/supply-chain/sboms":
			if in["image"] != image || in["stackId"] != "s1" || in["content"] != "{}" {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(201)
			w.Write([]byte(`{"id":"d1","components":12}`))
		case "POST /api/supply-chain/vex/import":
			w.Write([]byte(`{"added":2,"known":1,"skipped":0}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "sbom.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"supply-chain", "search", "openssl"}, 0, "production"},
		{[]string{"supply-chain", "search", "pkg:deb/debian/openssl@3.0"}, 0, "openssl"},
		{[]string{"supply-chain", "images"}, 0, "no more updates"},
		{[]string{"supply-chain", "sbom", image, file, "--stack", "s1"}, 0, "Saved 12 components"},
		{[]string{"supply-chain", "sbom", image, "-", "--stack", "s1"}, 0, "Saved 12 components"},
		{[]string{"supply-chain", "vex", file}, 0, "Added 2 statements"},
		{[]string{"supply-chain", "vex", file + ".missing"}, 1, ""},
		{[]string{"supply-chain"}, 2, ""},
		{[]string{"supply-chain", "sbom", image}, 2, ""},
	} {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader("{}"), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		if code := c.Run(context.Background(), tc.args); code != tc.code || !strings.Contains(stdout.String(), tc.want) || strings.Contains(stdout.String(), "\x1b") {
			t.Fatalf("%v: %d %q %q", tc.args, code, stdout.String(), stderr.String())
		}
	}
}
