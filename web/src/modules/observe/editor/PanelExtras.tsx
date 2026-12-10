// Panel editor sections for the canvas elements, custom panel code, the
// panel's own colours and its Action buttons. Elements are placed with
// number fields and moved in the list with buttons: no dragging needed.
import { ArrowDown, ArrowUp, Copy, Plus, Trash2 } from "lucide-react";
import { contrastRatio, paletteNames } from "../lib/palette";
import { canvasKinds, type CanvasElement } from "../panels/Canvas";
import {
  CheckOpt,
  JsonOpt,
  NumberOpt,
  SelectOpt,
  TextOpt,
  useSearchHidden,
  words,
} from "./controls";

const colourChoices: [string, string][] = [
  ["", "Theme default"],
  ["text", "Text colour"],
  ...paletteNames.map((c) => [c, words(c)] as [string, string]),
];

function move<T>(list: T[], i: number, by: number): T[] {
  const j = i + by;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

export function CanvasEditor({
  root,
  onChange,
  fieldNames,
}: {
  root: { elements?: CanvasElement[]; background?: any; border?: any };
  onChange: (root: Record<string, unknown>) => void;
  fieldNames: string[];
}) {
  if (useSearchHidden()) return null;
  const list = root.elements ?? [];
  const setList = (l: CanvasElement[]) => onChange({ ...root, elements: l });
  const set = (i: number, e: CanvasElement) =>
    setList(list.map((x, j) => (j === i ? e : x)));
  return (
    <div className="oe-opt wide oe-canvas">
      <SelectOpt
        label="Canvas background"
        value={root.background?.color?.fixed ?? ""}
        options={colourChoices}
        onChange={(v) =>
          onChange({
            ...root,
            background: v ? { color: { fixed: v } } : undefined,
          })
        }
      />
      {list.map((e, i) => {
        const n = i + 1;
        const p = e.placement ?? {};
        const c = e.config ?? {};
        const place = (k: string, v: number | undefined) =>
          set(i, { ...e, placement: { ...p, [k]: v } });
        return (
          <fieldset key={i} className="oe-group">
            <legend>
              {e.name || `Element ${n}`} (
              {canvasKinds.find(([k]) => k === e.type)?.[1] ?? e.type})
            </legend>
            <div className="oe-row">
              <TextOpt
                label="Name"
                value={e.name}
                onChange={(v) => set(i, { ...e, name: v || undefined })}
              />
              <SelectOpt
                label="Kind"
                value={e.type}
                options={canvasKinds}
                onChange={(v) => set(i, { ...e, type: v })}
              />
            </div>
            <div className="oe-row">
              <NumberOpt
                label="Left"
                value={p.left ?? 0}
                min={0}
                step={1}
                onChange={(v) => place("left", v ?? 0)}
              />
              <NumberOpt
                label="Top"
                value={p.top ?? 0}
                min={0}
                step={1}
                onChange={(v) => place("top", v ?? 0)}
              />
              <NumberOpt
                label="Width"
                value={p.width ?? 260}
                min={8}
                step={1}
                onChange={(v) => place("width", v)}
              />
              <NumberOpt
                label="Height"
                value={p.height ?? 50}
                min={8}
                step={1}
                onChange={(v) => place("height", v)}
              />
            </div>
            {e.type !== "metric-value" && (
              <SelectOpt
                label="Text from"
                value={c.text?.mode ?? "fixed"}
                options={[
                  ["fixed", "Fixed text"],
                  ["field", "A field's last value"],
                ]}
                onChange={(v) =>
                  set(i, {
                    ...e,
                    config: {
                      ...c,
                      text: { ...c.text, mode: v as "fixed" | "field" },
                    },
                  })
                }
              />
            )}
            {e.type === "metric-value" || c.text?.mode === "field" ? (
              <SelectOpt
                label="Field"
                value={c.text?.field ?? ""}
                options={[
                  ["", "First number field"],
                  ...fieldNames.map((f) => [f, f] as [string, string]),
                ]}
                onChange={(v) =>
                  set(i, {
                    ...e,
                    config: {
                      ...c,
                      text: { ...c.text, field: v || undefined },
                    },
                  })
                }
              />
            ) : (
              <TextOpt
                label="Text"
                value={c.text?.fixed}
                onChange={(v) =>
                  set(i, {
                    ...e,
                    config: { ...c, text: { ...c.text, fixed: v } },
                  })
                }
              />
            )}
            <div className="oe-row">
              <SelectOpt
                label="Text colour"
                value={c.color?.fixed ?? ""}
                options={colourChoices}
                onChange={(v) =>
                  set(i, {
                    ...e,
                    config: { ...c, color: v ? { fixed: v } : undefined },
                  })
                }
              />
              <SelectOpt
                label="Background"
                value={e.background?.color?.fixed ?? ""}
                options={colourChoices}
                onChange={(v) =>
                  set(i, {
                    ...e,
                    background: v ? { color: { fixed: v } } : undefined,
                  })
                }
              />
              <NumberOpt
                label="Text size"
                value={c.size}
                min={8}
                max={96}
                step={1}
                onChange={(v) => set(i, { ...e, config: { ...c, size: v } })}
              />
            </div>
            <TextOpt
              label="Link"
              value={e.links?.[0]?.url}
              placeholder="https://… or /d/…"
              hint="Only http, https and relative addresses"
              onChange={(v) =>
                set(i, {
                  ...e,
                  links: v ? [{ title: e.name ?? "", url: v }] : undefined,
                })
              }
            />
            <div className="oe-row">
              <button
                type="button"
                aria-label={`Move element ${n} up`}
                disabled={i === 0}
                onClick={() => setList(move(list, i, -1))}
              >
                <ArrowUp size={15} aria-hidden="true" /> Up
              </button>
              <button
                type="button"
                aria-label={`Move element ${n} down`}
                disabled={i === list.length - 1}
                onClick={() => setList(move(list, i, 1))}
              >
                <ArrowDown size={15} aria-hidden="true" /> Down
              </button>
              <button
                type="button"
                onClick={() =>
                  setList([
                    ...list,
                    {
                      ...e,
                      placement: {
                        ...p,
                        left: (p.left ?? 0) + 10,
                        top: (p.top ?? 0) + 10,
                      },
                    },
                  ])
                }
              >
                <Copy size={15} aria-hidden="true" /> Duplicate
              </button>
              <button
                type="button"
                onClick={() => setList(list.filter((_, j) => j !== i))}
              >
                <Trash2 size={15} aria-hidden="true" /> Remove Element {n}
              </button>
            </div>
          </fieldset>
        );
      })}
      <button
        type="button"
        onClick={() =>
          setList([
            ...list,
            {
              type: "text",
              name: `Element ${list.length + 1}`,
              config: { text: { mode: "fixed", fixed: "Text" } },
              placement: {
                left: 10,
                top: 10 + list.length * 60,
                width: 200,
                height: 50,
              },
            },
          ])
        }
      >
        <Plus size={15} aria-hidden="true" /> Add Element
      </button>
      <small className="help-text">
        The list order is the reading and tab order. Move elements with Up and
        Down.
      </small>
    </div>
  );
}

export function CustomCodeEditor({
  options,
  set,
}: {
  options: Record<string, any>;
  set: (path: string, v: unknown) => void;
}) {
  return (
    <>
      <TextOpt
        label="HTML"
        multiline
        value={options.html}
        onChange={(v) => set("options.html", v)}
      />
      <TextOpt
        label="CSS"
        multiline
        value={options.css}
        onChange={(v) => set("options.css", v)}
      />
      <TextOpt
        label="Script"
        multiline
        value={options.script}
        onChange={(v) => set("options.script", v)}
        hint="Runs in a sandbox with panel.root, panel.frames, panel.onRender and panel.setSummary; it has no network access"
      />
      <JsonOpt
        label="Settings (JSON)"
        value={options.settings ?? {}}
        onChange={(v) => set("options.settings", v)}
        rows={3}
      />
    </>
  );
}

// PanelStyleEditor sets the panel's own background and text colours. When
// both are set, their contrast must reach 4.5:1 in both themes.
export function PanelStyleEditor({
  style,
  onChange,
}: {
  style:
    | {
        background?: string;
        text?: string;
        border?: string;
        backgroundImage?: string;
      }
    | undefined;
  onChange: (s: Record<string, string> | undefined) => void;
}) {
  const s = style ?? {};
  const put = (k: string, v: string) => {
    const next: Record<string, string> = {
      ...(s as Record<string, string>),
      [k]: v,
    };
    if (!v) delete next[k];
    onChange(Object.keys(next).length ? next : undefined);
  };
  const ratio =
    s.background && s.text ? contrastRatio(s.background, s.text) : null;
  return (
    <>
      <SelectOpt
        label="Panel background"
        value={s.background ?? ""}
        options={colourChoices}
        onChange={(v) => put("background", v)}
      />
      <SelectOpt
        label="Panel text"
        value={s.text ?? ""}
        options={colourChoices}
        onChange={(v) => put("text", v)}
      />
      <SelectOpt
        label="Panel border"
        value={s.border ?? ""}
        options={colourChoices}
        onChange={(v) => put("border", v)}
      />
      <CheckOpt
        label="Gradient background"
        value={s.backgroundImage === "gradient"}
        onChange={(v) => put("backgroundImage", v ? "gradient" : "")}
      />
      {ratio !== null && ratio < 4.5 && (
        <p className="oe-warning" role="alert">
          These colours have contrast {ratio.toFixed(1)}:1 in this theme; text
          needs at least 4.5:1. The panel keeps the theme's text colour until
          you change them.
        </p>
      )}
    </>
  );
}

export type PanelAction = {
  title?: string;
  action: string;
  arguments?: Record<string, unknown>;
  target?: string;
};

export function PanelActionsEditor({
  value,
  onChange,
  actions,
}: {
  value: PanelAction[] | undefined;
  onChange: (v: PanelAction[] | undefined) => void;
  actions: { id: string; name: string }[] | null;
}) {
  if (useSearchHidden()) return null;
  const list = value ?? [];
  const set = (i: number, a: PanelAction) =>
    onChange(list.map((x, j) => (j === i ? a : x)));
  return (
    <div className="oe-opt wide">
      {list.map((a, i) => (
        <fieldset key={i} className="oe-group">
          <legend>Action Button {i + 1}</legend>
          <TextOpt
            label="Button label"
            value={a.title}
            onChange={(v) => set(i, { ...a, title: v })}
          />
          {actions ? (
            <SelectOpt
              label="Action"
              value={a.action}
              options={[
                ["", "Choose an Action"],
                ...actions.map((x) => [x.id, x.name] as [string, string]),
              ]}
              onChange={(v) => set(i, { ...a, action: v })}
            />
          ) : (
            <TextOpt
              label="Action ID"
              value={a.action}
              onChange={(v) => set(i, { ...a, action: v })}
            />
          )}
          <TextOpt
            label="Target"
            value={a.target}
            placeholder="${server}"
            hint="Named in the confirmation; variables are filled in"
            onChange={(v) => set(i, { ...a, target: v || undefined })}
          />
          <JsonOpt
            label="Arguments (JSON)"
            value={a.arguments ?? {}}
            rows={3}
            onChange={(v) =>
              set(i, {
                ...a,
                arguments: (v as Record<string, unknown>) ?? undefined,
              })
            }
          />
          <button
            type="button"
            onClick={() =>
              onChange(
                list.filter((_, j) => j !== i).length
                  ? list.filter((_, j) => j !== i)
                  : undefined,
              )
            }
          >
            <Trash2 size={15} aria-hidden="true" /> Remove Action Button {i + 1}
          </button>
        </fieldset>
      ))}
      {list.length < 10 && (
        <button
          type="button"
          onClick={() => onChange([...list, { title: "Run", action: "" }])}
        >
          <Plus size={15} aria-hidden="true" /> Add Action Button
        </button>
      )}
      <small className="help-text">
        Viewers run the Action with their own rights after confirming. Buttons
        never show on public dashboards or snapshots.
      </small>
    </div>
  );
}
