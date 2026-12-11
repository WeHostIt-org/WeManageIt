package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// api11Manifest guards two actions: power (a right, a switch, the Change
// Calendar, audited inputs and a cap on bulk lists) and destroy (all of
// that plus typed confirmation and an approval).
const api11Manifest = `{"id":"dev.example.eleven","name":"Eleven","version":"1.0.0","publisher":"Example","summary":"API 11 fixture","category":"cloud","license":"MIT","api":11,
 "connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true},
   {"id":"allowPower","label":"Allow Power Actions","type":"boolean"},{"id":"allowDelete","label":"Allow Deleting Servers","type":"boolean"}]},
 "egress":["{url}"],
 "rights":[{"id":"power","label":"Power","description":"Start and stop servers."},{"id":"delete","label":"Delete servers"}],
 "handlers":{
  "power":{"file":"main.ts","export":"power","mode":"write","label":"Power","workspaceRole":"operator","right":"power","enabledBy":"allowPower","change":true,"audit":["server","signal","servers"],"bulk":{"arg":"servers","max":3}},
  "destroy":{"file":"main.ts","export":"destroy","mode":"write","label":"Delete Server","right":"delete","enabledBy":"allowDelete","change":true,"audit":["server"],"approval":{"approvers":"admins"}},
  "list":{"file":"main.ts","export":"list","mode":"read"}},
 "page":{"title":"Eleven","tabs":[{"id":"servers","label":"Servers","sections":[
   {"type":"table","source":"list","key":"id","columns":[{"key":"id","label":"ID"}],
    "actions":[{"label":"Delete","handler":"destroy","bind":{"server":"id"},"danger":true,"confirmText":"{server}"}]}]}]}}`

const api11Handlers = `
export const list = () => [{ id: "s1" }];
async function bump(ctx, key) { const v = await ctx.store.get(key); const n = Number(v?.value ?? v ?? 0) + 1; await ctx.store.put(key, n); return n; }
export async function power(args, ctx) { return { message: "power " + (args.signal ?? "") + " " + (await bump(ctx, "power")) }; }
export async function destroy(args, ctx) { return { message: "deleted " + args.server + " " + (await bump(ctx, "destroy")) }; }`

