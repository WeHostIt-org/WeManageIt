// Grafana's transformations (design §2.3), in TypeScript, run in the
// panel worker. Configs keep Grafana's JSON shape
// {id, options, disabled, filter}, so imported panels run unchanged.
import {
  cloneFrame,
  fieldDisplayName,
  formatLabels,
  frameLength,
  guessFieldType,
  joinFrames,
  reduceValues,
  reducerName,
  type Field,
  type FieldType,
  type Frame,
  type JoinMode,
} from "./frames";
import { fieldMatches } from "./fieldConfig";

export type TransformationConfig = {
  id: string;
  options?: any;
  disabled?: boolean;
  // Grafana 10.4+: limit the step to frames that match (by refId).
  filter?: { id: string; options?: any };
  topic?: string;
};

export type TransformContext = {
  timeZone?: string;
  // Dashboard variables, already resolved by the page, for options that
  // reference them (filter by name "byVariable").
  vars?: Record<string, string | string[]>;
};

export type Transformer = (
  frames: Frame[],
  options: any,
  ctx: TransformContext,
) => Frame[];

const name = (f: Field, frame?: Frame, frames?: Frame[]) =>
  fieldDisplayName(f, frame, frames);

const field = (
  n: string,
  type: FieldType,
  values: any[],
  extra: Partial<Field> = {},
): Field => ({
  name: n,
  type,
  values,
  ...extra,
});

function regexFrom(pattern: string | undefined): RegExp | null {
  if (!pattern) return null;
  const m = /^\/(.*)\/([gimsuy]*)$/.exec(pattern);
  try {
    return m ? new RegExp(m[1], m[2]) : new RegExp(pattern);
  } catch {
    return null;
  }
}

const pickRows = (frame: Frame, rows: number[]): Frame => ({
  ...frame,
  fields: frame.fields.map((f) => ({
    ...f,
    values: rows.map((r) => f.values[r]),
  })),
});

const findField = (frame: Frame, n: string | undefined, frames?: Frame[]) =>
  n === undefined
    ? undefined
    : frame.fields.find((f) => f.name === n || name(f, frame, frames) === n);

const toNumber = (v: any): number | null => {
  if (v === null || v === undefined || v === "") return null;
  if (typeof v === "number") return v;
  if (typeof v === "boolean") return v ? 1 : 0;
  const n = Number(v);
  return Number.isNaN(n) ? null : n;
};

// ---- add field from calculation -----------------------------------------

const binaryOps: Record<string, (a: number, b: number) => number> = {
  "+": (a, b) => a + b,
  "-": (a, b) => a - b,
  "*": (a, b) => a * b,
  "/": (a, b) => a / b,
  "%": (a, b) => a % b,
  "^": (a, b) => a ** b,
  "**": (a, b) => a ** b,
};

const unaryOps: Record<string, (a: number) => number> = {
  abs: Math.abs,
  exp: Math.exp,
  ln: Math.log,
  log: Math.log,
  floor: Math.floor,
  ceil: Math.ceil,
  round: Math.round,
  sqrt: Math.sqrt,
  neg: (a) => -a,
};

// operand reads a binary operand: a field name, a fixed number, or
// Grafana 11's {matcher:{options}} / {fixed} objects.
function operand(
  frame: Frame,
  frames: Frame[],
  o: any,
  rows: number,
): { values: (number | null)[]; label: string } | null {
  if (o === undefined || o === null || o === "") return null;
  if (typeof o === "object") {
    if (o.fixed !== undefined)
      return operand(frame, frames, String(o.fixed), rows);
    if (o.matcher?.options !== undefined)
      return operand(frame, frames, String(o.matcher.options), rows);
    return null;
  }
  const s = String(o);
  const f = findField(frame, s, frames);
  if (f)
    return { values: f.values.map(toNumber), label: name(f, frame, frames) };
  const n = Number(s);
  if (!Number.isNaN(n)) return { values: new Array(rows).fill(n), label: s };
  return null;
}

const calculateField: Transformer = (frames, o = {}) => {
  const mode = o.mode ?? "reduceRow";
  let input = frames;
  // Several time series are joined on time first, so a row holds every
  // series at the same instant.
  if (
    o.timeSeries !== false &&
    frames.length > 1 &&
    frames.every((f) => f.fields.some((x) => x.type === "time"))
  ) {
    const j = joinFrames(frames);
    if (j) input = [j];
  }
  return input.map((frame) => {
    const n = frameLength(frame);
    let values: (number | null)[] = [];
    let alias = o.alias as string | undefined;
    let fieldType: FieldType = "number";
    if (mode === "reduceRow") {
      const reducer = o.reduce?.reducer ?? "sum";
      const include: string[] | undefined = o.reduce?.include?.length
        ? o.reduce.include
        : undefined;
      const cols = frame.fields.filter(
        (f) =>
          f.type === "number" &&
          (!include ||
            include.includes(name(f, frame, input)) ||
            include.includes(f.name)),
      );
      for (let r = 0; r < n; r++)
        values.push(
          reduceValues(
            cols.map((c) => c.values[r]),
            [reducer],
          )[reducer] ?? null,
        );
      alias ??= reducerName(reducer);
    } else if (mode === "binary") {
      const b = o.binary ?? {};
      const left = operand(frame, input, b.left, n),
        right = operand(frame, input, b.right, n);
      const op = binaryOps[b.operator ?? b.reducer ?? "+"];
      if (!left || !right || !op) return frame;
      for (let r = 0; r < n; r++) {
        const a = left.values[r],
          c = right.values[r];
        values.push(a === null || c === null ? null : op(a, c));
      }
      alias ??= `${left.label} ${b.operator ?? "+"} ${right.label}`;
    } else if (mode === "unary") {
      const u = o.unary ?? {};
      const f = findField(frame, u.fieldName, input);
      const op = unaryOps[u.operator ?? "abs"];
      if (!f || !op) return frame;
      values = f.values.map((v) => {
        const x = toNumber(v);
        return x === null ? null : op(x);
      });
      alias ??= `${u.operator ?? "abs"}(${name(f, frame, input)})`;
    } else if (mode === "cumulativeFunctions") {
      const c = o.cumulative ?? {};
      const f = findField(frame, c.field, input);
      if (!f) return frame;
      const reducer = c.reducer ?? "sum";
      let sum = 0,
        count = 0;
      values = f.values.map((v) => {
        const x = toNumber(v);
        if (x !== null) {
          sum += x;
          count++;
        }
        return reducer === "mean" ? (count ? sum / count : null) : sum;
      });
      alias ??= `Cumulative ${reducerName(reducer).toLowerCase()} ${name(f, frame, input)}`;
    } else if (mode === "windowFunctions") {
      const w = o.window ?? {};
      const f = findField(frame, w.field, input);
      if (!f) return frame;
      const reducer = w.reducer ?? "mean";
      const size = Math.max(
        1,
        w.windowSizeMode === "fixed"
          ? Math.round(w.windowSize ?? 1)
          : Math.round((w.windowSize ?? 0.1) * n) || 1,
      );
      const centered = w.windowAlignment === "centered";
      const xs = f.values.map(toNumber);
      for (let r = 0; r < n; r++) {
        const from = centered ? r - Math.floor((size - 1) / 2) : r - size + 1;
        const to = centered ? r + Math.ceil((size - 1) / 2) : r;
        const win = xs.slice(Math.max(0, from), Math.min(n, to + 1));
        values.push(reduceValues(win, [reducer])[reducer] ?? null);
      }
      alias ??= `${reducerName(reducer)} moving ${name(f, frame, input)}`;
    } else if (mode === "index") {
      values = [...Array(n).keys()];
      if (o.index?.asPercentile)
        values = values.map((v) => (n > 1 ? (v as number) / (n - 1) : 0));
      alias ??= "Row";
    } else return frame;
    const added = field(alias ?? "Calculation", fieldType, values);
    if (o.replaceFields)
      return {
        ...frame,
        fields: [...frame.fields.filter((f) => f.type === "time"), added],
      };
    return { ...frame, fields: [...frame.fields, added] };
  });
};

