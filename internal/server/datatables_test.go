package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestDataTables covers a workspace's data tables on a real PostgreSQL
// database: choosing it with a search path, roles, schema changes with a
// preview, browsing and editing rows by primary key, parameterized queries
// from Database Studio and from a run, read-only queries, and each table's
// recorded reads and writes.
func TestDataTables(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "datatables", 46)
	call, db := core.call, core.db
	// The data lives in a schema of its own in the same database.
	data := "dt_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	if _, err := db.Exec(ctx, "CREATE SCHEMA "+data); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(context.Background(), "DROP SCHEMA "+data+" CASCADE") })
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Data"}, 200))
	people := map[string]*http.Client{}
	for name, role := range map[string]string{"dana": "developer", "oscar": "operator", "vic": "viewer"} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		people[name] = core.login(t, name)
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	dana, oscar, vic := people["dana"], people["oscar"], people["vic"]
	base := "/api/workspaces/" + ws + "/datatables"

	pg, _ := url.Parse(raw)
	port := 5432.0
	if p := pg.Port(); p != "" {
		json.Unmarshal([]byte(p), &port)
	}
	resource := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "warehouse", "type": "postgresql", "value": map[string]any{
		"host": pg.Hostname(), "port": port, "user": pg.User.Username(), "password": databasePassword(pg), "dbname": strings.TrimPrefix(pg.Path, "/"), "sslmode": "disable"}}, 200))
	call(vic, "POST", base+"/query", map[string]any{"sql": "select 1"}, 403)
	call(dana, "POST", base+"/query", map[string]any{"sql": "select 1"}, 409)
	call(dana, "PUT", base, map[string]any{"resourceId": resource}, 403)
	call(root, "PUT", base, map[string]any{"resourceId": resource, "searchPath": []string{"bad schema"}}, 400)
	var cfg struct {
		Configured bool
		SearchPath []string
	}
	json.Unmarshal(call(root, "PUT", base, map[string]any{"resourceId": resource, "searchPath": []string{data}}, 200), &cfg)
	if !cfg.Configured || cfg.SearchPath[0] != data {
		t.Fatalf("config %+v", cfg)
	}

	// Schema changes from the form, previewed first.
	create := map[string]any{"action": "create_table", "schema": data, "table": "orders", "preview": true, "columns": []map[string]any{
		{"name": "id", "type": "bigserial", "key": true}, {"name": "item", "type": "text"}, {"name": "qty", "type": "integer", "default": "0"}}}
	var changed struct {
		SQL     string
		Applied bool
	}
	json.Unmarshal(call(dana, "POST", base+"/change", create, 200), &changed)
	if changed.Applied || !strings.Contains(changed.SQL, `"qty" integer NOT NULL DEFAULT 0`) {
		t.Fatalf("preview %+v", changed)
	}
	call(oscar, "POST", base+"/change", create, 403)
	create["preview"] = false
	json.Unmarshal(call(dana, "POST", base+"/change", create, 200), &changed)
	if !changed.Applied {
		t.Fatal("not applied")
	}
	call(dana, "POST", base+"/change", map[string]any{"action": "add_column", "schema": data, "table": "orders", "columns": []map[string]any{{"name": "note", "type": "text", "nullable": true}}}, 200)
	var schemas []struct {
		Name   string
		Tables []struct {
			Name    string
			Key     []string
			Columns []struct{ Name, Type string }
		}
	}
	json.Unmarshal(call(dana, "GET", base+"/schema", nil, 200), &schemas)
	if len(schemas) == 0 || schemas[0].Name != data || len(schemas[0].Tables) != 1 || schemas[0].Tables[0].Key[0] != "id" || len(schemas[0].Tables[0].Columns) != 4 {
		t.Fatalf("schema %+v", schemas)
	}
	call(vic, "GET", base+"/schema", nil, 403)

	// Rows by primary key.
	var result struct {
		Columns []struct{ Name string }
		Rows    [][]any
		Reads   []string
		Writes  []string
	}
	json.Unmarshal(call(dana, "POST", base+"/rows", map[string]any{"schema": data, "table": "orders", "values": map[string]any{"item": "lamp", "qty": 2}}, 200), &result)
	if len(result.Rows) != 1 || result.Rows[0][1] != "lamp" {
		t.Fatalf("insert %+v", result)
	}
	call(dana, "POST", base+"/rows", map[string]any{"schema": data, "table": "orders", "values": map[string]any{"item": "desk"}}, 200)
	call(dana, "PUT", base+"/rows", map[string]any{"schema": data, "table": "orders", "key": map[string]any{"id": 1}, "values": map[string]any{"qty": 5}}, 200)
	call(dana, "PUT", base+"/rows", map[string]any{"schema": data, "table": "orders", "key": map[string]any{"id": 99}, "values": map[string]any{"qty": 5}}, 409)
	call(dana, "PUT", base+"/rows", map[string]any{"schema": data, "table": "orders", "values": map[string]any{"qty": 5}}, 400)
	json.Unmarshal(call(dana, "GET", base+"/rows?schema="+data+"&table=orders&order=id", nil, 200), &result)
	if len(result.Rows) != 2 || result.Rows[0][2] != 5.0 || result.Rows[1][2] != 0.0 {
		t.Fatalf("browse %+v", result.Rows)
	}
	call(dana, "GET", base+"/rows?schema="+data+"&table=orders;drop", nil, 400)

	// Parameterized queries, and read-only ones.
	json.Unmarshal(call(dana, "POST", base+"/query", map[string]any{"sql": "SELECT item, qty FROM orders WHERE qty > $1 ORDER BY item", "params": []any{1}}, 200), &result)
	if len(result.Rows) != 1 || result.Rows[0][0] != "lamp" || result.Reads[0] != data+".orders" {
		t.Fatalf("query %+v", result)
	}
	call(dana, "POST", base+"/query", map[string]any{"sql": "INSERT INTO orders(item) VALUES('x')", "readOnly": true}, 400)
	call(oscar, "POST", base+"/query", map[string]any{"sql": "SELECT 1"}, 403)

	// A run queries through wmi.datatable.
	script := "export async function main() {\n" +
		"  const added = await wmi.datatable.exec(\"INSERT INTO orders(item, qty) VALUES ($1, $2)\", \"chair\", 4);\n" +
		"  const rows = await wmi.datatable.query<{ item: string; qty: number }>(\"SELECT item, qty FROM orders WHERE qty >= $1 ORDER BY item\", 4);\n" +
		"  return { added, items: rows.map((r) => r.item) };\n}\n"
	actionID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "orders", "script": script}, 200))
	var job struct{ ID string }
	json.Unmarshal(call(root, "POST", "/api/actions/"+actionID+"/run", map[string]any{"version": 1}, 202), &job)
	for {
		var j struct{ State, Output string }
		json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
		if j.State == "pending" || j.State == "running" {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var r struct{ Result json.RawMessage }
		json.Unmarshal(call(root, "GET", "/api/actions/"+actionID+"/runs/"+job.ID+"/result", nil, 200), &r)
		if j.State != "succeeded" || string(r.Result) != `{"added":1,"items":["chair","lamp"]}` {
			t.Fatalf("run %s %s %s", j.State, r.Result, j.Output)
		}
		break
	}

	// Each table's recorded use.
	var assets []struct {
		Name          string
		Reads, Writes int
		LastWriteJob  *string
	}
	json.Unmarshal(call(vic, "GET", base+"/assets", nil, 200), &assets)
	if len(assets) != 1 || assets[0].Name != data+".orders" || assets[0].Reads < 3 || assets[0].Writes < 4 || assets[0].LastWriteJob == nil || *assets[0].LastWriteJob != job.ID {
		t.Fatalf("assets %+v", assets)
	}
	call(dana, "DELETE", base+"/rows", map[string]any{"schema": data, "table": "orders", "key": map[string]any{"id": 2}}, 200)
	call(dana, "POST", base+"/change", map[string]any{"action": "drop_table", "schema": data, "table": "orders"}, 200)
}

// databasePassword is the test database's password, or any text where the
// server asks for none.
func databasePassword(u *url.URL) string {
	if password, set := u.User.Password(); set {
		return password
	}
	return "unused"
}
