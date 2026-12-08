// Each Server's backups, for WeRecoverIt's Servers list and Server page
// (lib/edition backupServers): GET /api/backup-servers rolls a Server's
// backup policies up into one status, its last and next backups, the
// policies that back it up and its recovery points; POST
// /api/backup-servers/{id}/run is Back Up Now.
import { Ago } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";

export type ServerRun = {
  policyId: string;
  policy: string;
  status: string;
  error: string;
  jobId: string;
  startedAt: string;
  finishedAt: string | null;
};

export type ServerSource = {
  name: string;
  kind: string;
  paths?: string[];
  volume?: string;
  container?: string;
  mode?: string;
};

export type ServerPolicy = {
  id: string;
  name: string;
  enabled: boolean;
  sources: ServerSource[];
  schedule: string;
  timezone: string;
  nextRun: string | null;
  retention: Record<string, number | boolean> | null;
  destinations: { repositoryId: string; name: string }[];
  lastRun: ServerRun | null;
  lastSuccess: string | null;
};

export type BackupStatus =
  | "unprotected"
  | "never"
  | "failed"
  | "partial"
  | "running"
  | "overdue"
  | "protected";

export type ServerBackup = {
  environmentId: string;
  server: string;
  status: BackupStatus;
  lastRun: ServerRun | null;
  lastSuccess: string | null;
  nextRun: string | null;
  policies: ServerPolicy[];
  recoveryPoints: number;
  newestPoint: string | null;
  staleHours: number;
};

export type ServerPoint = {
  id: string;
  snapshot: string;
  time: string;
  policyId: string;
  policy: string;
  repositoryId: string;
  repository: string;
  host: string;
  paths: string[];
  bytes: number;
};

export type ServerBackupDetail = ServerBackup & { points: ServerPoint[] };

export type ServerRunResult = { jobs: { id: string }[]; running: string[] };

// The backup badge of each status, beside the connection badge.
export const backupBadges: Record<BackupStatus, [string, string]> = {
  unprotected: ["neutral", "Not Backed Up"],
  never: ["neutral", "Not Backed Up Yet"],
  failed: ["bad", "Backup Failed"],
  partial: ["warn", "Backup Partly Failed"],
  running: ["neutral", "Backing Up"],
  overdue: ["warn", "Backup Overdue"],
  protected: ["good", "Protected"],
};

// failing reports whether a Server's last backup failed, wholly or partly,
// for the fleet summary's Backup Failing count.
export const failing = (b: ServerBackup | undefined) =>
  b?.status === "failed" || b?.status === "partial";

// enabledPolicies are the policies that back a Server up now.
export const enabledPolicies = (b: ServerBackup) =>
  b.policies.filter((p) => p.enabled);

const plural = (n: number, one: string, many = one + "s") =>
  `${n} ${n === 1 ? one : many}`;

export const policyCount = (b: ServerBackup) =>
  plural(enabledPolicies(b).length, "policy", "policies");

const when = (at: string) => formatDateTime(at);

const minutes = (r: ServerRun) =>
  r.finishedAt
    ? Math.max(
        1,
        Math.round(
          (new Date(r.finishedAt).getTime() - new Date(r.startedAt).getTime()) /
            60000,
        ),
      )
    : 0;

// lastRunText says how a run went, in words.
export function lastRunText(r: ServerRun) {
  const at = when(r.finishedAt ?? r.startedAt);
  switch (r.status) {
    case "succeeded":
      return `${at}, succeeded (${minutes(r)} min)`;
    case "running":
      return `Started ${when(r.startedAt)}, running`;
    case "partial":
      return `${at}, partly failed${r.error ? ": " + r.error : ""}`;
    default:
      return `${at}, failed${r.error ? ": " + r.error : ""}`;
  }
}

// nextText is when a Server backs up next: the soonest scheduled run, or
// why there is none.
export function nextText(b: ServerBackup, online: boolean) {
  if (!online) return "Waiting for the Server to connect";
  if (!enabledPolicies(b).length) return "No policy backs it up";
  return b.nextRun ? when(b.nextRun) : "Not scheduled; run it from Back Up Now";
}

// sourceText describes what a source backs up.
export function sourceText(s: ServerSource) {
  switch (s.kind) {
    case "path":
      return "Paths " + (s.paths ?? []).join(", ");
    case "volume":
      return "Volume " + s.volume;
    case "volumes":
      return "Every Docker volume";
    case "command":
      return "Command output";
    case "container":
      return "Container " + s.container;
    case "machine":
      return s.mode === "block" ? "Whole-disk image" : "Machine image";
  }
  return s.kind;
}

const keeps = ["last", "hourly", "daily", "weekly", "monthly", "yearly"];

// retentionText says what a policy keeps, such as "keep 14 daily".
export function retentionText(r: ServerPolicy["retention"]) {
  const kept = keeps
    .filter((k) => typeof r?.[k] === "number" && (r[k] as number) > 0)
    .map((k) => `${r![k]} ${k}`);
  return kept.length ? "keep " + kept.join(", ") : "keep everything";
}

// policyText is a policy's line on a Server's page: what, when, what it
// keeps and where.
export const policyText = (p: ServerPolicy) =>
  [
    p.sources.map(sourceText).join("; "),
    p.schedule ? `${p.schedule} (${p.timezone})` : "manual only",
    retentionText(p.retention),
    p.destinations.map((d) => d.name).join(", "),
  ]
    .filter(Boolean)
    .join(" · ");

// BackupFacts is the backup block of a Server's card: its last backup, the
// last success when that run failed, the next backup, its policies and
// recovery points. A Server no policy covers says so.
export function BackupFacts({
  backup,
  online,
  approved,
}: {
  backup: ServerBackup | undefined;
  online: boolean;
  approved: boolean;
}) {
  return (
    <section className="fleet-backup" aria-label="Backups">
      <h4>Backups</h4>
      {!backup ? (
        <p>Backup state is not available.</p>
      ) : !enabledPolicies(backup).length ? (
        <p>
          {backup.lastSuccess
            ? "No enabled policy backs it up now."
            : "Not backed up yet. No policy covers this Server."}{" "}
          {approved
            ? "Add it to a policy on the Backups page."
            : "After approval, add it to a policy on the Backups page."}
        </p>
      ) : (
        <dl className="fleet-details">
          <dt>Last backup</dt>
          <dd>{backup.lastRun ? lastRunText(backup.lastRun) : "None yet"}</dd>
          {backup.lastRun &&
            backup.lastRun.status !== "succeeded" &&
            backup.lastSuccess && (
              <>
                <dt>Last success</dt>
                <dd>
                  <Ago at={backup.lastSuccess} />
                </dd>
              </>
            )}
          <dt>Next backup</dt>
          <dd>{nextText(backup, online)}</dd>
          <dt>Policies</dt>
          <dd>{policyCount(backup)}</dd>
          {backup.recoveryPoints > 0 && backup.newestPoint && (
            <>
              <dt>Recovery points</dt>
              <dd>
                {backup.recoveryPoints}, newest {when(backup.newestPoint)}
              </dd>
            </>
          )}
        </dl>
      )}
    </section>
  );
}
