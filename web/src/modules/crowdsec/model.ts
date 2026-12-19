// Types and pure helpers of the CrowdSec and Intrusion Protection views
// (internal/modules/crowdsec).

import { isAddress } from "../fail2ban/model";

export {
  hourlyBars,
  isAddress,
  protectedLines,
  stateText,
} from "../fail2ban/model";

export type CrowdSecState =
  "unknown" | "ok" | "not_installed" | "not_running" | "unavailable" | "error";

export type Decision = {
  source: string;
  environmentId?: string;
  connectionId?: string;
  place: string;
  id: number;
  origin: string;
  type: string;
  scope: string;
  value: string;
  scenario: string;
  until: string | null;
  simulated: boolean;
  country: string;
  asName: string;
  firstSeen: string;
};

export type Alert = {
  source: string;
  environmentId?: string;
  connectionId?: string;
  place: string;
  id: number;
  scenario: string;
  sourceScope: string;
  sourceValue: string;
  country: string;
  asName: string;
  asNumber: string;
  eventsCount: number;
  decisions: number;
  machineId: string;
  createdAt: string;
  truncated: boolean;
};

export type Bouncer = {
  environmentId: string;
  server?: string;
  name: string;
  ipAddress: string;
  type: string;
  version: string;
  authType: string;
  valid: boolean;
  lastPull: string | null;
  stale: boolean;
};

export type Machine = {
  environmentId: string;
  server?: string;
  machineId: string;
  ipAddress: string;
  version: string;
  authType: string;
  validated: boolean;
  lastHeartbeat: string | null;
  stale: boolean;
};

export type HubItem = {
  kind: string;
  name: string;
  status: string;
  localVersion: string;
  latestVersion: string;
  updateAvailable: boolean;
  tainted: boolean;
};

export type Allowlist = {
  name: string;
  description: string;
  items: { value: string; comment: string; expiration: string }[];
};

export type Step = {
  kind: "server" | "connection";
  id: string;
  name: string;
  state: "pending" | "done" | "failed";
  message?: string;
};

export type CrowdSecRequest = {
  id: string;
  op: string;
  scope: string;
  value: string;
  params: Record<string, unknown>;
  steps: Step[];
  state:
    | "approval"
    | "queued"
    | "running"
    | "done"
    | "partial"
    | "failed"
    | "rejected";
  approvalId?: string;
  message?: string;
  requestedBy: string;
  createdAt: string;
};

export type CrowdSecEvent = {
  id: number;
  kind: "decision" | "ended" | "ban" | "unban" | "gone";
  value: string;
  scope: string;
  type: string;
  origin: string;
  scenario: string;
  actor: string;
  at: string;
  truncated: boolean;
  place?: string;
  engine?: "crowdsec" | "fail2ban";
};

export type ServerCrowdSec = {
  state: CrowdSecState;
  version: string;
  mode: string;
  message: string;
  lapi: boolean;
  truncated: boolean;
  checkedAt: string | null;
  okAt: string | null;
  hostManagement: boolean;
  decisions: Decision[];
  more: boolean;
  alerts: Alert[];
  bouncers: Bouncer[];
  machines: Machine[];
  hub: HubItem[];
  allowlists: Allowlist[];
  counts: { reason: string; origin: string; action: string; count: number }[];
  requests: CrowdSecRequest[];
};

export type Connection = {
  id: string;
  name: string;
  url: string;
  auth: "bouncer" | "machine";
  machineId: string;
  relayServer: string;
  relayServerName?: string;
  hasSecret: boolean;
  state: "unknown" | "ok" | "error";
  message: string;
  checkedAt: string | null;
  okAt: string | null;
  decisions: number;
  alerts24h: number;
  revision: number;
};

export type Tally = { name: string; count: number };

export type Fleet = {
  servers: {
    environmentId: string;
    name: string;
    state: CrowdSecState;
    version: string;
    mode: string;
    message: string;
    lapi: boolean;
    checkedAt: string | null;
    decisions: number;
    alerts24h: number;
    bouncers: number;
    staleBouncers: number;
    hubUpdates: number;
  }[];
  connections: Connection[];
  decisions: number;
  alerts24h: number;
  running: number;
  byScope: Tally[];
  byType: Tally[];
  byOrigin: Tally[];
  scenarios: Tally[];
  countries: Tally[];
  networks: Tally[];
  bouncers: Bouncer[];
  machines: Machine[];
  hourly: { at: string; decisions: number }[];
  plugins: string[];
};

