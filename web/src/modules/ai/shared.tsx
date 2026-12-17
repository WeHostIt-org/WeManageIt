// Parts the AI pages share: the kill switch's notice, the one-time notice
// about Flows, and the dialog that takes a provider key (never shown
// again once saved).
import { useState, type FormEvent, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import "./ai.css";

export function KillSwitchNotice({
  on,
  by,
  reason,
}: {
  on: boolean;
  by: string;
  reason: string;
}) {
  if (!on) return null;
  return (
    <p className="notice" role="note">
      <strong>Kill switch on.</strong> Every AI call and all AI access over MCP
      are stopped{by ? ` (turned on by ${by})` : ""}
      {reason ? `: ${reason}` : ""}. An administrator turns it off in AI Policy.
    </p>
  );
}

// FlowsNotice is shown once to administrators of an instance whose
// workspaces have AI Credentials: Flows' cloud calls now follow the AI
// policy, and one action keeps them working as before.
export function FlowsNotice({ onDone }: { onDone: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function choose(mode: "credentials" | "policy") {
    setBusy(true);
    try {
      await api("/ai/policy/flows", "POST", { mode });
      setError("");
      onDone();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="notice ai-flows-notice" role="note">
      <p>
        <strong>Flows now follow the AI policy.</strong> AI nodes that call a
        cloud provider through a workspace Credential are refused until that
        provider is enabled here. Keep them working as before with one action,
        or enable providers one by one.
      </p>
      <ErrorBox error={error} />
      <div className="toolbar">
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => void choose("credentials")}
        >
          Keep Flow Credentials Working
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => void choose("policy")}
        >
          Follow The AI Policy
        </button>
      </div>
    </div>
  );
}

// KeyDialog takes a key for a provider and saves it with save. The key
// is never shown again: lists show only that one exists.
export function KeyDialog({
  title,
  provider,
  onSave,
  onClose,
  children,
}: {
  title: string;
  provider: string;
  onSave: (key: string) => Promise<void>;
  onClose: () => void;
  children?: ReactNode;
}) {
  const [key, setKey] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await onSave(key.trim());
      setKey("");
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={(e) => void submit(e)}>
        <HelpTip doc="ai" section="Keys">
          The key is sealed as soon as it is saved, works only with this
          provider's current address, and is never shown again, to you or to
          anyone else.
        </HelpTip>
        {children}
        <Field label={`${provider} Key`} required>
          <input
            type="password"
            autoComplete="off"
            spellCheck={false}
            value={key}
            minLength={8}
            maxLength={4096}
            required
            onChange={(e) => setKey(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || key.trim().length < 8}
          >
            Save Key
          </button>
        </div>
      </form>
    </Modal>
  );
}
