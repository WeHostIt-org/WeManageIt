// Recovery runs (docs/RECOVERY.md#running-a-plan): the runs of recovery
// plans, and the live run view: where the run stands, the one thing to do
// next, the timeline of every step, measured times against the RTOs and
// the run's record of who did what.
import { Enlargeable } from "../../components/DiagramViewer";
import { useCallback, useEffect, useState } from "react";
import {
  ArrowLeft,
  CheckCircle2,
  Pause,
  Play,
  RotateCcw,
  SkipForward,
  Square,
  Undo2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { stepTypeLabels } from "./planModel";
import {
  activeRun,
  currentStep,
  duration,
  isStale,
  objectiveText,
  runStatus,
  runsLink,
  safeLink,
  stagesOf,
  stepStatus,
  type CancelReport,
  type Run,
  type RunStep,
  type RunSummary,
} from "./runModel";
import { plansLink } from "./planModel";
import { DrillFacts, ResultTable } from "./RecoveryDrills";
import { drillsLink } from "./drillModel";
import "./recovery.css";

function runFromHash() {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("run") ?? ""
  );
}

export default function RecoveryRunsPage() {
  const [runID, setRunID] = useState(runFromHash);
  useEffect(() => {
    const on = () => setRunID(runFromHash());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  const open = (id: string) => {
    location.hash = runsLink(id);
    setRunID(id);
  };
  return runID ? (
    <RunView id={runID} onBack={() => open("")} />
  ) : (
    <RunList onOpen={open} />
  );
}

function RunList({ onOpen }: { onOpen: (id: string) => void }) {
  const [runs, setRuns] = useState<RunSummary[] | null>(null),
    [active, setActive] = useState(false),
    [kind, setKind] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const q = new URLSearchParams();
      if (active) q.set("active", "true");
      if (kind) q.set("kind", kind);
      const r = await api<{ runs: RunSummary[] }>(
        "/recovery/runs" + (q.toString() ? "?" + q.toString() : ""),
      );
      setRuns(r.runs);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [active, kind]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load);
  return (
    <>
      <SectionTitle
        helpDoc="recovery"
        eyebrow="RECOVERY"
        title="Recovery Runs"
        description="Runs of published recovery plans. Start a run from its plan."
      />
      <ErrorBox error={error} />
      <div className="toolbar" role="group" aria-label="Run filters">
        <label className="check">
          <input
            type="checkbox"
            checked={active}
            onChange={(e) => setActive(e.target.checked)}
          />{" "}
          Only Active Runs
        </label>
        <label>
          Kind{" "}
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">All Runs</option>
            <option value="live">Live Runs</option>
            <option value="drill">Drills</option>
          </select>
        </label>
        <a className="button" href={plansLink()}>
          Recovery Plans
        </a>
        <a className="button" href={drillsLink()}>
          Recovery Drills
        </a>
      </div>
      {!runs && !error && <LoadingPlaceholder label="Loading…" kind="table" />}
      {runs && runs.length === 0 && (
        <Empty title="No Runs">
          No recovery plan has run yet. Open a published plan and choose Start
          Run when you need it.
        </Empty>
      )}
      {runs && runs.length > 0 && (
        <div className="table-wrap">
          <table aria-label="Recovery runs">
            <thead>
              <tr>
                <th scope="col">Plan</th>
                <th scope="col">State</th>
                <th scope="col">Steps Done</th>
                <th scope="col">Started</th>
                <th scope="col">By</th>
              </tr>
            </thead>
            <tbody>
              {runs.map((r) => {
                const [text, tone] = runStatus(r.state, r.mode);
                return (
                  <tr key={r.id}>
                    <td>
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onOpen(r.id)}
                      >
                        {r.planName}
                      </button>{" "}
                      <span className="muted">v{r.planVersion}</span>
                      {r.breakGlass && (
                        <span className="muted"> · Break-glass</span>
                      )}
                      {r.kind === "drill" && (
                        <span className="muted"> · Drill</span>
                      )}
                    </td>
                    <td>
                      <Status tone={tone}>{text}</Status>
                    </td>
                    <td>
                      {r.done} of {r.steps}
                    </td>
                    <td>
                      <Ago at={r.startedAt ?? r.createdAt} />
                    </td>
                    <td>{r.startedBy}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

type Dialog =
  | { kind: "cancel" }
  | { kind: "rollback" }
  | { kind: "skip"; step: RunStep }
  | { kind: "retry"; step: RunStep }
  | { kind: "decide"; step: RunStep }
  | { kind: "complete"; step: RunStep }
  | { kind: "revert"; step: RunStep }
  | null;

function RunView({ id, onBack }: { id: string; onBack: () => void }) {
  const [run, setRun] = useState<Run | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [dialog, setDialog] = useState<Dialog>(null),
    [report, setReport] = useState<CancelReport | null>(null),
    [readAt, setReadAt] = useState(0),
    [clock, setClock] = useState(() => Date.now());
  const load = useCallback(async () => {
    try {
      setRun(await api<Run>("/recovery/runs/" + encodeURIComponent(id)));
      setReadAt(Date.now());
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/recovery*"], load, { dirty: () => dialog !== null });
  // The view says when what it shows may be out of date (live updates
  // stopped, or a dialog holds them back).
  useEffect(() => {
    const t = setInterval(() => setClock(Date.now()), 5000);
    return () => clearInterval(t);
  }, []);
  async function post(path: string, body: unknown, done: string) {
    setBusy(true);
    try {
      const out = await api<Run | CancelReport>(
        `/recovery/runs/${encodeURIComponent(id)}/${path}`,
        "POST",
        body,
      );
      if ("notStarted" in out) setReport(out);
      setNotice(done);
      setDialog(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!run) {
    return (
      <>
        <button type="button" className="text-button" onClick={onBack}>
          <ArrowLeft size={16} aria-hidden="true" /> Recovery Runs
        </button>
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading…" kind="table" />}
      </>
    );
  }
  const [stateText, stateTone] = runStatus(run.state, run.mode);
  const stale = readAt > 0 && isStale(readAt, clock);
  const now = currentStep(run);
  const active = activeRun(run.state);
  const step = (sid: string) => run.steps.find((s) => s.stepId === sid);
  const nextStep = run.next.stepId ? step(run.next.stepId) : undefined;
  return (
    <>
      <button type="button" className="text-button" onClick={onBack}>
        <ArrowLeft size={16} aria-hidden="true" /> Recovery Runs
      </button>
      <SectionTitle
        helpDoc="recovery"
        eyebrow={run.kind === "drill" ? "RECOVERY DRILL" : "RECOVERY RUN"}
        title={run.planName}
        description={`Version ${run.planVersion}${run.environment ? " in " + run.environment : ""}, started by ${run.startedBy}.`}
        keepDescription
      />
      <ErrorBox error={error} />
      {stale && (
        <div className="notice warning" role="status">
          This view was last updated at{" "}
          {formatDateTime(new Date(readAt).toISOString())}
          and may be out of date.{" "}
          <button
            type="button"
            className="text-button"
            onClick={() => void load()}
          >
            Reload
          </button>
        </div>
      )}
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {run.recordProblem && (
        <div className="error" role="alert">
          <strong>Record Problem</strong>: {run.recordProblem}
        </div>
      )}
      {run.kind === "drill" && (
        <DrillFacts
          target={run.drillTarget ?? ""}
          cleanup={run.cleanup ?? ""}
          leftovers={run.leftovers ?? []}
          cost={run.drillCost}
          currency={run.drillCurrency}
        />
      )}
      <section
        className={`recovery-next tone-${run.next.kind === "none" ? "neutral" : stateTone}`}
        aria-label="Next thing to do"
        aria-live="polite"
      >
        <Status tone={stateTone}>{stateText}</Status>
        <p className="recovery-next-text">{run.next.text}</p>
        {run.canAct || nextStep?.canComplete ? (
          <NextButton
            run={run}
            step={nextStep}
            busy={busy}
            onDialog={setDialog}
            onResume={() =>
              void post("resume", {}, "Resumed: the next steps start shortly.")
            }
          />
        ) : null}
      </section>
      {run.canAct && (
        <div className="toolbar" role="group" aria-label="Run actions">
          {["running", "attention"].includes(run.state) && (
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void post("pause", {}, "Paused: no new step starts.")
              }
            >
              <Pause size={16} aria-hidden="true" /> Pause
            </button>
          )}
          {run.state === "paused" && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void post("resume", {}, "Resumed.")}
            >
              <Play size={16} aria-hidden="true" /> Resume
            </button>
          )}
          {active && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => setDialog({ kind: "cancel" })}
            >
              <Square size={16} aria-hidden="true" /> Cancel Run
            </button>
          )}
          {run.hasRollback &&
            run.mode !== "rollback" &&
            ["attention", "failed", "cancelled", "finished_skipped"].includes(
              run.state,
            ) && (
              <button
                type="button"
                disabled={busy}
                onClick={() => setDialog({ kind: "rollback" })}
              >
                <Undo2 size={16} aria-hidden="true" /> Roll Back
              </button>
            )}
        </div>
      )}
      {report && <CancelSummary report={report} />}
      <div className="recovery-run-grid">
        <Panel title="Times" meta={run.startedAt ? undefined : "Not started"}>
          <dl className="recovery-facts">
            <div>
              <dt>Reason</dt>
              <dd className="recovery-wrap">{run.reason}</dd>
            </div>
            {run.breakGlass && (
              <div>
                <dt>Started With</dt>
                <dd>Break-glass</dd>
              </div>
            )}
            <div>
              <dt>Elapsed</dt>
              <dd>{duration(run.measured.elapsedSeconds)}</dd>
            </div>
            <div>
              <dt>Tightest RTO</dt>
              <dd>
                {run.measured.rtoMinutes
                  ? `${run.measured.rtoMinutes} min`
                  : "None set"}
              </dd>
            </div>
            {run.outcome && (
              <div>
                <dt>Outcome</dt>
                <dd className="recovery-wrap">{run.outcome}</dd>
              </div>
            )}
          </dl>
          {run.measured.services.length > 0 && (
            <ul className="plain-list" aria-label="Services against their RTO">
              {run.measured.services.map((s) => (
                <li key={s.key}>
                  <Status
                    tone={
                      s.within === null ? "neutral" : s.within ? "good" : "bad"
                    }
                  >
                    {s.name || s.key}
                  </Status>{" "}
                  <span className="muted">{objectiveText(s)}</span>
                </li>
              ))}
            </ul>
          )}
        </Panel>
        {now && (
          <Panel title="Current Step" meta={stepTypeLabels[now.type]}>
            <StepDetail run={run.id} step={now} />
          </Panel>
        )}
      </div>
      {run.results && run.results.length > 0 && (
        <Panel title="Measured in This Drill" meta={` services`}>
          <ResultTable results={run.results} />
        </Panel>
      )}
      <h2 className="recovery-subhead">Timeline</h2>
      {stagesOf(run).map((st) => (
        <Panel
          key={st.index}
          title={`${st.rollback ? "Rollback: " : ""}${st.name}`}
          meta={`${st.steps.filter((s) => s.state === "succeeded").length} of ${st.steps.length} succeeded`}
        >
          <ol className="recovery-timeline">
            {st.steps.map((s) => {
              const [text, tone] = stepStatus(s.state, s.skipBy);
              return (
                <li key={s.stepId} className="recovery-step">
                  <div className="recovery-step-main">
                    <span className="recovery-step-type">
                      {stepTypeLabels[s.type]}
                    </span>
                    <strong>{s.title}</strong>{" "}
                    <Status tone={tone}>{text}</Status>
                    <StepDetail run={run.id} step={s} compact />
                    {s.cutover && <CutoverDetail step={s} />}
                  </div>
                  <StepActions
                    run={run}
                    step={s}
                    busy={busy}
                    onDialog={setDialog}
                  />
                </li>
              );
            })}
          </ol>
        </Panel>
      ))}
      <Panel title="Record" meta={`${run.events.length} entries`}>
        <ol className="recovery-events" aria-label="Run record" tabIndex={0}>
          {run.events.map((e) => (
            <li key={e.id}>
              <time dateTime={e.at}>{formatDateTime(e.at)}</time>{" "}
              <strong>{e.actor || "WeManageIt"}</strong>{" "}
              <span className="recovery-wrap">{e.message}</span>
            </li>
          ))}
        </ol>
      </Panel>
      {dialog && (
        <RunDialog
          run={run}
          dialog={dialog}
          busy={busy}
          onClose={() => setDialog(null)}
          onPost={(path, body, done) => void post(path, body, done)}
        />
      )}
    </>
  );
}

function NextButton({
  run,
  step,
  busy,
  onDialog,
  onResume,
}: {
  run: Run;
  step: RunStep | undefined;
  busy: boolean;
  onDialog: (d: Dialog) => void;
  onResume: () => void;
}) {
  switch (run.next.kind) {
    case "resume":
      return (
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={onResume}
        >
          <Play size={16} aria-hidden="true" /> Resume
        </button>
      );
    case "decide":
      return step ? (
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => onDialog({ kind: "decide", step })}
        >
          Decide
        </button>
      ) : null;
    case "retry":
      return step ? (
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => onDialog({ kind: "retry", step })}
        >
          <RotateCcw size={16} aria-hidden="true" /> Retry Step
        </button>
      ) : null;
    case "complete":
      return step?.canComplete ? (
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => onDialog({ kind: "complete", step })}
        >
          <CheckCircle2 size={16} aria-hidden="true" /> Complete Step
        </button>
      ) : null;
    case "rollback":
      return run.canAct ? (
        <button
          type="button"
          disabled={busy}
          onClick={() => onDialog({ kind: "rollback" })}
        >
          <Undo2 size={16} aria-hidden="true" /> Roll Back
        </button>
      ) : null;
  }
  return null;
}

function StepDetail({
  run,
  step: s,
  compact,
}: {
  run: string;
  step: RunStep;
  compact?: boolean;
}) {
  const link = safeLink(s.link);
  const meta: string[] = [];
  if (s.owner) meta.push("Owner: " + s.owner);
  if (s.attempt > 1) meta.push(`Attempt ${s.attempt} of ${s.tries}`);
  if (s.startedAt) meta.push("Started " + formatDateTime(s.startedAt));
  if (s.finishedAt) meta.push("Finished " + formatDateTime(s.finishedAt));
  if (s.deadline && ["running", "waiting"].includes(s.state))
    meta.push("Until " + formatDateTime(s.deadline));
  if (s.doneBy) meta.push("By " + s.doneBy);
  if (s.retriedBy) meta.push("Retried by " + s.retriedBy);
  if (s.optional) meta.push("Optional");
  if (s.snapshot) meta.push("Restores " + s.snapshot);
  if (s.stillRunning) meta.push("May still be running");
  if (s.destructive) meta.push("Destructive");
  return (
    <div className="recovery-step-detail">
      {s.message && <p className="recovery-wrap">{s.message}</p>}
      {meta.length > 0 && <p className="muted">{meta.join(" · ")}</p>}
      {!compact && s.instructions && (
        <p className="recovery-wrap recovery-instructions">{s.instructions}</p>
      )}
      {!compact && s.destructive && s.replaces && (
        <p className="notice warning">Replaces: {s.replaces}</p>
      )}
      {(link || s.evidence.length > 0) && (
        <ul
          className="plain-list recovery-evidence"
          aria-label={`Logs of ${s.title}`}
        >
          {link && (
            <li>
              <a href={link}>Open the Log</a>
            </li>
          )}
          {s.evidence.map((e, i) => (
            <li key={i}>
              {safeLink(e.link ?? "") ? (
                <a href={safeLink(e.link ?? "")}>{e.text}</a>
              ) : (
                e.text
              )}
              {e.picture && (
                <EvidencePicture run={run} picture={e.picture} step={s.title} />
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// EvidencePicture is the page a check step's monitor saw. A browser
// journey's picture is only for people who may change the monitor.
function EvidencePicture({
  run,
  picture,
  step,
}: {
  run: string;
  picture: string;
  step: string;
}) {
  const [failed, setFailed] = useState(false);
  const src = `/api/recovery/runs/${run}/pictures/${picture}`;
  if (failed)
    return (
      <p className="muted">
        You cannot see this picture. A browser journey's picture needs write
        permission on its monitor.
      </p>
    );
  return (
    <Enlargeable
      className="recovery-picture"
      src={src}
      loading="lazy"
      alt={`Page seen by ${step}`}
      onError={() => setFailed(true)}
    />
  );
}

function StepActions({
  run,
  step: s,
  busy,
  onDialog,
}: {
  run: Run;
  step: RunStep;
  busy: boolean;
  onDialog: (d: Dialog) => void;
}) {
  const buttons = [];
  if (s.cutover?.canRevert)
    buttons.push(
      <button
        key="revert"
        type="button"
        className="danger"
        disabled={busy}
        onClick={() => onDialog({ kind: "revert", step: s })}
      >
        <Undo2 size={16} aria-hidden="true" /> Revert
      </button>,
    );
  if (!activeRun(run.state) || run.state === "approval")
    return buttons.length ? (
      <span className="recovery-row-actions">{buttons}</span>
    ) : null;
  if (s.canComplete)
    buttons.push(
      <button
        key="complete"
        type="button"
        disabled={busy}
        onClick={() => onDialog({ kind: "complete", step: s })}
      >
        <CheckCircle2 size={16} aria-hidden="true" /> Complete
      </button>,
    );
  if (
    run.canAct &&
    s.rollback === (run.mode === "rollback") &&
    s.state === "decision"
  )
    buttons.push(
      <button
        key="decide"
        type="button"
        disabled={busy}
        onClick={() => onDialog({ kind: "decide", step: s })}
      >
        Decide
      </button>,
    );
  const inMode = s.rollback === (run.mode === "rollback");
  if (
    run.canAct &&
    inMode &&
    !s.stillRunning &&
    ["failed", "cancelled"].includes(s.state)
  )
    buttons.push(
      <button
        key="retry"
        type="button"
        disabled={busy}
        onClick={() => onDialog({ kind: "retry", step: s })}
      >
        <RotateCcw size={16} aria-hidden="true" /> Retry
      </button>,
    );
  if (
    run.canAct &&
    inMode &&
    ["pending", "failed", "cancelled", "decision"].includes(s.state)
  )
    buttons.push(
      <button
        key="skip"
        type="button"
        disabled={busy}
        onClick={() => onDialog({ kind: "skip", step: s })}
      >
        <SkipForward size={16} aria-hidden="true" /> Skip
      </button>,
    );
  return buttons.length ? (
    <span className="recovery-row-actions">{buttons}</span>
  ) : null;
}

function CancelSummary({ report }: { report: CancelReport }) {
  const list = (title: string, items: CancelReport["done"]) =>
    items.length > 0 && (
      <>
        <h3>{title}</h3>
        <ul className="plain-list">
          {items.map((i) => (
            <li key={i.stepId}>
              <strong>{i.title}</strong>: {i.note}
            </li>
          ))}
        </ul>
      </>
    );
  return (
    <section className="notice warning" aria-label="What the cancel left">
      <p>
        The run is cancelled. Cancelling undoes nothing that already happened.
        {report.rollback && " The plan has rollback steps you can run now."}
      </p>
      {list("Finished", report.done)}
      {list("Stopped While Running", report.stopped)}
      {list("Never Started", report.notStarted)}
    </section>
  );
}

function RunDialog({
  run,
  dialog,
  busy,
  onClose,
  onPost,
}: {
  run: Run;
  dialog: NonNullable<Dialog>;
  busy: boolean;
  onClose: () => void;
  onPost: (path: string, body: unknown, done: string) => void;
}) {
  const [note, setNote] = useState(""),
    [confirm, setConfirm] = useState(""),
    [outcome, setOutcome] = useState("done");
  const s = "step" in dialog ? dialog.step : undefined;
  const stepPath = (a: string) =>
    `steps/${encodeURIComponent(s?.stepId ?? "")}/${a}`;
  const again =
    dialog.kind === "retry" ||
    (dialog.kind === "decide" && outcome === "again");
  const needsTitle = !!s?.destructive && again;
  const rollbackDestructive =
    dialog.kind === "rollback" &&
    run.steps.some((x) => x.rollback && x.destructive);
  let title = "",
    submit = "",
    ready = true,
    path = "",
    body: Record<string, string> = {},
    done = "";
  switch (dialog.kind) {
    case "cancel":
      title = "Cancel Run";
      submit = "Cancel Run";
      ready = note.trim() !== "";
      path = "cancel";
      body = { reason: note };
      done = "Run cancelled.";
      break;
    case "rollback":
      title = "Roll Back";
      submit = "Roll Back";
      ready = !rollbackDestructive || confirm === run.planName;
      path = "rollback";
      body = { reason: note, confirm };
      done = "Rollback started.";
      break;
    case "skip":
      title = `Skip ${s?.title}`;
      submit = "Skip Step";
      ready = note.trim() !== "";
      path = stepPath("skip");
      body = { note };
      done = "Step skipped.";
      break;
    case "retry":
      title = `Retry ${s?.title}`;
      submit = "Retry Step";
      ready = !needsTitle || confirm === s?.title;
      path = stepPath("retry");
      body = { note, confirm };
      done = "The step runs again shortly.";
      break;
    case "decide":
      title = `Decide About ${s?.title}`;
      submit = "Record Decision";
      ready = !needsTitle || confirm === s?.title;
      path = stepPath("decide");
      body = { decision: outcome, note, confirm };
      done = "Decision recorded.";
      break;
    case "revert":
      title = `Revert ${s?.title}`;
      submit = "Revert";
      ready = note.trim() !== "";
      path = stepPath("revert");
      body = { reason: note };
      done = "The saved values are back.";
      break;
    case "complete":
      title = `Complete ${s?.title}`;
      submit = "Record Outcome";
      path = stepPath("complete");
      body = { outcome, note };
      done = "Step recorded.";
      break;
  }
  return (
    <Modal title={title} onClose={onClose} medium>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) onPost(path, body, done);
        }}
      >
        {dialog.kind === "cancel" && (
          <p>
            Steps that finished stay done: cancelling undoes nothing. Running
            steps are asked to stop and may have partly run.
          </p>
        )}
        {dialog.kind === "revert" && s?.cutover && (
          <>
            <p>
              {s.type === "maintenance"
                ? "This takes the maintenance step back."
                : "This puts back the values these records held when the run started. Every record is checked first; if one holds neither value, nothing changes."}{" "}
              It needs a recent sign-in.
            </p>
            {s.type === "cutover" && (
              <ul className="plain-list">
                {s.cutover.records
                  .filter((r) => r.applied)
                  .map((r) => (
                    <li key={r.zone + "/" + r.id} className="recovery-wrap">
                      <strong>{r.type}</strong> {r.name}: <code>{r.to}</code>{" "}
                      back to <code>{r.from}</code>
                    </li>
                  ))}
              </ul>
            )}
          </>
        )}
        {dialog.kind === "complete" && s?.instructions && (
          <p className="recovery-wrap recovery-instructions">
            {s.instructions}
          </p>
        )}
        {(dialog.kind === "decide" || dialog.kind === "complete") && (
          <fieldset className="recovery-choice">
            <legend>Outcome</legend>
            {(dialog.kind === "decide"
              ? [
                  ["done", "It Ran: Mark Done"],
                  ["again", "It Did Not Run: Run Again"],
                  ["failed", "Mark Failed"],
                ]
              : [
                  ["done", "Done"],
                  ["failed", "Could Not Be Done"],
                ]
            ).map(([v, label]) => (
              <label key={v} className="check">
                <input
                  type="radio"
                  name="outcome"
                  checked={outcome === v}
                  onChange={() => setOutcome(v)}
                />{" "}
                {label}
              </label>
            ))}
          </fieldset>
        )}
        <Field
          label={
            dialog.kind === "cancel" ||
            dialog.kind === "skip" ||
            dialog.kind === "revert"
              ? "Reason"
              : "Note"
          }
          required={
            dialog.kind === "cancel" ||
            dialog.kind === "skip" ||
            dialog.kind === "revert"
          }
          hint="Recorded in the run's record. No secrets."
        >
          <textarea
            maxLength={dialog.kind === "cancel" ? 1000 : 2000}
            rows={3}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        {(needsTitle || rollbackDestructive) && (
          <Field
            label={
              needsTitle
                ? `Type ${s?.title} to Confirm`
                : `Type ${run.planName} to Confirm`
            }
            required
            hint={
              needsTitle
                ? `This replaces: ${s?.replaces || "data on its Server"}. It needs a recent sign-in.`
                : "Rollback steps replace data. It needs a recent sign-in."
            }
          >
            <input
              autoComplete="off"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button
            type="submit"
            className={
              dialog.kind === "cancel" || dialog.kind === "revert" || needsTitle
                ? "danger"
                : "primary"
            }
            disabled={busy || !ready}
          >
            {submit}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// CutoverDetail shows the records a cutover or maintenance step saved,
// what they become, and whether they were checked or reverted.
function CutoverDetail({ step: s }: { step: RunStep }) {
  const c = s.cutover;
  if (!c || c.records.length === 0) return null;
  return (
    <details className="recovery-cutover">
      <summary>
        {c.records.length} {c.records.length === 1 ? "record" : "records"}
        {c.providerName ? ` at ${c.providerName}` : ""}
        {c.switched
          ? " · switched now; Revert puts the saved values back"
          : c.revertedAt
            ? ` · saved values put back by ${c.revertedBy}`
            : c.appliedAt
              ? " · changed nothing"
              : " · not changed yet"}
        {c.history && c.history.length > 0
          ? ` · ${c.history.length} earlier ${c.history.length === 1 ? "round" : "rounds"} reverted`
          : ""}
      </summary>
      <ul className="plain-list">
        {c.records.map((r) => (
          <li key={r.zone + "/" + r.id} className="recovery-wrap">
            <strong>{r.type}</strong> {r.name}: <code>{r.from}</code>
            {s.type === "cutover" && (
              <>
                {" "}
                to <code>{r.to}</code>
              </>
            )}
            {!r.outside && (
              <span className="muted">
                {" "}
                · read back from the provider, not checked from outside
              </span>
            )}
          </li>
        ))}
      </ul>
    </details>
  );
}
