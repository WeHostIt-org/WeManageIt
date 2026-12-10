import { useState } from "react";
import { Field } from "../../components/ui";
import type { Dashboard, QuickRange } from "./model";
import { isValidTime } from "./time";
import {
  contrastRatio,
  cssColour,
  isPaletteName,
  paletteNames,
} from "../observe/lib/palette";
import { customFormat, type CustomUnit } from "../observe/lib/units";

// Look is the dashboard's theming and time shortcuts: its own series
// palette (each colour checked for 3:1 against the panel background),
// custom units (data, no code) and quick ranges.
export function Look({
  draft,
  set,
}: {
  draft: Dashboard;
  set: <K extends keyof Dashboard>(k: K, v: Dashboard[K]) => void;
}) {
  const look = draft.look ?? {};
  const palette = (look.palette as string[] | undefined) ?? [];
  const units = (look.units as CustomUnit[] | undefined) ?? [];
  const ranges = draft.time?.quickRanges ?? [];
  const setLook = (k: string, v: unknown) => {
    const next = { ...look, [k]: v } as Record<string, unknown>;
    if (v === undefined || (Array.isArray(v) && !v.length)) delete next[k];
    set("look", next);
  };
  const setRanges = (v: QuickRange[]) =>
    set("time", {
      ...(draft.time ?? {}),
      quickRanges: v.length ? v : undefined,
    });
  return (
    <div className="dg-settings-list">
      <fieldset className="dg-group">
        <legend>Series Palette</legend>
        <p className="help-text">
          Up to 12 colours used in turn for series without a colour of their
          own. Series are also told apart by dash and marker, never by colour
          alone. Leave empty for the theme's palette.
        </p>
        <PaletteEditor
          value={palette}
          onChange={(v) => setLook("palette", v)}
        />
      </fieldset>
      <fieldset className="dg-group">
        <legend>Custom Units</legend>
        <p className="help-text">
          Choose these in a field's Unit as Custom: name. A unit is a prefix or
          suffix, a scale factor and optional steps such as 1000 k.
        </p>
        <UnitsEditor value={units} onChange={(v) => setLook("units", v)} />
      </fieldset>
      <fieldset className="dg-group">
        <legend>Quick Ranges</legend>
        <p className="help-text">
          Shortcuts shown beside the time picker, such as Today so far: now/d to
          now.
        </p>
        <RangesEditor value={ranges} onChange={setRanges} />
      </fieldset>
    </div>
  );
}

const panelBackground = "var(--panel)";

