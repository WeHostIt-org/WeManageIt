// Shared pieces for every panel: the figure with its accessible name and
// summary, the "Show data" table (LineChart's pattern), threshold names
// with icons, reduced values for stat-like panels, and theme hooks.
import { useEffect, useId, useMemo, useState, type ReactNode } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  CircleHelp,
  MinusCircle,
  XCircle,
} from "lucide-react";
import { getDisplayProcessor, type DisplayValue } from "../lib/fieldConfig";
import {
  fieldDisplayName,
  frameLength,
  reduceValues,
  reducerName,
  type Field,
  type Frame,
} from "../lib/frames";
import { onThemeChange, type StatusTone } from "../lib/palette";
import { formattedValueToString } from "../lib/units";

export const toneIcons = {
  good: CheckCircle2,
  warn: AlertTriangle,
  bad: XCircle,
  neutral: MinusCircle,
  unknown: CircleHelp,
};

// useThemeVersion changes when the theme or contrast changes, so canvas
// panels redraw with the new token values.
export function useThemeVersion(): number {
  const [v, setV] = useState(0);
  useEffect(() => onThemeChange(() => setV((x) => x + 1)), []);
  return v;
}

export function useReducedMotion(): boolean {
  const q =
    typeof window !== "undefined" && window.matchMedia
      ? window.matchMedia("(prefers-reduced-motion: reduce)")
      : null;
  const [reduce, setReduce] = useState(
    () => !!q?.matches || document.documentElement.dataset.motion === "reduce",
  );
  useEffect(() => {
    if (!q) return;
    const on = () => setReduce(q.matches);
    q.addEventListener?.("change", on);
    return () => q.removeEventListener?.("change", on);
  }, [q]);
  return reduce;
}

export const valueText = (d: DisplayValue) => formattedValueToString(d);

// ThresholdName writes the active threshold step's name beside an icon.
export function ThresholdName({
  d,
  hideBase = false,
}: {
  d: DisplayValue;
  hideBase?: boolean;
}) {
  if (!d.threshold) return null;
  if (hideBase && d.threshold.index === 0 && d.tone === "neutral") return null;
  const Icon = toneIcons[d.tone] ?? MinusCircle;
  return (
    <span className={"obs-threshold tone-" + d.tone}>
      <Icon size={14} aria-hidden="true" />
      {d.threshold.name}
    </span>
  );
}

// A mapped value's icon, or the tone's icon when the value has a state.
export function StateIcon({
  d,
  size = 14,
}: {
  d: DisplayValue;
  size?: number;
}) {
  const tone: StatusTone = d.tone;
  if (tone === "neutral" && !d.threshold && !d.icon) return null;
  const Icon = toneIcons[tone] ?? MinusCircle;
  return (
    <Icon
      size={size}
      aria-hidden="true"
      className={"obs-state-icon tone-" + tone}
    />
  );
}

// The text a table cell or tooltip writes: value, then the threshold's
// name when there is one.
export function describeValue(d: DisplayValue): string {
  const v = valueText(d);
  return d.threshold && !(d.threshold.index === 0 && d.tone === "neutral")
    ? `${v} (${d.threshold.name})`
    : v;
}

export function Swatch({
  color,
  dash,
  shape = "line",
}: {
  color: string;
  dash?: number[];
  shape?: "line" | "square" | "dot";
}) {
  if (shape === "square")
    return (
      <svg width="12" height="12" aria-hidden="true" className="obs-swatch">
        <rect
          x="1"
          y="1"
          width="10"
          height="10"
          rx="2"
          style={{ fill: color }}
        />
      </svg>
    );
  if (shape === "dot")
    return (
      <svg width="12" height="12" aria-hidden="true" className="obs-swatch">
        <circle cx="6" cy="6" r="4.5" style={{ fill: color }} />
      </svg>
    );
  return (
    <svg width="22" height="8" aria-hidden="true" className="obs-swatch">
      <line
        x1="0"
        x2="22"
        y1="4"
        y2="4"
        style={{ stroke: color }}
        strokeWidth="2.5"
        strokeDasharray={dash?.length ? dash.join(" ") : undefined}
      />
    </svg>
  );
}

// ---- data table ---------------------------------------------------------

const MAX_ROWS = 1000;

