// A Server's page in WeRecoverIt (lib/edition backupServers): one page
// about the Server's protection. Its backups, recovery points, the
// policies that back it up, the agent's backup options and its connection,
// instead of the metrics, resource use and facts other editions show.
import { useEffect, useState } from "react";
import { Pencil } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Badge, ErrorBox } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Tabs,
  bytes,
  type Crumb,
} from "../../components/workspace";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { poll } from "../../lib/poll";
import { JobDialog } from "../jobs/Executions";
import { RestoreDialog } from "../backups/Repositories";
import AgentOptionsDialog from "./AgentOptionsDialog";
import { optionById } from "./agentOptions";
import { every } from "../environments/Environments";
import {
  canBackUpNow,
  connectionBadge,
  transports,
  trustModes,
  type Host,
} from "./ServerCard";
import { EditServerDialog, RevokeServerDialog } from "./ServerDialogs";
import {
  backupBadges,
  enabledPolicies,
  lastRunText,
  nextText,
  policyText,
  type ServerBackupDetail,
  type ServerPoint,
  type ServerRunResult,
} from "./serverBackup";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// The agent options backups use, in the order the page lists them.
const backupOptions = ["backups", "machine-backups", "backup-commands"];

const runTones: Record<string, string> = {
  succeeded: "good",
  partial: "warn",
  failed: "bad",
  interrupted: "bad",
  cancelled: "bad",
};
const runLabels: Record<string, string> = {
  succeeded: "Succeeded",
  partial: "Partly Failed",
  failed: "Failed",
  interrupted: "Interrupted",
  cancelled: "Cancelled",
  running: "Running",
};

export type RecoverServerActions = {
  onBackUp: () => void;
  onEdit: () => void;
  onRevoke: () => void;
  onAgentOptions: () => void;
  onJob: (id: string) => void;
  onRestore: (point: ServerPoint) => void;
  // onBackups opens the Backups page on a tab: policies or repositories.
  onBackups: (tab: "policies" | "repositories") => void;
};

