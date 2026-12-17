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

// TestApps builds and serves a React app through the server with real
// Deno and npm packages: deploying, the sandboxed files, backends called
// by members as the publisher, a preview build for administrators, the
// viewer execution policy, anonymous publishing, permitted table
// operations against PostgreSQL, and typed declarations.
func TestApps(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "apps_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{19}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	admin, member, anonymous := client(), client(), &http.Client{}
	send := func(c *http.Client, method, p string, body any) (*http.Response, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res, data
	}
	call := func(c *http.Client, method, p string, body any, want int) []byte {
		t.Helper()
		res, data := send(c, method, p, body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	type build struct {
		ID, State, Error string
		Backends         []string
	}
	waitBuild := func(job string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" {
				return
			}
			if j.State == "failed" || j.State == "cancelled" {
				t.Fatalf("build %s: %s", j.State, j.Output)
			}
		}
		t.Fatal("the build did not finish")
	}
	type info struct {
		ID, Build, Name string
		Preview         bool
		Backends        []string
		User            struct {
			Username  string
			Anonymous bool
		}
	}
	type result struct {
		Result json.RawMessage
		Error  string
	}

	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "apps-admin", "password": "apps-admin-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "app-user", "password": "app-user-password", "role": "operator"}, 201)
	call(member, "POST", "/api/auth/login", map[string]string{"username": "app-user", "password": "app-user-password"}, 200)
	call(admin, "POST", "/api/workspaces/"+workspaces.DefaultID+"/invitations", map[string]string{"username": "app-user", "role": "viewer"}, 200)
	var invites []struct{ ID string }
	json.Unmarshal(call(member, "GET", "/api/invitations", nil, 200), &invites)
	call(member, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)

	// A React app from its template, with a second backend and a table.
	db.Exec(ctx, `CREATE TABLE orders(id serial PRIMARY KEY, item text NOT NULL, qty integer NOT NULL, note text)`)
	call(admin, "PUT", "/api/stack-values/SHOP_DB", map[string]any{"value": u.String(), "secret": true}, 200)
	call(admin, "POST", "/api/apps", map[string]any{"name": "Shop", "path": "Bad Path", "framework": "react"}, 400)
	var created struct {
		ID, Path string
		Version  int
		Files    map[string]string
		Backends []struct{ Name string }
	}
	json.Unmarshal(call(admin, "POST", "/api/apps", map[string]any{"name": "Shop", "path": "shop", "framework": "react"}, 200), &created)
	call(admin, "POST", "/api/apps", map[string]any{"name": "Shop 2", "path": "shop", "framework": "svelte"}, 409)
	if len(created.Backends) != 1 || created.Backends[0].Name != "hello" || !strings.Contains(created.Files["src/App.tsx"], `from "wmi"`) {
		t.Fatalf("template %+v", created.Backends)
	}
	files := created.Files
	files["backend/total.ts"] = "export async function main(a: number, b: number = 1) {\n  return a + b;\n}\n"
	tables := []map[string]any{{"name": "orders", "connection": "SHOP_DB", "table": "orders", "operations": []string{"select", "insert", "update"}, "columns": []string{"id", "item", "qty"}}}
	json.Unmarshal(call(admin, "PUT", "/api/apps/"+created.ID, map[string]any{"name": "Shop", "description": "Orders", "path": "shop", "files": files, "tables": tables, "version": created.Version}, 200), &created)
	var typed struct{ Types string }
	json.Unmarshal(call(admin, "POST", "/api/apps/types", map[string]any{"files": files, "tables": []string{"orders"}}, 200), &typed)
	if !strings.Contains(typed.Types, "total<T = unknown>(args: {a: number; b?: number}): Promise<T>;") || !strings.Contains(typed.Types, `name: "orders"`) {
		t.Fatalf("types %s", typed.Types)
	}

	// Not deployed yet.
	call(admin, "GET", "/app-api/shop/info", nil, 404)
	res, body := send(admin, "POST", "/api/apps/"+created.ID+"/deploy", map[string]any{"version": created.Version})
	var job struct{ ID string }
	json.Unmarshal(body, &job)
	if res.StatusCode != 202 {
		t.Fatalf("deploy %d %s", res.StatusCode, body)
	}
	waitBuild(job.ID)

	// The page around the app reads where its build is; the files are
	// sandboxed.
	var in info
	json.Unmarshal(call(member, "GET", "/app-api/shop/info", nil, 200), &in)
	if in.Build == "" || in.Preview || in.User.Username != "app-user" || strings.Join(in.Backends, ",") != "hello,total" {
		t.Fatalf("info %+v", in)
	}
	call(anonymous, "GET", "/app-api/shop/info", nil, 401)
	res, body = send(anonymous, "GET", "/app-files/shop/"+in.Build+"/", nil)
	if res.StatusCode != 200 || !strings.Contains(string(body), `<script type="module" src="./assets/main-`) || !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "sandbox allow-scripts") ||
		res.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("index %d %v %s", res.StatusCode, res.Header, body)
	}
	script := strings.Split(strings.Split(string(body), `src="./`)[1], `"`)[0]
	res, body = send(anonymous, "GET", "/app-files/shop/"+in.Build+"/"+script, nil)
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") || !strings.Contains(string(body), `"total"`) {
		t.Fatalf("script %d %v", res.StatusCode, res.Header)
	}
	call(anonymous, "GET", "/app-files/shop/"+platform.ID()+"/index.html", nil, 404)

	// Members call backends; they run as the publisher.
	var r result
	json.Unmarshal(call(member, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": 40, "b": 2}}, 200), &r)
	if string(r.Result) != "42" {
		t.Fatalf("total %s", r.Result)
	}
	call(member, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": "x"}}, 400)
	call(member, "POST", "/app-api/shop/backends/missing", map[string]any{}, 404)
	call(anonymous, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": 1}}, 401)
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/app-api/shop/backends/total", strings.NewReader(`{"args":{"a":1}}`))
	if res, _ := member.Do(req); res.StatusCode != 403 {
		t.Fatalf("a call without the request header: %d", res.StatusCode)
	}
	var actor string
	db.QueryRow(ctx, `SELECT actor FROM jobs WHERE label LIKE 'App Shop: total (for app-user%' ORDER BY sequence DESC LIMIT 1`).Scan(&actor)
	if actor != "apps-admin" {
		t.Fatalf("backends run as %q", actor)
	}

	// Tables: only what the app is allowed.
	call(member, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "insert", "query": map[string]any{"values": []map[string]any{{"item": "tea", "qty": 2}, {"item": "cake", "qty": 1}}}}, 200)
	var rows []map[string]any
	json.Unmarshal(call(member, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "select", "query": map[string]any{"orderBy": "item", "where": map[string]any{"qty": 2}}}, 200), &r)
	json.Unmarshal(r.Result, &rows)
	if len(rows) != 1 || rows[0]["item"] != "tea" || rows[0]["qty"] != 2.0 {
		t.Fatalf("select %s", r.Result)
	}
	if _, ok := rows[0]["note"]; ok {
		t.Fatal("columns outside the allowed list are not read")
	}
	call(member, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "select", "query": map[string]any{"columns": []string{"note"}}}, 400)
	call(member, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "select", "query": map[string]any{"where": map[string]any{`qty"; DROP TABLE orders; --`: 1}}}, 400)
	call(member, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "update", "query": map[string]any{"values": map[string]any{"qty": 9}}}, 400)
	json.Unmarshal(call(member, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "update", "query": map[string]any{"values": map[string]any{"qty": 3}, "where": map[string]any{"item": "tea"}}}, 200), &r)
	if !strings.Contains(string(r.Result), `"affected":1`) {
		t.Fatalf("update %s", r.Result)
	}
	call(member, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "delete", "query": map[string]any{"where": map[string]any{"id": 1}}}, 403)
	call(member, "POST", "/app-api/shop/tables/customers", map[string]any{"action": "select"}, 404)

	// A preview of unsaved changes, for administrators only.
	files["backend/total.ts"] = "export async function main(a: number, b: number = 1) {\n  return (a + b) * 10;\n}\n"
	res, body = send(admin, "POST", "/api/apps/"+created.ID+"/preview", map[string]any{"files": files})
	preview := res.Header.Get("X-WMI-Build")
	json.Unmarshal(body, &job)
	if res.StatusCode != 202 || preview == "" {
		t.Fatalf("preview %d %s", res.StatusCode, body)
	}
	waitBuild(job.ID)
	json.Unmarshal(call(admin, "GET", "/app-api/shop/info?preview="+preview, nil, 200), &in)
	if !in.Preview || in.Build != preview {
		t.Fatalf("preview info %+v", in)
	}
	call(member, "GET", "/app-api/shop/info?preview="+preview, nil, 404)
	json.Unmarshal(call(admin, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": 1}, "preview": preview}, 200), &r)
	if string(r.Result) != "20" {
		t.Fatalf("preview total %s", r.Result)
	}
	json.Unmarshal(call(member, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": 1}}, 200), &r)
	if string(r.Result) != "2" {
		t.Fatalf("the deployed build still answers: %s", r.Result)
	}
	// The CLI's dev server runs local backend source.
	json.Unmarshal(call(admin, "POST", "/api/apps/"+created.ID+"/backends/total/test", map[string]any{"script": "export function main(a: number) { return -a; }", "args": map[string]any{"a": 5}}, 200), &r)
	if string(r.Result) != "-5" {
		t.Fatalf("test backend %s", r.Result)
	}

	// The viewer policy: backends run as whoever uses the app.
	var cur struct{ Version int }
	json.Unmarshal(call(admin, "GET", "/api/apps/"+created.ID, nil, 200), &cur)
	call(admin, "PUT", "/api/apps/"+created.ID, map[string]any{"name": "Shop", "path": "shop", "tables": tables, "runAs": "viewer", "version": cur.Version}, 200)
	call(member, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": 1}}, 403)
	call(admin, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": 1}}, 200)

	// Anonymous apps need the setting.
	call(admin, "PUT", "/api/apps/"+created.ID, map[string]any{"name": "Shop", "path": "shop", "tables": tables, "access": "anonymous", "runAs": "viewer", "version": cur.Version + 1}, 400)
	call(admin, "PUT", "/api/apps/"+created.ID, map[string]any{"name": "Shop", "path": "shop", "tables": tables, "access": "anonymous", "version": cur.Version + 1}, 200)
	call(anonymous, "GET", "/app-api/shop/info", nil, 401)
	call(admin, "PUT", "/api/apps/settings", map[string]any{"anonymous": true}, 200)
	// Access is part of what a deploy publishes: saving it changes nothing
	// until the app is deployed again.
	call(anonymous, "GET", "/app-api/shop/info", nil, 401)
	res, body = send(admin, "POST", "/api/apps/"+created.ID+"/deploy", map[string]any{"version": cur.Version + 2})
	json.Unmarshal(body, &job)
	if res.StatusCode != 202 {
		t.Fatalf("redeploy %d %s", res.StatusCode, body)
	}
	waitBuild(job.ID)
	json.Unmarshal(call(anonymous, "GET", "/app-api/shop/info", nil, 200), &in)
	if !in.User.Anonymous {
		t.Fatalf("anonymous info %+v", in)
	}
	json.Unmarshal(call(anonymous, "POST", "/app-api/shop/backends/total", map[string]any{"args": map[string]any{"a": 4}}, 200), &r)
	if string(r.Result) != "5" {
		t.Fatalf("anonymous total %s", r.Result)
	}

	// Apps are workspace items.
	var items []struct{ Kind, Name, Detail string }
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+workspaces.DefaultID+"/items", nil, 200), &items)
	found := false
	for _, it := range items {
		found = found || (it.Kind == "app" && it.Name == "Shop" && strings.Contains(it.Detail, "/apps/shop"))
	}
	if !found {
		t.Fatalf("catalog %+v", items)
	}
	var builds []build
	json.Unmarshal(call(admin, "GET", "/api/apps/"+created.ID+"/builds", nil, 200), &builds)
	if len(builds) != 3 || builds[1].ID != preview || builds[0].State != "succeeded" || builds[2].State != "succeeded" {
		t.Fatalf("builds %+v", builds)
	}
	json.Unmarshal(call(admin, "GET", "/api/apps/"+created.ID, nil, 200), &cur)
	call(admin, "DELETE", "/api/apps/"+created.ID, map[string]any{"version": cur.Version}, 200)
	call(member, "GET", "/app-api/shop/info", nil, 404)
}
