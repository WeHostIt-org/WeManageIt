package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/pluginkit"
)

// tenantPluginCode answers with what a run can see, keep and reach.
const tenantPluginCode = `
export const see = (_i, ctx) => ({ tenant: ctx.tenant, scope: ctx.scope, caller: ctx.caller, connection: ctx.connection, workspace: ctx.workspace, hook: ctx.hookUrl("x") });
export const keep = async (i, ctx) => { if (i.value) await ctx.store.put("k", i.value); return (await ctx.store.get("k"))?.value ?? null; };
export const keepSecret = async (i, ctx) => { if (i.value) await ctx.secrets.put("s", i.value); return await ctx.secrets.get("s"); };
export const say = async (_i, ctx) => { await ctx.audit({ action: "said", target: "it" }); return true; };
export const page = async (_i, ctx) => { await ctx.alerts.raise({ key: "x", title: "x" }); return true; };
export const flows = async (_i, ctx) => (await ctx.wmi.listFlows()).map((f) => f.name).join();
export const make = async (i, ctx) => (await ctx.wmi.createFlow({}, i.flow)).name;
export const reach = async (_i, ctx) => (await fetch(ctx.connection.url)).status;
export const tick = async (_i, ctx) => { await ctx.store.put("tick", { tenant: ctx.tenant.slug, caller: ctx.caller, wmi: Object.keys(ctx.wmi).length }); };
export const secret = () => "never";
`

// putPlugin installs a plugin as the Marketplace would.
func (f tenancyFixture) putPlugin(manifest map[string]any, code string) {
	f.t.Helper()
	raw, _ := json.Marshal(manifest)
	packed, err := (&pluginkit.Bundle{Files: map[string][]byte{"plugin.json": raw, "h.ts": []byte(code)}}).Pack()
	if err != nil {
		f.t.Fatal(err)
	}
	b, err := pluginkit.Read(packed)
	if err != nil {
		f.t.Fatal(err)
	}
	kept, _ := json.Marshal(b.Manifest)
	if _, err := f.app.Plugins.DB.Exec(f.ctx, `INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES($1,$2,'community','test','Test',$3,$4,$5,$6,$7)`,
		b.Manifest.ID, b.Manifest.Version, kept, b.Manifest.Digest(), packed, pluginkit.SHA256(packed), "admin"); err != nil {
		f.t.Fatal(err)
	}
}

// says is expect for an answer whose message holds part.
func (f tenancyFixture) says(c *http.Client, method, path string, body any, status int, part string) {
	f.t.Helper()
	if raw := f.expect(c, method, path, body, nil, status, ""); !strings.Contains(string(raw), part) {
		f.t.Fatalf("%s %s: %s, want %q", method, path, raw, part)
	}
}

func tenantManifest(id, mode string) map[string]any {
	h := func(export, mode, role string) map[string]any {
		out := map[string]any{"file": "h.ts", "export": export, "mode": mode}
		if role != "" {
			out["tenantRole"] = role
		}
		return out
	}
	conn := map[string]any{"multiple": true, "fields": []any{
		map[string]any{"id": "url", "label": "Address", "type": "url", "required": true},
		map[string]any{"id": "key", "label": "Key", "type": "secret"},
	}}
	if mode == "scoped" {
		conn["scopes"] = map[string]any{"label": "Zones", "source": "scopes"}
	}
	return map[string]any{"id": id, "name": strings.ToUpper(mode[:1]) + mode[1:], "version": "1.0.0", "publisher": "Test", "summary": "Test", "category": "cloud", "license": "MIT", "api": 24,
		"tenancy": map[string]any{"mode": mode}, "connection": conn, "egress": []string{"{url}"}, "host": []string{"audit", "alerts"},
		"permissions": map[string]any{"operations": []string{"listFlows", "createFlow"}},
		"handlers": map[string]any{"see": h("see", "read", "viewer"), "keep": h("keep", "write", "operator"), "keepSecret": h("keepSecret", "write", "admin"), "say": h("say", "write", "operator"),
			"page": h("page", "write", "operator"), "flows": h("flows", "read", "viewer"), "make": h("make", "write", "operator"), "makeReading": h("make", "read", "viewer"), "reach": h("reach", "read", "viewer"),
			"tick": h("tick", "read", "admin"), "secret": h("secret", "read", ""), "scopes": h("secret", "read", "")},
		"schedules": []any{map[string]any{"handler": "tick", "every": "1h"}},
		"page": map[string]any{"title": "P", "tabs": []any{
			map[string]any{"id": "a", "label": "A", "sections": []any{map[string]any{"type": "facts", "title": "See", "source": "see", "items": []any{map[string]any{"key": "tenant", "label": "Tenant"}}}}},
			map[string]any{"id": "b", "label": "B", "sections": []any{map[string]any{"type": "facts", "title": "Never", "source": "secret", "items": []any{map[string]any{"key": "x", "label": "X"}}}}},
		}},
	}
}

