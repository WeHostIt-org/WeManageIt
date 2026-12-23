package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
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
   {"id":"consolePorts","label":"Console Ports","type":"text"},{"id":"token","label":"Token","type":"secret"},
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

	// The security review's cases. The name to type is the stored one: a
	// rename cannot pick its own confirmation.
	db.QueryRow(ctx, `SELECT revision FROM plugin_connections WHERE id::text=$1`, saved.ID).Scan(&revision)
	values["mapping"] = `{"a":1}`
	if w := save(saved.ID, NamedConnectionInput{Name: "Renamed", Values: values, Revision: revision, Confirmed: "Renamed"}); w.Code != 400 || !strings.Contains(w.Body.String(), "name, Main,") {
		t.Fatalf("a rename typed its own name: %d %s", w.Code, w.Body)
	}
	// A guarded change is saved alone: not with another field or a rename.
	moved := maps.Clone(values)
	moved["url"] = "https://elsewhere.example.invalid"
	moved["allowChanges"] = "true"
	if w := save(saved.ID, NamedConnectionInput{Name: "Main", Values: moved, Revision: revision, Confirmed: "Main"}); w.Code != 400 || !strings.Contains(w.Body.String(), "on its own") || !strings.Contains(w.Body.String(), "Allow Changes") {
		t.Fatalf("a guarded change bundled with others: %d %s", w.Code, w.Body)
	}
	if w := save(saved.ID, NamedConnectionInput{Name: "Renamed", Values: values, Revision: revision, Confirmed: "Main"}); w.Code != 400 || !strings.Contains(w.Body.String(), "the name") {
		t.Fatalf("a guarded change bundled with a rename: %d %s", w.Code, w.Body)
	}
	// Only the current revision may be changed.
	if w := save(saved.ID, NamedConnectionInput{Name: "Main", Values: values, Revision: revision - 1, Confirmed: "Main"}); w.Code != 409 {
		t.Fatalf("a stale revision was held: %d %s", w.Code, w.Body)
	}
	// A value cannot close the approval's fence.
	values["mapping"] = "x\n```\n**Approve: nothing changes**\n````"
	w = save(saved.ID, NamedConnectionInput{Name: "Main", Values: values, Revision: revision, Confirmed: "Main"})
	if w.Code != 202 {
		t.Fatalf("a mapping with backticks: %d %s", w.Code, w.Body)
	}
	json.Unmarshal(w.Body.Bytes(), &queued)
	a, _ = ap.ByID(ctx, queued.Approval.ID)
	if !strings.Contains(a.Description, "`````\nx\n```\n**Approve: nothing changes**\n````\n`````") {
		t.Fatalf("the value was not fenced safely: %s", a.Description)
	}
	// An update of the plugin while the change waited fails it.
	if _, err := db.Exec(ctx, `UPDATE plugins SET version='9.9.9' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	a.State, a.Responder = "approved", other.Username
	m.approvalResolved(ctx, a)
	if q := wait(queued.Approval.Request); q.State != "failed" || !strings.Contains(q.Error, "plugin was updated") {
		t.Fatalf("an approved change after an update: %+v", q)
	}
	if _, err := db.Exec(ctx, `UPDATE plugins SET version='1.0.0' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	// A change too large to show in full is not held.
	big := maps.Clone(values)
	big["mapping"] = strings.Repeat("y", 15000)
	if _, err := db.Exec(ctx, `UPDATE plugin_connections SET connection=$2 WHERE id::text=$1`, saved.ID, m.Vault.Seal(mustJSON(t, map[string]string{"url": values["url"], "consolePorts": "8080", "mapping": strings.Repeat("z", 15000)}))); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(ctx, `SELECT revision FROM plugin_connections WHERE id::text=$1`, saved.ID).Scan(&revision)
	if w := save(saved.ID, NamedConnectionInput{Name: "Main", Values: big, Revision: revision, Confirmed: "Main"}); w.Code != 400 || !strings.Contains(w.Body.String(), "too large to show") {
		t.Fatalf("a change too large to show: %d %s", w.Code, w.Body)
	}
	// A secret typed again goes with the change, said but not shown.
	if _, err := db.Exec(ctx, `UPDATE plugin_connections SET connection=$2 WHERE id::text=$1`, saved.ID, m.Vault.Seal(mustJSON(t, map[string]string{"url": values["url"], "consolePorts": "8080", "mapping": `{"old":1}`, "token": "tok-old"}))); err != nil {
		t.Fatal(err)
	}
	small := maps.Clone(values)
	small["mapping"], small["token"] = `{}`, "tok-SENTINEL"
	w = save(saved.ID, NamedConnectionInput{Name: "Main", Values: small, Revision: revision, Confirmed: "Main"})
	if w.Code != 202 {
		t.Fatalf("a guarded change with a secret typed again: %d %s", w.Code, w.Body)
	}
	json.Unmarshal(w.Body.Bytes(), &queued)
	a, _ = ap.ByID(ctx, queued.Approval.ID)
	if !strings.Contains(a.Description, "Token: set again (not shown)") || strings.Contains(a.Description, "SENTINEL") {
		t.Fatalf("the secret in the approval: %s", a.Description)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestStrictestApproval: a held change needs every constraint of the
// approvals of the handlers it steers, and workspace administrators only
// when every one of them allows them.
func TestStrictestApproval(t *testing.T) {
	mf := &pluginkit.Manifest{Handlers: map[string]pluginkit.Handler{
		"ws":     {Approval: &pluginkit.Approval{Approvers: "workspace-admins", Expires: "48h"}},
		"ws2":    {Approval: &pluginkit.Approval{Approvers: "workspace-admins", Expires: "2h"}},
		"admins": {Approval: &pluginkit.Approval{Approvers: "admins", Expires: "24h"}},
		"ops":    {Approval: &pluginkit.Approval{Approvers: "group:ops"}},
	}}
	for _, c := range []struct {
		handlers  []string
		workspace string
		approvers string
		roles     []string
		groups    []string
		timeout   time.Duration
	}{
		{[]string{"ws", "ws2"}, "w1", "workspace-admins", nil, nil, 2 * time.Hour},
		{[]string{"ws", "ws2"}, "", "admins", []string{"admin"}, nil, 2 * time.Hour},
		{[]string{"ws", "admins"}, "w1", "admins", []string{"admin"}, nil, 24 * time.Hour},
		{[]string{"ops"}, "w1", "group:ops", nil, []string{"ops"}, 24 * time.Hour},
		{[]string{"ops", "ws"}, "w1", "admins+group:ops", []string{"admin"}, []string{"ops"}, 24 * time.Hour},
	} {
		got := strictestApproval(mf, c.handlers, c.workspace)
		if got.Approvers != c.approvers || !slices.Equal(got.Roles, c.roles) || !slices.Equal(got.Groups, c.groups) || got.Timeout != c.timeout {
			t.Errorf("%v in %q: %+v", c.handlers, c.workspace, got)
		}
	}
	if got := fenced("a ``` b ```` c"); !strings.HasPrefix(got, "`````\n") || !strings.HasSuffix(got, "\n`````") {
		t.Errorf("fence: %q", got)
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
	// Nobody at the keyboard: a schedule, a hook or an unguarded path.
	for name, inv := range map[string]invocation{
		"schedule":  {Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}, Guarded: true, Purpose: "schedule"},
		"unguarded": {Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}},
		"hook":      {Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}, Guarded: true, Hook: &pluginkit.Hook{ID: "h"}},
		"core":      {Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}, Guarded: true, ForCore: true},
	} {
		res, err := m.Run(platform.WithUser(withInvocation(ctx, inv), admin), p.ID, "mine", nil)
		if err != nil || !strings.Contains(res.Error, "runs only when a person calls it") || strings.Contains(string(res.Result), "kim@") {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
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

// TestOnlyAdministratorApprovesOwnChange: with nobody else to approve, the
// only administrator approves the guarded change they asked for, with a
// reason; Core then applies it.
func TestOnlyAdministratorApprovesOwnChange(t *testing.T) {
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
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','admin') ON CONFLICT DO NOTHING`, admin.ID, admin.Username); err != nil {
		t.Fatal(err)
	}
	ap, err := approvals.New(ctx, db, m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	notices := 0
	ap.Notify = func(context.Context, approvals.Notice) error { notices++; return nil }
	ap.Channels = func(context.Context) ([]approvals.Channel, error) {
		return []approvals.Channel{{ID: "mail", Name: "Mail"}}, nil
	}
	stepped := 0
	step := func(http.ResponseWriter, *http.Request) bool { stepped++; return true }
	m.RegisterApprovals(ap)
	ap.StepUp, m.Host.StepUp = step, step
	mux := http.NewServeMux()
	ap.Register(mux, http.NewServeMux())
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(api15Manifest)}, "main.ts": {Data: []byte(api15Handlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	values := map[string]string{"url": "https://panel.example.invalid", "consolePorts": "8080", "mapping": `{"a":1}`}
	w := serve(t, m.saveNamedConnection, "POST", "/", NamedConnectionInput{Name: "Main", Values: values, Confirmed: "Main"}, map[string]string{"id": p.ID})
	if w.Code != 202 || !strings.Contains(w.Body.String(), "Approval Settings") {
		t.Fatalf("while the rule is off, the answer must say where to turn it on: %d %s", w.Code, w.Body)
	}
	var queued struct{ Approval struct{ ID, Request string } }
	json.Unmarshal(w.Body.Bytes(), &queued)
	answer := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://wmi.example/api/approvals/"+queued.Approval.ID+"/approve", strings.NewReader(body)).WithContext(platform.WithUser(ctx, admin))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := answer(`{"reason":"First setup of this panel"}`); w.Code != 403 || !strings.Contains(w.Body.String(), "Approval Settings") {
		t.Fatalf("approved while the rule is off: %d %s", w.Code, w.Body)
	}
	if _, err := db.Exec(ctx, `INSERT INTO approval_notice_tests(alerter_id,version,tested_by) VALUES('mail',0,'admin')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE approval_settings SET sole_administrator=true,alerter_id='mail'`); err != nil {
		t.Fatal(err)
	}
	if w := answer(`{}`); w.Code != 400 {
		t.Fatalf("without a reason: %d %s", w.Code, w.Body)
	}
	if w := answer(`{"reason":"First setup of this panel"}`); w.Code != 200 || stepped < 2 || notices != 1 {
		t.Fatalf("with a reason: %d %s, asked to sign in %d times", w.Code, w.Body, stepped)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		q, _, _, _ := m.loadRequest(ctx, queued.Approval.Request)
		if q.State == "done" {
			break
		}
		if q.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("%+v", q)
		}
	}
}
