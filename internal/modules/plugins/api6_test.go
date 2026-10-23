package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// api6Manifest is a fixture plugin using API 6: a workspace-capable
// connection with scopes, a Core-held bearer token, a pinned list of
// managers, an approval-gated write, confirmText, a cidr field, a credential
// share, compliance facts, telemetry and a continued poll.
const api6Manifest = `{"id":"dev.example.six","name":"Six","version":"1.0.0","publisher":"Example","summary":"API 6 fixture","category":"cloud","license":"MIT","api":6,
 "connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true},{"id":"token","label":"Token","type":"secret"},
   {"id":"mgrs","label":"Managers","type":"list","fields":[{"id":"url","label":"Address","type":"url"},{"id":"pin","label":"Certificate","type":"fingerprint"}]}],
  "scopes":{"label":"Site","source":"sites"},
  "auth":[{"host":"{url}","type":"bearer","token":"{token}"}],
  "share":{"kind":"six","fields":{"url":"url","token":"token"}}},
 "egress":["{url}","{mgrs[].url} pin {mgrs[].pin}"],
 "host":["alerts","logs","metrics"],
 "handlers":{
  "sites":{"file":"main.ts","export":"sites","mode":"read"},
  "whoami":{"file":"main.ts","export":"whoami","mode":"read"},
  "remote":{"file":"main.ts","export":"remote","mode":"read"},
  "socket":{"file":"main.ts","export":"socket","mode":"read"},
  "note":{"file":"main.ts","export":"note","mode":"write","workspaceRole":"operator"},
  "wipe":{"file":"main.ts","export":"wipe","mode":"write","label":"Wipe a site","approval":{"approvers":"admins"}},
  "remove":{"file":"main.ts","export":"remove","mode":"write"},
  "posture":{"file":"main.ts","export":"posture","mode":"read"},
  "telemetry":{"file":"main.ts","export":"telemetry","mode":"read"},
  "feed":{"file":"main.ts","export":"feed","mode":"read"},
  "bucket":{"file":"main.ts","export":"bucket","mode":"write"},
  "scan":{"file":"main.ts","export":"scan","mode":"job"}},
 "events":[{"id":"down","label":"Down","alert":{"level":"warning"}}],
 "sources":[{"id":"feed","poll":"feed","every":"1m"}],
 "page":{"title":"Six","tabs":[{"id":"sites","label":"Sites","sections":[
   {"type":"table","source":"whoami","key":"id","columns":[{"key":"id","label":"ID"}],
    "actions":[{"label":"Remove","handler":"remove","bind":{"name":"id"},"danger":true,"confirmText":"{name}","fields":[{"id":"allow","label":"Allow","type":"cidr","multiple":true},{"id":"key","label":"Key","type":"secret"}]}]}]}]},
 "contributes":{"alerts":[{"type":"site","label":"Site"}],
  "provisioners":[{"id":"bucket","label":"New bucket","consumers":["backup-repository"],"kind":"s3","handler":"bucket"}],
  "imports":[{"id":"legacy","label":"Legacy","scan":"scan"}],
  "complianceFacts":[{"family":"dev.example.six.tls","assetKind":"endpoint","handler":"posture","schema":{"type":"object","properties":{"version":{"type":"string"},"apiKey":{"type":"string"}},"required":["version"]}}],
  "complianceChecks":[{"id":"dev.example.six.tls13","assetKind":"endpoint","severity":"medium","title":"TLS 1.3","facts":["dev.example.six.tls"],"expr":"facts.version == '1.3'"}]}}`

