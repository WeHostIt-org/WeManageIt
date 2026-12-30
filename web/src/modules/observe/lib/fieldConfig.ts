// Grafana's field config model (design §2.3): defaults plus overrides,
// applied to every field to give its display config, and a display
// processor that turns a value into text, colour, the threshold's name and
// an icon, so state never depends on colour alone.
import {
  fieldDisplayName,
  frameLength,
  reduceValues,
  type Field,
  type Frame,
} from "./frames";
import {
  colourModeRamp,
  cssColour,
  paletteVar,
  rampColour,
  seriesColour,
  toneForColour,
  type StatusTone,
} from "./palette";
import { formattedValueToString, getValueFormat, toFixed } from "./units";

export type ThresholdStep = {
  value: number | null;
  color: string;
  name?: string;
};
export type Thresholds = {
  mode: "absolute" | "percentage";
  steps: ThresholdStep[];
};

export type MappingResult = {
  text?: string;
  color?: string;
  icon?: string;
  index?: number;
};
export type ValueMapping =
  | { type: "value"; options: Record<string, MappingResult> }
  | {
      type: "range";
      options: {
        from: number | null;
        to: number | null;
        result: MappingResult;
      };
    }
  | { type: "regex"; options: { pattern: string; result: MappingResult } }
  | {
      type: "special";
      options: {
        match: "null" | "nan" | "null+nan" | "true" | "false" | "empty";
        result: MappingResult;
      };
    };

export type DataLink = { title: string; url: string; targetBlank?: boolean };

export type FieldColor = {
  mode: string; // fixed, shades, palette-classic, palette-classic-by-name, thresholds, continuous-*
  fixedColor?: string;
  seriesBy?: "last" | "min" | "max";
};

export type FieldConfig = {
  unit?: string;
  decimals?: number | null;
  min?: number | null;
  max?: number | null;
  displayName?: string;
  displayNameFromDS?: string;
  noValue?: string;
  color?: FieldColor;
  thresholds?: Thresholds;
  mappings?: ValueMapping[];
  links?: DataLink[];
  description?: string;
  filterable?: boolean;
  fieldMinMax?: boolean;
  custom?: Record<string, any>;
  [key: string]: any;
};

export type MatcherConfig = { id: string; options?: any };
export type Override = {
  matcher: MatcherConfig;
  properties: { id: string; value?: any }[];
};
export type FieldConfigSource = {
  defaults: FieldConfig;
  overrides: Override[];
};

export const emptyFieldConfig = (): FieldConfigSource => ({
  defaults: {},
  overrides: [],
});

export const defaultThresholds = (): Thresholds => ({
  mode: "absolute",
  steps: [
    { value: null, color: "green", name: "Base" },
    { value: 80, color: "red", name: "Critical" },
  ],
});

// isDefaultThresholds says whether nobody chose these thresholds: every new
// panel starts with green, and red from 80, here and in Grafana.
export function isDefaultThresholds(t: Thresholds | undefined): boolean {
  const s = t?.steps ?? [];
  return (
    t?.mode !== "percentage" &&
    s.length === 2 &&
    (s[0].value ?? null) === null &&
    s[0].color === "green" &&
    s[1].value === 80 &&
    s[1].color === "red"
  );
}

// stepName is a step's name, or by position: the first is "Base", the last
// (of two or more) "Critical", the ones between "Warning".
export function stepName(steps: ThresholdStep[], i: number): string {
  const s = steps[i];
  if (s?.name) return s.name;
  if (i === 0) return "Base";
  if (i === steps.length - 1) return "Critical";
  const middle = steps.length - 2;
  return middle > 1 ? `Warning ${i}` : "Warning";
}

// namedSteps returns the steps sorted, with -Infinity for the base and a
// name on every step.
export function namedSteps(
  t: Thresholds | undefined,
): (ThresholdStep & { name: string })[] {
  if (!t?.steps?.length) return [];
  const steps = [...t.steps].sort(
    (a, b) => (a.value ?? -Infinity) - (b.value ?? -Infinity),
  );
  return steps.map((s, i) => ({
    ...s,
    value: i === 0 ? -Infinity : (s.value ?? -Infinity),
    name: stepName(steps, i),
  }));
}

// ---- matchers -----------------------------------------------------------

export type MatchContext = { field: Field; frame: Frame; frames: Frame[] };

