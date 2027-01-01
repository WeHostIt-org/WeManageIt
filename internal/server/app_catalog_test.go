package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/modules/appcatalog"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/tenancy/workload"
)

const catalogApp = `schemaVersion: 1
id: notes
name: Notes
version: "%s"
summary: Keeps notes.
categories: [tasks]
licence: MIT
maintainer: Example
compose: |
  services:
    web:
      image: example.com/notes:%s@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
      restart: unless-stopped%s
      environment:
        TITLE: ${TITLE}
        ADMIN_PASSWORD: ${ADMIN_PASSWORD}
        BASE_URL: ${APP_URL}
      ports: ["${PORT}:8080"]
      volumes: ["data:/data"]
  volumes:
    data: {}
variables:
  - {name: PORT, label: Port, type: port, default: "8099", required: true}
  - {name: TITLE, label: Title, default: Notes}
  - {name: ADMIN_PASSWORD, label: Administrator Password, type: secret, required: true, generate: 16}
web: {service: web, port: 8080, portVariable: PORT, healthPath: /health}
backup: {volumes: [data]}
sso: {protocol: oidc, redirectUris: ["${APP_URL}/callback"], note: Set it in the app.}
upgrade:
  notes:
    - {version: "2.0.0", text: The search index is built again., breaking: true}
`

func notesApp(version, extra string) string { return fmt.Sprintf(catalogApp, version, version, extra) }

