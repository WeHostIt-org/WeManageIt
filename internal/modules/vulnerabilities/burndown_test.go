package vulnerabilities

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestBurnDown: open findings at the end of each day, new and fixed in the
// period, only for the Servers the reader may see.
func TestBurnDown(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "vuln_burn_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err = db.Exec(ctx, `CREATE TABLE vuln_settings(governance jsonb NOT NULL,version int NOT NULL DEFAULT 1,ai_key text NOT NULL DEFAULT '');
CREATE TABLE vuln_findings(id uuid PRIMARY KEY,artifact_id text,first_seen timestamptz NOT NULL,resolved_at timestamptz,disputed boolean NOT NULL DEFAULT false,exception_id text);
CREATE TABLE vuln_links(artifact_id text,environment_id uuid)`); err != nil {
		t.Fatal(err)
	}
	a, b, reader := platform.ID(), platform.ID(), platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO vuln_settings(governance) VALUES(jsonb_build_object('access',jsonb_build_object($1::text,jsonb_build_array($2::text))))`, reader, a); err != nil {
		t.Fatal(err)
	}
	for _, l := range [][2]string{{"img1", a}, {"img1", a}, {"img2", b}} {
		if _, err = db.Exec(ctx, `INSERT INTO vuln_links VALUES($1,$2::uuid)`, l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}
	to := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	from := to.Add(-3 * 24 * time.Hour)
	day := func(d int) *time.Time { v := from.Add(time.Duration(d)*24*time.Hour + time.Hour); return &v }
	for _, f := range []struct {
		art      string
		first    *time.Time
		resolved *time.Time
		disputed bool
	}{
		{"img1", day(-5), nil, false},    // open all along
		{"img1", day(-5), day(1), false}, // fixed on day 1
		{"img1", day(2), nil, false},     // new on day 2
		{"img1", day(-5), nil, true},     // disputed: left out
		{"img2", day(0), nil, false},     // another Server
	} {
		if _, err = db.Exec(ctx, `INSERT INTO vuln_findings VALUES($1,$2,$3,$4,$5,NULL)`, platform.ID(), f.art, f.first, f.resolved, f.disputed); err != nil {
			t.Fatal(err)
		}
	}
	m := &Module{DB: db}
	got, ok, err := m.BurnDown(ctx, platform.User{ID: platform.ID(), Role: "admin"}, []string{a, b}, from, to)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got.OpenAtStart != 2 || got.Opened != 2 || got.Fixed != 1 || got.OpenNow != 3 || len(got.Days) != 4 {
		t.Fatalf("all servers %+v", got)
	}
	var opens []int
	for _, d := range got.Days {
		opens = append(opens, d.Open)
	}
	if got.Days[0].Day != "2026-12-07" || len(opens) != 4 || opens[0] != 3 || opens[1] != 2 || opens[2] != 3 || opens[3] != 3 {
		t.Fatalf("days %+v", got.Days)
	}
	got, ok, err = m.BurnDown(ctx, platform.User{ID: reader, Role: "viewer"}, []string{a, b}, from, to)
	if err != nil || !ok || got.OpenNow != 2 || got.Opened != 1 {
		t.Fatalf("limited reader %+v %v %v", got, ok, err)
	}
	if _, ok, err = m.BurnDown(ctx, platform.User{ID: reader, Role: "viewer"}, []string{b}, from, to); ok || err != nil {
		t.Fatalf("a Server the reader may not see %v %v", ok, err)
	}
}