function regexFrom(pattern: string): RegExp | null {
  if (!pattern) return null;
  // Grafana accepts /pattern/flags as well as a bare pattern.
  const m = /^\/(.*)\/([gimsuy]*)$/.exec(pattern);
  try {
    return m ? new RegExp(m[1], m[2].replace("g", "")) : new RegExp(pattern);
  } catch {
    return null;
  }
}

const byValueOps: Record<string, (a: number, b: number) => boolean> = {
  gt: (a, b) => a > b,
  gte: (a, b) => a >= b,
  lt: (a, b) => a < b,
  lte: (a, b) => a <= b,
  eq: (a, b) => a === b,
  ne: (a, b) => a !== b,
};

export function fieldMatches(m: MatcherConfig, ctx: MatchContext): boolean {
  const { field, frame, frames } = ctx;
  const name = fieldDisplayName(field, frame, frames);
  const o = m.options;
  switch (m.id) {
    case "byName":
      return typeof o === "string" ? name === o || field.name === o : false;
    case "byNames": {
      const names: string[] = Array.isArray(o) ? o : (o?.names ?? []);
      const hit = names.includes(name) || names.includes(field.name);
      return o?.mode === "exclude" ? !hit : hit;
    }
    case "byRegexp": {
      const re = regexFrom(String(o ?? ""));
      return !!re && (re.test(name) || re.test(field.name));
    }
    case "byRegexpOrNames": {
      const re = o?.pattern ? regexFrom(o.pattern) : null;
      return (!!re && re.test(name)) || (o?.names ?? []).includes(name);
    }
    case "byType":
      return field.type === o;
    case "numeric":
      return field.type === "number";
    case "time":
      return field.type === "time";
    case "byFrameRefID":
      return frame.refId === o;
    case "byFrame":
      return frames.indexOf(frame) === Number(o);
    case "byValue": {
      if (field.type !== "number") return false;
      const reducer = o?.reducer ?? "mean";
      const op = byValueOps[o?.op ?? "gte"];
      const v = reduceValues(field.values, [reducer])[reducer];
      return typeof v === "number" && !!op && op(v, Number(o?.value ?? 0));
    }
    case "anyMatch":
      return true;
  }
  return false;
}

// ---- applying -----------------------------------------------------------

function setPath(target: Record<string, any>, path: string, value: any) {
  const parts = path.split(".");
  let o = target;
  for (let i = 0; i < parts.length - 1; i++) {
    const k = parts[i];
    o[k] =
      o[k] && typeof o[k] === "object" && !Array.isArray(o[k])
        ? { ...o[k] }
        : {};
    o = o[k];
  }
  const last = parts[parts.length - 1];
  if (value === undefined) delete o[last];
  else o[last] = value;
}

function mergeConfig(
  base: FieldConfig,
  extra: FieldConfig | undefined,
): FieldConfig {
  if (!extra) return base;
  const out: FieldConfig = { ...base };
  for (const [k, v] of Object.entries(extra)) {
    if (v === undefined || v === null) continue;
    if (k === "custom" && typeof v === "object")
      out.custom = { ...(base.custom ?? {}), ...v };
    else out[k] = v;
  }
  return out;
}

export type ApplyOptions = { keepColours?: boolean };

// applyFieldConfig gives every field its display config: panel defaults,
// then the field's own config from the data source (the data source wins
// over defaults, as in Grafana), then overrides in order. It also sets each
// field's range (min/max from config, or from all number fields) and its
// series index.
export function applyFieldConfig(
  frames: Frame[],
  source: FieldConfigSource | undefined,
): Frame[] {
  const defaults = source?.defaults ?? {};
  const overrides = source?.overrides ?? [];
  let globalMin = Infinity,
    globalMax = -Infinity;
  for (const f of frames)
    for (const x of f.fields)
      if (x.type === "number")
        for (const v of x.values)
          if (typeof v === "number" && Number.isFinite(v)) {
            if (v < globalMin) globalMin = v;
            if (v > globalMax) globalMax = v;
          }
  let seriesIndex = 0;
  return frames.map((frame, fi) => ({
    ...frame,
    fields: frame.fields.map((field, xi) => {
      let config = mergeConfig(defaults, field.config);
      if (config.custom === undefined && defaults.custom)
        config.custom = { ...defaults.custom };
      for (const o of overrides) {
        if (!o?.matcher || !fieldMatches(o.matcher, { field, frame, frames }))
          continue;
        for (const p of o.properties ?? []) {
          if (!p?.id) continue;
          config = { ...config };
          setPath(config, p.id, p.value);
        }
      }
      const out: Field = { ...field, config };
      let min = config.min ?? null,
        max = config.max ?? null;
      if (field.type === "number") {
        if (config.fieldMinMax) {
          const r = reduceValues(field.values, ["min", "max"]);
          min ??= r.min;
          max ??= r.max;
        } else {
          if (min === null && Number.isFinite(globalMin)) min = globalMin;
          if (max === null && Number.isFinite(globalMax)) max = globalMax;
        }
      }
      out.state = {
        ...(field.state ?? {}),
        range: {
          min,
          max,
          delta: min !== null && max !== null ? max - min : 0,
        },
        seriesIndex: field.type === "number" ? seriesIndex++ : undefined,
        origin: field.state?.origin ?? { frameIndex: fi, fieldIndex: xi },
      };
      out.state.displayName = fieldDisplayName(out, frame, frames);
      return out;
    }),
  }));
}

