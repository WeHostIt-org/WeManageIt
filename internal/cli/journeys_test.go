package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJourneys(t *testing.T) {
	sent := ""
	const run = `{"id":"r1","at":"2026-12-20T10:00:00Z","vantageName":"web-01","up":false,"latencyMs":420,"message":"Sign in: status 500","steps":[{"name":"Sign in","state":"failed","durationMs":420,"message":"status 500"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/uptime/monitors":
			if r.URL.Query().Get("type") == "journey" {
				w.Write([]byte(`[{"id":"m1","name":"Checkout","type":"journey","state":{"status":"down"}}]`))
				return
			}
			w.Write([]byte(`[]`))
		case "/api/uptime/monitors/m1/journey-runs":
			if r.URL.Query().Get("state") != "failed" {
				t.Errorf("query %q", r.URL.RawQuery)
			}
			w.Write([]byte(`{"latest":[],"runs":[` + run + `]}`))
		case "/api/uptime/monitors/m1/journey-runs/r1":
			w.Write([]byte(run))
		case "/api/uptime/journeys/test":
			b, _ := io.ReadAll(r.Body)
			sent = string(b)
			w.Write([]byte(run))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "journey.yaml")
	if err := os.WriteFile(file, []byte("type: journey\nspec:\n  journey:\n    steps:\n      - name: Sign in\n        url: https://shop.example.com\n"), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) (int, string, string) {
		env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), append([]string{"journeys"}, args...)), stdout.String(), stderr.String()
	}
	if code, out, errs := call("list"); code != 0 || !strings.Contains(out, "m1\tCheckout\tdown") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if code, out, errs := call("runs", "checkout", "--failed"); code != 0 || !strings.Contains(out, "r1\t2026-12-20T10:00:00Z\tfailed\tweb-01\t420 ms") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if code, out, errs := call("show", "m1", "r1"); code != 0 || !strings.Contains(out, "failed\t420 ms\tSign in\tstatus 500") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if code, out, _ := call("show", "m1", "r1", "--json"); code != 0 || !strings.Contains(out, `"vantageName": "web-01"`) {
		t.Fatalf("%d %q", code, out)
	}
	// A journey that fails fails the pipeline.
	if code, out, errs := call("test", file); code != 1 || !strings.Contains(out, "Sign in") || !strings.Contains(errs, "the journey failed") || !strings.Contains(sent, `"url":"https://shop.example.com"`) {
		t.Fatalf("%d %q %q %q", code, out, errs, sent)
	}
	for _, args := range [][]string{{}, {"nope"}, {"runs"}, {"runs", "nothing"}, {"show", "m1"}, {"test"}, {"test", file + ".gone"}} {
		if code, _, _ := call(args...); code == 0 {
			t.Fatalf("%v passed", args)
		}
	}
}
