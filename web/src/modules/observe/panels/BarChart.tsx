// Bar chart (design §2.1): a categorical x (a string or time field),
// grouped or stacked bars, vertical or horizontal, with value labels.
// Every second series is hatched, so neighbouring series differ by
// texture as well as hue.
import { useCallback, useMemo, useRef, useState } from "react";
import { getDisplayProcessor, type DisplayValue } from "../lib/fieldConfig";
import {
  fieldDisplayName,
  frameLength,
  reduceValues,
  type Field,
  type Frame,
} from "../lib/frames";
import { cssColour, resolveColour, seriesColour } from "../lib/palette";
import { dateTimeIso, formattedValueToString } from "../lib/units";
import { customPlotOptions, hatch, pxr } from "./canvasPlot";
import {
  describeValue,
  PanelFigure,
  Swatch,
  Tooltip,
  useThemeVersion,
} from "./common";
import {
  Legend,
  legendSize,
  legendVisible,
  type LegendOptions,
} from "./legend";
import type { PanelProps } from "./types";
import { chartTheme, plotBox, uPlot, UPlotChart } from "./uplot";

type BarSeries = {
  field: Field;
  label: string;
  color: string;
  proc: (v: any) => DisplayValue;
  values: (number | null)[];
  hatched: boolean;
};

function buildBars(
  frames: Frame[],
  options: any,
  keepColours?: boolean,
  timeZone?: string,
) {
  const frame = frames.find((f) => f.fields.some((x) => x.type === "number"));
  if (!frame) return null;
  const xField =
    (options.xField &&
      frame.fields.find(
        (f) =>
          f.name === options.xField ||
          fieldDisplayName(f, frame) === options.xField,
      )) ||
    frame.fields.find((f) => f.type === "string") ||
    frame.fields.find((f) => f.type === "time") ||
    null;
  const n = frameLength(frame);
  const xProc = xField ? getDisplayProcessor(xField, { timeZone }) : null;
  const labels = Array.from({ length: n }, (_, i) =>
    xField
      ? xField.type === "time"
        ? dateTimeIso(xField.values[i], timeZone)
        : formattedValueToString(xProc!(xField.values[i]))
      : String(i + 1),
  );
  const series: BarSeries[] = [];
  let k = 0;
  for (const f of frame.fields) {
    if (f === xField || f.type !== "number" || f.config?.custom?.hideFrom?.viz)
      continue;
    const proc = getDisplayProcessor(f, { keepColours, timeZone });
    const mode = f.config?.color?.mode ?? "palette-classic";
    const color =
      mode === "fixed"
        ? cssColour(f.config?.color?.fixedColor, keepColours)
        : seriesColour(f.state?.seriesIndex ?? k);
    series.push({
      field: f,
      label: f.state?.displayName ?? fieldDisplayName(f, frame, frames),
      color,
      proc,
      values: f.values.map((v) => (typeof v === "number" ? v : null)),
      hatched: k % 2 === 1,
    });
    k++;
  }
  return { frame, xField, labels, series, n };
}