// paletteProblem says why a colour cannot be read on the panel, if so.
export function paletteProblem(c: string, ratio: number): string {
  if (!isPaletteName(c) && !/^#[0-9a-fA-F]{6}$/.test(c))
    return "Use a palette name or #rrggbb.";
  if (Number.isFinite(ratio) && ratio < 3)
    return `Contrast ${ratio.toFixed(1)}:1 against the panel; at least 3:1 is needed.`;
  return "";
}

function PaletteEditor({
  value,
  onChange,
}: {
  value: string[];
  onChange: (v: string[]) => void;
}) {
  const [add, setAdd] = useState("");
  return (
    <>
      <ul className="dg-palette-list">
        {value.map((c, i) => {
          const ratio = contrastRatio(cssColour(c), panelBackground);
          const problem = paletteProblem(c, ratio);
          return (
            <li key={i}>
              <span
                className="dg-swatch"
                aria-hidden="true"
                style={{ background: cssColour(c) }}
              />
              <span>
                {i + 1}. {c}
              </span>
              {problem && (
                <span className="inline-error" role="status">
                  {problem}
                </span>
              )}
              <button
                type="button"
                aria-label={`Remove colour ${i + 1}`}
                onClick={() => onChange(value.filter((_, j) => j !== i))}
              >
                Remove
              </button>
            </li>
          );
        })}
      </ul>
      {value.length < 12 && (
        <div className="dg-inline-add">
          <Field
            label="Colour"
            hint={`A name (${paletteNames.join(", ")}) or #rrggbb`}
          >
            <input
              value={add}
              list="dg-palette-names"
              onChange={(e) => setAdd(e.target.value.trim())}
            />
          </Field>
          <datalist id="dg-palette-names">
            {paletteNames.map((n) => (
              <option key={n} value={n} />
            ))}
          </datalist>
          <button
            type="button"
            disabled={!add || !!paletteProblem(add, NaN)}
            onClick={() => {
              onChange([...value, add]);
              setAdd("");
            }}
          >
            Add Colour
          </button>
        </div>
      )}
    </>
  );
}

function UnitsEditor({
  value,
  onChange,
}: {
  value: CustomUnit[];
  onChange: (v: CustomUnit[]) => void;
}) {
  const setUnit = (i: number, u: Partial<CustomUnit>) =>
    onChange(value.map((x, j) => (j === i ? { ...x, ...u } : x)));
  return (
    <>
      {value.map((u, i) => {
        const sample = customFormat(u)(1234.5);
        return (
          <div key={i} className="dg-form-grid dg-unit-row">
            <Field label="ID" hint="Lower case, digits, - and _">
              <input
                value={u.id}
                pattern="[a-z][a-z0-9_\-]{0,31}"
                onChange={(e) => setUnit(i, { id: e.target.value })}
              />
            </Field>
            <Field label="Name">
              <input
                value={u.name ?? ""}
                maxLength={60}
                onChange={(e) => setUnit(i, { name: e.target.value })}
              />
            </Field>
            <Field label="Prefix">
              <input
                value={u.prefix ?? ""}
                maxLength={12}
                onChange={(e) => setUnit(i, { prefix: e.target.value })}
              />
            </Field>
            <Field label="Suffix">
              <input
                value={u.suffix ?? ""}
                maxLength={12}
                onChange={(e) => setUnit(i, { suffix: e.target.value })}
              />
            </Field>
            <Field label="Scale Factor">
              <input
                type="number"
                step="any"
                value={u.factor ?? ""}
                onChange={(e) =>
                  setUnit(i, {
                    factor: e.target.value ? Number(e.target.value) : undefined,
                  })
                }
              />
            </Field>
            <Field label="Steps" hint="Such as 1000 k, 1000000 M">
              <input
                value={(u.steps ?? [])
                  .map((s) => `${s.factor} ${s.symbol}`)
                  .join(", ")}
                onChange={(e) =>
                  setUnit(i, {
                    steps: e.target.value
                      .split(",")
                      .map((s) => s.trim().split(/\s+/))
                      .filter((p) => p.length === 2 && Number(p[0]) > 0)
                      .slice(0, 10)
                      .map(([f, symbol]) => ({ factor: Number(f), symbol })),
                  })
                }
              />
            </Field>
            <p className="help-text">
              1234.5 shows as {sample.prefix ?? ""}
              {sample.text}
              {sample.suffix ?? ""}
            </p>
            <button
              type="button"
              aria-label={`Remove unit ${u.name || u.id}`}
              onClick={() => onChange(value.filter((_, j) => j !== i))}
            >
              Remove
            </button>
          </div>
        );
      })}
      {value.length < 50 && (
        <button
          type="button"
          onClick={() =>
            onChange([...value, { id: `unit${value.length + 1}`, name: "" }])
          }
        >
          Add Unit
        </button>
      )}
    </>
  );
}

function RangesEditor({
  value,
  onChange,
}: {
  value: QuickRange[];
  onChange: (v: QuickRange[]) => void;
}) {
  const setRange = (i: number, r: Partial<QuickRange>) =>
    onChange(value.map((x, j) => (j === i ? { ...x, ...r } : x)));
  return (
    <>
      {value.map((r, i) => (
        <div key={i} className="dg-form-grid">
          <Field label="Display">
            <input
              value={r.display}
              maxLength={60}
              onChange={(e) => setRange(i, { display: e.target.value })}
            />
          </Field>
          <Field label="From" error={isValidTime(r.from) ? "" : "Not a time"}>
            <input
              value={r.from}
              onChange={(e) => setRange(i, { from: e.target.value })}
            />
          </Field>
          <Field label="To" error={isValidTime(r.to) ? "" : "Not a time"}>
            <input
              value={r.to}
              onChange={(e) => setRange(i, { to: e.target.value })}
            />
          </Field>
          <button
            type="button"
            aria-label={`Remove quick range ${r.display || i + 1}`}
            onClick={() => onChange(value.filter((_, j) => j !== i))}
          >
            Remove
          </button>
        </div>
      ))}
      {value.length < 30 && (
        <button
          type="button"
          onClick={() =>
            onChange([...value, { display: "", from: "now/d", to: "now" }])
          }
        >
          Add Quick Range
        </button>
      )}
    </>
  );
}
