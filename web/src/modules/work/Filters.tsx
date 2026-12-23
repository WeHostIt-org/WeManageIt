import { useEffect, useRef, useState } from "react";
import { message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  priorityLabels,
  searchApi,
  type BulkResult,
  type IssuePage,
  type SavedFilter,
  type WQLSuggestion,
} from "./model";
import { IssueList } from "./Issues";
import { IssueTable } from "./ui";
import { ShareEditor, shareSummary } from "./share";
import { applySuggestion, basicToWQL, byteOffset, charIndex } from "./wql";
import "./work.css";

const pageSize = 50;

type WQLProblem = { message: string; pos: number; suggestions: string[] };

function fromHash() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return { filter: q.get("filter") ?? "", wql: q.get("wql") ?? "" };
}

// The error Core gives a query that does not parse, with where.
function problemOf(e: unknown): WQLProblem | null {
  const body = (e as { body?: { wql?: WQLProblem } })?.body;
  return body?.wql ?? null;
}

/** WorkFilters searches issues with WQL (or the basic builder), saves,
 * shares and subscribes to filters, exports results and changes them in
 * bulk. Every result is computed with the person's own rights. */
export default function WorkFilters() {
  const start = fromHash();
  // All Issues is built in: everyone has it and nobody can change it.
  const [every, setEvery] = useState(start.filter === "all");
  const [filters, setFilters] = useState<SavedFilter[] | null>(null);
  const [current, setCurrent] = useState<SavedFilter | null>(null);
  const [wql, setWql] = useState(start.wql);
  const [ran, setRan] = useState(start.wql);
  const [mode, setMode] = useState<"wql" | "basic">("wql");
  const [basic, setBasic] = useState({
    project: "",
    status: "",
    assignee: "",
    priority: "",
    text: "",
  });
  const [page, setPage] = useState<IssuePage | null>(null);
  const [offset, setOffset] = useState(0);
  const [error, setError] = useState("");
  const [problem, setProblem] = useState<WQLProblem | null>(null);
  const [saving, setSaving] = useState<"save" | "saveAs" | null>(null);
  const [subscribing, setSubscribing] = useState(false);
  const [bulk, setBulk] = useState(false);
  const [notice, setNotice] = useState("");

  const loadFilters = () =>
    searchApi
      .filters()
      .then((f) => {
        setFilters(f);
        return f;
      })
      .catch((e) => {
        setError(message(e));
        return [] as SavedFilter[];
      });
  useEffect(() => {
    void loadFilters().then((f) => {
      const chosen = f.find((x) => x.id === start.filter);
      if (chosen) choose(chosen);
    });
  }, []);

  const run = (text = ran, at = offset) =>
    searchApi
      .search(text, at, pageSize)
      .then((p) => {
        setPage(p);
        setProblem(null);
        setError("");
      })
      .catch((e) => {
        setPage(null);
        const p = problemOf(e);
        setProblem(p);
        setError(p ? "" : message(e));
      });
  useEffect(() => {
    if (every) return;
    void run(ran, offset);
    history.replaceState(
      null,
      "",
      current && current.wql === ran
        ? "#Work filters?filter=" + current.id
        : ran
          ? "#Work filters?wql=" + encodeURIComponent(ran)
          : "#Work filters",
    );
  }, [ran, offset, every]);
  const { stale, reload } = useLive(["api:/work/issues"], () => run(), {
    enabled: !every,
  });

  function choose(f: SavedFilter | null) {
    setEvery(false);
    setCurrent(f);
    if (f) {
      setWql(f.wql);
      setRan(f.wql);
      setMode("wql");
      setOffset(0);
    }
  }
  function search() {
    const text = mode === "basic" ? basicToWQL(basic) : wql;
    if (mode === "basic") setWql(text);
    setOffset(0);
    if (text === ran) void run(text, 0);
    else setRan(text);
  }
  const say = (s: string) => {
    setNotice(s);
    setTimeout(() => setNotice(""), 6000);
  };

  const exportHref = (format: string) =>
    "/api/work/search/export?format=" +
    format +
    "&wql=" +
    encodeURIComponent(ran);

  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Work Filters"
        description="Find issues with WQL, save and share filters, and subscribe to them."
      />
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {notice}
      </p>
      <div className="work-toolbar">
        <Field label="Saved Filter">
          <select
            value={every ? "all" : (current?.id ?? "")}
            onChange={(e) => {
              choose(filters?.find((f) => f.id === e.target.value) ?? null);
              setEvery(e.target.value === "all");
            }}
          >
            <option value="">New Search</option>
            <option value="all">All Issues</option>
            {(filters ?? []).map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
                {f.mine ? "" : ` (${f.ownerName})`}
              </option>
            ))}
          </select>
        </Field>
        {!every && (
          <div
            className="work-radios"
            role="radiogroup"
            aria-label="Search Mode"
          >
            <label>
              <input
                type="radio"
                name="search-mode"
                checked={mode === "basic"}
                onChange={() => setMode("basic")}
              />{" "}
              Basic
            </label>
            <label>
              <input
                type="radio"
                name="search-mode"
                checked={mode === "wql"}
                onChange={() => setMode("wql")}
              />{" "}
              WQL
            </label>
          </div>
        )}
      </div>
      {every ? (
        <IssueList />
      ) : (
        <>
          {current && (
            <p className="work-note">
              {current.description || "A saved filter."} Shared with{" "}
              {shareSummary(current.shares).toLowerCase()}
              {current.mine ? "" : `, by ${current.ownerName}`}.
              {current.subscription &&
                ` You get its results every ${current.subscription.every}.`}
            </p>
          )}
          {mode === "basic" ? (
            <BasicBuilder value={basic} onChange={setBasic} onRun={search} />
          ) : (
            <WQLEditor
              value={wql}
              onChange={setWql}
              onRun={search}
              problem={problem}
            />
          )}
          <div className="form-actions work-actions">
            <Button className="primary" onClick={search}>
              Search
            </Button>
            {current?.mine && (
              <Button onClick={() => setSaving("save")}>Save Filter</Button>
            )}
            <Button onClick={() => setSaving("saveAs")}>
              {current ? "Save As New Filter" : "Save Filter"}
            </Button>
            {current && (
              <Button onClick={() => setSubscribing(true)}>
                {current.subscription ? "Change Subscription" : "Subscribe"}
              </Button>
            )}
            <a className="button" href={exportHref("csv")} download>
              Export CSV
            </a>
            <a className="button" href={exportHref("json")} download>
              Export JSON
            </a>
            <Button onClick={() => setBulk(true)} disabled={!page?.total}>
              Bulk Change
            </Button>
          </div>
          <LiveNotice stale={stale} onReload={reload} />
          {!page ? (
            !error && !problem && <LoadingPlaceholder label="Searching" />
          ) : (
            <>
              {/* With no results the empty state below says so; the line stays
              for screen readers only. */}
              <p
                className={page.total === 0 ? "sr-only" : "work-note"}
                role="status"
              >
                {page.total === 0
                  ? "No issues match."
                  : `Issues ${offset + 1} to ${offset + page.items.length} of ${page.total}.`}
              </p>
              <IssueTable
                rows={page.items}
                label="Search Results"
                empty={
                  <Empty title="No Matching Issues">
                    Change the query, or search with fewer clauses.
                  </Empty>
                }
              />
              {page.total > pageSize && (
                <div className="form-actions">
                  <button
                    type="button"
                    disabled={offset === 0}
                    onClick={() => setOffset(Math.max(0, offset - pageSize))}
                  >
                    Previous Page
                  </button>
                  <button
                    type="button"
                    disabled={offset + pageSize >= page.total}
                    onClick={() => setOffset(offset + pageSize)}
                  >
                    Next Page
                  </button>
                </div>
              )}
            </>
          )}
        </>
      )}
      {saving && (
        <SaveFilter
          wql={mode === "basic" ? basicToWQL(basic) : wql}
          filter={saving === "save" ? current : null}
          onClose={() => setSaving(null)}
          onSaved={(f) => {
            setSaving(null);
            void loadFilters();
            choose(f);
            say(`Saved ${f.name}.`);
          }}
          onRemoved={() => {
            setSaving(null);
            void loadFilters();
            choose(null);
            say("Filter removed.");
          }}
        />
      )}
      {subscribing && current && (
        <Subscribe
          filter={current}
          onClose={() => setSubscribing(false)}
          onDone={(f, text) => {
            setSubscribing(false);
            void loadFilters();
            setCurrent(f);
            say(text);
          }}
        />
      )}
      {bulk && page && (
        <BulkChange
          wql={ran}
          total={page.total}
          onClose={() => setBulk(false)}
          onDone={(r) => {
            setBulk(false);
            void run();
            say(
              `Changed ${r.changed.length} issues` +
                (r.failed.length
                  ? `; ${r.failed.length} not changed: ` +
                    r.failed
                      .slice(0, 5)
                      .map((f) => `${f.key} (${f.message})`)
                      .join(", ")
                  : "."),
            );
          }}
        />
      )}
    </div>
  );
}

