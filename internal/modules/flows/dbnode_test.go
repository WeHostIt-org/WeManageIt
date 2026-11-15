package flows

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/credentials"
)

func TestDatabaseSQL(t *testing.T) {
	row := dbRow{cols: []string{"id", "name"}, vals: []any{1.0, "a"}}
	where := []map[string]any{{"column": "id", "operator": "gte", "value": 2.0}, {"column": "name", "operator": "isNotNull"}}
	sorts := []map[string]any{{"field": "name", "order": "descending"}}
	cases := []struct {
		d                                   sqlDialect
		table, sel, ins, upd, ups, del, tbl string
	}{
		{"postgresql", `"s"."t"`,
			`SELECT "id", "name" FROM "s"."t" WHERE "id" >= $1 AND "name" IS NOT NULL ORDER BY "name" DESC LIMIT 5`,
			`INSERT INTO "s"."t" ("id", "name") VALUES ($1, $2)`,
			`UPDATE "s"."t" SET "name" = $1 WHERE "id" = $2`,
			`INSERT INTO "s"."t" ("id", "name") VALUES ($1, $2) ON CONFLICT ("id") DO UPDATE SET "name" = EXCLUDED."name"`,
			`DELETE FROM "s"."t" WHERE "id" >= $1 AND "name" IS NOT NULL`, ""},
		{"mysql", "`s`.`t`",
			"SELECT `id`, `name` FROM `s`.`t` WHERE `id` >= ? AND `name` IS NOT NULL ORDER BY `name` DESC LIMIT 5",
			"INSERT INTO `s`.`t` (`id`, `name`) VALUES (?, ?)",
			"UPDATE `s`.`t` SET `name` = ? WHERE `id` = ?",
			"INSERT INTO `s`.`t` (`id`, `name`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `name` = VALUES(`name`)",
			"DELETE FROM `s`.`t` WHERE `id` >= ? AND `name` IS NOT NULL", ""},
		{"mssql", "[s].[t]",
			"SELECT TOP (5) [id], [name] FROM [s].[t] WHERE [id] >= @p1 AND [name] IS NOT NULL ORDER BY [name] DESC",
			"INSERT INTO [s].[t] ([id], [name]) VALUES (@p1, @p2)",
			"UPDATE [s].[t] SET [name] = @p1 WHERE [id] = @p2",
			"MERGE INTO [s].[t] WITH (HOLDLOCK) AS target USING (SELECT @p1 AS [id], @p2 AS [name]) AS source ON target.[id] = source.[id] WHEN MATCHED THEN UPDATE SET target.[name] = source.[name] WHEN NOT MATCHED THEN INSERT ([id], [name]) VALUES (source.[id], source.[name]);",
			"DELETE FROM [s].[t] WHERE [id] >= @p1 AND [name] IS NOT NULL", ""},
	}
	for _, c := range cases {
		table, err := c.d.table("", "s.t")
		if err != nil || table != c.table {
			t.Fatalf("%s table: %q %v", c.d, table, err)
		}
		check := func(what, want string, s statement, err error) {
			t.Helper()
			if err != nil || s.sql != want {
				t.Fatalf("%s %s:\n got %q %v\nwant %q", c.d, what, s.sql, err, want)
			}
		}
		s, err := c.d.selectSQL(table, []string{"id", "name"}, where, sorts, 5)
		check("select", c.sel, s, err)
		if len(s.args) != 1 || s.args[0] != int64(2) {
			t.Fatalf("%s select args: %#v", c.d, s.args)
		}
		s, err = c.d.insertSQL(table, []dbRow{row})
		check("insert", c.ins, s, err)
		s, err = c.d.updateSQL(table, row, []string{"id"})
		check("update", c.upd, s, err)
		s, err = c.d.upsertSQL(table, row, []string{"id"})
		check("upsert", c.ups, s, err)
		s, err = c.d.deleteSQL(table, where)
		check("delete", c.del, s, err)
		// Names are checked, never quoted around what they hold.
		for _, bad := range []string{`t"; DROP TABLE x; --`, "t`x", "t]x", "1t", "a.b.c", ""} {
			if _, err := c.d.table("", bad); err == nil {
				t.Fatalf("%s accepted table %q", c.d, bad)
			}
		}
		if _, err := c.d.selectSQL(table, []string{"id) FROM x; --"}, nil, nil, 5); err == nil {
			t.Fatalf("%s accepted a column name with SQL in it", c.d)
		}
		if _, err := c.d.deleteSQL(table, nil); err == nil {
			t.Fatalf("%s deleted without a condition", c.d)
		}
	}
	for q, read := range map[string]bool{"SELECT 1": true, " -- note\n select * from t;": true, "WITH x AS (DELETE FROM t RETURNING *) SELECT * FROM x": false,
		"SELECT 1; DROP TABLE t": false, "insert into t values (1)": false, "/* c */ SHOW TABLES": true, "": true} {
		if readStatement(q) != read {
			t.Fatalf("readStatement(%q) != %v", q, read)
		}
	}
	if p := checkProblems("core.database", map[string]any{"query": "SELECT {{ $json.id }}"}); !strings.Contains(p, "not an expression") {
		t.Fatalf("an expression in the query: %q", p)
	}
	if p := checkProblems("core.database", map[string]any{"operation": "delete", "table": "t"}); !strings.Contains(p, "at least one condition") {
		t.Fatalf("Delete without conditions: %q", p)
	}
}

