// uPlot options for panels that draw their own marks (bar chart,
// histogram, heatmap, state timeline, status history): uPlot provides the
// scales, axes, cursor and drag-to-zoom; the panel draws in a hook.
import type { TimeRange } from "./types";
import {
  timeAxis,
  tzDateFor,
  unitValues,
  uPlot,
  valueAxis,
  type ChartTheme,
} from "./uplot";

export type CustomPlotSpec = {
  theme: ChartTheme;
  // x: time (ms) or a numeric/index scale.
  xTime: boolean;
  xRange: [number, number];
  xLabels?: (v: number) => string; // for index scales
  xUnit?: string;
  yRange: [number, number];
  yLabels?: string[]; // categorical rows, top to bottom
  yUnit?: string;
  yDecimals?: number | null;
  horizontal?: boolean; // categories on the vertical axis
  rowsUp?: boolean; // the first row at the bottom (heatmap buckets)
  timeZone?: string;
  draw: (u: uPlot) => void;
  onCursor?: (
    c: {
      idx: number | null;
      left: number;
      top: number;
      xVal: number;
      yVal: number;
    } | null,
  ) => void;
  onZoom?: (r: TimeRange) => void;
  // Data for the cursor's index lookup (x values).
  xs: number[];
  // Extra axis settings (rotation, label, grid, border, size, colour).
  xAxisExtra?: Partial<uPlot.Axis>;
  yAxisExtra?: Partial<uPlot.Axis>;
  // xLabelStep shows every nth category label at least.
  xLabelStep?: number;
  // yLog draws the value scale logarithmically with this base.
  yLog?: number;
};

export function customPlotOptions(spec: CustomPlotSpec): {
  options: Omit<uPlot.Options, "width" | "height">;
  data: uPlot.AlignedData;
} {
  const { theme } = spec;
  const indexAxisValues = (_u: uPlot, splits: number[]) =>
    splits.map((v) => (spec.xLabels ? spec.xLabels(v) : String(v)));
  const xAxis: uPlot.Axis = spec.xTime
    ? timeAxis(theme, {}, spec.timeZone)
    : spec.xLabels
      ? valueAxis(theme, {
          side: spec.horizontal ? 3 : 2,
          values: indexAxisValues,
          splits: (_u: uPlot, _ai: number, min: number, max: number) => {
            const n = Math.floor(max) - Math.ceil(min) + 1;
            const step = Math.max(1, Math.ceil(n / 40), spec.xLabelStep ?? 1);
            const out: number[] = [];
            for (let v = Math.ceil(min); v <= max; v += step) out.push(v);
            return out;
          },
          grid: { show: false },
          size: spec.horizontal ? undefined : 34,
          gap: 4,
          ...spec.xAxisExtra,
        })
      : valueAxis(theme, {
          side: spec.horizontal ? 3 : 2,
          values: unitValues(spec.xUnit),
          size: 30,
        });
  const rows = spec.yLabels;
  const yAxis: uPlot.Axis = rows
    ? valueAxis(theme, {
        scale: "y",
        side: 3,
        splits: () => rows.map((_, i) => i),
        values: (_u: uPlot, splits: number[]) =>
          splits.map((i) => rows[Math.round(i)] ?? ""),
        grid: { show: false },
        size: (_self: uPlot, values: string[] | null) =>
          Math.max(
            40,
            Math.min(
              180,
              Math.max(0, ...(values ?? []).map((v) => String(v).length)) *
                6.6 +
                16,
            ),
          ),
      })
    : valueAxis(theme, {
        scale: "y",
        side: spec.horizontal ? 2 : 3,
        values: unitValues(spec.yUnit, spec.yDecimals),
        ...spec.yAxisExtra,
      });
  const options: Omit<uPlot.Options, "width" | "height"> = {
    ms: 1,
    tzDate: tzDateFor(spec.timeZone),
    legend: { show: false },
    padding: [8, 12, 0, 0],
    scales: {
      x: {
        time: spec.xTime,
        range: () => spec.xRange as uPlot.Range.MinMax,
        ori: spec.horizontal ? 1 : 0,
        dir: spec.horizontal ? -1 : 1,
      },
      y: {
        distr: spec.yLog ? 3 : 1,
        log: (spec.yLog ?? 10) as uPlot.Scale.LogBase,
        range: () => spec.yRange as uPlot.Range.MinMax,
        ori: spec.horizontal ? 0 : 1,
        dir: rows && !spec.rowsUp ? -1 : 1,
      },
    },
    axes: spec.horizontal ? [xAxis, yAxis] : [xAxis, yAxis],
    series: [{}, { scale: "y", paths: () => null, points: { show: false } }],
    cursor: {
      drag: { x: !!spec.onZoom && spec.xTime, y: false, setScale: false },
      points: { show: false },
      x: true,
      y: !!rows,
    },
    select: { show: true, left: 0, top: 0, width: 0, height: 0 },
    hooks: {
      draw: [spec.draw],
      setCursor: [
        (u) => {
          if (!spec.onCursor) return;
          const { left, top, idx } = u.cursor;
          if (left === undefined || left < 0 || top === undefined)
            return spec.onCursor(null);
          const xVal = u.posToVal(spec.horizontal ? top : left, "x");
          const yVal = u.posToVal(spec.horizontal ? left : top, "y");
          spec.onCursor({ idx: idx ?? null, left, top, xVal, yVal });
        },
      ],
      setSelect: [
        (u) => {
          if (!spec.onZoom || u.select.width < 3) return;
          const from = u.posToVal(u.select.left, "x"),
            to = u.posToVal(u.select.left + u.select.width, "x");
          u.setSelect({ left: 0, top: 0, width: 0, height: 0 }, false);
          if (to > from)
            spec.onZoom({ from: Math.round(from), to: Math.round(to) });
        },
      ],
    },
  };
  const data: uPlot.AlignedData = [
    spec.xs,
    spec.xs.map(() => null),
  ] as unknown as uPlot.AlignedData;
  return { options, data };
}

// A diagonal hatch pattern, used for every second series of bars so
// neighbouring series differ by texture as well as hue.
export function hatch(
  ctx: CanvasRenderingContext2D,
  colour: string,
  background: string,
): CanvasPattern | string {
  if (typeof document === "undefined") return colour;
  const r = uPlot.pxRatio || 1;
  const size = Math.round(6 * r);
  const c = document.createElement("canvas");
  c.width = c.height = size;
  const g = c.getContext("2d");
  if (!g) return colour;
  g.fillStyle = background;
  g.fillRect(0, 0, size, size);
  g.strokeStyle = colour;
  g.lineWidth = 2 * r;
  g.beginPath();
  g.moveTo(0, size);
  g.lineTo(size, 0);
  g.moveTo(-size / 2, size / 2);
  g.lineTo(size / 2, -size / 2);
  g.moveTo(size / 2, size * 1.5);
  g.lineTo(size * 1.5, size / 2);
  g.stroke();
  return ctx.createPattern(c, "repeat") ?? colour;
}

export const pxr = () => uPlot.pxRatio || 1;
