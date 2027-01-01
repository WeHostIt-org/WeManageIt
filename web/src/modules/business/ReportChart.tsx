// One report over time: one hue and one axis. The highest and the last bar
// have their number on them; the hover text and the table have every one.
import { useLayoutEffect, useRef, useState } from "react";
import { axisNumber, niceTicks } from "../../components/LineChart";
import {
  barText,
  measured,
  periodText,
  type Report,
  type Reports,
} from "./reporting";

const H = 220,
  left = 48,
  right = 8,
  top = 24,
  bottom = 28;

const bar = (x: number, y: number, w: number, h: number) => {
  const r = Math.min(4, h, w / 2);
  return `M${x} ${y + h}v${r - h}q0 ${-r} ${r} ${-r}h${w - 2 * r}q${r} 0 ${r} ${r}v${h - r}z`;
};

export default function ReportChart({
  report: r,
  all,
  table,
}: {
  report: Report;
  all: Reports;
  table: boolean;
}) {
  const box = useRef<HTMLElement>(null),
    [W, setW] = useState(480);
  const numbers = r.values.map(Number),
    empty = !numbers.some((n) => n > 0),
    what = measured(r.report, all.step),
    say = (i: number) => barText(r.report, r.values[i], all.currency);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const fit = () => setW(Math.max(240, Math.round(el.clientWidth)));
    fit();
    const seen = new ResizeObserver(fit);
    seen.observe(el);
    return () => seen.disconnect();
  }, [empty, table]);
  if (table)
    return (
      <div className="table-scroll bz-scroll">
        <table className="bz-numbers">
          <caption className="sr-only">{what}</caption>
          <thead>
            <tr>
              <th scope="col">
                {{ day: "Day", week: "Week", month: "Month" }[all.step]}
              </th>
              <th scope="col" className="num">
                {what}
              </th>
            </tr>
          </thead>
          <tbody>
            {all.periods.map((p, i) => (
              <tr key={p.since}>
                <th scope="row">{periodText(p, all.step, true)}</th>
                <td className="num">{say(i)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  if (empty) return <p className="chart-empty">Nothing in this time.</p>;
  const peak = numbers.indexOf(Math.max(...numbers)),
    last = numbers.length - 1,
    ticks = niceTicks(0, numbers[peak], r.report !== "sales"),
    high = ticks[ticks.length - 1],
    y = (v: number) => top + (1 - v / high) * (H - top - bottom),
    band = (W - left - right) / numbers.length,
    wide = Math.min(28, Math.max(2, band * 0.6)),
    every = Math.ceil(48 / band),
    middle = (i: number) => left + (i + 0.5) * band,
    // A label takes about 7 pixels a letter.
    room = (i: number) => (say(i).length * 7) / 2,
    labelled =
      peak !== last && middle(last) - middle(peak) > room(peak) + room(last) + 8
        ? [peak, last]
        : [peak];
  return (
    <figure className="line-chart bz-chart" ref={box}>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`${what}. Highest in ${periodText(all.periods[peak], all.step, true)}: ${say(peak)}. Last: ${say(last)}.`}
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
              x={left - 8}
              y={y(v) + 4}
              textAnchor="end"
            >
              {axisNumber(v)}
            </text>
          </g>
        ))}
        {all.periods.map((p, i) => (
          <g key={p.since} className="bz-bar-of">
            <title>{`${periodText(p, all.step, true)}: ${say(i)}`}</title>
            <rect
              className="bz-hit"
              x={left + i * band}
              y={top}
              width={band}
              height={H - top - bottom}
            />
            {numbers[i] > 0 && (
              <path
                className="bz-value"
                d={bar(
                  middle(i) - wide / 2,
                  y(numbers[i]),
                  wide,
                  Math.max(1, y(0) - y(numbers[i])),
                )}
              />
            )}
            {labelled.includes(i) && (
              <text
                className="bz-label"
                x={Math.min(middle(i), W - right - room(i))}
                y={y(numbers[i]) - 6}
                textAnchor="middle"
              >
                {say(i)}
              </text>
            )}
            {i % every === 0 && (
              <text
                className="chart-axis"
                x={middle(i)}
                y={H - 8}
                textAnchor="middle"
              >
                {periodText(p, all.step)}
              </text>
            )}
          </g>
        ))}
      </svg>
    </figure>
  );
}
