// XY chart: one numeric field against another, as points, lines or both,
// with an optional size field. Series differ by marker shape (circle,
// square, triangle, diamond) as well as colour.
import { useMemo, useState } from "react";
import { getDisplayProcessor } from "../lib/fieldConfig";
import { fieldDisplayName, type Field, type Frame } from "../lib/frames";
import { cssColour, resolveColour, seriesColour } from "../lib/palette";
import { formattedValueToString } from "../lib/units";
import { PanelFigure, Swatch, Tooltip } from "./common";
import {
  Legend,
  legendSize,
  legendVisible,
  type LegendOptions,
} from "./legend";
import { extent, SvgPlot, thin } from "./svgPlot";
import type { PanelProps } from "./types";

type Matcher = { id?: string; options?: unknown } | undefined;

export type XYSeries = {
  name: string;
  x: Field;
  y: Field;
  size?: Field;
  colour: string;
  shape: number;
  points: { x: number; y: number; size?: number; i: number }[];
};

const SHAPES = ["circle", "square", "triangle", "diamond"];

function matchField(
  frame: Frame,
  frames: Frame[],
  m: Matcher,
): Field | undefined {
  if (!m?.options) return undefined;
  const want = String(m.options);
  return frame.fields.find(
    (f) => f.name === want || fieldDisplayName(f, frame, frames) === want,
  );
}

const num = (v: unknown) =>
  typeof v === "number" && Number.isFinite(v) ? v : null;

// xySeries finds the series to draw: each configured series, or (auto) the
// first number field of each frame against its other number fields.
export function xySeries(frames: Frame[], options: any, keepColours?: boolean) {
  const out: XYSeries[] = [];
  const add = (
    frame: Frame,
    x: Field,
    y: Field,
    size?: Field,
    colour?: string,
  ) => {
    const k = out.length;
    const pts: XYSeries["points"] = [];
    for (let i = 0; i < x.values.length; i++) {
      const xv = num(x.values[i]),
        yv = num(y.values[i]);
      if (xv === null || yv === null) continue;
      pts.push({
        x: xv,
        y: yv,
        size: size ? (num(size.values[i]) ?? undefined) : undefined,
        i,
      });
    }
    pts.sort((a, b) => a.x - b.x);
    const mode = y.config?.color?.mode;
    out.push({
      name: y.state?.displayName ?? fieldDisplayName(y, frame, frames),
      x,
      y,
      size,
      colour:
        colour ??
        (mode === "fixed"
          ? cssColour(y.config?.color?.fixedColor, keepColours)
          : seriesColour(k)),
      shape: k % SHAPES.length,
      points: thin(pts),
    });
  };
  const nums = (f: Frame) =>
    f.fields.filter(
      (x) => x.type === "number" && !x.config?.custom?.hideFrom?.viz,
    );
  if (options.mapping === "manual" && Array.isArray(options.series)) {
    for (const s of options.series) {
      const idx = Number(s.frame?.matcher?.options ?? 0);
      const frame = frames[Number.isFinite(idx) ? idx : 0];
      if (!frame) continue;
      const x = matchField(frame, frames, s.x?.matcher) ?? nums(frame)[0];
      const y = matchField(frame, frames, s.y?.matcher);
      const ys = y ? [y] : nums(frame).filter((f) => f !== x);
      const size = matchField(frame, frames, s.size?.matcher);
      const colourField = matchField(frame, frames, s.color?.matcher);
      for (const yf of ys)
        if (x)
          add(
            frame,
            x,
            yf,
            size,
            colourField?.config?.color?.fixedColor
              ? cssColour(colourField.config.color.fixedColor, keepColours)
              : undefined,
          );
    }
    return out;
  }
  for (const frame of frames) {
    const n = nums(frame);
    if (n.length < 2) continue;
    for (const y of n.slice(1)) add(frame, n[0], y);
  }
  return out;
}

function Marker({
  shape,
  x,
  y,
  r,
  colour,
}: {
  shape: number;
  x: number;
  y: number;
  r: number;
  colour: string;
}) {
  const style = { fill: colour, stroke: "var(--panel)" };
  switch (SHAPES[shape]) {
    case "square":
      return (
        <rect x={x - r} y={y - r} width={2 * r} height={2 * r} style={style} />
      );
    case "triangle":
      return (
        <polygon
          points={`${x},${y - r} ${x + r},${y + r} ${x - r},${y + r}`}
          style={style}
        />
      );
    case "diamond":
      return (
        <polygon
          points={`${x},${y - r} ${x + r},${y} ${x},${y + r} ${x - r},${y}`}
          style={style}
        />
      );
  }
  return <circle cx={x} cy={y} r={r} style={style} />;
}

