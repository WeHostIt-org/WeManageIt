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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/cli"
	"wemanageit/internal/platform"
)

// TestCLIAgainstServer runs wmi commands in-process against the full server
// and its PostgreSQL schema. Action runs also need Deno.
func TestCLIAgainstServer(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "cli_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{6}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		deno = "deno"
	}
	_, denoErr := exec.LookPath(deno)
	app.Actions.Deno = deno
	app.Actions.APIBase = srv.URL
	app.Actions.DenoDir = t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		if err := <-workerDone; err != nil {
			t.Error(err)
		}
	}()

	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	call := func(client *http.Client, method, path string, body any, want int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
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
	call(browser, "POST", "/api/auth/setup", map[string]string{"username": "cli-admin", "password": "cli-long-password", "setupToken": "setup"}, 200)
	adminKey := call(browser, "POST", "/api/me/api-keys", map[string]any{"name": "cli", "role": "admin", "days": 1}, 201)["key"].(string)
	viewerKey := call(browser, "POST", "/api/me/api-keys", map[string]any{"name": "cli-viewer", "role": "viewer", "days": 1}, 201)["key"].(string)
	call(browser, "POST", "/api/users", map[string]string{"username": "bob", "password": "bob-long-password", "role": "viewer"}, 201)

	env := map[string]string{"WMI_CONFIG": filepath.Join(t.TempDir(), "cli.json"), "WMI_URL": srv.URL}
	type result struct {
		code           int
		stdout, stderr string
	}
	wmi := func(stdin string, args ...string) result {
		t.Helper()
		var stdout, stderr bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }, PollInterval: 50 * time.Millisecond}
		code := c.Run(ctx, args)
		return result{code, stdout.String(), stderr.String()}
	}
	expect := func(r result, code int, contains ...string) {
		t.Helper()
		if r.code != code {
			t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", r.code, code, r.stdout, r.stderr)
		}
		for _, s := range contains {
			if !strings.Contains(r.stdout+r.stderr, s) {
				t.Fatalf("output lacks %q\nstdout: %s\nstderr: %s", s, r.stdout, r.stderr)
			}
		}
	}

	// Sign-in stores the key; nothing works before it.
	expect(wmi("", "whoami"), 1, "not signed in")
	expect(wmi("not-a-key\n", "login"), 1, "not a WeManageIt API key")
	expect(wmi("wmi_"+strings.Repeat("x", 43)+"\n", "login"), 1, "could not sign in", "HTTP 401")
	expect(wmi(adminKey+"\n", "login"), 0, "Signed in to "+srv.URL+" as cli-admin (admin)")
	if b, err := os.ReadFile(env["WMI_CONFIG"]); err != nil || !strings.Contains(string(b), adminKey) {
		t.Fatalf("configuration not saved: %v", err)
	}
	delete(env, "WMI_URL")
	expect(wmi("", "whoami"), 0, "cli-admin (admin) on "+srv.URL)
	expect(wmi("", "frobnicate"), 2, "unknown command")
	expect(wmi("", "help"), 0, "wmi — WeManageIt command-line client")

	// Every bearer-callable operation is available by its Actions client name.
	expect(wmi("", "ops"), 0, "listEnvironments", "runAction", "queueComposeAction")
	if r := wmi("", "ops"); strings.Contains(r.stdout, "createAPIKey") || strings.Contains(r.stdout, "/api/me/password") {
		t.Fatal("session-only operations listed")
	}
	expect(wmi("", "ops", "runAction"), 0, "POST /api/actions/{id}/run", "Path parameters: id", "Request body: ActionRun")
	expect(wmi("", "ops", "monitoring"), 0, "readServerMonitoringStatus")
	expect(wmi("", "call", "nope"), 2, "unknown operation")
	expect(wmi("", "call", "readDockerEngineHealth"), 2, "needs 1 path parameter")
	created := wmi("", "call", "createEnvironment", "-d", `{"name":"local","endpoint":"unix:///var/run/docker.sock","tags":["cli"]}`)
	expect(created, 0, `"name": "local"`)
	var environment struct{ ID string }
	if err = json.Unmarshal([]byte(created.stdout), &environment); err != nil || environment.ID == "" {
		t.Fatalf("created environment: %v %s", err, created.stdout)
	}
	expect(wmi("", "call", "listEnvironments"), 0, environment.ID)
	expect(wmi("", "call", "createEnvironment", "-d", "{bad"), 2, "not valid JSON")
	expect(wmi("", "call", "readAction", "00000000-0000-4000-8000-000000000000"), 1, "Action not found (HTTP 404)")
	expect(wmi("", "call", "listExecutions", "-q", "state=succeeded"), 0, `"items"`)

	// Shared variables: values from arguments or stdin; secrets are never shown.
	expect(wmi("", "vars", "set", "REGION", "eu-west"), 0, "Created value REGION (version 1)")
	expect(wmi("s3cret-from-stdin\n", "vars", "set", "DB_PASSWORD", "--secret"), 0, "Created secret DB_PASSWORD")
	expect(wmi("", "vars", "set", "REGION", "us-east"), 0, "Updated value REGION (version 2)")
	list := wmi("", "vars", "list")
	expect(list, 0, "REGION", "us-east", "DB_PASSWORD", "(secret)")
	if strings.Contains(list.stdout, "s3cret") || strings.Contains(wmi("", "vars", "list", "--json").stdout, "s3cret") {
		t.Fatal("secret value disclosed")
	}
	expect(wmi("rotated-secret\n", "vars", "set", "DB_PASSWORD"), 0, "Updated secret DB_PASSWORD (version 2)")
	expect(wmi("", "vars", "rm", "REGION"), 0, "Deleted REGION")
	expect(wmi("", "vars", "rm", "REGION"), 1, `no shared value named "REGION"`)
	expect(wmi("", "vars", "set", "X", "--secret", "--plain"), 2)

	// Pause dispatch so queued work stays pending while it is inspected.
	call(browser, "PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 5, "paused": true}, 200)
	call(browser, "POST", "/api/stacks", map[string]any{"environmentId": environment.ID, "name": "web", "definition": "services:\n  web:\n    image: nginx:alpine\n"}, 200)
	expect(wmi("", "stacks", "list"), 0, "web", "local")
	expect(wmi("", "stacks", "deploy", "missing"), 1, `no stack named "missing"`)
	deploy := wmi("", "stacks", "deploy", "WEB", "--services", "web", "--detach")
	expect(deploy, 0, "Queued execution", "wmi jobs wait")
	deployID := strings.Fields(strings.TrimPrefix(deploy.stdout, "Queued execution "))[0]
	expect(wmi("", "jobs", "show", deployID), 0, deployID, "pending", "compose.deploy")
	expect(wmi("", "jobs", "list", "--state", "pending"), 0, deployID)
	// Interrupting a wait leaves the execution queued.
	short, stop := context.WithTimeout(ctx, 300*time.Millisecond)
	var waitErr bytes.Buffer
	interrupted := (&cli.CLI{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &waitErr, Getenv: func(k string) string { return env[k] }, PollInterval: 50 * time.Millisecond}).Run(short, []string{"jobs", "wait", deployID})
	stop()
	if interrupted != 130 || !strings.Contains(waitErr.String(), "continues on the server") {
		t.Fatalf("interrupted wait: %d %s", interrupted, waitErr.String())
	}
	expect(wmi("", "jobs", "show", deployID), 0, "pending")
	expect(wmi("", "jobs", "cancel", deployID), 0, "Cancellation requested")
	expect(wmi("", "jobs", "wait", deployID), 1, "Execution "+deployID+" cancelled")
	expect(wmi("", "jobs", "cancel", deployID), 1, "HTTP 409")

	procedure := call(browser, "POST", "/api/procedures", map[string]any{"name": "Nightly pull", "description": "Pull images", "stages": []map[string]any{{"name": "Pull", "steps": []map[string]any{{"action": "image.pull", "targets": []string{environment.ID}, "tags": []string{}, "image": "alpine:3"}}}}}, 200)
	expect(wmi("", "procedures", "list"), 0, "Nightly pull", "1", procedure["id"].(string))
	run := wmi("", "procedures", "run", "nightly pull", "--detach")
	expect(run, 0, "Queued execution")
	runID := strings.Fields(strings.TrimPrefix(run.stdout, "Queued execution "))[0]
	expect(wmi("", "jobs", "cancel", runID), 0)
	call(browser, "PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 5, "paused": false}, 200)

	if denoErr == nil {
		call(browser, "POST", "/api/actions", map[string]any{"name": "greet", "script": "console.log(\"hello\", args.who, args.n, args.mode);\nconst envs = await wmi.listEnvironments();\nconsole.log(\"environments\", envs.length);\n", "arguments": map[string]any{"mode": "default"}}, 200)
		call(browser, "POST", "/api/actions", map[string]any{"name": "broken", "script": "console.log(\"before\");\nthrow new Error(\"boom\");\n"}, 200)
		expect(wmi("", "actions", "run", "greet", "--arg", "who=cli", "--args", `{"n":3}`), 0, "hello cli 3 default", "environments 1", "succeeded")
		expect(wmi("", "actions", "run", "broken"), 1, "before", "boom", "failed")
		expect(wmi("", "actions", "run", "greet", "--args", "[1]"), 2, "JSON object")
		expect(wmi("", "actions", "list"), 0, "greet", "succeeded", "broken", "failed")
		detached := wmi("", "actions", "run", "greet", "--detach")
		expect(detached, 0, "Queued execution")
		id := strings.Fields(strings.TrimPrefix(detached.stdout, "Queued execution "))[0]
		expect(wmi("", "jobs", "wait", id), 0, "hello", "succeeded")
	} else {
		t.Log("Deno not installed; Action runs skipped")
	}

	// Environment variables override the saved key; key roles still apply.
	env["WMI_API_KEY"] = viewerKey
	expect(wmi("", "whoami"), 0, "cli-admin (viewer)")
	expect(wmi("", "stacks", "list"), 1, "HTTP 403")
	delete(env, "WMI_API_KEY")
	expect(wmi("", "logout"), 0, "Removed the saved API key")
	expect(wmi("", "whoami"), 1, "not signed in")

	// Local administration connects to the database directly.
	env["DATABASE_URL"] = u.String()
	expect(wmi("", "admin", "promote", "nobody"), 1, `no user named "nobody"`)
	expect(wmi("", "admin", "promote", "bob"), 0, "bob is now an active super administrator (was viewer, active)")
	expect(wmi("", "admin", "promote", "bob"), 0, "already an active administrator")
	var role string
	if err = db.QueryRow(ctx, `SELECT role FROM users WHERE username='bob'`).Scan(&role); err != nil || role != "admin" {
		t.Fatalf("role %q %v", role, err)
	}
	login := func(password string, want int) {
		t.Helper()
		j, _ := cookiejar.New(nil)
		call(&http.Client{Jar: j}, "POST", "/api/auth/login", map[string]string{"username": "bob", "password": password}, want)
	}
	login("bob-long-password", 200)
	expect(wmi("short\n", "admin", "reset-password", "bob", "--password-stdin"), 1, "12–72 bytes")
	expect(wmi("bob-new-password-2026\n", "admin", "reset-password", "bob", "--password-stdin"), 0, "Reset the password for bob")
	login("bob-long-password", 401)
	login("bob-new-password-2026", 200)
	var bobID string
	if err = db.QueryRow(ctx, `SELECT id FROM users WHERE username='bob'`).Scan(&bobID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO auth_totp(user_id,secret) VALUES($1,'sealed')`, bobID); err != nil {
		t.Fatal(err)
	}
	generated := wmi("", "admin", "reset-password", "bob", "--remove-mfa")
	expect(generated, 0, "Second factors were removed", "Temporary password (shown once): ")
	password := strings.TrimSpace(strings.SplitN(strings.Split(generated.stdout, "Temporary password (shown once): ")[1], "\n", 2)[0])
	login(password, 200)
	var totp, sessions int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM auth_totp WHERE user_id=$1`, bobID).Scan(&totp)
	if totp != 0 {
		t.Fatal("TOTP not removed")
	}
	_ = db.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id=$1`, bobID).Scan(&sessions)
	if sessions != 1 {
		t.Fatalf("sessions after reset and one sign-in: %d", sessions)
	}
	var audits int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE actor='wmi-cli' AND resource=$1 AND action IN ('user.promote','user.password-reset','user.mfa-reset')`, bobID).Scan(&audits)
	if audits != 4 {
		t.Fatalf("CLI audit records: %d", audits)
	}
}
