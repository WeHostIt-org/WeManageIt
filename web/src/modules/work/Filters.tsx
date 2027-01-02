import { useEffect, useState } from "react";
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
import { AskSearch } from "./AIHelpers";
import { BulkChange, bulkText } from "./Bulk";
import { PrintIssues } from "./Print";
import {
  priorityLabels,
  searchApi,
  type IssuePage,
  type SavedFilter,
} from "./model";
import { IssueList } from "./Issues";
import { ItemStar, MarkedOptions } from "./ProjectBadge";
import { FindDuplicates } from "./Duplicates";
import { usePreferences, useVisit, useWorkHash } from "./store";
import { IssueBrowser, ListOptions, listColumns, type Sort } from "./IssueGrid";
import { useCatalog } from "./ui";
import { shareSummary } from "./share";
import { problemOf, SaveFilter, WQLEditor, type WQLProblem } from "./QueryBox";
import { basicToWQL } from "./wql";
import "./work.css";

const pageSize = 50;

function fromHash() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return { filter: q.get("filter") ?? "", wql: q.get("wql") ?? "" };
}

/** WorkFilters searches issues with WQL (or the basic builder), saves,
 * shares and subscribes to filters, exports results and changes them in
 * bulk. Every result is computed with the person's own rights. */
export default function WorkFilters() {
  const query = new URLSearchParams(useWorkHash().split("?")[1] ?? "");
  return query.has("duplicates") ? <FindDuplicates /> : <FilterPage />;
}

function FilterPage() {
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
  // Without a chosen heading the query's own ORDER BY counts.
  const [sort, setSort] = useState<Sort>({ field: "", desc: false });
  const columns = listColumns(usePreferences());
  const catalog = useCatalog();
  const [error, setError] = useState("");
  const [problem, setProblem] = useState<WQLProblem | null>(null);
  const [saving, setSaving] = useState<"save" | "saveAs" | null>(null);
  const [subscribing, setSubscribing] = useState(false);
  const [bulk, setBulk] = useState(false);
  const [printing, setPrinting] = useState<IssuePage | null>(null);
  const [notice, setNotice] = useState("");

  useVisit("filter", current?.id);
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
      .search(text, at, pageSize, sort, columns)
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
  }, [ran, offset, every, sort, columns]);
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
        action={
          <a className="button" href="#Work filters?duplicates=1">
            Find Duplicates
          </a>
        }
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
            <MarkedOptions
              kind="filter"
              items={(filters ?? []).map((f) => ({
                id: f.id,
                label: f.name + (f.mine ? "" : ` (${f.ownerName})`),
              }))}
            />
          </select>
        </Field>
        {current && !every && (
          <ItemStar kind="filter" id={current.id} name={current.name} />
        )}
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
            <>
              <AskSearch onQuery={setWql} />
              <WQLEditor
                value={wql}
                onChange={setWql}
                onRun={search}
                problem={problem}
              />
            </>
          )}
          <div className="form-actions work-actions">
            <Button className="primary" onClick={search}>
              Search
            </Button>
            {current?.mine && (
              <Button onClick={() => setSaving("save")}>Save Filter</Button>
            )}
            <Button onClick={() => setSaving("saveAs")}>
              {current ? "Save as New Filter" : "Save Filter"}
            </Button>
            {current && (
              <Button onClick={() => setSubscribing(true)}>
                {current.subscription ? "Change Subscription" : "Subscribe"}
              </Button>
            )}
            <a className="button" href={exportHref("csv")} download>
              Export CSV
            </a>
            <a className="button" href={exportHref("xlsx")} download>
              Export Spreadsheet
            </a>
            <a className="button" href={exportHref("json")} download>
              Export JSON
            </a>
            <Button
              disabled={!page?.total}
              onClick={async () => {
                try {
                  setPrinting(
                    await searchApi.search(ran, 0, 200, sort, columns),
                  );
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              Print
            </Button>
            <Button onClick={() => setBulk(true)} disabled={!page?.total}>
              Bulk Change
            </Button>
            <ListOptions fields={catalog.fields} />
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
              <IssueBrowser
                page={page}
                label="Search Results"
                fields={catalog.fields}
                projects={catalog.projects ?? []}
                sort={sort}
                onSort={(s) => {
                  setOffset(0);
                  setSort(s);
                }}
                onChanged={() => void run()}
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
      {printing && (
        <PrintIssues
          title={current?.name ?? "Issues"}
          page={printing}
          onDone={() => setPrinting(null)}
        />
      )}
      {bulk && page && (
        <BulkChange
          wql={ran}
          page={page}
          onClose={() => setBulk(false)}
          onDone={(r) => {
            setBulk(false);
            void run();
            say(bulkText(r));
          }}
        />
      )}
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
