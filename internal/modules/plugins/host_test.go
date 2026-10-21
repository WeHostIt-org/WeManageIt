package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

const edgeManifest = `{"id":"dev.example.edge","name":"Edge","version":"1.0.0","publisher":"Example","summary":"Routes","category":"other","license":"MIT","api":3,
 "connection":{"multiple":true,"test":"ping","fields":[{"id":"region","label":"Region","type":"text","required":true},{"id":"key","label":"Key","type":"secret"},
  {"id":"keyValue","label":"Shared value holding the key","type":"sharedValue"}]},
 "egress":["api.example.com"],
 "host":["alerts","audit","exposure","identity.read","identity.roles","legacy"],
 "schedules":[{"handler":"sync","every":"1m"}],
 "startup":"recover",
 "install":"setup",
 "hooks":[{"id":"events","handler":"ingest","authorization":true}],
 "handlers":{
  "ping":{"file":"main.ts","export":"ping","mode":"read"},
  "store":{"file":"main.ts","export":"store","mode":"write"},
  "secrets":{"file":"main.ts","export":"secrets","mode":"write"},
  "work":{"file":"main.ts","export":"work","mode":"job","timeout":60},
  "alert":{"file":"main.ts","export":"alert","mode":"write"},
  "audit":{"file":"main.ts","export":"audit","mode":"write"},
  "identity":{"file":"main.ts","export":"identity","mode":"write"},
  "legacy":{"file":"main.ts","export":"legacy","mode":"read"},
  "sync":{"file":"main.ts","export":"sync","mode":"read"},
  "recover":{"file":"main.ts","export":"recover","mode":"write"},
  "setup":{"file":"main.ts","export":"setup","mode":"write"},
  "ingest":{"file":"main.ts","export":"ingest","mode":"write"},
  "panel":{"file":"main.ts","export":"panel","mode":"read"},
  "targets":{"file":"main.ts","export":"targets","mode":"read"},
  "exposure":{"file":"main.ts","export":"exposure","mode":"read"},
  "validate":{"file":"main.ts","export":"validate","mode":"read"},
  "contain":{"file":"main.ts","export":"contain","mode":"write"},
  "release":{"file":"main.ts","export":"release","mode":"write"}},
 "page":{"title":"Edge","tabs":[{"id":"main","label":"Main","sections":[{"type":"view","source":"panel"}]}]},
 "contributes":{
  "alerts":[{"type":"health","label":"Edge health"}],
  "containerPanel":{"label":"Networking & access","source":"panel"},
  "procedureSteps":[{"id":"change","label":"Run a change","targets":"targets","run":"work"}],
  "exposure":{"source":"exposure"},
  "containment":{"label":"Restrict access","fields":[{"id":"mode","label":"Mode","type":"text"}],"validate":"validate","apply":"contain","release":"release"}}}`