function FrameTable({
  frame,
  frames,
  timeZone,
  keepColours,
  caption,
}: {
  frame: Frame;
  frames: Frame[];
  timeZone?: string;
  keepColours?: boolean;
  caption: string;
}) {
  const n = frameLength(frame);
  const procs = useMemo(
    () =>
      frame.fields.map((f) =>
        getDisplayProcessor(f, { timeZone, keepColours }),
      ),
    [frame, timeZone, keepColours],
  );
  const shown = Math.min(n, MAX_ROWS);
  const cell = (f: Field, i: number, r: number) => {
    const v = f.values[r];
    if (f.type === "other" && v && typeof v === "object") {
      if (Array.isArray(v?.fields)) return `${frameLength(v as Frame)} points`;
      return JSON.stringify(v);
    }
    if (v === null || v === undefined) return "No value";
    return describeValue(procs[i](v));
  };
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label={caption}
    >
      <table>
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            {frame.fields.map((f, i) => (
              <th scope="col" key={i}>
                {f.state?.displayName ?? fieldDisplayName(f, frame, frames)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {Array.from({ length: shown }, (_, r) => (
            <tr key={r}>
              {frame.fields.map((f, i) =>
                i === 0 ? (
                  <th scope="row" key={i}>
                    {cell(f, i, r)}
                  </th>
                ) : (
                  <td key={i}>{cell(f, i, r)}</td>
                ),
              )}
            </tr>
          ))}
        </tbody>
      </table>
      {n > shown && (
        <p className="obs-note">
          Showing the first {shown} of {n} rows.
        </p>
      )}
    </div>
  );
}

// DataToggle is the "Show data" disclosure: the frames as HTML tables.
// Tables are built only when opened. extra adds rows a panel derives
// (heatmap cells, annotations).
export function DataToggle({
  frames,
  title,
  timeZone,
  keepColours,
  extra,
}: {
  frames: Frame[];
  title: string;
  timeZone?: string;
  keepColours?: boolean;
  extra?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const withFields = frames.filter((f) => f.fields.length);
  return (
    <details
      className="chart-data obs-data"
      onToggle={(e) => setOpen((e.currentTarget as HTMLDetailsElement).open)}
    >
      <summary>Show Data</summary>
      {open && (
        <div className="obs-data-body">
          {extra}
          {!withFields.length && !extra && <p className="obs-note">No data.</p>}
          {withFields.map((f, i) => (
            <FrameTable
              key={i}
              frame={f}
              frames={frames}
              timeZone={timeZone}
              keepColours={keepColours}
              caption={`${title}${withFields.length > 1 ? `: ${f.name || f.refId || `frame ${i + 1}`}` : ""}`}
            />
          ))}
        </div>
      )}
    </details>
  );
}

// PanelFigure wraps a visualization with its accessible name, text summary
// and data table. The summary is read with the figure and also kept for
// sighted readers in the data disclosure.
export function PanelFigure({
  title,
  summary,
  frames,
  timeZone,
  keepColours,
  className = "",
  children,
  extraData,
  hideData = false,
  footer,
}: {
  title: string;
  summary: string;
  frames: Frame[];
  timeZone?: string;
  keepColours?: boolean;
  className?: string;
  children: ReactNode;
  extraData?: ReactNode;
  hideData?: boolean;
  footer?: ReactNode;
}) {
  const id = useId();
  return (
    <figure
      className={"obs-panel " + className}
      aria-label={title}
      aria-describedby={id}
    >
      <div className="obs-viz">{children}</div>
      {footer}
      <p id={id} className="sr-only">
        {summary}
      </p>
      {!hideData && (
        <DataToggle
          frames={frames}
          title={title}
          timeZone={timeZone}
          keepColours={keepColours}
          extra={extraData}
        />
      )}
    </figure>
  );
}

// ---- reduced values (stat, gauge, bar gauge, pie) -----------------------

export type ReduceOptions = {
  values?: boolean;
  calcs?: string[];
  fields?: string;
  limit?: number;
};

export type DisplayItem = {
  key: string;
  name: string;
  field: Field;
  frame: Frame;
  display: DisplayValue;
  calc?: string;
  // The series, for sparklines.
  spark?: { x: number[]; y: (number | null)[] };
};

function fieldFilter(spec: string | undefined) {
  if (!spec) return (f: Field) => f.type === "number";
  if (spec === "/.*/") return (_f: Field) => true;
  const m = /^\/(.*)\/([a-z]*)$/.exec(spec);
  if (m) {
    try {
      const re = new RegExp(m[1], m[2]);
      return (f: Field, n: string) => re.test(n) || re.test(f.name);
    } catch {
      return () => false;
    }
  }
  return (f: Field, n: string) => n === spec || f.name === spec;
}

// displayItems reduces every matching field to one value per calc, or
// lists every row when values is set, as Grafana's stat options do.
export function displayItems(
  frames: Frame[],
  reduce: ReduceOptions | undefined,
  opts: { timeZone?: string; keepColours?: boolean },
): DisplayItem[] {
  const calcs = reduce?.calcs?.length ? reduce.calcs : ["lastNotNull"];
  const match = fieldFilter(reduce?.fields);
  const out: DisplayItem[] = [];
  const limit = reduce?.limit ?? (reduce?.values ? 5000 : 500);
  for (const frame of frames) {
    const time = frame.fields.find((f) => f.type === "time");
    for (const field of frame.fields) {
      if (field.type === "time") continue;
      const name =
        field.state?.displayName ?? fieldDisplayName(field, frame, frames);
      if (!match(field, name)) continue;
      if (field.config?.custom?.hideFrom?.viz) continue;
      const proc = getDisplayProcessor(field, opts);
      const spark =
        time && field.type === "number"
          ? {
              x: time.values as number[],
              y: field.values.map((v) => (typeof v === "number" ? v : null)),
            }
          : undefined;
      if (reduce?.values) {
        // Every row: the name comes from a string field when there is one.
        const label = frame.fields.find(
          (f) => f.type === "string" && f !== field,
        );
        for (let r = 0; r < field.values.length && out.length < limit; r++)
          out.push({
            key: `${name}-${r}`,
            name: label
              ? String(label.values[r] ?? name)
              : frame.fields.length > 2 || !time
                ? `${name} ${r + 1}`
                : name,
            field,
            frame,
            display: proc(field.values[r]),
          });
        continue;
      }
      const r = reduceValues(field.values, calcs);
      for (const c of calcs) {
        if (out.length >= limit) break;
        out.push({
          key: `${name}-${c}-${out.length}`,
          name: calcs.length > 1 ? `${name} ${reducerName(c)}` : name,
          field,
          frame,
          display: proc(
            c === "count" || c === "distinctCount" || c === "changeCount"
              ? r[c]
              : r[c],
          ),
          calc: c,
          spark,
        });
      }
    }
  }
  return out;
}

// gridFor lays out n items in a grid that fits width × height, preferring
// near-square cells.
export function gridFor(
  n: number,
  width: number,
  height: number,
  orientation?: string,
) {
  if (n <= 1) return { cols: 1, rows: 1 };
  if (orientation === "horizontal") return { cols: 1, rows: n };
  if (orientation === "vertical") return { cols: n, rows: 1 };
  let best = { cols: n, rows: 1, score: -Infinity };
  for (let cols = 1; cols <= n; cols++) {
    const rows = Math.ceil(n / cols);
    const w = width / cols,
      h = height / rows;
    const score = Math.min(w, h * 1.6) - (cols * rows - n) * 4;
    if (score > best.score) best = { cols, rows, score };
  }
  return { cols: best.cols, rows: best.rows };
}

export const summarizeItems = (items: DisplayItem[]) =>
  items.length
    ? items.map((i) => `${i.name}: ${describeValue(i.display)}`).join(". ")
    : "No values.";

// Tooltip places its content beside the cursor, flipping left near the
// right edge. left/top are in the chart's CSS pixels.
export function Tooltip({
  left,
  top,
  width,
  children,
}: {
  left: number;
  top: number;
  width: number;
  children: ReactNode;
}) {
  const flip = left > width * 0.6;
  return (
    <div
      className="obs-tooltip"
      role="status"
      style={{
        left: flip ? undefined : left + 14,
        right: flip ? width - left + 14 : undefined,
        top: Math.max(0, top - 10),
      }}
    >
      {children}
    </div>
  );
}

export const NoValues = ({ text = "No data" }: { text?: string }) => (
  <p className="obs-empty">{text}</p>
);
