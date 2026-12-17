package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestActionsRunWithDeno runs real TypeScript Actions through Jobs, calling
// back into the API with per-run credentials.
func TestActionsRunWithDeno(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		deno = "deno"
	}
	if _, err := exec.LookPath(deno); err != nil {
		t.Skip("Deno not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required for the command fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "actions_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.Deno = deno
	app.Actions.APIBase = srv.URL
	app.Actions.DenoDir = t.TempDir()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		if err := <-workerDone; err != nil {
			t.Error(err)
		}
	}()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		var out map[string]any
		_ = json.Unmarshal(data, &out)
		return out
	}
	wait := func(id string, done func(map[string]any) bool) map[string]any {
		t.Helper()
		deadline := time.Now().Add(90 * time.Second)
		for time.Now().Before(deadline) {
			j := call("GET", "/api/jobs/"+id, nil, 200)
			if done(j) {
				return j
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("job %s did not reach the expected state", id)
		return nil
	}
	finished := func(j map[string]any) bool { return j["state"] != "pending" && j["state"] != "running" }
	create := func(name, script string, arguments map[string]any) map[string]any {
		t.Helper()
		return call("POST", "/api/actions", map[string]any{"name": name, "script": script, "arguments": arguments}, 200)
	}
	run := func(a map[string]any, arguments map[string]any, want int) map[string]any {
		t.Helper()
		return call("POST", "/api/actions/"+a["id"].(string)+"/run", map[string]any{"version": a["version"], "arguments": arguments}, want)
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "action-admin", "password": "test-long-password", "setupToken": "setup"}, 200)
	call("POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200)
	runtime := call("GET", "/api/actions/runtime", nil, 200)
	if !strings.HasPrefix(runtime["denoVersion"].(string), "deno 2") || !strings.Contains(runtime["declarations"].(string), "declare const wmi: Wmi;") {
		t.Fatalf("unexpected runtime: %v", runtime["denoVersion"])
	}

	// Validation and versions.
	call("POST", "/api/actions", map[string]any{"name": "", "script": "1"}, 400)
	call("POST", "/api/actions", map[string]any{"name": "big", "script": strings.Repeat("x", 300<<10)}, 400)
	report := create("report", `console.log("target", args.target, args.mode);
const environments = await wmi.listEnvironments();
console.log("environments", environments.map((e) => e.name).join(","));
const result = await wmi.run("git", ["--version"], { quiet: true });
console.log("captured", result.code, result.stdout.trim().startsWith("git version"));
await wmi.run("git", ["--version"]);
try { await wmi.request("GET", "/api/me/security"); } catch (e) { console.log("security", e.status); }
try { await wmi.readAction("00000000-0000-4000-8000-000000000000"); } catch (e) { console.log("missing", e.status); }
console.log("token-hidden", Deno.env.get("WMI_TOKEN") === undefined);
`, map[string]any{"target": "staging", "mode": "dry-run"})
	call("POST", "/api/actions", map[string]any{"name": "report", "script": "1"}, 409)
	stale := map[string]any{"id": report["id"], "version": 99.0}
	run(stale, nil, 409)

	job := run(report, map[string]any{"target": "production"}, 202)
	result := wait(job["id"].(string), finished)
	output := result["output"].(string)
	if result["state"] != "succeeded" {
		t.Fatalf("Action failed: %s", output)
	}
	for _, want := range []string{"target production dry-run", "environments local", "captured 0 true", "git version", "security 403", "missing 404", "token-hidden true"} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
	var tokens int
	db.QueryRow(ctx, `SELECT count(*) FROM action_tokens`).Scan(&tokens)
	if tokens != 0 {
		t.Fatal("run credentials must be removed when the run ends")
	}
	if strings.Contains(output, "wmia_") {
		t.Fatal("credentials leaked into output")
	}

	// Script and command failures fail the run.
	failing := create("failing", `await wmi.run("git", ["definitely-not-a-command"], { quiet: true });`, nil)
	result = wait(run(failing, nil, 202)["id"].(string), finished)
	if result["state"] != "failed" || !strings.Contains(result["output"].(string), "git exited with status") {
		t.Fatalf("command failure: %v %s", result["state"], result["output"])
	}

	// One run per Action; cancellation stops Deno and revokes credentials.
	long := create("long", `console.log("long run waiting");
await new Promise((resolve) => setTimeout(resolve, 120000));
console.log("finished");`, nil)
	job = run(long, nil, 202)
	// The script's own line: the job's output starts with "Execution started".
	wait(job["id"].(string), func(j map[string]any) bool {
		out, _ := j["output"].(string)
		return strings.Contains(out, "long run waiting")
	})
	run(long, nil, 409)
	db.QueryRow(ctx, `SELECT count(*) FROM action_tokens`).Scan(&tokens)
	if tokens != 1 {
		t.Fatalf("running Action should hold one credential, found %d", tokens)
	}
	started := time.Now()
	call("POST", "/api/jobs/"+job["id"].(string)+"/cancel", nil, 200)
	result = wait(job["id"].(string), finished)
	if result["state"] != "cancelled" && result["state"] != "failed" || strings.Contains(result["output"].(string), "finished") || time.Since(started) > 30*time.Second {
		t.Fatalf("cancellation: %v after %s\n%s", result["state"], time.Since(started), result["output"])
	}
	db.QueryRow(ctx, `SELECT count(*) FROM action_tokens`).Scan(&tokens)
	if tokens != 0 {
		t.Fatal("cancelled run kept its credentials")
	}

	create("idle", "console.log(1)", nil) // Never run: listed without a last run.
	// Edits after acceptance do not change history; list and runs report it.
	list := []map[string]any{}
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/actions", nil)
	res, err := browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list) != 4 || list[0]["name"] != "failing" || list[0]["lastRun"] == nil || list[1]["name"] != "idle" || list[1]["lastRun"] != nil || list[1]["script"] != nil {
		t.Fatalf("unexpected list: %v", list)
	}
	updated := call("PUT", "/api/actions/"+report["id"].(string), map[string]any{"name": "report", "script": "console.log(1)", "version": report["version"]}, 200)
	if updated["version"].(float64) != 2 {
		t.Fatal("version not incremented")
	}
	call("PUT", "/api/actions/"+report["id"].(string), map[string]any{"name": "report", "script": "console.log(2)", "version": report["version"]}, 409)
	call("DELETE", "/api/actions/"+report["id"].(string), map[string]any{"version": 1}, 409)
	call("DELETE", "/api/actions/"+report["id"].(string), map[string]any{"version": 2}, 200)
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('action.create','action.update','action.delete')`).Scan(&audits)
	if audits != 6 {
		t.Fatalf("expected 6 audited Action changes, got %d", audits)
	}
}
