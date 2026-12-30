// The one place the web app turns times into text. Every date and time a
// page shows goes through formatDateTime, formatDate or formatTime here,
// which apply the person's date and time preferences: their own choice,
// else the instance default, else the browser ("auto" at both levels).
// API values stay ISO 8601 in UTC; this is display only.
// scripts/check-dates.mjs fails when other code formats dates itself.

export type DateFormat = "auto" | "ymd" | "dmy" | "mdy" | "dmony";
export type Clock = "auto" | "12" | "24";
export type WeekStart = "auto" | "monday" | "sunday" | "saturday";

export type DateTimePrefs = {
  /** "auto" (the browser's zone) or an IANA zone such as Europe/Berlin. */
  timeZone: string;
  dateFormat: DateFormat;
  clock: Clock;
  weekStart: WeekStart;
};

export const autoPrefs: DateTimePrefs = {
  timeZone: "auto",
  dateFormat: "auto",
  clock: "auto",
  weekStart: "auto",
};

export const dateFormats: readonly DateFormat[] = [
  "auto",
  "ymd",
  "dmy",
  "mdy",
  "dmony",
];
export const clocks: readonly Clock[] = ["auto", "12", "24"];
export const weekStarts: readonly WeekStart[] = [
  "auto",
  "monday",
  "sunday",
  "saturday",
];

// validZone says whether Intl knows an IANA zone name.
export function validZone(zone: string): boolean {
  if (!zone) return false;
  try {
    new Intl.DateTimeFormat("en", { timeZone: zone });
    return true;
  } catch {
    return false;
  }
}

// parsePrefs reads stored or received preferences, keeping only known
// values; anything else is "auto".
export function parsePrefs(v: unknown): DateTimePrefs {
  const o = (v && typeof v === "object" ? v : {}) as Record<string, unknown>;
  const pick = <T extends string>(x: unknown, allowed: readonly T[]): T =>
    allowed.includes(x as T) ? (x as T) : allowed[0];
  const zone = typeof o.timeZone === "string" ? o.timeZone : "auto";
  return {
    timeZone: zone !== "auto" && validZone(zone) ? zone : "auto",
    dateFormat: pick(o.dateFormat, dateFormats),
    clock: pick(o.clock, clocks),
    weekStart: pick(o.weekStart, weekStarts),
  };
}

// mergePrefs applies the person's own choice over the instance default,
// field by field; "auto" in the person's choice means "use the default".
export function mergePrefs(
  own: DateTimePrefs,
  instance: DateTimePrefs,
): DateTimePrefs {
  const one = <K extends keyof DateTimePrefs>(k: K) =>
    own[k] !== "auto" ? own[k] : instance[k];
  return {
    timeZone: one("timeZone"),
    dateFormat: one("dateFormat"),
    clock: one("clock"),
    weekStart: one("weekStart"),
  };
}

// The saved preferences: the person's own and the instance default, read
// from Core at sign-in (loadDateTimePrefs) and kept in this browser so the
// first paint already uses them.
const cacheKey = "wmi-datetime";
let own: DateTimePrefs = autoPrefs;
let instance: DateTimePrefs = autoPrefs;
let effective: DateTimePrefs = autoPrefs;

function readCache() {
  try {
    const raw =
      typeof localStorage === "undefined"
        ? null
        : localStorage.getItem(cacheKey);
    if (!raw) return;
    const v = JSON.parse(raw) as { own?: unknown; instance?: unknown };
    own = parsePrefs(v.own);
    instance = parsePrefs(v.instance);
    effective = mergePrefs(own, instance);
  } catch {
    // A damaged or refused cache: the browser's own settings apply.
  }
}
readCache();

/** The preferences in effect: the person's own over the instance default. */
export const dateTimePrefs = () => effective;
/** The person's own choice and the instance default, as saved. */
export const savedDateTimePrefs = () => ({ own, instance });

export const dateTimeEvent = "wmi-datetime";

// setDateTimePrefs replaces the saved preferences and tells every page to
// draw its times again.
export function setDateTimePrefs(next: {
  own?: DateTimePrefs;
  instance?: DateTimePrefs;
}) {
  if (next.own) own = parsePrefs(next.own);
  if (next.instance) instance = parsePrefs(next.instance);
  effective = mergePrefs(own, instance);
  formatters.clear();
  try {
    localStorage.setItem(cacheKey, JSON.stringify({ own, instance }));
  } catch {
    // Private windows may refuse storage; the choice lasts for this page.
  }
  if (typeof window !== "undefined")
    window.dispatchEvent(new Event(dateTimeEvent));
}

if (typeof window !== "undefined")
  window.addEventListener("storage", (e) => {
    if (e.key !== cacheKey) return;
    readCache();
    formatters.clear();
    window.dispatchEvent(new Event(dateTimeEvent));
  });

