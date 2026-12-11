package search

import (
	"context"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/search/query"
	"wemanageit/internal/tenancy/workload"
)

// testDB opens a pool on a schema of its own.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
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
	t.Cleanup(root.Close)
	schema := "search_tenant_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// TestSearchByTenant indexes servers and containers of the platform and of
// two tenants, alpha (2) and bravo (3), and searches as each: a tenant
// finds only its own documents, whatever its role, query, facets or
// guessed IDs; a document's tenant comes from its row (servers) or from
// its tenant label and name together (containers), never from the caller;
// the platform searches everything as before.
func TestSearchByTenant(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	// Core's base tables are there (platform.OpenDatabase); the tenancy
	// column is what adoption adds.
	if _, err := db.Exec(ctx, `ALTER TABLE environments ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1`); err != nil {
		t.Fatal(err)
	}
	const platformEnv, alphaEnv, bravoEnv = "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b", "00000000-0000-0000-0000-00000000000c"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tenant_id) VALUES($1,'web platform-secret','agent://a',1),($2,'web alpha','agent://b',2),($3,'web bravo-secret','agent://c',3)`, platformEnv, alphaEnv, bravoEnv); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.read.Close)
	container := func(id, name, label string) map[string]any {
		row := map[string]any{"Id": id, "Names": []any{"/" + name}, "Image": "nginx", "State": "running", "Labels": map[string]any{}}
		if label != "" {
			row["Labels"] = map[string]any{workload.Label: label}
		}
		return row
	}
	// One shared node (the platform's server) runs everyone's containers.
	m.Containers = func(_ context.Context, env string) ([]map[string]any, error) {
		if env != platformEnv {
			return nil, nil
		}
		return []map[string]any{
			container("c1", "t2-web", "2"),                        // alpha's
			container("c2", "t3-web-bravo-secret", "3"),           // bravo's
			container("c3", "web-platform-secret", ""),            // the platform's
			container("c4", "web-bravo-secret-forged", "2"),       // alpha's label, no prefix: the platform's
			container("c5", "t2-web-bravo-secret-unlabelled", ""), // prefix, no label: the platform's
		}, nil
	}
	m.Start()
	if err := m.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	owners := map[string]int64{}
	rows, err := db.Query(ctx, `SELECT type||':'||id,tenant_id FROM search_docs`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k string
		var v int64
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		owners[k] = v
	}
	rows.Close()
	for k, want := range map[string]int64{
		"server:" + platformEnv: 1, "server:" + alphaEnv: 2, "server:" + bravoEnv: 3,
		"container:" + platformEnv + "/c1": 2, "container:" + platformEnv + "/c2": 3, "container:" + platformEnv + "/c3": 1,
		"container:" + platformEnv + "/c4": 1, "container:" + platformEnv + "/c5": 1,
	} {
		if owners[k] != want {
			t.Errorf("%s belongs to %d, want %d (%v)", k, owners[k], want, owners)
		}
	}

	names := func(s *Scope, raw string) []string {
		t.Helper()
		n, err := query.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		hits, _, err := m.page(ctx, s, n, nil, 100, 0, Detail{})
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, h := range hits {
			out = append(out, h.Name)
		}
		slices.Sort(out)
		return out
	}
	scope := func(of tenant.ID, role string) *Scope {
		t.Helper()
		c := ctx
		if of != 0 {
			c = tenant.With(ctx, of)
		}
		s, err := m.ScopeFor(c, platform.User{ID: "00000000-0000-0000-0000-0000000000f1", Role: role}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	clean := func(who string, list []string) {
		t.Helper()
		for _, n := range list {
			if strings.Contains(n, "secret") {
				t.Errorf("%s finds %q", who, n)
			}
		}
	}
	// Inside alpha, any role (an administrator's role never applies there,
	// but a scope built with it still stays in the tenant).
	for _, role := range []string{"viewer", "operator", "admin"} {
		got := names(scope(2, role), "web")
		clean("alpha "+role, got)
		if !slices.Equal(got, []string{"t2-web", "web alpha"}) {
			t.Errorf("alpha %s finds %v", role, got)
		}
	}
	// Queries that name the other tenant's values find nothing.
	for _, raw := range []string{"bravo", "secret", "server:" + bravoEnv, "type:container", "t3-web", "name:web*", "is:recent"} {
		got := names(scope(2, "operator"), raw)
		clean("alpha "+raw, got)
	}
	// Bravo is alpha's mirror.
	if got := names(scope(3, "viewer"), "web"); !slices.Equal(got, []string{"t3-web-bravo-secret", "web bravo-secret"}) {
		t.Errorf("bravo finds %v", got)
	}
	// The platform searches every document, as before tenants.
	if got := names(scope(0, "admin"), "web"); len(got) != 8 {
		t.Errorf("the platform's administrator finds %v", got)
	}
	if got := names(scope(tenant.Platform, "viewer"), "web"); len(got) != 8 {
		t.Errorf("a platform viewer finds %v", got)
	}
	// Facets and counts come from the same filter.
	n, _ := query.Parse("web")
	facets, err := m.facets(ctx, scope(2, "operator"), n, nil)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, f := range facets["type"] {
		total += f.Count
	}
	if total != 2 {
		t.Errorf("alpha's type facets count %d documents: %+v", total, facets)
	}
	// A guessed ID of another tenant's document answers as a missing one.
	s := scope(2, "operator")
	if got := m.nameRefs(ctx, s, "server", []Facet{{Value: bravoEnv}, {Value: alphaEnv}}); len(got) != 1 || got[0].Label != "web alpha" {
		t.Errorf("alpha names the servers %+v", got)
	}
	// Text sources cannot show they are limited to a tenant: none answers.
	if !s.InTenant() || len(m.sourceNames(nil, s)) != 0 {
		t.Errorf("alpha may search text sources %v", m.sourceNames(nil, s))
	}
	if m.liveHits(ctx, s, "web") != nil {
		t.Error("alpha reaches plugins' live search")
	}
}
