// Heatmap (design §2.1): from Prometheus histogram buckets (le labels,
// de-accumulated) or buckets calculated from series values; colours from
// a contrast-checked sequential ramp. The Show data table holds the
// figures for every cell.
import { useCallback, useMemo, useRef, useState } from "react";
import { joinFrames, type Frame } from "../lib/frames";
import { rampColour, rampVars, resolveColour } from "../lib/palette";
import { niceBucketSize } from "../lib/transformations";
import {
  dateTimeIso,
  formattedValueToString,
  getValueFormat,
} from "../lib/units";
import { customPlotOptions, pxr } from "./canvasPlot";
import { PanelFigure, Tooltip, useThemeVersion } from "./common";
import type { PanelProps } from "./types";
import { chartTheme, plotBox, uPlot, UPlotChart } from "./uplot";
import { HelpTip } from "../../../components/HelpTip";

export type HeatModel = {
  xs: number[];
  xEnd: number[];
  buckets: { label: string; lo?: number; hi?: number }[];
  counts: (number | null)[][]; // [x][bucket]
  max: number;
  min: number;
  yUnit?: string;
  source: "buckets" | "calculated";
};

const leValue = (le: string) => (/^\+?inf$/i.test(le) ? Infinity : Number(le));

// heatmapFromFrames builds the cells. Exported for tests.
export function heatmapFromFrames(
  frames: Frame[],
  options: any = {},
): HeatModel | null {
  const yUnit = options.yAxis?.unit;
  const fmt = (v: number) =>
    Number.isFinite(v)
      ? formattedValueToString(getValueFormat(yUnit)(v))
      : "+Inf";
  const withLe = frames.filter((f) =>
    f.fields.some((x) => x.type === "number" && x.labels?.le !== undefined),
  );
  const rowsFrame = frames.find((f) => f.meta?.type === "heatmap-rows");
  let joined: Frame | undefined;
  let bucketFields: { idx: number; le: number; name: string }[] = [];
  if (withLe.length && options.calculate !== true) {
    joined = joinFrames(withLe);
    if (!joined) return null;
    const byLe = new Map<number, number[]>();
    joined.fields.forEach((f, i) => {
      if (f.type !== "number" || f.labels?.le === undefined) return;
      const le = leValue(f.labels.le);
      if (Number.isNaN(le)) return;
      byLe.set(le, [...(byLe.get(le) ?? []), i]);
    });
    const les = [...byLe.keys()].sort((a, b) => a - b);
    const t = joined.fields.find((f) => f.type === "time")!;
    const counts: (number | null)[][] = t.values.map((_, r) =>
      les.map((le) => {
        let s: number | null = null;
        for (const i of byLe.get(le)!) {
          const v = joined!.fields[i].values[r];
          if (typeof v === "number") s = (s ?? 0) + v;
        }
        return s;
      }),
    );
    // Prometheus buckets are cumulative: subtract the bucket below.
    const cumulative = counts.every((row) =>
      row.every(
        (v, k) =>
          k === 0 ||
          v === null ||
          row[k - 1] === null ||
          v >= (row[k - 1] as number),
      ),
    );
    if (cumulative)
      for (const row of counts)
        for (let k = row.length - 1; k > 0; k--)
          if (row[k] !== null && row[k - 1] !== null)
            row[k] = Math.max(0, (row[k] as number) - (row[k - 1] as number));
    const buckets = les.map((le, k) => ({
      lo: k === 0 ? undefined : les[k - 1],
      hi: le,
      label:
        k === 0
          ? `≤ ${fmt(le)}`
          : Number.isFinite(le)
            ? `${fmt(les[k - 1])} to ${fmt(le)}`
            : `> ${fmt(les[k - 1])}`,
    }));
    return finish(t.values as number[], buckets, counts, yUnit, "buckets");
  }
  if (rowsFrame && options.calculate !== true) {
    const t = rowsFrame.fields.find((f) => f.type === "time");
    if (!t) return null;
    bucketFields = rowsFrame.fields
      .map((f, idx) => ({ f, idx }))
      .filter(({ f }) => f.type === "number")
      .map(({ f, idx }) => ({
        idx,
        le: leValue(f.labels?.le ?? f.name),
        name: f.name,
      }));
    const counts = t.values.map((_, r) =>
      bucketFields.map((b) => rowsFrame.fields[b.idx].values[r] ?? null),
    );
    const buckets = bucketFields.map((b) => ({
      label: Number.isNaN(b.le) ? b.name : fmt(b.le),
      hi: Number.isNaN(b.le) ? undefined : b.le,
    }));
    return finish(t.values as number[], buckets, counts, yUnit, "buckets");
  }
  // Calculated: values bucketed by time (each sample time, or groups of
  // them) and by value.
  const pts: { t: number; v: number }[] = [];
  for (const f of frames) {
    const t = f.fields.find((x) => x.type === "time");
    if (!t) continue;
    for (const x of f.fields)
      if (x.type === "number")
        x.values.forEach((v, r) => {
          if (
            typeof v === "number" &&
            Number.isFinite(v) &&
            typeof t.values[r] === "number"
          )
            pts.push({ t: t.values[r], v });
        });
  }
  if (!pts.length) return null;
  let tmin = Infinity,
    tmax = -Infinity,
    vmin = Infinity,
    vmax = -Infinity;
  for (const p of pts) {
    tmin = Math.min(tmin, p.t);
    tmax = Math.max(tmax, p.t);
    vmin = Math.min(vmin, p.v);
    vmax = Math.max(vmax, p.v);
  }
  const times = [...new Set(pts.map((p) => p.t))].sort((a, b) => a - b);
  const xCount = Math.min(
    times.length,
    Number(options.calculation?.xBuckets?.value) || 100,
  );
  const xStep = times.length <= xCount ? 0 : (tmax - tmin) / xCount || 1;
  const xs = xStep
    ? Array.from({ length: xCount }, (_, i) => tmin + i * xStep)
    : times;
  const yCount = Number(options.calculation?.yBuckets?.value) || 16;
  const ySize = niceBucketSize(vmax - vmin, yCount);
  const y0 = Math.floor(vmin / ySize) * ySize;
  const ny = Math.max(1, Math.floor((vmax - y0) / ySize) + 1);
  const counts: (number | null)[][] = xs.map(() => new Array(ny).fill(0));
  for (const p of pts) {
    const xi = xStep
      ? Math.min(xCount - 1, Math.floor((p.t - tmin) / xStep))
      : times.indexOf(p.t);
    const yi = Math.min(ny - 1, Math.floor((p.v - y0) / ySize));
    (counts[xi][yi] as number)++;
  }
  const buckets = Array.from({ length: ny }, (_, k) => ({
    lo: y0 + k * ySize,
    hi: y0 + (k + 1) * ySize,
    label: `${fmt(y0 + k * ySize)} to ${fmt(y0 + (k + 1) * ySize)}`,
  }));
  return finish(xs, buckets, counts, yUnit, "calculated", xStep);
}

