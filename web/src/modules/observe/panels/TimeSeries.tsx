// Time series (design §2.1): lines, bars and points with uPlot; stacking,
// fill, log axes, a second axis from overrides, thresholds as lines or
// areas (with their names drawn), a list or table legend with calcs, a
// single or all-series tooltip, drag to zoom and annotation markers.
import { useCallback, useMemo, useRef, useState } from "react";
import {
  getDisplayProcessor,
  namedSteps,
  thresholdValue,
  type DisplayValue,
} from "../lib/fieldConfig";
import {
  fieldDisplayName,
  joinFrames,
  reduceValues,
  type Field,
  type Frame,
} from "../lib/frames";
import {
  colourModeRamp,
  cssColour,
  rampColour,
  resolveColour,
  seriesColour,
  seriesDash,
  withAlpha,
} from "../lib/palette";
import { dateTimeIso, formattedValueToString } from "../lib/units";
import { describeValue, PanelFigure, Swatch, useThemeVersion } from "./common";
import {
  Legend,
  legendSize,
  legendVisible,
  type LegendItem,
  type LegendOptions,
} from "./legend";
import type { PanelProps } from "./types";
import {
  chartTheme,
  plotBox,
  timeAxis,
  tzDateFor,
  unitValues,
  uPlot,
  UPlotChart,
  valueAxis,
  type PlotBox,
} from "./uplot";

type SeriesModel = {
  key: string;
  field: Field;
  label: string;
  color: string; // CSS
  dash: number[];
  scale: string;
  proc: (v: any) => DisplayValue;
  values: (number | null)[]; // original values
  drawn: (number | null)[]; // after stacking / transforms
  custom: Record<string, any>;
};

type Model = {
  xs: number[];
  isTime: boolean;
  series: SeriesModel[];
  scales: {
    key: string;
    unit?: string;
    decimals?: number | null;
    side: "left" | "right" | "hidden";
    log?: number;
    min?: number;
    max?: number;
    softMin?: number;
    softMax?: number;
    label?: string;
    percent?: boolean;
    symlog?: number;
    centeredZero?: boolean;
    axisColour?: string;
    axisWidth?: number;
    grid?: boolean;
    border?: boolean;
  }[];
  frame?: Frame;
};

// Exemplars: sample points linked to a trace, sent as frames of type
// "exemplar" (Time, Value, series, then the exemplar's labels).
type ExemplarPoint = {
  time: number;
  value: number;
  series: string;
  traceId: string;
  labels: Record<string, string>;
};

const isExemplarFrame = (f: Frame) => f.meta?.type === "exemplar";

function exemplarsOf(frames: Frame[]): ExemplarPoint[] {
  const out: ExemplarPoint[] = [];
  for (const f of frames.filter(isExemplarFrame)) {
    const time = f.fields.find((x) => x.type === "time");
    const value = f.fields.find((x) => x.type === "number");
    if (!time || !value) continue;
    const rest = f.fields.filter((x) => x !== time && x !== value);
    time.values.forEach((t, i) => {
      const v = value.values[i];
      if (typeof t !== "number" || typeof v !== "number" || !Number.isFinite(v))
        return;
      const labels: Record<string, string> = {};
      for (const x of rest)
        if (x.name !== "series" && x.values[i])
          labels[x.name] = String(x.values[i]);
      const series = String(
        rest.find((x) => x.name === "series")?.values[i] ?? "",
      );
      out.push({
        time: t,
        value: v,
        series,
        traceId: labels.trace_id ?? labels.traceID ?? labels.traceId ?? "",
        labels,
      });
    });
  }
  return out.slice(0, 2000);
}