// ---- concatenate --------------------------------------------------------

const concatenate: Transformer = (frames, o = {}) => {
  const mode = o.frameNameMode ?? "field";
  const label = o.frameNameLabel ?? "frame";
  const n = Math.max(0, ...frames.map(frameLength));
  const fields: Field[] = [];
  for (const frame of frames) {
    const valueFields = frame.fields.filter((f) => f.type !== "time");
    for (const f of frame.fields) {
      const copy: Field = {
        ...f,
        config: { ...(f.config ?? {}) },
        values: [...f.values],
      };
      while (copy.values.length < n) copy.values.push(null);
      if (frame.name && mode === "field" && f.type !== "time")
        copy.config!.displayName =
          valueFields.length === 1
            ? frame.name
            : `${frame.name} ${name(f, frame)}`;
      if (frame.name && mode === "label")
        copy.labels = { ...(f.labels ?? {}), [label]: frame.name };
      fields.push(copy);
    }
  }
  return [
    {
      name: frames.length === 1 ? frames[0].name : undefined,
      refId: frames[0]?.refId,
      meta: { type: "table" },
      fields,
    },
  ];
};

// ---- config from query results ------------------------------------------

const handlers = [
  "min",
  "max",
  "unit",
  "decimals",
  "displayName",
  "noValue",
  "color",
  "links",
];

function applyHandler(config: Record<string, any>, key: string, value: any) {
  if (value === null || value === undefined) return;
  if (key === "min" || key === "max" || key === "decimals") {
    const n = toNumber(value);
    if (n !== null) config[key] = n;
  } else if (key === "color")
    config.color = { mode: "fixed", fixedColor: String(value) };
  else if (key.startsWith("threshold")) {
    const n = toNumber(value);
    if (n === null) return;
    const t = config.thresholds
      ? { ...config.thresholds, steps: [...config.thresholds.steps] }
      : {
          mode: "absolute",
          steps: [{ value: null, color: "green", name: "Base" }],
        };
    t.steps.push({ value: n, color: "red" });
    t.steps.sort(
      (a: any, b: any) => (a.value ?? -Infinity) - (b.value ?? -Infinity),
    );
    config.thresholds = t;
  } else if (key === "links")
    config.links = [{ title: String(value), url: String(value) }];
  else
    config[key] =
      key === "unit" || key === "displayName" || key === "noValue"
        ? String(value)
        : value;
}

const configFromData: Transformer = (frames, o = {}) => {
  const cfgFrame =
    frames.find((f) => f.refId === o.configRefId) ??
    (o.configRefId ? undefined : frames[0]);
  if (!cfgFrame) return frames;
  const rest = frames.filter((f) => f !== cfgFrame);
  const props: Record<string, any> = {};
  const mappingRows: { value?: any; text?: any; color?: any }[] = [];
  const maps: any[] = o.mappings ?? [];
  const n = frameLength(cfgFrame);
  for (const f of cfgFrame.fields) {
    const m = maps.find(
      (x) => x.fieldName === f.name || x.fieldName === name(f, cfgFrame),
    );
    const key: string | undefined =
      m?.handlerKey ??
      handlers.find((h) => h.toLowerCase() === f.name.toLowerCase()) ??
      (/^threshold/i.test(f.name) ? "threshold1" : undefined);
    if (!key || key === "__ignore") continue;
    if (key.startsWith("mappings.")) {
      const part = key.slice(9) as "value" | "text" | "color";
      for (let r = 0; r < n; r++) (mappingRows[r] ??= {})[part] = f.values[r];
      continue;
    }
    const reducer = m?.reducerId ?? "lastNotNull";
    props[key] = reduceValues(f.values, [reducer])[reducer];
  }
  const matcher = o.applyTo ?? { id: "numeric" };
  return rest.map((frame) => ({
    ...frame,
    fields: frame.fields.map((f) => {
      if (!fieldMatches(matcher, { field: f, frame, frames: rest })) return f;
      const config: Record<string, any> = { ...(f.config ?? {}) };
      for (const [k, v] of Object.entries(props)) applyHandler(config, k, v);
      if (mappingRows.length) {
        const options: Record<string, any> = {};
        for (const r of mappingRows)
          if (r.value !== undefined && r.value !== null)
            options[String(r.value)] = {
              text: r.text != null ? String(r.text) : undefined,
              color: r.color ?? undefined,
            };
        config.mappings = [
          ...(config.mappings ?? []),
          { type: "value", options },
        ];
      }
      return { ...f, config };
    }),
  }));
};

// ---- convert field type -------------------------------------------------

export function convertValues(
  values: any[],
  to: string,
  o: { dateFormat?: string } = {},
): any[] {
  switch (to) {
    case "number":
      return values.map((v) => (v instanceof Date ? v.getTime() : toNumber(v)));
    case "string":
      return values.map((v) =>
        v === null || v === undefined
          ? null
          : typeof v === "object"
            ? JSON.stringify(v)
            : String(v),
      );
    case "boolean":
      return values.map((v) =>
        v === null || v === undefined
          ? null
          : typeof v === "string"
            ? ["true", "1", "yes", "on"].includes(v.toLowerCase())
            : Boolean(v),
      );
    case "time":
      return values.map((v) => {
        if (v === null || v === undefined || v === "") return null;
        if (typeof v === "number") return v;
        if (/^\d+$/.test(String(v))) return Number(v);
        const t = Date.parse(String(v));
        return Number.isNaN(t) ? null : t;
      });
    case "other":
      return values.map((v) => {
        if (typeof v !== "string") return v;
        try {
          return JSON.parse(v);
        } catch {
          return v;
        }
      });
  }
  return values;
}

const convertFieldType: Transformer = (frames, o = {}) =>
  frames.map((frame) => ({
    ...frame,
    fields: frame.fields.map((f) => {
      const c = (o.conversions ?? []).find(
        (x: any) =>
          x.targetField === f.name || x.targetField === name(f, frame, frames),
      );
      if (!c?.destinationType) return f;
      const to = c.destinationType === "enum" ? "string" : c.destinationType;
      return {
        ...f,
        type: to as FieldType,
        values: convertValues(f.values, to, c),
      };
    }),
  }));

