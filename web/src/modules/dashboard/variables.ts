// Dashboard variables: their options (from queries, lists, data sources
// or intervals), the chain between them, interpolation for what the
// browser shows (text panels, titles, links) and the var-<name> link
// parameters. Queries are interpolated by the server from `vars`.
import type { AdHocFilter, Variable, VariableOption } from "./model";
import {
  dsUID,
  defaultSource,
  loadDatasources,
  metadata,
  postQuery,
  type VarsPayload,
} from "./obsapi";
import { autoInterval, durationMs, formatDuration } from "./time";
import { escapeHtml } from "../observe/lib/sanitize";

export const ALL = "$__all";
export const MAX_REPEAT = 48;

export const variableTypes: {
  id: Variable["type"];
  name: string;
  description: string;
}[] = [
  {
    id: "query",
    name: "Query",
    description: "Values from a data source query",
  },
  {
    id: "custom",
    name: "Custom",
    description: "A list you type, comma separated",
  },
  { id: "textbox", name: "Text box", description: "Free text people type" },
  { id: "constant", name: "Constant", description: "A hidden fixed value" },
  {
    id: "datasource",
    name: "Data source",
    description: "Choose a data source of a kind",
  },
  {
    id: "interval",
    name: "Interval",
    description: "Time spans, with an automatic choice",
  },
  {
    id: "adhoc",
    name: "Ad hoc filters",
    description:
      "Key, operator and value filters added to every query of a data source",
  },
];

const asList = (v: unknown): string[] =>
  v === undefined || v === null
    ? []
    : Array.isArray(v)
      ? v.map(String)
      : [String(v)];

// currentValues are a variable's chosen values (ALL for "All").
export const currentValues = (v: Variable): string[] =>
  asList(v.current?.value);
export const isAll = (v: Variable) => currentValues(v).includes(ALL);

// valuesOf expands "All" to every option.
export function valuesOf(v: Variable): string[] {
  if (isAll(v))
    return (v.options ?? []).map((o) => o.value).filter((x) => x !== ALL);
  return currentValues(v);
}

export function textOf(v: Variable): string {
  if (isAll(v)) return "All";
  const vals = currentValues(v);
  const texts = asList(v.current?.text);
  if (texts.length === vals.length && texts.length) return texts.join(" + ");
  return vals
    .map((x) => v.options?.find((o) => o.value === x)?.text ?? x)
    .join(" + ");
}

// queryText is a variable's query as text (Grafana keeps it as a string
// or as {query}).
export function queryText(v: Variable): string {
  const q = v.query as unknown;
  if (typeof q === "string") return q;
  if (q && typeof q === "object") {
    const o = q as Record<string, unknown>;
    if (typeof o.query === "string") return o.query;
    if (typeof o.expr === "string") return o.expr;
    if (typeof o.rawSql === "string") return o.rawSql;
    if (typeof o.what === "string") return o.what;
  }
  return v.definition ?? "";
}

const refPattern =
  /\$\{([A-Za-z0-9_.]+)(?::([A-Za-z0-9_]+))?\}|\[\[([A-Za-z0-9_.]+)(?::([A-Za-z0-9_]+))?\]\]|\$([A-Za-z0-9_]+)/g;

// references lists the variables a text refers to.
export function references(text: string): string[] {
  const out: string[] = [];
  for (const m of text.matchAll(refPattern)) {
    const n = m[1] ?? m[3] ?? m[5];
    if (n && !n.startsWith("__") && !out.includes(n)) out.push(n);
  }
  return out;
}

export function dependencies(v: Variable): string[] {
  return references(
    [queryText(v), v.regex ?? "", dsUID(v.datasource)].join(" "),
  ).filter((n) => n !== v.name);
}