function buildModel(
  frames: Frame[],
  keepColours: boolean | undefined,
  timeZone: string | undefined,
): Model {
  const withTime = frames.filter(
    (f) =>
      !isExemplarFrame(f) &&
      f.fields.some((x) => x.type === "time") &&
      f.fields.some((x) => x.type === "number"),
  );
  let frame: Frame | undefined;
  let isTime = true;
  if (withTime.length) frame = joinFrames(withTime);
  else {
    // XY: a numeric x field (the first number field) against the rest.
    const f = frames.find(
      (fr) =>
        !isExemplarFrame(fr) &&
        fr.fields.filter((x) => x.type === "number").length >= 2,
    );
    if (f) {
      const x = f.fields.find((v) => v.type === "number")!;
      const order = [...x.values.keys()].sort(
        (a, b) => (x.values[a] ?? 0) - (x.values[b] ?? 0),
      );
      frame = {
        ...f,
        fields: [x, ...f.fields.filter((v) => v !== x)].map((v) => ({
          ...v,
          values: order.map((i) => v.values[i]),
        })),
      };
      isTime = false;
    }
  }
  if (!frame) return { xs: [], isTime, series: [], scales: [] };
  let xField = isTime
    ? frame.fields.find((f) => f.type === "time")!
    : frame.fields[0];
  let xs = xField.values.map((v) => (typeof v === "number" ? v : Number(v)));
  // insertNulls: a gap wider than the threshold breaks the line there.
  const gap = Math.max(
    0,
    ...frame.fields.map((f) =>
      typeof f.config?.custom?.insertNulls === "number"
        ? f.config.custom.insertNulls
        : 0,
    ),
  );
  if (gap > 0 && xs.length > 1) {
    const order: number[] = [];
    xs.forEach((x, i) => {
      if (i && x - xs[i - 1] > gap) order.push(-1);
      order.push(i);
    });
    if (order.length > xs.length) {
      const oldXs = xs;
      xs = order.map((i, k) => (i >= 0 ? oldXs[i] : oldXs[order[k - 1]] + gap));
      const oldX = xField;
      frame = {
        ...frame,
        fields: frame.fields.map((f) =>
          f === oldX
            ? (xField = { ...f, values: xs })
            : { ...f, values: order.map((i) => (i >= 0 ? f.values[i] : null)) },
        ),
      };
    }
  }
  const series: SeriesModel[] = [];
  const scales: Model["scales"] = [];
  let i = 0;
  for (const field of frame.fields) {
    if (field === xField || field.type !== "number") continue;
    const custom = field.config?.custom ?? {};
    if (custom.hideFrom?.viz) continue;
    const proc = getDisplayProcessor(field, { timeZone, keepColours });
    const mode = field.config?.color?.mode ?? "palette-classic";
    const idx = field.state?.seriesIndex ?? i;
    let color = seriesColour(idx);
    if (mode === "fixed" || mode === "shades")
      color = cssColour(field.config?.color?.fixedColor, keepColours, color);
    else if (mode === "thresholds") {
      const last = reduceValues(field.values, ["lastNotNull"]).lastNotNull;
      color = proc(last).color;
    } else if (colourModeRamp(mode)) {
      // Continuous schemes colour each series by one of its values
      // (color.seriesBy), placed in the field's range.
      const by = field.config?.color?.seriesBy ?? "last";
      const r = reduceValues(field.values, ["lastNotNull", "min", "max"]);
      const v = by === "min" ? r.min : by === "max" ? r.max : r.lastNotNull;
      const lo = field.state?.range?.min ?? r.min,
        hi = field.state?.range?.max ?? r.max;
      if (
        typeof v === "number" &&
        typeof lo === "number" &&
        typeof hi === "number"
      )
        color = rampColour(
          colourModeRamp(mode)!,
          hi > lo ? (v - lo) / (hi - lo) : 0.5,
        );
    }
    // A Compare With series (labelled "… ago") is drawn dashed unless the
    // panel sets a line style; its name says which it is, not only its look.
    const compared =
      !!field.labels?.time_shift ||
      / \(\S+ ago\)$/.test(String(field.config?.displayNameFromDS ?? ""));
    const dash: number[] =
      compared && !custom.lineStyle?.fill
        ? [8, 5]
        : custom.lineStyle?.fill === "dash"
          ? (custom.lineStyle.dash ?? [10, 10])
          : custom.lineStyle?.fill === "dot"
            ? (custom.lineStyle.dash ?? [0, 10])
            : custom.lineStyle?.fill === "solid"
              ? []
              : seriesDash(i);
    const unit = field.config?.unit;
    const placement: string = custom.axisPlacement ?? "auto";
    const log =
      custom.scaleDistribution?.type === "log"
        ? (custom.scaleDistribution.log ?? 2)
        : undefined;
    const symlog =
      custom.scaleDistribution?.type === "symlog"
        ? (custom.scaleDistribution.linearThreshold ?? 1)
        : undefined;
    const percent = custom.stacking?.mode === "percent";
    const scaleKey = `y:${percent ? "percent" : (unit ?? "")}:${placement === "right" ? "r" : placement === "hidden" ? "h" : ""}:${log ?? ""}:${symlog ?? ""}`;
    let scale = scales.find((s) => s.key === scaleKey);
    if (!scale) {
      const side: "left" | "right" | "hidden" =
        placement === "hidden"
          ? "hidden"
          : placement === "right"
            ? "right"
            : placement === "left"
              ? "left"
              : scales.filter((s) => s.side !== "hidden").length
                ? "right"
                : "left";
      scale = {
        key: scaleKey,
        unit: percent ? "percentunit" : unit,
        decimals: field.config?.decimals,
        side,
        log,
        min: percent ? 0 : (field.config?.min ?? undefined),
        max: percent ? 1 : (field.config?.max ?? undefined),
        softMin: custom.axisSoftMin,
        softMax: custom.axisSoftMax,
        label: custom.axisLabel,
        percent,
        symlog,
        centeredZero: !!custom.axisCenteredZero,
        axisColour: custom.axisColorMode === "series" ? color : undefined,
        axisWidth: custom.axisWidth,
        grid: custom.axisGridShow,
        border: !!custom.axisBorderShow,
      };
      scales.push(scale);
    }
    const values = field.values.map((v) =>
      typeof v === "number" && Number.isFinite(v) ? v : null,
    );
    const sign = custom.transform === "negative-Y" ? -1 : 1;
    series.push({
      key: `${i}`,
      field,
      label:
        field.state?.displayName ?? fieldDisplayName(field, frame, [frame]),
      color,
      dash,
      scale: scaleKey,
      proc,
      values,
      drawn: values.map((v) =>
        v === null ? null : log && v <= 0 ? null : v * sign,
      ),
      custom,
    });
    i++;
  }
  // Stacking: cumulative sums within each stack group and scale.
  const groups = new Map<string, SeriesModel[]>();
  for (const s of series) {
    const m = s.custom.stacking?.mode;
    if (!m || m === "none") continue;
    const g = `${s.scale}|${s.custom.stacking.group ?? "A"}`;
    groups.set(g, [...(groups.get(g) ?? []), s]);
  }
  for (const list of groups.values()) {
    const percent = list[0].custom.stacking.mode === "percent";
    const totals = xs.map((_, r) =>
      list.reduce((t, s) => t + Math.abs(s.values[r] ?? 0), 0),
    );
    const acc = new Array(xs.length).fill(0);
    for (const s of list) {
      s.drawn = s.values.map((v, r) => {
        if (v === null) return null;
        acc[r] += percent ? (totals[r] ? v / totals[r] : 0) : v;
        return acc[r];
      });
    }
  }
  return { xs, isTime, series, scales, frame };
}

