// QueryBar is the search page's query input: the query language shown
// with its fields, quotes and operators picked out, autocomplete for field
// names (from /api/search/types) and values (from /api/search/suggest),
// and the part a 400 points at underlined.
//
// The input's own text is transparent over a mirror that draws the
// highlighted query in the same font, so the caret and selection stay the
// browser's own. The error is also said in words below the bar.
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Search } from "lucide-react";
import {
  complete,
  tokenAt,
  type Facet,
  type SearchSuggestions,
  type SearchTypes,
  type Token,
} from "../../lib/search";
import { searchGet } from "./client";

export type QueryError = { message: string; index: number };

type Piece = { text: string; kind: string };

// pieces splits a query into highlighted parts. It only colours; the
// server's parser decides what the query means.
export function pieces(q: string): Piece[] {
  const out: Piece[] = [];
  const re =
    /("(?:[^"\\]|\\.)*"?)|(\/(?:[^/\\]|\\.)+\/)|((?:^|(?<=[\s(]))-?[A-Za-z_][\w.-]*:)|(\b(?:AND|OR|NOT)\b)|([()])/g;
  let at = 0;
  for (const m of q.matchAll(re)) {
    if (m.index > at) out.push({ text: q.slice(at, m.index), kind: "" });
    const kind = m[1]
      ? "phrase"
      : m[2]
        ? "regex"
        : m[3]
          ? "field"
          : m[4]
            ? "operator"
            : "paren";
    out.push({ text: m[0], kind });
    at = m.index + m[0].length;
  }
  if (at < q.length) out.push({ text: q.slice(at), kind: "" });
  return out;
}

