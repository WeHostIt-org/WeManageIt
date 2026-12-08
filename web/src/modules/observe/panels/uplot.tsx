// A React wrapper around uPlot (design §10.6) and the shared axis, cursor
// and drawing helpers the canvas panels use. Colours come from CSS tokens,
// resolved when the chart is built; panels rebuild on theme change.
import { useEffect, useRef } from "react";
import uPlot from "uplot";
import { resolveColour, withAlpha } from "../lib/palette";
import { formattedValueToString, getValueFormat } from "../lib/units";
import { formatDate, formatTime, preferredZone } from "../../../lib/datetime";

export { uPlot };

export type ChartTheme = {
  text: string;
  grid: string;
  axis: string;
  panel: string;
  foreground: string;
  font: string;
  selection: string;
};

export function chartTheme(): ChartTheme {
  const family =
    typeof document !== "undefined" && typeof getComputedStyle !== "undefined"
      ? getComputedStyle(document.body).fontFamily || "sans-serif"
      : "sans-serif";
  return {
    text: resolveColour("var(--secondary)"),
    grid: resolveColour("var(--divider)"),
    axis: resolveColour("var(--control-edge)"),
    panel: resolveColour("var(--panel)"),
    foreground: resolveColour("var(--foreground)"),
    font: `11px ${family}`,
    selection: withAlpha(resolveColour("var(--cyan)"), 0.16),
  };
}

// A value axis formatter from a unit.
export function unitValues(unit?: string, decimals?: number | null) {
  const fmt = getValueFormat(unit);
  return (_u: uPlot, splits: number[]) =>
    splits.map((v) =>
      v === null || v === undefined
        ? ""
        : formattedValueToString(
            fmt(v, decimals ?? (Math.abs(v) >= 100 ? 0 : undefined)),
          ),
    );
}

// timeLabel writes a time axis label for a tick step (in ms) with the date
// and time preferences, in the chart's zone ("browser" or none: the
// person's zone).
export function timeLabel(ts: number, step: number, timeZone?: string) {
  const zone =
    !timeZone || timeZone === "browser"
      ? undefined
      : timeZone.toLowerCase() === "utc"
        ? "UTC"
        : timeZone;
  if (step < 60_000)
    return formatTime(ts, {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      timeZone: zone,
    });
  if (step < 86_400_000)
    return formatTime(ts, {
      hour: "2-digit",
      minute: "2-digit",
      timeZone: zone,
    });
  if (step < 28 * 86_400_000)
    return formatDate(ts, { month: "short", day: "numeric", timeZone: zone });
  return formatDate(ts, { month: "short", year: "numeric", timeZone: zone });
}

export function timeAxis(
  theme: ChartTheme,
  extra: Partial<uPlot.Axis> = {},
  timeZone?: string,
): uPlot.Axis {
  return {
    stroke: theme.text,
    font: theme.font,
    grid: { stroke: theme.grid, width: 1 },
    ticks: { stroke: theme.grid, width: 1, size: 4 },
    space: 70,
    // Labels follow the date and time preferences (lib/datetime.ts).
    values: (
      _u: uPlot,
      splits: number[],
      _axis: number,
      _space: number,
      step: number,
    ) => splits.map((v) => (v == null ? "" : timeLabel(v, step, timeZone))),
    ...extra,
  };
}

export function valueAxis(
  theme: ChartTheme,
  extra: Partial<uPlot.Axis> = {},
): uPlot.Axis {
  return {
    stroke: theme.text,
    font: theme.font,
    labelFont: theme.font,
    grid: { stroke: theme.grid, width: 1 },
    ticks: { show: false },
    size: (self: uPlot, values: string[] | null) => {
      // Room for the widest label.
      const w = Math.max(0, ...(values ?? []).map((v) => String(v).length));
      return Math.max(36, Math.min(110, w * 6.6 + 14));
    },
    space: 30,
    ...extra,
  };
}

