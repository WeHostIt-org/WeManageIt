package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/dbt"
	"wemanageit/internal/platform"
	"wemanageit/internal/worker"
)

// dbtRepository stands in for a fetched commit.
type dbtRepository struct {
	commit string
	files  map[string]string
}

func (r dbtRepository) Commit() string { return r.commit }
func (r dbtRepository) Sizes(dir string) (map[string]int64, error) {
	out := map[string]int64{}
	for name, body := range r.files {
		if dir == "" || strings.HasPrefix(name, dir+"/") {
			out[name] = int64(len(body))
		}
	}
	return out, nil
}
func (r dbtRepository) ReadBytes(file string, limit int) ([]byte, error) {
	return []byte(r.files[file]), nil
}

// dbtShim stands in for Python with dbt on a worker: it checks that the
// project's files arrived and returns what dbt would for the test's
// project. With WMI_TEST_DBT, a Python that has dbt runs the real thing.
const dbtShim = `#!/bin/sh
dir=$(dirname "$1")
test -f "$dir/dbt/dbt_project.yml" || { echo "no project here"; exit 3; }
case "$(cat "$dir/dbt/models/fct_sales.sql")" in *broken*) echo "Compilation Error"; exit 2;; esac
graph='[{"id":"source.shop.raw.orders","name":"raw.orders","kind":"source","reads":[],"tests":[]},
{"id":"model.shop.stg_orders","name":"stg_orders","kind":"model","path":"models/stg_orders.sql","materialized":"view","reads":["source.shop.raw.orders"],"tests":[{"id":"test.shop.unique_stg_orders_id.x","name":"unique_stg_orders_id","column":"id"}]},
{"id":"model.shop.fct_sales","name":"fct_sales","kind":"model","path":"models/fct_sales.sql","materialized":"table","reads":["model.shop.stg_orders"],"tests":[]}]'
results='[]'
case "$WMI_ARGS" in *'"command":"build"'*) results='[{"id":"model.shop.stg_orders","status":"success","seconds":0.1},{"id":"test.shop.unique_stg_orders_id.x","status":"pass"},{"id":"model.shop.fct_sales","status":"success","seconds":0.2}]';; esac
printf '{"graph":%s,"results":%s}' "$graph" "$results" > "$WMI_RESULT"
`

