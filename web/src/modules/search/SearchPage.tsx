// SearchPage is "search everything" in full (docs/design/search.md §8.3):
// the query bar, a tab per kind of thing searched (a tab sets in:), and
// for resources a facet rail whose facets edit the query text, so the
// query is always the source of truth. The address holds the whole state
// (#Search?q=…&from=…&to=…), so a link reproduces the search for anyone,
// in their own scope.
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { ErrorBox, SectionTitle } from "../../components/ui";
import { message } from "../../lib/api";
import {
  byteToIndex,
  clauses,
  quote,
  searchHash,
  tabOf,
  tabs,
  toggleClause,
  withTab,
  type Destination,
  type Hit,
  type SearchPage as Page,
  type SearchState,
  type SearchTypes,
  type Tab,
} from "../../lib/search";
import { remember, searchGet, SearchError } from "./client";
import QueryBar, { type QueryError } from "./QueryBar";
import SavedSearches from "./SavedSearches";
import TextResults from "./TextResults";
import { TypeIcon } from "./parts";
import { detailQuery, shown } from "../../lib/search-detail";
import { useSearchDetail } from "../../lib/search-detail-sync";
import { titleCase } from "../../lib/workspaces";
import { DetailPicker, HitBody, rowStyle } from "./detail";
import "./search.css";

export default function SearchPage({
  route,
  onOpen,
}: {
  route: SearchState;
  onOpen: (d: Destination) => void;
}) {
  const [state, setState] = useState(route),
    [draft, setDraft] = useState(route.q),
    [types, setTypes] = useState<SearchTypes | null>(null),
    [queryError, setQueryError] = useState<QueryError | null>(null);
  // A new link (from the palette, or Back) replaces what is shown.
  useEffect(() => {
    setState(route);
    setDraft(route.q);
    setQueryError(null);
  }, [route.q, route.from, route.to]);
  useEffect(() => {
    void searchGet<SearchTypes>("/search/types")
      .then(setTypes)
      .catch(() => setTypes(null));
  }, []);
  function apply(next: SearchState) {
    setState(next);
    setDraft(next.q);
    setQueryError(null);
    const hash = searchHash(next);
    if (location.hash !== hash) history.replaceState(null, "", hash);
  }
  // An error's position is a byte offset into the trimmed query.
  function showError(e: SearchError | null) {
    if (!e) return setQueryError(null);
    const lead = state.q.length - state.q.trimStart().length;
    setQueryError({
      message: e.message,
      index: lead + byteToIndex(state.q.trim(), e.at ?? 0),
    });
  }
  const tab = tabOf(state.q);
  // Only tabs whose sources the person may search are offered.
  const shown = tabs.filter(
    (t) =>
      !t.sources.length ||
      (types && t.sources.some((s) => types.sources.includes(s))),
  );
  const tabRefs = useRef<(HTMLButtonElement | null)[]>([]);
  function tabKeys(e: KeyboardEvent, i: number) {
    const by = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
    if (!by && e.key !== "Home" && e.key !== "End") return;
    e.preventDefault();
    const j =
      e.key === "Home"
        ? 0
        : e.key === "End"
          ? shown.length - 1
          : (i + by + shown.length) % shown.length;
    tabRefs.current[j]?.focus();
    choose(shown[j]);
  }
  function choose(t: Tab) {
    apply({ ...state, q: withTab(state.q, t) });
  }
  const scope =
    tab.id === "resources"
      ? "entities"
      : tab.id === "logs"
        ? "logs"
        : "records";
  return (
    <>
      <SectionTitle
        helpDoc="search"
        eyebrow="SEARCH"
        title="Search"
        description="Resources, logs, runs, scripts, the audit trail and alerts: everything you can see, in one query."
        action={
          <SavedSearches
            query={state.q}
            scope={scope}
            onUse={(q) => apply({ ...state, q })}
          />
        }
      />
      <QueryBar
        value={draft}
        types={types}
        error={queryError}
        onChange={(q) => {
          setDraft(q);
          setQueryError(null);
        }}
        onSubmit={(q) => apply({ ...state, q: q.trim() })}
      />
      <div className="search-tabs" role="tablist" aria-label="What to search">
        {shown.map((t, i) => (
          <button
            key={t.id}
            ref={(el) => {
              tabRefs.current[i] = el;
            }}
            type="button"
            role="tab"
            id={"search-tab-" + t.id}
            aria-selected={t.id === tab.id}
            aria-controls="search-panel"
            tabIndex={t.id === tab.id ? 0 : -1}
            onClick={() => choose(t)}
            onKeyDown={(e) => tabKeys(e, i)}
          >
            {t.label}
          </button>
        ))}
      </div>
      <div
        className="search-panel"
        id="search-panel"
        role="tabpanel"
        aria-labelledby={"search-tab-" + tab.id}
      >
        {tab.id === "resources" ? (
          <Resources
            q={state.q}
            types={types}
            onQuery={(q) => apply({ ...state, q })}
            onOpen={onOpen}
            onError={showError}
          />
        ) : (
          <TextResults
            q={state.q}
            from={state.from}
            to={state.to}
            live={tab.id === "logs" || tab.id === "audit"}
            onRange={(from, to) => apply({ ...state, from, to })}
            onOpen={onOpen}
            onError={showError}
          />
        )}
      </div>
    </>
  );
}

// Fields whose facet values are ids are written in the query by name.
const byName = new Set(["server", "workspace", "stack"]);

