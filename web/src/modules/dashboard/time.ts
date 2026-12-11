// Dashboard time: Grafana's relative ranges ("now-6h", "now-1d/d",
// "now/w"), absolute times (ms or ISO), time zones and refresh choices.

import {
  firstDayOfWeek,
  formatDateTime,
  formatFields,
  preferredZone,
} from "../../lib/datetime";
export type Range = { from: string; to: string };

export const timePresets: { label: string; from: string; to?: string }[] = [
  { label: "Last 5 minutes", from: "now-5m" },
  { label: "Last 15 minutes", from: "now-15m" },
  { label: "Last 30 minutes", from: "now-30m" },
  { label: "Last 1 hour", from: "now-1h" },
  { label: "Last 3 hours", from: "now-3h" },
  { label: "Last 6 hours", from: "now-6h" },
  { label: "Last 12 hours", from: "now-12h" },
  { label: "Last 24 hours", from: "now-24h" },
  { label: "Last 2 days", from: "now-2d" },
  { label: "Last 7 days", from: "now-7d" },
  { label: "Last 30 days", from: "now-30d" },
  { label: "Last 90 days", from: "now-90d" },
  { label: "Last 6 months", from: "now-6M" },
  { label: "Last 1 year", from: "now-1y" },
  { label: "Today so far", from: "now/d", to: "now" },
  { label: "Today", from: "now/d", to: "now/d" },
  { label: "Yesterday", from: "now-1d/d", to: "now-1d/d" },
  { label: "This week so far", from: "now/w", to: "now" },
  { label: "Previous week", from: "now-1w/w", to: "now-1w/w" },
  { label: "This month so far", from: "now/M", to: "now" },
  { label: "Previous month", from: "now-1M/M", to: "now-1M/M" },
  { label: "This year so far", from: "now/y", to: "now" },
  { label: "This fiscal year so far", from: "now/fy", to: "now" },
];

// Refresh choices; the minimum is 5 seconds, and an administrator may raise
// it (Telemetry Storage, Live Data).
export const refreshChoices = [
  "",
  "5s",
  "10s",
  "15s",
  "30s",
  "1m",
  "5m",
  "15m",
  "30m",
  "1h",
  "2h",
  "1d",
];
export const MIN_REFRESH_SECONDS = 5;

const unitMs: Record<string, number> = {
  ms: 1,
  s: 1000,
  m: 60_000,
  h: 3_600_000,
  d: 86_400_000,
  w: 7 * 86_400_000,
  M: 30 * 86_400_000,
  y: 365 * 86_400_000,
};

// durationMs reads "30s", "5m", "1h", "1d"…; NaN when it is not one.
export function durationMs(s: string | undefined | null): number {
  const m = /^\s*(\d+(?:\.\d+)?)\s*(ms|s|m|h|d|w|M|y)\s*$/.exec(s ?? "");
  return m ? Number(m[1]) * unitMs[m[2]] : NaN;
}

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "0s";
  for (const [u, n] of [
    ["y", unitMs.y],
    ["w", unitMs.w],
    ["d", unitMs.d],
    ["h", unitMs.h],
    ["m", unitMs.m],
    ["s", unitMs.s],
  ] as const)
    if (ms >= n && ms % n === 0) return ms / n + u;
  if (ms >= 1000) return Math.round(ms / 1000) + "s";
  return Math.round(ms) + "ms";
}

// ---- Time zones ----

type Parts = {
  y: number;
  mo: number;
  d: number;
  h: number;
  mi: number;
  s: number;
  ms: number;
  wd: number;
};

const fmtCache = new Map<string, Intl.DateTimeFormat>();
function formatter(tz: string) {
  let f = fmtCache.get(tz);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      hourCycle: "h23",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      second: "numeric",
      weekday: "short",
    });
    fmtCache.set(tz, f);
  }
  return f;
}

// zone maps Grafana's names ("browser", "utc", "") to an IANA zone, or ""
// for the browser's own.
export function zone(tz: string | undefined): string {
  // The browser's zone is the person's chosen zone, when they chose one.
  if (!tz || tz === "browser") return preferredZone() ?? "";
  if (tz.toLowerCase() === "utc") return "UTC";
  try {
    formatter(tz);
    return tz;
  } catch {
    return "";
  }
}

const weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

function partsOf(ms: number, tz: string): Parts {
  if (!tz) {
    const d = new Date(ms);
    return {
      y: d.getFullYear(),
      mo: d.getMonth(),
      d: d.getDate(),
      h: d.getHours(),
      mi: d.getMinutes(),
      s: d.getSeconds(),
      ms: d.getMilliseconds(),
      wd: d.getDay(),
    };
  }
  const out: Record<string, string> = {};
  for (const p of formatter(tz).formatToParts(new Date(ms)))
    out[p.type] = p.value;
  return {
    y: Number(out.year),
    mo: Number(out.month) - 1,
    d: Number(out.day),
    h: Number(out.hour) % 24,
    mi: Number(out.minute),
    s: Number(out.second),
    ms: ((ms % 1000) + 1000) % 1000,
    wd: weekdays.indexOf(out.weekday),
  };
}

