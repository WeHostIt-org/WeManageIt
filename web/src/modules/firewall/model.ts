// Firewall Management (docs/FIREWALL.md): types of /api/firewall and the
// page's pure logic, kept here so it has unit tests.
import type { Tone } from "../../components/workspace";
import { formatTime } from "../../lib/datetime";

export type EngineBrief = { id: string; state: string; version?: string };

export type HostSummary = {
  environmentId: string;
  name: string;
  state: string;
  message: string;
  controlling: string;
  engines: EngineBrief[];
  rules: number;
  conflicts: string[];
  checkedAt: string | null;
  changedAt: string | null;
  tookMillis: number;
  agentOnline: boolean;
  staleReason: string;
};

export type LiveInfo = {
  on: boolean;
  maxAgeSeconds: number;
  backgroundSeconds: number;
};

export type SecurityEvent = {
  id: number;
  at: string;
  source: string;
  action: string;
  srcIp: string;
  dstIp: string;
  truncated: boolean;
  port?: number;
  proto: string;
  rule: string;
  environmentId?: string;
  server?: string;
  geo: string;
  asn?: number;
  asOrg: string;
  weight: number;
  host?: string;
  method?: string;
  path?: string;
  status?: number;
  userAgent?: string;
};

/** Collect is what Firewall Management collects on a Server. */
export type Collect = {
  environmentId: string;
  proxyLog: boolean;
  proxyPath: string;
  traffic: boolean;
  trafficSeconds: number;
  version: number;
  updatedAt?: string;
  updatedBy?: string;
};

export type ProxyCount = {
  requests: number;
  s2xx: number;
  s3xx: number;
  s4xx: number;
  s5xx: number;
  denied: number;
  authFailed: number;
  rateLimited: number;
  bytes: number;
  avgMs: number;
};

export type ProxyHost = {
  environmentId: string;
  name: string;
  state: string;
  message: string;
  source: string;
  format: string;
  pangolin: boolean;
  checkedAt: string | null;
  okAt: string | null;
  staleReason: string;
  collect: Collect;
  mayCollect: boolean;
  totals: ProxyCount;
};

export type KeyCount = { key: string; count: number; geo?: string };

export type ProxyView = {
  servers: ProxyHost[];
  hours: number;
  totals: ProxyCount;
  series: (ProxyCount & { at: string })[];
  step: "minute" | "hour";
  routers: (ProxyCount & {
    router: string;
    server: string;
    perMinute: number;
  })[];
  topPaths: KeyCount[];
  topAgents: KeyCount[];
  topClients: KeyCount[];
  spikes: string[];
  recent: SecurityEvent[];
  live: LiveInfo;
  generatedAt: string;
};

export type CloudflareZone = {
  id: string;
  name: string;
  status: string;
  paused: boolean;
  plan: string;
  securityLevel: string;
  events: number;
  message: string;
  checkedAt: string | null;
  cursor: string | null;
};

export type CloudflareConnection = {
  id: string;
  name: string;
  state: string;
  message: string;
  checkedAt: string | null;
  okAt: string | null;
  revision: number;
  zones: CloudflareZone[];
};

export type CloudflareView = {
  connections: CloudflareConnection[];
  actions: Record<string, number>;
  hourly: { at: string; blocked: number; challenged: number; other: number }[];
  topRules: KeyCount[];
  topCountries: KeyCount[];
  topHosts: KeyCount[];
  topPaths: KeyCount[];
  topSources: KeyCount[];
  recent: SecurityEvent[];
  seconds: number;
  generatedAt: string;
};

/** proxyStateText words a proxy log's state, never by colour alone. */
export function proxyStateText(h: ProxyHost): { tone: Tone; text: string } {
  if (!h.collect.proxyLog) return { tone: "neutral", text: "Turned off" };
  switch (h.state) {
    case "ok":
      return {
        tone: "good",
        text: h.pangolin ? "Reading Pangolin's Traefik" : "Reading Traefik",
      };
    case "not_found":
      return { tone: "neutral", text: "No proxy found" };
    case "unavailable":
      return { tone: "warn", text: "Cannot be read" };
    case "error":
      return { tone: "bad", text: "Read failed" };
    case "unknown":
      return { tone: "unknown", text: "Not read yet" };
  }
  return { tone: "neutral", text: h.state };
}

/** share is n of total as a whole percentage, or "-" without a total. */
export function share(n: number, total: number): string {
  if (!total) return "-";
  const p = (n / total) * 100;
  return (p > 0 && p < 1 ? "<1" : String(Math.round(p))) + "%";
}

