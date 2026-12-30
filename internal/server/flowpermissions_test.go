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

	"github.com/jackc/pgx/v5/pgxpool"

	apimodule "wemanageit/internal/modules/api"
	"wemanageit/internal/platform"
)

// flowRouteNeeds is what every Flow operation in the API catalog needs:
// read, run or write on the Flow it names (or the run's Flow), member
// (anyone in a workspace), developer (develops in the workspace the body
// names) or admin (instance administrators). TestFlowPermissions fails
// when an operation is missing here, so a new Flow route must say who may
// call it. Workspace (a member of the workspace the request names) and
// wsadmin (its Owners and Admins) are for the AI usage routes. The resume hooks (/hooks/flow-runs/{job}/resume) are not in
// the catalog: they take the wait's own token, never a session.
var flowRouteNeeds = map[string]string{
	"GET /api/flows":                                                       "member",
	"POST /api/flows":                                                      "developer",
	"GET /api/flows/languages":                                             "member",
	"POST /api/flows/check":                                                "developer",
	"POST /api/flows/test":                                                 "developer",
	"POST /api/flows/openflow":                                             "developer",
	"POST /api/flows/convert":                                              "developer",
	"GET /api/flows/node-types":                                            "member",
	"GET /api/flows/expressions/helpers":                                   "member",
	"GET /api/flows/insights":                                              "member",
	"PUT /api/flows/{id}/insights":                                         "write",
	"POST /api/flows/settings/binary/test":                                 "admin",
	"GET /api/flows/{id}/collaborate":                                      "write",
	"GET /api/flow-runs/{job}/files/{file}":                                "read",
	"GET /api/flows/{id}/pinned-files/{file}":                              "read",
	"POST /api/flows/{id}/pinned-files":                                    "write",
	"GET /api/flows/settings":                                              "admin",
	"PUT /api/flows/settings":                                              "admin",
	"GET /api/flows/{id}":                                                  "read",
	"PUT /api/flows/{id}":                                                  "write",
	"DELETE /api/flows/{id}":                                               "write",
	"GET /api/flows/{id}/openflow":                                         "read",
	"GET /api/flows/{id}/graph":                                            "read",
	"POST /api/flows/{id}/run":                                             "run",
	"POST /api/flows/{id}/call":                                            "run",
	"GET /api/flows/{id}/runs":                                             "read",
	"POST /api/flows/{id}/convert":                                         "write",
	"GET /api/flows/{id}/versions":                                         "read",
	"GET /api/flows/{id}/versions/{version}":                               "read",
	"POST /api/flows/{id}/versions/{version}/restore":                      "write",
	"GET /api/flows/{id}/nodes/{node}/listen":                              "read",
	"POST /api/flows/{id}/nodes/{node}/listen":                             "write",
	"GET /api/flows/{id}/expressions/context":                              "read",
	"POST /api/flows/{id}/expressions/evaluate":                            "write",
	"GET /api/flow-runs/{job}":                                             "read",
	"GET /api/flow-runs/{job}/nodes/{path}":                                "read",
	"GET /api/flow-runs/{job}/events":                                      "read",
	"POST /api/flow-runs/{job}/cancel":                                     "run",
	"POST /api/flow-runs/{job}/restart":                                    "run",
	"POST /api/flow-runs/{job}/cancel-retry":                               "run",
	"GET /api/flows/{id}/nodes/{node}/chat":                                "read",
	"POST /api/flows/{id}/nodes/{node}/chat-token":                         "write",
	"POST /api/flows/{id}/nodes/{node}/test-chat":                          "run",
	"GET /api/flows/{id}/ai-sessions":                                      "read",
	"POST /api/flows/{id}/ai-sessions/clear":                               "write",
	"GET /api/flows/ai/usage":                                              "workspace",
	"GET /api/flows/ai/evaluations":                                        "workspace",
	"PUT /api/flows/ai/limits":                                             "wsadmin",
	"GET /api/flows/ai/prices":                                             "member",
	"PUT /api/flows/ai/prices":                                             "admin",
	"GET /api/flows/ai/prices/source":                                      "admin",
	"PUT /api/flows/ai/prices/source":                                      "admin",
	"POST /api/flows/ai/prices/fetch":                                      "admin",
	"POST /api/flows/import/n8n":                                           "developer",
	"GET /api/flow-templates":                                              "viewer",
	"POST /api/flow-templates":                                             "developer",
	"GET /api/flow-templates/{id}":                                         "viewer",
	"PUT /api/flow-templates/{id}":                                         "developer",
	"POST /api/flow-templates/{id}/archive":                                "developer",
	"POST /api/flow-templates/{id}/restore":                                "developer",
	"POST /api/flows/node-options":                                         "developer",
	"GET /api/flows/{id}/nodes/{node}/webhook":                             "write",
	"POST /api/flows/{id}/nodes/{node}/webhook/secret":                     "write",
	"GET /api/flows/{id}/nodes/{node}/hook":                                "write",
	"POST /api/flows/{id}/nodes/{node}/hook/secret":                        "write",
	"GET /api/flows/{id}/nodes/{node}/listener":                            "write",
	"POST /api/flows/ai/build":                                             "developer",
	"GET /api/flows/{id}/evaluations":                                      "read",
	"POST /api/flows/{id}/evaluations":                                     "write",
	"GET /api/flows/{id}/evaluations/{evaluation}":                         "read",
	"PUT /api/flows/{id}/evaluations/{evaluation}":                         "write",
	"POST /api/flows/{id}/evaluations/{evaluation}/archive":                "write",
	"GET /api/flows/{id}/evaluations/{evaluation}/cases":                   "read",
	"POST /api/flows/{id}/evaluations/{evaluation}/cases":                  "write",
	"POST /api/flows/{id}/evaluations/{evaluation}/cases/import":           "write",
	"POST /api/flows/{id}/evaluations/{evaluation}/cases/from-run":         "write",
	"PUT /api/flows/{id}/evaluations/{evaluation}/cases/{caseId}":          "write",
	"POST /api/flows/{id}/evaluations/{evaluation}/cases/{caseId}/archive": "write",
	"GET /api/flows/{id}/evaluations/{evaluation}/runs":                    "read",
	"POST /api/flows/{id}/evaluations/{evaluation}/runs":                   "run",
	"GET /api/flows/{id}/evaluation-runs/{run}":                            "read",
	"POST /api/flows/{id}/evaluation-runs/{run}/cancel":                    "run",
	"GET /api/flows/ai/vector-stores":                                      "workspace",
	"POST /api/flows/ai/vector-stores/archive":                             "developer",
	// Work Automation (WK5): the Flows that automate Work, as the Flows
	// list is, for administrators only.
	"GET /api/flows/work-rules": "admin",
}

