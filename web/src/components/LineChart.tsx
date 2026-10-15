// LineChart draws time series with labelled axes and units. The second
// series is dashed so colour is never the only difference; a text summary
// and an optional data table give the same information without the chart.
export type Point = { at: string | number | Date; value: number | null };
export type Series = { label: string; points: Point[] };

const W = 640,
  H = 220,
  left = 40,
  right = 12,
  top = 12,
  bottom = 28;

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

// Ranges over a day and a half show dates rather than times; dates
// without a time of day are shown as they are, in UTC.
const timeLabel = (span: number, utc: boolean) => (at: Point["at"]) =>
  span > 36 * 3600_000
    ? new Date(at).toLocaleDateString([], {
        month: "short",
        day: "numeric",
        timeZone: utc ? "UTC" : undefined,
      })
    : new Date(at).toLocaleTimeString([], {
        hour: "2-digit",
        minute: "2-digit",
        timeZone: utc ? "UTC" : undefined,
      });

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
}: {
  series: Series[];
  unit?: string;
  // max is the top of the axis at least; 0 fits the axis to the values.
  max?: number;
  label: string;
  // utc labels dates in UTC, for data with dates but no times of day.
  utc?: boolean;
}) {
  const all = series.flatMap((s) => s.points);
  const times = all.map((p) => new Date(p.at).getTime());
  const t0 = Math.min(...times),
    t1 = Math.max(...times),
    time = timeLabel(t1 - t0, utc);
  const peak = Math.max(
    max,
    ...all.map((p) => p.value ?? 0).filter(Number.isFinite),
  );
  const whole = all.every((p) => p.value === null || Number.isInteger(p.value));
  const fitted = max === 0 ? niceTicks(0, peak, whole) : null,
    top100 = fitted ? fitted[fitted.length - 1] : peak || 1;
  const x = (at: Point["at"]) =>
    left +
    ((new Date(at).getTime() - t0) / Math.max(1, t1 - t0)) * (W - left - right);
  const y = (v: number) => top + (1 - v / top100) * (H - top - bottom);
  const summaries = series.map((s) => {
    const st = stats(s.points);
    return st
      ? `${s.label}: current ${st.current.toFixed(1)}${unit}, average ${st.average.toFixed(1)}${unit}, peak ${st.peak.toFixed(1)}${unit}`
      : `${s.label}: no samples`;
  });
  if (!all.length || !Number.isFinite(t0))
    return <p className="chart-empty">No samples in this range yet.</p>;
  const ticks = fitted ?? [0, 0.25, 0.5, 0.75, 1].map((f) => f * top100);
  const xTicks = [t0, t0 + (t1 - t0) / 2, t1];
  return (
    <figure className="line-chart">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`${label}. ${summaries.join(". ")}.`}
      >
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
              {axisNumber(Math.round(v))}
            </text>
          </g>
        ))}
        {xTicks.map((t, i) => (
          <text
            key={i}
            className="chart-axis"
            x={x(t)}
            y={H - 8}
            textAnchor={i === 0 ? "start" : i === 2 ? "end" : "middle"}
          >
            {time(t)}
          </text>
        ))}
        {series.map((s, i) => {
          // Gaps in the data stay gaps; they are never drawn as zero.
          const runs: Point[][] = [[]];
          for (const p of s.points) {
            if (p.value === null || !Number.isFinite(p.value)) {
              if (runs[runs.length - 1].length) runs.push([]);
            } else runs[runs.length - 1].push(p);
          }
          return runs
            .filter((r) => r.length)
            .map((r, j) => (
              <polyline
                key={`${i}-${j}`}
                className={"chart-line series-" + i}
                points={r.map((p) => `${x(p.at)},${y(p.value!)}`).join(" ")}
              />
            ));
        })}
      </svg>
      <figcaption>
        <ul className="chart-legend">
          {series.map((s, i) => {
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
        <details className="chart-data">
          <summary>Show data</summary>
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
                {series[0]?.points.map((p, i) => (
                  <tr key={i}>
                    <th scope="row">{time(p.at)}</th>
                    {series.map((s) => (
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
