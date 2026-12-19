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

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

const publishManifest = `{"id":"dev.example.fourteen","name":"Fourteen","version":"1.0.0","publisher":"Example","summary":"API 14 fixture","category":"cloud","license":"MIT","api":14,
 "connection":{"multiple":true,"fields":[{"id":"label","label":"Label","type":"text"}]},
 "rights":[{"id":"publish","label":"Publish Apps"}],
 "contributes":{"publish":{"label":"Reverse proxy","right":"publish","options":"options","apply":"apply","remove":"remove","status":"status"},"mesh":{"source":"mesh"}},
 "handlers":{"options":{"file":"main.ts","export":"options","mode":"read"},"apply":{"file":"main.ts","export":"apply","mode":"write"},
  "remove":{"file":"main.ts","export":"remove","mode":"write"},"status":{"file":"main.ts","export":"status","mode":"read"},
  "mesh":{"file":"main.ts","export":"mesh","mode":"read"},"list":{"file":"main.ts","export":"list","mode":"read"}},
 "page":{"title":"Fourteen","tabs":[{"id":"x","label":"X","sections":[{"type":"table","source":"list","key":"id","columns":[{"key":"id","label":"ID"}]}]}]}}`

const publishHandlers = `
export const list = () => [{ id: "a" }];
export const options = () => ({ authProviders: [{ id: "sso" }] });
export const apply = (args) => ({ resourceId: "published-" + args.hostname });
export const remove = () => ({ removed: true });
export const status = () => ({ tunnel: { state: "picked-up" } });
export const mesh = () => ({ ranges: ["100.64.0.0/10"] });`

// TestPublishHandlersCoreOnly: an administrator cannot reach a publish or
// mesh handler through the call route and skip Core's Expose checks; Core
// itself still runs them (review PX7 1).
func TestPublishHandlersCoreOnly(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3) ON CONFLICT DO NOTHING`, admin.ID, admin.Username, admin.Role); err != nil {
		t.Fatal(err)
	}
	m.Host.HoldsRight = func(context.Context, string, string) bool { return true }
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(publishManifest)}, "main.ts": {Data: []byte(publishHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	raw, _ := json.Marshal(NamedConnectionInput{Name: "Proxy", Values: map[string]string{"label": "x"}})
	r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, admin))
	r.SetPathValue("id", p.ID)
	w := httptest.NewRecorder()
	m.saveNamedConnection(w, r)
	var saved struct{ ID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), admin)))
	}))
	defer core.Close()
	for _, h := range []string{"options", "apply", "remove", "status", "mesh"} {
		body, _ := json.Marshal(CallInput{Connection: saved.ID, Args: map[string]any{"hostname": "app.example.com"}})
		res, err := http.Post(core.URL+"/api/plugins/"+p.ID+"/call/"+h, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		_, _ = out.ReadFrom(res.Body)
		res.Body.Close()
		if strings.Contains(out.String(), "published-") || !strings.Contains(out.String(), "only WeManageIt runs it") {
			t.Fatalf("calling %s: %d %s", h, res.StatusCode, out.String())
		}
	}
	// The page's own handler still answers.
	body, _ := json.Marshal(CallInput{Connection: saved.ID})
	res, err := http.Post(core.URL+"/api/plugins/"+p.ID+"/call/list", "application/json", bytes.NewReader(body))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("list: %v %v", res, err)
	}
	res.Body.Close()
	// Core runs them for its contribution.
	got, err := m.Publish(ctx, p.ID, saved.ID, "apply", map[string]any{"hostname": "app.example.com"})
	if err != nil || !strings.Contains(string(got), "published-app.example.com") {
		t.Fatalf("Core's apply: %s %v", got, err)
	}
	mesh, err := m.Mesh(ctx)
	if err != nil || len(mesh) != 1 || !strings.Contains(string(mesh[0].Raw), "100.64.0.0/10") {
		t.Fatalf("Core's mesh: %+v %v", mesh, err)
	}
}
