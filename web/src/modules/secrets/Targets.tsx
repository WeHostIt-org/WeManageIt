// Servers and Stacks that joined a host group or a project after files were
// assigned or access was given. They wait here for an administrator
// (docs/CONFIG-FILES.md "Production").
import { useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Modal } from "../../components/ui";
import { reasonProblem, type PendingTarget } from "./model";
import { ReasonField } from "./Rotation";

export function PendingTargets({
  kind,
  id,
  name,
  list,
  onDone,
}: {
  kind: "files" | "grant";
  id: string;
  /** name is what they joined, for a screen reader and the dialog. */
  name: string;
  list: PendingTarget[];
  /** onDone is left out where the reader may not approve. */
  onDone?: (text: string) => void;
}) {
  const [open, setOpen] = useState(false),
    [reason, setReason] = useState(""),
    [error, setError] = useState("");
  if (list.length === 0) return null;
  const names = list.map((t) => t.name).join(", ");
  async function approve() {
    try {
      const out = await api<{ state: string }>("/secret-targets", "POST", {
        kind,
        id,
        targets: list.map((t) => t.target),
        reason,
      });
      setOpen(false);
      onDone?.(
        out.state === "waiting"
          ? "Another administrator was asked to agree."
          : "Approved.",
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="notice warning">
      <span role="status">Joined later and waits for approval: {names}</span>{" "}
      {onDone && (
        <button
          type="button"
          aria-label={`Approve ${names} for ${name}`}
          onClick={() => setOpen(true)}
        >
          Approve
        </button>
      )}
      {open && (
        <Modal title={`Approve for ${name}`} onClose={() => setOpen(false)}>
          <form onSubmit={(e) => e.preventDefault()}>
            <ErrorBox error={error} />
            <p>
              {kind === "files"
                ? "These then get the files and the secrets in them:"
                : "The access then counts here too:"}
            </p>
            <ul className="plain-list">
              {list.map((t) => (
                <li key={t.target}>{t.name}</li>
              ))}
            </ul>
            <ReasonField value={reason} onChange={setReason} />
            <div className="form-actions">
              <button type="button" onClick={() => setOpen(false)}>
                Cancel
              </button>
              <Button
                type="submit"
                className="primary"
                disabled={!!reasonProblem(reason)}
                onClick={approve}
              >
                Approve
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}
