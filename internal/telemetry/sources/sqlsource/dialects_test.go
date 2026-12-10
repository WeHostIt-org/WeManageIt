package sqlsource

import (
	"errors"
	"testing"
)

func TestMacrosMSSQL(t *testing.T) {
	cases := map[string]string{
		"WHERE $__timeFilter(ts)":             "WHERE ts BETWEEN '2026-10-01T11:00:00.000Z' AND '2026-10-01T12:00:00.000Z'",
		"$__timeGroupAlias(ts, '5m')":         "FLOOR(DATEDIFF_BIG(second, '1970-01-01', ts)/300)*300 AS time",
		"$__unixEpochGroup(t, 30)":            "FLOOR(t/30)*30",
		"$__unixEpochFrom() $__unixEpochTo()": "1790852400 1790856000",
	}
	for in, want := range cases {
		if got := expand(t, MSSQL, in).SQL; got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestMacrosClickHouse(t *testing.T) {
	cases := map[string]string{
		"WHERE $__timeFilter(ts)":         "WHERE ts >= toDateTime(1790852400) AND ts <= toDateTime(1790856000)",
		"$__timeFilter_ms(ts)":            "ts >= fromUnixTimestamp64Milli(1790852400000) AND ts <= fromUnixTimestamp64Milli(1790856000000)",
		"$__dateFilter(d)":                "d >= toDate('2026-10-01') AND d <= toDate('2026-10-01')",
		"$__fromTime $__toTime":           "toDateTime(1790852400) toDateTime(1790856000)",
		"$__timeInterval(ts)":             "toStartOfInterval(toDateTime(ts), INTERVAL 300 second)",
		"$__interval_s":                   "300",
		"$__timeGroupAlias(ts, 1m)":       "intDiv(toUInt32(ts), 60) * 60 AS time",
		"$__unixEpochGroupAlias(t, '1h')": "intDiv(t, 3600) * 3600 AS time",
	}
	for in, want := range cases {
		if got := expand(t, ClickHouse, in).SQL; got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	if _, err := Expand("$__timeInterval(ts)", MacroContext{Dialect: Postgres, From: tFrom, To: tTo}); err == nil {
		t.Fatal("a ClickHouse macro expanded for Postgres")
	}
}

func TestMacrosSQLite(t *testing.T) {
	cases := map[string]string{
		"WHERE $__timeFilter(ts)":          "WHERE datetime(ts) BETWEEN '2026-10-01 11:00:00' AND '2026-10-01 12:00:00'",
		"$__timeGroupAlias(ts, 5m)":        `(CAST(strftime('%s', ts) AS INTEGER) / 300) * 300 AS "time"`,
		"$__unixEpochGroupSeconds(t, 60)":  "(CAST(t AS INTEGER) / 60) * 60",
		"$__unixEpochFilter(t)":            "t >= 1790852400 AND t <= 1790856000",
		"$__timeFrom() AND $__timeTo()":    "'2026-10-01 11:00:00' AND '2026-10-01 12:00:00'",
		"$__unixEpochGroupAlias(t, '300')": `(CAST(t AS INTEGER) / 300) * 300 AS "time"`,
	}
	for in, want := range cases {
		if got := expand(t, SQLite, in).SQL; got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestSingleStatementNewDialects(t *testing.T) {
	refused := map[Dialect][]string{
		MSSQL:      {"SELECT 1; DROP TABLE t", "SELECT [a]]b]; DELETE FROM t", "SELECT 1 /* a /* b */ ; */ ; SELECT 2"},
		ClickHouse: {"SELECT 1; DROP TABLE t", "SELECT 'a\\'' ; INSERT INTO t VALUES (1)", "SELECT 1 # x\n; SELECT 2"},
		SQLite:     {"SELECT 1; ATTACH DATABASE 'x' AS y", "SELECT [a;b]; DELETE FROM t", "SELECT `x`; SELECT 2"},
	}
	for d, list := range refused {
		for _, sql := range list {
			if _, err := SingleStatement(sql, d); !errors.Is(err, ErrMultipleStatements) {
				t.Errorf("%s %q: want a refusal, got %v", d, sql, err)
			}
		}
	}
	accepted := map[Dialect][]string{
		MSSQL:      {"SELECT [a;]]b] FROM t;", "SELECT 'x;''y' -- ;\n", "SELECT 1 /* a /* ; */ b */"},
		ClickHouse: {"SELECT 'a\\';' FROM `t;x` # ;", "SELECT \"c;\" FROM t;"},
		SQLite:     {"SELECT [a;b], `c;d`, \"e;f\" FROM t;", "SELECT 1 -- ;"},
	}
	for d, list := range accepted {
		for _, sql := range list {
			if _, err := SingleStatement(sql, d); err != nil {
				t.Errorf("%s %q: %v", d, sql, err)
			}
		}
	}
	if _, err := SingleStatement("SELECT [x", MSSQL); err == nil || errors.Is(err, ErrMultipleStatements) {
		t.Fatalf("unterminated bracket: %v", err)
	}
}
