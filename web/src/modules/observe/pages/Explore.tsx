import { LoadingPlaceholder } from "../../../components/Skeleton";
// Explore (#observe/explore?ds=&queries=&from=&to=&split=): pick a data
// source, write queries with the language's builder or code, run them
// (Shift+Enter) and read the results by type: graph and table for
// metrics, volume and lines (with live tail) for logs, search and the
// waterfall for traces, the timeline and flame graph for profiles. Two
// panes can sit side by side on one time range.
import { useEffect, useMemo, useRef, useState } from "react";
import {
  Columns2,
  History,
  LayoutGrid,
  Pause,
  Play,
  Radio,
  ScanSearch,
  ScrollText,
  Shapes,
  BookMarked,
  BookmarkPlus,
  Star,
  Trash2,
  X,
} from "lucide-react";
import { api, message, type User } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import {
  ResourceHeader,
  Status,
  Tabs,
  Ago,
} from "../../../components/workspace";
import {
  loadDashboard,
  loadDashboards,
  newID,
  type DashboardSummary,
} from "../../dashboard/model";
import {
  absolute,
  download,
  errorsOf,
  exploreHash,
  fieldOf,
  framesOf,
  hashParams,
  loadSources,
  rowsOf,
  runQuery,
  toCSV,
  durationText,
  type Datasource,
  type ExploreState,
  type Frame,
  type QueryResponse,
  type Range,
  type Target,
  UID,
} from "./api";
import { LibraryPicker, queryText, SaveQueryDialog } from "./library";
import { LogPatterns, withFilter } from "./patterns";
import { FrameTable, TimePicker, useLoad, Viz } from "./common";
import { isProfilesSource, newTarget, QueryList } from "./QueryEditors";
import { isFlameFrame } from "../profiles/flame";
import {
  objectsIn,
  RelatedDialog,
  RelatedStrip,
  servicesIn,
  useDeploys,
} from "../Related";
import { isBlank, StarterQueries } from "./starters";
import { formatDateTime } from "../../../lib/datetime";
import { poll } from "../../../lib/poll";
import { RefreshPicker } from "../../dashboard/Toolbar";
import {
  clampRefresh,
  refreshMsOf,
  useLiveSettings,
} from "../../dashboard/live";
import { LiveAnnouncer } from "../../dashboard/LiveStatus";
import "../editor/observe-editor.css";
import { HelpTip } from "../../../components/HelpTip";

type Pane = { ds: string; queries: Target[] };

function stateFromHash(): Partial<ExploreState> {
  const p = hashParams();
  const parse = <T,>(s: string | null): T | undefined => {
    if (!s) return undefined;
    try {
      return JSON.parse(s) as T;
    } catch {
      return undefined;
    }
  };
  return {
    ds: p.get("ds") ?? undefined,
    queries:
      parse<Target[]>(p.get("queries")) ??
      (p.get("q")
        ? [
            {
              refId: "A",
              datasource: { uid: p.get("ds") ?? "" },
              expr: p.get("q"),
            },
          ]
        : undefined),
    range: { from: p.get("from") ?? "now-1h", to: p.get("to") ?? "now" },
    split: parse<Pane>(p.get("split")) ?? null,
  };
}

