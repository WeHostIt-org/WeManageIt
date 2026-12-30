// FW8 types and pure helpers: investigations, hunts, reports and the
// Alerts tab (docs/FIREWALL.md).
import type {
  LinkedCase,
  LinkedDetection,
  LinkedFileChange,
  ServerPosture,
} from "./insight";
import type { Tone } from "../../components/workspace";
import type { SecurityEvent } from "./model";

export type NamedCount = { name: string; count: number };

export type MergedBlockLite = {
  address: string;
  sources: string[];
  servers: number;
  places: { source: string; server: string; detail: string }[];
};

export type IPNote = {
  id: string;
  address: string;
  truncated: boolean;
  text: string;
  authorId: string;
  author: string;
  createdAt: string;
  mine: boolean;
};

export type AddressInvestigation = {
  cases: LinkedCase[];
  detections: LinkedDetection[];
  query: string;
  single: boolean;
  geo: string;
  asn?: number;
  asOrg: string;
  names: string[];
  firstSeen: string | null;
  lastSeen: string | null;
  events: number;
  bySource: NamedCount[];
  byAction: NamedCount[];
  rules: NamedCount[];
  ports: NamedCount[];
  servers: {
    environmentId: string;
    server: string;
    events: number;
    lastSeen: string;
  }[];
  recent: SecurityEvent[];
  requests: SecurityEvent[];
  blocks: MergedBlockLite[];
  responses: {
    id: string;
    rule: string;
    state: string;
    address: string;
    createdAt: string;
    expiresAt: string;
  }[];
  cloudflare: {
    id: string;
    zone: string;
    mode: string;
    value: string;
    state: string;
    expiresAt: string;
  }[];
  feedHits: { feed: string; action: string; network: string; note: string }[];
  matches: { feed: string; hits: number; lastSeen: string }[];
  alerts: {
    id: string;
    at: string;
    server: string;
    signature: string;
    severity: number;
    source: string;
    destination: string;
  }[];
  flows: {
    environmentId: string;
    server: string;
    ports: number[];
    bytesIn: number;
    bytesOut: number;
    connections: number;
    lastSeen: string;
  }[];
  notes: IPNote[];
  protected?: boolean;
  truncated: number;
  fullIpDays: number;
  canNote: boolean;
  canReverseDns: boolean;
  canBlock: boolean;
  generatedAt: string;
};

export type HostInvestigation = {
  cases: LinkedCase[];
  detections: LinkedDetection[];
  fileChanges: LinkedFileChange[];
  posture: ServerPosture | null;
  generatedAt: string;
  environmentId: string;
  server: string;
  state: string;
  controlling: string;
  rules: number;
  checkedAt: string | null;
  ruleSet: string;
  drift: string;
  findings: {
    id: string;
    kind: string;
    severity: string;
    title: string;
    status: string;
  }[];
  events24h: number;
  blocked24h: number;
  bySource: NamedCount[];
  attackers: Attacker[];
  blocks: number;
  alerts24h: number;
  signatures: NamedCount[];
  flows24h: {
    bytesIn: number;
    bytesOut: number;
    connections: number;
    remotes: number;
  };
  responses: number;
  changes: {
    id: string;
    kind: string;
    state: string;
    ruleSet: string;
    by: string;
    createdAt: string;
  }[];
};

export type PersonInvestigation = {
  user: string;
  byAction: NamedCount[];
  actions: { at: string; action: string; resource: string; outcome: string }[];
};

export type Attacker = {
  address: string;
  truncated: boolean;
  events: number;
  servers: number;
  sources: string[];
  lastSeen: string;
  geo: string;
  asn?: number;
  asOrg: string;
};

export type HuntQuery = {
  sources: string[];
  actions: string[];
  address: string;
  port: number;
  server: string;
  rule: string;
  text: string;
  status: number;
  hours: number;
};

export type HuntResult = {
  events: SecurityEvent[];
  more: boolean;
  facets: {
    sources: NamedCount[];
    actions: NamedCount[];
    servers: NamedCount[];
  };
  total: number;
};

export type Hunt = {
  id: string;
  name: string;
  description: string;
  query: HuntQuery;
  shared: boolean;
  ownerId: string;
  owner: string;
  version: number;
  mine: boolean;
};

export type ReportKind = "attacks" | "exposure" | "bans" | "hunt";

export type Schedule = {
  id: string;
  name: string;
  kind: ReportKind;
  huntId?: string;
  cadence: "daily" | "weekly" | "monthly";
  enabled: boolean;
  ownerId: string;
  owner: string;
  version: number;
  nextAt: string;
  lastAt: string | null;
  lastState: string;
  lastMessage: string;
};

export type ReportRun = {
  id: string;
  scheduleId: string;
  kind: ReportKind;
  title: string;
  from: string;
  to: string;
  sha256: string;
  size: number;
  redacted: boolean;
  createdAt: string;
};

export type ReportsView = {
  kinds: ReportKind[];
  schedules: Schedule[];
  runs: ReportRun[];
  canSchedule: boolean;
};

export type Report = {
  kind: ReportKind;
  title: string;
  scope: string;
  from: string;
  to: string;
  generatedAt: string;
  summary: { label: string; value: string }[];
  tables: {
    name: string;
    columns: string[];
    rows: string[][];
    more: boolean;
  }[];
  notes: string[];
};

