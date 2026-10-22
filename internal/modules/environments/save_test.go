package environments

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := "environments_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	return db
}

// Only super administrators point a server at a local engine socket, and a
// raised request never changes a server or its restrictions.
func TestLocalSocketsAndDelegatedChanges(t *testing.T) {
	db := testDB(t)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
	m := &Module{DB: db, Vault: vault}
	mux := http.NewServeMux()
	m.Register(mux)
	ctx := context.Background()
	admin, super := platform.ID(), platform.ID()
	// The auth module adds super administrators.
	if _, err := db.Exec(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS super_admin boolean NOT NULL DEFAULT false`); err != nil {
		t.Fatal(err)
	}
	for id, flag := range map[string]bool{admin: false, super: true} {
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,super_admin) VALUES($1,$2,'x','admin',$3)`, id, "u"+id[:8], flag); err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, path, user, body string, d *platform.Delegation, status int) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		rctx := platform.WithUser(r.Context(), platform.User{ID: user, Username: "u", Role: "admin"})
		if d != nil {
			rctx = platform.WithDelegation(rctx, *d)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(rctx))
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
		}
	}
	local := `{"name":"local","endpoint":"unix:///var/run/docker.sock"}`
	call("POST", "/api/environments", admin, local, nil, 403)
	call("POST", "/api/environments", super, local, nil, 200)
	var id string
	if err := db.QueryRow(ctx, `SELECT id::text FROM environments WHERE name='local'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// An administrator may still rename a server that already uses one.
	call("PUT", "/api/environments/"+id, admin, `{"name":"renamed","endpoint":"unix:///var/run/docker.sock"}`, nil, 200)
	call("PUT", "/api/environments/"+id, admin, `{"name":"renamed","endpoint":"unix:///run/podman/podman.sock"}`, nil, 403)
	// Raised requests are refused.
	raised := &platform.Delegation{Grant: "server:" + id + ":write", Role: "viewer"}
	call("PUT", "/api/environments/"+id, super, `{"name":"x","endpoint":"unix:///var/run/docker.sock"}`, raised, 403)
	call("PUT", "/api/environments/"+id+"/security", super, `{}`, raised, 403)
	call("PUT", "/api/environments/"+id+"/security", admin, `{}`, nil, 200)
}
