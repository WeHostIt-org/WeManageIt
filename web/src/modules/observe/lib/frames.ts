// Data frames as the Observe API returns them (Grafana's data frame model),
// with the helpers every panel needs: display names, joins on time, and the
// reduce calculations that legends, stats and table footers use.
//
// Arrow decoding lives in arrow.ts so that importing these helpers does not
// pull the apache-arrow package into a chunk.

export type FieldType = "time" | "number" | "string" | "boolean" | "other";

export type Notice = {
  severity: "info" | "warning" | "error";
  text: string;
};

export type FrameMeta = {
  type?:
    | "timeseries-multi"
    | "timeseries-wide"
    | "timeseries-long"
    | "table"
    | "logs"
    | "trace"
    | "node-graph-nodes"
    | "node-graph-edges"
    | "heatmap-rows"
    | "heatmap-cells"
    | string;
  executedQueryString?: string;
  notices?: Notice[];
  preferredVisualisationType?: string;
  stats?: { displayName: string; value: number; unit?: string }[];
  custom?: any;
};

export type Field = {
  name: string;
  type: FieldType;
  labels?: Record<string, string>;
  config?: Record<string, any>;
  values: any[];
  // state is set by applyFieldConfig: the auto range and series index.
  state?: FieldState;
};

export type FieldState = {
  displayName?: string;
  range?: { min: number | null; max: number | null; delta: number };
  seriesIndex?: number;
  // The frame the field came from, before joins.
  origin?: { frameIndex: number; fieldIndex: number };
};

export type Frame = {
  name?: string;
  refId?: string;
  meta?: FrameMeta;
  fields: Field[];
};

export type QueryResult = { frames: Frame[]; error?: string; status?: number };

export type QueryResponse = {
  results?: Record<string, QueryResult>;
  panels?: Record<
    string,
    { results: Record<string, QueryResult>; from?: number; to?: number }
  >;
};

export const TIME_FIELD = "Time";
export const VALUE_FIELD = "Value";

// frameLength is the number of rows: the longest field.
export function frameLength(frame: Frame): number {
  let n = 0;
  for (const f of frame.fields) n = Math.max(n, f.values?.length ?? 0);
  return n;
}

export const timeField = (frame: Frame) =>
  frame.fields.find((f) => f.type === "time");

export const numberFields = (frame: Frame) =>
  frame.fields.filter((f) => f.type === "number");

// guessFieldType reads a type from values, for frames built by
// transformations and for JSON clients that leave types out.
export function guessFieldType(values: any[]): FieldType {
  for (const v of values) {
    if (v === null || v === undefined) continue;
    if (typeof v === "number" || typeof v === "bigint") return "number";
    if (typeof v === "boolean") return "boolean";
    if (typeof v === "string") return "string";
    if (v instanceof Date) return "time";
    return "other";
  }
  return "other";
}

// formatLabels writes labels as Prometheus does: name{a="b", c="d"}; a
// __name__ label becomes the prefix.
export function formatLabels(
  labels: Record<string, string> | undefined,
  defaultValue = "",
  withName = true,
): string {
  if (!labels) return defaultValue;
  const keys = Object.keys(labels).filter((k) => k !== "__name__");
  const name = withName ? (labels.__name__ ?? "") : "";
  if (!keys.length) return name || defaultValue;
  return name + "{" + keys.map((k) => `${k}="${labels[k]}"`).join(", ") + "}";
}

// singleLabelName is the one label every labelled field shares when each
// has exactly one label; legends then show just its value.
function singleLabelName(frames: Frame[]): string | null {
  let name: string | null = null;
  for (const frame of frames)
    for (const f of frame.fields) {
      if (!f.labels) continue;
      const keys = Object.keys(f.labels);
      if (keys.length !== 1) return null;
      if (name === null) name = keys[0];
      else if (name !== keys[0]) return null;
    }
  return name;
}

const displayCache = new WeakMap<Field, string>();

// fieldDisplayName follows Grafana's rules: config.displayName, then
// displayNameFromDS, then the frame name (when frames differ), field name
// (unless it is "Value") and labels.
export function fieldDisplayName(
  field: Field,
  frame?: Frame,
  allFrames?: Frame[],
): string {
  const cached = displayCache.get(field);
  if (cached !== undefined) return cached;
  const name = calcDisplayName(field, frame, allFrames);
  displayCache.set(field, name);
  return name;
}

