// Executions: every background run, live. A header with the queue's state
// and its controls, a metric strip of what runs, waits and failed, one
// search line of filter tokens with quick filters, the runs grouped by
// day, and the run itself beside the list (over it on narrow screens).
import { SuggestInput } from "../../components/Combobox";
import { PageStar } from "../../components/QuickAccessStar";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react";
import {
  AlertTriangle,
  Bookmark,
  ListFilter,
  Pause,
  Play,
  RefreshCw,
  Search,
  Settings2,
  Trash2,
  X,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Modal } from "../../components/ui";
import { Ago, MetricStrip, Status } from "../../components/workspace";
import {
  active,
  seconds,
  spell,
  stateWords,
  toneOf,
  type Configuration,
  type Job,
  type Source,
  type Summary,
} from "./model";
import {
  KEYS,
  QUICK,
  STATES,
  empty,
  format,
  fromLocation,
  loadViews,
  moment,
  none,
  parse,
  problems,
  query,
  saveViews,
  toLocation,
  type Filters,
  type View,
} from "./filters";
import { RunInspector } from "./RunInspector";
import { QueueSettings } from "./QueueSettings";
import { RunGroups } from "./RunGroups";
import { GroupSwitch } from "../../components/Grouped";
import { useGrouping } from "../../lib/grouping";
import "./executions.css";
import { poll } from "../../lib/poll";
import { routeEvent } from "../../lib/workroute";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { setPageExtra } from "../ai/assistant/store";
import {
  NoneInWorkspace,
  WorkspaceScope,
  useWorkspace,
} from "../../components/WorkspaceScope";
import { areaById, areaTitle, type WorkspaceArea } from "../../lib/workspaces";

export { JobDialog } from "./JobDialog";
export { memory } from "./model";
export type { Job } from "./model";

type Page = { items: Job[]; nextCursor: number; searched?: number };

// useWide reports whether the run can sit beside the list.
function useWide() {
  const query = "(min-width: 1280px)";
  const [wide, setWide] = useState(() => window.matchMedia(query).matches);
  useEffect(() => {
    const m = window.matchMedia(query);
    const change = () => setWide(m.matches);
    m.addEventListener("change", change);
    return () => m.removeEventListener("change", change);
  }, []);
  return wide;
}

// day names a run's day: Today, Yesterday, or the date.
function dayOf(at: string, now = new Date()) {
  const d = new Date(at);
  const start = new Date(now);
  start.setHours(0, 0, 0, 0);
  const diff = Math.round(
    (start.getTime() - new Date(d).setHours(0, 0, 0, 0)) / 86400000,
  );
  if (diff === 0) return "Today";
  if (diff === 1) return "Yesterday";
  return formatDate(d, {
    weekday: "long",
    day: "numeric",
    month: "long",
    year: d.getFullYear() === now.getFullYear() ? undefined : "numeric",
  });
}

const percent = (n: number) =>
  n >= 0.999 && n < 1 ? "99.9%" : (n * 100).toFixed(n < 0.1 ? 1 : 0) + "%";

