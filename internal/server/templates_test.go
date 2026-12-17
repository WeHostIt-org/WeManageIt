package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/templates"
	"wemanageit/internal/platform"
)

// fakeCluster is a Kubernetes API server that records server-side applies
// and deletes.
type fakeCluster struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Bearer cluster-token" {
		w.WriteHeader(401)
		return
	}
	switch r.URL.Path {
	case "/api/v1":
		fmt.Fprint(w, `{"resources":[{"name":"namespaces","kind":"Namespace","namespaced":false},{"name":"services","kind":"Service","namespaced":true},{"name":"pods/log","kind":"Pod","namespaced":true}]}`)
		return
	case "/apis/apps/v1":
		fmt.Fprint(w, `{"resources":[{"name":"deployments","kind":"Deployment","namespaced":true},{"name":"statefulsets","kind":"StatefulSet","namespaced":true}]}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	call := r.Method + " " + r.URL.Path
	if r.Method == "PATCH" {
		var o map[string]any
		if r.Header.Get("Content-Type") != "application/apply-patch+yaml" || r.URL.Query().Get("fieldManager") != "wemanageit" || json.Unmarshal(body, &o) != nil {
			w.WriteHeader(400)
			return
		}
		if spec, ok := o["spec"].(map[string]any); ok && spec["replicas"] != nil {
			call += fmt.Sprintf(" replicas=%v", spec["replicas"])
		}
	}
	// Only changes are recorded: the inventory reads the cluster in the
	// background, at times the test does not control.
	if r.Method == "PATCH" || r.Method == "DELETE" {
		f.calls = append(f.calls, call)
	}
	fmt.Fprint(w, `{}`)
}

// TestTemplates covers built-in, custom and community templates, catalogs
// with predefined values, self-service deployments within guardrails,
// approval, policy enforcement, removal, and Kubernetes templates applied
// with server-side apply.
func TestTemplates(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	t.Setenv("PATH", t.TempDir())
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "templates_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{8}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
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
	admin, operator, outsider := client(), client(), client()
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "tpl-admin", "password": "tpl-long-password", "setupToken": "setup"}, 200)
	userID := map[string]string{}
	for name, c := range map[string]*http.Client{"tpl-operator": operator, "tpl-outsider": outsider} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "operator"}, 201)
		call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
		var id string
		db.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, name).Scan(&id)
		userID[name] = id
	}
	team := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "team", "endpoint": "unix:///var/run/docker.sock", "tags": []string{"team"}}, 200))
	other := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "other", "endpoint": "unix:///var/run/docker.sock"}, 200))
	group := idOf(call(admin, "POST", "/api/fleets/groups", map[string]any{"name": "team", "purpose": "business-unit", "matchTags": []string{"team"}}, 200))
	call(admin, "PUT", "/api/fleets/groups/"+group+"/access", map[string]any{"grants": []map[string]string{{"userId": userID["tpl-operator"], "role": "operator"}}}, 200)

	// Templates: built-ins are read-only; custom ones are validated.
	var list []templates.Template
	json.Unmarshal(call(admin, "GET", "/api/templates", nil, 200), &list)
	if len(list) < 10 || list[0].Source != "builtin" {
		t.Fatalf("templates %d", len(list))
	}
	call(operator, "GET", "/api/templates", nil, 403)
	call(admin, "PUT", "/api/templates/builtin:nginx", map[string]any{"name": "nginx"}, 400)
	custom := map[string]any{"name": "team-app", "title": "Team app", "kind": "compose", "categories": []string{"Web"},
		"definition": "services:\n  app:\n    image: ghcr.io/acme/app:${TAG}\n    restart: unless-stopped\n    environment:\n      DB_PASSWORD: ${DB_PASSWORD}\n      GREETING: ${GREETING}\n",
		"parameters": []map[string]any{{"name": "TAG", "label": "Version", "type": "select", "default": "1", "options": []map[string]string{{"label": "1", "value": "1"}, {"label": "2", "value": "2"}}},
			{"name": "DB_PASSWORD", "type": "password", "required": true, "preset": true, "default": "s3cret"}, {"name": "GREETING", "default": "hello"}}}
	bad := map[string]any{"name": "nginx", "title": "Mine", "kind": "compose", "definition": "services: {}\n"}
	call(admin, "POST", "/api/templates", bad, 409)
	bad["name"], bad["definition"] = "broken", "services: ["
	call(admin, "POST", "/api/templates", bad, 400)
	var tpl templates.Template
	json.Unmarshal(call(admin, "POST", "/api/templates", custom, 200), &tpl)
	var preview struct{ Definition string }
	json.Unmarshal(call(admin, "POST", "/api/templates/"+tpl.ID+"/preview", map[string]any{"values": map[string]string{"TAG": "2"}}, 200), &preview)
	if !strings.Contains(preview.Definition, "app:2") || !strings.Contains(preview.Definition, "DB_PASSWORD: s3cret") {
		t.Fatalf("preview %s", preview.Definition)
	}
	call(admin, "POST", "/api/templates/"+tpl.ID+"/preview", map[string]any{"values": map[string]string{"TAG": "9"}}, 400)

	// Community lists: container templates import; Git stacks are skipped.
	community := `{"version":"3","templates":[{"type":1,"title":"Whoami","image":"traefik/whoami:v1.11","ports":["8080:80/tcp"],"categories":["Tools"],
 "env":[{"name":"WHOAMI_NAME","label":"Name","default":"edge"}],"volumes":[{"container":"/data"}]},{"type":3,"title":"Stack","repository":{"url":"https://example.org/x","stackfile":"a.yml"}}]}`
	var imported struct {
		Imported int
		Skipped  []templates.Skipped
	}
	json.Unmarshal(call(admin, "POST", "/api/templates/import", map[string]any{"json": community}, 200), &imported)
	if imported.Imported != 1 || len(imported.Skipped) != 1 {
		t.Fatalf("import %+v", imported)
	}
	json.Unmarshal(call(admin, "POST", "/api/templates/import", map[string]any{"json": community}, 200), &imported)
	if imported.Imported != 1 {
		t.Fatalf("reimport %+v", imported)
	}
	call(admin, "POST", "/api/templates/import", map[string]any{"url": "http://example.org/templates.json"}, 400)

	// A published catalog predefines GREETING for the team group.
	catalog := map[string]any{"name": "Team catalog", "entries": []map[string]any{{"templateId": tpl.ID, "presets": map[string]string{"GREETING": "hi team"}}}, "groupIds": []string{group}, "published": true}
	var cat templates.Catalog
	json.Unmarshal(call(admin, "POST", "/api/templates/catalogs", catalog, 200), &cat)
	var cats []templates.Catalog
	json.Unmarshal(call(operator, "GET", "/api/templates/catalogs", nil, 200), &cats)
	if len(cats) != 1 || cats[0].Templates[0].Definition != "" || len(cats[0].Entries[0].Presets) != 0 {
		t.Fatalf("operator catalogs %+v", cats)
	}
	for _, p := range cats[0].Templates[0].Parameters {
		if (p.Name == "DB_PASSWORD" || p.Name == "GREETING") && (!p.Preset || p.Default != "") {
			t.Fatalf("preset visible %+v", p)
		}
	}

	// Self-service: catalog, group access and guardrails.
	deploy := func(c *http.Client, name, env string, values map[string]string, want int) templates.Deployment {
		t.Helper()
		var d templates.Deployment
		json.Unmarshal(call(c, "POST", "/api/templates/deploy", map[string]any{"templateId": tpl.ID, "catalogId": cat.ID, "environmentId": env, "name": name, "values": values}, want), &d)
		return d
	}
	call(operator, "POST", "/api/templates/deploy", map[string]any{"templateId": tpl.ID, "environmentId": team, "name": "x"}, 403)
	deploy(outsider, "op-app", team, nil, 403)
	deploy(operator, "op-app", other, nil, 403)
	call(admin, "POST", "/api/fleets/policies", map[string]any{"name": "team guardrails", "groupIds": []string{group}, "rules": map[string]any{"selfService": map[string]any{"maxPerUser": 1, "namePrefix": "op-"}}}, 200)
	deploy(operator, "app", team, nil, 400)
	d := deploy(operator, "op-app", team, map[string]string{"TAG": "2", "DB_PASSWORD": "mine", "GREETING": "changed"}, 202)
	if d.State != "active" || d.JobID == "" {
		t.Fatalf("deployment %+v", d)
	}
	var sealed string
	db.QueryRow(ctx, `SELECT definition FROM stacks WHERE environment_id::text=$1 AND name='op-app'`, team).Scan(&sealed)
	if def, _ := vault.Open(sealed); !strings.Contains(def, "app:2") || !strings.Contains(def, "DB_PASSWORD: s3cret") || !strings.Contains(def, "GREETING: hi team") {
		t.Fatalf("deployed definition %s", def)
	}
	var job struct{ Label, Actor string }
	json.Unmarshal(call(admin, "GET", "/api/jobs/"+d.JobID, nil, 200), &job)
	if job.Actor != "tpl-admin" || !strings.Contains(job.Label, "requested by tpl-operator") {
		t.Fatalf("job %+v", job)
	}
	deploy(operator, "op-second", team, nil, 403)
	var mine []templates.Deployment
	json.Unmarshal(call(operator, "GET", "/api/templates/deployments", nil, 200), &mine)
	json.Unmarshal(call(outsider, "GET", "/api/templates/deployments", nil, 200), &cats)
	if len(mine) != 1 || len(cats) != 0 {
		t.Fatalf("listing %d %d", len(mine), len(cats))
	}
	call(outsider, "DELETE", "/api/templates/deployments/"+d.ID, nil, 404)
	waitJob(t, call, admin, d.JobID)
	var removed templates.Deployment
	json.Unmarshal(call(operator, "DELETE", "/api/templates/deployments/"+d.ID, nil, 200), &removed)
	if removed.State != "removed" {
		t.Fatalf("removed %+v", removed)
	}
	if _, found, _ := app.Templates.Stacks.Saved(ctx, team, "op-app"); found {
		t.Fatal("stack kept after removal")
	}

	// Approval: requests wait for an administrator.
	db.Exec(ctx, `UPDATE fleet_policies SET rules=jsonb_set(rules,'{selfService,requireApproval}','true')`)
	pending := deploy(operator, "op-wait", team, nil, 202)
	if pending.State != "pending" || pending.JobID != "" {
		t.Fatalf("pending %+v", pending)
	}
	call(operator, "POST", "/api/templates/deployments/"+pending.ID+"/approve", nil, 403)
	var approved templates.Deployment
	json.Unmarshal(call(admin, "POST", "/api/templates/deployments/"+pending.ID+"/approve", nil, 202), &approved)
	if approved.State != "active" || approved.DecidedBy != "tpl-admin" || approved.JobID == "" {
		t.Fatalf("approved %+v", approved)
	}
	call(admin, "POST", "/api/templates/deployments/"+pending.ID+"/reject", nil, 409)

	// Enforced policies check the rendered definition.
	call(admin, "POST", "/api/fleets/policies", map[string]any{"name": "registries", "groupIds": []string{group}, "enforce": true, "rules": map[string]any{"registries": map[string]any{"allowed": []string{"docker.io"}}}}, 200)
	if b := call(admin, "POST", "/api/templates/deploy", map[string]any{"templateId": tpl.ID, "environmentId": team, "name": "blocked"}, 400); !bytes.Contains(b, []byte("Blocked by governance policy")) {
		t.Fatalf("policy %s", b)
	}

	// Kubernetes templates are applied with server-side apply.
	fake := &fakeCluster{}
	cluster := httptest.NewTLSServer(fake)
	defer cluster.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cluster.TLS.Certificates[0].Certificate[0]}))
	k8s := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "cluster", "kind": "kubernetes", "endpoint": cluster.URL, "tls": map[string]string{"ca": ca, "token": "cluster-token"}}, 200))
	call(admin, "POST", "/api/templates/deploy", map[string]any{"templateId": "builtin:k8s-web", "environmentId": team, "name": "web"}, 400)
	var kd templates.Deployment
	json.Unmarshal(call(admin, "POST", "/api/templates/deploy", map[string]any{"templateId": "builtin:k8s-web", "environmentId": k8s, "name": "web", "namespace": "shop", "values": map[string]string{"REPLICAS": "3"}}, 202), &kd)
	if j := waitJob(t, call, admin, kd.JobID); j.State != "succeeded" {
		t.Fatalf("apply %+v", j)
	}
	json.Unmarshal(call(admin, "DELETE", "/api/templates/deployments/"+kd.ID, nil, 200), &kd)
	if j := waitJob(t, call, admin, kd.JobID); j.State != "succeeded" {
		t.Fatalf("delete %+v", j)
	}
	fake.mu.Lock()
	got := strings.Join(fake.calls, "\n")
	fake.mu.Unlock()
	want := "PATCH /api/v1/namespaces/shop\nPATCH /apis/apps/v1/namespaces/shop/deployments/web replicas=3\nPATCH /api/v1/namespaces/shop/services/web\nDELETE /api/v1/namespaces/shop/services/web\nDELETE /apis/apps/v1/namespaces/shop/deployments/web"
	if got != want {
		t.Fatalf("cluster calls:\n%s\nwant:\n%s", got, want)
	}
}
