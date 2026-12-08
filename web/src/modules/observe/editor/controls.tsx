// Small form controls the panel editor builds its options from. Each
// control has a visible label; sections are headings that collapse; the
// options search hides what does not match.
import {
  createContext,
  useContext,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { HelpTip } from "../../../components/HelpTip";

export const SearchContext = createContext("");

const matches = (search: string, ...words: (string | undefined)[]) =>
  !search ||
  words.some((w) => w && w.toLowerCase().includes(search.toLowerCase()));

// Section is a collapsible group of options with a heading. While the
// options search is used, it opens and shows only what matches.
export function Section({
  title,
  children,
  open: initial = true,
  keywords = "",
}: {
  title: string;
  children: ReactNode;
  open?: boolean;
  keywords?: string;
}) {
  const search = useContext(SearchContext);
  const [open, setOpen] = useState(initial);
  const body = useRef<HTMLDivElement>(null);
  const [empty, setEmpty] = useState(false);
  const titleMatch = !!search && matches(search, title, keywords);
  useLayoutEffect(() => {
    if (!search || titleMatch) {
      setEmpty(false);
      return;
    }
    setEmpty(!body.current?.querySelector(".oe-opt"));
  });
  const id = useId();
  if (search && empty) return null;
  const shown = open || !!search;
  return (
    <section className="oe-section" aria-labelledby={id}>
      <h3>
        <button
          type="button"
          id={id}
          aria-expanded={shown}
          onClick={() => setOpen((o) => !o)}
        >
          {shown ? (
            <ChevronDown size={16} aria-hidden="true" />
          ) : (
            <ChevronRight size={16} aria-hidden="true" />
          )}
          {title}
        </button>
      </h3>
      <SearchContext.Provider value={titleMatch ? "" : search}>
        <div ref={body} className="oe-section-body" hidden={!shown}>
          {children}
        </div>
      </SearchContext.Provider>
    </section>
  );
}

// longHint: a hint of 8 or more words is help (HelpTip), as in Field.
const longHint = (hint: string) => hint.trim().split(/\s+/).length >= 8;

// Opt is one labelled option; it hides when the search does not match.
export function Opt({
  label,
  hint,
  children,
  wide,
}: {
  label: string;
  hint?: string;
  children: (id: string) => ReactNode;
  wide?: boolean;
}) {
  const search = useContext(SearchContext);
  const id = useId();
  const labelRow = useRef<HTMLDivElement>(null);
  if (!matches(search, label, hint)) return null;
  const long = !!hint && longHint(hint);
  return (
    <div className={"oe-opt" + (wide ? " wide" : "")}>
      {long ? (
        <div className="field-label-row" ref={labelRow}>
          <label htmlFor={id}>{label}</label>
        </div>
      ) : (
        <label htmlFor={id}>{label}</label>
      )}
      <SearchContext.Provider value="">{children(id)}</SearchContext.Provider>
      {hint && (
        <HelpTip
          as="small"
          doc="observe"
          keep={!long}
          label={label}
          anchor={labelRow}
        >
          {hint}
        </HelpTip>
      )}
    </div>
  );
}

export function TextOpt({
  label,
  value,
  onChange,
  hint,
  placeholder,
  multiline,
}: {
  label: string;
  value: string | undefined;
  onChange: (v: string) => void;
  hint?: string;
  placeholder?: string;
  multiline?: boolean;
}) {
  return (
    <Opt label={label} hint={hint} wide={multiline}>
      {(id) =>
        multiline ? (
          <textarea
            id={id}
            rows={5}
            value={value ?? ""}
            placeholder={placeholder}
            onChange={(e) => onChange(e.target.value)}
          />
        ) : (
          <input
            id={id}
            value={value ?? ""}
            placeholder={placeholder}
            onChange={(e) => onChange(e.target.value)}
          />
        )
      }
    </Opt>
  );
}

export function NumberOpt({
  label,
  value,
  onChange,
  hint,
  min,
  max,
  step,
  placeholder,
}: {
  label: string;
  value: number | null | undefined;
  onChange: (v: number | undefined) => void;
  hint?: string;
  min?: number;
  max?: number;
  step?: number;
  placeholder?: string;
}) {
  return (
    <Opt label={label} hint={hint}>
      {(id) => (
        <input
          id={id}
          type="number"
          min={min}
          max={max}
          step={step ?? "any"}
          placeholder={placeholder ?? "auto"}
          value={
            value === null || value === undefined || Number.isNaN(value)
              ? ""
              : value
          }
          onChange={(e) =>
            onChange(e.target.value === "" ? undefined : Number(e.target.value))
          }
        />
      )}
    </Opt>
  );
}

export function SelectOpt({
  label,
  value,
  options,
  onChange,
  hint,
}: {
  label: string;
  value: string | undefined;
  options: (string | [string, string])[];
  onChange: (v: string) => void;
  hint?: string;
}) {
  const list = options.map((o) =>
    Array.isArray(o) ? o : ([o, o] as [string, string]),
  );
  if (value !== undefined && value !== "" && !list.some(([v]) => v === value))
    list.push([value, value]);
  return (
    <Opt label={label} hint={hint}>
      {(id) => (
        <select
          id={id}
          value={value ?? ""}
          onChange={(e) => onChange(e.target.value)}
        >
          {list.map(([v, t]) => (
            <option key={v} value={v}>
              {t}
            </option>
          ))}
        </select>
      )}
    </Opt>
  );
}

export function CheckOpt({
  label,
  value,
  onChange,
  hint,
}: {
  label: string;
  value: boolean | undefined;
  onChange: (v: boolean) => void;
  hint?: string;
}) {
  const search = useContext(SearchContext);
  const id = useId();
  if (!matches(search, label, hint)) return null;
  return (
    <div className="oe-opt check">
      <label htmlFor={id} className="check">
        <input
          id={id}
          type="checkbox"
          checked={!!value}
          onChange={(e) => onChange(e.target.checked)}
        />
        {label}
      </label>
      {hint && (
        <HelpTip as="small" doc="observe" keep={!longHint(hint)} label={label}>
          {hint}
        </HelpTip>
      )}
    </div>
  );
}

export function MultiOpt({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string[];
  options: [string, string][];
  onChange: (v: string[]) => void;
}) {
  const search = useContext(SearchContext);
  if (!matches(search, label)) return null;
  return (
    <fieldset className="oe-opt oe-multi">
      <legend>{label}</legend>
      {options.map(([id, words]) => (
        <label key={id} className="check">
          <input
            type="checkbox"
            checked={value.includes(id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...value, id]
                  : value.filter((x) => x !== id),
              )
            }
          />
          {words}
        </label>
      ))}
    </fieldset>
  );
}

