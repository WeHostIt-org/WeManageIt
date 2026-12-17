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

// TestScheduleRunnables runs Schedules of Actions through the server with
// real Deno: arguments per Schedule, a one-time run, the primary Schedule,
// a check that polls for new items with state and then skips, an error
// handler after a failure and a recovery handler after the next success,
// a durable workflow followed to its end, and the timeline.
func TestScheduleRunnables(t *testing.T) {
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
	schema := "sched_runnables_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{17}, 32))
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
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	action := func(name, script string) string {
		return id(call("POST", "/api/actions", map[string]any{"name": name, "script": script}, 200))
	}
	tick := func() {
		t.Helper()
		if err := app.Schedules.Tick(ctx, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	due := func(schedule string) {
		db.Exec(ctx, `UPDATE schedules SET next_run=now()-interval '5 seconds',enabled=true WHERE id=$1`, schedule)
	}
	type occurrence struct {
		Outcome, Detail, JobID, RunState, CheckJobID, HandlerJobID string
		Jobs                                                       []string
	}
	history := func(schedule string) []occurrence {
		var out []occurrence
		json.Unmarshal(call("GET", "/api/schedules/"+schedule+"/history", nil, 200), &out)
		return out
	}
	// settle ticks until the latest occurrence is followed to its end.
	settle := func(schedule string, done func(occurrence) bool) occurrence {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
			tick()
			if h := history(schedule); len(h) > 0 && done(h[0]) {
				return h[0]
			}
		}
		t.Fatalf("schedule %s did not settle: %+v", schedule, history(schedule))
		return occurrence{}
	}
	result := func(job string) any {
		var v any
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var state string
			db.QueryRow(ctx, `SELECT state FROM jobs WHERE id::text=$1`, job).Scan(&state)
			if state == "succeeded" {
				raw, _ := app.Actions.Result(ctx, job)
				json.Unmarshal(raw, &v)
				return v
			}
		}
		t.Fatalf("job %s did not succeed", job)
		return nil
	}

	call("POST", "/api/auth/setup", map[string]string{"username": "sched-admin", "password": "sched-admin-password", "setupToken": "setup"}, 200)
	target := action("target", "export function main(n: number = 1, fail: boolean = false) {\n  if (fail) throw new Error(\"boom \" + n);\n  return n * 10;\n}\n")
	check := action("check", "export function main(state: number | null) {\n  const seen = state ?? 0;\n  if (seen >= 1) return false;\n  return { items: [{ n: 1 }, { n: 2 }], state: seen + 1 };\n}\n")
	onError := action("on-error", "export function main(error: string, failures: number, schedule: string) {\n  return { error, failures, schedule };\n}\n")
	onRecover := action("on-recover", "export function main(failures: number) {\n  return { recovered: failures };\n}\n")
	workflow := action("wf", "import { step } from \"./workflow.ts\";\n\nexport async function main() {\n  return await step(\"five\", () => 5);\n}\n")

	// A one-time run with its own arguments; it is the Action's primary
	// Schedule until another takes over.
	at := time.Now().Add(time.Hour).UTC()
	call("POST", "/api/schedules", map[string]any{"name": "once", "actionId": target, "kind": "once", "missedPolicy": "once", "enabled": true, "args": map[string]any{"n": 3}}, 400)
	once := id(call("POST", "/api/schedules", map[string]any{"name": "once", "actionId": target, "kind": "once", "runAt": at, "timezone": "UTC", "missedPolicy": "once", "enabled": true, "args": map[string]any{"n": 3}, "primary": true}, 200))
	call("POST", "/api/schedules", map[string]any{"name": "bad", "actionId": target, "expression": "*/30 * * * *", "timezone": "UTC", "missedPolicy": "skip", "enabled": true, "checkActionId": platform.ID()}, 400)
	due(once)
	o := settle(once, func(o occurrence) bool { return o.RunState != "" })
	if o.Outcome != "queued" || o.RunState != "succeeded" || result(o.JobID) != 30.0 {
		t.Fatalf("one-time occurrence %+v", o)
	}
	var enabled bool
	db.QueryRow(ctx, `SELECT enabled FROM schedules WHERE id=$1`, once).Scan(&enabled)
	if enabled {
		t.Fatal("a one-time Schedule is disabled once it ran")
	}

	// Failures go to the error handler; the next success to the recovery
	// handler. This Schedule becomes the primary one.
	flaky := id(call("POST", "/api/schedules", map[string]any{"name": "flaky", "actionId": target, "expression": "*/30 * * * *", "timezone": "UTC", "missedPolicy": "once",
		"enabled": true, "args": map[string]any{"n": 7, "fail": true}, "errorHandlerId": onError, "recoveryHandlerId": onRecover, "primary": true}, 200))
	var list []struct {
		ID      string
		Primary bool
	}
	json.Unmarshal(call("GET", "/api/schedules?target=action:"+target, nil, 200), &list)
	if len(list) != 2 || list[0].ID != flaky || !list[0].Primary || list[1].Primary {
		t.Fatalf("primary schedules %+v", list)
	}
	due(flaky)
	o = settle(flaky, func(o occurrence) bool { return o.RunState != "" })
	if o.RunState != "failed" || o.HandlerJobID == "" {
		t.Fatalf("failed occurrence %+v", o)
	}
	handled, _ := result(o.HandlerJobID).(map[string]any)
	if !strings.Contains(handled["error"].(string), "boom 7") || handled["failures"] != 1.0 || handled["schedule"] != "flaky" {
		t.Fatalf("error handler got %+v", handled)
	}
	var version int
	db.QueryRow(ctx, `SELECT version FROM schedules WHERE id=$1`, flaky).Scan(&version)
	call("PUT", "/api/schedules/"+flaky, map[string]any{"name": "flaky", "actionId": target, "expression": "*/30 * * * *", "timezone": "UTC", "missedPolicy": "once",
		"enabled": true, "args": map[string]any{"n": 7}, "errorHandlerId": onError, "recoveryHandlerId": onRecover, "primary": true, "version": version}, 200)
	due(flaky)
	o = settle(flaky, func(o occurrence) bool { return o.RunState != "" })
	if o.RunState != "succeeded" || o.HandlerJobID == "" {
		t.Fatalf("recovered occurrence %+v", o)
	}
	if got, _ := result(o.HandlerJobID).(map[string]any); got["recovered"] != 1.0 {
		t.Fatalf("recovery handler got %+v", got)
	}

	// A check polls for new items: one run per item, then nothing new.
	poll := id(call("POST", "/api/schedules", map[string]any{"name": "poll", "actionId": target, "expression": "*/30 * * * *", "timezone": "UTC", "missedPolicy": "once",
		"enabled": true, "checkActionId": check}, 200))
	due(poll)
	o = settle(poll, func(o occurrence) bool { return o.RunState != "" })
	if o.Outcome != "queued" || len(o.Jobs) != 2 || o.CheckJobID == "" || o.RunState != "succeeded" {
		t.Fatalf("polled occurrence %+v", o)
	}
	got := []any{result(o.Jobs[0]), result(o.Jobs[1])}
	if !(got[0] == 10.0 && got[1] == 20.0) && !(got[0] == 20.0 && got[1] == 10.0) {
		t.Fatalf("polled runs returned %v", got)
	}
	due(poll)
	o = settle(poll, func(o occurrence) bool { return o.Outcome != "checking" })
	if o.Outcome != "skipped" || o.Detail != "The check returned false" {
		t.Fatalf("second poll %+v", o)
	}

	// A durable workflow is followed through its run.
	wf := id(call("POST", "/api/schedules", map[string]any{"name": "wf", "actionId": workflow, "expression": "*/30 * * * *", "timezone": "UTC", "missedPolicy": "once", "enabled": true}, 200))
	due(wf)
	o = settle(wf, func(o occurrence) bool { return o.RunState != "" })
	if o.RunState != "succeeded" {
		t.Fatalf("workflow occurrence %+v", o)
	}

	// The timeline shows what ran and what comes next, in order.
	var timeline []struct {
		Name     string
		At       time.Time
		Upcoming bool
		Outcome  string
	}
	json.Unmarshal(call("GET", "/api/schedules/timeline?hours=2", nil, 200), &timeline)
	past, next := map[string]int{}, map[string]int{}
	for i, e := range timeline {
		if i > 0 && e.At.Before(timeline[i-1].At) {
			t.Fatalf("timeline out of order at %d", i)
		}
		if e.Upcoming {
			next[e.Name]++
		} else {
			past[e.Name]++
		}
	}
	if past["flaky"] != 2 || past["poll"] != 2 || past["once"] != 1 || next["flaky"] < 4 || next["once"] != 0 {
		t.Fatalf("timeline past %v upcoming %v", past, next)
	}
}