function finish(
  xs: number[],
  buckets: HeatModel["buckets"],
  counts: (number | null)[][],
  yUnit: string | undefined,
  source: HeatModel["source"],
  step = 0,
): HeatModel {
  const gaps = xs.slice(1).map((x, i) => x - xs[i]);
  const typical =
    step ||
    (gaps.length
      ? gaps.sort((a, b) => a - b)[Math.floor(gaps.length / 2)]
      : 60000);
  const xEnd = xs.map((x, i) =>
    i + 1 < xs.length ? Math.min(xs[i + 1], x + typical * 1.5) : x + typical,
  );
  let max = 0,
    min = Infinity;
  for (const row of counts)
    for (const v of row)
      if (typeof v === "number") {
        max = Math.max(max, v);
        min = Math.min(min, v);
      }
  return {
    xs,
    xEnd,
    buckets,
    counts,
    max,
    min: Number.isFinite(min) ? min : 0,
    yUnit,
    source,
  };
}

const schemeRamp = (scheme: string | undefined) => {
  const s = (scheme ?? "").toLowerCase();
  if (/spectral|rdylbu|rdbu|piyg|prgn|brbg|puor|rdgy|diverg/.test(s))
    return "diverging";
  if (s.includes("green")) return "greens";
  if (s.includes("red") && !s.includes("or")) return "reds";
  if (s.includes("purple") || s.includes("pu")) return "purples";
  if (s.includes("orange") || s.includes("or")) return "oranges";
  return "blues";
};

