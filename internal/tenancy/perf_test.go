package tenancy

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform/tenant"
)

// TestPerformance measures the hot queries before and after adoption and
// the cost of the pool's tenant hook. It only runs with WMI_TENANCY_PERF=1;
// docs/TENANCY.md records its numbers.
func TestPerformance(t *testing.T) {
	if os.Getenv("WMI_TENANCY_PERF") != "1" {
		t.Skip("set WMI_TENANCY_PERF=1 to measure")
	}
	db := testDB(t)
	ctx := context.Background()
	populate(t, db)
	if _, err := db.Exec(ctx, `ANALYZE`); err != nil {
		t.Fatal(err)
	}
	var env string
	db.QueryRow(ctx, `SELECT id::text FROM environments LIMIT 1`).Scan(&env)
	queries := map[string]string{
		"point lookup":       `SELECT name FROM environments WHERE id::text='` + env + `'`,
		"stacks with server": `SELECT s.name,e.name FROM stacks s JOIN environments e ON e.id=s.environment_id ORDER BY s.name`,
		"audit page":         `SELECT id,actor,action,resource FROM audit ORDER BY id DESC LIMIT 100`,
		"audit filter":       `SELECT count(*) FROM audit WHERE action='stack.deploy'`,
	}
	run := func(label string, exec func(sql string) error) map[string]time.Duration {
		out := map[string]time.Duration{}
		for name, sql := range queries {
			out[name] = mean(t, 50, 500, func(int) error { return exec(sql) })
			t.Logf("%-8s %-20s mean %v", label, name, out[name])
		}
		return out
	}
	pooled := func(sql string) error {
		rows, err := db.Query(ctx, sql)
		if err != nil {
			return err
		}
		rows.Close()
		return rows.Err()
	}
	run("before", pooled)
	start := time.Now()
	r, err := Adopt(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first adoption: %d tables changed in %v", len(r.Changed), time.Since(start))
	start = time.Now()
	if _, err := Adopt(ctx, db); err != nil {
		t.Fatal(err)
	}
	t.Logf("adoption with nothing to change: %v", time.Since(start))
	run("after", pooled)
	// As the application role with the right tenant set: what enforcing
	// will cost once Core runs as it.
	conn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SET ROLE `+pgx.Identifier{AppRoleName()}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	run("app role", func(sql string) error {
		rows, err := conn.Query(ctx, sql)
		if err != nil {
			return err
		}
		rows.Close()
		return rows.Err()
	})
	conn.Exec(ctx, `RESET ROLE`)
	// The pool hook: a query on the same tenant costs no extra round trip;
	// a change of tenant on a connection costs one set_config.
	cfg := db.Config().Copy()
	cfg.PrepareConn = nil
	plain, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	one := func(p *pgxpool.Pool, c func(i int) context.Context) time.Duration {
		return mean(t, 200, 5000, func(i int) error {
			var n int
			return p.QueryRow(c(i), `SELECT 1`).Scan(&n)
		})
	}
	t.Logf("SELECT 1 without the hook: mean %v", one(plain, func(int) context.Context { return ctx }))
	t.Logf("SELECT 1 with the hook, same tenant: mean %v", one(db, func(int) context.Context { return ctx }))
	t.Logf("SELECT 1 with the hook, tenant changing every query: mean %v", one(db, func(i int) context.Context { return tenant.With(ctx, tenant.ID(1+i%2)) }))
}

// mean runs fn warm times, then n times, and returns the mean of the n.
func mean(t *testing.T, warm, n int, fn func(i int) error) time.Duration {
	t.Helper()
	for i := range warm {
		if err := fn(i); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	for i := range n {
		if err := fn(warm + i); err != nil {
			t.Fatal(err)
		}
	}
	return time.Since(start) / time.Duration(n)
}
