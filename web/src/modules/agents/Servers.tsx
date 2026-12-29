import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { SSHHostDialog } from "./SSHHost";
import AgentOptionsDialog from "./AgentOptionsDialog";
import SSHServers from "../files/SSHServers";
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
import { backupServers, serves, useEdition } from "../../lib/edition";
import { JobDialog } from "../jobs/Executions";
import { KeyOptions, SavedKeyHelp, ServerCard, type Host } from "./ServerCard";
import { EditServerDialog } from "./ServerDialogs";
import {
  failing,
  type ServerBackup,
  type ServerRunResult,
} from "./serverBackup";
import { formatDateTime, formatTime } from "../../lib/datetime";
import { viewEnvironment } from "../environments/open";
import { HelpTip } from "../../components/HelpTip";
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
  onSelect: (id: string, tab?: string) => void;
  onCluster: (id: string) => void;
  // Opens an SSH Server's Files page.
  onSSHServer: (id: string) => void;
}) {
  // SSH certificates come from step-ca, which a standalone app may leave
  // out (docs/EDITIONS.md).
  const edition = useEdition(),
    sshCertificates = serves(edition, "stepca"),
    // WeRecoverIt shows each Server's backups instead of what runs on it
    // (docs/WERECOVERIT.md).
    reduced = backupServers(edition);
  const [backups, setBackups] = useState<Record<string, ServerBackup>>({}),
    [backingUp, setBackingUp] = useState(""),
    [job, setJob] = useState("");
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
      const [h, k, b] = await Promise.all([
        api<Host[]>("/agents"),
        admin ? api<Key[]>("/agent-keys") : Promise.resolve([]),
        reduced && admin
          ? api<ServerBackup[]>("/backup-servers")
          : Promise.resolve([]),
      ]);
      setHosts(h);
      setKeys(k);
      setBackups(Object.fromEntries(b.map((s) => [s.environmentId, s])));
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
  }, [admin, reduced]);
  // backUp is Back Up Now: every enabled policy of the Server.
  async function backUp(h: Host) {
    setBackingUp(h.id);
    setError("");
    setNotice("");
    try {
      const r = await api<ServerRunResult>(
        `/backup-servers/${h.id}/run`,
        "POST",
      );
      setNotice(
        `${h.name}: ${r.jobs.length} backup${r.jobs.length === 1 ? "" : "s"} queued` +
          (r.running.length
            ? `; already running: ${r.running.join(", ")}.`
            : ". Executions shows their progress."),
      );
      await refresh();
    } catch (e) {
      setError(message(e));
    } finally {
      setBackingUp("");
    }
  }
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
        `${h.name} will stay connected after its next check-in, expected by ${formatTime(r.next)}.`,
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
        helpDoc="agents"
        eyebrow="MULTI-SERVER MANAGEMENT"
        title={reduced ? "Your Servers" : "Your Server Fleet"}
        description={
          reduced
            ? "Connect Linux Servers through an outbound agent so they can be backed up and restored."
            : "A Server is a machine with the WeManageIt agent on it, which connects out to WeManageIt. Its containers and Stacks are managed from this workspace."
        }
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
        {reduced && admin && (
          <div>
            <strong>
              {loading
                ? "—"
                : hosts.filter((h) => !h.revoked && failing(backups[h.id]))
                    .length}
            </strong>
            <span>Backup Failing</span>
          </div>
        )}
        <HelpTip doc="agents">
          Agents connect over HTTPS. No inbound port is needed on your Servers.
        </HelpTip>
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
          No Servers have enrolled yet.{" "}
          <HelpTip as="span" doc="agents">
            Use Add Environment to get a one-line install command, or create an
            onboarding key and install the agent yourself.
          </HelpTip>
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
            <ServerCard
              key={h.id}
              h={h}
              admin={admin}
              reduced={reduced}
              backup={backups[h.id]}
              sshCertificates={sshCertificates}
              busy={backingUp === h.id}
              actions={{
                onApprove: () => {
                  setError("");
                  setApprove(h);
                },
                onOpen: () => viewEnvironment(h, onSelect, onCluster),
                onEdit: () => {
                  setError("");
                  setEdit(h);
                },
                onAgentOptions: () => setAgentOptions(h),
                onSSH: () => setSSH(h),
                onWake: () => void wake(h),
                onRevoke: () => {
                  setError("");
                  setRevoke({ id: h.id, name: h.name, kind: "server" });
                },
                onBackUp: () => void backUp(h),
                onFailure: setJob,
              }}
            />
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
          <HelpTip doc="agents" className="muted">
            Reusable keys enrol new hosts with default tags. Revoking a key
            leaves existing Servers connected.
          </HelpTip>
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
                    {k.maxUses
                      ? `${k.uses} of ${k.maxUses} ${k.maxUses === 1 ? "enrolment" : "enrolments"} used`
                      : `${k.uses} ${k.uses === 1 ? "enrolment" : "enrolments"} · unlimited uses`}
                  </p>
                  <p>Expires {formatDateTime(k.expiresAt)}</p>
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
              hint="Comma separated; copied to every new Server."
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
              hint="0 for unlimited, until expiry or revocation."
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
              helpDoc="agents"
              label="Server name"
              hint="Optional: the key then enrols only a Server with this name, once."
            >
              <input name="serverName" maxLength={80} placeholder="web-01" />
            </Field>
            <KeyOptions reduced={reduced} />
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
        <Modal
          closeOnBackdrop={false}
          title="Save Your Onboarding Key"
          onClose={() => setSecret("")}
        >
          <p>
            This key is shown once. Store it securely and place it in{" "}
            <code>/etc/wemanageit/enrollment.key</code> on each{" "}
            {reduced ? "Server" : "host"}, readable only by the agent service
            user.
          </p>
          <Field label="Onboarding key">
            <textarea readOnly rows={2} value={secret} spellCheck={false} />
          </Field>
          <SavedKeyHelp reduced={reduced} core={window.location.origin} />
          <button className="primary" onClick={() => setSecret("")}>
            I Saved the Key
          </button>
        </Modal>
      )}
      {edit && (
        <EditServerDialog
          server={edit}
          onClose={() => setEdit(null)}
          onSaved={() => {
            setEdit(null);
            void refresh();
            onChanged();
          }}
        />
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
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
