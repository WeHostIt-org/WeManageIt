package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestDevices: the list shows what is known without passing a device's own
// text to the terminal, a code asks for no more than was named, and only
// warranties that need attention are listed with --expiring.
func TestDevices(t *testing.T) {
	var code map[string]any
	stopped := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/devices":
			w.Write([]byte(`[{"id":"d1","name":"laptop-07\u001b[31m","profile":"workstation","state":"away","system":"Debian 13","user":"sam","security":null,"violations":2}]`))
		case "POST /api/devices/codes":
			json.NewDecoder(r.Body).Decode(&code)
			w.WriteHeader(201)
			w.Write([]byte(`{"keyId":"k","command":"curl example","expiresAt":"2027-01-01T00:00:00Z"}`))
		case "GET /api/devices/assets":
			w.Write([]byte(`{"warrantyDays":90,"items":[{"device":"laptop-07","warranty":"ending","warrantyEnd":"2027-01-01"},{"device":"desk-02","warranty":"valid"}]}`))
		case "POST /api/devices/patch-runs/r1/stop":
			stopped = true
			w.Write([]byte(`{}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	config := filepath.Join(t.TempDir(), "c.json")
	run := func(args ...string) (int, string) {
		var out, errs bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
			Getenv: func(k string) string {
				return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": config}[k]
			}}
		n := c.Run(context.Background(), args)
		return n, out.String() + errs.String()
	}
	if n, out := run("devices", "list"); n != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "away") || !strings.Contains(out, "sam") {
		t.Fatalf("list %d %q", n, out)
	}
	if n, out := run("devices", "code", "laptop-08", "--share", "none"); n != 0 || !strings.Contains(out, "curl example") {
		t.Fatalf("code %d %q", n, out)
	}
	if code["profile"] != "workstation" || code["ownership"] != "company" || code["updates"] != false || code["assist"] != false || len(code["shares"].([]any)) != 0 {
		t.Fatalf("asked for %v", code)
	}
	if n, out := run("devices", "assets", "--expiring"); n != 0 || !strings.Contains(out, "laptop-07") || strings.Contains(out, "desk-02") {
		t.Fatalf("assets %d %q", n, out)
	}
	if n, _ := run("devices", "stop-patch-run", "r1"); n != 0 || !stopped {
		t.Fatal("the run was not stopped")
	}
	if n, out := run("devices", "nothing"); n == 0 || !strings.Contains(out, "usage: wmi devices") {
		t.Fatalf("help %d %q", n, out)
	}
}