// ---- extract fields -----------------------------------------------------

function parseKvp(s: string): Record<string, any> {
  const out: Record<string, any> = {};
  const re = /([\w.\-]+)\s*[=:]\s*("((?:[^"\\]|\\.)*)"|'([^']*)'|[^\s,;&]*)/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(s))) out[m[1]] = m[3] ?? m[4] ?? m[2];
  return out;
}

function getPath(obj: any, path: string): any {
  const parts = path
    .replace(/^\$\.?/, "")
    .replace(/\[(\d+)\]/g, ".$1")
    .replace(/\[["']([^"']+)["']\]/g, ".$1")
    .split(".")
    .filter(Boolean);
  let v = obj;
  for (const p of parts) {
    if (v === null || v === undefined) return undefined;
    v = v[p];
  }
  return v;
}

const extractFields: Transformer = (frames, o = {}) =>
  frames.map((frame) => {
    const src =
      findField(frame, o.source, frames) ??
      frame.fields.find((f) => f.type === "string" || f.type === "other");
    if (!src) return frame;
    const n = frameLength(frame);
    const rows: Record<string, any>[] = [];
    const format = o.format ?? "auto";
    const re = format === "regexp" ? regexFrom(o.regExp) : null;
    for (let r = 0; r < n; r++) {
      const v = src.values[r];
      let obj: Record<string, any> = {};
      if (v && typeof v === "object") obj = v;
      else if (typeof v === "string") {
        if (format === "json" || (format === "auto" && /^\s*[{[]/.test(v))) {
          try {
            const p = JSON.parse(v);
            obj = p && typeof p === "object" ? p : {};
          } catch {
            obj = {};
          }
        } else if (format === "regexp") {
          const m = re?.exec(v);
          if (m)
            obj = m.groups
              ? { ...m.groups }
              : Object.fromEntries(
                  m.slice(1).map((x, i) => [String(i + 1), x]),
                );
        } else obj = parseKvp(v);
      }
      if (format === "json" && o.jsonPaths?.length) {
        const picked: Record<string, any> = {};
        for (const jp of o.jsonPaths)
          if (jp?.path) picked[jp.alias || jp.path] = getPath(obj, jp.path);
        obj = picked;
      }
      rows.push(obj);
    }
    const keys: string[] = [];
    for (const r of rows)
      for (const k of Object.keys(r)) if (!keys.includes(k)) keys.push(k);
    const added = keys.map((k) => {
      const values = rows.map((r) =>
        r[k] === undefined
          ? null
          : r[k] !== null && typeof r[k] === "object"
            ? r[k]
            : r[k],
      );
      let type = guessFieldType(values);
      // Numbers written as text stay numbers when every value parses.
      if (
        type === "string" &&
        values.every(
          (v) =>
            v === null ||
            (typeof v === "string" &&
              v.trim() !== "" &&
              !Number.isNaN(Number(v))),
        )
      ) {
        type = "number";
        return field(k, type, values.map(toNumber));
      }
      return field(k, type, values);
    });
    let fields = o.replace ? [] : [...frame.fields];
    if (o.replace && o.keepTime)
      fields = frame.fields.filter((f) => f.type === "time");
    // Extracted fields replace existing ones of the same name.
    fields = fields.filter((f) => !keys.includes(f.name) || f === src);
    return { ...frame, fields: [...fields, ...added] };
  });

// ---- filters ------------------------------------------------------------

function namesMatcher(
  spec: any,
  vars?: TransformContext["vars"],
): ((n: string) => boolean) | null {
  if (!spec) return null;
  const names: string[] = [...(spec.names ?? [])];
  if (spec.variable && vars) {
    const v = vars[String(spec.variable).replace(/^\$/, "")];
    if (v) names.push(...(Array.isArray(v) ? v : [v]));
  }
  const re = spec.pattern ? regexFrom(spec.pattern) : null;
  if (!names.length && !re) return null;
  return (n) => names.includes(n) || (!!re && re.test(n));
}

const filterFieldsByName: Transformer = (frames, o = {}, ctx) => {
  const inc = namesMatcher(o.include, ctx.vars),
    exc = namesMatcher(o.exclude, ctx.vars);
  return frames.map((frame) => ({
    ...frame,
    fields: frame.fields.filter((f) => {
      const n = name(f, frame, frames);
      if (inc && !inc(n) && !inc(f.name)) return false;
      if (exc && (exc(n) || exc(f.name))) return false;
      return true;
    }),
  }));
};

function valueMatcher(cfg: any): (v: any) => boolean {
  const id = cfg?.id ?? "isNotNull";
  const opt = cfg?.options ?? {};
  const num = (v: any) => toNumber(v);
  switch (id) {
    case "greater":
      return (v) => (num(v) ?? -Infinity) > Number(opt.value);
    case "greaterOrEqual":
      return (v) => (num(v) ?? -Infinity) >= Number(opt.value);
    case "lower":
      return (v) => num(v) !== null && (num(v) as number) < Number(opt.value);
    case "lowerOrEqual":
      return (v) => num(v) !== null && (num(v) as number) <= Number(opt.value);
    case "equal":
      return (v) => v == opt.value; // eslint-disable-line eqeqeq
    case "notEqual":
      return (v) => v != opt.value; // eslint-disable-line eqeqeq
    case "isNull":
      return (v) => v === null || v === undefined;
    case "isNotNull":
      return (v) => v !== null && v !== undefined;
    case "range":
      return (v) => {
        const x = num(v);
        return x !== null && x >= Number(opt.from) && x <= Number(opt.to);
      };
    case "regex": {
      const re = regexFrom(String(opt.value ?? ""));
      return (v) => !!re && v !== null && v !== undefined && re.test(String(v));
    }
    case "substring":
      return (v) =>
        v !== null &&
        v !== undefined &&
        String(v).includes(String(opt.value ?? ""));
  }
  return () => true;
}

const filterByValue: Transformer = (frames, o = {}) => {
  const filters: any[] = o.filters ?? [];
  if (!filters.length) return frames;
  const include = (o.type ?? "include") === "include";
  const all = o.match === "all";
  return frames.map((frame) => {
    const tests = filters
      .map((flt) => ({
        f: findField(frame, flt.fieldName, frames),
        m: valueMatcher(flt.config),
      }))
      .filter((t) => t.f);
    if (!tests.length) return frame;
    const keep: number[] = [];
    for (let r = 0; r < frameLength(frame); r++) {
      const hits = tests.map((t) => t.m(t.f!.values[r]));
      const match = all ? hits.every(Boolean) : hits.some(Boolean);
      if (match === include) keep.push(r);
    }
    return pickRows(frame, keep);
  });
};

export function refIdMatcher(
  include: string | undefined,
): (refId?: string) => boolean {
  if (!include) return () => true;
  const re = /^\/.*\/[gimsuy]*$/.test(include) ? regexFrom(include) : null;
  if (re) return (r) => re.test(r ?? "");
  const list = include.split("|").map((s) => s.trim());
  return (r) => list.includes(r ?? "");
}

const filterByRefId: Transformer = (frames, o = {}) => {
  const m = refIdMatcher(o.include);
  return frames.filter((f) => m(f.refId));
};

// ---- format time --------------------------------------------------------

const MONTHS = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
];
const DAYS = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

function zoned(ms: number, tz?: string) {
  const d = new Date(ms);
  if (!tz || tz === "browser")
    return {
      y: d.getFullYear(),
      M: d.getMonth(),
      D: d.getDate(),
      h: d.getHours(),
      m: d.getMinutes(),
      s: d.getSeconds(),
      ms: d.getMilliseconds(),
      wd: d.getDay(),
      off: -d.getTimezoneOffset(),
    };
  if (tz.toLowerCase() === "utc")
    return {
      y: d.getUTCFullYear(),
      M: d.getUTCMonth(),
      D: d.getUTCDate(),
      h: d.getUTCHours(),
      m: d.getUTCMinutes(),
      s: d.getUTCSeconds(),
      ms: d.getUTCMilliseconds(),
      wd: d.getUTCDay(),
      off: 0,
    };
  try {
    const p = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      hourCycle: "h23",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      second: "numeric",
      weekday: "short",
    }).formatToParts(d);
    const g = (t: string) => p.find((x) => x.type === t)?.value ?? "0";
    const y = +g("year"),
      M = +g("month") - 1,
      D = +g("day"),
      h = +g("hour") % 24,
      m = +g("minute"),
      s = +g("second");
    const off = Math.round(
      (Date.UTC(y, M, D, h, m, s) - (ms - d.getUTCMilliseconds())) / 60000,
    );
    return {
      y,
      M,
      D,
      h,
      m,
      s,
      ms: d.getUTCMilliseconds(),
      wd: ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"].indexOf(
        g("weekday"),
      ),
      off,
    };
  } catch {
    return zoned(ms);
  }
}

