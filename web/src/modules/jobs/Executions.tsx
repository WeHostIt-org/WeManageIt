import { useEffect, useState, type FormEvent } from "react";
import {
  RefreshCw,
  Settings2,
  Clock3,
  Search,
  Link2,
  CheckCircle2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
export type Job = {
  id: string;
  sequence: number;
  kind: string;
  resource: string;
  label: string;
  actor: string;
  state: "pending" | "running" | "succeeded" | "failed" | "cancelled";
  cancelRequested: boolean;
  interrupted: boolean;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  output?: string;
  parentId?: string;
  stageIndex?: number;
  // Routing and runtime controls.
  tag?: string;
  priority?: number;
  runAfter?: string;
  remote?: boolean;
  peakMemory?: number | null;
  resolvedAt?: string;
  resolvedBy?: string;
  resolution?: string;
  progress?: { percent?: number; message?: string; events: number };
  scrubbed?: boolean;
  // Why a pending execution has not started, and where to resolve it.
  waiting?: { code: string; reason: string; link?: string; linkLabel?: string };
};
/** The jobs dispatcher's state, from /jobs/health. */
type Dispatcher = {
  state: "starting" | "running" | "standby" | "failing" | "stopped";
  leader: boolean;
  ok: boolean;
  problem?: string;
  action?: string;
  running: number;
  restarts: number;
  repaired: number;
  stuck?: { id: string; label: string; since: string; holding: boolean }[];
};
type Configuration = {
  concurrency: number;
  timeoutMinutes: number;
  paused: boolean;
  coreTags?: string[];
  retentionDays?: number;
  problemRetentionDays?: number;
};
type Details = { inputs?: unknown; result?: unknown };
type Link = { url?: string; createdBy: string; expiresAt: string };
const active = (job: Job) => job.state === "pending" || job.state === "running";
const tone = (job: Job) =>
  job.resolvedAt
    ? "neutral"
    : job.interrupted || job.state === "failed"
      ? "bad"
      : job.state === "succeeded"
        ? "good"
        : active(job)
          ? "warn"
          : "neutral";
/** Formats bytes as MiB/GiB. */
export function memory(bytes?: number | null) {
  if (!bytes) return "—";
  const mib = bytes / 1048576;
  return mib >= 1024
    ? (mib / 1024).toFixed(1) + " GiB"
    : mib.toFixed(0) + " MiB";
}
function duration(job: Job) {
  if (!job.startedAt) return "—";
  const end = job.finishedAt ? new Date(job.finishedAt) : new Date();
  const s = Math.max(
    0,
    (end.getTime() - new Date(job.startedAt).getTime()) / 1000,
  );
  return s < 60
    ? s.toFixed(1) + " s"
    : Math.floor(s / 60) + " min " + Math.round(s % 60) + " s";
}
export function JobDialog({
  id,
  onClose,
}: {
  id: string;
  onClose: () => void;
}) {
  const [job, setJob] = useState<Job | null>(null),
    [children, setChildren] = useState<Job[]>([]),
    [child, setChild] = useState(""),
    [details, setDetails] = useState<Details | null>(null),
    [links, setLinks] = useState<Link[]>([]),
    [shared, setShared] = useState(""),
    [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const result = await api<Job>("/jobs/" + id);
        const steps =
          result.kind === "procedure.run"
            ? await api<Job[]>("/procedures/runs/" + id + "/children")
            : [];
        if (live) {
          setJob(result);
          setChildren(steps);
          setError("");
        }
        if (live && !active(result)) {
          setDetails(
            await api<Details>("/jobs/" + id + "/details").catch(() => ({})),
          );
          setLinks(await api<Link[]>("/jobs/" + id + "/links").catch(() => []));
          return;
        }
      } catch (e) {
        if (live) setError(message(e));
      }
      if (live) timer = setTimeout(load, 1500);
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [id]);
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const cancel = () =>
    act(async () => {
      await api("/jobs/" + id + "/cancel", "POST");
      setJob(await api<Job>("/jobs/" + id));
      setConfirm(false);
    });
  const resolve = (resolved: boolean) =>
    act(async () => {
      setJob(
        await api<Job>("/jobs/" + id + "/resolve", "POST", { resolved, note }),
      );
      setNote("");
    });
  const share = () =>
    act(async () => {
      const link = await api<Link>("/jobs/" + id + "/links", "POST", {
        hours: 24,
      });
      setShared(link.url || "");
      setLinks(await api<Link[]>("/jobs/" + id + "/links"));
    });
  const unshare = () =>
    act(async () => {
      await api("/jobs/" + id + "/links", "DELETE");
      setShared("");
      setLinks([]);
    });
  return (
    <Modal title="Execution progress" onClose={onClose} wide>
      <ErrorBox error={error} />
      {!job ? (
        <p>Loading execution…</p>
      ) : (
        <>
          <div className="job-detail-heading">
            <div>
              <h3>{job.label}</h3>
              <p className="muted">
                {job.kind} · Started by {job.actor}
                {job.tag ? " · tag " + job.tag : ""}
                {job.priority ? " · priority " + job.priority : ""}
                {job.remote ? " · on a remote worker" : ""}
              </p>
            </div>
            <Badge tone={tone(job)}>
              {job.interrupted
                ? "Interrupted"
                : job.cancelRequested && job.state === "running"
                  ? "Cancelling"
                  : job.resolvedAt
                    ? job.state + " · resolved"
                    : job.state}
            </Badge>
          </div>
          <p className="notice">
            You can close this window or leave the app. Accepted work continues
            on the server. Find it again in Executions.
          </p>
          {job.interrupted && (
            <ErrorBox error="The server stopped during this execution. It was not retried. Inspect the engine before submitting it again." />
          )}
          <div className="job-times">
            <span>Queued: {new Date(job.createdAt).toLocaleString()}</span>
            <span>
              Started:{" "}
              {job.startedAt
                ? new Date(job.startedAt).toLocaleString()
                : job.runAfter
                  ? "Waiting until " +
                    new Date(job.runAfter).toLocaleTimeString() +
                    " (debounced)"
                  : "Not started"}
            </span>
            <span>
              Finished:{" "}
              {job.finishedAt ? new Date(job.finishedAt).toLocaleString() : "—"}
            </span>
            <span>Duration: {duration(job)}</span>
            <span>Peak memory: {memory(job.peakMemory)}</span>
          </div>
          {job.progress && (
            <div className="job-progress" aria-label="Progress">
              {job.progress.percent !== undefined && (
                <progress max={100} value={job.progress.percent}>
                  {job.progress.percent}%
                </progress>
              )}
              <span>
                {job.progress.percent !== undefined
                  ? Math.round(job.progress.percent) + "% · "
                  : ""}
                {job.progress.message || "Progress reported"}
              </span>
            </div>
          )}
          <pre className="log-output" aria-label="Execution output">
            {job.output ||
              (job.state === "pending"
                ? job.waiting
                  ? "Not started: " + job.waiting.reason
                  : "Waiting to start."
                : job.state === "cancelled"
                  ? "Cancelled before execution started."
                  : "Waiting for output…")}
          </pre>
          {job.state === "pending" && job.waiting && (
            <div className="form-actions" aria-label="Why it waits">
              {job.waiting.code === "parent" && job.parentId && (
                <button onClick={() => setChild(job.parentId!)}>
                  View the parent execution
                </button>
              )}
              {job.waiting.link && (
                <a className="button" href={job.waiting.link} onClick={onClose}>
                  {job.waiting.linkLabel || "Resolve"}
                </a>
              )}
            </div>
          )}
          {job.scrubbed && (
            <p className="muted small">
              Its arguments, output and result were deleted after use.
            </p>
          )}
          {details &&
            (details.inputs !== undefined || details.result !== undefined) && (
              <div className="job-structured">
                {details.inputs !== undefined && (
                  <section aria-label="Inputs">
                    <h3>Inputs</h3>
                    <pre className="log-output">
                      {JSON.stringify(details.inputs, null, 2)}
                    </pre>
                  </section>
                )}
                {details.result !== undefined && details.result !== null && (
                  <section aria-label="Result">
                    <h3>Result</h3>
                    <pre className="log-output">
                      {JSON.stringify(details.result, null, 2)}
                    </pre>
                  </section>
                )}
              </div>
            )}
          {children.length > 0 && (
            <section
              className="procedure-children"
              aria-label="Procedure child executions"
            >
              <h3>Stage executions</h3>
              {children.map((c) => (
                <div className="security-row" key={c.id}>
                  <div>
                    <strong>{c.label}</strong>
                    <small>
                      Stage {(c.stageIndex ?? 0) + 1} · {c.kind} · {c.state}
                    </small>
                  </div>
                  <button onClick={() => setChild(c.id)}>View operation</button>
                </div>
              ))}
            </section>
          )}
          {(job.state === "failed" || job.state === "cancelled") && (
            <section className="job-resolve" aria-label="Resolution">
              {job.resolvedAt ? (
                <p>
                  <CheckCircle2 size={16} /> Resolved by {job.resolvedBy} on{" "}
                  {new Date(job.resolvedAt).toLocaleString()}
                  {job.resolution ? ": " + job.resolution : ""}{" "}
                  <button
                    className="text-button"
                    disabled={busy}
                    onClick={() => resolve(false)}
                  >
                    Reopen
                  </button>
                </p>
              ) : (
                <div className="inline-form">
                  <input
                    aria-label="Resolution note"
                    placeholder="What was done (optional)"
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                  />
                  <button disabled={busy} onClick={() => resolve(true)}>
                    Mark resolved
                  </button>
                </div>
              )}
              <small className="muted">
                Resolving keeps the run's outcome; it marks the failure as
                handled.
              </small>
            </section>
          )}
          {!active(job) && (
            <section className="job-links" aria-label="Sharing">
              {shared ? (
                <p>
                  Anyone with this link can see the run for 24 hours:{" "}
                  <input
                    readOnly
                    aria-label="Public link"
                    value={shared}
                    onFocus={(e) => e.target.select()}
                  />
                </p>
              ) : links.length > 0 ? (
                <p className="muted">
                  Shared publicly by {links[0].createdBy} until{" "}
                  {new Date(links[0].expiresAt).toLocaleString()}.
                </p>
              ) : null}
              <div className="form-actions">
                <button disabled={busy} onClick={share}>
                  <Link2 size={16} />
                  Share a public link
                </button>
                {(links.length > 0 || shared) && (
                  <button disabled={busy} onClick={unshare}>
                    Revoke links
                  </button>
                )}
              </div>
            </section>
          )}
          {active(job) && (
            <div className="form-actions">
              <button
                disabled={busy || job.cancelRequested}
                onClick={() => setConfirm(true)}
              >
                {job.cancelRequested
                  ? "Cancellation requested"
                  : "Cancel execution"}
              </button>
            </div>
          )}
        </>
      )}
      {confirm && (
        <Modal title="Cancel this execution?" onClose={() => setConfirm(false)}>
          <p>
            Pending work will be removed from the queue. Running work will be
            asked to stop. Engine changes already applied are not rolled back,
            and remote operations may still finish.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Keep running</button>
            <button className="danger" disabled={busy} onClick={cancel}>
              Confirm cancellation
            </button>
          </div>
        </Modal>
      )}
      {child && (
        <JobDialog key={child} id={child} onClose={() => setChild("")} />
      )}
    </Modal>
  );
}
type Filters = {
  state: string;
  kind: string;
  actor: string;
  tag: string;
  resolved: string;
  from: string;
  to: string;
  q: string;
};
const noFilters: Filters = {
  state: "",
  kind: "",
  actor: "",
  tag: "",
  resolved: "",
  from: "",
  to: "",
  q: "",
};
function query(f: Filters, cursor: number) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(f)) {
    if (!v) continue;
    // Date inputs are local times; the API takes RFC 3339.
    q.set(k, k === "from" || k === "to" ? new Date(v).toISOString() : v);
  }
  if (cursor) q.set("before", String(cursor));
  return "/jobs?" + q.toString();
}
export default function Executions() {
  const [jobs, setJobs] = useState<Job[]>([]),
    [filters, setFilters] = useState<Filters>(noFilters),
    [draft, setDraft] = useState<Filters>(noFilters),
    [cursor, setCursor] = useState(0),
    [next, setNext] = useState(0),
    [searched, setSearched] = useState(0),
    [previous, setPrevious] = useState<number[]>([]),
    [selected, setSelected] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [config, setConfig] = useState<Configuration | null>(null),
    [savedPaused, setSavedPaused] = useState(false),
    [dispatcher, setDispatcher] = useState<Dispatcher | null>(null),
    [notice, setNotice] = useState("");
  async function load() {
    try {
      const data = await api<{
        items: Job[];
        nextCursor: number;
        searched?: number;
      }>(query(filters, cursor));
      setJobs(data.items);
      setNext(data.nextCursor);
      setSearched(data.searched ?? 0);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const data = await api<{
          items: Job[];
          nextCursor: number;
          searched?: number;
        }>(query(filters, cursor));
        const health = await api<Dispatcher>("/jobs/health").catch(() => null);
        if (live) {
          setJobs(data.items);
          setNext(data.nextCursor);
          setSearched(data.searched ?? 0);
          setDispatcher(health);
          setError("");
        }
      } catch (e) {
        if (live) setError(message(e));
      } finally {
        // Searching output is heavier; refresh it less often.
        if (live) timer = setTimeout(poll, filters.q ? 10000 : 2000);
      }
    }
    void poll();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [filters, cursor]);
  useEffect(() => {
    void api<Configuration>("/jobs/settings")
      .then((value) => {
        setConfig(value);
        setSavedPaused(value.paused);
      })
      .catch((e) => setError(message(e)));
  }, []);
  function apply(f: Filters) {
    setFilters(f);
    setCursor(0);
    setPrevious([]);
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const saved = await api<Configuration>("/jobs/settings", "PUT", config);
      setConfig(saved);
      setSavedPaused(saved.paused);
      setNotice(
        "Execution settings saved. Running jobs keep their existing time limit.",
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const set = (k: keyof Filters, v: string) => setDraft({ ...draft, [k]: v });
  return (
    <>
      <SectionTitle
        eyebrow="WORK THAT KEEPS MOVING"
        title="Executions"
        description="Background work, live progress, and a history you can come back to."
        action={
          <button onClick={load}>
            <RefreshCw size={17} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      {dispatcher && !dispatcher.ok && (
        <div className="notice" role="alert" aria-label="Dispatcher status">
          <strong>Executions are not starting:</strong> {dispatcher.problem}.
          {dispatcher.action && <> {dispatcher.action}.</>}
        </div>
      )}
      {config && (
        <details className="panel job-settings">
          <summary>
            <Settings2 size={17} />
            Execution settings
            {savedPaused && <Badge tone="warn">Queue paused</Badge>}
            {dispatcher && (
              <Badge tone={dispatcher.ok ? "good" : "bad"}>
                {dispatcher.ok
                  ? `Dispatcher running · ${dispatcher.running} running`
                  : "Dispatcher " + dispatcher.state}
              </Badge>
            )}
          </summary>
          {dispatcher && (
            <p className="muted small" aria-label="Dispatcher details">
              Dispatcher {dispatcher.state}
              {dispatcher.leader ? " on this Core" : ""}
              {dispatcher.restarts
                ? ` · restarted ${dispatcher.restarts} time(s) after errors`
                : ""}
              {dispatcher.repaired
                ? ` · finished ${dispatcher.repaired} execution(s) left running with nothing running them`
                : ""}
              {(dispatcher.stuck ?? []).map((s) => (
                <span key={s.id}>
                  {" "}
                  · “{s.label}” was stopped{" "}
                  {new Date(s.since).toLocaleTimeString()} but its handler has
                  not returned
                  {s.holding ? "; it still takes a slot" : ""}
                </span>
              ))}
            </p>
          )}
          <form onSubmit={save}>
            <div className="form-grid">
              <Field
                label="Concurrent workers"
                hint="Between 1 and 32 on Core. Operations on the same resource cannot overlap."
              >
                <input
                  type="number"
                  min={1}
                  max={32}
                  required
                  value={config.concurrency}
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      concurrency: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <Field
                label="Execution timeout (minutes)"
                hint="Between 1 and 1440. Applies when a pending job starts."
              >
                <input
                  type="number"
                  min={1}
                  max={1440}
                  required
                  value={config.timeoutMinutes}
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      timeoutMinutes: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <Field
                label="Keep successful runs (days)"
                hint="Informational: runs that succeeded without interruption. Older ones are deleted hourly; 0 keeps them forever."
              >
                <input
                  type="number"
                  min={0}
                  max={3650}
                  value={config.retentionDays ?? 0}
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      retentionDays: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <Field
                label="Keep failed, cancelled and interrupted runs (days)"
                hint="Warnings and errors, often worth keeping longer; 0 keeps them forever."
              >
                <input
                  type="number"
                  min={0}
                  max={3650}
                  value={
                    config.problemRetentionDays ?? config.retentionDays ?? 0
                  }
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      problemRetentionDays: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <Field
                label="Worker tags Core runs"
                hint="Comma-separated. Empty runs untagged work only; tagged work waits for a worker group with its tag."
              >
                <input
                  value={(config.coreTags ?? []).filter(Boolean).join(", ")}
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      coreTags: e.target.value
                        .split(",")
                        .map((s) => s.trim())
                        .filter(Boolean),
                    })
                  }
                />
              </Field>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={config.paused}
                onChange={(e) =>
                  setConfig({ ...config, paused: e.target.checked })
                }
              />
              Pause the queue; let running jobs finish
            </label>
            <div className="button-row">
              <button className="primary" disabled={busy}>
                Save execution settings
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  void api<{ pruned: number }>("/jobs/prune", "POST")
                    .then((r) =>
                      setNotice(
                        `Pruned ${r.pruned} finished run(s) past their retention.`,
                      ),
                    )
                    .catch((e) => setNotice(message(e)))
                }
              >
                Prune now
              </button>
            </div>
            {notice && (
              <p className="success" role="status">
                {notice}
              </p>
            )}
          </form>
        </details>
      )}
      <form
        className="toolbar job-filters"
        aria-label="Filter executions"
        onSubmit={(e) => {
          e.preventDefault();
          apply(draft);
        }}
      >
        <Clock3 size={18} />
        <select
          aria-label="Execution state"
          value={draft.state}
          onChange={(e) => {
            const f = { ...draft, state: e.target.value };
            setDraft(f);
            apply(f);
          }}
        >
          <option value="">All states</option>
          {["pending", "running", "succeeded", "failed", "cancelled"].map(
            (s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ),
          )}
        </select>
        <select
          aria-label="Resolution"
          value={draft.resolved}
          onChange={(e) => {
            const f = { ...draft, resolved: e.target.value };
            setDraft(f);
            apply(f);
          }}
        >
          <option value="">Resolved or not</option>
          <option value="false">Unresolved</option>
          <option value="true">Resolved</option>
        </select>
        <input
          aria-label="Kind"
          placeholder="Kind (action.run, flow.run…)"
          value={draft.kind}
          onChange={(e) => set("kind", e.target.value)}
          list="job-kinds"
        />
        <datalist id="job-kinds">
          {[
            "action.run",
            "flow.run",
            "procedure.run",
            "compose.action",
            "backup.run",
          ].map((k) => (
            <option key={k} value={k} />
          ))}
        </datalist>
        <input
          aria-label="Person"
          placeholder="Person"
          value={draft.actor}
          onChange={(e) => set("actor", e.target.value)}
        />
        <input
          aria-label="Worker tag"
          placeholder="Worker tag"
          value={draft.tag}
          onChange={(e) => set("tag", e.target.value)}
        />
        <label className="inline-label">
          From
          <input
            type="datetime-local"
            aria-label="From"
            value={draft.from}
            onChange={(e) => set("from", e.target.value)}
          />
        </label>
        <label className="inline-label">
          To
          <input
            type="datetime-local"
            aria-label="To"
            value={draft.to}
            onChange={(e) => set("to", e.target.value)}
          />
        </label>
        <input
          aria-label="Search output"
          placeholder="Text in output"
          value={draft.q}
          onChange={(e) => set("q", e.target.value)}
        />
        <button className="primary">
          <Search size={16} />
          Apply
        </button>
        {JSON.stringify(filters) !== JSON.stringify(noFilters) && (
          <button
            type="button"
            onClick={() => {
              setDraft(noFilters);
              apply(noFilters);
            }}
          >
            Clear
          </button>
        )}
      </form>
      <p className="muted small">
        {filters.q
          ? `Searched the output of ${searched} recent runs. Updates every 10 seconds.`
          : "Updates every 2 seconds. No automatic retries."}
      </p>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>EXECUTION / RESOURCE</th>
              <th>STATE</th>
              <th>PERSON</th>
              <th>QUEUED</th>
              <th>DURATION</th>
              <th>PEAK MEMORY</th>
              <th>DETAILS</th>
            </tr>
          </thead>
          <tbody>
            {jobs.map((j) => (
              <tr key={j.id}>
                <td>
                  <strong>{j.label}</strong>
                  <small>
                    {j.kind}
                    {j.tag ? " · " + j.tag : ""}
                    {j.priority ? " · priority " + j.priority : ""}
                  </small>
                </td>
                <td>
                  <Badge tone={tone(j)}>
                    {j.interrupted
                      ? "Interrupted"
                      : j.cancelRequested && j.state === "running"
                        ? "Cancelling"
                        : j.resolvedAt
                          ? j.state + " · resolved"
                          : j.state}
                  </Badge>
                  {j.progress?.percent !== undefined && active(j) && (
                    <small> {Math.round(j.progress.percent)}%</small>
                  )}
                </td>
                <td>{j.actor}</td>
                <td>{new Date(j.createdAt).toLocaleString()}</td>
                <td>{duration(j)}</td>
                <td>{memory(j.peakMemory)}</td>
                <td>
                  <button onClick={() => setSelected(j.id)}>
                    View execution
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {jobs.length === 0 && (
          <Empty
            title={
              JSON.stringify(filters) === JSON.stringify(noFilters)
                ? "No executions here yet"
                : "No executions match"
            }
          >
            {JSON.stringify(filters) === JSON.stringify(noFilters)
              ? "Compose operations and image pulls appear here as soon as you submit them."
              : "Change or clear the filters."}
          </Empty>
        )}
      </div>
      <div className="table-footer">
        <button
          disabled={!previous.length}
          onClick={() => {
            setCursor(previous[previous.length - 1]);
            setPrevious(previous.slice(0, -1));
          }}
        >
          Newer
        </button>
        <span>Up to 50 executions per page</span>
        <button
          disabled={!next}
          onClick={() => {
            setPrevious([...previous, cursor]);
            setCursor(next);
          }}
        >
          Older
        </button>
      </div>
      {selected && (
        <JobDialog
          id={selected}
          onClose={() => {
            setSelected("");
            void load();
          }}
        />
      )}
    </>
  );
}
