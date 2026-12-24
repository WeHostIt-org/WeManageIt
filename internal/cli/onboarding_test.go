package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestOnboardingCommands shows a person's progress and starts onboarding
// again for them, for one other person and for everyone.
func TestOnboardingCommands(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(body)))
		if r.URL.Path == "/api/onboarding/reset" {
			io.WriteString(w, `{"people":3}`)
			return
		}
		io.WriteString(w, `{"enabled":true,"checklist":{"items":[{"key":"server","state":"done"},{"key":"git","state":"open"}],"finished":1,"total":2},"tours":{"core":{"version":1,"outcome":"completed"}}}`)
	}))
	defer srv.Close()
	run := func(args ...string) (int, string) {
		var out bytes.Buffer
		env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": t.TempDir() + "/cli.json"}
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard, Getenv: func(k string) string { return env[k] }}
		calls = nil
		return c.Run(context.Background(), append([]string{"onboarding"}, args...)), out.String()
	}
	code, out := run("status")
	if code != 0 || !strings.Contains(out, "1 of 2 finished") || !strings.Contains(out, "completed") {
		t.Fatalf("status %d %s", code, out)
	}
	for _, c := range []struct {
		args []string
		call string
	}{
		{[]string{"reset"}, "DELETE /api/me/onboarding"},
		{[]string{"reset", "--user", "u1"}, `POST /api/onboarding/reset {"scope":"user","userId":"u1"}`},
		{[]string{"reset", "--everyone"}, `POST /api/onboarding/reset {"scope":"everyone"}`},
	} {
		if code, _ := run(c.args...); code != 0 || len(calls) != 1 || strings.TrimSpace(calls[0]) != c.call {
			t.Errorf("%v: %d %v", c.args, code, calls)
		}
	}
	for _, args := range [][]string{{}, {"nope"}, {"status", "--everyone"}, {"reset", "--everyone", "--user", "u1"}} {
		if code, _ := run(args...); code != 2 || len(calls) != 0 {
			t.Errorf("%v: %d %v", args, code, calls)
		}
	}
}
