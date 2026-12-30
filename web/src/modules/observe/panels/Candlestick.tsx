// Candlestick: open, high, low and close per interval, with volume bars.
// A rising interval is drawn hollow and a falling one filled, so direction
// reads from the shape as well as the colour; the tooltip and data table
// say "up", "down" or "flat" in words.
import { useMemo, useState } from "react";
import { getDisplayProcessor } from "../lib/fieldConfig";
import { joinFrames, type Field, type Frame } from "../lib/frames";
import { cssColour, resolveColour, withAlpha } from "../lib/palette";
import { dateTimeIso, formattedValueToString } from "../lib/units";
import { PanelFigure, Tooltip } from "./common";
import {
  Legend,
  legendSize,
  legendVisible,
  type LegendOptions,
} from "./legend";
import { extent, nearestIndex, SvgPlot, thin } from "./svgPlot";
import type { PanelProps } from "./types";

export type Candle = {
  t: number;
  open: number | null;
  high: number | null;
  low: number | null;
  close: number | null;
  volume: number | null;
  dir: "up" | "down" | "flat";
};

const byName = (fields: Field[], want: string | undefined, guess: RegExp) =>
  (want &&
    fields.find((f) => f.name === want || f.state?.displayName === want)) ||
  fields.find((f) => f.type === "number" && guess.test(f.name));

const num = (v: unknown) =>
  typeof v === "number" && Number.isFinite(v) ? v : null;

// candles reads OHLC fields (named in options.fields, or found by name) and
// works out each interval's direction by the colour strategy.
export function candles(
  frames: Frame[],
  options: any,
): {
  list: Candle[];
  fields: Record<string, Field | undefined>;
  frame?: Frame;
  extra?: Field[];
} {
  const usable = frames.filter((f) => f.fields.some((x) => x.type === "time"));
  if (!usable.length) return { list: [], fields: {} };
  const frame =
    (usable.length > 1 ? joinFrames(usable) : usable[0]) ?? usable[0];
  const f = frame.fields;
  const o = options.fields ?? {};
  const fields = {
    open: byName(f, o.open, /^open$/i),
    high: byName(f, o.high, /^high$/i),
    low: byName(f, o.low, /^low$/i),
    close: byName(f, o.close, /^(close|value)$/i),
    volume: byName(f, o.volume, /^volume$/i),
  };
  const time = f.find((x) => x.type === "time")!;
  const closeClose = options.colorStrategy === "close-close";
  const list: Candle[] = [];
  let prevClose: number | null = null;
  for (let i = 0; i < time.values.length; i++) {
    const c: Candle = {
      t: Number(time.values[i]),
      open: num(fields.open?.values[i]),
      high: num(fields.high?.values[i]),
      low: num(fields.low?.values[i]),
      close: num(fields.close?.values[i]),
      volume: num(fields.volume?.values[i]),
      dir: "flat",
    };
    const from = closeClose ? prevClose : c.open;
    if (from !== null && c.close !== null)
      c.dir = c.close > from ? "up" : c.close < from ? "down" : "flat";
    if (c.close !== null) prevClose = c.close;
    list.push(c);
  }
  const used = new Set(Object.values(fields));
  const extra = options.includeAllFields
    ? f.filter((x) => x.type === "number" && !used.has(x))
    : [];
  return { list, fields, frame, extra };
}