// resetDisplayNames clears the cache for fields whose config changed.
export function resetDisplayName(field: Field) {
  displayCache.delete(field);
}

function calcDisplayName(
  field: Field,
  frame?: Frame,
  allFrames?: Frame[],
): string {
  const cfg = field.config ?? {};
  if (typeof cfg.displayName === "string" && cfg.displayName)
    return cfg.displayName;
  if (typeof cfg.displayNameFromDS === "string" && cfg.displayNameFromDS)
    return cfg.displayNameFromDS;
  if (field.type === "time" && !field.labels) return field.name || TIME_FIELD;
  const parts: string[] = [];
  let frameNamesDiffer = false;
  if (allFrames && allFrames.length > 1)
    for (let i = 1; i < allFrames.length; i++)
      if (allFrames[i].name !== allFrames[i - 1].name) {
        frameNamesDiffer = true;
        break;
      }
  let frameNameAdded = false,
    labelsAdded = false;
  if (frameNamesDiffer && frame?.name) {
    parts.push(frame.name);
    frameNameAdded = true;
  }
  if (field.name && field.name !== VALUE_FIELD) parts.push(field.name);
  if (field.labels && Object.keys(field.labels).length) {
    const single = singleLabelName(allFrames ?? (frame ? [frame] : []));
    if (single && field.labels[single] !== undefined) {
      parts.push(field.labels[single]);
      labelsAdded = true;
    } else {
      // A field named "Value" with a metric name reads name{labels}.
      const withName = !(field.name && field.name !== VALUE_FIELD);
      const all = formatLabels(field.labels, "", withName && !frameNameAdded);
      if (all) {
        if (parts.length && all.startsWith("{")) parts[parts.length - 1] += all;
        else parts.push(all);
        labelsAdded = true;
      }
    }
  }
  if (frame && !frameNameAdded && !labelsAdded && field.name === VALUE_FIELD)
    if (frame.name) parts.push(frame.name);
  if (parts.length) return parts.join(" ");
  return field.name || VALUE_FIELD;
}

// ---- joins --------------------------------------------------------------

export type JoinMode = "outer" | "inner" | "outerTabular";

const keyOf = (v: any) =>
  v === null || v === undefined ? "\u0000null" : typeof v + ":" + String(v);

