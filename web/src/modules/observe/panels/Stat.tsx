// Stat (design §2.1): the value, an optional sparkline, and the threshold
// as a tone with its name and icon. Grafana's "background" colour mode is
// offered as a tinted tone with words, never colour alone.
import {
  describeValue,
  displayItems,
  gridFor,
  PanelFigure,
  StateIcon,
  summarizeItems,
  ThresholdName,
  valueText,
  type DisplayItem,
} from "./common";
import { toneVar } from "../lib/palette";
import type { PanelProps } from "./types";

export function Sparkline({
  x,
  y,
  color,
  width,
  height,
  fill = true,
}: {
  x: number[];
  y: (number | null)[];
  color: string;
  width: number;
  height: number;
  fill?: boolean;
}) {
  const pts: [number, number][] = [];
  let x0 = Infinity,
    x1 = -Infinity,
    y0 = Infinity,
    y1 = -Infinity;
  x.forEach((t, i) => {
    const v = y[i];
    if (v === null || v === undefined || !Number.isFinite(v)) return;
    x0 = Math.min(x0, t);
    x1 = Math.max(x1, t);
    y0 = Math.min(y0, v);
    y1 = Math.max(y1, v);
  });
  if (!Number.isFinite(x0) || width < 10 || height < 6) return null;
  const sx = (t: number) =>
    x1 === x0 ? width / 2 : ((t - x0) / (x1 - x0)) * width;
  const sy = (v: number) =>
    y1 === y0 ? height / 2 : height - 1 - ((v - y0) / (y1 - y0)) * (height - 2);
  x.forEach((t, i) => {
    const v = y[i];
    if (v !== null && v !== undefined && Number.isFinite(v))
      pts.push([sx(t), sy(v)]);
  });
  const line = pts
    .map((p, i) => `${i ? "L" : "M"}${p[0].toFixed(1)},${p[1].toFixed(1)}`)
    .join("");
  const area = pts.length
    ? `${line}L${pts[pts.length - 1][0].toFixed(1)},${height}L${pts[0][0].toFixed(1)},${height}Z`
    : "";
  return (
    <svg
      className="obs-sparkline"
      width={width}
      height={height}
      viewBox={`0 0 ${width} ${height}`}
      aria-hidden="true"
      preserveAspectRatio="none"
    >
      {fill && (
        <path d={area} style={{ fill: color }} className="obs-sparkline-area" />
      )}
      <path d={line} style={{ stroke: color }} className="obs-sparkline-line" />
    </svg>
  );
}

// percentChange compares the last value in the range with the first.
export function percentChange(y: (number | null)[] | undefined): number | null {
  if (!y) return null;
  const vals = y.filter(
    (v): v is number => typeof v === "number" && Number.isFinite(v),
  );
  if (vals.length < 2 || vals[0] === 0) return null;
  return ((vals[vals.length - 1] - vals[0]) / Math.abs(vals[0])) * 100;
}

function changeColour(pct: number, mode: string, value: string): string {
  if (mode === "same_as_value") return value;
  const good = mode === "inverted" ? pct < 0 : pct > 0;
  return pct === 0 ? toneVar("neutral") : toneVar(good ? "good" : "bad");
}

