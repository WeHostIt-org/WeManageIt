package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/objectstore/fakestore"
)

// TestSQLFiles writes the results of SQL scripts on a real PostgreSQL to
// the workspace's storage, reads such files as inputs, and refuses a
// workspace without storage and scripts without rows.
func TestSQLFiles(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	endpoint, bucket := fakestore.S3(t)
	core := newInstance(t, ctx, raw, "", "sqlfiles", 46)
	call := core.call
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Data"}, 200))
	u, _ := url.Parse(raw)
	port := 5432
	if n, err := strconv.Atoi(u.Port()); err == nil {
		port = n
	}
	call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "pg", "type": "postgresql", "value": map[string]any{
		"host": u.Hostname(), "port": port, "user": u.User.Username(), "password": databasePassword(u), "dbname": strings.TrimPrefix(u.Path, "/"), "sslmode": "disable"}}, 200)

	run := func(name, script string, args map[string]any) (state, output string, result map[string]any) {
		t.Helper()
		var inferred struct{ Schema json.RawMessage }
		json.Unmarshal(call(root, "POST", "/api/actions/infer", map[string]any{"runtime": "sql", "script": script}, 200), &inferred)
		body := map[string]any{"workspaceId": ws, "name": name, "runtime": "sql", "script": script, "settings": map[string]any{"connection": "$res:pg", "dialect": "postgresql"}}
		if len(args) > 0 {
			body["schema"] = inferred.Schema
		} else {
			args = map[string]any{}
		}
		id := idOf(call(root, "POST", "/api/actions", body, 200))
		var job struct{ ID string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+id+"/run", map[string]any{"version": 1, "arguments": args}, 202), &job)
		for {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
			if j.State == "pending" || j.State == "running" {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			var out struct{ Result map[string]any }
			json.Unmarshal(call(root, "GET", "/api/actions/"+id+"/runs/"+job.ID+"/result", nil, 200), &out)
			return j.State, j.Output, out.Result
		}
	}

	if state, output, _ := run("early", "-- s3\nSELECT 1", nil); state != "failed" || !strings.Contains(output, "torage") {
		t.Fatalf("without storage: %s %s", state, output)
	}
	store := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "files", "type": "s3", "value": map[string]any{
		"bucket": "bucket", "endpoint": endpoint, "accessKeyId": "access", "secretAccessKey": "secret", "pathStyle": true}}, 200))
	call(root, "PUT", "/api/workspaces/"+ws+"/storage", map[string]any{"resourceId": store}, 200)

	// More rows than a result table keeps, from the script's last query.
	state, output, result := run("export", "-- s3 prefix=exports format=csv name=orders\nSELECT 'first';\nSELECT g AS id, 'order ' || g AS name, g % 2 = 0 AS even FROM generate_series(1, 2500) g", nil)
	if state != "succeeded" || result["s3"] != "exports/orders.csv" || result["rows"] != float64(2500) || !strings.Contains(output, "2480 more rows not shown") {
		t.Fatalf("export: %s %s %v", state, output, result)
	}
	csv, ok := bucket.Get("exports/orders.csv")
	if lines := strings.Split(strings.TrimSpace(string(csv)), "\n"); !ok || len(lines) != 2501 || lines[0] != "id,name,even" || lines[2500] != "2500,order 2500,t" {
		t.Fatalf("file: %d lines", len(lines))
	}

	// The file as an input, with a second file as the result.
	state, output, result = run("read", "-- $1 orders (file)\n-- $2 least (int)\n-- s3 format=json name=summary\nSELECT count(*) AS n, sum(id) AS total, now() IS NOT NULL AS ok, jsonb_build_object('a', 1) AS doc, NULL::text AS none FROM jsonb_to_recordset($1::jsonb) AS o(id integer, name text) WHERE id > $2",
		map[string]any{"orders": map[string]any{"s3": "exports/orders.csv"}, "least": 2498})
	if state != "succeeded" || result["s3"] != "results/summary.json" {
		t.Fatalf("read: %s %s %v", state, output, result)
	}
	if got, _ := bucket.Get("results/summary.json"); string(got) != "[\n{\"n\":2,\"total\":4999,\"ok\":true,\"doc\":{\"a\":1},\"none\":null}\n]\n" {
		t.Fatalf("summary: %s", got)
	}
	// Who wrote and read the file is on record.
	var files struct {
		Objects []struct {
			Key   string
			Reads int
		}
	}
	listed := call(root, "GET", "/api/workspaces/"+ws+"/storage/objects?prefix=exports/", nil, 200)
	json.Unmarshal(listed, &files)
	if !strings.Contains(string(listed), "exports/orders.csv") {
		t.Fatalf("listed: %s", listed)
	}

	if state, output, _ = run("missing", "-- $1 orders (file)\nSELECT $1::text", map[string]any{"orders": map[string]any{"s3": "none.csv"}}); state != "failed" || !strings.Contains(output, "no such file") {
		t.Fatalf("missing: %s %s", state, output)
	}
	if state, output, _ = run("empty", "-- s3\nCREATE TEMP TABLE x(a int)", nil); state != "failed" || !strings.Contains(output, "returned no rows") {
		t.Fatalf("no rows: %s %s", state, output)
	}
}
