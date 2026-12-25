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

func TestUpdatesCommands(t *testing.T) {
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := r.Method + " " + r.URL.RequestURI()
		calls = append(calls, call)
		switch call {
		case "GET /api/update-bot/proposals?state=open":
			w.Write([]byte(`[{"id":"p1","title":"Update web to 1.4.0\u001b[2J","source":"Infra","change":"minor","state":"open","updatedAt":"2026-12-01T10:00:00Z"}]`))
		case "GET /api/update-bot/proposals?state=past":
			w.Write([]byte(`[]`))
		case "GET /api/update-bot/proposals/p1":
			w.Write([]byte(`{"id":"p1","title":"Update web to 1.4.0","state":"open","url":"https://git.example.com/1","updates":[{"path":"compose.yaml","where":"web","from":"web:1.2.0","to":"web:1.4.0"}]}`))
		case "POST /api/update-bot/proposals/p1/apply":
			w.WriteHeader(202)
			w.Write([]byte(`{"id":"j1","kind":"updatebot.apply","state":"queued"}`))
		case "POST /api/update-bot/proposals/p1/close":
			w.Write([]byte(`{"id":"p1","kind":"repository","state":"closed"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"updates", "list"}, 0, "Update web to 1.4.0"},
		{[]string{"updates", "list", "--past"}, 0, "ID"},
		{[]string{"updates", "show", "p1"}, 0, "web:1.4.0"},
		{[]string{"updates", "apply", "p1"}, 0, "Queued as execution j1"},
		{[]string{"updates", "close", "p1"}, 0, "Done: closed"},
		{[]string{"updates"}, 2, ""},
		{[]string{"updates", "apply"}, 2, ""},
		{[]string{"updates", "delete", "p1"}, 2, ""},
	} {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		if code := c.Run(context.Background(), tc.args); code != tc.code || !strings.Contains(stdout.String(), tc.want) || strings.Contains(stdout.String(), "\x1b") {
			t.Fatalf("%v: %d %q %q", tc.args, code, stdout.String(), stderr.String())
		}
	}
}
