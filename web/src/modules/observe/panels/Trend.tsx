// Trend: series drawn against a numeric x field that only grows (distance,
// count, a run's position), as lines, points or bars. Series differ by
// dash pattern as well as colour.
import { useMemo, useState } from "react";
import { getDisplayProcessor } from "../lib/fieldConfig";
import { fieldDisplayName, type Field, type Frame } from "../lib/frames";
import {
  cssColour,
  resolveColour,
  seriesColour,
  seriesDash,
  withAlpha,
} from "../lib/palette";
import { formattedValueToString } from "../lib/units";
import { PanelFigure, Swatch, Tooltip } from "./common";
import {
  Legend,
  legendSize,
  legendVisible,
  type LegendOptions,
} from "./legend";
import { extent, nearestIndex, SvgPlot, thin } from "./svgPlot";
import type { PanelProps } from "./types";

const num = (v: unknown) =>
  typeof v === "number" && Number.isFinite(v) ? v : null;

// trendModel picks the x field (options.xField, or the first number field)
// and sorts the rows by it; a frame whose x is not ascending says so.
export function trendModel(frames: Frame[], options: any) {
  const frame = frames.find(
    (f) => f.fields.filter((x) => x.type === "number").length >= 2,
  );
  if (!frame) return null;
  const nums = frame.fields.filter((x) => x.type === "number");
  const x: Field =
    (options.xField &&
      frame.fields.find(
        (f) =>
          f.name === options.xField ||
          fieldDisplayName(f, frame, frames) === options.xField,
      )) ||
    nums[0];
  const rows = x.values
    .map((v, i) => ({ x: num(v), i }))
    .filter((r): r is { x: number; i: number } => r.x !== null);
  let ascending = true;
  for (let k = 1; k < rows.length; k++)
    if (rows[k].x < rows[k - 1].x) ascending = false;
  rows.sort((a, b) => a.x - b.x);
  const kept = thin(rows);
  const series = nums
    .filter((f) => f !== x && !f.config?.custom?.hideFrom?.viz)
    .map((f, k) => ({
      field: f as Field,
      name: f.state?.displayName ?? fieldDisplayName(f, frame, frames),
      colour:
        f.config?.color?.mode === "fixed"
          ? cssColour(f.config.color.fixedColor)
          : seriesColour(f.state?.seriesIndex ?? k),
      dash: seriesDash(k),
      values: kept.map((r) => num(f.values[r.i])),
    }));
  return {
    frame,
    x,
    xs: kept.map((r) => r.x),
    series,
    ascending,
    total: rows.length,
  };
}

