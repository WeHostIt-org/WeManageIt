// Bulk actions on the Compose Stacks list, as the Containers page does
// bulk removal: a box per Stack, a bar with the count and the actions,
// one confirmation for the batch, and each Stack's outcome.
import { useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { Modal } from "../../components/ui";
import { ImpactGate } from "../../components/ImpactSummary";
import { ChangeGateNotice } from "../changes/Gate";
import { JobDialog, type Job } from "../jobs/Executions";
import type { Row } from "./filters";
import {
  BULK_ACTIONS,
  BULK_LABELS,
  BULK_LIMIT,
  OUTCOME_LABELS,
  gateKinds,
  impactOperation,
  lastLine,
  plan,
  refused,
  runLimited,
  steps,
  suggested,
  type BulkAction,
  type Outcome,
} from "./bulk";
import { HelpTip } from "../../components/HelpTip";

const plural = (n: number) => `${n} Stack${n === 1 ? "" : "s"}`;

/** BulkBar is the count of selected Stacks and what can be done to them. */
export function BulkBar({
  rows,
  onAction,
  onChangeRepository,
  onClear,
}: {
  rows: Row[];
  onAction: (action: BulkAction) => void;
  // onChangeRepository moves the selected Git Stacks to another repository.
  onChangeRepository?: () => void;
  onClear: () => void;
}) {
  const lead = suggested(rows);
  return (
    <div
      className="bulk-actions stack-bulk-bar"
      role="region"
      aria-label="Selected Stacks"
    >
      <span role="status" aria-live="polite">
        {rows.length} selected
      </span>
      {BULK_ACTIONS.map((a) => (
        <button
          key={a}
          type="button"
          className={a === lead ? "primary" : undefined}
          onClick={() => onAction(a)}
        >
          {BULK_LABELS[a]}
        </button>
      ))}
      {onChangeRepository && (
        <button type="button" onClick={onChangeRepository}>
          Change Repository
        </button>
      )}
      <button type="button" className="text-button" onClick={onClear}>
        Clear Selection
      </button>
    </div>
  );
}

// What each action does, in one line the confirmation always shows.
const CONSEQUENCES: Record<BulkAction, string> = {
  update:
    "Pulls every image again, then deploys. Services whose image changed are recreated.",
  deploy:
    "Applies each saved definition. Services may be recreated and orphan containers removed.",
  pull: "Pulls every image again on each Server. Nothing is recreated until the next deploy.",
  start: "Starts the existing services of each Stack.",
  stop: "Services in these Stacks go down until they are started again.",
  restart:
    "Services in these Stacks go down, then start again once each has stopped.",
};

/** follow waits for an execution to end. */
export async function follow(id: string): Promise<Job> {
  for (;;) {
    const job = await api<Job>("/jobs/" + id);
    if (job.state !== "pending" && job.state !== "running") return job;
    await new Promise((r) => setTimeout(r, 2000));
  }
}

/** BulkDialog confirms an action for the selected Stacks, runs it with a
 * few executions at a time, and shows each Stack's outcome. onDone gets
 * the Stacks that failed, which stay selected for a retry. */
export function BulkDialog({
  action,
  rows,
  blockedOn,
  onClose,
  onDone,
}: {
  action: BulkAction;
  rows: Row[];
  // blockedOn says why a Server cannot be used now.
  blockedOn?: (server: string) => string;
  onClose: () => void;
  onDone: (failed: string[]) => void;
}) {
  // The batch is fixed when the dialog opens; the selection changes after.
  const [{ run, skipped }] = useState(() => plan(action, rows, blockedOn));
  const label = BULK_LABELS[action];
  const [outcomes, setOutcomes] = useState<Outcome[] | null>(null),
    [busy, setBusy] = useState(false),
    [impactReady, setImpactReady] = useState(true),
    [job, setJob] = useState("");
  const stopping = useRef(false);
  const operation = impactOperation(action);
  function update(id: string, over: Partial<Outcome>) {
    setOutcomes((list) =>
      (list ?? []).map((o) => (o.id === id ? { ...o, ...over } : o)),
    );
  }
  async function start() {
    stopping.current = false;
    setBusy(true);
    const initial: Outcome[] = [
      ...run.map((r) => ({
        id: r.stack.id,
        name: r.stack.name,
        state: "waiting" as const,
        message: "",
      })),
      ...skipped.map((s) => ({
        id: s.row.stack.id,
        name: s.row.stack.name,
        state: "skipped" as const,
        message: s.reason,
      })),
    ];
    setOutcomes(initial);
    const failed: string[] = [];
    const started = new Set<string>();
    await runLimited(
      run,
      BULK_LIMIT,
      async (r) => {
        const id = r.stack.id;
        started.add(id);
        update(id, { state: "running", message: "" });
        try {
          for (const step of steps(action, r.stack.version)) {
            const queued = await api<Job>(
              `/stacks/${id}/${step.action}`,
              "POST",
              step.body,
            );
            update(id, { job: queued.id });
            const done = await follow(queued.id);
            if (done.state !== "succeeded") {
              failed.push(id);
              update(id, {
                state: "failed",
                message:
                  lastLine(done.output) ||
                  (done.state === "cancelled" ? "Cancelled" : "Failed"),
              });
              return;
            }
          }
          update(id, { state: "done", message: "" });
        } catch (e) {
          const status = (e as { status?: number }).status;
          if (refused(status))
            update(id, { state: "skipped", message: message(e) });
          else {
            failed.push(id);
            update(id, { state: "failed", message: message(e) });
          }
        }
      },
      () => stopping.current,
    );
    // Stacks never started because queueing stopped stay selected too.
    const unstarted = run
      .map((r) => r.stack.id)
      .filter((id) => !started.has(id));
    failed.push(...unstarted);
    setOutcomes((list) =>
      (list ?? []).map((o) =>
        unstarted.includes(o.id)
          ? { ...o, state: "skipped", message: "Not started" }
          : o,
      ),
    );
    setBusy(false);
    onDone(failed);
  }
  const counts = outcomes
    ? (["done", "failed", "skipped"] as const)
        .map((s) => [s, outcomes.filter((o) => o.state === s).length] as const)
        .filter(([, n]) => n > 0)
        .map(([s, n]) => `${n} ${OUTCOME_LABELS[s].toLowerCase()}`)
        .join(", ")
    : "";
  return (
    <Modal
      title={
        outcomes
          ? `${label}: ${plural(run.length)}`
          : `${label} ${plural(run.length)}?`
      }
      onClose={() => !busy && onClose()}
      medium
    >
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {outcomes ? (
        <>
          <p role="status" aria-live="polite">
            {busy ? `Working on ${plural(run.length)}…` : counts}
          </p>
          <ul className="removal-results bulk-results" aria-label="Results">
            {outcomes.map((o) => (
              <li
                key={o.id}
                className={
                  o.state === "done"
                    ? "good"
                    : o.state === "failed"
                      ? "bad"
                      : o.state === "skipped"
                        ? "muted"
                        : undefined
                }
              >
                <strong>{o.name}</strong> · {OUTCOME_LABELS[o.state]}
                {o.message && <>: {o.message}</>}
                {o.job && (
                  <>
                    {" "}
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => setJob(o.job!)}
                    >
                      Execution
                    </button>
                  </>
                )}
              </li>
            ))}
          </ul>
        </>
      ) : (
        <>
          <p
            className={
              action === "stop" || action === "restart" ? "notice" : undefined
            }
            role={
              action === "stop" || action === "restart" ? "note" : undefined
            }
          >
            {CONSEQUENCES[action]}
          </p>
          {run.length > 0 && (
            <ul className="removal-list" aria-label={`Stacks to ${label}`}>
              {run.map((r) => (
                <li key={r.stack.id}>
                  <strong>{r.stack.name}</strong>
                  {r.server && <span className="muted"> · {r.server}</span>}
                </li>
              ))}
            </ul>
          )}
          {skipped.length > 0 && (
            <>
              <p>Skipped ({skipped.length}):</p>
              <ul className="removal-list" aria-label="Skipped Stacks">
                {skipped.map((s) => (
                  <li key={s.row.stack.id}>
                    <strong>{s.row.stack.name}</strong> · {s.reason}
                  </li>
                ))}
              </ul>
            </>
          )}
          <HelpTip doc="stacks" className="muted small">
            {BULK_LIMIT} run at a time; each is an execution of its own in
            Executions.
          </HelpTip>
          {operation && run.length > 0 && (
            <ImpactGate
              targets={run.map((r) => "stack:" + r.stack.id)}
              operation={operation}
              name={String(run.length)}
              onReady={(ok) => setImpactReady(ok)}
            />
          )}
          {run.length > 0 &&
            gateKinds(action).map((k) => (
              <ChangeGateNotice
                key={k}
                kind={k}
                stacks={run.map((r) => r.stack.id)}
              />
            ))}
        </>
      )}
      <div className="form-actions">
        {busy ? (
          <button
            type="button"
            onClick={() => (stopping.current = true)}
            title="Running executions finish; no more are started"
          >
            Stop Queueing
          </button>
        ) : (
          <button type="button" onClick={onClose}>
            {outcomes ? "Close" : "Cancel"}
          </button>
        )}
        {!outcomes && (
          <button
            type="button"
            className={
              action === "stop" || action === "restart" ? "danger" : "primary"
            }
            disabled={!run.length || !impactReady}
            onClick={() => void start()}
          >
            {label} {plural(run.length)}
          </button>
        )}
      </div>
    </Modal>
  );
}
