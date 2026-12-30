package flows

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestTenantTokenLimit: a tenant's limit of AI tokens a month refuses the
// next call once its own use this month reaches it, and nobody else's.
func TestTenantTokenLimit(t *testing.T) {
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
	schema := "flows_tokens_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `CREATE TABLE jobs(id uuid PRIMARY KEY);`+schemaAI+`ALTER TABLE ai_usage ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1`); err != nil {
		t.Fatal(err)
	}
	use := func(owner int64, at time.Time, tokens int) {
		if _, err := db.Exec(ctx, `INSERT INTO ai_usage(workspace_id,provider,model,flow_id,month,input_tokens,output_tokens,tenant_id) VALUES('00000000-0000-4000-8000-000000000001','openai','m',gen_random_uuid(),$1,$2,1,$3)`, month(at), tokens-1, owner); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	use(2, now, 60)
	use(2, now, 39)
	use(2, now.AddDate(0, 0, -now.Day()), 5000) // last month
	use(3, now, 5000)
	hundred := int64(100)
	m := &Module{DB: db, testSettings: &Settings{}, TenantTokens: func(_ context.Context, t tenant.ID) *int64 {
		if t == 2 {
			return &hundred
		}
		return nil
	}}
	check := func(owner tenant.ID) error {
		return m.checkAILimit(tenant.With(ctx, owner), "00000000-0000-4000-8000-000000000001", "openai")
	}
	if err := check(2); err != nil {
		t.Fatalf("99 of 100 tokens: %v", err)
	}
	use(2, now, 2)
	if err := check(2); !errors.Is(err, errAILimit) || !strings.Contains(err.Error(), "100 AI tokens") {
		t.Fatalf("101 of 100 tokens: %v", err)
	}
	if err := check(3); err != nil {
		t.Fatalf("a tenant without a limit: %v", err)
	}
	if err := check(tenant.Platform); err != nil {
		t.Fatalf("the platform: %v", err)
	}
}
