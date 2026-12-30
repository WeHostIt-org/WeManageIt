import { useId, useRef, useState } from "react";
import { ArrowDown, ArrowUp, Link2, Plus, Trash2 } from "lucide-react";
import { Field } from "../../../components/ui";
import {
  isExpr,
  type Definition,
  type Json,
  type PropSpec,
  type Step,
  type Value,
} from "../../../../../internal/appbuild/visual/engine";
import {
  follows,
  matching,
  newStep,
  stepNames,
  suggestions,
  typing,
  type Snapshot,
} from "./model";

export type Names = { def: Definition; snapshot: Snapshot; except?: string };

// FormulaInput takes a formula and offers the names it can use.
export function FormulaInput({
  label,
  value,
  onChange,
  names,
  placeholder,
  invalid,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  names: Names;
  placeholder?: string;
  invalid?: boolean;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false),
    [active, setActive] = useState(-1);
  const list = open
    ? matching(suggestions(names.def, names.snapshot, names.except), value)
    : [];
  const take = (name: string) => {
    const word = typing(value);
    onChange(value.slice(0, value.length - word.length) + name);
    setOpen(false);
    setActive(-1);
    input.current?.focus();
  };
  return (
    <span className="va-formula">
      <input
        ref={input}
        className="mono"
        role="combobox"
        aria-label={label}
        aria-expanded={list.length > 0}
        aria-controls={id}
        aria-autocomplete="list"
        aria-activedescendant={active >= 0 ? `${id}-${active}` : undefined}
        aria-invalid={invalid || undefined}
        value={value}
        placeholder={placeholder}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => {
          onChange(e.target.value);
          setOpen(true);
          setActive(-1);
        }}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            if (!open) return setOpen(true);
            if (!list.length) return;
            e.preventDefault();
            const by = e.key === "ArrowDown" ? 1 : -1;
            setActive((n) => (n + by + list.length) % list.length);
          } else if (e.key === "Enter" && active >= 0 && list[active]) {
            e.preventDefault();
            take(list[active]);
          } else if (e.key === "Escape" && list.length) {
            e.stopPropagation();
            setOpen(false);
          }
        }}
      />
      {list.length > 0 && (
        <span
          className="va-names"
          role="listbox"
          id={id}
          aria-label="Names to use"
        >
          {list.map((n, i) => (
            <span
              key={n}
              id={`${id}-${i}`}
              role="option"
              aria-selected={i === active}
              onPointerDown={(e) => {
                e.preventDefault();
                take(n);
              }}
            >
              {n}
            </span>
          ))}
        </span>
      )}
    </span>
  );
}

const text = (v: unknown) =>
  v === undefined || v === null
    ? ""
    : typeof v === "string"
      ? v
      : JSON.stringify(v);

// JsonInput takes a list or an object as JSON, and keeps what is typed
// until it can be read.
export function JsonInput({
  label,
  value,
  onChange,
  rows = 4,
  placeholder,
}: {
  label: string;
  value: unknown;
  onChange: (v: Json | undefined) => void;
  rows?: number;
  placeholder?: string;
}) {
  const shown = value === undefined ? "" : JSON.stringify(value, null, 1);
  const [draft, setDraft] = useState<string | null>(null),
    [error, setError] = useState("");
  return (
    <>
      <textarea
        className="mono"
        aria-label={label}
        aria-invalid={!!error || undefined}
        rows={rows}
        spellCheck={false}
        placeholder={placeholder}
        value={draft ?? shown}
        onChange={(e) => {
          setDraft(e.target.value);
          try {
            onChange(
              e.target.value.trim() ? JSON.parse(e.target.value) : undefined,
            );
            setError("");
          } catch {
            setError("This is not valid JSON yet");
          }
        }}
        onBlur={() => {
          if (!error) setDraft(null);
        }}
      />
      {error && <small className="va-problem">{error}</small>}
    </>
  );
}

const optionLines = (v: unknown) =>
  Array.isArray(v)
    ? v
        .map((o) =>
          Array.isArray(o)
            ? `${o[0]} = ${o[1]}`
            : o && typeof o === "object"
              ? `${(o as { value: unknown }).value} = ${(o as { label?: unknown }).label ?? (o as { value: unknown }).value}`
              : String(o),
        )
        .join("\n")
    : "";