export default function TrendPanel(props: PanelProps) {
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
  const model = useMemo(() => trendModel(frames, options), [frames, options]);
  const [hover, setHover] = useState<{
    i: number;
    left: number;
    top: number;
  } | null>(null);
  const custom = fieldConfig?.defaults?.custom ?? {};
  const legendOpts: LegendOptions = {
    showLegend: true,
    displayMode: "list",
    placement: "bottom",
    ...(options.legend ?? {}),
  };
  if (!model || !model.series.length)
    return (
      <PanelFigure
        title={title}
        summary={`${title}: no numeric x field.`}
        frames={frames}
        timeZone={timeZone}
      >
        <p className="obs-empty">
          A trend needs a numeric x field and at least one value field.
        </p>
      </PanelFigure>
    );
  const lsize = legendSize(legendOpts, model.series.length, width, height);
  const chartW = Math.max(80, width - lsize.width),
    chartH = Math.max(60, height - lsize.height);
  const [xlo, xhi] = extent(model.xs);
  const [ylo0, yhi] = extent(model.series.flatMap((s) => s.values));
  const style: string = custom.drawStyle ?? "line";
  const ylo =
    style === "bars" || (custom.fillOpacity ?? 0) > 0
      ? Math.min(0, ylo0)
      : ylo0;
  const procs = model.series.map((s) =>
    getDisplayProcessor(s.field, { timeZone, keepColours }),
  );
  const xProc = getDisplayProcessor(model.x, { timeZone, keepColours });
  const pointsShown =
    custom.showPoints === "always" ||
    style === "points" ||
    (custom.showPoints !== "never" && model.xs.length <= 30);
  const summary =
    `${title}: ${model.series.length} series over ${model.x.state?.displayName ?? model.x.name} from ${formattedValueToString(xProc(xlo))} to ${formattedValueToString(xProc(xhi))}. ` +
    model.series
      .slice(0, 8)
      .map((s, k) => {
        const last = [...s.values].reverse().find((v) => v !== null);
        return `${s.name}: last ${last === undefined || last === null ? "no value" : formattedValueToString(procs[k](last))}`;
      })
      .join(". ") +
    ".";
  const step = (path: [number, number][]) =>
    custom.lineInterpolation === "stepAfter"
      ? path.flatMap(([px, py], i) =>
          i
            ? [
                [px, path[i - 1][1]] as [number, number],
                [px, py] as [number, number],
              ]
            : [[px, py] as [number, number]],
        )
      : custom.lineInterpolation === "stepBefore"
        ? path.flatMap(([px, py], i) =>
            i
              ? [
                  [path[i - 1][0], py] as [number, number],
                  [px, py] as [number, number],
                ]
              : [[px, py] as [number, number]],
          )
        : path;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[model.frame]}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-trend"
    >
      {!model.ascending && (
        <p className="obs-note">
          The x field was not in order; rows are drawn sorted by it.
        </p>
      )}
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
            x={{ min: xlo, max: xhi, unit: model.x.config?.unit }}
            y={{
              min: ylo,
              max: yhi,
              unit: model.series[0].field.config?.unit,
              label: custom.axisLabel,
              hidden: custom.axisPlacement === "hidden",
            }}
            timeZone={timeZone}
            label={title}
            onPointer={(v, px) =>
              setHover(
                v === null ? null : { i: nearestIndex(model.xs, v), ...px },
              )
            }
          >
            {(s) =>
              model.series.map((se, k) => {
                const colour = resolveColour(se.colour);
                const pts = model.xs
                  .map((xv, i) => [xv, se.values[i]] as const)
                  .filter(([, v]) => v !== null)
                  .map(([xv, v]) => [s.x(xv), s.y(v!)] as [number, number]);
                if (style === "bars") {
                  const w = Math.max(
                    1,
                    (s.width / Math.max(1, model.xs.length)) * 0.6,
                  );
                  return (
                    <g key={k}>
                      {pts.map(([px, py], i) => (
                        <rect
                          key={i}
                          x={px - w / 2}
                          y={Math.min(py, s.y(0))}
                          width={w}
                          height={Math.abs(s.y(0) - py)}
                          style={{ fill: withAlpha(colour, 0.8) }}
                        />
                      ))}
                    </g>
                  );
                }
                const line = step(pts)
                  .map(([px, py]) => `${px},${py}`)
                  .join(" ");
                const fill = (custom.fillOpacity ?? 0) / 100;
                return (
                  <g key={k}>
                    {fill > 0 && pts.length > 1 && (
                      <polygon
                        points={`${line} ${pts[pts.length - 1][0]},${s.y(0)} ${pts[0][0]},${s.y(0)}`}
                        style={{ fill: withAlpha(colour, fill) }}
                      />
                    )}
                    {style !== "points" && (
                      <polyline
                        points={line}
                        style={{
                          stroke: colour,
                          fill: "none",
                          strokeWidth: custom.lineWidth ?? 1.5,
                        }}
                        strokeDasharray={
                          se.dash.length ? se.dash.join(" ") : undefined
                        }
                      />
                    )}
                    {pointsShown &&
                      pts.map(([px, py], i) => (
                        <circle
                          key={i}
                          cx={px}
                          cy={py}
                          r={(custom.pointSize ?? 5) / 2}
                          style={{ fill: colour }}
                        />
                      ))}
                  </g>
                );
              })
            }
          </SvgPlot>
          {hover && hover.i >= 0 && options.tooltip?.mode !== "none" && (
            <Tooltip left={hover.left} top={hover.top} width={chartW}>
              <div className="obs-tooltip-head">
                {formattedValueToString(xProc(model.xs[hover.i]))}
              </div>
              <table>
                <tbody>
                  {model.series.map((s, k) => (
                    <tr key={k}>
                      <th scope="row">
                        <Swatch color={s.colour} dash={s.dash} />
                        {s.name}
                      </th>
                      <td>
                        {s.values[hover.i] === null
                          ? "No value"
                          : formattedValueToString(procs[k](s.values[hover.i]))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </Tooltip>
          )}
        </div>
        {legendVisible(legendOpts) && (
          <Legend
            items={model.series.map((s, k) => ({
              key: String(k),
              label: s.name,
              color: s.colour,
              dash: s.dash,
            }))}
            options={legendOpts}
            label={title}
          />
        )}
      </div>
      {model.total > model.xs.length && (
        <p className="obs-note">
          Showing {model.xs.length} of {model.total} rows.
        </p>
      )}
    </PanelFigure>
  );
}
