// RunInspector is one execution on the Executions page: its state in
// words, why it waits, live output, inputs and result, stages, a
// timeline, resolution and sharing. It sits beside the list on wide
// screens and over it on narrow ones.
import { useEffect, useId, useRef, useState } from "react";
import {
  ArrowLeft,
  ArrowUpRight,
  CheckCircle2,
  Clock3,
  Link2,
  X,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { Ago, Facts, Status, Tabs } from "../../components/workspace";
import { FlowRunNodes, useFlowRun } from "../flows/builder/Executions";
import {
  active,
  memory,
  seconds,
  sourceOf,
  spell,
  stateWords,
  toneOf,
  type Details,
  type Job,
  type Link,
  type Source,
  type Waiting,
} from "./model";
import { LogView } from "./LogView";
import { formatDateTime, formatTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { RunHelp } from "./RunHelp";

const sourceNames = {
  action: "Action",
  flow: "Flows",
  procedure: "Procedures",
};

export function RunInspector({
  id,
  waiting,
  onClose,
  onChanged,
  onOpenSource,
  onResume,
}: {
  id: string;
  waiting?: Waiting;
  onClose: () => void;
  /** After a cancellation or resolution, so the list can refresh. */
  onChanged: () => void;
  onOpenSource?: (source: Source) => void;
  /** Resumes a paused queue, offered while the run waits on the pause. */
  onResume?: () => void;
}) {
  // Stages open inside the inspector; Back returns to the run above.
  const [trail, setTrail] = useState<string[]>([id]);
  useEffect(() => setTrail([id]), [id]);
  const current = trail[trail.length - 1];
  return (
    <RunBody
      key={current}
      id={current}
      waiting={current === id ? waiting : undefined}
      parent={trail.length > 1}
      onBack={() => setTrail(trail.slice(0, -1))}
      onStage={(child) => setTrail([...trail, child])}
      onClose={onClose}
      onChanged={onChanged}
      onOpenSource={onOpenSource}
      onResume={onResume}
    />
  );
}

function RunBody({
  id,
  waiting,
  parent,
  onBack,
  onStage,
  onClose,
  onChanged,
  onOpenSource,
  onResume,
}: {
  id: string;
  waiting?: Waiting;
  parent: boolean;
  onBack: () => void;
  onStage: (id: string) => void;
  onClose: () => void;
  onChanged: () => void;
  onOpenSource?: (source: Source) => void;
  onResume?: () => void;
}) {
  const heading = useId();
  const head = useRef<HTMLHeadingElement>(null);
  const [job, setJob] = useState<Job | null>(null),
    [stages, setStages] = useState<Job[]>([]),
    [details, setDetails] = useState<Details | null>(null),
    [links, setLinks] = useState<Link[]>([]),
    [shared, setShared] = useState(""),
    [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false),
    [tab, setTab] = useState("output");
  // A Builder Flow's run also shows its nodes.
  const flowRun = useFlowRun(id, job?.kind === "flow.run");
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    let detailed = false;
    async function load() {
      try {
        const result = await api<Job>("/jobs/" + id);
        const children =
          result.kind === "procedure.run"
            ? await api<Job[]>("/procedures/runs/" + id + "/children").catch(
                () => [],
              )
            : [];
        if (!live) return;
        setJob(result);
        setStages(children);
        setError("");
        // Inputs are known from the start; the result once it finishes.
        if (!detailed || !active(result)) {
          detailed = true;
          const d = await api<Details>("/jobs/" + id + "/details").catch(
            () => ({}),
          );
          if (live) setDetails(d);
        }
        if (!active(result)) {
          const l = await api<Link[]>("/jobs/" + id + "/links").catch(() => []);
          if (live) setLinks(l);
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
  // The heading takes focus, so a screen reader announces the run.
  useEffect(() => {
    if (job) head.current?.focus({ preventScroll: true });
  }, [!!job]); // eslint-disable-line react-hooks/exhaustive-deps
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    try {
      await fn();
      setError("");
      onChanged();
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
      const j = await api<Job>("/jobs/" + id + "/resolve", "POST", {
        resolved,
        note,
      });
      setJob((old) => (old ? { ...old, ...j, output: old.output } : j));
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
  if (!job)
    return (
      <div className="ex-inspector-body" aria-busy="true">
        <div className="ex-inspector-head">
          <p className="ex-quiet">{error ? "" : "Loading the run…"}</p>
          <button
            type="button"
            className="icon-button"
            aria-label="Close run"
            onClick={onClose}
          >
            <X size={20} />
          </button>
        </div>
        <ErrorBox error={error} />
      </div>
    );
  const source = sourceOf(job);
  const why = job.waiting ?? waiting;
  const hasDetails =
    details && (details.inputs !== undefined || details.result != null);
  const tabs = [
    { id: "output", label: "Output" },
    ...(flowRun
      ? [{ id: "nodes", label: "Nodes", badge: flowRun.nodes?.length ?? 0 }]
      : []),
    { id: "data", label: "Inputs & result" },
    ...(stages.length
      ? [{ id: "stages", label: "Stages", badge: stages.length }]
      : []),
    { id: "details", label: "Details" },
  ];
  const waited =
    job.startedAt &&
    (new Date(job.startedAt).getTime() - new Date(job.createdAt).getTime()) /
      1000;
  return (
    <div className="ex-inspector-body">
      <header className="ex-inspector-head">
        <div className="ex-inspector-title">
          {parent && (
            <button type="button" onClick={onBack}>
              <ArrowLeft size={16} aria-hidden="true" />
              Back to the Run
            </button>
          )}
          <div className="ex-inspector-state">
            <Status tone={toneOf(job)}>{stateWords(job)}</Status>
            <span className="kind-tag">#{job.sequence}</span>
          </div>
          <h2 id={heading} ref={head} tabIndex={-1}>
            {job.label}
          </h2>
          <p className="ex-quiet">
            <span className="ex-mono">{job.kind}</span> · Started by {job.actor}{" "}
            · <Ago at={job.createdAt} prefix="queued " />
          </p>
        </div>
        <button
          type="button"
          className="icon-button"
          aria-label="Close run"
          onClick={onClose}
        >
          <X size={20} />
        </button>
      </header>
      <div className="ex-inspector-actions">
        {active(job) && (
          <button
            type="button"
            disabled={busy || job.cancelRequested}
            onClick={() => setConfirm(true)}
          >
            {job.cancelRequested
              ? "Cancellation Requested"
              : "Cancel Execution"}
          </button>
        )}
        {source && onOpenSource && (
          <button type="button" onClick={() => onOpenSource(source)}>
            {source.kind === "action"
              ? "Open the Action"
              : "Open " + sourceNames[source.kind]}
            <ArrowUpRight size={16} aria-hidden="true" />
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {job.state === "pending" && (
        <div className="ex-waiting">
          <Clock3 size={16} aria-hidden="true" />
          <p>
            <strong>Why it waits: </strong>
            {why?.reason ??
              (job.runAfter
                ? "Debounced until " + formatTime(job.runAfter) + "."
                : "Waiting for a worker.")}
          </p>
          {(why?.code === "paused" && onResume) ||
          (why?.code === "parent" && job.parentId) ||
          (why?.link && !why.link.startsWith("#Executions")) ? (
            <div className="ex-inline-actions">
              {why?.code === "paused" && onResume && (
                <button type="button" onClick={onResume}>
                  Resume Queue
                </button>
              )}
              {why?.code === "parent" && job.parentId && (
                <button type="button" onClick={() => onStage(job.parentId!)}>
                  View the Parent Run
                </button>
              )}
              {why?.link && !why.link.startsWith("#Executions") && (
                <a className="button" href={why.link}>
                  {why.linkLabel || "Open"}
                  <ArrowUpRight size={16} aria-hidden="true" />
                </a>
              )}
            </div>
          ) : null}
        </div>
      )}{" "}
      {job.interrupted && (
        <p className="inline-error">
          The server stopped during this execution. It was not retried. Inspect
          the engine before submitting it again.
        </p>
      )}
      {job.progress && active(job) && (
        <div className="ex-progress">
          {job.progress.percent !== undefined && (
            <progress
              max={100}
              value={job.progress.percent}
              aria-label="Progress"
            />
          )}
          <span>
            {job.progress.percent !== undefined
              ? Math.round(job.progress.percent) + "% · "
              : ""}
            {job.progress.message || "Progress reported"}
          </span>
        </div>
      )}
      <Tabs label="Run sections" tabs={tabs} active={tab} onChange={setTab}>
        {tab === "nodes" && flowRun && <FlowRunNodes run={flowRun} />}
        {tab === "output" && (
          <>
            <LogView
              text={job.output ?? ""}
              live={active(job)}
              name={"execution-" + job.sequence}
              placeholder={
                job.state === "pending"
                  ? "No output yet: the run has not started."
                  : job.state === "cancelled"
                    ? "Cancelled before execution started."
                    : "Waiting for output…"
              }
            />
            {job.scrubbed && (
              <p className="ex-quiet">
                Its arguments, output and result were deleted after use.
              </p>
            )}
            <RunHelp job={job} />
          </>
        )}
        {tab === "data" &&
          (hasDetails ? (
            <div className="ex-data">
              {details.inputs !== undefined && (
                <section aria-label="Inputs">
                  <h3>Inputs</h3>
                  <pre className="ex-code">
                    {JSON.stringify(details.inputs, null, 2)}
                  </pre>
                </section>
              )}
              {details.result != null && (
                <section aria-label="Result">
                  <h3>Result</h3>
                  <pre className="ex-code">
                    {JSON.stringify(details.result, null, 2)}
                  </pre>
                </section>
              )}
            </div>
          ) : (
            <p className="ex-quiet">
              {job.scrubbed
                ? "Its arguments and result were deleted after use."
                : active(job)
                  ? "This kind of run records no inputs; a result, if any, appears when it finishes."
                  : "This kind of run records no inputs or result. Its output is all there is."}
            </p>
          ))}
        {tab === "stages" && (
          <ol className="ex-stages" aria-label="Stage executions">
            {stages.map((c) => (
              <li key={c.id}>
                <span className="ex-stage-index">
                  {(c.stageIndex ?? 0) + 1}
                </span>
                <div>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() => onStage(c.id)}
                  >
                    {c.label}
                  </button>
                  <span className="ex-quiet">
                    {c.kind} · {spell(seconds(c))}
                  </span>
                </div>
                <Status tone={toneOf(c)}>{stateWords(c)}</Status>
              </li>
            ))}
          </ol>
        )}
        {tab === "details" && (
          <div className="ex-details">
            <ol className="ex-timeline" aria-label="Timeline">
              <li className="done">
                <strong>Queued</strong>
                <span>{formatDateTime(job.createdAt)}</span>
              </li>
              <li className={job.startedAt ? "done" : ""}>
                <strong>Started</strong>
                <span>
                  {job.startedAt
                    ? `${formatDateTime(job.startedAt)} · waited ${spell(waited || 0)}`
                    : job.state === "cancelled"
                      ? "Never: cancelled while waiting"
                      : "Not yet"}
                </span>
              </li>
              <li className={job.finishedAt ? "done" : ""}>
                <strong>Finished</strong>
                <span>
                  {job.finishedAt
                    ? `${formatDateTime(job.finishedAt)} · ran ${spell(seconds(job))}`
                    : active(job)
                      ? "Not yet"
                      : "—"}
                </span>
              </li>
            </ol>
            <Facts
              items={[
                ["Duration", spell(seconds(job))],
                ["Peak memory", memory(job.peakMemory)],
                ["Runs on", job.remote ? "A remote worker" : "Core"],
                ["Worker tag", job.tag || "None (Core's own work)"],
                ["Priority", String(job.priority ?? 0)],
                [
                  "Debounced until",
                  job.runAfter ? formatDateTime(job.runAfter) : undefined,
                ],
                ["Resource", <code key="r">{job.resource}</code>],
                ["Execution ID", <code key="i">{job.id}</code>],
              ]}
            />
            {(job.state === "failed" || job.state === "cancelled") && (
              <section className="ex-section" aria-label="Resolution">
                <h3>Resolution</h3>
                {job.resolvedAt ? (
                  <p>
                    <CheckCircle2 size={16} aria-hidden="true" /> Resolved by{" "}
                    {job.resolvedBy} on {formatDateTime(job.resolvedAt)}
                    {job.resolution ? ": " + job.resolution : ""}{" "}
                    <button
                      type="button"
                      className="text-button"
                      disabled={busy}
                      onClick={() => resolve(false)}
                    >
                      Reopen
                    </button>
                  </p>
                ) : (
                  <div className="ex-inline-form">
                    <input
                      aria-label="Resolution note"
                      placeholder="What was done (optional)"
                      value={note}
                      onChange={(e) => setNote(e.target.value)}
                    />
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => resolve(true)}
                    >
                      Mark Resolved
                    </button>
                  </div>
                )}
                <HelpTip doc="jobs" className="ex-quiet">
                  Resolving keeps the run's outcome; it marks the failure as
                  handled.
                </HelpTip>
              </section>
            )}
            {!active(job) && (
              <section className="ex-section" aria-label="Sharing">
                <h3>Public Link</h3>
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
                  <p className="ex-quiet">
                    Shared publicly by {links[0].createdBy} until{" "}
                    {formatDateTime(links[0].expiresAt)}.
                  </p>
                ) : (
                  <p className="ex-quiet">
                    Not shared. A link shows its state, output and result to
                    anyone who has it, for 24 hours.
                  </p>
                )}
                <div className="ex-inline-actions">
                  <button type="button" disabled={busy} onClick={share}>
                    <Link2 size={16} aria-hidden="true" />
                    Share a Public Link
                  </button>
                  {(links.length > 0 || shared) && (
                    <button type="button" disabled={busy} onClick={unshare}>
                      Revoke Links
                    </button>
                  )}
                </div>
              </section>
            )}
          </div>
        )}
      </Tabs>
      {confirm && (
        <Modal title="Cancel This Execution?" onClose={() => setConfirm(false)}>
          <p>
            Pending work will be removed from the queue. Running work will be
            asked to stop. Engine changes already applied are not rolled back,
            and remote operations may still finish.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(false)}>
              Keep Running
            </button>
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={cancel}
            >
              Confirm Cancellation
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
