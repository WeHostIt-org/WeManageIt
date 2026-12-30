// Types and helpers for threat intel, active response and Cloudflare
// changes (FW6, docs/FIREWALL.md).
import type { Tone } from "../../components/workspace";

export type FeedTemplate = {
  kind: string;
  name: string;
  urls: string[];
  confidence: number;
  action: "alert" | "block";
  syncMinutes: number;
  expiryHours: number;
  needsUrl?: boolean;
  needsToken: boolean;
  terms: string;
};

export type ThreatFeed = {
  id: string;
  kind: string;
  name: string;
  url: string;
  hasToken: boolean;
  enabled: boolean;
  action: "alert" | "block";
  confidence: number;
  syncMinutes: number;
  expiryHours: number;
  state: string;
  message: string;
  entries: number;
  skipped: number;
  syncedAt: string | null;
  okAt: string | null;
  matched24h: number;
  version: number;
  updatedBy: string;
  updatedAt: string;
};

export type ListEntry = {
  network: string;
  note: string;
  expiresAt?: string | null;
};

export type ThreatMatch = {
  feedId: string;
  feed: string;
  action: string;
  confidence: number;
  address: string;
  truncated: boolean;
  network: string;
  servers: string[];
  sources: string[];
  hits: number;
  firstSeen: string;
  lastSeen: string;
  geo: string;
};

export type ThreatView = {
  feeds: ThreatFeed[];
  catalog: FeedTemplate[];
  matches: ThreatMatch[];
  entries: number;
  matched24h: number;
  enabled: number;
  generatedAt: string;
};

export type FeedHit = {
  feedId: string;
  feed: string;
  action: string;
  confidence: number;
  network: string;
  note: string;
};

export type ResponseSpec = {
  sources: string[];
  actions: string[];
  threshold: number;
  windowMinutes: number;
  minSources: number;
  feeds: string[];
  minConfidence: number;
  engines: string[];
  servers: string[];
  connections: string[];
  jail: string;
  zones: string[];
  cloudflareMode: "block" | "managed_challenge";
  durationMinutes: number;
  maxPerHour: number;
};

export type ResponseRule = {
  id: string;
  name: string;
  description: string;
  mode: "dry_run" | "approval" | "enforce" | "paused";
  spec: ResponseSpec;
  text: string;
  servers: string[];
  version: number;
  ownerName: string;
  approvalId: string;
  message: string;
  lastRunAt: string | null;
  bans24h: number;
  dryRuns24h: number;
  updatedBy: string;
  updatedAt: string;
  archived: boolean;
};

export type ResponseStep = {
  engine: string;
  where: string;
  request?: string;
  ruleId?: string;
  state: string;
  message?: string;
};

export type ActiveResponseItem = {
  id: string;
  ruleId: string;
  ruleName: string;
  address: string;
  truncated: boolean;
  state: string;
  events: number;
  sources: string[];
  feeds: string[];
  steps: ResponseStep[];
  message: string;
  createdAt: string;
  expiresAt: string;
  finishedAt: string | null;
  finishedBy: string;
};

export type ActiveResponseView = {
  on: boolean;
  rules: ResponseRule[];
  responses: ActiveResponseItem[];
  active: number;
  bans24h: number;
  spared24h: number;
  engines: string[];
  mayManage: boolean;
  generatedAt: string;
};

export type Candidate = {
  address: string;
  events: number;
  sources: string[];
  servers: string[];
  feeds: string[];
  protected: boolean;
  reason?: string;
  responded: boolean;
};

export type RulePreview = {
  text: string;
  candidates: Candidate[];
  places: { engine: string; places: string[]; problem?: string }[];
  warnings: string[];
  needsApproval: boolean;
  digest: string;
  confirmName: string;
  on: boolean;
};

export type CloudflareRule = {
  id: string;
  connection: string;
  zoneId: string;
  zone: string;
  kind: "access_rule" | "security_level";
  mode: string;
  value: string;
  previous: string;
  source: "manual" | "response" | "crowdsec_sync";
  state: "active" | "removed" | "changed" | "failed";
  message: string;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
  removedAt: string | null;
  removedBy: string;
};

export type CloudflareAction = {
  id: string;
  kind: string;
  connection: string;
  zones: { id: string; name: string }[];
  value: string;
  mode: string;
  hours: number;
  state: string;
  approvalId: string;
  message: string;
  results: { zone: string; ok: boolean; message?: string }[];
  requestedByName: string;
  answeredBy: string;
  createdAt: string;
  finishedAt: string | null;
};