export type Settings = {
  pollMinutes: number;
  eventDays: number;
  spikeMinimum: number;
  spikeFactor: number;
  bouncerStaleMinutes: number;
  machineStaleMinutes: number;
  hubAlerts: boolean;
  approval: {
    mode: "none" | "unban" | "all";
    workspace: string;
    groups: string[];
    noSelfApproval: boolean;
    expiresHours: number;
  };
  reviewChanges: boolean;
  stepUpFleet: boolean;
  configApproval: boolean;
  backupSchedule: boolean;
  backupHours: number;
  backupKeep: number;
  backupDatabase: boolean;
  backupLists: boolean;
  backupFailAlert: number;
  beforeChangeKeep: number;
  /** backupRepository is an S3 Backup Repository copies go to ("" none). */
  backupRepository: string;
  externalKeep: number;
  /** notifyValues are the secret Shared Values notification templates may
   * name, each allowed by an administrator. */
  notifyValues: string[];
  holdDays: number;
  planHours: number;
  version: number;
};

export type BlockPlace = {
  engine: "crowdsec" | "fail2ban";
  environmentId?: string;
  connectionId?: string;
  place: string;
  reason: string;
  type: string;
  origin: string;
  until: string | null;
};

export type Overview = {
  fail2ban: boolean;
  blocked: {
    value: string;
    engines: string[];
    places: BlockPlace[];
    since: string;
  }[];
  more: boolean;
  fail2banBlocked: number;
  crowdsecBlocked: number;
  both: number;
  neverBan: string[];
  neverBanVersion: number;
  history: CrowdSecEvent[];
};

/** isTarget reports whether text is an address or a range CrowdSec can ban:
 * a range is at most a /8 (IPv4) or /16 (IPv6). */
export function isTarget(text: string): boolean {
  const s = text.trim();
  const slash = s.indexOf("/");
  if (slash < 0) return isAddress(s);
  const addr = s.slice(0, slash),
    bits = s.slice(slash + 1);
  if (!/^\d{1,3}$/.test(bits) || !isAddress(addr)) return false;
  const n = Number(bits),
    v6 = addr.includes(":");
  return v6 ? n >= 16 && n <= 128 : n >= 8 && n <= 32;
}

/** broadRange reports a range so wide that allowing it needs a second
 * look: a /16 or wider for IPv4, a /32 or wider for IPv6. An IPv4 range
 * written in IPv6 form (::ffff:10.0.0.0/104) counts as the IPv4 range. */
export function broadRange(text: string): boolean {
  const m = /^(.+)\/(\d{1,3})$/.exec(text.trim());
  if (!m || !isAddress(m[1])) return false;
  const bits = Number(m[2]);
  if (/^::ffff:\d{1,3}(\.\d{1,3}){3}$/i.test(m[1]))
    return bits < 96 || bits - 96 <= 16;
  return m[1].includes(":") ? bits <= 32 : bits <= 16;
}

/** originText names where a decision came from, in words. */
export function originText(origin: string): string {
  switch (origin.toLowerCase()) {
    case "crowdsec":
      return "Detected here";
    case "cscli":
      return "Manual";
    case "capi":
      return "Community blocklist";
    case "lists":
      return "Blocklist";
    case "console":
      return "Console";
    case "cscli-import":
      return "Imported";
    case "wemanageit":
      return "WeManageIt";
    default:
      return origin || "Unknown";
  }
}

/** eventText describes a history entry. */
export function eventText(e: CrowdSecEvent): string {
  switch (e.kind) {
    case "decision":
      return "Decision added";
    case "ended":
      return "Decision ended";
    case "ban":
      return "Banned";
    case "unban":
      return "Unbanned";
    default:
      return "Ban ended";
  }
}

/** opText names a request's operation. */
export function opText(op: string): string {
  return (
    (
      {
        ban: "Ban",
        unban: "Unban",
        "allowlist-add": "Allow",
        "allowlist-remove": "Stop allowing",
        "hub-upgrade": "Update the hub",
        "bouncer-delete": "Remove bouncer",
        "machine-delete": "Remove machine",
        "plan-apply": "Apply plan",
      } as Record<string, string>
    )[op] ?? op
  );
}

/** requestText describes a request's state in words. */
export function requestText(r: CrowdSecRequest): string {
  const failed = r.steps.filter((s) => s.state === "failed").length;
  switch (r.state) {
    case "approval":
      return "Waiting for approval";
    case "queued":
      return "Queued";
    case "running":
      return "Running";
    case "done":
      return "Done";
    case "partial":
      return `${failed} of ${r.steps.length} failed`;
    case "failed":
      return r.message || r.steps.find((s) => s.message)?.message || "Failed";
    case "rejected":
      return r.message || "Not approved";
  }
}

/** filterDecisions narrows decisions to text in the value, scenario,
 * place, country or network, and to a type. */
export function filterDecisions(
  list: Decision[],
  query: string,
  type: string,
): Decision[] {
  const q = query.trim().toLowerCase();
  return list.filter(
    (d) =>
      (!type || d.type === type) &&
      (!q ||
        [d.value, d.scenario, d.place, d.country, d.asName].some((s) =>
          s.toLowerCase().includes(q),
        )),
  );
}

/** decisionPoints turns new decisions per hour into the points the bar
 * chart helpers read. */
export function decisionPoints(points: { at: string; decisions: number }[]) {
  return points.map((p) => ({ at: p.at, bans: p.decisions }));
}
