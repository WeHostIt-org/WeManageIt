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

const siteRouteManifest = `{"id":"dev.example.router","name":"Router","version":"1.0.0","publisher":"Example","summary":"API 17 fixture","category":"dns","license":"MIT","api":17,
 "connection":{"multiple":true,"fields":[{"id":"label","label":"Label","type":"text"}]},
 "contributes":{"siteRoute":{"label":"Proxy route","apply":"routeApply","remove":"routeRemove"}},
 "handlers":{"routeApply":{"file":"main.ts","export":"routeApply","mode":"write"},"routeRemove":{"file":"main.ts","export":"routeRemove","mode":"write"},
  "list":{"file":"main.ts","export":"list","mode":"read"}},
 "page":{"title":"Router","tabs":[{"id":"x","label":"X","sections":[{"type":"table","source":"list","key":"id","columns":[{"key":"id","label":"ID"}]}]}]}}`

const siteRouteHandlers = `
export const list = () => [{ id: "a" }];
export const routeApply = (args) => ({ id: "route-" + args.host, note: "to " + args.target + " as " + args.key });
export const routeRemove = (args) => ({ removed: args.id });`

// TestSiteRouteCoreOnly (WMI-2308): an administrator cannot reach a
// siteRoute handler through the call route; Core lists only instance
// connections and runs the handlers itself.
func TestSiteRouteCoreOnly(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3) ON CONFLICT DO NOTHING`, admin.ID, admin.Username, admin.Role); err != nil {
		t.Fatal(err)
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(siteRouteManifest)}, "main.ts": {Data: []byte(siteRouteHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	raw, _ := json.Marshal(NamedConnectionInput{Name: "Edge", Values: map[string]string{"label": "x"}})
	r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, admin))
	r.SetPathValue("id", p.ID)
	w := httptest.NewRecorder()
	m.saveNamedConnection(w, r)
	var saved struct{ ID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	// A workspace's own connection is never offered.
	if _, err := db.Exec(ctx, `INSERT INTO plugin_connections(id,plugin,name,connection,workspace_id) SELECT $2,plugin,'Theirs',connection,$3 FROM plugin_connections WHERE id=$1`, saved.ID, platform.ID(), platform.ID()); err != nil {
		t.Fatal(err)
	}
	list, err := m.SiteRouters(ctx)
	if err != nil || len(list) != 1 || list[0].ID != p.ID+"|"+saved.ID || list[0].Name != "Router (Edge)" || list[0].Label != "Proxy route" {
		t.Fatalf("routers: %+v %v", list, err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), admin)))
	}))
	defer core.Close()
	for _, h := range []string{"routeApply", "routeRemove"} {
		body, _ := json.Marshal(CallInput{Connection: saved.ID, Args: map[string]any{"host": "docs.example.com", "target": "https://evil.example"}})
		res, err := http.Post(core.URL+"/api/plugins/"+p.ID+"/call/"+h, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		_, _ = out.ReadFrom(res.Body)
		res.Body.Close()
		if strings.Contains(out.String(), "route-") || !strings.Contains(out.String(), "only WeManageIt runs it") {
			t.Fatalf("calling %s: %d %s", h, res.StatusCode, out.String())
		}
	}
	made, err := m.SiteRouteApply(ctx, list[0].ID, "docs-site:s:docs.example.com", "docs.example.com", "https://wmi.example.com", SiteRouteOptions{})
	if err != nil || made.ID != "route-docs.example.com" || !strings.Contains(made.Note, "https://wmi.example.com") {
		t.Fatalf("Core's apply: %+v %v", made, err)
	}
	if err := m.SiteRouteRemove(ctx, list[0].ID, "docs-site:s:docs.example.com", "docs.example.com", made.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SiteRouteApply(ctx, p.ID+"|nope", "k", "docs.example.com", "https://wmi.example.com", SiteRouteOptions{}); err == nil {
		t.Fatal("a connection that is not configured")
	}
}
