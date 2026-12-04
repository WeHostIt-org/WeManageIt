// A Server's card on the Servers page, and the parts of the onboarding key
// dialogs that differ by edition. WeRecoverIt (lib/edition backupServers)
// shows each Server's backups instead of what runs on it; every other
// edition shows the usual card.
import { Pencil, Server } from "lucide-react";
import { every } from "../environments/Environments";
import { Ago } from "../../components/workspace";
import { Badge, Field } from "../../components/ui";
import {
  BackupFacts,
  backupBadges,
  enabledPolicies,
  type ServerBackup,
} from "./serverBackup";

export type Host = {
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
  // The agent's options as it reports them (null from agents that do not).
  options?: string[] | null;
};
// trustModes describes what an agent trusts for Core's certificate.
export const trustModes = {
  pinned: "Core's own authority only",
  both: "Core's own authority and the system's",
  public: "The system's authorities",
};
// transports describes how a server's last request reached Core.
export const transports = {
  mtls: "Mutual TLS",
  tls: "TLS (update the agent for mutual TLS)",
  proxy: "HTTPS to a reverse proxy",
  local: "This machine",
  plain: "Plain HTTP (not encrypted)",
};

// connectionBadge is a Server's connection state and its tone.
export function connectionBadge(h: Host): [string, string] {
  return [
    h.online ? "good" : h.revoked || h.trustProblem ? "bad" : "neutral",
    h.revoked
      ? "Revoked"
      : !h.approved
        ? "Waiting for approval"
        : !h.online
          ? h.trustProblem
            ? "Can't verify Core"
            : "Offline"
          : h.mode === "async" && h.asleep
            ? "Asleep"
            : "Online",
  ];
}

// canBackUpNow reports whether Back Up Now is offered for a Server: online,
// approved, and backed up by an enabled policy.
export const canBackUpNow = (h: Host, b: ServerBackup | undefined) =>
  h.online && h.approved && !h.revoked && !!b && enabledPolicies(b).length > 0;

// canWake reports whether Wake is offered: async Servers that are asleep
// or offline.
export const canWake = (h: Host) =>
  h.mode === "async" && (h.asleep || !h.online) && !h.revoked;

export type CardActions = {
  onApprove: () => void;
  onOpen: () => void;
  onEdit: () => void;
  onAgentOptions: () => void;
  onSSH: () => void;
  onWake: () => void;
  onRevoke: () => void;
  onBackUp: () => void;
  onFailure: (job: string) => void;
};

export function ServerCard({
  h,
  admin,
  reduced,
  backup,
  sshCertificates,
  busy = false,
  actions,
}: {
  h: Host;
  admin: boolean;
  // reduced is WeRecoverIt's card (lib/edition backupServers).
  reduced: boolean;
  backup?: ServerBackup;
  sshCertificates: boolean;
  busy?: boolean;
  actions: CardActions;
}) {
  const [tone, label] = connectionBadge(h);
  const failedRun =
    backup &&
    (backup.status === "failed" || backup.status === "partial") &&
    backup.lastRun?.jobId
      ? backup.lastRun.jobId
      : "";
  return (
    <article className="environment-card">
      <div className="card-body">
        <div className="card-top">
          <span className="tile-icon">
            <Server size={21} />
          </span>
          {reduced ? (
            <div className="button-row card-badges">
              <Badge tone={tone}>{label}</Badge>
              {backup && h.approved && !h.revoked && (
                <Badge tone={backupBadges[backup.status][0]}>
                  {backupBadges[backup.status][1]}
                </Badge>
              )}
            </div>
          ) : (
            <Badge tone={tone}>{label}</Badge>
          )}
        </div>
        <h3>
          {reduced ? (
            <button type="button" className="row-link" onClick={actions.onOpen}>
              {h.name}
            </button>
          ) : (
            h.name
          )}
        </h3>
        <div className="tags">
          {h.tags.map((tag, i) => (
            <span key={i}>{tag}</span>
          ))}
        </div>
        <dl className="fleet-details">
          {!reduced && (
            <>
              <dt>Runs</dt>
              <dd>
                {h.kind === "kubernetes"
                  ? "In a Kubernetes cluster"
                  : "Docker host"}
              </dd>
            </>
          )}
          <dt>Connection</dt>
          <dd>
            {h.mode === "async"
              ? `Async, checks in every ${every(h.checkinSeconds)}`
              : "Standard, always connected"}
          </dd>
          {!reduced && h.mode === "async" && (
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
                Core&rsquo;s certificate is issued by {h.trustProblem.issuer},
                which this agent does not trust (reported{" "}
                <Ago at={h.trustProblem.at} />
                ). Settings → Security → Agent Trust says how to fix it.
              </dd>
            </>
          )}
          {!h.approved && (
            <>
              <dt>Waiting for approval</dt>
              <dd>
                Only read requests reach it until an administrator approves it
                {h.pendingTags.length > 0 &&
                  `; then it gets the tags ${h.pendingTags.join(", ")}`}
                .
              </dd>
            </>
          )}
        </dl>
        {reduced && admin && !h.revoked && (
          <BackupFacts
            backup={backup}
            online={h.online}
            approved={h.approved}
          />
        )}
      </div>
      <div className="card-bottom card-actions">
        {!h.approved && !h.revoked && admin && (
          <button className="primary" onClick={actions.onApprove}>
            Approve
          </button>
        )}
        {reduced && admin && canBackUpNow(h, backup) && (
          <button
            className="primary"
            disabled={busy}
            onClick={actions.onBackUp}
          >
            {busy ? "Queuing…" : "Back Up Now"}
          </button>
        )}
        {reduced && admin && failedRun && (
          <button onClick={() => actions.onFailure(failedRun)}>
            View Failure
          </button>
        )}
        {!reduced && (
          <button onClick={actions.onOpen}>
            {h.kind === "kubernetes" ? "View Cluster" : "View Containers"}
          </button>
        )}
        {admin && (
          <>
            <button
              className="icon-button"
              title="Edit Server"
              aria-label={"Edit Server " + h.name}
              onClick={actions.onEdit}
            >
              <Pencil size={16} />
            </button>
            {!h.revoked && !h.recovery && (
              <button onClick={actions.onAgentOptions}>
                Change Agent Options
              </button>
            )}
            {!h.revoked && h.kind !== "kubernetes" && sshCertificates && (
              <button onClick={actions.onSSH}>SSH Certificates</button>
            )}
            {(reduced
              ? canWake(h)
              : h.mode === "async" && h.asleep && !h.revoked) && (
              <button onClick={actions.onWake}>Wake</button>
            )}
            {!h.revoked && <button onClick={actions.onRevoke}>Revoke</button>}
          </>
        )}
      </div>
    </article>
  );
}

