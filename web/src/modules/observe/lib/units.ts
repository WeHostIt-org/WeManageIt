// Grafana's unit IDs with the same scaling and formatting, so imported
// dashboards keep their figures (design §2.3). Formatters return text with
// an optional prefix and suffix, as Grafana's FormattedValue does.

import { formatDateTime } from "../../../lib/datetime";
export type FormattedValue = { text: string; prefix?: string; suffix?: string };
export type DecimalCount = number | null | undefined;
export type ValueFormatter = (
  value: number,
  decimals?: DecimalCount,
  timeZone?: string,
) => FormattedValue;

export const formattedValueToString = (v: FormattedValue) =>
  `${v.prefix ?? ""}${v.text}${v.suffix ?? ""}`;

// ---- number formatting (Grafana's toFixed) ------------------------------

function decimalsForValue(value: number): number {
  const abs = Math.abs(value);
  if (abs === 0 || !Number.isFinite(abs)) return 0;
  const log10 = Math.floor(Math.log(abs) / Math.LN10);
  let dec = -log10 + 1;
  const magn = Math.pow(10, -dec);
  const norm = abs / magn;
  if (norm > 2.25) ++dec;
  if (value % 1 === 0) dec = 0;
  return Math.max(0, dec);
}

export function toFixed(value: number, decimals?: DecimalCount): string {
  if (value === null || value === undefined) return "";
  if (!Number.isFinite(value)) return value.toLocaleString();
  if (decimals === null || decimals === undefined)
    decimals = decimalsForValue(value);
  decimals = Math.min(20, Math.max(0, Math.floor(decimals)));
  if (value === 0) return value.toFixed(decimals);
  const factor = decimals ? Math.pow(10, decimals) : 1;
  const formatted = String(Math.round(value * factor) / factor);
  if (formatted.indexOf("e") !== -1) return formatted;
  const dot = formatted.indexOf(".");
  const precision = dot === -1 ? 0 : formatted.length - dot - 1;
  if (precision < decimals)
    return (
      (precision ? formatted : formatted + ".") +
      String(factor).slice(1, decimals - precision + 1)
    );
  return formatted;
}

const toFixedScaled = (
  value: number,
  decimals: DecimalCount,
  suffix: string,
) => ({
  text: toFixed(value, decimals),
  suffix,
});

const nonFinite = (v: number): FormattedValue | null =>
  v === null || v === undefined
    ? { text: "" }
    : Number.isNaN(v) || !Number.isFinite(v)
      ? { text: v.toLocaleString() }
      : null;

export function toFixedUnit(unit: string, asPrefix = false): ValueFormatter {
  return (v, d) => {
    const bad = nonFinite(v);
    if (bad) return bad;
    const text = toFixed(v, d);
    if (!unit) return { text };
    return asPrefix ? { text, prefix: unit } : { text, suffix: " " + unit };
  };
}

const clamp = (v: number, lo: number, hi: number) =>
  Math.min(hi, Math.max(lo, v));
const logb = (b: number, x: number) => Math.log10(x) / Math.log10(b);

// scaledUnits picks the unit from a ladder by powers of factor; offset is
// the ladder index of the base unit.
export function scaledUnits(
  factor: number,
  ext: string[],
  offset = 0,
): ValueFormatter {
  return (size, decimals) => {
    const bad = nonFinite(size);
    if (bad) return bad;
    const idx = size === 0 ? 0 : Math.floor(logb(factor, Math.abs(size)));
    const suffix = ext[clamp(offset + idx, 0, ext.length - 1)];
    return {
      text: toFixed(
        size / factor ** clamp(idx, -offset, ext.length - offset - 1),
        decimals,
      ),
      suffix,
    };
  };
}

const SI = [
  "f",
  "p",
  "n",
  "µ",
  "m",
  "",
  "k",
  "M",
  "G",
  "T",
  "P",
  "E",
  "Z",
  "Y",
];
const SI_BASE = SI.indexOf("");
const BIN = ["", "Ki", "Mi", "Gi", "Ti", "Pi", "Ei", "Zi", "Yi"];

