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

// TestWorkTermSafe prints issues without the control characters their
// authors wrote: nothing an issue says may steer the terminal.
func TestWorkTermSafe(t *testing.T) {
	issue := `{"id":"1","key":"OPS-1","summary":"Disk\u001b[2J full","typeName":"Bug\u001b]0;x\u0007","statusName":"To‮Do","priority":"high",` +
		`"assigneeName":"","reporterName":"ada\u001b[31m","revision":1,"description":"line one\u001b[2J\nline two\u009b"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/work/issues/OPS-1":
			w.Write([]byte(issue))
		case "/api/work/issues":
			w.Write([]byte(`{"items":[` + issue + `],"total":1}`))
		case "/api/work/statuses":
			w.Write([]byte(`[{"id":"s1","name":"Done"}]`))
		case "/api/work/issues/OPS-1/transition":
			w.Write([]byte(issue))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	for _, args := range [][]string{{"work", "issue", "OPS-1"}, {"work", "issues"}, {"work", "move", "OPS-1", "--status", "Done"}} {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		if code := c.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, stderr.String())
		}
		out := stdout.String()
		if strings.ContainsAny(out, "\u001b\u0007‮\u009b") {
			t.Errorf("%v printed control characters: %q", args, out)
		}
		if !strings.Contains(out, "OPS-1") {
			t.Errorf("%v: %q", args, out)
		}
	}
}