// ---- value mappings -----------------------------------------------------

export function applyMappings(
  value: any,
  mappings: ValueMapping[] | undefined,
): MappingResult | null {
  if (!mappings?.length) return null;
  for (const m of mappings) {
    if (!m || !m.options) continue;
    switch (m.type) {
      case "value": {
        if (value === null || value === undefined) break;
        const r = (m.options as Record<string, MappingResult>)[String(value)];
        if (r) return r;
        break;
      }
      case "range": {
        const n = typeof value === "number" ? value : Number(value);
        if (value === null || value === "" || Number.isNaN(n)) break;
        const { from, to, result } = m.options;
        if (
          (from === null || from === undefined || n >= from) &&
          (to === null || to === undefined || n <= to)
        )
          return result;
        break;
      }
      case "regex": {
        if (value === null || value === undefined) break;
        const re = regexFrom(m.options.pattern);
        const s = String(value);
        if (re && re.test(s)) {
          const r = m.options.result ?? {};
          return r.text !== undefined
            ? { ...r, text: s.replace(re, r.text) }
            : r;
        }
        break;
      }
      case "special": {
        const match = m.options.match;
        const isNull = value === null || value === undefined;
        const isNaN_ = typeof value === "number" && Number.isNaN(value);
        if (
          (match === "null" && isNull) ||
          (match === "nan" && isNaN_) ||
          (match === "null+nan" && (isNull || isNaN_)) ||
          (match === "true" && (value === true || value === "true")) ||
          (match === "false" && (value === false || value === "false")) ||
          (match === "empty" && value === "")
        )
          return m.options.result;
        break;
      }
    }
  }
  return null;
}

// ---- display processor --------------------------------------------------

export type DisplayValue = {
  text: string;
  numeric: number;
  prefix?: string;
  suffix?: string;
  // A CSS colour: a palette variable, a status variable, or an original
  // colour when the dashboard keeps them.
  color: string;
  // The active threshold step, by name.
  threshold?: { name: string; index: number; color: string; value: number };
  tone: StatusTone;
  icon?: string;
  // Position in the field's range, 0..1 (for gauges and bars).
  percent?: number;
  isNull?: boolean;
};

export const displayText = (d: DisplayValue) => formattedValueToString(d);

export function activeStep(
  value: number,
  thresholds: Thresholds | undefined,
  range?: { min: number | null; max: number | null },
): { step: ThresholdStep & { name: string }; index: number } | null {
  const steps = namedSteps(thresholds);
  if (!steps.length || !Number.isFinite(value))
    return steps.length ? { step: steps[0], index: 0 } : null;
  let v = value;
  if (thresholds?.mode === "percentage") {
    const min = range?.min ?? 0,
      max = range?.max ?? 100;
    v = max === min ? 0 : ((value - min) / (max - min)) * 100;
  }
  let idx = 0;
  for (let i = 0; i < steps.length; i++)
    if (v >= (steps[i].value as number)) idx = i;
  return { step: steps[idx], index: idx };
}

// thresholdValue converts a step's value to the field's scale (percentage
// thresholds sit between the field's min and max).
export function thresholdValue(
  stepValue: number,
  thresholds: Thresholds | undefined,
  range?: { min: number | null; max: number | null },
) {
  if (thresholds?.mode !== "percentage") return stepValue;
  const min = range?.min ?? 0,
    max = range?.max ?? 100;
  return min + ((max - min) * stepValue) / 100;
}

export type DisplayOptions = { timeZone?: string; keepColours?: boolean };