export const SIPrefix = (unit: string, offset = 0) =>
  scaledUnits(
    1000,
    SI.map((p) => " " + p + unit),
    SI_BASE + offset,
  );
export const binaryPrefix = (unit: string, offset = 0) =>
  scaledUnits(
    1024,
    BIN.map((p) => " " + p + unit),
    offset,
  );

export function simpleCountUnit(symbol: string): ValueFormatter {
  const scaler = scaledUnits(1000, ["", "K", "M", "B", "T"]);
  return (v, d) => {
    const out = scaler(v, d);
    if (out.text === "" || !Number.isFinite(v)) return out;
    return { ...out, suffix: (out.suffix ?? "") + " " + symbol };
  };
}

export function currency(symbol: string, asSuffix = false): ValueFormatter {
  const scaler = scaledUnits(1000, ["", "K", "M", "B", "T"]);
  return (v, d) => {
    const bad = nonFinite(v);
    if (bad) return bad;
    const neg = v < 0;
    const out = scaler(Math.abs(v), d);
    if (asSuffix) out.suffix = `${out.suffix ?? ""}${symbol}`;
    else out.prefix = symbol;
    if (neg) out.prefix = `-${out.prefix ?? ""}`;
    return out;
  };
}

const short = scaledUnits(1000, [
  "",
  " K",
  " Mil",
  " Bil",
  " Tri",
  " Quadr",
  " Quint",
  " Sext",
  " Sept",
]);

// ---- time ---------------------------------------------------------------

export function toNanoSeconds(v: number, d?: DecimalCount): FormattedValue {
  const bad = nonFinite(v);
  if (bad) return bad;
  const a = Math.abs(v);
  if (a < 1000) return { text: toFixed(v, d), suffix: " ns" };
  if (a < 1e6) return toFixedScaled(v / 1e3, d, " µs");
  if (a < 1e9) return toFixedScaled(v / 1e6, d, " ms");
  if (a < 6e10) return toFixedScaled(v / 1e9, d, " s");
  if (a < 3.6e12) return toFixedScaled(v / 6e10, d, " min");
  if (a < 8.64e13) return toFixedScaled(v / 3.6e12, d, " hour");
  return toFixedScaled(v / 8.64e13, d, " day");
}

export function toMicroSeconds(v: number, d?: DecimalCount): FormattedValue {
  const bad = nonFinite(v);
  if (bad) return bad;
  const a = Math.abs(v);
  if (a < 1000) return { text: toFixed(v, d), suffix: " µs" };
  if (a < 1e6) return toFixedScaled(v / 1000, d, " ms");
  return toFixedScaled(v / 1e6, d, " s");
}

export function toMilliSeconds(v: number, d?: DecimalCount): FormattedValue {
  const bad = nonFinite(v);
  if (bad) return bad;
  const a = Math.abs(v);
  if (a < 1000) return { text: toFixed(v, d), suffix: " ms" };
  if (a < 60000) return toFixedScaled(v / 1000, d, " s");
  if (a < 3600000) return toFixedScaled(v / 60000, d, " min");
  if (a < 86400000) return toFixedScaled(v / 3600000, d, " hour");
  if (a < 31536000000) return toFixedScaled(v / 86400000, d, " day");
  return toFixedScaled(v / 31536000000, d, " year");
}

export function toSeconds(v: number, d?: DecimalCount): FormattedValue {
  const bad = nonFinite(v);
  if (bad) return bad;
  if (v === 0) return { text: "0", suffix: " s" };
  const a = Math.abs(v);
  if (a < 0.000001) return toFixedScaled(v * 1e9, d, " ns");
  if (a < 0.001) return toFixedScaled(v * 1e6, d, " µs");
  if (a < 1) return toFixedScaled(v * 1e3, d, " ms");
  if (a < 60) return { text: toFixed(v, d), suffix: " s" };
  if (a < 3600) return toFixedScaled(v / 60, d, " min");
  if (a < 86400) return toFixedScaled(v / 3600, d, " hour");
  if (a < 604800) return toFixedScaled(v / 86400, d, " day");
  if (a < 31536000) return toFixedScaled(v / 604800, d, " week");
  return toFixedScaled(v / 3.15569e7, d, " year");
}