// ValueField edits one value: typed in, or a formula the link button turns
// it into.
export function ValueField({
  spec,
  value,
  onChange,
  names,
  error,
}: {
  spec: Pick<PropSpec, "label" | "kind" | "hint" | "options" | "default">;
  value: Value | undefined;
  onChange: (v: Value | undefined) => void;
  names: Names;
  error?: string;
}) {
  const bound = isExpr(value);
  const kind = spec.kind;
  const [lines, setLines] = useState<string | null>(null);
  const plain = bound ? undefined : (value ?? spec.default);
  const label = spec.label;
  const control = bound ? (
    <FormulaInput
      label={label}
      value={value.expr}
      onChange={(expr) => onChange({ expr })}
      names={names}
      placeholder="getOrders.result"
      invalid={!!error}
    />
  ) : kind === "bool" ? null : kind === "choice" ? (
    <select
      aria-label={label}
      value={text(plain)}
      onChange={(e) => onChange(e.target.value)}
    >
      {(spec.options ?? []).map(([v, l]) => (
        <option key={v} value={v}>
          {l}
        </option>
      ))}
    </select>
  ) : kind === "multiline" ? (
    <textarea
      aria-label={label}
      rows={3}
      value={text(plain)}
      onChange={(e) => onChange(e.target.value)}
    />
  ) : kind === "number" ? (
    <input
      type="number"
      aria-label={label}
      value={text(plain)}
      onChange={(e) =>
        onChange(e.target.value === "" ? undefined : Number(e.target.value))
      }
    />
  ) : kind === "data" ? (
    <JsonInput
      label={label}
      value={value}
      onChange={onChange}
      placeholder='[{ "name": "Fern Studio" }]'
    />
  ) : kind === "options" || kind === "lines" ? (
    <textarea
      aria-label={label}
      rows={3}
      value={
        lines ??
        (kind === "options"
          ? optionLines(plain)
          : Array.isArray(plain)
            ? plain.join("\n")
            : "")
      }
      placeholder={kind === "options" ? "open = Open" : undefined}
      onChange={(e) => {
        setLines(e.target.value);
        const rows = e.target.value
          .split("\n")
          .map((l) => l.trim())
          .filter(Boolean);
        onChange(
          kind === "lines"
            ? rows
            : rows.map((l) => {
                const at = l.indexOf("=");
                return at < 0
                  ? l
                  : {
                      value: l.slice(0, at).trim(),
                      label: l.slice(at + 1).trim(),
                    };
              }),
        );
      }}
      onBlur={() => setLines(null)}
    />
  ) : kind === "columns" ? (
    <input
      aria-label={label}
      value={lines ?? (Array.isArray(plain) ? plain.join(", ") : text(plain))}
      onChange={(e) => {
        setLines(e.target.value);
        onChange(
          e.target.value
            .split(",")
            .map((x) => x.trim())
            .filter(Boolean),
        );
      }}
      onBlur={() => setLines(null)}
    />
  ) : (
    <input
      aria-label={label}
      value={text(plain)}
      onChange={(e) => onChange(e.target.value)}
    />
  );
  const said = error || (bound ? follows(names.def, value) : "") || spec.hint;
  const id = useId();
  return (
    <div className="va-value" role="group" aria-label={label}>
      {control && <span className="va-label">{label}</span>}
      <span className="va-row">
        {control ?? (
          <label className="check">
            <input
              type="checkbox"
              checked={!!plain}
              aria-describedby={said ? id : undefined}
              onChange={(e) => onChange(e.target.checked)}
            />
            {label}
          </label>
        )}
        <button
          type="button"
          className="va-icon"
          aria-pressed={bound}
          aria-label={bound ? `Type ${label} In` : `Use a Formula for ${label}`}
          title={bound ? "Type It In" : "Use a Formula"}
          onClick={() =>
            onChange(
              bound
                ? undefined
                : {
                    expr:
                      typeof value === "string" && value
                        ? JSON.stringify(value)
                        : value !== undefined && typeof value !== "string"
                          ? JSON.stringify(value)
                          : "",
                  },
            )
          }
        >
          <Link2 size={16} aria-hidden="true" />
        </button>
      </span>
      {said && (
        <small id={id} className={error ? "va-problem" : undefined}>
          {said}
        </small>
      )}
    </div>
  );
}

// Pairs edits named values, such as an address's.
function Pairs({
  value,
  onChange,
  names,
}: {
  value: Record<string, Value>;
  onChange: (v: Record<string, Value>) => void;
  names: Names;
}) {
  const [name, setName] = useState("");
  const add = () => {
    const key = name.trim();
    if (!key || key in value) return;
    onChange({ ...value, [key]: { expr: "" } });
    setName("");
  };
  return (
    <>
      {Object.entries(value).map(([k, v]) => (
        <div key={k} className="va-pair">
          <ValueField
            spec={{ label: k, kind: "text" }}
            value={v}
            onChange={(x) => onChange({ ...value, [k]: x ?? "" })}
            names={names}
          />
          <button
            type="button"
            className="va-icon"
            aria-label={"Remove " + k}
            onClick={() => {
              const { [k]: _gone, ...rest } = value;
              onChange(rest);
            }}
          >
            <Trash2 size={15} aria-hidden="true" />
          </button>
        </div>
      ))}
      <span className="va-row">
        <input
          aria-label="New name"
          placeholder="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            e.preventDefault();
            add();
          }}
        />
        <button type="button" disabled={!name.trim()} onClick={add}>
          Add
        </button>
      </span>
    </>
  );
}
export { Pairs };

