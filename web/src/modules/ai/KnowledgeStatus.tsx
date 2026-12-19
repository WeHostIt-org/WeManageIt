// The Knowledge store's indexing status and Index Again
// (docs/AI-ASSISTANT.md, Knowledge Store). Administrators only.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { formatDateTime } from "../../lib/datetime";
import { ErrorBox } from "../../components/ui";
import { Panel } from "../../components/workspace";

type State = {
  on: boolean;
  embedder: string;
  state: string;
  startedAt?: string;
  finishedAt?: string;
  items: number;
  chunks: number;
  skipped: number;
  error: string;
  by: string;
  stored: Record<string, number>;
};

const sourceLabels: Record<string, string> = {
  docs: "Docs pages",
  runbook: "Runbooks",
  incident: "Incidents",
  recovery: "Recovery plans",
};

export function KnowledgeStatus({ canEdit }: { canEdit: boolean }) {
  const [s, setS] = useState<State | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setS(await api<State>("/ai/knowledge"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);
  if (!canEdit) return null;

  async function reindex() {
    try {
      setS(await api<State>("/ai/knowledge/reindex", "POST"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <Panel title="Knowledge Store">
      <ErrorBox error={error} />
      {s && (
        <>
          <dl className="facts">
            <div>
              <dt>Status</dt>
              <dd role="status">
                {!s.on
                  ? "Off"
                  : s.state === "running"
                    ? "Indexing…"
                    : s.state === "failed"
                      ? `Failed: ${s.error}`
                      : s.state === "done"
                        ? "Indexed"
                        : "Not indexed yet"}
              </dd>
            </div>
            <div>
              <dt>Embedder</dt>
              <dd>{s.embedder === "local" ? "Built in" : s.embedder}</dd>
            </div>
            {s.finishedAt && (
              <div>
                <dt>Last Indexed</dt>
                <dd>
                  {formatDateTime(s.finishedAt)}
                  {s.by ? ` by ${s.by}` : ""}
                </dd>
              </div>
            )}
            {Object.keys(sourceLabels).map((k) => (
              <div key={k}>
                <dt>{sourceLabels[k]}</dt>
                <dd>{s.stored[k] ?? 0} passages</dd>
              </div>
            ))}
          </dl>
          <div className="form-actions">
            <button
              type="button"
              disabled={!s.on || s.state === "running"}
              onClick={() => void reindex()}
            >
              Index Again
            </button>
          </div>
        </>
      )}
    </Panel>
  );
}