export function toMinutes(v: number, d?: DecimalCount): FormattedValue {
  const bad = nonFinite(v);
  if (bad) return bad;
  const a = Math.abs(v);
  if (a < 60) return { text: toFixed(v, d), suffix: " min" };
  if (a < 1440) return toFixedScaled(v / 60, d, " hour");
  if (a < 10080) return toFixedScaled(v / 1440, d, " day");
  if (a < 604800) return toFixedScaled(v / 10080, d, " week");
  return toFixedScaled(v / 5.25948e5, d, " year");
}

export function toHours(v: number, d?: DecimalCount): FormattedValue {
  const bad = nonFinite(v);
  if (bad) return bad;
  const a = Math.abs(v);
  if (a < 24) return { text: toFixed(v, d), suffix: " hour" };
  if (a < 168) return toFixedScaled(v / 24, d, " day");
  if (a < 8760) return toFixedScaled(v / 168, d, " week");
  return toFixedScaled(v / 8760, d, " year");
}

export function toDays(v: number, d?: DecimalCount): FormattedValue {
  const bad = nonFinite(v);
  if (bad) return bad;
  const a = Math.abs(v);
  if (a < 7) return { text: toFixed(v, d), suffix: " day" };
  if (a < 365) return toFixedScaled(v / 7, d, " week");
  return toFixedScaled(v / 365, d, " year");
}

const INTERVAL_S: [string, number][] = [
  ["year", 31536000],
  ["month", 2592000],
  ["week", 604800],
  ["day", 86400],
  ["hour", 3600],
  ["minute", 60],
  ["second", 1],
  ["millisecond", 0.001],
];

// toDuration writes "1 hour, 1 minute": the largest unit, then decimals
// more units.
export function toDuration(
  size: number,
  decimals: DecimalCount,
  scale: "second" | "millisecond",
): FormattedValue {
  const bad = nonFinite(size);
  if (bad) return bad;
  if (size === 0) return { text: "0", suffix: " " + scale + "s" };
  if (size < 0) {
    const v = toDuration(-size, decimals, scale);
    return { ...v, suffix: (v.suffix ?? "") + " ago" };
  }
  let ms = size * (scale === "second" ? 1000 : 1);
  const parts: string[] = [];
  let started = false;
  let left = decimals ?? 0;
  for (let i = 0; i < INTERVAL_S.length && left >= 0; i++) {
    const interval = INTERVAL_S[i][1] * 1000;
    const value = ms / interval;
    if (value >= 1 || started) {
      started = true;
      const floor = Math.floor(value);
      parts.push(`${floor} ${INTERVAL_S[i][0]}${floor !== 1 ? "s" : ""}`);
      ms = ms % interval;
      left--;
    }
  }
  return { text: parts.join(", ") || "0 " + scale + "s" };
}

// toClock-style formats are not offered; dtdurations covers the use.

// ---- dates --------------------------------------------------------------

const pad = (n: number, w = 2) => String(n).padStart(w, "0");

function zonedParts(ms: number, timeZone?: string) {
  if (!timeZone || timeZone === "browser") {
    const d = new Date(ms);
    return {
      y: d.getFullYear(),
      mo: d.getMonth() + 1,
      d: d.getDate(),
      h: d.getHours(),
      mi: d.getMinutes(),
      s: d.getSeconds(),
    };
  }
  if (timeZone === "utc" || timeZone === "UTC") {
    const d = new Date(ms);
    return {
      y: d.getUTCFullYear(),
      mo: d.getUTCMonth() + 1,
      d: d.getUTCDate(),
      h: d.getUTCHours(),
      mi: d.getUTCMinutes(),
      s: d.getUTCSeconds(),
    };
  }
  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone,
      hourCycle: "h23",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    }).formatToParts(new Date(ms));
    const get = (t: string) =>
      Number(parts.find((p) => p.type === t)?.value ?? 0);
    return {
      y: get("year"),
      mo: get("month"),
      d: get("day"),
      h: get("hour") % 24,
      mi: get("minute"),
      s: get("second"),
    };
  } catch {
    return zonedParts(ms);
  }
}

