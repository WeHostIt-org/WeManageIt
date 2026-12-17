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
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestWorkspaceErrorHandler runs a workspace's error handler Action, with
// real Deno, once for each failed Action and Flow run of the workspace:
// not for items left out, test runs, Flow steps or the handler itself;
// once even when two sweeps see the same failure; and not when whoever set
// it can no longer run Actions.
func TestWorkspaceErrorHandler(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "errhandler_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{23}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin := client()
	call := func(c *http.Client, method, p string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "err-admin", "password": "err-admin-password", "setupToken": "setup"}, 200)
	ws := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "ops"}, 200))
	action := func(name, script, workspace string) string {
		return id(call(admin, "POST", "/api/actions", map[string]any{"name": name, "script": script, "workspaceId": workspace}, 200))
	}
	failing := "export function main(n: number = 1) {\n  throw new Error(\"boom \" + n);\n}\n"
	target := action("target", failing, ws)
	other := action("other", failing, ws)
	handler := action("handler", "export function main(item: string, kind: string, error: string, workspace: string, job: string) {\n  return { item, kind, error, workspace, job };\n}\n", ws)
	elsewhere := action("elsewhere", failing, "")
	flow := id(call(admin, "POST", "/api/flows", map[string]any{"name": "pipeline", "workspaceId": ws, "definition": map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "a", "value": map[string]any{"type": "rawscript", "language": "deno", "content": "export function main() { throw new Error(\"flow boom\"); }", "input_transforms": map[string]any{}}},
	}}}}, 200))
	wait := func(job, want string) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var state string
			db.QueryRow(ctx, `SELECT state FROM jobs WHERE id::text=$1`, job).Scan(&state)
			if state == want {
				return
			}
			if state == "succeeded" || state == "failed" || state == "cancelled" {
				t.Fatalf("job %s %s, want %s", job, state, want)
			}
		}
		t.Fatalf("job %s did not finish", job)
	}
	version := func(kind, item string) int {
		var v struct{ Version int }
		json.Unmarshal(call(admin, "GET", "/api/"+kind+"/"+item, nil, 200), &v)
		return v.Version
	}
	run := func(item string, n int) string {
		job := id(call(admin, "POST", "/api/actions/"+item+"/run", map[string]any{"version": version("actions", item), "arguments": map[string]any{"n": n}}, 202))
		wait(job, "failed")
		return job
	}
	type handled struct {
		JobID, Kind, Item, HandlerJob, State, Problem string
	}
	type settings struct {
		ActionID, Action, Owner string
		IncludeTests            bool
		Skip                    []string
		Version                 int
		Recent                  []handled
	}
	var s settings
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+ws+"/error-handler", nil, 200), &s)
	if s.ActionID != "" || s.Version != 0 {
		t.Fatalf("defaults %+v", s)
	}
	// A failure before the handler is set is not handled later.
	early := run(target, 0)
	call(admin, "PUT", "/api/workspaces/"+ws+"/error-handler", map[string]any{"actionId": elsewhere, "version": 0}, 400)
	call(admin, "PUT", "/api/workspaces/"+ws+"/error-handler", map[string]any{"actionId": handler, "skip": []string{"bad"}, "version": 0}, 400)
	json.Unmarshal(call(admin, "PUT", "/api/workspaces/"+ws+"/error-handler", map[string]any{"actionId": handler, "skip": []string{"action:" + other}, "version": 0}, 200), &s)
	if s.Action != "handler" || s.Owner != "err-admin" || s.Version != 1 {
		t.Fatalf("set %+v", s)
	}
	call(admin, "PUT", "/api/workspaces/"+ws+"/error-handler", map[string]any{"actionId": handler, "version": 0}, 409)

	failed := run(target, 7)
	run(other, 1)
	run(elsewhere, 1)
	test := id(call(admin, "POST", "/api/actions/"+target+"/test", map[string]any{"arguments": map[string]any{"n": 2}}, 202))
	wait(test, "failed")
	flowRun := id(call(admin, "POST", "/api/flows/"+flow+"/run", map[string]any{"version": version("flows", flow), "input": map[string]any{}}, 202))
	wait(flowRun, "failed")
	n, err := app.Workspaces.HandleFailures(ctx)
	if err != nil || n != 2 {
		t.Fatalf("handled %d: %v", n, err)
	}
	if n, _ = app.Workspaces.HandleFailures(ctx); n != 0 {
		t.Fatalf("handled again: %d", n)
	}
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+ws+"/error-handler", nil, 200), &s)
	byJob := map[string]handled{}
	for _, h := range s.Recent {
		byJob[h.JobID] = h
	}
	if len(s.Recent) != 2 || byJob[failed].Item != "target" || byJob[flowRun].Kind != "flow" || byJob[early].JobID != "" || byJob[test].JobID != "" {
		t.Fatalf("recent %+v", s.Recent)
	}
	for _, h := range s.Recent {
		wait(h.HandlerJob, "succeeded")
	}
	var result map[string]any
	raw2, _ := app.Actions.Result(ctx, byJob[failed].HandlerJob)
	json.Unmarshal(raw2, &result)
	if result["item"] != "target" || result["kind"] != "action" || result["workspace"] != "ops" || result["job"] != failed || !strings.Contains(result["error"].(string), "boom 7") {
		t.Fatalf("handler got %+v", result)
	}
	raw2, _ = app.Actions.Result(ctx, byJob[flowRun].HandlerJob)
	json.Unmarshal(raw2, &result)
	if result["kind"] != "flow" || result["item"] != "pipeline" {
		t.Fatalf("flow handler got %+v", result)
	}
	// Test runs count when asked.
	json.Unmarshal(call(admin, "PUT", "/api/workspaces/"+ws+"/error-handler", map[string]any{"actionId": handler, "includeTests": true, "skip": []string{"action:" + other}, "version": s.Version}, 200), &s)
	test = id(call(admin, "POST", "/api/actions/"+target+"/test", map[string]any{"arguments": map[string]any{"n": 3}}, 202))
	wait(test, "failed")
	if n, _ = app.Workspaces.HandleFailures(ctx); n != 1 {
		t.Fatalf("test runs handled %d", n)
	}

	// Whoever set it no longer being an administrator stops it, visibly.
	call(admin, "POST", "/api/users", map[string]string{"username": "err-other", "password": "err-other-password", "role": "admin"}, 201)
	second := client()
	call(second, "POST", "/api/auth/login", map[string]string{"username": "err-other", "password": "err-other-password"}, 200)
	stranded := run(target, 9)
	db.Exec(ctx, `UPDATE users SET role='operator' WHERE username='err-admin'`)
	if n, _ = app.Workspaces.HandleFailures(ctx); n != 0 {
		t.Fatalf("handled for a demoted owner: %d", n)
	}
	s = settings{}
	json.Unmarshal(call(second, "GET", "/api/workspaces/"+ws+"/error-handler", nil, 200), &s)
	if s.Recent[0].JobID != stranded || s.Recent[0].HandlerJob != "" || !strings.Contains(s.Recent[0].Problem, "can no longer run Actions") {
		t.Fatalf("stranded %s: %+v", stranded, s.Recent[0])
	}

	// Members who are not administrators cannot set it; others cannot see it.
	call(second, "POST", "/api/users", map[string]string{"username": "err-viewer", "password": "err-viewer-password", "role": "viewer"}, 201)
	viewer := client()
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "err-viewer", "password": "err-viewer-password"}, 200)
	call(viewer, "GET", "/api/workspaces/"+ws+"/error-handler", nil, 404)
	call(viewer, "PUT", "/api/workspaces/"+ws+"/error-handler", map[string]any{"actionId": "", "version": s.Version}, 404)
	call(second, "PUT", "/api/workspaces/"+ws+"/error-handler", map[string]any{"actionId": "", "version": s.Version}, 200)
	var audited int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'workspace.error_handler.%'`).Scan(&audited)
	if audited != 3 {
		t.Fatalf("%d audit entries", audited)
	}
}
