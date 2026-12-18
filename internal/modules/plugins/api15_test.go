package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// api15Manifest has a Field Mapping that steers suspend (no approval) and
// terminate (an approval), and a console whose ports each connection lists.
const api15Manifest = `{"id":"dev.example.fifteen","name":"Fifteen","version":"1.0.0","publisher":"Example","summary":"API 15 fixture","category":"cloud","license":"MIT","api":15,
 "connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true},
   {"id":"allowChanges","label":"Allow Changes","type":"boolean"},
   {"id":"consolePorts","label":"Console Ports","type":"text"},
   {"id":"mapping","label":"Field Mapping","type":"textarea","guards":["suspend","terminate"]}]},
 "egress":["{url}"],
 "rights":[{"id":"change","label":"Change services"},{"id":"console","label":"Watch consoles"}],
 "handlers":{
  "suspend":{"file":"main.ts","export":"suspend","mode":"write","label":"Suspend","right":"change","enabledBy":"allowChanges","change":true},
  "terminate":{"file":"main.ts","export":"terminate","mode":"write","label":"Terminate","right":"change","enabledBy":"allowChanges","change":true,"approval":{"approvers":"admins"}},
  "open":{"file":"main.ts","export":"open","mode":"read"},
  "list":{"file":"main.ts","export":"list","mode":"read"}},
 "consoles":[{"id":"server","label":"Console","open":"open","right":"console","enabledBy":"allowChanges","ports":[8080,8443],"portsField":"consolePorts"}],
 "page":{"title":"Fifteen","tabs":[{"id":"s","label":"Services","sections":[{"type":"table","source":"list","key":"id","columns":[{"key":"id","label":"ID"}]}]}]}}`

const api15Handlers = `
export const list = () => [{ id: "s1" }];
export const open = () => ({});
export const suspend = () => ({ message: "suspended" });
export const terminate = () => ({ message: "terminated" });`

