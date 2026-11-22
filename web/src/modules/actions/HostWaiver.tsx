import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { waiverNote, type HostWaiver } from "./hostTargets";

// HostWaiverRow is Run Without Approval for a script deployed on Server
// hosts: off by default, turned on for the deployed version only, after a
// confirmation and a recent sign-in.
export function HostWaiverRow({
  actionId,
  version,
}: {
  actionId: string;
  version: number;
}) {
  const [waiver, setWaiver] = useState<HostWaiver | null>(null),
    [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    void api<HostWaiver>(`/actions/${actionId}/host-waiver`)
      .then(setWaiver)
      .catch((e) => setError(message(e)));
  }, [actionId, version]);
  async function set(enabled: boolean) {
    setBusy(true);
    setError("");
    try {
      setWaiver(
        await api<HostWaiver>(`/actions/${actionId}/host-waiver`, "PUT", {
          enabled,
          version,
        }),
      );
      setConfirm(false);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const on = !!waiver?.enabled && waiver.version === version;
  return (
    <div className="notice" role="group" aria-label="Run Without Approval">
      <label className="check">
        <input
          type="checkbox"
          checked={on}
          disabled={busy || !waiver}
          onChange={(e) => (e.target.checked ? setConfirm(true) : set(false))}
        />
        <strong>Run Without Approval</strong>
      </label>
      <Status tone="warn">{waiverNote(version)}</Status>
      {on && waiver?.setBy && (
        <p className="muted">
          Turned on by {waiver.setBy}
          {waiver.setAt ? ", " + new Date(waiver.setAt).toLocaleString() : ""}.
        </p>
      )}
      {error && <p role="alert">{error}</p>}
      {confirm &&
        createPortal(
          <Modal
            title="Run Without Approval?"
            onClose={() => setConfirm(false)}
          >
            <p>
              Runs of version {version} start on every target Server as soon as
              someone runs it or its Schedule fires, with no one approving them.
              Test runs of drafts and runs from Procedures and Flows still wait
              for an Approval, and the change calendar still applies.
            </p>
            <p>{waiverNote(version)}</p>
            <div className="form-actions">
              <button type="button" onClick={() => setConfirm(false)}>
                Cancel
              </button>
              <button
                type="button"
                className="danger"
                disabled={busy}
                onClick={() => void set(true)}
              >
                Run Without Approval
              </button>
            </div>
          </Modal>,
          document.body,
        )}
    </div>
  );
}
