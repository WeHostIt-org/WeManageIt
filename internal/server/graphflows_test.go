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
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestGraphFlows runs graph Flows with real Deno nodes through the whole
// server: items through branches and a Merge, skipped branches, per-item
// runs, retries and the error output, pinned data in test runs only, an
// Approval that resumes on a new execution, the concurrency limit, node
// records and their items, versions, and an OpenFlow Flow converted to a
// graph giving the same result.
func TestGraphFlows(t *testing.T) {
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
	schema := "graph_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{15}, 32))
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
	resumeDone := make(chan struct{})
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	go func() { defer close(resumeDone); app.Flows.RunResumes(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
		<-resumeDone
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
	type nodeRun struct {
		Path, NodeID, State, Error, Note string
		Attempts                         int
		JobIDs                           []string
		InputCounts, OutputCounts        []int
	}
	type graphRun struct {
		State, Kind, CurrentJob string
		Test                    bool
		Result                  json.RawMessage
		Nodes                   []nodeRun
	}
	// flowRun is a run as it stands; it has no record until it starts.
	flowRun := func(job string) graphRun {
		var r graphRun
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/flow-runs/"+job, nil)
		if res, err := admin.Do(req); err == nil {
			defer res.Body.Close()
			json.NewDecoder(res.Body).Decode(&r)
		}
		return r
	}
	wait := func(job string, states ...string) graphRun {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			r := flowRun(job)
			for _, s := range states {
				if r.State == s {
					return r
				}
			}
		}
		var j struct{ Output string }
		json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
		t.Fatalf("run %s did not reach %v; output:\n%s", job, states, j.Output)
		return graphRun{}
	}
	node := func(r graphRun, path string) nodeRun {
		t.Helper()
		for _, n := range r.Nodes {
			if n.Path == path {
				return n
			}
		}
		t.Fatalf("no node %s in %+v", path, r.Nodes)
		return nodeRun{}
	}
	code := func(id, name, content string, inputs map[string]any, settings map[string]any) map[string]any {
		n := map[string]any{"id": id, "name": name, "type": "core.code", "position": []float64{0, 0},
			"parameters": map[string]any{"language": "deno", "code": content, "inputs": inputs}}
		if settings != nil {
			n["settings"] = settings
		}
		return n
	}
	simple := func(id, name, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": name, "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	edge := func(id, from, fromHandle, to, toHandle string) map[string]any {
		return map[string]any{"id": id, "source": from, "sourceHandle": fromHandle, "target": to, "targetHandle": toHandle}
	}
	save := func(name string, graph map[string]any, want int) string {
		t.Helper()
		return id(call("POST", "/api/flows", map[string]any{"name": name, "kind": "graph", "graph": graph}, want))
	}
	version := func(flow string) int {
		var f struct{ Version int }
		json.Unmarshal(call("GET", "/api/flows/"+flow, nil, 200), &f)
		return f.Version
	}
	start := func(flow string, input map[string]any, want int) string {
		t.Helper()
		return id(call("POST", "/api/flows/"+flow+"/run", map[string]any{"version": version(flow), "input": input}, want))
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "graph-admin", "password": "graph-admin-password", "setupToken": "setup"}, 200)

	// Validation names the graph's problems.
	var bad struct{ Problems []string }
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "bad", "kind": "graph", "graph": map[string]any{
		"nodes": []any{simple("start", "Start", "trigger.manual", nil), simple("a", "A", "core.noop", nil)},
		"edges": []any{edge("e1", "start", "", "a", ""), edge("e2", "a", "", "a", "")},
	}}, 400), &bad)
	if !strings.Contains(strings.Join(bad.Problems, "|"), "connected to itself") {
		t.Fatalf("problems %v", bad.Problems)
	}

	// Items fan out, split by an If, run per item on one side, and merge.
	main := map[string]any{
		"schema": map[string]any{"type": "object", "properties": map[string]any{"count": map[string]any{"type": "integer"}}},
		"nodes": []any{
			simple("start", "Start", "trigger.manual", nil),
			code("make", "Make", "export function main(count: number) { return Array.from({ length: count }, (_, i) => ({ v: i })); }",
				map[string]any{"count": "{{ $json.count }}"}, nil),
			simple("split", "Big", "core.if", map[string]any{"condition": "{{ $json.v >= 2 }}"}),
			code("double", "Double", "export function main(v: number) { return { v: v * 2, doubled: true }; }",
				map[string]any{"v": "{{ $json.v }}"}, map[string]any{"mode": "perItem", "itemParallelism": 2}),
			simple("keep", "Keep", "core.noop", nil),
			simple("join", "Join", "core.merge", map[string]any{"mode": "append"}),
			simple("never", "Never", "core.noop", nil),
			simple("all", "All", "core.aggregate", map[string]any{"field": "values"}),
		},
		"edges": []any{
			edge("e1", "start", "", "make", ""),
			edge("e2", "make", "", "split", ""),
			edge("e3", "split", "true", "double", ""),
			edge("e4", "split", "false", "keep", ""),
			edge("e5", "double", "", "join", "in0"),
			edge("e6", "keep", "", "join", "in1"),
			edge("e7", "join", "", "all", ""),
			edge("e8", "make", "", "never_if", ""),
		},
	}
	// e8 names a node that does not exist.
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "main", "kind": "graph", "graph": main}, 400), &bad)
	main["edges"] = main["edges"].([]any)[:7]
	// Never hangs off an If output no item takes.
	main["nodes"] = append(main["nodes"].([]any), simple("gate", "Gate", "core.if", map[string]any{"condition": "{{ false }}"}))
	main["edges"] = append(main["edges"].([]any), edge("e8", "start", "", "gate", ""), edge("e9", "gate", "true", "never", ""))
	mainID := save("main", main, 200)
	r := wait(start(mainID, map[string]any{"count": 4}, 202), "succeeded", "failed")
	if r.State != "succeeded" || r.Kind != "graph" {
		t.Fatalf("main run %s %+v", r.State, r.Nodes)
	}
	var result struct{ Values []map[string]any }
	json.Unmarshal(r.Result, &result)
	if b, _ := json.Marshal(result.Values); string(b) != `[{"doubled":true,"v":4},{"doubled":true,"v":6},{"v":0},{"v":1}]` {
		t.Fatalf("main result %s", r.Result)
	}
	if n := node(r, "double"); n.State != "succeeded" || len(n.JobIDs) != 2 || n.InputCounts[0] != 2 || n.OutputCounts[0] != 2 {
		t.Errorf("double %+v", n)
	}
	if n := node(r, "split"); len(n.OutputCounts) != 2 || n.OutputCounts[0] != 2 || n.OutputCounts[1] != 2 {
		t.Errorf("if %+v", n)
	}
	if n := node(r, "never"); n.State != "skipped" {
		t.Errorf("never %+v", n)
	}
	// A node's items, page by page.
	var page struct {
		Total   int
		Handles []string
		Items   []struct{ JSON map[string]any }
	}
	json.Unmarshal(call("GET", "/api/flow-runs/"+r.CurrentJob+"/nodes/split?handle=false&limit=1&offset=1", nil, 200), &page)
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].JSON["v"] != 1.0 || len(page.Handles) != 2 {
		t.Errorf("node items %+v", page)
	}
	call("GET", "/api/flow-runs/"+r.CurrentJob+"/nodes/missing", nil, 404)

	// Retries, then the error output; a node that continues after failing.
	failing := map[string]any{
		"nodes": []any{
			simple("start", "Start", "trigger.manual", nil),
			code("flaky", "Flaky", "export function main() { throw new Error('always'); }", nil,
				map[string]any{"retry": map[string]any{"attempts": 1, "seconds": 0}, "onError": "errorOutput"}),
			simple("caught", "Caught", "core.noop", nil),
			code("again", "Again", "export function main() { throw new Error('again'); }", nil, map[string]any{"onError": "continue"}),
		},
		"edges": []any{edge("e1", "start", "", "flaky", ""), edge("e2", "flaky", "error", "caught", ""), edge("e3", "caught", "", "again", "")},
	}
	r = wait(start(save("failing", failing, 200), map[string]any{}, 202), "succeeded", "failed")
	if r.State != "succeeded" {
		t.Fatalf("failing run %s %+v", r.State, r.Nodes)
	}
	if n := node(r, "flaky"); n.Attempts != 2 || n.State != "continued" || n.OutputCounts[1] != 1 {
		t.Errorf("flaky %+v", n)
	}
	if n := node(r, "again"); n.State != "continued" || !strings.Contains(n.Error, "again") {
		t.Errorf("again %+v", n)
	}
	// Without onError a failure fails the run.
	failing["nodes"].([]any)[1].(map[string]any)["settings"] = map[string]any{}
	failing["edges"] = failing["edges"].([]any)[:1]
	failing["nodes"] = failing["nodes"].([]any)[:2]
	r = wait(start(save("fails", failing, 200), map[string]any{}, 202), "succeeded", "failed")
	if r.State != "failed" || node(r, "flaky").State != "failed" {
		t.Fatalf("fails run %s %+v", r.State, r.Nodes)
	}

	// Pinned data stands in for a node in test runs, never in runs.
	pinned := map[string]any{
		"nodes": []any{simple("start", "Start", "trigger.manual", nil),
			code("fetch", "Fetch", "export function main() { return { from: 'script' }; }", nil, nil)},
		"edges":   []any{edge("e1", "start", "", "fetch", "")},
		"pinData": map[string]any{"fetch": []any{map[string]any{"json": map[string]any{"from": "pin"}}}},
	}
	var test struct{ ID string }
	json.Unmarshal(call("POST", "/api/flows/test", map[string]any{"name": "pinned", "kind": "graph", "graph": pinned, "input": map[string]any{}}, 202), &test)
	r = wait(test.ID, "succeeded", "failed")
	if n := node(r, "fetch"); r.State != "succeeded" || n.State != "pinned" || len(n.JobIDs) != 0 || !strings.Contains(string(r.Result), "pin") {
		t.Errorf("test run %s %+v %s", r.State, n, r.Result)
	}
	r = wait(start(save("pinned", pinned, 200), map[string]any{}, 202), "succeeded", "failed")
	if n := node(r, "fetch"); n.State != "succeeded" || !strings.Contains(string(r.Result), "script") {
		t.Errorf("run with pins %+v %s", n, r.Result)
	}

	// Run to Here runs only what a node depends on; Run This Node reuses
	// an earlier run's results for the nodes before it.
	partial := map[string]any{
		"nodes": []any{simple("start", "Start", "trigger.manual", nil),
			code("roll", "Roll", "export function main() { return { n: Math.random() }; }", nil, nil),
			simple("use", "Use", "core.noop", nil),
			code("other", "Other", "export function main() { return { other: true }; }", nil, nil)},
		"edges": []any{edge("e1", "start", "", "roll", ""), edge("e2", "roll", "", "use", ""), edge("e3", "start", "", "other", "")},
	}
	partialID := save("partial", partial, 200)
	partialTest := func(body map[string]any, want int) string {
		t.Helper()
		in := map[string]any{"flowId": partialID, "kind": "graph", "graph": partial, "input": map[string]any{}}
		for k, v := range body {
			in[k] = v
		}
		return id(call("POST", "/api/flows/test", in, want))
	}
	rolled := func(job string) string {
		var page struct {
			Items []struct{ JSON map[string]any }
		}
		json.Unmarshal(call("GET", "/api/flow-runs/"+job+"/nodes/use", nil, 200), &page)
		if len(page.Items) != 1 {
			t.Fatalf("use items %+v", page)
		}
		b, _ := json.Marshal(page.Items[0].JSON["n"])
		return string(b)
	}
	toUse := partialTest(map[string]any{"destination": "use"}, 202)
	r = wait(toUse, "succeeded", "failed")
	if r.State != "succeeded" || node(r, "use").State != "succeeded" {
		t.Fatalf("run to here %s %+v", r.State, r.Nodes)
	}
	for _, n := range r.Nodes {
		if n.NodeID == "other" {
			t.Errorf("run to here ran other: %+v", n)
		}
	}
	firstRoll := rolled(r.CurrentJob)
	reused := partialTest(map[string]any{"destination": "use", "reuse": toUse}, 202)
	r = wait(reused, "succeeded", "failed")
	if r.State != "succeeded" || rolled(r.CurrentJob) != firstRoll {
		t.Fatalf("run this node %s %+v: rolled again", r.State, r.Nodes)
	}
	if fresh := rolled(wait(partialTest(map[string]any{"destination": "use"}, 202), "succeeded").CurrentJob); fresh == firstRoll {
		t.Errorf("run to here reused %s", fresh)
	}
	partialTest(map[string]any{"destination": "missing"}, 400)
	partialTest(map[string]any{"destination": "use", "reuse": test.ID}, 400)

	// Only the nodes that changed since the reused run, and the ones
	// after them, run again (changed.go); the server says which.
	var accepted struct {
		ID      string
		Changed []string
		Stale   []string
	}
	reuseTest := func(graph map[string]any, body map[string]any) {
		t.Helper()
		in := map[string]any{"flowId": partialID, "kind": "graph", "graph": graph, "input": map[string]any{}, "reuse": toUse}
		for k, v := range body {
			in[k] = v
		}
		accepted.Changed, accepted.Stale = nil, nil
		json.Unmarshal(call("POST", "/api/flows/test", in, 202), &accepted)
	}
	reuseTest(partial, map[string]any{"destination": "use"})
	if len(accepted.Changed) != 0 || len(accepted.Stale) != 0 {
		t.Errorf("nothing changed, but %+v", accepted)
	}
	wait(accepted.ID, "succeeded")
	edited := map[string]any{
		"nodes": []any{simple("start", "Start", "trigger.manual", nil),
			code("roll", "Roll", "export function main() { return { n: Math.random(), v: 2 }; }", nil, nil),
			simple("use", "Use", "core.noop", nil),
			code("other", "Other", "export function main() { return { other: true }; }", nil, nil)},
		"edges": partial["edges"],
	}
	reuseTest(edited, map[string]any{"destination": "use"})
	if strings.Join(accepted.Changed, ",") != "roll" || strings.Join(accepted.Stale, ",") != "use" {
		t.Errorf("changed roll: %+v", accepted)
	}
	r = wait(accepted.ID, "succeeded", "failed")
	if r.State != "succeeded" || rolled(r.CurrentJob) == firstRoll {
		t.Errorf("a changed node did not run again: %s %+v", r.State, r.Nodes)
	}
	// Run Changed: the whole Flow, keeping the unchanged nodes' results;
	// Other never ran in that run, so it runs.
	reuseTest(partial, map[string]any{"changedOnly": true})
	r = wait(accepted.ID, "succeeded", "failed")
	if r.State != "succeeded" || rolled(r.CurrentJob) != firstRoll || node(r, "other").State != "succeeded" {
		t.Errorf("run changed: %s %+v", r.State, r.Nodes)
	}
	call("POST", "/api/flows/test", map[string]any{"flowId": partialID, "kind": "graph", "graph": partial, "input": map[string]any{}, "changedOnly": true}, 400)

	// An Approval suspends the run; the response resumes it on a new
	// execution without running finished nodes again.
	gated := map[string]any{
		"nodes": []any{simple("start", "Start", "trigger.manual", nil),
			code("before", "Before", "export function main() { return { n: 5 }; }", nil, nil),
			simple("gate", "Gate", "core.approval", map[string]any{"title": "Release gate"}),
			code("after", "After", "export function main(n: number, ok: string) { return { n, ok }; }",
				map[string]any{"n": "{{ $node.Before.json.n }}", "ok": "{{ $json.approval.payload.reason }}"}, nil)},
		"edges": []any{edge("e1", "start", "", "before", ""), edge("e2", "before", "", "gate", ""), edge("e3", "gate", "", "after", "")},
	}
	job := start(save("gated", gated, 200), map[string]any{}, 202)
	wait(job, "waiting")
	type approval struct{ ID, Kind, RunID, Key, Title string }
	var open []approval
	json.Unmarshal(call("GET", "/api/approvals", nil, 200), &open)
	var gate approval
	for _, a := range open {
		if a.Kind == "flow" && a.RunID == job {
			gate = a
		}
	}
	if gate.Key != "gate" || gate.Title != "Release gate" {
		t.Fatalf("graph approval %+v in %+v", gate, open)
	}
	call("POST", "/api/approvals/"+gate.ID+"/approve", map[string]any{"payload": map[string]any{"reason": "ship"}}, 200)
	r = wait(job, "succeeded", "failed")
	if r.State != "succeeded" || string(r.Result) != `{"n":5,"ok":"ship"}` || r.CurrentJob == job {
		t.Fatalf("gated run %s %s current %s %+v", r.State, r.Result, r.CurrentJob, r.Nodes)
	}
	if n := node(r, "before"); len(n.JobIDs) != 1 {
		t.Errorf("before ran %d times", len(n.JobIDs))
	}

	// One run at a time: the second is refused while the first waits.
	slow := map[string]any{
		"settings": map[string]any{"concurrency": 1},
		"nodes":    []any{simple("start", "Start", "trigger.manual", nil), simple("nap", "Nap", "core.wait", map[string]any{"seconds": 3})},
		"edges":    []any{edge("e1", "start", "", "nap", "")},
	}
	slowID := save("slow", slow, 200)
	first := start(slowID, map[string]any{}, 202)
	start(slowID, map[string]any{}, 409)
	wait(first, "succeeded")
	wait(start(slowID, map[string]any{}, 202), "succeeded")
	// Two at a time.
	slow["settings"] = map[string]any{"concurrency": 2}
	call("PUT", "/api/flows/"+slowID, map[string]any{"name": "slow", "kind": "graph", "graph": slow, "version": version(slowID)}, 200)
	a, b := start(slowID, map[string]any{}, 202), start(slowID, map[string]any{}, 202)
	start(slowID, map[string]any{}, 409)
	wait(a, "succeeded")
	wait(b, "succeeded")
	// Every save kept a version.
	var versions []struct {
		Version int
		Kind    string
	}
	json.Unmarshal(call("GET", "/api/flows/"+slowID+"/versions", nil, 200), &versions)
	if len(versions) != 2 || versions[0].Kind != "graph" {
		t.Errorf("versions %+v", versions)
	}

	// An OpenFlow Flow converts to a graph that gives the same result.
	script := func(id, content string, inputs map[string]string) map[string]any {
		transforms := map[string]any{}
		for k, v := range inputs {
			transforms[k] = map[string]any{"type": "javascript", "expr": v}
		}
		return map[string]any{"id": id, "value": map[string]any{"type": "rawscript", "language": "deno", "content": content, "input_transforms": transforms}}
	}
	def := map[string]any{
		"schema": map[string]any{"type": "object", "properties": map[string]any{"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}},
		"value": map[string]any{"modules": []any{
			script("a", "export function main(n: number) { return n + 1; }", map[string]string{"n": "flow_input.names.length"}),
			map[string]any{"id": "loop", "value": map[string]any{"type": "forloopflow", "iterator": map[string]any{"type": "javascript", "expr": "flow_input.names"},
				"modules": []any{script("greet", "export function main(name: string, i: number) { return `hi ${name}${i}`; }", map[string]string{"name": "flow_input.iter.value", "i": "flow_input.iter.index"})}}},
			map[string]any{"id": "br", "value": map[string]any{"type": "branchone",
				"branches": []any{map[string]any{"expr": "results.a > 3", "modules": []any{script("big", "export function main() { return 'big'; }", nil)}}},
				"default":  []any{script("small", "export function main() { return 'small'; }", nil)}}},
			map[string]any{"id": "par", "value": map[string]any{"type": "branchall", "parallel": true, "branches": []any{
				map[string]any{"modules": []any{script("one", "export function main() { return 1; }", nil)}},
				map[string]any{"modules": []any{script("two", "export function main() { return 2; }", nil)}}}}},
			script("last", "export function main(all: any) { return all; }", map[string]string{"all": "({a: results.a, loop: results.loop, br: results.br, par: results.par, prev: previous_result})"}),
		}},
	}
	open1 := id(call("POST", "/api/flows", map[string]any{"name": "openflow", "definition": def}, 200))
	input := map[string]any{"names": []string{"ann", "bo"}}
	before := wait(start(open1, input, 202), "succeeded", "failed")
	var preview struct {
		Graph    map[string]any
		Problems []string
	}
	json.Unmarshal(call("POST", "/api/flows/convert", map[string]any{"definition": def}, 200), &preview)
	if len(preview.Problems) != 0 || preview.Graph == nil {
		t.Fatalf("convert preview %+v", preview)
	}
	call("POST", "/api/flows/"+open1+"/convert", map[string]any{"save": true, "version": version(open1)}, 200)
	var converted struct{ Kind string }
	json.Unmarshal(call("GET", "/api/flows/"+open1, nil, 200), &converted)
	if converted.Kind != "graph" {
		t.Fatalf("converted kind %q", converted.Kind)
	}
	after := wait(start(open1, input, 202), "succeeded", "failed")
	if before.State != "succeeded" || after.State != "succeeded" || string(before.Result) != string(after.Result) {
		t.Fatalf("parity: OpenFlow %s %s, graph %s %s %+v", before.State, before.Result, after.State, after.Result, after.Nodes)
	}
	// The OpenFlow version stays, and restores.
	json.Unmarshal(call("GET", "/api/flows/"+open1+"/versions", nil, 200), &versions)
	if len(versions) < 2 || versions[len(versions)-1].Kind != "openflow" {
		t.Fatalf("converted versions %+v", versions)
	}
	call("POST", "/api/flows/"+open1+"/versions/1/restore", map[string]any{"version": version(open1)}, 200)
	json.Unmarshal(call("GET", "/api/flows/"+open1, nil, 200), &converted)
	if converted.Kind != "openflow" {
		t.Fatalf("restored kind %q", converted.Kind)
	}
	// While loops stay OpenFlow.
	call("POST", "/api/flows/convert", map[string]any{"definition": map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "w", "value": map[string]any{"type": "whileloopflow", "modules": []any{script("x", "export function main() { return 1; }", nil)}}}}}}}, 200)
	call("POST", "/api/flows/"+mainID+"/convert", map[string]any{"save": true, "version": version(mainID)}, 409)

	// Executions v2: a failed run retries from its failed node, then
	// starts the Error Flow once; runs can be searched by their data.
	type runInfo struct {
		JobID, State, Source, RetryOf, RetryJob, RetryState, ErrorFlowJob, ErrorOf string
		Number                                                                     int64
		Attempt                                                                    int
		Match                                                                      *struct{ Path, Node, Side, Snippet string }
	}
	listRuns := func(flow, query string) []runInfo {
		var out []runInfo
		json.Unmarshal(call("GET", "/api/flows/"+flow+"/runs"+query, nil, 200), &out)
		return out
	}
	runInfoOf := func(job string) runInfo {
		var r runInfo
		json.Unmarshal(call("GET", "/api/flow-runs/"+job, nil, 200), &r)
		return r
	}
	handlerID := save("on failure", map[string]any{
		"nodes": []any{simple("start", "Start", "trigger.manual", nil), simple("note", "Note", "core.noop", nil)},
		"edges": []any{edge("e1", "start", "", "note", "")},
	}, 200)
	retrying := map[string]any{
		"settings": map[string]any{"retry": map[string]any{"attempts": 1, "minutes": 1}, "errorFlow": handlerID},
		"nodes": []any{
			simple("start", "Start", "trigger.manual", nil),
			code("make", "Make", "export function main() { return [{ host: 'staff01', v: 7 }]; }", nil, nil),
			code("boom", "Boom", "export function main() { throw new Error('boom-marker'); }", nil, nil),
		},
		"edges": []any{edge("e1", "start", "", "make", ""), edge("e2", "make", "", "boom", "")},
	}
	// The Error Flow must be another Flow of the workspace.
	retrying["settings"].(map[string]any)["errorFlow"] = platform.ID()
	save("retrying", retrying, 400)
	retrying["settings"].(map[string]any)["errorFlow"] = handlerID
	retryingID := save("retrying", retrying, 200)
	origin := start(retryingID, map[string]any{}, 202)
	wait(origin, "failed")
	var failed runInfo
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if failed = runInfoOf(origin); failed.RetryJob != "" {
			break
		}
	}
	if failed.Source != "run" || failed.RetryJob == "" || failed.RetryState != "pending" || failed.ErrorFlowJob != "" || failed.Number == 0 {
		t.Fatalf("failed run %+v", failed)
	}
	// Bring the retry forward instead of waiting a minute.
	if _, err := db.Exec(ctx, `UPDATE jobs SET run_after=now() WHERE id::text=$1`, failed.RetryJob); err != nil {
		t.Fatal(err)
	}
	retried := wait(failed.RetryJob, "failed")
	if n := node(retried, "make"); n.State != "succeeded" || len(n.JobIDs) != 0 && n.JobIDs[0] != node(wait(origin, "failed"), "make").JobIDs[0] {
		t.Errorf("the retry ran make again: %+v", n)
	}
	var retry runInfo
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if retry = runInfoOf(failed.RetryJob); retry.ErrorFlowJob != "" {
			break
		}
	}
	if retry.Source != "retry" || retry.RetryOf != origin || retry.Attempt != 1 || retry.RetryJob != "" || retry.ErrorFlowJob == "" {
		t.Fatalf("retry %+v", retry)
	}
	wait(retry.ErrorFlowJob, "succeeded")
	if h := runInfoOf(retry.ErrorFlowJob); h.Source != "errorFlow" || h.ErrorOf != failed.RetryJob {
		t.Errorf("error flow run %+v", h)
	}
	var handled struct {
		Items []struct{ JSON map[string]any }
	}
	json.Unmarshal(call("GET", "/api/flow-runs/"+retry.ErrorFlowJob+"/nodes/note", nil, 200), &handled)
	if len(handled.Items) != 1 {
		t.Fatalf("error flow items %+v", handled)
	}
	execution, _ := handled.Items[0].JSON["execution"].(map[string]any)
	if execution["node"] != "boom" || execution["retryOf"] != origin || !strings.Contains(execution["error"].(string), "boom-marker") {
		t.Errorf("error flow input %+v", handled.Items[0].JSON)
	}
	// Search: text in an error, a field's value, and the state filter.
	found := listRuns(retryingID, "?q=BOOM-marker")
	if len(found) != 2 || found[0].Match == nil || found[0].Match.Side != "error" || !strings.Contains(found[0].Match.Snippet, "boom-marker") {
		t.Errorf("text search %+v", found)
	}
	if found = listRuns(retryingID, "?q=host:staff01"); len(found) != 2 || found[0].Match.Node != "Make" {
		t.Errorf("field search %+v", found)
	}
	if found = listRuns(retryingID, "?q=v:7&state=failed"); len(found) != 2 {
		t.Errorf("number search %+v", found)
	}
	if found = listRuns(retryingID, "?q=host:nowhere"); len(found) != 0 {
		t.Errorf("no match %+v", found)
	}
	call("GET", "/api/flows/"+retryingID+"/runs?q=ab", nil, 400)
	if found = listRuns(retryingID, "?before="+strconv.FormatInt(retry.Number, 10)); len(found) != 1 || found[0].JobID != origin {
		t.Errorf("paging %+v", found)
	}
	// A waiting retry can be cancelled, and then nothing follows.
	again := start(retryingID, map[string]any{}, 202)
	wait(again, "failed")
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && runInfoOf(again).RetryJob == ""; time.Sleep(100 * time.Millisecond) {
	}
	if c := runInfoOf(again); c.RetryJob == "" {
		t.Fatalf("no retry queued %+v", c)
	}
	var cancelled runInfo
	json.Unmarshal(call("POST", "/api/flow-runs/"+again+"/cancel-retry", nil, 200), &cancelled)
	if cancelled.RetryState != "cancelled" {
		t.Errorf("cancelled retry %+v", cancelled)
	}
	call("POST", "/api/flow-runs/"+again+"/cancel-retry", nil, 409)
	// Tests are never retried.
	var testRun struct{ ID string }
	json.Unmarshal(call("POST", "/api/flows/test", map[string]any{"flowId": retryingID, "name": "retrying", "kind": "graph", "graph": retrying}, 202), &testRun)
	wait(testRun.ID, "failed")
	time.Sleep(500 * time.Millisecond)
	if c := runInfoOf(testRun.ID); c.RetryJob != "" || c.ErrorFlowJob != "" || c.Source != "test" {
		t.Errorf("test run followed up %+v", c)
	}
}
