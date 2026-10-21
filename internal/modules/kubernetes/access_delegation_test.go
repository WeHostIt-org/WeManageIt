package kubernetes

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// AccessFor starts from the person's own role: authorize raises any
// Kubernetes request to the role it needs (reaching the cluster asks only
// for read), and that raised role must not make its holder cluster admin.
func TestAccessForIgnoresTheRaisedRole(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := "kube_access_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); root.Close() })
	if _, err = db.Exec(ctx, accessSchema); err != nil {
		t.Fatal(err)
	}
	m := &Module{DB: db}
	env := platform.ID()
	user := platform.User{ID: platform.ID(), Username: "lou", Role: "admin"}
	if a := m.AccessFor(ctx, user, env); !a.Admin {
		t.Fatal("administrators are cluster admin")
	}
	raised := platform.WithDelegation(ctx, platform.Delegation{Grant: "server:" + env + ":read:logs", Role: "viewer"})
	a := m.AccessFor(raised, user, env)
	if a.Admin || len(a.Grants) != 1 || a.Grants[0].Role != "helpdesk" {
		t.Fatalf("%+v", a)
	}
}