// JsonOpt edits a value as JSON and applies it once it parses.
export function JsonOpt({
  label,
  value,
  onChange,
  hint,
  rows = 6,
}: {
  label: string;
  value: unknown;
  onChange: (v: unknown) => void;
  hint?: string;
  rows?: number;
}) {
  const [text, setText] = useState(() =>
    JSON.stringify(value ?? null, null, 2),
  );
  const [error, setError] = useState("");
  const last = useRef(value);
  if (last.current !== value) {
    last.current = value;
    const next = JSON.stringify(value ?? null, null, 2);
    if (next !== text && !error) setText(next);
  }
  return (
    <Opt label={label} hint={hint} wide>
      {(id) => (
        <>
          <textarea
            id={id}
            className="oe-json"
            rows={rows}
            spellCheck={false}
            value={text}
            aria-invalid={!!error || undefined}
            onChange={(e) => {
              setText(e.target.value);
              try {
                const v = JSON.parse(e.target.value);
                setError("");
                last.current = v;
                onChange(v);
              } catch (err) {
                setError((err as Error).message);
              }
            }}
          />
          {error && (
            <small className="oe-error" role="status">
              Not valid JSON yet: {error}
            </small>
          )}
        </>
      )}
    </Opt>
  );
}

// get and set read and write a dotted path in an object.
export function getPath(obj: unknown, path: string): unknown {
  let cur = obj as Record<string, unknown> | undefined;
  for (const k of path.split(".")) {
    if (cur === null || cur === undefined || typeof cur !== "object")
      return undefined;
    cur = cur[k] as Record<string, unknown> | undefined;
  }
  return cur;
}

export function setPath<T extends Record<string, unknown>>(
  obj: T,
  path: string,
  value: unknown,
): T {
  const [k, ...rest] = path.split(".");
  const base = (obj ?? {}) as Record<string, unknown>;
  if (!rest.length) {
    const out = { ...base };
    if (value === undefined) delete out[k];
    else out[k] = value;
    return out as T;
  }
  const child =
    base[k] && typeof base[k] === "object" && !Array.isArray(base[k])
      ? (base[k] as Record<string, unknown>)
      : {};
  return { ...base, [k]: setPath(child, rest.join("."), value) } as T;
}

export const words = (key: string) =>
  key
    .replace(/([a-z])([A-Z])/g, "$1 $2")
    .replace(/[._]/g, " ")
    .replace(/^./, (c) => c.toUpperCase())
    .replace(/\b(Id|Url)\b/g, (m) => m.toUpperCase());

// useSearchHidden is true while the options search is used and does not
// match the section around a composite editor.
export const useSearchHidden = () => !!useContext(SearchContext);