// fromParts turns wall-clock parts in tz back into ms.
function fromParts(p: Omit<Parts, "wd">, tz: string): number {
  if (!tz) return new Date(p.y, p.mo, p.d, p.h, p.mi, p.s, p.ms).getTime();
  const guess = Date.UTC(p.y, p.mo, p.d, p.h, p.mi, p.s, p.ms);
  let t = guess;
  for (let i = 0; i < 3; i++) {
    const q = partsOf(t, tz);
    const seen = Date.UTC(q.y, q.mo, q.d, q.h, q.mi, q.s, q.ms);
    t += guess - seen;
  }
  return t;
}

// startOf rounds down (or, with end, up to the last ms) to a unit.
function roundTo(
  ms: number,
  unit: string,
  end: boolean,
  tz: string,
  weekStart: number,
  fiscalMonth: number,
): number {
  const p = partsOf(ms, tz);
  let s: Omit<Parts, "wd"> = { ...p };
  let next: Omit<Parts, "wd">;
  switch (unit) {
    case "s":
      s = { ...p, ms: 0 };
      next = { ...s, s: s.s + 1 };
      break;
    case "m":
      s = { ...p, s: 0, ms: 0 };
      next = { ...s, mi: s.mi + 1 };
      break;
    case "h":
      s = { ...p, mi: 0, s: 0, ms: 0 };
      next = { ...s, h: s.h + 1 };
      break;
    case "d":
      s = { ...p, h: 0, mi: 0, s: 0, ms: 0 };
      next = { ...s, d: s.d + 1 };
      break;
    case "w": {
      const back = (p.wd - weekStart + 7) % 7;
      s = { ...p, d: p.d - back, h: 0, mi: 0, s: 0, ms: 0 };
      next = { ...s, d: s.d + 7 };
      break;
    }
    case "M":
      s = { ...p, d: 1, h: 0, mi: 0, s: 0, ms: 0 };
      next = { ...s, mo: s.mo + 1 };
      break;
    case "y":
      s = { ...p, mo: 0, d: 1, h: 0, mi: 0, s: 0, ms: 0 };
      next = { ...s, y: s.y + 1 };
      break;
    case "fy": {
      const y = p.mo >= fiscalMonth ? p.y : p.y - 1;
      s = { y, mo: fiscalMonth, d: 1, h: 0, mi: 0, s: 0, ms: 0 };
      next = { ...s, y: y + 1 };
      break;
    }
    default:
      return ms;
  }
  // Normalise overflowing parts through Date.UTC.
  const norm = (x: Omit<Parts, "wd">) => {
    const d = new Date(Date.UTC(x.y, x.mo, x.d, x.h, x.mi, x.s, x.ms));
    return {
      y: d.getUTCFullYear(),
      mo: d.getUTCMonth(),
      d: d.getUTCDate(),
      h: d.getUTCHours(),
      mi: d.getUTCMinutes(),
      s: d.getUTCSeconds(),
      ms: d.getUTCMilliseconds(),
    };
  };
  return end ? fromParts(norm(next), tz) - 1 : fromParts(norm(s), tz);
}

export type TimeOptions = {
  timezone?: string;
  weekStart?: string;
  fiscalYearStartMonth?: number;
  now?: number;
};

const weekStartOf = (w?: string) => {
  const i = [
    "sunday",
    "monday",
    "tuesday",
    "wednesday",
    "thursday",
    "friday",
    "saturday",
  ].indexOf((w ?? "").toLowerCase());
  // Unset: the person's first day of the week (lib/datetime.ts).
  return i < 0 ? firstDayOfWeek() : i;
};

// parseTime reads a time: now, now-6h, now-1d/d, now/w, ms, ISO. roundUp
// rounds "/unit" to the end of the unit (the "to" side). NaN when it is
// not a time.
export function parseTime(
  t: string | number | undefined,
  roundUp: boolean,
  o: TimeOptions = {},
): number {
  const now = o.now ?? Date.now();
  if (t === undefined || t === null) return NaN;
  if (typeof t === "number") return t;
  const s = String(t).trim();
  if (!s) return NaN;
  if (/^\d{9,}$/.test(s)) return Number(s);
  if (s.startsWith("now")) {
    let rest = s.slice(3);
    let ms = now;
    const tz = zone(o.timezone);
    while (rest) {
      const m = /^([+-])(\d+)(ms|s|m|h|d|w|M|y)/.exec(rest);
      if (m) {
        const n = Number(m[2]);
        const sign = m[1] === "-" ? -1 : 1;
        if (m[3] === "M" || m[3] === "y") {
          const p = partsOf(ms, tz);
          ms = fromParts(
            {
              ...p,
              mo: p.mo + (m[3] === "M" ? sign * n : 0),
              y: p.y + (m[3] === "y" ? sign * n : 0),
            },
            tz,
          );
        } else ms += sign * n * unitMs[m[3]];
        rest = rest.slice(m[0].length);
        continue;
      }
      const r = /^\/(fy|[smhdwMy])/.exec(rest);
      if (r) {
        ms = roundTo(
          ms,
          r[1],
          roundUp,
          tz,
          weekStartOf(o.weekStart),
          o.fiscalYearStartMonth ?? 0,
        );
        rest = rest.slice(r[0].length);
        continue;
      }
      return NaN;
    }
    return ms;
  }
  const d = Date.parse(s);
  return Number.isFinite(d) ? d : NaN;
}