export default function HeatmapPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    timeRange,
    onChangeTimeRange,
  } = props;
  const themeV = useThemeVersion();
  const model = useMemo(
    () => heatmapFromFrames(frames, options),
    [frames, options],
  );
  const [hover, setHover] = useState<{
    x: number;
    y: number;
    left: number;
    top: number;
  } | null>(null);
  const plotRef = useRef<uPlot | null>(null);
  const ramp = schemeRamp(options.color?.scheme);
  const exponent =
    options.color?.scale === "exponential"
      ? (options.color?.exponent ?? 0.5)
      : 1;
  const cmin = options.color?.min ?? 0,
    cmax = options.color?.max ?? model?.max ?? 1;
  const cellUnit = options.cellValues?.unit;
  const fmtCount = (v: number | null) =>
    v === null
      ? "No value"
      : formattedValueToString(
          getValueFormat(cellUnit ?? "short")(v, options.cellValues?.decimals),
        );
  const showLegend = options.legend?.show !== false;
  const chartH = Math.max(60, height - (showLegend ? 34 : 0));
  const hideBelow: number = options.filterValues?.le ?? 1e-9;

  const built = useMemo(() => {
    void themeV;
    if (!model || !model.xs.length) return null;
    const theme = chartTheme();
    const gap = (options.cellGap ?? 1) as number;
    const draw = (u: uPlot) => {
      const ctx = u.ctx;
      const r = pxr();
      const colours = rampVars(ramp).map(resolveColour);
      ctx.save();
      model.xs.forEach((x, i) => {
        const x0 = u.valToPos(x, "x", true),
          x1 = u.valToPos(model.xEnd[i], "x", true);
        model.counts[i].forEach((v, k) => {
          if (v === null || v <= hideBelow) return;
          const y0 = u.valToPos(k - 0.5, "y", true),
            y1 = u.valToPos(k + 0.5, "y", true);
          let t = cmax === cmin ? 1 : (v - cmin) / (cmax - cmin);
          t = Math.min(1, Math.max(0, t)) ** exponent;
          if (options.color?.reverse) t = 1 - t;
          ctx.fillStyle = colours[Math.round(t * (colours.length - 1))];
          ctx.fillRect(
            x0,
            Math.min(y0, y1) + gap * r,
            Math.max(1, x1 - x0 - gap * r),
            Math.max(1, Math.abs(y1 - y0) - gap * r),
          );
        });
      });
      ctx.restore();
    };
    return customPlotOptions({
      theme,
      xTime: true,
      xRange: [timeRange.from, timeRange.to],
      yRange: [-0.5, model.buckets.length - 0.5],
      yLabels: model.buckets.map((b) => b.label),
      rowsUp: true,
      timeZone,
      draw,
      xs: model.xs,
      onZoom: onChangeTimeRange,
      onCursor: (c) => {
        if (!c) return setHover(null);
        const xi = model.xs.findIndex(
          (x, i) => c.xVal >= x && c.xVal < model.xEnd[i],
        );
        const yi = Math.round(c.yVal);
        setHover(
          xi >= 0 && yi >= 0 && yi < model.buckets.length
            ? { x: xi, y: yi, left: c.left, top: c.top }
            : null,
        );
      },
    });
  }, [
    model,
    themeV,
    ramp,
    exponent,
    cmin,
    cmax,
    timeRange.from,
    timeRange.to,
    timeZone,
    options.cellGap,
    options.color?.reverse,
    hideBelow,
    onChangeTimeRange,
  ]);

  const onCreate = useCallback((u: uPlot | null) => (plotRef.current = u), []);
  if (!model)
    return (
      <PanelFigure
        title={title}
        summary={`${title}: no values.`}
        frames={frames}
        timeZone={timeZone}
      >
        <p className="obs-empty">No values to draw.</p>
      </PanelFigure>
    );
  let peak = { x: 0, y: 0, v: -Infinity };
  model.counts.forEach((row, i) =>
    row.forEach(
      (v, k) =>
        typeof v === "number" && v > peak.v && (peak = { x: i, y: k, v }),
    ),
  );
  const summary =
    `${title}: heatmap of ${model.buckets.length} buckets over ${model.xs.length} time slots. ` +
    (peak.v > 0
      ? `The highest count is ${fmtCount(peak.v)} in ${model.buckets[peak.y].label} at ${dateTimeIso(model.xs[peak.x], timeZone)}.`
      : "Every count is zero.");
  const cellsTable = (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label={`${title} cells`}
    >
      <table>
        <caption className="sr-only">{title}: counts per bucket</caption>
        <thead>
          <tr>
            <th scope="col">Time</th>
            {model.buckets.map((b, k) => (
              <th scope="col" key={k}>
                {b.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {model.xs.slice(0, 500).map((x, i) => (
            <tr key={i}>
              <th scope="row">{dateTimeIso(x, timeZone)}</th>
              {model.counts[i].map((v, k) => (
                <td key={k}>{fmtCount(v)}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
  const box = plotRef.current ? plotBox(plotRef.current) : { left: 0, top: 0 };
  const stops = rampVars(ramp);
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      timeZone={timeZone}
      extraData={cellsTable}
      hideData={false}
      className="obs-heatmap"
    >
      <div
        className="obs-chart"
        style={{ width, height: chartH }}
        onMouseLeave={() => setHover(null)}
      >
        {built && (
          <UPlotChart
            options={built.options}
            data={built.data}
            width={width}
            height={chartH}
            onCreate={onCreate}
          />
        )}
        {hover && (
          <Tooltip
            left={box.left + hover.left}
            top={box.top + hover.top}
            width={width}
          >
            <div className="obs-tooltip-head">
              {dateTimeIso(model.xs[hover.x], timeZone)}
            </div>
            <p>
              {model.buckets[hover.y].label}:{" "}
              <strong>{fmtCount(model.counts[hover.x][hover.y])}</strong>
            </p>
          </Tooltip>
        )}
      </div>
      {showLegend && (
        <div className="obs-ramp-legend" aria-hidden="true">
          <span>{fmtCount(cmin)}</span>
          <span
            className="obs-ramp"
            style={{
              background: `linear-gradient(to right, ${stops.join(", ")})`,
            }}
          />
          <span>{fmtCount(cmax)}</span>
          <HelpTip as="span" doc="observe" className="obs-note">
            Stronger colour means a higher count; exact counts are in Show data.
          </HelpTip>
        </div>
      )}
    </PanelFigure>
  );
}

export { rampColour };