export function dateTimeIso(ms: number, timeZone?: string) {
  const p = zonedParts(ms, timeZone);
  return `${p.y}-${pad(p.mo)}-${pad(p.d)} ${pad(p.h)}:${pad(p.mi)}:${pad(p.s)}`;
}

export function fromNow(ms: number, now = Date.now()): string {
  const diff = (ms - now) / 1000;
  const a = Math.abs(diff);
  const say = (n: number, unit: string) => {
    const r = Math.round(n);
    const words =
      r === 1 ? (unit === "hour" ? "an hour" : `a ${unit}`) : `${r} ${unit}s`;
    return diff < 0 ? `${words} ago` : `in ${words}`;
  };
  if (a < 45) return diff < 0 ? "a few seconds ago" : "in a few seconds";
  if (a < 2700) return say(a / 60, "minute");
  if (a < 79200) return say(a / 3600, "hour");
  if (a < 2246400) return say(a / 86400, "day");
  if (a < 29808000) return say(a / 2592000, "month");
  return say(a / 31536000, "year");
}

// ---- registry -----------------------------------------------------------

const bool =
  (t: string, f: string): ValueFormatter =>
  (v) => ({ text: v ? t : f });

const formats: Record<string, ValueFormatter> = {
  none: toFixedUnit(""),
  short,
  string: (v) => ({ text: v === null || v === undefined ? "" : String(v) }),
  percent: (v, d) => nonFinite(v) ?? { text: toFixed(v, d), suffix: "%" },
  percentunit: (v, d) =>
    nonFinite(v) ?? { text: toFixed(100 * v, d), suffix: "%" },
  humidity: toFixedUnit("%H"),
  dB: toFixedUnit("dB"),
  hex0x: (v) =>
    nonFinite(v) ?? { text: "0x" + Math.round(v).toString(16).toUpperCase() },
  hex: (v) =>
    nonFinite(v) ?? { text: Math.round(v).toString(16).toUpperCase() },
  sci: (v, d) => nonFinite(v) ?? { text: v.toExponential(d ?? undefined) },
  locale: (v, d) =>
    nonFinite(v) ?? {
      text: v.toLocaleString(undefined, { maximumFractionDigits: d ?? 3 }),
    },
  // data (IEC and SI)
  bits: binaryPrefix("b"),
  bytes: binaryPrefix("B"),
  kbytes: binaryPrefix("B", 1),
  mbytes: binaryPrefix("B", 2),
  gbytes: binaryPrefix("B", 3),
  tbytes: binaryPrefix("B", 4),
  pbytes: binaryPrefix("B", 5),
  decbits: SIPrefix("b"),
  decbytes: SIPrefix("B"),
  deckbytes: SIPrefix("B", 1),
  decmbytes: SIPrefix("B", 2),
  decgbytes: SIPrefix("B", 3),
  dectbytes: SIPrefix("B", 4),
  decpbytes: SIPrefix("B", 5),
  // data rate
  pps: SIPrefix("p/s"),
  binbps: binaryPrefix("b/s"),
  bps: SIPrefix("b/s"),
  binBps: binaryPrefix("B/s"),
  Bps: SIPrefix("B/s"),
  Kibits: binaryPrefix("b/s", 1),
  Kbits: SIPrefix("b/s", 1),
  KiBs: binaryPrefix("B/s", 1),
  KBs: SIPrefix("B/s", 1),
  Mibits: binaryPrefix("b/s", 2),
  Mbits: SIPrefix("b/s", 2),
  MiBs: binaryPrefix("B/s", 2),
  MBs: SIPrefix("B/s", 2),
  Gibits: binaryPrefix("b/s", 3),
  Gbits: SIPrefix("b/s", 3),
  GiBs: binaryPrefix("B/s", 3),
  GBs: SIPrefix("B/s", 3),
  Tibits: binaryPrefix("b/s", 4),
  Tbits: SIPrefix("b/s", 4),
  TiBs: binaryPrefix("B/s", 4),
  TBs: SIPrefix("B/s", 4),
  // throughput
  cps: simpleCountUnit("c/s"),
  ops: simpleCountUnit("ops/s"),
  reqps: simpleCountUnit("req/s"),
  rps: simpleCountUnit("rd/s"),
  wps: simpleCountUnit("wr/s"),
  iops: simpleCountUnit("io/s"),
  eps: simpleCountUnit("evt/s"),
  mps: simpleCountUnit("msg/s"),
  recps: simpleCountUnit("rec/s"),
  rowsps: simpleCountUnit("rows/s"),
  cpm: simpleCountUnit("c/m"),
  opm: simpleCountUnit("ops/m"),
  reqpm: simpleCountUnit("req/m"),
  rpm: simpleCountUnit("rd/m"),
  wpm: simpleCountUnit("wr/m"),
  // time
  hertz: SIPrefix("Hz"),
  ns: toNanoSeconds,
  µs: toMicroSeconds,
  us: toMicroSeconds,
  ms: toMilliSeconds,
  s: toSeconds,
  m: toMinutes,
  h: toHours,
  d: toDays,
  dtdurations: (v, d) => toDuration(v, d, "second"),
  dtdurationms: (v, d) => toDuration(v, d, "millisecond"),
  // date and time
  dateTimeAsIso: (v, _d, tz) => nonFinite(v) ?? { text: dateTimeIso(v, tz) },
  dateTimeAsSystem: (v) => nonFinite(v) ?? { text: formatDateTime(v) },
  dateTimeFromNow: (v) => nonFinite(v) ?? { text: fromNow(v) },
  // temperature
  celsius: toFixedUnit("°C"),
  fahrenheit: toFixedUnit("°F"),
  kelvin: toFixedUnit("K"),
  // currency
  currencyUSD: currency("$"),
  currencyEUR: currency("€"),
  currencyGBP: currency("£"),
  currencyJPY: currency("¥"),
  currencyCHF: currency("CHF"),
  currencyINR: currency("₹"),
  // length, mass, energy
  lengthmm: SIPrefix("m", -1),
  lengthm: SIPrefix("m"),
  lengthkm: SIPrefix("m", 1),
  lengthft: toFixedUnit("ft"),
  lengthmi: toFixedUnit("mi"),
  massmg: SIPrefix("g", -1),
  massg: SIPrefix("g"),
  masskg: SIPrefix("g", 1),
  massKg: SIPrefix("g", 1),
  masst: toFixedUnit("t"),
  volt: SIPrefix("V"),
  mvolt: SIPrefix("V", -1),
  kvolt: SIPrefix("V", 1),
  amp: SIPrefix("A"),
  mamp: SIPrefix("A", -1),
  watt: SIPrefix("W"),
  kwatt: SIPrefix("W", 1),
  mwatt: SIPrefix("W", -1),
  voltamp: SIPrefix("VA"),
  joule: SIPrefix("J"),
  watth: SIPrefix("Wh"),
  kwatth: SIPrefix("Wh", 1),
  kwh: SIPrefix("Wh", 1),
  ohm: SIPrefix("Ω"),
  // boolean
  bool: bool("True", "False"),
  bool_yes_no: bool("Yes", "No"),
  bool_on_off: bool("On", "Off"),
};