// order sorts variables so each comes after those it uses, and reports
// cycles.
export function order(vars: Variable[]): { order: string[]; cycles: string[] } {
  const names = new Set(vars.map((v) => v.name));
  const deps = new Map(
    vars.map((v) => [v.name, dependencies(v).filter((d) => names.has(d))]),
  );
  const out: string[] = [];
  const state = new Map<string, 1 | 2>();
  const cycles: string[] = [];
  const visit = (n: string, path: string[]) => {
    if (state.get(n) === 2) return;
    if (state.get(n) === 1) {
      cycles.push([...path.slice(path.indexOf(n)), n].join(" → "));
      return;
    }
    state.set(n, 1);
    for (const d of deps.get(n) ?? []) visit(d, [...path, n]);
    state.set(n, 2);
    out.push(n);
  };
  for (const v of vars) visit(v.name, []);
  return { order: out, cycles };
}

// dependents lists the variables that (directly or not) use name.
export function dependents(vars: Variable[], name: string): string[] {
  const out: string[] = [];
  const walk = (n: string) => {
    for (const v of vars)
      if (!out.includes(v.name) && dependencies(v).includes(n)) {
        out.push(v.name);
        walk(v.name);
      }
  };
  walk(name);
  return out;
}

// ---- Formatting and interpolation ----

const regexEscape = (s: string) => s.replace(/[\\^$.*+?()[\]{}|/]/g, "\\$&");

