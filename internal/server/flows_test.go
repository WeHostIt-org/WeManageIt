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

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestFlows runs flows with real Deno steps through the whole server:
// inputs, inline scripts and an Action, loops, branches, a while loop with
// a stop condition, retries, timeouts, continuing after failures, caching,
// skipping, sleeping, subflows, early return, failure handlers, stopping,
// mocks in test runs, validation, OpenFlow export and import, the
// workspace catalog, Schedules and webhooks.
func TestFlows(t *testing.T) {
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
	schema := "flows_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{14}, 32))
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
	defer func() {
		stopWorker()
		<-workerDone
	}()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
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
	type stepRun struct {
		Path, ID, State, Error, Note string
		Attempts                     int
		JobIDs                       []string
		Result                       json.RawMessage
	}
	type flowRun struct {
		State, FlowID       string
		Test, Skipped       bool
		Result, EarlyResult json.RawMessage
		Steps               []stepRun
	}
	finished := func(job string) flowRun {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				var r flowRun
				json.Unmarshal(call("GET", "/api/flow-runs/"+job, nil, 200), &r)
				r.State = j.State
				if j.State != "succeeded" {
					t.Logf("run output:\n%s", j.Output)
				}
				return r
			}
		}
		t.Fatal("flow did not finish")
		return flowRun{}
	}
	step := func(r flowRun, path string) stepRun {
		t.Helper()
		for _, s := range r.Steps {
			if s.Path == path {
				return s
			}
		}
		t.Fatalf("no step %s in %+v", path, r.Steps)
		return stepRun{}
	}
	script := func(id, content string, inputs map[string]any, extra map[string]any) map[string]any {
		transforms := map[string]any{}
		for k, v := range inputs {
			if s, ok := v.(string); ok && strings.HasPrefix(s, "=") {
				transforms[k] = map[string]any{"type": "javascript", "expr": s[1:]}
			} else {
				transforms[k] = map[string]any{"type": "static", "value": v}
			}
		}
		m := map[string]any{"id": id, "value": map[string]any{"type": "rawscript", "language": "deno", "content": content, "input_transforms": transforms}}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	flow := func(name string, def map[string]any, want int) string {
		t.Helper()
		return id(call("POST", "/api/flows", map[string]any{"name": name, "definition": def}, want))
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "flow-admin", "password": "flow-admin-password", "setupToken": "setup"}, 200)
	call("POST", "/api/actions", map[string]any{"name": "double", "script": "export function main(n: number) {\n  return n * 2;\n}\n"}, 200)

	// Validation names every problem.
	var bad struct{ Problems []string }
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "bad", "definition": map[string]any{"value": map[string]any{"modules": []any{
		script("a", "x", nil, nil), script("a", "y", nil, nil),
		map[string]any{"id": "b", "value": map[string]any{"type": "branchone", "branches": []any{map[string]any{"expr": "results.a >", "modules": []any{}}}}},
		map[string]any{"id": "c", "value": map[string]any{"type": "script", "path": "missing"}},
	}}}}, 400), &bad)
	if len(bad.Problems) < 2 || !strings.Contains(strings.Join(bad.Problems, "|"), "Two steps have the ID a") || !strings.Contains(strings.Join(bad.Problems, "|"), "invalid expression") {
		t.Fatalf("problems %v", bad.Problems)
	}
	json.Unmarshal(call("POST", "/api/flows/check", map[string]any{"definition": map[string]any{"value": map[string]any{"modules": []any{map[string]any{"id": "c", "value": map[string]any{"type": "script", "path": "missing"}}}}}}, 200), &bad)
	if len(bad.Problems) != 1 || !strings.Contains(bad.Problems[0], "No Action missing") {
		t.Fatalf("missing Action %v", bad.Problems)
	}

	// A subflow, and a flow that would run itself.
	helper := flow("helper", map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{"v": map[string]any{"type": "number"}}, "required": []string{"v"}},
		"value": map[string]any{"modules": []any{script("times", "export function main(v: number) { return v * 10; }", map[string]any{"v": "=flow_input.v"}, nil)}}}, 200)
	var loaded struct{ Version int }
	json.Unmarshal(call("GET", "/api/flows/"+helper, nil, 200), &loaded)
	json.Unmarshal(call("PUT", "/api/flows/"+helper, map[string]any{"name": "helper", "version": loaded.Version, "definition": map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "self", "value": map[string]any{"type": "flow", "path": "helper"}}}}}}, 400), &bad)
	if !strings.Contains(strings.Join(bad.Problems, "|"), "cannot run itself") {
		t.Fatalf("cycle %v", bad.Problems)
	}

	// The main flow.
	def := map[string]any{
		"summary": "Everything",
		"schema":  map[string]any{"type": "object", "properties": map[string]any{"count": map[string]any{"type": "integer", "default": 4.0}, "names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}},
		"value": map[string]any{"modules": []any{
			script("a", "export function main(x: number) { return x + 1; }", map[string]any{"x": "=flow_input.count"}, nil),
			map[string]any{"id": "b", "value": map[string]any{"type": "script", "path": "double", "input_transforms": map[string]any{"n": map[string]any{"type": "javascript", "expr": "results.a"}}}},
			map[string]any{"id": "loop", "value": map[string]any{"type": "forloopflow", "parallel": true, "parallelism": 2,
				"iterator": map[string]any{"type": "javascript", "expr": "flow_input.names"},
				"modules":  []any{script("greet", "export function main(name: string, i: number) { return `hi ${name}${i}`; }", map[string]any{"name": "=flow_input.iter.value", "i": "=flow_input.iter.index"}, nil)}}},
			map[string]any{"id": "br", "value": map[string]any{"type": "branchone",
				"branches": []any{map[string]any{"summary": "big", "expr": "results.b > 100", "modules": []any{script("big", "export function main() { return 'big'; }", nil, nil)}}},
				"default":  []any{script("small", "export function main() { return 'small'; }", nil, nil)}}},
			map[string]any{"id": "par", "value": map[string]any{"type": "branchall", "parallel": true, "branches": []any{
				map[string]any{"modules": []any{script("one", "export function main() { return 1; }", nil, nil)}},
				map[string]any{"modules": []any{script("two", "export function main() { return 2; }", nil, nil)}}}}},
			map[string]any{"id": "w", "value": map[string]any{"type": "whileloopflow", "modules": []any{
				script("ctr", "export function main(i: number) { return i; }", map[string]any{"i": "=flow_input.iter.index"}, map[string]any{"stop_after_if": map[string]any{"expr": "result >= 2"}})}}},
			script("flaky", "export function main() { throw new Error('always'); }", nil, map[string]any{"retry": map[string]any{"constant": map[string]any{"attempts": 2, "seconds": 0}}, "continue_on_error": true}),
			script("slow", "export async function main() { await new Promise((r) => setTimeout(r, 5000)); return 'late'; }", nil, map[string]any{"timeout": 1, "continue_on_error": true}),
			script("cached", "export function main(seed: number) { return Math.random() + seed; }", map[string]any{"seed": 1}, map[string]any{"cache_ttl": 600}),
			script("skipped", "export function main() { return 'never'; }", nil, map[string]any{"skip_if": map[string]any{"expr": "flow_input.count > 0"}}),
			map[string]any{"id": "nap", "value": map[string]any{"type": "identity"}, "sleep": map[string]any{"type": "static", "value": 1}},
			map[string]any{"id": "sub", "value": map[string]any{"type": "flow", "path": "helper", "input_transforms": map[string]any{"v": map[string]any{"type": "javascript", "expr": "results.b"}}}},
			script("last", "export function main(all: any) { return all; }", map[string]any{"all": "=({a: results.a, b: results.b, loop: results.loop, br: results.br, par: results.par, w: results.w, flaky: !!results.flaky.error, slow: results.slow.error.message, sub: results.sub})"}, nil),
		}},
	}
	everything := flow("everything", def, 200)
	var run struct{ ID string }
	json.Unmarshal(call("POST", "/api/flows/"+everything+"/run", map[string]any{"version": 1, "input": map[string]any{"count": 1.5}}, 400), &bad)
	if !strings.Contains(bad.Problems[0], "count must be a whole number") {
		t.Fatalf("inputs %v", bad.Problems)
	}
	json.Unmarshal(call("POST", "/api/flows/"+everything+"/run", map[string]any{"version": 1, "input": map[string]any{"names": []string{"ann", "bo", "cy"}}}, 202), &run)
	r := finished(run.ID)
	if r.State != "succeeded" {
		t.Fatalf("run %s %+v", r.State, r.Steps)
	}
	var result map[string]any
	json.Unmarshal(r.Result, &result)
	want := map[string]any{"a": 5.0, "b": 10.0, "loop": []any{"hi ann0", "hi bo1", "hi cy2"}, "br": "small", "par": []any{1.0, 2.0}, "w": []any{0.0, 1.0, 2.0}, "flaky": true, "sub": 100.0}
	for k, v := range want {
		if b1, _ := json.Marshal(result[k]); string(b1) != func() string { b2, _ := json.Marshal(v); return string(b2) }() {
			t.Errorf("%s = %s, want %v", k, b1, v)
		}
	}
	if msg, _ := result["slow"].(string); !strings.Contains(msg, "failed") {
		t.Errorf("slow %v", result["slow"])
	}
	if s := step(r, "flaky"); s.Attempts != 3 || len(s.JobIDs) != 3 || s.State != "failed" || s.Note != "continued after the failure" {
		t.Errorf("flaky %+v", s)
	}
	if s := step(r, "skipped"); s.State != "skipped" {
		t.Errorf("skipped %+v", s)
	}
	if s := step(r, "loop[2]/greet"); s.State != "succeeded" || string(s.Result) != `"hi cy2"` {
		t.Errorf("iteration %+v", s)
	}
	if s := step(r, "w[2]/ctr"); s.Note != "stop condition met" {
		t.Errorf("while %+v", s)
	}
	if s := step(r, "sub>times"); s.State != "succeeded" {
		t.Errorf("subflow step %+v", s)
	}
	if s := step(r, "nap"); s.Note != "slept 1s" {
		t.Errorf("sleep %+v", s)
	}
	first := string(step(r, "cached").Result)
	// The second run takes the cached result.
	json.Unmarshal(call("POST", "/api/flows/"+everything+"/run", map[string]any{"version": 1, "input": map[string]any{"names": []string{}}}, 202), &run)
	r2 := finished(run.ID)
	if s := step(r2, "cached"); s.State != "cached" || string(s.Result) != first {
		t.Errorf("cache %+v vs %s", s, first)
	}

	// Early return: the caller gets a's result while b still runs.
	slow := flow("slowflow", map[string]any{"value": map[string]any{"early_return": "a", "modules": []any{
		script("a", "export function main() { return 'early'; }", nil, nil),
		script("b", "export async function main() { await new Promise((r) => setTimeout(r, 3000)); return 'late'; }", nil, nil),
	}}}, 200)
	var called struct {
		JobID, State string
		Early        bool
		Result       json.RawMessage
	}
	json.Unmarshal(call("POST", "/api/flows/"+slow+"/call", map[string]any{"input": map[string]any{}}, 200), &called)
	if !called.Early || string(called.Result) != `"early"` || called.State != "running" {
		t.Fatalf("early %+v", called)
	}
	if r := finished(called.JobID); r.State != "succeeded" || string(r.Result) != `"late"` || string(r.EarlyResult) != `"early"` {
		t.Fatalf("after early return %+v", r)
	}

	// A failure handler gets the error; a stop condition ends a run early.
	failing := flow("failing", map[string]any{"value": map[string]any{
		"modules":        []any{script("boom", "export function main() { throw new Error('kaboom'); }", nil, nil)},
		"failure_module": script("failure", "export function main(message: string, step: string) { return { handled: message.includes('kaboom'), step }; }", map[string]any{"message": "=error.message", "step": "=error.step"}, nil),
	}}, 200)
	json.Unmarshal(call("POST", "/api/flows/"+failing+"/run", map[string]any{"version": 1}, 202), &run)
	if r := finished(run.ID); r.State != "failed" || string(r.Result) != `{"handled":true,"step":"boom"}` {
		t.Fatalf("failure handler %+v", r)
	}
	stopper := flow("stopper", map[string]any{"value": map[string]any{"modules": []any{
		script("s1", "export function main() { return 5; }", nil, map[string]any{"stop_after_if": map[string]any{"expr": "result > 3", "skip_if_stopped": true}}),
		script("s2", "export function main() { return 'not reached'; }", nil, nil),
	}}}, 200)
	json.Unmarshal(call("POST", "/api/flows/"+stopper+"/run", map[string]any{"version": 1}, 202), &run)
	if r := finished(run.ID); r.State != "succeeded" || string(r.Result) != "5" || !r.Skipped || len(r.Steps) != 1 {
		t.Fatalf("stop %+v", r)
	}

	// Mocks apply to test runs only; test runs need no saved flow.
	mocked := map[string]any{"value": map[string]any{"modules": []any{
		script("api", "export function main() { throw new Error('would call production'); }", nil, map[string]any{"mock": map[string]any{"enabled": true, "return_value": map[string]any{"ok": true}}}),
		script("use", "export function main(ok: boolean) { return ok ? 'used the pinned result' : 'no'; }", map[string]any{"ok": "=results.api.ok"}, nil),
	}}}
	json.Unmarshal(call("POST", "/api/flows/test", map[string]any{"name": "mocks", "definition": mocked}, 202), &run)
	if r := finished(run.ID); r.State != "succeeded" || !r.Test || string(r.Result) != `"used the pinned result"` || step(r, "api").State != "mocked" {
		t.Fatalf("mock %+v", r)
	}
	mockedFlow := flow("mocked", mocked, 200)
	json.Unmarshal(call("POST", "/api/flows/"+mockedFlow+"/run", map[string]any{"version": 1}, 202), &run)
	if r := finished(run.ID); r.State != "failed" {
		t.Fatalf("mocks applied outside a test %+v", r)
	}

	// OpenFlow: export as YAML and import it back.
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/flows/"+everything+"/openflow?format=yaml", nil)
	res, err := admin.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	yamlDoc, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.Header.Get("Content-Type") != "application/yaml" || !strings.Contains(string(yamlDoc), "type: forloopflow") || !strings.Contains(string(yamlDoc), "summary: Everything") {
		t.Fatalf("yaml %s %s", res.Header.Get("Content-Type"), yamlDoc)
	}
	var parsed struct {
		Definition struct {
			Value struct{ Modules []struct{ ID string } }
		}
		Problems []string
	}
	json.Unmarshal(call("POST", "/api/flows/openflow", map[string]any{"text": string(yamlDoc)}, 200), &parsed)
	if len(parsed.Problems) != 0 || len(parsed.Definition.Value.Modules) != 13 || parsed.Definition.Value.Modules[2].ID != "loop" {
		t.Fatalf("import %+v", parsed)
	}

	// Flows are workspace items: in the catalog, with their definition and
	// runs, and their runs with steps for members.
	var items []struct{ Kind, ID, Name string }
	json.Unmarshal(call("GET", "/api/workspaces/"+workspaces.DefaultID+"/items?kind=flow", nil, 200), &items)
	if len(items) != 6 {
		t.Fatalf("catalog %+v", items)
	}
	var detail struct {
		Flow json.RawMessage
		Runs []struct{ ID string }
	}
	json.Unmarshal(call("GET", "/api/workspaces/"+workspaces.DefaultID+"/items/flow/"+everything, nil, 200), &detail)
	if !strings.Contains(string(detail.Flow), "forloopflow") || len(detail.Runs) != 2 {
		t.Fatalf("item %s %+v", detail.Flow, detail.Runs)
	}
	var wsRun struct {
		Steps  []stepRun
		Result json.RawMessage
	}
	json.Unmarshal(call("GET", "/api/workspaces/"+workspaces.DefaultID+"/runs/"+detail.Runs[0].ID, nil, 200), &wsRun)
	if len(wsRun.Steps) == 0 || wsRun.Result == nil {
		t.Fatalf("workspace run %+v", wsRun)
	}
	// Members can open a step's own execution too.
	call("GET", "/api/workspaces/"+workspaces.DefaultID+"/runs/"+step(r2, "a").JobIDs[0], nil, 200)

	// Schedules run Flows; a scheduled flow cannot be deleted.
	sched := id(call("POST", "/api/schedules", map[string]any{"name": "nightly flow", "flowId": stopper, "expression": "0 3 * * *", "timezone": "UTC", "missedPolicy": "skip", "enabled": true}, 200))
	call("POST", "/api/schedules", map[string]any{"name": "both", "flowId": stopper, "procedureId": stopper, "expression": "0 3 * * *", "timezone": "UTC", "missedPolicy": "skip"}, 400)
	var schedules []struct{ ID, FlowID, ProcedureID string }
	json.Unmarshal(call("GET", "/api/schedules", nil, 200), &schedules)
	if len(schedules) != 1 || schedules[0].FlowID != stopper || schedules[0].ProcedureID != "" {
		t.Fatalf("schedules %+v", schedules)
	}
	var stopperFlow struct{ Version int }
	json.Unmarshal(call("GET", "/api/flows/"+stopper, nil, 200), &stopperFlow)
	call("DELETE", "/api/flows/"+stopper, map[string]any{"version": stopperFlow.Version}, 409)
	if p, v, err := app.Flows.PrepareSchedule(ctx, stopper); err != nil || p.Kind != "flow.run" || v != stopperFlow.Version {
		t.Fatalf("prepare for schedules %+v %d %v", p, v, err)
	}
	var schedule struct{ Version int }
	json.Unmarshal(call("GET", "/api/workspaces/"+workspaces.DefaultID+"/items/schedule/"+sched, nil, 200), &schedule)
	call("DELETE", "/api/schedules/"+sched, map[string]any{"version": 1}, 200)
	// Deleting moves a flow to the trash, and restoring brings it back.
	call("DELETE", "/api/flows/"+stopper, map[string]any{"version": stopperFlow.Version}, 200)
	var trash []struct{ ID, Kind, Name string }
	json.Unmarshal(call("GET", "/api/workspaces/"+workspaces.DefaultID+"/trash", nil, 200), &trash)
	for _, e := range trash {
		if e.Kind == "flow" {
			call("POST", "/api/workspaces/"+workspaces.DefaultID+"/trash/"+e.ID+"/restore", nil, 200)
		}
	}
	call("GET", "/api/flows/"+stopper, nil, 200)
}
