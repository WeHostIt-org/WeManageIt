// The box a WQL query is written in, and the form that saves one.
import { useEffect, useRef, useState } from "react";
import { message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  searchApi,
  type FilterView,
  type SavedFilter,
  type WQLSuggestion,
} from "./model";
import { ShareEditor } from "./share";
import { applySuggestion, byteOffset, charIndex } from "./wql";

export type WQLProblem = {
  message: string;
  pos: number;
  suggestions: string[];
};

// The error Core gives a query that does not parse, with where.
export function problemOf(e: unknown): WQLProblem | null {
  const body = (e as { body?: { wql?: WQLProblem } })?.body;
  return body?.wql ?? null;
}

/** WQLEditor is a query box that suggests fields, operators, values and
 * keywords as one types (a combobox), and shows where a query is wrong. */
export function WQLEditor({
  value,
  onChange,
  onRun,
  problem,
}: {
  value: string;
  onChange: (v: string) => void;
  onRun: () => void;
  problem: WQLProblem | null;
}) {
  const box = useRef<HTMLTextAreaElement>(null);
  const [cursor, setCursor] = useState(value.length);
  const [sugg, setSugg] = useState<WQLSuggestion | null>(null);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  useEffect(() => {
    if (!open) return;
    let live = true;
    const t = setTimeout(() => {
      void searchApi
        .suggest(value, byteOffset(value, cursor))
        .then((s) => {
          if (!live) return;
          setSugg(s);
          setActive(0);
        })
        .catch(() => live && setSugg(null));
    }, 150);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [value, cursor, open]);
  const items = open ? (sugg?.items ?? []) : [];
  function accept(i: number) {
    const item = items[i];
    if (!item || !sugg) return;
    const r = applySuggestion(value, sugg.from, sugg.to, item.value);
    onChange(r.text);
    setCursor(r.cursor);
    requestAnimationFrame(() => {
      box.current?.focus();
      box.current?.setSelectionRange(r.cursor, r.cursor);
    });
  }
  const at = problem ? charIndex(value, problem.pos) : -1;
  return (
    <div className="wql-editor">
      <label htmlFor="wql-input">Query (WQL)</label>
      <textarea
        id="wql-input"
        ref={box}
        className="wql-input"
        value={value}
        rows={3}
        maxLength={2000}
        spellCheck={false}
        role="combobox"
        aria-expanded={items.length > 0}
        aria-controls="wql-suggestions"
        aria-autocomplete="list"
        aria-activedescendant={
          items.length ? `wql-suggestion-${active}` : undefined
        }
        aria-invalid={!!problem}
        aria-describedby="wql-help wql-problem"
        onFocus={() => setOpen(true)}
        onBlur={() => setTimeout(() => setOpen(false), 150)}
        onChange={(e) => {
          onChange(e.target.value);
          setCursor(e.target.selectionStart);
          setOpen(true);
        }}
        onSelect={(e) => setCursor(e.currentTarget.selectionStart)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
            e.preventDefault();
            setOpen(false);
            onRun();
          } else if (items.length && e.key === "ArrowDown") {
            e.preventDefault();
            setActive((active + 1) % items.length);
          } else if (items.length && e.key === "ArrowUp") {
            e.preventDefault();
            setActive((active - 1 + items.length) % items.length);
          } else if (items.length && (e.key === "Tab" || e.key === "Enter")) {
            e.preventDefault();
            accept(active);
          } else if (e.key === "Escape") setOpen(false);
        }}
      />
      <p id="wql-help" className="help-text">
        For example, assignee = currentUser() AND statusCategory != Done ORDER
        BY priority. Arrow keys and Tab pick a suggestion; Ctrl+Enter searches.
      </p>
      {items.length > 0 && (
        <ul id="wql-suggestions" role="listbox" className="wql-suggestions">
          {items.map((s, i) => (
            <li
              key={s.value + i}
              id={`wql-suggestion-${i}`}
              role="option"
              aria-selected={i === active}
              onMouseDown={(e) => {
                e.preventDefault();
                accept(i);
              }}
            >
              <code>{s.value}</code>
              {s.label !== s.value && (
                <span className="work-note"> {s.label}</span>
              )}
            </li>
          ))}
        </ul>
      )}
      <div id="wql-problem" role="alert">
        {problem && (
          <p className="wql-problem">
            {problem.message} (at character {at + 1})
            {problem.suggestions.length > 0 &&
              `. Did you mean ${problem.suggestions.join(" or ")}?`}
          </p>
        )}
      </div>
    </div>
  );
}

/** SaveFilter names, describes and shares a query; view is how a project's
 * list showed it, when it is saved from one. */
export function SaveFilter({
  wql,
  filter,
  view,
  onClose,
  onSaved,
  onRemoved,
}: {
  wql: string;
  filter: SavedFilter | null;
  view?: FilterView;
  onClose: () => void;
  onSaved: (f: SavedFilter) => void;
  onRemoved: () => void;
}) {
  const what = view ? "View" : "Filter";
  const [form, setForm] = useState({
    name: filter?.name ?? "",
    description: filter?.description ?? "",
    shares: filter?.shares ?? [],
  });
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(false);
  async function save() {
    setError("");
    try {
      onSaved(
        await searchApi.saveFilter(
          { ...form, wql, view, version: filter?.version },
          filter?.id,
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove() {
    if (!filter) return;
    try {
      await searchApi.removeFilter(filter.id);
      onRemoved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={(filter ? "Save " : "Save New ") + what} onClose={onClose}>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={80}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={form.description}
            maxLength={500}
            onChange={(e) => setForm({ ...form, description: e.target.value })}
          />
        </Field>
        <p className="work-note">
          Query: <code>{wql || "(every issue)"}</code>
        </p>
        <ShareEditor
          shares={form.shares}
          onChange={(shares) => setForm({ ...form, shares })}
        />
        <ErrorBox error={error} />
        <div className="form-actions">
          {filter &&
            (confirm ? (
              <Button className="danger" onClick={remove}>
                Confirm Remove {what}
              </Button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                Remove {what}
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={save}>
            Save {what}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
