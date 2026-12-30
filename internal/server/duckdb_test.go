package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/duckdb"
	"wemanageit/internal/objectstore/fakestore"
	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
	"wemanageit/internal/worker"
)

// runToken signs S3 requests in with a run's token, as DuckDB does.
type runToken string

func (k runToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Amz-Security-Token", string(k))
	return http.DefaultTransport.RoundTrip(r)
}

// TestDuckDBWorkspace covers how DuckDB reaches its workspace: macro
// libraries, where DuckLake tables are kept, and a run on a worker whose
// script gets its connections in front, reads and writes the workspace's
// storage through Core with nothing but its own token, and loses that
// access when it ends. The worker's DuckDB is a stand-in; the scripts
// themselves run in a real one in the pipelines package.
func TestDuckDBWorkspace(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	// The stand-in keeps the script it gets, and ends when told to.
	bin := t.TempDir()
	shim := "#!/bin/sh\nfor f; do :; done\ncp \"$f\" '" + bin + "/got.tmp' && mv '" + bin + "/got.tmp' '" + bin + "/got.sql'\ni=0\nwhile [ ! -f '" + bin + "/go' ] && [ $i -lt 600 ]; do sleep 0.05; i=$((i+1)); done\nrm -f '" + bin + "/go'\nprintf '[{\"ok\":true}]' > \"$(dirname \"$f\")/result.json\"\n"
	if err := os.WriteFile(filepath.Join(bin, "duckdb"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	s3URL, bucket := fakestore.S3(t)
	core := newInstance(t, ctx, raw, deno, "duckdb", 49)
	call, db := core.call, core.db
	short := strings.ReplaceAll(platform.ID(), "-", "")[:12]
	data, catalog := "duck_"+short, "lake_"+short
	if _, err := db.Exec(ctx, `CREATE SCHEMA `+data); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+data+" CASCADE; DROP SCHEMA IF EXISTS "+catalog+" CASCADE")
	})
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Lake"}, 200))
	other := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Other"}, 200))
	people := map[string]*http.Client{}
	for name, role := range map[string]string{"dana": "developer", "vic": "viewer"} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		people[name] = core.login(t, name)
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	dana, vic := people["dana"], people["vic"]

	// Macro libraries: developers write them, members read them, and they
	// define macros only.
	macros := "/api/workspaces/" + ws + "/duckdb-macros"
	lib := map[string]any{"name": "money", "description": "Rounding", "script": "CREATE MACRO cents(x) AS round(x * 100);\nCREATE MACRO big(n) AS TABLE SELECT n;"}
	call(vic, "POST", macros, lib, 403)
	call(dana, "POST", macros, map[string]any{"name": "bad", "script": "DROP TABLE x"}, 400)
	call(dana, "POST", macros, map[string]any{"name": "Bad Name", "script": lib["script"]}, 400)
	var library duckdb.Library
	json.Unmarshal(call(dana, "POST", macros, lib, 200), &library)
	if strings.Join(library.Macros, " ") != "cents big" || library.Version != 1 {
		t.Fatalf("library %+v", library)
	}
	call(dana, "POST", macros, lib, 409)
	lib["version"] = 1
	lib["description"] = "Rounding money"
	call(dana, "PUT", macros+"/"+library.ID, lib, 200)
	call(dana, "PUT", macros+"/"+library.ID, lib, 409)
	var libraries []duckdb.Library
	json.Unmarshal(call(vic, "GET", macros, nil, 200), &libraries)
	if len(libraries) != 1 || libraries[0].Description != "Rounding money" || libraries[0].Version != 2 {
		t.Fatalf("libraries %+v", libraries)
	}
	call(root, "GET", "/api/workspaces/"+other+"/duckdb-macros", nil, 200)
	call(dana, "GET", "/api/workspaces/"+other+"/duckdb-macros", nil, 404)

	// DuckLake tables need the workspace's storage and data tables.
	lake := "/api/workspaces/" + ws + "/ducklake"
	call(dana, "PUT", lake, map[string]any{"folder": "lake", "schema": catalog}, 403)
	call(root, "PUT", lake, map[string]any{"folder": "lake", "schema": catalog}, 409)
	stored := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "bucket", "type": "s3", "value": map[string]any{
		"bucket": "bucket", "endpoint": s3URL, "accessKeyId": "access", "secretAccessKey": "bucket-secret-55", "pathStyle": true}}, 200))
	call(root, "PUT", "/api/workspaces/"+ws+"/storage", map[string]any{"resourceId": stored, "prefix": "wmi"}, 200)
	pg, _ := url.Parse(raw)
	port := 5432.0
	if p := pg.Port(); p != "" {
		json.Unmarshal([]byte(p), &port)
	}
	resource := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "warehouse", "type": "postgresql", "value": map[string]any{
		"host": pg.Hostname(), "port": port, "user": pg.User.Username(), "password": databasePassword(pg), "dbname": strings.TrimPrefix(pg.Path, "/"), "sslmode": "disable"}}, 200))
	call(root, "PUT", "/api/workspaces/"+ws+"/datatables", map[string]any{"resourceId": resource, "searchPath": []string{data}}, 200)
	call(root, "PUT", lake, map[string]any{"folder": "../up", "schema": catalog}, 400)
	var l duckdb.Lake
	json.Unmarshal(call(root, "PUT", lake, map[string]any{"folder": "lake", "schema": catalog}, 200), &l)
	if !l.Configured || !l.Ready || l.Error != "" || len(l.Tables) != 0 || l.ConfiguredBy != "root" {
		t.Fatalf("lake %+v", l)
	}
	// Its tables are read from the catalog DuckLake keeps.
	if _, err := db.Exec(ctx, strings.ReplaceAll(`
CREATE TABLE @.ducklake_schema(schema_id bigint,schema_uuid uuid,begin_snapshot bigint,end_snapshot bigint,schema_name text);
CREATE TABLE @.ducklake_table(table_id bigint,table_uuid uuid,begin_snapshot bigint,end_snapshot bigint,schema_id bigint,table_name text);
CREATE TABLE @.ducklake_table_stats(table_id bigint,record_count bigint,next_row_id bigint,file_size_bytes bigint);
CREATE TABLE @.ducklake_column(column_id bigint,begin_snapshot bigint,end_snapshot bigint,table_id bigint,column_name text,parent_column bigint);
CREATE TABLE @.ducklake_data_file(data_file_id bigint,table_id bigint,begin_snapshot bigint,end_snapshot bigint,file_size_bytes bigint);
INSERT INTO @.ducklake_schema VALUES (0,NULL,0,NULL,'main');
INSERT INTO @.ducklake_table VALUES (1,NULL,1,NULL,0,'events'),(2,NULL,1,3,0,'dropped');
INSERT INTO @.ducklake_table_stats VALUES (1,250,250,900);
INSERT INTO @.ducklake_column VALUES (1,1,NULL,1,'id',NULL),(2,1,NULL,1,'at',NULL),(3,1,2,1,'old',NULL);
INSERT INTO @.ducklake_data_file VALUES (1,1,2,NULL,400),(2,1,4,NULL,500),(3,1,1,2,300)`, "@", catalog)); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(call(vic, "GET", lake, nil, 200), &l)
	if len(l.Tables) != 1 || l.Tables[0] != (duckdb.LakeTable{Name: "events", Rows: 250, Files: 2, Bytes: 900, Columns: 2, Snapshot: 4}) {
		t.Fatalf("tables %+v %s", l.Tables, l.Error)
	}
	// A lake with tables keeps its folder.
	call(root, "PUT", lake, map[string]any{"folder": "elsewhere", "schema": catalog}, 409)

	// A run on a worker.
	call(root, "POST", "/api/worker-groups", map[string]any{"name": "data", "tags": []string{"data"}, "concurrency": 1}, 200)
	var token struct{ Token string }
	json.Unmarshal(call(root, "POST", "/api/worker-groups/data/token", nil, 200), &token)
	secrets := t.TempDir()
	t.Setenv("WMI_WORKER_SECRET_FILE", filepath.Join(secrets, "default.secret"))
	wctx, stop := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() {
		stopped <- worker.New(worker.Options{URL: core.srv.URL, Token: token.Token, Name: "w1", Heartbeat: 200 * time.Millisecond, Poll: 100 * time.Millisecond, SecretFile: filepath.Join(secrets, "w1.secret")}).Run(wctx)
	}()
	defer func() { stop(); <-stopped }()
	req, _ := http.NewRequestWithContext(ctx, "PUT", core.srv.URL+"/api/workspaces/"+ws+"/storage/file?key=in/orders.csv", strings.NewReader("id,total\n1,10\n2,5\n"))
	req.Header.Set("X-WMI-Request", "1")
	if res, err := root.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatalf("upload %v %v", res, err)
	}
	action := func(name, script string) string {
		return idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": name, "runtime": "duckdb", "settings": map[string]any{"tag": "data"}, "script": script}, 200))
	}
	start := func(id string, args map[string]any) string {
		var j struct{ ID string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+id+"/run", map[string]any{"version": 1, "arguments": args}, 202), &j)
		return j.ID
	}
	ended := func(id string) (string, string) {
		t.Helper()
		for range 600 {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+id, nil, 200), &j)
			if j.State != "pending" && j.State != "running" {
				return j.State, j.Output
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the run does not end")
		return "", ""
	}
	job := start(action("totals", "-- @use money\n-- @attach data, lake\n-- $1 orders (file)\nCREATE TABLE lake.totals AS SELECT cents(total) FROM read_csv(getvariable('orders')) JOIN 'storage://in/*.csv' USING (id);"),
		map[string]any{"orders": map[string]any{"s3": "in/orders.csv"}})
	var script string
	for range 600 {
		if b, err := os.ReadFile(filepath.Join(bin, "got.sql")); err == nil {
			script = string(b)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if script == "" {
		_ = os.WriteFile(filepath.Join(bin, "go"), nil, 0o600)
		state, output := ended(job)
		t.Fatalf("no script reached the worker: %s %s", state, output)
	}
	for _, part := range []string{"CREATE MACRO cents(x)", "ATTACH 'ducklake:wmi_lake' AS lake", "AS data (TYPE postgres, SECRET wmi_data)", "SET enable_external_access=false", "SET lock_configuration=true",
		"SET VARIABLE \"orders\" = 's3://wmi-storage/" + ws + "/in/orders.csv'", "'s3://wmi-storage/" + ws + "/in/*.csv'", "s3://wmi-storage/" + ws + "/lake/"} {
		if !strings.Contains(script, part) {
			t.Errorf("the script has no %q", part)
		}
	}
	if strings.Contains(script, "bucket-secret-55") || strings.Contains(script, s3URL) {
		t.Error("the bucket's own credentials reached the worker")
	}
	if strings.Index(script, "lock_configuration") > strings.Index(script, "CREATE TABLE lake.totals") {
		t.Error("the script runs before the configuration is locked")
	}
	session := regexp.MustCompile(`SESSION_TOKEN '(wmia_[^']+)'`).FindStringSubmatch(script)
	if session == nil || t.Failed() {
		t.Fatalf("script\n%s", script)
	}

	// The gateway, as DuckDB's S3 client uses it.
	gate := &s3.Client{Endpoint: core.srv.URL, Region: "us-east-1", Bucket: "wmi-storage", AccessKey: "run", SecretKey: "run", PathStyle: true, HTTP: &http.Client{Transport: runToken(session[1])}}
	body, object, err := gate.Open(ctx, ws+"/in/orders.csv")
	if err != nil || object.Size != 18 {
		t.Fatalf("read %+v %v", object, err)
	}
	text, _ := io.ReadAll(body)
	body.Close()
	part, err := gate.OpenRange(ctx, ws+"/in/orders.csv", 9, 4)
	if err != nil {
		t.Fatal(err)
	}
	piece, _ := io.ReadAll(part)
	part.Close()
	if string(text) != "id,total\n1,10\n2,5\n" || string(piece) != "1,10" {
		t.Fatalf("read %q and %q", text, piece)
	}
	if err := gate.Put(ctx, ws+"/lake/main/totals.parquet", strings.NewReader("PAR1"), 4, "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	if got, _ := bucket.Get("wmi/lake/main/totals.parquet"); string(got) != "PAR1" {
		t.Fatalf("written %v", bucket.Keys())
	}
	found, _, err := gate.List(ctx, ws+"/", "", 100)
	if err != nil || len(found) != 2 || found[0].Key != ws+"/in/orders.csv" {
		t.Fatalf("listed %+v %v", found, err)
	}
	var listing struct {
		Objects []struct{ Key, WrittenBy string }
	}
	json.Unmarshal(call(vic, "GET", "/api/workspaces/"+ws+"/storage/objects?prefix=lake/", nil, 200), &listing)
	if len(listing.Objects) != 1 || listing.Objects[0].WrittenBy != "root" {
		t.Fatalf("who wrote it: %+v", listing)
	}
	wrong := *gate
	wrong.HTTP = &http.Client{Transport: runToken("wmia_" + strings.Repeat("0", 43))}
	if _, _, err := wrong.Open(ctx, ws+"/in/orders.csv"); err == nil {
		t.Fatal("any token reads the storage")
	}
	if _, _, err := gate.Open(ctx, other+"/in/orders.csv"); err == nil {
		t.Fatal("a workspace without storage answered")
	}
	_ = os.WriteFile(filepath.Join(bin, "go"), nil, 0o600)
	if state, output := ended(job); state != "succeeded" || strings.Contains(output, session[1]) {
		t.Fatalf("run %s %s", state, output)
	}
	if _, _, err := gate.Open(ctx, ws+"/in/orders.csv"); err == nil {
		t.Fatal("the token works after its run")
	}

	// What cannot be connected fails with the reason.
	for script, why := range map[string]string{
		"-- @use nothing\nSELECT 1":            "no macro library named nothing",
		"-- @attach data\n.shell id\nSELECT 1": "no commands of DuckDB's shell",
		"-- @attach everything\nSELECT 1":      "@attach is data or lake",
	} {
		if state, output := ended(start(action("bad "+why[:4]+platform.ID()[:4], script), nil)); state != "failed" || !strings.Contains(output, why) {
			t.Fatalf("%q: %s %s", script, state, output)
		}
	}
	call(root, "DELETE", lake, nil, 200)
	call(dana, "DELETE", macros+"/"+library.ID, nil, 200)
}
