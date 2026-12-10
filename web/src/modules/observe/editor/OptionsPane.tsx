// The panel editor's options pane: panel options, the type's own options
// (drawn from the registry defaults' shape), standard options, thresholds
// with named steps, value mappings, data links and overrides. A search
// filters every section.
import { useEffect, useState, type ReactNode } from "react";
import { api } from "../../../lib/api";
import {
  CanvasEditor,
  CustomCodeEditor,
  PanelActionsEditor,
  PanelStyleEditor,
} from "./PanelExtras";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { paletteNames } from "../lib/palette";
import { customUnitList, unitCategories } from "../lib/units";
import { reducers } from "../lib/frames";
import type {
  FieldConfig,
  Override,
  ThresholdStep,
  Thresholds,
  ValueMapping,
} from "../lib/fieldConfig";
import { panelTypes } from "../panels/registry";
import {
  CheckOpt,
  JsonOpt,
  MultiOpt,
  NumberOpt,
  Opt,
  SearchContext,
  Section,
  SelectOpt,
  TextOpt,
  getPath,
  useSearchHidden,
  setPath,
  words,
} from "./controls";
import { HelpTip } from "../../../components/HelpTip";

export type PanelModel = {
  title?: string;
  type: string;
  config: Record<string, any>;
};

type Props = {
  model: PanelModel;
  onChange: (m: PanelModel) => void;
  variables: { name: string; label?: string }[];
  registryId: string;
  fieldNames: string[];
};

// Known choices for the options panels use, by option path.
const enums: Record<string, (string | [string, string])[]> = {
  "legend.displayMode": [
    ["list", "List"],
    ["table", "Table"],
    ["hidden", "Hidden"],
  ],
  "legend.placement": [
    ["bottom", "Bottom"],
    ["right", "Right"],
  ],
  "tooltip.mode": [
    ["single", "Single"],
    ["multi", "All"],
    ["none", "Hidden"],
  ],
  "tooltip.sort": [
    ["none", "None"],
    ["asc", "Ascending"],
    ["desc", "Descending"],
  ],
  colorMode: [
    ["value", "Value"],
    ["background", "Tone (background with icon and words)"],
    ["background_solid", "Solid tone"],
    ["none", "None"],
  ],
  graphMode: [
    ["area", "Sparkline"],
    ["none", "None"],
  ],
  justifyMode: [
    ["auto", "Auto"],
    ["center", "Centre"],
  ],
  textMode: [
    ["auto", "Auto"],
    ["value", "Value"],
    ["value_and_name", "Value and name"],
    ["name", "Name"],
    ["none", "None"],
  ],
  orientation: [
    ["auto", "Auto"],
    ["horizontal", "Horizontal"],
    ["vertical", "Vertical"],
  ],
  displayMode: [
    ["basic", "Basic"],
    ["lcd", "Segmented"],
    ["gradient", "Gradient (by value)"],
  ],
  valueMode: [
    ["color", "Coloured"],
    ["text", "Text colour"],
    ["hidden", "Hidden"],
  ],
  namePlacement: [
    ["auto", "Auto"],
    ["top", "Top"],
    ["left", "Left"],
    ["hidden", "Hidden"],
  ],
  stacking: [
    ["none", "Off"],
    ["normal", "Normal"],
    ["percent", "100%"],
  ],
  showValue: [
    ["auto", "Auto"],
    ["always", "Always"],
    ["never", "Never"],
  ],
  pieType: [
    ["pie", "Pie"],
    ["donut", "Donut"],
  ],
  dedupStrategy: [
    ["none", "None"],
    ["exact", "Exact"],
    ["numbers", "Numbers"],
    ["signature", "Signature"],
  ],
  sortOrder: [
    ["Descending", "Newest first"],
    ["Ascending", "Oldest first"],
  ],
  mode: [
    ["markdown", "Markdown"],
    ["html", "HTML"],
    ["code", "Code"],
  ],
  cellHeight: [
    ["sm", "Small"],
    ["md", "Medium"],
    ["lg", "Large"],
  ],
  alignValue: [
    ["left", "Left"],
    ["center", "Centre"],
    ["right", "Right"],
  ],
  "color.mode": [
    ["scheme", "Scheme"],
    ["opacity", "Opacity"],
  ],
  "color.scale": [
    ["exponential", "Exponential"],
    ["linear", "Linear"],
  ],
  "view.id": [
    ["fit", "Fit the data"],
    ["zero", "Whole world"],
    ["europe", "Europe"],
    ["north-america", "North America"],
    ["asia", "Asia"],
  ],
  // fieldConfig.defaults.custom
  drawStyle: [
    ["line", "Lines"],
    ["bars", "Bars"],
    ["points", "Points"],
  ],
  lineInterpolation: [
    ["linear", "Linear"],
    ["smooth", "Smooth"],
    ["stepBefore", "Step before"],
    ["stepAfter", "Step after"],
  ],
  showPoints: [
    ["auto", "Auto"],
    ["always", "Always"],
    ["never", "Never"],
  ],
  axisPlacement: [
    ["auto", "Auto"],
    ["left", "Left"],
    ["right", "Right"],
    ["hidden", "Hidden"],
  ],
  "stacking.mode": [
    ["none", "Off"],
    ["normal", "Normal"],
    ["percent", "100%"],
  ],
  "scaleDistribution.type": [
    ["linear", "Linear"],
    ["log", "Logarithmic"],
    ["symlog", "Symmetric log"],
  ],
  "thresholdsStyle.mode": [
    ["off", "Off"],
    ["line", "Lines"],
    ["area", "Bands"],
    ["line+area", "Lines and bands"],
    ["dashed", "Dashed lines"],
    ["dashed+area", "Dashed lines and bands"],
  ],
  "cellOptions.type": [
    ["auto", "Auto"],
    ["color-text", "Coloured text"],
    ["color-background", "Tone"],
    ["gauge", "Gauge"],
    ["sparkline", "Sparkline"],
    ["json-view", "JSON"],
    ["image", "Image"],
    ["data-links", "Data links"],
  ],
  align: [
    ["auto", "Auto"],
    ["left", "Left"],
    ["center", "Centre"],
    ["right", "Right"],
  ],
  gradientMode: [
    ["none", "None"],
    ["opacity", "Opacity"],
    ["hue", "Hue"],
    ["scheme", "Colour scheme"],
  ],
  pointSymbol: [
    ["circle", "Circle"],
    ["square", "Square"],
    ["triangle", "Triangle"],
    ["diamond", "Diamond"],
  ],
  axisColorMode: [
    ["text", "Text"],
    ["series", "Series colour"],
  ],
  percentChangeColorMode: [
    ["standard", "Up is good"],
    ["inverted", "Down is good"],
    ["same_as_value", "Same as the value"],
  ],
  sizing: [
    ["auto", "Fit the panel"],
    ["manual", "Fixed size, scroll"],
  ],
  candleStyle: [
    ["candles", "Candles"],
    ["ohlcbars", "Open-high-low-close bars"],
  ],
  colorStrategy: [
    ["open-close", "Close against open"],
    ["close-close", "Close against the previous close"],
  ],
  show: [
    ["points", "Points"],
    ["lines", "Lines"],
    ["points+lines", "Points and lines"],
  ],
  mapping: [
    ["auto", "Automatic"],
    ["manual", "Manual"],
  ],
};

