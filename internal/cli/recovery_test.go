package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The recovery commands read Core's recovery API and save the quarterly
// report; none of them changes anything.
func TestRecoveryCommands(t *testing.T) {
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		switch r.URL.Path {
		case "/api/recovery/overview":
			w.Write([]byte(`{"readiness":{"score":82,"services":4},"counts":{"protected":3,"none":1}}`))
		case "/api/recovery/plans":
			w.Write([]byte(`{"plans":[{"id":"p1","name":"Shop","publishedVersion":2,"updatedAt":"2026-12-01T10:00:00Z"}]}`))
		case "/api/recovery/runs":
			w.Write([]byte(`{"runs":[{"id":"r1","planName":"Shop","kind":"drill","state":"succeeded","steps":3,"done":3,"startedBy":"ana","createdAt":"2026-12-01T10:00:00Z"}]}`))
		case "/api/recovery/runs/r1":
			w.Write([]byte(`{"id":"r1","planName":"Shop","kind":"drill","state":"succeeded","done":1,"steps":[{"title":"Restore alpha","type":"restore","stage":"Servers","state":"succeeded","message":"Restore test passed"}]}`))
		case "/api/recovery/drill-results":
			w.Write([]byte(`{"results":[{"planName":"Shop","name":"alpha","counted":true,"rtoSeconds":1500,"rtoMinutes":60,"rpoSeconds":3600,"at":"2026-12-01T10:00:00Z"}]}`))
		case "/api/recovery/reports/quarter":
			if r.URL.Query().Get("format") == "pdf" {
				w.Write([]byte("%PDF-1.3 test"))
				return
			}
			w.Write([]byte(`{"quarter":"2026-Q4","summary":{"Drills":2,"DrillsSucceeded":1,"Results":1,"WithinRTO":1},"gaps":[{"kind":"over-rpo","subject":"alpha","text":"Lost up to 2 h of data"}],"trend":[{"quarter":"2026-Q4","drills":2,"results":1,"withinRto":1,"judgedRto":1}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"recovery", "overview"}, "Readiness: 82 of 100 over 4 services"},
		{[]string{"recovery", "plans"}, "v2"},
		{[]string{"recovery", "runs", "--kind", "drill"}, "3/3"},
		{[]string{"recovery", "run", "r1"}, "Restore alpha"},
		{[]string{"recovery", "drills"}, "25m0s of 1h0m0s"},
		{[]string{"recovery", "report", "--quarter", "2026-Q4"}, "Lost up to 2 h of data"},
	} {
		code, out, errs := run(tc.args...)
		if code != 0 || !strings.Contains(out, tc.want) {
			t.Fatalf("%v: %d %q %q", tc.args, code, out, errs)
		}
	}
	file := filepath.Join(t.TempDir(), "q4.pdf")
	if code, out, errs := run("recovery", "report", "--format", "pdf", "--out", file); code != 0 || !strings.Contains(out, "Saved") {
		t.Fatalf("pdf: %d %q %q", code, out, errs)
	}
	if b, _ := os.ReadFile(file); !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatalf("saved %q", b)
	}
	if code, _, _ := run("recovery", "report", "--format", "pdf"); code != 2 {
		t.Fatalf("a PDF to the terminal: %d", code)
	}
	if code, _, _ := run("recovery"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
	for _, c := range calls {
		if !strings.HasPrefix(c, "GET ") {
			t.Fatalf("a recovery command changed something: %v", calls)
		}
	}
	if !strings.Contains(strings.Join(calls, " "), "kind=drill") {
		t.Fatalf("calls %v", calls)
	}
}

// What the server sent reaches the terminal without the characters that
// steer it: escape sequences and bidirectional overrides are dropped.
func TestRecoveryOutputIsTerminalSafe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/recovery/runs/r1":
			w.Write([]byte(`{"id":"r1","planName":"Shop\u001b[2J","kind":"drill","state":"failed","outcome":"Stopped \u001b]0;owned\u0007 here\u202e","next":{"text":"Look\u001b[31m"},"steps":[]}`))
		case "/api/recovery/reports/quarter":
			w.Write([]byte("Recovery report,2026-Q4\n\x1b[2Jalpha,\u202eevil\n"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	for _, args := range [][]string{{"recovery", "run", "r1"}, {"recovery", "report", "--format", "csv"}} {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		if code := c.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v: %d %s", args, code, stderr.String())
		}
		if out := stdout.String(); strings.ContainsAny(out, "\x1b\x07\u202e") || !strings.Contains(out, "alpha") && args[1] == "report" {
			t.Fatalf("%v printed %q", args, out)
		}
	}
}
