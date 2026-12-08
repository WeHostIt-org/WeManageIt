import { useEffect, useRef, useState, type FormEvent } from "react";
import { Check, Copy } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { useFormErrors } from "../../lib/formErrors";
import { AgentOptionList } from "./AgentOptionList";
import { agentOptions, available } from "./agentOptions";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// installOptions are the options a new Server can start with.
const installOptions = agentOptions.filter((o) => o.install);

type Install = {
  command: string;
  expiresAt: string;
  pinnedAuthority?: boolean;
};
type Host = { id: string; name: string; online: boolean };

// AgentInstall generates the one-line command that installs and enrols an
// agent on a Linux server, then waits for that server to connect.
export default function AgentInstall({
  onClose,
  onSaved,
  onGenerated,
}: {
  onClose: () => void;
  onSaved: () => void;
  // onGenerated runs once the command is shown, which happens only once.
  onGenerated?: () => void;
}) {
  const [method, setMethod] = useState<"systemd" | "docker">("systemd"),
    [install, setInstall] = useState<Install | null>(null),
    [connected, setConnected] = useState<Host | null>(null),
    [copied, setCopied] = useState(false),
    [busy, setBusy] = useState(false),
    // New installs restrict Docker unless unticked (Security 18); nothing
    // else is on by default.
    [ticked, setTicked] = useState<Set<string>>(
      () => new Set(["docker-restricted"]),
    );
  // Errors from Core show under the field they name.
  const errs = useFormErrors({
      name: ["name", "server name"],
      tags: ["tag", "tags"],
      hours: ["hours", "valid for"],
    }),
    error = errs.error,
    setError = errs.setForm;
  // Servers enrolled before the command was made; a new one is ours.
  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!install || connected) return;
    const check = async () => {
      try {
        const hosts = await api<Host[]>("/agents");
        const added = hosts.find((h) => !known.current?.has(h.id));
        if (added) {
          setConnected(added);
          onSaved();
        }
      } catch {
        // Keep waiting; the next check may succeed.
      }
    };
    return poll(check, 3000);
  }, [install, connected]);
  async function generate(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      known.current = new Set((await api<Host[]>("/agents")).map((h) => h.id));
      setInstall(
        await api<Install>("/agents/install", "POST", {
          name: String(f.get("name") ?? "").trim(),
          tags: String(f.get("tags") ?? "")
            .split(",")
            .map((t) => t.trim())
            .filter(Boolean),
          core: window.location.origin,
          method,
          hours: Number(f.get("hours")),
          ...Object.fromEntries(
            installOptions.map((o) => [
              o.install!,
              ticked.has(o.id) && available(o, method),
            ]),
          ),
        }),
      );
      onGenerated?.();
    } catch (e) {
      errs.fail(e);
    } finally {
      setBusy(false);
    }
  }
  async function copy() {
    if (!install) return;
    try {
      await navigator.clipboard.writeText(install.command);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setError("Copy failed; select the command and copy it yourself.");
    }
  }
  if (install)
    return (
      <div className="agent-install">
        <ErrorBox error={error} />
        <p>
          Run this on the Linux Server as a user who can use sudo.{" "}
          <HelpTip as="span" doc="agents">
            It installs the agent{" "}
            {method === "docker"
              ? "as a Docker container"
              : "as a system service"}
            , enrols it and connects it here.
          </HelpTip>
        </p>
        <Field
          label="Install command"
          keepHint
          hint={`Contains a single-use onboarding key, valid until ${formatDateTime(install.expiresAt)}. It is shown once.`}
        >
          <textarea
            readOnly
            rows={5}
            spellCheck={false}
            className="actions-arguments"
            value={install.command}
            onFocus={(e) => e.currentTarget.select()}
          />
        </Field>
        <div className="button-row">
          <button type="button" onClick={() => void copy()}>
            {copied ? <Check size={16} /> : <Copy size={16} />}
            {copied ? "Copied" : "Copy Command"}
          </button>
        </div>
        {install.pinnedAuthority && (
          <HelpTip doc="agents" className="muted">
            Core uses its own certificate authority, so the command first
            fetches it and checks its fingerprint.
          </HelpTip>
        )}
        {method === "docker" && (
          <HelpTip doc="agents" className="muted">
            If the agent image's registry is private, run{" "}
            <code>docker login</code> for it on the Server first.
          </HelpTip>
        )}
        <p role="status" className={connected ? "notice" : "muted"}>
          {connected
            ? `${connected.name} is connected. It appears in Servers and the environment list.`
            : "Waiting for the Server to connect…"}
        </p>
        <div className="form-actions">
          <button
            type="button"
            className={connected ? "primary" : undefined}
            onClick={onClose}
          >
            {connected ? "Done" : "Close"}
          </button>
        </div>
      </div>
    );
  return (
    <form ref={errs.formRef} onSubmit={generate}>
      <ErrorBox error={error} stay />
      <HelpTip doc="agents">
        Generate a command to paste on a Linux Server. It installs the agent,
        enrols the Server and adds it here as an environment.
      </HelpTip>
      <Field
        label="Server name"
        keepHint
        {...errs.field("name")}
        hint="Optional; defaults to the Server's hostname. Names must be unique."
      >
        <input name="name" placeholder="production-toronto-01" maxLength={80} />
      </Field>
      <Field
        label="Tags"
        hint="Separate tags with commas."
        {...errs.field("tags")}
      >
        <input name="tags" placeholder="production, toronto" />
      </Field>
      <fieldset className="terminal-choice">
        <legend>Install as</legend>
        <label>
          <input
            type="radio"
            checked={method === "systemd"}
            onChange={() => setMethod("systemd")}
          />
          System service (systemd)
        </label>
        <label>
          <input
            type="radio"
            checked={method === "docker"}
            onChange={() => setMethod("docker")}
          />
          Docker container
        </label>
      </fieldset>
      <section
        className="agent-options-section"
        aria-labelledby="agent-allow-title"
      >
        <h3 id="agent-allow-title">What Should This Server Allow?</h3>
        <HelpTip doc="agents" className="muted small">
          These are set on the Server, not from {currentEdition().product}:
          change them later with Change Agent Options on the Server.
        </HelpTip>
        <AgentOptionList
          ticked={ticked}
          onChange={setTicked}
          current={null}
          method={method}
          onboarding
          options={installOptions}
          label="What should this Server allow"
        />
        {ticked.has("builds") && ticked.has("docker-restricted") && (
          <small className="context-problem">
            Image builds are refused while Docker is restricted; untick Restrict
            Docker for a build server.
          </small>
        )}
      </section>{" "}
      <Field label="Command valid for" {...errs.field("hours")}>
        <select name="hours" defaultValue={24}>
          <option value={1}>1 hour</option>
          <option value={24}>24 hours</option>
          <option value={168}>7 days</option>
        </select>
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose} disabled={busy}>
          Cancel
        </button>
        <button className="primary" disabled={busy}>
          {busy ? "Generating…" : "Generate Install Command"}
        </button>
      </div>
    </form>
  );
}
