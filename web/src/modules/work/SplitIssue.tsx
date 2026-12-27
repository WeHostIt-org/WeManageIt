import { useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { boardApi, type Issue, type IssueRow } from "./model";

/** SplitIssue moves part of an issue's work to new ones of the same type,
 * parent and sprint. The issue itself stays as it is. */
export function SplitIssue({
  row,
  sprintId,
  onClose,
  onDone,
}: {
  row: IssueRow;
  sprintId: string;
  onClose: () => void;
  onDone: (keys: string[]) => void;
}) {
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const summaries = text
    .split("\n")
    .map((s) => s.trim())
    .filter(Boolean);
  async function split() {
    setError("");
    const made: string[] = [];
    try {
      const from = await api<Issue>(
        "/work/issues/" + encodeURIComponent(row.key),
      );
      for (const summary of summaries) {
        const is = await api<Issue>("/work/issues", "POST", {
          projectId: from.projectKey,
          typeId: from.typeId,
          summary,
          priority: from.priority,
          labels: from.labels,
          componentIds: from.componentIds ?? [],
          parentId: from.parent?.key ?? "",
          securityId: from.securityId ?? "",
        });
        made.push(is.key);
      }
      if (sprintId) await boardApi.sprintIssues(sprintId, { add: made });
      onDone(made);
    } catch (e) {
      // What was made stays, so only the rest is asked for again.
      setText(summaries.slice(made.length).join("\n"));
      setError(
        (made.length ? `Created ${made.join(", ")}, then stopped: ` : "") +
          message(e),
      );
    }
  }
  return (
    <Modal title={`Split ${row.key}`} onClose={onClose}>
      <p>{row.summary}</p>
      <Field
        label="New Issues"
        hint="One summary on each line, at most 20. They take this issue's type, priority, labels, components and parent."
      >
        <textarea
          rows={4}
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </Field>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={summaries.length === 0 || summaries.length > 20}
          onClick={split}
        >
          Split Issue
        </Button>
      </div>
    </Modal>
  );
}