// TestGuardedConnectionFields: a change to a field that steers guarded
// actions needs the connection's name typed and, because one of those
// actions needs an approval, another administrator's approval; Core then
// saves exactly what was approved, and nothing when the connection changed
// meanwhile. Console ports a connection lists must be declared ones.
func TestGuardedConnectionFields(t *testing.T) {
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
	for _, u := range []platform.User{admin, other} {
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3) ON CONFLICT DO NOTHING`, u.ID, u.Username, u.Role); err != nil {
			t.Fatal(err)
		}
	}
	ap, err := approvals.New(ctx, db, m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	m.RegisterApprovals(ap)
	stepped := 0
	m.Host.StepUp = func(http.ResponseWriter, *http.Request) bool { stepped++; return true }
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(api15Manifest)}, "main.ts": {Data: []byte(api15Handlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	save := func(id string, in NamedConnectionInput) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(in)
		r := httptest.NewRequest("PUT", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(context.Background(), admin))
		r.SetPathValue("id", p.ID)
		if id != "" {
			r.SetPathValue("conn", id)
		}
		w := httptest.NewRecorder()
		m.saveNamedConnection(w, r)
		return w
	}
	values := map[string]string{"url": "https://panel.example.invalid", "consolePorts": "8080"}
	w := save("", NamedConnectionInput{Name: "Main", Values: values})
	var saved struct {
		ID       string
		Revision int
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("an unguarded connection: %d %s", w.Code, w.Body)
	}

	// Console ports beyond the declared ones are refused.
	values["consolePorts"] = "8080, 22"
	if w := save(saved.ID, NamedConnectionInput{Name: "Main", Values: values, Revision: saved.Revision}); w.Code != 400 || !strings.Contains(w.Body.String(), "port 22") {
		t.Fatalf("an undeclared console port: %d %s", w.Code, w.Body)
	}
	values["consolePorts"] = "8080"

	// Pointing suspend at terminate's request: the name typed, then an approval.
	values["mapping"] = `{"actions":{"suspend":{"method":"DELETE","path":"/services/{id}"}}}`
	if w := save(saved.ID, NamedConnectionInput{Name: "Main", Values: values, Revision: saved.Revision}); w.Code != 400 || !strings.Contains(w.Body.String(), "type the connection's name") {
		t.Fatalf("a guarded change without the name: %d %s", w.Code, w.Body)
	}
	w = save(saved.ID, NamedConnectionInput{Name: "Main", Values: values, Revision: saved.Revision, Confirmed: "Main"})
	if w.Code != 202 || stepped == 0 {
		t.Fatalf("a guarded change did not wait for an approval: %d %s (step-up %d)", w.Code, w.Body, stepped)
	}
	var queued struct{ Approval struct{ ID, Request string } }
	json.Unmarshal(w.Body.Bytes(), &queued)
	current, _, err := m.connectionValues(ctx, &p, saved.ID)
	if err != nil || current["mapping"] != "" {
		t.Fatalf("the change was saved before its approval: %v %v", current, err)
	}
	a, err := ap.ByID(ctx, queued.Approval.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A plugin approval: the approvals module asks for a person signed in
	// to the app, with a recent sign-in (Kind "plugin" sets StepUp).
	if a.Kind != "plugin" || !a.RequireAuth || !a.DisallowSelf {
		t.Fatalf("the held change's approval: kind %q, sign-in %v, not self %v", a.Kind, a.RequireAuth, a.DisallowSelf)
	}
	if ok, _ := m.permitApproval(ctx, a, admin); ok {
		t.Fatal("whoever asked may approve their own change")
	}
	if ok, why := m.permitApproval(ctx, a, other); !ok {
		t.Fatalf("another administrator may not approve: %s", why)
	}
	wait := func(id string) ApprovalRequest {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			q, _, _, _ := m.loadRequest(ctx, id)
			if q.State == "done" || q.State == "failed" {
				return q
			}
			if time.Now().After(deadline) {
				t.Fatal("the approved change was not applied")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	a.State, a.Responder = "approved", other.Username
	m.approvalResolved(ctx, a)
	if q := wait(queued.Approval.Request); q.State != "done" {
		t.Fatalf("approved change: %+v", q)
	}
	current, _, _ = m.connectionValues(ctx, &p, saved.ID)
	if current["mapping"] != values["mapping"] {
		t.Fatalf("the approved change was not saved exactly: %v", current)
	}

	// A change approved after the connection changed meanwhile saves nothing.
	var revision int
	db.QueryRow(ctx, `SELECT revision FROM plugin_connections WHERE id::text=$1`, saved.ID).Scan(&revision)
	values["mapping"] = `{}`
	w = save(saved.ID, NamedConnectionInput{Name: "Main", Values: values, Revision: revision, Confirmed: "Main"})
	json.Unmarshal(w.Body.Bytes(), &queued)
	values["url"] = "https://moved.example.invalid"
	delete(values, "mapping")
	values["mapping"] = current["mapping"]
	if w := save(saved.ID, NamedConnectionInput{Name: "Main", Values: values, Revision: revision}); w.Code != 200 {
		t.Fatalf("an unguarded change: %d %s", w.Code, w.Body)
	}
	a, _ = ap.ByID(ctx, queued.Approval.ID)
	a.State, a.Responder = "approved", other.Username
	m.approvalResolved(ctx, a)
	if q := wait(queued.Approval.Request); q.State != "failed" || !strings.Contains(q.Error, "changed while") {
		t.Fatalf("a stale approved change: %+v", q)
	}
}

// TestCallerEmail: a handler that asks for it with callerEmail gets the
// calling person's own address (API 15); another handler of the same
// plugin, and the same call without a person, get none.
func TestCallerEmail(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	for _, s := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS email text`,
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,email) VALUES($1,$2,'x','admin','kim@example.test')`, admin.ID, admin.Username); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"dev.example.mail","name":"Mail","version":"1.0.0","publisher":"Example","summary":"API 15 caller email fixture","category":"mail","license":"MIT","api":15,
 "connection":{"fields":[{"id":"allowTest","label":"Allow Test Emails","type":"boolean"}]},
 "rights":[{"id":"test","label":"Send test emails"}],
 "handlers":{
  "mine":{"file":"main.ts","export":"mine","mode":"write","label":"Send Test","right":"test","enabledBy":"allowTest","change":true,"callerEmail":true},
  "other":{"file":"main.ts","export":"mine","mode":"write","label":"Other","right":"test","enabledBy":"allowTest","change":true}}}`
	code := `export const mine = (_a, ctx) => ({ message: "to " + (ctx.caller?.email ?? "nobody") });`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(code)}})
	if err != nil {
		t.Fatal(err)
	}
	if g := strings.Join(b.Manifest.Grants(), " "); !strings.Contains(g, "caller-email:mine") || strings.Contains(g, "caller-email:other") {
		t.Fatalf("consent names each handler given the address: %s", g)
	}
	p := installBundle(t, m, b)
	if _, err := db.Exec(ctx, `UPDATE plugins SET connection=$2 WHERE id=$1`, p.ID, m.Vault.Seal(`{"allowTest":"true"}`)); err != nil {
		t.Fatal(err)
	}
	run := func(handler string) string {
		t.Helper()
		inv := invocation{Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}, Guarded: true}
		res, err := m.Run(platform.WithUser(withInvocation(ctx, inv), admin), p.ID, handler, nil)
		if err != nil || res.Error != "" {
			t.Fatalf("%s: %v %s", handler, err, res.Error)
		}
		return string(res.Result)
	}
	if got := run("mine"); !strings.Contains(got, "to kim@example.test") {
		t.Fatalf("the asking handler: %s", got)
	}
	if got := run("other"); !strings.Contains(got, "to nobody") {
		t.Fatalf("another handler got the address: %s", got)
	}
}

// TestDescribeInputHides: keys a handler's approval hides, and keys that
// look like secrets, show as dots; the rest show their values.
func TestDescribeInputHides(t *testing.T) {
	got := describeInput(map[string]any{"id": "u1", "confirmEmail": "kim@example.test", "apiToken": "t"}, []string{"confirmEmail"})
	if strings.Contains(got, "kim@example.test") || strings.Contains(got, `"t"`) || !strings.Contains(got, `- id: "u1"`) {
		t.Fatalf("description: %s", got)
	}
}