const edgeHandlers = `
export const ping = (_, ctx) => ({ region: ctx.connection.region, key: ctx.connection.keyValue });
export async function store(_, ctx) {
  const first = await ctx.store.put("route/" + ctx.connectionId, { n: 1 }, { version: 0 });
  let stale = "";
  try { await ctx.store.put("route/" + ctx.connectionId, { n: 9 }, { version: 0 }); } catch (e) { stale = e.message; }
  const second = await ctx.store.put("route/" + ctx.connectionId, { n: 2 }, { version: first.version });
  const read = await ctx.store.get("route/" + ctx.connectionId);
  await ctx.store.put("other", true);
  const list = await ctx.store.list("route/");
  await ctx.store.delete("other");
  return { stale, second: second.version, read, keys: list.map((i) => i.key), gone: await ctx.store.get("other"), caller: ctx.caller?.username ?? null };
}
export async function secrets(_, ctx) {
  await ctx.secrets.put("token", "s3cret");
  const got = await ctx.secrets.get("token");
  await ctx.secrets.delete("token");
  return { got, after: await ctx.secrets.get("token") };
}
export async function work(args, ctx) {
  ctx.log("working on", args.target ?? "nothing");
  return { message: "Worked on " + (args.target ?? "nothing") };
}
export async function alert(_, ctx) {
  await ctx.alerts.raise({ key: "site-1", type: "health", title: "Site offline", message: "home is offline", environmentId: "env-1" });
  let refused = "";
  try { await ctx.alerts.raise({ key: "x", type: "undeclared", title: "x" }); } catch (e) { refused = e.message; }
  await ctx.alerts.resolve("site-1", "home is online");
  return { refused };
}
export async function audit(_, ctx) {
  await ctx.audit({ action: "resource.update", target: "shop", outcome: "success" });
  await ctx.audit({ action: "resource.delete", target: "old", actor: "alice@example.com" });
  return {};
}
export async function identity(args, ctx) {
  const users = await ctx.identity.users();
  const user = users.find((u) => u.username === args.username);
  let admin = "";
  try { await ctx.identity.grant(user.id, "admin", "binding-1"); } catch (e) { admin = e.message; }
  const granted = await ctx.identity.grant(user.id, "operator", "binding-1");
  const otherRevoke = await ctx.identity.revoke(user.id, "binding-2");
  const role = (await ctx.identity.users()).find((u) => u.id === user.id);
  const revoked = await ctx.identity.revoke(user.id, "binding-1");
  return { admin, granted: granted.changed, otherRevoke: otherRevoke.changed, role: role.role, source: role.roleSource, revoked: revoked.changed, providers: (await ctx.identity.providers()).length };
}
export async function legacy(_, ctx) {
  const tables = await ctx.legacy.tables();
  const rows = await ctx.legacy.rows(tables[0]);
  return { tables, rows, key: await ctx.legacy.unseal(rows[0].api_key) };
}
export async function setup(_, ctx) {
  const r = await ctx.legacy.connection("11111111-2222-4333-8444-555555555555", "Old", { region: "old", key: "old-key" });
  return { message: "Recreated: " + r.created };
}
export async function sync(_, ctx) {
  await ctx.store.put("synced/" + ctx.connectionId, Date.now());
  return {};
}
export async function recover(_, ctx) {
  await ctx.store.put("recovered/" + ctx.connectionId, true);
  return {};
}
export async function ingest(args, ctx) {
  if (args.headers.authorization !== "Bearer hook-token") return { status: 401, body: { error: "no" } };
  await ctx.store.put("event/" + ctx.connectionId, JSON.parse(args.body));
  return { status: 202, body: { accepted: 1, url: ctx.hookUrl("events") } };
}
export const panel = (args) => ({ blocks: [{ type: "text", text: "Panel for " + (args.container ?? "page") + " on " + (args.environmentId ?? "-") }] });
export const targets = (_, ctx) => [{ id: "t-" + ctx.connection.region, name: "Change " + ctx.connection.region }];
export const exposure = (_, ctx) => ctx.connection.region === "eu"
  ? { workloads: { "env-1/web": { level: "authenticated", detail: "behind sign-in", source: "Edge" } }, incomplete: { "env-2": "stale" } }
  : { workloads: { "env-1/web": { level: "unauthenticated", detail: "public", source: "Edge" }, "env-1/db": { level: "secret-level" } } };
export function validate(args) { if (args.mode !== "block") throw new Error("Choose block"); return {}; }
export async function contain(args, ctx) { await ctx.store.put("contained/" + args.exceptionId, args.values); return {}; }
export async function release(args, ctx) { await ctx.store.delete("contained/" + args.exceptionId); return {}; }
`

