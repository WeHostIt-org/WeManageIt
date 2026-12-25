package server

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/edition"
	"wemanageit/internal/modules/health"
	"wemanageit/internal/platform"
)

// TestEditionDataModules: every module whose data is looked for is a real
// module that some standalone edition leaves out, never a platform module
// (which every edition serves).
func TestEditionDataModules(t *testing.T) {
	platformModule := map[string]bool{}
	for _, m := range edition.Platform {
		platformModule[m] = true
	}
	status := edition.MustGet(edition.Status)
	for m, probe := range editionData {
		if !edition.Known(m) || platformModule[m] || probe[0] == "" {
			t.Errorf("editionData %s: %v", m, probe)
		}
	}
	if len(editionData) == 0 || status.Has("stacks") {
		t.Fatal("WeMonitorIt should leave out stacks")
	}
}

// TestInactiveCondition words the health warning a move down raises.
func TestInactiveCondition(t *testing.T) {
	status := edition.MustGet(edition.Status)
	if c := inactiveCondition(status, editionRecord{}, nil); c != nil {
		t.Fatalf("no data: %+v", c)
	}
	c := inactiveCondition(status, editionRecord{Edition: "full", Product: "WeManageIt"}, []string{"flows", "stacks"})
	if c == nil || c.Key != editionHealthKey || c.Level != "warning" ||
		!strings.Contains(c.Detail, "which last ran WeManageIt") || !strings.Contains(c.Detail, "WeMonitorIt does not run: flows, stacks") ||
		!strings.Contains(c.Action, "Nothing is deleted") {
		t.Fatalf("condition %+v", c)
	}
	// Same edition as before: no "last ran".
	if c = inactiveCondition(status, editionRecord{Edition: "status", Product: "WeMonitorIt"}, []string{"stacks"}); strings.Contains(c.Detail, "last ran") {
		t.Fatalf("same edition %+v", c)
	}
}

// editionTestDatabase opens a pool on a new schema of the test database,
// which done drops.
func editionTestDatabase(t *testing.T, ctx context.Context, raw string) (*pgxpool.Pool, func()) {
	t.Helper()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "edition_switch_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		root.Close()
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		root.Close()
		t.Fatal(err)
	}
	return db, func() {
		db.Close()
		root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		root.Close()
	}
}

// TestEditionSwitchDowngrade runs the full WeManageIt and then WeMonitorIt
// on one database: the full edition records itself and warns about
// nothing; WeMonitorIt finds the Kubernetes cluster the full edition left,
// names it in its health warning, and leaves it in place; moving back up
// warns about nothing again.
func TestEditionSwitchDowngrade(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	defer edition.SetRunning(edition.Edition{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	db, done := editionTestDatabase(t, ctx, raw)
	defer done()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	newApp := func(id string) *App {
		app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{HighAvailability: true, Edition: edition.MustGet(id)})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return app
	}
	// Core always reports its health conditions (tenancy adds its own);
	// these are the edition's.
	editionWarnings := func(app *App) []health.Condition {
		if app.Health.Conditions == nil {
			return nil
		}
		var out []health.Condition
		for _, c := range app.Health.Conditions(ctx) {
			if c.Key == editionHealthKey {
				out = append(out, c)
			}
		}
		return out
	}
	full := newApp(edition.Full)
	if len(editionWarnings(full)) != 0 {
		t.Fatal("the full edition warns about inactive data")
	}
	full.Close()
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,kind) VALUES(gen_random_uuid(),'cluster-1','https://k8s.example.test','kubernetes')`); err != nil {
		t.Fatal(err)
	}
	status := newApp(edition.Status)
	c := editionWarnings(status)
	if len(c) == 0 {
		t.Fatal("WeMonitorIt does not warn about the cluster it does not run")
	}
	if len(c) != 1 || !strings.Contains(c[0].Detail, "kubernetes") || !strings.Contains(c[0].Detail, "which last ran WeManageIt") {
		t.Fatalf("conditions %+v", c)
	}
	if edition.Product() != "WeMonitorIt" {
		t.Fatalf("running product %q", edition.Product())
	}
	status.Close()
	var kept bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE name='cluster-1')`).Scan(&kept); err != nil || !kept {
		t.Fatalf("the cluster is gone: %v", err)
	}
	var recorded string
	if err := db.QueryRow(ctx, `SELECT value->>'edition' FROM settings WHERE key='edition'`).Scan(&recorded); err != nil || recorded != "status" {
		t.Fatalf("recorded edition %q %v", recorded, err)
	}
	up := newApp(edition.Full)
	defer up.Close()
	if len(editionWarnings(up)) != 0 {
		t.Fatal("moving up to the full edition warns")
	}
}