// formatDate supports the common moment.js tokens Grafana dashboards use.
export function formatDate(ms: number, format: string, tz?: string): string {
  const z = zoned(ms, tz);
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  const off = `${z.off >= 0 ? "+" : "-"}${p(Math.floor(Math.abs(z.off) / 60))}:${p(Math.abs(z.off) % 60)}`;
  const tokens: Record<string, () => string> = {
    YYYY: () => String(z.y),
    YY: () => p(z.y % 100),
    MMMM: () => MONTHS[z.M],
    MMM: () => MONTHS[z.M].slice(0, 3),
    MM: () => p(z.M + 1),
    M: () => String(z.M + 1),
    DD: () => p(z.D),
    D: () => String(z.D),
    dddd: () => DAYS[z.wd],
    ddd: () => DAYS[z.wd].slice(0, 3),
    HH: () => p(z.h),
    H: () => String(z.h),
    hh: () => p(z.h % 12 || 12),
    h: () => String(z.h % 12 || 12),
    mm: () => p(z.m),
    m: () => String(z.m),
    ss: () => p(z.s),
    s: () => String(z.s),
    SSS: () => p(z.ms, 3),
    A: () => (z.h < 12 ? "AM" : "PM"),
    a: () => (z.h < 12 ? "am" : "pm"),
    Z: () => off,
    ZZ: () => off.replace(":", ""),
    X: () => String(Math.floor(ms / 1000)),
    x: () => String(ms),
  };
  return format.replace(
    /\[([^\]]*)\]|YYYY|YY|MMMM|MMM|MM|M|DD|D|dddd|ddd|HH|H|hh|h|mm|m|ss|s|SSS|A|a|ZZ|Z|X|x/g,
    (t, lit) => (lit !== undefined ? lit : tokens[t]()),
  );
}

const formatTime: Transformer = (frames, o = {}, ctx) =>
  frames.map((frame) => ({
    ...frame,
    fields: frame.fields.map((f) => {
      if (
        f.type !== "time" ||
        (o.timeField &&
          f.name !== o.timeField &&
          name(f, frame, frames) !== o.timeField)
      )
        return f;
      const tz =
        o.useTimezone === false ? undefined : (o.timezone ?? ctx.timeZone);
      return {
        ...f,
        type: "string" as FieldType,
        values: f.values.map((v) =>
          typeof v === "number"
            ? formatDate(v, o.outputFormat || "YYYY-MM-DD HH:mm:ss", tz)
            : v,
        ),
      };
    }),
  }));

// ---- group by -----------------------------------------------------------

const keyOf = (vals: any[]) => JSON.stringify(vals);

const groupBy: Transformer = (frames, o = {}) => {
  const spec: Record<string, { operation?: string; aggregations?: string[] }> =
    o.fields ?? {};
  return frames.map((frame) => {
    const groupFields = frame.fields.filter((f) => {
      const s = spec[name(f, frame, frames)] ?? spec[f.name];
      return s?.operation === "groupby";
    });
    if (!groupFields.length) return frame;
    const aggFields = frame.fields.filter((f) => {
      const s = spec[name(f, frame, frames)] ?? spec[f.name];
      return s?.operation === "aggregate" && s.aggregations?.length;
    });
    const groups = new Map<string, number[]>();
    for (let r = 0; r < frameLength(frame); r++) {
      const k = keyOf(groupFields.map((f) => f.values[r]));
      const g = groups.get(k);
      if (g) g.push(r);
      else groups.set(k, [r]);
    }
    const rowsets = [...groups.values()];
    const out: Field[] = groupFields.map((f) => ({
      ...f,
      values: rowsets.map((rs) => f.values[rs[0]]),
    }));
    for (const f of aggFields) {
      const s = spec[name(f, frame, frames)] ?? spec[f.name];
      for (const calc of s.aggregations!) {
        const values = rowsets.map(
          (rs) =>
            reduceValues(
              rs.map((r) => f.values[r]),
              [calc],
            )[calc],
        );
        const type: FieldType = [
          "count",
          "distinctCount",
          "changeCount",
        ].includes(calc)
          ? "number"
          : ["first", "last", "firstNotNull", "lastNotNull"].includes(calc)
            ? f.type
            : "number";
        out.push({
          name: `${name(f, frame, frames)} (${calc})`,
          type,
          values,
          config: {
            ...(f.config ?? {}),
            displayName: undefined,
            displayNameFromDS: undefined,
          },
        });
      }
    }
    return { ...frame, fields: out };
  });
};

// ---- grouping to matrix -------------------------------------------------