// getDisplayProcessor returns the function that formats this field's
// values.
export function getDisplayProcessor(
  field: Field | undefined,
  opts: DisplayOptions = {},
): (value: any) => DisplayValue {
  const config: FieldConfig = (field?.config as FieldConfig) ?? {};
  const type = field?.type ?? "number";
  const unit = config.unit ?? (type === "time" ? "dateTimeAsIso" : undefined);
  const formatter = getValueFormat(unit);
  const range = field?.state?.range ?? {
    min: config.min ?? null,
    max: config.max ?? null,
    delta: 0,
  };
  const colorMode =
    config.color?.mode ??
    (config.thresholds ? "thresholds" : "palette-classic");
  const seriesIdx = field?.state?.seriesIndex ?? 0;
  const keep = !!opts.keepColours;
  return (value: any): DisplayValue => {
    const mapped = applyMappings(value, config.mappings);
    let numeric = NaN;
    if (typeof value === "number") numeric = value;
    else if (typeof value === "bigint") numeric = Number(value);
    else if (typeof value === "boolean") numeric = value ? 1 : 0;
    else if (
      typeof value === "string" &&
      value.trim() !== "" &&
      type !== "string" &&
      !Number.isNaN(Number(value))
    )
      numeric = Number(value);
    const isNull =
      value === null ||
      value === undefined ||
      (typeof value === "number" && Number.isNaN(value));
    let text: string, prefix: string | undefined, suffix: string | undefined;
    if (mapped?.text !== undefined && mapped.text !== "") text = mapped.text;
    else if (isNull) text = config.noValue ?? "No value";
    else if (
      type === "string" ||
      (typeof value === "string" && Number.isNaN(numeric))
    )
      text = String(value);
    else if (type === "boolean" && !config.unit)
      text = value ? "true" : "false";
    else if (type === "other" || (typeof value === "object" && value !== null))
      text = typeof value === "string" ? value : JSON.stringify(value);
    else if (Number.isNaN(numeric)) text = String(value);
    else {
      const f = formatter(numeric, config.decimals, opts.timeZone);
      text = f.text;
      prefix = f.prefix;
      suffix = f.suffix;
    }
    const percent =
      Number.isFinite(numeric) &&
      range.min !== null &&
      range.max !== null &&
      range.max !== range.min
        ? Math.min(
            1,
            Math.max(0, (numeric - range.min) / (range.max - range.min)),
          )
        : Number.isFinite(numeric)
          ? 1
          : undefined;
    const act =
      config.thresholds && !isNull && Number.isFinite(numeric)
        ? activeStep(numeric, config.thresholds, range)
        : null;
    const threshold = act
      ? {
          name: act.step.name,
          index: act.index,
          color: cssColour(act.step.color, keep),
          value: act.step.value as number,
        }
      : undefined;
    let color: string;
    if (mapped?.color) color = cssColour(mapped.color, keep);
    else if (colorMode === "thresholds")
      color =
        threshold?.color ??
        (config.thresholds
          ? cssColour(namedSteps(config.thresholds)[0]?.color, keep)
          : paletteVar("gray"));
    else if (colorMode === "fixed" || colorMode === "shades")
      color = cssColour(
        config.color?.fixedColor,
        keep,
        seriesColour(seriesIdx),
      );
    else if (colourModeRamp(colorMode))
      color = rampColour(colourModeRamp(colorMode)!, percent ?? 0);
    else color = seriesColour(seriesIdx);
    if (isNull && !mapped?.color) color = "var(--secondary)";
    const toneSource =
      mapped?.color ??
      (threshold
        ? (namedSteps(config.thresholds)[threshold.index]?.color ?? "")
        : "");
    return {
      text,
      numeric,
      prefix,
      suffix,
      color,
      threshold,
      tone: toneSource ? toneForColour(toneSource) : "neutral",
      icon: mapped?.icon,
      percent,
      isNull,
    };
  };
}

// formatNumber is a shortcut for a bare number with a unit.
export function formatNumber(
  value: number | null | undefined,
  unit?: string,
  decimals?: number | null,
) {
  if (value === null || value === undefined || Number.isNaN(value))
    return "No value";
  if (!unit) return toFixed(value, decimals);
  return formattedValueToString(getValueFormat(unit)(value, decimals));
}

// ---- data links ---------------------------------------------------------

export type LinkContext = {
  value?: any;
  text?: string;
  field?: Field;
  frame?: Frame;
  frames?: Frame[];
  rowIndex?: number;
  timeRange?: { from: number; to: number };
  // Extra variables (dashboard variables already interpolated by the page
  // can be passed here as name → value).
  vars?: Record<string, string>;
};

