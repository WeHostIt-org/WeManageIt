import { useId, useState } from "react";
import { Copy, Trash2 } from "lucide-react";
import { Field } from "../../../components/ui";
import { tabKeys } from "../../../components/workspace";
import {
  customPrefix,
  nameProblem,
  place,
  rename,
  specs,
  type Component,
  type Definition,
  type Json,
  type PropSpec,
} from "../../../../../internal/appbuild/visual/engine";
import { JsonInput, Steps, ValueField } from "./Fields";
import type { Errors, Own, Snapshot } from "./model";

export const typeName = (type: string) =>
  specs.get(type)?.name ?? type.replace(customPrefix, "");

// ownSpec describes a component of the app's own as the built-in ones are.
const ownSpec = (type: string, own: Own[]) => {
  const c = own.find((o) => customPrefix + o.name === type);
  if (!c) return undefined;
  return {
    props: Object.entries(c.inputs).map(([name, kind]): PropSpec => ({
      name,
      label: name,
      kind: [
        "bool",
        "number",
        "data",
        "options",
        "lines",
        "columns",
        "multiline",
      ].includes(kind)
        ? kind
        : "text",
    })),
    events: c.events.map((e) => [e, e]),
  };
};

// NameInput renames something: the new name is taken when it is left.
export function NameInput({
  def,
  id,
  onRename,
}: {
  def: Definition;
  id: string;
  onRename: (to: string) => void;
}) {
  const [draft, setDraft] = useState<string | null>(null);
  const problem = draft === null ? "" : nameProblem(def, draft, id);
  const take = () => {
    if (draft !== null && !problem && draft !== id) onRename(draft);
    setDraft(null);
  };
  return (
    <span className="va-name">
      <input
        aria-label="Name"
        spellCheck={false}
        value={draft ?? id}
        aria-invalid={!!problem || undefined}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={take}
        onKeyDown={(e) => {
          if (e.key === "Enter") take();
          if (e.key === "Escape") setDraft(null);
        }}
      />
      {problem && <small className="va-problem">{problem}</small>}
    </span>
  );
}

const styles: [string, string, string, string[][]?][] = [
  ["background", "Background", "#ffffff or var(--surface)"],
  ["color", "Text Color", "#16181d"],
  ["borderColor", "Border Color", "#d9dde4"],
  ["borderWidth", "Border Width", "1"],
  ["radius", "Corner Radius", "8"],
  ["padding", "Padding", "14"],
  ["fontSize", "Text Size", "15"],
  [
    "fontWeight",
    "Text Weight",
    "",
    [
      ["", "As It Is"],
      ["400", "Regular"],
      ["500", "Medium"],
      ["600", "Semibold"],
      ["700", "Bold"],
    ],
  ],
  [
    "align",
    "Text Alignment",
    "",
    [
      ["", "As It Is"],
      ["left", "Left"],
      ["center", "Center"],
      ["right", "Right"],
    ],
  ],
  ["shadow", "Shadow", "0 4px 14px rgb(0 0 0 / 14%)"],
];

const parts = [
  ["settings", "Settings"],
  ["events", "Events"],
  ["style", "Style"],
] as const;

