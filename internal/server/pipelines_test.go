package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestPipelines runs a pipeline of SQL models on real PostgreSQL: models
// read from a folder's annotated SQL Actions, ordered by the tables they
// read; table, merge, SCD2 and day-partitioned models with backfills;
// data tests that keep the previous version when they fail; contracts;
// versions that can be queried and rolled back; column lineage; the
// semantic layer; runs by an operator; and refreshes when sources change
// or models go stale.
func TestPipelines(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "pipelines", 47)
	call, db := core.call, core.db
	data := "pl_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	today := time.Now().UTC().Format("2006-01-02")
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	if _, err := db.Exec(ctx, `CREATE SCHEMA `+data+`;
 CREATE TABLE `+data+`.customers(id integer PRIMARY KEY, region text);
 INSERT INTO `+data+`.customers VALUES (1,'eu'),(2,'us');
 CREATE TABLE `+data+`.orders(id serial PRIMARY KEY, customer_id integer, total numeric, created timestamptz);
 INSERT INTO `+data+`.orders(customer_id,total,created) VALUES (1,10,'`+today+` 10:00Z'),(2,5,'`+today+` 11:00Z'),(1,7,'`+yesterday+` 09:00Z')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(context.Background(), "DROP SCHEMA "+data+" CASCADE") })
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Analytics"}, 200))
	people := map[string]*http.Client{}
	for name, role := range map[string]string{"oscar": "operator", "vic": "viewer"} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		people[name] = core.login(t, name)
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	oscar, vic := people["oscar"], people["vic"]
	pg, _ := url.Parse(raw)
	port := 5432.0
	if p := pg.Port(); p != "" {
		json.Unmarshal([]byte(p), &port)
	}
	resource := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "warehouse", "type": "postgresql", "value": map[string]any{
		"host": pg.Hostname(), "port": port, "user": pg.User.Username(), "password": databasePassword(pg), "dbname": strings.TrimPrefix(pg.Path, "/"), "sslmode": "disable"}}, 200))
	call(root, "PUT", "/api/workspaces/"+ws+"/datatables", map[string]any{"resourceId": resource, "searchPath": []string{data}}, 200)
	folder := idOf(call(root, "POST", "/api/workspaces/"+ws+"/folders", map[string]any{"name": "models"}, 200))

	model := func(name, sql string) string {
		t.Helper()
		id := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": name, "runtime": "sql",
			"settings": map[string]any{"dialect": "postgresql", "connection": "$res:warehouse"}, "script": sql}, 200))
		call(root, "PUT", "/api/workspaces/"+ws+"/items/action/"+id+"/folder", map[string]any{"folderId": folder}, 200)
		return id
	}
	model("customer_totals", `-- @model customer_totals
-- @materialize merge key=customer_id
-- @test unique customer_id
-- @test relationship customer_id -> customers.id
-- @requires orders(customer_id, total)
-- @contract customer_id integer, total numeric
SELECT c.id AS customer_id, c.region, sum(o.total) AS total FROM orders o JOIN customers c ON c.id = o.customer_id GROUP BY 1, 2`)
	regionID := model("region_totals", `-- @model region_totals
-- @test accepted_values region: eu, us
-- @freshness 1m
SELECT region, sum(total) AS total FROM customer_totals GROUP BY region`)
	model("customer_history", `-- @model customer_history
-- @materialize scd2 key=id
SELECT id, region FROM customers`)
	model("daily_orders", `-- @model daily_orders
-- @partition day day
-- @test not_null day
SELECT o.created::date AS day, count(*) AS orders, sum(o.total) AS revenue FROM orders o
WHERE o.created >= {{partition_start}} AND o.created < {{partition_end}} GROUP BY 1`)
	model("broken", "-- @model nowhere\nDELETE FROM orders")

	pipelineID := idOf(call(root, "POST", "/api/pipelines", map[string]any{"workspaceId": ws, "name": "Sales", "folderId": folder,
		"semantic": map[string]any{"measures": []map[string]any{{"name": "revenue", "model": data + ".region_totals", "sql": "sum(total)"}},
			"dimensions": []map[string]any{{"name": "region", "model": data + ".region_totals", "column": "region"}}}}, 200))
	type state struct {
		Models []struct {
			Name, Materialize, Fresh string
			Upstream                 []string
			Lineage                  map[string][]string
			LastRows                 *int64
		}
		Sources  []string
		Problems []struct{ Action, Error string }
	}
	var detail state
	json.Unmarshal(call(vic, "GET", "/api/pipelines/"+pipelineID, nil, 200), &detail)
	names := []string{}
	for _, m := range detail.Models {
		names = append(names, m.Name)
	}
	ct, rt := data+".customer_totals", data+".region_totals"
	if len(detail.Models) != 4 || slices.Index(names, ct) > slices.Index(names, rt) || len(detail.Problems) != 1 || !slices.Contains(detail.Sources, data+".orders") {
		t.Fatalf("detail %+v", detail)
	}
	for _, m := range detail.Models {
		if m.Name == rt && (!slices.Equal(m.Upstream, []string{ct}) || !slices.Equal(m.Lineage["total"], []string{ct + ".total"}) || m.Fresh != "never") {
			t.Fatalf("region_totals %+v", m)
		}
	}

	type run struct {
		ID, State, Error string
		JobID            string
		Steps            []struct {
			Model, Partition, State, Error string
			Rows                           *int64
			Tests                          []struct{ Passed bool }
		}
	}
	wait := func(c *http.Client, body map[string]any, path string) run {
		t.Helper()
		var r run
		json.Unmarshal(call(c, "POST", "/api/pipelines/"+pipelineID+path, body, 202), &r)
		for {
			json.Unmarshal(call(root, "GET", "/api/pipelines/"+pipelineID+"/runs/"+r.ID, nil, 200), &r)
			var j struct{ State string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+r.JobID, nil, 200), &j)
			if r.State != "pending" && r.State != "running" && j.State != "pending" && j.State != "running" {
				return r
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	count := func(sql string) int {
		var n int
		if err := db.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	call(vic, "POST", "/api/pipelines/"+pipelineID+"/run", map[string]any{}, 403)
	r := wait(root, map[string]any{}, "/run")
	if r.State != "succeeded" || len(r.Steps) != 4 {
		t.Fatalf("first run %+v", r)
	}
	if count(`SELECT count(*) FROM `+ct) != 2 || count(`SELECT total::int FROM `+rt+` WHERE region='eu'`) != 17 || count(`SELECT count(*) FROM `+data+`.customer_history`) != 2 ||
		count(`SELECT orders::int FROM `+data+`.daily_orders WHERE day='`+today+`'`) != 2 {
		t.Fatal("first run's tables")
	}

	// Backfill yesterday's partition; today's stays.
	r = wait(root, map[string]any{"model": data + ".daily_orders", "from": yesterday, "to": today}, "/backfill")
	if r.State != "succeeded" || count(`SELECT count(*) FROM `+data+`.daily_orders`) != 2 {
		t.Fatalf("backfill %+v", r)
	}

	// A changed source: merge updates, SCD2 keeps history, an operator runs.
	db.Exec(ctx, `UPDATE `+data+`.customers SET region='eu' WHERE id=2`)
	r = wait(oscar, map[string]any{"models": []string{data + ".customer_totals", data + ".customer_history"}, "downstream": true}, "/run")
	if r.State != "succeeded" || len(r.Steps) != 3 {
		t.Fatalf("operator run %+v", r)
	}
	if count(`SELECT count(*) FROM `+data+`.customer_history`) != 3 || count(`SELECT count(*) FROM `+data+`.customer_history WHERE is_current`) != 2 ||
		count(`SELECT count(*) FROM `+rt) != 1 {
		t.Fatal("after the change")
	}

	// A failing data test keeps the previous version.
	db.Exec(ctx, `INSERT INTO `+data+`.customers VALUES (3,'apac'); INSERT INTO `+data+`.orders(customer_id,total,created) VALUES (3,1,now())`)
	r = wait(root, map[string]any{}, "/run")
	if r.State != "failed" || count(`SELECT count(*) FROM `+rt) != 1 {
		t.Fatalf("failing test %+v", r)
	}
	for _, s := range r.Steps {
		if s.Model == rt && (s.State != "failed" || !strings.Contains(s.Error, "previous version is kept")) {
			t.Fatalf("region step %+v", s)
		}
	}
	db.Exec(ctx, `DELETE FROM `+data+`.orders WHERE customer_id=3; DELETE FROM `+data+`.customers WHERE id=3`)

	// Versions: query an earlier one and roll back to it.
	var snaps []struct {
		Model   string
		Version int
		Rows    int
	}
	json.Unmarshal(call(vic, "GET", "/api/pipelines/"+pipelineID+"/snapshots?model="+ct, nil, 200), &snaps)
	if len(snaps) < 2 || snaps[len(snaps)-1].Version != 1 {
		t.Fatalf("snapshots %+v", snaps)
	}
	var first struct{ Rows [][]any }
	json.Unmarshal(call(vic, "GET", "/api/pipelines/"+pipelineID+"/snapshots/rows?model="+ct+"&version=1", nil, 200), &first)
	if len(first.Rows) != 2 {
		t.Fatalf("version 1 %+v", first)
	}
	call(vic, "POST", "/api/pipelines/"+pipelineID+"/rollback", map[string]any{"model": ct, "version": 1}, 403)
	call(root, "POST", "/api/pipelines/"+pipelineID+"/rollback", map[string]any{"model": ct, "version": 1}, 200)
	if count(`SELECT count(*) FROM `+ct+` WHERE region='us'`) != 1 {
		t.Fatal("rollback did not restore version 1")
	}

	// The semantic layer.
	var metrics struct {
		Columns []struct{ Name string }
		Rows    [][]any
	}
	json.Unmarshal(call(vic, "POST", "/api/pipelines/"+pipelineID+"/metrics", map[string]any{"measures": []string{"revenue"}, "dimensions": []string{"region"}}, 200), &metrics)
	if len(metrics.Rows) != 1 || metrics.Columns[1].Name != "revenue" {
		t.Fatalf("metrics %+v", metrics)
	}
	call(vic, "POST", "/api/pipelines/"+pipelineID+"/metrics", map[string]any{"measures": []string{"profit"}}, 400)

	// A contract the SQL breaks fails the model.
	var action struct{ Version int }
	json.Unmarshal(call(root, "GET", "/api/actions/"+regionID, nil, 200), &action)
	call(root, "PUT", "/api/actions/"+regionID, map[string]any{"name": "region_totals", "runtime": "sql", "version": action.Version,
		"settings": map[string]any{"dialect": "postgresql", "connection": "$res:warehouse"},
		"script":   "-- @model region_totals\n-- @contract region integer\nSELECT region, sum(total) AS total FROM customer_totals GROUP BY region"}, 200)
	r = wait(root, map[string]any{"models": []string{rt}}, "/run")
	if r.State != "failed" || !strings.Contains(r.Steps[0].Error, "the contract says region is integer") {
		t.Fatalf("contract %+v", r)
	}

	// Refreshes: sources written through data tables, and stale models.
	var p struct{ Version int }
	json.Unmarshal(call(root, "GET", "/api/pipelines/"+pipelineID, nil, 200), &p)
	call(root, "PUT", "/api/pipelines/"+pipelineID, map[string]any{"name": "Sales", "folderId": folder, "runOnSourceChange": true, "autoRefresh": true, "version": p.Version}, 200)
	call(root, "PUT", "/api/actions/"+regionID, map[string]any{"name": "region_totals", "runtime": "sql", "version": action.Version + 1,
		"settings": map[string]any{"dialect": "postgresql", "connection": "$res:warehouse"},
		"script":   "-- @model region_totals\n-- @freshness 1m\nSELECT region, sum(total) AS total FROM customer_totals GROUP BY region"}, 200)
	call(root, "POST", "/api/workspaces/"+ws+"/datatables/query", map[string]any{"sql": "UPDATE customers SET region = region"}, 200)
	reasonOf := func(prefix string) string {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			var reason, state string
			db.QueryRow(ctx, `SELECT reason,state FROM pipeline_runs WHERE pipeline_id=$1 AND reason LIKE $2 ORDER BY created_at DESC LIMIT 1`, pipelineID, prefix+"%").Scan(&reason, &state)
			if reason != "" && state != "pending" && state != "running" {
				return reason + " " + state
			}
		}
		return ""
	}
	if got := reasonOf("Sources changed"); !strings.HasSuffix(got, "succeeded") {
		t.Fatalf("source change run %q", got)
	}
	core.app.Pipelines.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	json.Unmarshal(call(vic, "GET", "/api/pipelines/"+pipelineID, nil, 200), &detail)
	for _, m := range detail.Models {
		if m.Name == rt && m.Fresh != "stale" {
			t.Fatalf("not stale %+v", m)
		}
	}
	core.app.Pipelines.RefreshStale(ctx)
	if got := reasonOf("Refresh of stale models"); !strings.Contains(got, rt) || !strings.HasSuffix(got, "succeeded") {
		t.Fatalf("stale refresh %q", got)
	}
}