// RecoverServerView is the page itself, from what it shows.
export function RecoverServerView({
  name,
  crumbs,
  host,
  backup,
  admin,
  busy = false,
  actions,
}: {
  name: string;
  crumbs: Crumb[];
  host: Host | null;
  backup: ServerBackupDetail | null;
  admin: boolean;
  busy?: boolean;
  actions: RecoverServerActions;
}) {
  const [tone, label] = host ? connectionBadge(host) : ["neutral", "Unknown"];
  const last = backup?.lastRun;
  const failed =
    backup &&
    last &&
    (backup.status === "failed" || backup.status === "partial")
      ? last
      : null;
  const enabled = backup ? enabledPolicies(backup) : [];
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={crumbs}
        title={name}
        meta={
          <>
            <Badge tone={tone}>{label}</Badge>{" "}
            {backup && host?.approved && !host.revoked && (
              <>
                <Badge tone={backupBadges[backup.status][0]}>
                  {backupBadges[backup.status][1]}
                </Badge>{" "}
              </>
            )}
            {host && (
              <>
                {host.tags.length ? host.tags.join(" · ") + " · " : ""}
                {host.mode === "async" ? "Async" : "Standard"} connection
                {" · "}
                <Ago at={host.lastSeen} prefix="last connected " />
                {" · certificate expires "}
                {formatDate(host.certificateExpires)}
              </>
            )}
          </>
        }
        actions={
          admin &&
          host && (
            <>
              {canBackUpNow(host, backup ?? undefined) && (
                <button
                  type="button"
                  className="primary"
                  disabled={busy}
                  onClick={actions.onBackUp}
                >
                  {busy ? "Queuing…" : "Back Up Now"}
                </button>
              )}
              <button
                type="button"
                className="icon-button"
                title="Edit Server"
                aria-label={"Edit Server " + name}
                onClick={actions.onEdit}
              >
                <Pencil size={16} />
              </button>
              {!host.revoked && (
                <button type="button" onClick={actions.onRevoke}>
                  Revoke
                </button>
              )}
            </>
          )
        }
      />
      <Tabs
        label={`${name} sections`}
        tabs={[{ id: "overview", label: "Overview" }]}
        active="overview"
        onChange={() => {}}
      >
        <Panel title="Backup Summary">
          {!admin ? (
            <p className="panel-text">
              An administrator sees this Server&rsquo;s backups here.
            </p>
          ) : !backup ? (
            <LoadingPlaceholder label="Loading backups…" rows={2} />
          ) : (
            <>
              <MetricStrip
                label={`${name} backups`}
                items={[
                  {
                    label: "Last Backup",
                    value: last
                      ? (runLabels[last.status] ?? last.status)
                      : "None",
                    detail: last ? lastRunText(last) : "Not backed up yet",
                  },
                  {
                    label: "Last Success",
                    value: backup.lastSuccess ? (
                      <Ago at={backup.lastSuccess} />
                    ) : (
                      "Never"
                    ),
                  },
                  {
                    label: "Next Backup",
                    value: nextText(backup, !!host?.online),
                  },
                  {
                    label: "Recovery Points",
                    value: backup.recoveryPoints,
                  },
                ]}
              />
              {!enabled.length && (
                <p className="panel-text">
                  No policy covers this Server. Add it to a policy on the
                  Backups page.
                </p>
              )}
              {failed && (
                <div className="inline-error" role="alert">
                  <strong>
                    {failed.status === "partial"
                      ? "The Last Backup Partly Failed"
                      : "The Last Backup Failed"}
                  </strong>
                  <p>
                    {failed.policy}
                    {failed.error ? ": " + failed.error : ""}. Fix the cause,
                    then run Back Up Now.
                  </p>
                  <div className="button-row">
                    {failed.jobId && (
                      <button
                        type="button"
                        onClick={() => actions.onJob(failed.jobId)}
                      >
                        View Failure
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => actions.onBackups("repositories")}
                    >
                      Open Repository
                    </button>
                  </div>
                </div>
              )}
            </>
          )}
        </Panel>
        {admin && backup && (
          <div className="workspace-columns">
            <Panel title="Recovery Points" flush>
              {backup.points.length === 0 ? (
                <p className="panel-note">No recovery points yet.</p>
              ) : (
                <div
                  className="table-scroll"
                  tabIndex={0}
                  aria-label="Recovery points"
                >
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Taken</th>
                        <th scope="col">Policy</th>
                        <th scope="col">Repository</th>
                        <th scope="col">Size</th>
                        <th scope="col">
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {backup.points.map((p) => (
                        <tr key={p.id}>
                          <td>{formatDateTime(p.time)}</td>
                          <td>{p.policy}</td>
                          <td>{p.repository}</td>
                          <td>{bytes(p.bytes)}</td>
                          <td>
                            {p.repositoryId && (
                              <button
                                type="button"
                                onClick={() => actions.onRestore(p)}
                              >
                                Restore
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Panel>
            <Panel
              title="Policies Covering This Server"
              action={
                <button
                  type="button"
                  onClick={() => actions.onBackups("policies")}
                >
                  Add to a Policy
                </button>
              }
            >
              {backup.policies.length === 0 ? (
                <p className="panel-text">No policy backs up this Server.</p>
              ) : (
                <ul className="context-links">
                  {backup.policies.map((p) => (
                    <li key={p.id}>
                      <strong>{p.name}</strong>
                      {!p.enabled ? (
                        <Badge>Disabled</Badge>
                      ) : (
                        p.lastRun && (
                          <Badge tone={runTones[p.lastRun.status] ?? "neutral"}>
                            {runLabels[p.lastRun.status] ?? p.lastRun.status}
                          </Badge>
                        )
                      )}
                      <span>{policyText(p)}</span>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
          </div>
        )}
        {host && (
          <div className="workspace-columns">
            <Panel
              title="Agent Options"
              action={
                admin &&
                !host.revoked &&
                !host.recovery && (
                  <button type="button" onClick={actions.onAgentOptions}>
                    Change Agent Options
                  </button>
                )
              }
            >
              <HelpTip doc="agents" className="panel-text">
                What this Server&rsquo;s agent may do for backups. They are
                switched on from the Server; Change Agent Options writes the
                command.
              </HelpTip>
              <ul className="agent-options" aria-label="Backup agent options">
                {backupOptions.map((id) => {
                  const o = optionById(id)!;
                  const on = host.options ? host.options.includes(id) : null;
                  return (
                    <li key={id}>
                      <label>
                        <input type="checkbox" checked={!!on} disabled />
                        <span className="agent-option-text">
                          <strong>{o.name}</strong>
                          <HelpTip as="small" doc="agents">
                            {o.about}
                          </HelpTip>
                        </span>
                        <span className="agent-option-tags">
                          <Badge tone={on ? "good" : "neutral"}>
                            {on === null ? "Unknown" : on ? "On" : "Off"}
                          </Badge>
                        </span>
                      </label>
                    </li>
                  );
                })}
              </ul>
            </Panel>
            <Panel title="Connection and Trust">
              <Facts
                items={[
                  [
                    "Connection",
                    host.mode === "async"
                      ? `Async, checks in every ${every(host.checkinSeconds)}`
                      : "Standard, always connected",
                  ],
                  [
                    "Reaches Core over",
                    host.transport
                      ? transports[host.transport] +
                        (host.requireMtls ? " · mutual TLS required" : "")
                      : undefined,
                  ],
                  [
                    "Trusts for Core",
                    host.trustMode ? trustModes[host.trustMode] : undefined,
                  ],
                ]}
              />
              {host.trustProblem ? (
                <div className="inline-error" role="alert">
                  <strong>
                    Agent Can&rsquo;t Verify Core&rsquo;s Certificate
                  </strong>
                  <p>
                    Core&rsquo;s certificate is issued by{" "}
                    {host.trustProblem.issuer}, which this agent does not trust
                    (reported <Ago at={host.trustProblem.at} />
                    ). Settings → Security → Agent Trust says how to fix it.
                  </p>
                </div>
              ) : (
                <p className="panel-text">No trust problems.</p>
              )}
              {!host.approved && (
                <p className="panel-text">
                  Waiting for approval: only read requests reach it until an
                  administrator approves it on the Servers page.
                </p>
              )}
            </Panel>
          </div>
        )}
      </Tabs>
    </div>
  );
}

// RecoverServer loads a Server's agent and backups and keeps them fresh.
export default function RecoverServer({
  environment,
  environments,
  admin,
  refreshSeconds,
  crumbs,
  onBackups,
  onChanged,
}: {
  environment: Environment;
  // environments are the Servers a recovery point can be restored to.
  environments: Environment[];
  admin: boolean;
  refreshSeconds: number;
  crumbs: Crumb[];
  onBackups: (tab: "policies" | "repositories") => void;
  onChanged: () => void;
}) {
  const id = environment.id;
  const [host, setHost] = useState<Host | null>(null),
    [backup, setBackup] = useState<ServerBackupDetail | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [job, setJob] = useState(""),
    [edit, setEdit] = useState(false),
    [revoke, setRevoke] = useState(false),
    [agentOptions, setAgentOptions] = useState(false),
    [restore, setRestore] = useState<ServerPoint | null>(null);
  async function load() {
    try {
      const [list, b] = await Promise.all([
        api<Host[]>("/agents"),
        admin
          ? api<ServerBackupDetail>(`/backup-servers/${id}`)
          : Promise.resolve(null),
      ]);
      setHost(list.find((h) => h.id === id) ?? null);
      setBackup(b);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return poll(load, Math.max(refreshSeconds, 15) * 1000);
  }, [id, admin, refreshSeconds]);
  async function backUp() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const r = await api<ServerRunResult>(`/backup-servers/${id}/run`, "POST");
      setNotice(
        `${r.jobs.length} backup${r.jobs.length === 1 ? "" : "s"} queued` +
          (r.running.length
            ? `; already running: ${r.running.join(", ")}.`
            : ". Executions shows their progress."),
      );
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <RecoverServerView
        name={host?.name ?? environment.name}
        crumbs={crumbs}
        host={host}
        backup={backup}
        admin={admin}
        busy={busy}
        actions={{
          onBackUp: () => void backUp(),
          onEdit: () => setEdit(true),
          onRevoke: () => setRevoke(true),
          onAgentOptions: () => setAgentOptions(true),
          onJob: setJob,
          onRestore: setRestore,
          onBackups,
        }}
      />
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {edit && host && (
        <EditServerDialog
          server={host}
          onClose={() => setEdit(false)}
          onSaved={() => {
            setEdit(false);
            void load();
            onChanged();
          }}
        />
      )}
      {revoke && host && (
        <RevokeServerDialog
          server={host}
          onClose={() => setRevoke(false)}
          onRevoked={() => {
            setRevoke(false);
            void load();
            onChanged();
          }}
        />
      )}
      {agentOptions && host && (
        <AgentOptionsDialog
          server={host.id}
          serverName={host.name}
          onClose={() => {
            setAgentOptions(false);
            void load();
          }}
        />
      )}
      {restore && (
        <RestoreDialog
          repository={{ id: restore.repositoryId, name: restore.repository }}
          servers={environments}
          snapshot={restore.snapshot}
          host={restore.host}
          paths={restore.paths}
          onClose={() => setRestore(null)}
          onQueued={(j) => {
            setRestore(null);
            setJob(j);
          }}
        />
      )}
    </>
  );
}
