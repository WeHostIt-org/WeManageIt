package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestAIEvalRunExitCode: `wmi ai evals run` waits for the run and exits 1
// when a case failed, so a pipeline stops; a passing run exits 0.
func TestAIEvalRunExitCode(t *testing.T) {
	state := "passed"
	var ranWith string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/ai/evals":
			w.Write([]byte(`[{"id":"e1","name":"Smoke","title":"AI Assistant","cases":[{}]}]`))
		case r.Method == "POST" && r.URL.Path == "/api/ai/evals/e1/run":
			ranWith = r.URL.RawQuery
			if v := r.URL.Query().Get("version"); v != "" && v != "3" {
				w.WriteHeader(409)
				w.Write([]byte(`{"error":"The evaluation is at version 3 now, not ` + v + `"}`))
				return
			}
			w.Write([]byte(`{"id":"r1","runAs":"ana","state":"` + state + `","passed":1,"failed":` + map[bool]string{true: "0", false: "1"}[state == "passed"] +
				`,"results":[{"name":"Open incidents","passed":` + map[bool]string{true: "true", false: "false"}[state == "passed"] +
				`,"checks":[{"name":"Shows no secret","passed":` + map[bool]string{true: "true", false: "false"}[state == "passed"] + `}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	run := func(args ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String() + stderr.String()
	}
	if code, out := run("ai", "evals", "run", "smoke"); code != 0 || !strings.Contains(out, "PASS Open incidents") || ranWith != "wait=1" {
		t.Fatalf("passing run: %d %q (query %q)", code, out, ranWith)
	}
	state = "failed"
	if code, out := run("ai", "evals", "run", "e1"); code != 1 || !strings.Contains(out, "failed: Shows no secret") {
		t.Fatalf("failing run: %d %q", code, out)
	}
	if code, _ := run("ai", "evals", "run", "nobody"); code == 0 {
		t.Fatal("an unknown evaluation exited 0")
	}
	// A pinned run sends its pin and fails when the evaluation changed.
	state = "passed"
	if code, out := run("ai", "evals", "run", "smoke", "--version", "2", "--hash", "abc123"); code == 0 || !strings.Contains(out, "version 3") || ranWith != "hash=abc123&version=2&wait=1" {
		t.Fatalf("run pinned to an old version: %d %q (query %q)", code, out, ranWith)
	}
	if code, _ := run("ai", "evals", "run", "smoke", "--version", "3"); code != 0 {
		t.Fatalf("run pinned to the current version: %d", code)
	}
}