const api6Handlers = `
export const sites = () => [{ id: "s1", name: "Site one" }, { id: "s2", name: "Site two" }];
export const whoami = (_, ctx) => ({ scope: ctx.scope, workspace: ctx.workspace, hasToken: "token" in ctx.connection, caller: ctx.caller });
export async function remote(_, ctx) {
  const res = await fetch(ctx.connection.url + "/me");
  return { status: res.status, text: await res.text() };
}
export async function socket(_, ctx) {
  const ws = new WebSocket(ctx.connection.mgrs[0].url.replace("https://", "wss://") + "/rpc");
  const answer = await new Promise((resolve, reject) => {
    ws.onopen = () => ws.send("ping");
    ws.onmessage = (e) => resolve(String(e.data));
    ws.onerror = (e) => reject(new Error("socket failed: " + (e.message ?? "")));
  });
  ws.close();
  return { answer };
}
export async function note(args, ctx) { await ctx.store.put("note", args.text ?? ""); return { message: "noted" }; }
export async function wipe(args, ctx) { await ctx.store.put("wiped", args.site); return { message: "wiped " + args.site + " for " + ctx.caller.username }; }
export const remove = (args) => ({ message: "removed " + args.name });
export const posture = ({ assetKey }) => assetKey === "endpoint:none:443" ? null : ({ version: "1.3", apiKey: "k" });
export async function telemetry(_, ctx) {
  await ctx.logs.write([{ level: "info", body: "hello", labels: { site: "s1" } }]);
  await ctx.wmi.metrics.write([{ name: "six_clients", type: "gauge", value: 3 }]);
  return { ok: true };
}
export const bucket = ({ name }) => ({ endpoint: "https://s3.example.com", bucket: name, credentials: { accessKeyId: "AK", secretAccessKey: "SK" } });
export const scan = () => ({ items: [
  { key: "a1", kind: "alerter", name: "Ops", body: { name: "Ops" } },
  { key: "m1", kind: "uptimeMonitor", name: "Web", body: { name: "Web", alerters: ["{{ref:a1}}"] }, refs: ["a1"] },
  { key: "r1", kind: "incidentRule", name: "Later", body: {} },
], notes: ["n"], report: "r" });
export async function feed({ cursor }, ctx) {
  const n = Number(cursor ?? 0);
  return { events: [{ type: "down", id: "e" + n, key: "k" + n, labels: { round: String(n) }, resource: { identifier: "hostname:web1" } }], cursor: String(n + 1), more: n < 2 };
}`