// joinFrames joins frames on a field (the first time field by default):
// outer keeps every key, inner keeps keys present in every frame, and
// outerTabular keeps every row (one row per matching pair, like SQL).
export function joinFrames(
  frames: Frame[],
  opts: { byField?: string; mode?: JoinMode } = {},
): Frame | undefined {
  const mode = opts.mode ?? "outer";
  const usable = frames.filter((f) => f.fields.length);
  if (!usable.length) return undefined;
  const keyIndex = (f: Frame) =>
    opts.byField
      ? f.fields.findIndex(
          (x) =>
            x.name === opts.byField || fieldDisplayName(x, f) === opts.byField,
        )
      : f.fields.findIndex((x) => x.type === "time");
  const withKey = usable.filter((f) => keyIndex(f) >= 0);
  if (!withKey.length) return undefined;
  if (withKey.length === 1 && mode !== "outerTabular") {
    const f = withKey[0];
    const k = keyIndex(f);
    // A single frame: sort by its key so the result is still ordered.
    const order = [...Array(frameLength(f)).keys()];
    if (f.fields[k].type === "time" || f.fields[k].type === "number")
      order.sort(
        (a, b) => (f.fields[k].values[a] ?? 0) - (f.fields[k].values[b] ?? 0),
      );
    return {
      ...f,
      fields: f.fields.map((x) => ({
        ...x,
        values: order.map((i) => x.values[i]),
      })),
    };
  }
  const keyField = withKey[0].fields[keyIndex(withKey[0])];
  // Rows of every frame by key.
  const maps = withKey.map((f) => {
    const k = keyIndex(f);
    const m = new Map<string, number[]>();
    const vals = f.fields[k].values;
    for (let i = 0; i < vals.length; i++) {
      const kk = keyOf(vals[i]);
      const list = m.get(kk);
      if (list) list.push(i);
      else m.set(kk, [i]);
    }
    return m;
  });
  const keyValues = new Map<string, any>();
  for (let fi = 0; fi < withKey.length; fi++) {
    const k = keyIndex(withKey[fi]);
    for (const v of withKey[fi].fields[k].values) {
      const kk = keyOf(v);
      if (!keyValues.has(kk)) keyValues.set(kk, v);
    }
  }
  let keys = [...keyValues.keys()];
  if (mode === "inner") keys = keys.filter((k) => maps.every((m) => m.has(k)));
  const numericKey = keyField.type === "time" || keyField.type === "number";
  if (numericKey)
    keys.sort((a, b) => {
      const x = keyValues.get(a),
        y = keyValues.get(b);
      if (x == null) return 1;
      if (y == null) return -1;
      return x - y;
    });
  // Row combinations: one per key (first match), or the cross product of
  // matches for outerTabular.
  const rows: (number | -1)[][] = [];
  for (const k of keys) {
    if (mode === "outerTabular") {
      let combos: (number | -1)[][] = [[]];
      for (const m of maps) {
        const idx = m.get(k) ?? [-1];
        const next: (number | -1)[][] = [];
        for (const c of combos) for (const i of idx) next.push([...c, i]);
        combos = next;
      }
      rows.push(...combos);
    } else rows.push(maps.map((m) => m.get(k)?.[0] ?? -1));
  }
  const out: Field[] = [
    {
      ...keyField,
      values: rows.map((r) => {
        for (let fi = 0; fi < r.length; fi++)
          if (r[fi] >= 0)
            return withKey[fi].fields[keyIndex(withKey[fi])].values[r[fi]];
        return null;
      }),
    },
  ];
  withKey.forEach((f, fi) => {
    const k = keyIndex(f);
    f.fields.forEach((x, xi) => {
      if (xi === k) return;
      const config = { ...(x.config ?? {}) };
      // Keep the display name the field had in its own frame.
      if (!config.displayName && !config.displayNameFromDS) {
        const dn = fieldDisplayName(x, f, withKey);
        if (dn !== x.name) config.displayNameFromDS = dn;
      }
      out.push({
        ...x,
        config,
        values: rows.map((r) => (r[fi] >= 0 ? x.values[r[fi]] : null)),
      });
    });
  });
  return {
    name: withKey.length === 1 ? withKey[0].name : undefined,
    refId: withKey[0].refId,
    meta: { type: numericKey ? "timeseries-wide" : "table" },
    fields: out,
  };
}

// toWideTimeseries joins every time series frame on time into one wide
// frame (Time, then one field per series), as the time series panel draws.
export function toWideTimeseries(frames: Frame[]): Frame | undefined {
  return joinFrames(
    frames.filter((f) => f.fields.some((x) => x.type === "time")),
    { mode: "outer" },
  );
}

export const joinByTime = toWideTimeseries;

// ---- reduce -------------------------------------------------------------

export type ReducerId =
  | "last"
  | "lastNotNull"
  | "first"
  | "firstNotNull"
  | "min"
  | "max"
  | "mean"
  | "sum"
  | "count"
  | "range"
  | "delta"
  | "diff"
  | "diffperc"
  | "median"
  | "p50"
  | "p75"
  | "p90"
  | "p95"
  | "p99"
  | "stdDev"
  | "variance"
  | "distinctCount"
  | "changeCount"
  | "allIsNull"
  | "allIsZero"
  | "logmin"
  | "step"
  | "allValues"
  | "uniqueValues"
  | string;

