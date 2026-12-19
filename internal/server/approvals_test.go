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

// TestApprovals pauses durable workflows and Flows for approvals through
// the server with real Deno: a form, a workspace group and no
// self-approval; links built before waiting; resume and cancel links;
// expiry; a Flow that waits inside a parallel branch, resumes on a new
// execution without running finished steps again and passes the response
// on; and cancelling a waiting Flow. Nothing holds an execution while
// waiting.
func TestApprovals(t *testing.T) {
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
	schema := "approvals_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	workerDone, driverDone, resumeDone := make(chan error, 1), make(chan struct{}), make(chan struct{})
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	go func() { defer close(driverDone); app.Actions.RunWorkflows(workerCtx) }()
	go func() { defer close(resumeDone); app.Flows.RunResumes(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
		<-driverDone
		<-resumeDone
	}()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	admin, approver, anonymous := client(), client(), &http.Client{}
	request := func(c *http.Client, method, p string, body any) (*http.Response, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		if !strings.HasPrefix(p, "http") {
			p = srv.URL + p
		}
		req, _ := http.NewRequestWithContext(ctx, method, p, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res, data
	}
	call := func(c *http.Client, method, p string, body any, want int) []byte {
		t.Helper()
		res, data := request(c, method, p, body)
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
	active := func() int {
		var n int
		db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE state IN ('pending','running')`).Scan(&n)
		return n
	}
	type approval struct {
		ID, Title, State, Why, Responder, Kind, RunID, Key string
		CanRespond                                         bool
		Response                                           map[string]any
		URLs                                               struct{ Page, Resume, Cancel string }
	}
	waiting := func(c *http.Client) []approval {
		var out []approval
		json.Unmarshal(call(c, "GET", "/api/approvals", nil, 200), &out)
		return out
	}
	eventually := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	type wrun struct {
		State, Error string
		Result       json.RawMessage
		Tasks        []struct {
			Kind, Name, State, ApprovalID string
		}
	}
	workflow := func(runID string) wrun {
		var r wrun
		json.Unmarshal(call(admin, "GET", "/api/workflow-runs/"+runID, nil, 200), &r)
		return r
	}
	start := func(name, script string) string {
		t.Helper()
		action := id(call(admin, "POST", "/api/actions", map[string]any{"name": name, "script": script}, 200))
		var a struct{ Version int }
		json.Unmarshal(call(admin, "GET", "/api/actions/"+action, nil, 200), &a)
		res, data := request(admin, "POST", "/api/actions/"+action+"/run", map[string]any{"version": a.Version, "arguments": map[string]any{}})
		if res.StatusCode != 202 || res.Header.Get("X-WMI-Workflow-Run") == "" {
			t.Fatalf("start %s: %d %s", name, res.StatusCode, data)
		}
		return res.Header.Get("X-WMI-Workflow-Run")
	}

	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "ap-admin", "password": "ap-admin-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "ap-approver", "password": "ap-approver-password", "role": "operator"}, 201)
	call(approver, "POST", "/api/auth/login", map[string]string{"username": "ap-approver", "password": "ap-approver-password"}, 200)
	call(admin, "POST", "/api/workspaces/"+workspaces.DefaultID+"/invitations", map[string]string{"username": "ap-approver", "role": "viewer"}, 200)
	var invites []struct{ ID string }
	json.Unmarshal(call(approver, "GET", "/api/invitations", nil, 200), &invites)
	call(approver, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	var me struct{ ID string }
	json.Unmarshal(call(approver, "GET", "/api/me", nil, 200), &me)
	groups := "/api/workspaces/" + workspaces.DefaultID + "/groups"
	call(admin, "POST", groups, map[string]any{"name": "release", "members": []string{platform.ID()}}, 400)
	group := id(call(admin, "POST", groups, map[string]any{"name": "Release", "description": "Ships", "members": []string{me.ID}}, 200))
	call(admin, "POST", groups, map[string]any{"name": "release"}, 409)
	call(approver, "POST", groups, map[string]any{"name": "other"}, 403)
	var gs []struct {
		Name    string
		Members []struct{ Username string }
	}
	json.Unmarshal(call(approver, "GET", groups, nil, 200), &gs)
	if len(gs) != 1 || gs[0].Name != "Release" || gs[0].Members[0].Username != "ap-approver" {
		t.Fatalf("groups %+v", gs)
	}

	// A workflow waits for a form response from the release group, never
	// from the person who started it.
	ship := start("ship", `import { approval, approvalUrls, step } from "./workflow.ts";

export async function main() {
  const links = await step("links", () => approvalUrls("ship"));
  const ok = await approval<{ reason: string }>("ship", {
    title: "Ship it?",
    description: "Release **1.2**",
    form: { type: "object", properties: { reason: { type: "string" } }, required: ["reason"] },
    disallowSelfApproval: true,
    groups: ["release"],
  });
  return { reason: ok.payload.reason, approver: ok.approver, page: links.page };
}
`)
	eventually("the ship approval", func() bool {
		r := workflow(ship)
		return r.State == "waiting" && len(r.Tasks) == 2 && r.Tasks[1].State == "waiting" && r.Tasks[1].ApprovalID != ""
	})
	if n := active(); n != 0 {
		t.Fatalf("%d executions active while waiting for an approval", n)
	}
	list := waiting(admin)
	if len(list) != 1 || list[0].Title != "Ship it?" || list[0].CanRespond || !strings.Contains(list[0].Why, "someone else") {
		t.Fatalf("admin view of the approval %+v", list)
	}
	ap := list[0]
	call(admin, "POST", "/api/approvals/"+ap.ID+"/approve", map[string]any{"payload": map[string]any{"reason": "mine"}}, 403)
	var detail approval
	json.Unmarshal(call(approver, "GET", "/api/approvals/"+ap.ID, nil, 200), &detail)
	// An approval that needs a signed-in member does not hand out its token
	// links; the run that waits has them (approvalUrls).
	if !detail.CanRespond || detail.URLs.Resume != "" {
		t.Fatalf("approver view %+v", detail)
	}
	links, err := app.Flows.Approvals.URLs(ctx, detail.Kind, detail.RunID, detail.Key)
	if err != nil {
		t.Fatal(err)
	}
	detail.URLs.Resume, detail.URLs.Page = links.Resume, links.Page
	// Links need a signed-in member here.
	call(anonymous, "POST", detail.URLs.Resume, map[string]any{"reason": "link"}, 403)
	call(anonymous, "GET", strings.Replace(detail.URLs.Resume, "/resume?", "?", 1)+"x", nil, 404)
	var public struct {
		Title  string
		SignIn bool
	}
	json.Unmarshal(call(anonymous, "GET", strings.Replace(detail.URLs.Resume, "/resume?", "?", 1), nil, 200), &public)
	if public.Title != "Ship it?" || !public.SignIn {
		t.Fatalf("public view %+v", public)
	}
	call(approver, "POST", "/api/approvals/"+ap.ID+"/approve", map[string]any{"payload": map[string]any{}}, 400)
	call(approver, "POST", "/api/approvals/"+ap.ID+"/approve", map[string]any{"payload": map[string]any{"reason": "tests pass"}}, 200)
	call(approver, "POST", "/api/approvals/"+ap.ID+"/reject", map[string]any{"message": "late"}, 409)
	eventually("the ship workflow", func() bool { return workflow(ship).State == "succeeded" })
	var shipped struct{ Reason, Approver, Page string }
	json.Unmarshal(workflow(ship).Result, &shipped)
	if shipped.Reason != "tests pass" || shipped.Approver != "ap-approver" || !strings.HasPrefix(shipped.Page, srv.URL+"/approve/workflow/"+ship+"/ship?token=") {
		t.Fatalf("ship result %+v", shipped)
	}
	// The link built inside the workflow matches the server's.
	page, _ := url.Parse(shipped.Page)
	if !strings.HasSuffix(detail.URLs.Page, "?"+page.RawQuery) {
		t.Fatalf("links differ: %s and %s", shipped.Page, detail.URLs.Page)
	}

	// Resume and cancel links answer approvals open to anyone; a
	// rejection is an error the workflow can catch.
	gates := start("gates", `import { approval } from "./workflow.ts";

export async function main() {
  const first = await approval("first");
  try {
    await approval("second");
    return "unexpected";
  } catch (e) {
    return { ticket: first.payload.ticket, by: first.approver, second: (e as Error).message };
  }
}
`)
	link := func(name string) approval {
		var found approval
		eventually("approval "+name, func() bool {
			for _, a := range waiting(admin) {
				if a.Kind == "workflow" && a.RunID == gates && a.Key == name {
					json.Unmarshal(call(admin, "GET", "/api/approvals/"+a.ID, nil, 200), &found)
					return true
				}
			}
			return false
		})
		return found
	}
	first := link("first")
	call(anonymous, "POST", first.URLs.Resume+"0", map[string]any{"ticket": 1}, 404)
	call(anonymous, "POST", first.URLs.Resume, map[string]any{"ticket": 42}, 200)
	call(anonymous, "POST", first.URLs.Resume, map[string]any{"ticket": 43}, 409)
	second := link("second")
	call(anonymous, "POST", second.URLs.Cancel, map[string]any{"message": "not today"}, 200)
	eventually("the gates workflow", func() bool { return workflow(gates).State == "succeeded" })
	var gated struct {
		Ticket     float64
		By, Second string
	}
	json.Unmarshal(workflow(gates).Result, &gated)
	if gated.Ticket != 42 || gated.By != "resume link" || !strings.Contains(gated.Second, "Rejected by resume link: not today") {
		t.Fatalf("gates result %+v", gated)
	}

	// An approval no one answers expires and fails the run.
	late := start("late", `import { approval } from "./workflow.ts";

export async function main() {
  await approval("late", { timeoutSeconds: 1 });
}
`)
	eventually("the late workflow", func() bool { return workflow(late).State == "failed" })
	if r := workflow(late); !strings.Contains(r.Error, "expired") {
		t.Fatalf("late workflow %+v", r)
	}

	// A Flow waits inside a parallel branch, resumes on a new execution,
	// and passes the response on; finished steps do not run again.
	flow := id(call(admin, "POST", "/api/flows", map[string]any{"name": "release", "definition": map[string]any{
		"value": map[string]any{"modules": []any{
			map[string]any{"id": "a", "value": map[string]any{"type": "rawscript", "language": "deno", "content": "export function main() { return 5; }"}},
			map[string]any{"id": "both", "value": map[string]any{"type": "branchall", "parallel": true, "branches": []any{
				map[string]any{"modules": []any{map[string]any{"id": "gate", "summary": "Release gate", "value": map[string]any{"type": "identity"},
					"suspend": map[string]any{"timeout": 3600, "description": "Approve the release", "user_auth_required": true,
						"user_groups_required": map[string]any{"type": "static", "value": []string{"release"}},
						"resume_form":          map[string]any{"schema": map[string]any{"properties": map[string]any{"amount": map[string]any{"type": "number"}}, "required": []string{"amount"}}}}}}},
				map[string]any{"modules": []any{map[string]any{"id": "side", "value": map[string]any{"type": "rawscript", "language": "deno", "content": "export function main() { return 'side'; }"}}}},
			}}},
			map[string]any{"id": "total", "value": map[string]any{"type": "rawscript", "language": "deno",
				"content": "export function main(a: number, amount: number, side: string) { return { sum: a + amount, side }; }",
				"input_transforms": map[string]any{
					"a":      map[string]any{"type": "javascript", "expr": "results.a"},
					"amount": map[string]any{"type": "javascript", "expr": "resume.amount"},
					"side":   map[string]any{"type": "javascript", "expr": "results.both[1]"},
				}}},
		}},
	}}, 200))
	type frun struct {
		JobID, State, CurrentJob string
		Result                   json.RawMessage
		Steps                    []struct {
			Path, State string
			JobIDs      []string
			Result      json.RawMessage
		}
	}
	flowRun := func(job string) frun {
		var r frun
		_, data := request(admin, "GET", "/api/flow-runs/"+job, nil)
		json.Unmarshal(data, &r)
		return r
	}
	var started struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/flows/"+flow+"/run", map[string]any{"version": 1, "input": map[string]any{}}, 202), &started)
	eventually("the flow to wait", func() bool { return flowRun(started.ID).State == "waiting" })
	if n := active(); n != 0 {
		t.Fatalf("%d executions active while a Flow waits", n)
	}
	var gate approval
	for _, a := range waiting(approver) {
		if a.Kind == "flow" && a.RunID == started.ID {
			gate = a
		}
	}
	if gate.Key != "both[0]/gate" || gate.Title != "Release gate" || !gate.CanRespond {
		t.Fatalf("flow approval %+v", gate)
	}
	call(approver, "POST", "/api/approvals/"+gate.ID+"/approve", map[string]any{"payload": map[string]any{"amount": "x"}}, 400)
	call(approver, "POST", "/api/approvals/"+gate.ID+"/approve", map[string]any{"payload": map[string]any{"amount": 7}}, 200)
	eventually("the flow to finish", func() bool { return flowRun(started.ID).State == "succeeded" })
	done := flowRun(started.ID)
	var total struct {
		Sum  float64
		Side string
	}
	json.Unmarshal(done.Result, &total)
	if total.Sum != 12 || total.Side != "side" || done.CurrentJob == started.ID {
		t.Fatalf("flow result %s, current %s", done.Result, done.CurrentJob)
	}
	for _, s := range done.Steps {
		if (s.Path == "a" || s.Path == "both[1]/side") && len(s.JobIDs) != 1 {
			t.Fatalf("step %s ran %d times", s.Path, len(s.JobIDs))
		}
		if s.Path == "both[0]/gate" && (s.State != "succeeded" || !strings.Contains(string(s.Result), `"approver":"ap-approver"`)) {
			t.Fatalf("gate step %+v %s", s, s.Result)
		}
	}

	// Cancelling a waiting Flow closes its approval.
	json.Unmarshal(call(admin, "POST", "/api/flows/"+flow+"/run", map[string]any{"version": 1, "input": map[string]any{}}, 202), &started)
	eventually("the second run to wait", func() bool { return flowRun(started.ID).State == "waiting" })
	call(admin, "POST", "/api/flow-runs/"+started.ID+"/cancel", nil, 200)
	call(admin, "POST", "/api/flow-runs/"+started.ID+"/cancel", nil, 409)
	if r := flowRun(started.ID); r.State != "cancelled" {
		t.Fatalf("cancelled flow %+v", r)
	}
	var all []approval
	json.Unmarshal(call(admin, "GET", "/api/approvals?state=all", nil, 200), &all)
	for _, a := range all {
		if a.RunID == started.ID && a.State != "cancelled" {
			t.Fatalf("approval of a cancelled run %+v", a)
		}
	}
	call(admin, "DELETE", groups+"/"+group, map[string]any{"version": 1}, 200)
}