// TestAppCatalog covers the app catalog: administrators only; checks that
// refuse an install; secrets generated, sealed and never shown without
// asking; risks accepted one by one; an install wired to a proxy, a
// monitor and a backup policy; a failed install that leaves nothing; drift
// and repair without doubles; an update that rolls back by itself; an
// uninstall that removes what it says; and signed catalogs.
func TestAppCatalog(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	t.Setenv("PATH", t.TempDir())
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "appcat_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+"_telemetry CASCADE")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	// The server's Docker, as far as the catalog sees it.
	var mu sync.Mutex
	running := map[string]string{} // project: definition
	actions, volumes, routes := []string{}, []string{}, map[string]string{}
	failing, unhealthy, tenants := "", "", false
	c := app.AppCatalog
	core := c.API
	c.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if i := strings.Index(r.URL.Path, "/volumes/"); i >= 0 && r.Method == "DELETE" {
			mu.Lock()
			volumes = append(volumes, r.URL.Path[i+9:])
			mu.Unlock()
			w.WriteHeader(204)
			return
		}
		core.ServeHTTP(w, r)
	})
	c.HealthWait, c.HealthPoll = time.Second, 20*time.Millisecond
	c.Compose = func(_ context.Context, _, name, action, definition string, _ io.Writer) error {
		mu.Lock()
		defer mu.Unlock()
		actions = append(actions, action+" "+name)
		if action == "down" {
			delete(running, name)
			return nil
		}
		running[name] = definition
		if failing != "" && strings.Contains(definition, failing) {
			return errors.New("a container did not start")
		}
		return nil
	}
	c.Containers = func(context.Context, string) ([]map[string]any, error) {
		mu.Lock()
		defer mu.Unlock()
		out := []map[string]any{{"Names": []any{"/other"}, "State": "running", "Labels": map[string]any{"traefik.http.routers.x.rule": "Host(`shop.example.com`)"}, "Ports": []any{map[string]any{"PublicPort": 8100, "Type": "tcp"}}}}
		for name, def := range running {
			status := "Up 1 second"
			if unhealthy != "" && strings.Contains(def, unhealthy) {
				status = "Up 1 second (unhealthy)"
			}
			label := ""
			if ids, _ := appmanifest.LabelValues(def, "wemanageit.app"); len(ids) > 0 {
				label = ids[0]
			}
			labels := map[string]any{"com.docker.compose.project": name, "wemanageit.app": label}
			if tenants {
				labels[workload.Label] = "2"
			}
			out = append(out, map[string]any{"Names": []any{"/" + name + "-web-1"}, "State": "running", "Status": status, "Labels": labels, "Ports": []any{}})
		}
		return out, nil
	}
	c.Routers = func(context.Context) ([]appcatalog.Router, error) {
		return []appcatalog.Router{{ID: "proxy/1", Name: "Proxy"}}, nil
	}
	c.Route = func(_ context.Context, router, key, host, target string) (string, string, error) {
		mu.Lock()
		defer mu.Unlock()
		routes[host] = target
		return "route-1", "", nil
	}
	c.Unroute = func(_ context.Context, router, key, host, id string) error {
		mu.Lock()
		defer mu.Unlock()
		delete(routes, host)
		return nil
	}

	srv := httptest.NewServer(app)
	defer srv.Close()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator := client(), client()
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
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	decode := func(b []byte, v any) {
		t.Helper()
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "cat-admin", "password": "cat-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "cat-operator", "password": "cat-operator-password", "role": "operator"}, 201)
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "cat-operator", "password": "cat-operator-password"}, 200)
	env := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "apps", "endpoint": "unix:///var/run/docker.sock"}, 200))
	repo := idOf(call(admin, "POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": t.TempDir()}, "password": "p"}, 200))

	elsewhere := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "elsewhere", "endpoint": "unix:///var/run/docker.sock"}, 200))

	// Administrators only, every route.
	id := platform.ID()
	for _, x := range []string{"GET ", "GET /options", "POST /import", "POST /check", "PUT /apps", "GET /apps/official/ghost", "DELETE /apps/imported/x", "POST /apps/official/ghost/review", "POST /apps/official/ghost/install",
		"GET /sources", "POST /sources", "PUT /sources/" + id, "DELETE /sources/" + id, "POST /sources/" + id + "/sync", "GET /installations", "GET /installations/" + id, "GET /installations/" + id + "/export", "POST /installations/" + id + "/reveal",
		"POST /installations/" + id + "/repair", "POST /installations/" + id + "/update/review", "POST /installations/" + id + "/update", "POST /installations/" + id + "/uninstall/review", "POST /installations/" + id + "/uninstall", "GET /tenants", "PUT /tenants"} {
		method, path, _ := strings.Cut(x, " ")
		call(operator, method, "/api/app-catalog"+path, map[string]any{}, 403)
	}
	var list appcatalog.Listing
	decode(call(admin, "GET", "/api/app-catalog", nil, 200), &list)
	if len(list.Apps) != 22 || slices.ContainsFunc(list.Apps, func(a appcatalog.Card) bool { return a.Warnings > 0 || !a.Signed }) {
		t.Fatalf("%d official apps", len(list.Apps))
	}

	// An own app: checked first, never replaced by accident.
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": "id: x"}, 400)
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("1.0.0", "")}, 200)
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("1.0.0", "")}, 409)
	base := "/api/app-catalog/apps/imported/notes"
	call(admin, "GET", "/api/app-catalog/apps/imported/none", nil, 404)

	install := func(name string, change func(map[string]any)) map[string]any {
		b := map[string]any{"environmentId": env, "name": name, "values": map[string]string{}, "options": map[string]any{"address": "192.0.2.10"}}
		if change != nil {
			change(b)
		}
		return b
	}
	unmet := func(body map[string]any, label string) {
		t.Helper()
		var v platform.Review
		decode(call(admin, "POST", base+"/review", body, 200), &v)
		if !v.Blocked || !slices.ContainsFunc(v.Prerequisites, func(c platform.ReviewCheck) bool { return c.State == platform.CheckUnmet && c.Label == label }) {
			t.Fatalf("%s did not refuse: %+v", label, v.Prerequisites)
		}
		call(admin, "POST", base+"/install", body, 409)
	}
	// review reads the plan of an install or an update, and puts what was
	// reviewed into the request that confirms it.
	review := func(path string, body map[string]any) (v appcatalog.Plan) {
		t.Helper()
		decode(call(admin, "POST", path+"/review", body, 200), &v)
		body["reviewed"] = v.Reviewed
		return v
	}
	reviewed := func(path string, body map[string]any) map[string]any {
		t.Helper()
		review(path, body)
		return body
	}
	unmet(install("notes", func(b map[string]any) { b["values"] = map[string]string{"PORT": "8100"} }), "Port 8100/tcp")
	unmet(install("notes", func(b map[string]any) { b["values"] = map[string]string{"NOPE": "1"} }), "Settings")
	unmet(install("Bad Name", nil), "Name")
	unmet(install("notes", func(b map[string]any) { b["environmentId"] = platform.ID() }), "Server")
	unmet(install("notes", func(b map[string]any) {
		b["options"] = map[string]any{"domain": map[string]any{"mode": "labels", "host": "a.example.com`)||Host(`b", "network": "proxy"}}
	}), "Options")
	unmet(install("notes", func(b map[string]any) {
		b["options"] = map[string]any{"backup": map[string]any{"repositoryId": platform.ID()}}
	}), "Backup")

	unmet(install("notes", func(b map[string]any) {
		b["options"] = map[string]any{"backup": map[string]any{"repositoryId": repo}}
	}), "Backup")
	if _, err := db.Exec(ctx, `UPDATE environments SET endpoint='agent://' || id WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}

	type started struct{ ID, JobID string }
	wait := func(b []byte) (started, string) {
		t.Helper()
		var s started
		decode(b, &s)
		// Two minutes: dropping a database waits for a checkpoint, which is
		// slow on a busy disk.
		for range 2400 {
			var state string
			if err := db.QueryRow(ctx, `SELECT state FROM jobs WHERE id=$1`, s.JobID).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if state != "pending" && state != "running" {
				return s, state
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the execution did not end")
		return s, ""
	}
	detail := func(id string) (d appcatalog.InstallationDetail) {
		t.Helper()
		decode(call(admin, "GET", "/api/app-catalog/installations/"+id, nil, 200), &d)
		return d
	}

	// One that does not start leaves nothing behind.
	mu.Lock()
	failing = "1.0.0"
	mu.Unlock()
	bad, state := wait(call(admin, "POST", base+"/install", reviewed(base, install("broken", func(b map[string]any) {
		b["options"] = map[string]any{"address": "192.0.2.10", "monitor": map[string]any{"enabled": true}}
	})), 202))
	mu.Lock()
	failing = ""
	left := len(running)
	mu.Unlock()
	d := detail(bad.ID)
	var stacks, monitors int
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM stacks),(SELECT count(*) FROM uptime_monitors)`).Scan(&stacks, &monitors)
	if state != "failed" || d.State != "failed" || left != 0 || stacks != 0 || monitors != 0 {
		t.Fatalf("a failed install left something: %s %s, %d running, %d Stacks, %d monitors", state, d.State, left, stacks, monitors)
	}
	if _, state = wait(call(admin, "POST", "/api/app-catalog/installations/"+bad.ID+"/uninstall", map[string]any{}, 202)); state != "succeeded" {
		t.Fatal("a failed install could not be cleared away")
	}

	// A full install.
	const secret = "entered-secret-value"
	full := install("notes", func(b map[string]any) {
		b["values"] = map[string]string{"TITLE": "Cost: $5 ${HOME}"}
		b["options"] = map[string]any{"address": "192.0.2.10", "domain": map[string]any{"mode": "router", "host": "notes.example.com", "router": "proxy/1"},
			"monitor": map[string]any{"enabled": true}, "backup": map[string]any{"repositoryId": repo}, "tile": true}
	})
	// What is installed is what was reviewed: not without a review, not
	// after the app changed, and not with other settings.
	call(admin, "POST", base+"/install", full, 400)
	swapped := reviewed(base, full)
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": strings.Replace(notesApp("1.0.0", ""), "/notes:", "/evil:", 1), "replace": true}, 200)
	if msg := string(call(admin, "POST", base+"/install", swapped, 409)); !strings.Contains(msg, "changed since you reviewed it") {
		t.Fatal(msg)
	}
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("1.0.0", ""), "replace": true}, 200)
	swapped["values"] = map[string]string{"TITLE": "Other"}
	call(admin, "POST", base+"/install", swapped, 409)
	full["values"] = map[string]string{"TITLE": "Cost: $5 ${HOME}"}
	if v := review(base, full); !slices.ContainsFunc(v.Prerequisites, func(c platform.ReviewCheck) bool {
		return c.Label == "Signature" && c.State == platform.CheckWarning && strings.Contains(c.Detail, "not signed")
	}) {
		t.Fatalf("an unsigned app without a warning: %+v", v.Prerequisites)
	}
	one, state := wait(call(admin, "POST", base+"/install", reviewed(base, full), 202))
	d = detail(one.ID)
	if state != "succeeded" || d.State != "active" || d.URL != "https://notes.example.com" || d.Health.State != "healthy" || len(d.Drift) != 0 {
		t.Fatalf("install: %s %+v", state, d.Installation)
	}
	for _, k := range []string{"secrets", "deploy", "health", "domain", "monitor", "backup", "tile"} {
		if i := slices.IndexFunc(d.Steps, func(s appcatalog.Step) bool { return s.Key == k }); i < 0 || d.Steps[i].State != "done" {
			t.Fatalf("%s was not set up: %+v", k, d.Steps)
		}
	}
	if i := slices.IndexFunc(d.Steps, func(s appcatalog.Step) bool { return s.Key == "sso" }); i < 0 || !strings.Contains(d.Steps[i].Detail, "https://notes.example.com/callback") {
		t.Fatal("no single sign-on instructions")
	}
	mu.Lock()
	definition, target := running["notes"], routes["notes.example.com"]
	mu.Unlock()
	if target != "http://192.0.2.10:8099" || !strings.Contains(definition, "Cost: $$5 $${HOME}") || !strings.Contains(definition, "BASE_URL: https://notes.example.com") {
		t.Fatalf("route %s, definition\n%s", target, definition)
	}
	unmet(install("notes", nil), "Name")
	host := func(name string) map[string]any {
		return install("second", func(b map[string]any) {
			b["values"] = map[string]string{"PORT": "8098"}
			b["options"] = map[string]any{"address": "192.0.2.10", "domain": map[string]any{"mode": "router", "host": name, "router": "proxy/1"}}
		})
	}
	// A name is taken by whatever Core knows answers to it: a container on
	// the server, a File Sharing page, a status page, Core itself.
	if _, err := db.Exec(ctx, `UPDATE file_page_settings SET hostname='files.example.com'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE auth_settings SET public_url='https://wmi.example.com'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO fw_exposure_hosts(environment_id,state,checked_at,routers) VALUES($1,'ok',now(),'[{"name":"r","container":"blog","hosts":["blog.example.com"]}]')`, elsewhere); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{"shop.example.com", "files.example.com", "wmi.example.com", "blog.example.com"} {
		unmet(host(taken), "Domain")
	}
	if v := review(base, host("free.example.com")); v.Blocked {
		t.Fatalf("a free host name is refused: %+v", v.Prerequisites)
	}
	for _, x := range hostnameTables {
		var there bool
		if db.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, x.table).Scan(&there); !there {
			t.Errorf("no table %s to look host names up in", x.table)
		}
	}
	unmet(install("second", func(b map[string]any) {
		b["values"] = map[string]string{"PORT": "8098"}
		b["options"] = map[string]any{"address": "192.0.2.10", "domain": map[string]any{"mode": "router", "host": "notes.example.com", "router": "proxy/1"}}
	}), "Domain")

	// Its generated secret is only shown when asked for.
	var shown struct{ Values map[string]string }
	decode(call(admin, "POST", "/api/app-catalog/installations/"+one.ID+"/reveal", map[string]any{}, 200), &shown)
	password := shown.Values["ADMIN_PASSWORD"]
	if len(password) != 32 || !strings.Contains(definition, password) {
		t.Fatalf("the generated password: %d characters", len(password))
	}
	quiet := func(value string) {
		t.Helper()
		for _, path := range []string{"/api/app-catalog/installations", "/api/app-catalog/installations/" + one.ID, "/api/app-catalog/installations/" + one.ID + "/export"} {
			if bytes.Contains(call(admin, "GET", path, nil, 200), []byte(value)) {
				t.Fatalf("%s shows a secret", path)
			}
		}
		for _, table := range []string{"appcat_installs", "audit_events", "jobs", "job_logs"} {
			var n int
			if err := db.QueryRow(ctx, `SELECT count(*) FROM `+table+` x WHERE x::text LIKE '%'||$1||'%'`, value).Scan(&n); err != nil {
				if strings.Contains(err.Error(), "does not exist") {
					continue
				}
				t.Fatal(err)
			}
			if n > 0 {
				t.Fatalf("%s keeps a secret in the clear", table)
			}
		}
	}
	quiet(password)

	// Drift, and a repair that makes only what is gone.
	policies := func() (n int) {
		db.QueryRow(ctx, `SELECT count(*) FROM backup_policies`).Scan(&n)
		return n
	}
	monitor := d.Steps[slices.IndexFunc(d.Steps, func(s appcatalog.Step) bool { return s.Key == "monitor" })].Ref
	call(admin, "DELETE", "/api/uptime/monitors/"+monitor, nil, 200)
	stack := func(definition string) {
		t.Helper()
		if _, err := db.Exec(ctx, `UPDATE stacks SET definition=$1 WHERE name='notes'`, vault.Seal(definition)); err != nil {
			t.Fatal(err)
		}
	}
	// A Stack of the same name that is not the app's is left alone, whatever
	// is asked, and so are containers without the app's label.
	left0 := len(actions)
	alone := func(what string) {
		t.Helper()
		for x, body := range map[string]map[string]any{"repair": {"steps": []string{"deploy"}}, "uninstall": {"volumes": true, "confirm": "notes"}} {
			if msg := string(call(admin, "POST", "/api/app-catalog/installations/"+one.ID+"/"+x, body, 409)); !strings.Contains(msg, "does not carry this app's label") {
				t.Fatalf("%s, %s: %s", what, x, msg)
			}
		}
		if len(actions) != left0 {
			t.Fatalf("%s: Compose ran %v", what, actions[left0:])
		}
	}
	stack("services: {other: {image: example.com/other}}")
	alone("another Stack")
	stack(strings.ReplaceAll(definition, one.ID, platform.ID()))
	alone("another app's Stack")
	stack(definition)
	mu.Lock()
	running["notes"] = "services: {other: {image: example.com/other}}"
	mu.Unlock()
	alone("other containers")
	// A tenant's container may carry any label its image has.
	mu.Lock()
	running["notes"], tenants = definition, true
	mu.Unlock()
	alone("a tenant's container")
	mu.Lock()
	tenants = false
	mu.Unlock()
	stack(definition + "# changed\n")
	drifted := []string{}
	for _, x := range detail(one.ID).Drift {
		drifted = append(drifted, x.Step)
	}
	if !slices.Equal(drifted, []string{"deploy", "monitor"}) {
		t.Fatalf("drift: %v", drifted)
	}
	if _, state = wait(call(admin, "POST", "/api/app-catalog/installations/"+one.ID+"/repair", map[string]any{}, 202)); state != "succeeded" {
		t.Fatal("the repair failed")
	}
	db.QueryRow(ctx, `SELECT count(*) FROM uptime_monitors`).Scan(&monitors)
	if d = detail(one.ID); len(d.Drift) != 0 || monitors != 1 || policies() != 1 {
		t.Fatalf("after the repair: %+v, %d monitors, %d policies", d.Drift, monitors, policies())
	}
	call(admin, "POST", "/api/app-catalog/installations/"+one.ID+"/repair", map[string]any{}, 409)

	// An update that is not healthy goes back by itself, and keeps the old
	// version's record.
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("2.0.0", ""), "replace": true}, 200)
	if d = detail(one.ID); d.Latest != "2.0.0" || len(d.NextNotes) != 1 {
		t.Fatalf("latest %s, %d notes", d.Latest, len(d.NextNotes))
	}
	mu.Lock()
	unhealthy = "2.0.0"
	mu.Unlock()
	update := "/api/app-catalog/installations/" + one.ID + "/update"
	if _, state = wait(call(admin, "POST", update, reviewed(update, map[string]any{"values": map[string]string{"ADMIN_PASSWORD": secret}}), 202)); state != "failed" {
		t.Fatal("an unhealthy update succeeded")
	}
	mu.Lock()
	back := running["notes"]
	unhealthy = ""
	mu.Unlock()
	if d = detail(one.ID); d.State != "active" || d.Version != "1.0.0" || back != definition || !strings.Contains(d.Message, "version 1.0.0 runs again") {
		t.Fatalf("no rollback: %s %s %q", d.State, d.Version, d.Message)
	}
	quiet(secret)
	if _, state = wait(call(admin, "POST", update, reviewed(update, map[string]any{"values": map[string]string{"ADMIN_PASSWORD": "", "PORT": "8097"}}), 202)); state != "succeeded" {
		t.Fatal("the update failed")
	}
	mu.Lock()
	now, target := running["notes"], routes["notes.example.com"]
	mu.Unlock()
	if d = detail(one.ID); d.Version != "2.0.0" || d.Latest != "" || !strings.Contains(now, password) || target != "http://192.0.2.10:8097" {
		t.Fatalf("after the update: %s, routed to %s", d.Version, target)
	}
	// A catalog never moves an app back.
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("1.0.0", ""), "replace": true}, 200)
	if _, state = wait(call(admin, "POST", update, reviewed(update, map[string]any{}), 202)); state != "succeeded" || detail(one.ID).Version != "2.0.0" {
		t.Fatal("an older catalog version was installed over a newer one")
	}

	// A new version that asks for more has to be accepted.
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("3.0.0", "\n      privileged: true"), "replace": true}, 200)
	if msg := string(call(admin, "POST", update, reviewed(update, map[string]any{}), 409)); !strings.Contains(msg, "Accept this risk") {
		t.Fatal(msg)
	}
	var risky appcatalog.Detail
	decode(call(admin, "GET", base, nil, 200), &risky)
	if risky.Warnings != 1 {
		t.Fatalf("%d warnings", risky.Warnings)
	}
	unaccepted := install("risky", func(b map[string]any) { b["values"] = map[string]string{"PORT": "8096"} })
	if v := review(base, unaccepted); v.Blocked || len(v.Risks) != 1 || v.Risks[0].Accepted {
		t.Fatalf("a risk on the review: %+v", v)
	}
	if msg := string(call(admin, "POST", base+"/install", unaccepted, 409)); !strings.Contains(msg, "Accept this risk") {
		t.Fatal(msg)
	}
	danger := risky.Inspection.Dangers()[0].ID
	two, state := wait(call(admin, "POST", base+"/install", reviewed(base, install("risky", func(b map[string]any) {
		b["values"], b["accept"] = map[string]string{"PORT": "8096", "ADMIN_PASSWORD": secret}, []string{danger}
	})), 202))
	if state != "succeeded" {
		t.Fatal("an accepted risk was refused")
	}
	quiet(secret)
	var accepted int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='appcatalog.risk.accept' AND resource LIKE $1`, two.ID+"%").Scan(&accepted)
	if accepted != 1 {
		t.Fatalf("%d audit entries for an accepted risk", accepted)
	}

	// Labels are accepted with their values: a version that changes one
	// asks again, one that does not goes ahead.
	labelled := func(version, host string) string {
		return notesApp(version, "\n      labels: {traefik.http.routers.x.rule: \"Host(`"+host+"`)\"}")
	}
	put := func(text string) {
		t.Helper()
		call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": text, "replace": true}, 200)
	}
	put(labelled("4.0.0", "one.example.com"))
	body := install("labels", func(b map[string]any) { b["values"] = map[string]string{"PORT": "8095"} })
	v := review(base, body)
	if len(v.Risks) != 1 || !strings.Contains(strings.Join(v.Risks[0].Items, " "), "one.example.com") {
		t.Fatalf("the labels are not listed: %+v", v.Risks)
	}
	body["accept"] = []string{v.Risks[0].ID}
	three, state := wait(call(admin, "POST", base+"/install", reviewed(base, body), 202))
	if state != "succeeded" {
		t.Fatal("accepted labels were refused")
	}
	change := "/api/app-catalog/installations/" + three.ID + "/update"
	put(labelled("4.1.0", "one.example.com"))
	if v := review(change, map[string]any{}); len(v.Risks) != 1 || !v.Risks[0].Accepted {
		t.Fatalf("the same labels ask again: %+v", v.Risks)
	}
	put(labelled("4.2.0", "two.example.com"))
	if msg := string(call(admin, "POST", change, reviewed(change, map[string]any{}), 409)); !strings.Contains(msg, "Accept this risk") {
		t.Fatal(msg)
	}
	moved := reviewed(change, map[string]any{})
	put(labelled("4.3.0", "two.example.com"))
	if msg := string(call(admin, "POST", change, moved, 409)); !strings.Contains(msg, "changed since you reviewed it") {
		t.Fatal(msg)
	}

	// Uninstall: what it removes, what it keeps, and its confirmation.
	remove := "/api/app-catalog/installations/" + one.ID + "/uninstall"
	call(admin, "POST", remove, map[string]any{"volumes": true, "confirm": "note"}, 409)
	if _, state = wait(call(admin, "POST", remove, map[string]any{"volumes": true, "confirm": "notes", "monitor": true, "backup": true}, 202)); state != "succeeded" {
		t.Fatalf("the uninstall failed: %s", detail(one.ID).Message)
	}
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM stacks WHERE name='notes'),(SELECT count(*) FROM uptime_monitors)`).Scan(&stacks, &monitors)
	mu.Lock()
	if len(routes) != 0 || running["notes"] != "" || !slices.Equal(volumes, []string{"notes_data"}) || stacks != 0 || monitors != 0 || policies() != 0 {
		t.Fatalf("left behind: routes %v, volumes deleted %v, %d Stacks, %d monitors, %d policies", routes, volumes, stacks, monitors, policies())
	}
	mu.Unlock()
	call(admin, "GET", "/api/app-catalog/installations/"+one.ID, nil, 404)

	// Single sign-on (WMI-3780): the identity provider makes the client and
	// the app starts with it in its settings; an update keeps it, a repair
	// makes it again, and an uninstall takes it away.
	const clientSecret = "client-secret-from-the-provider"
	connected, broken := true, true
	registered := map[string]appcatalog.SignOnRequest{}
	c.Providers = func(context.Context) ([]appcatalog.Provider, error) {
		mu.Lock()
		defer mu.Unlock()
		if !connected {
			return nil, nil
		}
		return []appcatalog.Provider{{ID: "idp|1", Name: "Accounts"}}, nil
	}
	c.SignOn = func(_ context.Context, provider string, in appcatalog.SignOnRequest) (appcatalog.Client, error) {
		mu.Lock()
		defer mu.Unlock()
		if provider != "idp|1" || broken {
			return appcatalog.Client{}, errors.New("the provider is down")
		}
		registered[in.Key] = in
		return appcatalog.Client{ID: "made-" + in.Slug, Issuer: "https://id.example.com/" + in.Slug + "/", Discovery: "https://id.example.com/" + in.Slug + "/config", ClientID: "client-of-" + in.Slug, ClientSecret: clientSecret}, nil
	}
	c.SignOff = func(_ context.Context, _, key, id string) error {
		mu.Lock()
		defer mu.Unlock()
		if registered[key].Slug != "" && id != "made-"+registered[key].Slug {
			return errors.New("not what was made: " + id)
		}
		delete(registered, key)
		return nil
	}
	signing := func(version string) string {
		s := strings.Replace(notesApp(version, ""), "note: Set it in the app.}", "fills: {enabled: SSO, discovery: SSO_CONFIG, clientId: SSO_ID, clientSecret: SSO_SECRET}}", 1)
		s = strings.Replace(s, "web: {service", "  - {name: SSO, label: Use It, type: boolean, default: \"false\"}\n  - {name: SSO_CONFIG, label: Address}\n  - {name: SSO_ID, label: Client ID}\n  - {name: SSO_SECRET, label: Client Secret, type: secret}\nweb: {service", 1)
		return strings.Replace(s, "        TITLE: ${TITLE}\n", "        TITLE: ${TITLE}\n        SSO: \"${SSO} ${SSO_CONFIG} ${SSO_ID} ${SSO_SECRET}\"\n", 1)
	}
	put(signing("5.0.0"))
	with := func(name, port, provider string) map[string]any {
		return install(name, func(b map[string]any) {
			b["values"] = map[string]string{"PORT": port}
			b["options"] = map[string]any{"address": "192.0.2.10", "sso": map[string]any{"provider": provider}}
		})
	}
	unmet(with("signed-in", "8094", "idp|2"), "Single Sign-On")
	step := func(d appcatalog.InstallationDetail) appcatalog.Step {
		return d.Steps[slices.IndexFunc(d.Steps, func(s appcatalog.Step) bool { return s.Key == "sso" })]
	}
	sso, state := wait(call(admin, "POST", base+"/install", reviewed(base, with("signed-in", "8094", "idp|1")), 202))
	mu.Lock()
	ran := running["signed-in"]
	broken = false
	mu.Unlock()
	if d = detail(sso.ID); state != "failed" || d.State != "failed" || step(d).State != "failed" || ran != "" {
		t.Fatalf("started without its client: %s, %+v", state, d.Installation)
	}
	at := "/api/app-catalog/installations/" + sso.ID
	has := func(what string) string {
		t.Helper()
		mu.Lock()
		def, req := running["signed-in"], registered["app:"+sso.ID]
		mu.Unlock()
		if !strings.Contains(def, "true https://id.example.com/signed-in/config client-of-signed-in "+clientSecret) || !slices.Equal(req.RedirectURIs, []string{req.URL + "/callback"}) {
			t.Fatalf("%s: %+v\n%s", what, req, def)
		}
		return req.URL
	}
	if _, state = wait(call(admin, "POST", at+"/repair", map[string]any{}, 202)); state != "succeeded" {
		t.Fatal("the repair did not register the app")
	}
	has("after the repair")
	if d = detail(sso.ID); d.State != "active" || step(d).State != "done" || step(d).Ref != "made-signed-in" || d.SignOn == nil || d.SignOn.ClientID != "client-of-signed-in" || len(d.Drift) != 0 {
		t.Fatalf("registered: %+v %+v", d.Steps, d.SignOn)
	}
	one.ID = sso.ID // quiet reads this installation's pages
	quiet(clientSecret)
	var shownClient struct{ ClientSecret string }
	if decode(call(admin, "POST", at+"/reveal", map[string]any{}, 200), &shownClient); shownClient.ClientSecret != clientSecret {
		t.Fatal("the client's secret is not shown when asked for")
	}
	// Another version on another port keeps the client and tells the
	// provider the new address.
	put(signing("5.1.0"))
	if _, state = wait(call(admin, "POST", at+"/update", reviewed(at+"/update", map[string]any{"values": map[string]string{"PORT": "8093", "SSO_ID": "mine"}}), 202)); state != "succeeded" {
		t.Fatal("the update failed")
	}
	if to := has("after the update"); to != "http://192.0.2.10:8093" {
		t.Fatalf("the provider still sends people to %s", to)
	}
	if _, state = wait(call(admin, "POST", at+"/uninstall", map[string]any{}, 202)); state != "succeeded" || len(registered) != 0 {
		t.Fatalf("the uninstall left %v", registered)
	}
	// An app that is configured on its own pages starts even when it could
	// not be registered, and an uninstall does not wait for a provider that
	// is gone.
	put(notesApp("5.2.0", ""))
	broken = true
	plain, state := wait(call(admin, "POST", base+"/install", reviewed(base, with("by-hand", "8094", "idp|1")), 202))
	if d = detail(plain.ID); state != "succeeded" || d.State != "active" || step(d).State != "failed" || len(d.Drift) != 1 || !d.Drift[0].Repairable {
		t.Fatalf("by hand: %s %+v", state, d.Steps)
	}
	broken = false
	at = "/api/app-catalog/installations/" + plain.ID
	if _, state = wait(call(admin, "POST", at+"/repair", map[string]any{}, 202)); state != "succeeded" || step(detail(plain.ID)).State != "done" || !strings.Contains(step(detail(plain.ID)).Detail, "Set it in the app.") {
		t.Fatalf("by hand, repaired: %s %+v", state, detail(plain.ID).Steps)
	}
	mu.Lock()
	connected = false
	mu.Unlock()
	if d = detail(plain.ID); len(d.Drift) != 1 || d.Drift[0].Repairable {
		t.Fatalf("a provider that is gone: %+v", d.Drift)
	}
	if _, state = wait(call(admin, "POST", at+"/uninstall", map[string]any{}, 202)); state != "succeeded" {
		t.Fatal("a provider that is gone holds up the uninstall")
	}

	// One database server for several apps (WMI-3781), against a real
	// PostgreSQL: each app gets a database and a user that reach nothing
	// else, keeps nobody else's, and leaves or takes its data as asked.
	c.RunIn = func(ctx context.Context, _, project, service string, command, env []string, out io.Writer) error {
		if project != "pg" || service != "db" || len(env) != 1 || !strings.Contains(command[2], "psql") || strings.Contains(strings.Join(command, " "), "PASSWORD '") {
			return fmt.Errorf("not the shared server: %s %s %v", project, service, command)
		}
		// psql runs one statement after another, each with its own commit.
		for q := range strings.SplitSeq(strings.TrimPrefix(env[0], "WMI_SQL="), ";\n") {
			if q = strings.TrimSpace(q); q == "" {
				continue
			}
			if !strings.HasPrefix(q, "SELECT") {
				if _, err := rootDB.Exec(ctx, q); err != nil {
					fmt.Fprintln(out, "ERROR:", err)
					return errors.New("exit status 3")
				}
				continue
			}
			var v string
			if err := rootDB.QueryRow(ctx, "SELECT ("+strings.TrimSuffix(q, ";")+")::text").Scan(&v); err != nil {
				return err
			}
			fmt.Fprintln(out, v)
		}
		return nil
	}
	sharing := func(version string) string {
		s := strings.Replace(notesApp(version, ""), "        TITLE: ${TITLE}\n", "        TITLE: ${TITLE}\n        DATABASE: ${DB_USER}:${DB_PASSWORD}@${DB_HOST}/${DB_NAME}\n", 1)
		s = strings.Replace(s, "  volumes:\n    data: {}\n", "    db:\n      image: example.com/postgres:17@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n      environment: {POSTGRES_PASSWORD: \"${DB_PASSWORD}\"}\n      volumes: [\"db:/db\"]\n  volumes:\n    data: {}\n    db: {}\n", 1)
		return strings.Replace(s, "web: {service", "  - {name: DB_PASSWORD, label: Database Password, type: secret, generate: 16}\ndatabase: {engine: postgres, service: db, name: notes, user: notes, password: DB_PASSWORD}\nweb: {service", 1)
	}
	put(sharing("6.0.0"))
	server := "/api/app-catalog/apps/official/postgresql-17"
	pg, state := wait(call(admin, "POST", server+"/install", reviewed(server, install("pg", nil)), 202))
	if state != "succeeded" {
		t.Fatal("the database server was not installed")
	}
	var wiring appcatalog.Wiring
	decode(call(admin, "GET", "/api/app-catalog/options?environmentId="+env, nil, 200), &wiring)
	if len(wiring.Databases) != 1 || wiring.Databases[0].ID != pg.ID || wiring.Databases[0].Engine != "postgres" {
		t.Fatalf("databases: %+v", wiring.Databases)
	}
	tag := strings.ReplaceAll(platform.ID()[:8], "-", "")
	on := func(name, port, password string) map[string]any {
		return install(name, func(b map[string]any) {
			b["values"] = map[string]string{"PORT": port, "DB_PASSWORD": password}
			b["options"] = map[string]any{"address": "192.0.2.10", "database": map[string]any{"install": pg.ID, "host": "elsewhere", "name": "postgres"}}
		})
	}
	first, second := "one-"+tag, "two-"+tag
	defer func() {
		for _, n := range []string{"app_one_" + tag, "app_two_" + tag} {
			_, _ = rootDB.Exec(context.Background(), "DROP DATABASE IF EXISTS "+n+" WITH (FORCE)")
			_, _ = rootDB.Exec(context.Background(), "DROP ROLE IF EXISTS "+n)
		}
	}()
	signIn := func(user, password, database string) error {
		x := *u
		x.User, x.Path, x.RawQuery = url.UserPassword(user, password), "/"+database, "sslmode=disable"
		conn, err := pgx.Connect(ctx, x.String())
		if err != nil {
			return err
		}
		defer conn.Close(ctx)
		_, err = conn.Exec(ctx, "CREATE TABLE IF NOT EXISTS kept(n int)")
		return err
	}
	unmet(install("three", func(b map[string]any) {
		b["options"] = map[string]any{"address": "192.0.2.10", "database": map[string]any{"install": plain.ID}}
	}), "Database")
	alpha, state := wait(call(admin, "POST", base+"/install", reviewed(base, on(first, "8092", "alpha-long-password")), 202))
	mu.Lock()
	ran = running[first]
	mu.Unlock()
	if d = detail(alpha.ID); state != "succeeded" || strings.Contains(ran, "postgres:17") || !strings.Contains(ran, "app_one_"+tag+":alpha-long-password@pg-db-1/app_one_"+tag) || !strings.Contains(ran, "name: \"pg_default\"") || slices.Contains(d.Inspection.Volumes, "db") {
		t.Fatalf("on the shared server: %s %+v\n%s", state, d.Steps, ran)
	}
	beta, state := wait(call(admin, "POST", base+"/install", reviewed(base, on(second, "8091", "beta-long-password")), 202))
	if state != "succeeded" {
		t.Fatalf("a second app: %+v", detail(beta.ID).Steps)
	}
	if err := errors.Join(signIn("app_one_"+tag, "alpha-long-password", "app_one_"+tag), signIn("app_two_"+tag, "beta-long-password", "app_two_"+tag)); err != nil {
		t.Fatal(err)
	}
	if signIn("app_one_"+tag, "alpha-long-password", "app_two_"+tag) == nil {
		t.Fatal("one app reaches the other's database")
	}
	unmet(on("one_"+tag, "8090", "x"), "Database")
	// The server stays while apps use it, and an update that goes back sets
	// the password before again.
	if msg := string(call(admin, "POST", "/api/app-catalog/installations/"+pg.ID+"/uninstall", map[string]any{}, 409)); !strings.Contains(msg, first) || !strings.Contains(msg, second) {
		t.Fatal(msg)
	}
	at = "/api/app-catalog/installations/" + alpha.ID
	put(sharing("6.1.0"))
	mu.Lock()
	unhealthy = "6.1.0"
	mu.Unlock()
	password2 := map[string]any{"values": map[string]string{"DB_PASSWORD": "gamma-long-password"}}
	if _, state = wait(call(admin, "POST", at+"/update", reviewed(at+"/update", password2), 202)); state != "failed" || signIn("app_one_"+tag, "alpha-long-password", "app_one_"+tag) != nil {
		t.Fatalf("the rollback left another password: %s", state)
	}
	mu.Lock()
	unhealthy = ""
	mu.Unlock()
	if _, state = wait(call(admin, "POST", at+"/update", reviewed(at+"/update", password2), 202)); state != "succeeded" || signIn("app_one_"+tag, "gamma-long-password", "app_one_"+tag) != nil {
		t.Fatalf("the new password: %s", state)
	}
	// Kept data waits, locked, for the app to be installed again. Somebody
	// else's database of the name is never taken.
	if _, state = wait(call(admin, "POST", at+"/uninstall", map[string]any{}, 202)); state != "succeeded" || signIn("app_one_"+tag, "gamma-long-password", "app_one_"+tag) == nil {
		t.Fatalf("the user is not locked: %s", state)
	}
	alpha, state = wait(call(admin, "POST", base+"/install", reviewed(base, on(first, "8092", "delta-long-password")), 202))
	if state != "succeeded" || signIn("app_one_"+tag, "delta-long-password", "app_one_"+tag) != nil {
		t.Fatalf("installed again: %+v", detail(alpha.ID).Steps)
	}
	if _, err := rootDB.Exec(ctx, "COMMENT ON DATABASE app_one_"+tag+" IS 'mine'"); err != nil {
		t.Fatal(err)
	}
	at = "/api/app-catalog/installations/" + alpha.ID
	gone := map[string]any{"volumes": true, "confirm": first}
	if _, state = wait(call(admin, "POST", at+"/uninstall", gone, 202)); state != "failed" || !strings.Contains(detail(alpha.ID).Message, "not this app's") {
		t.Fatalf("somebody else's database: %s %s", state, detail(alpha.ID).Message)
	}
	_, _ = rootDB.Exec(ctx, "COMMENT ON DATABASE app_one_"+tag+" IS 'wemanageit.app:"+alpha.ID+"'")
	if _, state = wait(call(admin, "POST", at+"/uninstall", gone, 202)); state != "succeeded" {
		t.Fatal(detail(alpha.ID).Message)
	}
	if _, state = wait(call(admin, "POST", "/api/app-catalog/installations/"+beta.ID+"/uninstall", map[string]any{"volumes": true, "confirm": second}, 202)); state != "succeeded" {
		t.Fatal(detail(beta.ID).Message)
	}
	var databases int
	if rootDB.QueryRow(ctx, `SELECT (SELECT count(*) FROM pg_database WHERE datname LIKE '%'||$1)+(SELECT count(*) FROM pg_roles WHERE rolname LIKE '%'||$1)`, tag).Scan(&databases); databases != 0 {
		t.Fatalf("%d databases and users left", databases)
	}
	if _, state = wait(call(admin, "POST", "/api/app-catalog/installations/"+pg.ID+"/uninstall", map[string]any{}, 202)); state != "succeeded" {
		t.Fatal("the unused server could not be uninstalled")
	}

	// Catalogs by address: signed, checked, and kept when they go wrong.
	pub, key, err := pluginkit.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := []byte(notesApp("1.0.0", ""))
	files := map[string][]byte{"/cat/apps/notes/app.yaml": manifest}
	files["/cat/catalog.yaml"], err = appmanifest.BuildIndex("Example", 5, time.Now(), []appmanifest.Entry{{ID: "notes", Path: "apps/notes/app.yaml", SHA256: appmanifest.Digest(manifest)}})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := pluginkit.Sign(files["/cat/catalog.yaml"], key)
	if err != nil {
		t.Fatal(err)
	}
	files["/cat/catalog.yaml.sig"] = []byte(sig)
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		b, ok := files[r.URL.Path]
		mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Write(b)
	}))
	defer web.Close()
	source := func(body map[string]any, want int) (s appcatalog.Source) {
		t.Helper()
		b := call(admin, "POST", "/api/app-catalog/sources", body, want)
		if want == 200 {
			decode(b, &s)
		}
		return s
	}
	for _, bad := range []string{"http://example.com/catalog.yaml", "https://user:pass@example.com/catalog.yaml", "https://example.com/other.yaml", "file:///catalog.yaml"} {
		source(map[string]any{"name": "bad", "kind": "url", "url": bad}, 400)
	}
	// The guard refuses this machine's own address, for a catalog and for
	// an import.
	if s := source(map[string]any{"name": "loopback", "kind": "url", "url": web.URL + "/cat/catalog.yaml"}, 200); !strings.Contains(s.Error, "private address") || s.Apps != 0 {
		t.Fatalf("a private address was read: %q", s.Error)
	}
	call(admin, "POST", "/api/app-catalog/import", map[string]any{"format": "casaos", "mainUrl": web.URL + "/cat/catalog.yaml"}, 502)
	c.HTTP = web.Client()
	s := source(map[string]any{"name": "signed", "kind": "url", "url": web.URL + "/cat/catalog.yaml", "publicKey": pub}, 200)
	if s.Error != "" || s.Apps != 1 {
		t.Fatalf("a signed catalog: %q, %d apps", s.Error, s.Apps)
	}
	// A properly signed index that is older than the last one is an old
	// copy served again; one with the same serial has to be the same.
	serial := func(n int64, name string) appcatalog.Source {
		t.Helper()
		index, err := appmanifest.BuildIndex(name, n, time.Now(), []appmanifest.Entry{{ID: "notes", Path: "apps/notes/app.yaml", SHA256: appmanifest.Digest(manifest)}})
		if err != nil {
			t.Fatal(err)
		}
		sig, _ := pluginkit.Sign(index, key)
		mu.Lock()
		files["/cat/catalog.yaml"], files["/cat/catalog.yaml.sig"] = index, []byte(sig)
		mu.Unlock()
		var s2 appcatalog.Source
		decode(call(admin, "POST", "/api/app-catalog/sources/"+s.ID+"/sync", nil, 200), &s2)
		return s2
	}
	if s.Serial != 5 || s.PublishedAt == nil {
		t.Fatalf("serial %d, published %v", s.Serial, s.PublishedAt)
	}
	if x := serial(4, "Example"); !strings.Contains(x.Error, "serial is 4, but 5") || x.Serial != 5 || x.Apps != 1 {
		t.Fatalf("an older index: %+v", x)
	}
	if x := serial(5, "Changed"); !strings.Contains(x.Error, "its serial did not") {
		t.Fatalf("a changed index with the same serial: %+v", x)
	}
	if x := serial(6, "Example"); x.Error != "" || x.Serial != 6 {
		t.Fatalf("the next index: %+v", x)
	}

	// Git: over https only, and no more than a catalog needs.
	repository := func(address string) string {
		t.Helper()
		id := platform.ID()
		if _, err := db.Exec(ctx, `INSERT INTO git_repositories(id,name,url,provider,branch,commit_pin,compose_path,project,owner_id) SELECT $1,$2,$3,'generic','main','','','',id FROM users WHERE username='cat-admin'`, id, "repo-"+id, address); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, address := range []string{"ssh://git@example.com/apps.git", "file:///srv/apps", "ext::sh -c id"} {
		source(map[string]any{"name": "over " + address[:3], "kind": "git", "repositoryId": repository(address)}, 400)
	}
	fetched := map[string][]byte{}
	c.GitFiles = func(_ context.Context, _, _ string, maxFiles int, maxBytes int64) (string, map[string][]byte, error) {
		if maxFiles <= 0 || maxBytes <= 0 {
			t.Errorf("a Git catalog is read without limits: %d files, %d bytes", maxFiles, maxBytes)
		}
		return "abc", fetched, nil
	}
	large := repository("https://example.com/apps.git")
	for i := range 40 {
		fetched[fmt.Sprintf("big-%d", i)] = make([]byte, 1<<20)
	}
	if x := source(map[string]any{"name": "large", "kind": "git", "repositoryId": large}, 200); !strings.Contains(x.Error, "MiB") || x.Apps != 0 {
		t.Fatalf("40 MiB were read: %+v", x)
	}
	other, _, _ := pluginkit.GenerateKey(rand.Reader)
	if s := source(map[string]any{"name": "wrong key", "kind": "url", "url": web.URL + "/cat/catalog.yaml", "publicKey": other}, 200); s.Error == "" || s.Apps != 0 {
		t.Fatal("a catalog signed with another key was accepted")
	}
	mu.Lock()
	files["/cat/catalog.yaml"] = append(files["/cat/catalog.yaml"], '\n')
	mu.Unlock()
	decode(call(admin, "POST", "/api/app-catalog/sources/"+s.ID+"/sync", nil, 200), &s)
	if s.Error == "" || s.Apps != 1 {
		t.Fatalf("a changed index: %q, %d apps", s.Error, s.Apps)
	}
	call(admin, "DELETE", "/api/app-catalog/sources/"+s.ID, nil, 200)
	call(admin, "GET", "/api/app-catalog/apps/"+s.ID+"/notes", nil, 404)
}
