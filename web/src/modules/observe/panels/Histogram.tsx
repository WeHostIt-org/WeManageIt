// Histogram (design §2.1): calculated buckets from series values (or
// buckets already in the data as xMin/xMax), combined or per series, with
// bucket size and offset.
import { useCallback, useMemo, useRef, useState } from "react";
import { getDisplayProcessor } from "../lib/fieldConfig";
import { fieldDisplayName, type Frame } from "../lib/frames";
import { resolveColour, seriesColour, withAlpha } from "../lib/palette";
import { transformers } from "../lib/transformations";
import { formattedValueToString, getValueFormat } from "../lib/units";
import { customPlotOptions, hatch, pxr } from "./canvasPlot";
import { PanelFigure, Swatch, Tooltip, useThemeVersion } from "./common";
import {
  Legend,
  legendSize,
  legendVisible,
  type LegendOptions,
} from "./legend";
import type { PanelProps } from "./types";
import { chartTheme, plotBox, uPlot, UPlotChart } from "./uplot";

export function histogramFrame(frames: Frame[], options: any): Frame | null {
  const ready = frames.find(
    (f) =>
      f.fields.some((x) => x.name === "xMin") &&
      f.fields.some((x) => x.name === "xMax"),
  );
  if (ready) return ready;
  const out = transformers.histogram.fn(
    frames,
    {
      bucketSize: options.bucketSize,
      bucketCount: options.bucketCount,
      bucketOffset: options.bucketOffset,
      combine: options.combine,
    },
    {},
  );
  return out[0] ?? null;
}

export default function HistogramPanel(props: PanelProps) {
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
  const hist = useMemo(
    () => histogramFrame(frames, options),
    [frames, options],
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
    ...(options.legend ?? {}),
  };
  const xMin = hist?.fields.find((f) => f.name === "xMin");
  const xMax = hist?.fields.find((f) => f.name === "xMax");
  const counts =
    hist?.fields.filter(
      (f) => f !== xMin && f !== xMax && f.type === "number",
    ) ?? [];
  const lsize = legendSize(
    legendOpts,
    counts.length > 1 ? counts.length : 0,
    width,
    height,
  );
  const chartW = Math.max(80, width - lsize.width),
    chartH = Math.max(60, height - lsize.height);
  const unit = xMin?.config?.unit;
  const fmtX = (v: number) => formattedValueToString(getValueFormat(unit)(v));
  const stacked = options.stacking === "normal";

  const built = useMemo(() => {
    void themeV;
    if (!xMin || !xMax || !counts.length || !xMin.values.length) return null;
    const theme = chartTheme();
    const n = xMin.values.length;
    let hi = 0;
    for (let i = 0; i < n; i++) {
      if (stacked)
        hi = Math.max(
          hi,
          counts.reduce((t, c) => t + (c.values[i] ?? 0), 0),
        );
      else for (const c of counts) hi = Math.max(hi, c.values[i] ?? 0);
    }
    const fillOpacity =
      (options.fillOpacity ?? (counts.length > 1 && !stacked ? 50 : 80)) / 100;
    const draw = (u: uPlot) => {
      const ctx = u.ctx;
      const r = pxr();
      ctx.save();
      counts.forEach((c, j) => {
        const stroke = resolveColour(seriesColour(j));
        const fill =
          j % 2 === 1
            ? hatch(
                ctx,
                withAlpha(stroke, Math.max(fillOpacity, 0.6)),
                resolveColour("var(--panel)"),
              )
            : withAlpha(stroke, fillOpacity);
        for (let i = 0; i < n; i++) {
          const v = c.values[i] ?? 0;
          if (!v) continue;
          const base = stacked
            ? counts.slice(0, j).reduce((t, k) => t + (k.values[i] ?? 0), 0)
            : 0;
          const x0 = u.valToPos(xMin.values[i], "x", true),
            x1 = u.valToPos(xMax.values[i], "x", true);
          const y0 = u.valToPos(base, "y", true),
            y1 = u.valToPos(base + v, "y", true);
          ctx.fillStyle = fill as string;
          ctx.fillRect(x0 + r, y1, Math.max(1, x1 - x0 - 2 * r), y0 - y1);
          ctx.strokeStyle = stroke;
          ctx.lineWidth = r;
          ctx.strokeRect(x0 + r, y1, Math.max(1, x1 - x0 - 2 * r), y0 - y1);
        }
      });
      ctx.restore();
    };
    return customPlotOptions({
      theme,
      xTime: false,
      xRange: [xMin.values[0], xMax.values[n - 1]],
      xUnit: unit,
      yRange: [0, hi * 1.08 || 1],
      yUnit: "short",
      timeZone,
      draw,
      xs: xMin.values as number[],
      onCursor: (cur) => {
        if (!cur) return setHover(null);
        const idx = (xMin.values as number[]).findIndex(
          (x, i) => cur.xVal >= x && cur.xVal < xMax.values[i],
        );
        setHover(idx >= 0 ? { idx, left: cur.left, top: cur.top } : null);
      },
    });
    // counts derives from hist.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hist, themeV, stacked, options.fillOpacity, timeZone]);

  const onCreate = useCallback((u: uPlot | null) => (plotRef.current = u), []);
  const totals = counts.map((c) =>
    c.values.reduce((t: number, v: number) => t + (v ?? 0), 0),
  );
  const summary = built
    ? `${title}: ${xMin!.values.length} buckets from ${fmtX(xMin!.values[0])} to ${fmtX(xMax!.values[xMax!.values.length - 1])}. ` +
      counts
        .map((c, j) => {
          let best = 0;
          c.values.forEach((v: number, i: number) =>
            v > (c.values[best] ?? 0) ? (best = i) : 0,
          );
          return `${fieldDisplayName(c, hist!)}: ${totals[j]} values, most between ${fmtX(xMin!.values[best])} and ${fmtX(xMax!.values[best])}`;
        })
        .join(". ") +
      "."
    : `${title}: no values to count.`;
  const box = plotRef.current ? plotBox(plotRef.current) : { left: 0, top: 0 };
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={hist ? [hist] : frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-histogram"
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
          onMouseLeave={() => setHover(null)}
        >
          {built ? (
            <UPlotChart
              options={built.options}
              data={built.data}
              width={chartW}
              height={chartH}
              onCreate={onCreate}
            />
          ) : (
            <p className="obs-empty">No values to count.</p>
          )}
          {hover && xMin && xMax && (
            <Tooltip
              left={box.left + hover.left}
              top={box.top + hover.top}
              width={chartW}
            >
              <div className="obs-tooltip-head">
                {fmtX(xMin.values[hover.idx])} to {fmtX(xMax.values[hover.idx])}
              </div>
              <table>
                <tbody>
                  {counts.map((c, j) => (
                    <tr key={j}>
                      <th scope="row">
                        <Swatch color={seriesColour(j)} shape="square" />
                        {fieldDisplayName(c, hist!)}
                      </th>
                      <td>
                        {formattedValueToString(
                          getDisplayProcessor(c)(c.values[hover.idx]),
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </Tooltip>
          )}
        </div>
        {legendVisible(legendOpts) && counts.length > 1 && (
          <Legend
            items={counts.map((c, j) => ({
              key: String(j),
              label: fieldDisplayName(c, hist!) + (j % 2 ? " (hatched)" : ""),
              color: seriesColour(j),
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
