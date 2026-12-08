// Types and pure helpers of the Fail2ban views (internal/modules/fail2ban).

import { formatDate, formatTime } from "../../lib/datetime";
export type Fail2banState =
  "unknown" | "ok" | "not_installed" | "not_running" | "unavailable" | "error";

export type Jail = {
  name: string;
  currentFailed: number;
  totalFailed: number;
  currentBanned: number;
  totalBanned: number;
  banTime: number | null;
  findTime: number | null;
  maxRetry: number | null;
  updatedAt: string;
};

export type BannedAddress = {
  jail: string;
  address: string;
  bannedAt: string | null;
  endsAt: string | null;
  firstSeen: string;
};

export type Point = { at: string; bans: number };

export type Step = {
  environmentId: string;
  server: string;
  jail: string;
  state: "pending" | "done" | "failed";
  message?: string;
};

export type Fail2banRequest = {
  id: string;
  op: "ban" | "unban";
  address: string;
  jail: string;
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
  startedAt?: string;
  finishedAt?: string;
};

export type ServerFail2ban = {
  state: Fail2banState;
  version: string;
  mode: string;
  message: string;
  truncated: boolean;
  checkedAt: string | null;
  okAt: string | null;
  hostManagement: boolean;
  jails: Jail[];
  bans: BannedAddress[];
  more: boolean;
  hourly: Point[];
  requests: Fail2banRequest[];
};

export type Fail2banEvent = {
  id: number;
  jail: string;
  address: string;
  kind: "ban" | "unban" | "gone";
  source: "fail2ban" | "wemanageit";
  actor: string;
  at: string;
};

export type FleetServer = {
  environmentId: string;
  name: string;
  state: Fail2banState;
  version: string;
  mode: string;
  message: string;
  checkedAt: string | null;
  jails: number;
  banned: number;
  bans24h: number;
  recent: number;
  spiking: boolean;
};

export type Fleet = {
  servers: FleetServer[];
  banned: number;
  bans24h: number;
  spiking: number;
  running: number;
  hourly: Point[];
};

export type AddressPlace = {
  environmentId: string;
  server: string;
  jail: string;
  bannedAt: string | null;
  endsAt: string | null;
};

export type FleetAddress = {
  address: string;
  servers: number;
  places: AddressPlace[];
  firstSeen: string;
  lastSeen: string;
};

export type Fail2banSettings = {
  eventDays: number;
  countDays: number;
  spikeMinimum: number;
  spikeFactor: number;
  protected: string[];
  approval: {
    mode: "none" | "unban" | "all";
    workspace: string;
    groups: string[];
    noSelfApproval: boolean;
    expiresHours: number;
  };
  stepUpFleet: boolean;
  version: number;
};

/** stateText says what a Server's Fail2ban state means, with its tone. */
export function stateText(
  state: Fail2banState,
  message = "",
): { tone: "good" | "warn" | "bad" | "neutral" | "unknown"; text: string } {
  switch (state) {
    case "ok":
      return { tone: "good", text: "Running" };
    case "not_running":
      return { tone: "bad", text: "Not running" };
    case "not_installed":
      return { tone: "neutral", text: "Not installed" };
    case "unavailable":
      return { tone: "unknown", text: message || "Not readable" };
    case "error":
      return { tone: "bad", text: message || "Could not be read" };
    default:
      return { tone: "unknown", text: "Not read yet" };
  }
}

/** seconds describes a Fail2ban time setting: -1 is permanent. */
export function seconds(n: number | null): string {
  if (n === null || n === undefined) return "Unknown";
  if (n < 0) return "Permanent";
  if (n < 60) return `${n} s`;
  if (n < 3600 && n % 60 === 0) return `${n / 60} min`;
  if (n < 86400 && n % 3600 === 0) return `${n / 3600} h`;
  if (n % 86400 === 0) return `${n / 86400} d`;
  if (n < 3600) return `${Math.round(n / 60)} min`;
  return `${Math.round(n / 360) / 10} h`;
}

/** filterBans narrows banned addresses to a jail and to an address or
 * jail name containing the query. */
export function filterBans(
  bans: BannedAddress[],
  query: string,
  jail: string,
): BannedAddress[] {
  const q = query.trim().toLowerCase();
  return bans.filter(
    (b) =>
      (!jail || b.jail === jail) &&
      (!q ||
        b.address.toLowerCase().includes(q) ||
        b.jail.toLowerCase().includes(q)),
  );
}

/** isAddress reports whether text is one IPv4 or IPv6 address (no range). */
export function isAddress(text: string): boolean {
  const s = text.trim();
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s);
  if (v4)
    return v4
      .slice(1)
      .every((p) => Number(p) <= 255 && String(Number(p)) === p);
  if (!s.includes(":") || /[^0-9a-fA-F:.]/.test(s)) return false;
  const halves = s.split("::");
  if (halves.length > 2) return false;
  const groups = halves.flatMap((h) => (h ? h.split(":") : []));
  const last = groups[groups.length - 1] ?? "";
  const embedded = last.includes(".") ? (isAddress(last) ? 1 : -99) : 0;
  if (embedded < 0) return false;
  const hex = embedded ? groups.slice(0, -1) : groups;
  if (!hex.every((g) => /^[0-9a-fA-F]{1,4}$/.test(g))) return false;
  const count = hex.length + embedded * 2;
  return halves.length === 2 ? count < 8 : count === 8;
}

/** hourlyBars turns bans per hour into chart categories and values, one
 * bar per day when there are more than 48 hours. */
export function hourlyBars(points: Point[]): {
  categories: string[];
  values: number[];
} {
  if (points.length <= 48)
    return {
      categories: points.map((p) =>
        formatTime(p.at, {
          hour: "2-digit",
          minute: "2-digit",
        }),
      ),
      values: points.map((p) => p.bans),
    };
  const days = new Map<string, number>();
  for (const p of points) {
    const key = formatDate(p.at, {
      weekday: "short",
      day: "numeric",
    });
    days.set(key, (days.get(key) ?? 0) + p.bans);
  }
  return { categories: [...days.keys()], values: [...days.values()] };
}

/** requestText describes a request's state in words. */
export function requestText(r: Fail2banRequest): string {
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
      return r.message || "Failed";
    case "rejected":
      return r.message || "Not approved";
  }
}

/** protectedLines turns the Never Ban text into entries, one per line. */
export function protectedLines(text: string): string[] {
  return text
    .split(/[\n,]/)
    .map((l) => l.trim())
    .filter(Boolean);
}
