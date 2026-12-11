package tenancy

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
)

// TestNodeRule: a server with another tenant's containers is never
// dedicated; taking a server back, or ending a dedication, while tenant
// containers run there needs confirmation; an empty server moves freely.
func TestNodeRule(t *testing.T) {
	seven, eight := int64(7), int64(8)
	none := map[int64]bool{}
	only7 := map[int64]bool{7: true}
	both := map[int64]bool{7: true, 8: true}
	for _, c := range []struct {
		name             string
		from             string
		fromT            *int64
		to               string
		toT              *int64
		present          map[int64]bool
		problem, confirm bool
	}{
		{"empty to dedicated", "platform", nil, "dedicated", &seven, none, false, false},
		{"shared with own containers to dedicated", "shared", nil, "dedicated", &seven, only7, false, false},
		{"shared with others to dedicated", "shared", nil, "dedicated", &eight, only7, true, false},
		{"two tenants to dedicated", "shared", nil, "dedicated", &seven, both, true, false},
		{"dedicated moved to another tenant", "dedicated", &seven, "dedicated", &eight, only7, true, false},
		{"empty dedicated released", "dedicated", &seven, "shared", nil, none, false, false},
		{"dedicated released with workloads", "dedicated", &seven, "shared", nil, only7, false, true},
		{"dedicated taken back with workloads", "dedicated", &seven, "platform", nil, only7, false, true},
		{"shared taken back with workloads", "shared", nil, "platform", nil, both, false, true},
		{"empty shared taken back", "shared", nil, "platform", nil, none, false, false},
		{"platform offered as shared", "platform", nil, "shared", nil, none, false, false},
	} {
		problem, confirm := NodeRule(c.from, c.fromT, c.to, c.toT, c.present)
		if (problem != "") != c.problem || confirm != c.confirm {
			t.Errorf("%s: problem %q confirm %v", c.name, problem, confirm)
		}
	}
	// Containers are read by their tenant label; unlabelled ones (the
	// platform's) and malformed labels belong to no tenant.
	got := nodeTenants([]NodeContainer{
		{Name: "/t7-web", Labels: map[string]string{"io.wemanageit.tenant": "7"}},
		{Name: "/platform", Labels: map[string]string{}},
		{Name: "/odd", Labels: map[string]string{"io.wemanageit.tenant": "1"}},
		{Name: "/bad", Labels: map[string]string{"io.wemanageit.tenant": "x"}},
	})
	if len(got) != 1 || !got[7] {
		t.Fatalf("tenants on the server: %v", got)
	}
}

// TestTenantIndexes: adoption builds the tenant_id indexes online, valid,
// once; tenant_nodes exists with its rules.
func TestTenantIndexes(t *testing.T) {
	db := ownDatabase(t)
	ctx := context.Background()
	populate(t, db)
	r, err := Adopt(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"environments_tenant", "stacks_tenant"} {
		if !slices.Contains(r.Indexed, want) {
			t.Fatalf("%s not built: %v", want, r.Indexed)
		}
		if n := count(t, db, `SELECT count(*) FROM pg_index WHERE indisvalid AND indexrelid=to_regclass('`+want+`')`); n != 1 {
			t.Fatalf("%s is not a valid index", want)
		}
	}
	again, err := Adopt(ctx, db)
	if err != nil || len(again.Indexed) != 0 {
		t.Fatalf("second start rebuilt indexes: %v %v", again.Indexed, err)
	}
	if _, err := New(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO tenant_nodes(environment_id,mode,tenant_id) VALUES(gen_random_uuid(),'shared',1)`); err == nil {
		t.Fatal("a shared server named a tenant")
	}
	if _, err := db.Exec(ctx, `INSERT INTO tenant_nodes(environment_id,mode) VALUES(gen_random_uuid(),'dedicated')`); err == nil {
		t.Fatal("a dedicated server named no tenant")
	}
}

// ownDatabase opens a pool on a database of its own, with Core's base
// tables. CREATE INDEX CONCURRENTLY waits for every older transaction in
// its database, whatever schema it works in, and a build that waits more
// than 3 seconds is left for the next start: the other packages' tests
// sharing the test database would decide whether the indexes are built.
func ownDatabase(t *testing.T) *pgxpool.Pool {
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
	name := "tenancy_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })
	u, _ := url.Parse(raw)
	u.Path = "/" + name
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}
