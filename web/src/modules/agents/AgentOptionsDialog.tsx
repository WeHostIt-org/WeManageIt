import { useEffect, useMemo, useRef, useState } from "react";
import { Check, Copy } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { AgentOptionList } from "./AgentOptionList";
import {
  agentOptions,
  available,
  optionById,
  withImplied,
} from "./agentOptions";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";

// Server is a server as GET /api/agents lists it, with what the agent
// reports about its options (null from agents that do not report them).
type Server = {
  id: string;
  name: string;
  online: boolean;
  revoked: boolean;
  recovery?: boolean;
  kind: string;
  method?: "systemd" | "docker" | "kubernetes" | "windows" | "unknown";
  options?: string[] | null;
  // dockerRestricted is reported by agents from before they reported
  // their options too.
  dockerRestricted?: boolean | null;
};
type OptionsCommand = {
  method: string;
  command: string;
  flags: string[];
  unavailable: string[];
  pinnedAuthority: boolean;
};

const known = new Set(agentOptions.map((o) => o.id));

// AgentOptionsDialog writes the command that changes a server's agent
// options, to run on the server: WeManageIt cannot switch them on itself.
// server is the server's ID or, when only its name is known, its name;
// need are options to tick from the start (the ones a refusal asked for).
export default function AgentOptionsDialog({
  server,
  serverName,
  need = [],
  onClose,
}: {
  server?: string;
  serverName?: string;
  need?: string[];
  onClose: () => void;
}) {
  const [servers, setServers] = useState<Server[] | null>(null),
    [chosen, setChosen] = useState(""),
    [ticked, setTicked] = useState<Set<string>>(new Set()),
    [result, setResult] = useState<OptionsCommand | null>(null),
    [error, setError] = useState(""),
    [copied, setCopied] = useState(false),
    [reported, setReported] = useState<Server | null>(null),
    [jumpPorts, setJumpPorts] = useState(""),
    [jumpNetworks, setJumpNetworks] = useState(""),
    [echoPort, setEchoPort] = useState("");
  useEffect(() => {
    api<Server[]>("/agents")
      .then((list) => {
        const usable = list.filter((s) => !s.revoked && !s.recovery);
        setServers(usable);
        const match =
          usable.find((s) => s.id === server) ??
          usable.find((s) => s.name === (serverName || server));
        if (match) setChosen(match.id);
      })
      .catch((e) => setError(message(e)));
  }, [server, serverName]);
  const host = servers?.find((s) => s.id === chosen) ?? null;
  const method = host?.method ?? "unknown";
  const current = useMemo(
    () =>
      host?.options ? new Set(host.options.filter((o) => known.has(o))) : null,
    [host],
  );
  // The list starts from what the agent runs with, plus what was asked for.
  useEffect(() => {
    if (!host) return;
    const start = [...(current ?? []), ...need];
    if (!current && host.dockerRestricted) start.push("docker-restricted");
    setTicked(withImplied(start));
    setReported(null);
  }, [host?.id]);
  const wanted = useMemo(
    () =>
      agentOptions
        .filter((o) => ticked.has(o.id) && available(o, method))
        .map((o) => o.id),
    [ticked, method],
  );
  const unchanged =
    !!current &&
    agentOptions.every(
      (o) => !available(o, method) || current.has(o.id) === ticked.has(o.id),
    );
  // Core writes the command; it changes nothing on the server.
  const request = useRef(0);
  useEffect(() => {
    if (!host) return;
    const id = ++request.current;
    const timer = setTimeout(() => {
      api<OptionsCommand>(`/agents/${host.id}/options-command`, "POST", {
        options: wanted,
        core: window.location.origin,
        jumpPorts: wanted.includes("jump") ? jumpPorts : "",
        jumpNetworks: wanted.includes("jump") ? jumpNetworks : "",
        networkEchoPort: wanted.includes("network-probes")
          ? Number(echoPort) || 0
          : 0,
      })
        .then((r) => {
          if (id !== request.current) return;
          setResult(r);
          setError("");
        })
        .catch((e) => id === request.current && setError(message(e)));
    }, 400);
    return () => clearTimeout(timer);
  }, [host?.id, wanted.join(","), jumpPorts, jumpNetworks, echoPort]);
  // Wait for the agent to come back reporting the options asked for.
  const done =
    !!reported?.online &&
    !!reported.options &&
    agentOptions.every(
      (o) =>
        !available(o, method) ||
        reported.options!.includes(o.id) === ticked.has(o.id),
    );
  useEffect(() => {
    if (!host || !current || unchanged || done) return;
    return poll(() => {
      api<Server[]>("/agents")
        .then((list) => setReported(list.find((s) => s.id === host.id) ?? null))
        .catch(() => {});
    }, 3000);
  }, [host?.id, unchanged, done, wanted.join(",")]);
  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setError("Copy failed; select the command and copy it yourself.");
    }
  }
  const name = host?.name ?? serverName ?? "this Server";
  const compose =
    result && method === "docker"
      ? result.flags.map((f) => "      - " + f).join("\n")
      : "";
  const text = method === "docker" ? compose : (result?.command ?? "");
  return (
    <Modal title={`Change Agent Options · ${name}`} onClose={onClose} medium>
      <div className="agent-options-dialog">
        <p>
          Tick what this Server should allow, then run the command on it.{" "}
          <HelpTip as="span" doc="agents">
            {currentEdition().product} cannot switch these on itself, so a
            compromised account cannot give itself more access.
          </HelpTip>
        </p>
        <ErrorBox error={error} />
        {servers && !host && (
          <Field label="Server">
            <select value={chosen} onChange={(e) => setChosen(e.target.value)}>
              <option value="">Choose a Server…</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {host && (
          <>
            {!current && (
              <p className="notice" role="note">
                {name}&rsquo;s agent does not say which options it runs with (it
                is older than this version of {currentEdition().product}). Tick
                everything it should keep: options left unticked are turned off.
              </p>
            )}
            <AgentOptionList
              ticked={ticked}
              onChange={setTicked}
              current={current}
              method={method}
            />
            {wanted.includes("jump") && (
              <div className="agent-jump-fields">
                <Field
                  label="Jump Ports"
                  hint="Ports Remote Access may reach through this Server, separated by commas. Empty allows SSH on port 22 only."
                >
                  <input
                    value={jumpPorts}
                    onChange={(e) => setJumpPorts(e.target.value)}
                    placeholder="22"
                    inputMode="numeric"
                    spellCheck={false}
                    autoComplete="off"
                  />
                </Field>
                <Field
                  label="Jump Networks"
                  hint="Networks or addresses jumps may reach, such as 10.20.0.0/16, separated by commas. Empty allows private addresses only; name a network to reach public addresses. This Server itself, link-local and cloud metadata addresses are always refused."
                >
                  <input
                    value={jumpNetworks}
                    onChange={(e) => setJumpNetworks(e.target.value)}
                    placeholder="10.20.0.0/16"
                    spellCheck={false}
                    autoComplete="off"
                  />
                </Field>
                <p className="help-text">
                  The agent does not report its jump ports and networks, so
                  enter them again whenever you change this Server&rsquo;s
                  options.
                </p>
              </div>
            )}
            {wanted.includes("network-probes") && (
              <div className="agent-jump-fields">
                <Field
                  label="Network Echo Port"
                  hint="UDP port on which this Server answers the signed echoes of its Network Quality groups. Only UDP links need it; empty keeps the port it has, or does not listen."
                >
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    value={echoPort}
                    onChange={(e) => setEchoPort(e.target.value)}
                    placeholder="8621"
                    autoComplete="off"
                  />
                </Field>
              </div>
            )}
            <HelpTip doc="agents" className="muted small">
              Other settings, such as stack directories, checkouts and
              Core&rsquo;s certificate authority, are kept as they are.
            </HelpTip>
            {method === "docker" ? (
              <>
                <p>
                  {name}&rsquo;s agent runs in a Docker container, so the
                  install command&rsquo;s option change does not apply. As root
                  on {name}, edit{" "}
                  <code>/opt/wemanageit-agent/compose.yaml</code>: under{" "}
                  <code>command</code>, keep the <code>-core</code>,{" "}
                  <code>-name</code> and <code>-ca</code> lines and replace the
                  others with these, then run{" "}
                  <code>
                    docker compose -f /opt/wemanageit-agent/compose.yaml up -d
                  </code>
                  .
                </p>
                {wanted.includes("host-root") && (
                  <p className="muted small">
                    Host Management also needs <code>- /:/host:ro</code> under{" "}
                    <code>volumes</code>.
                  </p>
                )}
                {wanted.includes("backups") && (
                  <p className="muted small">
                    Backups also need{" "}
                    <code>
                      - /var/lib/docker/volumes:/var/lib/docker/volumes:ro
                    </code>{" "}
                    under <code>volumes</code>.
                  </p>
                )}
              </>
            ) : method === "kubernetes" ? (
              <p>
                {name}&rsquo;s agent runs in Kubernetes. Set these flags in the
                agent Deployment&rsquo;s <code>args</code>:{" "}
                <code>{result?.flags.join(" ") || "none"}</code>.
              </p>
            ) : (
              <p>
                Run on {name} as root.
                {method === "unknown" &&
                  ` ${currentEdition().product} cannot tell how this agent was installed: this is for the system service from the install command. Otherwise, start the agent with ${result?.flags.join(" ") || "no options"}.`}
              </p>
            )}
            {method !== "kubernetes" && (
              <Field
                helpDoc="agents"
                label={method === "docker" ? "Command Flags" : "Command"}
                hint={
                  result?.pinnedAuthority && method !== "docker"
                    ? "Core uses its own certificate authority, so the command first fetches it and checks its fingerprint."
                    : undefined
                }
              >
                <textarea
                  readOnly
                  rows={method === "docker" ? 6 : 4}
                  spellCheck={false}
                  className="actions-arguments"
                  value={text}
                  onFocus={(e) => e.currentTarget.select()}
                />
              </Field>
            )}
            {method === "windows" && (
              <p className="muted small">
                Run it in PowerShell, opened with Run as administrator.
              </p>
            )}
            {method !== "kubernetes" && (
              <div className="button-row">
                <button
                  type="button"
                  disabled={!text}
                  onClick={() => void copy(text)}
                >
                  {copied ? <Check size={16} /> : <Copy size={16} />}
                  {copied
                    ? "Copied"
                    : method === "docker"
                      ? "Copy Flags"
                      : "Copy Command"}
                </button>
              </div>
            )}
            {result && result.unavailable.length > 0 && (
              <p className="muted small">
                {method === "windows"
                  ? "Left out, as Windows does not have them: "
                  : "Left out, as they need the system service: "}
                {result.unavailable
                  .map((id) => optionById(id)?.name ?? id)
                  .join(", ")}
                .
              </p>
            )}
            <p
              role="status"
              className={done ? "success" : "muted agent-options-status"}
            >
              {!current
                ? `${currentEdition().product} cannot confirm the change, as this agent does not report its options; the command says whether the agent restarted.`
                : unchanged
                  ? `These are the options ${name} runs with now.`
                  : done
                    ? `${name} reconnected with the new options.`
                    : `Waiting for ${name} to reconnect with the new options…`}
            </p>
          </>
        )}
        <div className="form-actions">
          <button
            type="button"
            className={done ? "primary" : undefined}
            onClick={onClose}
          >
            {done ? "Done" : "Close"}
          </button>
        </div>
      </div>
    </Modal>
  );
}
