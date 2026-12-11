// Gauge (design §2.1, decision 12): a 270° arc with the value and the
// threshold's name written as text, so the state never depends on colour.
// Threshold markers ring the arc. options.style "meter" draws a horizontal
// meter instead.
import { namedSteps, thresholdValue } from "../lib/fieldConfig";
import { cssColour } from "../lib/palette";
import { formattedValueToString, getValueFormat } from "../lib/units";
import {
  displayItems,
  gridFor,
  PanelFigure,
  StateIcon,
  summarizeItems,
  valueText,
  type DisplayItem,
} from "./common";
import type { PanelProps } from "./types";

const START = 135,
  SWEEP = 270;
const rad = (deg: number) => (deg * Math.PI) / 180;
function arcPath(cx: number, cy: number, r: number, f0: number, f1: number) {
  const a0 = rad(START + SWEEP * f0),
    a1 = rad(START + SWEEP * f1);
  const x0 = cx + r * Math.cos(a0),
    y0 = cy + r * Math.sin(a0),
    x1 = cx + r * Math.cos(a1),
    y1 = cy + r * Math.sin(a1);
  const large = SWEEP * (f1 - f0) > 180 ? 1 : 0;
  return `M${x0.toFixed(2)},${y0.toFixed(2)}A${r},${r} 0 ${large} 1 ${x1.toFixed(2)},${y1.toFixed(2)}`;
}

function ArcGauge({
  item,
  w,
  h,
  options,
  keepColours,
  showName,
}: {
  item: DisplayItem;
  w: number;
  h: number;
  options: any;
  keepColours?: boolean;
  showName: boolean;
}) {
  const d = item.display;
  const nameH = showName ? 20 : 0;
  const size = Math.max(40, Math.min(w, (h - nameH) * 1.12));
  const stroke = Math.max(6, size * 0.1);
  const r =
    size / 2 - stroke - (options.showThresholdMarkers !== false ? 6 : 0);
  const cx = size / 2,
    cy = size / 2;
  const range = item.field.state?.range ?? { min: 0, max: 100 };
  const min = range.min ?? 0,
    max = range.max ?? 100;
  const frac = (v: number) =>
    max === min ? 1 : Math.min(1, Math.max(0, (v - min) / (max - min)));
  const p = d.isNull ? 0 : frac(d.numeric);
  const t = item.field.config?.thresholds;
  const steps = namedSteps(t);
  const fmt = (v: number) =>
    formattedValueToString(
      getValueFormat(item.field.config?.unit)(v, item.field.config?.decimals),
    );
  const valueSize =
    Number(options.text?.valueSize) ||
    Math.max(
      11,
      Math.min(r * 0.55, (r * 1.6) / Math.max(2, valueText(d).length * 0.55)),
    );
  return (
    <div className="obs-gauge-item" style={{ width: w, height: h }}>
      <svg
        width={size}
        height={size * 0.86}
        viewBox={`0 0 ${size} ${size * 0.86}`}
        aria-hidden="true"
      >
        <path
          d={arcPath(cx, cy, r, 0, 1)}
          className="obs-gauge-track"
          strokeWidth={stroke}
        />
        {p > 0 && (
          <path
            d={arcPath(cx, cy, r, 0, Math.max(0.002, p))}
            style={{ stroke: d.color }}
            strokeWidth={stroke}
            className="obs-gauge-value"
          />
        )}
        {options.showThresholdMarkers !== false &&
          steps.map((s, k) => {
            const lo =
              k === 0 ? 0 : frac(thresholdValue(s.value as number, t, range));
            const hi =
              k + 1 < steps.length
                ? frac(thresholdValue(steps[k + 1].value as number, t, range))
                : 1;
            if (hi <= lo) return null;
            return (
              <path
                key={k}
                d={arcPath(cx, cy, r + stroke / 2 + 4, lo, hi)}
                style={{ stroke: cssColour(s.color, keepColours) }}
                strokeWidth={3}
                className="obs-gauge-marker"
              />
            );
          })}
        {options.showThresholdLabels &&
          steps.slice(1).map((s, k) => {
            const v = thresholdValue(s.value as number, t, range);
            const a = rad(START + SWEEP * frac(v));
            const rr = r + stroke + 10;
            return (
              <text
                key={k}
                x={cx + rr * Math.cos(a)}
                y={cy + rr * Math.sin(a)}
                className="obs-gauge-label"
                textAnchor="middle"
                dominantBaseline="middle"
              >
                {fmt(v)}
              </text>
            );
          })}
        <text
          x={cx}
          y={cy + valueSize * 0.15}
          textAnchor="middle"
          dominantBaseline="middle"
          className="obs-gauge-text"
          style={{ fontSize: valueSize }}
        >
          {valueText(d)}
        </text>
        {d.threshold &&
          !(
            d.threshold.index === 0 &&
            d.tone === "neutral" &&
            steps.length < 2
          ) && (
            <text
              x={cx}
              y={cy + valueSize * 0.95}
              textAnchor="middle"
              dominantBaseline="middle"
              className="obs-gauge-state"
              style={{ fontSize: Math.max(10, valueSize * 0.36) }}
            >
              {d.threshold.name}
            </text>
          )}
        <text
          x={cx + r * Math.cos(rad(START))}
          y={cy + r * Math.sin(rad(START)) + stroke + 4}
          textAnchor="middle"
          className="obs-gauge-label"
        >
          {fmt(min)}
        </text>
        <text
          x={cx + r * Math.cos(rad(START + SWEEP))}
          y={cy + r * Math.sin(rad(START + SWEEP)) + stroke + 4}
          textAnchor="middle"
          className="obs-gauge-label"
        >
          {fmt(max)}
        </text>
      </svg>
      {showName && (
        <div
          className="obs-gauge-name"
          style={{ fontSize: Number(options.text?.titleSize) || undefined }}
        >
          <StateIcon d={d} />
          {item.name}
        </div>
      )}
    </div>
  );
}

