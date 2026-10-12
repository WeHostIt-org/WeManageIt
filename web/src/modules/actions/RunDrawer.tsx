import { useEffect, useRef, useState } from "react";
import { ExternalLink, Square } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Ago, Facts, Status, type Tone } from "../../components/workspace";
import type { Job } from "../jobs/Executions";
import ResultView from "./ResultView";

export type DrawerRun = {
  id: string;
  test: boolean;
  version: number;
  hasResult: boolean;
};

const tones: Record<Job["state"], Tone> = {
  pending: "neutral",
  running: "neutral",
  succeeded: "good",
  failed: "bad",
  cancelled: "warn",
};

const seconds = (job: Job) => {
  if (!job.startedAt) return undefined;
  const end = job.finishedAt ? new Date(job.finishedAt).getTime() : Date.now();
  return ((end - new Date(job.startedAt).getTime()) / 1000).toFixed(1) + " s";
};

// RunDrawer shows one run under the editor: its state, output and result.
// Output follows new lines until the reader scrolls up to inspect it; Resume
// live returns to the end.
export default function RunDrawer({
  actionId,
  run,
  onOpen,
  onFinished,
}: {
  actionId: string;
  run: DrawerRun;
  onOpen: (job: string) => void;
  onFinished: () => void;
}) {
  const [job, setJob] = useState<Job | null>(null),
    [result, setResult] = useState<{ value: unknown } | null>(null),
    [following, setFollowing] = useState(true),
    [error, setError] = useState("");
  const log = useRef<HTMLPreElement>(null);
  const finished = useRef(onFinished);
  finished.current = onFinished;
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    setJob(null);
    setResult(null);
    setFollowing(true);
    async function load() {
      try {
        const j = await api<Job>("/jobs/" + run.id);
        if (!live) return;
        setJob(j);
        setError("");
        if (j.state === "pending" || j.state === "running") {
          timer = setTimeout(load, 1200);
          return;
        }
        const r = await api<{ result: unknown }>(
          `/actions/${actionId}/runs/${run.id}/result`,
        ).catch(() => null);
        if (live && r && r.result !== null && r.result !== undefined)
          setResult({ value: r.result });
        finished.current();
      } catch (e) {
        if (live) setError(message(e));
      }
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [actionId, run.id]);
  useEffect(() => {
    if (following && log.current)
      log.current.scrollTop = log.current.scrollHeight;
  }, [job?.output, following]);
  const active = job && (job.state === "pending" || job.state === "running");
  return (
    <section className="run-drawer" aria-labelledby="run-drawer-title">
      <header>
        <h2 id="run-drawer-title">
          {run.test ? "Draft test" : `Run of version ${run.version}`}
        </h2>
        {job && (
          <Status tone={tones[job.state]}>
            {job.cancelRequested && active ? "cancelling" : job.state}
          </Status>
        )}
        <div className="run-drawer-actions">
          {active && !job.cancelRequested && (
            <button
              type="button"
              onClick={() =>
                void api(`/jobs/${run.id}/cancel`, "POST").catch((e) =>
                  setError(message(e)),
                )
              }
            >
              <Square size={14} aria-hidden="true" />
              Cancel
            </button>
          )}
          <button type="button" onClick={() => onOpen(run.id)}>
            <ExternalLink size={14} aria-hidden="true" />
            Open execution
          </button>
        </div>
      </header>
      <ErrorBox error={error} />
      {job && (
        <Facts
          items={[
            ["By", job.actor],
            ["Started", job.startedAt ? <Ago at={job.startedAt} /> : "Queued"],
            ["Duration", seconds(job) ?? "Not started"],
            ["Ran", run.test ? "The saved draft" : `Version ${run.version}`],
            ...(job.tag
              ? ([["Worker tag", job.tag]] as [string, string][])
              : []),
          ]}
        />
      )}
      <div className="run-drawer-body">
        <div className="run-drawer-log">
          <div className="run-drawer-label">
            <span>Logs</span>
            {!following && (
              <button
                type="button"
                className="text-button"
                onClick={() => setFollowing(true)}
              >
                Resume live
              </button>
            )}
          </div>
          <pre
            ref={log}
            tabIndex={0}
            aria-label="Run output"
            onScroll={(e) => {
              const el = e.currentTarget;
              const atEnd =
                el.scrollHeight - el.scrollTop - el.clientHeight < 24;
              if (!atEnd && following && active) setFollowing(false);
              if (atEnd && !following) setFollowing(true);
            }}
          >
            {job ? job.output || "No output yet." : "Loading…"}
          </pre>
        </div>
        <div className="run-drawer-result">
          <div className="run-drawer-label">
            <span>Result</span>
          </div>
          {result ? (
            <ResultView result={result.value} />
          ) : (
            <p className="muted">
              {active
                ? "Appears when the run finishes."
                : "This run returned no result."}
            </p>
          )}
        </div>
      </div>
    </section>
  );
}
