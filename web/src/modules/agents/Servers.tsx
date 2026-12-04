import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Server, RefreshCw, Pencil } from "lucide-react";
import { every } from "../environments/Environments";
import { SSHHostDialog } from "./SSHHost";
import AgentOptionsDialog from "./AgentOptionsDialog";
import SSHServers from "../files/SSHServers";
import { Ago } from "../../components/workspace";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { poll } from "../../lib/poll";
import { serves, useEdition } from "../../lib/edition";
type Host = {
  id: string;
  name: string;
  tags: string[];
  online: boolean;
  revoked: boolean;
  lastSeen: string;
  certificateExpires: string;
  kind: "docker" | "kubernetes";
  mode: "standard" | "async";
  checkinSeconds: number;
  snapshotAt: string | null;
  asleep: boolean;
  transport: "" | "mtls" | "tls" | "proxy" | "local" | "plain";
  // approved is false while the server waits for an administrator; its
  // key's tags are pendingTags until then.
  approved: boolean;
  pendingTags: string[];
  fingerprint: string;
  recovery: boolean;
  requireMtls: boolean;
  mtlsSeen: string | null;
  // What the agent trusts for Core's certificate, and its latest report
  // that it cannot verify it (cleared once it reaches Core again).
  trustMode?: "" | "pinned" | "both" | "public";
  trustProblem?: { issuer: string; at: string } | null;
};
// trustModes describes what an agent trusts for Core's certificate.
const trustModes = {
  pinned: "Core's own authority only",
  both: "Core's own authority and the system's",
  public: "The system's authorities",
};
// transports describes how a server's last request reached Core.
const transports = {
  mtls: "Mutual TLS",
  tls: "TLS (update the agent for mutual TLS)",
  proxy: "HTTPS to a reverse proxy",
  local: "This machine",
  plain: "Plain HTTP (not encrypted)",
};
type Key = {
  id: string;
  name: string;
  tags: string[];
  expiresAt: string;
  maxUses: number;
  uses: number;
  revoked: boolean;
  autoApprove: boolean;
  serverName: string;
  uptime: boolean;
};
const tags = (value: FormDataEntryValue | null) =>
  String(value || "")
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);
export default function Servers({
  admin,
  onChanged,
  onSelect,
  onCluster,
  onSSHServer,
}: {
  admin: boolean;
  onChanged: () => void;
  onSelect: (id: string) => void;
  onCluster: (id: string) => void;
  // Opens an SSH Server's Files page.
  onSSHServer: (id: string) => void;
}) {
  // SSH certificates come from step-ca, which a standalone app may leave
  // out (docs/EDITIONS.md).
  const edition = useEdition(),
    sshCertificates = serves(edition, "stepca");
  const [hosts, setHosts] = useState<Host[]>([]),
    [notice, setNotice] = useState(""),
    [keys, setKeys] = useState<Key[]>([]),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(true),
    [busy, setBusy] = useState(false),
    [filter, setFilter] = useState(""),
    [create, setCreate] = useState(false),
    [secret, setSecret] = useState(""),
    [edit, setEdit] = useState<Host | null>(null),
    [approve, setApprove] = useState<Host | null>(null),
    [ssh, setSSH] = useState<Host | null>(null),
    [agentOptions, setAgentOptions] = useState<Host | null>(null),
    [revoke, setRevoke] = useState<{
      id: string;
      name: string;
      kind: "server" | "key";
    } | null>(null);
  async function refresh() {
    try {
      const [h, k] = await Promise.all([
        api<Host[]>("/agents"),
        admin ? api<Key[]>("/agent-keys") : Promise.resolve([]),
      ]);
      setHosts(h);
      setKeys(k);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void refresh();
    return poll(refresh, 15000);
  }, [admin]);
  async function createKey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      const result = await api<{ key: string }>("/agent-keys", "POST", {
        name: f.get("name"),
        tags: tags(f.get("tags")),
        days: Number(f.get("days")),
        maxUses: Number(f.get("maxUses")),
        serverName: String(f.get("serverName") || "").trim(),
        autoApprove: f.get("autoApprove") === "on",
        uptime: f.get("uptime") === "on",
      });
      setSecret(result.key);
      setCreate(false);
      await refresh();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!edit) return;
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api("/agents/" + edit.id, "PUT", {
        name: f.get("name"),
        tags: tags(f.get("tags")),
        requireMtls: f.get("requireMtls") === "on",
      });
      setEdit(null);
      await refresh();
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function confirmApprove(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!approve) return;
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api(`/agents/${approve.id}/approve`, "POST", {
        fingerprint: String(f.get("fingerprint") || "").trim(),
      });
      setApprove(null);
      await refresh();
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function wake(h: Host) {
    try {
      const r = await api<{ next: string }>(`/agents/${h.id}/wake`, "POST");
      setNotice(
        `${h.name} will stay connected after its next check-in, expected by ${new Date(r.next).toLocaleTimeString()}.`,
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function confirmRevoke() {
    if (!revoke) return;
    setBusy(true);
    setError("");
    try {
      await api(
        revoke.kind === "server"
          ? "/agents/" + revoke.id + "/revoke"
          : "/agent-keys/" + revoke.id,
        revoke.kind === "server" ? "POST" : "DELETE",
      );
      setRevoke(null);
      await refresh();
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const visible = hosts.filter((h) =>
    (h.name + " " + h.tags.join(" "))
      .toLowerCase()
      .includes(filter.toLowerCase()),
  );
  return (
    <>
      <SectionTitle
        eyebrow="MULTI-SERVER MANAGEMENT"
        title="Your Server Fleet"
        description="Connect Linux hosts through an outbound agent. Manage their containers and Stacks from this workspace."
        action={
          <div className="button-row">
            <button onClick={refresh} aria-label="Refresh Servers">
              <RefreshCw size={16} />
            </button>
            {admin && (
              <button
                className="primary"
                onClick={() => {
                  setError("");
                  setCreate(true);
                }}
              >
                <Plus size={16} />
                Create Onboarding Key
              </button>
            )}
          </div>
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <div className="fleet-summary">
        <div>
          <strong>
            {loading ? "—" : hosts.filter((h) => h.online).length}
          </strong>
          <span>Online</span>
        </div>
        <div>
          <strong>
            {loading
              ? "—"
              : hosts.filter((h) => !h.online && !h.revoked).length}
          </strong>
          <span>Offline</span>
        </div>
        <div>
          <strong>
            {loading ? "—" : hosts.filter((h) => h.revoked).length}
          </strong>
          <span>Revoked</span>
        </div>
        <p>
          Agents connect over HTTPS. No inbound port is needed on your Servers.
        </p>
      </div>
      <Field label="Find a Server" hint="Search Server names or tags.">
        <input
          type="search"
          placeholder="production, toronto…"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
      </Field>
      {loading ? (
        <LoadingPlaceholder label="Loading Servers…" kind="cards" />
      ) : hosts.length === 0 ? (
        <Empty
          title="Connect Your First Server"
          action={
            admin ? (
              <button
                type="button"
                onClick={() => {
                  setError("");
                  setCreate(true);
                }}
              >
                Create Onboarding Key
              </button>
            ) : undefined
          }
        >
          Use Add Environment to get a one-line install command for a Linux
          Server, or create an onboarding key and install the agent yourself.
          Enrolled Servers appear here automatically.
        </Empty>
      ) : visible.length === 0 ? (
        <Empty
          title="No Matching Servers"
          action={
            <button type="button" onClick={() => setFilter("")}>
              Clear Filters
            </button>
          }
        >
          Try another name or tag.
        </Empty>
      ) : (
        <div className="card-grid">
          {visible.map((h) => (
            <article className="environment-card" key={h.id}>
              <div className="card-body">
                <div className="card-top">
                  <span className="tile-icon">
                    <Server size={21} />
                  </span>
                  <Badge
                    tone={
                      h.online
                        ? "good"
                        : h.revoked || h.trustProblem
                          ? "bad"
                          : "neutral"
                    }
                  >
                    {h.revoked
                      ? "Revoked"
                      : !h.approved
                        ? "Waiting for approval"
                        : !h.online
                          ? h.trustProblem
                            ? "Can't verify Core"
                            : "Offline"
                          : h.mode === "async" && h.asleep
                            ? "Asleep"
                            : "Online"}
                  </Badge>
                </div>
                <h3>{h.name}</h3>
                <div className="tags">
                  {h.tags.map((tag, i) => (
                    <span key={i}>{tag}</span>
                  ))}
                </div>
                <dl className="fleet-details">
                  <dt>Runs</dt>
                  <dd>
                    {h.kind === "kubernetes"
                      ? "In a Kubernetes cluster"
                      : "Docker host"}
                  </dd>
                  <dt>Connection</dt>
                  <dd>
                    {h.mode === "async"
                      ? `Async, checks in every ${every(h.checkinSeconds)}`
                      : "Standard, always connected"}
                  </dd>
                  {h.mode === "async" && (
                    <>
                      <dt>Last snapshot</dt>
                      <dd>
                        {h.snapshotAt
                          ? new Date(h.snapshotAt).toLocaleString()
                          : "None yet"}
                      </dd>
                    </>
                  )}
                  <dt>Last connected</dt>
                  <dd>{new Date(h.lastSeen).toLocaleString()}</dd>
                  <dt>Certificate expires</dt>
                  <dd>{new Date(h.certificateExpires).toLocaleDateString()}</dd>
                  {h.transport && (
                    <>
                      <dt>Reaches Core over</dt>
                      <dd>
                        {transports[h.transport]}
                        {h.requireMtls && " · mutual TLS required"}
                      </dd>
                    </>
                  )}
                  {h.trustMode && (
                    <>
                      <dt>Trusts for Core</dt>
                      <dd>{trustModes[h.trustMode]}</dd>
                    </>
                  )}
                  {h.trustProblem && (
                    <>
                      <dt>Agent can&rsquo;t verify Core&rsquo;s certificate</dt>
                      <dd>
                        Core&rsquo;s certificate is issued by{" "}
                        {h.trustProblem.issuer}, which this agent does not trust
                        (reported <Ago at={h.trustProblem.at} />
                        ). Settings → Security → Agent Trust says how to fix it.
                      </dd>
                    </>
                  )}
                  {!h.approved && (
                    <>
                      <dt>Waiting for approval</dt>
                      <dd>
                        Only read requests reach it until an administrator
                        approves it
                        {h.pendingTags.length > 0 &&
                          `; then it gets the tags ${h.pendingTags.join(", ")}`}
                        .
                      </dd>
                    </>
                  )}
                </dl>
              </div>
              <div className="card-bottom card-actions">
                {!h.approved && !h.revoked && admin && (
                  <button
                    className="primary"
                    onClick={() => {
                      setError("");
                      setApprove(h);
                    }}
                  >
                    Approve
                  </button>
                )}
                <button
                  onClick={() =>
                    h.kind === "kubernetes" ? onCluster(h.id) : onSelect(h.id)
                  }
                >
                  {h.kind === "kubernetes" ? "View Cluster" : "View Containers"}
                </button>
                {admin && (
                  <>
                    <button
                      className="icon-button"
                      title="Edit Server"
                      aria-label={"Edit Server " + h.name}
                      onClick={() => {
                        setError("");
                        setEdit(h);
                      }}
                    >
                      <Pencil size={16} />
                    </button>
                    {!h.revoked && !h.recovery && (
                      <button onClick={() => setAgentOptions(h)}>
                        Change Agent Options
                      </button>
                    )}
                    {!h.revoked &&
                      h.kind !== "kubernetes" &&
                      sshCertificates && (
                        <button onClick={() => setSSH(h)}>
                          SSH Certificates
                        </button>
                      )}
                    {h.mode === "async" && h.asleep && !h.revoked && (
                      <button onClick={() => void wake(h)}>Wake</button>
                    )}
                    {!h.revoked && (
                      <button
                        onClick={() => {
                          setError("");
                          setRevoke({ id: h.id, name: h.name, kind: "server" });
                        }}
                      >
                        Revoke
                      </button>
                    )}
                  </>
                )}
              </div>
            </article>
          ))}
        </div>
      )}
      {ssh && <SSHHostDialog server={ssh} onClose={() => setSSH(null)} />}
      {agentOptions && (
        <AgentOptionsDialog
          server={agentOptions.id}
          serverName={agentOptions.name}
          onClose={() => {
            setAgentOptions(null);
            void refresh();
          }}
        />
      )}
      {/* SSH Servers belong to Files, which a standalone app may leave
          out (docs/EDITIONS.md). */}
      {admin && serves(edition, "files") && (
        <SSHServers
          servers={hosts
            .filter((h) => h.kind !== "kubernetes" && !h.revoked)
            .map((h) => ({ id: h.id, name: h.name }))}
          onOpen={onSSHServer}
        />
      )}
      {admin && (
        <section className="fleet-keys">
          <h2>Onboarding Keys</h2>
          <p className="muted">
            Reusable keys enrol new hosts with default tags. Revoking a key
            leaves existing Servers connected.
          </p>
          {loading ? (
            <LoadingPlaceholder label="Loading onboarding keys…" rows={2} />
          ) : keys.length === 0 ? (
            <p>No onboarding keys yet.</p>
          ) : (
            <div className="card-grid">
              {keys.map((k) => (
                <article className="environment-card" key={k.id}>
                  <div className="card-top">
                    <h3>{k.name}</h3>
                    <Badge>
                      {k.revoked
                        ? "Revoked"
                        : new Date(k.expiresAt) <= new Date()
                          ? "Expired"
                          : k.maxUses > 0 && k.uses >= k.maxUses
                            ? "Exhausted"
                            : "Active"}
                    </Badge>
                  </div>
                  <p>
                    {k.uses} enrolments
                    {k.maxUses ? " / " + k.maxUses : " · unlimited uses"}
                  </p>
                  <p>Expires {new Date(k.expiresAt).toLocaleString()}</p>
                  <p>
                    {k.serverName ? `Only for ${k.serverName}. ` : ""}
                    {k.autoApprove
                      ? "Servers get work at once."
                      : "Servers wait for approval."}
                    {k.uptime ? " Uptime vantage points." : ""}
                  </p>
                  <div className="tags">
                    {k.tags.map((t, i) => (
                      <span key={i}>{t}</span>
                    ))}
                  </div>
                  {!k.revoked && (
                    <button
                      onClick={() => {
                        setError("");
                        setRevoke({ id: k.id, name: k.name, kind: "key" });
                      }}
                    >
                      Revoke Key
                    </button>
                  )}
                </article>
              ))}
            </div>
          )}
        </section>
      )}
      {create && (
        <Modal
          title="Create Onboarding Key"
          onClose={() => !busy && setCreate(false)}
        >
          <form onSubmit={createKey}>
            <ErrorBox error={error} />
            <Field label="Key name">
              <input
                name="name"
                required
                maxLength={80}
                placeholder="Production hosts"
              />
            </Field>
            <Field
              label="Default tags"
              hint="Separate tags with commas; copied to every new Server."
            >
              <input name="tags" placeholder="production, toronto" />
            </Field>
            <Field label="Expires in days">
              <input
                name="days"
                type="number"
                min={1}
                max={365}
                defaultValue={7}
                required
              />
            </Field>
            <Field
              label="Maximum enrolments"
              hint="Use 0 for unlimited enrolments until expiry or revocation."
            >
              <input
                name="maxUses"
                type="number"
                min={0}
                defaultValue={1}
                required
              />
            </Field>
            <Field
              label="Server name"
              hint="Optional: the key then enrols only a Server with this name, once."
            >
              <input name="serverName" maxLength={80} placeholder="web-01" />
            </Field>
            <label className="checkbox">
              <input type="checkbox" name="autoApprove" />
              Give new Servers work and tags at once, without approval
            </label>
            <label className="checkbox">
              <input type="checkbox" name="uptime" />
              Make new Servers uptime vantage points (they also need the agent
              started with -uptime)
            </label>
            <div className="form-actions">
              <button
                type="button"
                onClick={() => setCreate(false)}
                disabled={busy}
              >
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                {busy ? "Creating…" : "Create Key"}
              </button>
            </div>
          </form>
        </Modal>
      )}
      {secret && (
        <Modal title="Save Your Onboarding Key" onClose={() => setSecret("")}>
          <p>
            This key is shown once. Store it securely and place it in{" "}
            <code>/etc/wemanageit/enrollment.key</code> on each host, readable
            only by the agent service user.
          </p>
          <Field label="Onboarding key">
            <textarea readOnly rows={2} value={secret} spellCheck={false} />
          </Field>
          <p>
            Install the Linux agent using <code>docs/AGENT-SETUP.md</code> in
            the repository, then start it with your Core HTTPS address. The host
            needs Docker Engine and the Compose plugin.
          </p>
          <p>
            After enrolment, the agent uses its own certificate. Keep its
            identity file across restarts.
          </p>
          <p>
            For intermittent or outbound-only links, add{" "}
            <code>-async -checkin 5m</code>: the Server checks in with a
            snapshot and connects live only when there is work. To manage a
            Kubernetes cluster through an agent, apply{" "}
            <code>deploy/kubernetes-agent.yaml</code> with this key instead.
          </p>
          <button className="primary" onClick={() => setSecret("")}>
            I Saved the Key
          </button>
        </Modal>
      )}
      {edit && (
        <Modal title="Edit Server" onClose={() => !busy && setEdit(null)}>
          <form onSubmit={save}>
            <ErrorBox error={error} />
            <Field label="Server name">
              <input
                name="name"
                defaultValue={edit.name}
                required
                maxLength={80}
              />
            </Field>
            <Field label="Tags" hint="Separate tags with commas.">
              <input name="tags" defaultValue={edit.tags.join(", ")} />
            </Field>
            <label className="checkbox">
              <input
                type="checkbox"
                name="requireMtls"
                defaultChecked={edit.requireMtls}
              />
              Require mutual TLS once the Server has used it
              {edit.mtlsSeen ? "" : " (not seen yet)"}
            </label>
            <div className="form-actions">
              <button
                type="button"
                onClick={() => setEdit(null)}
                disabled={busy}
              >
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                Save Server
              </button>
            </div>
          </form>
        </Modal>
      )}
      {approve && (
        <Modal
          title={"Approve " + approve.name + "?"}
          onClose={() => !busy && setApprove(null)}
        >
          <form onSubmit={confirmApprove}>
            <ErrorBox error={error} />
            <p>
              Check that this is the machine you installed: the agent printed
              its identity fingerprint when it enrolled (in its log, or on the
              console of a recovery system). Core has{" "}
              <code>{approve.fingerprint.slice(0, 8)}…</code> on record.
              {approve.recovery &&
                " Recovery Servers are sent restore secrets, so the fingerprint is required."}
            </p>
            <Field
              label="Fingerprint the Server shows"
              hint="At least the first 8 characters."
            >
              <input
                name="fingerprint"
                required={approve.recovery}
                minLength={8}
                spellCheck={false}
                autoComplete="off"
              />
            </Field>
            <div className="form-actions">
              <button
                type="button"
                onClick={() => setApprove(null)}
                disabled={busy}
              >
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                Approve Server
              </button>
            </div>
          </form>
        </Modal>
      )}
      {revoke && (
        <Modal
          title={"Revoke " + revoke.name + "?"}
          onClose={() => !busy && setRevoke(null)}
        >
          <ErrorBox error={error} />
          <p>
            {revoke.kind === "server"
              ? "This disconnects the Server and cancels its active agent requests. Existing workloads keep running. Reconnecting requires a new enrolment; this cannot be undone."
              : "This key will no longer enrol new Servers. Servers already enrolled keep their own identities and stay connected."}
          </p>
          <div className="form-actions">
            <button disabled={busy} onClick={() => setRevoke(null)}>
              Cancel
            </button>
            <button className="danger" disabled={busy} onClick={confirmRevoke}>
              Revoke {revoke.kind === "server" ? "Server" : "Key"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
