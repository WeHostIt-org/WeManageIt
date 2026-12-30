// Saved views of the Traffic tab (docs/FIREWALL.md#traffic).
import { useCallback, useEffect, useState } from "react";
import { Bookmark } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { sameQuery, type SavedTrafficView, type TrafficQuery } from "./insight";

type Views = { views: SavedTrafficView[]; canShare: boolean };

function SaveDialog({
  query,
  canShare,
  onClose,
  onSaved,
}: {
  query: TrafficQuery;
  canShare: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(""),
    [shared, setShared] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    setError("");
    try {
      await api("/firewall/traffic/views", "POST", { name, query, shared });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Save View" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <Field label="Name" required>
          <input
            value={name}
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {canShare && (
          <label className="check">
            <input
              type="checkbox"
              checked={shared}
              onChange={(e) => setShared(e.target.checked)}
            />{" "}
            Share With Everyone
            <small className="help-text">
              Each person still sees only the Servers they may read.
            </small>
          </label>
        )}
        <p className="help-text">
          Keeps the period, Server, direction, address, port and process.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !name.trim()}
          >
            {busy ? "Saving…" : "Save View"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function TrafficViews({
  query,
  admin,
  onApply,
}: {
  query: TrafficQuery;
  admin: boolean;
  onApply: (q: TrafficQuery) => void;
}) {
  const [data, setData] = useState<Views | null>(null),
    [saving, setSaving] = useState(false),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setData(await api<Views>("/firewall/traffic/views"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/traffic/views"], load);
  const current = data?.views.find((v) => sameQuery(v.query, query));
  async function remove(v: SavedTrafficView) {
    if (
      !(await confirmAction({
        title: `Delete View “${v.name}”?`,
        body: v.shared
          ? "It disappears for everyone it is shared with."
          : "Only the saved filters are deleted, no traffic records.",
        confirmLabel: "Delete View",
      }))
    )
      return;
    try {
      await api(`/firewall/traffic/views/${v.id}`, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      <div className="toolbar" role="group" aria-label="Saved views">
        {!!data?.views.length && (
          <label className="inline-field">
            View{" "}
            <select
              aria-label="View"
              value={current?.id ?? ""}
              onChange={(e) => {
                const v = data.views.find((x) => x.id === e.target.value);
                if (v) onApply(v.query);
              }}
            >
              <option value="">Not Saved</option>
              {data.views.map((v) => (
                <option key={v.id} value={v.id}>
                  {v.name}
                  {v.shared && (v.mine ? " (shared)" : ` (by ${v.owner})`)}
                </option>
              ))}
            </select>
          </label>
        )}
        {!current && (
          <button
            type="button"
            disabled={!data}
            onClick={() => setSaving(true)}
          >
            <Bookmark size={16} aria-hidden="true" /> Save View
          </button>
        )}
        {current && (current.mine || admin) && (
          <button type="button" onClick={() => void remove(current)}>
            Delete View
          </button>
        )}
      </div>
      {saving && data && (
        <SaveDialog
          query={query}
          canShare={data.canShare}
          onClose={() => setSaving(false)}
          onSaved={() => {
            setSaving(false);
            void load();
          }}
        />
      )}
    </>
  );
}