// TestFlowPermissions covers Automation v2 MR 9: every Flow route against
// every workspace role, runs that act with their owner's rights (an
// Operator's run resumes after an Approval, a Developer's Webhook runs as
// them, Run Flow needs run access to the sub-Flow, and a run whose owner
// loses access stops with flow.run.blocked), and the access field.
func TestFlowPermissions(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// Setup has no limit but go test's -timeout; the requests get theirs below.
	ctx := context.Background()
	// A plain pool: OpenDatabase would prepare the shared public schema too,
	// and wait for every other test package that does.
	rootDB, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "flowperm_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	// One limit for the hundreds of requests together. Each had 20 seconds
	// before, so a single slow one on a busy machine failed the test.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	// send reads at most the response's start: the run stream stays open.
	send := func(c *http.Client, method, path string, body any) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		rctx, done := context.WithCancel(ctx)
		defer done()
		req, _ := http.NewRequestWithContext(rctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		if strings.HasSuffix(path, "/collaborate") {
			// The co-editing WebSocket refuses browser requests without an Origin.
			req.Header.Set("Origin", srv.URL)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			return res.StatusCode, nil
		}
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
	// nina belongs to no workspace.

	simple := func(id, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": strings.ToUpper(id[:1]) + id[1:], "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	edge := func(from, to string) map[string]any {
		return map[string]any{"id": from + "-" + to, "source": from, "target": to}
	}
	graph := func(nodes []any, edges ...any) map[string]any {
		return map[string]any{"nodes": nodes, "edges": edges}
	}
	plain := graph([]any{simple("start", "trigger.manual", nil), simple("done", "core.noop", nil)}, edge("start", "done"))
	flow := id(call(people["dana"], "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "Nightly Patch Report", "kind": "graph", "graph": plain}, 200))

	// A finished run of it, recorded as the coordinator would have.
	var run struct{ ID string }
	json.Unmarshal(call(people["oscar"], "POST", "/api/flows/"+flow+"/run", map[string]any{"version": 1}, 202), &run)
	var delegation string
	db.QueryRow(ctx, `SELECT delegation FROM jobs WHERE id::text=$1`, run.ID).Scan(&delegation)
	if delegation != "flow:"+flow+":execute" {
		t.Fatalf("operator's run delegation %q", delegation)
	}
	if _, err = db.Exec(ctx, `UPDATE jobs SET state='failed',finished_at=now() WHERE id::text=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO flow_runs(job_id,flow_id,version,definition,kind) VALUES($1,$2,1,'','graph')`, run.ID, flow); err != nil {
		t.Fatal(err)
	}

	template := id(call(people["dana"], "POST", "/api/flow-templates", map[string]any{"workspaceId": wsA, "name": "Patch Report", "graph": plain}, 201))

	// --- Every Flow route against every role ---
	templatePaths := strings.NewReplacer("{id}", template)
	paths := strings.NewReplacer("{file}", "00000000-0000-0000-0000-000000000000", "{id}", flow, "{job}", run.ID, "{version}", "1", "{node}", "done", "{path}", "done", "{evaluation}", "00000000-0000-0000-0000-000000000000", "{caseId}", "00000000-0000-0000-0000-000000000000", "{run}", "00000000-0000-0000-0000-000000000000")
	// Bodies that never change anything: stale versions, unknown nodes and
	// definitions that do not check.
	bodies := map[string]map[string]any{
		"POST /api/flows":                                 {"workspaceId": wsA},
		"POST /api/flows/check":                           {"workspaceId": wsA},
		"POST /api/flows/ai/build":                        {"workspaceId": wsA},
		"POST /api/flows/node-options":                    {"workspaceId": wsA},
		"POST /api/flows/test":                            {"workspaceId": wsA},
		"POST /api/flows/openflow":                        {"workspaceId": wsA, "text": "{"},
		"POST /api/flows/convert":                         {"workspaceId": wsA},
		"PUT /api/flows/settings":                         {"privateHosts": []string{}},
		"PUT /api/flows/{id}":                             {"name": "Nightly Patch Report", "kind": "graph", "graph": plain, "version": 99},
		"DELETE /api/flows/{id}":                          {"version": 99},
		"POST /api/flows/{id}/run":                        {"version": 99},
		"POST /api/flows/{id}/call":                       {"version": 99},
		"POST /api/flows/{id}/convert":                    {},
		"POST /api/flows/{id}/versions/{version}/restore": {"version": 99},
		"POST /api/flows/{id}/expressions/evaluate":       {"node": "missing", "template": "{{ 1 }}"},
		"POST /api/flow-runs/{job}/restart":               {"from": "missing"},
		"POST /api/flows/{id}/ai-sessions/clear":          {"node": "missing"},
		"PUT /api/flows/ai/limits":                        {"workspaceId": wsA, "provider": "ai_anthropic", "scope": "workspace"},
		"PUT /api/flows/ai/prices":                        {"model": "missing-model", "reset": true},
		"PUT /api/flows/ai/prices/source":                 {"enabled": false},
		"POST /api/flows/import/n8n":                      {"workspaceId": wsA, "text": "{"},
		"POST /api/flow-templates":                        {"workspaceId": wsA},
		"PUT /api/flow-templates/{id}":                    {"name": ""},
		"POST /api/flows/ai/vector-stores/archive":        {"workspaceId": wsA, "store": "missing"},
	}
	query := map[string]string{"GET /api/flows/{id}/expressions/context": "?node=done", "GET /api/flows/ai/usage": "?workspaceId=" + wsA, "GET /api/flows/ai/evaluations": "?workspaceId=" + wsA, "GET /api/flow-templates": "?workspaceId=" + wsA, "GET /api/flows/ai/vector-stores": "?workspaceId=" + wsA}
	allowed := map[string][]string{
		"read":      {"root", "wanda", "dana", "oscar", "vic"},
		"run":       {"root", "wanda", "dana", "oscar"},
		"write":     {"root", "wanda", "dana"},
		"developer": {"root", "wanda", "dana"},
		"member":    {"root", "wanda", "dana", "oscar", "vic", "eve"},
		"viewer":    {"root", "wanda", "dana", "oscar", "vic"},
		"admin":     {"root"},
		"workspace": {"root", "wanda", "dana", "oscar", "vic"},
		"wsadmin":   {"root", "wanda"},
	}
	seen := 0
	for _, op := range apimodule.AuthOperations() {
		if !strings.HasPrefix(op.Path, "/api/flows") && !strings.HasPrefix(op.Path, "/api/flow-runs") && !strings.HasPrefix(op.Path, "/api/flow-templates") && !strings.HasPrefix(op.Path, "/hooks/flow") {
			continue
		}
		key := op.Method + " " + op.Path
		need, ok := flowRouteNeeds[key]
		if !ok {
			t.Errorf("%s has no expectation in flowRouteNeeds: say who may call it", key)
			continue
		}
		seen++
		path := paths.Replace(op.Path) + query[key]
		if strings.HasPrefix(op.Path, "/api/flow-templates/") {
			path = templatePaths.Replace(op.Path)
		}
		for _, who := range []string{"root", "wanda", "dana", "oscar", "vic", "eve", "nina"} {
			var body any
			if b, ok := bodies[key]; ok {
				body = b
			}
			status, data := send(people[who], op.Method, path, body)
			allow := false
			for _, a := range allowed[need] {
				allow = allow || a == who
			}
			switch {
			case allow && (status == 401 || status == 403):
				t.Errorf("%s as %s: refused (%d %s), want allowed (%s)", key, who, status, data, need)
			case !allow && status != 403:
				t.Errorf("%s as %s: %d %s, want 403 (%s)", key, who, status, data, need)
			}
		}
	}
	// A platform operator is no administrator either: Work Automation stays
	// closed to them, as to the workspace administrator above.
	call(admin, "POST", "/api/users", map[string]string{"username": "opal", "password": "opal-password-1", "role": "operator"}, 201)
	opal := client()
	call(opal, "POST", "/api/auth/login", map[string]string{"username": "opal", "password": "opal-password-1"}, 200)
	call(opal, "GET", "/api/flows/work-rules", nil, 403)
	if seen != len(flowRouteNeeds) {
		t.Errorf("flowRouteNeeds lists %d operations the catalog does not have", len(flowRouteNeeds)-seen)
	}
	// Nothing above changed the Flow.
	var f struct {
		Version int
		Access  string
	}
	json.Unmarshal(call(admin, "GET", "/api/flows/"+flow, nil, 200), &f)
	if f.Version != 1 || f.Access != "write" {
		t.Fatalf("flow after the route table: %+v", f)
	}

	// A Builder Flow's workspace item detail carries its graph, not an
	// OpenFlow document the Inspector would draw as one.
	var item struct {
		Flow  json.RawMessage
		Graph struct{ Nodes []struct{ ID, Type string } }
	}
	json.Unmarshal(call(people["vic"], "GET", "/api/workspaces/"+wsA+"/items/flow/"+flow, nil, 200), &item)
	if len(item.Flow) != 0 || len(item.Graph.Nodes) != 2 || item.Graph.Nodes[1].Type != "core.noop" {
		t.Errorf("Builder Flow item detail: flow %s, graph %+v", item.Flow, item.Graph)
	}

	// --- The list and access follow the caller ---
	for who, want := range map[string]string{"wanda": "write", "dana": "write", "oscar": "run", "vic": "read"} {
		var list []struct{ ID, Access string }
		json.Unmarshal(call(people[who], "GET", "/api/flows", nil, 200), &list)
		if len(list) != 1 || list[0].ID != flow || list[0].Access != want {
			t.Errorf("%s lists %+v, want the Flow with %s", who, list, want)
		}
	}
	var others []struct{ ID string }
	json.Unmarshal(call(people["eve"], "GET", "/api/flows", nil, 200), &others)
	if len(others) != 0 {
		t.Errorf("another workspace's developer lists %+v", others)
	}
	// A restricted folder hides the Flow from members it does not name;
	// the workspace's admins keep it.
	var folder struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/workspaces/"+wsA+"/folders", map[string]any{"name": "Restricted", "restricted": true}, 200), &folder)
	secret := id(call(people["dana"], "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "Secret", "kind": "graph", "graph": plain}, 200))
	call(admin, "PUT", "/api/workspaces/"+wsA+"/items/flow/"+secret+"/folder", map[string]any{"folderId": folder.ID}, 200)
	call(people["dana"], "GET", "/api/flows/"+secret, nil, 403)
	call(people["oscar"], "POST", "/api/flows/"+secret+"/run", map[string]any{"version": 1}, 403)
	call(people["wanda"], "GET", "/api/flows/"+secret, nil, 200)

	// --- Owner-scoped runs (with a worker) ---
	app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone, resumeDone := make(chan error, 1), make(chan struct{})
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	go func() { defer close(resumeDone); app.Flows.RunResumes(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
		<-resumeDone
	}()
	state := func(job string) string {
		var r struct{ State string }
		status, data := send(admin, "GET", "/api/flow-runs/"+job, nil)
		if status == 200 {
			json.Unmarshal(data, &r)
		}
		return r.State
	}
	wait := func(job string, states ...string) string {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			s := state(job)
			for _, want := range states {
				if s == want {
					return s
				}
			}
		}
		var j struct{ Output string }
		json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
		t.Fatalf("run %s did not reach %v; output:\n%s", job, states, j.Output)
		return ""
	}
	approve := func(job string) {
		t.Helper()
		var open []struct{ ID, Kind, RunID string }
		json.Unmarshal(call(admin, "GET", "/api/approvals", nil, 200), &open)
		for _, a := range open {
			if a.Kind == "flow" && a.RunID == job {
				call(admin, "POST", "/api/approvals/"+a.ID+"/approve", map[string]any{}, 200)
				return
			}
		}
		t.Fatalf("no approval for %s in %+v", job, open)
	}
	gated := graph([]any{simple("start", "trigger.manual", nil), simple("gate", "core.approval", map[string]any{"title": "Go"}), simple("after", "core.noop", nil)},
		edge("start", "gate"), edge("gate", "after"))
	gate := id(call(people["dana"], "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "Gated", "kind": "graph", "graph": gated}, 200))

	// An Operator's run resumes after an Approval, still as the Operator.
	job := id(call(people["oscar"], "POST", "/api/flows/"+gate+"/run", map[string]any{"version": 1}, 202))
	wait(job, "waiting")
	approve(job)
	if s := wait(job, "succeeded", "failed", "cancelled"); s != "succeeded" {
		t.Fatalf("operator's run after the approval: %s", s)
	}
	var actor, grant string
	db.QueryRow(ctx, `SELECT j.actor,j.delegation FROM flow_runs fr JOIN jobs j ON j.id=fr.current_job WHERE fr.job_id::text=$1`, job).Scan(&actor, &grant)
	if actor != "oscar" || grant != "flow:"+gate+":execute" {
		t.Fatalf("resumed as %s with %q", actor, grant)
	}
	var starts int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='flow.run.start' AND resource=$1`, gate).Scan(&starts)
	if starts != 1 {
		t.Errorf("flow.run.start entries for the resume: %d", starts)
	}

	// An owner who loses run access while the run waits stops it.
	job = id(call(people["oscar"], "POST", "/api/flows/"+gate+"/run", map[string]any{"version": 1}, 202))
	wait(job, "waiting")
	db.Exec(ctx, `UPDATE workspace_members SET role='viewer' WHERE user_id::text=$1`, ids["oscar"])
	approve(job)
	if s := wait(job, "cancelled", "succeeded", "failed"); s != "cancelled" {
		t.Fatalf("run of an owner without access: %s", s)
	}
	var blocked int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='flow.run.blocked' AND resource=$1 AND actor='oscar'`, gate).Scan(&blocked)
	if blocked != 1 {
		t.Errorf("flow.run.blocked entries: %d", blocked)
	}
	db.Exec(ctx, `UPDATE workspace_members SET role='operator' WHERE user_id::text=$1`, ids["oscar"])

	// Run Flow needs run access to the sub-Flow.
	parent := graph([]any{simple("start", "trigger.manual", nil), simple("sub", "core.subflow", map[string]any{"flow": secret})}, edge("start", "sub"))
	parentID := id(call(people["wanda"], "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "Parent", "kind": "graph", "graph": parent}, 200))
	status, data := send(people["oscar"], "POST", "/api/flows/"+parentID+"/run", map[string]any{"version": 1})
	if status != 400 || !strings.Contains(string(data), "You may not run Flow Secret") {
		t.Fatalf("operator running a sub-Flow they may not run: %d %s", status, data)
	}
	call(people["wanda"], "POST", "/api/flows/"+parentID+"/run", map[string]any{"version": 1}, 202)

	// A Developer's Send Alert node runs as them, though sending Flow alerts
	// is otherwise for administrators; the key stays under their Flow.
	alerting := graph([]any{simple("start", "trigger.manual", nil), simple("tell", "wmi.alert", map[string]any{"mode": "notify", "key": "dev", "title": "From Dana"})}, edge("start", "tell"))
	alertFlow := id(call(people["dana"], "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "Alerting", "kind": "graph", "graph": alerting}, 200))
	job = id(call(people["dana"], "POST", "/api/flows/"+alertFlow+"/run", map[string]any{"version": 1}, 202))
	if s := wait(job, "succeeded", "failed", "cancelled"); s != "succeeded" {
		t.Fatalf("Developer's Send Alert run: %s %s", s, call(admin, "GET", "/api/flow-runs/"+job, nil, 200))
	}
	var sent int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='alert.send' AND actor='dana' AND resource=$1`, "flow:"+alertFlow+":dev").Scan(&sent)
	if sent != 1 {
		t.Errorf("alert.send by dana under the Flow's key: %d", sent)
	}
	call(people["dana"], "POST", "/api/alerts/send", map[string]any{"mode": "notify", "key": "dev", "title": "Outside a run"}, 403)

	// This WeManageIt's MCP server lets a run's owner in; each tool call is
	// still checked as them. Outside a run a workspace member gets in too,
	// with the member tools only (TestFlowScheduleNodes covers which).
	mcpAs := func(ctx context.Context) int {
		req := httptest.NewRequest("POST", "/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		app.Flows.WMI.API.ServeHTTP(rec, req)
		return rec.Code
	}
	dana := platform.WithUser(ctx, platform.User{ID: ids["dana"], Username: "dana", Role: "viewer"})
	if code := mcpAs(platform.WithFlowRun(dana, alertFlow)); code != 200 {
		t.Errorf("MCP from dana's run: %d", code)
	}
	if code := mcpAs(dana); code != 200 {
		t.Errorf("MCP as dana outside a run: %d", code)
	}
	nina := platform.WithUser(ctx, platform.User{ID: ids["nina"], Username: "nina", Role: "viewer"})
	if code := mcpAs(nina); code != 403 {
		t.Errorf("MCP as nina, in no workspace: %d", code)
	}

	// A Developer's Webhook runs as them, raised only for the Flow.
	hooked := graph([]any{simple("hook", "trigger.webhook", map[string]any{"method": "POST", "path": "/mr9-hook", "auth": "none"}), simple("done", "core.noop", nil)}, edge("hook", "done"))
	hook := id(call(people["dana"], "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "Hooked", "kind": "graph", "graph": hooked}, 200))
	res, err := http.Post(srv.URL+"/r/mr9-hook", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var started struct{ JobID string }
	json.NewDecoder(res.Body).Decode(&started)
	res.Body.Close()
	if res.StatusCode != 202 || started.JobID == "" {
		t.Fatalf("webhook of a Developer's Flow: %d %+v", res.StatusCode, started)
	}
	db.QueryRow(ctx, `SELECT actor,delegation FROM jobs WHERE id::text=$1`, started.JobID).Scan(&actor, &grant)
	if actor != "dana" || grant != "flow:"+hook+":execute" {
		t.Fatalf("webhook run as %s with %q", actor, grant)
	}
	wait(started.JobID, "succeeded")
	// Once the saver can no longer run it, the Webhook refuses without
	// saying why to its anonymous caller, and the audit log records it.
	db.Exec(ctx, `UPDATE workspace_members SET role='viewer' WHERE user_id::text=$1`, ids["dana"])
	res, err = http.Post(srv.URL+"/r/mr9-hook", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='flow.run.blocked' AND resource=$1 AND actor='dana'`, hook).Scan(&blocked)
	if res.StatusCode != 503 || blocked != 1 {
		t.Fatalf("webhook after the saver lost access: %d, %d blocked entries", res.StatusCode, blocked)
	}
}
