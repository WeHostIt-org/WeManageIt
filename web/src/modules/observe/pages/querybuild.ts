// Visual query builders' text side: each turns a builder's fields into the
// query the data source runs. Pure functions, unit tested in
// querybuild.test.ts; the forms are in Builders.tsx.

// ---- SQL ----

export type Dialect = "postgres" | "mysql" | "mssql" | "sqlite" | "clickhouse";

export const dialectOf = (kind: string): Dialect =>
  kind === "mysql" ||
  kind === "mssql" ||
  kind === "sqlite" ||
  kind === "clickhouse"
    ? kind
    : "postgres";

export type SQLColumn = { column: string; aggregation: string; alias: string };
export type SQLFilter = { column: string; op: string; value: string };
export type SQLBuild = {
  table: string;
  columns: SQLColumn[];
  filters: SQLFilter[];
  groupBy: string[];
  timeColumn: string;
  timeBucket: string; // "" leaves time out; "auto" uses $__interval
  orderBy: string;
  orderDesc: boolean;
  limit: number;
};

export const sqlAggregations = ["", "count", "sum", "avg", "min", "max"];
export const sqlOperators = [
  "=",
  "!=",
  "<",
  "<=",
  ">",
  ">=",
  "LIKE",
  "NOT LIKE",
  "IS NULL",
  "IS NOT NULL",
];