/** WQLEditor is a query box that suggests fields, operators, values and
 * keywords as one types (a combobox), and shows where a query is wrong. */
function WQLEditor({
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

function BasicBuilder({
  value,
  onChange,
  onRun,
}: {
  value: {
    project: string;
    status: string;
    assignee: string;
    priority: string;
    text: string;
  };
  onChange: (v: typeof value) => void;
  onRun: () => void;
}) {
  const set = (p: Partial<typeof value>) => onChange({ ...value, ...p });
  return (
    <form
      className="work-toolbar"
      onSubmit={(e) => {
        e.preventDefault();
        onRun();
      }}
    >
      <Field label="Project Key">
        <input
          value={value.project}
          maxLength={10}
          onChange={(e) => set({ project: e.target.value.toUpperCase() })}
        />
      </Field>
      <Field label="Status">
        <select
          value={value.status}
          onChange={(e) => set({ status: e.target.value })}
        >
          <option value="">Any</option>
          <option value="To Do">To Do</option>
          <option value="In Progress">In Progress</option>
          <option value="Done">Done</option>
        </select>
      </Field>
      <Field label="Assignee">
        <select
          value={value.assignee}
          onChange={(e) => set({ assignee: e.target.value })}
        >
          <option value="">Anyone</option>
          <option value="me">Me</option>
          <option value="none">Nobody</option>
        </select>
      </Field>
      <Field label="Priority">
        <select
          value={value.priority}
          onChange={(e) => set({ priority: e.target.value })}
        >
          <option value="">Any</option>
          {Object.entries(priorityLabels).map(([k, l]) => (
            <option key={k} value={k}>
              {l}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Words">
        <input
          value={value.text}
          maxLength={200}
          onChange={(e) => set({ text: e.target.value })}
        />
      </Field>
    </form>
  );
}

function SaveFilter({
  wql,
  filter,
  onClose,
  onSaved,
  onRemoved,
}: {
  wql: string;
  filter: SavedFilter | null;
  onClose: () => void;
  onSaved: (f: SavedFilter) => void;
  onRemoved: () => void;
}) {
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
          { ...form, wql, version: filter?.version },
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
    <Modal title={filter ? "Save Filter" : "Save New Filter"} onClose={onClose}>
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
                Confirm Remove Filter
              </Button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                Remove Filter
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={save}>
            Save Filter
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function Subscribe({
  filter,
  onClose,
  onDone,
}: {
  filter: SavedFilter;
  onClose: () => void;
  onDone: (f: SavedFilter, text: string) => void;
}) {
  const [every, setEvery] = useState<string>(
    filter.subscription?.every ?? "day",
  );
  const [only, setOnly] = useState(filter.subscription?.onlyChanges ?? false);
  const [error, setError] = useState("");
  return (
    <Modal title={`Subscribe to ${filter.name}`} onClose={onClose}>
      <div className="work-form">
        <p className="help-text">
          Its results come to your notifications, worked out with your rights
          each time.
        </p>
        <Field label="Send">
          <select value={every} onChange={(e) => setEvery(e.target.value)}>
            <option value="hour">Every Hour</option>
            <option value="day">Every Day</option>
            <option value="week">Every Week</option>
          </select>
        </Field>
        <label>
          <input
            type="checkbox"
            checked={only}
            onChange={(e) => setOnly(e.target.checked)}
          />{" "}
          Only when the number of results changed
        </label>
        <ErrorBox error={error} />
        <div className="form-actions">
          {filter.subscription && (
            <Button
              onClick={async () => {
                try {
                  await searchApi.unsubscribe(filter.id);
                  onDone({ ...filter, subscription: null }, "Unsubscribed.");
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              Unsubscribe
            </Button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            className="primary"
            onClick={async () => {
              try {
                onDone(
                  await searchApi.subscribe(filter.id, every, only),
                  "Subscribed.",
                );
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            Subscribe
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function BulkChange({
  wql,
  total,
  onClose,
  onDone,
}: {
  wql: string;
  total: number;
  onClose: () => void;
  onDone: (r: BulkResult) => void;
}) {
  const [priority, setPriority] = useState("");
  const [assignee, setAssignee] = useState<"" | "none">("");
  const [add, setAdd] = useState("");
  const [remove, setRemove] = useState("");
  const [error, setError] = useState("");
  const labels = (s: string) =>
    s
      .split(/[\s,]+/)
      .map((x) => x.trim())
      .filter(Boolean);
  return (
    <Modal title="Bulk Change" onClose={onClose}>
      <div className="work-form">
        <p className="help-text">
          Changes the {Math.min(total, 200)} issues this search finds
          {total > 200 ? " (narrow it: at most 200 at once)" : ""}, one by one
          with your rights. Issues you may not edit are listed, not changed.
        </p>
        <Field label="Priority">
          <select
            value={priority}
            onChange={(e) => setPriority(e.target.value)}
          >
            <option value="">Keep</option>
            {Object.entries(priorityLabels).map(([k, l]) => (
              <option key={k} value={k}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Assignee">
          <select
            value={assignee}
            onChange={(e) => setAssignee(e.target.value as "" | "none")}
          >
            <option value="">Keep</option>
            <option value="none">Unassign</option>
          </select>
        </Field>
        <Field label="Add Labels" hint="Separated by spaces or commas.">
          <input
            value={add}
            maxLength={500}
            onChange={(e) => setAdd(e.target.value)}
          />
        </Field>
        <Field label="Remove Labels">
          <input
            value={remove}
            maxLength={500}
            onChange={(e) => setRemove(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            className="primary"
            disabled={total > 200}
            onClick={async () => {
              setError("");
              try {
                onDone(
                  await searchApi.bulk({
                    wql,
                    priority: priority || undefined,
                    assigneeId: assignee === "none" ? "" : undefined,
                    addLabels: labels(add),
                    removeLabels: labels(remove),
                  }),
                );
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            Change Issues
          </Button>
        </div>
      </div>
    </Modal>
  );
}