export default function QueryBar({
  value,
  types,
  error,
  label = "Search query",
  onChange,
  onSubmit,
}: {
  value: string;
  types: SearchTypes | null;
  error: QueryError | null;
  label?: string;
  onChange: (q: string) => void;
  onSubmit: (q: string) => void;
}) {
  const input = useRef<HTMLInputElement>(null),
    mirror = useRef<HTMLDivElement>(null),
    id = useId();
  const [token, setToken] = useState<Token | null>(null),
    [values, setValues] = useState<Facet[]>([]),
    [active, setActive] = useState(-1),
    [closed, setClosed] = useState(false);
  // Field names: the common ones, every type's, and in: and type:.
  const fields = useMemo(() => {
    const all = new Map<string, string>([
      ["in", "What to search"],
      ["type", "Type"],
    ]);
    for (const f of types?.common ?? []) all.set(f.name, f.label || f.name);
    for (const t of types?.types ?? [])
      for (const f of t.fields)
        if (!all.has(f.name)) all.set(f.name, f.label || f.name);
    return all;
  }, [types]);
  // Values: in: and type: are known here; the rest are asked for.
  useEffect(() => {
    setActive(-1);
    if (!token?.field) {
      setValues([]);
      return;
    }
    const prefix = token.prefix.toLowerCase();
    if (token.field === "in") {
      setValues(
        ["entities", ...(types?.sources ?? [])]
          .filter((s) => s.startsWith(prefix))
          .map((s) => ({ value: s, label: s, count: 0 })),
      );
      return;
    }
    if (token.field === "type") {
      setValues(
        (types?.types ?? [])
          .filter(
            (t) =>
              t.name.startsWith(prefix) ||
              t.label.toLowerCase().startsWith(prefix),
          )
          .map((t) => ({ value: t.name, label: t.label, count: 0 })),
      );
      return;
    }
    if (!fields.has(token.field)) {
      setValues([]);
      return;
    }
    const ctl = new AbortController();
    const t = setTimeout(() => {
      searchGet<SearchSuggestions>(
        "/search/suggest?field=" +
          encodeURIComponent(token.field!) +
          "&prefix=" +
          encodeURIComponent(token.prefix),
        ctl.signal,
      )
        .then((s) => setValues(s.values))
        .catch(() => {
          if (!ctl.signal.aborted) setValues([]);
        });
    }, 150);
    return () => {
      clearTimeout(t);
      ctl.abort();
    };
  }, [token?.field, token?.prefix, types]);
  const suggestions: { insert: string; label: string; hint?: string }[] = token
    ? token.field
      ? values.map((v) => ({
          insert: v.value,
          label: v.value,
          hint: [
            v.label !== v.value ? v.label : "",
            v.count ? String(v.count) : "",
          ]
            .filter(Boolean)
            .join(" · "),
        }))
      : token.prefix
        ? [...fields]
            .filter(
              ([f]) =>
                f.startsWith(token.prefix.toLowerCase()) && f !== token.prefix,
            )
            .slice(0, 12)
            .map(([f, l]) => ({ insert: f, label: f + ":", hint: l }))
        : []
    : [];
  const listOpen = !closed && suggestions.length > 0;
  function track() {
    const el = input.current;
    if (!el) return;
    setToken(tokenAt(el.value, el.selectionStart ?? el.value.length));
    if (mirror.current) mirror.current.scrollLeft = el.scrollLeft;
  }
  function accept(i: number) {
    if (!token) return;
    const s = suggestions[i];
    const next = complete(value, token, s.insert);
    onChange(next.q);
    setClosed(false);
    requestAnimationFrame(() => {
      input.current?.setSelectionRange(next.caret, next.caret);
      track();
    });
  }
  // The underline covers the token the error points at.
  const errEnd = error
    ? (() => {
        const m = /[\s)]/.exec(value.slice(error.index + 1));
        return m ? error.index + 1 + m.index : value.length;
      })()
    : 0;
  const drawn = (() => {
    if (!error)
      return pieces(value).map((p, i) => (
        <span key={i} className={p.kind && "q-" + p.kind}>
          {p.text}
        </span>
      ));
    const before = value.slice(0, error.index),
      bad = value.slice(error.index, errEnd) || " ",
      after = value.slice(errEnd);
    return (
      <>
        {before}
        <span className="q-error">{bad}</span>
        {after}
      </>
    );
  })();
  return (
    <form
      className="query-bar"
      role="search"
      onSubmit={(e) => {
        e.preventDefault();
        setClosed(true);
        onSubmit(value);
      }}
    >
      <Search size={18} aria-hidden="true" />
      <div className="query-field">
        <div className="query-mirror" ref={mirror} aria-hidden="true">
          {drawn}
        </div>
        <input
          ref={input}
          className="query-input"
          role="combobox"
          aria-label={label}
          aria-expanded={listOpen}
          aria-controls={id}
          aria-autocomplete="list"
          aria-activedescendant={
            listOpen && active >= 0 ? `${id}-${active}` : undefined
          }
          aria-invalid={!!error}
          aria-describedby={error ? id + "-error" : undefined}
          autoComplete="off"
          spellCheck={false}
          placeholder='Try type:container state:exited, or in:logs level:error "refused"'
          value={value}
          onChange={(e) => {
            onChange(e.target.value);
            setClosed(false);
            requestAnimationFrame(track);
          }}
          onSelect={track}
          onScroll={track}
          onBlur={() => setClosed(true)}
          onFocus={() => setClosed(false)}
          onKeyDown={(e) => {
            if (!listOpen) return;
            if (e.key === "ArrowDown") {
              e.preventDefault();
              setActive((a) => (a + 1) % suggestions.length);
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              setActive((a) => (a <= 0 ? suggestions.length - 1 : a - 1));
            } else if ((e.key === "Enter" || e.key === "Tab") && active >= 0) {
              e.preventDefault();
              accept(active);
            } else if (e.key === "Tab" && suggestions.length === 1) {
              e.preventDefault();
              accept(0);
            } else if (e.key === "Escape") {
              e.preventDefault();
              setClosed(true);
            }
          }}
        />
        {listOpen && (
          <ul
            className="query-suggestions"
            role="listbox"
            id={id}
            aria-label="Suggestions"
          >
            {suggestions.map((s, i) => (
              <li
                key={s.label + i}
                id={`${id}-${i}`}
                role="option"
                aria-selected={i === active}
                className={i === active ? "active" : ""}
                onMouseDown={(e) => {
                  e.preventDefault();
                  accept(i);
                }}
              >
                <code>{s.label}</code>
                {s.hint && <small>{s.hint}</small>}
              </li>
            ))}
          </ul>
        )}
      </div>
      <button className="primary">Search</button>
      {error && (
        <p className="query-error" id={id + "-error"} role="alert">
          {error.message}
          {value && (
            <> (at “{value.slice(error.index, errEnd) || "the end"}”)</>
          )}
        </p>
      )}
    </form>
  );
}