const groupingToMatrix: Transformer = (frames, o = {}) =>
  frames.map((frame) => {
    const col = findField(frame, o.columnField ?? "Time", frames),
      row = findField(frame, o.rowField ?? "Value", frames),
      val = findField(frame, o.valueField ?? "Value", frames);
    if (!col || !row || !val) return frame;
    const empty =
      o.emptyValue === "zero" ? 0 : o.emptyValue === "empty" ? "" : null;
    const cols: any[] = [],
      rowsV: any[] = [];
    const cell = new Map<string, any>();
    for (let r = 0; r < frameLength(frame); r++) {
      const c = col.values[r],
        w = row.values[r];
      if (!cols.some((x) => x === c)) cols.push(c);
      if (!rowsV.some((x) => x === w)) rowsV.push(w);
      cell.set(keyOf([w, c]), val.values[r]);
    }
    const fields: Field[] = [
      {
        name: `${name(row, frame)}\\${name(col, frame)}`,
        type: row.type,
        values: rowsV,
      },
      ...cols.map((c) => ({
        name: String(c),
        type: val.type,
        config: val.config
          ? { ...val.config, displayName: undefined }
          : undefined,
        values: rowsV.map((w) =>
          cell.has(keyOf([w, c])) ? cell.get(keyOf([w, c])) : empty,
        ),
      })),
    ];
    return {
      name: frame.name,
      refId: frame.refId,
      meta: { type: "table" },
      fields,
    };
  });

// ---- histogram ----------------------------------------------------------

export function niceBucketSize(range: number, count: number): number {
  if (!(range > 0)) return 1;
  const raw = range / count;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const nice = [1, 2, 2.5, 5, 10].find((m) => m * mag >= raw)! * mag;
  return nice;
}

const histogram: Transformer = (frames, o = {}) => {
  const series: { name: string; values: number[]; config?: any }[] = [];
  for (const frame of frames)
    for (const f of frame.fields)
      if (
        f.type === "number" &&
        !(o.fields && !(o.fields as string[]).includes(f.name))
      )
        series.push({
          name: name(f, frame, frames),
          values: f.values.filter(
            (v): v is number => typeof v === "number" && Number.isFinite(v),
          ),
          config: f.config,
        });
  const all = series.flatMap((s) => s.values);
  if (!all.length)
    return [
      {
        name: "Histogram",
        meta: { type: "table" },
        fields: [
          field("xMin", "number", []),
          field("xMax", "number", []),
          field("count", "number", []),
        ],
      },
    ];
  let min = Infinity,
    max = -Infinity;
  for (const v of all) {
    if (v < min) min = v;
    if (v > max) max = v;
  }
  const size =
    o.bucketSize > 0
      ? Number(o.bucketSize)
      : niceBucketSize(
          max - min,
          o.bucketCount > 0 ? Number(o.bucketCount) : 30,
        );
  const offset = Number(o.bucketOffset ?? 0) % size;
  const first = Math.floor((min - offset) / size) * size + offset;
  const nb = Math.max(1, Math.floor((max - first) / size) + 1);
  const xMin = [...Array(nb).keys()].map((i) => first + i * size);
  const count = (vals: number[]) => {
    const c = new Array(nb).fill(0);
    for (const v of vals) c[Math.min(nb - 1, Math.floor((v - first) / size))]++;
    return c;
  };
  const counts = o.combine
    ? [{ name: "count", values: count(all), config: series[0]?.config }]
    : series.map((s) => ({
        name: s.name,
        values: count(s.values),
        config: s.config,
      }));
  return [
    {
      name: "Histogram",
      meta: { type: "table", custom: { bucketSize: size } },
      fields: [
        field("xMin", "number", xMin, {
          config: { unit: series[0]?.config?.unit },
        }),
        field(
          "xMax",
          "number",
          xMin.map((x) => x + size),
          { config: { unit: series[0]?.config?.unit } },
        ),
        ...counts.map((c) =>
          field(c.name, "number", c.values, { config: { unit: "short" } }),
        ),
      ],
    },
  ];
};

// ---- join ---------------------------------------------------------------

const joinByField: Transformer = (frames, o = {}) => {
  const mode: JoinMode =
    o.mode === "inner"
      ? "inner"
      : o.mode === "outerTabular"
        ? "outerTabular"
        : "outer";
  const j = joinFrames(frames, { byField: o.byField || undefined, mode });
  return j ? [j] : frames;
};

// ---- labels to fields ---------------------------------------------------

const labelsToFields: Transformer = (frames, o = {}) => {
  const keep: string[] | undefined = o.keepLabels?.length
    ? o.keepLabels
    : undefined;
  if (o.mode === "rows") {
    return frames.map((frame) => {
      const labels: [string, string][] = [];
      for (const f of frame.fields)
        for (const [k, v] of Object.entries(f.labels ?? {}))
          if (
            (!keep || keep.includes(k)) &&
            !labels.some(([a, b]) => a === k && b === v)
          )
            labels.push([k, v]);
      return {
        name: frame.name,
        refId: frame.refId,
        meta: { type: "table" },
        fields: [
          field(
            "label",
            "string",
            labels.map((l) => l[0]),
          ),
          field(
            "value",
            "string",
            labels.map((l) => l[1]),
          ),
        ],
      };
    });
  }
  return frames.map((frame) => {
    const n = frameLength(frame);
    const out: Field[] = [];
    const added = new Set<string>();
    const labelFields: Field[] = [];
    for (const f of frame.fields) {
      if (!f.labels || !Object.keys(f.labels).length) {
        out.push(f);
        continue;
      }
      for (const [k, v] of Object.entries(f.labels)) {
        if (keep && !keep.includes(k)) continue;
        if (o.valueLabel === k) continue;
        if (added.has(k)) continue;
        added.add(k);
        labelFields.push(field(k, "string", new Array(n).fill(v)));
      }
      const config = { ...(f.config ?? {}) };
      delete config.displayNameFromDS;
      const renamed =
        o.valueLabel && f.labels[o.valueLabel] !== undefined
          ? f.labels[o.valueLabel]
          : f.name;
      out.push({ ...f, name: renamed, labels: undefined, config });
    }
    // Label columns go after the time field, as in Grafana.
    const ti = out.findIndex((f) => f.type === "time");
    out.splice(ti + 1, 0, ...labelFields);
    return { ...frame, fields: out };
  });
};

// ---- limit --------------------------------------------------------------

const limit: Transformer = (frames, o = {}) => {
  const n = Number(o.limitField ?? 10);
  if (!Number.isFinite(n)) return frames;
  return frames.map((frame) => {
    const len = frameLength(frame);
    const rows =
      n >= 0
        ? [...Array(Math.min(n, len)).keys()]
        : [...Array(Math.min(-n, len)).keys()].map(
            (i) => len - Math.min(-n, len) + i,
          );
    return pickRows(frame, rows);
  });
};

// ---- merge --------------------------------------------------------------