// TestAPI11Guards tries to get past each guard Core puts on a plugin's
// actions: the per-connection switch, the right, the bulk cap, a Change
// Calendar freeze, typed confirmation, a replayed approval and a right
// taken away while an approval waited.
func TestAPI11Guards(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	for _, s := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`,
		`CREATE TABLE IF NOT EXISTS workspace_groups(workspace_id uuid,name text,members uuid[])`,
		`CREATE TABLE IF NOT EXISTS workspace_members(workspace_id uuid,user_id uuid,role text)`,
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	other := platform.User{ID: platform.ID(), Username: "second", Role: "admin"}
	operator := platform.User{ID: platform.ID(), Username: "op", Role: "operator"}
	for _, u := range []platform.User{admin, other, operator} {
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, u.ID, u.Username, u.Role); err != nil {
			t.Fatal(err)
		}
	}
	ws := platform.ID()
	m.Host.WorkspaceRole = func(ctx context.Context, id string) string {
		u := platform.ContextUser(ctx)
		if u.Role == "admin" {
			return "owner"
		}
		if id == ws && u.ID == operator.ID {
			return "operator"
		}
		return ""
	}
	m.Host.WorkspaceExists = func(_ context.Context, id string) bool { return id == ws }
	var mu sync.Mutex
	held := map[string]bool{}
	m.Host.HoldsRight = func(_ context.Context, userID, right string) bool {
		mu.Lock()
		defer mu.Unlock()
		return held[userID+" "+right]
	}
	frozen := false
	var asked []string
	m.Host.ChangeGate = func(_ context.Context, u platform.User, kind, label string, _ []string) error {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, u.Username+" "+kind+" "+label)
		if frozen {
			return errors.New("a freeze is on until Monday")
		}
		return nil
	}
	ap, err := approvals.New(ctx, db, m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	m.RegisterApprovals(ap)

	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(api11Manifest)}, "main.ts": {Data: []byte(api11Handlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	req := func(u platform.User, body any, values map[string]string) (*httptest.ResponseRecorder, *http.Request) {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(context.Background(), u))
		for k, v := range values {
			r.SetPathValue(k, v)
		}
		return httptest.NewRecorder(), r
	}
	if w, r := req(admin, WorkspaceEnableInput{}, map[string]string{"id": p.ID, "ws": ws}); w != nil {
		m.enable(w, r)
		if w.Code != 200 {
			t.Fatalf("enable: %d %s", w.Code, w.Body)
		}
	}
	conn := func(name, workspace string, values map[string]string) string {
		t.Helper()
		w, r := req(admin, NamedConnectionInput{Name: name, Values: values, Workspace: workspace}, map[string]string{"id": p.ID})
		m.saveNamedConnection(w, r)
		var saved struct{ ID string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
			t.Fatalf("connection %s: %d %s", name, w.Code, w.Body)
		}
		return saved.ID
	}
	off := conn("Off", "", map[string]string{"url": "https://off.example.invalid"})
	on := conn("On", "", map[string]string{"url": "https://on.example.invalid", "allowPower": "true", "allowDelete": "true"})
	team := conn("Team", ws, map[string]string{"url": "https://team.example.invalid", "allowPower": "true"})
	call := func(u platform.User, handler string, in CallInput) *httptest.ResponseRecorder {
		t.Helper()
		w, r := req(u, in, map[string]string{"id": p.ID, "handler": handler})
		m.call(w, r)
		return w
	}
	expect := func(w *httptest.ResponseRecorder, code int, text string) {
		t.Helper()
		if w.Code != code || !strings.Contains(w.Body.String(), text) {
			t.Fatalf("want %d %q, got %d %s", code, text, w.Code, w.Body)
		}
	}
	grant := func(u platform.User, right string, on bool) {
		mu.Lock()
		held[u.ID+" plugin:"+p.ID+":"+right] = on
		mu.Unlock()
	}
	power := CallInput{Args: map[string]any{"server": "s1", "signal": "restart"}}

	// 1. The switch: off on a connection until an administrator turns it
	// on, even for an administrator holding the right.
	grant(admin, "power", true)
	power.Connection = off
	expect(call(admin, "power", power), 403, "Allow Power Actions")

	// 2. The right: an administrator without it, and a workspace operator
	// without it, are refused; with it they may.
	grant(admin, "power", false)
	power.Connection = on
	expect(call(admin, "power", power), 403, "needs the Power right")
	grant(admin, "power", true)
	expect(call(admin, "power", power), 200, "power restart 1")
	power.Connection = team
	expect(call(operator, "power", power), 403, "needs the Power right")
	grant(operator, "power", true)
	expect(call(operator, "power", power), 200, "power restart")
	// The right does not reach a connection outside the operator's workspace.
	power.Connection = on
	expect(call(operator, "power", power), 403, "administrators")

	// 3. The bulk cap.
	expect(call(admin, "power", CallInput{Connection: on, Args: map[string]any{"servers": []any{"a", "b", "c", "d"}, "signal": "stop"}}), 400, "at most 3")
	expect(call(admin, "power", CallInput{Connection: on, Args: map[string]any{"servers": "a,b,c,d"}}), 400, "must be a list")

	// 4. A Change Calendar freeze refuses the change, and the calendar
	// heard who asked for what.
	frozen = true
	expect(call(admin, "power", power), 409, "freeze is on")
	frozen = false
	if last := asked[len(asked)-1]; !strings.Contains(last, "admin plugin."+p.ID+".power Eleven: Power (server=s1 signal=restart)") {
		t.Fatalf("change gate: %q", last)
	}

	// 5. The audit trail says who and what.
	var resource, actor string
	db.QueryRow(ctx, `SELECT resource,actor FROM audit WHERE action='plugin.call' ORDER BY id DESC LIMIT 1`).Scan(&resource, &actor)
	if resource != p.ID+"/power server=s1 signal=restart" || actor == "" {
		t.Fatalf("audit: %q by %q", resource, actor)
	}

	// 6. Destroy: wrong confirmation, then a waiting approval.
	grant(admin, "delete", true)
	destroy := CallInput{Connection: on, Args: map[string]any{"server": "s1"}, Confirmed: "s2"}
	expect(call(admin, "destroy", destroy), 400, `Type \"s1\" to confirm`)
	destroy.Confirmed = "s1"
	w := call(admin, "destroy", destroy)
	expect(w, 202, "Waiting for approval")
	var queued struct{ Approval struct{ ID, Request string } }
	json.Unmarshal(w.Body.Bytes(), &queued)
	a, err := ap.ByID(ctx, queued.Approval.ID)
	if err != nil {
		t.Fatal(err)
	}
	wait := func(id string) ApprovalRequest {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for {
			q, _, _, _ := m.loadRequest(ctx, id)
			if q.State == "done" || q.State == "failed" {
				return q
			}
			if time.Now().After(deadline) {
				t.Fatal("the approved call did not finish")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	a.State, a.Responder = "approved", other.Username
	m.approvalResolved(ctx, a)
	if q := wait(queued.Approval.Request); q.State != "done" || !strings.Contains(string(q.Result), "deleted s1 1") {
		t.Fatalf("approved destroy: %+v %s", q, q.Result)
	}
	// A replayed approval runs nothing again.
	m.approvalResolved(ctx, a)
	time.Sleep(500 * time.Millisecond)
	if got, _ := m.StoreGet(ctx, p.ID, "destroy"); got == nil || string(got.Value) != "1" {
		t.Fatalf("replayed approval ran again: %+v", got)
	}

	// 7. A right taken away, or a freeze begun, while the call waited
	// stops it when it is approved.
	for _, tc := range []struct {
		name  string
		setup func()
		want  string
	}{
		{"right", func() { grant(admin, "delete", false) }, "needs the Delete servers right"},
		{"freeze", func() { grant(admin, "delete", true); frozen = true }, "freeze is on"},
	} {
		frozen = false
		grant(admin, "delete", true)
		w := call(admin, "destroy", destroy)
		expect(w, 202, "Waiting")
		json.Unmarshal(w.Body.Bytes(), &queued)
		a, _ := ap.ByID(ctx, queued.Approval.ID)
		tc.setup()
		a.State, a.Responder = "approved", other.Username
		m.approvalResolved(ctx, a)
		if q := wait(queued.Approval.Request); q.State != "failed" || !strings.Contains(q.Error, tc.want) {
			t.Fatalf("%s while waiting: %+v", tc.name, q)
		}
	}
	frozen = false
	if got, _ := m.StoreGet(ctx, p.ID, "destroy"); got == nil || string(got.Value) != "1" {
		t.Fatalf("a refused approved call ran: %+v", got)
	}

	// 7b. A Core path that skips call() (a Builder node, a Flow step, a
	// provisioner) cannot run a guarded handler, even for an administrator
	// holding the right.
	asAdmin := &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}
	stop := map[string]any{"server": "s1", "signal": "stop"}
	if res, err := m.Run(withInvocation(platform.WithUser(ctx, admin), invocation{Connection: on, Caller: asAdmin}), p.ID, "power", stop); err != nil || !strings.Contains(res.Error, "runs only when a person calls it") {
		t.Fatalf("a guarded handler ran outside call(): %+v %v", res, err)
	}
	// 7c. A queued job is checked again when it starts: a right taken away
	// while it waited stops it.
	job, _ := json.Marshal(jobPayload{Plugin: p.ID, Handler: "power", Connection: on, Args: stop, Caller: asAdmin})
	grant(admin, "power", false)
	if err := m.runJob(ctx, job, io.Discard); err == nil || !strings.Contains(err.Error(), "needs the Power right") {
		t.Fatalf("a queued job without the right: %v", err)
	}
	grant(admin, "power", true)
	if err := m.runJob(ctx, job, io.Discard); err != nil {
		t.Fatalf("a queued job with the right: %v", err)
	}

	// 8. Rights are listed for role templates.
	rights := m.DeclaredRights(ctx)
	if len(rights) != 2 || rights[0].Name != "plugin:"+p.ID+":power" || rights[0].Label != "Eleven: Power" {
		t.Fatalf("declared rights: %+v", rights)
	}

	// 9. Without the Change Calendar wired, a guarded change is refused.
	m.Host.ChangeGate = nil
	expect(call(admin, "power", power), 503, "Change Calendar is unavailable")
}