// isValidTime says whether a time string can be read.
export const isValidTime = (t: string) => Number.isFinite(parseTime(t, false));

// resolveRange turns a range into ms, with "from" rounded down and "to"
// rounded up.
export function resolveRange(
  r: Range,
  o: TimeOptions = {},
): { from: number; to: number } {
  const now = o.now ?? Date.now();
  let from = parseTime(r.from, false, { ...o, now });
  let to = parseTime(r.to, true, { ...o, now });
  if (!Number.isFinite(from)) from = now - 6 * unitMs.h;
  if (!Number.isFinite(to)) to = now;
  if (from > to) [from, to] = [to, from];
  return { from, to };
}

// formatTime shows ms in the dashboard's time zone.
export function formatTime(
  ms: number,
  tz?: string,
  withSeconds = false,
): string {
  const z = zone(tz);
  try {
    return formatFields(new Date(ms), {
      timeZone: z || undefined,
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      second: withSeconds ? "2-digit" : undefined,
    });
  } catch {
    return formatDateTime(ms);
  }
}

// describeRange says a range in words.
export function describeRange(r: Range, tz?: string): string {
  const p = timePresets.find(
    (x) => x.from === r.from && (x.to ?? "now") === r.to,
  );
  if (p) return p.label;
  const rel = /^now-(\d+)([smhdwMy])$/.exec(r.from);
  if (rel && r.to === "now") {
    const words: Record<string, string> = {
      s: "second",
      m: "minute",
      h: "hour",
      d: "day",
      w: "week",
      M: "month",
      y: "year",
    };
    const n = Number(rel[1]);
    return `Last ${n} ${words[rel[2]]}${n === 1 ? "" : "s"}`;
  }
  const show = (t: string, up: boolean) =>
    t.startsWith("now")
      ? t
      : formatTime(parseTime(t, up, { timezone: tz }), tz);
  return `${show(r.from, false)} to ${show(r.to, true)}`;
}

// toLocalInput gives a datetime-local value for ms in a zone.
export function toLocalInput(ms: number, tz?: string): string {
  const p = partsOf(ms, zone(tz));
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${p.y}-${pad(p.mo + 1)}-${pad(p.d)}T${pad(p.h)}:${pad(p.mi)}`;
}

// fromLocalInput reads a datetime-local value as a time in a zone.
export function fromLocalInput(v: string, tz?: string): number {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(v);
  if (!m) return NaN;
  return fromParts(
    {
      y: +m[1],
      mo: +m[2] - 1,
      d: +m[3],
      h: +m[4],
      mi: +m[5],
      s: +(m[6] ?? 0),
      ms: 0,
    },
    zone(tz),
  );
}

// shiftRange moves a range back or forward by half its span (zoom out
// doubles it).
export function zoomOut(r: { from: number; to: number }) {
  const span = r.to - r.from;
  return {
    from: Math.round(r.from - span / 2),
    to: Math.round(r.to + span / 2),
  };
}

export const timeZones = (): string[] => {
  try {
    const f = (
      Intl as unknown as { supportedValuesOf?: (k: string) => string[] }
    ).supportedValuesOf;
    if (f) return f("timeZone");
  } catch {
    /* older browsers */
  }
  return [
    "Europe/London",
    "Europe/Berlin",
    "America/New_York",
    "America/Chicago",
    "America/Los_Angeles",
    "Asia/Tokyo",
    "Australia/Sydney",
  ];
};

// autoInterval picks a step like Grafana: the range over the panel's
// points, at least min, rounded to a nice step.
export function autoInterval(
  rangeMs: number,
  points: number,
  minMs = 0,
): number {
  const raw = Math.max(rangeMs / Math.max(1, points), minMs, 1);
  const nice = [
    1, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10_000, 15_000, 20_000,
    30_000, 60_000, 120_000, 300_000, 600_000, 900_000, 1_200_000, 1_800_000,
    3_600_000, 7_200_000, 10_800_000, 21_600_000, 43_200_000, 86_400_000,
    604_800_000, 2_592_000_000, 31_536_000_000,
  ];
  return nice.find((n) => n >= raw) ?? raw;
}
