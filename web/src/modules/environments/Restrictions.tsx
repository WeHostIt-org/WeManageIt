import { useState, type FormEvent } from "react";
import { api, message, type Environment, type Security } from "../../lib/api";
import { Modal, ErrorBox } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";

// The restrictions, in the order they are shown, with what each refuses.
export const restrictions: [keyof Security, string, string][] = [
  [
    "denyBindMounts",
    "Bind mounts",
    "Host paths mounted into containers. Named volumes stay allowed.",
  ],
  ["denyPrivileged", "Privileged containers", "Full access to the host."],
  [
    "denyHostNamespaces",
    "Host namespaces",
    "The host's network, process, IPC, UTS and user namespaces.",
  ],
  ["denyDevices", "Host devices", "Device mappings, device rules and GPUs."],
  [
    "denyCapabilities",
    "Added capabilities",
    "Extra kernel capabilities, security options such as unconfined profiles, and sysctls.",
  ],
  [
    "denyTerminals",
    "Terminals and commands",
    "Container and Server terminals, and one-off commands.",
  ],
  [
    "denyHostShells",
    "Host shells",
    "Shells through the agent on the Server. Teleport terminals stay allowed.",
  ],
  [
    "denyTeleport",
    "Teleport terminals",
    "Server terminals opened through Teleport.",
  ],
];

// restrictionSummary names the restrictions that are on, or "" when none are.
export function restrictionSummary(s: Security | undefined) {
  if (!s) return "";
  const on = restrictions.filter(([k]) => s[k]).map(([, label]) => label);
  return on.length ? on.join(", ") : "";
}

// SecurityRestrictions edits what an environment refuses to run, for
// everyone including administrators.
export function SecurityRestrictions({
  environment,
  onClose,
  onSaved,
}: {
  environment: Environment;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState<Security>({ ...environment.security }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(`/environments/${environment.id}/security`, "PUT", form);
      onSaved();
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={"Security restrictions · " + environment.name}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <p className="muted">
          Refused on this environment for everyone, administrators included.
          Existing containers keep running; replacing one that breaks a
          restriction is refused.
        </p>
        <HelpTip doc="environments" className="muted">
          This covers container edits, Compose Stacks, Git deployments, resource
          syncs, Procedures and moves. Changes are recorded in Activity.
        </HelpTip>
        <fieldset className="restriction-list">
          <legend>Refuse</legend>
          {restrictions.map(([key, label, hint]) => (
            <label className="check" key={key}>
              <input
                type="checkbox"
                checked={!!form[key]}
                onChange={(e) => setForm({ ...form, [key]: e.target.checked })}
              />
              <span>
                {label}
                <HelpTip as="small" doc="environments">
                  {hint}
                </HelpTip>
              </span>
            </label>
          ))}
        </fieldset>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Restrictions
          </button>
        </div>
      </form>
    </Modal>
  );
}