// dbTarget is a live database for TestDatabaseNode: PostgreSQL from
// DATABASE_URL, MySQL or MariaDB from WMI_TEST_MYSQL_DSN, SQL Server from
// WMI_TEST_MSSQL_DSN.
type dbTarget struct {
	kind, env, ddl string
}

var dbTargets = []dbTarget{
	{"postgresql", "DATABASE_URL", `CREATE TABLE %s (id integer PRIMARY KEY, name text, data jsonb, created timestamptz DEFAULT now())`},
	{"mysql", "WMI_TEST_MYSQL_DSN", `CREATE TABLE %s (id integer PRIMARY KEY, name varchar(200), data json, created datetime DEFAULT CURRENT_TIMESTAMP)`},
	{"mssql", "WMI_TEST_MSSQL_DSN", `CREATE TABLE %s (id integer PRIMARY KEY, name nvarchar(200), data nvarchar(max), created datetime2 DEFAULT SYSUTCDATETIME())`},
}

func TestDatabaseNode(t *testing.T) {
	for _, target := range dbTargets {
		t.Run(target.kind, func(t *testing.T) {
			dsn := os.Getenv(target.env)
			if dsn == "" {
				t.Skipf("no %s server: set %s", target.kind, target.env)
			}
			testDatabase(t, target, dsn)
		})
	}
}

