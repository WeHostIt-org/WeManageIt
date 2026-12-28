import {
  useEffect,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react";
import { formatDate, formatDateTime, formatTime } from "../lib/datetime";
import ChartHeight, { useCompactCharts } from "./ChartHeight";

// LineChart draws time series with labelled axes and units. The second
// series is dashed so colour is never the only difference; a text summary
// and an optional data table give the same information without the chart.
export type Point = { at: string | number | Date; value: number | null };
export type Series = { label: string; points: Point[] };

const minLeft = 40,
  right = 12,
  top = 12,
  bottom = 28;

// yAxisLeft is the left margin that fits the widest y-axis label: the label
// ends 6 px before the plot and keeps 2 px from the edge. Labels up to about
// 34 px wide keep the usual 40 px margin.
export function yAxisLeft(labels: string[]): number {
  const widest = Math.max(0, ...labels.map((l) => l.length * 6.6));
  return Math.max(minLeft, Math.ceil(widest + 6 + 2));
}

function stats(points: Point[]) {
  const values = points
    .map((p) => p.value)
    .filter((v): v is number => v !== null && Number.isFinite(v));
  if (!values.length) return null;
  return {
    current: values[values.length - 1],
    average: values.reduce((a, b) => a + b, 0) / values.length,
    peak: Math.max(...values),
  };
}

/** sampleAt is a series' value at a time: the nearest sample, when it is no
 * further away than the series' own usual step. Null where a sample is
 * missing, so a gap is never read as its neighbour's value. */
export function sampleAt(points: Point[], at: number): number | null {
  const times = points.map((p) => new Date(p.at).getTime());
  let best = -1;
  times.forEach((t, i) => {
    if (best < 0 || Math.abs(t - at) < Math.abs(times[best] - at)) best = i;
  });
  if (best < 0) return null;
  const step =
    times.length > 1
      ? (Math.max(...times) - Math.min(...times)) / (times.length - 1)
      : 0;
  const value = points[best].value;
  return Math.abs(times[best] - at) <= step &&
    value !== null &&
    Number.isFinite(value)
    ? value
    : null;
}

const MIN = 60_000,
  HOUR = 60 * MIN,
  DAY = 24 * HOUR;
// Round steps for a time axis; the last two step by calendar months.
const STEPS = [
  MIN,
  2 * MIN,
  5 * MIN,
  10 * MIN,
  15 * MIN,
  30 * MIN,
  HOUR,
  2 * HOUR,
  3 * HOUR,
  6 * HOUR,
  12 * HOUR,
  DAY,
  2 * DAY,
  7 * DAY,
  14 * DAY,
  30 * DAY,
  91 * DAY,
];

// Labels for a step: times of day under a day, dates up to months, and
// months (with the year in January) beyond. Dates without a time of day
// are shown in UTC when utc is set.
export function timeFormat(step: number, utc = false) {
  const zone = utc ? "UTC" : undefined;
  if (step < DAY)
    return (t: number) =>
      formatTime(t, {
        hour: "2-digit",
        minute: "2-digit",
        timeZone: zone,
      });
  if (step < 30 * DAY)
    return (t: number) =>
      formatDate(t, {
        month: "short",
        day: "numeric",
        timeZone: zone,
      });
  return (t: number) => {
    const d = new Date(t);
    const january = utc ? d.getUTCMonth() === 0 : d.getMonth() === 0;
    return formatDate(d, {
      month: "short",
      year: january ? "numeric" : undefined,
      timeZone: zone,
    });
  };
}

// The next round step boundary at or after t, in local time (or UTC).
function alignUp(
  t: number,
  step: number,
  utc: boolean,
): { first: number; next: (v: number) => number } {
  const d = new Date(t);
  const get = (k: "FullYear" | "Month" | "Date") =>
    utc ? d[`getUTC${k}`]() : d[`get${k}`]();
  const make = (y: number, m: number, day: number) =>
    utc ? Date.UTC(y, m, day) : new Date(y, m, day).getTime();
  if (step >= 30 * DAY) {
    const months = step >= 91 * DAY ? 3 : 1;
    const y = get("FullYear"),
      m = get("Month");
    let first = make(y, m - (m % months), 1);
    while (first < t) {
      const f = new Date(first);
      first = utc
        ? Date.UTC(f.getUTCFullYear(), f.getUTCMonth() + months, 1)
        : new Date(f.getFullYear(), f.getMonth() + months, 1).getTime();
    }
    return { first, next: (v: number) => alignUp(v + DAY, step, utc).first };
  }
  if (step >= DAY) {
    let first = make(get("FullYear"), get("Month"), get("Date"));
    while (first < t) first += DAY;
    // Whole days from local midnight; weeks start on Mondays.
    const days = step / DAY;
    const dayIndex = (v: number) =>
      days === 7
        ? (new Date(v)[utc ? "getUTCDay" : "getDay"]() + 6) % 7
        : Math.round(v / DAY) % days;
    while (dayIndex(first) !== 0) first += DAY;
    return { first, next: (v: number) => v + step };
  }
  // Under a day: offsets from local midnight.
  const midnight = make(get("FullYear"), get("Month"), get("Date"));
  const first = midnight + Math.ceil((t - midnight) / step) * step;
  return { first, next: (v: number) => v + step };
}

// timeTicks picks round tick times between t0 and t1 that leave each label
// room: at most width / labelWidth of them.
export function timeTicks(
  t0: number,
  t1: number,
  width: number,
  utc = false,
): { ticks: number[]; format: (t: number) => string } {
  const span = Math.max(t1 - t0, MIN);
  const ticksFor = (step: number) => {
    const { first, next } = alignUp(t0, step, utc);
    const out: number[] = [];
    for (let t = first; t <= t1 && out.length < 400; t = next(t)) out.push(t);
    return out;
  };
  // The smallest step whose widest label leaves every label room.
  for (const step of STEPS) {
    if (span / step > 400) continue;
    const format = timeFormat(step, utc),
      ticks = ticksFor(step),
      widest = Math.max(0, ...ticks.map((t) => labelWidth(format(t))));
    if (ticks.length * widest <= width || step === STEPS[STEPS.length - 1])
      return { ticks, format };
  }
  const step = STEPS[STEPS.length - 1];
  return { ticks: ticksFor(step), format: timeFormat(step, utc) };
}

// labelWidth estimates an 11px tabular label's width, with a gap.
const labelWidth = (text: string) => text.length * 6.6 + 14;

// niceTicks spans low to high in four or five round steps (1, 2, 2.5 or 5
// times a power of ten); whole-number data, such as counts, steps by whole
// numbers.
export function niceTicks(low: number, high: number, integers = false) {
  if (high === low) high = low + 1;
  const raw = (high - low) / 4,
    mag = 10 ** Math.floor(Math.log10(raw)),
    nice = [1, 2, 2.5, 5, 10].find((m) => m * mag >= raw)! * mag,
    step = integers ? Math.max(1, Math.ceil(nice)) : nice,
    from = Math.floor(low / step) * step,
    to = Math.ceil(high / step) * step;
  const out: number[] = [];
  for (let v = from; v <= to + step / 2; v += step)
    out.push(Math.round(v / step) * step);
  return out;
}

// axisNumber keeps axis labels short: 1.2K, 3.4M.
export const axisNumber = (v: number) =>
  new Intl.NumberFormat(undefined, {
    notation: "compact",
    maximumFractionDigits: 1,
  }).format(v);

export default function LineChart({
  series,
  unit = "%",
  max = 100,
  label,
  utc = false,
  from,
  to,
  compact,
}: {
  series: Series[];
  unit?: string;
  // max is the top of the axis at least; 0 fits the axis to the values.
  max?: number;
  label: string;
  // utc labels dates in UTC, for data with dates but no times of day.
  utc?: boolean;
  // from and to are the window the chart shows (a chosen range, such as
  // the last 24 hours), so a new series sits at the right edge rather than
  // stretching over the axis. Without them the axis spans the data.
  from?: Point["at"];
  to?: Point["at"];
  // compact fixes the height; without it the person chooses.
  compact?: boolean;
}) {
  const [chosen] = useCompactCharts();
  const short = compact ?? chosen;
  const H = short ? 120 : 220;
  // The drawing is as wide as it is shown, so labels keep their size and
  // fewer of them fit on a narrow screen.
  const [box, setBox] = useState<HTMLElement | null>(null);
  const [W, setW] = useState(640);
  // The sample pointed at, touched or reached with the arrow keys.
  const [picked, setPicked] = useState<number | null>(null);
  useEffect(() => {
    const el = box;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) => {
      const w = Math.round(e.contentRect.width);
      if (w > 0) setW(Math.max(240, w));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [box]);
  const time = (at: Point["at"]) => new Date(at).getTime();
  const all = series.flatMap((s) => s.points);
  const times = all.map((p) => time(p.at)).filter(Number.isFinite);
  const t1 = to !== undefined ? time(to) : Math.max(...times),
    t0 = from !== undefined ? time(from) : Math.min(...times);
  const inWindow = (p: Point) => {
    const t = time(p.at);
    return t >= t0 && t <= t1;
  };
  const shown = series.map((s) => ({
    ...s,
    points: s.points.filter(inWindow),
  }));
  const values = shown
    .flatMap((s) => s.points)
    .filter((p) => p.value !== null && Number.isFinite(p.value));
  if (!values.length || !Number.isFinite(t0) || !Number.isFinite(t1))
    return <p className="chart-empty">Not enough data yet.</p>;
  const peak = Math.max(max, ...values.map((p) => p.value!));
  const whole = values.every((p) => Number.isInteger(p.value));
  const fitted = max === 0 ? niceTicks(0, peak, whole) : null,
    top100 = fitted ? fitted[fitted.length - 1] : peak || 1;
  const allTicks = fitted ?? [0, 0.25, 0.5, 0.75, 1].map((f) => f * top100);
  // A compact chart has room for the ends and the middle.
  const yTicks = short
    ? allTicks.filter(
        (_, i) =>
          i === 0 ||
          i === allTicks.length - 1 ||
          (allTicks.length % 2 === 1 && i === (allTicks.length - 1) / 2),
      )
    : allTicks;
  const lastSample = Math.max(
    ...values.map((p) => time(p.at)).filter(Number.isFinite),
  );
  const left = yAxisLeft(yTicks.map((v) => axisNumber(Math.round(v))));
  const plot = W - left - right;
  // One instant (a single sample, without a window) gets a minute either
  // side, so it is drawn in the middle rather than at an edge.
  const a = t1 > t0 ? t0 : t0 - MIN,
    b = t1 > t0 ? t1 : t1 + MIN;
  const { ticks: rawTicks, format } = timeTicks(a, b, plot, utc);
  const span = b - a;
  const pointLabel = timeFormat(span > 36 * HOUR ? DAY : MIN, utc);
  const x = (at: Point["at"]) => left + ((time(at) - a) / span) * plot;
  const y = (v: number) => top + (1 - v / top100) * (H - top - bottom);
  // Labels that repeat or would touch are left out, and so are labels that
  // only fit by sliding off their tick at an edge, while two or more stay;
  // otherwise edge labels are kept inside the plot.
  const place = (clamp: boolean) => {
    const out: { t: number; text: string; at: number }[] = [];
    for (const t of rawTicks) {
      const text = format(t),
        w = labelWidth(text),
        at = Math.min(Math.max(x(t), left + w / 2), W - right - w / 2);
      if (!clamp && Math.abs(at - x(t)) > 1) continue;
      const prev = out[out.length - 1];
      if (prev && (prev.text === text || at - prev.at < w)) continue;
      out.push({ t, text, at });
    }
    return out;
  };
  const centred = place(false);
  const xTicks = centred.length >= 2 ? centred : place(true);
  const summaries = shown.map((s) => {
    const st = stats(s.points);
    return st
      ? `${s.label}: current ${st.current.toFixed(1)}${unit}, average ${st.average.toFixed(1)}${unit}, peak ${st.peak.toFixed(1)}${unit}`
      : `${s.label}: no samples`;
  });
  // The tooltip: every series' value at one sample's time.
  const moments = [
    ...new Set(
      shown
        .flatMap((s) => s.points)
        .map((p) => time(p.at))
        .filter(Number.isFinite),
    ),
  ].sort((m, n) => m - n);
  const nearest = (t: number) =>
    moments.reduce((m, n) => (Math.abs(n - t) < Math.abs(m - t) ? n : m));
  // New data may have dropped the picked sample.
  const at =
    picked === null || picked < t0 || picked > t1 ? null : nearest(picked);
  const readings =
    at === null
      ? []
      : shown.map((s) => ({ label: s.label, value: sampleAt(s.points, at) }));
  const point = (e: PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    if (r.width === 0) return;
    const px = ((e.clientX - r.left) / r.width) * W;
    setPicked(nearest(a + ((px - left) / plot) * span));
  };
  const step = (e: KeyboardEvent) => {
    const last = moments.length - 1;
    const i = at === null ? -1 : moments.indexOf(at);
    const next = {
      ArrowLeft: i < 0 ? last : Math.max(0, i - 1),
      ArrowRight: i < 0 ? 0 : Math.min(last, i + 1),
      Home: 0,
      End: last,
    }[e.key];
    if (next !== undefined) {
      e.preventDefault();
      setPicked(moments[next]);
    } else if (e.key === "Escape" && at !== null) {
      e.stopPropagation();
      setPicked(null);
    }
  };
  return (
    <figure
      className="line-chart"
      data-height={short ? "compact" : undefined}
      ref={setBox}
    >
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`${label}. ${summaries.join(". ")}.`}
        tabIndex={0}
        onPointerMove={point}
        onPointerDown={point}
        // A lifted finger keeps its reading; a touch elsewhere ends it.
        onPointerLeave={(e) => e.pointerType !== "touch" && setPicked(null)}
        onBlur={() => setPicked(null)}
        onKeyDown={step}
      >
        {yTicks.map((v) => (
          <g key={v}>
            <line
              className="chart-grid"
              x1={left}
              x2={W - right}
              y1={y(v)}
              y2={y(v)}
            />
            <text
              className="chart-axis"
              x={left - 6}
              y={y(v) + 4}
              textAnchor="end"
            >
              {axisNumber(Math.round(v))}
            </text>
          </g>
        ))}
        {xTicks.map((t) => (
          <g key={t.t}>
            <line
              className="chart-tick"
              x1={x(t.t)}
              x2={x(t.t)}
              y1={H - bottom}
              y2={H - bottom + 4}
            />
            <text className="chart-axis" x={t.at} y={H - 8} textAnchor="middle">
              {t.text}
            </text>
          </g>
        ))}
        {shown.map((s, i) => {
          // Gaps in the data stay gaps; they are never drawn as zero.
          const runs: Point[][] = [[]];
          for (const p of s.points) {
            if (p.value === null || !Number.isFinite(p.value)) {
              if (runs[runs.length - 1].length) runs.push([]);
            } else runs[runs.length - 1].push(p);
          }
          const kept = runs.filter((r) => r.length);
          // Few points, or points on their own, get a marker: a line
          // through one or two samples is too short to see.
          const few = kept.reduce((n, r) => n + r.length, 0) <= 30;
          return (
            <g key={i}>
              {kept.map((r, j) =>
                r.length > 1 ? (
                  <polyline
                    key={j}
                    className={"chart-line series-" + i}
                    points={r.map((p) => `${x(p.at)},${y(p.value!)}`).join(" ")}
                  />
                ) : null,
              )}
              {kept
                .filter((r) => few || r.length === 1)
                .flat()
                .map((p, j) => (
                  <circle
                    key={"d" + j}
                    className={"chart-dot series-" + i}
                    cx={x(p.at)}
                    cy={y(p.value!)}
                    r={3.5}
                  />
                ))}
            </g>
          );
        })}
        {at !== null && (
          <g className="chart-pick">
            <line x1={x(at)} x2={x(at)} y1={top} y2={H - bottom} />
            {readings.map(
              (r, i) =>
                r.value !== null && (
                  <circle
                    key={i}
                    className={"chart-dot series-" + i}
                    cx={x(at)}
                    cy={y(r.value)}
                    r={4}
                  />
                ),
            )}
          </g>
        )}
      </svg>
      <div className="chart-tip-live" aria-live="polite">
        {at !== null && (
          <div
            className={"chart-tip" + (x(at) > left + plot / 2 ? " before" : "")}
            style={{ left: `${(x(at) / W) * 100}%` }}
          >
            <strong>
              {utc ? formatDate(at, { timeZone: "UTC" }) : formatDateTime(at)}
            </strong>
            {readings.map((r, i) => (
              <span key={i}>
                {r.label}{" "}
                <b>
                  {r.value === null
                    ? "No sample"
                    : `${r.value.toFixed(1)}${unit}`}
                </b>
              </span>
            ))}
          </div>
        )}
      </div>
      <figcaption>
        <ul className="chart-legend">
          {shown.map((s, i) => {
            const st = stats(s.points);
            return (
              <li key={s.label} className={"series-" + i}>
                <svg width="22" height="8" aria-hidden="true">
                  <line x1="0" x2="22" y1="4" y2="4" />
                </svg>
                {s.label}
                {st && ` · now ${st.current.toFixed(1)}${unit}`}
              </li>
            );
          })}
        </ul>
        <p className="chart-notes">
          {unit.trim() && <span>Unit: {unit.trim()}</span>}
          <span>
            Last sample{" "}
            <time dateTime={new Date(lastSample).toISOString()}>
              {utc
                ? formatDate(lastSample, { timeZone: "UTC" })
                : formatDateTime(lastSample)}
            </time>
          </span>
          {compact === undefined && <ChartHeight />}
        </p>
        <details className="chart-data">
          <summary>Show Data</summary>
          <div className="table-scroll">
            <table>
              <caption className="sr-only">{label}</caption>
              <thead>
                <tr>
                  <th scope="col">Time</th>
                  {series.map((s) => (
                    <th scope="col" key={s.label}>
                      {s.label}
                      {unit.trim() && ` (${unit.trim()})`}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {shown[0]?.points.map((p, i) => (
                  <tr key={i}>
                    <th scope="row">{pointLabel(time(p.at))}</th>
                    {shown.map((s) => (
                      <td key={s.label}>
                        {s.points[i]?.value === null ||
                        s.points[i] === undefined
                          ? "No sample"
                          : s.points[i].value!.toFixed(1)}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      </figcaption>
    </figure>
  );
}
