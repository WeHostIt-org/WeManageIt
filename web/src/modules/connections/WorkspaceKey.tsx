// WorkspaceKey shows the key that seals a workspace's resource secrets,
// and lets workspace admins rotate it (administrators may also import
// one). The key itself never reaches the browser; only its fingerprint.
import { useEffect, useState } from "react";
import { KeyRound, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Facts } from "../../components/workspace";
import type { Workspace } from "../workspaces/shared";
import "./connections.css";

type KeyStatus = {
  fingerprint: string;
  createdAt: string;
  rotatedAt: string | null;
  rotatedBy: string;
  values: number;
  resources: number;
  canRotate: boolean;
  canImport: boolean;
};

export default function WorkspaceKey({ workspace }: { workspace: Workspace }) {
  const [status, setStatus] = useState<KeyStatus | null>(null),
    [confirming, setConfirming] = useState(false),
    [imported, setImported] = useState(""),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const path = `/workspaces/${workspace.id}/encryption-key`;
  useEffect(() => {
    setNotice("");
    api<KeyStatus>(path)
      .then((s) => {
        setStatus(s);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [workspace.id]);
  async function rotate() {
    if (!status) return;
    setBusy(true);
    try {
      const next = await api<KeyStatus & { reencrypted: number }>(
        path,
        "POST",
        {
          fingerprint: status.fingerprint,
          ...(imported.trim() ? { key: imported.trim() } : {}),
        },
      );
      setStatus(next);
      setNotice(
        `Key ${imported.trim() ? "imported" : "rotated"}; ${next.reencrypted} sealed value${next.reencrypted === 1 ? "" : "s"} re-encrypted.`,
      );
      setImported("");
      setConfirming(false);
      setError("");
    } catch (e) {
      setError(message(e));
      setConfirming(false);
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel" aria-label="Encryption key">
      <h3>Encryption key</h3>
      <p className="muted small">
        The secrets of this workspace's connection resources are sealed with a
        key of its own, which Core keeps encrypted. Rotating it re-encrypts
        every sealed value, in the trash too, and discards the old key.
      </p>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {status && (
        <Facts
          items={[
            [
              "Fingerprint",
              <code key="f" className="cn-fingerprint">
                {status.fingerprint}
              </code>,
            ],
            ["Created", <Ago key="c" at={status.createdAt} />],
            [
              "Last rotated",
              status.rotatedAt ? (
                <span key="r">
                  <Ago at={status.rotatedAt} /> by {status.rotatedBy}
                </span>
              ) : (
                "Never"
              ),
            ],
            [
              "Protects",
              `${status.values} sealed value${status.values === 1 ? "" : "s"} in ${status.resources} resource${status.resources === 1 ? "" : "s"}`,
            ],
          ]}
        />
      )}
      {status?.canRotate && (
        <div className="form-actions">
          <button onClick={() => setConfirming(true)}>
            <RefreshCw size={16} />
            Rotate key
          </button>
        </div>
      )}
      {confirming && status && (
        <Modal
          title="Rotate the workspace key?"
          onClose={() => setConfirming(false)}
        >
          <p>
            Every sealed value of this workspace is re-encrypted with a new key
            in one step, and the old key ({status.fingerprint}) is discarded.
            Runs already started keep working; saves made at the same moment are
            asked to save again.
          </p>
          {status.canImport && (
            <Field
              label="Import a key instead (optional)"
              hint="64 hexadecimal characters, to match another installation. Leave empty to generate one."
            >
              <input
                value={imported}
                autoComplete="off"
                spellCheck={false}
                pattern="[0-9a-fA-F]{64}"
                onChange={(e) => setImported(e.target.value)}
              />
            </Field>
          )}
          <div className="form-actions">
            <button onClick={() => setConfirming(false)}>Cancel</button>
            <button
              className="primary"
              disabled={busy}
              onClick={() => void rotate()}
            >
              <KeyRound size={16} />
              {imported.trim() ? "Import key" : "Rotate key"}
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}