// preferredZone is the zone times are shown in: the chosen IANA zone, or
// undefined for the browser's own.
export function preferredZone(p = effective): string | undefined {
  return p.timeZone === "auto" ? undefined : p.timeZone;
}

// browserZone names the browser's own zone.
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

// shownZone names the zone times are shown in, never "auto".
export const shownZone = (p = effective) => preferredZone(p) ?? browserZone();

// Locales whose week starts on Sunday or Saturday when the browser cannot
// say (Intl.Locale weekInfo is not everywhere yet).
const sundayRegions = new Set(
  "US CA MX BR JP KR TW HK IL PH SA ZA IN ID TH KE GT HN NI PA PE PR VE CO DO SV PY BZ JM ZW BS AG"
    .split(" ")
    .map((r) => r),
);
const saturdayRegions = new Set(
  "AE AF BH DJ DZ EG IQ IR JO KW LY OM QA SD SY".split(" "),
);

// firstDayOfWeek is the day weeks start on, 0 for Sunday to 6 for Saturday.
export function firstDayOfWeek(p = effective, locale?: string): number {
  if (p.weekStart === "monday") return 1;
  if (p.weekStart === "sunday") return 0;
  if (p.weekStart === "saturday") return 6;
  const tag =
    locale ??
    (typeof navigator !== "undefined" ? navigator.language : "") ??
    "en";
  try {
    const l = new Intl.Locale(tag || "en") as Intl.Locale & {
      weekInfo?: { firstDay: number };
      getWeekInfo?: () => { firstDay: number };
    };
    const info = l.getWeekInfo?.() ?? l.weekInfo;
    if (info?.firstDay) return info.firstDay % 7;
    const region = l.maximize().region ?? "";
    if (sundayRegions.has(region)) return 0;
    if (saturdayRegions.has(region)) return 6;
  } catch {
    // An unknown locale: Monday, the ISO week.
  }
  return 1;
}

// weekdayOrder lists the days 0 (Sunday) to 6 in the order a week shows
// them.
export function weekdayOrder(p = effective): number[] {
  const first = firstDayOfWeek(p);
  return Array.from({ length: 7 }, (_, i) => (first + i) % 7);
}

// inWeekOrder lists seven per-day items (list[0] is the day startsOn, 0 for
// Sunday) in the order a week shows them, each with its index in list.
export function inWeekOrder<T>(
  list: readonly T[],
  startsOn = 0,
  p = effective,
): [T, number][] {
  return weekdayOrder(p).map((day) => {
    const i = (day - startsOn + 7) % 7;
    return [list[i], i];
  });
}

// weekStartBefore is the start of the week holding a local date.
export function weekStartBefore(day: Date, p = effective): Date {
  const back = (day.getDay() - firstDayOfWeek(p) + 7) % 7;
  return new Date(day.getFullYear(), day.getMonth(), day.getDate() - back);
}

type When = Date | string | number | null | undefined;
type Options = Intl.DateTimeFormatOptions;

const formatters = new Map<string, Intl.DateTimeFormat>();
function intl(options: Options): Intl.DateTimeFormat {
  const key = JSON.stringify(options);
  let f = formatters.get(key);
  if (!f) {
    try {
      f = new Intl.DateTimeFormat(undefined, options);
    } catch {
      // An unknown zone saved earlier: fall back to the browser's.
      const { timeZone: _, ...rest } = options;
      f = new Intl.DateTimeFormat(undefined, rest);
    }
    formatters.set(key, f);
  }
  return f;
}

const toDate = (v: When): Date | null => {
  if (v === null || v === undefined || v === "") return null;
  const d = v instanceof Date ? v : new Date(v);
  return Number.isNaN(d.getTime()) ? null : d;
};

const dateFields = ["year", "month", "day", "weekday", "era"] as const;
const timeFields = [
  "hour",
  "minute",
  "second",
  "fractionalSecondDigits",
  "dayPeriod",
] as const;
const has = (o: Options, keys: readonly string[]) =>
  keys.some((k) => (o as Record<string, unknown>)[k] !== undefined);

// expand turns dateStyle and timeStyle into fields, so the parts can be
// laid out in the chosen date format and clock.
function expand(o: Options): Options {
  const out: Options = { ...o };
  const ds = o.dateStyle,
    ts = o.timeStyle;
  delete out.dateStyle;
  delete out.timeStyle;
  if (ds) {
    out.year = "numeric";
    out.month = ds === "short" ? "numeric" : ds === "medium" ? "short" : "long";
    out.day = "numeric";
    if (ds === "full") out.weekday = "long";
  }
  if (ts) {
    out.hour = "numeric";
    out.minute = "2-digit";
    if (ts !== "short") out.second = "2-digit";
    if (ts === "long" || ts === "full") out.timeZoneName = "short";
  }
  return out;
}

