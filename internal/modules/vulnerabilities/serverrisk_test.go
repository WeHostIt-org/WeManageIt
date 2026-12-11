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

// TestServerCounts: open findings per Server, as the dashboard counts them
// (not resolved, disputed or excepted), only for the Servers the reader may
// see in vulnerability data, with the last scan.
func TestServerCounts(t *testing.T) {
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
	schema := "vuln_counts_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	// Only the columns ServerCounts and the access policy read.
	if _, err = db.Exec(ctx, `CREATE TABLE vuln_settings(governance jsonb NOT NULL,version int NOT NULL DEFAULT 1,ai_key text NOT NULL DEFAULT '');
CREATE TABLE vuln_findings(artifact_id text,bucket text,kev boolean NOT NULL DEFAULT false,due_at timestamptz,workflow text NOT NULL DEFAULT 'new',
 fix_state text NOT NULL DEFAULT '',resolved_at timestamptz,disputed boolean NOT NULL DEFAULT false,exception_id text);
CREATE TABLE vuln_links(artifact_id text,environment_id uuid);
CREATE TABLE vuln_coverage(environment_id uuid PRIMARY KEY,scanned_at timestamptz NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	a, b, c := platform.ID(), platform.ID(), platform.ID()
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	reader := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO vuln_settings(governance) VALUES(jsonb_build_object('access',jsonb_build_object($1::text,jsonb_build_array($2::text))))`, reader, a); err != nil {
		t.Fatal(err)
	}
	// Server a: two artifacts (one linked twice, counted once), a mix of
	// findings; b: one open P1; c: scanned and clean.
	for _, l := range [][2]string{{"img1", a}, {"img1", a}, {"img2", a}, {"img3", b}} {
		if _, err = db.Exec(ctx, `INSERT INTO vuln_links VALUES($1,$2::uuid)`, l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []struct {
		art, bucket   string
		kev           bool
		due           *time.Time
		workflow, fix string
		resolved      *time.Time
		disputed      bool
		exception     *string
	}{
		{art: "img1", bucket: "P1", kev: true, due: &past, workflow: "new", fix: "available"},
		{art: "img1", bucket: "P2", due: &past, workflow: "mitigated"},
		{art: "img2", bucket: "P2", due: &future, workflow: "new", fix: "available"},
		{art: "img2", bucket: "P1", resolved: &past},
		{art: "img2", bucket: "P1", disputed: true},
		{art: "img2", bucket: "P1", exception: new("x1")},
		{art: "img3", bucket: "P1", workflow: "new"},
	} {
		if f.workflow == "" {
			f.workflow = "new"
		}
		if _, err = db.Exec(ctx, `INSERT INTO vuln_findings VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, f.art, f.bucket, f.kev, f.due, f.workflow, f.fix, f.resolved, f.disputed, f.exception); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(ctx, `INSERT INTO vuln_coverage VALUES($1,$3),($2,$3)`, a, c, past); err != nil {
		t.Fatal(err)
	}
	m := &Module{DB: db}
	got, err := m.ServerCounts(ctx, platform.User{ID: platform.ID(), Role: "operator"}, []string{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	wantA := ServerCounts{Open: 3, P1: 1, P2: 2, KEV: 1, Overdue: 1, FixAvailable: 2}
	ga := got[a]
	if ga.ScannedAt == nil {
		t.Fatalf("a: no scan time %+v", ga)
	}
	ga.ScannedAt = nil
	if ga != wantA {
		t.Fatalf("a: %+v, want %+v", ga, wantA)
	}
	if gb := got[b]; gb.Open != 1 || gb.P1 != 1 || gb.ScannedAt != nil {
		t.Fatalf("b: %+v", gb)
	}
	if gc, ok := got[c]; !ok || gc.Open != 0 || gc.ScannedAt == nil {
		t.Fatalf("c: %+v %v", gc, ok)
	}
	// A reader limited to Server a by the access policy sees a only.
	got, err = m.ServerCounts(ctx, platform.User{ID: reader, Role: "viewer"}, []string{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[b]; ok || len(got) != 1 || got[a].Open != 3 {
		t.Fatalf("limited reader %+v", got)
	}
	// No Servers asked, none answered.
	if got, err = m.ServerCounts(ctx, platform.User{ID: reader, Role: "admin"}, nil); err != nil || len(got) != 0 {
		t.Fatalf("no servers %+v %v", got, err)
	}
}