// TestTenantPlugins runs plugins inside tenants end to end: who turns one
// on, whose connection, storage and secrets a run has, what its token may
// call, and that nothing of one tenant reaches another or the platform.
func TestTenantPlugins(t *testing.T) {
	deno := os.Getenv("WMI_TEST_DENO")
	if deno == "" {
		deno, _ = exec.LookPath("deno")
	}
	if deno == "" {
		t.Skip("Deno required (set WMI_TEST_DENO)")
	}
	f, alphaID, bravoID, ann, ben := ownServersFixture(t, "tenantplugins")
	f.app.Plugins.Deno = func() string { return deno }
	f.app.Actions.APIBase = f.srv.URL
	f.putPlugin(tenantManifest("test.own", "instanced"), tenantPluginCode)
	f.putPlugin(tenantManifest("test.shared", "scoped"), tenantPluginCode)
	db := f.app.Plugins.DB
	own, shared := "/api/tenant/plugins/test.own", "/api/tenant/plugins/test.shared"
	turn := func(id int64, plugin string, in map[string]any, status int, message string) {
		t.Helper()
		f.says(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/plugins/%s", id, plugin), in, status, message)
	}
	call := func(c *http.Client, base, conn, handler string, args map[string]any) (out struct {
		Result any
		Error  string
	}) {
		t.Helper()
		f.decode(f.expect(c, "POST", base+"/call/"+handler, map[string]any{"connection": conn, "args": args}, nil, 200, ""), &out)
		return out
	}
	vera := f.join(ann, "viewer", "vera")
	olaf := f.join(ann, "operator", "olaf")

	// Off for everyone until an administrator turns it on, for one tenant.
	f.says(ann, "GET", own, nil, 404, "Your tenant has no such plugin")
	f.expect(ann, "GET", fmt.Sprintf("/api/tenants/%d/plugins", alphaID), nil, nil, 404, "")
	f.expect(ann, "PUT", fmt.Sprintf("/api/tenants/%d/plugins/test.own", alphaID), map[string]any{"on": true}, nil, 404, "")
	turn(alphaID, "test.own", map[string]any{"on": true}, 200, "")
	turn(alphaID, "test.own", map[string]any{"on": true, "scopes": []any{map[string]any{"connection": "c", "scope": "s"}}}, 400, "")
	turn(999, "test.own", map[string]any{"on": true}, 404, "")
	turn(1, "test.own", map[string]any{"on": true}, 404, "")
	f.expect(ben, "GET", own, nil, nil, 404, "")
	turn(bravoID, "test.own", map[string]any{"on": true}, 200, "")

	// The manifest a member gets has what their role can use.
	var seen struct{ Manifest pluginkit.Manifest }
	f.decode(f.expect(vera, "GET", own, nil, nil, 200, ""), &seen)
	if len(seen.Manifest.Connection.Fields) != 0 || seen.Manifest.Handlers["see"].Mode != "read" || seen.Manifest.Handlers["keep"].Mode != "" || seen.Manifest.Handlers["secret"].Mode != "" || len(seen.Manifest.Page.Tabs) != 1 {
		t.Fatalf("a viewer's manifest: %+v", seen.Manifest)
	}

	// Connections: Owners and Admins only, public addresses the tenant may
	// reach, nothing named of the platform's.
	conn := map[string]any{"name": "Mine", "values": map[string]any{"url": "https://api.example.com", "key": "alpha-key"}, "revision": 0}
	with := func(url, key string) map[string]any {
		return map[string]any{"name": "Bad", "values": map[string]any{"url": url, "key": key}, "revision": 0}
	}
	f.expect(olaf, "POST", own+"/connections", conn, nil, 403, "")
	f.says(ann, "POST", own+"/connections", with("http://127.0.0.1:1", ""), 400, "public addresses only")
	f.says(ann, "POST", own+"/connections", with("http://10.0.0.5", ""), 400, "public addresses only")
	f.says(ann, "POST", own+"/connections", with("https://api.example.com", "bao://secret/x#y"), 400, "references are for the platform")
	f.limits(alphaID, map[string]any{"egressHosts": []string{"*.example.com"}})
	f.says(ann, "POST", own+"/connections", with("https://elsewhere.test", ""), 400, "may not reach")
	var a, b struct{ ID string }
	f.decode(f.expect(ann, "POST", own+"/connections", conn, nil, 200, ""), &a)
	conn["values"] = map[string]any{"url": "https://bravo.example.org", "key": "bravo-key"}
	f.decode(f.expect(ben, "POST", own+"/connections", conn, nil, 200, ""), &b)
	var list []struct {
		ID     string
		Values map[string]string
		Saved  []string
	}
	list = nil
	f.decode(f.expect(ann, "GET", own+"/connections", nil, nil, 200, ""), &list)
	if len(list) != 1 || list[0].ID != a.ID || list[0].Values["key"] != "" || len(list[0].Saved) != 1 || list[0].Values["url"] == "" {
		t.Fatalf("ann's connections: %+v", list)
	}
	list = nil
	f.decode(f.expect(olaf, "GET", own+"/connections", nil, nil, 200, ""), &list)
	if len(list) != 1 || len(list[0].Values) != 0 {
		t.Fatalf("an operator reads a connection's values: %+v", list)
	}
	conn["revision"] = 1
	f.expect(ann, "PUT", own+"/connections/"+b.ID, conn, nil, 404, "")
	f.expect(ann, "DELETE", own+"/connections/"+b.ID, nil, nil, 404, "")
	f.expect(ann, "POST", own+"/connections/"+b.ID+"/test", nil, nil, 404, "")
	f.expect(ann, "POST", own+"/call/see", map[string]any{"connection": b.ID}, nil, 404, "")
	// The platform's side never meets a tenant's connection.
	list = nil
	f.decode(f.expect(f.admin, "GET", "/api/plugins/test.own/connections", nil, nil, 200, ""), &list)
	if len(list) != 0 {
		t.Fatalf("the platform lists a tenant's connection: %+v", list)
	}
	var sealed string
	if err := db.QueryRow(f.ctx, `SELECT connection FROM plugin_tenant_connections WHERE id::text=$1`, a.ID).Scan(&sealed); err != nil || strings.Contains(sealed, "alpha-key") || sealed == "" {
		t.Fatalf("stored connection %q, %v", sealed, err)
	}

	// A run knows its tenant and person, and nothing of the platform's.
	r := call(vera, own, a.ID, "see", nil)
	got, _ := r.Result.(map[string]any)
	inside, _ := got["tenant"].(map[string]any)
	caller, _ := got["caller"].(map[string]any)
	if r.Error != "" || inside["slug"] != "alpha" || inside["role"] != "viewer" || caller["role"] != "viewer" || got["workspace"] != nil || got["hook"] != "" {
		t.Fatalf("a run sees %+v (%s)", got, r.Error)
	}
	f.says(vera, "POST", own+"/call/keep", map[string]any{"connection": a.ID}, 403, "Your role in this tenant")
	f.says(ann, "POST", own+"/call/secret", map[string]any{"connection": a.ID}, 404, "offers tenants no")
	// Storage and secrets are the tenant's.
	if r := call(olaf, own, a.ID, "keep", map[string]any{"value": "alpha"}); r.Result != "alpha" {
		t.Fatalf("keep: %+v", r)
	}
	// The change is in the tenant's own Activity, and in the platform's.
	var trails []int64
	if err := db.QueryRow(f.ctx, `SELECT array_agg(tenant_id ORDER BY tenant_id) FROM audit WHERE action='plugin.call' AND resource LIKE 'test.own%keep%'`).Scan(&trails); err != nil || len(trails) != 2 || trails[0] != 1 || trails[1] != alphaID {
		t.Fatalf("a tenant's plugin call is in the trails of %v, %v", trails, err)
	}
	if r := call(ben, own, b.ID, "keep", nil); r.Error != "" || r.Result != nil {
		t.Fatalf("bravo reads alpha's storage: %+v", r)
	}
	if r := call(ann, own, a.ID, "keepSecret", map[string]any{"value": "hush"}); r.Result != "hush" {
		t.Fatalf("keepSecret: %+v", r)
	}
	if r := call(ben, own, b.ID, "keepSecret", nil); r.Error != "" || r.Result != "" && r.Result != nil {
		t.Fatalf("bravo reads alpha's secret: %+v", r)
	}
	var leaked int
	if err := db.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM plugin_store)+(SELECT count(*) FROM plugin_secrets)+(SELECT count(*) FROM plugin_tenant_secrets WHERE value LIKE '%hush%')`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("a tenant's data in the platform's storage, or readable: %d, %v", leaked, err)
	}
	// Host functions of the platform's are refused; the audit is the tenant's.
	if r := call(olaf, own, a.ID, "page", nil); !strings.Contains(r.Error, "not available in a tenant") {
		t.Fatalf("alerts.raise in a tenant: %+v", r)
	}
	if r := call(olaf, own, a.ID, "say", nil); r.Error != "" {
		t.Fatalf("audit in a tenant: %+v", r)
	}
	var where int64
	if err := db.QueryRow(f.ctx, `SELECT tenant_id FROM audit WHERE action='plugin.test.own.said'`).Scan(&where); err != nil || where != alphaID {
		t.Fatalf("the plugin's audit entry is tenant %d's, %v", where, err)
	}
	// Its token acts in the tenant, and only for what the plugin declares.
	// A read handler's token only reads, whoever calls.
	graph := flowGraph(flowNode("go", "trigger.manual", nil))
	f.saveFlow(ben, "bravo flow", graph)
	made := map[string]any{"flow": map[string]any{"name": "alpha flow", "kind": "graph", "graph": graph}}
	if r := call(ann, own, a.ID, "makeReading", made); !strings.Contains(r.Error, "createFlow") {
		t.Fatalf("a read handler changed WeManageIt: %+v", r)
	}
	if r := call(olaf, own, a.ID, "make", made); r.Result != "alpha flow" {
		t.Fatalf("ctx.wmi as an Operator: %+v", r)
	}
	if r := call(vera, own, a.ID, "flows", nil); r.Result != "alpha flow" {
		t.Fatalf("ctx.wmi in a tenant: %+v", r)
	}
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alphaID), map[string]any{"withheld": []string{"tenant/flows"}}, nil, 200, "")
	if r := call(vera, own, a.ID, "flows", nil); !strings.Contains(r.Error, "listFlows") {
		t.Fatalf("a plugin opens a withheld section: %+v", r)
	}
	// A run reaches no private address, even when the name is allowed later.
	f.limits(alphaID, map[string]any{"egressHosts": []string{"only.example.net"}})
	if r := call(ann, own, a.ID, "reach", nil); !strings.Contains(r.Error, "may not reach") {
		t.Fatalf("a run past the tenant's addresses: %+v", r)
	}
	f.limits(alphaID, map[string]any{"egressHosts": []string{}})

	// Schedules run for every tenant's own connection while it is on, for
	// nobody: no caller and no operations.
	turn(bravoID, "test.own", map[string]any{"on": false}, 200, "")
	bg, stop := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { defer close(done); f.app.Plugins.RunBackground(bg) }()
	var ticked string
	for i := 0; i < 100 && ticked == ""; i++ {
		_ = db.QueryRow(f.ctx, `SELECT COALESCE(string_agg(tenant_id||' '||value::text,';'),'') FROM plugin_tenant_store WHERE key='tick'`).Scan(&ticked)
		time.Sleep(200 * time.Millisecond)
	}
	stop()
	<-done
	if ticked != fmt.Sprintf(`%d {"wmi": 0, "caller": null, "tenant": "alpha"}`, alphaID) {
		t.Fatalf("the schedule kept %q", ticked)
	}
	var runs []any
	f.decode(f.expect(f.admin, "GET", "/api/plugins/test.own/schedules", nil, nil, 200, ""), &runs)
	if len(runs) != 0 {
		t.Fatalf("the platform lists a tenant's schedule runs: %v", runs)
	}
	turn(bravoID, "test.own", map[string]any{"on": true}, 200, "")

	// Scoped: the platform's connection, and only the scopes given.
	var c struct{ ID string }
	f.decode(f.expect(f.admin, "POST", "/api/plugins/test.shared/connections", map[string]any{"name": "Main", "values": map[string]any{"url": "https://api.example.com", "key": "platform-key"}}, nil, 200, ""), &c)
	if _, err := db.Exec(f.ctx, `INSERT INTO plugin_scopes(plugin,connection,scope,name) VALUES('test.shared',$1,'z1','alpha.example'),('test.shared',$1,'z2','bravo.example'),('test.shared',$1,'z3','nobody.example')`, c.ID); err != nil {
		t.Fatal(err)
	}
	give := func(scopes ...string) map[string]any {
		out := []any{}
		for _, s := range scopes {
			out = append(out, map[string]any{"connection": c.ID, "scope": s})
		}
		return map[string]any{"on": true, "scopes": out}
	}
	turn(alphaID, "test.shared", give("z1"), 200, "")
	turn(bravoID, "test.shared", give("z1", "z2"), 409, "another tenant or a workspace has it")
	turn(bravoID, "test.shared", give("z2"), 200, "")
	turn(alphaID, "test.shared", give("z1", "z9"), 409, "")
	list = nil
	f.decode(f.expect(ann, "GET", shared+"/connections", nil, nil, 200, ""), &list)
	if len(list) != 1 || list[0].ID != c.ID+"~z1" || len(list[0].Values) != 0 {
		t.Fatalf("alpha's scopes: %+v", list)
	}
	r = call(ann, shared, c.ID+"~z1", "see", nil)
	got, _ = r.Result.(map[string]any)
	scope, _ := got["scope"].(map[string]any)
	if r.Error != "" || scope["id"] != "z1" {
		t.Fatalf("a scoped run: %+v", r)
	}
	for _, other := range []string{c.ID + "~z2", c.ID + "~z3", c.ID, ""} {
		f.says(ann, "POST", shared+"/call/see", map[string]any{"connection": other}, 404, "There is no such connection")
	}
	f.says(ann, "POST", shared+"/connections", conn, 400, "your provider's connection")

	// Suspended: pages still read, nothing changes.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/suspend", alphaID), map[string]any{"reason": "overdue for a month"}, nil, 200, "")
	if r := call(ann, own, a.ID, "see", nil); r.Error != "" {
		t.Fatalf("reading while suspended: %+v", r)
	}
	f.says(ann, "POST", own+"/call/keep", map[string]any{"connection": a.ID}, 403, "suspended")
	f.expect(ann, "DELETE", own+"/connections/"+a.ID, nil, nil, 403, "")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/resume", alphaID), nil, nil, 200, "")

	// Off again: what the tenant kept waits, and nothing runs.
	turn(alphaID, "test.own", map[string]any{"on": false}, 200, "")
	f.expect(ann, "POST", own+"/call/see", map[string]any{"connection": a.ID}, nil, 404, "")
	turn(alphaID, "test.own", map[string]any{"on": true}, 200, "")
	if r := call(olaf, own, a.ID, "keep", nil); r.Result != "alpha" {
		t.Fatalf("storage after turning it off and on: %+v", r)
	}
	f.expect(ann, "DELETE", own+"/connections/"+a.ID, nil, nil, 200, "")
}
