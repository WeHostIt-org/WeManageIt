// Pie and donut (design §2.1, §10.5): direct labels on the slices and a
// legend table with values and shares, so values never depend on colour.
// Slices beyond the palette's eight colours are combined into "Other".
import { useState } from "react";
import { getDisplayProcessor } from "../lib/fieldConfig";
import { cssColour, seriesColour } from "../lib/palette";
import { formattedValueToString } from "../lib/units";
import { displayItems, PanelFigure, Swatch, valueText } from "./common";
import type { PanelProps } from "./types";

type Slice = {
  key: string;
  name: string;
  value: number;
  text: string;
  color: string;
};

const pct = (v: number) => `${(v * 100).toFixed(v < 0.1 ? 1 : 0)}%`;

export default function PieChartPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    keepColours,
  } = props;
  const [focus, setFocus] = useState<string | null>(null);
  const items = displayItems(frames, options.reduceOptions, {
    timeZone,
    keepColours,
  }).filter((i) => Number.isFinite(i.display.numeric) && i.display.numeric > 0);
  const maxSlices = Math.max(2, options.maxSlices ?? 8);
  const sorted = [...items].sort(
    (a, b) => b.display.numeric - a.display.numeric,
  );
  let slices: Slice[] = sorted.map((it, i) => {
    const mode = it.field.config?.color?.mode;
    const color =
      mode === "fixed" || mode === "thresholds" || it.display.threshold
        ? it.display.color
        : seriesColour(i);
    return {
      key: it.key,
      name: it.name,
      value: it.display.numeric,
      text: valueText(it.display),
      color:
        mode === "fixed"
          ? cssColour(it.field.config?.color?.fixedColor, keepColours)
          : color,
    };
  });
  if (slices.length > maxSlices) {
    const rest = slices.slice(maxSlices - 1);
    const other = rest.reduce((t, s) => t + s.value, 0);
    const proc = getDisplayProcessor(sorted[0].field, {
      timeZone,
      keepColours,
    });
    slices = [
      ...slices.slice(0, maxSlices - 1),
      {
        key: "__other",
        name: `Other (${rest.length})`,
        value: other,
        text: formattedValueToString(proc(other)),
        color: "var(--obs-c-gray)",
      },
    ];
  }
  const total = slices.reduce((t, s) => t + s.value, 0);
  const legendOpts = {
    displayMode: "table",
    placement: "right",
    values: ["value", "percent"],
    ...(options.legend ?? {}),
  };
  const showLegend =
    legendOpts.showLegend !== false && legendOpts.displayMode !== "hidden";
  const legendRight =
    showLegend && legendOpts.placement === "right" && width > 380;
  const chartW = legendRight ? Math.round(width * 0.55) : width;
  const chartH =
    legendRight || !showLegend
      ? height
      : Math.max(80, height - Math.min(height * 0.45, 30 + slices.length * 26));
  const labels: string[] = options.displayLabels ?? ["percent"];
  const size = Math.max(
    40,
    Math.min(chartW, chartH) - (labels.length ? 56 : 8),
  );
  const r = size / 2;
  const inner = options.pieType === "donut" ? r * 0.58 : 0;
  const cx = chartW / 2,
    cy = chartH / 2;
  let a = -Math.PI / 2;
  const arcs = slices.map((s) => {
    const sweep = total ? (s.value / total) * Math.PI * 2 : 0;
    const a0 = a,
      a1 = a + sweep;
    a = a1;
    const p = (ang: number, rad: number) => [
      cx + rad * Math.cos(ang),
      cy + rad * Math.sin(ang),
    ];
    const large = sweep > Math.PI ? 1 : 0;
    const [x0, y0] = p(a0, r),
      [x1, y1] = p(a1, r);
    let d: string;
    if (sweep >= Math.PI * 2 - 1e-6) {
      d = inner
        ? `M${cx - r},${cy}a${r},${r} 0 1 0 ${2 * r},0a${r},${r} 0 1 0 ${-2 * r},0M${cx - inner},${cy}a${inner},${inner} 0 1 1 ${2 * inner},0a${inner},${inner} 0 1 1 ${-2 * inner},0`
        : `M${cx - r},${cy}a${r},${r} 0 1 0 ${2 * r},0a${r},${r} 0 1 0 ${-2 * r},0`;
    } else if (inner) {
      const [ix0, iy0] = p(a0, inner),
        [ix1, iy1] = p(a1, inner);
      d = `M${x0},${y0}A${r},${r} 0 ${large} 1 ${x1},${y1}L${ix1},${iy1}A${inner},${inner} 0 ${large} 0 ${ix0},${iy0}Z`;
    } else d = `M${cx},${cy}L${x0},${y0}A${r},${r} 0 ${large} 1 ${x1},${y1}Z`;
    const mid = (a0 + a1) / 2;
    const [lx, ly] = p(mid, r + 14);
    const [ex, ey] = p(mid, r + 2);
    const share = total ? s.value / total : 0;
    const parts = labels.map((l) =>
      l === "name" ? s.name : l === "value" ? s.text : pct(share),
    );
    return {
      s,
      d,
      lx,
      ly,
      ex,
      ey,
      mid,
      share,
      label: parts.join(" · "),
      small: sweep < 0.25,
    };
  });
  const summary = slices.length
    ? `${title}: ${slices.length} slices, total ${items[0] ? formattedValueToString(getDisplayProcessor(items[0].field, { timeZone })(total)) : String(total)}. ` +
      arcs.map((x) => `${x.s.name} ${x.s.text} (${pct(x.share)})`).join(", ") +
      "."
    : `${title}: no values above zero.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-pie"
    >
      <div className={"obs-chart-with-legend" + (legendRight ? " right" : "")}>
        {slices.length ? (
          <svg
            width={chartW}
            height={chartH}
            viewBox={`0 0 ${chartW} ${chartH}`}
            aria-hidden="true"
            className="obs-pie-svg"
          >
            {arcs.map((x) => (
              <path
                key={x.s.key}
                d={x.d}
                style={{ fill: x.s.color }}
                className={
                  "obs-pie-slice" + (focus && focus !== x.s.key ? " dim" : "")
                }
                fillRule="evenodd"
              />
            ))}
            {labels.length > 0 &&
              arcs.map((x) =>
                x.share > 0.02 ? (
                  <g key={x.s.key} className="obs-pie-label">
                    <line x1={x.ex} y1={x.ey} x2={x.lx} y2={x.ly} />
                    <text
                      x={x.lx + (Math.cos(x.mid) >= 0 ? 3 : -3)}
                      y={x.ly}
                      textAnchor={Math.cos(x.mid) >= 0 ? "start" : "end"}
                      dominantBaseline="middle"
                    >
                      {x.label}
                    </text>
                  </g>
                ) : null,
              )}
          </svg>
        ) : (
          <p className="obs-empty">No values above zero.</p>
        )}
        {showLegend && slices.length > 0 && (
          <div
            className="obs-legend obs-legend-table"
            role="region"
            aria-label={`${title} legend`}
            tabIndex={0}
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Slice</th>
                  {legendOpts.values.includes("value") && (
                    <th scope="col">Value</th>
                  )}
                  {legendOpts.values.includes("percent") && (
                    <th scope="col">Share</th>
                  )}
                </tr>
              </thead>
              <tbody>
                {arcs.map((x) => (
                  <tr
                    key={x.s.key}
                    onMouseEnter={() => setFocus(x.s.key)}
                    onMouseLeave={() => setFocus(null)}
                  >
                    <th scope="row">
                      <span className="obs-legend-key">
                        <Swatch color={x.s.color} shape="square" />
                        {x.s.name}
                      </span>
                    </th>
                    {legendOpts.values.includes("value") && <td>{x.s.text}</td>}
                    {legendOpts.values.includes("percent") && (
                      <td>{pct(x.share)}</td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </PanelFigure>
  );
}
