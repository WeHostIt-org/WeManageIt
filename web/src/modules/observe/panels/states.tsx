// Shared drawing for the state timeline and status history (design §2.1):
// one row per field, values mapped to state names (value mappings or
// thresholds), the state's text written inside its band or cell, and a
// legend of states with words, so colour never carries the state alone.
import { useCallback, useMemo, useRef, useState } from "react";
import { getDisplayProcessor, type DisplayValue } from "../lib/fieldConfig";
import { fieldDisplayName, joinFrames, type Frame } from "../lib/frames";
import { resolveColour } from "../lib/palette";
import { dateTimeIso, formattedValueToString, toDuration } from "../lib/units";
import { customPlotOptions, pxr } from "./canvasPlot";
import {
  PanelFigure,
  StateIcon,
  Swatch,
  Tooltip,
  useThemeVersion,
} from "./common";
import type { PanelProps } from "./types";
import { chartTheme, drawLabel, plotBox, uPlot, UPlotChart } from "./uplot";

export type Band = {
  from: number;
  to: number;
  value: any;
  display: DisplayValue;
  index: number;
};
export type StateRow = { name: string; bands: Band[] };

const sameState = (a: DisplayValue, b: DisplayValue) =>
  a.text === b.text && a.color === b.color;

// stateRows builds the rows. timeline merges equal neighbours into bands;
// history keeps one cell per sample.
export function stateRows(
  frames: Frame[],
  mode: "timeline" | "history",
  options: any,
  to: number,
  opts: { timeZone?: string; keepColours?: boolean },
): { rows: StateRow[]; frame?: Frame } {
  const withTime = frames.filter(
    (f) => f.fields.some((x) => x.type === "time") && f.fields.length > 1,
  );
  const frame = withTime.length ? joinFrames(withTime) : undefined;
  if (!frame) return { rows: [] };
  const time = frame.fields.find((f) => f.type === "time")!;
  const ts = time.values as number[];
  const gaps = ts
    .slice(1)
    .map((t, i) => t - ts[i])
    .sort((a, b) => a - b);
  const step = gaps.length ? gaps[Math.floor(gaps.length / 2)] : 60000;
  const rows: StateRow[] = [];
  for (const f of frame.fields) {
    if (f === time || f.config?.custom?.hideFrom?.viz) continue;
    const proc = getDisplayProcessor(f, opts);
    const bands: Band[] = [];
    for (let i = 0; i < ts.length; i++) {
      const v = f.values[i];
      const end =
        mode === "history"
          ? ts[i] + step * (options.colWidth ?? 0.9)
          : i + 1 < ts.length
            ? ts[i + 1]
            : Math.max(to, ts[i] + step);
      if (v === null || v === undefined) continue;
      const d = proc(v);
      const last = bands[bands.length - 1];
      if (
        mode === "timeline" &&
        options.mergeValues !== false &&
        last &&
        last.to === ts[i] &&
        sameState(last.display, d)
      )
        last.to = end;
      else bands.push({ from: ts[i], to: end, value: v, display: d, index: i });
    }
    rows.push({
      name: f.state?.displayName ?? fieldDisplayName(f, frame, [frame]),
      bands,
    });
  }
  return { rows, frame };
}