export const reducers: { id: ReducerId; name: string; description: string }[] =
  [
    { id: "lastNotNull", name: "Last *", description: "Last non-null value" },
    { id: "last", name: "Last", description: "Last value" },
    {
      id: "firstNotNull",
      name: "First *",
      description: "First non-null value",
    },
    { id: "first", name: "First", description: "First value" },
    { id: "min", name: "Min", description: "Minimum value" },
    { id: "max", name: "Max", description: "Maximum value" },
    { id: "mean", name: "Mean", description: "Average value" },
    { id: "median", name: "Median", description: "Middle value" },
    { id: "sum", name: "Total", description: "The sum of all values" },
    { id: "count", name: "Count", description: "Number of values" },
    {
      id: "range",
      name: "Range",
      description: "Difference between max and min",
    },
    {
      id: "delta",
      name: "Delta",
      description: "Cumulative change, counting resets",
    },
    { id: "diff", name: "Difference", description: "Last minus first" },
    {
      id: "diffperc",
      name: "Difference percent",
      description: "Change from first to last as a share",
    },
    { id: "p50", name: "50th percentile", description: "50th percentile" },
    { id: "p75", name: "75th percentile", description: "75th percentile" },
    { id: "p90", name: "90th percentile", description: "90th percentile" },
    { id: "p95", name: "95th percentile", description: "95th percentile" },
    { id: "p99", name: "99th percentile", description: "99th percentile" },
    { id: "stdDev", name: "StdDev", description: "Standard deviation" },
    { id: "variance", name: "Variance", description: "Variance" },
    {
      id: "distinctCount",
      name: "Distinct count",
      description: "Number of distinct values",
    },
    {
      id: "changeCount",
      name: "Change count",
      description: "Number of times the value changes",
    },
    {
      id: "step",
      name: "Min interval",
      description: "Smallest step between values",
    },
    {
      id: "logmin",
      name: "Min (above zero)",
      description: "Smallest value above zero",
    },
    { id: "allIsNull", name: "All null", description: "Every value is null" },
    { id: "allIsZero", name: "All zero", description: "Every value is zero" },
    { id: "allValues", name: "All values", description: "Every value" },
    {
      id: "uniqueValues",
      name: "All unique values",
      description: "Every distinct value",
    },
  ];

export const reducerName = (id: string) =>
  reducers.find((r) => r.id === id)?.name ?? id;

const isNum = (v: any): v is number =>
  typeof v === "number" && !Number.isNaN(v);

// reduceValues computes the given calculations over a list of values. Nulls
// are ignored except by first, last, count of nulls and allIsNull.
export function reduceValues(
  values: any[],
  calcs: ReducerId[],
): Record<string, any> {
  const out: Record<string, any> = {};
  const nums: number[] = [];
  let first: any = null,
    last: any = null,
    firstNN: any = null,
    lastNN: any = null,
    nonNull = 0,
    sum = 0,
    min = Infinity,
    max = -Infinity,
    logmin = Infinity,
    allNull = true,
    allZero = true,
    delta = 0,
    prev: any = undefined,
    changes = 0,
    step = Infinity,
    prevNum: number | null = null;
  for (let i = 0; i < values.length; i++) {
    const v = values[i];
    if (i === 0) first = v;
    last = v;
    if (
      v === null ||
      v === undefined ||
      (typeof v === "number" && Number.isNaN(v))
    )
      continue;
    nonNull++;
    allNull = false;
    if (firstNN === null) firstNN = v;
    lastNN = v;
    if (prev !== undefined && v !== prev) changes++;
    prev = v;
    if (isNum(v)) {
      nums.push(v);
      sum += v;
      if (v < min) min = v;
      if (v > max) max = v;
      if (v > 0 && v < logmin) logmin = v;
      if (v !== 0) allZero = false;
      if (prevNum !== null) {
        // A drop means a counter reset: count the new value from zero.
        delta += v >= prevNum ? v - prevNum : v;
        const s = Math.abs(v - prevNum);
        if (s < step) step = s;
      }
      prevNum = v;
    } else allZero = false;
  }
  const n = nums.length;
  const mean = n ? sum / n : null;
  let sorted: number[] | null = null;
  const pct = (p: number) => {
    if (!n) return null;
    sorted ??= [...nums].sort((a, b) => a - b);
    return sorted[Math.round((n - 1) * p)];
  };
  const variance = () => {
    if (!n || mean === null) return null;
    let s = 0;
    for (const v of nums) s += (v - mean) ** 2;
    return s / n;
  };
  for (const c of calcs) {
    switch (c) {
      case "last":
        out[c] = last ?? null;
        break;
      case "lastNotNull":
        out[c] = lastNN;
        break;
      case "first":
        out[c] = first ?? null;
        break;
      case "firstNotNull":
        out[c] = firstNN;
        break;
      case "min":
        out[c] = n ? min : null;
        break;
      case "max":
        out[c] = n ? max : null;
        break;
      case "logmin":
        out[c] = logmin === Infinity ? null : logmin;
        break;
      case "mean":
        out[c] = mean;
        break;
      case "sum":
        out[c] = n ? sum : null;
        break;
      case "count":
        out[c] = nonNull;
        break;
      case "range":
        out[c] = n ? max - min : null;
        break;
      case "delta":
        out[c] = n ? delta : null;
        break;
      case "diff":
        out[c] = n ? nums[n - 1] - nums[0] : null;
        break;
      case "diffperc":
        out[c] = n && nums[0] !== 0 ? (nums[n - 1] - nums[0]) / nums[0] : null;
        break;
      case "median": {
        if (!n) out[c] = null;
        else {
          sorted ??= [...nums].sort((a, b) => a - b);
          const m = n >> 1;
          out[c] = n % 2 ? sorted[m] : (sorted[m - 1] + sorted[m]) / 2;
        }
        break;
      }
      case "variance":
        out[c] = variance();
        break;
      case "stdDev": {
        const v = variance();
        out[c] = v === null ? null : Math.sqrt(v);
        break;
      }
      case "distinctCount":
        out[c] = new Set(values.filter((v) => v != null).map(keyOf)).size;
        break;
      case "changeCount":
        out[c] = changes;
        break;
      case "step":
        out[c] = step === Infinity ? null : step;
        break;
      case "allIsNull":
        out[c] = allNull;
        break;
      case "allIsZero":
        out[c] = n > 0 && allZero;
        break;
      case "allValues":
        out[c] = values;
        break;
      case "uniqueValues": {
        const seen = new Set<string>();
        out[c] = values.filter((v) => {
          const k = keyOf(v);
          if (seen.has(k)) return false;
          seen.add(k);
          return true;
        });
        break;
      }
      default: {
        const m = /^p(\d{1,2}(?:\.\d+)?)$/.exec(c);
        out[c] = m ? pct(Number(m[1]) / 100) : null;
      }
    }
  }
  return out;
}

