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

const time = (at: Point["at"]) =>
  new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

export default function LineChart({
  series,
  unit = "%",
  max = 100,
  label,
}: {
  series: Series[];
  unit?: string;
  max?: number;
  label: string;
}) {
  const all = series.flatMap((s) => s.points);
  const times = all.map((p) => new Date(p.at).getTime());
  const t0 = Math.min(...times),
    t1 = Math.max(...times);
  const top100 = Math.max(
    max,
    ...all.map((p) => p.value ?? 0).filter(Number.isFinite),
  );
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
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => f * top100);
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
              {Math.round(v)}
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
                      {s.label} ({unit})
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
