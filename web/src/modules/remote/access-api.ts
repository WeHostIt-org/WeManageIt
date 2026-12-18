import { api } from "../../lib/api";
import { shownZone } from "../../lib/datetime";
import type { Protocol } from "./api";

/** An access policy (internal/modules/remote, policy.go). */
export type AccessPolicy = {
  id: string;
  name: string;
  description: string;
  enabled: boolean;
  principals: string[];
  principalNames?: Record<string, string>;
  connections: string[];
  folders: string[];
  tags: string[];
  days: number[];
  start: string;
  end: string;
  timeZone: string;
  protocols: Protocol[];
  clipboard: boolean;
  clipboardKb: number;
  fileTransfer: boolean;
  transferMb: number;
  /** Graphical sessions: the desktop's sound, a mapped drive (RDP, with
   * file transfer) and a size fixed at opening. */
  audio: boolean;
  drive: boolean;
  fixedSize: boolean;
  /** A VNC connection without a Credential may open. */
  vncWithoutCredential: boolean;
  /** RA5: others may type in sessions their owner shares; a command
   * policy for terminal lines; SFTP transfers' blocked extensions and
   * malware scan; Change Calendar windows as hours, and freezes. */
  sharedTyping: boolean;
  commands: CommandRule[];
  blockedExtensions: string[];
  scanFiles: boolean;
  changeWindows: string[];
  changeFreezes: boolean;
  recordingRequired: boolean;
  stepUp: boolean;
  approvalRequired: boolean;
  breakGlass: boolean;
  maxMinutes: number;
  idleMinutes: number;
  /** IDs of groups of the approval workspace; empty means administrators. */
  approverGroups: string[];
  approverNames?: Record<string, string>;
  /** What the policy names that no longer exists. */
  missing?: string[];
  updatedBy?: string;
  updatedAt?: string;
};

export type CommandRule = {
  pattern: string;
  action: "allow" | "deny" | "alert";
};

/** A Change Calendar freeze window a policy may name. */
export type ChangeWindow = {
  id: string;
  title: string;
  mode: string;
  on: boolean;
};

export type AccessSettings = {
  approvalWorkspace: string;
  approvalWorkspaceName?: string;
  requestMaxMinutes: number;
  requestWaitHours: number;
  breakGlassMinutes: number;
  reviewDays: number;
  updatedBy?: string;
  updatedAt?: string;
};

export type RequestState =
  "pending" | "approved" | "rejected" | "cancelled" | "expired" | "failed";

export type AccessRequest = {
  id: string;
  userId: string;
  username: string;
  connectionId: string;
  connectionName: string;
  minutes: number;
  reason: string;
  breakGlass: boolean;
  state: RequestState;
  approvalId?: string;
  responder?: string;
  response?: string;
  createdAt: string;
  waitUntil: string;
  resolvedAt?: string;
  expiresAt?: string;
  active: boolean;
  revokedBy?: string;
  reviewState?: "" | "pending" | "reviewed";
  reviewedBy?: string;
  reviewNote?: string;
  canCancel: boolean;
  canRevoke: boolean;
  canReview: boolean;
};

export type AccessReview = {
  id: string;
  scope: "connection" | "folder";
  scopeId: string;
  scopeName: string;
  principal: string;
  right: "connect" | "watch";
  name: string;
  createdBy: string;
  createdAt: string;
  reviewedAt?: string;
  reviewedBy?: string;
  lastUsedAt?: string;
  due: boolean;
  unused: boolean;
};

export type Reviews = {
  reviewDays: number;
  grants: AccessReview[];
  breakGlass: AccessRequest[];
};

const id = (s: string) => encodeURIComponent(s);

export const loadPolicies = () => api<AccessPolicy[]>("/remote/policies");
export const savePolicy = (p: AccessPolicy) =>
  p.id
    ? api<{ id: string }>("/remote/policies/" + id(p.id), "PUT", p)
    : api<{ id: string }>("/remote/policies", "POST", p);
export const removePolicy = (policy: string) =>
  api("/remote/policies/" + id(policy), "DELETE");
export const loadChangeWindows = () =>
  api<ChangeWindow[]>("/remote/change-windows");
export const loadAccessSettings = () =>
  api<AccessSettings>("/remote/access-settings");
export const saveAccessSettings = (s: AccessSettings) =>
  api<AccessSettings>("/remote/access-settings", "PUT", s);
export const loadRequests = (all = false) =>
  api<AccessRequest[]>("/remote/requests" + (all ? "?scope=all" : ""));
export const askAccess = (input: {
  connectionId: string;
  minutes: number;
  reason: string;
  breakGlass?: boolean;
}) =>
  api<{ id: string; expiresAt?: string }>("/remote/requests", "POST", input);
export const cancelRequest = (request: string, reason = "") =>
  api("/remote/requests/" + id(request) + "/cancel", "POST", { reason });
export const revokeRequest = (request: string, reason: string) =>
  api("/remote/requests/" + id(request) + "/revoke", "POST", { reason });
export const reviewBreakGlass = (request: string, note: string) =>
  api("/remote/requests/" + id(request) + "/review", "POST", { note });
export const loadReviews = () => api<Reviews>("/remote/reviews");
export const confirmAccess = (access: string) =>
  api("/remote/access/" + id(access) + "/review", "POST", {});

export const weekdays = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