// Choices that differ by panel type, keyed by registry id and path.
const typeEnums: Record<string, Record<string, [string, string][]>> = {
  candlestick: {
    mode: [
      ["candles+volume", "Candles and volume"],
      ["candles", "Candles"],
      ["volume", "Volume"],
    ],
  },
};

const listChoices: Record<string, [string, string][]> = {
  calcs: reducers.map((r) => [r.id, r.name]),
  "reduceOptions.calcs": reducers.map((r) => [r.id, r.name]),
  "legend.calcs": reducers.map((r) => [r.id, r.name]),
  "footer.reducer": reducers.map((r) => [r.id, r.name]),
  displayLabels: [
    ["name", "Name"],
    ["value", "Value"],
    ["percent", "Percent"],
  ],
  "legend.values": [
    ["value", "Value"],
    ["percent", "Percent"],
  ],
};

const skipKeys = new Set([
  "items",
  "layers",
  "content",
  "root",
  "html",
  "css",
  "script",
  "settings",
]);

// Generic renders options from the shape of the type's defaults merged
// with what is saved.
function Generic({
  value,
  defaults,
  onChange,
  prefix = "",
  extra,
}: {
  value: Record<string, any>;
  defaults: Record<string, any>;
  onChange: (path: string, v: unknown) => void;
  prefix?: string;
  extra?: Record<string, [string, string][]>;
}) {
  const keys = [
    ...new Set([...Object.keys(defaults ?? {}), ...Object.keys(value ?? {})]),
  ].filter((k) => !skipKeys.has(k));
  const out: ReactNode[] = [];
  for (const k of keys) {
    const path = prefix ? `${prefix}.${k}` : k;
    const cur = value?.[k];
    const def = defaults?.[k];
    const sample = cur ?? def;
    const label = words(k);
    const choice = extra?.[path] ?? enums[path] ?? enums[k];
    const list = listChoices[path] ?? listChoices[k];
    if (Array.isArray(sample) && list)
      out.push(
        <MultiOpt
          key={path}
          label={label}
          value={(cur ?? def ?? []) as string[]}
          options={list}
          onChange={(v) => onChange(path, v)}
        />,
      );
    else if (Array.isArray(sample)) {
      if (sample.every((x) => typeof x === "string"))
        out.push(
          <TextOpt
            key={path}
            label={label}
            hint="Comma separated"
            value={(sample as string[]).join(", ")}
            onChange={(v) =>
              onChange(
                path,
                v
                  .split(",")
                  .map((s) => s.trim())
                  .filter(Boolean),
              )
            }
          />,
        );
    } else if (sample && typeof sample === "object") {
      out.push(
        <fieldset key={path} className="oe-group">
          <legend>{label}</legend>
          <Generic
            value={cur ?? {}}
            defaults={def ?? {}}
            prefix={path}
            onChange={onChange}
            extra={extra}
          />
        </fieldset>,
      );
    } else if (typeof sample === "boolean")
      out.push(
        <CheckOpt
          key={path}
          label={label}
          value={sample}
          onChange={(v) => onChange(path, v)}
        />,
      );
    else if (choice)
      out.push(
        <SelectOpt
          key={path}
          label={label}
          value={String(sample ?? "")}
          options={choice}
          onChange={(v) => onChange(path, v)}
        />,
      );
    else if (typeof sample === "number")
      out.push(
        <NumberOpt
          key={path}
          label={label}
          value={sample}
          onChange={(v) => onChange(path, v)}
        />,
      );
    else
      out.push(
        <TextOpt
          key={path}
          label={label}
          value={sample === undefined || sample === null ? "" : String(sample)}
          onChange={(v) => onChange(path, v)}
        />,
      );
  }
  return <>{out}</>;
}