// getValueFormat returns the formatter for a unit id. Grafana's custom
// forms work too: "suffix:<x>", "prefix:<x>", "si:<x>", "count:<x>",
// "currency:<x>"; any other text becomes a suffix.
// CustomUnit is a dashboard's own unit (look.units): a fixed prefix or
// suffix, a scale factor and optional steps such as 1000 "k". Data only;
// no code. Fields use it as "custom:<id>".
export type CustomUnit = {
  id: string;
  name?: string;
  prefix?: string;
  suffix?: string;
  factor?: number;
  decimals?: number;
  steps?: { factor: number; symbol: string }[];
};

let customUnits = new Map<string, CustomUnit>();

// setCustomUnits registers the shown dashboard's units (null clears them).
export function setCustomUnits(list: CustomUnit[] | null | undefined) {
  customUnits = new Map((list ?? []).map((u) => [u.id, u]));
}

export const customUnitList = () => [...customUnits.values()];

export function customFormat(u: CustomUnit): ValueFormatter {
  const steps = [...(u.steps ?? [])]
    .filter((s) => Number.isFinite(s.factor) && s.factor > 0)
    .sort((a, b) => b.factor - a.factor);
  return (value, decimals) => {
    if (value === null || value === undefined || !Number.isFinite(value))
      return { text: String(value ?? "") };
    let v = value * (u.factor || 1),
      symbol = "";
    for (const s of steps)
      if (Math.abs(v) >= s.factor) {
        v /= s.factor;
        symbol = s.symbol;
        break;
      }
    return {
      prefix: u.prefix || undefined,
      text: toFixed(v, decimals ?? u.decimals),
      suffix: symbol + (u.suffix ?? "") || undefined,
    };
  };
}