func TestAPI6(t *testing.T) {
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
	viewer := platform.User{ID: platform.ID(), Username: "view", Role: "viewer"}
	for _, u := range []platform.User{admin, other, operator, viewer} {
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, u.ID, u.Username, u.Role); err != nil {
			t.Fatal(err)
		}
	}
	ws := platform.ID()
	roles := map[string]string{operator.ID: "operator", viewer.ID: "viewer"}
	m.Host.WorkspaceRole = func(ctx context.Context, id string) string {
		u := platform.ContextUser(ctx)
		if u.Role == "admin" {
			return "owner"
		}
		if id != ws {
			return ""
		}
		return roles[u.ID]
	}
	m.Host.WorkspaceExists = func(_ context.Context, id string) bool { return id == ws }
	var mu sync.Mutex
	var raised []Alert
	var batches []TelemetryBatch
	m.Host.Raise = func(_ context.Context, _ string, a Alert) error {
		mu.Lock()
		raised = append(raised, a)
		mu.Unlock()
		return nil
	}
	m.Host.Resolve = func(context.Context, string, string) error { return nil }
	m.Host.ResolveServer = func(_ context.Context, id string) (string, error) {
		if id == "hostname:web1" {
			return "env-web1", nil
		}
		return "", nil
	}
	m.Host.Telemetry = func(_ context.Context, b TelemetryBatch) error {
		mu.Lock()
		batches = append(batches, b)
		mu.Unlock()
		return nil
	}
	ap, err := approvals.New(ctx, db, m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	m.RegisterApprovals(ap)

	// The service checks the bearer token Core adds; a pinned manager
	// answers a WebSocket.
	var seenAuth string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Write([]byte("me"))
	}))
	defer service.Close()
	manager := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, data, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), websocket.MessageText, append([]byte("pong:"), data...))
		}
		_, _, _ = c.Read(r.Context())
	}))
	defer manager.Close()
	sum := sha256.Sum256(manager.Certificate().Raw)
	core := http.NewServeMux()
	m.RegisterPublic(core)
	core.HandleFunc("POST /api/plugin-runtime/relay", func(w http.ResponseWriter, r *http.Request) {
		u, status, message := m.VerifyToken(r, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if status != 0 {
			platform.Error(w, status, message)
			return
		}
		m.relayCall(w, r.WithContext(platform.WithUser(r.Context(), u)))
	})
	coreServer := httptest.NewServer(core)
	defer coreServer.Close()
	m.APIBase = func() string { return coreServer.URL }

	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(api6Manifest)}, "main.ts": {Data: []byte(api6Handlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)

	as := func(u platform.User, h http.HandlerFunc, method string, body any, values map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/", bytes.NewReader(raw)).WithContext(platform.WithUser(context.Background(), u))
		for k, v := range values {
			req.SetPathValue(k, v)
		}
		w := httptest.NewRecorder()
		h(w, req)
		return w
	}
	mgrs := `[{"url":"` + manager.URL + `","pin":"` + hex.EncodeToString(sum[:]) + `"}]`
	values := map[string]string{"url": service.URL, "token": "s3cret", "mgrs": mgrs}
	teamValues := map[string]string{"url": "https://team.example.invalid", "token": "t"}

	// 1. Workspace connections: not before the plugin is enabled there.
	if w := as(admin, m.saveNamedConnection, "POST", NamedConnectionInput{Name: "Team", Values: teamValues, Workspace: ws}, map[string]string{"id": p.ID}); w.Code != 400 {
		t.Fatalf("workspace connection before enabling: %d %s", w.Code, w.Body)
	}
	if w := as(admin, m.enable, "PUT", WorkspaceEnableInput{PrivateNetworks: true}, map[string]string{"id": p.ID, "ws": ws}); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	// An operator cannot add one; only the workspace's administrators.
	if w := as(operator, m.saveNamedConnection, "POST", NamedConnectionInput{Name: "Mine", Values: teamValues, Workspace: ws}, map[string]string{"id": p.ID}); w.Code != 403 {
		t.Fatalf("operator adding a connection: %d %s", w.Code, w.Body)
	}
	// A workspace's connection may not name this machine.
	if w := as(admin, m.saveNamedConnection, "POST", NamedConnectionInput{Name: "Local", Values: values, Workspace: ws}, map[string]string{"id": p.ID}); w.Code != 400 || !strings.Contains(w.Body.String(), "this machine") {
		t.Fatalf("loopback for a workspace: %d %s", w.Code, w.Body)
	}
	w := as(admin, m.saveNamedConnection, "POST", NamedConnectionInput{Name: "Team", Values: teamValues, Workspace: ws}, map[string]string{"id": p.ID})
	if w.Code != 200 {
		t.Fatalf("workspace connection: %d %s", w.Code, w.Body)
	}
	var saved struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &saved)
	teamConn := saved.ID
	w = as(admin, m.saveNamedConnection, "POST", NamedConnectionInput{Name: "MSP", Values: values}, map[string]string{"id": p.ID})
	json.Unmarshal(w.Body.Bytes(), &saved)
	mspConn := saved.ID

	call := func(u platform.User, handler string, in CallInput) *httptest.ResponseRecorder {
		t.Helper()
		return as(u, m.call, "POST", in, map[string]string{"id": p.ID, "handler": handler})
	}
	result := func(w *httptest.ResponseRecorder) Result {
		t.Helper()
		var res Result
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Error != "" {
			t.Fatalf("call: %d %s", w.Code, w.Body)
		}
		return res
	}
	// The operator reads and may use a write marked operator, not others.
	res := result(call(operator, "whoami", CallInput{Connection: teamConn}))
	var who struct {
		Workspace struct{ ID, Role string }
		HasToken  bool
		Caller    struct{ IP string }
	}
	json.Unmarshal(res.Result, &who)
	if who.Workspace.ID != ws || who.Workspace.Role != "operator" || who.HasToken || who.Caller.IP == "" {
		t.Fatalf("whoami: %s", res.Result)
	}
	result(call(operator, "note", CallInput{Connection: teamConn, Args: map[string]any{"text": "hi"}}))
	if w := call(operator, "remove", CallInput{Connection: teamConn, Args: map[string]any{"name": "x"}, Confirmed: "x"}); w.Code != 403 {
		t.Fatalf("operator write: %d %s", w.Code, w.Body)
	}
	if w := call(viewer, "whoami", CallInput{Connection: teamConn}); w.Code != 403 {
		t.Fatalf("viewer read: %d %s", w.Code, w.Body)
	}
	if w := call(operator, "whoami", CallInput{Connection: mspConn}); w.Code != 403 {
		t.Fatalf("operator on an instance connection: %d %s", w.Code, w.Body)
	}

	// 2. Scopes: read from the source, bound to the workspace.
	if list, err := m.RefreshScopes(platform.WithUser(ctx, admin), &p, mspConn); err != nil || len(list) != 2 {
		t.Fatalf("scopes: %v %v", list, err)
	}
	if w := as(admin, m.bindScopes, "PUT", ScopeBindings{Bindings: map[string]string{"s2": ws}}, map[string]string{"id": p.ID, "conn": mspConn}); w.Code != 200 {
		t.Fatalf("bind: %d %s", w.Code, w.Body)
	}
	if w := call(operator, "whoami", CallInput{Connection: mspConn, Scope: "s1"}); w.Code != 403 {
		t.Fatalf("unbound scope: %d %s", w.Code, w.Body)
	}
	res = result(call(operator, "whoami", CallInput{Connection: mspConn, Scope: "s2"}))
	if !strings.Contains(string(res.Result), `"scope":{"id":"s2","name":"Site two","workspace":"`+ws+`"}`) {
		t.Fatalf("scoped call: %s", res.Result)
	}

	// 3. confirmText and cidr are checked before the handler runs.
	if w := call(admin, "remove", CallInput{Connection: mspConn, Args: map[string]any{"name": "web"}, Confirmed: "nope"}); w.Code != 400 {
		t.Fatalf("wrong confirmation: %d", w.Code)
	}
	if w := call(admin, "remove", CallInput{Connection: mspConn, Args: map[string]any{"name": "web", "allow": []any{"0.0.0.0/0"}}, Confirmed: "web"}); w.Code != 400 || !strings.Contains(w.Body.String(), "covers every address") {
		t.Fatalf("cidr: %d %s", w.Code, w.Body)
	}
	result(call(admin, "remove", CallInput{Connection: mspConn, Args: map[string]any{"name": "web", "allow": []any{"10.0.0.0/24"}}, Confirmed: "web"}))

	// 4. Core-held credentials: the handler never sees the token, the
	// service gets it.
	res = result(call(admin, "remote", CallInput{Connection: mspConn}))
	if seenAuth != "Bearer s3cret" || !strings.Contains(string(res.Result), `"text":"me"`) {
		t.Fatalf("held bearer: %q %s %s", seenAuth, res.Result, res.Logs)
	}

	// 5. A WebSocket to the pinned manager goes through Core.
	res = result(call(admin, "socket", CallInput{Connection: mspConn}))
	if string(res.Result) != `{"answer":"pong:ping"}` {
		t.Fatalf("pinned socket: %s %s", res.Result, res.Logs)
	}

	// 6. Approvals: the call waits; the requester cannot approve; another
	// administrator approves and it runs as the requester.
	w = call(admin, "wipe", CallInput{Connection: mspConn, Args: map[string]any{"site": "s1", "password": "hidden"}})
	if w.Code != 202 {
		t.Fatalf("gated call: %d %s", w.Code, w.Body)
	}
	var queued struct{ Approval struct{ ID, Request string } }
	json.Unmarshal(w.Body.Bytes(), &queued)
	a, err := ap.ByID(ctx, queued.Approval.ID)
	if err != nil || a.Kind != "plugin" || strings.Contains(a.Description, "hidden") || !strings.Contains(a.Description, `"s1"`) {
		t.Fatalf("approval: %+v %v", a, err)
	}
	if got, _ := m.StoreGet(ctx, p.ID, "wiped"); got != nil {
		t.Fatal("the gated handler ran before approval")
	}
	if ok, why := m.permitApproval(ctx, a, admin); ok || !strings.Contains(why, "someone else") {
		t.Fatalf("self-approval: %v %s", ok, why)
	}
	a.State = "approved"
	a.Responder = other.Username
	m.approvalResolved(ctx, a)
	deadline := time.Now().Add(60 * time.Second)
	for {
		q, _, _, _ := m.loadRequest(ctx, queued.Approval.Request)
		if q.State == "done" || q.State == "failed" {
			if q.State != "done" || !strings.Contains(string(q.Result), "wiped s1 for admin") {
				t.Fatalf("approved run: %+v %s", q, q.Result)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the approved call did not run")
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 7. Shared credentials fail closed without a link, then open.
	if _, err := m.SharedSecret(ctx, p.ID, mspConn, "six", "token"); err == nil {
		t.Fatal("a share without a link must not open")
	}
	m.Links = func(_ context.Context, kind, plugin, conn string) bool { return kind == "six" && conn == mspConn }
	if v, err := m.ConnectionSecret(ctx, p.ID, mspConn, "token", "observability.datasource.x"); err != nil || v != "s3cret" {
		t.Fatalf("shared secret: %q %v", v, err)
	}
	if _, err := m.SharedSecret(ctx, p.ID, mspConn, "six", "mgrs"); err == nil {
		t.Fatal("an unshared field must not open")
	}
	if !m.CanUseConnection(ctx, admin.ID, p.ID, mspConn) || m.CanUseConnection(ctx, operator.ID, p.ID, mspConn) {
		t.Fatal("CanUseConnection")
	}
	if list := m.SharedConnections(ctx, admin.ID, "six"); len(list) != 2 {
		t.Fatalf("shared connections: %+v", list)
	}

	// 8. Compliance facts: checked and redacted.
	v, err := m.ComplianceFacts(ctx, p.ID, "dev.example.six.tls", "endpoint:mail.example.com:443")
	if err != nil || v.(map[string]any)["apiKey"] != "[redacted]" || v.(map[string]any)["version"] != "1.3" {
		t.Fatalf("facts: %v %v", v, err)
	}

	// 9. Telemetry is labelled with the plugin and connection.
	result(call(admin, "telemetry", CallInput{Connection: mspConn}))
	mu.Lock()
	if len(batches) != 2 || batches[0].Labels["plugin"] != p.ID || batches[0].Labels["connection"] != mspConn || len(batches[1].Series) != 1 {
		t.Fatalf("telemetry: %+v", batches)
	}
	mu.Unlock()
	if _, err := m.writeTelemetry(ctx, invocation{Plugin: &p.Manifest}, "logs.write", json.RawMessage(`[{"body":"x","labels":{"wmi_env":"y"}}]`)); err == nil {
		t.Fatal("reserved labels must be refused")
	}

	// 10. A poll with more runs again at once; its alerts carry the
	// resolved server and labels.
	var running sync.Map
	m.backgroundTick(ctx, map[string]bool{}, &running)
	deadline = time.Now().Add(90 * time.Second)
	for {
		var n int
		db.QueryRow(ctx, `SELECT count(*) FROM plugin_events WHERE plugin=$1 AND connection=$2`, p.ID, mspConn).Scan(&n)
		if n >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("continued poll: %d events", n)
		}
		time.Sleep(200 * time.Millisecond)
	}
	mu.Lock()
	found := false
	for _, a := range raised {
		found = found || (a.EnvironmentID == "env-web1" && a.Details["label.round"] != "" && a.Details["plugin.connection"] == mspConn)
	}
	mu.Unlock()
	if !found {
		t.Fatalf("event alerts: %+v", raised)
	}

	// 11. A provisioner's credentials reach Core's consumer, not the
	// caller; an import is planned and applied through Core's API in
	// dependency order.
	var posted []string
	api := http.NewServeMux()
	api.HandleFunc("POST /api/backup-repositories", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		posted = append(posted, "repo:"+string(raw))
		platform.JSON(w, 200, map[string]string{"id": "repo-1"})
	})
	api.HandleFunc("POST /api/alerters", func(w http.ResponseWriter, r *http.Request) {
		posted = append(posted, "alerter")
		platform.JSON(w, 200, map[string]string{"id": "al-1"})
	})
	api.HandleFunc("POST /api/uptime/monitors", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		posted = append(posted, "monitor:"+string(raw))
		platform.JSON(w, 200, map[string]string{"id": "mon-1"})
	})
	m.API = api
	m.RegisterConsumer("backup-repository", m.BackupRepositoryConsumer)
	w = as(admin, m.provision, "POST", ProvisionInput{Connection: mspConn, Consumer: "backup-repository", Name: "nightly"}, map[string]string{"id": p.ID, "prov": "bucket"})
	if w.Code != 200 || strings.Contains(w.Body.String(), "SK") || len(posted) != 1 || !strings.Contains(posted[0], `"AWS_SECRET_ACCESS_KEY":"SK"`) || !strings.Contains(posted[0], `"password":"`) {
		t.Fatalf("provision: %d %s %v", w.Code, w.Body, posted)
	}
	importID := platform.ID()
	db.Exec(ctx, `INSERT INTO plugin_imports(id,plugin,provider,connection,created_by) VALUES($1,$2,'legacy',$3,'admin')`, importID, p.ID, mspConn)
	job, _ := json.Marshal(importJob{Import: importID, Plugin: p.ID, Provider: "legacy", Connection: mspConn, Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}})
	if err := m.runImportScan(platform.WithUser(ctx, admin), job, io.Discard); err != nil {
		t.Fatal(err)
	}
	plan, err := m.loadImport(ctx, p.ID, importID)
	if err != nil || len(plan.Items) != 3 || plan.Items[0].Plan != "apply" || !strings.HasPrefix(plan.Items[2].Plan, "unsupported") {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	job, _ = json.Marshal(importJob{Import: importID, Plugin: p.ID, Items: []string{"m1", "a1", "r1"}, Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}})
	if err := m.runImportApply(platform.WithUser(ctx, admin), job, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(posted) != 3 || posted[1] != "alerter" || !strings.Contains(posted[2], `"alerters":["al-1"]`) {
		t.Fatalf("applied: %v", posted)
	}

	// 12. A connection Core manages cannot be changed by people, and its
	// handlers read its metadata.
	managed, err := m.EnsureManagedConnection(ctx, admin, ManagedConnection{Plugin: p.ID, Name: "Garage", Values: map[string]string{"url": service.URL, "token": "g"},
		Meta: map[string]string{"bucket": "wmi-backups"}, ManagedBy: "addon:garage:1"})
	if err != nil {
		t.Fatal(err)
	}
	if w := as(admin, m.saveNamedConnection, "PUT", NamedConnectionInput{Name: "Mine now", Values: values, Revision: 1}, map[string]string{"id": p.ID, "conn": managed}); w.Code != 409 {
		t.Fatalf("changing a managed connection: %d %s", w.Code, w.Body)
	}
	if meta := m.connectionMeta(ctx, p.ID, managed); meta["bucket"] != "wmi-backups" {
		t.Fatalf("meta: %v", meta)
	}
	if err := m.RemoveManagedConnection(ctx, admin, p.ID, "addon:garage:1"); err != nil {
		t.Fatal(err)
	}

	// 13. A call's secret fields are redacted in the audit trail by the
	// manifest, whatever their names.
	req := httptest.NewRequest("POST", "/api/plugins/"+p.ID+"/call/remove", nil)
	if paths := callSecretPaths(req); len(paths) != 1 || paths[0] != "args.key" {
		t.Fatalf("secret paths: %v", paths)
	}
	if got := platform.RedactRequest(req, "POST /api/plugins/{id}/call/{handler}", map[string]any{"args": map[string]any{"key": "abc", "name": "web"}}); strings.Contains(fmt.Sprint(got), "abc") {
		t.Fatalf("redacted: %v", got)
	}
	_ = io.Discard
}
