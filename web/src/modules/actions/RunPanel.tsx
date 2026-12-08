import { useEffect, useRef, useState } from "react";
import {
  CircleCheck,
  CircleDashed,
  CircleSlash,
  CircleX,
  ExternalLink,
  Square,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge } from "../../components/ui";
import type { Job } from "../jobs/Executions";
import ResultView from "./ResultView";
import { workflowTone, type WorkflowRunInfo } from "./WorkflowRun";
import { tabKeys } from "../../components/workspace";
import { formatDateTime, formatTime } from "../../lib/datetime";

export type ScriptRun = {
  id: string;
  state: Job["state"];
  actor: string;
  cancelRequested: boolean;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  test: boolean;
  version: number;
  hasResult: boolean;
};

const active = (s?: string) => s === "pending" || s === "running";
const ms = (from?: string | null, to?: string | null) =>
  from && to ? new Date(to).getTime() - new Date(from).getTime() : null;
export function duration(n: number | null) {
  if (n === null) return "—";
  if (n < 1000) return n + " ms";
  if (n < 60000) return (n / 1000).toFixed(n < 10000 ? 2 : 1) + " s";
  return (
    Math.floor(n / 60000) + " min " + Math.round((n % 60000) / 1000) + " s"
  );
}
const time = (s?: string | null) => (s ? formatTime(s) : "—");

function StateLine({ job, run }: { job: Job | null; run: ScriptRun }) {
  const state = job?.state ?? run.state;
  const what = run.test ? "Test" : "Run of version " + run.version;
  const took = duration(
    ms(job?.startedAt ?? run.startedAt, job?.finishedAt ?? run.finishedAt),
  );
  const [Icon, text, tone] =
    state === "succeeded"
      ? [CircleCheck, `${what} succeeded · ${took}`, "good"]
      : state === "failed"
        ? [CircleX, `${what} failed · ${took}`, "bad"]
        : state === "cancelled"
          ? [CircleSlash, `${what} cancelled`, "neutral"]
          : job?.cancelRequested
            ? [CircleDashed, `${what} cancelling…`, "warn"]
            : state === "pending"
              ? [CircleDashed, `${what} queued`, "warn"]
              : [CircleDashed, `${what} running…`, "warn"];
  return (
    <span className={"run-state " + tone} role="status">
      <Icon size={16} aria-hidden />
      {text}
    </span>
  );
}

