package monitoring

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// TestUsageSince: the autoscaler's read of host metrics is bounded per
// Server and keeps each Server's newest samples, so one Server flooding
// samples neither pushes another's out nor makes the read unbounded; only
// the Servers asked for are read; memory without a total is -1.
func TestUsageSince(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "usage_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	if _, err = agents.New(ctx, db, vault); err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, &environments.Module{DB: db, Vault: vault}); err != nil {
		t.Fatal(err)
	}
	quiet, flood, other := platform.ID(), platform.ID(), platform.ID()
	for _, id := range []string{quiet, flood, other} {
		if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, id, "s-"+id[:8], "agent://"+id); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	// The quiet Server: one sample a minute for 15 minutes, the newest
	// without a memory total.
	for i := 0; i < 15; i++ {
		total := int64(1000)
		if i == 0 {
			total = 0
		}
		if _, err = db.Exec(ctx, `INSERT INTO host_metrics VALUES($1,$2,$3,500,$4,1,1,'[]')`, quiet, now.Add(-time.Duration(i)*time.Minute), 40.0, total); err != nil {
			t.Fatal(err)
		}
	}
	// The flooding Server: far more samples than the bound.
	if _, err = db.Exec(ctx, `INSERT INTO host_metrics SELECT $1, $2::timestamptz - make_interval(secs => g), 99, 1, 1, 1, 1, '[]' FROM generate_series(0, 3000) g`, flood, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO host_metrics VALUES($1,$2,10,1,1,1,1,'[]')`, other, now); err != nil {
		t.Fatal(err)
	}
	got, err := UsageSince(ctx, db, []string{quiet, flood}, now.Add(-time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got[quiet]) != 15 || len(got[flood]) != UsagePerServer || len(got[other]) != 0 {
		t.Fatalf("samples: quiet %d flood %d other %d", len(got[quiet]), len(got[flood]), len(got[other]))
	}
	// Newest first: the flood's bound keeps its newest samples.
	if !got[flood][0].At.Equal(now) || !got[quiet][0].At.Equal(now) {
		t.Fatalf("not the newest: %v %v", got[flood][0].At, got[quiet][0].At)
	}
	if got[quiet][0].Memory != -1 || got[quiet][1].Memory != 50 || got[quiet][1].CPU != 40 {
		t.Fatalf("values: %+v %+v", got[quiet][0], got[quiet][1])
	}
	if got, err := UsageSince(ctx, db, nil, now, 10); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