export default function Executions({
  username = "",
  area,
  onOpenSource,
}: {
  username?: string;
  /** The workspace whose own tab this is; its runs come first. */
  area?: WorkspaceArea;
  onOpenSource?: (source: Source) => void;
}) {
  const start = fromLocation();
  const [line, setLine] = useState(start.line),
    [draft, setDraft] = useState(start.line),
    [run, setRun] = useState(start.run),
    [first, setFirst] = useState<Job[]>([]),
    [firstNext, setFirstNext] = useState(0),
    [older, setOlder] = useState<Job[]>([]),
    [olderNext, setOlderNext] = useState(-1),
    [searched, setSearched] = useState(0),
    [loaded, setLoaded] = useState(false),
    [loadingMore, setLoadingMore] = useState(false),
    [error, setError] = useState(""),
    [summary, setSummary] = useState<Summary | null>(null),
    [summaryError, setSummaryError] = useState(false),
    [config, setConfig] = useState<Configuration | null>(null),
    [live, setLive] = useState(true),
    [updatedAt, setUpdatedAt] = useState(0),
    [selected, setSelected] = useState<Set<string>>(new Set()),
    [notice, setNotice] = useState(""),
    [settings, setSettings] = useState(false),
    [bulk, setBulk] = useState<"" | "cancel" | "resolve">(""),
    [cancelOne, setCancelOne] = useState<Job | null>(null),
    [busy, setBusy] = useState(false),
    [now, setNow] = useState(Date.now()),
    [refresh, setRefresh] = useState(0),
    [grouped, setGrouped] = useGrouping("executions", username, false),
    [tick, setTick] = useState(0);
  // The groups cost more to read than the newest runs: every 10 seconds.
  useEffect(() => {
    if (grouped && live) return poll(() => setTick((n) => n + 1), 10_000);
  }, [grouped, live]);
  const wide = useWide();
  const scope = useWorkspace(area, /^#Executions(\?|$)/);
  const filters = useMemo(
    () => ({ ...parse(line), workspace: scope.id }),
    [line, scope.id],
  );
  const issues = problems(filters);
  const filtered = !empty(filters);
  // The assistant sees the filter line and the open run (WMI-1913).
  useEffect(() => {
    setPageExtra("automation/executions", {
      filters: line.trim() ? { filter: line.trim() } : undefined,
      item: run ? { kind: "execution", id: run, name: run } : undefined,
    });
    return () => setPageExtra("automation/executions", null);
  }, [line, run]);

  // Another workspace's runs start from the newest.
  useEffect(() => {
    setOlder([]);
    setOlderNext(-1);
    setSelected(new Set());
    setLoaded(false);
  }, [scope.id]);
  // The address carries the filter line and the open run.
  useEffect(() => {
    const read = () => {
      if (!location.hash.startsWith("#Executions")) return;
      const at = fromLocation();
      setLine(at.line);
      setDraft(at.line);
      setRun(at.run);
    };
    window.addEventListener("popstate", read);
    window.addEventListener("hashchange", read);
    window.addEventListener(routeEvent, read);
    return () => {
      window.removeEventListener("popstate", read);
      window.removeEventListener("hashchange", read);
      window.removeEventListener(routeEvent, read);
    };
  }, []);
  const place = useCallback(
    (nextLine: string, nextRun: string, push = false) => {
      const hash = toLocation(nextLine, nextRun, scope.id);
      if (location.hash !== hash)
        history[push ? "pushState" : "replaceState"](null, "", hash);
    },
    [scope.id],
  );
  function apply(next: string) {
    const tidy = next.trim() ? format(parse(next)) : "";
    setLine(tidy);
    setDraft(tidy);
    setOlder([]);
    setOlderNext(-1);
    setSelected(new Set());
    setLoaded(false);
    place(tidy, run);
  }
  const applyFilters = (f: Filters) => apply(format(f));
  // Opening a run adds a history entry, so Back closes it again.
  function open(id: string) {
    setRun(id);
    place(line, id, !run);
  }
  const listRef = useRef<HTMLDivElement>(null);
  function close() {
    const was = run;
    setRun("");
    place(line, "");
    requestAnimationFrame(() =>
      listRef.current
        ?.querySelector<HTMLElement>(`[data-run="${was}"] .row-link`)
        ?.focus(),
    );
  }

  // The newest page refreshes while live; older pages are kept as read.
  useEffect(() => {
    if (grouped) return;
    let alive = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      if (problems(filters).length) {
        setFirst([]);
        setFirstNext(0);
        setLoaded(true);
        return;
      }
      try {
        const page = await api<Page>(query(filters));
        if (!alive) return;
        setFirst(page.items);
        setFirstNext(page.nextCursor);
        setSearched(page.searched ?? 0);
        setUpdatedAt(Date.now());
        setError("");
      } catch (e) {
        if (alive) setError(message(e));
      } finally {
        if (alive) {
          setLoaded(true);
          // Searching output is heavier; refresh it less often.
          if (live) timer = setTimeout(poll, filters.text ? 10000 : 2000);
        }
      }
    }
    void poll();
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [filters, live, refresh, grouped]);
  useEffect(() => {
    let alive = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const s = await api<Summary>("/jobs/summary");
        if (alive) {
          setSummary(s);
          setSummaryError(false);
        }
      } catch {
        if (alive) setSummaryError(true);
      } finally {
        if (alive && live) timer = setTimeout(poll, 3000);
      }
    }
    void poll();
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [live, refresh]);
  useEffect(() => {
    void api<Configuration>("/jobs/settings")
      .then(setConfig)
      .catch((e) => setError(message(e)));
  }, [refresh]);
  // Running durations count up.
  const running = first.some((j) => j.state === "running");
  useEffect(() => {
    if (!running) return;
    return poll(() => setNow(Date.now()), 1000);
  }, [running]);

  const items = useMemo(() => {
    const seen = new Set(first.map((j) => j.id));
    const last = first.length ? first[first.length - 1].sequence : Infinity;
    return [
      ...first,
      ...older.filter((j) => !seen.has(j.id) && j.sequence < last),
    ];
  }, [first, older]);
  const next = olderNext >= 0 ? olderNext : firstNext;
  async function more() {
    setLoadingMore(true);
    try {
      const page = await api<Page>(query(filters, next));
      setOlder((o) => [...o, ...page.items]);
      setOlderNext(page.nextCursor);
      if (page.searched) setSearched((n) => n + (page.searched ?? 0));
    } catch (e) {
      setError(message(e));
    } finally {
      setLoadingMore(false);
    }
  }
  const groups = useMemo(() => {
    const out: { label: string; items: Job[] }[] = [];
    for (const j of items) {
      const label = dayOf(j.createdAt);
      if (out.at(-1)?.label === label) out.at(-1)!.items.push(j);
      else out.push({ label, items: [j] });
    }
    return out;
  }, [items]);

  async function setPaused(paused: boolean) {
    setBusy(true);
    try {
      const current = await api<Configuration>("/jobs/settings");
      const saved = await api<Configuration>("/jobs/settings", "PUT", {
        ...current,
        paused,
      });
      setConfig(saved);
      setSummary((s) => (s ? { ...s, paused } : s));
      setNotice(
        paused
          ? "Queue paused. Running work finishes; nothing new starts until you resume it."
          : "Queue resumed. Waiting work starts as slots free up.",
      );
      setRefresh((n) => n + 1);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  const chosen = items.filter((j) => selected.has(j.id));
  const cancellable = chosen.filter((j) => active(j) && !j.cancelRequested);
  const resolvable = chosen.filter(
    (j) => (j.state === "failed" || j.state === "cancelled") && !j.resolvedAt,
  );
  async function runBulk(kind: "cancel" | "resolve") {
    setBusy(true);
    const targets = kind === "cancel" ? cancellable : resolvable;
    let failed = 0;
    for (const j of targets) {
      try {
        if (kind === "cancel") await api("/jobs/" + j.id + "/cancel", "POST");
        else
          await api("/jobs/" + j.id + "/resolve", "POST", {
            resolved: true,
            note: "",
          });
      } catch {
        failed++;
      }
    }
    const done = targets.length - failed;
    setNotice(
      (kind === "cancel"
        ? `Asked ${done} run${done === 1 ? "" : "s"} to stop.`
        : `Marked ${done} run${done === 1 ? "" : "s"} resolved.`) +
        (failed
          ? ` ${failed} could not be changed; they may have finished.`
          : ""),
    );
    setSelected(new Set());
    setBulk("");
    setBusy(false);
    setRefresh((n) => n + 1);
  }
  async function cancelRun(j: Job) {
    setBusy(true);
    try {
      await api("/jobs/" + j.id + "/cancel", "POST");
      setNotice(
        j.state === "pending"
          ? `Removed “${j.label}” from the queue.`
          : `Asked “${j.label}” to stop.`,
      );
      setRefresh((n) => n + 1);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      setCancelOne(null);
    }
  }
  const toggle = (id: string) =>
    setSelected((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });

  // Keyboard: arrows (or j and k) move between runs, x selects, / searches.
  function rowKeys(e: KeyboardEvent<HTMLDivElement>) {
    const target = e.target as HTMLElement;
    if (!target.classList.contains("row-link")) return;
    const links = [
      ...(listRef.current?.querySelectorAll<HTMLElement>("tbody .row-link") ??
        []),
    ];
    const i = links.indexOf(target);
    const go = (d: number) => {
      e.preventDefault();
      links[Math.min(links.length - 1, Math.max(0, i + d))]?.focus();
    };
    if (e.key === "ArrowDown" || e.key === "j") go(1);
    else if (e.key === "ArrowUp" || e.key === "k") go(-1);
    else if (e.key === "Home") go(-i);
    else if (e.key === "End") go(links.length);
    else if (e.key === "x") {
      e.preventDefault();
      const id = target.closest("tr")?.dataset.run;
      if (id && !grouped) toggle(id);
    }
  }
  // "/" stays the app's global search; the filter line has no shortcut.
  const search = useRef<HTMLInputElement>(null);

  const paused = summary?.paused ?? config?.paused ?? false;
  const dispatcherDown = summary ? !summary.dispatcher.ok : false;
  const waitingOf = (j: Job) => j.waiting ?? summary?.waiting[j.id];
  const unknown = summaryError || !summary;
  const metrics = [
    {
      label: "Running",
      value: unknown ? "Unknown" : summary.running,
      detail: unknown
        ? undefined
        : `${summary.slots.busy} of ${summary.slots.total} shared slots busy` +
          (summary.slots.stuck
            ? ` · ${summary.slots.stuck} held by a stuck run`
            : ""),
    },
    {
      label: "Waiting",
      value: unknown ? "Unknown" : summary.pending,
      detail: unknown ? undefined : summary.oldestPendingAt ? (
        <Ago at={summary.oldestPendingAt} prefix="oldest queued " />
      ) : (
        "Nothing waiting"
      ),
    },
    {
      label: "Failed, last 24 hours",
      value: unknown ? "Unknown" : summary.day.failed,
      detail: unknown ? undefined : summary.unresolved ? (
        <button
          type="button"
          className="text-button ex-metric-link"
          onClick={() => {
            const line = format({
              ...none,
              states: ["failed"],
              resolved: "no",
            });
            apply(line);
            // The count is the whole queue's.
            if (scope.id) scope.show(true);
          }}
        >
          {summary.unresolved} Unresolved in All
        </button>
      ) : (
        "None unresolved"
      ),
    },
    {
      label: "Success rate, 24 hours",
      value: unknown
        ? "Unknown"
        : summary.day.successRate === undefined
          ? "—"
          : percent(summary.day.successRate),
      detail: unknown
        ? undefined
        : summary.day.succeeded + summary.day.failed
          ? `${summary.day.succeeded} of ${summary.day.succeeded + summary.day.failed} finished runs; cancellations aside`
          : "No runs finished",
    },
    {
      label: "p95 duration, 24 hours",
      value: unknown
        ? "Unknown"
        : summary.day.p95Seconds === undefined
          ? "—"
          : spell(summary.day.p95Seconds),
      detail: unknown ? undefined : "95% of runs finished within this",
    },
  ];
  const inspector = run ? (
    <RunInspector
      id={run}
      waiting={summary?.waiting[run]}
      onClose={close}
      onChanged={() => setRefresh((n) => n + 1)}
      onOpenSource={onOpenSource}
      onResume={config && paused ? () => setPaused(false) : undefined}
    />
  ) : null;
  const allShown = items.length > 0 && items.every((j) => selected.has(j.id));
  return (
    <div className={"ex-page" + (run && wide ? " with-run" : "")}>
      <div className="ex-main">
        <header className="resource-head ex-head">
          <div className="resource-head-row">
            <div className="resource-identity">
              <div className="resource-title">
                <h1>Executions</h1>
                <PageStar />
              </div>
              <p className="resource-meta ex-queue-line">
                {dispatcherDown ? (
                  <Status tone="bad">Dispatcher stopped</Status>
                ) : paused ? (
                  <Status tone="warn">Queue paused</Status>
                ) : summary ? (
                  <Status tone="good">Queue running</Status>
                ) : (
                  <Status tone="unknown">Queue state unknown</Status>
                )}
                <HelpTip as="span" doc="jobs">
                  Background work keeps running when you leave. Nothing is
                  retried automatically.
                </HelpTip>
              </p>
            </div>
            <div className="resource-actions">
              {config && (
                <button
                  type="button"
                  className={paused ? "primary" : ""}
                  disabled={busy}
                  onClick={() => setPaused(!paused)}
                >
                  {paused ? (
                    <Play size={16} aria-hidden="true" />
                  ) : (
                    <Pause size={16} aria-hidden="true" />
                  )}
                  {paused ? "Resume Queue" : "Pause Queue"}
                </button>
              )}
              {config && (
                <button type="button" onClick={() => setSettings(true)}>
                  <Settings2 size={16} aria-hidden="true" />
                  Queue Settings
                </button>
              )}
            </div>
          </div>
        </header>
        {notice && (
          <p className="ex-notice" role="status">
            <span>{notice}</span>
            <button
              type="button"
              className="icon-button"
              aria-label="Dismiss"
              onClick={() => setNotice("")}
            >
              <X size={16} />
            </button>
          </p>
        )}
        {summary && dispatcherDown && (
          <p className="ex-alert bad" role="alert">
            <AlertTriangle size={18} aria-hidden="true" />
            <span>
              <strong>Nothing can start: </strong>
              {summary.dispatcher.problem ??
                "Core's jobs dispatcher is not running"}
              {summary.dispatcher.heartbeat ? (
                <>
                  {" "}
                  (it last looked for work{" "}
                  <Ago at={summary.dispatcher.heartbeat} />)
                </>
              ) : null}
              . {summary.pending} run
              {summary.pending === 1 ? " waits" : "s wait"}.{" "}
              {summary.dispatcher.action ? summary.dispatcher.action + "." : ""}
            </span>
          </p>
        )}
        {summary && !dispatcherDown && paused && summary.pending > 0 && (
          <p className="ex-alert warn">
            <AlertTriangle size={18} aria-hidden="true" />
            <span>
              <strong>The queue is paused. </strong>
              {summary.pending} run{summary.pending === 1 ? " waits" : "s wait"}{" "}
              and start{summary.pending === 1 ? "s" : ""} when you resume it.
            </span>
          </p>
        )}
        {summary && summary.slots.stuck > 0 && (
          <p className="ex-alert warn">
            <AlertTriangle size={18} aria-hidden="true" />
            <span>
              <strong>
                {summary.slots.stuck} run{summary.slots.stuck === 1 ? "" : "s"}{" "}
                did not stop after being stopped
              </strong>{" "}
              and still hold{summary.slots.stuck === 1 ? "s" : ""} a shared
              slot, for up to 15 minutes or until{" "}
              {summary.slots.stuck === 1 ? "it ends" : "they end"}. They are
              recorded as failed; restarting Core ends them.
            </span>
          </p>
        )}
        <MetricStrip label="Queue summary" items={metrics} />
        {scope.own && (
          <WorkspaceScope
            area={scope.own}
            all={scope.all}
            onChange={scope.show}
          />
        )}
        <section className="rpanel ex-list" aria-labelledby="ex-runs">
          <header>
            <h2 id="ex-runs">Runs</h2>
            <div className="rpanel-aside">
              <span className="rpanel-meta" aria-live="off">
                {!live
                  ? "Updates paused"
                  : grouped
                    ? "Live · every 10 seconds"
                    : updatedAt
                      ? `Live · every ${filters.text ? 10 : 2} seconds`
                      : "Connecting…"}
              </span>
              <GroupSwitch
                label="Group by Job"
                on={grouped}
                onChange={(on) => {
                  setGrouped(on);
                  setSelected(new Set());
                  setLoaded(false);
                }}
              />
              <button
                type="button"
                className="ex-toggle"
                aria-pressed={!live}
                onClick={() => setLive(!live)}
              >
                {live ? (
                  <Pause size={16} aria-hidden="true" />
                ) : (
                  <Play size={16} aria-hidden="true" />
                )}
                {live ? "Pause Updates" : "Resume Updates"}
              </button>
              {!live && (
                <button
                  type="button"
                  className="icon-button"
                  aria-label="Refresh now"
                  onClick={() => setRefresh((n) => n + 1)}
                >
                  <RefreshCw size={16} />
                </button>
              )}
            </div>
          </header>
          <FilterBar
            draft={draft}
            setDraft={setDraft}
            filters={filters}
            line={line}
            me={username}
            summary={summary}
            inputRef={search}
            onApply={apply}
            onFilters={applyFilters}
          />
          {(issues.length > 0 || (filters.text && (loaded || grouped))) && (
            <p className="ex-filter-note" role="status">
              {issues.length
                ? issues.join(" ")
                : grouped
                  ? "Words find jobs by name here. Turn off Group by Job to search the output."
                  : `Searched the output of ${searched} recent run${searched === 1 ? "" : "s"}${next ? "; load older runs to search further" : ""}.`}
            </p>
          )}
          {selected.size > 0 && (
            <div className="ex-bulk" role="region" aria-label="Selected runs">
              <span>{selected.size} selected</span>
              {cancellable.length > 0 && (
                <button type="button" onClick={() => setBulk("cancel")}>
                  Cancel {cancellable.length}
                </button>
              )}
              {resolvable.length > 0 && (
                <button type="button" onClick={() => setBulk("resolve")}>
                  Mark {resolvable.length} Resolved
                </button>
              )}
              <button type="button" onClick={() => setSelected(new Set())}>
                Clear Selection
              </button>
            </div>
          )}
          <ErrorBox error={error} />
          {grouped ? (
            issues.length === 0 && (
              <div ref={listRef} onKeyDown={rowKeys}>
                <RunGroups
                  filters={filters}
                  version={`${tick}.${refresh}`}
                  scope={scope}
                  run={run}
                  onOpen={open}
                  onClear={() => apply("")}
                />
              </div>
            )
          ) : !loaded ? (
            <LoadingPlaceholder
              label="Loading executions…"
              headers={["Run", "Status", "Started by", "Queued", "Duration"]}
            />
          ) : items.length === 0 ? (
            error ? (
              <div className="quiet-state">
                <button type="button" onClick={() => setRefresh((n) => n + 1)}>
                  Try Again
                </button>
              </div>
            ) : scope.id && !filtered ? (
              <NoneInWorkspace of="Executions" view={scope}>
                Nothing has run for this workspace's pages yet.
              </NoneInWorkspace>
            ) : (
              <Empty
                title={filtered ? "No Executions Match" : "No Executions Yet"}
                action={
                  filtered ? (
                    <button type="button" onClick={() => apply("")}>
                      Clear Filters
                    </button>
                  ) : undefined
                }
              >
                {filtered
                  ? "Nothing in the history matches these filters."
                  : "Nothing has run yet."}
              </Empty>
            )
          ) : (
            <div
              className="table-scroll ex-table"
              data-own-cards
              ref={listRef}
              onKeyDown={rowKeys}
            >
              <table aria-label="Executions">
                <thead>
                  <tr>
                    <th scope="col" className="ex-pick">
                      <input
                        type="checkbox"
                        aria-label="Select every run shown"
                        checked={allShown}
                        onChange={() =>
                          setSelected(
                            allShown
                              ? new Set()
                              : new Set(items.map((j) => j.id)),
                          )
                        }
                      />
                    </th>
                    <th scope="col">Run</th>
                    <th scope="col">Status</th>
                    <th scope="col" className="ex-who">
                      Started By
                    </th>
                    <th scope="col" className="ex-when">
                      Queued
                    </th>
                    <th scope="col" className="num">
                      Duration
                    </th>
                    <th scope="col" className="ex-act">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                {groups.map((g) => (
                  <tbody key={g.label}>
                    <tr className="ex-day">
                      <th colSpan={7} scope="colgroup">
                        {g.label}
                        <span>
                          {g.items.length} run{g.items.length === 1 ? "" : "s"}
                        </span>
                      </th>
                    </tr>
                    {g.items.map((j) => {
                      const why =
                        j.state === "pending" ? waitingOf(j) : undefined;
                      return (
                        <tr
                          key={j.id}
                          data-run={j.id}
                          className={
                            (j.id === run ? "open " : "") +
                            (selected.has(j.id) ? "picked" : "")
                          }
                          aria-current={j.id === run ? "true" : undefined}
                        >
                          <td className="ex-pick">
                            <input
                              type="checkbox"
                              aria-label={"Select " + j.label}
                              checked={selected.has(j.id)}
                              onChange={() => toggle(j.id)}
                            />
                          </td>
                          <th scope="row">
                            <button
                              type="button"
                              className="row-link"
                              onClick={() => open(j.id)}
                            >
                              {j.label}
                            </button>
                            <span className="row-detail">
                              <span className="ex-mono">{j.kind}</span>
                              {j.tag ? " · tag " + j.tag : ""}
                              {j.priority ? " · priority " + j.priority : ""}
                              {j.remote ? " · on a worker" : ""} · #{j.sequence}
                              {scope.all && j.workspace
                                ? " · " + areaTitle(areaById(j.workspace))
                                : ""}
                            </span>
                          </th>
                          <td className="ex-state">
                            <Status tone={toneOf(j)}>{stateWords(j)}</Status>
                            {j.state === "running" &&
                              j.progress?.percent !== undefined && (
                                <span className="ex-meter">
                                  <progress
                                    max={100}
                                    value={j.progress.percent}
                                    aria-label={`${j.label}: ${Math.round(j.progress.percent)}%`}
                                  />
                                  {Math.round(j.progress.percent)}%
                                  {j.progress.message
                                    ? " · " + j.progress.message
                                    : ""}
                                </span>
                              )}
                            {why && (
                              <span className="ex-why">{why.reason}</span>
                            )}
                          </td>
                          <td className="ex-who">{j.actor}</td>
                          <td className="ex-when">
                            <Ago at={j.createdAt} />
                          </td>
                          <td className="num">{spell(seconds(j, now))}</td>
                          <td className="ex-act">
                            {active(j) && !j.cancelRequested && (
                              <button
                                type="button"
                                className="text-button"
                                aria-label={"Cancel " + j.label}
                                onClick={() => setCancelOne(j)}
                              >
                                Cancel
                              </button>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                ))}
              </table>
            </div>
          )}
          {!grouped && loaded && items.length > 0 && (
            <footer className="ex-foot">
              <span>
                {items.length} run{items.length === 1 ? "" : "s"} shown
                <span className="ex-keys">
                  {" "}
                  · <kbd>↑</kbd> <kbd>↓</kbd> move · <kbd>x</kbd> select ·{" "}
                  <kbd>Esc</kbd> closes a run
                </span>
              </span>
              {next > 0 && (
                <button type="button" disabled={loadingMore} onClick={more}>
                  {loadingMore ? "Loading…" : "Load Older Runs"}
                </button>
              )}
            </footer>
          )}
        </section>
      </div>
      {inspector &&
        (wide ? (
          <aside
            className="rpanel ex-inspector"
            aria-label="Run"
            onKeyDown={(e) => {
              if (
                e.key === "Escape" &&
                !(e.target as HTMLElement).closest("dialog")
              ) {
                e.preventDefault();
                close();
              }
            }}
          >
            {inspector}
          </aside>
        ) : (
          <RunSheet onClose={close}>{inspector}</RunSheet>
        ))}
      {settings && config && (
        <QueueSettings
          config={config}
          onClose={() => setSettings(false)}
          onSaved={(c, text) => {
            setConfig(c);
            setSettings(false);
            setNotice(text);
            setRefresh((n) => n + 1);
          }}
        />
      )}
      {bulk && (
        <Modal
          title={
            bulk === "cancel"
              ? `Cancel ${cancellable.length} Run${cancellable.length === 1 ? "" : "s"}?`
              : `Mark ${resolvable.length} Run${resolvable.length === 1 ? "" : "s"} Resolved?`
          }
          onClose={() => setBulk("")}
        >
          <p>
            {bulk === "cancel"
              ? "Waiting runs leave the queue. Running ones are asked to stop. Engine changes already applied are not rolled back, and remote operations may still finish."
              : "Each run keeps its outcome; resolving marks the failure as handled, under your name. You can reopen any of them."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setBulk("")}>
              {bulk === "cancel" ? "Keep Them" : "Not Now"}
            </button>
            <button
              type="button"
              className={bulk === "cancel" ? "danger" : "primary"}
              disabled={busy}
              onClick={() => runBulk(bulk)}
            >
              {bulk === "cancel" ? "Confirm Cancellation" : "Mark Resolved"}
            </button>
          </div>
        </Modal>
      )}
      {cancelOne && (
        <Modal
          title="Cancel This Execution?"
          onClose={() => setCancelOne(null)}
        >
          <p>
            <strong>{cancelOne.label}</strong>:{" "}
            {cancelOne.state === "pending"
              ? "it leaves the queue without running."
              : "it is asked to stop. Engine changes already applied are not rolled back, and remote operations may still finish."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setCancelOne(null)}>
              Keep Running
            </button>
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => cancelRun(cancelOne)}
            >
              Confirm Cancellation
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

// RunSheet shows the run over the list on narrow screens.
function RunSheet({
  children,
  onClose,
}: {
  children: ReactNode;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    d?.showModal();
    return () => d?.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className="ex-sheet ex-run-sheet"
      aria-label="Run"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
    >
      {children}
    </dialog>
  );
}

// FilterBar is the search line with key suggestions, the quick filters,
// a form for every filter, and saved views.
function FilterBar({
  draft,
  setDraft,
  filters,
  line,
  me,
  summary,
  inputRef,
  onApply,
  onFilters,
}: {
  draft: string;
  setDraft: (v: string) => void;
  filters: Filters;
  line: string;
  me: string;
  summary: Summary | null;
  inputRef: RefObject<HTMLInputElement | null>;
  onApply: (line: string) => void;
  onFilters: (f: Filters) => void;
}) {
  const id = useId();
  const [focus, setFocus] = useState(false),
    [pick, setPick] = useState(0),
    [arrowed, setArrowed] = useState(false),
    [panel, setPanel] = useState<"" | "filters" | "views">(""),
    [views, setViews] = useState<View[]>(loadViews),
    [name, setName] = useState("");
  // Suggestions complete the word being typed: a key, then its values.
  const word = draft.match(/(?:^|\s)(\S*)$/)?.[1] ?? "";
  const suggestions = useMemo(() => {
    const m = /^([a-z]+):(.*)$/i.exec(word);
    if (!m) {
      if (!word) return [];
      return KEYS.filter(
        ([k]) => k.startsWith(word.toLowerCase()) && k !== word,
      ).map(([k, hint]) => ({ value: k + ":", hint }));
    }
    const key = m[1].toLowerCase();
    const typed = m[2].toLowerCase();
    const values =
      key === "state"
        ? [...STATES]
        : key === "kind"
          ? (summary?.kinds ?? [])
          : key === "person"
            ? (summary?.people ?? [])
            : key === "tag"
              ? (summary?.tags ?? [])
              : key === "resolved"
                ? ["no", "yes"]
                : key === "after" || key === "before"
                  ? ["today", "yesterday", "1h", "24h", "7d", "30d"]
                  : [];
    return values
      .filter(
        (v) => v.toLowerCase().startsWith(typed) && v.toLowerCase() !== typed,
      )
      .slice(0, 8)
      .map((v) => ({
        value: key + ":" + (/\s/.test(v) ? `"${v}"` : v),
        hint: "",
      }));
  }, [word, summary]);
  const showing = focus && suggestions.length > 0;
  useEffect(() => {
    setPick(0);
    setArrowed(false);
  }, [word]);
  function choose(value: string) {
    const head = draft.slice(0, draft.length - word.length);
    setDraft(head + value + (value.endsWith(":") ? "" : " "));
    inputRef.current?.focus();
  }
  function submit(e: FormEvent) {
    e.preventDefault();
    onApply(draft);
  }
  const close = useCallback(() => setPanel(""), []);
  const changed = draft.trim() !== line;
  return (
    <div className="ex-filters">
      <form role="search" className="ex-search" onSubmit={submit}>
        <Search size={16} aria-hidden="true" />
        <input
          ref={inputRef}
          role="combobox"
          aria-label="Filter executions"
          aria-describedby={id + "-hint"}
          aria-autocomplete="list"
          aria-expanded={showing}
          aria-controls={id + "-list"}
          aria-activedescendant={showing ? `${id}-o${pick}` : undefined}
          placeholder="Filter: state:failed kind:action.run person:… or words in the output"
          spellCheck={false}
          autoComplete="off"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onFocus={() => setFocus(true)}
          onBlur={() => setTimeout(() => setFocus(false), 120)}
          onKeyDown={(e) => {
            if (!showing) {
              if (e.key === "Escape" && draft !== line) {
                e.preventDefault();
                setDraft(line);
              }
              return;
            }
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              const d = e.key === "ArrowDown" ? 1 : -1;
              setPick((p) => (p + d + suggestions.length) % suggestions.length);
              setArrowed(true);
            } else if (
              e.key === "Tab" ||
              // Enter completes a value, or a key chosen with the arrows;
              // otherwise it searches what was typed.
              (e.key === "Enter" && (word.includes(":") || arrowed))
            ) {
              e.preventDefault();
              choose(suggestions[pick].value);
            } else if (e.key === "Escape") {
              e.preventDefault();
              setFocus(false);
            }
          }}
        />
        {showing && (
          <ul
            className="ex-suggest"
            role="listbox"
            id={id + "-list"}
            aria-label="Suggestions"
          >
            {suggestions.map((s, i) => (
              <li
                key={s.value}
                id={`${id}-o${i}`}
                role="option"
                aria-selected={i === pick}
                onMouseDown={(e) => {
                  e.preventDefault();
                  choose(s.value);
                }}
              >
                <span className="ex-mono">{s.value}</span>
                {s.hint && <span>{s.hint}</span>}
              </li>
            ))}
          </ul>
        )}
        {draft && (
          <button
            type="button"
            className="icon-button"
            aria-label="Clear filters"
            onClick={() => {
              setDraft("");
              onApply("");
            }}
          >
            <X size={16} />
          </button>
        )}
        <button type="submit" className={"ex-apply" + (changed ? " due" : "")}>
          Search
        </button>
      </form>
      <p className="sr-only" id={id + "-hint"}>
        Type filters such as state:failed, kind:action.run, person:name,
        tag:name, resolved:no, after:24h or before:2026-10-01, and any words to
        find in the output. Press Enter to apply.
      </p>
      <div className="ex-chips" role="group" aria-label="Quick filters">
        {QUICK.filter((q) => q.id !== "mine" || me).map((q) => (
          <button
            key={q.id}
            type="button"
            className="ex-chip"
            aria-pressed={q.on(filters, me)}
            onClick={() => onFilters(q.toggle(filters, me))}
          >
            {q.label}
          </button>
        ))}
      </div>
      <div className="ex-filter-tools">
        <Popover
          label="All filters"
          icon={<ListFilter size={16} aria-hidden="true" />}
          open={panel === "filters"}
          onToggle={() => setPanel(panel === "filters" ? "" : "filters")}
          onClose={close}
        >
          <AllFilters
            filters={filters}
            summary={summary}
            onApply={(f) => {
              onFilters(f);
              close();
            }}
          />
        </Popover>
        <Popover
          label="Views"
          icon={<Bookmark size={16} aria-hidden="true" />}
          open={panel === "views"}
          onToggle={() => setPanel(panel === "views" ? "" : "views")}
          onClose={close}
        >
          <div className="ex-views">
            {views.length === 0 ? (
              <p className="ex-quiet">
                No saved views. Views are kept in this browser.
              </p>
            ) : (
              <ul aria-label="Saved views">
                {views.map((v) => (
                  <li key={v.name}>
                    <button
                      type="button"
                      className="row-link"
                      aria-current={v.line === line ? "true" : undefined}
                      onClick={() => {
                        onApply(v.line);
                        close();
                      }}
                    >
                      {v.name}
                      <span className="ex-mono">{v.line || "Every Run"}</span>
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={"Delete view " + v.name}
                      onClick={() => {
                        const left = views.filter((x) => x.name !== v.name);
                        setViews(left);
                        saveViews(left);
                      }}
                    >
                      <Trash2 size={16} />
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <form
              className="ex-inline-form"
              onSubmit={(e) => {
                e.preventDefault();
                const n = name.trim();
                if (!n) return;
                const next = [
                  ...views.filter((v) => v.name !== n),
                  { name: n, line },
                ];
                setViews(next);
                saveViews(next);
                setName("");
              }}
            >
              <input
                aria-label="View name"
                placeholder="Name these filters"
                maxLength={60}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
              <button type="submit" disabled={!name.trim()}>
                Save View
              </button>
            </form>
          </div>
        </Popover>
      </div>
    </div>
  );
}

// Popover is a button with a panel under it; Escape and a click outside
// close it, and focus returns to the button.
function Popover({
  label,
  icon,
  open,
  onToggle,
  onClose,
  children,
}: {
  label: string;
  icon: ReactNode;
  open: boolean;
  onToggle: () => void;
  onClose: () => void;
  children: ReactNode;
}) {
  const id = useId();
  const host = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => {
      if (!host.current?.contains(e.target as Node)) onClose();
    };
    document.addEventListener("mousedown", outside);
    host.current
      ?.querySelector<HTMLElement>(
        ".ex-pop input, .ex-pop select, .ex-pop button",
      )
      ?.focus();
    return () => document.removeEventListener("mousedown", outside);
  }, [open, onClose]);
  return (
    <div
      className="ex-pop-host"
      ref={host}
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.stopPropagation();
          onClose();
          button.current?.focus();
        }
      }}
    >
      <button
        ref={button}
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={onToggle}
      >
        {icon}
        {label}
      </button>
      {open && (
        <div className="ex-pop" id={id} role="group" aria-label={label}>
          {children}
        </div>
      )}
    </div>
  );
}

// local writes a moment for a datetime-local input.
function local(value: string) {
  const d = moment(value);
  if (!d) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// AllFilters edits every filter as a form, for people who prefer fields
// to tokens; it writes the same search line.
function AllFilters({
  filters,
  summary,
  onApply,
}: {
  filters: Filters;
  summary: Summary | null;
  onApply: (f: Filters) => void;
}) {
  const [f, setF] = useState<Filters>(filters);
  const set = (k: keyof Filters, v: string) => setF({ ...f, [k]: v });
  return (
    <form
      className="ex-all"
      onSubmit={(e) => {
        e.preventDefault();
        onApply(f);
      }}
    >
      <fieldset>
        <legend>State</legend>
        <div className="ex-checks">
          {STATES.map((s) => (
            <label key={s} className="check">
              <input
                type="checkbox"
                checked={f.states.includes(s)}
                onChange={(e) =>
                  setF({
                    ...f,
                    states: e.target.checked
                      ? [...f.states, s]
                      : f.states.filter((x) => x !== s),
                  })
                }
              />
              {s === "pending" ? "waiting" : s}
            </label>
          ))}
        </div>
      </fieldset>
      <label>
        Kind
        <SuggestInput
          suggestions={summary?.kinds ?? []}
          value={f.kind}
          placeholder="action.run, flow.run…"
          onChange={(e) => set("kind", e.target.value)}
        />
      </label>
      <label>
        Started by
        <SuggestInput
          suggestions={summary?.people ?? []}
          value={f.person}
          onChange={(e) => set("person", e.target.value)}
        />
      </label>
      <label>
        Worker tag
        <SuggestInput
          suggestions={summary?.tags ?? []}
          value={f.tag}
          onChange={(e) => set("tag", e.target.value)}
        />
      </label>
      <label>
        Resolution
        <select
          value={f.resolved}
          onChange={(e) => set("resolved", e.target.value)}
        >
          <option value="">Resolved or not</option>
          <option value="no">Unresolved</option>
          <option value="yes">Resolved</option>
        </select>
      </label>
      <div className="ex-pair">
        <label>
          Queued after
          <input
            type="datetime-local"
            value={local(f.after)}
            onChange={(e) => set("after", e.target.value)}
          />
        </label>
        <label>
          Queued before
          <input
            type="datetime-local"
            value={local(f.before)}
            onChange={(e) => set("before", e.target.value)}
          />
        </label>
      </div>
      <label>
        Text in output
        <input
          value={f.text}
          placeholder="Searches the newest 2000 matching runs"
          onChange={(e) => set("text", e.target.value)}
        />
      </label>
      <div className="ex-inline-actions">
        <button type="button" onClick={() => setF({ ...none, states: [] })}>
          Reset
        </button>
        <button type="submit" className="primary">
          Apply Filters
        </button>
      </div>
    </form>
  );
}
