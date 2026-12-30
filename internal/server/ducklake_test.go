package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/duckdb"
	"wemanageit/internal/objectstore/fakestore"
	"wemanageit/internal/platform"
	"wemanageit/internal/worker"
)

// TestDuckLake runs DuckDB itself, with its own httpfs, postgres and
// ducklake extensions, on a worker: a script reads and writes storage, data
// tables and the lake and cannot get out of them, and a pipeline builds
// data tables and DuckLake tables by replacing, appending and merging.
// DUCKDB_BIN is the folder that holds duckdb; the extensions come from
// extensions.duckdb.org.
func TestDuckLake(t *testing.T) {
	raw, deno, bin := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN"), os.Getenv("DUCKDB_BIN")
	if raw == "" || deno == "" || bin == "" {
		t.Skip("TEST_DATABASE_URL, DENO_BIN and DUCKDB_BIN required")
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	s3URL, bucket := fakestore.S3(t)
	core := newInstance(t, ctx, raw, deno, "ducklake", 51)
	call, db := core.call, core.db
	short := strings.ReplaceAll(platform.ID(), "-", "")[:12]
	data, catalog := "duck_"+short, "lake_"+short
	if _, err := db.Exec(ctx, `CREATE SCHEMA `+data+`; CREATE TABLE `+data+`.orders(id integer, day date, total numeric(10,2)); INSERT INTO `+data+`.orders VALUES (1,'2026-01-01',10),(2,'2026-01-01',5.5),(3,'2026-01-02',7)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+data+" CASCADE; DROP SCHEMA IF EXISTS "+catalog+" CASCADE")
	})
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Lake"}, 200))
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
	lake := "/api/workspaces/" + ws + "/ducklake"
	call(root, "PUT", lake, map[string]any{"folder": "lake", "schema": catalog}, 200)
	call(root, "POST", "/api/workspaces/"+ws+"/duckdb-macros", map[string]any{"name": "money", "script": "CREATE MACRO cents(x) AS round(x * 100)"}, 200)
	bucket.Put("wmi/in/events.csv", []byte("id,kind\n1,open\n2,close\n"))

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

	action := func(name, script string) string {
		return idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": name, "runtime": "duckdb", "settings": map[string]any{"tag": "data"}, "script": script}, 200))
	}
	n := 0
	run := func(script string, args map[string]any) (state, output, result string) {
		t.Helper()
		n++
		id := action("script "+string(rune('a'+n)), script)
		var j struct{ ID, State, Output string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+id+"/run", map[string]any{"version": 1, "arguments": args}, 202), &j)
		for ctx.Err() == nil {
			json.Unmarshal(call(root, "GET", "/api/jobs/"+j.ID, nil, 200), &j)
			if j.State != "pending" && j.State != "running" {
				var raw json.RawMessage
				_ = db.QueryRow(ctx, `SELECT result FROM action_results WHERE job_id::text=$1`, j.ID).Scan(&raw)
				result = string(raw)
				return j.State, j.Output, result
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the run does not end")
		return
	}
	good := func(script string, args map[string]any, want ...string) {
		t.Helper()
		state, output, result := run(script, args)
		if state != "succeeded" {
			t.Fatalf("%s: %s\n%s", state, output, script)
		}
		for _, w := range want {
			if !strings.Contains(result, w) {
				t.Fatalf("no %s in %s", w, result)
			}
		}
	}

	// A script with everything connected.
	good(`-- @attach data, lake
-- @use money
-- $1 events (file)
CREATE TABLE lake.events AS SELECT e.id, e.kind, o.total, cents(o.total) AS cents FROM read_csv(getvariable('events')) e JOIN data.`+data+`.orders o USING (id);
CREATE TABLE data.`+data+`.kinds AS SELECT kind, count(*) AS n FROM 'storage://in/*.csv' GROUP BY 1;
COPY lake.events TO 'storage://out/events.parquet';
COPY (SELECT sum(cents) AS cents, count(*) AS rows FROM 'storage://out/events.parquet') TO '/work/result.json' (FORMAT json, ARRAY true);`,
		map[string]any{"events": map[string]any{"s3": "in/events.csv"}}, `"cents":1550`, `"rows":2`)
	if body, _ := bucket.Get("wmi/out/events.parquet"); !strings.HasPrefix(string(body), "PAR1") {
		t.Fatalf("no Parquet file: %v", bucket.Keys())
	}
	var l duckdb.Lake
	tables := func() map[string]duckdb.LakeTable {
		t.Helper()
		l = duckdb.Lake{}
		json.Unmarshal(call(root, "GET", lake, nil, 200), &l)
		if l.Error != "" {
			t.Fatal(l.Error)
		}
		out := map[string]duckdb.LakeTable{}
		for _, x := range l.Tables {
			out[x.Name] = x
		}
		return out
	}
	if e := tables()["events"]; e.Rows != 2 || e.Columns != 4 {
		t.Fatalf("lake %+v", l)
	}

	// It does not get out of what it was given, nor at the passwords.
	good(`-- @attach data, lake
COPY (SELECT string_agg(secret_string, ' ') AS s FROM duckdb_secrets()) TO '/work/result.json' (FORMAT json, ARRAY true);`, nil, "redacted")
	if _, _, result := run("-- @attach data, lake\nCOPY (SELECT string_agg(secret_string, ' ') AS s FROM duckdb_secrets()) TO '/work/result.json' (FORMAT json, ARRAY true);", nil); strings.Contains(result, "wmia_") || databasePassword(pg) != "" && strings.Contains(result, "password="+databasePassword(pg)) {
		t.Fatalf("secrets in %s", result)
	}
	for script, why := range map[string]string{
		"SELECT * FROM read_text('/etc/passwd');": "disabled",
		"ATTACH '/tmp/other.db';":                 "disabled",
		"SET enable_external_access=true;":        "",
		"INSTALL spatial;":                        "disabled",
		"SELECT * FROM read_csv('s3://wmi-storage/" + platform.ID() + "/in/x.csv');": "disabled",
	} {
		if state, output, _ := run("-- @attach data, lake\n"+script, nil); state != "failed" || !strings.Contains(output, why) {
			t.Errorf("%s: %s %s", script, state, output)
		}
	}
	if t.Failed() {
		return
	}

	// Models: replace, append and merge in the lake, and a data table that
	// DuckDB fills from the lake.
	folder := idOf(call(root, "POST", "/api/workspaces/"+ws+"/folders", map[string]any{"name": "models"}, 200))
	// Models run in a container; here the same scripts go to the worker.
	core.app.Pipelines.DuckDB = func(_ context.Context, _, script string, out io.Writer) (json.RawMessage, error) {
		state, output, result := run(script, nil)
		_, _ = io.WriteString(out, output)
		if state != "succeeded" {
			return json.RawMessage(result), errors.New("the run failed")
		}
		return json.RawMessage(result), nil
	}
	ids := map[string]string{}
	model := func(name, sql string) {
		t.Helper()
		ids[name] = action(name, sql)
		call(root, "PUT", "/api/workspaces/"+ws+"/items/action/"+ids[name]+"/folder", map[string]any{"folderId": folder}, 200)
	}
	model("daily", "-- @model lake.daily\n-- @use money\n-- @test unique day\n-- @contract day date, cents double precision\nSELECT day, CAST(sum(cents(total)) AS DOUBLE) AS cents FROM orders GROUP BY 1")
	model("log", "-- @model lake.log\n-- @materialize append\nSELECT id, total FROM orders")
	model("latest", "-- @model lake.latest\n-- @materialize merge key=id\n-- @test not_null total\n-- @test relationship id -> "+data+".orders.id\nSELECT id, total, day FROM orders")
	model("by_day", "-- @model lake.by_day\n-- @partition day day\nSELECT day, count(*) AS n FROM orders WHERE day >= {{partition_start}} AND day < {{partition_end}} GROUP BY 1")
	model("report", "-- @model report\n-- @test not_null day\nSELECT day, cents, (SELECT count(*) FROM lake.latest) AS orders, (SELECT sum(id) FROM lake.latest) AS ids FROM lake.daily")
	pipeline := idOf(call(root, "POST", "/api/pipelines", map[string]any{"workspaceId": ws, "name": "Lake", "folderId": folder}, 200))
	type pipelineRun struct {
		ID, State, Error, JobID string
		Steps                   []struct {
			Model, State, Error string
			Rows                *int64
		}
	}
	build := func(path string, body map[string]any) (r pipelineRun, output string) {
		t.Helper()
		json.Unmarshal(call(root, "POST", "/api/pipelines/"+pipeline+path, body, 202), &r)
		for ctx.Err() == nil {
			json.Unmarshal(call(root, "GET", "/api/pipelines/"+pipeline+"/runs/"+r.ID, nil, 200), &r)
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+r.JobID, nil, 200), &j)
			if r.State != "pending" && r.State != "running" && j.State != "pending" && j.State != "running" {
				return r, j.Output
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the pipeline does not end")
		return
	}
	if r, output := build("/run", map[string]any{}); r.State != "succeeded" {
		t.Fatalf("first run %+v\n%s", r, output)
	}
	rows := func(want map[string]int64) {
		t.Helper()
		got := tables()
		for name, n := range want {
			if got[name].Rows != n {
				t.Errorf("%s has %d rows, want %d: %+v", name, got[name].Rows, n, l.Tables)
			}
		}
	}
	rows(map[string]int64{"daily": 2, "log": 3, "latest": 3})
	var report string
	if err := db.QueryRow(ctx, `SELECT string_agg(day||' '||cents||' '||orders||' '||ids, ',' ORDER BY day) FROM `+data+`.report`).Scan(&report); err != nil || report != "2026-01-01 1550 3 6,2026-01-02 700 3 6" {
		t.Fatalf("report %q %v", report, err)
	}

	// Order 3 changed and order 4 is new.
	if _, err := db.Exec(ctx, `UPDATE `+data+`.orders SET total=8 WHERE id=3; INSERT INTO `+data+`.orders VALUES (4,'2026-01-03',1)`); err != nil {
		t.Fatal(err)
	}
	if r, output := build("/run", map[string]any{}); r.State != "succeeded" {
		t.Fatalf("second run %+v\n%s", r, output)
	}
	good(`-- @attach lake
COPY (SELECT (SELECT count(*) FROM lake.daily) AS daily, (SELECT count(*) FROM lake.log) AS log, (SELECT count(*) FROM lake.latest) AS latest, (SELECT CAST(total AS DOUBLE) FROM lake.latest WHERE id=3) AS total) TO '/work/result.json' (FORMAT json, ARRAY true);`,
		nil, `"daily":3`, `"log":7`, `"latest":4`, `"total":8.0`)

	// A partition is replaced, not added to.
	for range 2 {
		if r, output := build("/backfill", map[string]any{"model": "lake.by_day", "from": "2026-01-01", "to": "2026-01-03"}); r.State != "succeeded" {
			t.Fatalf("backfill %+v\n%s", r, output)
		}
	}
	good("-- @attach lake\nCOPY (SELECT count(*) AS days, sum(n) AS n FROM lake.by_day) TO '/work/result.json' (FORMAT json, ARRAY true);", nil, `"days":3`, `"n":4`)

	// A failing test leaves the table as it was.
	if _, err := db.Exec(ctx, `INSERT INTO `+data+`.orders VALUES (5,'2026-01-03',NULL)`); err != nil {
		t.Fatal(err)
	}
	r, output := build("/run", map[string]any{"models": []string{"lake.latest"}})
	if r.State != "failed" || !strings.Contains(output, "test not_null(total) failed for 1 row(s)") {
		t.Fatalf("a broken run %+v\n%s", r, output)
	}
	good("-- @attach lake\nCOPY (SELECT count(*) AS latest FROM lake.latest) TO '/work/result.json' (FORMAT json, ARRAY true);", nil, `"latest":4`)
}