const colourModes: [string, string][] = [
  ["palette-classic", "Classic palette"],
  ["palette-classic-by-name", "Classic palette (by series name)"],
  ["thresholds", "From thresholds"],
  ["fixed", "Single colour"],
  ["shades", "Shades of a colour"],
  ["continuous-blues", "Blues (sequential)"],
  ["continuous-greens", "Greens (sequential)"],
  ["continuous-reds", "Reds (sequential)"],
  ["continuous-purples", "Purples (sequential)"],
  ["continuous-oranges", "Oranges (sequential)"],
  ["continuous-GrYlRd", "Green-yellow-red (by value)"],
  ["continuous-RdYlGr", "Red-yellow-green (by value)"],
  ["continuous-BlYlRd", "Blue-yellow-red (diverging)"],
];

const colours: [string, string][] = [
  ["text", "Text colour"],
  ...paletteNames.map((c) => [c, words(c)] as [string, string]),
];

export function UnitPicker({
  value,
  onChange,
  label = "Unit",
}: {
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  label?: string;
}) {
  const own = customUnitList();
  const known =
    unitCategories.some((c) => c.units.some((u) => u.id === value)) ||
    own.some((u) => "custom:" + u.id === value);
  const [custom, setCustom] = useState(!!value && !known);
  return (
    <Opt
      label={label}
      hint="Grafana's unit ids, so imported panels keep their formatting"
    >
      {(id) => (
        <div className="oe-unit">
          {custom ? (
            <input
              id={id}
              value={value ?? ""}
              placeholder="suffix:/s or a unit id"
              onChange={(e) => onChange(e.target.value || undefined)}
            />
          ) : (
            <select
              id={id}
              value={value ?? ""}
              onChange={(e) => onChange(e.target.value || undefined)}
            >
              <option value="">Automatic</option>
              {own.length > 0 && (
                <optgroup label="This Dashboard">
                  {own.map((u) => (
                    <option key={u.id} value={"custom:" + u.id}>
                      Custom: {u.name || u.id}
                    </option>
                  ))}
                </optgroup>
              )}
              {unitCategories.map((c) => (
                <optgroup key={c.name} label={c.name}>
                  {c.units.map((u) => (
                    <option key={u.id} value={u.id}>
                      {u.name}
                    </option>
                  ))}
                </optgroup>
              ))}
            </select>
          )}
          <button type="button" onClick={() => setCustom((c) => !c)}>
            {custom ? "Choose From the List" : "Type a Unit"}
          </button>
        </div>
      )}
    </Opt>
  );
}

// StandardOptions edits unit, min, max, decimals, display name, colour
// scheme and no value of a field config.
export function StandardOptions({
  d,
  set,
}: {
  d: FieldConfig;
  set: (k: string, v: unknown) => void;
}) {
  return (
    <>
      <UnitPicker value={d.unit} onChange={(v) => set("unit", v)} />
      <NumberOpt
        label="Min"
        value={d.min}
        onChange={(v) => set("min", v)}
        hint="Empty works it out from the data"
      />
      <NumberOpt
        label="Max"
        value={d.max}
        onChange={(v) => set("max", v)}
        hint="Empty works it out from the data"
      />
      <NumberOpt
        label="Decimals"
        value={d.decimals}
        min={0}
        max={10}
        step={1}
        onChange={(v) => set("decimals", v)}
      />
      <TextOpt
        label="Display name"
        value={d.displayName}
        placeholder="${__field.labels.instance}"
        onChange={(v) => set("displayName", v || undefined)}
      />
      <SelectOpt
        label="Colour scheme"
        value={d.color?.mode ?? ""}
        options={[["", "Panel default"], ...colourModes]}
        onChange={(v) =>
          set("color", v ? { ...(d.color ?? {}), mode: v } : undefined)
        }
        hint="Limited to the contrast-checked palette and ramps"
      />
      {(d.color?.mode === "fixed" || d.color?.mode === "shades") && (
        <SelectOpt
          label="Colour"
          value={d.color?.fixedColor ?? "blue"}
          options={colours}
          onChange={(v) =>
            set("color", { ...(d.color ?? { mode: "fixed" }), fixedColor: v })
          }
        />
      )}
      {d.color?.mode?.startsWith("continuous") && (
        <SelectOpt
          label="Colour series by"
          value={d.color?.seriesBy ?? "last"}
          options={[
            ["last", "Last value"],
            ["min", "Lowest value"],
            ["max", "Highest value"],
          ]}
          onChange={(v) => set("color", { ...(d.color ?? {}), seriesBy: v })}
        />
      )}
      <CheckOpt
        label="Min and max per field"
        value={!!d.fieldMinMax}
        onChange={(v) => set("fieldMinMax", v || undefined)}
        hint="Each field's own range instead of one shared range"
      />
      <TextOpt
        label="No value"
        value={d.noValue}
        placeholder="No data"
        onChange={(v) => set("noValue", v || undefined)}
      />
      <TextOpt
        label="Field description"
        value={d.description}
        onChange={(v) => set("description", v || undefined)}
        hint="Shown in tooltips and the data table's column header"
      />
    </>
  );
}