// Steps edits what happens after an event, in order.
export function Steps({
  label,
  value = [],
  onChange,
  names,
}: {
  label: string;
  value?: Step[];
  onChange: (v: Step[]) => void;
  names: Names;
}) {
  const def = names.def;
  const set = (i: number, s: Step) =>
    onChange(value.map((x, j) => (j === i ? s : x)));
  const swap = (i: number, by: number) => {
    const next = [...value];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    onChange(next);
  };
  return (
    <section className="va-steps" aria-label={label}>
      <h4>{label}</h4>
      {value.map((s, i) => (
        <div
          key={i}
          className="va-step"
          role="group"
          aria-label={`Step ${i + 1}`}
        >
          <span className="va-row">
            <select
              aria-label="What it does"
              value={s.do}
              onChange={(e) =>
                set(i, newStep(e.target.value as Step["do"], def))
              }
            >
              {stepNames.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
            {i > 0 && (
              <button
                type="button"
                className="va-icon"
                aria-label="Move Up"
                onClick={() => swap(i, -1)}
              >
                <ArrowUp size={15} aria-hidden="true" />
              </button>
            )}
            {i < value.length - 1 && (
              <button
                type="button"
                className="va-icon"
                aria-label="Move Down"
                onClick={() => swap(i, 1)}
              >
                <ArrowDown size={15} aria-hidden="true" />
              </button>
            )}
            <button
              type="button"
              className="va-icon"
              aria-label="Remove Step"
              onClick={() => onChange(value.filter((_, j) => j !== i))}
            >
              <Trash2 size={15} aria-hidden="true" />
            </button>
          </span>
          {s.do === "run" && (
            <select
              aria-label="Query"
              value={s.query}
              onChange={(e) => set(i, { ...s, query: e.target.value })}
            >
              {!def.queries.some((q) => q.id === s.query) && (
                <option value={s.query}>{s.query || "Choose a query"}</option>
              )}
              {def.queries.map((q) => (
                <option key={q.id}>{q.id}</option>
              ))}
            </select>
          )}
          {(s.do === "open" || s.do === "close") && (
            <select
              aria-label="Dialog"
              value={s.dialog}
              onChange={(e) => set(i, { ...s, dialog: e.target.value })}
            >
              {!def.components.some((c) => c.id === s.dialog) && (
                <option value={s.dialog}>
                  {s.dialog || "Add a Dialog first"}
                </option>
              )}
              {def.components
                .filter((c) => c.type === "dialog")
                .map((c) => (
                  <option key={c.id}>{c.id}</option>
                ))}
            </select>
          )}
          {s.do === "state" && (
            <>
              <Field label="State">
                <input
                  value={s.name}
                  spellCheck={false}
                  onChange={(e) => set(i, { ...s, name: e.target.value })}
                />
              </Field>
              <ValueField
                spec={{ label: "Value", kind: "text" }}
                value={s.value}
                onChange={(v) => set(i, { ...s, value: v ?? "" })}
                names={names}
              />
            </>
          )}
          {s.do === "message" && (
            <>
              <ValueField
                spec={{ label: "Message", kind: "text" }}
                value={s.text}
                onChange={(v) => set(i, { ...s, text: v ?? "" })}
                names={names}
              />
              <select
                aria-label="Tone"
                value={s.tone ?? "neutral"}
                onChange={(e) => set(i, { ...s, tone: e.target.value })}
              >
                <option value="good">Success</option>
                <option value="neutral">Information</option>
                <option value="bad">Problem</option>
              </select>
            </>
          )}
          {s.do === "link" && (
            <ValueField
              spec={{ label: "Address", kind: "text" }}
              value={s.href}
              onChange={(v) => set(i, { ...s, href: v ?? "" })}
              names={names}
            />
          )}
          {s.do === "url" && (
            <Pairs
              value={s.query}
              onChange={(query) => set(i, { ...s, query })}
              names={names}
            />
          )}
          {s.do === "code" && (
            <textarea
              className="mono"
              aria-label="Code"
              rows={5}
              spellCheck={false}
              value={s.code}
              placeholder="state.count = state.count + 1"
              onChange={(e) => set(i, { ...s, code: e.target.value })}
            />
          )}
        </div>
      ))}
      <button
        type="button"
        onClick={() =>
          onChange([
            ...value,
            newStep(def.queries.length ? "run" : "message", def),
          ])
        }
      >
        <Plus size={15} aria-hidden="true" /> Add Step
      </button>
    </section>
  );
}