// TestDbtProjects imports a dbt project from a repository, reads its graph
// and builds it on a worker, edits a model in WeManageIt and refreshes the
// graph, pulls with the change kept, and builds on a schedule as its owner.
func TestDbtProjects(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	bin := t.TempDir()
	// People who are not administrators run in a process sandbox; this
	// stands in for bubblewrap.
	if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/bash\ndir=.\nwhile [ $# -gt 0 ] && [ \"$1\" != -- ]; do [ \"$1\" = --chdir ] && dir=$2; shift; done\nshift\ncd \"$dir\" && exec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if python := os.Getenv("WMI_TEST_DBT"); python != "" {
		bin += string(os.PathListSeparator) + filepath.Dir(python)
	} else if err := os.WriteFile(filepath.Join(bin, "python3"), []byte(dbtShim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "dbt", 48)
	call, db := core.call, core.db
	short := strings.ReplaceAll(platform.ID(), "-", "")[:12]
	source, target := "dbtraw_"+short, "dbtout_"+short
	if _, err := db.Exec(ctx, `CREATE SCHEMA `+source+`; CREATE TABLE `+source+`.orders AS SELECT * FROM (VALUES (1,'EU',10.5),(2,'US',4)) t(id,region,total)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+source+" CASCADE; DROP SCHEMA IF EXISTS "+target+" CASCADE")
	})

	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Shop"}, 200))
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
	pg, _ := url.Parse(raw)
	port := 5432.0
	if p := pg.Port(); p != "" {
		json.Unmarshal([]byte(p), &port)
	}
	call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "warehouse", "type": "postgresql", "value": map[string]any{
		"host": pg.Hostname(), "port": port, "user": pg.User.Username(), "password": databasePassword(pg), "dbname": strings.TrimPrefix(pg.Path, "/"), "sslmode": "disable"}}, 200)
	call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "other", "type": "mysql", "value": map[string]any{"host": "db", "user": "u", "password": "p", "database": "d"}}, 200)

	// A worker of a group runs the projects.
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

	// The repository, as the fetch hands it over.
	repo := dbtRepository{commit: strings.Repeat("a", 40), files: map[string]string{
		"README.md":                      "Not part of the project",
		"analytics/dbt_project.yml":      "name: shop\nversion: \"1.0\"\nprofile: shop\nmodel-paths: [models]\n",
		"analytics/profiles.yml":         "shop: {password: never-imported}",
		"analytics/target/manifest.json": "{}",
		"analytics/logo.png":             "\x89PNG\x00",
		"analytics/models/schema.yml": "version: 2\nsources:\n  - name: raw\n    schema: " + source + "\n    tables: [{name: orders}]\nmodels:\n  - name: stg_orders\n" +
			"    columns: [{name: id, data_tests: [unique]}]\n",
		"analytics/models/stg_orders.sql": "select id, lower(region) as region, total from {{ source('raw','orders') }}",
		"analytics/models/fct_sales.sql":  "{{ config(materialized='table') }}\nselect region, sum(total) as total from {{ ref('stg_orders') }} group by 1",
	}}
	var asked []string
	var asPrivate bool
	core.app.Dbt.Read = func(_ context.Context, address, branch, user, secret string, private bool, read func(dbt.Repository) error) error {
		asked, asPrivate = append(asked, address+"#"+branch+" "+user+":"+secret), private
		if branch != "main" {
			return errors.New("no such branch")
		}
		return read(repo)
	}
	base := "/api/workspaces/" + ws + "/dbt-projects"
	in := map[string]any{"name": "shop-analytics", "url": "https://git.example.com/shop.git", "branch": "main", "folder": "analytics", "gitUser": "oauth2", "gitToken": "glpat-secret-77",
		"connection": "warehouse", "schema": target, "tag": "data"}
	with := func(changes map[string]any) map[string]any {
		out := maps.Clone(in)
		maps.Copy(out, changes)
		return out
	}
	call(oscar, "POST", base, in, 403)
	call(dana, "POST", base, with(map[string]any{"connection": "other"}), 400)
	call(dana, "POST", base, with(map[string]any{"folder": ""}), 400)
	call(dana, "POST", base, with(map[string]any{"schema": "x; drop"}), 400)
	call(dana, "POST", base, with(map[string]any{"schedule": "not cron"}), 400)
	call(dana, "POST", base, with(map[string]any{"branch": "nope"}), 400)
	created := call(dana, "POST", base, in, 200)
	if strings.Contains(string(created), "glpat-secret-77") || strings.Contains(string(created), "never-imported") {
		t.Fatal("a secret came back")
	}
	if asked[len(asked)-1] != "https://git.example.com/shop.git#main oauth2:glpat-secret-77" || asPrivate {
		t.Fatalf("fetched %v, private %v", asked, asPrivate)
	}
	call(dana, "POST", base, in, 409)
	project := base + "/" + idOf(created)
	get := func() dbt.Detail {
		t.Helper()
		var d dbt.Detail
		json.Unmarshal(call(vic, "GET", project, nil, 200), &d)
		return d
	}
	idle := func() dbt.Detail {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			d := get()
			if d.Reading == "" {
				return d
			}
			if time.Now().After(deadline) {
				t.Fatalf("still running: %+v", d.Runs)
			}
		}
	}
	d := idle()
	if len(d.Files) != 4 || d.Commit != repo.commit || !d.HasGitToken || d.GraphError != "" || d.GraphStale || len(d.Graph) != 3 || d.Models != 2 {
		var job string
		_ = db.QueryRow(ctx, `SELECT id::text FROM jobs WHERE label LIKE 'dbt%' ORDER BY sequence DESC LIMIT 1`).Scan(&job)
		output := call(root, "GET", "/api/jobs/"+job, nil, 200)
		t.Fatalf("imported %+v\n%s", d, output)
	}
	node := func(d dbt.Detail, name string) dbt.NodeState {
		t.Helper()
		for _, n := range d.Graph {
			if n.Name == name {
				return n
			}
		}
		t.Fatalf("no node %s in %+v", name, d.Graph)
		return dbt.NodeState{}
	}
	if s := node(d, "stg_orders"); len(s.Reads) != 1 || node(d, "raw.orders").ID != s.Reads[0] || len(s.Tests) != 1 || s.Last != nil || s.Path != "models/stg_orders.sql" {
		t.Fatalf("lineage %+v", s)
	}

	// An operator builds it; a viewer may not, and options cannot be
	// smuggled in as a selection.
	call(vic, "POST", project+"/runs", map[string]any{}, 403)
	call(oscar, "POST", project+"/runs", map[string]any{"select": "--profiles-dir /tmp"}, 400)
	call(oscar, "POST", project+"/runs", map[string]any{"command": "clean"}, 400)
	var run dbt.Run
	json.Unmarshal(call(oscar, "POST", project+"/runs", map[string]any{"command": "build", "select": "stg_orders+"}, 200), &run)
	call(oscar, "POST", project+"/runs", map[string]any{}, 409)
	d = idle()
	json.Unmarshal(call(vic, "GET", project+"/runs/"+run.ID, nil, 200), &run)
	call(vic, "POST", project+"/runs/"+run.ID+"/cancel", nil, 403)
	call(oscar, "POST", project+"/runs/"+run.ID+"/cancel", nil, 409)
	if !strings.Contains(run.Log, "Execution started") {
		t.Fatalf("log %q", run.Log)
	}
	if run.State != "succeeded" || run.Passed != 3 || run.Failed != 0 || run.Actor != "oscar" || run.Commit != repo.commit || len(run.Results) != 3 || run.FinishedAt == nil {
		output := call(root, "GET", "/api/jobs/"+run.JobID, nil, 200)
		t.Fatalf("build %+v\n%s", run, output)
	}
	if s := node(d, "stg_orders"); s.Last == nil || s.Last.Status != "success" || s.LastAt == nil || len(s.TestResults) != 1 || s.TestResults[0].Status != "pass" {
		t.Fatalf("states %+v", s)
	}
	if os.Getenv("WMI_TEST_DBT") != "" {
		var total float64
		if err := db.QueryRow(ctx, `SELECT sum(total) FROM `+target+`.fct_sales`).Scan(&total); err != nil || total != 14.5 {
			t.Fatalf("dbt built %v %v", total, err)
		}
	}

	// A developer edits a model here and refreshes the graph; a model dbt
	// cannot read keeps the graph and says so.
	var file dbt.FileBody
	json.Unmarshal(call(vic, "GET", project+"/file?path=models/fct_sales.sql", nil, 200), &file)
	call(oscar, "PUT", project+"/file", map[string]any{"path": file.Path, "body": "x"}, 403)
	call(dana, "PUT", project+"/file", map[string]any{"path": "../outside.sql", "body": "x"}, 400)
	call(dana, "PUT", project+"/file", map[string]any{"path": "dbt_project.yml", "remove": true}, 400)
	json.Unmarshal(call(dana, "PUT", project+"/file", map[string]any{"path": file.Path, "body": "select {{ broken"}, 200), &file)
	if file.Change != "edited" || !strings.Contains(file.Saved, "sum(total)") {
		t.Fatalf("edit %+v", file)
	}
	if d = get(); !d.GraphStale {
		t.Fatal("the graph is not marked stale")
	}
	call(dana, "POST", project+"/runs", map[string]any{"command": "parse"}, 200)
	if d = idle(); d.GraphError == "" || len(d.Graph) != 3 || len(d.Runs) != 1 {
		t.Fatalf("a broken model: %+v", d)
	}
	edited := file.Saved + "\n-- by region"
	call(dana, "PUT", project+"/file", map[string]any{"path": file.Path, "body": edited}, 200)
	call(dana, "PUT", project+"/file", map[string]any{"path": "models/extra.sql", "body": "select 1 as n"}, 200)
	call(dana, "POST", project+"/runs", map[string]any{"command": "parse"}, 200)
	if d = idle(); d.GraphError != "" || d.GraphStale {
		t.Fatalf("after the fix: %+v", d)
	}
	if os.Getenv("WMI_TEST_DBT") != "" {
		node(d, "extra")
	}

	// A pull keeps the changes made here, and forgets those the
	// repository has by now.
	repo.commit, repo.files = strings.Repeat("b", 40), maps.Clone(repo.files)
	repo.files["analytics/models/extra.sql"] = "select 1 as n"
	call(oscar, "POST", project+"/pull", nil, 403)
	call(dana, "POST", project+"/pull", nil, 200)
	d = idle()
	changes := map[string]string{}
	for _, f := range d.Files {
		if f.Change != "" {
			changes[f.Path] = f.Change
		}
	}
	if d.Commit != repo.commit || len(changes) != 1 || changes[file.Path] != "edited" {
		t.Fatalf("pulled %s with %v", d.Commit, changes)
	}
	json.Unmarshal(call(dana, "PUT", project+"/file", map[string]any{"path": file.Path, "discard": true}, 200), &file)
	if file.Change != "" || file.Body != file.Saved {
		t.Fatalf("discard %+v", file)
	}

	// A saved token never follows the project to another address.
	keep := with(map[string]any{"version": d.Version, "gitToken": "", "schedule": "0 6 * * *", "timezone": "America/Toronto", "scheduleSelect": "stg_orders+", "pullFirst": true})
	moved := maps.Clone(keep)
	moved["url"] = "https://elsewhere.example.com/shop.git"
	call(dana, "PUT", project, moved, 400)
	call(dana, "PUT", project, keep, 200)
	call(dana, "PUT", project, keep, 409)
	if d = get(); d.NextRun == nil || d.Schedule != "0 6 * * *" || d.Tag != "data" {
		t.Fatalf("schedule %+v", d.Project)
	}
	db.Exec(ctx, `UPDATE dbt_projects SET next_run=now()-interval '1 minute'`)
	core.app.Dbt.Due(ctx)
	if d = idle(); len(d.Runs) != 2 || d.Runs[0].Reason != "schedule" || d.Runs[0].Actor != "dana" || d.Runs[0].State != "succeeded" || d.Runs[0].Select != "stg_orders+" || d.ScheduleError != "" || !d.NextRun.After(time.Now()) {
		t.Fatalf("scheduled %+v %q", d.Runs, d.ScheduleError)
	}
	// Someone who left stops their schedule, and the page says why.
	db.Exec(ctx, `UPDATE users SET status='disabled' WHERE username='dana'`)
	db.Exec(ctx, `UPDATE dbt_projects SET next_run=now()-interval '1 minute'`)
	core.app.Dbt.Due(ctx)
	if d = idle(); len(d.Runs) != 2 || !strings.Contains(d.ScheduleError, "dana is not active") {
		t.Fatalf("a schedule without its owner: %+v %q", d.Runs, d.ScheduleError)
	}

	// Uploaded files make a project too.
	call(root, "POST", base, map[string]any{"name": "no project file", "files": map[string]string{"models/a.sql": "select 1"}, "connection": "warehouse", "schema": target, "tag": "data"}, 400)
	up := idOf(call(root, "POST", base, map[string]any{"name": "uploaded", "files": map[string]string{"dbt_project.yml": "name: up\nversion: \"1.0\"\n", "models/fct_sales.sql": "select 1 as n", "target/x.json": "{}"},
		"connection": "warehouse", "schema": target, "tag": "data"}, 200))
	call(root, "POST", base+"/"+up+"/pull", nil, 400)
	call(root, "DELETE", base+"/"+up, nil, 200)
	call(root, "GET", base+"/"+up, nil, 404)
	var kept string
	_ = db.QueryRow(ctx, `SELECT COALESCE(string_agg(details::text,' '),'') FROM audit WHERE action LIKE 'dbt.%' OR resource LIKE '%dbt-projects%'`).Scan(&kept)
	if strings.Contains(kept, "glpat-secret-77") {
		t.Fatal("the audit trail holds the token")
	}
}