export function Inspector({
  def,
  selected,
  own,
  snapshot,
  errors,
  onChange,
  onSelect,
  onDuplicate,
  onRemove,
}: {
  def: Definition;
  selected: string;
  own: Own[];
  snapshot: Snapshot;
  errors: Errors;
  // key groups edits of one field into one step of Undo.
  onChange: (def: Definition, key?: string, selected?: string) => void;
  onSelect: (id: string) => void;
  onDuplicate: (id: string) => void;
  onRemove: (id: string) => void;
}) {
  const [part, setPart] = useState<(typeof parts)[number][0]>("settings");
  const panel = useId();
  const c = def.components.find((c) => c.id === selected);
  if (!c) return <Outline def={def} onSelect={onSelect} onChange={onChange} />;
  const spec = specs.get(c.type) ?? ownSpec(c.type, own);
  const names = { def, snapshot, except: c.id };
  const patch = (p: Partial<Component>, key: string) =>
    onChange(
      {
        ...def,
        components: def.components.map((o) =>
          o.id === c.id ? { ...o, ...p } : o,
        ),
      },
      `${c.id}.${key}`,
    );
  const move = (to: Partial<Component>) =>
    onChange(
      { ...def, components: place(def.components, c.id, to) },
      c.id + ".place",
    );
  const shown = parts.filter(([p]) => p !== "events" || spec?.events?.length);
  const at = shown.some(([p]) => p === part) ? part : "settings";
  return (
    <div className="va-inspector">
      <header className="va-head">
        <NameInput
          key={c.id}
          def={def}
          id={c.id}
          onRename={(to) => onChange(rename(def, c.id, to), undefined, to)}
        />
        <button
          type="button"
          className="va-icon"
          aria-label="Duplicate"
          title="Duplicate"
          onClick={() => onDuplicate(c.id)}
        >
          <Copy size={16} aria-hidden="true" />
        </button>
        <button
          type="button"
          className="va-icon"
          aria-label="Delete Component"
          title="Delete"
          onClick={() => onRemove(c.id)}
        >
          <Trash2 size={16} aria-hidden="true" />
        </button>
      </header>
      <p className="va-type">{typeName(c.type)}</p>
      <div className="va-tabs" role="tablist" aria-label="Component">
        {shown.map(([p, l]) => (
          <button
            key={p}
            type="button"
            role="tab"
            aria-selected={at === p}
            aria-controls={panel}
            tabIndex={at === p ? 0 : -1}
            onKeyDown={tabKeys}
            onClick={() => setPart(p)}
          >
            {l}
          </button>
        ))}
      </div>
      <div className="va-fields" role="tabpanel" id={panel} key={c.id + at}>
        {at === "settings" && (
          <>
            {!spec && (
              <p className="va-problem">
                This app has no component named {typeName(c.type)} any more.
              </p>
            )}
            {(spec?.props ?? []).map((p) => (
              <ValueField
                key={p.name}
                spec={{ ...p, hint: p.hint?.replaceAll("{id}", c.id) }}
                value={c.props?.[p.name]}
                error={errors[c.id]?.[p.name]}
                names={names}
                onChange={(v) => {
                  const props = { ...c.props };
                  if (v === undefined) delete props[p.name];
                  else props[p.name] = v;
                  patch({ props }, p.name);
                }}
              />
            ))}
            {c.type !== "dialog" && (
              <ValueField
                spec={{
                  label: "Shown When",
                  kind: "text",
                  hint: c.shown ? undefined : "Empty: always.",
                }}
                value={{ expr: c.shown ?? "" }}
                names={names}
                onChange={(v) =>
                  patch(
                    {
                      shown:
                        v && typeof v === "object" && "expr" in v
                          ? String(v.expr) || undefined
                          : undefined,
                    },
                    "shown",
                  )
                }
              />
            )}
            <fieldset className="va-place">
              <legend>Place and Size</legend>
              {(c.type === "dialog"
                ? ([["h", "Rows"]] as const)
                : ([
                    ["x", "Column"],
                    ["y", "Row"],
                    ["w", "Columns Wide"],
                    ["h", "Rows High"],
                  ] as const)
              ).map(([k, l]) => (
                <Field key={k} label={l}>
                  <input
                    type="number"
                    min={k === "x" || k === "y" ? 0 : 1}
                    max={k === "w" ? 12 : k === "x" ? 11 : undefined}
                    value={c[k]}
                    onChange={(e) =>
                      e.target.value !== "" &&
                      move({ [k]: Number(e.target.value) })
                    }
                  />
                </Field>
              ))}
            </fieldset>
          </>
        )}
        {at === "events" &&
          (spec?.events ?? []).map(([event, label]) => (
            <Steps
              key={event}
              label={`When ${label[0].toLowerCase()}${label.slice(1)}`}
              value={c.events?.[event]}
              names={names}
              onChange={(steps) => {
                const events = { ...c.events, [event]: steps };
                if (!steps.length) delete events[event];
                patch({ events }, "events." + event);
              }}
            />
          ))}
        {at === "style" && (
          <>
            {styles.map(([k, l, hint, options]) => {
              const set = (v: string) => {
                const style = { ...c.style, [k]: v };
                if (!v) delete style[k];
                patch({ style }, "style." + k);
              };
              return (
                <Field key={k} label={l}>
                  {options ? (
                    <select
                      value={c.style?.[k] ?? ""}
                      onChange={(e) => set(e.target.value)}
                    >
                      {options.map(([v, t]) => (
                        <option key={v} value={v}>
                          {t}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <input
                      value={c.style?.[k] ?? ""}
                      placeholder={hint}
                      spellCheck={false}
                      onChange={(e) => set(e.target.value)}
                    />
                  )}
                </Field>
              );
            })}
            <Field
              label="CSS for This Component"
              keepHint
              hint="It applies inside the component; & is the component itself."
            >
              <textarea
                className="mono"
                rows={6}
                spellCheck={false}
                value={c.css ?? ""}
                placeholder="td { font-weight: 600; }"
                onChange={(e) =>
                  patch({ css: e.target.value || undefined }, "css")
                }
              />
            </Field>
          </>
        )}
      </div>
    </div>
  );
}

// Outline lists what is on the page, while nothing is chosen.
function Outline({
  def,
  onSelect,
  onChange,
}: {
  def: Definition;
  onSelect: (id: string) => void;
  onChange: (def: Definition, key?: string) => void;
}) {
  const inside = (parent: string, depth: number): [Component, number][] =>
    def.components
      .filter((c) => (c.parent ?? "") === parent)
      .sort((a, b) => (a.slot ?? 0) - (b.slot ?? 0) || a.y - b.y || a.x - b.x)
      .flatMap((c) => [
        [c, depth] as [Component, number],
        ...inside(c.id, depth + 1),
      ]);
  return (
    <div className="va-inspector">
      <header className="va-head">
        <h3>Page</h3>
      </header>
      <div className="va-fields">
        <Field label="Colors">
          <select
            value={def.theme ?? "light"}
            onChange={(e) => onChange({ ...def, theme: e.target.value })}
          >
            <option value="light">Light</option>
            <option value="dark">Dark</option>
            <option value="auto">As the Device Is Set</option>
          </select>
        </Field>
        {def.components.length === 0 ? (
          <p className="muted">
            Drag a component onto the page, or choose one to add it.
          </p>
        ) : (
          <ul className="va-outline" aria-label="Components on the page">
            {inside("", 0).map(([c, depth]) => (
              <li key={c.id} style={{ paddingInlineStart: depth * 16 }}>
                <button type="button" onClick={() => onSelect(c.id)}>
                  {c.id}
                  <small>{typeName(c.type)}</small>
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}

const leaf = (v: unknown) =>
  v === "undefined"
    ? "not set"
    : typeof v === "string"
      ? JSON.stringify(v)
      : String(v);

function Tree({ name, value }: { name: string; value: unknown }) {
  if (!value || typeof value !== "object")
    return (
      <li>
        <b>{name}</b> <span>{leaf(value)}</span>
      </li>
    );
  const entries = Object.entries(value);
  if (!entries.length)
    return (
      <li>
        <b>{name}</b> <span>{Array.isArray(value) ? "[]" : "{}"}</span>
      </li>
    );
  return (
    <li>
      <details>
        <summary>
          <b>{name}</b>{" "}
          <span>
            {Array.isArray(value)
              ? `${entries.length} ${entries.length === 1 ? "item" : "items"}`
              : ""}
          </span>
        </summary>
        <ul>
          {entries.map(([k, v]) => (
            <Tree key={k} name={k} value={v} />
          ))}
        </ul>
      </details>
    </li>
  );
}

// StatePanel shows everything formulas can read, as it is now, and edits
// the state the app starts with.
export function StatePanel({
  def,
  snapshot,
  onChange,
}: {
  def: Definition;
  snapshot: Snapshot;
  onChange: (def: Definition, key?: string) => void;
}) {
  const [name, setName] = useState("");
  const [find, setFind] = useState("");
  const add = () => {
    const key = name.trim();
    if (!key || key in def.state) return;
    onChange({ ...def, state: { ...def.state, [key]: "" } });
    setName("");
  };
  const groups: [string, string[]][] = [
    ["Components", def.components.map((c) => c.id)],
    ["Queries", def.queries.map((q) => q.id)],
    ["The Page", ["state", "user", "workspace", "url"]],
  ];
  const word = find.trim().toLowerCase();
  return (
    <div className="va-inspector">
      <div className="va-fields">
        <input
          type="search"
          aria-label="Find a Name"
          placeholder="Find a name"
          value={find}
          onChange={(e) => setFind(e.target.value)}
        />
        {groups.map(([title, ids]) => {
          const list = ids.filter(
            (id) => id in snapshot && id.toLowerCase().includes(word),
          );
          return (
            list.length > 0 && (
              <section key={title} aria-label={title}>
                <h4>{title}</h4>
                <ul className="va-tree">
                  {list.map((id) => (
                    <Tree key={id} name={id} value={snapshot[id]} />
                  ))}
                </ul>
              </section>
            )
          );
        })}
        <section aria-label="State at the Start">
          <h4>State at the Start</h4>
          <p className="muted small">
            Values of your own, which steps and code change as state.name.
          </p>
          {Object.entries(def.state).map(([k, v]) => (
            <div key={k} className="va-value">
              <span className="va-label">{k}</span>
              <span className="va-row">
                <span className="va-grow">
                  <JsonInput
                    label={"Start value of " + k}
                    rows={v && typeof v === "object" ? 4 : 1}
                    value={v}
                    onChange={(x) =>
                      onChange(
                        {
                          ...def,
                          state: { ...def.state, [k]: (x ?? null) as Json },
                        },
                        "state." + k,
                      )
                    }
                  />
                </span>
                <button
                  type="button"
                  className="va-icon"
                  aria-label={"Remove " + k}
                  onClick={() => {
                    const { [k]: _gone, ...rest } = def.state;
                    onChange({ ...def, state: rest });
                  }}
                >
                  <Trash2 size={15} aria-hidden="true" />
                </button>
              </span>
            </div>
          ))}
          <span className="va-row">
            <input
              aria-label="Name of a new state value"
              placeholder="Name"
              spellCheck={false}
              value={name}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && add()}
            />
            <button type="button" disabled={!name.trim()} onClick={add}>
              Add State
            </button>
          </span>
        </section>
      </div>
    </div>
  );
}
