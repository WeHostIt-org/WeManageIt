package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/backup"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
)

// TestSearch covers search everything: what each person finds, that
// nothing they may not open leaves a trace in any search response (the
// canary test, §12.2 of docs/design/search.md), reference names, resource
// mode, saved searches, text search, query errors and backups.
func TestSearch(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// A bound for the whole test, setup included, which takes minutes on a
	// busy runner; go test's -timeout is the real limit.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, "", "search", 52)
	call, db := core.call, core.db
	core.app.Search.Unlimited = true
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(root, "POST", "/api/users", map[string]string{"username": "vera", "password": "vera-password", "role": "viewer"}, 201)
	vera := core.login(t, "vera")
	var veraID string
	db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='vera'`).Scan(&veraID)

	// Every canary name is something vera must never see.
	canary := "cnry" + strings.ReplaceAll(platform.ID(), "-", "")[:8]
	// Viewers see every server in roles mode; in resource mode, only the
	// ones they hold a grant on, so this name is hidden there.
	serverName := "hsrv" + strings.ReplaceAll(platform.ID(), "-", "")[:8]
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	web, hidden := platform.ID(), platform.ID()
	exec(`INSERT INTO environments(id,name,endpoint) VALUES($1,'web-01','tcp://127.0.0.1:9'),($2,$3,'tcp://127.0.0.1:9')`, web, hidden, serverName)
	shop, secretStack := platform.ID(), platform.ID()
	exec(`INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'shop','services: {}'),($3,$4,$5,'services: {}')`, shop, web, secretStack, hidden, canary+"-stack")
	team, other := platform.ID(), platform.ID()
	exec(`INSERT INTO workspaces(id,name) VALUES($1,'Team'),($2,$3)`, team, other, canary+"-ws")
	exec(`INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1,$2,'viewer','root')`, team, veraID)
	folder := platform.ID()
	exec(`INSERT INTO workspace_folders(id,workspace_id,name,restricted) VALUES($1,$2,'Locked',true)`, folder, team)
	deploy, foreign, locked := platform.ID(), platform.ID(), platform.ID()
	exec(`INSERT INTO actions(id,name,script,workspace_id) VALUES($1,'deploy-shop','',$2),($3,$4,'',$5)`, deploy, team, foreign, canary+"-action", other)
	exec(`INSERT INTO actions(id,name,script,workspace_id,folder_id) VALUES($1,$2,'',$3,$4)`, locked, canary+"-locked", team, folder)
	// A plugin's documents: peers are seen by whoever reads their server,
	// and a type without access is for administrators only.
	exec(`INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES('peers','1.0.0','community','upload','test',$1,'d','\x00','s','root')`,
		`{"name":"Peers","api":5,"host":["search"],"contributes":{"search":[{"type":"peer","label":"Peers","access":{"kind":"server","from":"serverId"},"fields":[{"name":"ip","kind":"keyword"}]},{"type":"vault","label":"Vault items"}]}}`)
	if err := core.app.Search.PluginUpsert(ctx, "peers", "peer", []search.PluginDoc{{ID: "p1", Name: "laptop-ann", Fields: map[string]string{"serverId": web, "ip": "100.64.0.7"}}}); err != nil {
		t.Fatal(err)
	}
	if err := core.app.Search.PluginUpsert(ctx, "peers", "peer", []search.PluginDoc{{ID: "p2", Name: "x", Fields: map[string]string{"serverId": platform.ID()}}}); err == nil {
		t.Fatal("a document named a server that does not exist")
	}
	if err := core.app.Search.PluginUpsert(ctx, "peers", "peer", []search.PluginDoc{{ID: "p3", Name: "x", Fields: map[string]string{"secret": "y"}}}); err == nil {
		t.Fatal("an undeclared field was accepted")
	}
	if err := core.app.Search.PluginUpsert(ctx, "peers", "vault", []search.PluginDoc{{ID: "v1", Name: canary + "-plugin"}}); err != nil {
		t.Fatal(err)
	}
	if err := core.app.Search.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}

	type palette struct {
		Groups []struct {
			Type string
			Hits []struct {
				ID, Name string
				Context  []struct{ Type, ID, Name string }
			}
			More bool
		}
	}
	find := func(c *http.Client, q string) palette {
		t.Helper()
		var p palette
		json.Unmarshal(call(c, "GET", "/api/search?q="+url.QueryEscape(q), nil, 200), &p)
		return p
	}
	names := func(p palette) map[string]string {
		out := map[string]string{}
		for _, g := range p.Groups {
			for _, h := range g.Hits {
				out[h.Name] = g.Type
			}
		}
		return out
	}
	// has reports a hit named name in a group of type typ. (Names are not
	// unique across types: a server's inventory asset has its name.)
	has := func(p palette, name, typ string) bool {
		for _, g := range p.Groups {
			for _, h := range g.Hits {
				if h.Name == name && g.Type == typ {
					return true
				}
			}
		}
		return false
	}

	// An administrator finds everything, with the server a stack runs on.
	got := find(root, canary)
	if found := find(root, serverName); !has(found, serverName, "server") {
		t.Fatalf("root does not find the server: %+v", found)
	}
	for _, want := range []string{canary + "-stack", canary + "-action", canary + "-locked", canary + "-ws"} {
		if _, ok := names(got)[want]; !ok {
			t.Fatalf("root does not find %s: %+v", want, got)
		}
	}
	for _, g := range find(root, "shop").Groups {
		for _, h := range g.Hits {
			if h.Name == "shop" && (len(h.Context) != 1 || h.Context[0].Name != "web-01") {
				t.Fatalf("stack context %+v", h.Context)
			}
		}
	}

	// A viewer finds the servers and the workspace items they can read.
	if seen := find(vera, "web"); !has(seen, "web-01", "server") {
		t.Fatalf("vera does not find web-01: %v", seen)
	}
	if !has(find(vera, "deploy"), "deploy-shop", "action") {
		t.Fatal("vera does not find her workspace's Action")
	}
	// Moved into a restricted folder, it is gone at once, before the index
	// catches up.
	exec(`UPDATE actions SET folder_id=$1 WHERE id=$2`, folder, deploy)
	if _, ok := names(find(vera, "deploy"))["deploy-shop"]; ok {
		t.Fatal("an Action moved into a restricted folder is still found")
	}
	exec(`UPDATE actions SET folder_id=NULL WHERE id=$1`, deploy)
	core.app.Search.Touch(ctx, nil, "action", deploy)
	if _, ok := names(find(vera, "shop"))["shop"]; ok {
		t.Fatal("a viewer found an administrator-only stack")
	}
	if !has(find(vera, "100.64.0.7"), "laptop-ann", "plugin:peers:peer") {
		t.Fatal("vera does not find a plugin document on a server she reads")
	}
	if !has(find(root, canary+"-plugin"), canary+"-plugin", "plugin:peers:vault") {
		t.Fatal("root does not find the plugin's administrator-only document")
	}

	// The canary test: no response vera can get carries a canary.
	probe := func(c *http.Client, label string, secrets ...string) {
		t.Helper()
		queries := []string{canary, canary + "*", canary[:5], "c", "h", serverName, serverName[:6] + "*", "server:" + serverName, "workspace:" + canary + "-ws", "type:stack", "type:action",
			"name:" + canary, "tag:" + canary, `"` + canary + `-action"`, "(" + canary + " OR web) -nothing"}
		paths := []string{}
		for _, q := range queries {
			e := url.QueryEscape(q)
			paths = append(paths, "/api/search?q="+e, "/api/search/results?facets=1&q="+e, "/api/search/text?q="+url.QueryEscape("in:logs "+q),
				"/api/search?detail=full&q="+e, "/api/search/results?detail=full&q="+e)
		}
		for _, field := range []string{"server", "workspace", "type", "tag", "kind"} {
			paths = append(paths, "/api/search/suggest?field="+field+"&prefix=c", "/api/search/suggest?field="+field+"&prefix=")
		}
		paths = append(paths, "/api/search/types", "/api/search/saved", "/api/search/commands?type=stack&id="+secretStack,
			"/api/search/commands?type=action&id="+foreign, "/api/search/text?q="+url.QueryEscape("in:audit "+canary), "/api/search/text?q="+url.QueryEscape("in:executions "+canary))
		for _, p := range paths {
			req, _ := http.NewRequestWithContext(ctx, "GET", core.srv.URL+p, nil)
			req.Header.Set("X-WMI-Request", "1")
			res, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			buf.ReadFrom(res.Body)
			res.Body.Close()
			for k, v := range res.Header {
				buf.WriteString(k + ": " + strings.Join(v, ",") + "\n")
			}
			for _, secret := range append([]string{canary}, secrets...) {
				if strings.Contains(strings.ToLower(buf.String()), secret) {
					t.Fatalf("%s: %s leaks %s (%d): %s", label, p, secret, res.StatusCode, buf.String())
				}
			}
		}
	}
	probe(vera, "roles mode")

	// Resource mode: a grant on the hidden stack shows the stack, never
	// the server it runs on, which vera cannot read.
	var settings map[string]any
	json.Unmarshal(call(root, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	call(root, "PUT", "/api/iam/settings", settings, 200)
	call(root, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + veraID, "kind": "stack", "target": secretStack, "level": "read"}, 200)
	got = find(vera, canary+"-stack")
	if !has(got, canary+"-stack", "stack") {
		t.Fatalf("a granted stack is not found in resource mode: %+v", got)
	}
	raw2 := call(vera, "GET", "/api/search?q="+url.QueryEscape(canary), nil, 200)
	if strings.Contains(string(raw2), serverName) || strings.Contains(string(raw2), canary+"-action") {
		t.Fatalf("resource mode leaks a reference: %s", raw2)
	}
	if _, ok := names(find(vera, "web"))["web-01"]; ok {
		t.Fatal("resource mode shows a server vera has no grant on")
	}
	// A server name typed into a field resolves only in scope: the same
	// answer as for a server that does not exist.
	var page struct{ Hits []any }
	json.Unmarshal(call(vera, "GET", "/api/search/results?q="+url.QueryEscape("server:"+serverName), nil, 200), &page)
	if len(page.Hits) != 0 {
		t.Fatalf("server: resolved a hidden server: %+v", page)
	}
	// The probe again, with the stack's own name allowed.
	exec(`UPDATE stacks SET name='granted-stack' WHERE id=$1`, secretStack)
	core.app.Search.Touch(ctx, nil, "stack", secretStack)
	waitFor(t, func() bool { _, ok := names(find(root, "granted-stack"))["granted-stack"]; return ok })
	probe(vera, "resource mode", serverName)
	settings["mode"], settings["version"] = "roles", settings["version"].(float64)+1
	call(root, "PUT", "/api/iam/settings", settings, 200)

	// Query errors say where.
	var qerr struct {
		Error string
		At    int
	}
	json.Unmarshal(call(vera, "GET", "/api/search?q="+url.QueryEscape("web sever:x"), nil, 400), &qerr)
	if !strings.Contains(qerr.Error, "server") || qerr.At != 4 {
		t.Fatalf("error %+v", qerr)
	}
	call(vera, "GET", "/api/search?q="+url.QueryEscape(`"open`), nil, 400)

	// Saved searches: shared only with a workspace or group of the owner's.
	call(vera, "POST", "/api/search/saved", map[string]any{"name": "Mine", "query": "type:action", "sharedWith": []string{"workspace:" + other}}, 400)
	call(vera, "POST", "/api/search/saved", map[string]any{"name": "Mine", "query": "type:action", "sharedWith": []string{"user:" + veraID}}, 400)
	saved := call(vera, "POST", "/api/search/saved", map[string]any{"name": "Mine", "query": "type:action", "sharedWith": []string{"workspace:" + team}}, 201)
	call(vera, "POST", "/api/search/saved", map[string]any{"name": "Mine", "query": "x"}, 409)
	call(vera, "PUT", "/api/search/saved/"+idOf(saved), map[string]any{"name": "Mine", "query": "type:action", "version": 7}, 409)
	call(root, "DELETE", "/api/search/saved/"+idOf(saved), nil, 404)
	call(vera, "DELETE", "/api/search/saved/"+idOf(saved), nil, 200)

	// Text search: the audit trail for administrators, by field and word.
	call(root, "GET", "/api/search?q="+url.QueryEscape("password=hunter2-"+canary), nil, 200)
	var text struct {
		Items []struct{ Source, Line string }
	}
	json.Unmarshal(call(root, "GET", "/api/search/text?q="+url.QueryEscape("in:audit actor:root")+"&from=-1h", nil, 200), &text)
	if len(text.Items) == 0 {
		t.Fatal("no audit entries for root")
	}
	call(vera, "GET", "/api/search/text?q="+url.QueryEscape("in:audit actor:root"), nil, 400)
	call(root, "GET", "/api/search/text?q=nginx", nil, 400)
	// The query text is recorded redacted.
	var leaked bool
	db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM audit WHERE details::text LIKE '%hunter2%')`).Scan(&leaked)
	if leaked {
		t.Fatal("a pasted password was recorded in the audit trail")
	}

	// Recents rank what someone opened, and ignore what they cannot see.
	call(vera, "POST", "/api/search/recent", map[string]string{"type": "action", "id": foreign}, 200)
	var n int
	db.QueryRow(ctx, `SELECT count(*) FROM search_recent WHERE user_id=$1`, veraID).Scan(&n)
	if n != 0 {
		t.Fatal("a hidden result was recorded as recent")
	}

	searchDetail(t, core, root, vera, web)

	// Snapshots leave the index out and keep saved searches.
	conn, err := pgx.Connect(ctx, db.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var dump bytes.Buffer
	if _, err := backup.Dump(ctx, conn, &dump, "test"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump.String(), `CREATE TABLE "search_docs"`) || !strings.Contains(dump.String(), `CREATE TABLE "search_saved"`) || !strings.Contains(dump.String(), `CREATE TABLE "search_prefs"`) || strings.Contains(dump.String(), "_wmi_trgm") {
		t.Fatal("the snapshot carries the search index")
	}

	// The status names what the index holds.
	var status struct {
		Documents int
		Types     map[string]int
	}
	json.Unmarshal(call(root, "GET", "/api/search/status", nil, 200), &status)
	if status.Documents == 0 || status.Types["server"] != 2 {
		t.Fatalf("status %+v", status)
	}
	call(vera, "GET", "/api/search/status", nil, 403)
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("timed out")
}