// TestHostFunctions runs an API 3 plugin with two named connections:
// storage with compare-and-set, secrets, jobs with logs, alerts, audit,
// identity grants, legacy tables, schedules, start-up, hooks and every
// contribution adapter.
func TestHostFunctions(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	for _, s := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS role_source text NOT NULL DEFAULT 'default'`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status_changed_at timestamptz`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS offboarded_at timestamptz`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS privilege_epoch integer NOT NULL DEFAULT 0`,
		`CREATE TABLE IF NOT EXISTS auth_providers(id uuid PRIMARY KEY,name text NOT NULL,kind text NOT NULL,issuer text NOT NULL,client_id text NOT NULL DEFAULT '',secret text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT false)`,
		`CREATE TABLE IF NOT EXISTS auth_identities(id uuid PRIMARY KEY,user_id uuid NOT NULL,provider_id uuid NOT NULL,subject text NOT NULL,groups text[] NOT NULL DEFAULT '{}')`,
		`CREATE TABLE edge_connections(id text PRIMARY KEY,name text,api_key text)`,
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	var raised []Alert
	var resolved []string
	var mu sync.Mutex
	m.Host = Host{
		Raise: func(_ context.Context, plugin string, a Alert) error {
			mu.Lock()
			defer mu.Unlock()
			raised = append(raised, a)
			return nil
		},
		Resolve: func(_ context.Context, key, message string) error {
			mu.Lock()
			defer mu.Unlock()
			resolved = append(resolved, key+": "+message)
			return nil
		},
		SharedValue: func(_ context.Context, name string) (string, error) { return "value-of-" + name, nil },
		PublicURL:   func(context.Context) string { return "https://manage.example.com" },
		Legacy:      map[string]string{"dev.example.edge": "edge_"},
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(edgeManifest)}, "main.ts": {Data: []byte(edgeHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	// Two named connections.
	conns := map[string]string{}
	for _, region := range []string{"eu", "us"} {
		w := serve(t, m.saveNamedConnection, "POST", "/", NamedConnectionInput{Name: strings.ToUpper(region), Values: map[string]string{"region": region, "key": "k-" + region, "keyValue": "EDGE_KEY"}}, map[string]string{"id": p.ID})
		if w.Code != 200 {
			t.Fatalf("connection: %d %s", w.Code, w.Body)
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		conns[region] = out["id"].(string)
	}
	w := serve(t, m.listConnections, "GET", "/", nil, map[string]string{"id": p.ID})
	if !strings.Contains(w.Body.String(), `"saved":["key"]`) || strings.Contains(w.Body.String(), "k-eu") {
		t.Fatalf("secrets must stay hidden: %s", w.Body)
	}
	w = serve(t, m.testNamedConnection, "POST", "/", nil, map[string]string{"id": p.ID, "conn": conns["eu"]})
	if !strings.Contains(w.Body.String(), `"region":"eu"`) || !strings.Contains(w.Body.String(), `"key":"value-of-EDGE_KEY"`) {
		t.Fatalf("named connection test with a resolved shared value: %s", w.Body)
	}
	run := func(conn, handler string, args map[string]any) json.RawMessage {
		t.Helper()
		res, err := m.Run(withInvocation(ctx, invocation{Connection: conn, Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}}), p.ID, handler, args)
		if err != nil || res.Error != "" {
			t.Fatalf("%s: %v %s\n%s", handler, err, res.Error, res.Logs)
		}
		return res.Result
	}
	// Run without a connection must not pick one.
	if _, err := m.Run(ctx, p.ID, "ping", nil); err == nil || !strings.Contains(err.Error(), "Choose one of Edge's connections") {
		t.Fatalf("no connection: %v", err)
	}

	// Storage: compare-and-set, list, delete; per plugin, shared by connections.
	out := string(run(conns["eu"], "store", nil))
	for _, want := range []string{`"stale":"The stored value changed since it was read"`, `"second":2`, `"value":{"n":2}`, `"keys":["route/` + conns["eu"] + `"]`, `"gone":null`, `"caller":"` + admin.Username + `"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("store: want %s in %s", want, out)
		}
	}
	if out = string(run(conns["eu"], "secrets", nil)); out != `{"got":"s3cret","after":""}` {
		t.Fatalf("secrets: %s", out)
	}

	// A job: its log goes to the Execution.
	var log bytes.Buffer
	payload, _ := json.Marshal(jobPayload{Plugin: p.ID, Handler: "work", Args: map[string]any{"target": "shop"}, Connection: conns["us"]})
	if err := m.runJob(ctx, payload, &log); err != nil || !strings.Contains(log.String(), "working on shop") || !strings.Contains(log.String(), "Worked on shop") {
		t.Fatalf("job: %v %q", err, log.String())
	}

	// Alerts of declared types only, keyed apart.
	if out = string(run(conns["eu"], "alert", nil)); !strings.Contains(out, "a type the manifest declares") {
		t.Fatalf("undeclared alert type: %s", out)
	}
	if len(raised) != 1 || raised[0].Key != "plugin:dev.example.edge:site-1" || raised[0].Level != "warning" || len(resolved) != 1 || resolved[0] != "plugin:dev.example.edge:site-1: home is online" {
		t.Fatalf("alerts %+v %v", raised, resolved)
	}

	// Audit: the caller, or the service's actor as external.
	run(conns["eu"], "audit", nil)
	rows, _ := db.Query(ctx, `SELECT actor,action,outcome FROM audit WHERE action LIKE 'plugin.dev.example.edge.%' ORDER BY id`)
	entries := []string{}
	for rows.Next() {
		var a, b, c string
		rows.Scan(&a, &b, &c)
		entries = append(entries, a+" "+b+" "+c)
	}
	rows.Close()
	if strings.Join(entries, "|") != admin.Username+" plugin.dev.example.edge.resource.update success|Edge:alice@example.com plugin.dev.example.edge.resource.delete external" {
		t.Fatalf("audit %v", entries)
	}

	// Identity: never administrator; revokes only what the same owner granted.
	userID := platform.ID()
	db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'bob','x','viewer')`, userID)
	out = string(run(conns["eu"], "identity", map[string]any{"username": "bob"}))
	if out != `{"admin":"Plugins grant viewer or operator, never administrator","granted":true,"otherRevoke":false,"role":"operator","source":"plugin:dev.example.edge:binding-1","revoked":true,"providers":0}` {
		t.Fatalf("identity: %s", out)
	}

	// Legacy tables: only for official plugins.
	db.Exec(ctx, `INSERT INTO edge_connections VALUES('c1','Old',$1)`, m.Vault.Seal("old-key"))
	if res, _ := m.Run(withInvocation(ctx, invocation{Connection: conns["eu"]}), p.ID, "legacy", nil); !strings.Contains(res.Error, "kept nothing for this plugin") {
		t.Fatalf("legacy for a local plugin: %+v", res)
	}
	db.Exec(ctx, `UPDATE plugins SET tier='official' WHERE id=$1`, p.ID)
	if out = string(run(conns["eu"], "legacy", nil)); !strings.Contains(out, `"tables":["edge_connections"]`) || !strings.Contains(out, `"key":"old-key"`) {
		t.Fatalf("legacy: %s", out)
	}
	// The install step recreates old connections under their IDs, once; a
	// failing step leaves the plugin installed.
	var installLog bytes.Buffer
	m.afterInstall(ctx, b.Manifest, "admin", &installLog)
	m.afterInstall(ctx, b.Manifest, "admin", &installLog)
	if installLog.String() != "Recreated: true\nRecreated: false\n" {
		t.Fatalf("install step: %q", installLog.String())
	}
	if w := serve(t, m.testNamedConnection, "POST", "/", nil, map[string]string{"id": p.ID, "conn": "11111111-2222-4333-8444-555555555555"}); !strings.Contains(w.Body.String(), `"region":"old"`) {
		t.Fatalf("recreated connection: %s", w.Body)
	}
	db.Exec(ctx, `DELETE FROM plugin_connections WHERE id='11111111-2222-4333-8444-555555555555'`)
	db.Exec(ctx, `UPDATE plugins SET tier='local' WHERE id=$1`, p.ID)
	installLog.Reset()
	m.afterInstall(ctx, b.Manifest, "admin", &installLog)
	if !strings.Contains(installLog.String(), "The plugin's install step failed") || !strings.Contains(installLog.String(), "kept nothing for this plugin") {
		t.Fatalf("install step without legacy access: %q", installLog.String())
	}
	db.Exec(ctx, `UPDATE plugins SET tier='official' WHERE id=$1`, p.ID)

	// Schedules and start-up run per connection, once per interval.
	started := map[string]bool{}
	var running sync.Map
	m.backgroundTick(ctx, started, &running)
	deadline := time.Now().Add(30 * time.Second)
	for {
		var synced, recovered int
		db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE key LIKE 'synced/%'),count(*) FILTER (WHERE key LIKE 'recovered/%') FROM plugin_store`).Scan(&synced, &recovered)
		var runs int
		db.QueryRow(ctx, `SELECT count(*) FROM plugin_schedule_runs WHERE ok`).Scan(&runs)
		if synced == 2 && recovered == 2 && runs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background: synced %d recovered %d runs %d", synced, recovered, runs)
		}
		time.Sleep(200 * time.Millisecond)
	}
	var claimed int
	db.QueryRow(ctx, `SELECT count(*) FROM plugin_schedule_runs`).Scan(&claimed)
	m.backgroundTick(ctx, started, &running)
	var again time.Time
	db.QueryRow(ctx, `SELECT max(last_at) FROM plugin_schedule_runs`).Scan(&again)
	if claimed != 2 || time.Since(again) > time.Minute {
		t.Fatalf("schedule claims: %d", claimed)
	}

	// Hooks: public, authenticated by the connection's hook key and then by
	// the plugin, per connection.
	key, err := m.hookKey(ctx, p.ID, conns["us"])
	if err != nil {
		t.Fatal(err)
	}
	hook := func(token, conn, key string) (int, string) {
		w := serve(t, func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+token)
			m.hook(w, r)
		}, "POST", "/", []byte(`{"event":"access"}`), map[string]string{"plugin": p.ID, "hook": "events", "conn": conn, "key": key})
		return w.Code, w.Body.String()
	}
	if code, body := hook("hook-token", conns["us"], key); code != 202 || !strings.Contains(body, `"url":"https://manage.example.com/hooks/plugins/dev.example.edge/events/`+conns["us"]+`/`+key+`"`) {
		t.Fatalf("hook: %d %s", code, body)
	}
	if code, _ := hook("wrong", conns["us"], key); code != 401 {
		t.Fatalf("hook with a wrong token: %d", code)
	}
	if code, _ := hook("hook-token", conns["us"], strings.Repeat("0", len(key))); code != 404 {
		t.Fatalf("hook with a wrong key: %d", code)
	}
	if code, _ := hook("hook-token", conns["eu"], key); code != 404 {
		t.Fatalf("one connection's key must not open another's hook: %d", code)
	}
	if code, _ := hook("hook-token", "default", key); code != 404 {
		t.Fatalf("a plugin with named connections has no default hook: %d", code)
	}

	// Contributions.
	list, err := m.Contributions(ctx)
	if err != nil || len(list) != 4 {
		t.Fatalf("contributions %+v %v", list, err)
	}
	ws, incomplete, err := m.Exposure(ctx)
	if err != nil || ws["env-1/web"].Level != "unauthenticated" || incomplete["env-2"] != "stale" || len(ws) != 1 {
		t.Fatalf("exposure %+v %v %v", ws, incomplete, err)
	}
	targets, err := m.ProcedureTargets(ctx)
	if err != nil || len(targets) != 2 || targets[0].ID != conns["eu"]+"|t-eu" || targets[0].Name != "Change eu (EU)" || targets[0].Kind != "plugin:dev.example.edge:change" {
		t.Fatalf("targets %+v %v", targets, err)
	}
	prepared, err := m.PrepareProcedure(ctx, "plugin:dev.example.edge:change", targets[1].ID)
	if err != nil || prepared.Kind != "plugin.job" || !strings.Contains(string(prepared.Payload), `"target":"t-us"`) {
		t.Fatalf("prepare %+v %v", prepared, err)
	}
	spec, _ := json.Marshal(containmentSpec{Plugin: p.ID, Connection: conns["eu"], Values: map[string]any{"mode": "open"}})
	if err := m.ValidateContainment(ctx, spec); err == nil || !strings.Contains(err.Error(), "Choose block") {
		t.Fatalf("containment validation: %v", err)
	}
	spec, _ = json.Marshal(containmentSpec{Plugin: p.ID, Connection: conns["eu"], Values: map[string]any{"mode": "block"}})
	if err := m.ApplyContainment(ctx, "x1", spec, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if item, _ := m.StoreGet(ctx, p.ID, "contained/x1"); item == nil {
		t.Fatal("containment not applied")
	}
	if err := m.ReleaseContainment(ctx, "x1", "expired"); err != nil {
		t.Fatal(err)
	}
	if item, _ := m.StoreGet(ctx, p.ID, "contained/x1"); item != nil {
		t.Fatal("containment not released")
	}

	// Uninstalling removes storage, secrets and connections.
	serve(t, m.uninstall, "DELETE", "/", nil, map[string]string{"id": p.ID})
	var left int
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM plugin_store)+(SELECT count(*) FROM plugin_connections)+(SELECT count(*) FROM plugin_schedule_runs)`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows left after uninstalling", left)
	}
}
