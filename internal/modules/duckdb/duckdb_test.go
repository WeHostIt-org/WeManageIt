package duckdb

import (
	"slices"
	"strings"
	"testing"
)

func TestMacros(t *testing.T) {
	names, err := Macros("-- Days\nCREATE MACRO bucket_day(at) AS date_trunc('day', at);\nCREATE OR REPLACE MACRO \"split;it\"(a) AS TABLE SELECT ';' AS x, a;\nCREATE FUNCTION two() AS 2 /* ; */")
	if err != nil || !slices.Equal(names, []string{"bucket_day", "split;it", "two"}) {
		t.Fatal(names, err)
	}
	for _, bad := range []string{"", "-- nothing", "SELECT 1", "CREATE MACRO a() AS 1; DROP TABLE x", "CREATE MACRO a() AS 1;\n.shell ls", "ATTACH 'x'", "COPY (SELECT 1) TO 'x'"} {
		if _, err := Macros(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestScriptParts(t *testing.T) {
	macros, attach := Uses("-- @use a, b c\n--@attach data\n  -- @attach lake\nSELECT '-- @use d'")
	if !slices.Equal(macros, []string{"a", "b", "c"}) || !slices.Equal(attach, []string{"data", "lake"}) {
		t.Fatal(macros, attach)
	}
	if got, ok := StoragePath("SELECT * FROM 'storage://a/*.csv' JOIN 's3:///b.csv' JOIN 's3://public/c.csv'", "w"); !ok || got != "SELECT * FROM 's3://wmi-storage/w/a/*.csv' JOIN 's3://wmi-storage/w/b.csv' JOIN 's3://public/c.csv'" {
		t.Fatal(got)
	}
	vars, files := variables(map[string]any{"day": "it's", "n": 2.0, "orders": map[string]any{"s3": "in/a.csv"}, "bad name": 1.0, "tags": []any{"a"}, "none": nil}, "w")
	want := "SET VARIABLE \"day\" = 'it''s';\nSET VARIABLE \"n\" = 2;\nSET VARIABLE \"none\" = NULL;\nSET VARIABLE \"orders\" = 's3://wmi-storage/w/in/a.csv';\nSET VARIABLE \"tags\" = '[\"a\"]'::JSON;\n"
	if vars != want || !files {
		t.Fatalf("%s %v", vars, files)
	}
	var b strings.Builder
	at, err := postgres(&b, "postgres://app:p%27w@db.shop:6432/orders?sslmode=require")
	if err != nil || at != "sslmode=require" || !strings.Contains(b.String(), "HOST 'db.shop', PORT 6432, DATABASE 'orders', USER 'app', PASSWORD 'p''w'") {
		t.Fatal(at, err, b.String())
	}
}