export type CloudflareChanges = {
  on: boolean;
  rules: CloudflareRule[];
  actions: CloudflareAction[];
  underAttackHours: number;
  generatedAt: string;
};

export type CloudflareKind =
  "block" | "unblock" | "under_attack" | "restore" | "sync_on" | "sync_off";

export type CloudflarePreview = {
  kind: CloudflareKind;
  connection: string;
  connectionName: string;
  zones: { id: string; name: string; securityLevel: string }[];
  value: string;
  mode: string;
  hours: number;
  expiresAt: string | null;
  lines: string[];
  syncCount: number;
  restricts: boolean;
  needsApproval: boolean;
  warnings: string[];
  digest: string;
  confirm: string;
};

export const responseActions: [string, string][] = [
  ["block", "Blocked"],
  ["ban", "Banned"],
  ["denied", "Denied"],
  ["auth_failed", "Failed Sign-In"],
  ["rate_limited", "Rate Limited"],
  ["challenge", "Challenged"],
  ["reject", "Rejected"],
  ["drop", "Dropped"],
];

export const engineNames: Record<string, string> = {
  crowdsec: "CrowdSec",
  fail2ban: "Fail2ban",
  cloudflare: "Cloudflare",
};

/** modeText is a rule's mode in words, with a tone and never colour alone. */
export function modeText(mode: ResponseRule["mode"]): {
  text: string;
  tone: Tone;
} {
  switch (mode) {
    case "enforce":
      return { text: "Enforcing", tone: "good" };
    case "approval":
      return { text: "Waiting for Approval", tone: "warn" };
    case "paused":
      return { text: "Paused", tone: "bad" };
  }
  return { text: "Dry Run", tone: "neutral" };
}

/** responseStateText is a response's state in words. */
export function responseStateText(state: string): { text: string; tone: Tone } {
  const m: Record<string, { text: string; tone: Tone }> = {
    dry_run: { text: "Would Ban", tone: "neutral" },
    protected: { text: "Protected", tone: "neutral" },
    held: { text: "Held", tone: "warn" },
    active: { text: "Banned", tone: "good" },
    partial: { text: "Banned in Part", tone: "warn" },
    failed: { text: "Failed", tone: "bad" },
    expired: { text: "Ended", tone: "neutral" },
    undone: { text: "Undone", tone: "neutral" },
  };
  return m[state] ?? { text: state, tone: "unknown" };
}

/** feedStateText is a feed's sync state in words. */
export function feedStateText(f: ThreatFeed): { text: string; tone: Tone } {
  if (!f.enabled) return { text: "Off", tone: "neutral" };
  switch (f.state) {
    case "ok":
      return { text: "Synced", tone: "good" };
    case "error":
      return { text: "Sync Failed", tone: "bad" };
    case "syncing":
      return { text: "Syncing", tone: "neutral" };
  }
  return { text: "Not Synced Yet", tone: "unknown" };
}

/** cfRuleStateText is a Cloudflare rule's state in words. */
export function cfRuleStateText(state: CloudflareRule["state"]): {
  text: string;
  tone: Tone;
} {
  switch (state) {
    case "active":
      return { text: "Active", tone: "good" };
    case "removed":
      return { text: "Removed", tone: "neutral" };
    case "changed":
      return { text: "Changed in Cloudflare", tone: "warn" };
  }
  return { text: "Failed", tone: "bad" };
}

/** minutesText is a duration in minutes in words. */
export function minutesText(n: number): string {
  const unit = (v: number, u: string) => `${v} ${u}${v === 1 ? "" : "s"}`;
  if (n > 0 && n % 1440 === 0) return unit(n / 1440, "day");
  if (n > 0 && n % 60 === 0) return unit(n / 60, "hour");
  return unit(n, "minute");
}

export function emptySpec(): ResponseSpec {
  return {
    sources: [],
    actions: ["auth_failed", "ban", "block", "denied", "rate_limited"],
    threshold: 20,
    windowMinutes: 10,
    minSources: 1,
    feeds: [],
    minConfidence: 0,
    engines: ["crowdsec"],
    servers: [],
    connections: [],
    jail: "",
    zones: [],
    cloudflareMode: "block",
    durationMinutes: 240,
    maxPerHour: 50,
  };
}

/** parseEntries reads a list feed's entries, one per line: a range and an
 * optional note after a space or #. */
export function parseEntries(text: string): ListEntry[] {
  return text
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith("#"))
    .map((l) => {
      const m = /^(\S+)\s*(?:#\s*)?(.*)$/.exec(l);
      return { network: m?.[1] ?? l, note: (m?.[2] ?? "").trim() };
    });
}
