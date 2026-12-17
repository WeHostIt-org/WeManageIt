package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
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

// TestWorkflows runs durable workflows through the server: TypeScript on
// Deno with tasks, parallel tasks, an Action, a Flow, a durable sleep that
// holds no execution, a failure caught by the script and a recorded step;
// the call endpoint; cancelling a sleeping run; a failing workflow; and a
// Python workflow whose replays and tasks run in containers.
func TestWorkflows(t *testing.T) {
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
	schema := "workflows_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	workerDone, driverDone := make(chan error, 1), make(chan struct{})
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	go func() { defer close(driverDone); app.Actions.RunWorkflows(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
		<-driverDone
	}()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	request := func(method, p string, body any) (*http.Response, []byte) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res, data
	}
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		res, data := request(method, p, body)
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
	type task struct {
		Seq, Replay       int
		Kind, Name, State string
		JobID             *string
		Result            json.RawMessage
		Error             string
	}
	type run struct {
		ID, State, Error string
		Replays          int
		Result           json.RawMessage
		Tasks            []task
	}
	get := func(runID string) run {
		var r run
		json.Unmarshal(call("GET", "/api/workflow-runs/"+runID, nil, 200), &r)
		return r
	}
	until := func(runID string, done func(run) bool) run {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if r := get(runID); done(r) {
				return r
			}
		}
		t.Fatalf("workflow %s did not get there: %+v", runID, get(runID))
		return run{}
	}
	ended := func(r run) bool { return r.State != "replaying" && r.State != "waiting" }
	start := func(action string, args map[string]any) string {
		t.Helper()
		var a struct{ Version int }
		json.Unmarshal(call("GET", "/api/actions/"+action, nil, 200), &a)
		res, data := request("POST", "/api/actions/"+action+"/run", map[string]any{"version": a.Version, "arguments": args})
		if res.StatusCode != 202 || res.Header.Get("X-WMI-Workflow-Run") == "" {
			t.Fatalf("start %d %s", res.StatusCode, data)
		}
		return res.Header.Get("X-WMI-Workflow-Run")
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "wf-admin", "password": "wf-admin-password", "setupToken": "setup"}, 200)
	call("POST", "/api/actions", map[string]any{"name": "double", "script": "export function main(n: number) {\n  return n * 2;\n}\n"}, 200)
	call("POST", "/api/flows", map[string]any{"name": "tenx", "definition": map[string]any{
		"schema": map[string]any{"type": "object", "properties": map[string]any{"v": map[string]any{"type": "number"}}},
		"value": map[string]any{"modules": []any{map[string]any{"id": "x", "value": map[string]any{"type": "rawscript", "language": "deno",
			"content": "export function main(v: number) { return v * 10; }", "input_transforms": map[string]any{"v": map[string]any{"type": "javascript", "expr": "flow_input.v"}}}}}}}}, 200)

	orchestrate := id(call("POST", "/api/actions", map[string]any{"name": "orchestrate", "script": `import { action, flow, sleep, step, task } from "./workflow.ts";

const square = task("square", (n: number) => n * n);

export async function main(n: number = 3) {
  const seed = await step("seed", () => Math.random());
  const [a, b] = await Promise.all([square(n), square(n + 1)]);
  const d = await action("double", { n: a });
  const f = await flow("tenx", { v: b });
  await sleep(2);
  let caught = "";
  try {
    await action("nope");
  } catch (e) {
    caught = (e as Error).message;
  }
  return { seed, a, b, d, f, caught };
}
`}, 200))
	runID := start(orchestrate, map[string]any{})
	// While it sleeps, no execution of it is pending or running.
	sleeping := until(runID, func(r run) bool {
		for _, t := range r.Tasks {
			if t.Kind == "sleep" && t.State == "sleeping" {
				return true
			}
		}
		return ended(r)
	})
	if sleeping.State != "waiting" {
		t.Fatalf("not sleeping: %+v", sleeping)
	}
	var active int
	db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE state IN ('pending','running')`).Scan(&active)
	if active != 0 {
		t.Fatalf("%d executions held during a durable sleep", active)
	}
	r := until(runID, ended)
	var result map[string]any
	json.Unmarshal(r.Result, &result)
	if r.State != "succeeded" || result["a"] != 9.0 || result["b"] != 16.0 || result["d"] != 18.0 || result["f"] != 160.0 || !strings.Contains(result["caught"].(string), "No Action nope") {
		t.Fatalf("run %+v %s", r, r.Result)
	}
	var calls []string
	for _, t := range r.Tasks {
		calls = append(calls, t.Kind+":"+t.Name+":"+t.State)
	}
	if strings.Join(calls, " ") != "step:seed:succeeded task:square:succeeded task:square:succeeded action:double:succeeded flow:tenx:succeeded sleep:2s:succeeded action:nope:failed" ||
		r.Tasks[1].Replay != r.Tasks[2].Replay || r.Replays != 6 {
		t.Fatalf("calls %v, replays %d, %+v", calls, r.Replays, r.Tasks)
	}
	// The step's value was recorded once and returned on every replay.
	if string(r.Tasks[0].Result) != func() string { b, _ := json.Marshal(result["seed"]); return string(b) }() {
		t.Fatalf("step %s vs %v", r.Tasks[0].Result, result["seed"])
	}
	// Each task ran as its own execution.
	if r.Tasks[1].JobID == nil || *r.Tasks[1].JobID == *r.Tasks[2].JobID {
		t.Fatalf("task executions %+v", r.Tasks)
	}

	// The call endpoint waits for the whole run.
	var called struct {
		State, WorkflowRunID string
		Result               json.RawMessage
	}
	json.Unmarshal(call("POST", "/api/actions/"+orchestrate+"/call", map[string]any{"arguments": map[string]any{"n": 2}, "timeoutSeconds": 120}, 200), &called)
	if called.State != "succeeded" || called.WorkflowRunID == "" || !strings.Contains(string(called.Result), `"a":4`) {
		t.Fatalf("call %+v %s", called, called.Result)
	}
	var runs []run
	json.Unmarshal(call("GET", "/api/actions/"+orchestrate+"/workflow-runs", nil, 200), &runs)
	if len(runs) != 2 {
		t.Fatalf("runs %+v", runs)
	}

	// Cancelling a sleeping run stops it for good.
	waiter := id(call("POST", "/api/actions", map[string]any{"name": "waiter", "script": "import { sleep } from \"./workflow.ts\";\n\nexport async function main() {\n  await sleep(300);\n  return \"woke\";\n}\n"}, 200))
	waitID := start(waiter, nil)
	until(waitID, func(r run) bool { return len(r.Tasks) == 1 && r.Tasks[0].State == "sleeping" })
	call("POST", "/api/workflow-runs/"+waitID+"/cancel", nil, 200)
	time.Sleep(500 * time.Millisecond)
	if w := get(waitID); w.State != "cancelled" || w.Tasks[0].State != "cancelled" {
		t.Fatalf("cancel %+v", w)
	}
	call("POST", "/api/workflow-runs/"+waitID+"/cancel", nil, 409)

	// A workflow that fails reports the script's error.
	failing := id(call("POST", "/api/actions", map[string]any{"name": "failing", "script": "import { task } from \"./workflow.ts\";\n\nconst one = task(\"one\", () => 1);\n\nexport async function main() {\n  await one();\n  throw new Error(\"broke after one\");\n}\n"}, 200))
	f := until(start(failing, nil), ended)
	if f.State != "failed" || !strings.Contains(f.Error, "broke after one") {
		t.Fatalf("failing %+v", f)
	}

	// Workflows run on their own, not as steps.
	var bad struct{ Problems []string }
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "uses", "definition": map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "a", "value": map[string]any{"type": "script", "path": "orchestrate"}}}}}}, 400), &bad)
	if !strings.Contains(strings.Join(bad.Problems, " "), "durable workflow") {
		t.Fatalf("flow step %v", bad.Problems)
	}

	// Python, in containers.
	sh, python := os.Getenv("WMI_TEST_BASH"), os.Getenv("WMI_TEST_PIP")
	if sh == "" || python == "" {
		t.Log("Python in containers skipped: set WMI_TEST_BASH and WMI_TEST_PIP")
		return
	}
	engine := &localEngine{sh: sh, python: python, root: t.TempDir(), volumes: map[string]string{}, containers: map[string]*localContainer{}}
	ts := httptest.NewTLSServer(engine)
	defer ts.Close()
	cert := ts.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	env := id(call("POST", "/api/environments", map[string]any{"name": "runner", "endpoint": ts.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	py := id(call("POST", "/api/actions", map[string]any{"name": "pyflow", "runtime": "python", "settings": map[string]any{"environmentId": env}, "script": `import asyncio
from wmi_workflow import sleep, step, task

@task
def cube(n):
    return n ** 3

async def main(n: int = 2):
    tag = await step("tag", lambda: "run-" + str(n))
    a, b = await asyncio.gather(cube(n), cube(n + 1))
    await sleep(1)
    return {"tag": tag, "sum": a + b}
`}, 200))
	p := until(start(py, nil), ended)
	var pyResult struct {
		Tag string
		Sum float64
	}
	json.Unmarshal(p.Result, &pyResult)
	if p.State != "succeeded" || pyResult.Tag != "run-2" || pyResult.Sum != 35 {
		t.Fatalf("python %+v %s", p, p.Result)
	}
	if engine.took("create run") < 5 {
		t.Fatalf("python replays and tasks ran in %d containers", engine.took("create run"))
	}
}
