import { Button } from "../../components/Button";
import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import { api, message } from "../../lib/api";
import {
  serverList,
  waiverNote,
  type HostTargets,
  type HostTargetsPreview,
  type HostWaiver,
} from "./hostTargets";
import { formatDateTime } from "../../lib/datetime";

// HostWaiverRow is Run Without Approval for a script deployed on Server
// hosts: off by default, turned on for the deployed version only and the
// Servers its targets match then, after a confirmation that lists them and
// a recent sign-in. Servers that match later are skipped until it is
// confirmed again.
export function HostWaiverRow({
  actionId,
  version,
  targets,
}: {
  actionId: string;
  version: number;
  targets: HostTargets | undefined;
}) {
  const [waiver, setWaiver] = useState<HostWaiver | null>(null),
    [confirm, setConfirm] = useState(false),
    [preview, setPreview] = useState<HostTargetsPreview | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    void api<HostWaiver>(`/actions/${actionId}/host-waiver`)
      .then(setWaiver)
      .catch((e) => setError(message(e)));
  }, [actionId, version]);
  async function review() {
    setError("");
    setPreview(null);
    setConfirm(true);
    try {
      setPreview(
        await api<HostTargetsPreview>(
          "/actions/host-targets",
          "POST",
          targets ?? {},
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function set(enabled: boolean) {
    setBusy(true);
    setError("");
    try {
      setWaiver(
        await api<HostWaiver>(`/actions/${actionId}/host-waiver`, "PUT", {
          enabled,
          version,
          servers: enabled ? (preview?.run ?? []).map((s) => s.id) : undefined,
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
  const uncovered = on ? (waiver?.notCovered ?? []) : [];
  return (
    <div className="notice" role="group" aria-label="Run Without Approval">
      <label className="check">
        <input
          type="checkbox"
          checked={on}
          disabled={busy || !waiver}
          onChange={(e) => (e.target.checked ? void review() : set(false))}
        />
        <strong>Run Without Approval</strong>
      </label>
      <Status tone="warn">{waiverNote(version)}</Status>
      {on && (
        <p className="muted">
          Covers {serverList(waiver?.servers)}.
          {waiver?.setBy && <> Turned on by {waiver.setBy}</>}
          {waiver?.setAt ? ", " + formatDateTime(waiver.setAt) : ""}
          {waiver?.setBy ? "." : ""}
        </p>
      )}
      {uncovered.length > 0 && (
        <>
          <Status tone="warn">
            {`Not Covered by Run Without Approval: ${serverList(uncovered)}. Runs skip them until it is confirmed again.`}
          </Status>
          <div className="form-actions">
            <button type="button" disabled={busy} onClick={() => void review()}>
              Review Servers
            </button>
          </div>
        </>
      )}
      {error && !confirm && <p role="alert">{error}</p>}
      {confirm &&
        createPortal(
          <Modal
            title="Run Without Approval?"
            onClose={() => setConfirm(false)}
          >
            <p>
              Runs of version {version} start on these Servers as soon as
              someone runs it or its Schedule fires, with no one approving them.
              Servers its targets match later are skipped until an instance
              administrator confirms this again. Test runs of drafts and runs
              from Procedures and Flows still wait for an Approval, and the
              change calendar still applies.
            </p>
            {!preview && !error && (
              <p className="muted">Finding the Servers…</p>
            )}
            {preview && (
              <>
                <p>
                  <strong>
                    {preview.run.length === 1
                      ? "1 Server"
                      : `${preview.run.length} Servers`}
                  </strong>
                </p>
                <ul>
                  {preview.run.map((s) => (
                    <li key={s.id}>{s.name}</li>
                  ))}
                </ul>
              </>
            )}
            <p>{waiverNote(version)}</p>
            {error && <p role="alert">{error}</p>}
            <div className="form-actions">
              <button type="button" onClick={() => setConfirm(false)}>
                Cancel
              </button>
              <Button
                busyLabel="Running…"
                type="button"
                className="danger"
                disabled={busy || !preview || preview.run.length === 0}
                onClick={() => set(true)}
              >
                Run Without Approval
              </Button>
            </div>
          </Modal>,
          document.body,
        )}
    </div>
  );
}