export const emptyHunt = (): HuntQuery => ({
  sources: [],
  actions: [],
  address: "",
  port: 0,
  server: "",
  rule: "",
  text: "",
  status: 0,
  hours: 24,
});

export const huntHours = [
  [1, "Last Hour"],
  [24, "Last 24 Hours"],
  [168, "Last 7 Days"],
  [720, "Last 30 Days"],
] as const;

export const reportDays = [
  [1, "Last Day"],
  [7, "Last 7 Days"],
  [30, "Last 30 Days"],
  [90, "Last 90 Days"],
  [365, "Last Year"],
] as const;

export const reportKinds: { id: ReportKind; label: string }[] = [
  { id: "attacks", label: "Attacks" },
  { id: "exposure", label: "Exposure" },
  { id: "bans", label: "Bans" },
  { id: "hunt", label: "Saved Hunt" },
];

export const reportKindLabel = (k: string) =>
  reportKinds.find((x) => x.id === k)?.label ?? k;

export const cadenceLabel = (c: string) =>
  ({ daily: "Daily", weekly: "Weekly", monthly: "Monthly" })[c] ?? c;

/** huntParams turns a hunt into the query string GET /firewall/hunt reads,
 * leaving out empty filters. */
export function huntParams(q: HuntQuery, extra: Record<string, string> = {}) {
  const p = new URLSearchParams();
  if (q.sources.length) p.set("sources", q.sources.join(","));
  if (q.actions.length) p.set("actions", q.actions.join(","));
  if (q.address.trim()) p.set("address", q.address.trim());
  if (q.port > 0) p.set("port", String(q.port));
  if (q.server) p.set("server", q.server);
  if (q.rule.trim()) p.set("rule", q.rule.trim());
  if (q.text.trim()) p.set("text", q.text.trim());
  if (q.status > 0) p.set("status", String(q.status));
  p.set("hours", String(q.hours));
  for (const [k, v] of Object.entries(extra)) p.set(k, v);
  return p.toString();
}

/** huntSummary words a hunt's filters for a list. */
export function huntSummary(q: HuntQuery, label: (s: string) => string) {
  const parts: string[] = [];
  if (q.sources.length) parts.push(q.sources.map(label).join(", "));
  if (q.actions.length) parts.push(q.actions.join(", "));
  if (q.address) parts.push(q.address);
  if (q.port) parts.push(`port ${q.port}`);
  if (q.rule) parts.push(`rule "${q.rule}"`);
  if (q.text) parts.push(`"${q.text}"`);
  if (q.status) parts.push(`status ${q.status}`);
  const hours = huntHours.find(([h]) => h === q.hours)?.[1] ?? `${q.hours}h`;
  parts.push(hours.toLowerCase());
  return parts.join(" · ");
}

const ipv4 = /^(\d{1,3})(\.\d{1,3}){3}(\/\d{1,2})?$/;
const ipv6 = /^[0-9a-f:]+(\/\d{1,3})?$/i;

/** looksLikeAddress checks an address or range before asking Core. */
export function looksLikeAddress(s: string) {
  const v = s.trim();
  if (ipv4.test(v)) {
    const [addr, bits] = v.split("/");
    if (addr.split(".").some((o) => Number(o) > 255)) return false;
    return bits === undefined || Number(bits) <= 32;
  }
  return ipv6.test(v) && v.includes(":");
}

/** bytesText shows a byte count. */
export function bytesText(n: number) {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${i === 0 ? n : n.toFixed(1)} ${units[i]}`;
}

/** scheduleStateText words a schedule's last run, never by colour alone. */
export function scheduleStateText(s: Schedule): { text: string; tone: Tone } {
  if (!s.enabled) return { text: "Paused", tone: "neutral" };
  switch (s.lastState) {
    case "done":
      return { text: "Last Run Done", tone: "good" };
    case "failed":
      return { text: "Last Run Failed", tone: "bad" };
    case "skipped":
      return { text: "Last Run Skipped", tone: "warn" };
  }
  return { text: "Not Run Yet", tone: "neutral" };
}

/** firewallAlert keeps the alerts the Alerts tab shows: the firewall's,
 * CrowdSec's and Fail2ban's. */
export function firewallAlert(type: string) {
  return /^(firewall|crowdsec|fail2ban)_/.test(type);
}

const levelRank: Record<string, number> = { critical: 0, warning: 1, info: 2 };

/** sortAlerts puts the most severe open alerts first, newest first within
 * a level. */
export function sortAlerts<T extends { level: string; startedAt: string }>(
  list: T[],
): T[] {
  return [...list].sort(
    (a, b) =>
      (levelRank[a.level] ?? 3) - (levelRank[b.level] ?? 3) ||
      b.startedAt.localeCompare(a.startedAt),
  );
}

/** auditActionLabel reads an audit action key, such as
 * firewall.rules.apply, as words: "Rules Apply" (with its module when it
 * is not the firewall's own, "CrowdSec: Block"). */
export function auditActionLabel(action: string): string {
  const [module, ...rest] = action.split(".");
  const words = (rest.length ? rest : [module])
    .join(" ")
    .replace(/[_-]+/g, " ")
    .replace(/\b\w/g, (c) => c.toUpperCase());
  const prefix =
    module === "crowdsec"
      ? "CrowdSec: "
      : module === "fail2ban"
        ? "Fail2ban: "
        : "";
  return prefix + words;
}