const merge: Transformer = (frames) => {
  const usable = frames.filter((f) => f.fields.length);
  if (usable.length <= 1) return frames;
  // Labels become columns; then fields are aligned by name.
  const tables = labelsToFields(usable, {}, {});
  const cols: { name: string; type: FieldType; config?: any }[] = [];
  for (const t of tables)
    for (const f of t.fields) {
      const n = f.type === "time" ? f.name : f.name;
      if (!cols.some((c) => c.name === n))
        cols.push({ name: n, type: f.type, config: f.config });
    }
  const rowsOut: any[][] = [];
  const isKey = cols.map((c) => c.type !== "number");
  const index = new Map<string, number[]>();
  for (const t of tables) {
    const idx = cols.map((c) => t.fields.findIndex((f) => f.name === c.name));
    for (let r = 0; r < frameLength(t); r++) {
      const row = idx.map((i) =>
        i >= 0 ? (t.fields[i].values[r] ?? null) : null,
      );
      const k = keyOf(row.map((v, i) => (isKey[i] ? v : 0)));
      // Rows with the same keys combine when their values do not clash.
      const candidates = index.get(k) ?? [];
      const target = candidates.find((ri) =>
        rowsOut[ri].every(
          (v, i) => isKey[i] || v === null || row[i] === null || v === row[i],
        ),
      );
      if (target !== undefined)
        rowsOut[target] = rowsOut[target].map((v, i) => v ?? row[i]);
      else {
        rowsOut.push(row);
        index.set(k, [...candidates, rowsOut.length - 1]);
      }
    }
  }
  const timeIdx = cols.findIndex((c) => c.type === "time");
  if (timeIdx >= 0)
    rowsOut.sort((a, b) => (a[timeIdx] ?? 0) - (b[timeIdx] ?? 0));
  return [
    {
      refId: usable[0].refId,
      meta: { type: "table" },
      fields: cols.map((c, i) => ({
        name: c.name,
        type: c.type,
        config: c.config,
        values: rowsOut.map((r) => r[i]),
      })),
    },
  ];
};

// ---- organize -----------------------------------------------------------

const organize: Transformer = (frames, o = {}) => {
  const exclude: Record<string, boolean> = o.excludeByName ?? {};
  const include: Record<string, boolean> | undefined =
    o.includeByName && Object.keys(o.includeByName).length
      ? o.includeByName
      : undefined;
  const order: Record<string, number> = o.indexByName ?? {};
  const rename: Record<string, string> = o.renameByName ?? {};
  return frames.map((frame) => {
    const named = frame.fields.map((f) => ({ f, n: name(f, frame, frames) }));
    const kept = named.filter(
      ({ f, n }) =>
        !(exclude[n] || exclude[f.name]) &&
        (!include || include[n] || include[f.name]),
    );
    const pos = (x: { f: Field; n: string }, i: number) =>
      order[x.n] ?? order[x.f.name] ?? 1000 + i;
    const ordered = kept
      .map((x, i) => ({ ...x, p: pos(x, i) }))
      .sort((a, b) => a.p - b.p);
    return {
      ...frame,
      fields: ordered.map(({ f, n }) => {
        const to = rename[n] ?? rename[f.name];
        return to
          ? { ...f, config: { ...(f.config ?? {}), displayName: to } }
          : f;
      }),
    };
  });
};

// ---- partition by values ------------------------------------------------

const partitionByValues: Transformer = (frames, o = {}) => {
  const names: string[] = o.fields ?? [];
  if (!names.length) return frames;
  const asLabels = o.naming?.asLabels !== false;
  const out: Frame[] = [];
  for (const frame of frames) {
    const parts = names
      .map((n) => findField(frame, n, frames))
      .filter((f): f is Field => !!f);
    if (!parts.length) {
      out.push(frame);
      continue;
    }
    const groups = new Map<string, number[]>();
    for (let r = 0; r < frameLength(frame); r++) {
      const k = keyOf(parts.map((f) => f.values[r]));
      const g = groups.get(k);
      if (g) g.push(r);
      else groups.set(k, [r]);
    }
    for (const rows of groups.values()) {
      const vals = parts.map((f) => f.values[rows[0]]);
      const labels: Record<string, string> = {};
      parts.forEach((f, i) => (labels[f.name] = String(vals[i])));
      const sub = pickRows(frame, rows);
      sub.fields = sub.fields
        .filter((f) => o.keepFields || !parts.some((p) => p.name === f.name))
        .map((f) =>
          asLabels && f.type !== "time" && !parts.some((p) => p.name === f.name)
            ? { ...f, labels: { ...(f.labels ?? {}), ...labels } }
            : f,
        );
      sub.name = vals.map(String).join(" ");
      out.push(sub);
    }
  }
  return out;
};

// ---- reduce -------------------------------------------------------------

const reduce: Transformer = (frames, o = {}) => {
  const calcs: string[] = o.reducers?.length ? o.reducers : ["lastNotNull"];
  if (o.mode === "reduceFields") {
    return frames.map((frame) => ({
      ...frame,
      fields: frame.fields.flatMap((f) => {
        if (f.type === "time")
          return o.includeTimeField
            ? [
                {
                  ...f,
                  values: [reduceValues(f.values, ["lastNotNull"]).lastNotNull],
                },
              ]
            : [];
        if (f.type !== "number") return [];
        const r = reduceValues(f.values, calcs);
        return calcs.map((c) => ({
          ...f,
          name: calcs.length > 1 ? `${f.name} ${reducerName(c)}` : f.name,
          config:
            calcs.length > 1
              ? {
                  ...(f.config ?? {}),
                  displayName: undefined,
                  displayNameFromDS: undefined,
                }
              : f.config,
          values: [r[c]],
        }));
      }),
    }));
  }
  // Series to rows: one row per number field.
  const rowsN: {
    label: string;
    labels?: Record<string, string>;
    r: Record<string, any>;
    config?: any;
  }[] = [];
  for (const frame of frames)
    for (const f of frame.fields) {
      if (f.type !== "number" && !(o.includeTimeField && f.type === "time"))
        continue;
      rowsN.push({
        label: name(f, frame, frames),
        labels: f.labels,
        r: reduceValues(f.values, calcs),
        config: f.config,
      });
    }
  const fields: Field[] = [];
  if (o.labelsToFields) {
    const keys: string[] = [];
    for (const r of rowsN)
      for (const k of Object.keys(r.labels ?? {}))
        if (!keys.includes(k)) keys.push(k);
    if (!keys.length)
      fields.push(
        field(
          "Field",
          "string",
          rowsN.map((r) => r.label),
        ),
      );
    for (const k of keys)
      fields.push(
        field(
          k,
          "string",
          rowsN.map((r) => r.labels?.[k] ?? null),
        ),
      );
  } else
    fields.push(
      field(
        "Field",
        "string",
        rowsN.map((r) => r.label),
      ),
    );
  const unitConfig = rowsN.every(
    (r) => r.config?.unit === rowsN[0]?.config?.unit,
  )
    ? { unit: rowsN[0]?.config?.unit, decimals: rowsN[0]?.config?.decimals }
    : {};
  for (const c of calcs) {
    const values = rowsN.map((r) => r.r[c]);
    fields.push(
      field(
        reducerName(c),
        ["allIsNull", "allIsZero"].includes(c) ? "boolean" : "number",
        values,
        {
          config: ["count", "distinctCount", "changeCount"].includes(c)
            ? {}
            : { ...unitConfig },
        },
      ),
    );
  }
  return [{ refId: frames[0]?.refId, meta: { type: "table" }, fields }];
};

// ---- rename by regex ----------------------------------------------------