export function reduceField(field: Field, calcs: ReducerId[]) {
  return reduceValues(field.values, calcs);
}

// cloneFrame copies a frame and its value arrays.
export function cloneFrame(f: Frame): Frame {
  return {
    ...f,
    meta: f.meta ? { ...f.meta } : undefined,
    fields: f.fields.map((x) => ({
      ...x,
      config: x.config ? { ...x.config } : undefined,
      labels: x.labels ? { ...x.labels } : undefined,
      values: [...x.values],
    })),
  };
}

// framesFromResponse flattens a query response (or a panel's results) to
// frames, with each frame's refId set, and collects errors and statuses.
export function framesFromResults(
  results: Record<string, QueryResult> | undefined,
): {
  frames: Frame[];
  errors: { refId: string; error: string; status?: number }[];
} {
  const frames: Frame[] = [],
    errors: { refId: string; error: string; status?: number }[] = [];
  for (const [refId, r] of Object.entries(results ?? {})) {
    if (r.error || (r.status && r.status >= 400))
      errors.push({ refId, error: r.error ?? "", status: r.status });
    for (const f of r.frames ?? [])
      frames.push({ ...f, refId: f.refId ?? refId });
  }
  return { frames, errors };
}

// normalizeFrames fills in types and missing arrays on frames from JSON
// clients, so panels can trust the shape.
export function normalizeFrames(input: any): Frame[] {
  if (!Array.isArray(input)) return [];
  return input
    .filter((f) => f && typeof f === "object")
    .map((f) => ({
      name: typeof f.name === "string" ? f.name : undefined,
      refId: typeof f.refId === "string" ? f.refId : undefined,
      meta: f.meta && typeof f.meta === "object" ? f.meta : {},
      fields: (Array.isArray(f.fields) ? f.fields : [])
        .filter((x: any) => x && typeof x === "object")
        .map((x: any) => {
          const values = Array.isArray(x.values) ? x.values : [];
          const type: FieldType = [
            "time",
            "number",
            "string",
            "boolean",
            "other",
          ].includes(x.type)
            ? x.type
            : guessFieldType(values);
          return {
            name: typeof x.name === "string" ? x.name : "",
            type,
            labels:
              x.labels && typeof x.labels === "object" ? x.labels : undefined,
            config:
              x.config && typeof x.config === "object" ? x.config : undefined,
            values,
          };
        }),
    }));
}
