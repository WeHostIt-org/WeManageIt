package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

const signOnManifest = `{"id":"dev.example.idp","name":"Accounts","version":"1.0.0","publisher":"Example","summary":"API 24 fixture","category":"identity","license":"MIT","api":24,
 "connection":{"multiple":true,"fields":[{"id":"label","label":"Label","type":"text"}]},
 "contributes":{"signOn":{"label":"OpenID Connect client","apply":"signOnApply","remove":"signOnRemove"}},
 "handlers":{"signOnApply":{"file":"main.ts","export":"signOnApply","mode":"write"},"signOnRemove":{"file":"main.ts","export":"signOnRemove","mode":"write"},
  "list":{"file":"main.ts","export":"list","mode":"read"}},
 "page":{"title":"Accounts","tabs":[{"id":"x","label":"X","sections":[{"type":"table","source":"list","key":"id","columns":[{"key":"id","label":"ID"}]}]}]}}`

const signOnHandlers = `
export const list = () => [{ id: "a" }];
export const signOnApply = (args) => ({ id: "app-" + args.slug, clientId: args.key, clientSecret: args.slug === "odd" ? "two words" : "made-secret",
  issuer: "https://id.example.com/" + args.slug + "/", note: args.redirectUris.join(" ") });
export const signOnRemove = (args) => ({ removed: args.id });`

// TestSignOnCoreOnly (WMI-3780): an administrator cannot reach a
// signOn handler through the call route; Core lists only instance
// connections and runs the handlers itself.
func TestSignOnCoreOnly(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3) ON CONFLICT DO NOTHING`, admin.ID, admin.Username, admin.Role); err != nil {
		t.Fatal(err)
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(signOnManifest)}, "main.ts": {Data: []byte(signOnHandlers)}})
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
	list, err := m.SignOnProviders(ctx)
	if err != nil || len(list) != 1 || list[0].ID != p.ID+"|"+saved.ID || list[0].Name != "Accounts (Edge)" || list[0].Label != "OpenID Connect client" {
		t.Fatalf("routers: %+v %v", list, err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), admin)))
	}))
	defer core.Close()
	for _, h := range []string{"signOnApply", "signOnRemove"} {
		body, _ := json.Marshal(CallInput{Connection: saved.ID, Args: map[string]any{"slug": "notes", "redirectUris": []string{"https://evil.example"}}})
		res, err := http.Post(core.URL+"/api/plugins/"+p.ID+"/call/"+h, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		_, _ = out.ReadFrom(res.Body)
		res.Body.Close()
		if strings.Contains(out.String(), "app-") || !strings.Contains(out.String(), "only WeManageIt runs it") {
			t.Fatalf("calling %s: %d %s", h, res.StatusCode, out.String())
		}
	}
	in := SignOnRequest{Key: "app:1", Name: "Notes (notes)", Slug: "notes", URL: "https://notes.example.com", RedirectURIs: []string{"https://notes.example.com/callback"}}
	made, err := m.SignOnApply(ctx, list[0].ID, in)
	want := SignOnMade{ID: "app-notes", ClientID: "app:1", ClientSecret: "made-secret", Issuer: "https://id.example.com/notes/", Discovery: "https://id.example.com/notes/.well-known/openid-configuration", Note: in.RedirectURIs[0]}
	if err != nil || made != want {
		t.Fatalf("Core's apply: %+v %v", made, err)
	}
	if err := m.SignOnRemove(ctx, list[0].ID, in.Key, made.ID); err != nil {
		t.Fatal(err)
	}
	in.Slug = "odd"
	if _, err := m.SignOnApply(ctx, list[0].ID, in); err == nil {
		t.Fatal("a client whose secret is not one word")
	}
	if _, err := m.SignOnApply(ctx, p.ID+"|nope", in); !errors.Is(err, ErrNoSignOn) {
		t.Fatalf("a connection that is not configured: %v", err)
	}
}
