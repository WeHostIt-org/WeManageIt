package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestQuickAccessCommands lists, adds, moves and removes entries against a
// stand-in server, naming entries by id or by page key.
func TestQuickAccessCommands(t *testing.T) {
	list := `{"items":[{"id":"a1","kind":"page","pageKey":"infrastructure/servers","position":0},{"id":"b2","kind":"page","pageKey":"observe/explore","label":"Explore","position":0,"hiddenByAdmin":true}],"limit":100,"recent":5}`
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(body)))
		if r.Header.Get("Authorization") != "Bearer wmi_test" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/api/me/quick-access/items" && strings.Contains(string(body), "nowhere") {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"pageKey must name a page"}`)
			return
		}
		io.WriteString(w, list)
	}))
	defer srv.Close()
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": t.TempDir() + "/cli.json"}
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }}
		code := c.Run(context.Background(), args)
		return code, out.String(), errOut.String()
	}
	code, out, _ := run("quick-access", "list")
	if code != 0 || !strings.Contains(out, "infrastructure/servers") || !strings.Contains(out, "hidden by your administrator") || !strings.Contains(out, "2 of 100 entries") {
		t.Fatalf("list %d %s", code, out)
	}
	if code, out, _ = run("quick-access", "list", "--json"); code != 0 || !json.Valid([]byte(out)) {
		t.Fatalf("json %d %s", code, out)
	}
	calls = nil
	if code, _, _ = run("quick-access", "add", "observe/alert-rules", "--label", "Rules"); code != 0 || calls[0] != `POST /api/me/quick-access/items {"kind":"page","label":"Rules","pageKey":"observe/alert-rules"}` {
		t.Fatalf("add %d %v", code, calls)
	}
	calls = nil
	if code, _, _ = run("quick-access", "add", "--view", "#observe/explore?q=up", "--page", "observe/explore"); code != 0 || !strings.Contains(calls[0], `"href":"#observe/explore?q=up"`) || !strings.Contains(calls[0], `"kind":"view"`) {
		t.Fatalf("add view %d %v", code, calls)
	}
	if code, _, errOut := run("quick-access", "add", "nowhere/x"); code != 1 || !strings.Contains(errOut, "pageKey must name a page") {
		t.Fatalf("refused add %d %s", code, errOut)
	}
	calls = nil
	if code, _, _ = run("quick-access", "move", "observe/explore", "0"); code != 0 || calls[1] != `POST /api/me/quick-access/items/b2/move {"position":0}` {
		t.Fatalf("move %d %v", code, calls)
	}
	calls = nil
	if code, _, _ = run("quick-access", "remove", "a1"); code != 0 || calls[1] != "DELETE /api/me/quick-access/items/a1 " {
		t.Fatalf("remove %d %v", code, calls)
	}
	if code, _, errOut := run("quick-access", "remove", "status/monitors"); code != 1 || !strings.Contains(errOut, "no Quick Access entry") {
		t.Fatalf("unknown entry %d %s", code, errOut)
	}
	if code, _, _ = run("quick-access", "move", "a1", "first"); code != 2 {
		t.Fatalf("bad position %d", code)
	}
	if code, _, _ = run("quick-access"); code != 2 {
		t.Fatalf("no command %d", code)
	}

	// The administrator's defaults: everyone's, a group's or a person's.
	calls = nil
	if code, _, _ = run("quick-access", "defaults", "add", "observe/explore", "--group", "g1", "--label", "Explore"); code != 0 || calls[0] != `POST /api/quick-access/defaults {"kind":"page","label":"Explore","pageKey":"observe/explore","scope":"group","scopeId":"g1"}` {
		t.Fatalf("defaults add %d %v", code, calls)
	}
	calls = nil
	if code, _, _ = run("quick-access", "defaults", "add", "observe/explore", "--view", "#observe/explore?q=up"); code != 0 || !strings.Contains(calls[0], `"kind":"view"`) || !strings.Contains(calls[0], `"scope":"instance"`) {
		t.Fatalf("defaults add view %d %v", code, calls)
	}
	calls = nil
	if code, _, _ = run("quick-access", "defaults", "remove", "d1"); code != 0 || calls[0] != "DELETE /api/quick-access/defaults/d1 " {
		t.Fatalf("defaults remove %d %v", code, calls)
	}
	if code, out, _ = run("quick-access", "defaults", "list"); code != 0 || !strings.Contains(out, "No default favourites") {
		t.Fatalf("defaults list %d %s", code, out)
	}
	if code, _, _ = run("quick-access", "defaults", "add", "observe/explore", "--group", "g", "--user", "u"); code != 2 {
		t.Fatalf("group and user %d", code)
	}
}