function Meter({
  item,
  w,
  keepColours,
}: {
  item: DisplayItem;
  w: number;
  keepColours?: boolean;
}) {
  const d = item.display;
  const range = item.field.state?.range ?? { min: 0, max: 100 };
  const min = range.min ?? 0,
    max = range.max ?? 100;
  const frac = (v: number) =>
    max === min ? 1 : Math.min(1, Math.max(0, (v - min) / (max - min)));
  const t = item.field.config?.thresholds;
  const steps = namedSteps(t);
  return (
    <div className="obs-meter" style={{ width: w }}>
      <div className="obs-meter-head">
        <span>{item.name}</span>
        <strong>{valueText(d)}</strong>
        {d.threshold && (
          <span className={"obs-threshold tone-" + d.tone}>
            <StateIcon d={d} />
            {d.threshold.name}
          </span>
        )}
      </div>
      <div className="obs-meter-track" aria-hidden="true">
        <div
          className="obs-meter-fill"
          style={{
            width: `${(d.isNull ? 0 : frac(d.numeric)) * 100}%`,
            background: d.color,
          }}
        />
        {steps.slice(1).map((s, k) => (
          <span
            key={k}
            className="obs-meter-tick"
            style={{
              left: `${frac(thresholdValue(s.value as number, t, range)) * 100}%`,
              borderColor: cssColour(s.color, keepColours),
            }}
            title={s.name}
          />
        ))}
      </div>
    </div>
  );
}

export default function GaugePanel(props: PanelProps) {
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
  const meter = options.style === "meter";
  const { cols, rows } = meter
    ? { cols: 1, rows: items.length }
    : gridFor(items.length, width, height, options.orientation);
  // sizing "manual": each gauge is at least minVizWidth by minVizHeight,
  // and the panel scrolls when they do not fit.
  const manual = options.sizing === "manual";
  const w = Math.max(
      Math.floor(width / cols) - 6,
      manual ? Number(options.minVizWidth) || 0 : 0,
    ),
    h = Math.max(
      Math.floor(height / Math.max(1, rows)) - 6,
      manual ? Number(options.minVizHeight) || 0 : 0,
    );
  const showName =
    items.length > 1 ||
    Number(options.text?.titleSize) > 0 ||
    !!options.showName;
  return (
    <PanelFigure
      title={title}
      summary={`${title}: ${summarizeItems(items)}`}
      frames={frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-gauge"
    >
      {items.length ? (
        <div
          className={
            (meter ? "obs-meter-list" : "obs-gauge-grid") +
            (manual ? " obs-scroll" : "")
          }
          tabIndex={manual ? 0 : undefined}
          style={
            meter ? undefined : { gridTemplateColumns: `repeat(${cols}, 1fr)` }
          }
        >
          {items.map((it) =>
            meter ? (
              <Meter
                key={it.key}
                item={it}
                w={width - 8}
                keepColours={keepColours}
              />
            ) : (
              <ArcGauge
                key={it.key}
                item={it}
                w={w}
                h={h}
                options={options}
                keepColours={keepColours}
                showName={showName}
              />
            ),
          )}
        </div>
      ) : (
        <p className="obs-empty">
          {props.fieldConfig?.defaults?.noValue ?? "No data"}
        </p>
      )}
    </PanelFigure>
  );
}