export function ThresholdsEditor({
  value,
  onChange,
}: {
  value: Thresholds | undefined;
  onChange: (t: Thresholds) => void;
}) {
  if (useSearchHidden()) return null;
  const t: Thresholds = value ?? {
    mode: "absolute",
    steps: [{ value: null, color: "green", name: "Normal" }],
  };
  const steps = [...t.steps];
  const setStep = (i: number, s: Partial<ThresholdStep>) =>
    onChange({
      ...t,
      steps: steps.map((x, j) => (j === i ? { ...x, ...s } : x)),
    });
  return (
    <div className="oe-thresholds oe-opt wide">
      <SelectOpt
        label="Threshold mode"
        value={t.mode}
        options={[
          ["absolute", "Absolute"],
          ["percentage", "Percentage of min to max"],
        ]}
        onChange={(v) => onChange({ ...t, mode: v as Thresholds["mode"] })}
      />
      <table className="oe-table">
        <caption className="sr-only">Threshold steps, lowest first</caption>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">From value</th>
            <th scope="col">Colour</th>
            <th scope="col">
              <span className="sr-only">Remove</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {steps.map((s, i) => (
            <tr key={i}>
              <td>
                <input
                  aria-label={`Step ${i + 1} name`}
                  value={s.name ?? ""}
                  placeholder={
                    i === 0 ? "Normal" : i === 1 ? "Warning" : "Critical"
                  }
                  onChange={(e) =>
                    setStep(i, { name: e.target.value || undefined })
                  }
                />
              </td>
              <td>
                {i === 0 ? (
                  <span>Base</span>
                ) : (
                  <input
                    aria-label={`Step ${i + 1} from value`}
                    type="number"
                    step="any"
                    value={s.value ?? ""}
                    onChange={(e) =>
                      setStep(i, {
                        value:
                          e.target.value === "" ? null : Number(e.target.value),
                      })
                    }
                  />
                )}
              </td>
              <td>
                <select
                  aria-label={`Step ${i + 1} colour`}
                  value={s.color}
                  onChange={(e) => setStep(i, { color: e.target.value })}
                >
                  {colours.map(([v, w]) => (
                    <option key={v} value={v}>
                      {w}
                    </option>
                  ))}
                  {!colours.some(([v]) => v === s.color) && (
                    <option value={s.color}>{s.color} (imported)</option>
                  )}
                </select>
              </td>
              <td>
                {i > 0 && (
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove step ${s.name || i + 1}`}
                    onClick={() =>
                      onChange({ ...t, steps: steps.filter((_, j) => j !== i) })
                    }
                  >
                    <Trash2 size={15} aria-hidden="true" />
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <button
        type="button"
        onClick={() => {
          const last = steps.at(-1)?.value ?? 0;
          onChange({
            ...t,
            steps: [
              ...steps,
              {
                value: (last ?? 0) + 10,
                color: steps.length === 1 ? "yellow" : "red",
                name: steps.length === 1 ? "Warning" : "Critical",
              },
            ],
          });
        }}
      >
        <Plus size={15} aria-hidden="true" /> Add Threshold
      </button>
    </div>
  );
}

const specialMatches: [string, string][] = [
  ["null", "Null"],
  ["nan", "NaN"],
  ["null+nan", "Null and NaN"],
  ["true", "True"],
  ["false", "False"],
  ["empty", "Empty text"],
];

// MappingsEditor edits value, range, regex and special mappings to text,
// colour and icon.
export function MappingsEditor({
  value,
  onChange,
}: {
  value: ValueMapping[] | undefined;
  onChange: (m: ValueMapping[]) => void;
}) {
  if (useSearchHidden()) return null;
  const list = value ?? [];
  const set = (i: number, m: ValueMapping) =>
    onChange(list.map((x, j) => (j === i ? m : x)));
  type Result = { text?: string; color?: string; icon?: string };
  const resultFields = (r: Result, put: (r: Result) => void, n: number) => (
    <>
      <label>
        Shows text
        <input
          value={r.text ?? ""}
          onChange={(e) => put({ ...r, text: e.target.value || undefined })}
          aria-label={`Mapping ${n} text`}
        />
      </label>
      <label>
        Colour
        <select
          value={r.color ?? ""}
          onChange={(e) => put({ ...r, color: e.target.value || undefined })}
          aria-label={`Mapping ${n} colour`}
        >
          <option value="">Unchanged</option>
          {colours.map(([v, w]) => (
            <option key={v} value={v}>
              {w}
            </option>
          ))}
        </select>
      </label>
    </>
  );
  return (
    <div className="oe-opt wide oe-mappings">
      {list.map((m, i) => {
        const n = i + 1;
        return (
          <fieldset key={i} className="oe-group">
            <legend>Mapping {n}</legend>
            <label>
              Kind
              <select
                value={m.type}
                onChange={(e) => {
                  const type = e.target.value as ValueMapping["type"];
                  const blank: Record<string, ValueMapping> = {
                    value: { type: "value", options: { "": { text: "" } } },
                    range: {
                      type: "range",
                      options: { from: null, to: null, result: {} },
                    },
                    regex: {
                      type: "regex",
                      options: { pattern: "", result: {} },
                    },
                    special: {
                      type: "special",
                      options: { match: "null", result: {} },
                    },
                  };
                  set(i, blank[type]);
                }}
              >
                <option value="value">Value</option>
                <option value="range">Range</option>
                <option value="regex">Regular expression</option>
                <option value="special">Special value</option>
              </select>
            </label>
            {m.type === "value" &&
              Object.entries(m.options).map(([k, r]) => (
                <div key={k} className="oe-row">
                  <label>
                    When the value is
                    <input
                      defaultValue={k}
                      aria-label={`Mapping ${n} value`}
                      onBlur={(e) => {
                        const next = { ...m.options };
                        delete next[k];
                        next[e.target.value] = r;
                        set(i, { ...m, options: next });
                      }}
                    />
                  </label>
                  {resultFields(
                    r,
                    (res) =>
                      set(i, { ...m, options: { ...m.options, [k]: res } }),
                    n,
                  )}
                </div>
              ))}
            {m.type === "range" && (
              <div className="oe-row">
                <label>
                  From
                  <input
                    type="number"
                    step="any"
                    value={m.options.from ?? ""}
                    onChange={(e) =>
                      set(i, {
                        ...m,
                        options: {
                          ...m.options,
                          from:
                            e.target.value === ""
                              ? null
                              : Number(e.target.value),
                        },
                      })
                    }
                  />
                </label>
                <label>
                  To
                  <input
                    type="number"
                    step="any"
                    value={m.options.to ?? ""}
                    onChange={(e) =>
                      set(i, {
                        ...m,
                        options: {
                          ...m.options,
                          to:
                            e.target.value === ""
                              ? null
                              : Number(e.target.value),
                        },
                      })
                    }
                  />
                </label>
                {resultFields(
                  m.options.result,
                  (res) =>
                    set(i, { ...m, options: { ...m.options, result: res } }),
                  n,
                )}
              </div>
            )}
            {m.type === "regex" && (
              <div className="oe-row">
                <label>
                  Pattern
                  <input
                    value={m.options.pattern}
                    onChange={(e) =>
                      set(i, {
                        ...m,
                        options: { ...m.options, pattern: e.target.value },
                      })
                    }
                  />
                </label>
                {resultFields(
                  m.options.result,
                  (res) =>
                    set(i, { ...m, options: { ...m.options, result: res } }),
                  n,
                )}
              </div>
            )}
            {m.type === "special" && (
              <div className="oe-row">
                <label>
                  Matches
                  <select
                    value={m.options.match}
                    onChange={(e) =>
                      set(i, {
                        ...m,
                        options: {
                          ...m.options,
                          match: e.target.value as "null",
                        },
                      })
                    }
                  >
                    {specialMatches.map(([v, w]) => (
                      <option key={v} value={v}>
                        {w}
                      </option>
                    ))}
                  </select>
                </label>
                {resultFields(
                  m.options.result,
                  (res) =>
                    set(i, { ...m, options: { ...m.options, result: res } }),
                  n,
                )}
              </div>
            )}
            <button
              type="button"
              onClick={() => onChange(list.filter((_, j) => j !== i))}
            >
              <Trash2 size={15} aria-hidden="true" /> Remove Mapping {n}
            </button>
          </fieldset>
        );
      })}
      <button
        type="button"
        onClick={() =>
          onChange([...list, { type: "value", options: { "": { text: "" } } }])
        }
      >
        <Plus size={15} aria-hidden="true" /> Add Value Mapping
      </button>
    </div>
  );
}

export function LinksEditor({
  value,
  onChange,
  what = "link",
}: {
  value: { title: string; url: string; targetBlank?: boolean }[] | undefined;
  onChange: (
    l: { title: string; url: string; targetBlank?: boolean }[],
  ) => void;
  what?: string;
}) {
  if (useSearchHidden()) return null;
  const list = value ?? [];
  const set = (i: number, l: Partial<(typeof list)[number]>) =>
    onChange(list.map((x, j) => (j === i ? { ...x, ...l } : x)));
  return (
    <div className="oe-opt wide oe-links">
      {list.map((l, i) => (
        <fieldset key={i} className="oe-group">
          <legend>
            {words(what)} {i + 1}
          </legend>
          <label>
            Title
            <input
              value={l.title}
              onChange={(e) => set(i, { title: e.target.value })}
            />
          </label>
          <label>
            Address
            <input
              value={l.url}
              placeholder="https://… or #dashboard/…?${__url_time_range}"
              onChange={(e) => set(i, { url: e.target.value })}
            />
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={!!l.targetBlank}
              onChange={(e) => set(i, { targetBlank: e.target.checked })}
            />{" "}
            Open in a new tab
          </label>
          <button
            type="button"
            onClick={() => onChange(list.filter((_, j) => j !== i))}
          >
            <Trash2 size={15} aria-hidden="true" /> Remove {what} {i + 1}
          </button>
        </fieldset>
      ))}
      <button
        type="button"
        onClick={() => onChange([...list, { title: "", url: "" }])}
      >
        <Plus size={15} aria-hidden="true" /> Add {what}
      </button>
      <HelpTip as="small" doc="observe">
        Links may use {"${__value.raw}"}, {"${__field.labels.name}"},{" "}
        {"${__url_time_range}"} and the dashboard's variables.
      </HelpTip>{" "}
      <small>Only http, https and relative addresses are allowed.</small>
    </div>
  );
}

const matchers: [string, string][] = [
  ["byName", "Fields with name"],
  ["byRegexp", "Fields with name matching regex"],
  ["byType", "Fields with type"],
  ["byFrameRefID", "Fields returned by query"],
];

const properties: [string, string][] = [
  ["unit", "Unit"],
  ["min", "Min"],
  ["max", "Max"],
  ["decimals", "Decimals"],
  ["displayName", "Display name"],
  ["noValue", "No value"],
  ["color", "Colour scheme"],
  ["thresholds", "Thresholds"],
  ["mappings", "Value mappings"],
  ["links", "Data links"],
  ["custom.hidden", "Hide in table"],
  ["custom.width", "Column width"],
  ["custom.axisPlacement", "Axis placement"],
  ["custom.drawStyle", "Style"],
  ["custom.fillOpacity", "Fill opacity"],
  ["custom.lineWidth", "Line width"],
  ["custom.stacking", "Stacking"],
  ["custom.hideFrom", "Hide in area"],
  ["custom.cellOptions", "Cell type"],
];

function PropertyValue({
  id,
  value,
  onChange,
}: {
  id: string;
  value: any;
  onChange: (v: unknown) => void;
}) {
  switch (id) {
    case "unit":
      return <UnitPicker value={value} onChange={onChange} label="Value" />;
    case "min":
    case "max":
    case "decimals":
    case "custom.width":
    case "custom.fillOpacity":
    case "custom.lineWidth":
      return <NumberOpt label="Value" value={value} onChange={onChange} />;
    case "displayName":
    case "noValue":
      return <TextOpt label="Value" value={value} onChange={onChange} />;
    case "custom.hidden":
      return <CheckOpt label="Hidden" value={value} onChange={onChange} />;
    case "custom.axisPlacement":
      return (
        <SelectOpt
          label="Value"
          value={value ?? "auto"}
          options={enums.axisPlacement}
          onChange={onChange}
        />
      );
    case "custom.drawStyle":
      return (
        <SelectOpt
          label="Value"
          value={value ?? "line"}
          options={enums.drawStyle}
          onChange={onChange}
        />
      );
    case "color":
      return (
        <>
          <SelectOpt
            label="Mode"
            value={value?.mode ?? "fixed"}
            options={colourModes}
            onChange={(v) => onChange({ ...(value ?? {}), mode: v })}
          />
          {(value?.mode ?? "fixed") === "fixed" && (
            <SelectOpt
              label="Colour"
              value={value?.fixedColor ?? "blue"}
              options={colours}
              onChange={(v) =>
                onChange({ ...(value ?? { mode: "fixed" }), fixedColor: v })
              }
            />
          )}
        </>
      );
    case "thresholds":
      return <ThresholdsEditor value={value} onChange={onChange} />;
    case "mappings":
      return <MappingsEditor value={value} onChange={onChange} />;
    case "links":
      return <LinksEditor value={value} onChange={onChange} what="data link" />;
    default:
      return (
        <JsonOpt
          label="Value (JSON)"
          value={value}
          onChange={onChange}
          rows={3}
        />
      );
  }
}

export function OverridesEditor({
  value,
  onChange,
  fieldNames,
}: {
  value: Override[];
  onChange: (o: Override[]) => void;
  fieldNames: string[];
}) {
  if (useSearchHidden()) return null;
  const set = (i: number, o: Override) =>
    onChange(value.map((x, j) => (j === i ? o : x)));
  return (
    <div className="oe-opt wide oe-overrides">
      {value.map((o, i) => (
        <fieldset key={i} className="oe-group">
          <legend>Override {i + 1}</legend>
          <div className="oe-row">
            <label>
              Applies to
              <select
                value={o.matcher.id}
                onChange={(e) =>
                  set(i, { ...o, matcher: { id: e.target.value, options: "" } })
                }
              >
                {matchers.map(([v, w]) => (
                  <option key={v} value={v}>
                    {w}
                  </option>
                ))}
                {!matchers.some(([v]) => v === o.matcher.id) && (
                  <option value={o.matcher.id}>{o.matcher.id}</option>
                )}
              </select>
            </label>
            <label>
              {o.matcher.id === "byType"
                ? "Type"
                : o.matcher.id === "byFrameRefID"
                  ? "Query"
                  : o.matcher.id === "byRegexp"
                    ? "Pattern"
                    : "Field name"}
              {o.matcher.id === "byType" ? (
                <select
                  value={String(o.matcher.options ?? "number")}
                  onChange={(e) =>
                    set(i, {
                      ...o,
                      matcher: { ...o.matcher, options: e.target.value },
                    })
                  }
                >
                  {["number", "string", "time", "boolean", "other"].map((t) => (
                    <option key={t}>{t}</option>
                  ))}
                </select>
              ) : (
                <input
                  list={"oe-fields-" + i}
                  value={
                    typeof o.matcher.options === "string"
                      ? o.matcher.options
                      : JSON.stringify(o.matcher.options ?? "")
                  }
                  onChange={(e) =>
                    set(i, {
                      ...o,
                      matcher: { ...o.matcher, options: e.target.value },
                    })
                  }
                />
              )}
            </label>
            <datalist id={"oe-fields-" + i}>
              {fieldNames.map((f) => (
                <option key={f} value={f} />
              ))}
            </datalist>
          </div>
          {o.properties.map((p, k) => (
            <div key={k} className="oe-property">
              <label>
                Property
                <select
                  value={p.id}
                  onChange={(e) =>
                    set(i, {
                      ...o,
                      properties: o.properties.map((x, j) =>
                        j === k ? { id: e.target.value } : x,
                      ),
                    })
                  }
                >
                  {properties.map(([v, w]) => (
                    <option key={v} value={v}>
                      {w}
                    </option>
                  ))}
                  {!properties.some(([v]) => v === p.id) && (
                    <option value={p.id}>{p.id}</option>
                  )}
                </select>
              </label>
              <PropertyValue
                id={p.id}
                value={p.value}
                onChange={(v) =>
                  set(i, {
                    ...o,
                    properties: o.properties.map((x, j) =>
                      j === k ? { ...x, value: v } : x,
                    ),
                  })
                }
              />
              <button
                type="button"
                onClick={() =>
                  set(i, {
                    ...o,
                    properties: o.properties.filter((_, j) => j !== k),
                  })
                }
              >
                <Trash2 size={15} aria-hidden="true" /> Remove Property
              </button>
            </div>
          ))}
          <div className="oe-row">
            <button
              type="button"
              onClick={() =>
                set(i, { ...o, properties: [...o.properties, { id: "unit" }] })
              }
            >
              <Plus size={15} aria-hidden="true" /> Add Property
            </button>
            <button
              type="button"
              aria-label={`Move override ${i + 1} up`}
              disabled={i === 0}
              onClick={() => onChange(move(value, i, -1))}
            >
              <ArrowUp size={15} aria-hidden="true" /> Up
            </button>
            <button
              type="button"
              aria-label={`Move override ${i + 1} down`}
              disabled={i === value.length - 1}
              onClick={() => onChange(move(value, i, 1))}
            >
              <ArrowDown size={15} aria-hidden="true" /> Down
            </button>
            <button
              type="button"
              onClick={() => onChange(value.filter((_, j) => j !== i))}
            >
              <Trash2 size={15} aria-hidden="true" /> Remove Override
            </button>
          </div>
        </fieldset>
      ))}
      <button
        type="button"
        onClick={() =>
          onChange([
            ...value,
            {
              matcher: { id: "byName", options: fieldNames[0] ?? "" },
              properties: [],
            },
          ])
        }
      >
        <Plus size={15} aria-hidden="true" /> Add Field Override
      </button>
    </div>
  );
}

export function move<T>(list: T[], i: number, by: number): T[] {
  const j = i + by;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

export default function OptionsPane({
  model,
  onChange,
  variables,
  registryId,
  fieldNames,
}: Props) {
  const [search, setSearch] = useState("");
  const [actionList, setActionList] = useState<
    { id: string; name: string }[] | null
  >(null);
  useEffect(() => {
    // Only administrators may list Actions; others type an Action's ID.
    api<{ id: string; name: string }[]>("/api/actions")
      .then((l) =>
        setActionList(
          Array.isArray(l) ? l.map((a) => ({ id: a.id, name: a.name })) : null,
        ),
      )
      .catch(() => setActionList(null));
  }, []);
  const c = model.config;
  const set = (path: string, v: unknown) =>
    onChange({ ...model, config: setPath(c, path, v) });
  const info = panelTypes[registryId];
  const defaults = info?.defaults;
  const fc = (c.fieldConfig ?? { defaults: {}, overrides: [] }) as {
    defaults: FieldConfig;
    overrides: Override[];
  };
  const d = fc.defaults ?? {};
  const setD = (k: string, v: unknown) =>
    set("fieldConfig", {
      ...fc,
      defaults: setPath(d as Record<string, unknown>, k, v),
      overrides: fc.overrides ?? [],
    });
  const isText = model.type === "obs.text";
  const usesFields = ![
    "obs.text",
    "obs.news",
    "obs.dashlist",
    "obs.alertlist",
    "obs.annolist",
    "obs.placeholder",
  ].includes(model.type);
  return (
    <div className="oe-options">
      <label className="oe-search">
        <span className="sr-only">Search options</span>
        <input
          type="search"
          placeholder="Search options"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
      </label>
      <SearchContext.Provider value={search}>
        <Section title="Panel Options">
          <TextOpt
            label="Title"
            value={model.title}
            onChange={(v) => onChange({ ...model, title: v })}
          />
          <TextOpt
            label="Description"
            value={c.description}
            multiline
            onChange={(v) => set("description", v || undefined)}
            hint="Shown from the panel's information button"
          />
          <CheckOpt
            label="Transparent background"
            value={c.transparent}
            onChange={(v) => set("transparent", v || undefined)}
          />
          <Opt label="Panel links" wide>
            {() => (
              <LinksEditor
                value={c.links}
                onChange={(l) => set("links", l.length ? l : undefined)}
                what="panel link"
              />
            )}
          </Opt>
          <SelectOpt
            label="Repeat for each value of"
            value={c.repeat ?? ""}
            options={[
              ["", "Do not repeat"],
              ...variables.map(
                (v) => [v.name, v.label || v.name] as [string, string],
              ),
            ]}
            onChange={(v) => set("repeat", v || undefined)}
            hint="Up to 48 copies"
          />
          {c.repeat && (
            <SelectOpt
              label="Repeat direction"
              value={c.repeatDirection ?? "h"}
              options={[
                ["h", "Side by side"],
                ["v", "One below another"],
              ]}
              onChange={(v) => set("repeatDirection", v)}
            />
          )}
          {c.repeat && (c.repeatDirection ?? "h") === "h" && (
            <NumberOpt
              label="Most per row"
              value={c.maxPerRow}
              min={1}
              max={48}
              step={1}
              onChange={(v) => set("maxPerRow", v)}
            />
          )}
        </Section>
        {isText && (
          <Section title="Text">
            <SelectOpt
              label="Mode"
              value={c.options?.mode ?? "markdown"}
              options={enums.mode}
              onChange={(v) => set("options.mode", v)}
            />
            <TextOpt
              label="Content"
              multiline
              value={c.options?.content ?? ""}
              onChange={(v) => set("options.content", v)}
              hint="Variables are filled in and escaped; HTML is sanitized"
            />
          </Section>
        )}
        {defaults &&
          Object.keys(defaults.options ?? {}).filter((k) => !skipKeys.has(k))
            .length > 0 && (
            <Section title={`${info.name} Options`}>
              <Generic
                value={c.options ?? {}}
                defaults={defaults.options}
                onChange={(p, v) => set("options." + p, v)}
                extra={typeEnums[registryId]}
              />
            </Section>
          )}
        {registryId === "canvas" && (
          <Section title="Canvas Elements" keywords="canvas element text shape">
            <CanvasEditor
              root={c.options?.root ?? {}}
              fieldNames={fieldNames}
              onChange={(r) => set("options.root", r)}
            />
          </Section>
        )}
        {registryId === "custom" && (
          <Section title="Custom Code" keywords="html css script code">
            <CustomCodeEditor options={c.options ?? {}} set={set} />
          </Section>
        )}
        <Section title="Panel Colours" keywords="colour background theme style">
          <PanelStyleEditor style={c.style} onChange={(s) => set("style", s)} />
        </Section>
        <Section title="Action Buttons" keywords="action run button">
          <PanelActionsEditor
            value={c.actions}
            actions={actionList}
            onChange={(a) => set("actions", a)}
          />
        </Section>
        {defaults &&
          Object.keys(defaults.fieldConfig?.defaults?.custom ?? {}).length >
            0 && (
            <Section title="Graph Styles">
              <Generic
                value={(d.custom ?? {}) as Record<string, any>}
                defaults={defaults.fieldConfig.defaults.custom ?? {}}
                onChange={(p, v) => setD("custom." + p, v)}
              />
            </Section>
          )}
        {usesFields && (
          <>
            <Section
              title="Standard Options"
              keywords="unit min max decimals colour"
            >
              <StandardOptions d={d} set={setD} />
            </Section>
            <Section title="Data Links" keywords="links">
              <LinksEditor
                value={d.links}
                onChange={(l) => setD("links", l.length ? l : undefined)}
                what="data link"
              />
            </Section>
            <Section title="Value Mappings" keywords="mappings">
              <MappingsEditor
                value={d.mappings}
                onChange={(m) => setD("mappings", m.length ? m : undefined)}
              />
            </Section>
            <Section title="Thresholds" keywords="steps warning critical">
              <ThresholdsEditor
                value={d.thresholds}
                onChange={(t) => setD("thresholds", t)}
              />
            </Section>
            <Section
              title={`Overrides (${(fc.overrides ?? []).length})`}
              keywords="override field"
            >
              <OverridesEditor
                value={fc.overrides ?? []}
                fieldNames={fieldNames}
                onChange={(o) =>
                  set("fieldConfig", { ...fc, defaults: d, overrides: o })
                }
              />
            </Section>
          </>
        )}
      </SearchContext.Provider>
    </div>
  );
}

export { getPath };
