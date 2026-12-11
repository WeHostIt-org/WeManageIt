import { assert, test } from "../lib/testing";
import {
  buildLogPipeline,
  buildSQL,
  buildTraceQL,
  dialectOf,
  emptyLog,
  emptySQL,
  quoteIdent,
  sqlLiteral,
} from "./querybuild";

test("SQL names are quoted for each dialect", () => {
  assert.equal(quoteIdent("public.orders", "postgres"), '"public"."orders"');
  assert.equal(quoteIdent("orders", "mysql"), "`orders`");
  assert.equal(quoteIdent("dbo.orders", "mssql"), "[dbo].[orders]");
  assert.equal(quoteIdent('a"b', "sqlite"), '"a""b"');
  assert.equal(quoteIdent("a]b", "mssql"), "[a]]b]");
  assert.equal(quoteIdent("*", "mysql"), "*");
  assert.equal(dialectOf("clickhouse"), "clickhouse");
  assert.equal(dialectOf("something-else"), "postgres");
});

test("SQL values are quoted unless they are numbers", () => {
  assert.equal(sqlLiteral("42"), "42");
  assert.equal(sqlLiteral("-1.5"), "-1.5");
  assert.equal(sqlLiteral("O'Brien"), "'O''Brien'");
  assert.equal(sqlLiteral("$host"), "'$host'");
});

test("a time series query buckets time and groups", () => {
  const sql = buildSQL(
    {
      ...emptySQL(),
      table: "metrics",
      columns: [{ column: "value", aggregation: "avg", alias: "value" }],
      filters: [{ column: "env", op: "=", value: "prod" }],
      groupBy: ["host"],
      timeColumn: "ts",
      timeBucket: "1m",
      limit: 0,
    },
    "postgres",
  );
  assert.equal(
    sql,
    `SELECT $__timeGroupAlias("ts", '1m'), "host", avg("value") AS "value"\n` +
      `FROM "metrics"\n` +
      `WHERE $__timeFilter("ts")\n  AND "env" = 'prod'\n` +
      `GROUP BY $__timeGroup("ts", '1m'), "host"\n` +
      `ORDER BY 1`,
  );
});

test("MSSQL limits with TOP, the others with LIMIT", () => {
  const b = { ...emptySQL(), table: "orders", limit: 10 };
  assert.equal(buildSQL(b, "mssql"), "SELECT TOP 10 *\nFROM [orders]");
  assert.equal(buildSQL(b, "mysql"), "SELECT *\nFROM `orders`\nLIMIT 10");
});

test("SQL without a table is empty, NULL tests take no value", () => {
  assert.equal(buildSQL(emptySQL(), "postgres"), "");
  const sql = buildSQL(
    {
      ...emptySQL(),
      table: "t",
      filters: [{ column: "x", op: "IS NULL", value: "ignored" }],
      orderBy: "x",
      orderDesc: true,
      limit: 0,
    },
    "sqlite",
  );
  assert.equal(sql, 'SELECT *\nFROM "t"\nWHERE "x" IS NULL\nORDER BY "x" DESC');
});

test("the automatic bucket uses the interval", () => {
  const sql = buildSQL(
    {
      ...emptySQL(),
      table: "t",
      columns: [{ column: "*", aggregation: "count", alias: "n" }],
      timeColumn: "at",
      timeBucket: "auto",
      limit: 0,
    },
    "mysql",
  );
  assert.ok(sql.includes("$__timeGroupAlias(`at`, $__interval)"), sql);
  assert.ok(sql.includes("count(*) AS `n`"), sql);
});

test("LogQL builds selector, filters, parser and label filters", () => {
  const e = buildLogPipeline({
    ...emptyLog(),
    selector: [
      { label: "service", op: "=", value: "api" },
      { label: "env", op: "!=", value: "dev" },
    ],
    lineFilters: [
      { op: "|=", text: "error" },
      { op: "!~", text: "health.*" },
      { op: "|>", text: "<_> took <_>" },
    ],
    parser: "logfmt",
    labelFilters: [
      { label: "status", op: ">=", value: "500" },
      { label: "path", op: "=~", value: "/api/.*" },
    ],
  });
  assert.equal(
    e,
    '{service="api", env!="dev"} |= `error` !~ `health.*` |> `<_> took <_>` | logfmt | status >= 500 | path =~ "/api/.*"',
  );
});

test("LogQL metrics sum by labels; backticks fall back to quotes", () => {
  const e = buildLogPipeline({
    ...emptyLog(),
    selector: [{ label: "job", op: "=", value: "web" }],
    lineFilters: [{ op: "|=", text: "a`b" }],
    parser: "pattern",
    parserArg: "<ip> <_>",
    metric: "rate",
    range: "1m",
    sumBy: ["ip"],
  });
  assert.equal(
    e,
    'sum by (ip) (rate({job="web"} |= "a`b" | pattern `<ip> <_>` [1m]))',
  );
  assert.equal(
    buildLogPipeline({ ...emptyLog(), metric: "count_over_time" }),
    "sum(count_over_time({} [5m]))",
  );
});

test("TraceQL joins conditions and quotes strings", () => {
  assert.equal(
    buildTraceQL({
      all: true,
      conditions: [
        { field: "resource.service.name", op: "=", value: "api" },
        { field: "duration", op: ">", value: "500ms" },
        { field: "status", op: "=", value: "error" },
        { field: "span.http.status_code", op: ">=", value: "500" },
        { field: "name", op: "=", value: "" },
      ],
    }),
    '{ resource.service.name = "api" && duration > 500ms && status = error && span.http.status_code >= 500 }',
  );
  assert.equal(
    buildTraceQL({
      all: false,
      conditions: [
        { field: "name", op: "=~", value: "GET .*" },
        { field: "kind", op: "=", value: "server" },
      ],
    }),
    '{ name =~ "GET .*" || kind = server }',
  );
  assert.equal(buildTraceQL({ all: true, conditions: [] }), "{ }");
});
