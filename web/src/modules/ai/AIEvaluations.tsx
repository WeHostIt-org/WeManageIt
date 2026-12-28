// AI Evaluations (docs/FLOW-EVALUATIONS.md): every Evaluation of the Flows
// in a workspace that you may read, with its last run. Each opens in its
// Flow's builder, where cases are kept and runs started. Below them,
// evaluations of the assistant and the helpers (AssistantEvals.tsx).
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, SectionTitle, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import type { Workspace } from "../workspaces/shared";
import { AssistantEvals } from "./AssistantEvals";
import "./ai.css";

type Evaluation = {
  id: string;
  flowId: string;
  flowName: string;
  name: string;
  cases: number;
  updatedAt: string;
  lastRun?: {
    state: string;
    startedAt: string;
    total: number;
    passed: number;
    score: number | null;
  };
};

/** runState says how a run went, in words. */
export function runState(r: Evaluation["lastRun"]): {
  tone: "good" | "warn" | "bad" | "neutral";
  text: string;
} {
  if (!r) return { tone: "neutral", text: "Never Run" };
  if (r.state === "running" || r.state === "queued")
    return { tone: "neutral", text: "Running" };
  if (r.state === "cancelled") return { tone: "neutral", text: "Cancelled" };
  if (r.state !== "done") return { tone: "bad", text: "Failed" };
  if (r.total > 0 && r.passed === r.total)
    return { tone: "good", text: `All ${r.total} Passed` };
  return { tone: "warn", text: `${r.passed} of ${r.total} Passed` };
}

export default function AIEvaluations({
  workspace,
}: {
  workspace: Workspace | null;
}) {
  const [list, setList] = useState<Evaluation[] | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    if (!workspace) return;
    try {
      setList(
        await api<Evaluation[]>(
          `/flows/ai/evaluations?workspaceId=${encodeURIComponent(workspace.id)}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [workspace]);
  useEffect(() => void load(), [load]);
  useLive(["api:/flows"], load);
  return (
    <section className="page ai-evaluations">
      <SectionTitle
        helpDoc="flows.ai"
        eyebrow="Artificial Intelligence"
        title="AI Evaluations"
        description={
          workspace
            ? `Evaluations of the Flows in ${workspace.name}, with how their last run went.`
            : "Evaluations of a workspace's Flows."
        }
      />
      <ErrorBox error={error} />
      {!workspace && (
        <Empty title="No Workspace">
          <span className="help-text">
            Evaluations belong to a workspace's Flows. Open a workspace from
            Automation first.
          </span>
        </Empty>
      )}
      {list && list.length === 0 && (
        <Empty title="No Evaluations Yet">
          <span className="help-text">
            Add one from a Flow's builder: open the Flow, then its Evaluations
            tab.
          </span>
        </Empty>
      )}
      {list && list.length > 0 && (
        <TableWrap label="Evaluations">
          <table>
            <thead>
              <tr>
                <th scope="col">Evaluation</th>
                <th scope="col">Flow</th>
                <th scope="col" className="num">
                  Cases
                </th>
                <th scope="col">Last Run</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((e) => {
                const s = runState(e.lastRun);
                return (
                  <tr key={e.id}>
                    <th scope="row" data-label="Evaluation">
                      {e.name}
                    </th>
                    <td data-label="Flow">{e.flowName}</td>
                    <td data-label="Cases" className="num">
                      {e.cases}
                    </td>
                    <td data-label="Last Run">
                      <Status tone={s.tone}>{s.text}</Status>
                      {e.lastRun && (
                        <small className="muted ai-sub">
                          <Ago at={e.lastRun.startedAt} />
                          {e.lastRun.score !== null &&
                            `, score ${Math.round(e.lastRun.score * 100)}%`}
                        </small>
                      )}
                    </td>
                    <td data-label="Actions" className="row-actions">
                      <a href={`#Flows?flow=${encodeURIComponent(e.flowId)}`}>
                        Open Flow
                      </a>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      <AssistantEvals />
    </section>
  );
}