export default function XYChartPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    fieldConfig,
    width,
    height,
    title,
    timeZone,
    keepColours,
  } = props;
  const series = useMemo(
    () => xySeries(frames, options, keepColours),
    [frames, options, keepColours],
  );
  const [hover, setHover] = useState<{
    s: number;
    p: number;
    left: number;
    top: number;
  } | null>(null);
  const custom = fieldConfig?.defaults?.custom ?? {};
  const show: string = custom.show ?? "points";
  const fixed: number = custom.pointSize?.fixed ?? 5;
  const minSize: number = custom.pointSize?.min ?? 3,
    maxSize: number = custom.pointSize?.max ?? 15;
  const legendOpts: LegendOptions = {
    showLegend: true,
    displayMode: "list",
    placement: "bottom",
    ...(options.legend ?? {}),
  };
  const lsize = legendSize(legendOpts, series.length, width, height);
  const chartW = Math.max(80, width - lsize.width),
    chartH = Math.max(60, height - lsize.height);
  if (!series.length)
    return (
      <PanelFigure
        title={title}
        summary={`${title}: no numeric pairs.`}
        frames={frames}
        timeZone={timeZone}
      >
        <p className="obs-empty">An XY chart needs two numeric fields.</p>
      </PanelFigure>
    );
  const [xlo, xhi] = extent(series.flatMap((s) => s.points.map((p) => p.x)));
  const [ylo, yhi] = extent(series.flatMap((s) => s.points.map((p) => p.y)));
  const sizes = extent(series.flatMap((s) => s.points.map((p) => p.size)));
  const radius = (v?: number) =>
    v === undefined
      ? fixed / 2
      : (minSize +
          ((v - sizes[0]) / (sizes[1] - sizes[0] || 1)) * (maxSize - minSize)) /
        2;
  const first = series[0];
  const xProc = getDisplayProcessor(first.x, { timeZone, keepColours });
  const yProcs = series.map((s) =>
    getDisplayProcessor(s.y, { timeZone, keepColours }),
  );
  const fmtX = (v: number) => formattedValueToString(xProc(v));
  const summary =
    `${title}: ${series.length} series of ${first.x.state?.displayName ?? first.x.name} against values. ` +
    series
      .slice(0, 8)
      .map((s, k) => {
        const [lo, hi] = extent(s.points.map((p) => p.y));
        return `${s.name} (${SHAPES[s.shape]} markers): ${s.points.length} points, from ${formattedValueToString(yProcs[k](lo))} to ${formattedValueToString(yProcs[k](hi))}`;
      })
      .join(". ") +
    ".";
  const hs = hover ? series[hover.s] : null;
  const hp = hs && hover ? hs.points[hover.p] : null;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-xychart"
    >
      <div
        className={
          "obs-chart-with-legend" +
          (legendOpts.placement === "right" ? " right" : "")
        }
        style={{ maxHeight: height }}
      >
        <div className="obs-chart" style={{ width: chartW, height: chartH }}>
          <SvgPlot
            width={chartW}
            height={chartH}
            x={{
              min: xlo,
              max: xhi,
              unit: first.x.config?.unit,
              label: first.x.config?.custom?.axisLabel,
            }}
            y={{
              min: ylo,
              max: yhi,
              unit: first.y.config?.unit,
              label: custom.axisLabel,
              hidden: custom.axisPlacement === "hidden",
            }}
            timeZone={timeZone}
            label={title}
            onPointer={(v, px) => {
              if (v === null) return setHover(null);
              let best: { s: number; p: number } | null = null,
                d = Infinity;
              series.forEach((s, si) =>
                s.points.forEach((p, pi) => {
                  const dd = Math.abs(p.x - v);
                  if (dd < d) {
                    d = dd;
                    best = { s: si, p: pi };
                  }
                }),
              );
              setHover(
                best ? { ...(best as { s: number; p: number }), ...px } : null,
              );
            }}
          >
            {(sc) =>
              series.map((s, k) => {
                const colour = resolveColour(s.colour);
                return (
                  <g key={k}>
                    {show !== "points" && (
                      <polyline
                        points={s.points
                          .map((p) => `${sc.x(p.x)},${sc.y(p.y)}`)
                          .join(" ")}
                        style={{
                          stroke: colour,
                          fill: "none",
                          strokeWidth: custom.lineWidth ?? 1.5,
                        }}
                        strokeDasharray={
                          custom.lineStyle?.fill === "dash"
                            ? "10 10"
                            : custom.lineStyle?.fill === "dot"
                              ? "1 6"
                              : undefined
                        }
                      />
                    )}
                    {show !== "lines" &&
                      s.points.map((p, i) => (
                        <Marker
                          key={i}
                          shape={s.shape}
                          x={sc.x(p.x)}
                          y={sc.y(p.y)}
                          r={radius(p.size)}
                          colour={colour}
                        />
                      ))}
                  </g>
                );
              })
            }
          </SvgPlot>
          {hs && hp && hover && options.tooltip?.mode !== "none" && (
            <Tooltip left={hover.left} top={hover.top} width={chartW}>
              <div className="obs-tooltip-head">
                <Swatch color={hs.colour} shape="dot" /> {hs.name}
              </div>
              <table>
                <tbody>
                  <tr>
                    <th scope="row">{hs.x.state?.displayName ?? hs.x.name}</th>
                    <td>{fmtX(hp.x)}</td>
                  </tr>
                  <tr>
                    <th scope="row">{hs.name}</th>
                    <td>{formattedValueToString(yProcs[hover.s](hp.y))}</td>
                  </tr>
                  {hp.size !== undefined && hs.size && (
                    <tr>
                      <th scope="row">{hs.size.name}</th>
                      <td>{hp.size}</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </Tooltip>
          )}
        </div>
        {legendVisible(legendOpts) && (
          <Legend
            items={series.map((s, k) => ({
              key: String(k),
              label: `${s.name} (${SHAPES[s.shape]})`,
              color: s.colour,
              shape: "dot",
            }))}
            options={legendOpts}
            label={title}
          />
        )}
      </div>
    </PanelFigure>
  );
}