export function formatValues(
  values: string[],
  format: string | undefined,
  isMulti: boolean,
): string {
  switch (format) {
    case "csv":
      return values.join(",");
    case "pipe":
      return values.join("|");
    case "json":
      return JSON.stringify(
        values.length === 1 && !isMulti ? values[0] : values,
      );
    case "regex":
      return values.length === 1
        ? regexEscape(values[0])
        : `(${values.map(regexEscape).join("|")})`;
    case "singlequote":
      return values.map((x) => `'${x.replace(/'/g, "\\'")}'`).join(",");
    case "doublequote":
      return values.map((x) => `"${x.replace(/"/g, '\\"')}"`).join(",");
    case "sqlstring":
      return values.map((x) => `'${x.replace(/'/g, "''")}'`).join(",");
    case "percentencode":
      return encodeURIComponent(
        values.length === 1 ? values[0] : `{${values.join(",")}}`,
      );
    case "lucene":
      return values.length === 1
        ? values[0].replace(/([+\-&|!(){}[\]^"~*?:\\/ ])/g, "\\$1")
        : `(${values.map((x) => `"${x}"`).join(" OR ")})`;
    case "glob":
      return values.length === 1 ? values[0] : `{${values.join(",")}}`;
    case "raw":
    case "text":
    default:
      return values.length === 1
        ? values[0]
        : isMulti
          ? `{${values.join(",")}}`
          : values.join(",");
  }
}

export type Scope = Record<
  string,
  { values: string[]; text?: string; multi?: boolean }
>;

// scopeOf makes the lookup interpolation uses, with the dashboard's
// global variables.
export function scopeOf(
  vars: Variable[],
  extra: {
    from?: number;
    to?: number;
    dashboard?: string;
    user?: string;
    interval?: string;
    repeat?: Record<string, string>;
  } = {},
): Scope {
  const s: Scope = {};
  for (const v of vars) {
    if (v.type === "adhoc") continue;
    s[v.name] = {
      values: valuesOf(v),
      text: textOf(v),
      multi: v.multi || isAll(v),
    };
  }
  for (const [k, val] of Object.entries(extra.repeat ?? {}))
    s[k] = { values: [val], text: val };
  if (extra.from !== undefined) s.__from = { values: [String(extra.from)] };
  if (extra.to !== undefined) s.__to = { values: [String(extra.to)] };
  if (extra.from !== undefined && extra.to !== undefined) {
    s.__range = { values: [formatDuration(extra.to - extra.from)] };
    s.__url_time_range = { values: [`from=${extra.from}&to=${extra.to}`] };
  }
  if (extra.dashboard) s.__dashboard = { values: [extra.dashboard] };
  if (extra.user) s["__user.login"] = { values: [extra.user] };
  if (extra.interval) {
    s.__interval = { values: [extra.interval] };
    s.__rate_interval = { values: [extra.interval] };
  }
  return s;
}

// interpolate replaces $var, ${var}, ${var:format} and [[var]]. escape
// makes each value safe for HTML (text panels).
export function interpolate(
  text: string,
  scope: Scope,
  opts: { escape?: boolean; format?: string } = {},
): string {
  if (!text || (!text.includes("$") && !text.includes("[["))) return text;
  return text.replace(refPattern, (whole, a, af, b, bf, c) => {
    const name = a ?? b ?? c;
    const v = scope[name];
    if (!v) return whole;
    let fmt = af ?? bf ?? opts.format;
    if (fmt === "queryparam") {
      const out = v.values
        .map((x) => `var-${name}=${encodeURIComponent(x)}`)
        .join("&");
      return opts.escape ? escapeHtml(out) : out;
    }
    if (fmt === "text") {
      const t = v.text ?? v.values.join(" + ");
      return opts.escape ? escapeHtml(t) : t;
    }
    if (!fmt && name === "__from") fmt = "raw";
    const out = formatValues(v.values, fmt, !!v.multi);
    return opts.escape ? escapeHtml(out) : out;
  });
}

// interpolateTarget fills in the given variables (a repeated panel's own
// value) in a target's text fields, leaving the rest for the server.
export function interpolateTarget<T extends Record<string, unknown>>(
  t: T,
  scope: Scope,
): T {
  const walk = (x: unknown): unknown => {
    if (typeof x === "string") return interpolate(x, scope);
    if (Array.isArray(x)) return x.map(walk);
    if (x && typeof x === "object")
      return Object.fromEntries(
        Object.entries(x).map(([k, v]) => [k, k === "refId" ? v : walk(v)]),
      );
    return x;
  };
  return walk(t) as T;
}

// payload is the query API's vars, plus the interval variables' auto
// values.
export function payload(
  vars: Variable[],
  range: { from: number; to: number },
): VarsPayload {
  const out: VarsPayload = {};
  for (const v of vars) {
    if (v.type === "adhoc") continue;
    let values = valuesOf(v);
    if (v.type === "interval")
      values = values.map((x) =>
        x === "auto" || x.startsWith("$__auto") ? autoValue(v, range) : x,
      );
    out[v.name] = {
      values,
      all: isAll(v) || undefined,
      allValue: isAll(v) && v.allValue ? v.allValue : undefined,
    };
  }
  return out;
}

export function autoValue(v: Variable, range: { from: number; to: number }) {
  const min = durationMs(v.auto_min ?? "10s");
  return formatDuration(
    autoInterval(
      range.to - range.from,
      v.auto_count ?? 30,
      Number.isFinite(min) ? min : 10_000,
    ),
  );
}

// adhocFilters collects the filters of the ad hoc variables.
export const adhocFilters = (vars: Variable[]): AdHocFilter[] =>
  vars.filter((v) => v.type === "adhoc").flatMap((v) => v.filters ?? []);

// ---- Options ----

function applyRegex(
  values: string[],
  regex: string | undefined,
): VariableOption[] {
  if (!regex) return values.map((x) => ({ text: x, value: x }));
  let re: RegExp;
  const m = /^\/(.*)\/([gimsuy]*)$/.exec(regex);
  try {
    re = m ? new RegExp(m[1], m[2].replace("g", "")) : new RegExp(regex);
  } catch {
    return values.map((x) => ({ text: x, value: x }));
  }
  const out: VariableOption[] = [];
  for (const x of values) {
    const r = re.exec(x);
    if (!r) continue;
    const g = r.groups ?? {};
    const value = g.value ?? r[1] ?? x;
    const text = g.text ?? (g.value ? g.value : (r[1] ?? x));
    if (!out.some((o) => o.value === value)) out.push({ text, value });
  }
  return out;
}

function sortOptions(
  opts: VariableOption[],
  sort: number | undefined,
): VariableOption[] {
  if (!sort) return opts;
  const num = (s: string) => {
    const m = /-?\d+(\.\d+)?/.exec(s);
    return m ? Number(m[0]) : Number.NaN;
  };
  const out = [...opts];
  switch (sort) {
    case 1:
    case 5:
    case 7:
      out.sort((a, b) =>
        a.text.localeCompare(
          b.text,
          undefined,
          sort === 1 ? undefined : { sensitivity: "base" },
        ),
      );
      break;
    case 2:
    case 6:
    case 8:
      out.sort((a, b) => b.text.localeCompare(a.text));
      break;
    case 3:
      out.sort((a, b) => num(a.text) - num(b.text));
      break;
    case 4:
      out.sort((a, b) => num(b.text) - num(a.text));
      break;
  }
  return out;
}

function customOptions(q: string): VariableOption[] {
  // "a, b, c" or "Text : value" pairs; commas inside \, are kept.
  return q
    .split(/(?<!\\),/)
    .map((s) => s.replace(/\\,/g, ",").trim())
    .filter(Boolean)
    .map((s) => {
      const m = /^(.*?)\s+:\s+(.*)$/.exec(s);
      return m ? { text: m[1], value: m[2] } : { text: s, value: s };
    });
}

export type LoadContext = {
  range: { from: number; to: number };
  vars: Variable[];
  dashboard?: string;
  timezone?: string;
};

// stringsOf reads the values of a query_result or SQL answer.
function stringsOfFrames(
  frames: {
    fields: {
      name: string;
      type: string;
      labels?: Record<string, string>;
      values: unknown[];
    }[];
  }[],
  asSeries: boolean,
): string[] {
  const out: string[] = [];
  for (const f of frames) {
    if (asSeries) {
      for (const field of f.fields) {
        if (field.type !== "number") continue;
        const labels = field.labels ?? {};
        const name = labels.__name__ ?? "";
        const rest = Object.entries(labels)
          .filter(([k]) => k !== "__name__")
          .map(([k, v]) => `${k}="${v}"`)
          .join(", ");
        const last = field.values.at(-1);
        out.push(`${name}{${rest}} ${last ?? ""}`.trim());
      }
    } else {
      const field = f.fields.find((x) => x.type === "string") ?? f.fields[0];
      for (const v of field?.values ?? [])
        if (v !== null && v !== undefined) out.push(String(v));
    }
  }
  return out;
}

// loadOptions finds a variable's options.
export async function loadOptions(
  v: Variable,
  ctx: LoadContext,
): Promise<VariableOption[]> {
  const scope = scopeOf(ctx.vars, {
    from: ctx.range.from,
    to: ctx.range.to,
    dashboard: ctx.dashboard,
  });
  let opts: VariableOption[] = [];
  switch (v.type) {
    case "custom":
      opts = customOptions(interpolate(queryText(v), scope));
      break;
    case "constant":
      opts = [{ text: queryText(v), value: queryText(v) }];
      break;
    case "textbox": {
      const val = currentValues(v)[0] ?? queryText(v);
      opts = [{ text: val, value: val }];
      break;
    }
    case "interval":
      opts = customOptions(
        queryText(v) || "1m,10m,30m,1h,6h,12h,1d,7d,14d,30d",
      );
      if (v.auto) opts.unshift({ text: "auto", value: "auto" });
      break;
    case "datasource": {
      const kind = queryText(v);
      const list = await loadDatasources();
      opts = applyRegex(
        list
          .filter(
            (d) =>
              !kind ||
              d.kind === kind ||
              d.pluginId === kind ||
              d.queryLanguage === kind,
          )
          .map((d) => d.uid),
        interpolate(v.regex ?? "", scope),
      ).map((o) => ({
        ...o,
        text: list.find((d) => d.uid === o.value)?.name ?? o.text,
      }));
      return sortOptions(withAll(v, opts), v.sort);
    }
    case "query": {
      const values = await runVariableQuery(v, ctx, scope);
      opts = applyRegex(values, interpolate(v.regex ?? "", scope));
      opts = sortOptions(opts, v.sort);
      break;
    }
    default:
      return [];
  }
  return withAll(v, opts);
}

const withAll = (v: Variable, opts: VariableOption[]) =>
  v.includeAll ? [{ text: "All", value: ALL }, ...opts] : opts;

async function runVariableQuery(
  v: Variable,
  ctx: LoadContext,
  scope: Scope,
): Promise<string[]> {
  const list = await loadDatasources();
  const uidRaw = interpolate(dsUID(v.datasource), scope);
  const ds =
    list.find((d) => d.uid === uidRaw || d.name === uidRaw) ??
    defaultSource(list);
  if (!ds) throw new Error("There is no data source for this variable");
  const q = interpolate(queryText(v), scope).trim();
  const lang = ds.queryLanguage;
  let m: RegExpExecArray | null;
  if (
    (m = /^label_values\(\s*(.*?)\s*,\s*([A-Za-z_][A-Za-z0-9_.]*)\s*\)$/s.exec(
      q,
    ))
  )
    return metadata(ds.uid, "values", { label: m[2], match: m[1] });
  if ((m = /^label_values\(\s*([A-Za-z_][A-Za-z0-9_.]*)\s*\)$/.exec(q)))
    return metadata(ds.uid, "values", { label: m[1] });
  if ((m = /^label_names\(\s*(.*?)\s*\)$/s.exec(q)))
    return metadata(ds.uid, "labels", m[1] ? { match: m[1] } : {});
  if ((m = /^metrics\(\s*(.*?)\s*\)$/s.exec(q)))
    return metadata(ds.uid, "metrics", m[1] ? { q: m[1] } : {});
  if ((m = /^query_result\(\s*(.*)\s*\)$/s.exec(q))) {
    const r = await postQuery({
      from: String(ctx.range.from),
      to: String(ctx.range.to),
      queries: [
        {
          refId: "V",
          datasource: { uid: ds.uid },
          expr: m[1],
          instant: true,
          format: "time_series",
        },
      ],
      vars: payload(ctx.vars, ctx.range),
      dashboard: ctx.dashboard,
      timezone: ctx.timezone,
    });
    const res = r.results?.V;
    if (res?.error) throw new Error(res.error);
    return stringsOfFrames(res?.frames ?? [], true);
  }
  // An object query names a metadata read ({what, label, match}).
  const obj =
    v.query && typeof v.query === "object"
      ? (v.query as Record<string, unknown>)
      : null;
  if (obj && typeof obj.what === "string")
    return metadata(ds.uid, obj.what, {
      label:
        typeof obj.label === "string"
          ? interpolate(obj.label, scope)
          : undefined,
      match:
        typeof obj.match === "string"
          ? interpolate(obj.match, scope)
          : undefined,
    });
  // Graphite: tags(prefix), tag_values(tag) or a metric path whose
  // matching nodes become the values (imported targets keep the path in
  // target).
  if (lang === "graphite") {
    const path =
      obj && typeof obj.target === "string"
        ? interpolate(obj.target, scope)
        : q;
    if ((m = /^tags\(\s*(.*?)\s*\)$/.exec(path)))
      return metadata(ds.uid, "tags", m[1] ? { q: m[1] } : {});
    if ((m = /^tag_values\(\s*([^,)]+?)\s*(?:,.*)?\)$/s.exec(path)))
      return metadata(ds.uid, "values", { label: m[1] });
    return metadata(ds.uid, "find", { match: path || "*" });
  }
  if (lang === "sql" || lang === "influxql") {
    const r = await postQuery({
      from: String(ctx.range.from),
      to: String(ctx.range.to),
      queries: [
        {
          refId: "V",
          datasource: { uid: ds.uid },
          rawSql: q,
          query: q,
          format: "table",
        },
      ],
      vars: payload(ctx.vars, ctx.range),
      dashboard: ctx.dashboard,
    });
    const res = r.results?.V;
    if (res?.error) throw new Error(res.error);
    return stringsOfFrames(res?.frames ?? [], false);
  }
  if (/^[a-z]+$/.test(q)) return metadata(ds.uid, q);
  // Anything else runs as a query; its string column or series become
  // the values.
  const r = await postQuery({
    from: String(ctx.range.from),
    to: String(ctx.range.to),
    queries: [
      {
        refId: "V",
        datasource: { uid: ds.uid },
        expr: q,
        query: q,
        instant: true,
      },
    ],
    vars: payload(ctx.vars, ctx.range),
    dashboard: ctx.dashboard,
  });
  const res = r.results?.V;
  if (res?.error) throw new Error(res.error);
  return stringsOfFrames(res?.frames ?? [], lang === "promql");
}

// choose keeps the chosen values that are still offered, or picks the
// first option (All when offered and nothing was chosen).
export function choose(v: Variable, opts: VariableOption[]): Variable {
  const values = currentValues(v);
  const offered = new Set(opts.map((o) => o.value));
  let keep = values.filter(
    (x) => offered.has(x) || (x === ALL && v.includeAll),
  );
  if (v.type === "textbox" || v.type === "constant")
    keep = values.length ? values : opts.map((o) => o.value).slice(0, 1);
  if (!keep.length && opts.length) keep = [opts[0].value];
  if (!v.multi && keep.length > 1) keep = keep.slice(0, 1);
  const text = keep.map((x) =>
    x === ALL ? "All" : (opts.find((o) => o.value === x)?.text ?? x),
  );
  return {
    ...v,
    options: opts.map((o) => ({ ...o, selected: keep.includes(o.value) })),
    current: {
      value: v.multi ? keep : (keep[0] ?? ""),
      text: v.multi ? text : (text[0] ?? ""),
    },
  };
}

// setValues sets a variable's chosen values.
export function setValues(v: Variable, values: string[]): Variable {
  let vals = values;
  if (vals.includes(ALL) && vals.length > 1)
    vals = vals.at(-1) === ALL ? [ALL] : vals.filter((x) => x !== ALL);
  const text = vals.map((x) =>
    x === ALL ? "All" : (v.options?.find((o) => o.value === x)?.text ?? x),
  );
  return {
    ...v,
    options: v.options?.map((o) => ({
      ...o,
      selected: vals.includes(o.value),
    })),
    current: {
      value: v.multi ? vals : (vals[0] ?? ""),
      text: v.multi ? text : (text[0] ?? ""),
    },
  };
}

// ---- Links ----

// fromURL applies var-<name> parameters to the variables.
export function fromURL(vars: Variable[], p: URLSearchParams): Variable[] {
  return vars.map((v) => {
    if (v.type === "adhoc") {
      const raw = p.getAll("var-" + v.name);
      if (!raw.length) return v;
      const filters = raw
        .map((s) => /^(.*?)(=~|!~|!=|=|<|>)(.*)$/.exec(s))
        .filter((m): m is RegExpExecArray => !!m)
        .map((m) => ({ key: m[1], operator: m[2], value: m[3] }));
      return { ...v, filters };
    }
    const vals = p.getAll("var-" + v.name);
    if (!vals.length) return v;
    const mapped = vals.map((x) => (x === "All" || x === ALL ? ALL : x));
    return {
      ...v,
      current: {
        value: v.multi ? mapped : mapped[0],
        text: v.multi ? mapped : mapped[0],
      },
    };
  });
}

// toURL writes the variables' values as var-<name> parameters.
export function toURL(vars: Variable[], p: URLSearchParams) {
  for (const k of [...p.keys()]) if (k.startsWith("var-")) p.delete(k);
  for (const v of vars) {
    if (v.type === "constant") continue;
    if (v.type === "adhoc") {
      for (const f of v.filters ?? [])
        p.append("var-" + v.name, `${f.key}${f.operator}${f.value}`);
      continue;
    }
    for (const x of currentValues(v))
      p.append("var-" + v.name, x === ALL ? "All" : x);
  }
}

// repeatValues are the values a panel or row repeats for (at most 48).
export function repeatValues(
  vars: Variable[],
  name: string | undefined,
): string[] {
  if (!name) return [];
  const v = vars.find((x) => x.name === name);
  if (!v) return [];
  return valuesOf(v).slice(0, MAX_REPEAT);
}

export const newVariable = (
  type: Variable["type"],
  taken: string[],
): Variable => {
  let i = 1;
  while (taken.includes(`var${i}`)) i++;
  const base: Variable = {
    type,
    name: `var${i}`,
    hide: 0,
    refresh: 1,
    options: [],
    current: {},
  };
  if (type === "custom") base.query = "a, b, c";
  if (type === "interval") {
    base.query = "1m,10m,30m,1h,6h,12h,1d";
    base.auto = true;
    base.auto_count = 30;
    base.auto_min = "10s";
  }
  if (type === "query") base.query = "label_values(up, instance)";
  if (type === "adhoc") base.filters = [];
  return base;
};

// The `durationMs` import keeps interval checks in one place.
export const validInterval = (s: string) =>
  s === "auto" || Number.isFinite(durationMs(s));
