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

	"github.com/coder/websocket"
)

// The open handler names what it was run with, then fails, so the reason a
// console closes with shows whose scope and role it had.
const tenantConsoleCode = `
export const see = (i, ctx) => ctx.scope?.id ?? "";
export const scopes = () => [{ id: "7", name: "alpha" }, { id: "8", name: "bravo" }];
export const open = (i, ctx) => { throw new Error("opened " + [ctx.scope?.id, ctx.tenant?.slug, ctx.tenant?.role, i.server].join(" ")); };
`

// TestTenantConsoles watches a scoped plugin's console from inside a
// tenant: who may ask, whose scope the open handler gets, that nothing can
// be typed, and that it ends when what allowed it does.
func TestTenantConsoles(t *testing.T) {
	deno := os.Getenv("WMI_TEST_DENO")
	if deno == "" {
		deno, _ = exec.LookPath("deno")
	}
	if deno == "" {
		t.Skip("Deno required (set WMI_TEST_DENO)")
	}
	f, alphaID, bravoID, ann, ben := ownServersFixture(t, "tenantconsoles")
	f.app.Plugins.Deno = func() string { return deno }
	h := func(export string, role any) map[string]any {
		out := map[string]any{"file": "h.ts", "export": export, "mode": "read"}
		if role != nil {
			out["tenantRole"] = role
		}
		return out
	}
	f.putPlugin(map[string]any{"id": "test.games", "name": "Games", "version": "1.0.0", "publisher": "Test", "summary": "Test", "category": "cloud", "license": "MIT", "api": 24,
		"tenancy": map[string]any{"mode": "scoped"}, "egress": []string{"{url}"},
		"connection": map[string]any{"multiple": true, "scopes": map[string]any{"label": "Owners", "source": "scopes"}, "fields": []any{
			map[string]any{"id": "url", "label": "Address", "type": "url", "required": true}, map[string]any{"id": "watch", "label": "Watch", "type": "boolean"}, map[string]any{"id": "type", "label": "Type", "type": "boolean"}}},
		"rights":   []any{map[string]any{"id": "watch", "label": "Watch", "description": "Watch"}, map[string]any{"id": "type", "label": "Type", "description": "Type"}},
		"handlers": map[string]any{"see": h("see", "viewer"), "open": h("open", nil), "scopes": h("scopes", nil)},
		"consoles": []any{
			map[string]any{"id": "server", "label": "Console", "open": "open", "right": "watch", "enabledBy": "watch", "tenantRole": "operator", "audit": []string{"server"}, "input": map[string]any{"right": "type", "enabledBy": "type"}},
			map[string]any{"id": "staff", "label": "Staff Console", "open": "open", "right": "watch", "enabledBy": "watch"}},
		"page": map[string]any{"title": "Games", "tabs": []any{map[string]any{"id": "mine", "label": "Mine", "tenantsOnly": true, "sections": []any{
			map[string]any{"type": "console", "console": "server"}, map[string]any{"type": "console", "console": "staff"}}}}},
	}, tenantConsoleCode)
	db := f.app.Plugins.DB
	var c struct{ ID string }
	values := map[string]any{"url": "https://panel.example.com", "watch": "true", "type": "true"}
	f.decode(f.expect(f.admin, "POST", "/api/plugins/test.games/connections", map[string]any{"name": "Main", "values": values}, nil, 200, ""), &c)
	if _, err := db.Exec(f.ctx, `INSERT INTO plugin_scopes(plugin,connection,scope,name) VALUES('test.games',$1,'7','alpha'),('test.games',$1,'8','bravo') ON CONFLICT DO NOTHING`, c.ID); err != nil {
		t.Fatal(err)
	}
	give := func(id int64, on bool, scopes ...string) {
		t.Helper()
		out := []any{}
		for _, s := range scopes {
			out = append(out, map[string]any{"connection": c.ID, "scope": s})
		}
		f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/plugins/test.games", id), map[string]any{"on": on, "scopes": out}, nil, 200, "")
	}
	give(alphaID, true, "7")
	give(bravoID, true, "8")
	vera, olaf := f.join(ann, "viewer", "vera"), f.join(ann, "operator", "olaf")

	// The page has the console its role may watch, without what guards it.
	var seen struct {
		Manifest struct {
			Consoles []map[string]any
			Page     struct{ Tabs []struct{ Sections []any } }
		}
	}
	f.decode(f.expect(olaf, "GET", "/api/tenant/plugins/test.games", nil, nil, 200, ""), &seen)
	if len(seen.Manifest.Consoles) != 1 || seen.Manifest.Consoles[0]["input"] != nil || seen.Manifest.Consoles[0]["enabledBy"] != "" || len(seen.Manifest.Page.Tabs[0].Sections) != 1 {
		t.Fatalf("an operator's consoles: %+v", seen.Manifest)
	}
	seen.Manifest.Consoles, seen.Manifest.Page.Tabs = nil, nil
	f.decode(f.expect(vera, "GET", "/api/tenant/plugins/test.games", nil, nil, 200, ""), &seen)
	if len(seen.Manifest.Consoles) != 0 || len(seen.Manifest.Page.Tabs) != 0 {
		t.Fatalf("a viewer's consoles: %+v", seen.Manifest)
	}

	const base = "/api/tenant/plugins/test.games/consoles/"
	mine := map[string]any{"connection": c.ID + "~7", "args": map[string]any{"server": "s1"}}
	f.says(vera, "POST", base+"server/tickets", mine, 403, "Your role in this tenant")
	f.says(olaf, "POST", base+"staff/tickets", mine, 404, "offers tenants no console")
	for _, other := range []string{c.ID + "~8", c.ID, ""} {
		f.says(olaf, "POST", base+"server/tickets", map[string]any{"connection": other}, 404, "There is no such connection")
	}
	f.expect(olaf, "POST", "/api/plugins/test.games/consoles/server/tickets", mine, nil, 404, "")
	ticket := func(who *http.Client) string {
		t.Helper()
		var tk struct {
			Path  string
			Input bool
		}
		f.decode(f.expect(who, "POST", base+"server/tickets", mine, nil, 201, ""), &tk)
		if tk.Input || !strings.HasPrefix(tk.Path, base+"server/socket/") {
			t.Fatalf("ticket: %+v", tk)
		}
		return tk.Path
	}
	// dial opens a ticket's socket: the close reason, or the status refused with.
	dial := func(who *http.Client, path string) (string, int) {
		t.Helper()
		ctx, stop := context.WithTimeout(f.ctx, 40*time.Second)
		defer stop()
		ws, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.srv.URL, "http")+path, &websocket.DialOptions{HTTPClient: who, HTTPHeader: http.Header{"Origin": {f.srv.URL}}, Subprotocols: []string{"wmi.plugin-console.v1"}})
		if err != nil {
			if res == nil {
				t.Fatal(err)
			}
			return "", res.StatusCode
		}
		defer ws.CloseNow()
		_, raw, err := ws.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var frame struct{ Type, Message string }
		_ = json.Unmarshal(raw, &frame)
		return frame.Type + ": " + frame.Message, 101
	}
	path := ticket(olaf)
	if _, status := dial(ann, path); status != 404 {
		t.Fatalf("another member's ticket: %d", status)
	}
	path = ticket(olaf)
	if said, _ := dial(olaf, path); !strings.Contains(said, "opened 7 alpha operator s1") {
		t.Fatalf("the open handler ran as %q", said)
	}
	if _, status := dial(olaf, path); status != 404 {
		t.Fatalf("a used ticket: %d", status)
	}
	var where int64
	if err := db.QueryRow(f.ctx, `SELECT tenant_id FROM audit WHERE action='plugin.console.open' AND resource LIKE 'test.games/console:server%s1%' AND tenant_id<>1`).Scan(&where); err != nil || where != alphaID {
		t.Fatalf("the console's audit entry is tenant %d's, %v", where, err)
	}
	// A ticket is no use once the scope, or the plugin, is taken back.
	path = ticket(olaf)
	give(alphaID, true)
	if _, status := dial(olaf, path); status != 404 {
		t.Fatalf("a console of a scope taken back: %d", status)
	}
	give(alphaID, true, "7")
	path = ticket(olaf)
	give(alphaID, false)
	if _, status := dial(olaf, path); status != 404 {
		t.Fatalf("a console of a plugin turned off: %d", status)
	}
	give(alphaID, true, "7")
	// The connection's switch holds for tenants too.
	values["watch"] = "false"
	f.expect(f.admin, "PUT", "/api/plugins/test.games/connections/"+c.ID, map[string]any{"name": "Main", "values": values, "revision": 1}, nil, 200, "")
	f.says(olaf, "POST", base+"server/tickets", mine, 403, "turned off for tenants")
	f.expect(ben, "POST", base+"server/tickets", mine, nil, 404, "")
}
