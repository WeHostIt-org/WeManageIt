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

// TestFlowScheduleNodes covers Flows v2 gaps 2 and 8: a Schedule node
// registers a Schedule the Flow owns when the Flow is saved, and runs as
// whoever last saved it; Schedules and HTTP routes are owner-scoped and
// open to workspace Developers; Insights and the MCP server open to
// members, and Viewers never start runs.
func TestFlowScheduleNodes(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "flowsched_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	send := func(c *http.Client, method, path string, body any) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, data
	}
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		status, data := send(c, method, path, body)
		if status != want {
			t.Fatalf("%s %s: %d %s", method, path, status, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	admin := client()
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password-1", "setupToken": "setup"}, 200)
	people, ids := map[string]*http.Client{"root": admin}, map[string]string{}
	for _, name := range []string{"wanda", "dana", "oscar", "vic", "eve", "nina"} {
		ids[name] = id(call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password-1", "role": "viewer"}, 201))
		people[name] = client()
		call(people[name], "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password-1"}, 200)
	}
	wsA := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Ops"}, 200))
	wsB := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Finance"}, 200))
	join := func(ws, name, role string) {
		t.Helper()
		call(admin, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	join(wsA, "wanda", "admin")
	join(wsA, "dana", "developer")
	join(wsA, "oscar", "operator")
	join(wsA, "vic", "viewer")
	join(wsB, "eve", "developer")

	node := func(id, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": strings.ToUpper(id[:1]) + id[1:], "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	edge := func(from, to string) map[string]any {
		return map[string]any{"id": from + "-" + to, "source": from, "target": to}
	}
	scheduled := func(tick map[string]any) map[string]any {
		return map[string]any{"nodes": []any{tick, node("done", "core.noop", nil)}, "edges": []any{edge("tick", "done")}}
	}
	every5 := map[string]any{"interval": "minutes", "every": 5, "timezone": "Europe/London"}
	flow := id(call(people["dana"], "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "Rotate Logs", "kind": "graph",
		"graph": scheduled(node("tick", "trigger.schedule", every5))}, 200))
	version := 1
	save := func(who string, graph map[string]any, want int) []byte {
		t.Helper()
		out := call(people[who], "PUT", "/api/flows/"+flow, map[string]any{"name": "Rotate Logs", "kind": "graph", "graph": graph, "version": version}, want)
		if want == 200 {
			version++
		}
		return out
	}
	type schedule struct {
		ID, Name, NodeID, FlowID, Owner, Expression, Timezone string
		Enabled                                               bool
		EndsAt                                                *time.Time
	}
	managed := func() []schedule {
		var list []schedule
		json.Unmarshal(call(admin, "GET", "/api/schedules?target=flow:"+flow, nil, 200), &list)
		return list
	}

	// --- Saving registers the node's Schedule, owned by the Flow ---
	s := managed()
	if len(s) != 1 || s[0].NodeID != "tick" || s[0].Name != "Rotate Logs: Tick" || s[0].Owner != "dana" || s[0].Expression != "*/5 * * * *" ||
		s[0].Timezone != "Europe/London" || !s[0].Enabled {
		t.Fatalf("Schedule of the node: %+v", s)
	}
	sched := s[0].ID
	// It changes only in the Flow.
	call(admin, "PUT", "/api/schedules/"+sched, map[string]any{"name": "x", "flowId": flow, "expression": "0 1 * * *", "timezone": "UTC", "missedPolicy": "skip", "enabled": true, "version": 1}, 409)
	call(admin, "DELETE", "/api/schedules/"+sched, map[string]any{"version": 1}, 409)
	// Members of the workspace see it; others do not.
	for who, want := range map[string]bool{"wanda": true, "dana": true, "oscar": true, "vic": true, "eve": false} {
		var list []schedule
		json.Unmarshal(call(people[who], "GET", "/api/schedules", nil, 200), &list)
		if found := len(list) == 1 && list[0].ID == sched; found != want {
			t.Errorf("%s lists %+v", who, list)
		}
	}
	call(people["nina"], "GET", "/api/schedules", nil, 403)

	// A disabled node disables its Schedule; an end date already past
	// leaves it off; a bad rule refuses the save.
	off := node("tick", "trigger.schedule", every5)
	off["settings"] = map[string]any{"disabled": true}
	save("dana", scheduled(off), 200)
	if s = managed(); len(s) != 1 || s[0].ID != sched || s[0].Enabled {
		t.Fatalf("disabled node: %+v", s)
	}
	save("dana", scheduled(node("tick", "trigger.schedule", map[string]any{"interval": "days", "timezone": "UTC", "endAt": "2001-01-01T00:00"})), 200)
	if s = managed(); len(s) != 1 || s[0].Enabled || s[0].EndsAt == nil || s[0].Expression != "0 2 * * *" {
		t.Fatalf("ended node: %+v", s)
	}
	if body := save("dana", scheduled(node("tick", "trigger.schedule", map[string]any{"interval": "weeks", "weekdays": []string{}})), 400); !strings.Contains(string(body), "day of the week") {
		t.Errorf("bad rule: %s", body)
	}
	save("dana", scheduled(node("tick", "trigger.schedule", every5)), 200)
	if s = managed(); len(s) != 1 || s[0].ID != sched || !s[0].Enabled {
		t.Fatalf("node back on: %+v", s)
	}

	// --- A due occurrence runs the Flow from the node, as its saver ---
	app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	type occurrence struct{ Outcome, Detail, JobID string }
	fire := func() occurrence {
		t.Helper()
		db.Exec(ctx, `UPDATE schedules SET next_run=now()-interval '5 seconds' WHERE id=$1`, sched)
		if err := app.Schedules.Tick(ctx, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		var h []occurrence
		json.Unmarshal(call(admin, "GET", "/api/schedules/"+sched+"/history", nil, 200), &h)
		if len(h) == 0 {
			t.Fatal("no occurrence")
		}
		return h[0]
	}
	o := fire()
	if o.Outcome != "queued" && o.Outcome != "started" || o.JobID == "" {
		t.Fatalf("occurrence %+v", o)
	}
	var actor, grant string
	db.QueryRow(ctx, `SELECT actor,COALESCE(delegation,'') FROM jobs WHERE id::text=$1`, o.JobID).Scan(&actor, &grant)
	if actor != "dana" || grant != "flow:"+flow+":execute" {
		t.Fatalf("scheduled run as %s with %q", actor, grant)
	}
	var run struct {
		State string
		Nodes []struct {
			Node   string
			Output json.RawMessage
		}
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && run.State != "succeeded" && run.State != "failed"; time.Sleep(100 * time.Millisecond) {
		if status, data := send(admin, "GET", "/api/flow-runs/"+o.JobID, nil); status == 200 {
			json.Unmarshal(data, &run)
		}
	}
	if run.State != "succeeded" {
		t.Fatalf("scheduled run: %+v", run)
	}
	if out := string(call(admin, "GET", "/api/flow-runs/"+o.JobID+"/nodes/tick", nil, 200)); !strings.Contains(out, "scheduledFor") || !strings.Contains(out, "Europe/London") {
		t.Errorf("Schedule node output %s", out)
	}

	// Once the saver can no longer run the Flow, the occurrence is blocked
	// and audited; saving it as someone who can makes them the owner.
	db.Exec(ctx, `UPDATE workspace_members SET role='viewer' WHERE user_id::text=$1`, ids["dana"])
	if o = fire(); o.Outcome != "blocked" {
		t.Fatalf("occurrence after the saver lost access: %+v", o)
	}
	var blocked int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='flow.run.blocked' AND resource=$1`, flow).Scan(&blocked)
	if blocked != 1 {
		t.Errorf("flow.run.blocked entries: %d", blocked)
	}
	save("wanda", scheduled(node("tick", "trigger.schedule", every5)), 200)
	if s = managed(); len(s) != 1 || s[0].Owner != "wanda" {
		t.Fatalf("after wanda saved: %+v", s)
	}
	db.Exec(ctx, `UPDATE workspace_members SET role='developer' WHERE user_id::text=$1`, ids["dana"])

	// --- Schedules: Developers schedule the Flows they can edit ---
	body := func(name string) map[string]any {
		return map[string]any{"name": name, "flowId": flow, "expression": "0 3 * * *", "timezone": "UTC", "missedPolicy": "skip", "enabled": true}
	}
	own := id(call(people["dana"], "POST", "/api/schedules", body("Nightly"), 200))
	call(people["oscar"], "POST", "/api/schedules", body("Operator's"), 403)
	call(people["vic"], "POST", "/api/schedules", body("Viewer's"), 403)
	call(people["eve"], "POST", "/api/schedules", body("Elsewhere"), 403)
	call(people["nina"], "POST", "/api/schedules", body("Nobody's"), 403)
	proc := map[string]any{"name": "Proc", "procedureId": "00000000-0000-0000-0000-000000000000", "expression": "0 3 * * *", "timezone": "UTC", "missedPolicy": "skip", "enabled": true}
	if status, data := send(people["dana"], "POST", "/api/schedules", proc); status != 403 || !strings.Contains(string(data), "Procedures") {
		t.Errorf("Developer scheduling a Procedure: %d %s", status, data)
	}
	var listed []schedule
	json.Unmarshal(call(people["dana"], "GET", "/api/schedules?target=flow:"+flow, nil, 200), &listed)
	for _, x := range listed {
		if x.ID == own && x.Owner != "dana" {
			t.Errorf("Developer's Schedule owner %q", x.Owner)
		}
	}
	edit := body("Nightly")
	edit["version"] = 1
	call(people["oscar"], "PUT", "/api/schedules/"+own, edit, 403)
	call(people["vic"], "DELETE", "/api/schedules/"+own, map[string]any{"version": 1}, 403)
	call(people["eve"], "GET", "/api/schedules/"+own+"/history", nil, 403)
	call(people["dana"], "PUT", "/api/schedules/"+own, edit, 200)
	call(people["wanda"], "DELETE", "/api/schedules/"+own, map[string]any{"version": 2}, 200)
	call(people["vic"], "GET", "/api/schedules/timeline", nil, 200)
	call(people["vic"], "POST", "/api/schedules/preview", map[string]any{"expression": "0 3 * * *", "timezone": "UTC"}, 200)

	// --- HTTP routes: Developers route to the Flows they can edit ---
	route := map[string]any{"workspaceId": wsA, "name": "rotate", "method": "POST", "path": "/ops/rotate", "flowId": flow, "auth": "none", "enabled": true}
	call(people["oscar"], "POST", "/api/http-routes", route, 403)
	call(people["vic"], "POST", "/api/http-routes", route, 403)
	call(people["eve"], "POST", "/api/http-routes", route, 403)
	routeID := id(call(people["dana"], "POST", "/api/http-routes", route, 200))
	static := map[string]any{"workspaceId": wsA, "name": "site", "method": "GET", "path": "/ops/site", "kind": "static", "auth": "none", "enabled": true}
	call(people["dana"], "POST", "/api/http-routes", static, 403)
	for who, want := range map[string]int{"vic": 1, "oscar": 1, "eve": 0} {
		var list []struct{ ID string }
		json.Unmarshal(call(people[who], "GET", "/api/http-routes", nil, 200), &list)
		if len(list) != want {
			t.Errorf("%s lists routes %+v", who, list)
		}
	}
	call(people["eve"], "GET", "/api/http-routes/"+routeID, nil, 403)
	call(people["oscar"], "DELETE", "/api/http-routes/"+routeID, map[string]any{"version": 1}, 403)
	// The route runs as its owner, raised only for the Flow.
	res, err := http.Post(srv.URL+"/r/ops/rotate", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var started struct{ JobID string }
	json.NewDecoder(res.Body).Decode(&started)
	res.Body.Close()
	if res.StatusCode != 202 || started.JobID == "" {
		t.Fatalf("Developer's route: %d %+v", res.StatusCode, started)
	}
	db.QueryRow(ctx, `SELECT actor,COALESCE(delegation,'') FROM jobs WHERE id::text=$1`, started.JobID).Scan(&actor, &grant)
	if actor != "dana" || grant != "flow:"+flow+":execute" {
		t.Fatalf("route run as %s with %q", actor, grant)
	}
	db.Exec(ctx, `UPDATE workspace_members SET role='viewer' WHERE user_id::text=$1`, ids["dana"])
	res, err = http.Post(srv.URL+"/r/ops/rotate", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='flow.run.blocked' AND resource=$1 AND actor='dana'`, flow).Scan(&blocked)
	// The second for dana: the first was the Schedule's.
	if res.StatusCode != 503 || blocked != 2 {
		t.Errorf("route after its owner lost access: %d, %d blocked entries", res.StatusCode, blocked)
	}
	db.Exec(ctx, `UPDATE workspace_members SET role='developer' WHERE user_id::text=$1`, ids["dana"])
	call(people["dana"], "DELETE", "/api/http-routes/"+routeID, map[string]any{"version": 1}, 200)

	// --- Insights list members' own Flows ---
	other := id(call(people["eve"], "POST", "/api/flows", map[string]any{"workspaceId": wsB, "name": "Ledger", "kind": "graph",
		"graph": map[string]any{"nodes": []any{node("start", "trigger.manual", nil)}, "edges": []any{}}}, 200))
	for who, hidden := range map[string]string{"vic": other, "eve": flow} {
		if body := string(call(people[who], "GET", "/api/flows/insights", nil, 200)); strings.Contains(body, hidden) {
			t.Errorf("%s's Insights show another workspace's Flow: %s", who, body)
		}
	}
	call(people["nina"], "GET", "/api/flows/insights", nil, 403)

	// --- MCP: members get run tools for Flows they may run, and get_run ---
	rpc := func(who, method string, params any) (int, map[string]any) {
		t.Helper()
		status, data := send(people[who], "POST", "/api/mcp?workspace="+wsA, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		var out map[string]any
		json.Unmarshal(data, &out)
		return status, out
	}
	toolsOf := func(who string) []string {
		t.Helper()
		status, out := rpc(who, "tools/list", map[string]any{})
		if status != 200 {
			t.Fatalf("tools/list as %s: %d %v", who, status, out)
		}
		var names []string
		result, _ := out["result"].(map[string]any)
		list, _ := result["tools"].([]any)
		for _, x := range list {
			names = append(names, x.(map[string]any)["name"].(string))
		}
		return names
	}
	has := func(names []string, prefix string) bool {
		for _, n := range names {
			if strings.HasPrefix(n, prefix) {
				return true
			}
		}
		return false
	}
	if tools := toolsOf("vic"); has(tools, "run_") || !has(tools, "get_run") || has(tools, "list_hosts") {
		t.Errorf("Viewer's MCP tools %v", tools)
	}
	if tools := toolsOf("oscar"); !has(tools, "run_flow_") || !has(tools, "get_run") || len(tools) > 3 {
		t.Errorf("Operator's MCP tools %v", tools)
	}
	if tools := toolsOf("root"); !has(tools, "run_flow_") || len(tools) < 5 {
		t.Errorf("administrator's MCP tools %v", tools)
	}
	if _, out := rpc("vic", "tools/call", map[string]any{"name": "run_flow_rotate_logs", "arguments": map[string]any{}}); out["error"] == nil {
		if r, _ := out["result"].(map[string]any); r["isError"] != true {
			t.Errorf("Viewer ran a Flow over MCP: %v", out)
		}
	}
	if status, _ := rpc("nina", "tools/list", map[string]any{}); status != 403 {
		t.Errorf("MCP as someone in no workspace: %d", status)
	}
	var runs int
	db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE actor='vic'`).Scan(&runs)
	if runs != 0 {
		t.Errorf("Viewer started %d jobs", runs)
	}

	// --- Removing the node or the Flow removes its Schedule ---
	save("wanda", map[string]any{"nodes": []any{node("start", "trigger.manual", nil)}, "edges": []any{}}, 200)
	if s = managed(); len(s) != 0 {
		t.Fatalf("after the node was removed: %+v", s)
	}
	save("wanda", scheduled(node("tick", "trigger.schedule", every5)), 200)
	if s = managed(); len(s) != 1 {
		t.Fatalf("node added back: %+v", s)
	}
	call(people["wanda"], "DELETE", "/api/flows/"+flow, map[string]any{"version": version}, 200)
	var left int
	db.QueryRow(ctx, `SELECT count(*) FROM schedules WHERE flow_id::text=$1`, flow).Scan(&left)
	if left != 0 {
		t.Errorf("%d Schedules left after the Flow was deleted", left)
	}
}