export function StatesPanel(
  props: PanelProps & { mode: "timeline" | "history" },
) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    timeRange,
    keepColours,
    onChangeTimeRange,
    mode,
  } = props;
  const themeV = useThemeVersion();
  const { rows, frame } = useMemo(
    () =>
      stateRows(frames, mode, options, timeRange.to, { timeZone, keepColours }),
    [frames, mode, options, timeRange.to, timeZone, keepColours],
  );
  const [hover, setHover] = useState<{
    row: number;
    band: Band;
    left: number;
    top: number;
  } | null>(null);
  const plotRef = useRef<uPlot | null>(null);
  // The legend lists each state once.
  const states = useMemo(() => {
    const seen = new Map<string, DisplayValue>();
    for (const r of rows)
      for (const b of r.bands)
        if (!seen.has(b.display.text + b.display.color))
          seen.set(b.display.text + b.display.color, b.display);
    return [...seen.values()];
  }, [rows]);
  const showLegend =
    options.legend?.showLegend !== false &&
    options.legend?.displayMode !== "hidden" &&
    states.length > 0 &&
    states.length <= 24;
  const legendH = showLegend
    ? Math.min(
        Math.round(height * 0.3),
        Math.ceil(states.length / Math.max(1, Math.floor(width / 150))) * 24 +
          8,
      )
    : 0;
  const chartH = Math.max(50, height - legendH);
  const showValue: string = options.showValue ?? "auto";
  const rowHeight: number = options.rowHeight ?? 0.9;

  const built = useMemo(() => {
    void themeV;
    if (!rows.length) return null;
    const theme = chartTheme();
    const draw = (u: uPlot) => {
      const ctx = u.ctx;
      const r = pxr();
      const { left, top, width: w, height: h } = u.bbox;
      ctx.save();
      ctx.beginPath();
      ctx.rect(left, top, w, h);
      ctx.clip();
      rows.forEach((row, k) => {
        const y0 = u.valToPos(k - rowHeight / 2, "y", true),
          y1 = u.valToPos(k + rowHeight / 2, "y", true);
        const yt = Math.min(y0, y1),
          bh = Math.abs(y1 - y0);
        for (const b of row.bands) {
          const x0 = u.valToPos(b.from, "x", true),
            x1 = u.valToPos(b.to, "x", true);
          const fill = resolveColour(b.display.color);
          const bw = Math.max(1, x1 - x0 - (mode === "history" ? 1 : 0) * r);
          ctx.fillStyle = fill;
          ctx.fillRect(x0, yt, bw, bh);
          // A panel-coloured edge between neighbouring bands, so adjacent
          // states stay distinct where colours are close.
          ctx.fillStyle = theme.panel;
          ctx.fillRect(x0, yt, r, bh);
          if (showValue !== "never") {
            const text = formattedValueToString(b.display);
            const drawn = drawLabel(ctx, text, x0, yt, bw, bh, fill, theme);
            if (!drawn && showValue === "always")
              drawLabel(ctx, text.slice(0, 3), x0, yt, bw, bh, fill, theme);
          }
        }
      });
      ctx.restore();
    };
    return customPlotOptions({
      theme,
      xTime: true,
      xRange: [timeRange.from, timeRange.to],
      yRange: [-0.5, rows.length - 0.5],
      yLabels: rows.map((r) => r.name),
      timeZone,
      draw,
      xs: frame
        ? (frame.fields.find((f) => f.type === "time")!.values as number[])
        : [],
      onZoom: onChangeTimeRange,
      onCursor: (c) => {
        if (!c) return setHover(null);
        const k = Math.round(c.yVal);
        const band = rows[k]?.bands.find(
          (b) => c.xVal >= b.from && c.xVal < b.to,
        );
        setHover(band ? { row: k, band, left: c.left, top: c.top } : null);
      },
    });
  }, [
    rows,
    frame,
    themeV,
    timeRange.from,
    timeRange.to,
    timeZone,
    showValue,
    rowHeight,
    mode,
    onChangeTimeRange,
  ]);

  const onCreate = useCallback((u: uPlot | null) => (plotRef.current = u), []);
  const kind = mode === "timeline" ? "State timeline" : "Status history";
  const summary = rows.length
    ? `${title}: ${kind.toLowerCase()} of ${rows.length} row${rows.length === 1 ? "" : "s"}. ` +
      rows
        .slice(0, 10)
        .map((r) => {
          const last = r.bands[r.bands.length - 1];
          if (!last) return `${r.name}: no values`;
          const changes =
            mode === "timeline"
              ? `, ${r.bands.length} period${r.bands.length === 1 ? "" : "s"}`
              : "";
          return `${r.name}: now ${formattedValueToString(last.display)} since ${dateTimeIso(last.from, timeZone)}${changes}`;
        })
        .join(". ") +
      "."
    : `${title}: no states.`;
  const box = plotRef.current ? plotBox(plotRef.current) : { left: 0, top: 0 };
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frame ? [frame] : frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className={
        mode === "timeline" ? "obs-state-timeline" : "obs-status-history"
      }
    >
      <div
        className="obs-chart"
        style={{ width, height: chartH }}
        onMouseLeave={() => setHover(null)}
      >
        {built ? (
          <UPlotChart
            options={built.options}
            data={built.data}
            width={width}
            height={chartH}
            onCreate={onCreate}
          />
        ) : (
          <p className="obs-empty">No states to draw.</p>
        )}
        {hover && (
          <Tooltip
            left={box.left + hover.left}
            top={box.top + hover.top}
            width={width}
          >
            <div className="obs-tooltip-head">{rows[hover.row].name}</div>
            <p className="obs-state-line">
              <StateIcon d={hover.band.display} />
              <strong>{formattedValueToString(hover.band.display)}</strong>
              {hover.band.display.threshold &&
                ` (${hover.band.display.threshold.name})`}
            </p>
            <p>
              {dateTimeIso(hover.band.from, timeZone)}
              {mode === "timeline" &&
                ` for ${toDuration(hover.band.to - hover.band.from, 1, "millisecond").text}`}
            </p>
          </Tooltip>
        )}
      </div>
      {showLegend && (
        <ul
          className="obs-legend obs-legend-list"
          aria-label={`${title} states`}
        >
          {states.map((d, i) => (
            <li key={i}>
              <span className="obs-legend-key">
                <Swatch color={d.color} shape="square" />
                <StateIcon d={d} />
                <span>{formattedValueToString(d)}</span>
              </span>
            </li>
          ))}
        </ul>
      )}
    </PanelFigure>
  );
}
