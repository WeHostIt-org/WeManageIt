package changes

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/platform"
)

// TestTimelineReadsInventory: what the inventory itself records reaches the
// timeline: an asset that appeared, went and came back. One that a single
// collection missed never went, so it did not come back either.
func TestTimelineReadsInventory(t *testing.T) {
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
	schema := "changes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err = db.Exec(ctx, `CREATE TABLE module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// Tenancy adds this to every module's tables.
	if _, err = db.Exec(ctx, `ALTER TABLE inventory_changes ADD COLUMN tenant_id bigint NOT NULL DEFAULT 1`); err != nil {
		t.Fatal(err)
	}

	there := false
	source := inventory.Source{Name: "test", Collect: func(context.Context) (inventory.Batch, error) {
		b := inventory.Batch{Complete: true}
		if there {
			b.Assets = []inventory.Asset{{Key: "website:shop", Kind: "website", Name: "shop", PermKind: "manual"}}
		}
		return b, nil
	}}
	// Seen, missed once, seen, missed twice (so removed), and seen again.
	for _, there = range []bool{true, false, true, false, false, true} {
		if err := inv.Collect(ctx, source); err != nil {
			t.Fatal(err)
		}
	}
	m := &Module{DB: db}
	got, err := m.fromInventory(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	said := []string{}
	for _, c := range got.list {
		said = append(said, c.Summary)
	}
	if s := strings.Join(said, "|"); s != "Website shop is back|Website shop removed|Website shop added" {
		t.Fatalf("the timeline says %q", s)
	}
}
