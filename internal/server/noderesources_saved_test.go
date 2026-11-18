package server

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"os"
	"testing"
	"time"

	"wemanageit/internal/modules/connresources"
)

// TestNodeResourcesSaved covers who saved a node resource (audit 2026-11
// M-4): a save by an administrator is noted, and the migration notes the
// resources that existed before saves were, only for those whose last
// editor is an active administrator.
func TestNodeResourcesSaved(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "noderessaved", 93)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "vic", "password": "vic-password", "role": "viewer"}, 201)
	call(admin, "POST", "/api/users", map[string]string{"username": "gone", "password": "gone-password", "role": "admin"}, 201)

	resource := func(name, kind string, value map[string]any) string {
		return idOf(call(admin, "POST", "/api/connection-resources", map[string]any{"name": name, "type": kind, "value": value}, 200))
	}
	pg := map[string]any{"host": "10.0.0.5", "port": 5432, "user": "u", "password": "pg-pass-word", "dbname": "d", "sslmode": "disable"}
	byAdmin := resource("by-admin", "postgresql", pg)
	byViewer := resource("by-viewer", "postgresql", pg)
	byGone := resource("by-gone", "smtp", map[string]any{"host": "10.0.0.6", "port": 25, "user": "m", "password": "smtp-pass-word", "from": "a@example.com"})
	saved := func(id string) bool {
		var ok bool
		_ = db.QueryRow(ctx, `SELECT admin_saved FROM credential_state WHERE resource_id::text=$1`, id).Scan(&ok)
		return ok
	}
	if !saved(byAdmin) || !saved(byGone) {
		t.Fatal("an administrator's save of a node resource was not noted")
	}

	// As before saves were noted: no state, and the migration not yet run.
	for _, q := range []string{
		`DELETE FROM credential_state`,
		`DELETE FROM module_migrations WHERE module='connresources' AND version=5`,
		`UPDATE connection_resources SET updated_by='vic' WHERE name='by-viewer'`,
		`UPDATE connection_resources SET updated_by='gone' WHERE name='by-gone'`,
		`UPDATE users SET status='disabled' WHERE username='gone'`,
	} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := connresources.New(ctx, db, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !saved(byAdmin) {
		t.Error("a resource an active administrator last saved was not noted")
	}
	if saved(byViewer) {
		t.Error("a resource a viewer last saved counts as an administrator's")
	}
	if saved(byGone) {
		t.Error("a resource a disabled administrator last saved counts as an administrator's")
	}
	// The migration runs once.
	if _, err := db.Exec(ctx, `UPDATE credential_state SET admin_saved=false`); err != nil {
		t.Fatal(err)
	}
	if _, err := connresources.New(ctx, db, nil, nil); err != nil {
		t.Fatal(err)
	}
	if saved(byAdmin) {
		t.Error("the migration ran twice")
	}
}
