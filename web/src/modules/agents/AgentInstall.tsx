import { useEffect, useRef, useState, type FormEvent } from "react";
import { Check, Copy } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";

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
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    // New installs restrict Docker unless unticked (Security 18).
    [restricted, setRestricted] = useState(true),
    [builds, setBuilds] = useState(false);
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
    const timer = setInterval(check, 3000);
    return () => clearInterval(timer);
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
          hostManagement: f.get("hostManagement") === "on",
          backups: f.get("backups") === "on",
          builds,
          dockerRestricted: restricted,
          uptime: f.get("uptime") === "on",
          terminal: method === "systemd" && f.get("terminal") === "on",
          osUpdates: method === "systemd" && f.get("osUpdates") === "on",
          sshCertificates:
            method === "systemd" && f.get("sshCertificates") === "on",
        }),
      );
      onGenerated?.();
    } catch (e) {
      setError(message(e));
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
          Run this on the Linux Server as a user who can use sudo. It installs
          the agent{" "}
          {method === "docker"
            ? "as a Docker container"
            : "as a system service"}
          , enrols it and connects it here. No inbound port is needed.
        </p>
        <Field
          label="Install command"
          hint={`Contains a single-use onboarding key, valid until ${new Date(install.expiresAt).toLocaleString()}. It is shown once.`}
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
          <p className="muted">
            Core uses its own certificate authority, so the command first
            fetches it and checks its fingerprint. Everything after that,
            including the agent&rsquo;s connection, is verified against it.
          </p>
        )}
        {method === "docker" && (
          <p className="muted">
            If the agent image's registry is private, run{" "}
            <code>docker login</code> for it on the Server first.
          </p>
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
    <form onSubmit={generate}>
      <ErrorBox error={error} />
      <p>
        Generate a command to paste on a Linux Server. It installs the agent,
        enrols the Server and adds it here as an environment.
      </p>
      <Field
        label="Server name"
        hint="Optional; defaults to the Server's hostname. Names must be unique."
      >
        <input name="name" placeholder="production-toronto-01" maxLength={80} />
      </Field>
      <Field label="Tags" hint="Separate tags with commas.">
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
      <fieldset className="registry-scope">
        <legend>Allow</legend>
        <label className="check">
          <input type="checkbox" name="hostManagement" />
          <span>
            <strong>Host management</strong> · browse the host filesystem, disks
            and package inventory (read-only)
          </span>
        </label>
        <label className="check">
          <input type="checkbox" name="backups" />
          <span>
            <strong>Backups</strong> · backup policies with restic
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={builds}
            onChange={(e) => setBuilds(e.target.checked)}
          />
          <span>
            <strong>Image builds</strong> · build images on this Server
            {builds && restricted && (
              <small className="context-problem">
                Refused while Docker is restricted; untick Restrict Docker for a
                build server.
              </small>
            )}
          </span>
        </label>
        <label className="check">
          <input type="checkbox" name="uptime" />
          <span>
            <strong>Run uptime checks</strong> · this Server checks Status
            monitors too and confirms outages before anyone is told
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            name="terminal"
            disabled={method === "docker"}
          />
          <span>
            <strong>Host terminal</strong> · administrators open shells on the
            Server
            {method === "docker" && (
              <small className="context-problem">
                Needs the system service.
              </small>
            )}
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            name="osUpdates"
            disabled={method === "docker"}
          />
          <span>
            <strong>OS updates</strong> · reviewed remediation runs upgrade
            packages and restart services (includes host management)
            {method === "docker" && (
              <small className="context-problem">
                Needs the system service.
              </small>
            )}
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            name="sshCertificates"
            disabled={method === "docker"}
          />
          <span>
            <strong>SSH certificates</strong> · sshd trusts the short-lived
            certificates of SSH Login terminals (step-ca add-on)
            {method === "docker" && (
              <small className="context-problem">
                Needs the system service.
              </small>
            )}
          </span>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={restricted}
            onChange={(e) => setRestricted(e.target.checked)}
          />
          <span>
            <strong>Restrict Docker</strong> · refuse privileged containers,
            host paths and host namespaces, Docker plugins and image builds from
            Core (<code>--docker-restricted</code>, the default). Untick to
            allow them (<code>--no-docker-restricted</code>); needed for
            containers such as Traefik that mount the Docker socket, and for
            image builds on this Server.
          </span>
        </label>
      </fieldset>
      <Field label="Command valid for">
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
