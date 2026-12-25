package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// runToken records a running execution of resource for actor and returns a
// run token (wmia_) for it, capped by caps, as actions issues them.
func (f *sec16) runToken(actor, resource string, caps []string) string {
	f.t.Helper()
	job := platform.ID()
	// One active run per resource: finish the previous one.
	if _, err := f.db.Exec(f.ctx, `UPDATE jobs SET state='succeeded' WHERE resource=$1 AND state IN ('pending','running')`, resource); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload) SELECT $1,'action.run',$2,'x',username,id,'running','' FROM users WHERE id::text=$3`, job, resource, actor); err != nil {
		f.t.Fatal(err)
	}
	token := "wmia_" + strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	sum := sha256.Sum256([]byte(token))
	if caps == nil {
		caps = []string{}
	}
	if _, err := f.db.Exec(f.ctx, `INSERT INTO action_tokens(job_id,digest,user_id,expires_at,caps) VALUES($1,$2,$3,now()+interval '1 hour',$4)`, job, hex.EncodeToString(sum[:]), actor, caps); err != nil {
		f.t.Fatal(err)
	}
	return token
}

func (f *sec16) rootID() string {
	var id string
	f.db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='root'`).Scan(&id)
	return id
}

// TestRunTokens covers H-3, M-1 and M-2: a run token acts with the lesser
// access of the person running the code and the people who last saved it,
// lowers the data-tables requirement only in its own workspace, and
// resolves only its own workspace's resources.
func TestRunTokens(t *testing.T) {
	f := newSec16(t)
	for _, name := range []string{"dana", "oscar"} {
		f.person(name)
	}
	f.join(f.wsA, "dana", "developer")
	f.join(f.wsA, "oscar", "operator")
	f.join(f.wsB, "oscar", "developer")
	root := f.rootID()
	inA := f.id(f.call("dana", "POST", "/api/actions", map[string]any{"workspaceId": f.wsA, "name": "a-code", "script": "export function main() { return 1; }\n"}, 200))
	inB := f.id(f.call("oscar", "POST", "/api/actions", map[string]any{"workspaceId": f.wsB, "name": "b-code", "script": "export function main() { return 1; }\n"}, 200))

	// H-3: root running dana's code: the token is capped at dana.
	f.call(f.runToken(root, "action:"+inA, nil), "GET", "/api/audit", nil, 200)
	status, data := f.send(f.runToken(root, "action:"+inA, []string{f.ids["dana"]}), "GET", "/api/audit", nil)
	if status != 403 {
		t.Fatalf("root's run of dana's code read the audit trail: %d %s", status, data)
	}
	// A cap on someone who no longer exists allows nothing.
	f.call(f.runToken(root, "action:"+inA, []string{"00000000-0000-0000-0000-000000000000"}), "GET", "/api/audit", nil, 403)

	// M-1: oscar is only an operator in A. His run of B's code does not
	// lower A's data-tables requirement to operator; a run of A's code does
	// (the database is not configured, hence 409 rather than 403).
	q := map[string]any{"sql": "SELECT 1"}
	status, data = f.send(f.runToken(f.ids["oscar"], "action:"+inB, nil), "POST", "/api/workspaces/"+f.wsA+"/datatables/query", q)
	if status != 403 {
		t.Fatalf("a run in B queried A's data tables as an operator: %d %s", status, data)
	}
	status, data = f.send(f.runToken(f.ids["oscar"], "action:"+inA, nil), "POST", "/api/workspaces/"+f.wsA+"/datatables/query", q)
	if status == 403 {
		t.Fatalf("a run in A refused A's data tables: %d %s", status, data)
	}

	// M-2: a run in A cannot name workspace B's resources.
	status, data = f.send(f.runToken(root, "action:"+inA, nil), "GET", "/api/connection-resources/value?name=acme&workspaceId="+f.wsB, nil)
	if status != 403 {
		t.Fatalf("a run in A resolved a resource of B: %d %s", status, data)
	}
	status, _ = f.send(f.runToken(root, "action:"+inA, nil), "GET", "/api/connection-resources/value?name=acme&workspaceId="+f.wsA, nil)
	if status == 403 {
		t.Fatal("a run in A refused its own workspace")
	}
}

