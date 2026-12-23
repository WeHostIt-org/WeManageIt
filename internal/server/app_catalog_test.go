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

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/modules/appcatalog"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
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
	failing, unhealthy := "", ""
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
		out := []map[string]any{{"Names": []any{"/other"}, "State": "running", "Labels": map[string]any{}, "Ports": []any{map[string]any{"PublicPort": 8100, "Type": "tcp"}}}}
		for name, def := range running {
			status := "Up 1 second"
			if unhealthy != "" && strings.Contains(def, unhealthy) {
				status = "Up 1 second (unhealthy)"
			}
			out = append(out, map[string]any{"Names": []any{"/" + name + "-web-1"}, "State": "running", "Status": status, "Labels": map[string]any{"com.docker.compose.project": name}, "Ports": []any{}})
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
	if len(list.Apps) != 20 || slices.ContainsFunc(list.Apps, func(a appcatalog.Card) bool { return a.Warnings > 0 || !a.Signed }) {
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
		for range 400 {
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
	bad, state := wait(call(admin, "POST", base+"/install", install("broken", func(b map[string]any) {
		b["options"] = map[string]any{"address": "192.0.2.10", "monitor": map[string]any{"enabled": true}}
	}), 202))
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
	one, state := wait(call(admin, "POST", base+"/install", full, 202))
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
	if _, err := db.Exec(ctx, `UPDATE stacks SET definition=$1 WHERE name='notes'`, vault.Seal("services: {}")); err != nil {
		t.Fatal(err)
	}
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
	if _, state = wait(call(admin, "POST", update, map[string]any{"values": map[string]string{"ADMIN_PASSWORD": secret}}, 202)); state != "failed" {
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
	if _, state = wait(call(admin, "POST", update, map[string]any{"values": map[string]string{"ADMIN_PASSWORD": "", "PORT": "8097"}}, 202)); state != "succeeded" {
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
	if _, state = wait(call(admin, "POST", update, map[string]any{}, 202)); state != "succeeded" || detail(one.ID).Version != "2.0.0" {
		t.Fatal("an older catalog version was installed over a newer one")
	}

	// A new version that asks for more has to be accepted.
	call(admin, "PUT", "/api/app-catalog/apps", map[string]any{"text": notesApp("3.0.0", "\n      privileged: true"), "replace": true}, 200)
	if msg := string(call(admin, "POST", update, map[string]any{}, 409)); !strings.Contains(msg, "Accept this risk") {
		t.Fatal(msg)
	}
	var risky appcatalog.Detail
	decode(call(admin, "GET", base, nil, 200), &risky)
	if risky.Warnings != 1 {
		t.Fatalf("%d warnings", risky.Warnings)
	}
	unmet(install("risky", func(b map[string]any) { b["values"] = map[string]string{"PORT": "8096"} }), "Risk")
	danger := risky.Inspection.Dangers()[0].ID
	two, state := wait(call(admin, "POST", base+"/install", install("risky", func(b map[string]any) {
		b["values"], b["accept"] = map[string]string{"PORT": "8096", "ADMIN_PASSWORD": secret}, []string{danger}
	}), 202))
	if state != "succeeded" {
		t.Fatal("an accepted risk was refused")
	}
	quiet(secret)
	var accepted int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='appcatalog.risk.accept' AND resource LIKE $1`, two.ID+"%").Scan(&accepted)
	if accepted != 1 {
		t.Fatalf("%d audit entries for an accepted risk", accepted)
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

	// Catalogs by address: signed, checked, and kept when they go wrong.
	pub, key, err := pluginkit.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := []byte(notesApp("1.0.0", ""))
	files := map[string][]byte{"/cat/apps/notes/app.yaml": manifest}
	files["/cat/catalog.yaml"], err = appmanifest.BuildIndex("Example", []appmanifest.Entry{{ID: "notes", Path: "apps/notes/app.yaml", SHA256: appmanifest.Digest(manifest)}})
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