function StatItem({
  item,
  w,
  h,
  options,
}: {
  item: DisplayItem;
  w: number;
  h: number;
  options: any;
}) {
  const d = item.display;
  const colorMode: string = options.colorMode ?? "value";
  const textMode: string = options.textMode ?? "auto";
  const graph =
    (options.graphMode ?? "area") === "area" && item.spark && h > 70;
  const showName =
    textMode === "name" ||
    textMode === "value_and_name" ||
    (textMode === "auto" && (options.__many || h > 90) && item.name);
  const showValue = textMode !== "name" && textMode !== "none";
  const text = valueText(d);
  const wide = options.wideLayout !== false && showName && w > h * 2.5;
  const sparkH = graph ? Math.round(h * 0.3) : 0;
  const pct = options.showPercentChange ? percentChange(item.spark?.y) : null;
  const room =
    h -
    sparkH -
    (showName && !wide ? 22 : 0) -
    (d.threshold ? 22 : 0) -
    (pct !== null ? 18 : 0);
  const size =
    Number(options.text?.valueSize) ||
    Math.max(
      14,
      Math.min(
        room * 0.7,
        (w * (wide ? 0.5 : 1) - 16) / Math.max(2, text.length * 0.58),
        72,
      ),
    );
  const titleSize = Number(options.text?.titleSize) || undefined;
  const tone = colorMode === "background" || colorMode === "background_solid";
  const style: Record<string, string> = {};
  if (colorMode === "value") style.color = d.color;
  if (tone)
    style.background = `color-mix(in srgb, ${d.color} 16%, var(--panel))`;
  if (tone) style.borderColor = d.color;
  return (
    <div
      className={
        "obs-stat-item" +
        (tone ? " toned" : "") +
        (wide ? " wide" : "") +
        (options.justifyMode === "center" ? " center" : "")
      }
      style={{
        width: w,
        height: h,
        ...(tone
          ? { background: style.background, borderColor: style.borderColor }
          : {}),
      }}
    >
      {showName && (
        <div className="obs-stat-name" style={{ fontSize: titleSize }}>
          {item.name}
        </div>
      )}
      {showValue && (
        <div
          className="obs-stat-value"
          style={{
            fontSize: size,
            color: colorMode === "value" ? d.color : undefined,
          }}
        >
          {(tone || d.icon) && (
            <StateIcon d={d} size={Math.round(size * 0.6)} />
          )}
          {d.prefix && <span className="obs-unit">{d.prefix}</span>}
          {d.text}
          {d.suffix && <span className="obs-unit">{d.suffix}</span>}
        </div>
      )}
      {pct !== null && (
        <div
          className="obs-stat-change"
          style={{
            color: changeColour(
              pct,
              options.percentChangeColorMode ?? "standard",
              d.color,
            ),
          }}
        >
          {pct > 0 ? "▲ +" : pct < 0 ? "▼ " : ""}
          {pct.toFixed(Math.abs(pct) < 10 ? 1 : 0)}%
        </div>
      )}
      <ThresholdName d={d} hideBase />
      {graph && (
        <div className="obs-stat-spark">
          <Sparkline
            x={item.spark!.x}
            y={item.spark!.y}
            color={d.color}
            width={Math.max(10, w - 2)}
            height={sparkH}
          />
        </div>
      )}
    </div>
  );
}

export default function StatPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    width,
    height,
    title,
    timeZone,
    keepColours,
  } = props;
  const items = displayItems(frames, options.reduceOptions, {
    timeZone,
    keepColours,
  });
  const { cols, rows } = gridFor(
    items.length,
    width,
    height,
    options.orientation,
  );
  const w = Math.floor(width / cols) - 4,
    h = Math.floor(height / rows) - 4;
  const opts = { ...options, __many: items.length > 1 };
  return (
    <PanelFigure
      title={title}
      summary={`${title}: ${summarizeItems(items)}`}
      frames={frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-stat"
    >
      {items.length ? (
        <div
          className="obs-stat-grid"
          style={{ gridTemplateColumns: `repeat(${cols}, 1fr)` }}
          aria-hidden="true"
        >
          {items.map((it) => (
            <StatItem key={it.key} item={it} w={w} h={h} options={opts} />
          ))}
        </div>
      ) : (
        <p className="obs-empty">
          {props.fieldConfig?.defaults?.noValue ?? "No data"}
        </p>
      )}
      <ul className="sr-only">
        {items.map((it) => (
          <li key={it.key}>
            {it.name}: {describeValue(it.display)}
            {options.showPercentChange && percentChange(it.spark?.y) !== null
              ? `, ${percentChange(it.spark?.y)!.toFixed(1)}% since the start of the range`
              : ""}
          </li>
        ))}
      </ul>
    </PanelFigure>
  );
}
