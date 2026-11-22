// Scripts on Server hosts (settings.placement "host"), as the server reads
// them in internal/modules/actions/hostsettings.go.

// hostLanguages are the runtimes the agent's Host Scripts run, by the
// interpreter on the host.
export const hostLanguages: Record<string, string> = {
  sh: "POSIX Shell",
  bash: "Bash",
  python: "Python",
  perl: "Perl",
  powershell: "PowerShell",
};

export const hostCapable = (runtime: string) => runtime in hostLanguages;

// hostLabel is the Language option for a runtime on hosts: "Bash (Host)".
export const hostLabel = (runtime: string) =>
  hostLanguages[runtime] ? `${hostLanguages[runtime]} (Host)` : runtime;

export type HostTargets = {
  servers?: string[];
  tags?: string[];
  fleets?: string[];
};

export type HostSettings = {
  runAs?: string;
  timeoutSeconds?: number;
  targets?: HostTargets;
  approvers?: string[];
  allowStarterApproval?: boolean;
};

export const hostDefaultRunAs = "root";
export const hostDefaultTimeout = 600;
export const hostMaxTimeout = 86400;

// HostTarget is a Server a host script would run on, or skip with the
// reason (POST /api/actions/host-targets).
export type HostTarget = { id: string; name: string; reason?: string };
// hidden counts matched Servers the caller may not manage, not listed.
export type HostTargetsPreview = {
  run: HostTarget[];
  skipped: HostTarget[];
  hidden?: number;
};

export const targetCount = (t: HostTargets | undefined) =>
  (t?.servers?.length ?? 0) + (t?.tags?.length ?? 0) + (t?.fleets?.length ?? 0);

const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

// targetsSummary is the line under the picker: "Runs on 4 Servers. Skips 2:
// 1 Host Scripts Not Enabled, 1 Agent Runs in a Container."
export function targetsSummary(
  t: HostTargets | undefined,
  preview: HostTargetsPreview | null,
): string {
  if (targetCount(t) === 0) return "Choose Servers, tags or Fleet groups.";
  if (!preview) return "Finding the Servers…";
  const run =
    preview.run.length === 0
      ? "Runs on no Server."
      : `Runs on ${plural(preview.run.length, "Server", "Servers")}.`;
  const hidden = preview.hidden
    ? ` ${plural(preview.hidden, "Server", "Servers")} you may not manage also match; saving refuses them.`
    : "";
  if (preview.skipped.length === 0) return run + hidden;
  const reasons = new Map<string, number>();
  for (const s of preview.skipped) {
    const r = s.reason ?? "Skipped";
    reasons.set(r, (reasons.get(r) ?? 0) + 1);
  }
  const why = [...reasons].map(([r, n]) => `${n} ${r}`).join(", ");
  return `${run} Skips ${preview.skipped.length}: ${why}.${hidden}`;
}

// toggled adds a value to a list, or removes it.
export function toggled(list: string[] | undefined, value: string) {
  const l = list ?? [];
  return l.includes(value) ? l.filter((v) => v !== value) : [...l, value];
}

// HostRunTarget and HostRun are GET /api/host-runs/{id}.
export type HostRunTarget = {
  serverId: string;
  server: string;
  status: string;
  reason?: string;
  exitCode: number | null;
  timedOut: boolean;
  durationMs: number | null;
  output?: string;
  truncated: boolean;
  bytes: number;
  startedAt: string | null;
  finishedAt: string | null;
};

export type HostRun = {
  id: string;
  actionId: string;
  name: string;
  version: number;
  test: boolean;
  interpreter: string;
  runAs: string;
  scriptSha256: string;
  timeoutSeconds: number;
  trigger: string;
  state: string;
  waived: boolean;
  approvalId?: string;
  approvedBy?: string;
  jobId?: string;
  error?: string;
  actor: string;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  targets: HostRunTarget[];
  summary: Record<string, number>;
  summaryText: string;
};

// statusLabels are the Title Case names of a Server's status.
export const statusLabels: Record<string, string> = {
  pending: "Pending",
  waiting: "Waiting",
  running: "Running",
  succeeded: "Succeeded",
  failed: "Failed",
  offline: "Offline",
  skipped: "Skipped",
  cancelled: "Cancelled",
  interrupted: "Interrupted",
  queued: "Queued",
  rejected: "Rejected",
};

// statusTone is the Status tone of a state.
export function statusTone(
  status: string,
): "good" | "warn" | "bad" | "neutral" {
  if (status === "succeeded") return "good";
  if (status === "failed" || status === "interrupted" || status === "rejected")
    return "bad";
  if (status === "offline" || status === "skipped" || status === "cancelled")
    return "warn";
  return "neutral";
}

// HostWaiver is GET /api/actions/{id}/host-waiver: Run Without Approval.
export type HostWaiver = {
  enabled: boolean;
  version?: number;
  scriptSha256?: string;
  setBy?: string;
  setAt?: string;
  // servers are the Servers it was confirmed for; notCovered those the
  // targets match now that it does not cover (runs skip them).
  servers?: HostTarget[];
  notCovered?: HostTarget[];
};

// serverList names Servers for the waiver: "web-01, web-02 and 3 more".
export function serverList(servers: HostTarget[] | undefined, max = 10) {
  const names = (servers ?? []).map((s) => s.name);
  if (names.length === 0) return "No Servers";
  if (names.length <= max) return names.join(", ");
  return `${names.slice(0, max).join(", ")} and ${names.length - max} more`;
}

// waiverNote is the warning beside Run Without Approval.
export const waiverNote = (version: number) =>
  `Applies to deployed version ${version} only. Deploying a new version turns this off.`;

export const hostRunDone = (state: string) =>
  !["waiting", "queued", "running"].includes(state);
