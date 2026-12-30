package pipelines

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDuckDBModels(t *testing.T) {
	md, err := Parse("-- @engine duckdb\n-- @model lake.daily\n-- @materialize merge key=day\n-- @use time_helpers, text_helpers\nSELECT bucket_day(at) AS day, count(*) AS n FROM 'storage://events/*.parquet' e JOIN orders o ON o.id = e.id GROUP BY 1", "duckdb", "shop")
	if err != nil || !md.Lake || md.Name != "lake.daily" || !slices.Equal(md.Uses, []string{"time_helpers", "text_helpers"}) || !slices.Equal(md.Reads, []string{"storage://events/*.parquet", "shop.orders"}) {
		t.Fatalf("%+v %v", md, err)
	}
	for script, want := range map[string]string{
		"-- @model lake.x\n-- @materialize view\nSELECT 1":        "DuckDB models are tables",
		"-- @model lake.x\n-- @materialize scd2 key=a\nSELECT 1":  "DuckDB models are tables",
		"-- @engine postgresql\n-- @model shop.x\nSELECT 1 AS id": "this script runs on duckdb",
	} {
		if _, err := Parse(script, "duckdb", "shop"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", script, err)
		}
	}
	if _, err := Parse("-- @model shop.x\n-- @use a\nSELECT 1", "postgresql", "shop"); err == nil {
		t.Error("a PostgreSQL model used macros")
	}
	reader, _ := Parse("-- @model shop.report\nSELECT * FROM lake.daily", "postgresql", "shop")
	if _, err := Graph([]Model{md, reader}); err == nil || !strings.Contains(err.Error(), "only DuckDB models") {
		t.Errorf("a PostgreSQL model read a DuckLake table: %v", err)
	}
	if got := bound("a >= {{partition_start}} AND a < {{partition_end}}", []any{"2026-01-01", "2026-01-02"}); got != "a >= '2026-01-01' AND a < '2026-01-02'" {
		t.Error(got)
	}
}

// The scripts of DuckLake models, in a real DuckDB. A database in memory
// stands in for the lake, which needs no extension.
func TestLakeScripts(t *testing.T) {
	image := "duckdb/duckdb:1.5.6"
	if exec.Command("docker", "image", "inspect", image).Run() != nil {
		t.Skip("needs Docker and " + image)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	const head = `ATTACH IF NOT EXISTS '/work/data.db' AS data; ATTACH IF NOT EXISTS '/work/lake.db' AS lake;
CREATE SCHEMA IF NOT EXISTS data.shop; CREATE OR REPLACE TABLE data.shop.orders AS SELECT * FROM (VALUES (1, 'eu', DATE '2026-01-01', 10.5), (2, 'us', DATE '2026-01-02', 4)) t(id, region, day, total);
SET search_path='data."shop",memory.main';
`
	type result struct {
		Columns   []Column
		Failing   []int64
		Rows      int64
		Published bool
	}
	run := func(script string, params []any) (result, string) {
		t.Helper()
		md, err := Parse(script, "duckdb", "shop")
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(dir, "result.json"))
		if err := os.WriteFile(filepath.Join(dir, "main.sql"), []byte(".bail on\n"+lakeScript(head, md, params)), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		out, _ := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", "none", "-v", dir+":/work", image, "/duckdb", "-box", "-f", "/work/main.sql").CombinedOutput()
		raw, _ := os.ReadFile(filepath.Join(dir, "result.json"))
		var rows []result
		_ = json.Unmarshal(raw, &rows)
		if len(rows) != 1 {
			return result{}, string(out)
		}
		return rows[0], string(out)
	}
	merge := "-- @model lake.regions\n-- @materialize merge key=region\n-- @contract region text, total numeric\n-- @test unique region\n-- @test not_null total\n-- @test accepted_values region: eu, us\nSELECT region, sum(total) AS total FROM orders GROUP BY 1"
	r, out := run(merge, nil)
	if !r.Published || r.Rows != 2 || !slices.Equal(r.Failing, []int64{0, 0, 0}) || len(r.Columns) != 2 || r.Columns[0] != (Column{Name: "region", Type: "varchar"}) {
		t.Fatalf("merge: %+v\n%s", r, out)
	}
	if r, out = run(merge, nil); !r.Published || r.Rows != 2 {
		t.Fatalf("merging again: %+v\n%s", r, out)
	}
	if r, out = run("-- @model lake.regions\n-- @test accepted_values region: eu\n-- @test relationship id -> shop.orders.id\nSELECT id, region FROM orders", nil); r.Published || !slices.Equal(r.Failing, []int64{1, 0}) || !strings.Contains(out, "data tests failed") {
		t.Fatalf("a failing test: %+v\n%s", r, out)
	}
	if r, out = run("-- @model lake.regions\n-- @contract total text\nSELECT * FROM orders", nil); r.Published || !strings.Contains(out, "the contract says total is text") {
		t.Fatalf("a broken contract: %+v\n%s", r, out)
	}
	if r, out = run("-- @model lake.regions\n-- @materialize merge key=region\nSELECT 'eu' AS region, i AS total FROM range(2) t(i)", nil); r.Published || !strings.Contains(out, "more than one row for a key") {
		t.Fatalf("a repeated key: %+v\n%s", r, out)
	}
	if r, out = run("-- @model lake.copy\n-- @requires lake.regions(region, total)\nSELECT * FROM lake.regions", nil); !r.Published || r.Rows != 2 {
		t.Fatalf("a table: %+v\n%s", r, out)
	}
	day := "-- @model lake.days\n-- @partition day day\nSELECT * FROM orders WHERE day >= {{partition_start}} AND day < {{partition_end}}"
	for range 2 {
		if r, out = run(day, []any{"2026-01-01", "2026-01-02"}); !r.Published || r.Rows != 1 {
			t.Fatalf("a day: %+v\n%s", r, out)
		}
	}
	if r, out = run("-- @model lake.days\n-- @materialize append\nSELECT * FROM orders", nil); !r.Published || r.Rows != 3 {
		t.Fatalf("appending: %+v\n%s", r, out)
	}
}
