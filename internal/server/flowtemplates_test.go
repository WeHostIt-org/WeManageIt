package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestFlowTemplates covers Automation v2 MR 14 through the server: the
// gallery's built-in templates, a workspace's library (saved without
// credentials or pinned data, renamed, archived and restored, never
// deleted, kept to its workspace), and import of a workflow exported from
// n8n.
func TestFlowTemplates(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "flowtpl_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{14}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, res.StatusCode, data, want)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	admin := client()
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password-1", "setupToken": "setup"}, 200)
	people := map[string]*http.Client{}
	for _, name := range []string{"dana", "vic", "eve"} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password-1", "role": "viewer"}, 201)
		people[name] = client()
		call(people[name], "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password-1"}, 200)
	}
	wsA := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Ops"}, 200))
	wsB := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Finance"}, 200))
	join := func(ws, name, role string) {
		t.Helper()
		call(admin, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	join(wsA, "dana", "developer")
	join(wsA, "vic", "viewer")
	join(wsB, "eve", "developer")

	type template struct {
		ID, WorkspaceID, Name, Category string
		BuiltIn                         bool
		Version                         int
		ArchivedAt                      *time.Time
		Graph                           json.RawMessage
		Needs                           []struct{ Kind, Label string }
	}
	list := func(c *http.Client, ws string, archived bool) []template {
		t.Helper()
		path := "/api/flow-templates?workspaceId=" + ws
		if archived {
			path += "&archived=true"
		}
		var out []template
		json.Unmarshal(call(c, "GET", path, nil, 200), &out)
		return out
	}
	library := func(all []template) []template {
		var out []template
		for _, tpl := range all {
			if !tpl.BuiltIn {
				out = append(out, tpl)
			}
		}
		return out
	}

	// The gallery: thirteen built-ins for every member (eight, and Work's
	// five since WK5), readable one by one.
	gallery := list(people["vic"], wsA, false)
	if len(gallery) != 13 || !gallery[0].BuiltIn || gallery[0].ID != "builtin:approve-then-run-action" || len(gallery[0].Needs) != 1 {
		names := []string{}
		for _, tpl := range gallery {
			names = append(names, tpl.ID)
		}
		t.Fatalf("gallery %d templates: %v", len(gallery), names)
	}
	work := 0
	for _, tpl := range gallery {
		if tpl.Category == "Work" && strings.HasPrefix(tpl.ID, "builtin:work-") && tpl.BuiltIn {
			work++
		}
	}
	if work != 5 {
		t.Fatalf("%d built-in Work templates, want 5", work)
	}
	var one template
	json.Unmarshal(call(people["vic"], "GET", "/api/flow-templates/builtin:webhook-to-alert", nil, 200), &one)
	if one.Name != "Webhook to Alert" || !strings.Contains(string(one.Graph), `"trigger.webhook"`) {
		t.Fatalf("built-in %+v", one)
	}
	call(people["vic"], "GET", "/api/flow-templates/builtin:nothing", nil, 404)
	call(people["vic"], "GET", "/api/flow-templates/not-an-id", nil, 404)

	// Saving a Flow as a template leaves out its credentials, pinned data
	// and Error Flow.
	graph := map[string]any{
		"nodes": []any{
			map[string]any{"id": "start", "name": "Start", "type": "trigger.manual", "position": []float64{0, 0}},
			map[string]any{"id": "call", "name": "Call", "type": "core.http", "position": []float64{200, 0}, "credentials": map[string]string{"credential": "secret-cred"},
				"parameters": map[string]any{"method": "GET", "url": "https://example.com", "authentication": "credential"}},
		},
		"edges":    []any{map[string]any{"id": "e1", "source": "start", "target": "call"}},
		"pinData":  map[string]any{"call": []any{map[string]any{"json": map[string]any{"pinned": true}}}},
		"settings": map[string]any{"errorFlow": "some-flow"},
	}
	var saved template
	json.Unmarshal(call(people["dana"], "POST", "/api/flow-templates", map[string]any{"workspaceId": wsA, "name": "Call an API", "category": "Webhooks", "graph": graph}, 201), &saved)
	if saved.ID == "" || saved.BuiltIn || saved.WorkspaceID != wsA || saved.Version != 1 {
		t.Fatalf("saved %+v", saved)
	}
	for _, leaked := range []string{"secret-cred", "pinned", "some-flow"} {
		if strings.Contains(string(saved.Graph), leaked) {
			t.Errorf("the template keeps %s: %s", leaked, saved.Graph)
		}
	}
	var sealed string
	db.QueryRow(ctx, `SELECT definition FROM flow_templates WHERE id::text=$1`, saved.ID).Scan(&sealed)
	if strings.Contains(sealed, "example.com") {
		t.Errorf("the definition is not sealed at rest")
	}
	call(people["dana"], "POST", "/api/flow-templates", map[string]any{"workspaceId": wsA, "name": "call an api", "graph": graph}, 409)
	call(people["vic"], "POST", "/api/flow-templates", map[string]any{"workspaceId": wsA, "name": "Viewer's", "graph": graph}, 403)
	call(people["eve"], "POST", "/api/flow-templates", map[string]any{"workspaceId": wsA, "name": "Elsewhere", "graph": graph}, 403)

	// The library belongs to its workspace.
	if lib := library(list(people["vic"], wsA, false)); len(lib) != 1 || lib[0].ID != saved.ID {
		t.Fatalf("library %+v", lib)
	}
	if lib := library(list(people["eve"], wsB, false)); len(lib) != 0 {
		t.Fatalf("another workspace's library %+v", lib)
	}
	call(people["eve"], "GET", "/api/flow-templates?workspaceId="+wsA, nil, 403)
	call(people["eve"], "GET", "/api/flow-templates/"+saved.ID, nil, 403)
	call(people["eve"], "PUT", "/api/flow-templates/"+saved.ID, map[string]any{"name": "Mine now"}, 403)

	// Renaming keeps the graph; a stale version is refused.
	var renamed template
	json.Unmarshal(call(people["dana"], "PUT", "/api/flow-templates/"+saved.ID, map[string]any{"name": "Call an HTTP API", "category": "Webhooks", "version": 1}, 200), &renamed)
	if renamed.Name != "Call an HTTP API" || renamed.Version != 2 || string(renamed.Graph) != string(saved.Graph) {
		t.Fatalf("renamed %+v", renamed)
	}
	call(people["dana"], "PUT", "/api/flow-templates/"+saved.ID, map[string]any{"name": "Again", "version": 1}, 409)
	call(people["dana"], "PUT", "/api/flow-templates/builtin:webhook-to-alert", map[string]any{"name": "Mine"}, 403)
	call(admin, "PUT", "/api/flow-templates/builtin:webhook-to-alert", map[string]any{"name": "Mine"}, 404)

	// Archiving hides it, restoring shows it again; nothing is deleted.
	call(people["vic"], "POST", "/api/flow-templates/"+saved.ID+"/archive", nil, 403)
	call(people["dana"], "POST", "/api/flow-templates/"+saved.ID+"/archive", nil, 200)
	if lib := library(list(people["vic"], wsA, false)); len(lib) != 0 {
		t.Fatalf("archived template still listed %+v", lib)
	}
	if lib := library(list(people["vic"], wsA, true)); len(lib) != 1 || lib[0].ArchivedAt == nil {
		t.Fatalf("archived list %+v", lib)
	}
	call(people["dana"], "PUT", "/api/flow-templates/"+saved.ID, map[string]any{"name": "While archived"}, 409)
	// Its name is free again while archived, so restoring it clashes.
	clash := id(call(people["dana"], "POST", "/api/flow-templates", map[string]any{"workspaceId": wsA, "name": "Call an HTTP API", "graph": graph}, 201))
	call(people["dana"], "POST", "/api/flow-templates/"+saved.ID+"/restore", nil, 409)
	call(people["dana"], "PUT", "/api/flow-templates/"+clash, map[string]any{"name": "Call an HTTP API, Second"}, 200)
	call(people["dana"], "POST", "/api/flow-templates/"+saved.ID+"/restore", nil, 200)
	if lib := library(list(people["vic"], wsA, false)); len(lib) != 2 {
		t.Fatalf("after restore %+v", lib)
	}
	var count int
	db.QueryRow(ctx, `SELECT count(*) FROM flow_templates`).Scan(&count)
	if count != 2 {
		t.Errorf("%d templates stored, want 2", count)
	}
	var actions []string
	rows, _ := db.Query(ctx, `SELECT action FROM audit WHERE action LIKE 'flow.template.%' ORDER BY id`)
	for rows.Next() {
		var a string
		rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	if want := "flow.template.create flow.template.update flow.template.archive flow.template.create flow.template.update flow.template.restore"; strings.Join(actions, " ") != want {
		t.Errorf("audit %q, want %q", actions, want)
	}

	// Import of a workflow exported from n8n: developers only, a pure
	// parse, credential names listed but never their data.
	export, err := os.ReadFile("../modules/flows/testdata/n8n/ticket-triage.json")
	if err != nil {
		t.Fatal(err)
	}
	var imported struct {
		Name  string
		Graph struct{ Nodes []struct{ Type string } }
		Nodes []struct {
			Name, Result string
		}
		Credentials []string
	}
	json.Unmarshal(call(people["dana"], "POST", "/api/flows/import/n8n", map[string]any{"workspaceId": wsA, "text": string(export)}, 200), &imported)
	if imported.Name != "Ticket triage" || len(imported.Graph.Nodes) != 8 || len(imported.Credentials) != 3 || imported.Nodes[4].Result != "unconverted" {
		t.Fatalf("imported %+v", imported)
	}
	if body := string(call(people["dana"], "POST", "/api/flows/import/n8n", map[string]any{"workspaceId": wsA, "text": "{}"}, 400)); !strings.Contains(body, "This JSON has no nodes") {
		t.Errorf("bad import: %s", body)
	}
	call(people["vic"], "POST", "/api/flows/import/n8n", map[string]any{"workspaceId": wsA, "text": string(export)}, 403)
	call(people["eve"], "POST", "/api/flows/import/n8n", map[string]any{"workspaceId": wsA, "text": string(export)}, 403)
	db.QueryRow(ctx, `SELECT count(*) FROM flows`).Scan(&count)
	if count != 0 {
		t.Errorf("import saved %d Flows", count)
	}

	// Plugin API 17: a plugin's templates join the default workspace's
	// library archived; an update that changes one archives it again and
	// one the plugin drops is archived; uninstalling archives the rest.
	clip := func(name, url string) []byte {
		return []byte(`{"kind":"wemanageit/flow-nodes","name":"` + name + `","description":"From a plugin.","fill":["Call: the URL"],
 "nodes":[{"id":"start","name":"Start","type":"trigger.manual","position":[0,0],"settings":{}},
 {"id":"call","name":"Call","type":"core.http","position":[200,0],"parameters":{"url":"` + url + `"},"credentials":{"credential":"x"},"settings":{}}],
 "edges":[{"id":"e1","source":"start","target":"call"}]}`)
	}
	sync := app.Plugins.Host.FlowTemplates
	if p := sync(ctx, "dev.example.panel", "Panel", "root", map[string][]byte{"restart": clip("Panel Restart", "https://a.example"), "broken": []byte(`{"kind":"other"}`),
		"backup": clip("Panel Backup", "https://b.example")}); len(p) != 1 || !strings.Contains(p[0], "broken was skipped") {
		t.Fatalf("problems %v", p)
	}
	type row struct {
		Name     string
		Version  int
		Archived bool
	}
	plugin := func() map[string]row {
		out := map[string]row{}
		rows, _ := db.Query(ctx, `SELECT plugin_template,name,version,archived_at IS NOT NULL FROM flow_templates WHERE plugin='dev.example.panel'`)
		defer rows.Close()
		for rows.Next() {
			var k string
			var r row
			rows.Scan(&k, &r.Name, &r.Version, &r.Archived)
			out[k] = r
		}
		return out
	}
	if got := plugin(); len(got) != 2 || !got["restart"].Archived || !got["backup"].Archived {
		t.Fatalf("installed %+v", got)
	}
	var restartID string
	db.QueryRow(ctx, `SELECT id::text FROM flow_templates WHERE plugin_template='restart'`).Scan(&restartID)
	if lib := library(list(admin, workspaces.DefaultID, true)); len(lib) != 2 {
		t.Fatalf("default library %+v", lib)
	}
	call(admin, "POST", "/api/flow-templates/"+restartID+"/restore", nil, 200)
	// The same version again changes nothing; a changed graph archives it
	// again for review; a template no longer shipped is archived.
	sync(ctx, "dev.example.panel", "Panel", "root", map[string][]byte{"restart": clip("Panel Restart", "https://a.example"), "backup": clip("Panel Backup", "https://b.example")})
	if got := plugin(); got["restart"].Archived || got["restart"].Version != 1 {
		t.Fatalf("an unchanged template stays as it was: %+v", got)
	}
	sync(ctx, "dev.example.panel", "Panel", "root", map[string][]byte{"restart": clip("Panel Restart", "https://c.example")})
	if got := plugin(); !got["restart"].Archived || got["restart"].Version != 2 || !got["backup"].Archived {
		t.Fatalf("after an update %+v", got)
	}
	call(admin, "POST", "/api/flow-templates/"+restartID+"/restore", nil, 200)
	if err := app.Plugins.Host.DropFlowTemplates(ctx, "dev.example.panel", "root"); err != nil {
		t.Fatal(err)
	}
	if got := plugin(); !got["restart"].Archived || len(got) != 2 {
		t.Fatalf("after uninstall %+v", got)
	}

	// Review fixes: the category is the plugin's name cut to 40
	// characters; a template someone edited in the library keeps the edit
	// when the plugin ships a new version; a template skipped for its size
	// has its earlier copy archived.
	long := strings.Repeat("Long Plugin Name ", 5)
	sync(ctx, "dev.example.long", long, "root", map[string][]byte{"restart": clip("Long Restart", "https://c.example")})
	var category string
	db.QueryRow(ctx, `SELECT category FROM flow_templates WHERE plugin='dev.example.long'`).Scan(&category)
	if n := len([]rune(category)); n == 0 || n > 40 {
		t.Fatalf("category %q is longer than 40", category)
	}
	if _, err := db.Exec(ctx, `UPDATE flow_templates SET name='Edited In The Library' WHERE plugin_template='restart'`); err != nil {
		t.Fatal(err)
	}
	p := sync(ctx, "dev.example.panel", "Panel", "root", map[string][]byte{"restart": clip("Panel Restart", "https://d.example"), "backup": clip("Panel Backup", "https://b.example")})
	if got := plugin(); got["restart"].Name != "Edited In The Library" || len(p) != 1 || !strings.Contains(p[0], "edit is kept") {
		t.Fatalf("an edited template: %+v %v", got, p)
	}
	var backupID string
	db.QueryRow(ctx, `SELECT id::text FROM flow_templates WHERE plugin_template='backup'`).Scan(&backupID)
	call(admin, "POST", "/api/flow-templates/"+backupID+"/restore", nil, 200)
	huge := clip("Panel Backup", "https://b.example/"+strings.Repeat("x", 5<<20))
	p = sync(ctx, "dev.example.panel", "Panel", "root", map[string][]byte{"restart": clip("Panel Restart", "https://d.example"), "backup": huge})
	if got := plugin(); !got["backup"].Archived || len(p) == 0 {
		t.Fatalf("an oversized template's copy is archived: %+v %v", got, p)
	}
}