// tzDate makes uPlot label times in the dashboard's time zone (uPlot runs
// in milliseconds here: opts.ms = 1).
export function tzDateFor(
  timeZone?: string,
): ((ts: number) => Date) | undefined {
  // The browser's zone means the person's chosen zone, when they chose one.
  if (!timeZone || timeZone === "browser") timeZone = preferredZone();
  if (!timeZone) return undefined;
  const tz = timeZone.toLowerCase() === "utc" ? "Etc/UTC" : timeZone;
  return (ts: number) => uPlot.tzDate(new Date(ts), tz);
}

export type PlotBox = {
  left: number;
  top: number;
  width: number;
  height: number;
};

// plotBox is the plotting area in CSS pixels, relative to the chart root.
export function plotBox(u: uPlot): PlotBox {
  const r = uPlot.pxRatio || 1;
  return {
    left: u.bbox.left / r,
    top: u.bbox.top / r,
    width: u.bbox.width / r,
    height: u.bbox.height / r,
  };
}

// UPlotChart creates the chart when options change and updates data and
// size in place otherwise.
export function UPlotChart({
  options,
  data,
  width,
  height,
  onCreate,
  className = "",
}: {
  options: Omit<uPlot.Options, "width" | "height">;
  data: uPlot.AlignedData;
  width: number;
  height: number;
  onCreate?: (u: uPlot | null) => void;
  className?: string;
}) {
  const root = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const latest = useRef({ data, width, height });
  latest.current = { data, width, height };
  useEffect(() => {
    if (!root.current) return;
    const { data: d, width: w, height: h } = latest.current;
    const u = new uPlot(
      {
        ...options,
        width: Math.max(10, w),
        height: Math.max(10, h),
      } as uPlot.Options,
      d,
      root.current,
    );
    plot.current = u;
    onCreate?.(u);
    return () => {
      onCreate?.(null);
      u.destroy();
      plot.current = null;
    };
    // onCreate is a callback ref; options carries everything else.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [options]);
  useEffect(() => {
    if (plot.current && plot.current.data !== data) plot.current.setData(data);
  }, [data]);
  useEffect(() => {
    plot.current?.setSize({
      width: Math.max(10, width),
      height: Math.max(10, height),
    });
  }, [width, height]);
  return (
    <div ref={root} className={"obs-uplot " + className} aria-hidden="true" />
  );
}

// Drawing helpers for hooks: device-pixel rectangles and text.
export function fillRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  colour: string,
) {
  ctx.fillStyle = colour;
  ctx.fillRect(
    Math.round(x),
    Math.round(y),
    Math.max(1, Math.round(w)),
    Math.max(1, Math.round(h)),
  );
}

// drawLabel writes text centred in a box when it fits, in a colour that
// reads on the fill (panel ink on light fills, light ink on dark ones).
export function drawLabel(
  ctx: CanvasRenderingContext2D,
  text: string,
  x: number,
  y: number,
  w: number,
  h: number,
  fill: string,
  theme: ChartTheme,
) {
  const r = uPlot.pxRatio || 1;
  ctx.font = theme.font.replace(
    /^(\d+)px/,
    (_m, n) => `${Math.round(Number(n) * r)}px`,
  );
  const tw = ctx.measureText(text).width;
  if (tw + 8 * r > w || 12 * r > h) return false;
  ctx.fillStyle = inkFor(fill, theme);
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText(text, x + w / 2, y + h / 2);
  return true;
}

// inkFor picks dark or light text for a fill by relative luminance.
export function inkFor(fill: string, theme: ChartTheme): string {
  const m =
    /^#([0-9a-f]{6})/i.exec(fill) ??
    /^rgba?\((\d+),\s*(\d+),\s*(\d+)/i.exec(fill);
  if (!m) return theme.foreground;
  let r: number, g: number, b: number;
  if (m.length === 2) {
    const n = parseInt(m[1], 16);
    r = (n >> 16) & 255;
    g = (n >> 8) & 255;
    b = n & 255;
  } else [r, g, b] = [Number(m[1]), Number(m[2]), Number(m[3])];
  const lin = (c: number) => {
    c /= 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  const L = 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
  // Contrast against black vs white.
  return (L + 0.05) / 0.05 > 1.05 / (L + 0.05)
    ? resolveColour("var(--obs-ink-dark)")
    : resolveColour("var(--obs-ink-light)");
}
