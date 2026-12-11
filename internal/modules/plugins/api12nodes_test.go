package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// guardedNodesManifest has a Flow node whose power operation is guarded
// (API 12), and a guarded action that asks whether its person also holds
// another right (rights.holds).
const guardedNodesManifest = `{"id":"dev.example.twelve","name":"Twelve","version":"1.0.0","publisher":"Example","summary":"API 12 guarded nodes fixture","category":"cloud","license":"MIT","api":12,
 "connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true},
   {"id":"allowPower","label":"Allow Power Actions","type":"boolean"},{"id":"allowSchedules","label":"Allow Schedules","type":"boolean"}]},
 "egress":["{url}"],
 "rights":[{"id":"power","label":"Power"},{"id":"schedules","label":"Schedules"}],
 "handlers":{
  "powerNode":{"file":"main.ts","export":"powerNode","mode":"node"},
  "runSchedule":{"file":"main.ts","export":"runSchedule","mode":"write","right":"schedules","enabledBy":"allowSchedules","change":true},
  "peek":{"file":"main.ts","export":"peek","mode":"read"}},
 "nodes":[{"id":"server","title":"Game Server","credentials":[{"name":"panel","types":["connection"],"required":true}],
   "operations":[{"id":"power","title":"Power","action":"infra","handler":"powerNode","right":"power","enabledBy":"allowPower","change":true}]}]}`

const guardedNodesHandlers = `
export function powerNode(args) { return { items: [{ json: { done: true } }] }; }
export async function runSchedule(args, ctx) { return { message: "power " + (await ctx.rights.holds("power")) }; }
export async function peek(args, ctx) { try { return { held: await ctx.rights.holds("power") }; } catch (e) { return { refused: e.message }; } }`

// TestAPI12NodeGuards tries to get past each guard of a guarded Flow node
// operation, which Core checks for the run's owner when the handler runs:
// the switch, the right, a freeze and a Credential in place of the
// connection; and rights.holds outside a guarded call or for a right the
// plugin did not declare.
func TestAPI12NodeGuards(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS expires_at timestamptz`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, admin.ID, admin.Username, admin.Role); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	held := map[string]bool{}
	m.Host.HoldsRight = func(_ context.Context, userID, right string) bool {
		mu.Lock()
		defer mu.Unlock()
		return held[userID+" "+right]
	}
	frozen := false
	var asked []string
	m.Host.ChangeGate = func(cctx context.Context, u platform.User, kind, label string, _ []string) error {
		mu.Lock()
		defer mu.Unlock()
		// A Flow's change is an automation's, so a freeze on automatic
		// changes holds it too.
		if strings.HasSuffix(kind, ".server.power") && platform.ChangeOrigin(cctx) != platform.OriginAutomation {
			return errors.New("asked as " + platform.ChangeOrigin(cctx))
		}
		asked = append(asked, u.Username+" "+kind)
		if frozen {
			return errors.New("a freeze is on until Monday")
		}
		return nil
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(guardedNodesManifest)}, "main.ts": {Data: []byte(guardedNodesHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	conn := func(name string, values map[string]string) string {
		t.Helper()
		raw, _ := json.Marshal(NamedConnectionInput{Name: name, Values: values})
		r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, admin))
		r.SetPathValue("id", p.ID)
		w := httptest.NewRecorder()
		m.saveNamedConnection(w, r)
		var saved struct{ ID string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
			t.Fatalf("connection %s: %d %s", name, w.Code, w.Body)
		}
		return saved.ID
	}
	off := conn("Off", map[string]string{"url": "https://off.example.invalid"})
	on := conn("On", map[string]string{"url": "https://on.example.invalid", "allowPower": "true", "allowSchedules": "true"})
	grant := func(right string, on bool) {
		mu.Lock()
		held[admin.ID+" plugin:"+p.ID+":"+right] = on
		mu.Unlock()
	}
	access := func(connection string) NodeAccess {
		return NodeAccess{UserID: admin.ID, Plugin: p.ID, Connection: connection, Action: "infra", Flow: "f", Node: "n", Run: "r"}
	}
	run := func(a NodeAccess) error {
		_, err := m.RunNode(ctx, a, "powerNode", map[string]any{"items": []any{}})
		return err
	}
	expect := func(err error, text string) {
		t.Helper()
		if text == "" && err != nil || text != "" && (err == nil || !strings.Contains(err.Error(), text)) {
			t.Fatalf("want %q, got %v", text, err)
		}
	}

	// The switch, even for an administrator who holds the right.
	grant("power", true)
	expect(run(access(off)), "Allow Power Actions")
	expect(m.GuardNode(ctx, access(off), "server", "power"), "Allow Power Actions")
	// The right, for the run's owner.
	grant("power", false)
	expect(run(access(on)), "needs the Power right")
	grant("power", true)
	expect(run(access(on)), "")
	// A freeze; the calendar heard the node and operation.
	frozen = true
	expect(run(access(on)), "freeze is on")
	frozen = false
	if last := asked[len(asked)-1]; last != "admin plugin."+p.ID+".server.power" {
		t.Fatalf("change gate: %q", last)
	}
	// A workspace Credential in place of the connection.
	a := access("")
	a.Credential = &credentials.Use{Credential: "c1"}
	expect(run(a), "only with the plugin's connection")

	// rights.holds: inside a guarded call, for a declared right.
	call := func(handler string) string {
		raw, _ := json.Marshal(CallInput{Connection: on})
		r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, admin))
		r.SetPathValue("id", p.ID)
		r.SetPathValue("handler", handler)
		w := httptest.NewRecorder()
		m.call(w, r)
		return w.Body.String()
	}
	grant("schedules", true)
	grant("power", false)
	if out := call("runSchedule"); !strings.Contains(out, "power false") {
		t.Fatalf("rights.holds without the right: %s", out)
	}
	grant("power", true)
	if out := call("runSchedule"); !strings.Contains(out, "power true") {
		t.Fatalf("rights.holds with the right: %s", out)
	}
	// A read handler is no guarded call, so it learns nothing.
	if out := call("peek"); !strings.Contains(out, "guarded actions a person calls") {
		t.Fatalf("rights.holds from a read: %s", out)
	}
}