export function getValueFormat(id?: string | null): ValueFormatter {
  if (!id) return formats.none;
  if (id.startsWith("custom:")) {
    const u = customUnits.get(id.slice(7));
    if (u) return customFormat(u);
  }
  const f = formats[id];
  if (f) return f;
  const i = id.indexOf(":");
  if (i > 0) {
    const kind = id.slice(0, i),
      sub = id.slice(i + 1);
    switch (kind) {
      case "suffix":
        return toFixedUnit(sub);
      case "prefix":
        return toFixedUnit(sub, true);
      case "si": {
        const offset = SI.indexOf(sub[0] ?? "");
        return offset > 0 && sub.length > 1
          ? SIPrefix(sub.slice(1), offset - SI_BASE)
          : SIPrefix(sub);
      }
      case "count":
        return simpleCountUnit(sub);
      case "currency":
        return currency(sub);
      case "bool":
        return bool(sub.split("/")[0] ?? "True", sub.split("/")[1] ?? "False");
    }
  }
  return toFixedUnit(id);
}

export const isKnownUnit = (id: string) => id in formats;

export function formatValue(
  value: number,
  unit?: string | null,
  decimals?: DecimalCount,
  timeZone?: string,
): string {
  return formattedValueToString(
    getValueFormat(unit)(value, decimals, timeZone),
  );
}