// A link may go to a relative path, a fragment or http(s); anything else
// (javascript:, data:) is dropped.
export function safeHref(url: string): string | null {
  const u = url.trim();
  if (!u) return null;
  if (
    /^(https?:)?\/\//i.test(u) ||
    u.startsWith("/") ||
    u.startsWith("#") ||
    u.startsWith("?")
  )
    return u;
  if (/^[a-z][a-z0-9+.-]*:/i.test(u))
    return /^(https?|mailto):/i.test(u) ? u : null;
  return u; // relative
}

// interpolateLink fills ${__value.raw}, ${__value.text}, ${__field.name},
// ${__field.labels.x}, ${__series.name}, ${__data.fields.X},
// ${__url_time_range}, ${__from} and ${__to}. Values in the URL are
// percent-encoded; the title keeps them as text.
export function interpolate(
  template: string,
  ctx: LinkContext,
  encode: boolean,
): string {
  const enc = (s: string) => (encode ? encodeURIComponent(s) : s);
  return template.replace(
    /\$\{([^}]+)\}|\$(__[a-zA-Z_]+)/g,
    (whole, braced, bare) => {
      const expr: string = braced ?? bare;
      const [path, format] = expr.split(":");
      const raw = (() => {
        const field = ctx.field;
        if (path === "__value.raw")
          return ctx.value === undefined || ctx.value === null
            ? ""
            : String(ctx.value);
        if (path === "__value.text")
          return ctx.text ?? (ctx.value == null ? "" : String(ctx.value));
        if (path === "__value.numeric")
          return typeof ctx.value === "number" ? String(ctx.value) : "";
        if (path === "__value.time") {
          const t = ctx.frame?.fields.find((f) => f.type === "time");
          return t && ctx.rowIndex !== undefined
            ? String(t.values[ctx.rowIndex] ?? "")
            : "";
        }
        if (path === "__field.name") return field?.name ?? "";
        if (path === "__field.displayName" || path === "__series.name")
          return field
            ? (field.state?.displayName ??
                fieldDisplayName(field, ctx.frame, ctx.frames))
            : (ctx.frame?.name ?? "");
        if (path.startsWith("__field.labels."))
          return field?.labels?.[path.slice(15)] ?? "";
        if (path === "__field.labels")
          return Object.entries(field?.labels ?? {})
            .map(([k, v]) => `${k}=${v}`)
            .join(",");
        if (path.startsWith("__data.fields.")) {
          const key = path.slice(14).replace(/^\[?"?|"?\]?$/g, "");
          const f = ctx.frame?.fields.find(
            (x) => x.name === key || fieldDisplayName(x, ctx.frame) === key,
          );
          return f && ctx.rowIndex !== undefined
            ? String(f.values[ctx.rowIndex] ?? "")
            : "";
        }
        if (path === "__url_time_range")
          return ctx.timeRange
            ? `from=${Math.round(ctx.timeRange.from)}&to=${Math.round(ctx.timeRange.to)}`
            : "";
        if (path === "__from")
          return ctx.timeRange ? String(Math.round(ctx.timeRange.from)) : "";
        if (path === "__to")
          return ctx.timeRange ? String(Math.round(ctx.timeRange.to)) : "";
        if (ctx.vars && path in ctx.vars) return ctx.vars[path];
        return null;
      })();
      if (raw === null) return whole;
      // __url_time_range is already a query fragment; :raw opts out.
      if (path === "__url_time_range" || format === "raw") return raw;
      return format === "percentencode" ? encodeURIComponent(raw) : enc(raw);
    },
  );
}

export type ResolvedLink = { title: string; href: string; target?: "_blank" };

export function resolveLinks(
  links: DataLink[] | undefined,
  ctx: LinkContext,
): ResolvedLink[] {
  const out: ResolvedLink[] = [];
  for (const l of links ?? []) {
    if (!l?.url) continue;
    const href = safeHref(interpolate(l.url, ctx, true));
    if (!href) continue;
    out.push({
      title: interpolate(l.title || l.url, ctx, false),
      href,
      target: l.targetBlank ? "_blank" : undefined,
    });
  }
  return out;
}

// ---- helpers for panels -------------------------------------------------

// fieldsForDisplay lists number fields across frames with their frame, in
// series order.
export function numberFieldsOf(
  frames: Frame[],
): { field: Field; frame: Frame }[] {
  const out: { field: Field; frame: Frame }[] = [];
  for (const frame of frames)
    for (const field of frame.fields)
      if (field.type === "number" && !field.config?.custom?.hideFrom?.viz)
        out.push({ field, frame });
  return out;
}

export const rows = frameLength;
