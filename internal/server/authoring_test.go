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
	"reflect"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestActionAuthoring covers the author, test, deploy loop with real Deno:
// inputs inferred from main and customized, validation, a secret input
// resolved only inside the run, results, a shared draft and its test runs,
// deploys with messages and history, stale drafts, waiting calls, a
// Procedure step running an Action, and SQL inputs from comments.
func TestActionAuthoring(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	deno := os.Getenv("DENO_BIN")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	if _, err := exec.LookPath(deno); deno == "" || err != nil {
		t.Skip("Deno not installed (DENO_BIN)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "authoring_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{13}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.Deno, app.Actions.APIBase, app.Actions.DenoDir = deno, srv.URL, t.TempDir()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(job string) (string, string) {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("run did not finish")
		return "", ""
	}
	result := func(action, job string) (json.RawMessage, bool) {
		t.Helper()
		var r struct {
			Result json.RawMessage
			Test   bool
		}
		json.Unmarshal(call("GET", "/api/actions/"+action+"/runs/"+job+"/result", nil, 200), &r)
		return r.Result, r.Test
	}
	same := func(got json.RawMessage, want string) bool {
		var a, b any
		return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "au-admin", "password": "au-admin-password", "setupToken": "setup"}, 200)
	call("PUT", "/api/stack-values/TOKEN", map[string]any{"value": "s3cr3t-value", "secret": true}, 200)

	// Inputs inferred from main, then customized.
	script := `export async function main(host: string, port: number = 22, token: string, tags: string[] = []) {
  console.log("connecting to", host);
  return [{ host, port, tags: tags.join(","), secretLength: token.length }];
}
`
	var inferred struct {
		Schema    map[string]any
		Supported bool
		Main      bool
	}
	json.Unmarshal(call("POST", "/api/actions/infer", map[string]any{"runtime": "deno", "script": script}, 200), &inferred)
	order, _ := json.Marshal(inferred.Schema["x-wmi-order"])
	required, _ := json.Marshal(inferred.Schema["required"])
	if !inferred.Supported || !inferred.Main || string(order) != `["host","port","token","tags"]` || string(required) != `["host","token"]` {
		t.Fatalf("inferred %+v", inferred)
	}
	props := inferred.Schema["properties"].(map[string]any)
	props["token"].(map[string]any)["x-wmi-resource"] = "secret"
	props["host"].(map[string]any)["title"] = "Server"
	action := id(call("POST", "/api/actions", map[string]any{"name": "probe", "script": script, "schema": inferred.Schema}, 200))
	// Customizations survive inference.
	json.Unmarshal(call("POST", "/api/actions/infer", map[string]any{"runtime": "deno", "script": script, "schema": inferred.Schema}, 200), &inferred)
	if p := inferred.Schema["properties"].(map[string]any); p["host"].(map[string]any)["title"] != "Server" || p["token"].(map[string]any)["x-wmi-resource"] != "secret" {
		t.Fatalf("customizations lost %+v", inferred.Schema)
	}

	// A Windmill script is read for importing, then created like any other.
	var imported struct {
		Scripts []struct {
			Name, Runtime, Script, Description string
			Schema                             map[string]any
			Warnings                           []string
		}
		Skipped []struct{ Path, Reason string }
	}
	call("POST", "/api/actions/import/windmill", map[string]any{"files": []any{}}, 400)
	json.Unmarshal(call("POST", "/api/actions/import/windmill", map[string]any{"files": []map[string]string{
		{"path": "sync/f/ops/greet.ts", "content": "export function main(name: string) {\n  return `hello ${name}`;\n}\n"},
		{"path": "sync/f/ops/greet.script.yaml", "content": "summary: Greet\nlanguage: deno\nschema:\n  type: object\n  properties:\n    name:\n      type: string\n      description: Who to greet\n  required: [name]\n"},
		{"path": "sync/f/ops/nightly.flow/flow.yaml", "content": "summary: x\n"},
	}}, 200), &imported)
	if len(imported.Scripts) != 1 || imported.Scripts[0].Runtime != "deno" || imported.Scripts[0].Description != "Greet" || len(imported.Skipped) != 1 {
		t.Fatalf("windmill import %+v", imported)
	}
	w := imported.Scripts[0]
	greet := id(call("POST", "/api/actions", map[string]any{"name": w.Name, "description": w.Description, "runtime": w.Runtime, "script": w.Script, "schema": w.Schema}, 200))
	var greeted struct{ Schema map[string]any }
	json.Unmarshal(call("GET", "/api/actions/"+greet, nil, 200), &greeted)
	if p := greeted.Schema["properties"].(map[string]any)["name"].(map[string]any); p["description"] != "Who to greet" {
		t.Fatalf("imported inputs %+v", greeted.Schema)
	}

	// A saved Action keeps its language: saving, drafting or deploying
	// another runtime is refused, and a copy is the way to change it.
	switched := map[string]any{"name": "probe", "script": "SELECT 1", "runtime": "sql", "version": 1, "settings": map[string]any{"connection": "TOKEN", "dialect": "postgresql"}}
	for _, path := range []string{"/api/actions/" + action, "/api/actions/" + action + "/draft"} {
		if body := string(call("PUT", path, switched, 409)); !strings.Contains(body, "Create a copy in another language") {
			t.Fatalf("%s changed language: %s", path, body)
		}
	}
	var languages []struct {
		ID, Runs, Version, Packages, Reason      string
		Available, Inputs, TypeChecks, Workflows bool
		Evidence                                 []struct {
			Test        string
			Conditional bool
		}
	}
	json.Unmarshal(call("GET", "/api/actions/languages", nil, 200), &languages)
	byID := map[string]int{}
	for i, l := range languages {
		byID[l.ID] = i
	}
	denoRow, python, rust := languages[byID["deno"]], languages[byID["python"]], languages[byID["rust"]]
	if len(languages) != 23 || !denoRow.TypeChecks || !denoRow.Inputs || !denoRow.Workflows || len(denoRow.Evidence) == 0 ||
		python.Packages != "Python (pip)" || python.Available || python.Reason == "" || !strings.HasPrefix(python.Version, "python:") ||
		rust.Inputs || rust.Workflows || len(rust.Evidence) != 0 || languages[byID["sql"]].Runs == "" {
		t.Fatalf("languages %+v", languages)
	}

	// Validation, then a run whose secret input is resolved in the run.
	if body := string(call("POST", "/api/actions/"+action+"/run", map[string]any{"version": 1, "arguments": map[string]any{"port": "x"}}, 400)); !strings.Contains(body, "host is required") || !strings.Contains(body, "port must be a number") {
		t.Fatalf("validation %s", body)
	}
	job := id(call("POST", "/api/actions/"+action+"/run", map[string]any{"version": 1, "arguments": map[string]any{"host": "web1", "token": "TOKEN"}}, 202))
	state, output := wait(job)
	got, test := result(action, job)
	if state != "succeeded" || test || !same(got, `[{"host":"web1","port":22,"tags":"","secretLength":12}]`) || !strings.Contains(output, "connecting to web1") || strings.Contains(output, "s3cr3t") {
		t.Fatalf("run %s %s test=%v\n%s", state, got, test, output)
	}
	var runs []struct {
		ID        string
		Test      bool
		Version   int
		HasResult bool
	}
	json.Unmarshal(call("GET", "/api/actions/"+action+"/runs", nil, 200), &runs)
	if len(runs) != 1 || !runs[0].HasResult || runs[0].Version != 1 {
		t.Fatalf("runs %+v", runs)
	}
	// Members read results through the workspace.
	var memberRun struct{ Result json.RawMessage }
	json.Unmarshal(call("GET", "/api/workspaces/"+workspaces.DefaultID+"/runs/"+job, nil, 200), &memberRun)
	if !same(memberRun.Result, string(got)) {
		t.Fatalf("workspace run %s", memberRun.Result)
	}

	// A shared draft: tests run it; runs keep the deployed version.
	draft := `export function main(host: string) {
  return { html: "<b>" + host + "</b>" };
}
`
	draftSchema := map[string]any{"type": "object", "x-wmi-main": true, "x-wmi-order": []string{"host"}, "required": []string{"host"}, "properties": map[string]any{"host": map[string]any{"type": "string", "x-wmi-inferred": true}}}
	call("PUT", "/api/actions/"+action+"/draft", map[string]any{"name": "probe", "script": draft, "schema": draftSchema, "version": 1}, 200)
	var a struct {
		Version int
		Script  string
		Draft   *struct {
			Script      string
			BaseVersion int
			UpdatedBy   string
		}
	}
	json.Unmarshal(call("GET", "/api/actions/"+action, nil, 200), &a)
	if a.Version != 1 || a.Script != script || a.Draft == nil || a.Draft.Script != draft || a.Draft.BaseVersion != 1 || a.Draft.UpdatedBy != "au-admin" {
		t.Fatalf("draft %+v", a)
	}
	testJob := id(call("POST", "/api/actions/"+action+"/test", map[string]any{"arguments": map[string]any{"host": "web2"}}, 202))
	wait(testJob)
	if got, test = result(action, testJob); !test || !same(got, `{"html":"<b>web2</b>"}`) {
		t.Fatalf("test run %s %v", got, test)
	}
	// Deploying: stale version refused, then a message and the history.
	call("POST", "/api/actions/"+action+"/deploy", map[string]any{"version": 7}, 409)
	json.Unmarshal(call("POST", "/api/actions/"+action+"/deploy", map[string]any{"version": 1, "message": "Return HTML"}, 200), &a)
	if a.Version != 2 || a.Script != draft || a.Draft != nil {
		t.Fatalf("deployed %+v", a)
	}
	var versions []struct {
		Version int
		Message string
		Script  string
	}
	json.Unmarshal(call("GET", "/api/actions/"+action+"/versions", nil, 200), &versions)
	if len(versions) != 2 || versions[0].Version != 2 || versions[0].Message != "Return HTML" || versions[1].Version != 1 {
		t.Fatalf("versions %+v", versions)
	}
	var first struct{ Script string }
	json.Unmarshal(call("GET", "/api/actions/"+action+"/versions/1", nil, 200), &first)
	if first.Script != script {
		t.Fatal("version 1 keeps its script")
	}
	call("POST", "/api/actions/"+action+"/deploy", map[string]any{"version": 2}, 409)
	// A draft based on an older version cannot be deployed over a newer one.
	call("PUT", "/api/actions/"+action+"/draft", map[string]any{"name": "probe", "script": draft + "// old\n", "schema": draftSchema, "version": 1}, 200)
	if body := string(call("POST", "/api/actions/"+action+"/deploy", map[string]any{"version": 2}, 409)); !strings.Contains(body, "started from version 1") {
		t.Fatalf("stale draft %s", body)
	}
	call("DELETE", "/api/actions/"+action+"/draft", nil, 200)

	// A waiting call returns the result.
	var called struct {
		JobID, State string
		Result       json.RawMessage
	}
	json.Unmarshal(call("POST", "/api/actions/"+action+"/call", map[string]any{"arguments": map[string]any{"host": "web3"}, "timeoutSeconds": 60}, 200), &called)
	if called.State != "succeeded" || !same(called.Result, `{"html":"<b>web3</b>"}`) {
		t.Fatalf("call %+v", called)
	}
	call("POST", "/api/actions/"+action+"/call", map[string]any{"arguments": map[string]any{}}, 400)

	// A Procedure step runs the deployed Action with its arguments.
	var targets []struct{ ID, Kind string }
	json.Unmarshal(call("GET", "/api/procedures/targets", nil, 200), &targets)
	found := false
	for _, target := range targets {
		found = found || (target.ID == action && target.Kind == "action")
	}
	if !found {
		t.Fatalf("Actions are Procedure targets: %+v", targets)
	}
	call("POST", "/api/procedures", map[string]any{"name": "bad step", "stages": []map[string]any{{"name": "Run", "steps": []map[string]any{{"action": "image.pull", "targets": []string{action}, "image": "alpine:3", "arguments": map[string]any{"x": 1}}}}}}, 400)
	procedure := id(call("POST", "/api/procedures", map[string]any{"name": "probe all", "stages": []map[string]any{{"name": "Run", "steps": []map[string]any{{"action": "action.run", "targets": []string{action}, "arguments": map[string]any{"host": "web4"}}}}}}, 200))
	if state, output = wait(id(call("POST", "/api/procedures/"+procedure+"/run", map[string]any{"version": 1}, 202))); state != "succeeded" {
		t.Fatalf("procedure %s\n%s", state, output)
	}
	json.Unmarshal(call("GET", "/api/actions/"+action+"/runs", nil, 200), &runs)
	if got, _ = result(action, runs[0].ID); !same(got, `{"html":"<b>web4</b>"}`) || runs[0].Version != 2 {
		t.Fatalf("procedure step result %s %+v", got, runs[0])
	}

	// SQL inputs from comments, bound as parameters; the result is a table.
	call("PUT", "/api/stack-values/PG", map[string]any{"value": u.String(), "secret": true}, 200)
	sql := "-- $1 n (int) = 2\nSELECT $1::int * 21 AS answer"
	json.Unmarshal(call("POST", "/api/actions/infer", map[string]any{"runtime": "sql", "script": sql}, 200), &inferred)
	answer := id(call("POST", "/api/actions", map[string]any{"name": "answer", "runtime": "sql", "script": sql, "schema": inferred.Schema, "settings": map[string]any{"connection": "PG", "dialect": "postgresql"}}, 200))
	job = id(call("POST", "/api/actions/"+answer+"/run", map[string]any{"version": 1}, 202))
	wait(job)
	if got, _ = result(answer, job); !same(got, `{"table-row":[["answer"],["42"]]}`) {
		t.Fatalf("SQL result %s", got)
	}
}
