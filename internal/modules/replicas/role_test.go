package replicas

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestSetRoleRecordsAtOnce records a role change in core_replicas without
// waiting for the next heartbeat: a Core's first heartbeat, before it knows
// its role, records it as active, which a standby must correct at once.
func TestSetRoleRecordsAtOnce(t *testing.T) {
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
	schema := "replicas_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m, err := New(ctx, db, vault, false)
	if err != nil {
		t.Fatal(err)
	}
	m.URL = "http://127.0.0.1:1"
	run, stop := context.WithCancel(ctx)
	defer stop()
	go m.Run(run)
	role := func() string {
		var r string
		_ = db.QueryRow(ctx, `SELECT role FROM core_replicas WHERE id=$1`, m.ID).Scan(&r)
		return r
	}
	for deadline := time.Now().Add(10 * time.Second); role() != platform.RoleActive; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first heartbeat was not recorded")
		}
	}
	m.SetRole(platform.RoleStandby)
	if r := role(); r != platform.RoleStandby {
		t.Fatalf("role %q right after SetRole, want standby", r)
	}
}
