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

// TestWMINodes runs graph Flows with WeManageIt nodes through the whole
// server: Run Action and Run Procedure wait for an Approval on every run
// and are audited, a node that cannot run fails before asking, Incident
// and Send Alert call the API as the run's actor, Check Change Calendar
// sends items out on allowed, and a WeManageIt Event trigger starts a Flow
// on an incident without the Flow's own incidents starting it again.
func TestWMINodes(t *testing.T) {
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
	schema := "wmi_nodes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{16}, 32))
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
		Path, State, Error, Note string
		OutputCounts             []int
	}
	type graphRun struct {
		State      string
		CurrentJob string
		Result     json.RawMessage
		Nodes      []nodeRun
	}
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
	simple := func(id, name, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": name, "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	edge := func(id, from, fromHandle, to string) map[string]any {
		return map[string]any{"id": id, "source": from, "sourceHandle": fromHandle, "target": to}
	}
	save := func(name string, graph map[string]any) string {
		t.Helper()
		return id(call("POST", "/api/flows", map[string]any{"name": name, "kind": "graph", "graph": graph}, 200))
	}
	start := func(flow string) string {
		t.Helper()
		var f struct{ Version int }
		json.Unmarshal(call("GET", "/api/flows/"+flow, nil, 200), &f)
		return id(call("POST", "/api/flows/"+flow+"/run", map[string]any{"version": f.Version, "input": map[string]any{}}, 202))
	}
	type approval struct {
		ID, Kind, RunID, Key, Title, Description string
		DisallowSelf                             bool
	}
	waiting := func(run string) []approval {
		var all, out []approval
		json.Unmarshal(call("GET", "/api/approvals", nil, 200), &all)
		for _, a := range all {
			if a.RunID == run {
				out = append(out, a)
			}
		}
		return out
	}
	audited := func(action string) int {
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "wmi-admin", "password": "wmi-admin-password", "setupToken": "setup"}, 200)

	// The node types are listed for the Builder.
	var specs []struct{ Type, Title, Group string }
	json.Unmarshal(call("GET", "/api/flows/node-types", nil, 200), &specs)
	titles := map[string]string{}
	for _, s := range specs {
		titles[s.Type] = s.Group + "/" + s.Title
	}
	for typ, want := range map[string]string{"wmi.procedure": "wmi/Run Procedure", "wmi.stack": "wmi/Stack", "wmi.server.command": "wmi/Run Command on Server",
		"wmi.incident": "wmi/Incident", "wmi.page": "wmi/Page On-Call", "wmi.alert": "wmi/Send Alert", "wmi.runbook": "wmi/Start Runbook", "wmi.change.check": "wmi/Check Change Calendar", "wmi.slo": "wmi/Get SLO Status", "wmi.readiness": "wmi/Get Readiness",
		"wmi.observe.query": "wmi/Query Observe", "wmi.observe.write": "wmi/Write to Observe", "wmi.inventory": "wmi/Search Inventory", "trigger.wmi": "trigger/WeManageIt Event",
		"core.approval": "wmi/Wait for Approval", "wmi.action": "wmi/Run Action", "wmi.secret": "wmi/Secret"} {
		if titles[typ] != want {
			t.Errorf("node type %s is %q, want %q", typ, titles[typ], want)
		}
	}

	// An Action and a Procedure that runs it.
	action := map[string]any{}
	json.Unmarshal(call("POST", "/api/actions", map[string]any{"name": "probe", "script": "export function main() { return { probed: true }; }", "arguments": map[string]any{}}, 200), &action)
	call("POST", "/api/procedures", map[string]any{"name": "probe all", "stages": []map[string]any{{"name": "Run",
		"steps": []map[string]any{{"action": "action.run", "targets": []string{action["id"].(string)}, "arguments": map[string]any{}}}}}}, 200)

	// Infrastructure nodes ask for an Approval on every run, one at a
	// time, and are audited; the other nodes then run as the actor.
	gated := save("gated", map[string]any{
		"nodes": []any{
			simple("start", "Start", "trigger.manual", nil),
			simple("act", "Probe", "wmi.action", map[string]any{"action": "probe", "approverNotStarter": false}),
			simple("proc", "Probe All", "wmi.procedure", map[string]any{"procedure": "probe all", "approverNotStarter": false}),
			simple("inc", "Open", "wmi.incident", map[string]any{"operation": "create", "title": "Probed by {{ $('Probe').item.json.probed }}", "severity": 4}),
			simple("ack", "Ack", "wmi.incident", map[string]any{"operation": "acknowledge", "incident": "{{ $json.id }}", "message": "seen"}),
			simple("alert", "Tell", "wmi.alert", map[string]any{"mode": "raise", "key": "probe", "title": "Probe {{ $json.state }}", "level": "info"}),
			simple("calm", "Calm", "wmi.alert", map[string]any{"mode": "resolve", "key": "probe"}),
			simple("check", "Window", "wmi.change.check", map[string]any{"kind": "compose.deploy", "label": "probe"}),
		},
		"edges": []any{edge("e1", "start", "", "act"), edge("e2", "act", "", "proc"), edge("e3", "proc", "", "inc"), edge("e4", "inc", "", "ack"),
			edge("e5", "ack", "", "alert"), edge("e6", "alert", "", "calm"), edge("e7", "calm", "", "check")},
	})
	job := start(gated)
	r := wait(job, "waiting", "failed")
	open := waiting(job)
	if r.State != "waiting" || len(open) != 1 || open[0].Title != "Run Action probe" || !strings.Contains(open[0].Description, "- Run Action probe") || open[0].DisallowSelf {
		t.Fatalf("first gate %s %+v %+v", r.State, open, r.Nodes)
	}
	if audited("flow.node.action.run") != 0 {
		t.Fatal("audited before it ran")
	}
	call("POST", "/api/approvals/"+open[0].ID+"/approve", map[string]any{}, 200)
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		if open = waiting(job); len(open) == 2 || time.Now().After(deadline) {
			break
		}
	}
	var next approval
	for _, a := range open {
		if a.Key == "proc#gate" {
			next = a
		}
	}
	if next.ID == "" || next.Title != "Run Procedure probe all" {
		t.Fatalf("second gate %+v", open)
	}
	call("POST", "/api/approvals/"+next.ID+"/approve", map[string]any{}, 200)
	r = wait(job, "succeeded", "failed")
	if r.State != "succeeded" {
		t.Fatalf("gated run %s %+v", r.State, r.Nodes)
	}
	if audited("flow.node.action.run") != 1 || audited("flow.node.procedure.run") != 1 || audited("alert.send") != 1 || audited("alert.resolve") != 1 {
		t.Errorf("audit: action %d procedure %d alert %d", audited("flow.node.action.run"), audited("flow.node.procedure.run"), audited("alert.send"))
	}
	if n := node(r, "check"); len(n.OutputCounts) != 2 || n.OutputCounts[0] != 1 || n.OutputCounts[1] != 0 {
		t.Errorf("change check %+v", n)
	}
	var incidents struct {
		Items []struct{ Title, State string }
	}
	json.Unmarshal(call("GET", "/api/incidents?state=all", nil, 200), &incidents)
	if len(incidents.Items) != 1 || incidents.Items[0].Title != "Probed by true" || incidents.Items[0].State != "acknowledged" {
		t.Errorf("incidents %+v", incidents.Items)
	}
	var stillOpen int
	db.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE key='flow:probe' AND resolved_at IS NULL`).Scan(&stillOpen)
	if stillOpen != 0 {
		t.Error("the raised alert is still open")
	}

	// By default the person who started the run may not approve it.
	own := save("own", map[string]any{"nodes": []any{simple("start", "Start", "trigger.manual", nil), simple("act", "Probe", "wmi.action", map[string]any{"action": "probe"})},
		"edges": []any{edge("e1", "start", "", "act")}})
	job = start(own)
	wait(job, "waiting")
	if open = waiting(job); len(open) != 1 || !open[0].DisallowSelf {
		t.Fatalf("own gate %+v", open)
	}

	// A node that cannot run fails before it asks.
	missing := save("missing", map[string]any{"nodes": []any{simple("start", "Start", "trigger.manual", nil),
		simple("deploy", "Deploy", "wmi.stack", map[string]any{"operation": "deploy", "stack": "nowhere"})},
		"edges": []any{edge("e1", "start", "", "deploy")}})
	job = start(missing)
	r = wait(job, "succeeded", "failed")
	if n := node(r, "deploy"); r.State != "failed" || !strings.Contains(n.Error, "no Stack nowhere") || len(waiting(job)) != 0 {
		t.Fatalf("missing stack %s %+v %+v", r.State, n, waiting(job))
	}
	// Bad parameters are refused on save.
	var bad struct{ Problems []string }
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "bad", "kind": "graph", "graph": map[string]any{"nodes": []any{
		simple("start", "Start", "trigger.manual", nil),
		simple("cmd", "Cmd", "wmi.server.command", map[string]any{"servers": "web", "command": "", "timeout": 900}),
		simple("on", "On", "trigger.wmi", map[string]any{"events": []string{"stack.exploded"}}),
	}, "edges": []any{edge("e1", "start", "", "cmd")}}}, 400), &bad)
	if p := strings.Join(bad.Problems, "|"); !strings.Contains(p, "write the command") || !strings.Contains(p, "1 to 600 seconds") || !strings.Contains(p, "unknown event") {
		t.Errorf("problems %v", bad.Problems)
	}

	// A WeManageIt Event trigger starts a Flow on a new incident; the
	// incident the Flow opens does not start it again.
	echo := save("echo", map[string]any{"nodes": []any{
		simple("on", "On Incident", "trigger.wmi", map[string]any{"events": []string{"incident.triggered"}, "severity": 2}),
		simple("again", "Again", "wmi.incident", map[string]any{"operation": "create", "title": "Echo of {{ $json.title }}", "severity": 1}),
	}, "edges": []any{edge("e1", "on", "", "again")}})
	runs := func() []string {
		rows, err := db.Query(ctx, `SELECT job_id::text FROM flow_runs WHERE flow_id::text=$1 ORDER BY job_id`, echo)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	call("POST", "/api/incidents", map[string]any{"title": "Minor", "severity": 3}, 201)
	call("POST", "/api/incidents", map[string]any{"title": "Disk full", "severity": 2}, 201)
	var got []string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if got = runs(); len(got) > 0 {
			break
		}
	}
	if len(got) != 1 {
		t.Fatalf("event runs %v", got)
	}
	r = wait(got[0], "succeeded", "failed")
	if r.State != "succeeded" {
		t.Fatalf("event run %s %+v", r.State, r.Nodes)
	}
	time.Sleep(time.Second)
	if got = runs(); len(got) != 1 {
		t.Fatalf("the Flow's own incident started it again: %v", got)
	}
	json.Unmarshal(call("GET", "/api/incidents?state=all&q=Echo", nil, 200), &incidents)
	if len(incidents.Items) != 1 || incidents.Items[0].Title != "Echo of Disk full" {
		t.Errorf("echo incidents %+v", incidents.Items)
	}
}
