// Inputs for a plugin's manifest fields: its setup panel, the questions an
// action asks, a form's fields and a table's filters. API 5 adds selects
// taking several values, repeatable groups of fields (lists), code, files
// and fields shown only while others have some values (when).
import {
  createContext,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import { FileText, Plus, Search, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { bytes } from "../../components/workspace";
import type { Field } from "./types";
import { isReference, ReferenceButton } from "../connections/SecretReference";
import { HelpTip } from "../../components/HelpTip";

// FileValue is a chosen file as a handler receives it (API 5).
export type FileValue = {
  name: string;
  type: string;
  size: number;
  base64: string;
};
// A field's value while it is edited: text (numbers and booleans too),
// the values of a multiple select, the items of a list, or a file.
export type Value = string | string[] | Values[] | FileValue | null;
export type Values = { [id: string]: Value };

type Option = { value: string; label: string };

// maxFile is a file field's limit unless it sets a lower maxBytes.
const maxFile = 1 << 20;

// least is how many items a list starts with and needs.
const least = (f: Field) => Math.max(f.min ?? 0, f.required ? 1 : 0);

const text = (v: Value | undefined) => (typeof v === "string" ? v : "");

// fromRaw turns a value from a row, a read handler or a default into what
// the field edits.
function fromRaw(f: Field, raw: unknown): Value {
  if (f.type === "file") return null;
  if (f.type === "list")
    return Array.isArray(raw)
      ? raw.map((item) =>
          initial(
            f.fields,
            item && typeof item === "object"
              ? (item as Record<string, unknown>)
              : {},
          ),
        )
      : [];
  if (f.multiple)
    return Array.isArray(raw)
      ? raw.map(String)
      : typeof raw === "string" && raw
        ? raw
            .split(",")
            .map((s) => s.trim())
            .filter(Boolean)
        : [];
  if (f.type === "boolean")
    return raw === true || raw === "true" ? "true" : "false";
  if (raw === null || raw === undefined) return "";
  if (typeof raw === "object") return JSON.stringify(raw, null, 2);
  return String(raw);
}

// initial gives each field its value from base (saved settings, a row or
// a form's values handler), else its default.
export function initial(
  fields: Field[] | null | undefined,
  base: Record<string, unknown> = {},
) {
  const out: Values = {};
  for (const f of fields ?? []) {
    if (base[f.id] !== undefined && base[f.id] !== null)
      out[f.id] = fromRaw(f, base[f.id]);
    else if (f.default !== undefined && f.default !== null)
      out[f.id] = fromRaw(f, f.default);
    else if (f.type === "list")
      out[f.id] = Array.from({ length: least(f) }, () => initial(f.fields));
    else out[f.id] = fromRaw(f, undefined);
  }
  return out;
}

// shown says whether a field's when matches the values before it: each
// field it names has one of the values given (any, for a multiple select).
export function shown(f: Field, v: Values) {
  return Object.entries(f.when ?? {}).every(([id, want]) => {
    const wants = (Array.isArray(want) ? want : [want]).map(String);
    const got = v[id];
    const have = Array.isArray(got)
      ? got.filter((x): x is string => typeof x === "string")
      : typeof got === "string"
        ? [got]
        : [];
    return have.some((h) => wants.includes(h));
  });
}

// problem says what keeps the values from being submitted: a required
// field without a value, a list with too few items, JSON that does not
// parse. Hidden fields are never required.
export function problem(
  fields: Field[] | null | undefined,
  v: Values,
  saved: string[] = [],
): string | null {
  for (const f of fields ?? []) {
    if (!shown(f, v)) continue;
    const x = v[f.id];
    if (f.type === "list") {
      const items = Array.isArray(x) ? (x as Values[]) : [];
      if (items.length < least(f))
        return `${f.label} needs at least ${least(f)} ${least(f) === 1 ? "item" : "items"}`;
      for (const [i, item] of items.entries()) {
        const p = problem(f.fields, item);
        if (p) return `${f.label} ${i + 1}: ${p}`;
      }
      continue;
    }
    const empty =
      f.type === "file"
        ? !x
        : f.multiple
          ? !(Array.isArray(x) && x.length)
          : !text(x).trim();
    if (
      f.required &&
      f.type !== "boolean" &&
      empty &&
      !(f.type === "secret" && saved.includes(f.id))
    )
      return `${f.label} is required`;
    if (f.type === "code" && f.language === "json" && text(x).trim()) {
      try {
        JSON.parse(text(x));
      } catch (e) {
        return `${f.label} is not valid JSON: ${message(e)}`;
      }
    }
  }
  return null;
}

// missing names the first field keeping the values from being submitted.
export function missing(
  fields: Field[] | null | undefined,
  v: Values,
  saved: string[] = [],
) {
  return (fields ?? []).find((f) => problem([f], v, saved) !== null);
}

// toArgs gives handlers numbers, booleans, lists and files as such, and
// leaves out fields their when hides.
export function toArgs(fields: Field[] | null | undefined, v: Values) {
  const out: Record<string, unknown> = {};
  for (const f of fields ?? []) {
    if (!shown(f, v)) continue;
    const raw = v[f.id];
    if (f.type === "list")
      out[f.id] = (Array.isArray(raw) ? (raw as Values[]) : []).map((item) =>
        toArgs(f.fields, item),
      );
    else if (f.type === "file") out[f.id] = raw ?? null;
    else if (f.multiple) out[f.id] = Array.isArray(raw) ? raw : [];
    else if (f.type === "number")
      out[f.id] = text(raw) === "" ? null : Number(text(raw));
    else if (f.type === "boolean") out[f.id] = raw === "true";
    else out[f.id] = text(raw);
  }
  return out;
}

// Options loads a select's options from the plugin handler optionsFrom
// names; input carries its optionsArgs and, with search, the query.
export type Options = (
  handler: string,
  input?: Record<string, unknown>,
) => Promise<Option[]>;

// OptionsContext is the options loader for fields drawn below it: a
// plugin's page, a row's detail and a view's blocks provide one that calls
// the handler with their input (the connection and bound values).
export const OptionsContext = createContext<Options | undefined>(undefined);

export function FieldInputs({
  fields,
  values,
  onChange,
  saved = [],
  inline = false,
  options,
}: {
  fields: Field[];
  values: Values;
  onChange: (v: Values) => void;
  saved?: string[];
  inline?: boolean;
  options?: Options;
}) {
  const inherited = useContext(OptionsContext);
  options ??= inherited;
  // Fields that change in the same render, such as two selects starting
  // at their first choice, each add to the latest values.
  const latest = useRef(values);
  latest.current = values;
  const change = (id: string, v: Value) => {
    latest.current = { ...latest.current, [id]: v };
    onChange(latest.current);
  };
  return (
    <div className={inline ? "plugin-fields inline" : "plugin-fields"}>
      {fields
        .filter((f) => shown(f, values))
        .map((f) => (
          <FieldInput
            key={f.id}
            field={f}
            value={values[f.id] ?? null}
            saved={saved.includes(f.id)}
            options={options}
            onChange={(v) => change(f.id, v)}
          />
        ))}
    </div>
  );
}

// useChoices loads a select's options from its optionsFrom handler, again
// as the query changes for a searched one.
function useChoices(f: Field, options: Options | undefined, query: string) {
  const [loaded, setLoaded] = useState<Option[] | null>(null),
    [error, setError] = useState("");
  const args = JSON.stringify(f.optionsArgs ?? {}),
    q = f.search ? query.trim() : "";
  useEffect(() => {
    if (!f.optionsFrom || !options) return;
    let live = true;
    const t = setTimeout(
      () => {
        options(f.optionsFrom!, {
          ...(f.optionsArgs ?? {}),
          ...(f.search ? { query: q } : {}),
        })
          .then((list) => {
            if (!live) return;
            setLoaded(Array.isArray(list) ? list : []);
            setError("");
          })
          .catch((e) => live && setError(message(e)));
      },
      q ? 250 : 0,
    );
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [f.optionsFrom, options, args, q]);
  return { loaded, error };
}

const Required = ({ show }: { show?: boolean }) =>
  show ? <span className="plugin-required"> (required)</span> : null;

function FieldInput({
  field: f,
  value: raw,
  saved,
  options,
  onChange,
}: {
  field: Field;
  value: Value;
  saved: boolean;
  options?: Options;
  onChange: (v: Value) => void;
}) {
  const id = useId(),
    value = text(raw),
    [query, setQuery] = useState("");
  const single = f.type === "select" && !f.multiple;
  const { loaded, error: loadError } = useChoices(
    single ? f : { ...f, optionsFrom: undefined },
    options,
    query,
  );
  // A required select starts at its first choice, which it shows.
  useEffect(() => {
    const first = [...(f.options ?? []), ...(loaded ?? [])][0];
    if (single && !value && f.required && first && (loaded || !f.optionsFrom))
      onChange(first.value);
  }, [loaded]);
  const hint = f.hint ? id + "-hint" : undefined;
  if (f.type === "list")
    return (
      <ListInput field={f} value={raw} onChange={onChange} options={options} />
    );
  if (f.type === "select" && f.multiple)
    return (
      <MultiSelect
        field={f}
        value={Array.isArray(raw) ? (raw as string[]) : []}
        onChange={onChange}
        options={options}
      />
    );
  if (f.type === "code")
    return <CodeInput field={f} value={value} onChange={onChange} id={id} />;
  if (f.type === "file")
    return (
      <FileInput
        field={f}
        value={raw && typeof raw === "object" ? (raw as FileValue) : null}
        onChange={onChange}
        id={id}
      />
    );
  if (f.type === "boolean")
    return (
      <div className="field plugin-check">
        <label htmlFor={id}>
          <input
            id={id}
            type="checkbox"
            checked={value === "true"}
            aria-describedby={hint}
            onChange={(e) => onChange(e.target.checked ? "true" : "false")}
          />
          {f.label}
        </label>
        {f.hint && <small id={hint}>{f.hint}</small>}
      </div>
    );
  if (f.type === "agent")
    return <AgentInput field={f} value={value} onChange={onChange} id={id} />;
  if (f.type === "sharedValue")
    return (
      <SharedValueInput field={f} value={value} onChange={onChange} id={id} />
    );
  const common = {
    id,
    "aria-describedby": hint,
    required: f.required && !(f.type === "secret" && saved),
    value,
    placeholder:
      f.type === "secret" && saved
        ? "Saved. Leave blank to keep it."
        : f.placeholder,
  };
  return (
    <div className="field">
      <label htmlFor={id}>
        {f.label}
        {f.required && !(f.type === "secret" && saved) && (
          <span className="plugin-required"> (required)</span>
        )}
      </label>
      {f.type === "textarea" || f.type === "certificate" ? (
        <textarea
          {...common}
          className={f.type === "certificate" ? "plugin-pem" : undefined}
          spellCheck={f.type === "certificate" ? false : undefined}
          placeholder={
            common.placeholder ??
            (f.type === "certificate"
              ? "-----BEGIN CERTIFICATE-----"
              : undefined)
          }
          rows={5}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : f.type === "select" ? (
        <>
          {f.search && f.optionsFrom && (
            <SearchBox
              label={`Search ${f.label}`}
              value={query}
              onChange={setQuery}
            />
          )}
          <select
            {...common}
            disabled={!!f.optionsFrom && !loaded && !loadError}
            onChange={(e) => onChange(e.target.value)}
          >
            {!f.required && <option value="">—</option>}
            {/* A value from a row or an earlier search stays choosable. */}
            {value &&
              ![...(f.options ?? []), ...(loaded ?? [])].some(
                (o) => o.value === value,
              ) && <option value={value}>{value}</option>}
            {[...(f.options ?? []), ...(loaded ?? [])].map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </>
      ) : (
        <input
          {...common}
          className={f.type === "fingerprint" ? "plugin-pem" : undefined}
          spellCheck={f.type === "fingerprint" ? false : undefined}
          placeholder={
            common.placeholder ??
            (f.type === "fingerprint"
              ? "AB:CD:…, the SHA-256 fingerprint"
              : undefined)
          }
          type={
            f.type === "secret" && !isReference(value)
              ? "password"
              : f.type === "number"
                ? "number"
                : f.type === "email"
                  ? "email"
                  : f.type === "url"
                    ? "url"
                    : "text"
          }
          autoComplete={f.type === "secret" ? "new-password" : "off"}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
      {f.type === "secret" && (
        <div className="sr-field">
          <ReferenceButton value={value} onPick={onChange} />
          <HelpTip as="small" doc="marketplace" className="muted">
            Or keep it in OpenBao: a bao:// reference is read each time it is
            used.
          </HelpTip>
        </div>
      )}
      {loadError ? (
        <small id={hint}>The choices could not be read: {loadError}</small>
      ) : (
        f.hint && <small id={hint}>{f.hint}</small>
      )}
    </div>
  );
}

function SearchBox({
  label,
  value,
  onChange,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <span className="plugin-search plugin-choice-search">
      <Search size={16} aria-hidden="true" />
      <input
        type="search"
        aria-label={label}
        placeholder="Search"
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </span>
  );
}

// MultiSelect takes several of a select's values (API 5): checkboxes in a
// scrolling box, searched when the list is long or the handler searches.
function MultiSelect({
  field: f,
  value,
  onChange,
  options,
}: {
  field: Field;
  value: string[];
  onChange: (v: string[]) => void;
  options?: Options;
}) {
  const id = useId(),
    [query, setQuery] = useState("");
  const { loaded, error } = useChoices(f, options, query);
  const all = [...(f.options ?? []), ...(loaded ?? [])];
  const q = query.trim().toLowerCase();
  // A searching handler filters; otherwise the loaded list is filtered here.
  const matching =
    q && !f.search
      ? all.filter(
          (o) =>
            o.label.toLowerCase().includes(q) ||
            o.value.toLowerCase().includes(q),
        )
      : all;
  // Values chosen earlier stay listed, ahead of the matches.
  const kept = value
    .filter((v) => !matching.some((o) => o.value === v))
    .map((v) => all.find((o) => o.value === v) ?? { value: v, label: v });
  const list = [...kept, ...matching];
  const searchable = f.search || all.length > 8;
  const waiting = !!f.optionsFrom && !loaded && !error;
  const toggle = (v: string) =>
    onChange(value.includes(v) ? value.filter((x) => x !== v) : [...value, v]);
  return (
    <fieldset className="field plugin-multi" aria-describedby={id + "-count"}>
      <legend>
        {f.label}
        <Required show={f.required} />
      </legend>
      <div className="plugin-multi-box">
        {searchable && (
          <SearchBox
            label={`Search ${f.label}`}
            value={query}
            onChange={setQuery}
          />
        )}
        {list.length === 0 ? (
          <p className="plugin-multi-empty">
            {waiting
              ? "Loading choices…"
              : q
                ? `Nothing matches “${query.trim()}”.`
                : "There is nothing to choose yet."}
          </p>
        ) : (
          <ul className="plugin-multi-list">
            {list.map((o) => (
              <li key={o.value}>
                <label>
                  <input
                    type="checkbox"
                    checked={value.includes(o.value)}
                    onChange={() => toggle(o.value)}
                  />
                  <span>{o.label}</span>
                </label>
              </li>
            ))}
          </ul>
        )}
        <div className="plugin-multi-foot">
          <span id={id + "-count"} aria-live="polite">
            {value.length === 0 ? "None chosen" : `${value.length} chosen`}
          </span>
          {value.length > 0 && (
            <button type="button" onClick={() => onChange([])}>
              Clear
            </button>
          )}
        </div>
      </div>
      {error ? (
        <small>The choices could not be read: {error}</small>
      ) : (
        f.hint && <small>{f.hint}</small>
      )}
    </fieldset>
  );
}

// ListInput repeats a group of fields (API 5), such as a policy's rules:
// each item has its own fields, between the list's min and max.
function ListInput({
  field: f,
  value,
  onChange,
  options,
}: {
  field: Field;
  value: Value;
  onChange: (v: Values[]) => void;
  options?: Options;
}) {
  const items = Array.isArray(value) ? (value as Values[]) : [];
  const latest = useRef(items);
  latest.current = items;
  const most = f.max || 100,
    fewest = least(f);
  return (
    <fieldset className="field plugin-list-field">
      <legend>
        {f.label}
        <Required show={fewest > 0} />
      </legend>
      {f.hint && <small>{f.hint}</small>}
      {items.length > 0 && (
        <ol className="plugin-list-items">
          {items.map((item, i) => (
            <li key={i}>
              <div className="plugin-list-item-head">
                <span>
                  {f.label} <span className="plugin-list-n">{i + 1}</span>
                </span>
                <button
                  type="button"
                  disabled={items.length <= fewest}
                  aria-label={`Remove ${f.label} ${i + 1}`}
                  onClick={() => onChange(items.filter((_, j) => j !== i))}
                >
                  <Trash2 size={16} aria-hidden="true" />
                  Remove
                </button>
              </div>
              <FieldInputs
                fields={f.fields ?? []}
                values={item}
                options={options}
                onChange={(v) => {
                  latest.current = latest.current.map((x, j) =>
                    j === i ? v : x,
                  );
                  onChange(latest.current);
                }}
              />
            </li>
          ))}
        </ol>
      )}
      <div className="plugin-list-add">
        <button
          type="button"
          disabled={items.length >= most}
          aria-label={`Add to ${f.label}`}
          onClick={() => onChange([...items, initial(f.fields)])}
        >
          <Plus size={16} aria-hidden="true" />
          Add Item
        </button>
        <span className="muted">
          {items.length === 0 ? "None yet" : `${items.length} of up to ${most}`}
        </span>
      </div>
    </fieldset>
  );
}

const languages: Record<string, string> = {
  python: "Python",
  yaml: "YAML",
  json: "JSON",
  javascript: "JavaScript",
  shell: "Shell",
  sql: "SQL",
  text: "Text",
};

// CodeInput edits code (API 5): monospace with line numbers, no
// spellcheck or wrapping, and Enter keeping the line's indentation. Tab
// still moves focus, so the field is never a keyboard trap.
function CodeInput({
  field: f,
  value,
  onChange,
  id,
}: {
  field: Field;
  value: string;
  onChange: (v: string) => void;
  id: string;
}) {
  const gutter = useRef<HTMLDivElement>(null),
    [invalid, setInvalid] = useState("");
  const lines = value.split("\n").length;
  const json = f.language === "json";
  function key(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key !== "Enter" || e.shiftKey || e.ctrlKey || e.metaKey || e.altKey)
      return;
    const el = e.currentTarget,
      at = el.selectionStart,
      line = value.slice(value.lastIndexOf("\n", at - 1) + 1, at);
    let indent = /^\s*/.exec(line)?.[0] ?? "";
    if (/[:{[(]\s*$/.test(line)) indent += "  ";
    e.preventDefault();
    const next =
      value.slice(0, at) + "\n" + indent + value.slice(el.selectionEnd);
    onChange(next);
    requestAnimationFrame(() => {
      el.selectionStart = el.selectionEnd = at + 1 + indent.length;
    });
  }
  const hint = id + "-hint";
  return (
    <div className="field">
      <label htmlFor={id}>
        {f.label}
        <Required show={f.required} />
        <span className="plugin-code-language">
          {languages[f.language ?? "text"] ?? f.language}
        </span>
      </label>
      <div
        className={
          invalid ? "plugin-code-editor invalid" : "plugin-code-editor"
        }
      >
        <div className="plugin-code-gutter" ref={gutter} aria-hidden="true">
          {Array.from({ length: lines }, (_, i) => (
            <span key={i}>{i + 1}</span>
          ))}
        </div>
        <textarea
          id={id}
          value={value}
          placeholder={f.placeholder}
          aria-describedby={hint}
          aria-invalid={invalid ? true : undefined}
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          autoCorrect="off"
          wrap="off"
          rows={Math.min(Math.max(lines, 8), 24)}
          onKeyDown={key}
          onScroll={(e) => {
            if (gutter.current)
              gutter.current.scrollTop = e.currentTarget.scrollTop;
          }}
          onChange={(e) => {
            onChange(e.target.value);
            if (invalid) setInvalid("");
          }}
          onBlur={() => {
            if (!json || !value.trim()) return;
            try {
              JSON.parse(value);
            } catch (err) {
              setInvalid(`Not valid JSON: ${message(err)}`);
            }
          }}
        />
      </div>
      <small id={hint} className={invalid ? "plugin-field-error" : undefined}>
        {invalid || f.hint}
      </small>
    </div>
  );
}

// FileInput reads a chosen file in the browser for the handler (API 5),
// as { name, type, size, base64 }, up to the field's maxBytes.
function FileInput({
  field: f,
  value,
  onChange,
  id,
}: {
  field: Field;
  value: FileValue | null;
  onChange: (v: FileValue | null) => void;
  id: string;
}) {
  const limit = Math.min(f.maxBytes || maxFile, maxFile),
    [error, setError] = useState(""),
    hint = id + "-hint";
  async function pick(file: File | undefined) {
    setError("");
    if (!file) return onChange(null);
    if (file.size > limit) {
      onChange(null);
      return setError(
        `${file.name} is ${bytes(file.size)}; choose a file up to ${bytes(limit)}.`,
      );
    }
    const data = new Uint8Array(await file.arrayBuffer());
    let binary = "";
    for (let i = 0; i < data.length; i += 0x8000)
      binary += String.fromCharCode(...data.subarray(i, i + 0x8000));
    onChange({
      name: file.name,
      type: file.type || "application/octet-stream",
      size: file.size,
      base64: btoa(binary),
    });
  }
  const accepts = f.accept
    ?.split(",")
    .map((s) => s.trim())
    .filter(Boolean)
    .join(", ");
  return (
    <div className="field">
      <label htmlFor={id}>
        {f.label}
        <Required show={f.required} />
      </label>
      <div className="plugin-file">
        <input
          // A cleared value (after a submit) empties the picker too.
          key={value ? "chosen" : "empty"}
          id={id}
          type="file"
          accept={f.accept}
          aria-describedby={hint}
          aria-invalid={error ? true : undefined}
          onChange={(e) => void pick(e.target.files?.[0])}
        />
        {value && (
          <span className="plugin-file-chosen">
            <FileText size={16} aria-hidden="true" />
            {value.name}
            <span className="muted">{bytes(value.size)}</span>
          </span>
        )}
      </div>
      <small id={hint} className={error ? "plugin-field-error" : undefined}>
        {error ||
          f.hint ||
          `${accepts ? accepts + ", " : ""}up to ${bytes(limit)}. It is sent to the plugin, not stored.`}
      </small>
    </div>
  );
}

// SharedValueInput names a shared value; Core resolves it whenever a
// handler runs, so the value rotates with the shared value.
function SharedValueInput({
  field: f,
  value,
  onChange,
  id,
}: {
  field: Field;
  value: string;
  onChange: (v: string) => void;
  id: string;
}) {
  const hint = id + "-hint";
  const [names, setNames] = useState<string[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ name: string }[]>("/stack-values")
      .then((all) => setNames(all.map((v) => v.name)))
      .catch((e) => setError(message(e)));
  }, []);
  const known = !value || names?.includes(value);
  return (
    <div className="field">
      <label htmlFor={id}>
        {f.label}
        {f.required && <span className="plugin-required"> (required)</span>}
      </label>
      <select
        id={id}
        aria-describedby={hint}
        required={f.required}
        value={value}
        disabled={!names && !error}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">
          {f.required ? "Choose a shared value" : "None"}
        </option>
        {!known && <option value={value}>{value} (no longer exists)</option>}
        {(names ?? []).map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
      <small id={hint}>
        {error
          ? `Shared values could not be listed: ${error}`
          : (f.hint ?? (
              <HelpTip as="span" doc="marketplace">
                Read from Settings › Shared values each time it is used.
              </HelpTip>
            ))}
      </small>
    </div>
  );
}

// AgentInput chooses an agent-managed server, whose agent relays the
// plugin's requests to hosts only it can reach.
function AgentInput({
  field: f,
  value,
  onChange,
  id,
}: {
  field: Field;
  value: string;
  onChange: (v: string) => void;
  id: string;
}) {
  const hint = id + "-hint";
  const [servers, setServers] = useState<Environment[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Environment[]>("/environments")
      .then((all) =>
        setServers(all.filter((e) => e.endpoint.startsWith("agent://"))),
      )
      .catch((e) => setError(message(e)));
  }, []);
  const known = !value || servers?.some((e) => e.id === value);
  return (
    <div className="field">
      <label htmlFor={id}>
        {f.label}
        {f.required && <span className="plugin-required"> (required)</span>}
      </label>
      <select
        id={id}
        aria-describedby={hint}
        required={f.required}
        value={value}
        disabled={!servers && !error}
        onChange={(e) => onChange(e.target.value)}
      >
        <option value="">
          {f.required
            ? "Choose a Server"
            : "None: reach hosts directly from Core"}
        </option>
        {!known && (
          <option value={value}>A Server that no longer exists</option>
        )}
        {(servers ?? []).map((e) => (
          <option key={e.id} value={e.id}>
            {e.name}
          </option>
        ))}
      </select>
      <small id={hint}>
        {error
          ? `Servers could not be listed: ${error}`
          : servers && servers.length === 0
            ? "No Server is managed by an agent yet. Add one under Infrastructure."
            : (f.hint ??
              "Requests go through this Server's agent, which must run with -plugin-relay.")}
      </small>
    </div>
  );
}
