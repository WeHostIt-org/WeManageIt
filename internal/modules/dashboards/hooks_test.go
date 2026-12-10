package dashboards

import (
	"context"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

// Grafana migrations keep each dashboard's folder: found by title at the
// top, made when missing, and none for Grafana's General folder.
func TestFolderByTitle(t *testing.T) {
	m, _ := testModule(t)
	u := addUser(t, m.DB, "alice", "operator")
	ctx := context.Background()
	r := httptest.NewRequest("POST", "/api/observe/grafana-migration/apply", nil).WithContext(platform.WithUser(ctx, u))

	for _, general := range []string{"", "  ", "General", "general"} {
		if id, err := m.FolderByTitle(ctx, r, general); err != nil || id != "" {
			t.Fatalf("%q gave %q, %v", general, id, err)
		}
	}
	first, err := m.FolderByTitle(ctx, r, "Databases")
	if err != nil || first == "" {
		t.Fatalf("new folder: %q, %v", first, err)
	}
	again, err := m.FolderByTitle(ctx, r, "Databases")
	if err != nil || again != first {
		t.Fatalf("the second dashboard in the folder made another: %q, %q, %v", first, again, err)
	}
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM dashboard_folders WHERE title='Databases'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d folders named Databases", n)
	}
	if _, err := m.FolderByTitle(ctx, r, "bad\nname"); err == nil {
		t.Fatal("a folder name the folder checks refuse was made")
	}
}
