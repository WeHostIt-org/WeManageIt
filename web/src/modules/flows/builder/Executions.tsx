import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";
import {
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Circle,
  Minus,
  Pause,
  Pin,
  Search,
  X,
} from "lucide-react";
import { Modal } from "../../../components/ui";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { ports, type Graph, type NodeRun, type NodeSpec } from "./graph";
import { ItemsView } from "./NodeDetails";
import type { Item } from "./items";
import "./executions.css";
import { poll } from "../../../lib/poll";
import { formatDate, formatTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

// RunInfo is a Flow run as the run list has it.
export type RunInfo = {
  jobId: string;
  state: string;
  actor: string;
  test: boolean;
  version: number;
  skipped: boolean;
  createdAt: string;
  // When its first execution started: a delayed retry is created well
  // before it starts.
  startedAt?: string;
  finishedAt: string | null;
  number?: number;
  source?: string;
  retryOf?: string;
  attempt?: number;
  retryJob?: string;
  retryAt?: string;
  retryState?: string;
  errorFlowJob?: string;
  errorOf?: string;
  match?: { path: string; node: string; side: string; snippet: string };
};

// RunDetail is a graph run with its node records.
export type RunDetail = RunInfo & {
  flowId: string;
  currentJob?: string;
  kind?: string;
  nodes?: NodeRun[];
  graph?: Graph;
};

type Filter = "" | "failed" | "running" | "waiting";

export const activeState = (s?: string) =>
  s === "pending" || s === "running" || s === "waiting";
const failedState = (s?: string) =>
  s === "failed" || s === "timed_out" || s === "lost";

const sources: Record<string, string> = {
  test: "Test",
  run: "Run",
  call: "Called",
  restart: "Restart",
  retry: "Retry",
  errorFlow: "Error Flow",
};
export const sourceLabel = (r: RunInfo) =>
  r.test ? "Test" : (sources[r.source ?? ""] ?? "Trigger");

export function duration(ms: number): string {
  if (ms < 1000) return `${Math.max(0, Math.round(ms))} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  const m = Math.floor(ms / 60_000);
  if (m < 60) return `${m} min ${Math.round((ms % 60_000) / 1000)} s`;
  return `${Math.floor(m / 60)} h ${m % 60} min`;
}

function ago(at: string, now: number): string {
  const s = Math.max(0, (now - Date.parse(at)) / 1000);
  if (s < 45) return "just now";
  if (s < 3600) return `${Math.round(s / 60)} min ago`;
  if (s < 86400) return `${Math.round(s / 3600)} h ago`;
  return formatDate(at);
}

const clock = (at: string) =>
  formatTime(at, { hour: "2-digit", minute: "2-digit" });

// useNow ticks while something is live, for growing bars and durations.
function useNow(live: boolean, every = 250): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    setNow(Date.now());
    if (!live) return;
    return poll(() => setNow(Date.now()), every);
  }, [live, every]);
  return now;
}

const runStart = (r: RunInfo) => r.startedAt ?? r.createdAt;

const runDuration = (r: RunInfo, now: number) =>
  (r.finishedAt ? Date.parse(r.finishedAt) : now) - Date.parse(runStart(r));

function stateTone(s?: string) {
  if (s === "succeeded") return "good";
  if (failedState(s) || s === "cancelled") return "bad";
  if (s === "waiting") return "warn";
  if (s === "running" || s === "pending") return "live";
  return "neutral";
}

function stateText(r: RunInfo): string {
  if (r.skipped) return "Skipped";
  switch (r.state) {
    case "waiting":
      return "Waiting";
    case "pending":
      return "Queued";
    case "running":
      return "Running";
    case "succeeded":
      return "Succeeded";
    case "cancelled":
      return "Cancelled";
    case "timed_out":
      return "Timed out";
    default:
      return failedState(r.state) ? "Failed" : r.state;
  }
}

// ---- the drawer ----

const DRAWER_KEY = "wmi.flows.executionsDrawer";
type DrawerPrefs = { open: boolean; height: number };
function readPrefs(): DrawerPrefs {
  try {
    const v = JSON.parse(localStorage.getItem(DRAWER_KEY) ?? "");
    if (typeof v?.height === "number")
      return { open: !!v.open, height: v.height };
  } catch {
    // No saved preference.
  }
  return { open: false, height: 300 };
}
function writePrefs(p: DrawerPrefs) {
  try {
    localStorage.setItem(DRAWER_KEY, JSON.stringify(p));
  } catch {
    // Storage is unavailable; the drawer just forgets.
  }
}

// ExecutionsDrawer is the bar under the Builder canvas that opens into the
// Executions panel. Its height and whether it is open are remembered.
export function ExecutionsDrawer({
  latest,
  counts,
  open: openProp,
  onOpen,
  children,
}: {
  latest?: RunInfo;
  counts: { running: number; waiting: number };
  open?: boolean;
  onOpen?: (open: boolean) => void;
  children: ReactNode;
}) {
  const [prefs, setPrefs] = useState(readPrefs);
  const open = openProp ?? prefs.open;
  const set = (p: DrawerPrefs) => {
    setPrefs(p);
    writePrefs(p);
  };
  const toggle = (o: boolean) => {
    set({ ...prefs, open: o });
    onOpen?.(o);
  };
  useEffect(() => {
    if (openProp !== undefined && openProp !== prefs.open)
      set({ ...prefs, open: openProp });
  }, [openProp]);
  // E opens and closes the drawer, outside text fields.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "e" && e.key !== "E") return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (
        t?.closest(
          "input, textarea, select, [contenteditable], .cm-editor, dialog",
        )
      )
        return;
      if (!t?.closest(".bn-editor") && t !== document.body) return;
      e.preventDefault();
      toggle(!open);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });
  const drag = useRef<{ y: number; h: number } | null>(null);
  const max = () => Math.max(220, Math.round(window.innerHeight * 0.7));
  function onGrip(e: ReactPointerEvent<HTMLDivElement>) {
    drag.current = { y: e.clientY, h: prefs.height };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function onMove(e: ReactPointerEvent<HTMLDivElement>) {
    if (!drag.current) return;
    const h = Math.min(
      max(),
      Math.max(180, drag.current.h + drag.current.y - e.clientY),
    );
    setPrefs((p) => ({ ...p, height: h }));
  }
  function onUp() {
    if (!drag.current) return;
    drag.current = null;
    writePrefs(prefs);
  }
  const summary = latest
    ? `#${latest.number ?? ""} ${stateText(latest).toLowerCase()}${latest.state === "waiting" ? " for an Approval" : ""}`
    : "No runs yet";
  if (!open)
    return (
      <button
        type="button"
        className="fx-collapsed"
        aria-expanded={false}
        aria-label="Open Executions"
        title="Open Executions (E)"
        onClick={() => toggle(true)}
      >
        <span className={"fx-dot " + stateTone(latest?.state)} />
        <strong>Executions</strong>
        <span className="muted">{summary}</span>
        {counts.running > 0 && (
          <span className="fx-pill live">{counts.running} running</span>
        )}
        {counts.waiting > 0 && (
          <span className="fx-pill warn">{counts.waiting} waiting</span>
        )}
        <ChevronUp size={16} className="fx-end" />
      </button>
    );
  return (
    <section
      className="fx-drawer"
      aria-label="Executions"
      style={{ height: Math.min(prefs.height, max()) }}
    >
      <div
        className="fx-grip"
        role="separator"
        aria-orientation="horizontal"
        aria-label="Resize Executions"
        tabIndex={0}
        onPointerDown={onGrip}
        onPointerMove={onMove}
        onPointerUp={onUp}
        onKeyDown={(e) => {
          const step =
            e.key === "ArrowUp" ? 24 : e.key === "ArrowDown" ? -24 : 0;
          if (!step) return;
          e.preventDefault();
          set({
            ...prefs,
            height: Math.min(max(), Math.max(180, prefs.height + step)),
          });
        }}
      />
      <div className="fx-head">
        <h4>Executions</h4>
        {counts.running > 0 && (
          <span className="fx-pill live">{counts.running} running</span>
        )}
        {counts.waiting > 0 && (
          <span className="fx-pill warn">{counts.waiting} waiting</span>
        )}
        <button
          type="button"
          className="fx-end fx-btn ghost"
          onClick={() => toggle(false)}
          title="Collapse (E)"
        >
          <ChevronDown size={15} /> Collapse
        </button>
      </div>
      {children}
    </section>
  );
}

// ---- the run list ----

// useRuns loads a Flow's runs with a search and a state filter, and
// keeps them current: on live events, and every 2 seconds while one of
// them is active or waiting for a retry.
export function useRuns(flowId: string | undefined, q: string, filter: Filter) {
  const [runs, setRuns] = useState<RunInfo[]>([]);
  const [more, setMore] = useState(false);
  const [older, setOlder] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const query = (before?: number) => {
    const p = new URLSearchParams();
    if (q.trim().length >= 3) p.set("q", q.trim());
    if (filter) p.set("state", filter);
    if (older) p.set("older", "1");
    if (before) p.set("before", String(before));
    const s = p.toString();
    return `/flows/${flowId}/runs${s ? "?" + s : ""}`;
  };
  const seq = useRef(0);
  async function load() {
    if (!flowId) return setRuns([]);
    const mine = ++seq.current;
    setLoading(true);
    try {
      const list = await api<RunInfo[]>(query());
      if (mine !== seq.current) return;
      // Keep the pages already loaded below the first.
      setRuns((prev) => {
        const last = list.at(-1)?.number ?? 0;
        const tail = prev.filter((r) => (r.number ?? 0) < last);
        return list.length === 50 ? [...list, ...tail] : list;
      });
      setMore(list.length === 50);
      setError("");
    } catch (e) {
      if (mine === seq.current) setError(message(e));
    } finally {
      if (mine === seq.current) setLoading(false);
    }
  }
  async function loadMore() {
    const last = runs.at(-1)?.number;
    if (!flowId || !last) return;
    try {
      const page = await api<RunInfo[]>(query(last));
      setRuns((prev) => [...prev, ...page]);
      setMore(page.length === 50);
    } catch (e) {
      setError(message(e));
    }
  }
  // Searches wait for typing to pause.
  useEffect(() => {
    const t = setTimeout(() => void load(), q ? 350 : 0);
    return () => clearTimeout(t);
  }, [flowId, q, filter, older]);
  const busy = runs.some(
    (r) => activeState(r.state) || r.retryState === "pending",
  );
  useEffect(() => {
    if (!busy) return;
    return poll(() => void load(), 2000);
  }, [busy, flowId, q, filter, older]);
  // A run is listed once its coordinator starts, which its job event says.
  useLive(
    ["api:/flow-runs", "api:/flows", `job@flow:${flowId}*`],
    () => load(),
    { enabled: !!flowId },
  );
  return {
    runs,
    more,
    loadMore,
    error,
    loading,
    older,
    setOlder,
    reload: load,
  };
}

// nest puts each automatic retry under the run it retries.
function nest(runs: RunInfo[]): { run: RunInfo; depth: number }[] {
  const shown = new Set(runs.map((r) => r.jobId));
  const retries = new Map<string, RunInfo[]>();
  for (const r of runs)
    if (r.retryOf && shown.has(r.retryOf))
      retries.set(r.retryOf, [...(retries.get(r.retryOf) ?? []), r]);
  const out: { run: RunInfo; depth: number }[] = [];
  for (const r of runs) {
    if (r.retryOf && shown.has(r.retryOf)) continue;
    out.push({ run: r, depth: 0 });
    for (const x of (retries.get(r.jobId) ?? []).sort(
      (a, b) => (a.attempt ?? 0) - (b.attempt ?? 0),
    ))
      out.push({ run: x, depth: 1 });
  }
  return out;
}

function Highlight({ text, term }: { text: string; term: string }) {
  const at = term ? text.toLowerCase().indexOf(term.toLowerCase()) : -1;
  if (at < 0) return <>{text}</>;
  return (
    <>
      {text.slice(0, at)}
      <mark>{text.slice(at, at + term.length)}</mark>
      {text.slice(at + term.length)}
    </>
  );
}

function RunList({
  list,
  q,
  onQ,
  filter,
  onFilter,
  selected,
  follow,
  onFollow,
  onSelect,
  now,
}: {
  list: ReturnType<typeof useRuns>;
  q: string;
  onQ: (q: string) => void;
  filter: Filter;
  onFilter: (f: Filter) => void;
  selected?: string;
  follow: boolean;
  onFollow: () => void;
  onSelect: (r: RunInfo) => void;
  now: number;
}) {
  const term = q.includes(":") ? q.slice(q.indexOf(":") + 1).trim() : q.trim();
  const searching = q.trim().length >= 3;
  return (
    <div className="fx-runs">
      <div className="fx-search">
        <label className="fx-search-box">
          <Search size={14} aria-hidden />
          <input
            type="search"
            value={q}
            placeholder="Search data, such as staff01 or host:staff01"
            aria-label="Search runs by data"
            maxLength={200}
            onChange={(e) => onQ(e.target.value)}
          />
        </label>
        <div className="seg" role="group" aria-label="Run state">
          {(
            [
              ["", "All"],
              ["failed", "Failed"],
              ["running", "Running"],
              ["waiting", "Waiting"],
            ] as [Filter, string][]
          ).map(([id, label]) => (
            <button
              key={id || "all"}
              type="button"
              aria-pressed={filter === id}
              className={filter === id ? "active" : ""}
              onClick={() => onFilter(id)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      <div className="fx-run-scroll" role="listbox" aria-label="Runs">
        {!searching && !filter && (
          <button
            type="button"
            role="option"
            aria-selected={follow}
            className={"fx-run" + (follow ? " on" : "")}
            onClick={onFollow}
          >
            <span className="fx-dot neutral" />
            <strong>Latest</strong>
            <span className="muted small fx-end">follows new runs</span>
          </button>
        )}
        {list.error && <p className="error small fx-pad">{list.error}</p>}
        {nest(list.runs).map(({ run: r, depth }) => (
          <button
            key={r.jobId}
            type="button"
            role="option"
            aria-selected={!follow && selected === r.jobId}
            className={
              "fx-run" +
              (!follow && selected === r.jobId ? " on" : "") +
              (depth ? " nested" : "")
            }
            onClick={() => onSelect(r)}
          >
            <span
              className={"fx-dot " + stateTone(r.state)}
              aria-hidden="true"
            />
            <span className="fx-run-name">
              {depth ? "↳ " : ""}#{r.number} {sourceLabel(r)}
              {r.source === "retry" && r.attempt ? ` ${r.attempt}` : ""}
            </span>
            <span
              className={"small fx-end fx-state " + stateTone(r.state)}
              title={stateText(r)}
            >
              {(activeState(r.state) && r.state !== "waiting") ||
              r.state === "succeeded" ? (
                <>
                  {/* Running and Succeeded both show a time; a check
                      marks the finished one, so colour is not the only
                      difference. */}
                  <span className="sr-only">{stateText(r)}, </span>
                  {r.state === "succeeded" && (
                    <Check
                      size={12}
                      className="fx-run-check"
                      aria-hidden="true"
                    />
                  )}
                  {duration(runDuration(r, now))}
                </>
              ) : (
                stateText(r)
              )}
            </span>
            <span className="fx-run-sub muted small">
              {r.match ? (
                <>
                  {r.match.node} {r.match.side === "error" ? "error" : "output"}
                  : <Highlight text={r.match.snippet} term={term} />
                </>
              ) : (
                <>
                  {r.actor} · {ago(r.createdAt, now)}
                  {!r.test && ` · version ${r.version}`}
                  {r.state === "waiting" && " · waiting for an Approval"}
                  {r.retryState === "pending" &&
                    r.retryAt &&
                    ` · retry ${(r.attempt ?? 0) + 1} at ${clock(r.retryAt)}`}
                  {r.retryState === "cancelled" && " · retry cancelled"}
                  {r.errorFlowJob && " · Error Flow started"}
                </>
              )}
            </span>
          </button>
        ))}
        {!list.loading && !list.error && list.runs.length === 0 && (
          <p className="muted small fx-pad">
            {searching
              ? `No runs ${list.older ? "" : "in the last 30 days "}match.`
              : filter
                ? "No runs in this state."
                : "This Flow has not run yet."}
          </p>
        )}
        {searching && list.runs.length > 0 && (
          <p className="muted small fx-pad">
            {list.runs.length}
            {list.more ? "+" : ""} {list.runs.length === 1 ? "run" : "runs"}
            {list.older ? "" : " in the last 30 days"} match.{" "}
            <HelpTip as="span" doc="flows.builder">
              Search covers what the runs kept, with secrets masked.
            </HelpTip>
          </p>
        )}
        {searching && !list.older && (
          <button
            type="button"
            className="link-button fx-pad"
            onClick={() => list.setOlder(true)}
          >
            Search Older Runs
          </button>
        )}
        {list.more && (
          <button
            type="button"
            className="fx-more"
            onClick={() => void list.loadMore()}
          >
            Load More
          </button>
        )}
      </div>
    </div>
  );
}

// ---- the panel ----

// ExecutionsPanel is a Flow's runs beside the selected run's per-node
// timeline. The drawer and the Flow's Executions tab both show it.
export function ExecutionsPanel({
  flowId,
  list,
  run,
  follow,
  onFollow,
  onSelectRun,
  graph,
  specs,
  selectedNode,
  onSelectNode,
  onOpenNode,
  onCopy,
  onCopyElsewhere,
  copyRequested,
  onCopyHandled,
  onRestarted,
  onCancel,
  onError,
  prompts,
  canvas,
  q,
  onQ,
  filter,
  onFilter,
  canRun = true,
}: {
  flowId?: string;
  list: ReturnType<typeof useRuns>;
  run: RunDetail | null;
  follow: boolean;
  onFollow: () => void;
  onSelectRun: (job: string) => void;
  graph: Graph;
  specs: Record<string, NodeSpec>;
  selectedNode?: string;
  onSelectNode?: (id: string) => void;
  onOpenNode?: (id: string) => void;
  // onCopy pins items in the editor, with a note on what was left out.
  // Where there is no editor, onCopyElsewhere opens it, which then shows
  // the dialog because copyRequested is set.
  onCopy?: (pinData: Record<string, Item[]>, note: string) => void;
  onCopyElsewhere?: () => void;
  copyRequested?: boolean;
  onCopyHandled?: () => void;
  onRestarted: (job: string) => void;
  onCancel: (job: string) => void;
  onError: (e: string) => void;
  prompts?: ReactNode;
  canvas?: ReactNode;
  q: string;
  onQ: (q: string) => void;
  filter: Filter;
  onFilter: (f: Filter) => void;
  // canRun shows Retry and Cancel, for people who may run the Flow.
  canRun?: boolean;
}) {
  const now = useNow(
    list.runs.some((r) => activeState(r.state)) || activeState(run?.state),
    1000,
  );
  const [copying, setCopying] = useState(false);
  useEffect(() => {
    if (copyRequested && run?.nodes?.length && onCopy) {
      setCopying(true);
      onCopyHandled?.();
    }
  }, [copyRequested, run?.jobId, !!onCopy]);
  const shown = run && run.flowId === flowId ? run : null;
  return (
    <div className="fx-body">
      <RunList
        list={list}
        q={q}
        onQ={onQ}
        filter={filter}
        onFilter={onFilter}
        selected={shown?.jobId}
        follow={follow}
        onFollow={onFollow}
        onSelect={(r) => onSelectRun(r.jobId)}
        now={now}
      />
      <div className="fx-run-view">
        {!shown ? (
          <div className="fx-empty muted">
            {list.runs.length
              ? "Choose a run to see its nodes."
              : "No runs yet."}
          </div>
        ) : (
          <>
            <RunHeader
              run={shown}
              runs={list.runs}
              graph={shown.graph ?? graph}
              onSelectRun={onSelectRun}
              onCopy={() => (onCopy ? setCopying(true) : onCopyElsewhere?.())}
              canCopy={!!shown.nodes?.length && !!(onCopy || onCopyElsewhere)}
              onRestarted={onRestarted}
              onCancel={onCancel}
              onError={onError}
              onReload={list.reload}
              canRun={canRun}
            />
            {prompts}
            {canvas}
            <Timeline
              run={shown}
              graph={shown.graph ?? graph}
              specs={specs}
              selected={selectedNode}
              onSelect={(id) => onSelectNode?.(id)}
              onOpen={onOpenNode}
            />
          </>
        )}
      </div>
      {copying && shown && onCopy && (
        <CopyToEditor
          run={shown}
          graph={graph}
          specs={specs}
          onClose={() => setCopying(false)}
          onCopy={(pins, note) => {
            onCopy(pins, note);
            setCopying(false);
            onFollow();
          }}
        />
      )}
    </div>
  );
}

function RunHeader({
  run,
  runs,
  graph,
  onSelectRun,
  onCopy,
  canCopy,
  onRestarted,
  onCancel,
  onError,
  onReload,
  canRun,
}: {
  run: RunDetail;
  runs: RunInfo[];
  graph: Graph;
  onSelectRun: (job: string) => void;
  onCopy: () => void;
  canCopy: boolean;
  onRestarted: (job: string) => void;
  onCancel: (job: string) => void;
  onError: (e: string) => void;
  onReload: () => void;
  canRun: boolean;
}) {
  const failedAt = run.nodes
    ?.find((n) => n.state === "failed")
    ?.path.split(/[[>]/)[0];
  const [from, setFrom] = useState(failedAt ?? graph.nodes[0]?.id ?? "");
  const [retrying, setRetrying] = useState(false);
  useEffect(() => {
    setFrom(failedAt ?? graph.nodes[0]?.id ?? "");
    setRetrying(false);
  }, [run.jobId]);
  const finished = !activeState(run.state);
  const root = run.retryOf
    ? runs.find((r) => r.jobId === run.retryOf)
    : undefined;
  return (
    <>
      <div className="fx-run-head">
        <strong>#{run.number}</strong>
        <span className={"fx-pill " + stateTone(run.state)}>
          {stateText(run)}
        </span>
        <span className="muted small">
          {sourceLabel(run)}
          {run.source === "retry" && run.attempt ? ` ${run.attempt}` : ""}
          {root ? (
            <>
              {" of "}
              <button
                type="button"
                className="link-button"
                onClick={() => onSelectRun(root.jobId)}
              >
                #{root.number}
              </button>
            </>
          ) : null}{" "}
          · {run.actor} · started {formatTime(runStart(run))}
          {!run.test && ` · version ${run.version}`}
        </span>
        <span className="fx-grow" />
        {canCopy && (
          <button type="button" className="fx-btn" onClick={onCopy}>
            Copy to Editor
          </button>
        )}
        {canRun && finished && !run.test && (
          <button
            type="button"
            className="fx-btn"
            aria-expanded={retrying}
            onClick={() => setRetrying((r) => !r)}
          >
            Retry
          </button>
        )}
        <a className="fx-btn" href={"#Executions?run=" + run.jobId}>
          Open in Executions
        </a>
        {canRun && activeState(run.state) && (
          <button
            type="button"
            className="fx-btn danger"
            onClick={() => onCancel(run.jobId)}
          >
            Cancel
          </button>
        )}
      </div>
      {canRun && retrying && (
        <div className="fx-retry-row">
          <label>
            <span className="small">Run again from</span>{" "}
            <select
              aria-label="Retry from node"
              value={from}
              onChange={(e) => setFrom(e.target.value)}
            >
              {graph.nodes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>
          </label>
          <span className="muted small">
            Earlier nodes keep this run&apos;s results.
          </span>
          <button
            type="button"
            className="fx-btn primary"
            onClick={() =>
              void api<{ id: string }>(
                `/flow-runs/${run.jobId}/restart`,
                "POST",
                {
                  from,
                  latest: false,
                },
              )
                .then((j) => {
                  setRetrying(false);
                  onRestarted(j.id);
                })
                .catch((e) => onError(message(e)))
            }
          >
            Retry From Here
          </button>
        </div>
      )}
      {run.retryState === "pending" && run.retryAt && (
        <div className="fx-note">
          Retry {(run.attempt ?? 0) + 1} starts at {clock(run.retryAt)}.{" "}
          {canRun && (
            <button
              type="button"
              className="fx-btn danger"
              onClick={() =>
                void api(`/flow-runs/${run.jobId}/cancel-retry`, "POST")
                  .then(onReload)
                  .catch((e) => onError(message(e)))
              }
            >
              Cancel Retry
            </button>
          )}
        </div>
      )}
      {run.retryJob && run.retryState && run.retryState !== "pending" && (
        <div className="fx-note muted">
          {run.retryState === "cancelled" ? (
            "The automatic retry was cancelled."
          ) : (
            <>
              Retried:{" "}
              <button
                type="button"
                className="link-button"
                onClick={() => onSelectRun(run.retryJob!)}
              >
                {runs.find((r) => r.jobId === run.retryJob)
                  ? `#${runs.find((r) => r.jobId === run.retryJob)!.number}`
                  : "Show the Retry"}
              </button>
            </>
          )}
        </div>
      )}
      {run.errorFlowJob && (
        <div className="fx-note muted">
          This run started its Error Flow.{" "}
          <a href={"#Executions?run=" + run.errorFlowJob}>Open Its Run</a>
        </div>
      )}
      {run.errorOf && (
        <div className="fx-note muted">
          This is an Error Flow run for a failed run.{" "}
          <a href={"#Executions?run=" + run.errorOf}>Open the Failed Run</a>
        </div>
      )}
    </>
  );
}

// ---- the timeline ----

type Row = {
  key: string;
  rec: NodeRun;
  depth: number;
  children: number;
};

const top = (path: string) => path.split(/[[>]/)[0];
const parentOf = (path: string) => {
  const i = path.lastIndexOf(">");
  return i < 0 ? "" : path.slice(0, i).replace(/\[\d+\]$/, "");
};

// Timeline draws a run's node records on one time axis from the run's
// start; sub-Flow nodes nest, collapsed, under the node that ran them.
export function Timeline({
  run,
  graph,
  specs,
  selected,
  onSelect,
  onOpen,
}: {
  run: RunDetail;
  graph: Graph;
  specs: Record<string, NodeSpec>;
  selected?: string;
  onSelect: (id: string) => void;
  onOpen?: (id: string) => void;
}) {
  const live = activeState(run.state);
  const now = useNow(live);
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const [inspect, setInspect] = useState("");
  // A restarted or retried run keeps earlier nodes' records from the run
  // before it; they started before this run did, and draw no bar.
  const started = Date.parse(runStart(run));
  const kept = (r: NodeRun) =>
    !!r.startedAt && Date.parse(r.startedAt) < started - 1000;
  const records = useMemo(
    () =>
      [...(run.nodes ?? [])].sort(
        (a, b) =>
          Number(kept(b)) - Number(kept(a)) ||
          Date.parse(a.startedAt ?? runStart(run)) -
            Date.parse(b.startedAt ?? runStart(run)) ||
          a.path.localeCompare(b.path),
      ),
    [run.nodes],
  );
  // The canvas selection opens that node's row.
  useEffect(() => {
    if (selected && records.some((r) => r.path === selected))
      setInspect(selected);
  }, [selected]);
  const t0 = Math.min(
    started,
    ...records
      .filter((r) => !kept(r))
      .map((r) => Date.parse(r.startedAt ?? runStart(run))),
  );
  const end = (r: NodeRun) =>
    r.finishedAt
      ? Date.parse(r.finishedAt)
      : r.durationMs != null && !activeState(r.state)
        ? Date.parse(r.startedAt ?? runStart(run)) + r.durationMs
        : live || activeState(r.state)
          ? now
          : Date.parse(r.startedAt ?? runStart(run));
  const t1 = Math.max(
    t0 + 1,
    run.finishedAt ? Date.parse(run.finishedAt) : live ? now : t0 + 1,
    ...records.filter((r) => !kept(r)).map(end),
  );
  const span = t1 - t0;
  const rows: Row[] = [];
  const kids = new Map<string, NodeRun[]>();
  for (const r of records) {
    const p = parentOf(r.path);
    if (p) kids.set(p, [...(kids.get(p) ?? []), r]);
  }
  const walk = (r: NodeRun, depth: number, index: number) => {
    const key = `${r.path}#${index}`;
    const children = kids.get(r.path.replace(/\[\d+\]$/, "")) ?? [];
    rows.push({ key, rec: r, depth, children: children.length });
    if (open[r.path]) children.forEach((c, i) => walk(c, depth + 1, i));
  };
  records.filter((r) => !parentOf(r.path)).forEach((r, i) => walk(r, 0, i));
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => duration(f * span));
  const move = (delta: number) => {
    const i = rows.findIndex((r) => r.rec.path === inspect);
    const next = rows[Math.min(rows.length - 1, Math.max(0, i + delta))];
    if (next) {
      setInspect(next.rec.path);
      if (!parentOf(next.rec.path)) onSelect(next.rec.path);
    }
  };
  if (!records.length)
    return (
      <p className="muted small fx-pad">
        {live ? "Waiting for the first node to start…" : "No node ran."}
      </p>
    );
  return (
    <div
      className="fx-timeline"
      role="grid"
      aria-label="Node timeline"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.key === "ArrowDown") (e.preventDefault(), move(1));
        if (e.key === "ArrowUp") (e.preventDefault(), move(-1));
        if (e.key === "Enter" && inspect && onOpen && !parentOf(inspect))
          onOpen(inspect);
      }}
    >
      <div className="fx-axis" role="row">
        <span />
        <span role="columnheader">Node</span>
        <span className="fx-ticks" aria-hidden>
          {ticks.map((t, i) => (
            <span key={i}>{t}</span>
          ))}
        </span>
        <span role="columnheader" className="fx-r">
          Time
        </span>
        <span role="columnheader" className="fx-r fx-c5">
          Items
        </span>
      </div>
      {rows.map(({ key, rec: r, depth, children }) => {
        const start = Date.parse(r.startedAt ?? runStart(run));
        const left = ((start - t0) / span) * 100;
        const width = ((end(r) - start) / span) * 100;
        const earlier = kept(r);
        const tick = width < 1 && !activeState(r.state);
        const ms = end(r) - start;
        const on = inspect === r.path;
        const g = graph.nodes.find((n) => n.id === r.nodeId);
        return (
          <div key={key} className="fx-row-wrap">
            <div
              className={"fx-row" + (on ? " on" : "")}
              role="row"
              aria-selected={on}
              onClick={() => {
                setInspect(on ? "" : r.path);
                if (!parentOf(r.path)) onSelect(r.nodeId);
              }}
              onDoubleClick={() => !parentOf(r.path) && onOpen?.(r.nodeId)}
            >
              <span className={"fx-state-icon " + r.state} title={r.state}>
                <StateIcon state={r.state} />
              </span>
              <span
                className="fx-name"
                style={{ paddingLeft: depth * 14 }}
                role="gridcell"
              >
                {children > 0 && (
                  <button
                    type="button"
                    className="icon-button fx-twist"
                    aria-label={
                      open[r.path]
                        ? "Hide sub-Flow nodes"
                        : "Show sub-Flow nodes"
                    }
                    aria-expanded={!!open[r.path]}
                    onClick={(e) => {
                      e.stopPropagation();
                      setOpen((o) => ({ ...o, [r.path]: !o[r.path] }));
                    }}
                  >
                    {open[r.path] ? (
                      <ChevronDown size={13} />
                    ) : (
                      <ChevronRight size={13} />
                    )}
                  </button>
                )}
                {/* The row's click (inspect) reaches the keyboard here:
                    Space or a click inspects, Enter opens the node as a
                    double-click does. */}
                <button
                  type="button"
                  className="fx-name-button"
                  onKeyDown={(e) => {
                    if (e.key !== "Enter" || parentOf(r.path) || !onOpen)
                      return;
                    e.preventDefault();
                    onOpen(r.nodeId);
                  }}
                >
                  {r.name}
                </button>
                {/\[\d+\]/.test(r.path) && (
                  <span className="muted">
                    {" "}
                    {r.path.match(/\[\d+\]/g)!.at(-1)}
                  </span>
                )}
                {earlier && (
                  <span
                    className="fx-chip muted"
                    title="This run kept the result from the run it retries or restarts"
                  >
                    kept
                  </span>
                )}
                {(r.attempts ?? 0) > 1 && (
                  <span className="fx-chip">{r.attempts} tries</span>
                )}
                {(r.jobIds?.length ?? 0) > 1 && (
                  <span className="fx-chip">×{r.jobIds!.length}</span>
                )}
              </span>
              <span className="fx-track" aria-hidden>
                {!earlier && (
                  <i
                    className={
                      "fx-bar " +
                      r.state +
                      (tick ? " tick" : "") +
                      (activeState(r.state) ? " live" : "")
                    }
                    style={{
                      left: `${Math.min(99.5, left)}%`,
                      width: tick ? undefined : `${Math.max(0.5, width)}%`,
                    }}
                  />
                )}
              </span>
              <span className={"fx-r fx-dur " + r.state} role="gridcell">
                {r.state === "waiting"
                  ? "waiting"
                  : r.state === "skipped"
                    ? "—"
                    : duration(ms)}
              </span>
              <span className="fx-r fx-c5 fx-counts" role="gridcell">
                {counts(r, g ? ports(g, specs[g.type]).outputs : [])}
              </span>
            </div>
            {on && (
              <Inspector
                run={run}
                rec={r}
                graph={graph}
                specs={specs}
                onOpen={
                  onOpen && !parentOf(r.path)
                    ? () => onOpen(r.nodeId)
                    : undefined
                }
              />
            )}
          </div>
        );
      })}
    </div>
  );
}

function counts(r: NodeRun, outputs: string[]): string {
  const ins = (r.inputCounts ?? []).reduce((a, b) => a + b, 0);
  if (activeState(r.state) || r.state === "waiting") return `${ins} →`;
  const outs = r.outputCounts ?? [];
  // The error output is shown only when it has items.
  const shown = outs.filter((n, i) => outputs[i] !== "error" || n > 0);
  return `${ins} → ${shown.length ? shown.join(" / ") : 0}`;
}

function StateIcon({ state }: { state: string }) {
  switch (state) {
    case "succeeded":
      return <Check size={14} aria-label="Succeeded" />;
    case "failed":
      return <X size={14} aria-label="Failed" />;
    case "waiting":
      return <Pause size={14} aria-label="Waiting" />;
    case "skipped":
      return <Minus size={14} aria-label="Skipped" />;
    case "pinned":
      return <Pin size={13} aria-label="Pinned" />;
    case "continued":
      return <X size={14} aria-label="Failed, continued" />;
    default:
      return <Circle size={10} fill="currentColor" aria-label={state} />;
  }
}

// Inspector shows a node record's input or output items, one handle at a
// time, with its error.
function Inspector({
  run,
  rec,
  graph,
  specs,
  onOpen,
}: {
  run: RunDetail;
  rec: NodeRun;
  graph: Graph;
  specs: Record<string, NodeSpec>;
  onOpen?: () => void;
}) {
  const node = graph.nodes.find((n) => n.id === rec.nodeId);
  const p = node ? ports(node, specs[node.type]) : { inputs: [], outputs: [] };
  const failed = rec.state === "failed" || rec.state === "continued";
  const [side, setSide] = useState<"input" | "output">(
    failed ? "input" : "output",
  );
  const handles = side === "input" ? p.inputs : p.outputs;
  const firstWithItems = Math.max(
    0,
    (side === "output" ? rec.outputCounts : rec.inputCounts)?.findIndex(
      (n) => n > 0,
    ) ?? 0,
  );
  const [handle, setHandle] = useState(handles[firstWithItems] ?? "");
  useEffect(() => setHandle(handles[firstWithItems] ?? ""), [side]);
  const count =
    (side === "output" ? rec.outputCounts : rec.inputCounts)?.[
      handles.indexOf(handle)
    ] ?? 0;
  return (
    <div className="fx-inspect" role="region" aria-label={`${rec.name} items`}>
      {rec.error && (
        <div className="fx-error">
          <strong>Failed</strong>
          {(rec.attempts ?? 0) > 1 ? ` after ${rec.attempts} tries` : ""}:{" "}
          {rec.error}
        </div>
      )}
      {rec.note && <p className="muted small">{rec.note}</p>}
      <div className="fx-inspect-bar">
        <div className="seg" role="group" aria-label="Items side">
          {(["input", "output"] as const).map((s) => (
            <button
              key={s}
              type="button"
              aria-pressed={side === s}
              className={side === s ? "active" : ""}
              onClick={() => setSide(s)}
            >
              {s === "input" ? "Input" : "Output"}
            </button>
          ))}
        </div>
        {handles.length > 1 && (
          <div className="seg" role="group" aria-label="Handle">
            {handles.map((h, i) => (
              <button
                key={h}
                type="button"
                aria-pressed={handle === h}
                className={handle === h ? "active" : ""}
                onClick={() => setHandle(h)}
              >
                {h}{" "}
                <span className="muted">
                  {(side === "output" ? rec.outputCounts : rec.inputCounts)?.[
                    i
                  ] ?? 0}
                </span>
              </button>
            ))}
          </div>
        )}
        <span className="muted small">
          {handles.length <= 1 && `${count} ${count === 1 ? "item" : "items"}`}
        </span>
        <span className="fx-grow" />
        {onOpen && (
          <button type="button" className="fx-btn ghost" onClick={onOpen}>
            Open Node Details
          </button>
        )}
      </div>
      {handle && (
        <ItemsView
          key={side + handle}
          job={run.jobId}
          path={rec.path}
          handle={handle}
          side={side}
          initialView="table"
          version={[rec.state, ...(rec.outputCounts ?? [])].join(",")}
          empty={<p className="muted small">No items.</p>}
        />
      )}
      {!handle && <p className="muted small">This node has no {side}.</p>}
    </div>
  );
}

// ---- Copy to Editor ----

const PIN_LIMIT = 10000;
type Choice = "trigger" | "succeeded" | "choose";

// CopyToEditor pins a run's items on the editor's nodes.
function CopyToEditor({
  run,
  graph,
  specs,
  onClose,
  onCopy,
}: {
  run: RunDetail;
  graph: Graph;
  specs: Record<string, NodeSpec>;
  onClose: () => void;
  onCopy: (pins: Record<string, Item[]>, note: string) => void;
}) {
  const recs = (run.nodes ?? []).filter(
    (r) =>
      !parentOf(r.path) &&
      r.path === r.nodeId &&
      (r.state === "succeeded" || r.state === "pinned") &&
      (r.outputCounts ?? []).some((n) => n > 0),
  );
  const inEditor = (id: string) => graph.nodes.find((n) => n.id === id);
  const missing = recs.filter((r) => !inEditor(r.nodeId));
  // Pinned items feed a node's first output, so only nodes with one
  // output (besides error) can take them.
  const several = recs.filter((r) => {
    const n = inEditor(r.nodeId);
    return (
      n &&
      ports(n, specs[n.type]).outputs.filter((h) => h !== "error").length > 1
    );
  });
  const usable = recs.filter((r) => inEditor(r.nodeId) && !several.includes(r));
  const triggers = usable.filter((r) => {
    const n = inEditor(r.nodeId)!;
    return specs[n.type]?.trigger || !ports(n, specs[n.type]).inputs.length;
  });
  const [choice, setChoice] = useState<Choice>(
    triggers.length ? "trigger" : "succeeded",
  );
  const [chosen, setChosen] = useState<Set<string>>(
    () => new Set(triggers.map((r) => r.nodeId)),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const picked =
    choice === "trigger"
      ? triggers
      : choice === "succeeded"
        ? usable
        : usable.filter((r) => chosen.has(r.nodeId));
  const items = (rs: NodeRun[]) =>
    rs.reduce((a, r) => a + (r.outputCounts?.[0] ?? 0), 0);
  const replaced = picked.filter((r) => graph.pinData?.[r.nodeId]);
  async function copy() {
    setBusy(true);
    setError("");
    try {
      const pins: Record<string, Item[]> = {};
      const skipped: string[] = [];
      for (const r of picked) {
        const n = inEditor(r.nodeId)!;
        const handle = ports(n, specs[n.type]).outputs[0] ?? "main";
        const total = r.outputCounts?.[0] ?? 0;
        if (total > PIN_LIMIT) {
          skipped.push(r.name);
          continue;
        }
        const got: Item[] = [];
        for (let offset = 0; offset < total; offset += 500) {
          const page = await api<{ items: Item[] }>(
            `/flow-runs/${run.jobId}/nodes/${encodeURIComponent(r.path)}?side=output&handle=${encodeURIComponent(handle)}&offset=${offset}&limit=500`,
          );
          got.push(...(page.items ?? []));
          if (!page.items?.length) break;
        }
        pins[r.nodeId] = got.map((it) => ({ json: it.json }));
      }
      onCopy(
        pins,
        skipped.length
          ? `${skipped.join(", ")} gave more than ${PIN_LIMIT} items, so ${skipped.length === 1 ? "it was" : "they were"} left out.`
          : "",
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Copy Run #${run.number} to the Editor`} onClose={onClose}>
      <div className="fx-copy">
        <p>
          Pins this run&apos;s items on the nodes you choose, so the next test
          starts from the same data. Nothing is saved until you save the Flow.
        </p>
        <fieldset>
          <legend className="fx-sr">Nodes to pin</legend>
          {triggers.length > 0 && (
            <label className="check">
              <input
                type="radio"
                name="copy"
                checked={choice === "trigger"}
                onChange={() => setChoice("trigger")}
              />
              <span>
                <strong>The trigger only</strong>
                <small className="muted">
                  {triggers.map((r) => r.name).join(", ")}: {items(triggers)}{" "}
                  {items(triggers) === 1 ? "item" : "items"}. The rest of the
                  Flow runs for real on the next test.
                </small>
              </span>
            </label>
          )}
          <label className="check">
            <input
              type="radio"
              name="copy"
              checked={choice === "succeeded"}
              onChange={() => setChoice("succeeded")}
            />
            <span>
              <strong>Every node that succeeded</strong>
              <small className="muted">
                {usable.length} {usable.length === 1 ? "node" : "nodes"},{" "}
                {items(usable)} {items(usable) === 1 ? "item" : "items"}.
                Testing a node later in the Flow then needs nothing earlier to
                run.
              </small>
            </span>
          </label>
          <label className="check">
            <input
              type="radio"
              name="copy"
              checked={choice === "choose"}
              onChange={() => setChoice("choose")}
            />
            <span>
              <strong>Choose nodes</strong>
            </span>
          </label>
          {choice === "choose" && (
            <div className="fx-choose">
              {usable.map((r) => (
                <label key={r.nodeId} className="check">
                  <input
                    type="checkbox"
                    checked={chosen.has(r.nodeId)}
                    onChange={(e) =>
                      setChosen((s) => {
                        const n = new Set(s);
                        if (e.target.checked) n.add(r.nodeId);
                        else n.delete(r.nodeId);
                        return n;
                      })
                    }
                  />
                  <span>
                    {r.name}{" "}
                    <small className="muted">
                      {r.outputCounts?.[0] ?? 0} items
                    </small>
                  </span>
                </label>
              ))}
            </div>
          )}
        </fieldset>
        {(missing.length > 0 || several.length > 0) && (
          <div className="fx-warn">
            {missing.length > 0 && (
              <p>
                This run used version {run.version || "of a test"}.{" "}
                <strong>{missing.map((r) => r.name).join(", ")}</strong>{" "}
                {missing.length === 1 ? "is" : "are"} not in the editor&apos;s
                version, so {missing.length === 1 ? "its" : "their"} items are
                left out.
              </p>
            )}
            {several.length > 0 && (
              <p>
                <strong>{several.map((r) => r.name).join(", ")}</strong>{" "}
                {several.length === 1 ? "has" : "have"} several outputs, and
                pinned items feed only the first, so{" "}
                {several.length === 1 ? "it is" : "they are"} left out.
              </p>
            )}
          </div>
        )}
        <p className="muted small">
          {replaced.length > 0 &&
            `${replaced.map((r) => r.name).join(", ")} already ${replaced.length === 1 ? "has" : "have"} pinned items, which are replaced. `}
          Secrets in the run were masked and stay masked in the pinned items.
        </p>
        {error && (
          <p className="error small" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="button"
            className="primary"
            disabled={busy || picked.length === 0}
            onClick={() => void copy()}
          >
            {busy ? "Copying…" : "Copy to Editor"}
          </button>
        </div>
      </div>
    </Modal>
  );
}

// ---- the Executions page ----

// useFlowRun loads a graph Flow run for the Run Inspector, again every
// second while it is active. It is null for any other execution.
export function useFlowRun(job: string, enabled: boolean): RunDetail | null {
  const [run, setRun] = useState<RunDetail | null>(null);
  useEffect(() => {
    setRun(null);
    if (!enabled) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const r = await api<RunDetail>("/flow-runs/" + job);
        if (!live) return;
        setRun(r.kind === "graph" ? r : null);
        if (r.kind !== "graph" || !activeState(r.state)) return;
        timer = setTimeout(load, r.state === "waiting" ? 3000 : 1000);
      } catch {
        // Not a Flow run's first execution.
      }
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [job, enabled]);
  return run;
}

let nodeTypes: Promise<NodeSpec[]> | null = null;

// FlowRunNodes is the Run Inspector's Nodes tab: the run's timeline and
// items, and a way into the Builder with this run shown.
export function FlowRunNodes({ run }: { run: RunDetail }) {
  const [specs, setSpecs] = useState<Record<string, NodeSpec>>({});
  useEffect(() => {
    nodeTypes ??= api<NodeSpec[]>("/flows/node-types").catch(() => {
      nodeTypes = null;
      return [];
    });
    void nodeTypes.then((l) =>
      setSpecs(Object.fromEntries(l.map((s) => [s.type, s]))),
    );
  }, []);
  const [selected, setSelected] = useState("");
  return (
    <div className="fx-nodes-tab">
      <div className="fx-nodes-bar">
        <span className="muted small">
          #{run.number} · {sourceLabel(run)} · {run.nodes?.length ?? 0}{" "}
          {run.nodes?.length === 1 ? "node record" : "node records"}
        </span>
        <a
          className="fx-btn"
          href={`#Flows?flow=${encodeURIComponent(run.flowId)}&run=${encodeURIComponent(run.jobId)}`}
        >
          Open in Builder
        </a>
      </div>
      {run.graph ? (
        <Timeline
          run={run}
          graph={run.graph}
          specs={specs}
          selected={selected}
          onSelect={setSelected}
        />
      ) : (
        <p className="muted small">This run&apos;s Flow is not available.</p>
      )}
    </div>
  );
}
