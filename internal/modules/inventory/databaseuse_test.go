package inventory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// TestDatabaseUse links databases to the Stacks whose definitions name
// them: a service of the same Stack, an address, and, only suggested, a
// container's name.
func TestDatabaseUse(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "inventory_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	env, shop, blog, other := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	own, far, shared, core := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	if _, err = db.Exec(ctx, `CREATE TABLE module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version));
 CREATE TABLE environments(id uuid,kind text); CREATE TABLE registries(id uuid,address text);
 CREATE TABLE database_instances(id uuid,name text,engine text,source text,environment_id text,container text,stack_id text,host text,port integer,through_agent boolean DEFAULT false,version text DEFAULT '',role text DEFAULT '',password text DEFAULT '',username text DEFAULT '',gone boolean DEFAULT false)`); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][]any{
		{own, "shop-db-1", "discovered", env, "shop-db-1", shop, "172.18.0.2", 5432},
		{far, "Main", "manual", "", "", "", "db.example.com", 5432},
		{shared, "pg-shared", "discovered", env, "pg-shared", "", "172.19.0.2", 5432},
		{core, "Core", "core", "", "", "", "db.example.com", 5432},
	} {
		if _, err = db.Exec(ctx, `INSERT INTO database_instances(id,name,engine,source,environment_id,container,stack_id,host,port) VALUES($1,$2,'postgres',$3,$4,$5,$6,$7,$8)`, x...); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	definitions := map[string]string{
		shop: "services:\n  web:\n    environment: [\"DATABASE_URL=postgres://shop:secret@db:5432/shop\"]\n  jobs:\n    depends_on: [db]\n  db:\n    image: postgres:18\n",
		blog: "services:\n  app:\n    environment:\n      DB_HOST: DB.example.com\n      REPORTS_URL: postgres://pg-shared/reports\n      WRONG_URL: postgres://db.example.com:6000/x\n      CACHE_HOST: localhost\n",
		// Names the first Stack's container from another Server.
		other: "services:\n  app:\n    environment:\n      DB_HOST: shop-db-1\n",
	}
	live := Live{StackDefinitions: func(_ context.Context, each func(id, name, env, definition string)) error {
		each(shop, "shop", env, definitions[shop])
		each(blog, "blog", env, definitions[blog])
		each(other, "other", platform.ID(), definitions[other])
		return nil
	}}
	for _, s := range []Source{{Name: "core:databases", Collect: m.collectDatabases}, {Name: "core:stacks", Collect: func(ctx context.Context) (Batch, error) { return m.collectStacks(ctx, live) }}, {Name: "core:databases", Collect: m.collectDatabases}} {
		if err = m.Collect(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	grants := Grants{Admin: true}
	m.GrantsFor = func(context.Context, platform.User) Grants { return grants }
	read := func() map[string]DatabaseUse {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/inventory/database-use", nil)
		r = r.WithContext(platform.WithUser(ctx, platform.User{ID: platform.ID(), Role: "admin"}))
		w := httptest.NewRecorder()
		mux := http.NewServeMux()
		m.Register(mux)
		mux.ServeHTTP(w, r)
		var list []DatabaseUse
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		out := map[string]DatabaseUse{}
		for _, x := range list {
			out[x.DatabaseID] = x
		}
		return out
	}
	got := read()
	if len(got) != 4 || len(got[core].Stacks) != 0 {
		t.Fatalf("%+v", got)
	}
	if s := got[own].Stacks; len(s) != 1 || s[0].StackID != shop || !s[0].Own || s[0].Suggested || !slices.Equal(s[0].Services, []string{"jobs", "web"}) {
		t.Fatalf("own %+v", s)
	}
	if s := got[far].Stacks; len(s) != 1 || s[0].StackID != blog || s[0].Own || s[0].Suggested {
		t.Fatalf("address %+v", s)
	}
	if s := got[shared].Stacks; len(s) != 1 || s[0].StackID != blog || !s[0].Suggested {
		t.Fatalf("container %+v", s)
	}
	var secrets int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM inventory_edges WHERE evidence::text LIKE '%secret%'`).Scan(&secrets); err != nil || secrets != 0 {
		t.Fatal("a password was kept", err)
	}
	// A person who may read the database alone learns only that there are
	// Stacks.
	grants = Grants{UserID: platform.ID(), Resources: true, Permit: func(kind, _, _ string) bool { return kind == "database" }}
	if got = read(); len(got) != 3 || len(got[own].Stacks) != 0 || got[own].Hidden != 1 {
		t.Fatalf("%+v", got)
	}
}
