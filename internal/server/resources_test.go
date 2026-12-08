package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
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
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestResourceOrganization covers resource details (tags, descriptions and
// quick links), the paged catalog, global search with stack services and
// containers, the dashboard summary, paged containers and paged activity.
func TestResourceOrganization(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Engine: five containers.
	engine := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(r.URL.Path, "/v1.47") {
		case "/version":
			fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
		case "/containers/json":
			fmt.Fprint(w, `[{"Id":"c1","Names":["/redis-cache"],"Image":"redis:7","State":"running","Created":5},
{"Id":"c2","Names":["/web-1"],"Image":"nginx:1.27","State":"running","Created":4},
{"Id":"c3","Names":["/web-2"],"Image":"nginx:1.27","State":"exited","Created":3},
{"Id":"c4","Names":["/Worker"],"Image":"app:2","State":"paused","Created":2},
{"Id":"c5","Names":["/backup"],"Image":"restic:0.17","State":"exited","Created":1}]`)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"message":"not found"}`)
		}
	}))
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	engineCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	engineKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "resources_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, viewer := client(), client()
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
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "org-admin", "password": "org-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "org-viewer", "password": "org-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "org-viewer", "password": "org-viewer-password"}, 200)

	env := id(call(admin, "POST", "/api/environments", map[string]any{"name": "production", "endpoint": engine.URL, "tags": []string{"eu"}, "tls": map[string]string{"ca": engineCA, "certificate": engineCA, "key": engineKey}}, 200))
	stack := id(call(admin, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "shop", "definition": "services:\n  cache:\n    image: redis:7\n  api:\n    build: .\n  front:\n    image: nginx:1.27\n"}, 200))
	old := id(call(admin, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "legacy", "definition": "services:\n  old:\n    image: busybox\n"}, 200))
	call(admin, "POST", "/api/actions", map[string]any{"name": "report", "description": "Weekly capacity report", "script": "1"}, 200)
	call(admin, "POST", "/api/registries", map[string]any{"name": "Harbor", "provider": "custom", "address": "harbor.example.com", "username": "robot", "secret": "s3cret"}, 200)

	// Details: validation, access and storage.
	details := map[string]any{"description": "Customer storefront", "tags": []string{"shop", " team-a ", "shop", ""}, "links": []map[string]string{{"title": "Runbook", "url": "https://wiki.example.com/shop"}, {"url": "http://grafana.example.com/d/shop"}}}
	call(viewer, "PUT", "/api/resources/stack/"+stack, details, 403)
	call(admin, "PUT", "/api/resources/cluster/"+stack, details, 404)
	call(admin, "PUT", "/api/resources/stack/"+platform.ID(), details, 404)
	call(admin, "PUT", "/api/resources/stack/"+stack, map[string]any{"links": []map[string]string{{"title": "x", "url": "javascript:alert(1)"}}}, 400)
	call(admin, "PUT", "/api/resources/stack/"+stack, map[string]any{"tags": strings.Fields(strings.Repeat("a b c d e f g h i j k l m n o p q r s t u ", 1))}, 400)
	call(admin, "PUT", "/api/resources/stack/"+stack, map[string]any{"description": strings.Repeat("d", 501)}, 400)
	var saved struct {
		Tags  []string
		Links []struct{ Title, URL string }
	}
	json.Unmarshal(call(admin, "PUT", "/api/resources/stack/"+stack, details, 200), &saved)
	if strings.Join(saved.Tags, ",") != "shop,team-a" || saved.Links[1].Title != "grafana.example.com" {
		t.Fatalf("saved %+v", saved)
	}
	call(admin, "PUT", "/api/resources/stack/"+old, map[string]any{"description": "Old shop", "tags": []string{"retired"}}, 200)
	// Environment tags are the environment's own tags.
	call(admin, "PUT", "/api/resources/environment/"+env, map[string]any{"description": "Main cluster", "tags": []string{"eu", "critical"}}, 200)
	if listed := call(viewer, "GET", "/api/environments", nil, 200); !bytes.Contains(listed, []byte(`"tags":["eu","critical"]`)) {
		t.Fatalf("environment tags %s", listed)
	}

	// The catalog: paging, sorting, filters and role visibility.
	type page struct {
		Items []struct {
			Kind, ID, Name, Context, Description string
			Tags                                 []string
		}
		Total int
		Kinds map[string]int
		Tags  []string
	}
	var p page
	p = page{}
	json.Unmarshal(call(admin, "GET", "/api/resources?limit=2&sort=name&order=desc", nil, 200), &p)
	if p.Total != 5 || len(p.Items) != 2 || p.Items[0].Name != "shop" || p.Items[1].Name != "report" || p.Kinds["stack"] != 2 || strings.Join(p.Tags, ",") != "critical,eu,retired,shop,team-a" {
		t.Fatalf("catalog %+v", p)
	}
	p = page{}
	json.Unmarshal(call(admin, "GET", "/api/resources?limit=2&offset=4&sort=name&order=desc", nil, 200), &p)
	if len(p.Items) != 1 || p.Items[0].Name != "Harbor" {
		t.Fatalf("last page %+v", p)
	}
	p = page{}
	json.Unmarshal(call(admin, "GET", "/api/resources?tag=shop", nil, 200), &p)
	if p.Total != 1 || p.Items[0].Context != "production" || p.Items[0].Description != "Customer storefront" {
		t.Fatalf("tag filter %+v", p)
	}
	p = page{}
	json.Unmarshal(call(admin, "GET", "/api/resources?q=capacity", nil, 200), &p)
	if p.Total != 1 || p.Items[0].Kind != "action" || p.Items[0].Description != "Weekly capacity report" {
		t.Fatalf("description search %+v", p)
	}
	p = page{}
	json.Unmarshal(call(admin, "GET", "/api/resources?kind=stack&q=%25", nil, 200), &p)
	if p.Total != 0 || p.Kinds["stack"] != 0 {
		t.Fatalf("wildcards are literal %+v", p)
	}
	p = page{}
	json.Unmarshal(call(viewer, "GET", "/api/resources", nil, 200), &p)
	if p.Total != 1 || p.Items[0].Kind != "environment" || p.Items[0].Description != "Main cluster" || strings.Join(p.Tags, ",") != "critical,eu" {
		t.Fatalf("viewer catalog %+v", p)
	}
	call(admin, "GET", "/api/resources?sort=size", nil, 400)
	call(admin, "GET", "/api/resources?limit=501", nil, 400)
	call(admin, "GET", "/api/resources?kind=pod", nil, 400)

	// Stacks list their declared services.
	if listed := call(admin, "GET", "/api/stacks", nil, 200); !bytes.Contains(listed, []byte(`{"name":"api","image":"","build":true}`)) {
		t.Fatalf("stack services %s", listed)
	}

	// Global search (the search module; see search_test.go for scoping).
	// The inventory's first background round runs two seconds after
	// start-up, so on a slow runner its assets were sometimes indexed and
	// sometimes not; collecting here makes them always present.
	if err := app.Inventory.CollectAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.Search.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	type results struct {
		Groups []struct {
			Type string
			Hits []struct {
				Name, Detail string
				Nav          struct{ EnvironmentID, StackID string }
			}
		}
	}
	hits := func(c *http.Client, q string) map[string]string {
		var found results
		json.Unmarshal(call(c, "GET", "/api/search?q="+q, nil, 200), &found)
		out := map[string]string{}
		for _, g := range found.Groups {
			for _, h := range g.Hits {
				out[g.Type+":"+h.Name] = h.Detail + "|" + h.Nav.StackID + "|" + h.Nav.EnvironmentID
			}
		}
		return out
	}
	found := hits(admin, "redis")
	if found["service:cache"] != "redis:7|"+stack+"|"+env || found["container:redis-cache"] != "redis:7 · running||"+env {
		t.Fatalf("search %+v", found)
	}
	if found = hits(admin, "team-a"); len(found) != 1 {
		t.Fatalf("tag search %+v", found)
	}
	// The viewer reads the environment, so it sees the container and its
	// inventory asset (guarded by the same environment), but not the
	// stack's service.
	if found = hits(viewer, "redis"); len(found) != 2 || found["container:redis-cache"] == "" || found["asset:redis-cache"] != "container:"+env+"/redis-cache||" {
		t.Fatalf("viewer search %+v", found)
	}
	call(viewer, "GET", "/api/search?q=", nil, 400)

	// Deleted resources lose their details.
	call(admin, "DELETE", "/api/stacks/"+old, nil, 200)
	call(admin, "PUT", "/api/resources/stack/"+stack, details, 200)
	var orphans int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM resource_metadata WHERE id=$1`, old).Scan(&orphans); err != nil || orphans != 0 {
		t.Fatalf("orphaned details %d %v", orphans, err)
	}

	// Paged containers.
	var containers struct {
		Items []struct {
			Names []string
			State string
		}
		Total  int
		States map[string]int
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+env+"/containers/page?sort=name&order=desc&limit=2", nil, 200), &containers)
	if containers.Total != 5 || len(containers.Items) != 2 || containers.Items[0].Names[0] != "/Worker" || containers.Items[1].Names[0] != "/web-2" || containers.States["exited"] != 2 {
		t.Fatalf("containers %+v", containers)
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+env+"/containers/page?q=web&state=exited", nil, 200), &containers)
	if containers.Total != 1 || containers.Items[0].Names[0] != "/web-2" || containers.States["running"] != 1 {
		t.Fatalf("filtered containers %+v", containers)
	}
	json.Unmarshal(call(viewer, "GET", "/api/environments/"+env+"/containers/page?sort=created&offset=4", nil, 200), &containers)
	if len(containers.Items) != 1 || containers.Items[0].Names[0] != "/redis-cache" {
		t.Fatalf("created order %+v", containers)
	}
	call(viewer, "GET", "/api/environments/"+env+"/containers/page?order=up", nil, 400)

	// Summary.
	agent := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-a','agent://'||$1::text,'{}')`, agent); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO agents(id,last_seen) VALUES($1,now()-interval '10 minutes')`, agent); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO monitoring_alerts(environment_id,resource,level,value,threshold) VALUES($1,'cpu','critical',99,90)`, env); err != nil {
		t.Fatal(err)
	}
	type summary struct {
		Environments struct{ Total, Docker int }
		Servers      struct{ Total, Offline int }
		Alerts       struct{ Open, Critical int }
		Executions   *struct{ Failed int }
		Schedules    *struct{ Enabled int }
	}
	var s summary
	json.Unmarshal(call(viewer, "GET", "/api/summary", nil, 200), &s)
	if s.Environments.Total != 2 || s.Servers.Total != 1 || s.Servers.Offline != 1 || s.Alerts.Critical != 1 || s.Executions != nil {
		t.Fatalf("viewer summary %+v", s)
	}
	json.Unmarshal(call(admin, "GET", "/api/summary", nil, 200), &s)
	if s.Executions == nil || s.Schedules == nil {
		t.Fatalf("admin summary %+v", s)
	}

	// Stack sources: edited here until a Resource Sync applies it; then the
	// sync, its repository, Git-only automation and drift are reported.
	type source struct {
		Mode    string
		Version int
		Files   []string
		Owner   *struct {
			Kind, Name, Repository, URL, Branch, Path string
			GitOnly, Drift                            bool
		}
	}
	var src source
	json.Unmarshal(call(admin, "GET", "/api/stacks/"+stack+"/source", nil, 200), &src)
	if src.Mode != "editor" || src.Owner != nil || len(src.Files) != 1 || src.Files[0] != "compose.yaml" {
		t.Fatalf("editor source %+v", src)
	}
	call(viewer, "GET", "/api/stacks/"+stack+"/source", nil, 403)
	var ownerID, shopDefinition string
	if err = db.QueryRow(ctx, `SELECT u.id::text FROM users u LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	var listed []struct{ ID, Definition string }
	json.Unmarshal(call(admin, "GET", "/api/stacks", nil, 200), &listed)
	for _, s := range listed {
		if s.ID == stack {
			shopDefinition = s.Definition
		}
	}
	sum := sha256.Sum256([]byte(shopDefinition))
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO git_repositories(id,name,url,provider,branch,commit_pin,compose_path,project,owner_id) VALUES('11111111-1111-4111-8111-111111111111','infra','https://git.example.com/infra.git','generic','main','','','',$1)`, []any{ownerID}},
		{`INSERT INTO gitops_syncs(id,name,repository_id,path,owner_id,applied_commit,applied_at) VALUES('22222222-2222-4222-8222-222222222222','platform','11111111-1111-4111-8111-111111111111','stacks',$1,'7e91c4a',now())`, []any{ownerID}},
		{`INSERT INTO gitops_resources(kind,key,sync_id,name,digest) VALUES('stack',$1,'22222222-2222-4222-8222-222222222222','shop',$2)`, []any{env + "/shop", hex.EncodeToString(sum[:])}},
	} {
		if _, err = db.Exec(ctx, seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}
	json.Unmarshal(call(admin, "GET", "/api/stacks/"+stack+"/source", nil, 200), &src)
	if o := src.Owner; o == nil || o.Kind != "sync" || o.Name != "platform" || o.Repository != "infra" || o.Branch != "main" || o.Path != "stacks" || o.GitOnly || o.Drift {
		t.Fatalf("synced source %+v", src.Owner)
	}
	if _, err = db.Exec(ctx, `UPDATE gitops_resources SET digest='old' WHERE key=$1`, env+"/shop"); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(call(admin, "GET", "/api/stacks/"+stack+"/source", nil, 200), &src)
	if src.Owner == nil || !src.Owner.Drift {
		t.Fatalf("drift %+v", src.Owner)
	}

	// Attention: critical before warning, informational alerts left to
	// their pages, each item pointing at where it is handled.
	if _, err = db.Exec(ctx, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title,started_at) VALUES
 ('stack:a','stack_state','warning',$1,'stack','s1','shop','Stack shop is partly down',now()),
 ('update:a','image_update','info',$1,'image','i1','nginx','Update for nginx',now())`, env); err != nil {
		t.Fatal(err)
	}
	type attention struct {
		Items []struct {
			Source, Level, Title, Page, EnvironmentID, ResourceKind, ResourceID string
		}
		Unavailable []string
	}
	var a attention
	json.Unmarshal(call(viewer, "GET", "/api/attention", nil, 200), &a)
	if len(a.Items) != 2 || len(a.Unavailable) != 0 || a.Items[0].Level != "critical" || a.Items[0].Page != "Monitoring" || a.Items[0].EnvironmentID != env ||
		a.Items[1].Page != "Compose stacks" || a.Items[1].ResourceID != "s1" {
		t.Fatalf("viewer attention %+v", a)
	}
	json.Unmarshal(call(admin, "GET", "/api/attention", nil, 200), &a)
	for _, i := range a.Items {
		if i.Level != "critical" && i.Level != "warning" {
			t.Fatalf("informational item %+v", i)
		}
	}

	// Paged activity.
	var activity []struct{ ID int64 }
	json.Unmarshal(call(admin, "GET", "/api/audit", nil, 200), &activity)
	var older []struct{ ID int64 }
	json.Unmarshal(call(admin, "GET", fmt.Sprintf("/api/audit?before=%d", activity[1].ID), nil, 200), &older)
	if len(activity) < 3 || older[0].ID >= activity[1].ID || len(older) != len(activity)-2 {
		t.Fatalf("activity %d older %d", len(activity), len(older))
	}
	call(admin, "GET", "/api/audit?before=x", nil, 400)
}