const renameByRegex: Transformer = (frames, o = {}) => {
  const re = regexFrom(o.regex);
  if (!re) return frames;
  return frames.map((frame) => ({
    ...frame,
    fields: frame.fields.map((f) => {
      const n = name(f, frame, frames);
      if (!re.test(n)) return f;
      re.lastIndex = 0;
      return {
        ...f,
        config: {
          ...(f.config ?? {}),
          displayName: n.replace(re, o.renamePattern ?? ""),
        },
      };
    }),
  }));
};

// ---- rows to fields -----------------------------------------------------

const rowsToFields: Transformer = (frames, o = {}) =>
  frames.map((frame) => {
    const maps: any[] = o.mappings ?? [];
    const keyFor = (f: Field) =>
      maps.find((m) => m.fieldName === f.name || m.fieldName === name(f, frame))
        ?.handlerKey;
    const nameField =
      frame.fields.find((f) => keyFor(f) === "field.name") ??
      frame.fields.find((f) => f.type === "string" && !keyFor(f));
    const valueField =
      frame.fields.find((f) => keyFor(f) === "field.value") ??
      frame.fields.find(
        (f) => f.type === "number" && !keyFor(f) && f !== nameField,
      );
    if (!nameField || !valueField) return frame;
    const others = frame.fields.filter(
      (f) => f !== nameField && f !== valueField,
    );
    const fields: Field[] = [];
    for (let r = 0; r < frameLength(frame); r++) {
      const config: Record<string, any> = { ...(valueField.config ?? {}) };
      const labels: Record<string, string> = {};
      for (const f of others) {
        const key =
          keyFor(f) ??
          handlers.find((h) => h.toLowerCase() === f.name.toLowerCase());
        if (key === "__ignore") continue;
        if (key) applyHandler(config, key, f.values[r]);
        else if (f.values[r] !== null && f.values[r] !== undefined)
          labels[f.name] = String(f.values[r]);
      }
      const v = valueField.values[r];
      fields.push({
        name: String(nameField.values[r]),
        type: valueField.type,
        config,
        labels: Object.keys(labels).length ? labels : undefined,
        values: [v],
      });
    }
    return {
      name: frame.name,
      refId: frame.refId,
      meta: { type: "table" },
      fields,
    };
  });

// ---- series to rows -----------------------------------------------------

const seriesToRows: Transformer = (frames) => {
  const rowsN: { t: number; metric: string; v: any }[] = [];
  let config: any;
  for (const frame of frames) {
    const t = frame.fields.find((f) => f.type === "time");
    if (!t) continue;
    for (const f of frame.fields) {
      if (f.type !== "number") continue;
      config ??= f.config;
      const m = name(f, frame, frames);
      for (let r = 0; r < f.values.length; r++)
        rowsN.push({ t: t.values[r], metric: m, v: f.values[r] });
    }
  }
  if (!rowsN.length) return frames;
  rowsN.sort((a, b) => b.t - a.t);
  return [
    {
      refId: frames[0]?.refId,
      meta: { type: "table" },
      fields: [
        field(
          "Time",
          "time",
          rowsN.map((r) => r.t),
        ),
        field(
          "Metric",
          "string",
          rowsN.map((r) => r.metric),
        ),
        field(
          "Value",
          "number",
          rowsN.map((r) => r.v),
          { config },
        ),
      ],
    },
  ];
};

// ---- sort by ------------------------------------------------------------

function compare(a: any, b: any): number {
  if (a === b) return 0;
  if (a === null || a === undefined) return 1;
  if (b === null || b === undefined) return -1;
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b), undefined, { numeric: true });
}

const sortBy: Transformer = (frames, o = {}) => {
  const sort: { field?: string; desc?: boolean }[] = o.sort ?? [];
  if (!sort.length || !sort[0].field) return frames;
  return frames.map((frame) => {
    const keys = sort
      .map((s) => ({ f: findField(frame, s.field, frames), desc: !!s.desc }))
      .filter((k) => k.f);
    if (!keys.length) return frame;
    const rows = [...Array(frameLength(frame)).keys()];
    rows.sort((x, y) => {
      for (const k of keys) {
        const va = k.f!.values[x],
          vb = k.f!.values[y];
        // Nulls stay last in either direction.
        if (va == null && vb != null) return 1;
        if (vb == null && va != null) return -1;
        const c = compare(va, vb);
        if (c) return k.desc ? -c : c;
      }
      return x - y;
    });
    return pickRows(frame, rows);
  });
};

// ---- time series to table -----------------------------------------------

const timeSeriesTable: Transformer = (frames, o = {}) => {
  const byRef = new Map<string, Frame[]>();
  const rest: Frame[] = [];
  for (const f of frames) {
    if (
      !f.fields.some((x) => x.type === "time") ||
      !f.fields.some((x) => x.type === "number")
    ) {
      rest.push(f);
      continue;
    }
    const k = f.refId ?? "A";
    byRef.set(k, [...(byRef.get(k) ?? []), f]);
  }
  const out: Frame[] = [];
  for (const [refId, group] of byRef) {
    const stat = o[refId]?.stat ?? "lastNotNull";
    const labelKeys: string[] = [];
    const rowsN: {
      labels: Record<string, string>;
      trend: Frame;
      stat: any;
      config?: any;
      name: string;
    }[] = [];
    for (const frame of group) {
      const t = frame.fields.find((x) => x.type === "time")!;
      for (const f of frame.fields) {
        if (f.type !== "number") continue;
        for (const k of Object.keys(f.labels ?? {}))
          if (!labelKeys.includes(k)) labelKeys.push(k);
        rowsN.push({
          labels: f.labels ?? {},
          name: name(f, frame, group),
          trend: { fields: [{ ...t }, { ...f }] },
          stat: reduceValues(f.values, [stat])[stat],
          config: f.config,
        });
      }
    }
    const fields: Field[] = labelKeys.length
      ? labelKeys.map((k) =>
          field(
            k,
            "string",
            rowsN.map((r) => r.labels[k] ?? null),
          ),
        )
      : [
          field(
            "Series",
            "string",
            rowsN.map((r) => r.name),
          ),
        ];
    fields.push(
      field(
        `Trend #${refId}`,
        "other",
        rowsN.map((r) => r.trend),
        {
          config: {
            ...(rowsN[0]?.config ?? {}),
            custom: { cellOptions: { type: "sparkline" } },
          },
        },
      ),
    );
    fields.push(
      field(
        `${reducerName(stat)} #${refId}`,
        "number",
        rowsN.map((r) => r.stat),
        { config: { unit: rowsN[0]?.config?.unit } },
      ),
    );
    out.push({ refId, meta: { type: "table" }, fields });
  }
  return [...out, ...rest];
};

// ---- format string ------------------------------------------------------

const words = (s: string) =>
  s
    .replace(/([a-z])([A-Z])/g, "$1 $2")
    .split(/[\s_\-]+/)
    .filter(Boolean);
const cap = (w: string) => w.charAt(0).toUpperCase() + w.slice(1).toLowerCase();

