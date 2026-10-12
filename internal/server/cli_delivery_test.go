package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/cli"
)

// TestCLIDelivery develops definitions locally with wmi: init, lint, sync
// push with an environment's variables, pull, versions, the new item
// commands, and a promotion request.
func TestCLIDelivery(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "cli_delivery", 34)
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := core.call
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "cli", "password": "cli-password", "setupToken": "setup"}, 200)
	var key struct{ Key string }
	json.Unmarshal(call(admin, "POST", "/api/me/api-keys", map[string]any{"name": "cli", "role": "admin", "days": 1}, 201), &key)
	prod := idOf(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Prod"}, 200))
	dev := idOf(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Dev"}, 200))
	env := map[string]string{"WMI_CONFIG": filepath.Join(t.TempDir(), "cli.json"), "WMI_URL": core.srv.URL}
	wmi := func(code int, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(key.Key + "\n"), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }, PollInterval: 50 * time.Millisecond}
		if got := c.Run(ctx, args); got != code {
			t.Fatalf("wmi %v: exit %d, want %d\n%s%s", args, got, code, stdout.String(), stderr.String())
		}
		return stdout.String() + stderr.String()
	}
	wmi(0, "login")

	dir := t.TempDir()
	out := wmi(0, "init", dir)
	for _, f := range []string{".wmi/schemas/flow.json", ".vscode/settings.json", "actions/hello.ts", "deno.json", ".wmi/wmi.d.ts"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("init did not write %s: %s", f, out)
		}
	}
	settings, _ := os.ReadFile(filepath.Join(dir, ".vscode", "settings.json"))
	if !strings.Contains(string(settings), `"./.wmi/schemas/flow.json": "flows/*.yaml"`) {
		t.Fatalf("settings %s", settings)
	}
	write := func(name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	write("flows/greet-all.yaml", "name: greet all\ndefinition:\n  value:\n    modules:\n      - id: a\n        value:\n          type: script\n          path: hello\n")
	write("triggers/inbox.yaml", "name: inbox\nkind: eventgrid\naction: hello\nsecret: GRID_KEY\nenabled: true\n")
	write("variables.yaml", "GREETING:\n  value: hi\nGRID_KEY:\n  secret: true\n")
	write("variables.prod.yaml", "GREETING:\n  value: hello from prod\n")
	write("schedules/bad.yaml", "name: bad\nexpresion: '* * * * *'\naction: missing\n")
	out = wmi(1, "lint", dir)
	if !strings.Contains(out, "schedules/bad.yaml:2: expresion is not a setting of a schedule") || !strings.Contains(out, "the action missing is not defined") {
		t.Fatalf("lint %s", out)
	}
	os.Remove(filepath.Join(dir, "schedules", "bad.yaml"))
	if out = wmi(0, "lint", dir); !strings.Contains(out, "3 definition files are valid") {
		t.Fatalf("lint %s", out)
	}
	out = wmi(0, "sync", "diff", dir, "--workspace", "Dev")
	if !strings.Contains(out, "create    action hello") || !strings.Contains(out, "+ name: greet all") || !strings.Contains(out, "Set the shared secret GRID_KEY") {
		t.Fatalf("diff %s", out)
	}
	call(admin, "PUT", "/api/stack-values/GRID_KEY", map[string]any{"value": "k", "secret": true}, 200)
	out = wmi(0, "sync", "push", dir, "--workspace", "Dev", "--env", "prod", "--message", "From my laptop")
	if !strings.Contains(out, "create    flow greet all") {
		t.Fatalf("push %s", out)
	}
	var vars []struct{ Name, Value string }
	json.Unmarshal(call(admin, "GET", "/api/stack-values", nil, 200), &vars)
	for _, v := range vars {
		if v.Name == "GREETING" && v.Value != "hello from prod" {
			t.Fatalf("variable %+v", v)
		}
	}
	if out = wmi(0, "sync", "push", dir, "--workspace", "Dev"); strings.Contains(out, "update") || strings.Contains(out, "create") {
		// variables.yaml alone sets GREETING back to hi: an update of the variable only.
		if strings.Contains(out, "flow") || strings.Contains(out, "action") {
			t.Fatalf("a second push changed items: %s", out)
		}
	}
	if out = wmi(0, "flows", "list"); !strings.Contains(out, "greet all") || !strings.Contains(out, "Dev") {
		t.Fatalf("flows %s", out)
	}
	if out = wmi(0, "flows", "run", "Dev/greet all"); !strings.Contains(out, "Execution "+"") || !strings.Contains(out, "succeeded") {
		t.Fatalf("flow run %s", out)
	}
	if out = wmi(0, "triggers", "list"); !strings.Contains(out, "inbox") || !strings.Contains(out, "eventgrid") {
		t.Fatalf("triggers %s", out)
	}
	if out = wmi(0, "versions", "list", "flow", "greet all", "--workspace", "Dev"); !strings.Contains(out, "From my laptop") {
		t.Fatalf("versions %s", out)
	}

	// Pulling into a fresh directory gives the same files back.
	other := t.TempDir()
	os.MkdirAll(filepath.Join(other, "flows"), 0o755)
	os.WriteFile(filepath.Join(other, "flows", "stale.yaml"), []byte("name: stale\n"), 0o644)
	os.WriteFile(filepath.Join(other, "README.md"), []byte("mine"), 0o644)
	wmi(0, "sync", "pull", other, "--workspace", "Dev")
	flow, _ := os.ReadFile(filepath.Join(other, "flows", "greet-all.yaml"))
	script, _ := os.ReadFile(filepath.Join(other, "actions", "hello.ts"))
	if !strings.Contains(string(flow), "path: hello") || !strings.Contains(string(script), "Hello, ${name}") {
		t.Fatalf("pulled %s %s", flow, script)
	}
	if _, err := os.Stat(filepath.Join(other, "flows", "stale.yaml")); err == nil {
		t.Fatal("a stale definition survived the pull")
	}
	if _, err := os.Stat(filepath.Join(other, "README.md")); err != nil {
		t.Fatal("the pull removed a file it does not own")
	}

	// Promotion from the CLI.
	var rules map[string]any
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+dev+"/delivery", nil, 200), &rules)
	call(admin, "PUT", "/api/workspaces/"+dev+"/delivery", map[string]any{"promotesTo": prod, "version": rules["version"], "git": map[string]any{}}, 200)
	out = wmi(0, "promote", "request", "--from", "Dev", "--item", "flow/greet all", "--message", "Release")
	if !strings.Contains(out, "Dev → Prod (open)") || !strings.Contains(out, "create    action hello") {
		t.Fatalf("promote %s", out)
	}
	id := strings.Fields(out)[1]
	id = strings.TrimSuffix(id, ":")
	if out = wmi(0, "promote", "apply", id); !strings.Contains(out, "(applied)") {
		t.Fatalf("apply %s", out)
	}
}