function Resources({
  q,
  types,
  onQuery,
  onOpen,
  onError,
}: {
  q: string;
  types: SearchTypes | null;
  onQuery: (q: string) => void;
  onOpen: (d: Destination) => void;
  onError: (e: SearchError | null) => void;
}) {
  const [page, setPage] = useState<Page | null>(null),
    [loading, setLoading] = useState(false),
    [more, setMore] = useState(false),
    [error, setError] = useState("");
  const detail = useSearchDetail();
  const visible = shown(detail);
  const ask = detailQuery(detail);
  useEffect(() => {
    setPage(null);
    if (!q.trim()) return;
    const ctl = new AbortController();
    setLoading(true);
    searchGet<Page>(
      "/search/results?facets=1&" + ask + "&q=" + encodeURIComponent(q.trim()),
      ctl.signal,
    )
      .then((p) => {
        setPage(p);
        setError("");
        onError(null);
      })
      .catch((e) => {
        if (ctl.signal.aborted) return;
        setError(e instanceof Error ? message(e) : "Search failed");
        if (e instanceof SearchError && e.status === 400) onError(e);
      })
      .finally(() => !ctl.signal.aborted && setLoading(false));
    return () => ctl.abort();
  }, [q, ask]);
  async function loadMore() {
    if (!page?.nextCursor) return;
    setMore(true);
    try {
      const next = await searchGet<Page>(
        "/search/results?" +
          ask +
          "&q=" +
          encodeURIComponent(q.trim()) +
          "&cursor=" +
          encodeURIComponent(page.nextCursor),
      );
      setPage({
        ...page,
        hits: [...page.hits, ...next.hits],
        nextCursor: next.nextCursor,
      });
    } catch (e) {
      setError(e instanceof Error ? message(e) : "Search failed");
    } finally {
      setMore(false);
    }
  }
  const fieldLabel = (f: string) =>
    types?.common.find((c) => c.name === f)?.label ||
    types?.types.flatMap((t) => t.fields ?? []).find((c) => c.name === f)
      ?.label ||
    (f === "type" ? "Type" : f[0].toUpperCase() + f.slice(1));
  const iconOf = (type: string) =>
    types?.types.find((t) => t.name === type)?.icon;
  const open = (h: Hit) => {
    remember(h.type, h.id);
    onOpen({ kind: "hit", hit: h });
  };
  if (!q.trim())
    return (
      <p className="muted search-hint">
        Search by name, or narrow with fields such as{" "}
        <code>type:container state:exited</code>.
      </p>
    );
  // Results grouped by type, in the order their best result ranks, each
  // with its count in the person's scope.
  const groups: { type: string; hits: Hit[] }[] = [];
  for (const h of page?.hits ?? []) {
    const g = groups.find((x) => x.type === h.type);
    if (g) g.hits.push(h);
    else groups.push({ type: h.type, hits: [h] });
  }
  const countOf = (type: string) =>
    page?.facets?.type?.find((f) => f.value === type)?.count;
  const labelOf = (type: string) =>
    titleCase(types?.types.find((t) => t.name === type)?.label ?? type);
  const facets = Object.entries(page?.facets ?? {}).filter(
    ([, list]) => list.length,
  );
  return (
    <div className="search-results-layout">
      {facets.length > 0 && (
        <nav className="facet-rail" aria-label="Narrow the results">
          {facets.map(([field, list]) => (
            <section key={field}>
              <h3>{fieldLabel(field)}</h3>
              <ul>
                {list.map((f) => {
                  const value =
                    byName.has(field) && f.label ? f.label : f.value;
                  const on = clauses(q, field).includes(value);
                  return (
                    <li key={f.value}>
                      <button
                        type="button"
                        aria-pressed={on}
                        title={`${on ? "Remove" : "Add"} ${field}:${quote(value)}`}
                        onClick={() => onQuery(toggleClause(q, field, value))}
                      >
                        <span>{f.label || f.value}</span>
                        <span className="facet-count">
                          {f.count.toLocaleString()}
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
        </nav>
      )}
      <div className="search-hits">
        {page?.rebuilding && (
          <p className="notice">Index rebuilding: results may be incomplete</p>
        )}
        <ErrorBox error={error} />
        <p className="search-status" role="status">
          {loading
            ? "Searching…"
            : page
              ? page.total
                ? `${page.total.toLocaleString()} ${page.total === 1 ? "result" : "results"}`
                : "No matches."
              : ""}
        </p>
        <DetailPicker types={types} compact />
        {groups.map((g) => {
          const count = countOf(g.type) ?? g.hits.length;
          const head = "search-type-" + g.type.replace(/[^a-z0-9-]/gi, "-");
          return (
            <section key={g.type} className="hit-group" aria-labelledby={head}>
              <h3 id={head} className="search-group">
                {labelOf(g.type)}
                <span className="search-group-count">
                  <span className="sr-only">, </span>
                  {count.toLocaleString()}
                  <span className="sr-only">
                    {count === 1 ? " result" : " results"}
                  </span>
                </span>
              </h3>
              <ul className="hit-list">
                {g.hits.map((h) => {
                  const idBase =
                    "hit-" + (h.type + "-" + h.id).replace(/[^a-z0-9-]/gi, "-");
                  return (
                    <li key={h.type + "/" + h.id}>
                      <button
                        type="button"
                        className="hit-row"
                        style={rowStyle(visible)}
                        onClick={() => open(h)}
                      >
                        <span className="hit-icon">
                          <TypeIcon icon={iconOf(h.type)} size={18} />
                        </span>
                        <HitBody
                          hit={h}
                          set={visible}
                          types={types}
                          idBase={idBase}
                        />
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          );
        })}
        {page?.nextCursor && (
          <button type="button" onClick={loadMore} disabled={more}>
            {more ? "Loading…" : "Load More"}
          </button>
        )}
      </div>
    </div>
  );
}
