// Parts the AI pages share: the one-time notice about Flows, and the dialog that takes a provider key (never shown
// again once saved).
import { useState, type FormEvent, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { pageHash } from "../../lib/workspaces";
import type { FlowsNoticeInfo } from "./model";
import "./ai.css";

// FlowsNotice is shown once to administrators of an instance whose
// workspaces have AI Credentials: Flows' cloud calls now follow the AI
// policy, and one action keeps them working as before.
export function FlowsNotice({
  onDone,
  notice,
}: {
  onDone: () => void;
  notice?: FlowsNoticeInfo;
}) {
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
        or enable providers one by one. Either way, each Flow's author needs the
        Use AI right (ai.use).
      </p>
      {notice && notice.flows.length > 0 && (
        <>
          <p>Flows using AI Credentials:</p>
          <ul className="ai-notice-list">
            {notice.flows.map((f) => (
              <li key={f.id}>
                {f.name}
                {f.savedBy && <span className="muted"> ({f.savedBy})</span>}
                {f.httpRequest && (
                  <span className="help-text">
                    {" "}
                    Uses an AI Credential in an HTTP Request or other generic
                    node, which is refused: use an AI node instead.
                  </span>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
      {notice && notice.people.length > 0 && (
        <p>
          Without Use AI now:{" "}
          {notice.people.map((p, i) => (
            <span key={p.id}>
              {i > 0 && ", "}
              <a href={pageHash("Identity & access") + "?tab=access"}>
                {p.username}
              </a>
            </span>
          ))}
          . Grant it in Identity and Access, or their Flows stop.
        </p>
      )}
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
          Follow the AI Policy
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
