package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

const deployNodesManifest = `{"id":"dev.example.deploys","name":"Deploys","version":"1.0.0","publisher":"Example","summary":"API 24 node servers fixture","category":"cloud","license":"MIT","api":24,
 "connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true},{"id":"allow","label":"Allow","type":"boolean"}]},
 "egress":["{url}"],"host":["containers"],
 "rights":[{"id":"flows","label":"Flows"}],
 "handlers":{"guarded":{"file":"main.ts","export":"run","mode":"node"},"plain":{"file":"main.ts","export":"run","mode":"node"}},
 "nodes":[{"id":"server","title":"Server","credentials":[{"name":"c","types":["connection"],"required":true}],
   "operations":[{"id":"connect","title":"Connect","action":"infra","handler":"guarded","right":"flows","enabledBy":"allow","change":true},
    {"id":"plain","title":"Plain","action":"infra","handler":"plain"}]}]}`

const deployNodesHandlers = `
export async function run(args, ctx) {
  const out = [];
  for (const env of ["named", "other"]) {
    try { await ctx.containers.deploy(env, { name: "c", image: "i" }); out.push(env + " ok"); } catch (e) { out.push(env + " " + e.message); }
  }
  return { items: [{ json: { out } }] };
}`

// TestAPI24NodeServers: a guarded node operation, which waits for an
// Approval naming its parameters, may deploy to the server its item names
// and to no other; an operation without the guards may not at all.
func TestAPI24NodeServers(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	for _, q := range []string{`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`, `ALTER TABLE users ADD COLUMN IF NOT EXISTS expires_at timestamptz`} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, admin.ID, admin.Username, admin.Role); err != nil {
		t.Fatal(err)
	}
	m.Host.HoldsRight = func(context.Context, string, string) bool { return true }
	m.Host.ChangeGate = func(context.Context, platform.User, string, string, []string) error { return nil }
	deployed := []string{}
	m.Host.DeployContainer = func(_ context.Context, env string, _ json.RawMessage, _ io.Writer) (string, error) {
		deployed = append(deployed, env)
		return "", nil
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(deployNodesManifest)}, "main.ts": {Data: []byte(deployNodesHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	raw, _ := json.Marshal(NamedConnectionInput{Name: "On", Values: map[string]string{"url": "https://on.example.invalid", "allow": "true"}})
	r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, admin))
	r.SetPathValue("id", p.ID)
	w := httptest.NewRecorder()
	m.saveNamedConnection(w, r)
	var saved struct{ ID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	access := NodeAccess{UserID: admin.ID, Plugin: p.ID, Connection: saved.ID, Action: "infra", Flow: "f", Node: "n", Run: "r"}
	input := map[string]any{"items": []any{map[string]any{"json": map[string]any{"environmentId": "other"}, "parameters": map[string]any{"environmentId": "named"}}}}
	// Without the guards first: a deployment is remembered for later runs.
	out, err := m.RunNode(ctx, access, "plain", input)
	if err != nil || strings.Count(string(out), "may only change servers") != 2 || len(deployed) != 0 {
		t.Fatalf("an operation without guards: %s %v %v", out, err, deployed)
	}
	out, err = m.RunNode(ctx, access, "guarded", input)
	if err != nil || !strings.Contains(string(out), "named ok") || strings.Count(string(out), "may only change servers") != 1 || len(deployed) != 1 {
		t.Fatalf("a guarded operation: %s %v %v", out, err, deployed)
	}
}