export function formatStringValue(
  s: string,
  format: string,
  start = 0,
  end?: number,
): string {
  switch (format) {
    case "Upper Case":
      return s.toUpperCase();
    case "Lower Case":
      return s.toLowerCase();
    case "Sentence Case":
      return s.charAt(0).toUpperCase() + s.slice(1).toLowerCase();
    case "Title Case":
      return s.split(" ").map(cap).join(" ");
    case "Pascal Case":
      return words(s).map(cap).join("");
    case "Camel Case": {
      const w = words(s).map(cap).join("");
      return w.charAt(0).toLowerCase() + w.slice(1);
    }
    case "Snake Case":
      return words(s)
        .map((w) => w.toLowerCase())
        .join("_");
    case "Kebab Case":
      return words(s)
        .map((w) => w.toLowerCase())
        .join("-");
    case "Trim":
      return s.trim();
    case "Substring":
      return s.substring(start, end);
  }
  return s;
}

const formatString: Transformer = (frames, o = {}) =>
  frames.map((frame) => ({
    ...frame,
    fields: frame.fields.map((f) => {
      if (
        f.type !== "string" ||
        (o.stringField &&
          f.name !== o.stringField &&
          name(f, frame, frames) !== o.stringField)
      )
        return f;
      return {
        ...f,
        values: f.values.map((v) =>
          typeof v === "string"
            ? formatStringValue(
                v,
                o.outputFormat,
                o.substringStart ?? 0,
                o.substringEnd,
              )
            : v,
        ),
      };
    }),
  }));

// ---- registry -----------------------------------------------------------

export const transformers: Record<
  string,
  { name: string; description: string; fn: Transformer }
> = {
  calculateField: {
    name: "Add field from calculation",
    description: "Use the row values to calculate a new field",
    fn: calculateField,
  },
  concatenate: {
    name: "Concatenate fields",
    description: "Combine all fields into a single frame",
    fn: concatenate,
  },
  configFromData: {
    name: "Config from query results",
    description: "Set unit, min, max, thresholds and more from another query",
    fn: configFromData,
  },
  convertFieldType: {
    name: "Convert field type",
    description: "Convert a field to a number, string, time or boolean",
    fn: convertFieldType,
  },
  extractFields: {
    name: "Extract fields",
    description: "Parse JSON, key=value or a regular expression into fields",
    fn: extractFields,
  },
  filterFieldsByName: {
    name: "Filter fields by name",
    description: "Keep or remove fields by name or pattern",
    fn: filterFieldsByName,
  },
  filterByValue: {
    name: "Filter data by values",
    description: "Keep or remove rows by conditions on fields",
    fn: filterByValue,
  },
  filterByRefId: {
    name: "Filter data by query",
    description: "Keep the results of some queries only",
    fn: filterByRefId,
  },
  formatTime: {
    name: "Format time",
    description: "Write a time field as text with a format",
    fn: formatTime,
  },
  groupBy: {
    name: "Group by",
    description: "Group rows by field values and calculate each group",
    fn: groupBy,
  },
  groupingToMatrix: {
    name: "Grouping to matrix",
    description: "Pivot rows into a matrix of rows and columns",
    fn: groupingToMatrix,
  },
  histogram: {
    name: "Histogram",
    description: "Count values in buckets",
    fn: histogram,
  },
  joinByField: {
    name: "Join by field",
    description: "Join frames on a field (outer, inner, outer tabular)",
    fn: joinByField,
  },
  labelsToFields: {
    name: "Labels to fields",
    description: "Turn labels into columns or rows",
    fn: labelsToFields,
  },
  limit: { name: "Limit", description: "Keep the first N rows", fn: limit },
  merge: {
    name: "Merge",
    description: "Merge frames into one table, combining rows",
    fn: merge,
  },
  organize: {
    name: "Organize fields",
    description: "Rename, reorder and hide fields",
    fn: organize,
  },
  partitionByValues: {
    name: "Partition by values",
    description: "Split a frame into one frame per value",
    fn: partitionByValues,
  },
  reduce: {
    name: "Reduce",
    description: "Reduce each field to a single value",
    fn: reduce,
  },
  renameByRegex: {
    name: "Rename by regex",
    description: "Rename fields with a regular expression",
    fn: renameByRegex,
  },
  rowsToFields: {
    name: "Rows to fields",
    description: "Turn each row into a field",
    fn: rowsToFields,
  },
  seriesToRows: {
    name: "Series to rows",
    description: "Combine series into one table of time, metric and value",
    fn: seriesToRows,
  },
  sortBy: { name: "Sort by", description: "Sort rows by a field", fn: sortBy },
  timeSeriesTable: {
    name: "Time series to table",
    description: "One row per series, with a trend sparkline",
    fn: timeSeriesTable,
  },
  formatString: {
    name: "Format string",
    description: "Change the case of or trim string fields",
    fn: formatString,
  },
};

// Grafana's older ids for the same transformations.
const aliases: Record<string, string> = {
  seriesToColumns: "joinByField",
  outerJoin: "joinByField",
  configFromQueryResults: "configFromData",
  filterByName: "filterFieldsByName",
  timeSeriesToTable: "timeSeriesTable",
};

// Transformations the design defers (spatial, regression) and anything
// else unknown pass data through with a notice.
export const deferredTransformations = [
  "spatial",
  "regression",
  "heatmap",
  "prepareTimeSeries",
  "joinByLabels",
  "groupToNestedTable",
];

export type TransformResult = {
  frames: Frame[];
  notices: string[];
  steps?: Frame[][];
};

// applyTransformations runs the steps in order. A step that fails leaves
// its input unchanged and adds a notice, so one bad step does not blank
// the panel.
export function applyTransformations(
  input: Frame[],
  steps: TransformationConfig[] | undefined,
  ctx: TransformContext = {},
  debug = false,
): TransformResult {
  let frames = input;
  const notices: string[] = [];
  const out: Frame[][] = [];
  for (const step of steps ?? []) {
    if (!step || step.disabled) {
      if (debug) out.push(frames);
      continue;
    }
    const id = aliases[step.id] ?? step.id;
    const t = transformers[id];
    if (!t) {
      notices.push(
        deferredTransformations.includes(step.id)
          ? `The "${step.id}" transformation is not supported yet; its data is shown unchanged.`
          : `Unknown transformation "${step.id}"; its data is shown unchanged.`,
      );
      if (debug) out.push(frames);
      continue;
    }
    try {
      if (step.filter?.options !== undefined) {
        const match = refIdMatcher(String(step.filter.options));
        const picked = frames.filter((f) => match(f.refId));
        const others = frames.filter((f) => !match(f.refId));
        frames = [
          ...t.fn(picked.map(cloneFrame), step.options ?? {}, ctx),
          ...others,
        ];
      } else frames = t.fn(frames.map(cloneFrame), step.options ?? {}, ctx);
    } catch (e) {
      notices.push(`${t.name} failed: ${(e as Error).message}`);
    }
    if (debug) out.push(frames);
  }
  return { frames, notices, steps: debug ? out : undefined };
}

export { formatLabels };