// gradientFill: "opacity" and "hue" fade the fill from the line down to
// clear; "scheme" uses the same fade (the colour comes from the scheme).
export function gradientFill(
  mode: string | undefined,
  colour: string,
  opacity: number,
): uPlot.Series["fill"] {
  if (!mode || mode === "none") return withAlpha(colour, opacity);
  return (u: uPlot) => {
    const { top, height } = u.bbox;
    const g = u.ctx.createLinearGradient(0, top, 0, top + height);
    g.addColorStop(0, withAlpha(colour, Math.min(1, opacity * 1.5)));
    g.addColorStop(1, withAlpha(colour, 0));
    return g;
  };
}

// drawSymbol draws one point marker of Grafana's pointSymbol shapes.
export function drawSymbol(
  ctx: CanvasRenderingContext2D,
  symbol: string,
  x: number,
  y: number,
  r: number,
) {
  ctx.beginPath();
  if (symbol === "square") ctx.rect(x - r, y - r, 2 * r, 2 * r);
  else if (symbol === "triangle") {
    ctx.moveTo(x, y - r);
    ctx.lineTo(x + r, y + r);
    ctx.lineTo(x - r, y + r);
    ctx.closePath();
  } else if (symbol === "diamond") {
    ctx.moveTo(x, y - r);
    ctx.lineTo(x + r, y);
    ctx.lineTo(x, y + r);
    ctx.lineTo(x - r, y);
    ctx.closePath();
  } else ctx.arc(x, y, r, 0, Math.PI * 2);
  ctx.fill();
  ctx.stroke();
}

function pathsFor(custom: Record<string, any>) {
  const p = uPlot.paths;
  const style = custom.drawStyle ?? "line";
  if (style === "bars")
    return p.bars!({
      size: [custom.barWidthFactor ?? 0.6, custom.barMaxWidth ?? 100],
      align: (custom.barAlignment ?? 0) as -1 | 0 | 1,
    });
  if (style === "points") return () => null;
  const interp = custom.lineInterpolation ?? "linear";
  if (interp === "smooth") return p.spline!();
  if (interp === "stepBefore") return p.stepped!({ align: -1 });
  if (interp === "stepAfter") return p.stepped!({ align: 1 });
  return p.linear!();
}

// panelZone reads Grafana's panel timezone option (a list, first wins);
// empty or "dashboard" means the dashboard's zone.
export function panelZone(tz: unknown): string | undefined {
  const z = Array.isArray(tz) ? tz.find((x) => typeof x === "string" && x) : tz;
  return typeof z === "string" && z && z !== "dashboard" ? z : undefined;
}