// TestUnreviewedStarts covers H-4 and H-5: an Error Flow, a Run Flow node
// that does not wait and a Git webhook start the target's current
// definition as an administrator, so a target a developer last saved is
// refused, recorded as blocked and alerted.
func TestUnreviewedStarts(t *testing.T) {
	f := newSec16(t)
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() { stopWorker(); <-workerDone })
	f.person("dana")
	f.join(f.wsA, "dana", "developer")
	node := func(id, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": strings.ToUpper(id[:1]) + id[1:], "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	edge := func(from, to string) map[string]any {
		return map[string]any{"id": from + "-" + to, "source": from, "target": to}
	}
	// dana's Flow.
	handler := f.id(f.call("dana", "POST", "/api/flows", map[string]any{"workspaceId": f.wsA, "name": "Handler", "kind": "graph",
		"graph": map[string]any{"nodes": []any{node("start", "trigger.manual", nil), node("note", "core.noop", nil)}, "edges": []any{edge("start", "note")}}}, 200))
	// root's Flows: one that fails with dana's as its Error Flow, one that
	// starts dana's without waiting.
	failing := f.id(f.call("root", "POST", "/api/flows", map[string]any{"workspaceId": f.wsA, "name": "Failing", "kind": "graph",
		"graph": map[string]any{"settings": map[string]any{"errorFlow": handler},
			"nodes": []any{node("start", "trigger.manual", nil), node("boom", "core.stopAndError", map[string]any{"message": "boom"})}, "edges": []any{edge("start", "boom")}}}, 200))
	starter := f.id(f.call("root", "POST", "/api/flows", map[string]any{"workspaceId": f.wsA, "name": "Starter", "kind": "graph",
		"graph": map[string]any{"nodes": []any{node("start", "trigger.manual", nil), node("go", "core.subflow", map[string]any{"flow": handler, "source": "items", "wait": false})}, "edges": []any{edge("start", "go")}}}, 200))

	wait := func(job, want string) {
		t.Helper()
		var state string
		for deadline := time.Now().Add(4 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			f.db.QueryRow(f.ctx, `SELECT state FROM jobs WHERE id::text=$1`, job).Scan(&state)
			if state == want {
				return
			}
		}
		var kind, tag, msg string
		f.db.QueryRow(f.ctx, `SELECT kind,COALESCE(tag,''),right(output,400) FROM jobs WHERE id::text=$1`, job).Scan(&kind, &tag, &msg)
		h := f.app.Jobs.Health()
		t.Fatalf("run %s (%s, tag %q) is %s, want %s: %s (dispatcher %s: %s)", job, kind, tag, state, want, msg, h.State, h.Error)
	}
	blocked := func(by string) bool {
		var n int
		f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='flow.run.blocked' AND resource=$1 AND details::text LIKE '%'||$2||'%'`, handler, by).Scan(&n)
		return n > 0
	}

	// H-4: the Error Flow.
	run := f.id(f.call("root", "POST", "/api/flows/"+failing+"/run", map[string]any{"version": 1}, 202))
	wait(run, "failed")
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline) && !blocked("Error Flow"); time.Sleep(200 * time.Millisecond) {
	}
	var errorJob string
	f.db.QueryRow(f.ctx, `SELECT COALESCE(error_flow_job::text,'') FROM flow_runs WHERE job_id::text=$1`, run).Scan(&errorJob)
	if errorJob != "" || !blocked("Error Flow") {
		t.Fatalf("dana's Error Flow ran as root (job %q)", errorJob)
	}
	var alerts int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE key=$1`, "run_blocked:"+handler).Scan(&alerts)
	if alerts == 0 {
		t.Error("the owner was not alerted")
	}

	// H-4: Run Flow without waiting.
	run = f.id(f.call("root", "POST", "/api/flows/"+starter+"/run", map[string]any{"version": 1}, 202))
	wait(run, "failed")
	if !blocked("Run Flow") {
		t.Fatal("dana's Flow was started as root by Run Flow")
	}

	// H-5: a Git webhook's flow.run.
	var rootUser platform.User
	f.db.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='root'`).Scan(&rootUser.ID, &rootUser.Username, &rootUser.Role)
	var unreviewed actions.UnreviewedError
	if _, _, err := f.app.Flows.PrepareWebhook(f.ctx, handler, rootUser); !errors.As(err, &unreviewed) || unreviewed.Editor != "dana" {
		t.Fatalf("Git webhook started dana's Flow as root: %v", err)
	}
	// Reviewed by root, it starts.
	var h struct {
		Version int
		Graph   any
	}
	json.Unmarshal(f.call("root", "GET", "/api/flows/"+handler, nil, 200), &h)
	f.call("root", "PUT", "/api/flows/"+handler, map[string]any{"name": "Handler", "kind": "graph", "graph": h.Graph, "version": h.Version}, 200)
	if _, _, err := f.app.Flows.PrepareWebhook(f.ctx, handler, rootUser); err != nil {
		t.Fatalf("reviewed Flow: %v", err)
	}
}

// TestToolApprovalsAndRestarts covers M-5 and L-7: AI Agent tool approvals
// need an approver who may run the Flow and is not the run's starter (an
// administrator for an administrator's run), and execute on a Flow
// restarts only your own runs.
func TestToolApprovalsAndRestarts(t *testing.T) {
	f := newSec16(t)
	for _, name := range []string{"dana", "oscar", "vic", "pete"} {
		f.person(name)
	}
	f.join(f.wsA, "dana", "developer")
	f.join(f.wsA, "oscar", "operator")
	f.join(f.wsA, "vic", "viewer")
	plain := map[string]any{"nodes": []any{
		map[string]any{"id": "start", "name": "Start", "type": "trigger.manual", "position": []float64{0, 0}},
		map[string]any{"id": "done", "name": "Done", "type": "core.noop", "position": []float64{0, 0}}},
		"edges": []any{map[string]any{"id": "e", "source": "start", "target": "done"}}}
	flow := f.id(f.call("dana", "POST", "/api/flows", map[string]any{"workspaceId": f.wsA, "name": "Agent", "kind": "graph", "graph": plain}, 200))

	// M-5: a tool approval of dana's run, as approveTool opens them.
	run := platform.ID()
	if _, err := f.db.Exec(f.ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload) VALUES($1,'flow.run',$2,'x','dana',$3,'running','')`, run, "flow:"+flow, f.ids["dana"]); err != nil {
		t.Fatal(err)
	}
	var dana platform.User
	f.db.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='dana'`).Scan(&dana.ID, &dana.Username, &dana.Role)
	opened, err := f.app.Flows.Approvals.Open(f.ctx, approvals.Request{WorkspaceID: f.wsA, Kind: "flow", RunID: run, Key: "agent#tool:call-1", SourceID: flow, SourceName: "Agent",
		Title: "Approve Agent's call to save_item", Description: "x", RequireAuth: true, DisallowSelf: true, Timeout: time.Hour, StartedBy: dana})
	if err != nil {
		t.Fatal(err)
	}
	approval := opened.ID
	for _, who := range []string{"vic", "dana"} {
		want := 403
		if status, data := f.send(who, "POST", "/api/approvals/"+approval+"/approve", map[string]any{}); status != want {
			t.Errorf("%s approving dana's tool call: %d %s, want %d", who, status, data, want)
		}
	}
	f.call("oscar", "POST", "/api/approvals/"+approval+"/approve", map[string]any{}, 200)

	// L-7: a viewer with run on the Flow restarts only their own runs.
	f.join(f.wsA, "pete", "viewer")
	f.call("root", "POST", "/api/workspaces/"+f.wsA+"/permissions", map[string]any{"targetKind": "flow", "targetId": flow, "principal": "user:" + f.ids["pete"], "level": "run"}, 200)
	var done struct{ ID string }
	json.Unmarshal(f.call("dana", "POST", "/api/flows/"+flow+"/run", map[string]any{"version": 1}, 202), &done)
	if _, err := f.db.Exec(f.ctx, `UPDATE jobs SET state='failed',finished_at=now() WHERE id::text=$1`, done.ID); err != nil {
		t.Fatal(err)
	}
	f.db.Exec(f.ctx, `INSERT INTO flow_runs(job_id,flow_id,version,definition,kind) VALUES($1,$2,1,'','graph') ON CONFLICT DO NOTHING`, done.ID, flow)
	if status, data := f.send("pete", "POST", "/api/flow-runs/"+done.ID+"/restart", map[string]any{"from": "missing"}); status != 403 {
		t.Fatalf("pete restarted dana's run: %d %s", status, data)
	}
}

// sec16 is a running server with an administrator (root), people who are
// instance viewers, and two workspaces, for security workstream 16.
type sec16 struct {
	t      *testing.T
	ctx    context.Context
	db     *pgxpool.Pool
	app    *App
	vault  *platform.Vault
	srv    *httptest.Server
	people map[string]*http.Client
	ids    map[string]string
	wsA    string
	wsB    string
}

func newSec16(t *testing.T) *sec16 {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rootDB.Close)
	schema := "sec16_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{16}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	f := &sec16{t: t, ctx: ctx, db: db, app: app, vault: vault, srv: srv, people: map[string]*http.Client{}, ids: map[string]string{}}
	f.people["root"] = f.client()
	f.call("root", "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password-1", "setupToken": "setup"}, 200)
	f.wsA = f.id(f.call("root", "POST", "/api/workspaces", map[string]any{"name": "Alpha"}, 200))
	f.wsB = f.id(f.call("root", "POST", "/api/workspaces", map[string]any{"name": "Beta"}, 200))
	return f
}

func (f *sec16) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

// person adds an instance viewer and signs them in.
func (f *sec16) person(name string) {
	f.t.Helper()
	f.ids[name] = f.id(f.call("root", "POST", "/api/users", map[string]string{"username": name, "password": name + "-password-1", "role": "viewer"}, 201))
	f.people[name] = f.client()
	f.call(name, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password-1"}, 200)
}

func (f *sec16) join(ws, name, role string) {
	f.t.Helper()
	f.call("root", "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
	var invites []struct{ ID string }
	json.Unmarshal(f.call(name, "GET", "/api/invitations", nil, 200), &invites)
	f.call(name, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
}

func (f *sec16) send(who, method, path string, body any) (int, []byte) {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	c := f.people[who]
	if c == nil {
		// A bearer token rather than a person.
		c = http.DefaultClient
		req.Header.Set("Authorization", "Bearer "+who)
	}
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

func (f *sec16) call(who, method, path string, body any, want int) []byte {
	f.t.Helper()
	status, data := f.send(who, method, path, body)
	if status != want {
		f.t.Fatalf("%s %s as %s: %d %s, want %d", method, path, who, status, data, want)
	}
	return data
}

func (f *sec16) id(b []byte) string {
	var v struct{ ID string }
	json.Unmarshal(b, &v)
	return v.ID
}

// TestProcedureTargets covers H-1: saving and running a Procedure needs
// the saver's, runner's and author's own access to every step's target,
// not just a workspace role.
func TestProcedureTargets(t *testing.T) {
	f := newSec16(t)
	for _, name := range []string{"dana", "oscar"} {
		f.person(name)
	}
	f.join(f.wsA, "dana", "developer")
	f.join(f.wsA, "oscar", "operator")
	env := f.id(f.call("root", "POST", "/api/environments", map[string]any{"name": "prod", "endpoint": "unix:///var/run/docker.sock", "tags": []string{"prod"}}, 200))
	stack := platform.ID()
	if _, err := f.db.Exec(f.ctx, `INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'shop',$3)`, stack, env, f.vault.Seal("services: {}\n")); err != nil {
		t.Fatal(err)
	}
	down := func(targets []string, tags []string) map[string]any {
		step := map[string]any{"action": "compose.down"}
		if targets != nil {
			step["targets"] = targets
		}
		if tags != nil {
			step["tags"] = tags
		}
		return map[string]any{"workspaceId": f.wsA, "name": "Take it down", "description": "", "stages": []any{map[string]any{"name": "s", "steps": []any{step}}}}
	}
	// A developer who may not stop the stack directly may not save a
	// Procedure that does, by ID or by tag.
	f.call("dana", "POST", "/api/stacks/"+stack+"/down", map[string]any{}, 403)
	// Restart asks for the same as Stop and Deploy.
	for _, action := range []string{"stop", "deploy", "restart"} {
		for _, who := range []string{"dana", "oscar"} {
			f.call(who, "POST", "/api/stacks/"+stack+"/"+action, map[string]any{}, 403)
		}
	}
	f.call("dana", "POST", "/api/procedures", down([]string{stack}, nil), 403)
	f.call("dana", "POST", "/api/procedures", map[string]any{"workspaceId": f.wsA, "name": "Pull", "description": "", "stages": []any{map[string]any{"name": "s", "steps": []any{map[string]any{"action": "image.pull", "image": "alpine:3", "tags": []string{"prod"}}}}}}, 403)

	// With execute on the stack she may.
	f.call("root", "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + f.ids["dana"], "kind": "stack", "target": stack, "level": "execute"}, 200)
	proc := f.id(f.call("dana", "POST", "/api/procedures", down([]string{stack}, nil), 200))

	// An operator of the workspace may run Procedures there, but not one
	// whose steps they could not run themselves.
	status, data := f.send("oscar", "POST", "/api/procedures/"+proc+"/run", map[string]any{"version": 1})
	if status != 403 {
		t.Fatalf("operator without the stack ran the Procedure: %d %s", status, data)
	}
	// Run by the administrator, the author (dana) must still hold it when
	// the run starts: revoked, the run is refused.
	f.call("root", "POST", "/api/procedures/"+proc+"/run", map[string]any{"version": 1}, 202)
	if _, err := f.db.Exec(f.ctx, `DELETE FROM iam_permissions WHERE principal=$1`, "user:"+f.ids["dana"]); err != nil {
		t.Fatal(err)
	}
	status, data = f.send("root", "POST", "/api/procedures/"+proc+"/run", map[string]any{"version": 1})
	if status != 403 {
		t.Fatalf("run of a Procedure whose author lost the target: %d %s", status, data)
	}
}