export default function CandlestickPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    keepColours,
    timeRange,
  } = props;
  const {
    list: all,
    fields,
    frame,
    extra = [],
  } = useMemo(() => candles(frames, options), [frames, options]);
  const list = useMemo(() => thin(all), [all]);
  const [hover, setHover] = useState<{
    i: number;
    left: number;
    top: number;
  } | null>(null);
  const mode: string = options.mode ?? "candles+volume";
  const style: string = options.candleStyle ?? "candles";
  const showCandles = mode !== "volume";
  const showVolume = mode !== "candles" && !!fields.volume;
  const colours = {
    up: resolveColour(cssColour(options.colors?.up ?? "green", keepColours)),
    down: resolveColour(cssColour(options.colors?.down ?? "red", keepColours)),
    flat: resolveColour(cssColour(options.colors?.flat ?? "gray", keepColours)),
  };
  const priceField = fields.close ?? fields.open;
  const proc = priceField
    ? getDisplayProcessor(priceField, { timeZone, keepColours })
    : null;
  const volProc = fields.volume
    ? getDisplayProcessor(fields.volume, { timeZone, keepColours })
    : null;
  const fmt = (v: number | null, p = proc) =>
    v === null ? "No value" : p ? formattedValueToString(p(v)) : String(v);

  if (!all.length || (!fields.close && !fields.open))
    return (
      <PanelFigure
        title={title}
        summary={`${title}: no open, high, low or close fields.`}
        frames={frames}
        timeZone={timeZone}
      >
        <p className="obs-empty">
          No price fields. Name them open, high, low and close, or choose them
          in the panel options.
        </p>
      </PanelFigure>
    );

  const xs = list.map((c) => c.t);
  const [ylo, yhi] = extent(
    showCandles
      ? list.flatMap((c) => [c.low ?? c.open, c.high ?? c.close])
      : list.map((c) => c.volume),
  );
  const legendOpts: LegendOptions = {
    showLegend: true,
    displayMode: "list",
    placement: "bottom",
    ...(options.legend ?? {}),
  };
  const legendItems = [
    {
      key: "up",
      label: "Up (hollow)",
      color: colours.up,
      shape: "square" as const,
    },
    {
      key: "down",
      label: "Down (filled)",
      color: colours.down,
      shape: "square" as const,
    },
    {
      key: "flat",
      label: "Flat",
      color: colours.flat,
      shape: "square" as const,
    },
  ];
  const lsize = legendSize(legendOpts, showCandles ? 3 : 0, width, height);
  const chartW = Math.max(80, width - lsize.width),
    chartH = Math.max(60, height - lsize.height);
  const volH = showVolume && showCandles ? Math.round(chartH * 0.22) : 0;
  const plotH = chartH - volH;
  const step =
    xs.length > 1 ? (xs[xs.length - 1] - xs[0]) / (xs.length - 1) : 60_000;
  const xAxis = {
    min: Math.min(timeRange.from, xs[0] - step / 2),
    max: Math.max(timeRange.to, xs[xs.length - 1] + step / 2),
    time: true,
  };
  const ups = all.filter((c) => c.dir === "up").length,
    downs = all.filter((c) => c.dir === "down").length;
  const last = all[all.length - 1];
  const summary = `${title}: ${all.length} intervals from ${dateTimeIso(all[0].t, timeZone)} to ${dateTimeIso(last.t, timeZone)}, ${ups} up and ${downs} down. Last close ${fmt(last.close)}.`;
  const onPointer = (v: number | null, px: { left: number; top: number }) =>
    setHover(v === null ? null : { i: nearestIndex(xs, v), ...px });
  const h = hover ? list[hover.i] : null;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frame ? [frame] : frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-candlestick"
    >
      <div
        className={
          "obs-chart-with-legend" +
          (legendOpts.placement === "right" ? " right" : "")
        }
        style={{ maxHeight: height }}
      >
        <div className="obs-chart" style={{ width: chartW, height: chartH }}>
          {showCandles && (
            <SvgPlot
              width={chartW}
              height={plotH}
              x={xAxis}
              y={{
                min: ylo,
                max: yhi,
                unit: priceField?.config?.unit,
                decimals: priceField?.config?.decimals,
              }}
              timeZone={timeZone}
              label={title}
              onPointer={onPointer}
            >
              {(s) => {
                const w = Math.max(
                  1,
                  Math.min(24, ((s.width / list.length) * 0.7) | 0),
                );
                const lines = extra.map((fl, k) => (
                  <polyline
                    key={"extra" + k}
                    className="obs-candle-extra"
                    strokeDasharray={k % 2 ? "6 4" : undefined}
                    points={all
                      .map((c, i) => [c.t, num(fl.values[i])] as const)
                      .filter(([, v]) => v !== null)
                      .map(([t, v]) => `${s.x(t)},${s.y(v!)}`)
                      .join(" ")}
                  />
                ));
                return [
                  ...lines,
                  ...list.map((c, i) => {
                    if (c.close === null && c.open === null) return null;
                    const colour = colours[c.dir];
                    const cx = s.x(c.t);
                    const o = c.open ?? c.close!,
                      cl = c.close ?? c.open!;
                    const hi = c.high ?? Math.max(o, cl),
                      lo = c.low ?? Math.min(o, cl);
                    if (style === "ohlcbars")
                      return (
                        <g
                          key={i}
                          style={{ stroke: colour }}
                          className="obs-ohlc"
                        >
                          <line x1={cx} x2={cx} y1={s.y(hi)} y2={s.y(lo)} />
                          <line
                            x1={cx - w / 2}
                            x2={cx}
                            y1={s.y(o)}
                            y2={s.y(o)}
                          />
                          <line
                            x1={cx}
                            x2={cx + w / 2}
                            y1={s.y(cl)}
                            y2={s.y(cl)}
                          />
                        </g>
                      );
                    const top = s.y(Math.max(o, cl)),
                      bottom = s.y(Math.min(o, cl));
                    return (
                      <g key={i} className={"obs-candle " + c.dir}>
                        <line
                          x1={cx}
                          x2={cx}
                          y1={s.y(hi)}
                          y2={s.y(lo)}
                          style={{ stroke: colour }}
                        />
                        <rect
                          x={cx - w / 2}
                          y={top}
                          width={w}
                          height={Math.max(1, bottom - top)}
                          style={{
                            stroke: colour,
                            fill: c.dir === "up" ? "var(--panel)" : colour,
                          }}
                        />
                      </g>
                    );
                  }),
                ];
              }}
            </SvgPlot>
          )}
          {showVolume && (
            <SvgPlot
              width={chartW}
              height={showCandles ? volH : chartH}
              x={xAxis}
              y={{
                min: 0,
                max: extent(list.map((c) => c.volume))[1],
                unit: fields.volume?.config?.unit,
              }}
              timeZone={timeZone}
              label={`${title} volume`}
              onPointer={onPointer}
            >
              {(s) => {
                const w = Math.max(
                  1,
                  Math.min(24, ((s.width / list.length) * 0.7) | 0),
                );
                return list.map((c, i) =>
                  c.volume === null ? null : (
                    <rect
                      key={i}
                      x={s.x(c.t) - w / 2}
                      y={s.y(c.volume)}
                      width={w}
                      height={Math.max(0, s.y(0) - s.y(c.volume))}
                      style={{ fill: withAlpha(colours[c.dir], 0.5) }}
                    />
                  ),
                );
              }}
            </SvgPlot>
          )}
          {h && hover && options.tooltip?.mode !== "none" && (
            <Tooltip left={hover.left} top={hover.top} width={chartW}>
              <div className="obs-tooltip-head">
                {dateTimeIso(h.t, timeZone)}
              </div>
              <table>
                <tbody>
                  <tr>
                    <th scope="row">Direction</th>
                    <td>
                      {h.dir === "up"
                        ? "Up"
                        : h.dir === "down"
                          ? "Down"
                          : "Flat"}
                    </td>
                  </tr>
                  {(["open", "high", "low", "close"] as const).map((k) => (
                    <tr key={k}>
                      <th scope="row">{k[0].toUpperCase() + k.slice(1)}</th>
                      <td>{fmt(h[k])}</td>
                    </tr>
                  ))}
                  {fields.volume && (
                    <tr>
                      <th scope="row">Volume</th>
                      <td>{fmt(h.volume, volProc)}</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </Tooltip>
          )}
        </div>
        {showCandles && legendVisible(legendOpts) && (
          <Legend items={legendItems} options={legendOpts} label={title} />
        )}
      </div>
      {all.length > list.length && (
        <p className="obs-note">
          Showing {list.length} of {all.length} intervals; narrow the time range
          to see them all.
        </p>
      )}
    </PanelFigure>
  );
}
