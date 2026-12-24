import { LoadingPlaceholder } from "../../components/Skeleton";
// JobDialog shows one execution in a dialog, for pages that start work
// and want to follow it: state, live output, inputs and result, stages,
// resolution and public links.
import { useEffect, useState } from "react";
import { Link2, CheckCircle2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Badge, ErrorBox, Modal } from "../../components/ui";
import { Facts } from "../../components/workspace";
import {
  active,
  memory,
  seconds,
  spell,
  type Details,
  type Job,
  type Link,
} from "./model";
import { LogView } from "./LogView";
import { formatDateTime, formatTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { RunHelp } from "./RunHelp";
import { executions } from "./RunningExecutions";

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
const duration = (job: Job) => spell(seconds(job));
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
    [busy, setBusy] = useState(false),
    [changed, setChanged] = useState(0);
  // It polls for output while the execution runs, and reads it again at
  // once whenever its state changes: queued, started, finished, re-run.
  useLive([`job:${id}`, `api:/jobs/${id}`], () => setChanged((n) => n + 1));
  // While it is open the header gives no notice of its end.
  useEffect(() => executions.opened(id), [id]);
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
          executions.saw(result);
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
  }, [id, changed]);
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
    <Modal title="Execution Progress" onClose={onClose} wide>
      <div className="job-dialog">
        <ErrorBox error={error} />
        {!job ? (
          <LoadingPlaceholder label="Loading execution…" kind="detail" />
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
              {active(job)
                ? "You can close this window: the work continues on the server. The executions button in the header opens it again, and a notice says when it finishes."
                : "Find this again in Executions."}
            </p>
            {job.interrupted && (
              <ErrorBox error="The server stopped during this execution. It was not retried. Inspect the engine before submitting it again." />
            )}
            <Facts
              className="job-times"
              items={[
                ["Queued", formatDateTime(job.createdAt)],
                [
                  "Started",
                  job.startedAt
                    ? formatDateTime(job.startedAt)
                    : job.runAfter
                      ? "Waiting until " +
                        formatTime(job.runAfter) +
                        " (debounced)"
                      : "Not started",
                ],
                [
                  "Finished",
                  job.finishedAt ? formatDateTime(job.finishedAt) : "—",
                ],
                ["Duration", duration(job)],
                ["Peak memory", memory(job.peakMemory)],
              ]}
            />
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
            <LogView
              text={job.output ?? ""}
              live={active(job)}
              name={"execution-" + job.sequence}
              placeholder={
                job.state === "pending"
                  ? job.waiting
                    ? "Not started: " + job.waiting.reason
                    : "Waiting to start."
                  : job.state === "cancelled"
                    ? "Cancelled before execution started."
                    : "Waiting for output…"
              }
            />
            {job.state === "pending" &&
              job.waiting &&
              ((job.waiting.code === "parent" && job.parentId) ||
                job.waiting.link) && (
                <div className="form-actions" aria-label="Why it waits">
                  {job.waiting.code === "parent" && job.parentId && (
                    <button onClick={() => setChild(job.parentId!)}>
                      View the Parent Execution
                    </button>
                  )}
                  {job.waiting.link && (
                    <a
                      className="button"
                      href={job.waiting.link}
                      onClick={onClose}
                    >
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
              (details.inputs !== undefined ||
                details.result !== undefined) && (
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
                <h3>Stage Executions</h3>
                {children.map((c) => (
                  <div className="security-row" key={c.id}>
                    <div>
                      <strong>{c.label}</strong>
                      <small>
                        Stage {(c.stageIndex ?? 0) + 1} · {c.kind} · {c.state}
                      </small>
                    </div>
                    <button onClick={() => setChild(c.id)}>
                      View Operation
                    </button>
                  </div>
                ))}
              </section>
            )}
            <RunHelp job={job} />
            {(job.state === "failed" || job.state === "cancelled") && (
              <section className="job-resolve" aria-label="Resolution">
                {job.resolvedAt ? (
                  <p>
                    <CheckCircle2 size={16} /> Resolved by {job.resolvedBy} on{" "}
                    {formatDateTime(job.resolvedAt)}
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
                      Mark Resolved
                    </button>
                  </div>
                )}
                <HelpTip as="small" doc="jobs" className="muted">
                  Resolving keeps the run's outcome; it marks the failure as
                  handled.
                </HelpTip>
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
                    {formatDateTime(links[0].expiresAt)}.
                  </p>
                ) : null}
                <div className="form-actions">
                  <button disabled={busy} onClick={share}>
                    <Link2 size={16} />
                    Share a Public Link
                  </button>
                  {(links.length > 0 || shared) && (
                    <button disabled={busy} onClick={unshare}>
                      Revoke Links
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
                    ? "Cancellation Requested"
                    : "Cancel Execution"}
                </button>
              </div>
            )}
          </>
        )}
      </div>
      {confirm && (
        <Modal title="Cancel This Execution?" onClose={() => setConfirm(false)}>
          <p>
            Pending work will be removed from the queue. Running work will be
            asked to stop. Engine changes already applied are not rolled back,
            and remote operations may still finish.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Keep Running</button>
            <button className="danger" disabled={busy} onClick={cancel}>
              Confirm Cancellation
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
