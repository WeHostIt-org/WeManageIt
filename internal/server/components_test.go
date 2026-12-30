package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/components"
	"wemanageit/internal/objectstore/fakestore"
)

// TestComponentCatalog shares a script from one workspace, has it sent back
// and approved, adds it to another and updates the copy, which keeps its own
// name and arguments; adds every component that comes with WeManageIt and runs two of
// them; and reads a community source, keeping what it had when it breaks.
func TestComponentCatalog(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	endpoint, bucket := fakestore.S3(t)
	core := newInstance(t, ctx, raw, deno, "components", 47)
	call := core.call
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	shop := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Shop"}, 200))
	finance := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Finance"}, 200))
	people := map[string]*http.Client{}
	for name, in := range map[string][2]string{"dana": {shop, "developer"}, "kim": {finance, "developer"}, "vic": {finance, "viewer"}} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		people[name] = core.login(t, name)
		call(root, "POST", "/api/workspaces/"+in[0]+"/invitations", map[string]string{"username": name, "role": in[1]}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	dana, kim, vic := people["dana"], people["kim"], people["vic"]
	at := func(ws string) string { return "/api/workspaces/" + ws + "/components" }
	catalog := func(c *http.Client, ws string) (out components.Catalog) {
		t.Helper()
		json.Unmarshal(call(c, "GET", at(ws), nil, 200), &out)
		return out
	}
	refused := func(c *http.Client, method, path string, body any, status int, text string) {
		t.Helper()
		if got := string(call(c, method, path, body, status)); !strings.Contains(got, text) {
			t.Fatalf("%s %s: %s, without %q", method, path, got, text)
		}
	}

	// Sharing: what belongs to the workspace stays there, and keys do not
	// get in.
	script := map[string]any{"workspaceId": shop, "name": "refund", "description": "", "script": "export async function main(order: string) {\n  const key = \"ghp_" + strings.Repeat("a1B2c3", 6) + "\";\n  return order;\n}\n",
		"schema": map[string]any{"type": "object", "properties": map[string]any{"order": map[string]any{"type": "string"}}}, "arguments": map[string]any{"order": "private-default"}}
	refund := idOf(call(dana, "POST", "/api/actions", script, 200))
	share := map[string]any{"kind": "script", "itemId": refund, "name": "Refund an Order", "description": "Refunds one order", "note": "First version"}
	refused(dana, "POST", at(shop), share, 400, "Line 2 of Script looks like a Git token")
	script["version"], script["script"] = 1, "export async function main(order: string) {\n  await fetch(\"https://pay.shop.test/refund\");\n  return order;\n}\n"
	call(dana, "PUT", "/api/actions/"+refund, script, 200)
	refused(kim, "POST", at(finance), share, 403, "permission")
	refused(vic, "POST", at(finance), share, 403, "developer")
	var shared components.Card
	json.Unmarshal(call(dana, "POST", at(shop), share, 201), &shared)
	if shared.Version != "1" || shared.State != "waiting" || shared.Workspace != "Shop" || shared.Detail != "TypeScript" || strings.Join(shared.Asks, ";") != "Network: pay.shop.test" {
		t.Fatalf("shared %+v", shared)
	}
	one := func(ws string) string { return at(ws) + "/" + shared.ID }

	// Only whoever shared it and administrators see it before it is approved.
	if c := catalog(kim, finance); len(c.Approved)+len(c.Waiting) != 0 || c.Reviewer || !c.CanAdd {
		t.Fatalf("kim sees %+v", c)
	}
	refused(kim, "GET", one(finance)+"?version=1", nil, 404, "")
	refused(kim, "POST", one(finance)+"/add", map[string]any{"version": "1"}, 404, "")
	if c := catalog(dana, shop); len(c.Waiting) != 1 || !c.Waiting[0].Mine {
		t.Fatalf("dana sees %+v", c.Waiting)
	}
	refused(dana, "POST", one(shop)+"/review", map[string]any{"version": "1", "approve": true}, 403, "Administrators")
	refused(root, "POST", one(shop)+"/review", map[string]any{"version": "1", "approve": false}, 400, "what should change")
	call(root, "POST", one(shop)+"/review", map[string]any{"version": "1", "approve": false, "note": "Take the limit as an input"}, 200)
	if c := catalog(dana, shop); c.Waiting[0].State != "sent_back" || c.Waiting[0].ReviewNote != "Take the limit as an input" || len(catalog(root, shop).Waiting) != 0 {
		t.Fatalf("sent back %+v", c.Waiting)
	}

	// The next version is approved, and another workspace adds it.
	script["version"], script["script"] = 2, "export async function main(order: string, limit = 100) {\n  return `${order} up to ${limit}`;\n}\n"
	call(dana, "PUT", "/api/actions/"+refund, script, 200)
	json.Unmarshal(call(dana, "POST", at(shop), share, 201), &shared)
	if shared.Version != "2" {
		t.Fatalf("next version %+v", shared)
	}
	refused(root, "POST", one(shop)+"/review", map[string]any{"version": "1", "approve": true}, 409, "no longer waiting")
	call(root, "POST", one(shop)+"/review", map[string]any{"version": "2", "approve": true}, 200)
	refused(vic, "POST", one(finance)+"/add", map[string]any{"version": "2"}, 403, "developer")
	refused(kim, "POST", one(finance)+"/add", map[string]any{"version": "1"}, 409, "version 2 now")
	var added components.AddResult
	json.Unmarshal(call(kim, "POST", one(finance)+"/add", map[string]any{"version": "2", "name": "finance-refund"}, 200), &added)
	type action struct {
		WorkspaceID, Name, Script string
		Version                   int
		Arguments                 map[string]any
	}
	read := func(id string) (a action) {
		t.Helper()
		json.Unmarshal(call(kim, "GET", "/api/actions/"+id, nil, 200), &a)
		return a
	}
	if a := read(added.ItemID); a.WorkspaceID != finance || a.Name != "finance-refund" || a.Script != script["script"] || len(a.Arguments) != 0 {
		t.Fatalf("copy %+v", a)
	}
	if c := catalog(kim, finance); len(c.Approved) != 1 || c.Approved[0].Added == nil || c.Approved[0].Added.Update || c.Approved[0].Added.Changed {
		t.Fatalf("added %+v", c.Approved)
	}

	// Version 3, compared with version 2. An edited copy is replaced only
	// when asked, and keeps its name and settings.
	script["version"], script["script"] = 3, "export async function main(order: string, limit = 50) {\n  return `${order} up to ${limit}`;\n}\n"
	call(dana, "PUT", "/api/actions/"+refund, script, 200)
	call(dana, "POST", at(shop), share, 201)
	var detail components.Detail
	json.Unmarshal(call(root, "GET", one(shop)+"?version=3", nil, 200), &detail)
	if detail.PreviousVersion != "2" || !strings.Contains(detail.Files[0].Text, "limit = 50") || !strings.Contains(detail.Previous[0].Text, "limit = 100") {
		t.Fatalf("compared %+v", detail)
	}
	call(root, "POST", one(shop)+"/review", map[string]any{"version": "3", "approve": true, "note": ""}, 200)
	a := read(added.ItemID)
	call(kim, "PUT", "/api/actions/"+added.ItemID, map[string]any{"name": a.Name, "version": a.Version, "script": a.Script + "// ours\n", "arguments": map[string]any{"order": "7"}}, 200)
	if c := catalog(kim, finance).Approved[0].Added; !c.Update || !c.Changed || c.Version != "2" {
		t.Fatalf("an update %+v", c)
	}
	refused(kim, "POST", one(finance)+"/add", map[string]any{"version": "3"}, 409, "was edited")
	call(kim, "POST", one(finance)+"/add", map[string]any{"version": "3", "replace": true}, 200)
	if a = read(added.ItemID); a.Name != "finance-refund" || a.Script != script["script"] || a.Arguments["order"] != "7" {
		t.Fatalf("updated %+v", a)
	}

	// Everything that comes with WeManageIt can be added.
	u, _ := url.Parse(raw)
	port := 5432
	if n, err := strconv.Atoi(u.Port()); err == nil {
		port = n
	}
	db := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": finance, "name": "pg", "type": "postgresql", "value": map[string]any{
		"host": u.Hostname(), "port": port, "user": u.User.Username(), "password": databasePassword(u), "dbname": strings.TrimPrefix(u.Path, "/"), "sslmode": "disable"}}, 200))
	items := map[string]string{}
	for _, c := range catalog(kim, finance).Community {
		if c.Description == "" || c.Detail == "" || c.Source == "" {
			t.Errorf("community card %+v", c)
		}
		var r components.AddResult
		json.Unmarshal(call(kim, "POST", at(finance)+"/"+c.ID+"/add", map[string]any{"version": c.Version, "connection": map[bool]string{true: "$res:pg"}[c.Detail == "SQL"]}, 200), &r)
		items[c.ID] = r.ItemID
	}
	if len(items) < 9 {
		t.Fatalf("community %v", items)
	}
	for _, c := range catalog(kim, finance).Community {
		if c.Added == nil || c.Added.ItemID != items[c.ID] || c.Added.Update || c.Added.Changed {
			t.Errorf("%s: %+v", c.ID, c.Added)
		}
	}
	// A flow's update keeps the credentials of its steps, and any item its place.
	call(kim, "POST", at(finance)+"/builtin.request-with-approval/add", map[string]any{"version": "1.0"}, 200)

	// Two of them at work: a CSV file into a data table, and a SQL script.
	store := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": finance, "name": "files", "type": "s3", "value": map[string]any{
		"bucket": "bucket", "endpoint": endpoint, "accessKeyId": "access", "secretAccessKey": "secret", "pathStyle": true}}, 200))
	call(root, "PUT", "/api/workspaces/"+finance+"/storage", map[string]any{"resourceId": store}, 200)
	data := "/api/workspaces/" + finance + "/datatables"
	sch := "components_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	call(root, "PUT", data, map[string]any{"resourceId": db, "searchPath": []string{"public"}}, 200)
	call(root, "POST", data+"/change", map[string]any{"action": "create_schema", "schema": sch}, 200)
	call(root, "PUT", data, map[string]any{"resourceId": db, "searchPath": []string{sch}}, 200)
	defer call(root, "POST", data+"/query", map[string]any{"sql": `DROP SCHEMA "` + sch + `" CASCADE`}, 200)
	call(root, "POST", data+"/query", map[string]any{"sql": "CREATE TABLE orders(id integer, note text, total numeric)"}, 200)
	bucket.Put("orders.csv", []byte("\xef\xbb\xbfid,note,total\r\n1,\"two\nlines, \"\"quoted\"\"\",10.5\r\n2,,\r\n"))
	run := func(id string, args map[string]any) string {
		t.Helper()
		var job struct{ ID string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+id+"/run", map[string]any{"version": read(id).Version, "arguments": args}, 202), &job)
		for {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
			if j.State == "pending" || j.State == "running" {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			if j.State != "succeeded" {
				t.Fatalf("run: %s", j.Output)
			}
			return string(call(root, "GET", "/api/actions/"+id+"/runs/"+job.ID+"/result", nil, 200))
		}
	}
	if got := run(items["builtin.csv-to-table"], map[string]any{"file": map[string]any{"s3": "orders.csv"}, "table": "orders"}); !strings.Contains(got, `"rows":2`) {
		t.Fatalf("loaded %s", got)
	}
	if got := string(call(root, "POST", data+"/query", map[string]any{"sql": "SELECT count(total) AS totals, max(note) AS note FROM orders WHERE id > 0"}, 200)); !strings.Contains(got, `two\nlines, \"quoted\"`) {
		t.Fatalf("rows %s", got)
	}
	if got := run(items["builtin.largest-tables"], map[string]any{"most": 5}); !strings.Contains(got, "table-row") {
		t.Fatalf("largest %s", got)
	}

	// Community sources: administrators add them, their index is checked,
	// and what was read stays when it breaks.
	var entry components.Community
	json.Unmarshal(call(kim, "GET", one(finance)+"/export", nil, 200), &entry)
	if entry.ID != "refund-an-order" || entry.Body.Script != script["script"] {
		t.Fatalf("exported %+v", entry)
	}
	index := map[string]any{"components": []any{entry}}
	status := 200
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(index)
	}))
	defer srv.Close()
	const sources = "/api/component-sources"
	refused(root, "POST", sources, map[string]any{"name": "Ours", "url": srv.URL}, 400, "must be public")
	core.app.Components.HTTP = srv.Client()
	refused(kim, "POST", sources, map[string]any{"name": "Ours", "url": srv.URL}, 403, "")
	refused(root, "POST", sources, map[string]any{"name": "Ours", "url": "http://x.test"}, 400, "https")
	entry.Version = "latest"
	index["components"] = []any{entry}
	refused(root, "POST", sources, map[string]any{"name": "Ours", "url": srv.URL}, 400, "refund-an-order")
	entry.Version = "1.4"
	index["components"] = []any{entry}
	var list []components.Source
	json.Unmarshal(call(root, "POST", sources, map[string]any{"name": "Ours", "url": srv.URL}, 200), &list)
	if len(list) != 2 || list[1].Components != 1 {
		t.Fatalf("sources %+v", list)
	}
	status = 503
	refused(root, "POST", sources+"/"+list[1].ID+"/refresh", nil, 502, "answered 503")
	found := 0
	for _, c := range catalog(kim, finance).Community {
		if c.ID == list[1].ID+".refund-an-order" && c.Source == "Ours" && c.Version == "1.4" {
			found++
		}
	}
	if found != 1 {
		t.Fatal("the source's component is gone")
	}
	call(root, "DELETE", sources+"/"+list[1].ID, nil, 200)

	// Withdrawing and removing. Copies stay.
	json.Unmarshal(call(dana, "POST", at(shop), share, 201), &shared)
	refused(kim, "DELETE", one(finance)+"?version="+shared.Version, nil, 404, "")
	call(dana, "DELETE", one(shop)+"?version="+shared.Version, nil, 200)
	refused(dana, "DELETE", one(shop), nil, 403, "Administrators")
	call(root, "DELETE", one(shop), nil, 200)
	if c := catalog(kim, finance); len(c.Approved) != 0 || read(added.ItemID).Name == "" {
		t.Fatalf("after removing %+v", c.Approved)
	}
}
