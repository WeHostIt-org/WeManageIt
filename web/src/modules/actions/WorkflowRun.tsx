import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState } from "react";
import { Square } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Modal } from "../../components/ui";
import ResultView from "./ResultView";
import FlowGraph from "../flows/FlowGraph";
import { Prompt } from "../approvals/Approvals";
import type { OpenFlow, Step, StepRun } from "../flows/model";
import { poll } from "../../lib/poll";
import { formatDateTime, formatTime } from "../../lib/datetime";

export type WorkflowTask = {
  seq: number;
  kind: "task" | "action" | "flow" | "sleep" | "step" | "approval";
  name: string;
  state: string;
  jobId: string | null;
  replay: number;
  result: unknown;
  error?: string;
  wakeAt: string | null;
  approvalId?: string;
  startedAt: string;
  finishedAt: string | null;
};
export type WorkflowRunInfo = {
  id: string;
  actionId: string;
  name: string;
  version: number;
  test: boolean;
  state: string;
  result: unknown;
  error?: string;
  replays: number;
  replayJob: string | null;
  actor: string;
  createdAt: string;
  finishedAt: string | null;
  tasks?: WorkflowTask[];
};

export const workflowTone = (state?: string) =>
  state === "succeeded"
    ? "good"
    : state === "failed" || state === "cancelled"
      ? "bad"
      : state === "replaying" ||
          state === "waiting" ||
          state === "running" ||
          state === "sleeping"
        ? "warn"
        : "neutral";

// diagram draws a run's calls as a flow: in call order, with the calls one
// replay asked for together side by side, as they ran in parallel.
export function diagram(tasks: WorkflowTask[]): {
  flow: OpenFlow;
  runs: Record<string, StepRun[]>;
} {
  const node = (t: WorkflowTask): Step => {
    const id = "c" + t.seq;
    const summary = `${t.kind} ${t.name}`;
    switch (t.kind) {
      case "action":
        return { id, summary, value: { type: "script", path: t.name } };
      case "flow":
        return { id, summary, value: { type: "flow", path: t.name } };
      case "task":
        return {
          id,
          summary,
          value: { type: "rawscript", language: "deno", content: "" },
        };
      default:
        return { id, summary, value: { type: "identity" } };
    }
  };
  const modules: Step[] = [];
  const runs: Record<string, StepRun[]> = {};
  for (let i = 0; i < tasks.length;) {
    let j = i + 1;
    // Calls asked for in one replay (other than steps) ran together.
    if (tasks[i].kind !== "step")
      while (
        j < tasks.length &&
        tasks[j].replay === tasks[i].replay &&
        tasks[j].kind !== "step"
      )
        j++;
    const group = tasks.slice(i, j);
    if (group.length === 1) modules.push(node(group[0]));
    else
      modules.push({
        id: "p" + group[0].seq,
        summary: `${group.length} in parallel`,
        value: {
          type: "branchall",
          parallel: true,
          branches: group.map((t) => ({ summary: t.name, modules: [node(t)] })),
        },
      });
    for (const t of group) {
      const path =
        group.length === 1 ? "c" + t.seq : `p${group[0].seq}/c${t.seq}`;
      runs[path] = [
        {
          path,
          id: "c" + t.seq,
          type: t.kind,
          state: t.state,
          startedAt: t.startedAt,
          finishedAt: t.finishedAt ?? undefined,
          error: t.error,
          note:
            t.kind === "sleep" && t.wakeAt && t.state === "sleeping"
              ? `until ${formatTime(t.wakeAt)}`
              : undefined,
        },
      ];
    }
    i = j;
  }
  return { flow: { summary: "", value: { modules } }, runs };
}

