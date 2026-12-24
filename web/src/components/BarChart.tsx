// BarChart draws values per category, beside LineChart's conventions: one
// or two series on divider gridlines with tabular axis labels; the first
// series is solid cyan and the second hatched magenta, so colour is never
// the only difference. A legend with square keys, a text summary and a
// data table give the same information without the chart.
import { useId } from "react";
import { axisNumber, niceTicks } from "./LineChart";
import ChartHeight, { useCompactCharts } from "./ChartHeight";
import { formatDateTime } from "../lib/datetime";

export type Bars = { label: string; values: (number | null)[] };

const W = 640,
  left = 44,
  right = 12,
  top = 12,
  bottom = 40;

export default function BarChart({
  categories,
  series,
  unit = "",
  label,
  at,
  compact,
}: {
  categories: string[];
  series: Bars[];
  unit?: string;
  label: string;
  // at is when the values were read, shown under the chart.
  at?: string | number | Date;
  // compact fixes the height; without it the person chooses.
  compact?: boolean;
}) {
  const [chosen] = useCompactCharts();
  const short = compact ?? chosen;
  const H = short ? 130 : 220;
  const hatch = useId().replace(/:/g, "");
  const values = series.flatMap((s) =>
    s.values.filter((v): v is number => v !== null && Number.isFinite(v)),
  );
  if (!categories.length || !values.length)
    return <p className="chart-empty">Nothing to chart yet.</p>;
  const allTicks = niceTicks(
      Math.min(0, ...values),
      Math.max(0, ...values),
      values.every(Number.isInteger),
    ),
    low = allTicks[0],
    high = allTicks[allTicks.length - 1],
    span = high - low;
  // A compact chart has room for the ends and zero.
  const ticks = short
    ? allTicks.filter((v, i) => v === 0 || i === 0 || i === allTicks.length - 1)
    : allTicks;
  const y = (v: number) => top + ((high - v) / span) * (H - top - bottom);
  const band = (W - left - right) / categories.length,
    gap = Math.min(12, band * 0.2),
    // Bars stay slim when there are few categories, centred in their band.
    bar = Math.min(48, (band - gap) / series.length),
    inset = (band - bar * series.length) / 2;
  // Every category is labelled while they fit; otherwise every nth.
  const every = Math.ceil(
    categories.length / Math.floor((W - left - right) / 56),
  );
  const suffix = unit ? " " + unit : "";
  const summaries = series.map((s) => {
    const pairs = categories.map((c, i) => [c, s.values[i]] as const);
    const known = pairs.filter(([, v]) => v !== null && Number.isFinite(v));
    if (!known.length) return `${s.label}: no values`;
    const most = known.reduce((a, b) => ((b[1] ?? 0) > (a[1] ?? 0) ? b : a));
    return `${s.label}: highest ${most[0]} at ${most[1]}${suffix}`;
  });
  return (
    <figure
      className="line-chart bar-chart"
      data-height={short ? "compact" : undefined}
    >
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`${label}. ${summaries.join(". ")}.`}
      >
        <defs>
          <pattern
            id={hatch}
            width="6"
            height="6"
            patternUnits="userSpaceOnUse"
            patternTransform="rotate(45)"
          >
            <rect className="bar-hatch-ground" width="6" height="6" />
            <line className="bar-hatch-line" x1="0" y1="0" x2="0" y2="6" />
          </pattern>
        </defs>
        {ticks.map((v) => (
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
              {axisNumber(v)}
            </text>
          </g>
        ))}
        {categories.map((c, i) => (
          <g key={c + i}>
            {series.map((s, j) => {
              const v = s.values[i];
              if (v === null || !Number.isFinite(v)) return null;
              const y0 = y(Math.max(0, v)),
                h = Math.max(1, Math.abs(y(v) - y(0)));
              return (
                <rect
                  key={j}
                  className={"chart-bar series-" + j}
                  x={left + i * band + inset + j * bar}
                  y={y0}
                  width={Math.max(1, bar - 1)}
                  height={h}
                  fill={j === 1 ? `url(#${hatch})` : undefined}
                >
                  <title>{`${c}, ${s.label}: ${v}${suffix}`}</title>
                </rect>
              );
            })}
            {i % every === 0 && (
              <text
                className="chart-axis"
                x={left + i * band + band / 2}
                y={H - bottom + 16}
                textAnchor="middle"
              >
                {c.length > 10 ? c.slice(0, 9) + "…" : c}
              </text>
            )}
          </g>
        ))}
      </svg>
      <figcaption>
        <ul className="chart-legend">
          {series.map((s, i) => (
            <li key={s.label} className={"series-" + i}>
              <svg width="12" height="12" aria-hidden="true">
                <rect
                  className={"chart-bar series-" + i}
                  width="12"
                  height="12"
                  fill={i === 1 ? `url(#${hatch})` : undefined}
                />
              </svg>
              {s.label}
            </li>
          ))}
        </ul>
        <p className="chart-notes">
          {unit.trim() && <span>Unit: {unit.trim()}</span>}
          {at !== undefined && (
            <span>
              Read{" "}
              <time dateTime={new Date(at).toISOString()}>
                {formatDateTime(at)}
              </time>
            </span>
          )}
          {compact === undefined && <ChartHeight />}
        </p>
        <details className="chart-data">
          <summary>Show Data</summary>
          <div className="table-scroll">
            <table>
              <caption className="sr-only">{label}</caption>
              <thead>
                <tr>
                  <th scope="col">Category</th>
                  {series.map((s) => (
                    <th scope="col" key={s.label}>
                      {s.label}
                      {unit && ` (${unit})`}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {categories.map((c, i) => (
                  <tr key={c + i}>
                    <th scope="row">{c}</th>
                    {series.map((s) => (
                      <td key={s.label}>
                        {s.values[i] === null || s.values[i] === undefined
                          ? "No value"
                          : s.values[i]!.toLocaleString()}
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