/** validProxyPath mirrors Core's check of an access log path. */
export function validProxyPath(p: string): boolean {
  const s = p.trim();
  if (!s) return true;
  if (s.length > 200 || !/^[A-Za-z0-9._/-]+$/.test(s)) return false;
  if (!/^\/(var\/log|opt|srv)\//.test(s) || !/\.(log|json)$/.test(s))
    return false;
  return (
    !s.split("/").some((part) => part === "." || part === "..") &&
    !s.includes("//")
  );
}

/** cloudflareStateText words a connection's state. */
export function cloudflareStateText(state: string): {
  tone: Tone;
  text: string;
} {
  switch (state) {
    case "ok":
      return { tone: "good", text: "Read" };
    case "warning":
      return { tone: "warn", text: "Partly read" };
    case "error":
      return { tone: "bad", text: "Read failed" };
  }
  return { tone: "unknown", text: "Not read yet" };
}

export type Talker = {
  address?: string;
  port?: number;
  proto?: string;
  events: number;
  geo?: string;
  asn?: number;
  asOrg?: string;
};

export type HourPoint = { at: string; blocked: number; allowed: number };

export type Overview = {
  servers: HostSummary[];
  reading: number;
  unavailable: number;
  conflicts: number;
  rules: number;
  blocked: number;
  events24h: number;
  blocked24h: number;
  engines: { id: string; active: number; inactive: number; problems: number }[];
  topSources: Talker[];
  topPorts: Talker[];
  hourly: HourPoint[];
  recent: SecurityEvent[];
  live: LiveInfo;
  geoip: boolean;
  generatedAt: string;
};

export type FirewallRule = {
  engine: string;
  family?: string;
  table?: string;
  chain?: string;
  direction?: string;
  action: string;
  target?: string;
  proto?: string;
  source?: string;
  destination?: string;
  ports?: string;
  sourcePorts?: string;
  inInterface?: string;
  outInterface?: string;
  state?: string;
  comment?: string;
  log?: boolean;
  set?: string;
  nativeId?: string;
  native?: string;
  expressed: boolean;
  packets?: number;
  bytes?: number;
  members?: string[];
};

export type FirewallEngine = {
  id: string;
  state: string;
  version?: string;
  backend?: string;
  message?: string;
  capabilities: string[];
  policies: { scope: string; direction: string; policy: string }[] | null;
  rules: number;
};

export type PublishedPort = {
  container: string;
  hostIp?: string;
  hostPort: number;
  port: number;
  proto: string;
};

export type HostView = HostSummary & {
  hostManagement: boolean;
  engineDetails: FirewallEngine[];
  ruleList: FirewallRule[];
  published: PublishedPort[];
  truncated: boolean;
  logSource: string;
  droppedEvents: number;
  recent: SecurityEvent[];
  live: LiveInfo;
  generatedAt: string;
};

export type Block = {
  address: string;
  source: string;
  environmentId: string;
  server: string;
  detail: string;
  since: string | null;
  until: string | null;
};

export type MergedBlock = {
  address: string;
  sources: string[];
  servers: number;
  places: Block[];
  geo: string;
  asn?: number;
  asOrg: string;
  since: string | null;
};

export type BlocksView = {
  blocks: MergedBlock[];
  more: boolean;
  sources: { name: string; ok: boolean; blocks: number; error?: string }[];
};

export type FirewallSettings = {
  live: boolean;
  backgroundSeconds: number;
  readLogs: boolean;
  eventDays: number;
  fullIpDays: number;
  eventsPerMinute: number;
  sources: Record<string, boolean>;
  geoip: boolean;
  geoipMirror: string;
  countDays: number;
  cloudflareSeconds: number;
  version: number;
};

export type GeoDatabase = {
  kind: string;
  release: string;
  source: string;
  licence: string;
  ranges: number;
  fetchedAt: string;
};

export type SettingsView = FirewallSettings & {
  geoipDatabases: GeoDatabase[];
};

export const engineLabels: Record<string, string> = {
  nftables: "nftables",
  ufw: "UFW",
  iptables: "iptables",
  ip6tables: "ip6tables",
  firewalld: "firewalld",
  docker: "Docker",
  fail2ban: "Fail2ban",
  crowdsec: "CrowdSec",
};
export const engineLabel = (id: string) => engineLabels[id] ?? id;

export const sourceLabels: Record<string, string> = {
  host_fw: "Host firewall",
  fail2ban: "Fail2ban",
  crowdsec: "CrowdSec",
  pangolin: "Pangolin",
  cloudflare: "Cloudflare",
  traefik: "Traefik",
  ids: "Intrusion detection",
};
export const sourceLabel = (id: string) => sourceLabels[id] ?? id;

/** stateText words a Server's firewall state, never by colour alone. */
export function stateText(
  state: string,
  message = "",
): { tone: Tone; text: string } {
  switch (state) {
    case "ok":
      return { tone: "good", text: "Read" };
    case "unavailable":
      return { tone: "warn", text: message || "Cannot be read" };
    case "error":
      return { tone: "bad", text: message || "Read failed" };
    case "unknown":
      return { tone: "unknown", text: "Not read yet" };
  }
  return { tone: "neutral", text: state };
}

/** engineStateText words an engine's state. */
export function engineStateText(state: string): { tone: Tone; text: string } {
  switch (state) {
    case "ok":
      return { tone: "good", text: "Active" };
    case "inactive":
      return { tone: "neutral", text: "Inactive" };
    case "not_installed":
      return { tone: "neutral", text: "Not installed" };
    case "unavailable":
      return { tone: "warn", text: "Cannot be read" };
    case "error":
      return { tone: "bad", text: "Error" };
  }
  return { tone: "unknown", text: state };
}

/** Freshness of data read at checkedAt, at now: fresh within maxAge
 * seconds (5 for live views), else stale with the reason Core gave. */
export function freshness(
  checkedAt: string | null,
  now: number,
  maxAgeSeconds = 5,
  reason = "",
): { fresh: boolean; ageSeconds: number | null; text: string } {
  if (!checkedAt)
    return { fresh: false, ageSeconds: null, text: reason || "Not read yet" };
  const age = Math.max(0, Math.round((now - Date.parse(checkedAt)) / 1000));
  if (age <= maxAgeSeconds)
    return { fresh: true, ageSeconds: age, text: `Updated ${age} s ago` };
  return {
    fresh: false,
    ageSeconds: age,
    text: `Updated ${ageWords(age)} ago` + (reason ? `. ${reason}` : ""),
  };
}

function ageWords(s: number) {
  if (s < 90) return `${s} s`;
  if (s < 5400) return `${Math.round(s / 60)} min`;
  if (s < 172800) return `${Math.round(s / 3600)} h`;
  return `${Math.round(s / 86400)} days`;
}

/** The refresh interval choices for live views, in seconds. */
export const intervals = [1, 2, 3, 5] as const;
const intervalKey = "wmi.firewall.interval";

/** storedInterval reads this browser's chosen interval (2 s by default). */
export function storedInterval(
  storage: Pick<Storage, "getItem"> | undefined = globalThis.localStorage,
): number {
  const n = Number(storage?.getItem(intervalKey));
  return (intervals as readonly number[]).includes(n) ? n : 2;
}

export function storeInterval(
  n: number,
  storage: Pick<Storage, "setItem"> | undefined = globalThis.localStorage,
) {
  if ((intervals as readonly number[]).includes(n))
    storage?.setItem(intervalKey, String(n));
}

/** ruleMatch words what a rule matches, in its own terms. */
export function ruleMatch(r: FirewallRule): string {
  const parts: string[] = [];
  if (r.proto) parts.push(r.proto.toUpperCase());
  if (r.ports) parts.push("port " + r.ports);
  if (r.source) parts.push("from " + r.source);
  if (r.set) parts.push("from set " + r.set);
  if (r.destination) parts.push("to " + r.destination);
  if (r.inInterface) parts.push("in on " + r.inInterface);
  if (r.outInterface) parts.push("out on " + r.outInterface);
  if (r.state) parts.push(r.state.toLowerCase());
  return parts.join(", ") || "Everything";
}

/** actionTone says how a rule's action reads. */
export function actionTone(action: string): Tone {
  if (action === "accept") return "good";
  if (action === "drop" || action === "reject") return "bad";
  return "neutral";
}

/** filterRules narrows rules to a search over their words and native
 * text, and optionally to one engine. */
export function filterRules(
  rules: FirewallRule[],
  query: string,
  engine = "",
): FirewallRule[] {
  const q = query.trim().toLowerCase();
  return rules.filter(
    (r) =>
      (!engine || r.engine === engine) &&
      (!q ||
        [r.chain, r.action, ruleMatch(r), r.native, r.comment]
          .join(" ")
          .toLowerCase()
          .includes(q)),
  );
}

/** hourBars turns hourly points into the chart's categories and series. */
export function hourBars(points: HourPoint[]) {
  return {
    categories: points.map((p) =>
      formatTime(p.at, { hour: "2-digit", minute: "2-digit" }),
    ),
    blocked: points.map((p) => p.blocked),
    allowed: points.map((p) => p.allowed),
  };
}

/** eventAction words an event's action. */
export function eventAction(action: string): string {
  return (
    {
      block: "Blocked",
      allow: "Allowed",
      log: "Logged",
      ban: "Banned",
      unban: "Unbanned",
      expire: "Expired",
      ruleset_changed: "Rules changed",
      denied: "Denied",
      auth_failed: "Sign-in refused",
      rate_limited: "Rate limited",
      challenge: "Challenged",
    }[action] ?? action
  );
}
