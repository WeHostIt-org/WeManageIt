// Bar gauge (design §2.1): basic, segmented (Grafana's LCD) and gradient
// by value; horizontal or vertical. Each bar writes its value and the
// threshold's name.
import type { ReactNode } from "react";
import { activeStep, namedSteps, thresholdValue } from "../lib/fieldConfig";
import { cssColour } from "../lib/palette";
import {
  displayItems,
  PanelFigure,
  StateIcon,
  summarizeItems,
  valueText,
  type DisplayItem,
} from "./common";
import type { PanelProps } from "./types";

function Bar({
  item,
  options,
  vertical,
  length,
  thickness,
  keepColours,
}: {
  item: DisplayItem;
  options: any;
  vertical: boolean;
  length: number;
  thickness: number;
  keepColours?: boolean;
}) {
  const d = item.display;
  const range = item.field.state?.range ?? { min: 0, max: 100 };
  const min = range.min ?? 0,
    max = range.max ?? 100;
  const frac = d.isNull
    ? 0
    : max === min
      ? 1
      : Math.min(1, Math.max(0, (d.numeric - min) / (max - min)));
  const mode: string = options.displayMode ?? "gradient";
  const t = item.field.config?.thresholds;
  const steps = namedSteps(t);
  const showUnfilled = options.showUnfilled !== false;
  const dim = vertical ? "height" : "width";
  const valueMode: string = options.valueMode ?? "color";
  const colourAt = (f: number) => {
    const v = min + (max - min) * f;
    const a = t ? activeStep(v, t, range) : null;
    return a ? cssColour(a.step.color, keepColours) : d.color;
  };
  let fill: ReactNode;
  if (mode === "lcd") {
    const cell = 12;
    const n = Math.max(3, Math.floor(length / cell));
    const lit = Math.round(frac * n);
    fill = (
      <div className={"obs-bar-cells" + (vertical ? " vertical" : "")}>
        {Array.from({ length: n }, (_, i) => {
          const c = colourAt((i + 0.5) / n);
          return (
            <span
              key={i}
              className={i < lit ? "lit" : "unlit"}
              style={{
                background:
                  i < lit
                    ? c
                    : showUnfilled
                      ? `color-mix(in srgb, ${c} 14%, var(--panel))`
                      : "transparent",
              }}
            />
          );
        })}
      </div>
    );
  } else {
    let background = d.color;
    if (mode === "gradient" && steps.length > 1) {
      // A gradient through the threshold colours up to the value: colour
      // encodes value, as the design allows.
      const stops: string[] = [];
      steps.forEach((s, k) => {
        const at =
          k === 0
            ? 0
            : (thresholdValue(s.value as number, t, range) - min) /
              (max - min || 1);
        if (at <= frac)
          stops.push(
            `${cssColour(s.color, keepColours)} ${Math.max(0, frac ? (at / frac) * 100 : 0).toFixed(1)}%`,
          );
      });
      if (stops.length > 1)
        background = `linear-gradient(${vertical ? "to top" : "to right"}, ${stops.join(", ")})`;
    }
    fill = (
      <div
        className={
          "obs-bar-track" +
          (showUnfilled ? "" : " bare") +
          (vertical ? " vertical" : "")
        }
      >
        <div
          className="obs-bar-fill"
          style={{ [dim]: `${frac * 100}%`, background }}
        />
      </div>
    );
  }
  const namePlacement: string = options.namePlacement ?? "auto";
  return (
    <div
      className={
        "obs-bargauge-item" +
        (vertical ? " vertical" : "") +
        (namePlacement === "left" ? " name-left" : "")
      }
      style={vertical ? { width: thickness } : { minHeight: thickness }}
    >
      {namePlacement !== "hidden" && (
        <div
          className="obs-bargauge-name"
          style={{ fontSize: Number(options.text?.titleSize) || undefined }}
        >
          {item.name}
        </div>
      )}
      <div className="obs-bargauge-row">
        {fill}
        {valueMode !== "hidden" && (
          <div
            className="obs-bargauge-value"
            style={{
              color: valueMode === "color" ? d.color : undefined,
              fontSize: Number(options.text?.valueSize) || undefined,
            }}
          >
            {valueText(d)}
            {d.threshold &&
              !(d.threshold.index === 0 && d.tone === "neutral") && (
                <span className={"obs-threshold tone-" + d.tone}>
                  <StateIcon d={d} />
                  {d.threshold.name}
                </span>
              )}
          </div>
        )}
      </div>
    </div>
  );
}

export default function BarGaugePanel(props: PanelProps) {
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
  const orientation: string = options.orientation ?? "auto";
  const vertical =
    orientation === "vertical" ||
    (orientation === "auto" &&
      width > height * 1.6 &&
      items.length > 1 &&
      items.length <= 12);
  const n = Math.max(1, items.length);
  // sizing "manual": bars keep at least minVizWidth / minVizHeight and the
  // list scrolls; "auto" fits them to the panel.
  const manual = options.sizing === "manual";
  const thickness = vertical
    ? Math.max(
        28,
        Math.floor(width / n) - 8,
        manual ? Number(options.minVizWidth) || 0 : 0,
      )
    : Math.max(
        24,
        Math.min(options.maxVizHeight ?? 300, Math.floor(height / n) - 6),
        manual ? Number(options.minVizHeight) || 0 : 0,
      );
  const length = vertical ? height - 60 : width - 160;
  return (
    <PanelFigure
      title={title}
      summary={`${title}: ${summarizeItems(items)}`}
      frames={frames}
      timeZone={timeZone}
      keepColours={keepColours}
      className="obs-bargauge"
    >
      {items.length ? (
        <div
          className={
            "obs-bargauge-list" +
            (vertical ? " vertical" : "") +
            (manual ? " obs-scroll" : "")
          }
          tabIndex={manual ? 0 : undefined}
        >
          {items.map((it) => (
            <Bar
              key={it.key}
              item={it}
              options={options}
              vertical={vertical}
              length={length}
              thickness={thickness}
              keepColours={keepColours}
            />
          ))}
        </div>
      ) : (
        <p className="obs-empty">
          {props.fieldConfig?.defaults?.noValue ?? "No data"}
        </p>
      )}
    </PanelFigure>
  );
}
