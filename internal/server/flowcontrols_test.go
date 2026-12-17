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

// TestFlowControls checks a step whose data is deleted after use, a step's
// priority, and restarting a failed run from a step with the latest
// version, keeping the earlier steps' results.
func TestFlowControls(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "flowctl_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{22}, 32))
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
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	type step struct {
		Path, State, Note string
		JobIDs            []string
		Result            json.RawMessage
	}
	type frun struct {
		JobID, State string
		Result       json.RawMessage
		Steps        []step
	}
	waitRun := func(job string) frun {
		t.Helper()
		var r frun
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
			req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/flow-runs/"+job, nil)
			res, err := admin.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(res.Body)
			res.Body.Close()
			json.Unmarshal(data, &r)
			if r.State != "" && r.State != "pending" && r.State != "running" {
				return r
			}
		}
		t.Fatalf("run %s did not end: %+v", job, r)
		return r
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "flowctl", "password": "flowctl-password", "setupToken": "setup"}, 200)
	definition := func(fail bool) map[string]any {
		check := "export function main(token: string) { if (token !== 'tok') throw new Error('bad token'); return 'ok:' + token; }"
		if fail {
			check = "export function main(token: string) { throw new Error('flaky ' + token.length); }"
		}
		return map[string]any{"value": map[string]any{"modules": []any{
			map[string]any{"id": "a", "value": map[string]any{"type": "rawscript", "language": "deno", "content": "export function main() { return 5; }"}},
			map[string]any{"id": "secret", "delete_after_use": true, "priority": 7, "value": map[string]any{"type": "rawscript", "language": "deno", "content": "export function main() { return 'tok'; }"}},
			map[string]any{"id": "use", "value": map[string]any{"type": "rawscript", "language": "deno", "content": check,
				"input_transforms": map[string]any{"token": map[string]any{"type": "javascript", "expr": "results.secret"}}}},
		}}}
	}
	call("POST", "/api/flows", map[string]any{"name": "bad prio", "definition": map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "x", "priority": 500, "value": map[string]any{"type": "identity"}}}}}}, 400)
	var f struct {
		ID      string
		Version int
	}
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "pipeline", "definition": definition(true)}, 200), &f)
	var started struct{ ID string }
	json.Unmarshal(call("POST", "/api/flows/"+f.ID+"/run", map[string]any{"version": f.Version, "input": map[string]any{}}, 202), &started)
	failed := waitRun(started.ID)
	if failed.State != "failed" {
		t.Fatalf("first run %+v", failed)
	}
	byPath := map[string]step{}
	for _, s := range failed.Steps {
		byPath[s.Path] = s
	}
	// The secret step's result reached the next step, but is kept nowhere.
	sec := byPath["secret"]
	if sec.Note != "deleted after use" || len(sec.Result) != 0 || len(sec.JobIDs) != 1 {
		t.Fatalf("secret step %+v", sec)
	}
	var child struct {
		Output   string
		Scrubbed bool
		Priority int
	}
	json.Unmarshal(call("GET", "/api/jobs/"+sec.JobIDs[0], nil, 200), &child)
	if !child.Scrubbed || !strings.Contains(child.Output, "deleted after use") || child.Priority != 7 {
		t.Fatalf("secret execution %+v", child)
	}
	if !strings.Contains(string(call("GET", "/api/jobs/"+byPath["use"].JobIDs[0], nil, 200)), "flaky 3") {
		t.Fatal("the next step received the result")
	}

	// Restarting from the failed step with the fixed, latest version.
	call("POST", "/api/flow-runs/"+started.ID+"/restart", map[string]any{"from": "nope"}, 400)
	json.Unmarshal(call("PUT", "/api/flows/"+f.ID, map[string]any{"name": "pipeline", "definition": definition(false), "version": f.Version}, 200), &f)
	var again struct{ ID string }
	json.Unmarshal(call("POST", "/api/flow-runs/"+started.ID+"/restart", map[string]any{"from": "use", "latest": true}, 202), &again)
	done := waitRun(again.ID)
	// The deleted result is gone, so "use" gets none and fails cleanly;
	// restart from the secret step instead to produce it again.
	if done.State != "failed" {
		t.Fatalf("restart without the deleted result %+v", done)
	}
	json.Unmarshal(call("POST", "/api/flow-runs/"+started.ID+"/restart", map[string]any{"from": "secret", "latest": true}, 202), &again)
	done = waitRun(again.ID)
	if done.State != "succeeded" || string(done.Result) != `"ok:tok"` {
		t.Fatalf("restart from secret %+v %s", done, done.Result)
	}
	for _, s := range done.Steps {
		if s.Path == "a" && (len(s.JobIDs) != 1 || s.JobIDs[0] != byPath["a"].JobIDs[0]) {
			t.Fatalf("step a ran again: %+v", s)
		}
	}
}