func testDatabase(t *testing.T, target dbTarget, dsn string) {
	d := sqlDialect(target.kind)
	name := fmt.Sprintf("dbnode_%d", time.Now().UnixNano()%1e9)
	db, err := openSQL(target.kind, dsn, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(fmt.Sprintf(target.ddl, d.quote(name))); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP TABLE " + d.quote(name))
	f := &fakeResources{dsn: dsn, res: map[string]credentials.Resource{"res": {ID: "res", Name: "db", Type: target.kind, Values: map[string]any{"password": "pw-secret"}}}}
	run := func(params map[string]any, in ...Item) []Item {
		t.Helper()
		params["table"] = name
		out, _, err := runIntegration(t, f, "core.database", params, "", in...)
		if err != nil {
			t.Fatalf("%v: %v", params["operation"], err)
		}
		return out[0]
	}
	count := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + d.quote(name)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	ph := func(n int) string { return d.placeholder(n) }

	// Insert, one statement per item and in batches.
	out := run(map[string]any{"operation": "insert"}, items(map[string]any{"id": 1.0, "name": "a"}, map[string]any{"id": 2.0, "name": "b"})...)
	if len(out) != 2 || jsonString(out[0].JSON) != `{"affectedRows":1,"row":{"id":1,"name":"a"}}` {
		t.Fatalf("insert: %s", jsonString(jsonOf(out)))
	}
	out = run(map[string]any{"operation": "insert", "insertMode": "batch", "dataMode": "columns", "dataColumns": []any{"id", "name", "data"}},
		items(map[string]any{"id": 3.0, "name": "c", "data": map[string]any{"k": 1.0}, "ignored": true}, map[string]any{"id": 4.0, "name": "d"})...)
	if len(out) != 1 || out[0].JSON["affectedRows"] != int64(2) || count() != 4 {
		t.Fatalf("batch insert: %s, %d rows", jsonString(jsonOf(out)), count())
	}
	if len(f.done) != 2 || f.done[1] != nil {
		t.Fatalf("one audit entry per node run: %v", f.done)
	}

	// A failing item rolls back the node run's transaction.
	if _, _, err := runIntegration(t, f, "core.database", map[string]any{"operation": "insert", "table": name}, "",
		items(map[string]any{"id": 5.0, "name": "e"}, map[string]any{"id": 1.0, "name": "dup"})...); err == nil || !strings.Contains(err.Error(), "item 1") {
		t.Fatalf("duplicate key: %v", err)
	}
	if count() != 4 {
		t.Fatalf("the transaction was not rolled back: %d rows", count())
	}

	// Values are bound, never written into the SQL.
	evil := "x'; DROP TABLE " + name + "; --"
	run(map[string]any{"operation": "executeQuery", "query": "UPDATE " + d.quote(name) + " SET name = " + ph(1) + " WHERE id = " + ph(2),
		"queryParameters": []any{map[string]any{"value": "{{ $json.name }}"}, map[string]any{"value": 4.0}}}, items(map[string]any{"name": evil})...)
	out = run(map[string]any{"operation": "executeQuery", "queryMode": "perItem", "query": "SELECT id, name, data, created FROM " + d.quote(name) + " WHERE id = " + ph(1),
		"queryParameters": []any{map[string]any{"value": "{{ $json.id }}"}}}, items(map[string]any{"id": 3.0}, map[string]any{"id": 4.0})...)
	if len(out) != 2 || out[1].JSON["name"] != evil || out[1].PairedItem[0].Item != 1 {
		t.Fatalf("bound query: %s", jsonString(jsonOf(out)))
	}
	if target.kind != "mssql" {
		if data, ok := out[0].JSON["data"].(map[string]any); !ok || data["k"] != 1.0 {
			t.Fatalf("JSON column: %#v", out[0].JSON["data"])
		}
	}
	if created, _ := out[0].JSON["created"].(string); created == "" {
		t.Fatalf("date column: %#v", out[0].JSON["created"])
	}

	// Select, Update, Upsert, Delete.
	out = run(map[string]any{"operation": "select", "columns": []any{"id", "name"}, "where": []any{map[string]any{"column": "id", "operator": "lte", "value": 3.0}},
		"sort": []any{map[string]any{"field": "id", "order": "descending"}}, "limit": 2.0})
	if jsonString(jsonOf(out)) != `[{"id":3,"name":"c"},{"id":2,"name":"b"}]` {
		t.Fatalf("select: %s", jsonString(jsonOf(out)))
	}
	out = run(map[string]any{"operation": "update", "matchColumns": []any{"id"}, "dataMode": "columns", "dataColumns": []any{"id", "name"}}, items(map[string]any{"id": 2.0, "name": "B"})...)
	if out[0].JSON["affectedRows"] != int64(1) {
		t.Fatalf("update: %s", jsonString(jsonOf(out)))
	}
	run(map[string]any{"operation": "upsert", "matchColumns": []any{"id"}, "dataMode": "mapping",
		"mapping": []any{map[string]any{"name": "id", "value": "{{ $json.n }}"}, map[string]any{"name": "name", "value": "u{{ $json.n }}"}}},
		items(map[string]any{"n": 1.0}, map[string]any{"n": 9.0})...)
	out = run(map[string]any{"operation": "select", "columns": []any{"id", "name"}, "where": []any{map[string]any{"column": "name", "operator": "like", "value": "u%"}},
		"sort": []any{map[string]any{"field": "id"}}})
	if jsonString(jsonOf(out)) != `[{"id":1,"name":"u1"},{"id":9,"name":"u9"}]` {
		t.Fatalf("upsert: %s", jsonString(jsonOf(out)))
	}
	out = run(map[string]any{"operation": "delete", "where": []any{map[string]any{"column": "id", "value": "{{ $json.id }}"}}}, items(map[string]any{"id": 9.0})...)
	if out[0].JSON["affectedRows"] != int64(1) || count() != 4 {
		t.Fatalf("delete: %s, %d rows", jsonString(jsonOf(out)), count())
	}
	// A table name an expression gives is checked when the node runs.
	if _, _, err := runIntegration(t, f, "core.database", map[string]any{"operation": "select", "table": "{{ $json.t }}"}, "",
		items(map[string]any{"t": name + "; DROP TABLE x"})...); err == nil || !strings.Contains(err.Error(), "not a table name") {
		t.Fatalf("a table name with SQL in it: %v", err)
	}

	// Rows are capped.
	many := map[string]string{
		"postgresql": "SELECT generate_series(1, 10001) AS n",
		"mysql":      "WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM s WHERE n < 10001) SELECT n FROM s",
		"mssql":      "WITH s(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM s WHERE n < 10001) SELECT n FROM s OPTION (MAXRECURSION 0)",
	}[target.kind]
	if _, _, err := runIntegration(t, f, "core.database", map[string]any{"query": many}, ""); err == nil || !strings.Contains(err.Error(), "10000 rows") {
		t.Fatalf("row cap: %v", err)
	}
	if target.kind == "postgresql" {
		// The statement timeout stops a long query.
		if _, _, err := runIntegration(t, f, "core.database", map[string]any{"query": "SELECT pg_sleep(5)", "timeout": 1.0}, ""); err == nil {
			t.Fatal("pg_sleep(5) finished within a 1-second timeout")
		}
	}
}
