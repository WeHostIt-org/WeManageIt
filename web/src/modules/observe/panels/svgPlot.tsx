// A small SVG plot for the panels that draw marks of their own (candlestick,
// XY chart, trend): scales, axes with unit labels, a grid, and a cursor
// line. The y-axis margin is sized from the widest label, like LineChart.
import { useId, type ReactNode } from "react";
import { niceTicks, timeTicks } from "../../../components/LineChart";
import { formattedValueToString, getValueFormat } from "../lib/units";
import { timeLabel } from "./uplot";

export type PlotAxis = {
  min: number;
  max: number;
  time?: boolean;
  unit?: string;
  decimals?: number | null;
  label?: string;
  hidden?: boolean;
};

export type Scales = {
  x: (v: number) => number;
  y: (v: number) => number;
  // invX turns a pixel back into an x value (for the cursor).
  invX: (px: number) => number;
  left: number;
  top: number;
  width: number;
  height: number;
};

const CHAR = 6.6;

// extent finds min and max of numbers, padding a flat range.
export function extent(
  values: (number | null | undefined)[],
): [number, number] {
  let lo = Infinity,
    hi = -Infinity;
  for (const v of values)
    if (typeof v === "number" && Number.isFinite(v)) {
      lo = Math.min(lo, v);
      hi = Math.max(hi, v);
    }
  if (!Number.isFinite(lo)) return [0, 1];
  if (lo === hi) return [lo - 1, hi + 1];
  return [lo, hi];
}

export function axisText(v: number, unit?: string, decimals?: number | null) {
  return formattedValueToString(
    getValueFormat(unit)(v, decimals ?? (Math.abs(v) >= 100 ? 0 : undefined)),
  );
}

export function plotScales(
  width: number,
  height: number,
  x: PlotAxis,
  y: PlotAxis,
): Scales & { yTicks: number[]; yLabels: string[] } {
  const yTicks = niceTicks(y.min, y.max);
  const yLabels = yTicks.map((v) => axisText(v, y.unit, y.decimals));
  const left = y.hidden
    ? 8
    : Math.max(
        40,
        Math.ceil(Math.max(0, ...yLabels.map((l) => l.length * CHAR)) + 10),
      ) + (y.label ? 16 : 0);
  const top = 8,
    bottom = 26 + (x.label ? 16 : 0),
    right = 12;
  const w = Math.max(10, width - left - right),
    h = Math.max(10, height - top - bottom);
  const y0 = yTicks[0],
    y1 = yTicks[yTicks.length - 1];
  const xs = (v: number) => left + ((v - x.min) / (x.max - x.min || 1)) * w;
  const ys = (v: number) => top + (1 - (v - y0) / (y1 - y0 || 1)) * h;
  return {
    x: xs,
    y: ys,
    invX: (px: number) => x.min + ((px - left) / w) * (x.max - x.min),
    left,
    top,
    width: w,
    height: h,
    yTicks,
    yLabels,
  };
}

export function SvgPlot({
  width,
  height,
  x,
  y,
  timeZone,
  label,
  children,
  onPointer,
}: {
  width: number;
  height: number;
  x: PlotAxis;
  y: PlotAxis;
  timeZone?: string;
  label: string;
  children: (s: Scales) => ReactNode;
  onPointer?: (
    xValue: number | null,
    px: { left: number; top: number },
  ) => void;
}) {
  const s = plotScales(width, height, x, y);
  const clip = "c" + useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const xTicks = x.time
    ? timeTicks(x.min, x.max, s.width).ticks
    : niceTicks(x.min, x.max).filter((v) => v >= x.min && v <= x.max);
  const step = xTicks.length > 1 ? xTicks[1] - xTicks[0] : 60_000;
  const xText = (v: number) =>
    x.time ? timeLabel(v, step, timeZone) : axisText(v, x.unit, x.decimals);
  return (
    <svg
      className="obs-svgplot"
      width={width}
      height={height}
      viewBox={`0 0 ${width} ${height}`}
      aria-hidden="true"
      data-label={label}
      onPointerMove={
        onPointer
          ? (e) => {
              const r = (
                e.currentTarget as SVGSVGElement
              ).getBoundingClientRect();
              const px = e.clientX - r.left;
              if (px < s.left || px > s.left + s.width)
                return onPointer(null, { left: 0, top: 0 });
              onPointer(s.invX(px), { left: px, top: e.clientY - r.top });
            }
          : undefined
      }
      onPointerLeave={
        onPointer ? () => onPointer(null, { left: 0, top: 0 }) : undefined
      }
    >
      {s.yTicks.map((v, i) => (
        <g key={"y" + i}>
          <line
            className="obs-svg-grid"
            x1={s.left}
            x2={s.left + s.width}
            y1={s.y(v)}
            y2={s.y(v)}
          />
          {!y.hidden && (
            <text
              className="obs-svg-axis"
              x={s.left - 6}
              y={s.y(v) + 4}
              textAnchor="end"
            >
              {s.yLabels[i]}
            </text>
          )}
        </g>
      ))}
      {xTicks.map((v, i) => (
        <text
          key={"x" + i}
          className="obs-svg-axis"
          x={s.x(v)}
          y={s.top + s.height + 16}
          textAnchor="middle"
        >
          {xText(v)}
        </text>
      ))}
      <line
        className="obs-svg-border"
        x1={s.left}
        x2={s.left + s.width}
        y1={s.top + s.height}
        y2={s.top + s.height}
      />
      {y.label && !y.hidden && (
        <text
          className="obs-svg-axis-label"
          transform={`translate(12 ${s.top + s.height / 2}) rotate(-90)`}
          textAnchor="middle"
        >
          {y.label}
        </text>
      )}
      {x.label && (
        <text
          className="obs-svg-axis-label"
          x={s.left + s.width / 2}
          y={height - 4}
          textAnchor="middle"
        >
          {x.label}
        </text>
      )}
      <defs>
        <clipPath id={clip}>
          <rect x={s.left} y={s.top} width={s.width} height={s.height} />
        </clipPath>
      </defs>
      <g clipPath={`url(#${clip})`}>{children(s)}</g>
    </svg>
  );
}

// nearestIndex finds the index of the x value nearest to v in sorted xs.
export function nearestIndex(xs: number[], v: number): number {
  let lo = 0,
    hi = xs.length - 1;
  if (hi < 0) return -1;
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1;
    if (xs[mid] < v) lo = mid;
    else hi = mid;
  }
  return Math.abs(xs[lo] - v) <= Math.abs(xs[hi] - v) ? lo : hi;
}

// MAX_POINTS caps what the SVG panels draw; more is thinned evenly and
// the panel says so.
export const MAX_POINTS = 5000;

export function thin<T>(list: T[], max = MAX_POINTS): T[] {
  if (list.length <= max) return list;
  const step = list.length / max;
  const out: T[] = [];
  for (let i = 0; i < max; i++) out.push(list[Math.floor(i * step)]);
  return out;
}
