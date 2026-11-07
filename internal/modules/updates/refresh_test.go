package updates

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func refreshFixture(t *testing.T) (*Module, string) {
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
	schema := "updates_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); _, _ = root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); root.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, vault, queue)
	if err != nil {
		t.Fatal(err)
	}
	env := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'host','agent://a')`, env); err != nil {
		t.Fatal(err)
	}
	return m, env
}

// After a deploy, image updates follow what the Server runs without asking
// registries; after a pull they ask again.
func TestRefreshAfterDeployAndPull(t *testing.T) {
	m, env := refreshFixture(t)
	ctx := context.Background()
	running := "sha256:old"
	m.Containers = func(context.Context, string) ([]map[string]any, error) {
		return []map[string]any{
			{"Names": []any{"/shop-web-1"}, "Image": "nginx:latest", "ImageID": running, "Labels": map[string]any{"com.docker.compose.project": "shop", "com.docker.compose.service": "web"}},
			{"Names": []any{"/cache"}, "Image": "redis:7", "ImageID": "sha256:redis"},
		}, nil
	}
	m.Images = func(context.Context, string) ([]Image, error) {
		return []Image{{ID: "sha256:old", Digests: []string{"nginx@sha256:d1"}}, {ID: "sha256:new", Digests: []string{"nginx@sha256:d2"}}, {ID: "sha256:redis", Digests: []string{"redis@sha256:r1"}}}, nil
	}
	m.RemoteDigest = func(context.Context, string, string) (string, error) {
		return "", errors.New("registries are not asked offline")
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO image_update_status(environment_id,image,state,remote_digest,checked_at,outdated) VALUES($1,'nginx:latest','available','sha256:d2',now(),'{shop-web-1}')`, env); err != nil {
		t.Fatal(err)
	}
	state := func(image string) (string, []string) {
		var s string
		var outdated []string
		if err := m.DB.QueryRow(ctx, `SELECT state,outdated FROM image_update_status WHERE environment_id=$1 AND image=$2`, env, image).Scan(&s, &outdated); err != nil {
			return "", nil
		}
		return s, outdated
	}
	if err := m.Refresh(ctx, env, false); err != nil {
		t.Fatal(err)
	}
	if s, outdated := state("nginx:latest"); s != "available" || len(outdated) != 1 {
		t.Fatalf("still outdated: %s %v", s, outdated)
	}
	// redis was never checked: offline it stays unchecked.
	if s, _ := state("redis:7"); s != "" {
		t.Fatalf("redis written offline: %s", s)
	}
	running = "sha256:new" // Recreated on the pulled image.
	if err := m.Refresh(ctx, env, false); err != nil {
		t.Fatal(err)
	}
	if s, outdated := state("nginx:latest"); s != "current" || len(outdated) != 0 {
		t.Fatalf("after recreate: %s %v", s, outdated)
	}
	// Refresh asks the registries concurrently, so the fake records under a lock.
	var mu sync.Mutex
	asked := []string{}
	m.RemoteDigest = func(_ context.Context, _, ref string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, ref)
		return map[string]string{"nginx:latest": "sha256:d3", "redis:7": "sha256:r1"}[ref], nil
	}
	if err := m.Refresh(ctx, env, true); err != nil {
		t.Fatal(err)
	}
	if s, _ := state("nginx:latest"); s != "available" || len(asked) != 2 {
		t.Fatalf("online: %s %v", s, asked)
	}
	if s, _ := state("redis:7"); s != "current" {
		t.Fatalf("redis online: %s", s)
	}
	if err := m.Refresh(ctx, platform.ID(), false); err == nil {
		t.Fatal("unknown environment refreshed")
	}
}