/** hoursText says when a policy's connections may be opened. */
export function hoursText(
  p: Pick<AccessPolicy, "days" | "start" | "end" | "timeZone">,
) {
  if (p.days.length === 0) return "Any time";
  const days =
    p.days.length === 7
      ? "Every day"
      : p.days.length === 5 && [1, 2, 3, 4, 5].every((d) => p.days.includes(d))
        ? "Monday to Friday"
        : [...p.days]
            .sort((a, b) => a - b)
            .map((d) => weekdays[d].slice(0, 3))
            .join(", ");
  const time = p.start === p.end ? "all day" : `${p.start} to ${p.end}`;
  return `${days}, ${time} (${p.timeZone})`;
}

/** controlsText lists a policy's controls, shortest first. */
export function controlsText(p: AccessPolicy) {
  const out: string[] = [];
  if (p.approvalRequired) out.push("Approval Required");
  if (p.breakGlass) out.push("Break-Glass");
  if (p.recordingRequired) out.push("Recording Required");
  if (p.stepUp) out.push("Step-Up");
  if (p.maxMinutes) out.push(`Up to ${p.maxMinutes} min`);
  if (p.idleMinutes) out.push(`Idle ${p.idleMinutes} min`);
  if (p.clipboard) out.push(`Clipboard ${p.clipboardKb} KB`);
  if (p.fileTransfer) out.push(`Files ${p.transferMb} MB`);
  if (p.drive && p.fileTransfer) out.push("Drive");
  if (p.audio) out.push("Sound");
  if (p.fixedSize) out.push("Fixed Size");
  if (p.vncWithoutCredential) out.push("VNC Without Credential");
  if (p.sharedTyping) out.push("Shared Typing");
  if (p.commands?.length)
    out.push(
      `${p.commands.length} Command Rule${p.commands.length === 1 ? "" : "s"}`,
    );
  if (p.blockedExtensions?.length) out.push("Blocked Files");
  if (p.scanFiles) out.push("Scan Files");
  if (p.changeWindows?.length) out.push("Change Windows");
  if (p.changeFreezes) out.push("Closed In Freezes");
  return out;
}

/** policyProblems checks a policy before it is sent; Core checks again. */
export function policyProblems(p: AccessPolicy): string[] {
  const out: string[] = [];
  if (!p.name.trim()) out.push("Enter a name.");
  if (p.principals.length === 0) out.push("Choose who the policy applies to.");
  const clock = /^([01]\d|2[0-3]):[0-5]\d$/;
  if (p.days.length > 0 && (!clock.test(p.start) || !clock.test(p.end)))
    out.push("Enter the hours as HH:MM.");
  if (p.clipboard && !(p.clipboardKb > 0))
    out.push("Set how much the clipboard may carry.");
  if ((p.commands ?? []).length > 50) out.push("Use at most 50 command rules.");
  for (const r of p.commands ?? []) {
    if (!r.pattern.trim() || r.pattern.length > 300) {
      out.push("Enter each command pattern, up to 300 characters.");
      break;
    }
  }
  if (
    p.breakGlass &&
    p.connections.length + p.folders.length + p.tags.length === 0
  )
    out.push(
      "Choose the connections, folders or tags break-glass covers: it cannot cover every connection.",
    );
  if (p.fileTransfer && !(p.transferMb > 0))
    out.push("Set how large a transferred file may be.");
  if (
    p.maxMinutes < 0 ||
    p.maxMinutes > 1440 ||
    p.idleMinutes < 0 ||
    p.idleMinutes > 1440
  )
    out.push("Limit sessions to between 0 and 1440 minutes.");
  return out;
}

export const requestStateLabel: Record<RequestState, string> = {
  pending: "Waiting",
  approved: "Approved",
  rejected: "Rejected",
  cancelled: "Cancelled",
  expired: "Expired",
  failed: "Failed",
};

/** requestStatus is what a request's row says: whether its access is on,
 * ended or never given. */
export function requestStatus(q: AccessRequest, now = Date.now()) {
  if (q.state === "approved") {
    if (q.active) return { label: "Active", tone: "good" as const };
    if (q.revokedBy) return { label: "Ended Early", tone: "neutral" as const };
    if (q.expiresAt && Date.parse(q.expiresAt) <= now)
      return { label: "Ended", tone: "neutral" as const };
  }
  const tone =
    q.state === "pending"
      ? ("warn" as const)
      : q.state === "rejected" || q.state === "failed"
        ? ("bad" as const)
        : ("neutral" as const);
  return { label: requestStateLabel[q.state], tone };
}

export const emptyPolicy = (): AccessPolicy => ({
  id: "",
  name: "",
  description: "",
  enabled: true,
  principals: [],
  connections: [],
  folders: [],
  tags: [],
  days: [],
  start: "09:00",
  end: "17:00",
  timeZone: shownZone(),
  protocols: [],
  clipboard: false,
  clipboardKb: 0,
  fileTransfer: false,
  transferMb: 0,
  audio: false,
  drive: false,
  fixedSize: false,
  vncWithoutCredential: false,
  sharedTyping: false,
  commands: [],
  blockedExtensions: [],
  scanFiles: false,
  changeWindows: [],
  changeFreezes: false,
  recordingRequired: false,
  stepUp: false,
  approvalRequired: false,
  breakGlass: false,
  maxMinutes: 0,
  idleMinutes: 0,
  approverGroups: [],
});