// RunPanel is the drawer under the editor: the selected run's log and
// result side by side, its timing, and the script's run history.
export default function RunPanel({
  actionId,
  runs,
  workflowRuns,
  selected,
  onSelect,
  onOpenJob,
  onOpenWorkflow,
  onChanged,
}: {
  actionId?: string;
  runs: ScriptRun[];
  workflowRuns: WorkflowRunInfo[];
  selected: string;
  onSelect: (id: string) => void;
  onOpenJob: (id: string) => void;
  onOpenWorkflow: (id: string) => void;
  onChanged: () => void;
}) {
  const [tab, setTab] = useState<"output" | "timing" | "history">("output"),
    [job, setJob] = useState<Job | null>(null),
    [result, setResult] = useState<{ value: unknown } | null>(null),
    [error, setError] = useState(""),
    [follow, setFollow] = useState(true);
  const log = useRef<HTMLPreElement>(null);
  const run = runs.find((r) => r.id === selected) ?? null;
  // Poll the selected run while it is active; fetch its result after.
  useEffect(() => {
    setJob(null);
    setResult(null);
    setError("");
    setFollow(true);
    if (!selected || !actionId) return;
    // A newly chosen or started run shows its output.
    setTab("output");
    let live = true,
      timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const j = await api<Job>("/jobs/" + selected);
        if (!live) return;
        setJob(j);
        if (active(j.state)) {
          timer = setTimeout(load, 1000);
          return;
        }
        onChanged();
        const r = await api<{ result: unknown }>(
          `/actions/${actionId}/runs/${selected}/result`,
        ).catch(() => ({ result: null }));
        if (live) setResult({ value: r.result });
      } catch (e) {
        if (live) setError(message(e));
      }
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [selected, actionId]);
  // New output keeps the log at the bottom unless the reader scrolled up.
  useEffect(() => {
    if (follow && log.current) log.current.scrollTop = log.current.scrollHeight;
  }, [job?.output, follow, tab]);
  const cancel = () =>
    void api("/jobs/" + selected + "/cancel", "POST")
      .then(() => api<Job>("/jobs/" + selected))
      .then(setJob)
      .catch((e) => setError(message(e)));
  const tabs = [
    ["output", "Result & logs"],
    ["timing", "Timing"],
    ["history", `History (${runs.length})`],
  ] as const;
  return (
    <section className="studio-drawer" aria-label="Test results">
      <div className="drawer-head">
        <div className="studio-tabs" role="tablist" aria-label="Test results">
          {tabs.map(([id, label]) => (
            <button
              key={id}
              type="button"
              role="tab"
              id={"drawer-tab-" + id}
              aria-controls={"drawer-panel-" + id}
              aria-selected={tab === id}
              tabIndex={tab === id ? 0 : -1}
              onKeyDown={tabKeys}
              className={tab === id ? "active" : ""}
              onClick={() => setTab(id)}
            >
              {label}
            </button>
          ))}
        </div>
        {run && (
          <div className="drawer-status">
            <StateLine job={job} run={run} />
            {active(job?.state ?? run.state) && !job?.cancelRequested && (
              <button type="button" onClick={cancel}>
                <Square size={14} />
                Cancel
              </button>
            )}
            <button type="button" onClick={() => onOpenJob(run.id)}>
              <ExternalLink size={14} />
              Execution Details
            </button>
          </div>
        )}
      </div>
      {error && (
        <p className="drawer-error" role="alert">
          {error}
        </p>
      )}
      {tab === "output" && (
        <div
          className="drawer-body drawer-output"
          role="tabpanel"
          id="drawer-panel-output"
          aria-labelledby="drawer-tab-output"
        >
          {!run ? (
            <p className="drawer-empty">
              No run chosen. Test the draft with <kbd>Ctrl</kbd> +{" "}
              <kbd>Enter</kbd>, or choose a run under History.
            </p>
          ) : (
            <>
              <div className="drawer-log">
                <h3>Log</h3>
                <pre
                  ref={log}
                  tabIndex={0}
                  aria-label="Run log"
                  aria-live="off"
                  onScroll={(e) => {
                    const el = e.currentTarget;
                    const atEnd =
                      el.scrollHeight - el.scrollTop - el.clientHeight < 24;
                    if (atEnd !== follow) setFollow(atEnd);
                  }}
                >
                  {job?.output ||
                    (active(job?.state ?? run.state)
                      ? "Waiting for output…"
                      : "No output.")}
                </pre>
                {!follow && active(job?.state) && (
                  <button
                    type="button"
                    className="drawer-resume"
                    onClick={() => setFollow(true)}
                  >
                    Resume Live Output
                  </button>
                )}
              </div>
              <div className="drawer-result">
                <h3>Result</h3>
                {result ? (
                  result.value === null || result.value === undefined ? (
                    <p className="drawer-empty">
                      No result. main returned nothing, or the script wrote no
                      WMI_RESULT.
                    </p>
                  ) : (
                    <ResultView result={result.value} />
                  )
                ) : (
                  <p className="drawer-empty">
                    {active(job?.state ?? run.state)
                      ? "The result appears when the run finishes."
                      : "Loading result…"}
                  </p>
                )}
              </div>
            </>
          )}
        </div>
      )}
      {tab === "timing" && (
        <div
          className="drawer-body"
          role="tabpanel"
          id="drawer-panel-timing"
          aria-labelledby="drawer-tab-timing"
        >
          {!run ? (
            <p className="drawer-empty">Choose a run to see its timing.</p>
          ) : (
            <dl className="drawer-facts">
              <dt>Ran</dt>
              <dd>
                {run.test ? "The draft (test)" : "Version " + run.version}
              </dd>
              <dt>Started by</dt>
              <dd>{run.actor}</dd>
              <dt>Queued</dt>
              <dd>{formatDateTime(run.createdAt)}</dd>
              <dt>Waited in queue</dt>
              <dd>
                {duration(ms(run.createdAt, job?.startedAt ?? run.startedAt))}
              </dd>
              <dt>Started</dt>
              <dd>{time(job?.startedAt ?? run.startedAt)}</dd>
              <dt>Finished</dt>
              <dd>{time(job?.finishedAt ?? run.finishedAt)}</dd>
              <dt>Duration</dt>
              <dd>
                {duration(
                  ms(
                    job?.startedAt ?? run.startedAt,
                    job?.finishedAt ?? run.finishedAt,
                  ),
                )}
              </dd>
              {job?.tag && (
                <>
                  <dt>Worker tag</dt>
                  <dd>{job.tag}</dd>
                </>
              )}
              {typeof job?.peakMemory === "number" && (
                <>
                  <dt>Peak memory</dt>
                  <dd>{(job.peakMemory / 1048576).toFixed(1)} MiB</dd>
                </>
              )}
            </dl>
          )}
        </div>
      )}
      {tab === "history" && (
        <div
          className="drawer-body"
          role="tabpanel"
          id="drawer-panel-history"
          aria-labelledby="drawer-tab-history"
        >
          {workflowRuns.length > 0 && (
            <section aria-label="Workflow runs">
              <h3>Workflow Runs</h3>
              <table className="drawer-table">
                <thead>
                  <tr>
                    <th>Started</th>
                    <th>State</th>
                    <th>Replays</th>
                    <th>By</th>
                    <th aria-label="Open" />
                  </tr>
                </thead>
                <tbody>
                  {workflowRuns.map((w) => (
                    <tr key={w.id}>
                      <td>{formatDateTime(w.createdAt)}</td>
                      <td>
                        <Badge tone={workflowTone(w.state)}>{w.state}</Badge>{" "}
                        {w.test && <Badge tone="warn">test</Badge>}
                      </td>
                      <td>{w.replays}</td>
                      <td>{w.actor}</td>
                      <td>
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => onOpenWorkflow(w.id)}
                        >
                          Open Run
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </section>
          )}
          {runs.length === 0 ? (
            <p className="drawer-empty">
              {actionId
                ? "This script has not run yet."
                : "Save the script to start testing it."}
            </p>
          ) : (
            <section aria-label="Recent runs">
              <table className="drawer-table">
                <thead>
                  <tr>
                    <th>Started</th>
                    <th>State</th>
                    <th>Of</th>
                    <th>By</th>
                    <th className="num">Duration</th>
                    <th aria-label="Show" />
                  </tr>
                </thead>
                <tbody>
                  {runs.map((r) => (
                    <tr
                      key={r.id}
                      className={r.id === selected ? "selected" : undefined}
                    >
                      <td>{formatDateTime(r.createdAt)}</td>
                      <td>
                        <Badge
                          tone={
                            r.state === "succeeded"
                              ? "good"
                              : r.state === "failed"
                                ? "bad"
                                : active(r.state)
                                  ? "warn"
                                  : "neutral"
                          }
                        >
                          {r.cancelRequested && r.state === "running"
                            ? "cancelling"
                            : r.state}
                        </Badge>
                      </td>
                      <td>
                        {r.test ? (
                          <Badge tone="warn">draft test</Badge>
                        ) : (
                          `version ${r.version}`
                        )}
                      </td>
                      <td>{r.actor}</td>
                      <td className="num">
                        {duration(ms(r.startedAt, r.finishedAt))}
                      </td>
                      <td>
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => {
                            onSelect(r.id);
                            setTab("output");
                          }}
                        >
                          Show Output
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </section>
          )}
        </div>
      )}
    </section>
  );
}
