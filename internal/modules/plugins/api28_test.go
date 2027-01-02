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

const personManifest = `{"id":"dev.example.roles","name":"Roles","version":"1.0.0","publisher":"Example","summary":"API 28 fixture","category":"identity","license":"MIT","api":28,
 "connection":{"multiple":true,"fields":[{"id":"region","label":"Region","type":"text"}]},
 "handlers":{"person":{"file":"main.ts","export":"person","mode":"read"}},
 "contributes":{"personPanel":{"label":"Example Roles","source":"person"}}}`

const personHandlers = `
export const person = (args, ctx) => ({ blocks: [{ type: "text", text: JSON.stringify([args, ctx.caller?.username, ctx.connection.region]) }] });
`

// TestPersonPanel (plugin API 28): an administrator sees a plugin's blocks
// about one known person, through instance connections only; the handler
// gets the person's ID and nothing else, and no other route runs it.
func TestPersonPanel(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	person := platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','admin'),($3,'ada','x','viewer')`, admin.ID, admin.Username, person); err != nil {
		t.Fatal(err)
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(personManifest)}, "main.ts": {Data: []byte(personHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	as := func(u platform.User, h http.HandlerFunc, body any, values map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, u))
		for k, v := range values {
			req.SetPathValue(k, v)
		}
		w := httptest.NewRecorder()
		h(w, req)
		return w
	}
	var conn NamedConnection
	w := as(admin, m.saveNamedConnection, NamedConnectionInput{Name: "Instance", Values: map[string]string{"region": "eu"}}, map[string]string{"id": p.ID})
	if json.Unmarshal(w.Body.Bytes(), &conn); conn.ID == "" {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	team := platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO plugin_connections(id,plugin,name,workspace_id) VALUES($1,$2,'Team',$3)`, team, p.ID, platform.ID()); err != nil {
		t.Fatal(err)
	}
	list, err := m.Contributions(ctx)
	if err != nil || len(list) != 1 || list[0].Kind != "personPanel" || list[0].Label != "Example Roles" || len(list[0].Connections) != 1 || list[0].Connections[0].ID != conn.ID {
		t.Fatalf("contributions %+v %v", list, err)
	}

	of := map[string]string{"id": p.ID}
	w = as(admin, m.personPanel, PersonPanelInput{Connection: conn.ID, UserID: person}, of)
	var got struct {
		Result struct{ Blocks []struct{ Text string } }
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || len(got.Result.Blocks) != 1 || got.Result.Blocks[0].Text != `[{"userId":"`+person+`"},"`+admin.Username+`","eu"]` {
		t.Fatalf("panel: %d %s", w.Code, w.Body)
	}

	operator := platform.User{ID: platform.ID(), Username: "op", Role: "operator"}
	if w := as(operator, m.listContributions, nil, nil); strings.Contains(w.Body.String(), "personPanel") {
		t.Fatalf("an operator was told of the panel: %s", w.Body)
	}
	if w := as(admin, m.call, CallInput{Connection: conn.ID, Args: map[string]any{"userId": person}}, map[string]string{"id": p.ID, "handler": "person"}); w.Code != 403 {
		t.Fatalf("the call route ran the handler: %d %s", w.Code, w.Body)
	}
	for name, c := range map[string]struct {
		user platform.User
		in   PersonPanelInput
		id   string
		code int
	}{
		"an operator":              {operator, PersonPanelInput{conn.ID, person}, p.ID, 403},
		"nobody known":             {admin, PersonPanelInput{conn.ID, platform.ID()}, p.ID, 404},
		"a workspace's connection": {admin, PersonPanelInput{team, person}, p.ID, 404},
		"no connection":            {admin, PersonPanelInput{"", person}, p.ID, 404},
		"no such plugin":           {admin, PersonPanelInput{conn.ID, person}, "dev.example.other", 404},
	} {
		if w := as(c.user, m.personPanel, c.in, map[string]string{"id": c.id}); w.Code != c.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}
