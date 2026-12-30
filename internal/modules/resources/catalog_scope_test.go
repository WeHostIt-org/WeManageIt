package resources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// The catalog places a stack, build or checkout by its server's name only
// for people who may read that server. A request raised to the
// administrator role for someone with a stack permission only (as
// authorize raises list requests) still reaches just what their
// permissions allow, so the stack's server is neither shown nor matched.
func TestCatalogContextNeedsTheServer(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "catalog_scope_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	// The tables the catalog reads, with the columns it uses (users and
	// environments come with the database).
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text,version int);
ALTER TABLE environments ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'docker';
CREATE TABLE IF NOT EXISTS stacks(id uuid PRIMARY KEY,name text,environment_id uuid);
CREATE TABLE IF NOT EXISTS git_repositories(id uuid,name text,url text);
CREATE TABLE IF NOT EXISTS builders(id uuid,name text,kind text);
CREATE TABLE IF NOT EXISTS checkouts(id uuid,name text,environment_id uuid,builder_id uuid);
CREATE TABLE IF NOT EXISTS builds(id uuid,name text,environment_id uuid,builder_id uuid);
CREATE TABLE IF NOT EXISTS gitops_syncs(id uuid,name text,path text);
CREATE TABLE IF NOT EXISTS gitops_automations(id uuid,target_kind text,target_id uuid);
CREATE TABLE IF NOT EXISTS procedures(id uuid,name text,description text);
CREATE TABLE IF NOT EXISTS actions(id uuid,name text,description text);
CREATE TABLE IF NOT EXISTS flows(id uuid,name text,description text,tenant_id bigint NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS schedules(id uuid,name text,expression text,tenant_id bigint NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS registries(id uuid,name text,address text);
CREATE TABLE IF NOT EXISTS webhook_triggers(id uuid,name text,action text);`); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	hidden, seen, shop, api, build := platform.ID(), platform.ID(), platform.ID(), platform.ID(), platform.ID()
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO environments(id,name,endpoint) VALUES($1,'canary-web-01','https://a'),($2,'seen-web-02','https://b')`, []any{hidden, seen}},
		{`INSERT INTO stacks(id,name,environment_id,definition) VALUES($1,'shop',$2,''),($3,'api',$4,'')`, []any{shop, hidden, api, seen}},
		{`INSERT INTO builds(id,name,environment_id) VALUES($1,'shop-image',$2)`, []any{build, hidden}},
	} {
		if _, err = db.Exec(ctx, seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}

	// A raised request for someone who may read the shop and api stacks,
	// the build and the seen server.
	allowed := map[string]bool{"stack/" + shop: true, "stack/" + api: true, "build/" + build: true, "server/" + seen: true}
	request := func(path string, restricted bool) *http.Request {
		r := httptest.NewRequest("GET", path, nil)
		c := platform.WithUser(r.Context(), platform.User{ID: "u", Username: "u", Role: "admin"})
		if restricted {
			c = platform.WithDelegation(c, platform.Delegation{Grant: "list:*", Role: "viewer"})
			c = platform.WithReacher(c, func(*http.Request, string) platform.Reach {
				return func(kind, id string) bool { return kind != "" && allowed[kind+"/"+id] }
			})
		}
		return r.WithContext(c)
	}
	serve := func(h http.HandlerFunc, r *http.Request) string {
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", r.URL, w.Code, w.Body)
		}
		return w.Body.String()
	}

	var page Page
	body := serve(m.list, request("/api/resources", true))
	json.Unmarshal([]byte(body), &page)
	contexts := map[string]string{}
	for _, it := range page.Items {
		contexts[it.Name] = it.Context
	}
	if _, ok := contexts["shop"]; !ok || contexts["shop"] != "" || contexts["shop-image"] != "" || contexts["api"] != "seen-web-02" || strings.Contains(body, "canary") {
		t.Fatalf("restricted catalog %s", body)
	}
	// Sorting and searching by context use only what may be shown.
	if body = serve(m.list, request("/api/resources?q=canary", true)); strings.Contains(body, shop) || strings.Contains(body, build) {
		t.Fatalf("matched on a hidden server %s", body)
	}
	if body = serve(m.list, request("/api/resources?sort=context", true)); strings.Contains(body, "canary") {
		t.Fatalf("sorted catalog %s", body)
	}
	if body = serve(m.Search, request("/api/search?q=canary", true)); strings.Contains(body, shop) || strings.Contains(body, "canary") {
		t.Fatalf("search matched on a hidden server %s", body)
	}
	if body = serve(m.Search, request("/api/search?q=shop", true)); !strings.Contains(body, shop) || strings.Contains(body, "canary") {
		t.Fatalf("search %s", body)
	}

	// Administrators see every server.
	if body = serve(m.Search, request("/api/search?q=canary", false)); !strings.Contains(body, shop) || !strings.Contains(body, `"context":"canary-web-01"`) {
		t.Fatalf("admin search %s", body)
	}
}
