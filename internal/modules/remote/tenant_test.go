package remote

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestRemoteTenantGroundwork: a grant or a favourite is unique within its
// tenant, and inside a tenant only its members are people a grant may
// name or the access list names.
func TestRemoteTenantGroundwork(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "remote_tenant_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const member, outsider = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000a2"
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'member','x','viewer'),($2,'outsider','x','viewer')`, member, outsider)
	exec(`CREATE TABLE IF NOT EXISTS iam_groups(id uuid PRIMARY KEY,name text NOT NULL)`)
	exec(`CREATE TABLE tenant_members(tenant_id bigint NOT NULL,user_id uuid NOT NULL,removed_at timestamptz)`)
	exec(`INSERT INTO tenant_members(tenant_id,user_id) VALUES(2,$1)`, member)

	// The same grant and favourite in two tenants.
	for _, tn := range []int{1, 2} {
		exec(`INSERT INTO remote_connection_access(scope,scope_id,principal,tenant_id) VALUES('folder','servers','user:'||$1,$2)`, member, tn)
		exec(`INSERT INTO remote_favourites(user_id,connection_id,tenant_id) VALUES($1,'c1',$2)`, member, tn)
	}

	inTenant := tenant.With(ctx, 2)
	if _, err := m.checkPrincipal(inTenant, "user:"+member); err != nil {
		t.Fatalf("a member: %v", err)
	}
	if _, err := m.checkPrincipal(inTenant, "user:"+outsider); err == nil {
		t.Fatal("a person outside the tenant may be granted access")
	}
	if _, err := m.checkPrincipal(ctx, "user:"+outsider); err != nil {
		t.Fatalf("on the platform: %v", err)
	}
	names := m.principalNames(inTenant, []string{"user:" + member, "user:" + outsider})
	if names["user:"+member] != "member" || names["user:"+outsider] != "" {
		t.Fatalf("names in the tenant %v", names)
	}
}
