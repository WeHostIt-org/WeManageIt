package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// workManifest adds Work card badges and a request form (API 16) and a
// page whose view is an ordinary handler.
const workManifest = `{"id":"dev.example.workext","name":"Work Ext","version":"1.0.0","publisher":"Example","summary":"API 16 fixture","category":"other","license":"MIT","api":16,
 "connection":{"multiple":true,"fields":[{"id":"region","label":"Region","type":"text"}]},
 "handlers":{
  "view":{"file":"main.ts","export":"view","mode":"read"},
  "badges":{"file":"main.ts","export":"who","mode":"read"},
  "form":{"file":"main.ts","export":"who","mode":"read"}},
 "page":{"title":"Work Ext","tabs":[{"id":"main","label":"Main","sections":[{"type":"view","source":"view"}]}]},
 "contributes":{
  "workCardBadges":{"label":"Badges","source":"badges"},
  "workRequestForms":[{"id":"access","label":"Access","validate":"form","fields":[{"id":"team","label":"Team","type":"text"}]}]}}`

const workHandlers = `
export const view = () => ({ blocks: [{ type: "text", text: "page" }] });
export const who = (_, ctx) => ({ caller: ctx.caller?.username ?? null, wmi: Object.keys(ctx.wmi).length > 0, region: ctx.connection.region ?? "" });
`

// TestWorkExtensionsRuntime covers the WK10 review on the plugin side:
// Work handlers are refused on the generic call route (1), run only on an
// instance connection (2), a request form runs for nobody (5), and others
// see contributions without connection names or form definitions (10).
func TestWorkExtensionsRuntime(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','admin')`, admin.ID, admin.Username); err != nil {
		t.Fatal(err)
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(workManifest)}, "main.ts": {Data: []byte(workHandlers)}})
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

	// 2. A workspace's connection is never used; with no instance
	//    connection the extension is refused.
	if _, err := db.Exec(ctx, `INSERT INTO plugin_connections(id,plugin,name,workspace_id) VALUES($1,$2,'Team',$3)`, platform.ID(), p.ID, platform.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.WorkCall(ctx, nil, p.ID, "requestForm", "access", map[string]any{}); !errors.Is(err, ErrNoWorkConnection) {
		t.Fatalf("a workspace connection was used: %v", err)
	}
	cw := as(admin, m.saveNamedConnection, "POST", NamedConnectionInput{Name: "Instance", Values: map[string]string{"region": "eu"}}, map[string]string{"id": p.ID})
	var conn NamedConnection
	if json.Unmarshal(cw.Body.Bytes(), &conn); conn.ID == "" {
		t.Fatalf("connection: %d %s", cw.Code, cw.Body)
	}

	// 1. The generic call route refuses Work handlers, not the page's view.
	if w := as(admin, m.call, "POST", CallInput{Connection: conn.ID}, map[string]string{"id": p.ID, "handler": "badges"}); w.Code != 403 {
		t.Fatalf("a Work handler on the call route: %d %s", w.Code, w.Body)
	}
	if w := as(admin, m.call, "POST", CallInput{Connection: conn.ID}, map[string]string{"id": p.ID, "handler": "view"}); w.Code != 200 {
		t.Fatalf("the page view: %d %s", w.Code, w.Body)
	}

	// 5. A request form runs for nobody, on the instance connection.
	raw, err := m.WorkCall(ctx, nil, p.ID, "requestForm", "access", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Caller *string
		WMI    bool
		Region string
	}
	_ = json.Unmarshal(raw, &got)
	if got.Caller != nil || got.WMI || got.Region != "eu" {
		t.Fatalf("a request form run: %s", raw)
	}
	// Card badges run for the person looking.
	req := httptest.NewRequest("POST", "/", nil).WithContext(platform.WithUser(ctx, admin))
	if raw, err = m.WorkCall(req.Context(), req, p.ID, "cardBadges", "", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &got)
	if got.Caller == nil || *got.Caller != admin.Username {
		t.Fatalf("a badge run: %s", raw)
	}

	// 10. Others see connections numbered, and no form definitions.
	viewer := platform.User{ID: platform.ID(), Username: "view", Role: "viewer"}
	w := as(viewer, m.listContributions, "GET", nil, nil)
	var list []Contribution
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) == 0 {
		t.Fatalf("contributions: %s", w.Body)
	}
	for _, c := range list {
		if c.Kind == "workRequestForm" && len(c.Fields) != 0 {
			t.Fatalf("a form definition reached a non-administrator: %+v", c)
		}
		for _, x := range c.Connections {
			if x.Name == "Instance" || x.Name == "Team" {
				t.Fatalf("a connection name reached a non-administrator: %+v", c)
			}
		}
	}
}