export default function Explore({ user }: { user: User }) {
  const sources = useLoad(loadSources, [], {
    keys: ["api:/observe/datasources", "api:/observe/storage"],
  });
  const initial = useMemo(stateFromHash, []);
  const [range, setRange] = useState<Range>(
    initial.range ?? { from: "now-1h", to: "now" },
  );
  const [panes, setPanes] = useState<Pane[]>(() => {
    const first: Pane = {
      ds: initial.ds ?? "",
      queries: initial.queries ?? [],
    };
    return initial.split ? [first, initial.split] : [first];
  });
  const [runAll, setRunAll] = useState(0);
  const [history, setHistory] = useState<number | null>(null);
  // Live updates: run the queries again every interval (at or above the
  // instance's minimum) while the range ends now, the page is visible and
  // they are not paused.
  const liveSettings = useLiveSettings();
  const [refresh, setRefresh] = useState("");
  const [paused, setPaused] = useState(false);
  const relative = range.to.trim().startsWith("now");
  const refreshMs =
    paused || !relative
      ? 0
      : refreshMsOf(clampRefresh(refresh, liveSettings.minRefreshSeconds));
  useEffect(() => {
    if (!refreshMs) return;
    return poll(() => setRunAll((n) => n + 1), refreshMs);
  }, [refreshMs]);
  // Fill in a data source and a first query once the list is known.
  useEffect(() => {
    const list = sources.data;
    if (!list?.length) return;
    setPanes((ps) =>
      ps.map((p) => {
        const ds =
          list.find((s) => s.uid === p.ds) ??
          list.find((s) => s.isDefault) ??
          list.find((s) => s.uid === "wmi-metrics") ??
          list[0];
        return {
          ds: ds.uid,
          queries: p.queries.length
            ? p.queries.map((q) => ({
                ...q,
                datasource: {
                  ...(q.datasource ?? {}),
                  uid: q.datasource?.uid || ds.uid,
                },
              }))
            : [newTarget(ds)],
        };
      }),
    );
    if (initial.queries?.length) setRunAll((n) => n + 1);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sources.data]);
  // The address keeps the state, so a link reopens the same view.
  useEffect(() => {
    if (!panes[0]?.ds) return;
    const hash = exploreHash({
      ds: panes[0].ds,
      queries: panes[0].queries,
      range,
      split: panes[1] ?? null,
    });
    if (location.hash !== hash) history_replace(hash);
  }, [panes, range]);
  // A link followed while Explore is open replaces its state.
  useEffect(() => {
    const follow = () => {
      if (!location.hash.startsWith("#observe/explore")) return;
      const s = stateFromHash();
      const current = exploreHash({
        ds: panes[0]?.ds,
        queries: panes[0]?.queries,
        range,
        split: panes[1] ?? null,
      });
      if (location.hash === current) return;
      if (s.range) setRange(s.range);
      if (s.ds || s.queries)
        setPanes([
          { ds: s.ds ?? panes[0]?.ds ?? "", queries: s.queries ?? [] },
          ...(s.split ? [s.split] : []),
        ]);
      setRunAll((n) => n + 1);
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  });
  const list = sources.data ?? [];
  return (
    <div className="workspace-page ox-page ox-explore">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Explore" }]}
        title="Explore"
        actions={
          <>
            <TimePicker
              value={range}
              onChange={(r) => {
                setRange(r);
                setRunAll((n) => n + 1);
              }}
              onRefresh={() => setRunAll((n) => n + 1)}
            />
            <div className="ox-live" data-tour="explore-live">
              <RefreshPicker
                value={refresh}
                onChange={(v) => {
                  setRefresh(v);
                  setPaused(false);
                }}
                onRefresh={() => setRunAll((n) => n + 1)}
                busy={false}
                hideRefresh
                minSeconds={liveSettings.minRefreshSeconds}
                paused={paused}
                onPause={setPaused}
              />
              {refresh && !relative && (
                <p className="help-text">
                  Live updates need a time range that ends now.
                </p>
              )}
              <LiveAnnouncer
                refresh={relative ? refresh : ""}
                paused={paused}
                streaming={false}
                stale={false}
              />
            </div>
            <button
              type="button"
              aria-pressed={panes.length > 1}
              onClick={() =>
                setPanes((ps) =>
                  ps.length > 1
                    ? [ps[0]]
                    : [
                        ps[0],
                        {
                          ds: ps[0].ds,
                          queries: ps[0].queries.map((q) => ({ ...q })),
                        },
                      ],
                )
              }
            >
              <Columns2 size={16} aria-hidden="true" />
              {panes.length > 1 ? "Close Split" : "Split"}
            </button>
            <button
              type="button"
              data-tour="explore-history"
              onClick={() => setHistory(0)}
            >
              <History size={16} aria-hidden="true" /> Query History
            </button>
          </>
        }
      />
      <ErrorBox error={sources.error} />
      {!sources.data && !sources.error && (
        <LoadingPlaceholder label="Loading data sources…" />
      )}
      {sources.data && list.length === 0 && (
        <Empty title="No Data Sources You May Query">
          An administrator adds data sources, or grants your groups access to
          them.
        </Empty>
      )}
      {list.length > 0 && (
        <div className={panes.length > 1 ? "ox-split" : undefined}>
          {panes.map((p, i) => (
            <ExplorePane
              key={i}
              index={i}
              split={panes.length > 1}
              sources={list}
              pane={p}
              range={range}
              runAll={runAll}
              refreshMs={refreshMs}
              user={user}
              onChange={(n) =>
                setPanes((ps) => ps.map((x, j) => (j === i ? n : x)))
              }
              onRange={(r) => {
                setRange(r);
                setRunAll((n) => n + 1);
              }}
              onClose={
                panes.length > 1
                  ? () => setPanes((ps) => ps.filter((_, j) => j !== i))
                  : undefined
              }
              openHistory={() => setHistory(i)}
            />
          ))}
        </div>
      )}
      {history !== null && (
        <HistoryDrawer
          sources={list}
          onClose={() => setHistory(null)}
          onUse={(ds, queries) => {
            setPanes((ps) =>
              ps.map((x, j) => (j === history ? { ds, queries } : x)),
            );
            setHistory(null);
            setRunAll((n) => n + 1);
          }}
        />
      )}
    </div>
  );
}

function history_replace(hash: string) {
  history.replaceState(history.state, "", hash);
}

type Kind = "metrics" | "logs" | "traces" | "table" | "profiles";

function resultKind(ds: Datasource | undefined, frames: Frame[]): Kind {
  if (isProfilesSource(ds) || frames.some(isFlameFrame)) return "profiles";
  if (
    frames.some(
      (f) =>
        f.meta?.type === "logs" ||
        f.meta?.preferredVisualisationType === "logs",
    )
  )
    return "logs";
  if (
    frames.some(
      (f) =>
        f.meta?.type === "trace" ||
        (fieldOf(f, "traceID") && fieldOf(f, "rootService")),
    )
  )
    return "traces";
  if (ds?.queryLanguage === "traceql") return "traces";
  if (frames.some((f) => f.fields.some((x) => x.type === "time")))
    return "metrics";
  if (frames.length) return "table";
  return ds?.queryLanguage === "logql" ? "logs" : "metrics";
}

// logSelector reads a log query's selector and filters, for a volume query.
function volumeQuery(expr: string, range: Range) {
  const { from, to } = absolute(range);
  const step = Math.max(10, Math.round((to - from) / 1000 / 60));
  return `sum by (level) (count_over_time(${expr.trim()} [${step}s]))`;
}

function ExplorePane({
  index,
  split,
  sources,
  pane,
  range,
  runAll,
  refreshMs,
  user,
  onChange,
  onRange,
  onClose,
  openHistory,
}: {
  index: number;
  split: boolean;
  sources: Datasource[];
  pane: Pane;
  range: Range;
  runAll: number;
  refreshMs: number;
  user: User;
  onChange: (p: Pane) => void;
  onRange: (r: Range) => void;
  onClose?: () => void;
  openHistory: () => void;
}) {
  const ds = sources.find((s) => s.uid === pane.ds);
  const [res, setRes] = useState<QueryResponse | null>(null);
  const [volume, setVolume] = useState<QueryResponse | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [took, setTook] = useState<number | null>(null);
  const [ranAt, setRanAt] = useState<number | null>(null);
  const [view, setView] = useState<"graph" | "table">("graph");
  const [inspect, setInspect] = useState(false);
  const [adding, setAdding] = useState(false);
  const [trace, setTrace] = useState<{
    id: string;
    frames: Frame[];
    error: string;
  } | null>(null);
  const [tail, setTail] = useState(false);
  const [live, setLive] = useState<Frame | null>(null);
  const [more, setMore] = useState(false);
  const [saving, setSaving] = useState(false);
  const [inserting, setInserting] = useState(false);
  const [logView, setLogView] = useState<"lines" | "patterns">("lines");
  const [again, setAgain] = useState(0);
  const abort = useRef<AbortController | null>(null);
  const sent = useRef<{ body: unknown } | null>(null);
  const run = async () => {
    if (!ds) return;
    const queries = pane.queries.filter((q) => !q.hide);
    if (!queries.length) return;
    abort.current?.abort();
    const ctl = new AbortController();
    abort.current = ctl;
    setBusy(true);
    setError("");
    setTrace(null);
    const body = {
      from: range.from,
      to: range.to,
      queries: queries.map((q) => ({
        ...q,
        datasource: { uid: ds.uid, type: ds.kind },
      })),
      refreshMs: refreshMs || undefined,
    };
    sent.current = { body };
    const started = performance.now();
    try {
      const r = await runQuery(body, ctl.signal);
      setRes(r);
      setTook(performance.now() - started);
      setRanAt(Date.now());
      void api("/observe/history", "POST", {
        datasource: ds.uid,
        queries,
      }).catch(() => {});
      // Logs get a volume histogram over the same selector.
      if (resultKind(ds, framesOf(r)) === "logs") {
        const expr = String(queries[0].expr ?? "");
        if (expr)
          void runQuery(
            {
              from: range.from,
              to: range.to,
              queries: [
                {
                  refId: "volume",
                  datasource: { uid: ds.uid },
                  expr: volumeQuery(expr, range),
                  legendFormat: "{{level}}",
                },
              ],
            },
            ctl.signal,
          )
            .then(setVolume)
            .catch(() => setVolume(null));
      } else setVolume(null);
    } catch (e) {
      if ((e as Error).name !== "AbortError") setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => {
    if (runAll > 0) void run();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runAll]);
  // A change made from the results (a pattern filter, a library query)
  // runs once the new queries are in place.
  useEffect(() => {
    if (again > 0) void run();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [again]);
  const firstLog = pane.queries.find((q) => !q.hide);
  const addLineFilter = (filter: string) => {
    if (!firstLog) return;
    onChange({
      ...pane,
      queries: pane.queries.map((q) =>
        q === firstLog
          ? { ...q, expr: withFilter(String(q.expr ?? ""), filter) }
          : q,
      ),
    });
    setLogView("lines");
    setAgain((n) => n + 1);
  };
  const frames = framesOf(res);
  const kind = resultKind(ds, frames);
  // Live tail streams new lines for the first log query.
  useEffect(() => {
    if (!tail || !ds) return;
    const expr = String(pane.queries[0]?.expr ?? "");
    const es = new EventSource(
      `/api/observe/tail?query=${encodeURIComponent(expr)}`,
      { withCredentials: true },
    );
    const frame: Frame = {
      meta: { type: "logs" },
      fields: [
        { name: "timestamp", type: "time", values: [] },
        { name: "body", type: "string", values: [] },
        { name: "severity", type: "string", values: [] },
        { name: "labels", type: "other", values: [] },
        { name: "traceId", type: "string", values: [] },
      ],
    };
    setLive({ ...frame });
    es.addEventListener("line", (ev) => {
      try {
        const l = JSON.parse((ev as MessageEvent).data);
        const labels = Object.fromEntries(
          (l.labels ?? []).map((x: { name: string; value: string }) => [
            x.name,
            x.value,
          ]),
        );
        const add = [
          Math.round(Number(l.t) / 1e6),
          l.body ?? "",
          l.severity ?? "",
          labels,
          l.traceId ?? "",
        ];
        frame.fields.forEach((f, i) => {
          f.values.unshift(add[i]);
          if (f.values.length > 1000) f.values.pop();
        });
        setLive({
          ...frame,
          fields: frame.fields.map((f) => ({ ...f, values: [...f.values] })),
        });
      } catch {
        /* A line that cannot be read is skipped. */
      }
    });
    es.addEventListener("end", () => setTail(false));
    es.onerror = () => {
      setError(
        "Live tail stopped: the stream closed or the query is not a log query.",
      );
      setTail(false);
    };
    return () => es.close();
  }, [tail, ds?.uid]);
  // Load more reads older lines: the same query up to the oldest line shown.
  const loadMore = async () => {
    if (!ds || !res) return;
    const logs = frames.find((f) => f.meta?.type === "logs");
    const ts = logs
      ? (fieldOf(logs, "timestamp") ??
        logs.fields.find((f) => f.type === "time"))
      : undefined;
    if (!logs || !ts?.values.length) return;
    const oldest = Math.min(...ts.values.filter((v) => typeof v === "number"));
    const cursor = logs.meta?.custom?.cursor;
    setMore(true);
    try {
      const queries = pane.queries
        .filter((q) => !q.hide)
        .slice(0, 1)
        .map((q) => ({
          ...q,
          ...(cursor ? { cursor } : {}),
          datasource: { uid: ds.uid },
        }));
      const r = await runQuery({
        from: range.from,
        to: String(oldest - 1),
        queries,
      });
      const next = framesOf(r).find((f) => f.meta?.type === "logs");
      if (next && rowsOf(next)) {
        const merged: Frame = {
          ...logs,
          meta: { ...logs.meta, custom: next.meta?.custom },
          fields: logs.fields.map((f) => ({
            ...f,
            values: [...f.values, ...(fieldOf(next, f.name)?.values ?? [])],
          })),
        };
        const refId = logs.refId ?? "A";
        setRes((old) => {
          if (!old?.results?.[refId]) return old;
          return {
            ...old,
            results: {
              ...old.results,
              [refId]: {
                ...old.results[refId],
                frames: old.results[refId].frames.map((f) =>
                  f === logs ? merged : f,
                ),
              },
            },
          };
        });
      } else setError("There are no older lines in this time range.");
    } catch (e) {
      setError(message(e));
    } finally {
      setMore(false);
    }
  };
  const openTrace = async (id: string) => {
    setTrace({ id, frames: [], error: "" });
    try {
      const f = await api<Frame[]>(`/observe/traces/${encodeURIComponent(id)}`);
      setTrace({ id, frames: f, error: "" });
    } catch (e) {
      setTrace({ id, frames: [], error: message(e) });
    }
  };
  // Objects the results' labels name: offered under Related, and their
  // deploys marked on the charts.
  const objects = useMemo(
    () => objectsIn(kind === "logs" && tail && live ? [live] : frames),
    [res, live, kind, tail],
  );
  const services = useMemo(
    () => servicesIn(kind === "logs" && tail && live ? [live] : frames),
    [res, live, kind, tail],
  );
  const deploys = useDeploys(objects.slice(0, 5), range);
  const [related, setRelated] = useState<Record<string, string> | null>(null);
  const errors = errorsOf(res);
  const notices = frames.flatMap((f) => f.meta?.notices ?? []);
  const title = split ? `Pane ${index + 1}` : "Results";
  return (
    <section
      className="rpanel ox-pane"
      data-tour="explore-queries"
      aria-label={split ? `Explore pane ${index + 1}` : "Explore"}
    >
      <header>
        <h2>{split ? `Pane ${index + 1}` : "Queries"}</h2>
        <div className="rpanel-aside">
          <label className="ox-ds">
            <span>Data source</span>
            <select
              value={pane.ds}
              onChange={(e) => {
                const next = sources.find((s) => s.uid === e.target.value);
                if (!next) return;
                setRes(null);
                setVolume(null);
                setTail(false);
                onChange({ ds: next.uid, queries: [newTarget(next)] });
              }}
            >
              {sources.map((s) => (
                <option key={s.uid} value={s.uid}>
                  {s.name}
                  {s.isDefault ? " (default)" : ""}
                </option>
              ))}
            </select>
          </label>
          {onClose && (
            <button
              type="button"
              className="icon-button"
              aria-label={`Close pane ${index + 1}`}
              onClick={onClose}
            >
              <X size={18} />
            </button>
          )}
        </div>
      </header>
      <div className="rpanel-body">
        {ds && (
          <QueryList
            ds={ds}
            targets={pane.queries}
            onChange={(q) => onChange({ ...pane, queries: q })}
            onRun={() => void run()}
          />
        )}
        <div className="button-row ox-run">
          <button
            type="button"
            className={index === 0 ? "primary" : undefined}
            onClick={() => void run()}
            disabled={busy || !ds}
          >
            <Play size={16} aria-hidden="true" />
            {busy ? "Running…" : "Run Queries"}
          </button>
          <span className="muted ox-small">Shift+Enter</span>
          {busy && (
            <button type="button" onClick={() => abort.current?.abort()}>
              Cancel
            </button>
          )}
          {res && (
            <>
              <button type="button" onClick={() => setInspect(true)}>
                <ScanSearch size={16} aria-hidden="true" /> Inspect
              </button>
              <button type="button" onClick={() => setAdding(true)}>
                <LayoutGrid size={16} aria-hidden="true" /> Add to Dashboard
              </button>
            </>
          )}
          <button type="button" onClick={openHistory}>
            <History size={16} aria-hidden="true" /> History
          </button>
          <button
            type="button"
            onClick={() => setSaving(true)}
            disabled={!ds || !pane.queries.some((q) => queryText(q).trim())}
          >
            <BookmarkPlus size={16} aria-hidden="true" /> Save to Library
          </button>
          <button type="button" onClick={() => setInserting(true)}>
            <BookMarked size={16} aria-hidden="true" /> Insert From Library
          </button>
          {ranAt && (
            <span className="muted ox-small" role="status">
              Ran <Ago at={ranAt} />
              {took !== null ? ` in ${durationText(took)}` : ""}
            </span>
          )}
        </div>
        <ErrorBox error={error} />
        {errors.map((e) => (
          <p className="ox-field-error" role="alert" key={e}>
            {e}
          </p>
        ))}
        {notices.map((n, i) => (
          <p className="ox-note" key={i}>
            <Status
              tone={
                n.severity === "error"
                  ? "bad"
                  : n.severity === "warning"
                    ? "warn"
                    : "neutral"
              }
            >
              {n.text}
            </Status>
          </p>
        ))}
        {ds && !res && !busy && pane.queries.every(isBlank) && (
          <StarterQueries
            ds={ds}
            onUse={(t) => {
              onChange({ ...pane, queries: [t] });
              setAgain((n) => n + 1);
            }}
          />
        )}
        {res && !frames.length && !errors.length && (
          <p className="muted">No data in this time range.</p>
        )}
        {res && frames.length > 0 && kind === "metrics" && (
          <div className="ox-results">
            <div
              className="button-row"
              role="group"
              aria-label="Show results as"
            >
              <button
                type="button"
                aria-pressed={view === "graph"}
                onClick={() => setView("graph")}
              >
                Graph
              </button>
              <button
                type="button"
                aria-pressed={view === "table"}
                onClick={() => setView("table")}
              >
                Table
              </button>
            </div>
            {view === "graph" ? (
              <Viz
                type="timeseries"
                title={title}
                frames={frames}
                range={range}
                height={320}
                onRange={onRange}
                annotations={deploys.annotations}
              />
            ) : (
              frames.map((f, i) => <FrameTable key={i} frame={f} />)
            )}
          </div>
        )}
        {res && objects.length + services.length > 0 && (
          <RelatedStrip
            objects={objects}
            services={services}
            onOpen={setRelated}
          />
        )}
        {res &&
          frames.length > 0 &&
          kind === "table" &&
          frames.map((f, i) => <FrameTable key={i} frame={f} />)}
        {kind === "logs" && (res || live) && (
          <div className="ox-results">
            {volume && framesOf(volume).length > 0 && (
              <Viz
                type="timeseries"
                title="Log Volume by Level"
                frames={framesOf(volume)}
                range={range}
                height={140}
                onRange={onRange}
                annotations={deploys.annotations}
                fieldConfig={{
                  defaults: {
                    custom: {
                      drawStyle: "bars",
                      stacking: { mode: "normal" },
                      fillOpacity: 80,
                    },
                  },
                  overrides: [],
                }}
              />
            )}
            {ds?.uid === UID.logs && !tail && (
              <div
                className="button-row"
                role="group"
                aria-label="Show the logs as"
              >
                <button
                  type="button"
                  aria-pressed={logView === "lines"}
                  onClick={() => setLogView("lines")}
                >
                  <ScrollText size={16} aria-hidden="true" /> Lines
                </button>
                <button
                  type="button"
                  aria-pressed={logView === "patterns"}
                  onClick={() => setLogView("patterns")}
                >
                  <Shapes size={16} aria-hidden="true" /> Patterns
                </button>
              </div>
            )}
            {logView === "patterns" && ds?.uid === UID.logs && !tail ? (
              <LogPatterns
                uid={ds.uid}
                expr={String(firstLog?.expr ?? "")}
                range={range}
                run={runAll + again}
                onFilter={addLineFilter}
              />
            ) : (
              <>
                <div className="button-row">
                  <button
                    type="button"
                    aria-pressed={tail}
                    onClick={() => setTail(!tail)}
                  >
                    {tail ? (
                      <Pause size={16} aria-hidden="true" />
                    ) : (
                      <Radio size={16} aria-hidden="true" />
                    )}
                    {tail ? "Stop Live Tail" : "Live Tail"}
                  </button>
                  {tail && <Status tone="good">Streaming new lines</Status>}
                  {!tail && res && (
                    <button
                      type="button"
                      onClick={() => void loadMore()}
                      disabled={more}
                    >
                      {more ? "Loading older lines…" : "Load Older Lines"}
                    </button>
                  )}
                </div>
                <Viz
                  type="logs"
                  title={tail ? "Live Lines" : "Log Lines"}
                  frames={
                    tail && live
                      ? [live]
                      : frames.filter(
                          (f) =>
                            f.meta?.type === "logs" ||
                            !f.fields.some((x) => x.type === "number"),
                        )
                  }
                  range={range}
                  height={480}
                  fill
                  options={{
                    showTime: true,
                    wrapLogMessage: true,
                    sortOrder: "Descending",
                  }}
                  onOpenTrace={(id) => void openTrace(id)}
                  onRelated={setRelated}
                />
              </>
            )}
          </div>
        )}
        {res && kind === "traces" && (
          <div className="ox-results">
            {frames.some((f) => f.meta?.type === "trace") ? (
              <Viz
                type="traces"
                title="Trace"
                frames={frames.filter((f) => f.meta?.type === "trace")}
                range={range}
                height={520}
                fill
                onRelated={setRelated}
              />
            ) : (
              frames.map((f, i) => (
                <TraceSearch
                  key={i}
                  frame={f}
                  onOpen={(id) => void openTrace(id)}
                />
              ))
            )}
          </div>
        )}
        {res && kind === "profiles" && frames.length > 0 && (
          <div className="ox-results">
            {frames.some(
              (f) =>
                !isFlameFrame(f) && f.fields.some((x) => x.type === "time"),
            ) && (
              <Viz
                type="timeseries"
                title={`${title}: Profile Timeline`}
                frames={frames.filter((f) => !isFlameFrame(f))}
                range={range}
                height={150}
                onRange={onRange}
                annotations={deploys.annotations}
                fieldConfig={{
                  defaults: {
                    unit: profileUnit(frames),
                    custom: { fillOpacity: 18 },
                  },
                  overrides: [],
                }}
              />
            )}
            {frames.some(isFlameFrame) && (
              <Viz
                type="flamegraph"
                title={`${title}: Flame Graph`}
                frames={frames.filter(isFlameFrame)}
                range={range}
                height={620}
                fill
              />
            )}
          </div>
        )}
        {trace && (
          <section className="ox-trace" aria-label={`Trace ${trace.id}`}>
            <header className="ox-row-head">
              <h3>Trace {trace.id}</h3>
              <button type="button" onClick={() => setTrace(null)}>
                Close Trace
              </button>
            </header>
            <ErrorBox error={trace.error} />
            {!trace.error && !trace.frames.length && (
              <LoadingPlaceholder label="Loading the trace…" kind="detail" />
            )}
            {trace.frames.length > 0 && (
              <Viz
                type="traces"
                title={`Trace ${trace.id}`}
                frames={trace.frames}
                range={range}
                height={520}
                fill
                onRelated={setRelated}
              />
            )}
          </section>
        )}
      </div>
      {inspect && res && (
        <Inspector
          response={res}
          request={sent.current?.body}
          took={took}
          onClose={() => setInspect(false)}
        />
      )}
      {related && (
        <RelatedDialog
          labels={related}
          range={range}
          onClose={() => setRelated(null)}
        />
      )}
      {saving && ds && (
        <SaveQueryDialog
          ds={ds}
          queries={pane.queries.filter((q) => queryText(q).trim())}
          onClose={() => setSaving(false)}
        />
      )}
      {inserting && (
        <LibraryPicker
          sources={sources}
          ds={ds?.uid}
          useLabel="Use in Explore"
          onClose={() => setInserting(false)}
          onUse={(s) => {
            setInserting(false);
            if (!sources.some((x) => x.uid === s.datasourceUid)) {
              setError("You may not query this saved query's data source.");
              return;
            }
            setRes(null);
            setVolume(null);
            setTail(false);
            onChange({
              ds: s.datasourceUid,
              queries: s.queries.map((q) => ({
                ...q,
                datasource: { uid: s.datasourceUid, type: s.datasourceType },
              })),
            });
            setAgain((n) => n + 1);
          }}
        />
      )}
      {adding && ds && (
        <AddToDashboard
          ds={ds}
          queries={pane.queries}
          type={
            kind === "profiles"
              ? "obs.flamegraph"
              : kind === "logs"
                ? "obs.logs"
                : kind === "table"
                  ? "obs.table"
                  : kind === "traces"
                    ? "obs.table"
                    : "obs.timeseries"
          }
          user={user}
          onClose={() => setAdding(false)}
        />
      )}
    </section>
  );
}

// profileUnit reads the panel unit of a profile result's timeline.
function profileUnit(frames: Frame[]) {
  const u = String(frames.find(isFlameFrame)?.meta?.custom?.unit ?? "");
  return u === "nanoseconds" ? "ns" : u === "bytes" ? "bytes" : "short";
}

// TraceSearch lists found traces with a button to open each.
export function TraceSearch({
  frame,
  onOpen,
}: {
  frame: Frame;
  onOpen: (id: string) => void;
}) {
  const n = rowsOf(frame);
  const col = (name: string) => fieldOf(frame, name)?.values ?? [];
  const ids = col("traceID");
  if (!ids.length) return <FrameTable frame={frame} />;
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Traces found"
    >
      <table className="ox-table">
        <caption className="ox-caption">
          {n} {n === 1 ? "trace" : "traces"} found
        </caption>
        <thead>
          <tr>
            <th scope="col">Trace</th>
            <th scope="col">Started</th>
            <th scope="col">Root Service</th>
            <th scope="col">Root Span</th>
            <th scope="col" className="num">
              Duration
            </th>
            <th scope="col" className="num">
              Spans
            </th>
            <th scope="col">Errors</th>
          </tr>
        </thead>
        <tbody>
          {ids.map((id, i) => {
            const errs = Number(col("errors")[i] ?? 0);
            return (
              <tr key={String(id) + i}>
                <th scope="row">
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => onOpen(String(id))}
                  >
                    {String(id).slice(0, 16)}
                  </button>
                </th>
                <td>
                  {col("start")[i]
                    ? formatDateTime(Number(col("start")[i]))
                    : "Unknown"}
                </td>
                <td>{String(col("rootService")[i] ?? "")}</td>
                <td>{String(col("rootName")[i] ?? "")}</td>
                <td className="num">
                  {durationText(Number(col("durationMs")[i]))}
                </td>
                <td className="num">{String(col("spans")[i] ?? "")}</td>
                <td>
                  {errs > 0 ? (
                    <Status tone="bad">{errs} failed</Status>
                  ) : (
                    <Status tone="good">None</Status>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

// Inspector shows the data, stats, the executed query and the JSON.
export function Inspector({
  response,
  request,
  took,
  onClose,
}: {
  response: QueryResponse;
  request?: unknown;
  took?: number | null;
  onClose: () => void;
}) {
  const frames = framesOf(response);
  const [tab, setTab] = useState("data");
  const [pick, setPick] = useState(0);
  const frame = frames[pick];
  return (
    <Modal title="Inspector" onClose={onClose} wide>
      <Tabs
        label="Inspector"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "data", label: "Data", badge: frames.length },
          { id: "stats", label: "Stats" },
          { id: "query", label: "Query" },
          { id: "json", label: "JSON" },
        ]}
      >
        {tab === "data" && (
          <div className="ox-inspect">
            {frames.length === 0 ? (
              <p className="muted">No frames.</p>
            ) : (
              <>
                <div className="ox-options">
                  <label>
                    Frame
                    <select
                      value={pick}
                      onChange={(e) => setPick(Number(e.target.value))}
                    >
                      {frames.map((f, i) => (
                        <option key={i} value={i}>
                          {f.name || `${f.refId ?? ""} ${i + 1}`} ({rowsOf(f)}{" "}
                          rows)
                        </option>
                      ))}
                    </select>
                  </label>
                  <button
                    type="button"
                    onClick={() =>
                      frame &&
                      download(
                        `${frame.name || frame.refId || "data"}.csv`,
                        toCSV(frame),
                      )
                    }
                  >
                    Download CSV
                  </button>
                </div>
                {frame && <FrameTable frame={frame} />}
              </>
            )}
          </div>
        )}
        {tab === "stats" && (
          <dl className="facts">
            <div>
              <dt>Total request time</dt>
              <dd>{took ? durationText(took) : "Unknown"}</dd>
            </div>
            <div>
              <dt>Frames</dt>
              <dd>{frames.length}</dd>
            </div>
            <div>
              <dt>Rows</dt>
              <dd>{frames.reduce((n, f) => n + rowsOf(f), 0)}</dd>
            </div>
            {frames.flatMap((f, i) =>
              (f.meta?.stats ?? []).map((s, j) => (
                <div key={`${i}-${j}`}>
                  <dt>
                    {f.refId ? f.refId + ": " : ""}
                    {s.displayName}
                  </dt>
                  <dd>
                    {s.value}
                    {s.unit ? " " + s.unit : ""}
                  </dd>
                </div>
              )),
            )}
          </dl>
        )}
        {tab === "query" && (
          <div className="ox-inspect">
            <h3>Executed Queries</h3>
            <ul className="ox-plain">
              {frames
                .filter((f) => f.meta?.executedQueryString)
                .map((f, i) => (
                  <li key={i}>
                    <strong>{f.refId}</strong>{" "}
                    <code>{f.meta!.executedQueryString}</code>
                  </li>
                ))}
            </ul>
            <h3>Request</h3>
            <pre className="ox-pre">
              {JSON.stringify(request ?? {}, null, 2)}
            </pre>
          </div>
        )}
        {tab === "json" && (
          <pre className="ox-pre">
            {JSON.stringify(response, null, 2).slice(0, 400_000)}
          </pre>
        )}
      </Tabs>
    </Modal>
  );
}

// AddToDashboard saves the queries as a new panel at the bottom of a
// dashboard's wide layout.
export function AddToDashboard({
  ds,
  queries,
  type,
  onClose,
}: {
  ds: Datasource;
  queries: Target[];
  type: string;
  user?: User;
  onClose: () => void;
}) {
  const [list, setList] = useState<DashboardSummary[] | null>(null);
  const [chosen, setChosen] = useState("");
  const [title, setTitle] = useState(
    String(queries[0]?.expr ?? queries[0]?.query ?? "New panel").slice(0, 80) ||
      "New panel",
  );
  const [panelType, setPanelType] = useState(type);
  const [error, setError] = useState("");
  const [done, setDone] = useState("");
  const [busy, setBusy] = useState(false);
  const readDashboards = () =>
    loadDashboards()
      .then((l) => {
        setList(l);
        setChosen((c) =>
          c && l.some((d) => d.id === c) ? c : (l[0]?.id ?? ""),
        );
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void readDashboards();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  useLive(["api:/dashboards"], readDashboards);
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      const d = await loadDashboard(chosen);
      if (!d.canEdit)
        throw new Error(`You may view ${d.name} but not change it.`);
      const id = newID(
        panelType.replace("obs.", "panel-"),
        d.widgets.map((w) => w.id),
      );
      const size = panelType === "obs.logs" ? { w: 12, h: 10 } : { w: 6, h: 8 };
      const lg = d.layouts.lg ?? [];
      const bottom = lg.reduce((m, it) => Math.max(m, it.y + it.h), 0);
      const widget = {
        id,
        type: panelType,
        title,
        config: {
          datasource: { uid: ds.uid, type: ds.kind },
          targets: queries.map((q) => ({
            ...q,
            datasource: { uid: ds.uid, type: ds.kind },
          })),
          fieldConfig: { defaults: {}, overrides: [] },
          options: {},
        },
      };
      await api(`/dashboards/${d.id}`, "PUT", {
        name: d.name,
        description: d.description,
        look: d.look,
        widgets: [...d.widgets, widget],
        layouts: {
          ...d.layouts,
          lg: [...lg, { i: id, x: 0, y: bottom, ...size }],
        },
        locked: d.locked,
        compact: d.compact,
        version: d.version,
      });
      setDone(`Added to ${d.name}.`);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal title="Add to Dashboard" onClose={onClose}>
      <ErrorBox error={error} />
      {done ? (
        <>
          <p role="status">
            <Status tone="good">{done}</Status>
          </p>
          <div className="button-row">
            <button
              type="button"
              className="primary"
              onClick={() => {
                const d = list?.find((x) => x.id === chosen);
                location.hash = "#dashboard/" + (d?.slug ?? chosen);
                onClose();
              }}
            >
              Open the Dashboard
            </button>
            <button type="button" onClick={onClose}>
              Close
            </button>
          </div>
        </>
      ) : !list ? (
        <LoadingPlaceholder label="Loading dashboards…" />
      ) : list.length === 0 ? (
        <p>
          You have no dashboards yet. Create one under Dashboard → Manage
          Dashboards first.
        </p>
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <Field label="Dashboard">
            <select value={chosen} onChange={(e) => setChosen(e.target.value)}>
              {list.map((d) => (
                <option key={d.id} value={d.id}>
                  {d.name} ({d.widgets} widgets)
                </option>
              ))}
            </select>
          </Field>
          <Field label="Panel title">
            <input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              required
              maxLength={120}
            />
          </Field>
          <Field label="Panel type">
            <select
              value={panelType}
              onChange={(e) => setPanelType(e.target.value)}
            >
              <option value="obs.timeseries">Time series</option>
              <option value="obs.table">Table</option>
              <option value="obs.logs">Logs</option>
              <option value="obs.stat">Stat</option>
              <option value="obs.traces">Traces</option>
            </select>
          </Field>
          <HelpTip doc="observe" className="muted">
            The panel is added at the bottom of the dashboard's wide-screen
            layout with {queries.length}{" "}
            {queries.length === 1 ? "query" : "queries"} on {ds.name}.
          </HelpTip>
          <div className="button-row">
            <button
              type="submit"
              className="primary"
              disabled={busy || !chosen}
            >
              {busy ? "Adding…" : "Add the Panel"}
            </button>
            <button type="button" onClick={onClose}>
              Cancel
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

type HistoryEntry = {
  id: number;
  datasource: string;
  queries: Target[];
  starred: boolean;
  comment: string;
  at: string;
};

function HistoryDrawer({
  sources,
  onClose,
  onUse,
}: {
  sources: Datasource[];
  onClose: () => void;
  onUse: (ds: string, q: Target[]) => void;
}) {
  const [q, setQ] = useState("");
  const [starred, setStarred] = useState(false);
  const h = useLoad(
    () =>
      api<HistoryEntry[]>(
        "/observe/history" + (q ? "?q=" + encodeURIComponent(q) : ""),
      ),
    [q],
    { keys: ["api:/observe/history"] },
  );
  const update = (e: HistoryEntry, patch: Partial<HistoryEntry>) =>
    api(`/observe/history/${e.id}`, "PUT", {
      starred: patch.starred ?? e.starred,
      comment: patch.comment ?? e.comment,
    })
      .then(() => h.reload())
      .catch((err) => h.setError(message(err)));
  const text = (t: Target) =>
    String(t.expr ?? t.query ?? t.rawSql ?? JSON.stringify(t));
  const list = (h.data ?? []).filter((e) => !starred || e.starred);
  return (
    <Modal title="Query History" onClose={onClose} wide>
      <div className="ox-options">
        <label>
          Search
          <input
            type="search"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={starred}
            onChange={(e) => setStarred(e.target.checked)}
          />
          Starred only
        </label>
      </div>
      <ErrorBox error={h.error} />
      {h.loading && !h.data && <LoadingPlaceholder label="Loading history…" />}
      {h.data && list.length === 0 && (
        <p className="muted">
          No queries yet. Your history is visible only to you.
        </p>
      )}
      <ul className="ox-history">
        {list.map((e) => (
          <li key={e.id}>
            <div>
              <strong>
                {sources.find((s) => s.uid === e.datasource)?.name ??
                  e.datasource}
              </strong>{" "}
              <span className="muted">
                <Ago at={e.at} />
              </span>
              {(e.queries ?? []).map((t) => (
                <code key={t.refId}>
                  {t.refId}: {text(t)}
                </code>
              ))}
              <label>
                Comment
                <input
                  defaultValue={e.comment}
                  onBlur={(ev) =>
                    ev.target.value !== e.comment &&
                    void update(e, { comment: ev.target.value })
                  }
                />
              </label>
            </div>
            <div className="button-row">
              <button
                type="button"
                aria-pressed={e.starred}
                onClick={() => void update(e, { starred: !e.starred })}
              >
                <Star size={16} aria-hidden="true" />{" "}
                {e.starred ? "Starred" : "Star"}
              </button>
              <button
                type="button"
                onClick={() => onUse(e.datasource, e.queries ?? [])}
              >
                Run Again
              </button>
              <button
                type="button"
                className="icon-button"
                aria-label="Delete this entry"
                onClick={() =>
                  void api(`/observe/history/${e.id}`, "DELETE")
                    .then(() => h.reload())
                    .catch((err) => h.setError(message(err)))
                }
              >
                <Trash2 size={16} />
              </button>
            </div>
          </li>
        ))}
      </ul>
    </Modal>
  );
}
