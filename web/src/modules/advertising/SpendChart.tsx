// Spend per day, stacked by ad network, in one currency. Colours belong to
// the networks, not to their order, and the legend, the hover text and the
// data table say the same without them.
import { useLayoutEffect, useRef, useState } from "react";
import { axisNumber, niceTicks } from "../../components/LineChart";
import { formatDate } from "../../lib/datetime";
import {
  money,
  networkNames,
  networks,
  totalOf,
  type CurrencySpend,
  type NetworkId,
} from "./model";

const H = 240,
  left = 48,
  right = 8,
  top = 16,
  bottom = 28;

const dayName = (day: string, long = false) =>
  formatDate(day + "T00:00:00Z", {
    weekday: long ? "long" : undefined,
    month: "short",
    day: "numeric",
    timeZone: "UTC",
  });

/** Swatch is a network's colour beside its name. */
export function Swatch({ network }: { network: NetworkId }) {
  return (
    <svg
      className="ad-swatch"
      width="10"
      height="10"
      viewBox="0 0 10 10"
      aria-hidden="true"
    >
      <rect className={"ad-" + network} width="10" height="10" rx="3" />
    </svg>
  );
}

export function NetworkName({ network }: { network: NetworkId }) {
  return (
    <span className="ad-network">
      <Swatch network={network} />
      {networkNames[network]}
    </span>
  );
}

// The top segment has rounded corners at its data end only.
const capped = (x: number, y: number, w: number, h: number) => {
  const r = Math.min(4, h, w / 2);
  return `M${x} ${y + h}v${r - h}q0 ${-r} ${r} ${-r}h${w - 2 * r}q${r} 0 ${r} ${r}v${h - r}z`;
};

export default function SpendChart({ spend }: { spend: CurrencySpend }) {
  const { currency, days } = spend;
  // The chart is drawn as wide as its panel, so its text keeps its size.
  const box = useRef<HTMLElement>(null);
  const [W, setW] = useState(560);
  const empty = !days.some(totalOf);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const fit = () => setW(Math.max(240, Math.round(el.clientWidth)));
    fit();
    const seen = new ResizeObserver(fit);
    seen.observe(el);
    return () => seen.disconnect();
  }, [empty]);
  const shown = networks.filter((n) =>
    spend.totals.some((t) => t.network === n),
  );
  const most = Math.max(...days.map(totalOf));
  if (empty) return <p className="chart-empty">Nothing was spent.</p>;
  const ticks = niceTicks(0, most / 1e6),
    high = ticks[ticks.length - 1] * 1e6;
  const y = (v: number) => top + (1 - v / high) * (H - top - bottom);
  const band = (W - left - right) / days.length,
    bar = Math.min(28, Math.max(2, band * 0.6)),
    gap = bar >= 6 ? 2 : 1;
  const every = Math.ceil(56 / band);
  const peak = days.reduce((a, b) => (totalOf(b) > totalOf(a) ? b : a));
  const each = (d: (typeof days)[number]) =>
    shown.map((n) => `${networkNames[n]} ${money(d[n], currency)}`).join(", ");
  return (
    <figure className="line-chart ad-chart" ref={box}>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`Spend per day by ad network, in ${currency}. Highest on ${dayName(peak.day, true)}: ${money(totalOf(peak), currency)}.`}
      >
        {ticks.map((v) => (
          <g key={v}>
            <line
              className="chart-grid"
              x1={left}
              x2={W - right}
              y1={y(v * 1e6)}
              y2={y(v * 1e6)}
            />
            <text
              className="chart-axis"
              x={left - 8}
              y={y(v * 1e6) + 4}
              textAnchor="end"
            >
              {axisNumber(v)}
            </text>
          </g>
        ))}
        {days.map((d, i) => {
          const x = left + i * band + (band - bar) / 2;
          const spent = shown.filter((n) => d[n] > 0);
          let at = y(0);
          return (
            <g key={d.day} className="ad-day">
              <title>{`${dayName(d.day, true)}: ${money(totalOf(d), currency)}\n${each(d)}`}</title>
              <rect
                className="ad-hit"
                x={left + i * band}
                y={top}
                width={band}
                height={H - top - bottom}
              />
              {spent.map((n, j) => {
                const full = y(0) - y(d[n]);
                at -= full;
                const last = j === spent.length - 1,
                  // The gap comes off the top of all but the last segment.
                  h = Math.max(1, last ? full : full - gap),
                  from = last ? at : at + gap;
                return (
                  <path
                    key={n}
                    className={"ad-" + n}
                    d={
                      last
                        ? capped(x, from, bar, h)
                        : `M${x} ${from}h${bar}v${h}h${-bar}z`
                    }
                  />
                );
              })}
              {i % every === 0 && (
                <text
                  className="chart-axis"
                  x={x + bar / 2}
                  y={H - 8}
                  textAnchor="middle"
                >
                  {dayName(d.day)}
                </text>
              )}
            </g>
          );
        })}
      </svg>
      <figcaption>
        <ul className="chart-legend">
          {shown.map((n) => (
            <li key={n}>
              <NetworkName network={n} />
            </li>
          ))}
        </ul>
        <details className="chart-data">
          <summary>Show as a Table</summary>
          <div className="table-scroll">
            <table>
              <caption className="sr-only">
                Spend per day, in {currency}
              </caption>
              <thead>
                <tr>
                  <th scope="col">Day</th>
                  {shown.map((n) => (
                    <th scope="col" key={n}>
                      {networkNames[n]}
                    </th>
                  ))}
                  <th scope="col">Total</th>
                </tr>
              </thead>
              <tbody>
                {days.map((d) => (
                  <tr key={d.day}>
                    <th scope="row">{dayName(d.day)}</th>
                    {shown.map((n) => (
                      <td key={n}>{money(d[n], currency)}</td>
                    ))}
                    <td>{money(totalOf(d), currency)}</td>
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
