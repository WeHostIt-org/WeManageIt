// The legend as a list or a table with calculations (Grafana's legend
// options). Items are buttons that hide or show a series; each has a
// swatch with the series' dash pattern, so the legend reads without hue.
import type { MouseEvent } from "react";
import { reducerName } from "../lib/frames";
import { Swatch } from "./common";

export type LegendItem = {
  key: string;
  label: string;
  color: string;
  dash?: number[];
  shape?: "line" | "square" | "dot";
  // Calculated values, already formatted, by calc id.
  values?: Record<string, string>;
  hidden?: boolean;
};

export type LegendOptions = {
  showLegend?: boolean;
  displayMode?: "list" | "table" | "hidden";
  placement?: "bottom" | "right";
  calcs?: string[];
  sortBy?: string;
  sortDesc?: boolean;
  width?: number;
};

export function legendVisible(o: LegendOptions | undefined) {
  return !!o && o.showLegend !== false && o.displayMode !== "hidden";
}

// legendSize estimates the space a legend takes, so the chart is drawn in
// the rest.
export function legendSize(
  o: LegendOptions | undefined,
  n: number,
  width: number,
  height: number,
) {
  if (!legendVisible(o) || !n) return { width: 0, height: 0 };
  if (o!.placement === "right")
    return {
      width: Math.min(o!.width ?? 220, Math.round(width * 0.4)),
      height: 0,
    };
  if (o!.displayMode === "table")
    return {
      width: 0,
      height: Math.min(Math.round(height * 0.45), 30 + n * 26),
    };
  const perRow = Math.max(1, Math.floor(width / 170));
  return {
    width: 0,
    height: Math.min(Math.round(height * 0.35), Math.ceil(n / perRow) * 24 + 8),
  };
}

export function Legend({
  items,
  options,
  onToggle,
  label,
}: {
  items: LegendItem[];
  options: LegendOptions;
  onToggle?: (key: string, only: boolean) => void;
  label: string;
}) {
  const calcs = options.calcs ?? [];
  let list = items;
  if (options.sortBy) {
    const key =
      options.sortBy === "Name"
        ? null
        : calcs.find(
            (c) => reducerName(c) === options.sortBy || c === options.sortBy,
          );
    list = [...items].sort((a, b) => {
      const x = key ? parseFloat(a.values?.[key] ?? "") : NaN,
        y = key ? parseFloat(b.values?.[key] ?? "") : NaN;
      const c =
        key && !Number.isNaN(x) && !Number.isNaN(y)
          ? x - y
          : a.label.localeCompare(b.label);
      return options.sortDesc ? -c : c;
    });
  }
  const toggle = (k: string) => (e: MouseEvent) =>
    onToggle?.(k, e.ctrlKey || e.metaKey);
  const name = (it: LegendItem) =>
    onToggle ? (
      <button
        type="button"
        className="obs-legend-key"
        aria-pressed={!it.hidden}
        onClick={toggle(it.key)}
        title={it.hidden ? "Show series" : "Hide series"}
      >
        <Swatch color={it.color} dash={it.dash} shape={it.shape} />
        <span className={it.hidden ? "obs-legend-hidden" : undefined}>
          {it.label}
        </span>
        {it.hidden && <span className="sr-only"> (hidden)</span>}
      </button>
    ) : (
      <span className="obs-legend-key">
        <Swatch color={it.color} dash={it.dash} shape={it.shape} />
        <span>{it.label}</span>
      </span>
    );
  if (options.displayMode === "table")
    return (
      <div
        className={
          "obs-legend obs-legend-table" +
          (options.placement === "right" ? " right" : "")
        }
        role="region"
        aria-label={`${label} legend`}
        tabIndex={0}
      >
        <table>
          <thead>
            <tr>
              <th scope="col">Series</th>
              {calcs.map((c) => (
                <th scope="col" key={c}>
                  {reducerName(c)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {list.map((it) => (
              <tr key={it.key}>
                <th scope="row">{name(it)}</th>
                {calcs.map((c) => (
                  <td key={c}>{it.values?.[c] ?? ""}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  return (
    <ul
      className={
        "obs-legend obs-legend-list" +
        (options.placement === "right" ? " right" : "")
      }
      aria-label={`${label} legend`}
    >
      {list.map((it) => (
        <li key={it.key}>
          {name(it)}
          {calcs.map((c) =>
            it.values?.[c] !== undefined ? (
              <span key={c} className="obs-legend-calc">
                {reducerName(c)} {it.values[c]}
              </span>
            ) : null,
          )}
        </li>
      ))}
    </ul>
  );
}