// KeyOptions are the create key dialog's checkboxes. WeRecoverIt leaves out
// uptime vantage points, which only WeMonitorIt and the full edition use.
export function KeyOptions({ reduced }: { reduced: boolean }) {
  return (
    <>
      <label className="checkbox">
        <input type="checkbox" name="autoApprove" />
        Give new Servers work and tags at once, without approval
      </label>
      {!reduced && (
        <label className="checkbox">
          <input type="checkbox" name="uptime" />
          Make new Servers uptime vantage points (they also need the agent
          started with -uptime)
        </label>
      )}
    </>
  );
}

// SavedKeyHelp is how to install the agent with a new key. WeRecoverIt's
// says how to turn on backups instead of Docker and Kubernetes.
export function SavedKeyHelp({
  reduced,
  core,
}: {
  reduced: boolean;
  // core is Core's HTTPS address, for the example command.
  core: string;
}) {
  if (!reduced)
    return (
      <>
        <p>
          Install the Linux agent using <code>docs/AGENT-SETUP.md</code> in the
          repository, then start it with your Core HTTPS address. The host needs
          Docker Engine and the Compose plugin.
        </p>
        <p>
          After enrolment, the agent uses its own certificate. Keep its identity
          file across restarts.
        </p>
        <p>
          For intermittent or outbound-only links, add{" "}
          <code>-async -checkin 5m</code>: the Server checks in with a snapshot
          and connects live only when there is work. To manage a Kubernetes
          cluster through an agent, apply{" "}
          <code>deploy/kubernetes-agent.yaml</code> with this key instead.
        </p>
      </>
    );
  return (
    <>
      <p>
        Install the Linux agent, then start it with your Core HTTPS address and
        the backup flag:
      </p>
      <Field label="Start Command">
        <textarea
          readOnly
          rows={2}
          value={`wemanageit-agent -core ${core} -backups`}
          spellCheck={false}
        />
      </Field>
      <p className="muted">
        <code>-backups</code> lets the agent run backups and restores. Add{" "}
        <code>-machine-backups</code> as well if you want machine images.
        Without these flags the Server enrols but cannot be backed up.
      </p>
      <p>
        After enrolment, the agent uses its own certificate. Keep its identity
        file across restarts.
      </p>
      <p className="muted">
        For intermittent or outbound-only links, add{" "}
        <code>-async -checkin 5m</code>: the Server checks in on a timer and
        connects live only when there is work, such as a scheduled backup.
      </p>
    </>
  );
}