// datetime, date and time follow toLocaleString, toLocaleDateString and
// toLocaleTimeString; fields follows Intl.DateTimeFormat (exactly the
// fields asked for, else the date).
type Kind = "datetime" | "date" | "time" | "fields";

function withDefaults(kind: Kind, o: Options): Options {
  const out = { ...o };
  const dated = has(out, dateFields) || out.dateStyle;
  const timed = has(out, timeFields) || out.timeStyle;
  if (kind === "fields") {
    if (!dated && !timed) {
      out.year = "numeric";
      out.month = "numeric";
      out.day = "numeric";
    }
    return out;
  }
  if (kind !== "time" && !dated && !(kind === "datetime" && timed)) {
    out.year = "numeric";
    out.month = "numeric";
    out.day = "numeric";
  }
  if (kind !== "date" && !timed && !(kind === "datetime" && dated)) {
    out.hour = "numeric";
    out.minute = "2-digit";
    out.second = "2-digit";
  }
  return out;
}

const pad = (s: string) => s.padStart(2, "0");

// format lays out one moment with the preferences.
function format(kind: Kind, v: When, options: Options = {}, p = effective) {
  const d = toDate(v);
  if (!d) return "";
  let o = withDefaults(kind, options);
  // The caller's zone (such as UTC for a chart in UTC) wins; otherwise
  // the preferred zone.
  if (o.timeZone === undefined && p.timeZone !== "auto")
    o.timeZone = p.timeZone;
  const timed = has(o, timeFields) || !!o.timeStyle;
  if (timed && p.clock !== "auto") {
    o = expand(o);
    delete o.hourCycle;
    o.hour12 = p.clock === "12";
  }
  const custom =
    p.dateFormat !== "auto" &&
    (o.dateStyle ? true : o.day !== undefined && o.month !== undefined);
  if (!custom) return intl(o).format(d);
  o = expand(o);
  // The date in the chosen layout, from its parts in the shown zone.
  const parts: Record<string, string> = {};
  for (const part of intl({
    timeZone: o.timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(d))
    parts[part.type] = part.value;
  const y = parts.year,
    m = pad(parts.month),
    day = pad(parts.day);
  const withYear = o.year !== undefined;
  let date: string;
  switch (p.dateFormat) {
    case "ymd":
      date = withYear ? `${y}-${m}-${day}` : `${m}-${day}`;
      break;
    case "dmy":
      date = withYear ? `${day}/${m}/${y}` : `${day}/${m}`;
      break;
    case "mdy":
      date = withYear ? `${m}/${day}/${y}` : `${m}/${day}`;
      break;
    default: {
      const name = intl({
        timeZone: o.timeZone,
        month: o.month === "long" ? "long" : "short",
      }).format(d);
      date = `${Number(parts.day)} ${name}` + (withYear ? ` ${y}` : "");
    }
  }
  if (o.weekday)
    date =
      intl({ timeZone: o.timeZone, weekday: o.weekday }).format(d) + " " + date;
  if (!has(o, timeFields) && !o.timeZoneName) return date;
  const t: Options = { timeZone: o.timeZone };
  for (const k of [...timeFields, "hour12", "hourCycle", "timeZoneName"])
    if ((o as Record<string, unknown>)[k] !== undefined)
      (t as Record<string, unknown>)[k] = (o as Record<string, unknown>)[k];
  if (!has(t, timeFields)) {
    // Only the zone's name was asked for alongside the date.
    const zone = intl({ ...t, hour: "numeric" })
      .formatToParts(d)
      .find((x) => x.type === "timeZoneName")?.value;
    return zone ? `${date} ${zone}` : date;
  }
  return `${date} ${intl(t).format(d)}`;
}

/** A date and time, as toLocaleString would show it, with the preferences. */
export const formatDateTime = (v: When, options?: Options, p?: DateTimePrefs) =>
  format("datetime", v, options, p);
/** A date, as toLocaleDateString would show it, with the preferences. */
export const formatDate = (v: When, options?: Options, p?: DateTimePrefs) =>
  format("date", v, options, p);
/** A time of day, as toLocaleTimeString would show it, with the preferences. */
export const formatTime = (v: When, options?: Options, p?: DateTimePrefs) =>
  format("time", v, options, p);
/** Exactly the fields asked for, as Intl.DateTimeFormat, with the preferences. */
export const formatFields = (v: When, options?: Options, p?: DateTimePrefs) =>
  format("fields", v, options, p);

// formatParts gives Intl's parts of a moment in the preferred zone and
// clock, for code that lays out its own label (such as chart axes).
export function formatParts(v: When, options: Options, p = effective) {
  const d = toDate(v);
  if (!d) return [];
  const o: Options = { ...options };
  if (o.timeZone === undefined && p.timeZone !== "auto")
    o.timeZone = p.timeZone;
  if (has(o, timeFields) && p.clock !== "auto") {
    delete o.hourCycle;
    o.hour12 = p.clock === "12";
  }
  return intl(o).formatToParts(d);
}

// formatRelative says how long ago (or until) a moment is, in words; the
// exact time is formatDateTime's.
export function formatRelative(v: When, now = Date.now()): string {
  const d = toDate(v);
  if (!d) return "";
  const diff = Math.round((now - d.getTime()) / 1000);
  const future = diff < -1;
  const seconds = Math.abs(diff);
  const say = (n: number, unit: string) => {
    const words = `${n} ${unit}${n === 1 ? "" : "s"}`;
    return future ? `in ${words}` : `${words} ago`;
  };
  if (seconds < 45) return seconds <= 1 ? "just now" : say(seconds, "second");
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return say(minutes, "minute");
  const hours = Math.round(minutes / 60);
  if (hours < 48) return say(hours, "hour");
  return say(Math.round(hours / 24), "day");
}

/** formatRelativeShort is formatRelative for a narrow column: "now", "12m",
 * "3h" or "2d", and "in 5m" for a moment to come. Give the full words to
 * assistive technology beside it. */
export function formatRelativeShort(v: When, now = Date.now()): string {
  const words = formatRelative(v, now);
  if (!words || words === "just now") return words && "now";
  const [, n, unit] = /(\d+) (\w)/.exec(words)!;
  return (words.startsWith("in ") ? "in " : "") + n + unit;
}

/** dayKeyIn names the day (YYYY-MM-DD) a moment falls on in a time zone:
 * for sorting and comparing, never for showing. */
export function dayKeyIn(zone: string): (at: number) => string {
  const f = new Intl.DateTimeFormat("en-CA", {
    timeZone: zone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  });
  return (at) => f.format(at);
}

/** wallTime reads a datetime-local field's value (2026-12-08T14:05) as the
 * moment those clocks show in a time zone; NaN when it is not a time. A
 * time the clocks skip in spring is read as the hour after it. */
export function wallTime(value: string, zone: string): number {
  const asUTC = Date.parse(value + (/T\d\d:\d\d$/.test(value) ? ":00Z" : "Z"));
  if (Number.isNaN(asUTC)) return NaN;
  const f = new Intl.DateTimeFormat("en-US", {
    timeZone: zone,
    hourCycle: "h23",
    year: "numeric",
    month: "numeric",
    day: "numeric",
    hour: "numeric",
    minute: "numeric",
    second: "numeric",
  });
  const offset = (at: number) => {
    const n: Record<string, number> = {};
    for (const p of f.formatToParts(at)) n[p.type] = Number(p.value);
    return (
      Date.UTC(n.year, n.month - 1, n.day, n.hour, n.minute, n.second) - at
    );
  };
  // The offset a day earlier and a day later: on a day the clocks change
  // they differ, and the one that gives the same clocks back is right.
  const day = 24 * 3600 * 1000,
    before = asUTC - offset(asUTC - day),
    after = asUTC - offset(asUTC + day);
  return before + offset(before) === asUTC || after + offset(after) !== asUTC
    ? before
    : after;
}

// zoneLabel names a zone with its current offset, such as
// "Europe/Berlin (UTC+01:00)".
export function zoneLabel(zone: string, at = new Date()): string {
  try {
    const name = new Intl.DateTimeFormat("en", {
      timeZone: zone,
      timeZoneName: "longOffset",
    })
      .formatToParts(at)
      .find((x) => x.type === "timeZoneName")?.value;
    return name ? `${zone} (${name.replace("GMT", "UTC") || "UTC"})` : zone;
  } catch {
    return zone;
  }
}

// timeZones lists the IANA zones the browser knows.
export function timeZones(): string[] {
  try {
    const f = (
      Intl as unknown as { supportedValuesOf?: (k: string) => string[] }
    ).supportedValuesOf;
    if (f) {
      const list = f("timeZone");
      return list.includes("UTC") ? list : ["UTC", ...list];
    }
  } catch {
    // Older browsers.
  }
  return [
    "UTC",
    "Europe/London",
    "Europe/Berlin",
    "Europe/Paris",
    "America/New_York",
    "America/Chicago",
    "America/Denver",
    "America/Los_Angeles",
    "America/Sao_Paulo",
    "Asia/Tokyo",
    "Asia/Kolkata",
    "Asia/Singapore",
    "Australia/Sydney",
  ];
}