// unitCategories lists units for the unit picker, in Grafana's grouping.
export const unitCategories: {
  name: string;
  units: { id: string; name: string }[];
}[] = [
  {
    name: "Misc",
    units: [
      { id: "none", name: "Number" },
      { id: "short", name: "Short" },
      { id: "string", name: "String" },
      { id: "percent", name: "Percent (0-100)" },
      { id: "percentunit", name: "Percent (0.0-1.0)" },
      { id: "locale", name: "Locale format" },
      { id: "sci", name: "Scientific notation" },
      { id: "hex", name: "Hexadecimal" },
      { id: "hex0x", name: "Hexadecimal (0x)" },
      { id: "dB", name: "Decibel" },
      { id: "humidity", name: "Humidity (%H)" },
    ],
  },
  {
    name: "Data",
    units: [
      { id: "bytes", name: "bytes (IEC)" },
      { id: "decbytes", name: "bytes (SI)" },
      { id: "bits", name: "bits (IEC)" },
      { id: "decbits", name: "bits (SI)" },
      { id: "kbytes", name: "kibibytes" },
      { id: "deckbytes", name: "kilobytes" },
      { id: "mbytes", name: "mebibytes" },
      { id: "decmbytes", name: "megabytes" },
      { id: "gbytes", name: "gibibytes" },
      { id: "decgbytes", name: "gigabytes" },
      { id: "tbytes", name: "tebibytes" },
      { id: "dectbytes", name: "terabytes" },
    ],
  },
  {
    name: "Data rate",
    units: [
      { id: "pps", name: "packets/sec" },
      { id: "bps", name: "bits/sec (SI)" },
      { id: "binbps", name: "bits/sec (IEC)" },
      { id: "Bps", name: "bytes/sec (SI)" },
      { id: "binBps", name: "bytes/sec (IEC)" },
      { id: "KBs", name: "kilobytes/sec" },
      { id: "KiBs", name: "kibibytes/sec" },
      { id: "Kbits", name: "kilobits/sec" },
      { id: "MBs", name: "megabytes/sec" },
      { id: "MiBs", name: "mebibytes/sec" },
      { id: "Mbits", name: "megabits/sec" },
      { id: "GBs", name: "gigabytes/sec" },
      { id: "Gbits", name: "gigabits/sec" },
    ],
  },
  {
    name: "Throughput",
    units: [
      { id: "ops", name: "ops/sec (ops)" },
      { id: "reqps", name: "requests/sec (rps)" },
      { id: "rps", name: "reads/sec (rps)" },
      { id: "wps", name: "writes/sec (wps)" },
      { id: "iops", name: "I/O ops/sec (iops)" },
      { id: "eps", name: "events/sec" },
      { id: "mps", name: "messages/sec" },
      { id: "cps", name: "counts/sec" },
      { id: "opm", name: "ops/min" },
      { id: "reqpm", name: "requests/min" },
    ],
  },
  {
    name: "Time",
    units: [
      { id: "hertz", name: "Hertz (1/s)" },
      { id: "ns", name: "nanoseconds (ns)" },
      { id: "µs", name: "microseconds (µs)" },
      { id: "ms", name: "milliseconds (ms)" },
      { id: "s", name: "seconds (s)" },
      { id: "m", name: "minutes (m)" },
      { id: "h", name: "hours (h)" },
      { id: "d", name: "days (d)" },
      { id: "dtdurationms", name: "duration (ms)" },
      { id: "dtdurations", name: "duration (s)" },
    ],
  },
  {
    name: "Date and time",
    units: [
      { id: "dateTimeAsIso", name: "Datetime ISO" },
      { id: "dateTimeAsSystem", name: "Datetime default" },
      { id: "dateTimeFromNow", name: "From now" },
    ],
  },
  {
    name: "Temperature",
    units: [
      { id: "celsius", name: "Celsius (°C)" },
      { id: "fahrenheit", name: "Fahrenheit (°F)" },
      { id: "kelvin", name: "Kelvin (K)" },
    ],
  },
  {
    name: "Currency",
    units: [
      { id: "currencyUSD", name: "Dollars ($)" },
      { id: "currencyEUR", name: "Euro (€)" },
      { id: "currencyGBP", name: "Pounds (£)" },
      { id: "currencyJPY", name: "Yen (¥)" },
    ],
  },
  {
    name: "Physical",
    units: [
      { id: "lengthmm", name: "millimetre (mm)" },
      { id: "lengthm", name: "metre (m)" },
      { id: "lengthkm", name: "kilometre (km)" },
      { id: "massg", name: "gram (g)" },
      { id: "massKg", name: "kilogram (kg)" },
      { id: "volt", name: "Volt (V)" },
      { id: "amp", name: "Ampere (A)" },
      { id: "watt", name: "Watt (W)" },
      { id: "kwatt", name: "Kilowatt (kW)" },
      { id: "joule", name: "Joule (J)" },
      { id: "watth", name: "Watt-hour (Wh)" },
      { id: "kwatth", name: "Kilowatt-hour (kWh)" },
    ],
  },
  {
    name: "Boolean",
    units: [
      { id: "bool", name: "True / False" },
      { id: "bool_yes_no", name: "Yes / No" },
      { id: "bool_on_off", name: "On / Off" },
    ],
  },
];