export default function TimeSeriesPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    timeRange,
    title,
    onChangeTimeRange,
    keepColours,
    annotations,
    onOpenTrace,
  } = props;
  // options.timezone (Grafana's panel time zone) wins over the dashboard's.
  const timeZone = panelZone(options.timezone) ?? props.timeZone;
  const themeV = useThemeVersion();
  const model = useMemo(
    () => buildModel(frames, keepColours, timeZone),
    [frames, keepColours, timeZone],
  );
  const exemplars = useMemo(() => exemplarsOf(frames), [frames]);
  const [hidden, setHidden] = useState<Set<string>>(new Set());
  const [cursor, setCursor] = useState<{
    idx: number;
    left: number;
    top: number;
  } | null>(null);
  const [box, setBox] = useState<{
    box: PlotBox;
    min: number;
    max: number;
  } | null>(null);
  const plotRef = useRef<uPlot | null>(null);
  const legendOpts: LegendOptions = {
    showLegend: true,
    displayMode: "list",
    placement: "bottom",
    calcs: [],
    ...(options.legend ?? {}),
  };
  const visibleLegend = model.series.filter((s) => !s.custom.hideFrom?.legend);
  const lsize = legendSize(legendOpts, visibleLegend.length, width, height);
  const chartW = Math.max(80, width - lsize.width);
  const chartH = Math.max(60, height - lsize.height);
  const tooltipMode: string = options.tooltip?.mode ?? "single";

  const data = useMemo<uPlot.AlignedData>(
    () => [model.xs, ...model.series.map((s) => s.drawn)] as uPlot.AlignedData,
    [model],
  );

  const uopts = useMemo(() => {
    void themeV;
    const theme = chartTheme();
    const axes: uPlot.Axis[] = [
      model.isTime
        ? timeAxis(theme, {}, timeZone)
        : valueAxis(theme, {
            side: 2,
            values: unitValues(model.series[0]?.field.config?.unit),
            size: 30,
          }),
    ];
    const scales: uPlot.Scales = {
      x: model.isTime
        ? {
            time: true,
            range: () => [timeRange.from, timeRange.to] as uPlot.Range.MinMax,
          }
        : { time: false },
    };
    // Exemplars sit on the first value scale, which stretches to show them.
    let exLo = Infinity,
      exHi = -Infinity;
    if (model.isTime)
      for (const e of exemplars)
        if (e.time >= timeRange.from && e.time <= timeRange.to) {
          exLo = Math.min(exLo, e.value);
          exHi = Math.max(exHi, e.value);
        }
    for (const s of model.scales) {
      const withEx = s.key === model.scales[0]?.key && exLo <= exHi;
      scales[s.key] = {
        distr: s.log ? 3 : s.symlog ? 4 : 1,
        log: (s.log ?? 10) as uPlot.Scale.LogBase,
        asinh: s.symlog,
        range: (_u, rmin, rmax) => {
          const dmin = withEx
              ? Math.min(Number.isFinite(rmin) ? rmin : exLo, exLo)
              : rmin,
            dmax = withEx
              ? Math.max(Number.isFinite(rmax) ? rmax : exHi, exHi)
              : rmax;
          if (s.log)
            return uPlot.rangeLog(
              Math.max(dmin || 1, 1e-9),
              Math.max(dmax || 1, 1e-9),
              s.log as uPlot.Scale.LogBase,
              true,
            );
          const dlo = Number.isFinite(dmin) ? dmin : 0,
            dhi = Number.isFinite(dmax) ? dmax : 1;
          // Bars and filled series start at zero.
          const zero = model.series.some(
            (x) =>
              x.scale === s.key &&
              (x.custom.drawStyle === "bars" ||
                (x.custom.fillOpacity ?? 0) > 0 ||
                x.custom.stacking?.mode === "normal"),
          );
          let lo =
            s.min ??
            Math.min(
              dlo,
              s.softMin ?? Infinity,
              zero && dlo > 0 ? 0 : Infinity,
            );
          let hi =
            s.max ??
            Math.max(
              dhi,
              s.softMax ?? -Infinity,
              zero && dhi < 0 ? 0 : -Infinity,
            );
          if (lo === hi) {
            lo = lo - 1;
            hi = hi + 1;
          }
          const pad = (hi - lo) * 0.05;
          if (s.centeredZero) {
            const m = Math.max(Math.abs(lo), Math.abs(hi)) * 1.05;
            return [-m, m] as uPlot.Range.MinMax;
          }
          if (s.symlog)
            return uPlot.rangeAsinh(lo, hi, 10, true) as uPlot.Range.MinMax;
          return [
            s.min ?? (lo === 0 ? 0 : lo - pad),
            s.max ?? hi + pad,
          ] as uPlot.Range.MinMax;
        },
      };
      if (s.side !== "hidden")
        axes.push(
          valueAxis(theme, {
            scale: s.key,
            side: s.side === "right" ? 1 : 3,
            values: unitValues(s.unit, s.decimals),
            label: s.label,
            grid: {
              show:
                s.grid !== false &&
                s === model.scales.find((x) => x.side !== "hidden"),
              stroke: theme.grid,
              width: 1,
            },
            ...(s.axisColour ? { stroke: resolveColour(s.axisColour) } : {}),
            ...(s.axisWidth ? { size: s.axisWidth } : {}),
            ...(s.border
              ? { border: { show: true, stroke: theme.text, width: 1 } }
              : {}),
          }),
        );
    }
    const series: uPlot.Series[] = [{}];
    const bands: uPlot.Band[] = [];
    const prevInGroup = new Map<string, number>();
    model.series.forEach((s, i) => {
      const stroke = resolveColour(s.color);
      const fillOpacity =
        (s.custom.fillOpacity ?? (s.custom.drawStyle === "bars" ? 80 : 0)) /
        100;
      const stackKey =
        s.custom.stacking?.mode && s.custom.stacking.mode !== "none"
          ? `${s.scale}|${s.custom.stacking.group ?? "A"}`
          : null;
      const prev = stackKey ? prevInGroup.get(stackKey) : undefined;
      if (stackKey) prevInGroup.set(stackKey, i + 1);
      const line = s.custom.lineColor
        ? resolveColour(cssColour(s.custom.lineColor, keepColours))
        : stroke;
      const fillBase = s.custom.fillColor
        ? resolveColour(cssColour(s.custom.fillColor, keepColours))
        : stroke;
      const fill: uPlot.Series["fill"] | undefined =
        fillOpacity > 0
          ? gradientFill(s.custom.gradientMode, fillBase, fillOpacity)
          : undefined;
      if (prev !== undefined && fill)
        bands.push({ series: [i + 1, prev], fill });
      // fillBelowTo: fill the space down to another series instead of zero.
      const below = s.custom.fillBelowTo
        ? model.series.findIndex(
            (o) =>
              o !== s &&
              (o.label === s.custom.fillBelowTo ||
                o.field.name === s.custom.fillBelowTo),
          )
        : -1;
      if (below >= 0 && fill && prev === undefined)
        bands.push({ series: [i + 1, below + 1], fill });
      const showPoints = s.custom.showPoints ?? "auto";
      const symbol: string = s.custom.pointSymbol ?? "circle";
      const pointFill = s.custom.pointColor
        ? resolveColour(cssColour(s.custom.pointColor, keepColours))
        : s.dash.length
          ? theme.panel
          : line;
      series.push({
        label: s.label,
        scale: s.scale,
        stroke: line,
        width:
          s.custom.drawStyle === "points" ? 0 : (s.custom.lineWidth ?? 1.5),
        dash: s.dash.length ? s.dash : undefined,
        fill: prev === undefined && below < 0 ? fill : undefined,
        paths: pathsFor(s.custom),
        spanGaps: !!s.custom.spanNulls,
        show: !hidden.has(s.key),
        points: {
          show:
            symbol !== "circle"
              ? false
              : s.custom.drawStyle === "points" || showPoints === "always"
                ? true
                : showPoints === "never"
                  ? false
                  : undefined,
          size: s.custom.pointSize ?? 5,
          stroke: line,
          fill: pointFill,
        },
      });
    });
    // Threshold lines and areas, with the step names written at the edge.
    const thresholdSeries = model.series.find(
      (s) =>
        s.custom.thresholdsStyle?.mode &&
        s.custom.thresholdsStyle.mode !== "off" &&
        s.field.config?.thresholds,
    );
    const drawThresholds = (u: uPlot, areas: boolean) => {
      if (!thresholdSeries) return;
      const mode: string = thresholdSeries.custom.thresholdsStyle.mode;
      const t = thresholdSeries.field.config!.thresholds;
      const steps = namedSteps(t);
      const range = thresholdSeries.field.state?.range;
      const { ctx } = u;
      const { left, top, width: w, height: h } = u.bbox;
      const pos = (v: number) =>
        u.valToPos(
          thresholdValue(v, t, range ?? undefined),
          thresholdSeries.scale,
          true,
        );
      ctx.save();
      ctx.beginPath();
      ctx.rect(left, top, w, h);
      ctx.clip();
      steps.forEach((st, k) => {
        const colour = resolveColour(cssColour(st.color, keepColours));
        const y0 = k === 0 ? top + h : pos(st.value as number);
        const y1 =
          k + 1 < steps.length ? pos(steps[k + 1].value as number) : top;
        if (areas && mode.includes("area")) {
          ctx.fillStyle = withAlpha(colour, 0.1);
          ctx.fillRect(left, Math.min(y0, y1), w, Math.abs(y0 - y1));
        }
        if (
          !areas &&
          k > 0 &&
          (mode.includes("line") || mode.includes("dashed"))
        ) {
          const r = uPlot.pxRatio || 1;
          ctx.strokeStyle = colour;
          ctx.lineWidth = r;
          ctx.setLineDash(mode.includes("dashed") ? [6 * r, 4 * r] : []);
          ctx.beginPath();
          ctx.moveTo(left, y0);
          ctx.lineTo(left + w, y0);
          ctx.stroke();
          ctx.setLineDash([]);
          ctx.font = theme.font.replace(
            /^(\d+)px/,
            (_m, n) => `${Math.round(Number(n) * r)}px`,
          );
          ctx.fillStyle = theme.text;
          ctx.textAlign = "right";
          ctx.textBaseline = "bottom";
          ctx.fillText(st.name, left + w - 4 * r, y0 - 2 * r);
        }
      });
      ctx.restore();
    };
    const drawAnnotations = (u: uPlot) => {
      if (!annotations?.length || !model.isTime) return;
      const { ctx } = u;
      const { top, height: h, left, width: w } = u.bbox;
      const r = uPlot.pxRatio || 1;
      ctx.save();
      for (const a of annotations) {
        const colour = resolveColour(
          cssColour(a.color ?? "purple", keepColours),
        );
        const x0 = u.valToPos(a.time, "x", true);
        if (a.timeEnd && a.timeEnd > a.time) {
          const x1 = u.valToPos(a.timeEnd, "x", true);
          ctx.fillStyle = withAlpha(colour, 0.12);
          const lx = Math.max(left, x0),
            rx = Math.min(left + w, x1);
          if (rx > lx) ctx.fillRect(lx, top, rx - lx, h);
        }
        if (x0 < left || x0 > left + w) continue;
        ctx.strokeStyle = colour;
        ctx.lineWidth = r;
        ctx.setLineDash([3 * r, 3 * r]);
        ctx.beginPath();
        ctx.moveTo(x0, top);
        ctx.lineTo(x0, top + h);
        ctx.stroke();
      }
      ctx.restore();
    };
    // Point symbols other than circles are drawn here, at every point.
    const drawSymbols = (u: uPlot) => {
      const r0 = uPlot.pxRatio || 1;
      model.series.forEach((s, k) => {
        const symbol: string = s.custom.pointSymbol ?? "circle";
        if (symbol === "circle" || hidden.has(s.key)) return;
        const pts = s.custom.showPoints ?? "auto";
        if (s.custom.drawStyle !== "points") {
          if (pts === "never") return;
          if (pts === "auto" && model.xs.length > u.bbox.width / r0 / 8) return;
        }
        const col = resolveColour(
          cssColour(
            s.custom.pointColor ?? s.custom.lineColor,
            keepColours,
            s.color,
          ),
        );
        const { ctx } = u;
        const { left, top, width: w, height: h } = u.bbox;
        ctx.save();
        ctx.beginPath();
        ctx.rect(left, top, w, h);
        ctx.clip();
        ctx.fillStyle = col;
        ctx.strokeStyle = theme.panel;
        ctx.lineWidth = r0;
        const r = ((s.custom.pointSize ?? 5) / 2) * r0;
        const ys = u.data[k + 1] as (number | null)[];
        for (let j = 0; j < ys.length; j++) {
          const v = ys[j];
          if (v === null || v === undefined) continue;
          drawSymbol(
            ctx,
            symbol,
            u.valToPos(model.xs[j], "x", true),
            u.valToPos(v, s.scale, true),
            r,
          );
        }
        ctx.restore();
      });
    };
    // Exemplars as small diamonds on the first value axis.
    const exemplarScale = model.scales[0]?.key;
    const drawExemplars = (u: uPlot) => {
      if (!exemplars.length || !model.isTime || !exemplarScale) return;
      const { ctx } = u;
      const { left, top, width: w, height: h } = u.bbox;
      const r = (uPlot.pxRatio || 1) * 4;
      ctx.save();
      ctx.beginPath();
      ctx.rect(left, top, w, h);
      ctx.clip();
      ctx.fillStyle = resolveColour(cssColour("orange", keepColours));
      ctx.strokeStyle = theme.panel;
      ctx.lineWidth = uPlot.pxRatio || 1;
      for (const e of exemplars) {
        const x = u.valToPos(e.time, "x", true),
          y = u.valToPos(e.value, exemplarScale, true);
        ctx.beginPath();
        ctx.moveTo(x, y - r);
        ctx.lineTo(x + r, y);
        ctx.lineTo(x, y + r);
        ctx.lineTo(x - r, y);
        ctx.closePath();
        ctx.fill();
        ctx.stroke();
      }
      ctx.restore();
    };
    const o: Omit<uPlot.Options, "width" | "height"> = {
      ms: 1,
      tzDate: tzDateFor(timeZone),
      series,
      bands,
      axes,
      scales,
      legend: { show: false },
      padding: [8, 8, 0, 0],
      cursor: {
        drag: {
          x: !!onChangeTimeRange && model.isTime,
          y: false,
          setScale: false,
        },
        points: { size: 7, fill: theme.panel },
        focus: { prox: 30 },
        x: true,
        y: false,
      },
      select: { show: true, left: 0, top: 0, width: 0, height: 0 },
      focus: { alpha: 0.4 },
      hooks: {
        drawAxes: [(u) => drawThresholds(u, true)],
        draw: [
          (u) => drawThresholds(u, false),
          drawSymbols,
          drawAnnotations,
          drawExemplars,
        ],
        setCursor: [
          (u) => {
            const idx = u.cursor.idx;
            if (
              idx === null ||
              idx === undefined ||
              u.cursor.left === undefined ||
              u.cursor.left < 0
            )
              setCursor(null);
            else
              setCursor({ idx, left: u.cursor.left, top: u.cursor.top ?? 0 });
          },
        ],
        setSelect: [
          (u) => {
            if (!onChangeTimeRange || u.select.width < 3) return;
            const from = u.posToVal(u.select.left, "x"),
              to = u.posToVal(u.select.left + u.select.width, "x");
            u.setSelect({ left: 0, top: 0, width: 0, height: 0 }, false);
            if (to > from)
              onChangeTimeRange({ from: Math.round(from), to: Math.round(to) });
          },
        ],
        setSize: [
          (u) =>
            setBox({
              box: plotBox(u),
              min: u.scales.x.min ?? 0,
              max: u.scales.x.max ?? 1,
            }),
        ],
        setScale: [
          (u, key) =>
            key === "x" &&
            setBox({
              box: plotBox(u),
              min: u.scales.x.min ?? 0,
              max: u.scales.x.max ?? 1,
            }),
        ],
        ready: [
          (u) =>
            setBox({
              box: plotBox(u),
              min: u.scales.x.min ?? 0,
              max: u.scales.x.max ?? 1,
            }),
        ],
      },
    };
    return o;
    // hidden is applied through setSeries below once the chart exists.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    model,
    themeV,
    timeRange.from,
    timeRange.to,
    timeZone,
    keepColours,
    annotations,
    exemplars,
    onChangeTimeRange,
  ]);

  const onCreate = useCallback((u: uPlot | null) => {
    plotRef.current = u;
  }, []);

  const toggle = (key: string, only: boolean) => {
    setHidden((h) => {
      let next: Set<string>;
      if (only) {
        const allOthersHidden = model.series.every(
          (s) => s.key === key || h.has(s.key),
        );
        next = allOthersHidden
          ? new Set()
          : new Set(
              model.series.filter((s) => s.key !== key).map((s) => s.key),
            );
      } else {
        next = new Set(h);
        if (next.has(key)) next.delete(key);
        else next.add(key);
      }
      model.series.forEach((s, i) =>
        plotRef.current?.setSeries(i + 1, { show: !next.has(s.key) }),
      );
      return next;
    });
  };

  const fmtX = (x: number) =>
    model.isTime ? dateTimeIso(x, timeZone) : String(x);
  const calcs = legendOpts.calcs ?? [];
  const legendItems: LegendItem[] = visibleLegend.map((s) => {
    const r = reduceValues(s.values, calcs);
    const values: Record<string, string> = {};
    for (const c of calcs)
      values[c] =
        typeof r[c] === "number"
          ? formattedValueToString(s.proc(r[c]))
          : r[c] === null
            ? "No value"
            : String(r[c]);
    return {
      key: s.key,
      label: s.label,
      color: s.color,
      dash: s.dash,
      values,
      hidden: hidden.has(s.key),
    };
  });

  const summary = (() => {
    if (!model.series.length) return `${title}: no series.`;
    const span =
      model.isTime && model.xs.length
        ? ` from ${fmtX(model.xs[0])} to ${fmtX(model.xs[model.xs.length - 1])}`
        : "";
    const parts = model.series.slice(0, 12).map((s) => {
      const r = reduceValues(s.values, ["lastNotNull", "min", "max"]);
      if (r.lastNotNull === null) return `${s.label}: no samples`;
      return `${s.label}: last ${describeValue(s.proc(r.lastNotNull))}, min ${formattedValueToString(s.proc(r.min))}, max ${formattedValueToString(s.proc(r.max))}`;
    });
    const more =
      model.series.length > 12
        ? `. And ${model.series.length - 12} more series`
        : "";
    const ann = annotations?.length
      ? `. ${annotations.length} annotation${annotations.length === 1 ? "" : "s"}`
      : "";
    const ex = exemplars.length
      ? `. ${exemplars.length} exemplar${exemplars.length === 1 ? "" : "s"}`
      : "";
    return `${title}: ${model.series.length} series${span}. ${parts.join(". ")}${more}${ann}${ex}.`;
  })();

  // Tooltip rows.
  const tip = (() => {
    if (!cursor || tooltipMode === "none" || !model.series.length) return null;
    const idx = cursor.idx;
    let rows = model.series
      .map((s, i) => ({ s, i }))
      .filter(({ s }) => !hidden.has(s.key) && !s.custom.hideFrom?.tooltip)
      .filter(({ s }) => !options.tooltip?.hideZeros || s.values[idx] !== 0);
    if (tooltipMode === "single") {
      const u = plotRef.current;
      let best: { s: SeriesModel; i: number } | null = null,
        bestD = Infinity;
      for (const r of rows) {
        const v = r.s.drawn[idx];
        if (v === null || !u) continue;
        const d = Math.abs(u.valToPos(v, r.s.scale) - cursor.top);
        if (d < bestD) {
          bestD = d;
          best = r;
        }
      }
      rows = best ? [best] : [];
    } else if (options.tooltip?.sort && options.tooltip.sort !== "none") {
      const dir = options.tooltip.sort === "desc" ? -1 : 1;
      rows = [...rows].sort(
        (a, b) =>
          dir *
          ((a.s.values[idx] ?? -Infinity) - (b.s.values[idx] ?? -Infinity)),
      );
    }
    if (!rows.length) return null;
    const left = (box?.box.left ?? 0) + cursor.left;
    const flip = left > chartW * 0.6;
    return (
      <div
        className="obs-tooltip"
        role="status"
        style={{
          left: flip ? undefined : left + 12,
          right: flip ? chartW - left + 12 : undefined,
          top: Math.max(0, (box?.box.top ?? 0) + cursor.top - 10),
          maxWidth: options.tooltip?.maxWidth || undefined,
          maxHeight: options.tooltip?.maxHeight || undefined,
          overflowY: options.tooltip?.maxHeight ? "auto" : undefined,
        }}
      >
        <div className="obs-tooltip-head">{fmtX(model.xs[idx])}</div>
        <table>
          <tbody>
            {rows.map(({ s }) => (
              <tr key={s.key}>
                <th scope="row">
                  <Swatch color={s.color} dash={s.dash} />
                  {s.label}
                </th>
                <td>
                  {s.values[idx] === null
                    ? "No value"
                    : describeValue(s.proc(s.values[idx]))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  })();

  const annMarkers =
    box && annotations?.length && model.isTime
      ? annotations
          .map((a, k) => {
            const frac = (a.time - box.min) / (box.max - box.min || 1);
            if (frac < 0 || frac > 1) return null;
            return (
              <button
                type="button"
                key={a.id ?? k}
                className="obs-annotation"
                style={{
                  left: box.box.left + frac * box.box.width - 5,
                  top: box.box.top + box.box.height - 5,
                }}
                title={`${dateTimeIso(a.time, timeZone)}: ${a.title ? a.title + " — " : ""}${a.text}`}
                aria-label={`Annotation at ${dateTimeIso(a.time, timeZone)}: ${a.title ? a.title + ", " : ""}${a.text}`}
              >
                <span aria-hidden="true" />
              </button>
            );
          })
          .filter(Boolean)
      : null;

  // Exemplar markers open their trace; the canvas draws the diamonds.
  const exemplarScale = model.scales[0]?.key;
  const openTrace = (id: string) =>
    onOpenTrace
      ? onOpenTrace(id)
      : (location.hash = `#observe/traces/${encodeURIComponent(id)}`);
  const exemplarLabel = (e: ExemplarPoint) =>
    `Exemplar at ${dateTimeIso(e.time, timeZone)}, value ${e.value}${e.series ? `, series ${e.series}` : ""}${e.traceId ? `, trace ${e.traceId}` : ""}`;
  const exMarkers =
    box && exemplars.length && model.isTime && exemplarScale && plotRef.current
      ? exemplars
          .map((e, k) => {
            const u = plotRef.current!;
            const x = u.valToPos(e.time, "x"),
              y = u.valToPos(e.value, exemplarScale);
            if (
              !Number.isFinite(x) ||
              !Number.isFinite(y) ||
              x < 0 ||
              x > box.box.width ||
              y < 0 ||
              y > box.box.height ||
              !e.traceId
            )
              return null;
            return (
              <button
                type="button"
                key={`ex${k}`}
                className="obs-exemplar"
                style={{ left: box.box.left + x - 6, top: box.box.top + y - 6 }}
                title={`${exemplarLabel(e)}. Open the trace.`}
                aria-label={`${exemplarLabel(e)}. Open the trace`}
                onClick={() => openTrace(e.traceId)}
              />
            );
          })
          .filter(Boolean)
      : null;

  const annotationTable = annotations?.length ? (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label={`${title} annotations`}
    >
      <table>
        <caption className="sr-only">Annotations</caption>
        <thead>
          <tr>
            <th scope="col">Time</th>
            <th scope="col">End</th>
            <th scope="col">Annotation</th>
            <th scope="col">Tags</th>
          </tr>
        </thead>
        <tbody>
          {annotations.map((a, k) => (
            <tr key={a.id ?? k}>
              <th scope="row">{dateTimeIso(a.time, timeZone)}</th>
              <td>{a.timeEnd ? dateTimeIso(a.timeEnd, timeZone) : ""}</td>
              <td>{a.title ? `${a.title}: ${a.text}` : a.text}</td>
              <td>{(a.tags ?? []).join(", ")}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  ) : undefined;

  const legend =
    legendVisible(legendOpts) && legendItems.length ? (
      <Legend
        items={legendItems}
        options={legendOpts}
        onToggle={toggle}
        label={title}
      />
    ) : null;

  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={model.frame ? [model.frame] : frames}
      timeZone={timeZone}
      keepColours={keepColours}
      extraData={annotationTable}
      className="obs-timeseries"
    >
      <div
        className={
          "obs-chart-with-legend" +
          (legendOpts.placement === "right" ? " right" : "")
        }
        style={{ maxHeight: height }}
      >
        <div
          className="obs-chart"
          style={{ width: chartW, height: chartH }}
          onMouseLeave={() => setCursor(null)}
        >
          {model.series.length ? (
            <UPlotChart
              options={uopts}
              data={data}
              width={chartW}
              height={chartH}
              onCreate={onCreate}
            />
          ) : (
            <p className="obs-empty">No series to draw.</p>
          )}
          {annMarkers}
          {exMarkers}
          {tip}
        </div>
        {legend}
      </div>
    </PanelFigure>
  );
}