// WorkflowRunView follows one workflow run: a live diagram of its calls,
// each call's result or error, and the run's result.
export default function WorkflowRunView({
  id,
  onClose,
  onJob,
}: {
  id: string;
  onClose: () => void;
  onJob: (job: string) => void;
}) {
  const [run, setRun] = useState<WorkflowRunInfo | null>(null),
    [selected, setSelected] = useState(""),
    [error, setError] = useState("");
  const active = run?.state === "replaying" || run?.state === "waiting";
  // Load the run, then follow it while it is active.
  useEffect(() => {
    let current = true;
    const load = () =>
      api<WorkflowRunInfo>("/workflow-runs/" + id)
        .then((r) => current && setRun(r))
        .catch((e) => current && setError(message(e)));
    void load();
    const stop = active || !run ? poll(load, 1000) : undefined;
    return () => {
      current = false;
      stop?.();
    };
  }, [id, active, !run]);
  const { flow, runs } = useMemo(() => diagram(run?.tasks ?? []), [run]);
  const call = run?.tasks?.find((t) => "c" + t.seq === selected);
  return (
    <Modal title={`Workflow Run: ${run?.name ?? ""}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!run ? (
        <LoadingPlaceholder label="Loading…" />
      ) : (
        <div className="workflow-run">
          <p aria-label="Workflow state">
            <Badge tone={workflowTone(run.state)}>{run.state}</Badge>{" "}
            {run.test && <Badge tone="warn">test run</Badge>} {run.replays}{" "}
            {run.replays === 1 ? "replay" : "replays"} ·{" "}
            {(run.tasks ?? []).length} calls · started by {run.actor},{" "}
            {formatDateTime(run.createdAt)}
            {run.replayJob && (
              <>
                {" "}
                <button
                  type="button"
                  className="link-button"
                  onClick={() => onJob(run.replayJob!)}
                >
                  Latest Replay
                </button>
              </>
            )}
          </p>
          {(run.tasks ?? [])
            .filter((t) => t.kind === "approval" && t.state === "waiting")
            .map((t) => (
              <div key={t.seq} className="notice approval-waiting">
                Waiting for approval <strong>{t.name}</strong>.{" "}
                <button
                  type="button"
                  className="link-button"
                  onClick={() => setSelected("c" + t.seq)}
                >
                  Respond
                </button>
              </div>
            ))}
          {active && (
            <div className="form-actions">
              <button
                type="button"
                className="danger"
                onClick={() =>
                  void api<WorkflowRunInfo>(
                    `/workflow-runs/${run.id}/cancel`,
                    "POST",
                  )
                    .then(setRun)
                    .catch((e) => setError(message(e)))
                }
              >
                <Square size={16} /> Cancel the Run
              </button>
            </div>
          )}
          {run.error && <p className="error">{run.error}</p>}
          {(run.tasks ?? []).length === 0 ? (
            <p className="muted">No calls yet: the first replay is running.</p>
          ) : (
            <div className={"flow-workspace" + (call ? " with-panel" : "")}>
              <FlowGraph
                flow={flow}
                edit={false}
                selected={selected ? [selected] : []}
                onSelect={(s) => setSelected(s === selected ? "" : s)}
                runs={runs}
                runtimeLabel={() => "Task in this script"}
                describe={(s) => {
                  const kind = run.tasks?.find(
                    (t) => "c" + t.seq === s.id,
                  )?.kind;
                  return kind === "sleep"
                    ? "Durable sleep, holds no worker"
                    : kind === "step"
                      ? "Recorded step, runs once"
                      : kind === "approval"
                        ? "Waits for an approval, holds no worker"
                        : undefined;
                }}
              />
              {call && (
                <aside
                  className="flow-step-editor"
                  aria-label={`Call ${call.seq + 1}`}
                >
                  <h3>
                    {call.kind} <code>{call.name}</code>
                  </h3>
                  <p>
                    <Badge tone={workflowTone(call.state)}>{call.state}</Badge>{" "}
                    · replay {call.replay}
                  </p>
                  {call.error && <p className="error">{call.error}</p>}
                  {call.kind === "approval" && call.approvalId && (
                    <Prompt key={call.approvalId} id={call.approvalId} />
                  )}
                  {call.result !== null && call.result !== undefined && (
                    <ResultView result={call.result} />
                  )}
                  {call.jobId && (
                    <button type="button" onClick={() => onJob(call.jobId!)}>
                      View Execution
                    </button>
                  )}
                </aside>
              )}
            </div>
          )}
          {run.result !== null && run.result !== undefined && (
            <section aria-label="Workflow result">
              <h4>Result</h4>
              <ResultView result={run.result} />
            </section>
          )}
        </div>
      )}
    </Modal>
  );
}
