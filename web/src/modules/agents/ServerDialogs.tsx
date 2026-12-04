// The Edit Server and Revoke Server dialogs, shared by the Servers list
// and WeRecoverIt's Server page.
import { useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { Host } from "./ServerCard";

const tags = (value: FormDataEntryValue | null) =>
  String(value || "")
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);

export function EditServerDialog({
  server,
  onClose,
  onSaved,
}: {
  server: Host;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api("/agents/" + server.id, "PUT", {
        name: f.get("name"),
        tags: tags(f.get("tags")),
        requireMtls: f.get("requireMtls") === "on",
      });
      onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Edit Server" onClose={() => !busy && onClose()}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Server name">
          <input
            name="name"
            defaultValue={server.name}
            required
            maxLength={80}
          />
        </Field>
        <Field label="Tags" hint="Separate tags with commas.">
          <input name="tags" defaultValue={server.tags.join(", ")} />
        </Field>
        <label className="checkbox">
          <input
            type="checkbox"
            name="requireMtls"
            defaultChecked={server.requireMtls}
          />
          Require mutual TLS once the Server has used it
          {server.mtlsSeen ? "" : " (not seen yet)"}
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Server
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function RevokeServerDialog({
  server,
  onClose,
  onRevoked,
}: {
  server: { id: string; name: string };
  onClose: () => void;
  onRevoked: () => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function revoke() {
    setBusy(true);
    setError("");
    try {
      await api("/agents/" + server.id + "/revoke", "POST");
      onRevoked();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={"Revoke " + server.name + "?"}
      onClose={() => !busy && onClose()}
    >
      <ErrorBox error={error} />
      <p>
        This disconnects the Server and cancels its active agent requests.
        Existing workloads keep running. Reconnecting requires a new enrolment;
        this cannot be undone.
      </p>
      <div className="form-actions">
        <button disabled={busy} onClick={onClose}>
          Cancel
        </button>
        <button className="danger" disabled={busy} onClick={revoke}>
          Revoke Server
        </button>
      </div>
    </Modal>
  );
}
