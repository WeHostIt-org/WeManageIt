package server

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestRecoveryNeverRestoresASafetyBackup checks the restore step's choice
// of snapshot: the policy's newest one that no recovery safety backup made.
func TestRecoveryNeverRestoresASafetyBackup(t *testing.T) {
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
	schema := "ro3_snap_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	policy, repo, safetyRun, safetyJob, nightlyRun := platform.ID(), platform.ID(), platform.ID(), platform.ID(), platform.ID()
	if _, err := db.Exec(ctx, `CREATE TABLE backup_runs(id uuid PRIMARY KEY,job_id uuid,trigger text NOT NULL);
CREATE TABLE backup_snapshots(id uuid PRIMARY KEY,snapshot text NOT NULL,time timestamptz NOT NULL,policy_id uuid,repository_id uuid,run_id uuid,job_id uuid)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := db.Exec(ctx, `INSERT INTO backup_runs VALUES($1,$2,'recovery'),($3,NULL,'schedule')`, safetyRun, safetyJob, nightlyRun); err != nil {
		t.Fatal(err)
	}
	nightly := platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO backup_snapshots VALUES
 ($1,'aaaaaaaa11',$2,$3,$4,$5,NULL),
 ($6,'bbbbbbbb22',$7,$3,$4,$8,NULL),
 ($9,'cccccccc33',$10,$3,$4,NULL,$11)`,
		nightly, now.Add(-time.Hour), policy, repo, nightlyRun,
		platform.ID(), now.Add(-time.Minute), safetyRun,
		platform.ID(), now, safetyJob); err != nil {
		t.Fatal(err)
	}
	id, label, err := recoveryRunSources{db: db}.recoverySnapshot(ctx, platform.User{}, policy)
	if err != nil || id != nightly || !strings.HasPrefix(label, "aaaaaaaa ") {
		t.Fatalf("chose %s %q %v", id, label, err)
	}
}