// quoteIdent quotes a column or table name for the dialect; a dotted name
// (schema.table) is quoted part by part, and * stays as it is.
export function quoteIdent(name: string, d: Dialect): string {
  if (name === "*") return name;
  return name
    .split(".")
    .map((p) =>
      d === "mysql" || d === "clickhouse"
        ? "`" + p.replace(/`/g, "``") + "`"
        : d === "mssql"
          ? "[" + p.replace(/]/g, "]]") + "]"
          : '"' + p.replace(/"/g, '""') + '"',
    )
    .join(".");
}

// sqlLiteral writes a value: numbers as they are, anything else quoted.
export function sqlLiteral(v: string): string {
  const t = v.trim();
  if (/^-?\d+(\.\d+)?$/.test(t)) return t;
  if (/^\$\{?\w+\}?$/.test(t)) return "'" + t + "'";
  return "'" + v.replace(/'/g, "''") + "'";
}

export function buildSQL(b: SQLBuild, d: Dialect): string {
  if (!b.table) return "";
  const q = (n: string) => quoteIdent(n, d);
  const bucket =
    b.timeColumn && b.timeBucket
      ? b.timeBucket === "auto"
        ? "$__interval"
        : `'${b.timeBucket.replace(/'/g, "")}'`
      : "";
  const select: string[] = [];
  if (b.timeColumn && bucket)
    select.push(`$__timeGroupAlias(${q(b.timeColumn)}, ${bucket})`);
  else if (b.timeColumn) select.push(`${q(b.timeColumn)} AS time`);
  for (const g of b.groupBy) if (g) select.push(q(g));
  for (const c of b.columns) {
    if (!c.column) continue;
    const col = c.column === "*" ? "*" : q(c.column);
    const expr = c.aggregation ? `${c.aggregation}(${col})` : col;
    select.push(c.alias ? `${expr} AS ${q(c.alias)}` : expr);
  }
  if (!select.length) select.push("*");
  const where: string[] = [];
  if (b.timeColumn) where.push(`$__timeFilter(${q(b.timeColumn)})`);
  for (const f of b.filters) {
    if (!f.column) continue;
    if (f.op === "IS NULL" || f.op === "IS NOT NULL")
      where.push(`${q(f.column)} ${f.op}`);
    else where.push(`${q(f.column)} ${f.op} ${sqlLiteral(f.value)}`);
  }
  const groups: string[] = [];
  const aggregated = b.columns.some((c) => c.column && c.aggregation);
  if (aggregated) {
    if (b.timeColumn && bucket)
      groups.push(`$__timeGroup(${q(b.timeColumn)}, ${bucket})`);
    else if (b.timeColumn) groups.push(q(b.timeColumn));
    for (const g of b.groupBy) if (g) groups.push(q(g));
  }
  const top = d === "mssql" && b.limit > 0 ? `TOP ${b.limit} ` : "";
  let sql = `SELECT ${top}${select.join(", ")}\nFROM ${q(b.table)}`;
  if (where.length) sql += `\nWHERE ${where.join("\n  AND ")}`;
  if (groups.length) sql += `\nGROUP BY ${groups.join(", ")}`;
  const order = b.orderBy
    ? `${b.orderBy === "time" && b.timeColumn ? "1" : q(b.orderBy)}${b.orderDesc ? " DESC" : ""}`
    : b.timeColumn
      ? "1"
      : "";
  if (order) sql += `\nORDER BY ${order}`;
  if (b.limit > 0 && d !== "mssql") sql += `\nLIMIT ${b.limit}`;
  return sql;
}

export const emptySQL = (): SQLBuild => ({
  table: "",
  columns: [{ column: "*", aggregation: "", alias: "" }],
  filters: [],
  groupBy: [],
  timeColumn: "",
  timeBucket: "",
  orderBy: "",
  orderDesc: false,
  limit: 100,
});

// ---- LogQL ----

export type LogLabel = { label: string; op: string; value: string };
export type LineFilter = { op: string; text: string };
export type LogBuild = {
  selector: LogLabel[];
  lineFilters: LineFilter[];
  parser: "" | "json" | "logfmt" | "pattern" | "regexp";
  parserArg: string;
  labelFilters: LogLabel[];
  lineFormat: string;
  metric: "" | "count_over_time" | "rate" | "bytes_over_time" | "bytes_rate";
  range: string;
  sumBy: string[];
};

export const lineFilterOps: [string, string][] = [
  ["|=", "contains"],
  ["!=", "does not contain"],
  ["|~", "matches the regular expression"],
  ["!~", "does not match the regular expression"],
  ["|>", "matches the pattern"],
  ["!>", "does not match the pattern"],
];

// logString writes a string: in backticks when it has no backtick (no
// escaping needed for regular expressions), else in double quotes.
export function logString(s: string): string {
  if (!s.includes("`")) return "`" + s + "`";
  return JSON.stringify(s);
}

export function buildLogPipeline(b: LogBuild): string {
  const sel = b.selector.filter((l) => l.label);
  let e = `{${sel.map((l) => `${l.label}${l.op}${JSON.stringify(l.value)}`).join(", ")}}`;
  for (const f of b.lineFilters)
    if (f.text) e += ` ${f.op} ${logString(f.text)}`;
  if (b.parser === "json" || b.parser === "logfmt") e += ` | ${b.parser}`;
  else if (b.parser && b.parserArg)
    e += ` | ${b.parser} ${logString(b.parserArg)}`;
  for (const l of b.labelFilters) {
    if (!l.label) continue;
    const numeric =
      /^-?\d+(\.\d+)?([a-z]+)?$/i.test(l.value.trim()) &&
      [">", ">=", "<", "<="].includes(l.op);
    e += ` | ${l.label} ${l.op} ${numeric ? l.value.trim() : JSON.stringify(l.value)}`;
  }
  if (b.lineFormat) e += ` | line_format ${JSON.stringify(b.lineFormat)}`;
  if (!b.metric) return e;
  const m = `${b.metric}(${e} [${b.range || "5m"}])`;
  const by = b.sumBy.filter(Boolean);
  return by.length ? `sum by (${by.join(", ")}) (${m})` : `sum(${m})`;
}

export const emptyLog = (): LogBuild => ({
  selector: [{ label: "", op: "=", value: "" }],
  lineFilters: [],
  parser: "",
  parserArg: "",
  labelFilters: [],
  lineFormat: "",
  metric: "",
  range: "5m",
  sumBy: [],
});

// ---- TraceQL ----

export type TraceCondition = { field: string; op: string; value: string };
export type TraceBuild = { all: boolean; conditions: TraceCondition[] };

export const traceFields = [
  "resource.service.name",
  "name",
  "status",
  "duration",
  "kind",
  "span.http.method",
  "span.http.route",
  "span.http.status_code",
  "traceDuration",
  "rootServiceName",
];

const bareTraceValue = (field: string, v: string) =>
  /^-?\d+(\.\d+)?(ns|us|µs|ms|s|m|h)?$/.test(v) ||
  ((field === "status" || field === "kind") && /^[a-z]+$/.test(v)) ||
  v === "true" ||
  v === "false" ||
  v === "nil";

export function buildTraceQL(b: TraceBuild): string {
  const parts = b.conditions
    .filter((c) => c.field && c.value.trim() !== "")
    .map((c) => {
      const v = c.value.trim();
      return `${c.field} ${c.op} ${bareTraceValue(c.field, v) ? v : JSON.stringify(v)}`;
    });
  return `{ ${parts.join(b.all ? " && " : " || ")} }`.replace("{  }", "{ }");
}