export default function BarChartPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    keepColours,
  } = props;
  const themeV = useThemeVersion();
  const model = useMemo(
    () => buildBars(frames, options, keepColours, timeZone),
    [frames, options, keepColours, timeZone],
  );
  const [hover, setHover] = useState<{
    idx: number;
    left: number;
    top: number;
  } | null>(null);
  const plotRef = useRef<uPlot | null>(null);
  const legendOpts: LegendOptions = {
    showLegend: true,
    displayMode: "list",
    placement: "bottom",
    calcs: [],
    ...(options.legend ?? {}),
  };
  const nSeries = model?.series.length ?? 0;
  const lsize = legendSize(
    legendOpts,
    nSeries > 1 ? nSeries : 0,
    width,
    height,
  );
  const chartW = Math.max(80, width - lsize.width),
    chartH = Math.max(60, height - lsize.height);
  const orientation: string = options.orientation ?? "auto";
  const horizontal =
    orientation === "horizontal" || (orientation === "auto" && chartH > chartW);
  const stacking: string = options.stacking ?? "none";
  const showValue: string = options.showValue ?? "auto";
  const groupWidth: number = options.groupWidth ?? 0.7;
  const barWidth: number = options.barWidth ?? 0.97;

  const built = useMemo(() => {
    void themeV;
    if (!model || !model.series.length) return null;
    const theme = chartTheme();
    const { series, n } = model;
    // Value range: stacked sums or the plain extremes, always including 0.
    let lo = 0,
      hi = 0;
    for (let i = 0; i < n; i++) {
      if (stacking === "none")
        for (const s of series) {
          const v = s.values[i];
          if (v !== null) {
            lo = Math.min(lo, v);
            hi = Math.max(hi, v);
          }
        }
      else {
        let pos = 0,
          neg = 0;
        const total = series.reduce(
          (t, s) => t + Math.abs(s.values[i] ?? 0),
          0,
        );
        for (const s of series) {
          const v = s.values[i] ?? 0;
          const x = stacking === "percent" ? (total ? v / total : 0) : v;
          if (x >= 0) pos += x;
          else neg += x;
        }
        hi = Math.max(hi, pos);
        lo = Math.min(lo, neg);
      }
    }
    if (hi === lo) hi = lo + 1;
    const pad = (hi - lo) * 0.08;
    const unit =
      stacking === "percent" ? "percentunit" : series[0].field.config?.unit;
    const draw = (u: uPlot) => {
      const ctx = u.ctx;
      const r = pxr();
      const fills = series.map((s) => {
        const c = resolveColour(s.color);
        return s.hatched ? hatch(ctx, c, theme.panel) : c;
      });
      const strokes = series.map((s) => resolveColour(s.color));
      ctx.save();
      for (let i = 0; i < n; i++) {
        const c0 = u.valToPos(i - 0.5, "x", true),
          c1 = u.valToPos(i + 0.5, "x", true);
        const span = Math.abs(c1 - c0) * groupWidth;
        const start = Math.min(c0, c1) + (Math.abs(c1 - c0) - span) / 2;
        const total = series.reduce(
          (t, s) => t + Math.abs(s.values[i] ?? 0),
          0,
        );
        let accPos = 0,
          accNeg = 0;
        series.forEach((s, j) => {
          const raw = s.values[i];
          if (raw === null) return;
          const v = stacking === "percent" ? (total ? raw / total : 0) : raw;
          let a: number, b: number, catStart: number, catSize: number;
          if (stacking === "none") {
            const slot = span / series.length;
            catSize = slot * barWidth;
            catStart = start + j * slot + (slot - catSize) / 2;
            a = 0;
            b = v;
          } else {
            catSize = span * barWidth;
            catStart = start + (span - catSize) / 2;
            if (v >= 0) {
              a = accPos;
              accPos += v;
              b = accPos;
            } else {
              a = accNeg;
              accNeg += v;
              b = accNeg;
            }
          }
          const p0 = u.valToPos(a, "y", true),
            p1 = u.valToPos(b, "y", true);
          const lo2 = Math.min(p0, p1),
            len = Math.max(1, Math.abs(p1 - p0));
          ctx.fillStyle = fills[j] as string;
          ctx.strokeStyle = strokes[j];
          ctx.lineWidth = r;
          if (horizontal) {
            ctx.fillRect(lo2, catStart, len, catSize);
            ctx.strokeRect(lo2, catStart, len, catSize);
          } else {
            ctx.fillRect(catStart, lo2, catSize, len);
            ctx.strokeRect(catStart, lo2, catSize, len);
          }
          // Value labels outside the bar end, when there is room.
          const text = formattedValueToString(s.proc(raw));
          ctx.font = theme.font.replace(
            /^(\d+)px/,
            (_m, px) => `${Math.round(Number(px) * r)}px`,
          );
          const tw = ctx.measureText(text).width;
          const fits = horizontal ? catSize >= 11 * r : catSize >= tw + 2 * r;
          if (
            showValue === "always" ||
            (showValue === "auto" && fits && stacking === "none")
          ) {
            ctx.fillStyle = theme.foreground;
            if (horizontal) {
              ctx.textAlign = v >= 0 ? "left" : "right";
              ctx.textBaseline = "middle";
              ctx.fillText(
                text,
                v >= 0 ? lo2 + len + 4 * r : lo2 - 4 * r,
                catStart + catSize / 2,
              );
            } else {
              ctx.textAlign = "center";
              ctx.textBaseline = v >= 0 ? "bottom" : "top";
              ctx.fillText(
                text,
                catStart + catSize / 2,
                v >= 0 ? lo2 - 3 * r : lo2 + len + 3 * r,
              );
            }
          }
        });
      }
      ctx.restore();
    };
    const xs = Array.from({ length: n }, (_, i) => i);
    return customPlotOptions({
      theme,
      xTime: false,
      xRange: [-0.5, n - 0.5],
      xLabels: (v) => model.labels[Math.round(v)] ?? "",
      yRange: [lo < 0 ? lo - pad : 0, hi + pad],
      yUnit: unit,
      horizontal,
      timeZone,
      draw,
      xs,
      onCursor: (c) => {
        if (!c) return setHover(null);
        const idx = Math.round(c.xVal);
        if (idx < 0 || idx >= n) return setHover(null);
        setHover({ idx, left: c.left, top: c.top });
      },
    });
  }, [
    model,
    themeV,
    horizontal,
    stacking,
    showValue,
    groupWidth,
    barWidth,
    timeZone,
  ]);

  const onCreate = useCallback((u: uPlot | null) => (plotRef.current = u), []);

  if (!model || !model.series.length)
    return (
      <PanelFigure
        title={title}
        summary={`${title}: no numeric fields to draw.`}
        frames={frames}
        timeZone={timeZone}
      >
        <p className="obs-empty">No numeric fields to draw as bars.</p>
      </PanelFigure>
    );

  const summary =
    `${title}: ${model.n} categories, ${model.series.length} series. ` +
    model.series
      .slice(0, 8)
      .map((s) => {
        const r = reduceValues(s.values, ["max", "min"]);
        const maxIdx = s.values.indexOf(r.max);
        return `${s.label}: highest ${model.labels[maxIdx] ?? ""} at ${describeValue(s.proc(r.max))}`;
      })
      .join(". ") +
    ".";
  const box = plotRef.current
    ? plotBox(plotRef.current)
    : { left: 0, top: 0, width: chartW, height: chartH };
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[model.frame]}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-barchart"
    >
      <div
        className={
          "obs-chart-with-legend" +
          (legendOpts.placement === "right" ? " right" : "")
        }
      >
        <div
          className="obs-chart"
          style={{ width: chartW, height: chartH }}
          onMouseLeave={() => setHover(null)}
        >
          {built && (
            <UPlotChart
              options={built.options}
              data={built.data}
              width={chartW}
              height={chartH}
              onCreate={onCreate}
            />
          )}
          {hover && (options.tooltip?.mode ?? "single") !== "none" && (
            <Tooltip
              left={box.left + hover.left}
              top={box.top + hover.top}
              width={chartW}
            >
              <div className="obs-tooltip-head">{model.labels[hover.idx]}</div>
              <table>
                <tbody>
                  {model.series.map((s, j) => (
                    <tr key={j}>
                      <th scope="row">
                        <Swatch color={s.color} shape="square" />
                        {s.label}
                      </th>
                      <td>
                        {s.values[hover.idx] === null
                          ? "No value"
                          : describeValue(s.proc(s.values[hover.idx]))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </Tooltip>
          )}
        </div>
        {legendVisible(legendOpts) && model.series.length > 1 && (
          <Legend
            items={model.series.map((s, j) => ({
              key: String(j),
              label: s.label + (s.hatched ? " (hatched)" : ""),
              color: s.color,
              shape: "square",
            }))}
            options={legendOpts}
            label={title}
          />
        )}
      </div>
    </PanelFigure>
  );
}
