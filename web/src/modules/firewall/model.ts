// Firewall Management (docs/FIREWALL.md): types of /api/firewall and the
// page's pure logic, kept here so it has unit tests.
import type { CloudflareBots, CloudflareDNSAudit, Posture } from "./insight";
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
  trafficDns: boolean;
  /** Intrusion detection: read Suricata's and Zeek's logs, use Suricata's
   * flows for Traffic, keep the packets behind alerts. */
  ids: boolean;
  idsFlows: boolean;
  idsPackets: boolean;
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
  bots: CloudflareBots | null;
  dns: CloudflareDNSAudit | null;
  auditedAt: string | null;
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
  writes: boolean;
  sync: CloudflareSync;
};

export type CloudflareSync = {
  enabled: boolean;
  zones: string[];
  mode: string;
  max: number;
  by?: string;
  pushed: number;
  message?: string;
  at?: string;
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

/** collectChanges lists, in sentences, what saving next instead of before
 * changes on a Server. */
export function collectChanges(before: Collect, next: Collect): string[] {
  const out: string[] = [];
  if (next.proxyLog !== before.proxyLog)
    out.push(
      next.proxyLog
        ? "Start reading the proxy access log"
        : "Stop reading the proxy access log; counts already kept stay until they expire",
    );
  if (next.proxyPath.trim() !== before.proxyPath)
    out.push(
      next.proxyPath.trim()
        ? `Read ${next.proxyPath.trim()} from its end`
        : "Look in the usual places and at a running Traefik container",
    );
  if (next.traffic !== before.traffic)
    out.push(
      next.traffic
        ? `Start sampling traffic every ${next.trafficSeconds} seconds`
        : "Stop sampling traffic; records already kept stay until they expire",
    );
  else if (next.traffic && next.trafficSeconds !== before.trafficSeconds)
    out.push(`Sample traffic every ${next.trafficSeconds} seconds`);
  if (next.trafficDns !== before.trafficDns && (next.traffic || before.traffic))
    out.push(
      next.trafficDns
        ? "Start noting names from DNS answers"
        : "Stop noting names from DNS answers",
    );
  if (next.ids !== before.ids)
    out.push(
      next.ids
        ? "Start reading Suricata's and Zeek's logs"
        : "Stop reading Suricata's and Zeek's logs; alerts already kept stay until they expire",
    );
  if (next.idsFlows !== before.idsFlows)
    out.push(
      next.idsFlows
        ? "Use Suricata's flows for Traffic"
        : "Stop using Suricata's flows for Traffic",
    );
  if (next.idsPackets !== before.idsPackets)
    out.push(
      next.idsPackets
        ? "Keep the packet behind each alert"
        : "Stop keeping packets; packets already kept stay until they expire",
    );
  return out;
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
  posture: Posture;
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
  exposureSeconds: number;
  certDays: number;
  exposureScans: boolean;
  scanVantage: string;
  scanRate: number;
  scanConcurrency: number;
  scanApproval: "broad" | "always" | "never";
  scanApprovalGroups: string[];
  scanSelfApproval: boolean;
  ruleChanges: boolean;
  ruleWindowSeconds: number;
  ruleApproval: "broad" | "always" | "never";
  ruleApprovalGroups: string[];
  ruleSelfApproval: boolean;
  managementSources: string[];
  sshPorts: number[];
  activeResponse: boolean;
  responseApproval: "always" | "never";
  responseApprovalGroups: string[];
  responseSelfApproval: boolean;
  cloudflareWrites: boolean;
  cloudflareApproval: "always" | "never";
  cloudflareApprovalGroups: string[];
  cloudflareSelfApproval: boolean;
  underAttackHours: number;
  idsChanges: boolean;
  idsApproval: "broad" | "always" | "never";
  idsApprovalGroups: string[];
  idsSelfApproval: boolean;
  packetDays: number;
  idsAlertSeverity: number;
  summaryDays: number;
  reverseDns: boolean;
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
  "proxmox-firewall": "Proxmox VE Firewall",
  csf: "CSF",
  apf: "APF",
  windows: "Windows Firewall",
  opnsense: "OPNsense",
  pfsense: "pfSense",
  mikrotik: "MikroTik RouterOS",
  openwrt: "OpenWrt",
  hetzner: "Hetzner Cloud",
  digitalocean: "DigitalOcean",
  ovh: "OVHcloud",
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
  netflow: "Traffic",
  proxmox: "Proxmox sign-ins",
  appliance: "Log inputs",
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

/** FlowCount is traffic in both directions. */
export type FlowCount = {
  bytesIn: number;
  bytesOut: number;
  packetsIn: number;
  packetsOut: number;
  connections: number;
};

export type TrafficHost = {
  environmentId: string;
  name: string;
  state: string;
  message: string;
  conntrack: string;
  accounting: boolean;
  sockets: boolean;
  dns: string;
  connections: number;
  sampled: boolean;
  tookMillis: number;
  cpuMillis: number;
  memoryBytes: number;
  since: string | null;
  checkedAt: string | null;
  staleReason: string;
  collect: Collect;
  mayCollect: boolean;
  totals: FlowCount;
};

export type TrafficRemote = FlowCount & {
  address: string;
  truncated: boolean;
  names: string[];
  geo?: string;
  asn?: number;
  asOrg?: string;
  ports: number[];
  servers: number;
};

export type TrafficKey = FlowCount & {
  key: string;
  server?: string;
  proto?: string;
  direction?: string;
  remotes: number;
};

export type TrafficView = {
  servers: TrafficHost[];
  hours: number;
  start: string;
  end: string;
  step: "minute" | "hour";
  totals: FlowCount;
  remotes: number;
  series: (FlowCount & { at: string })[];
  talkers: TrafficRemote[];
  ports: TrafficKey[];
  processes: TrafficKey[];
  containers: TrafficKey[];
  countries: TrafficKey[];
  networks: TrafficKey[];
  newDestinations: SecurityEvent[];
  sampled: boolean;
  live: LiveInfo;
  geoip: boolean;
  generatedAt: string;
};

export type TrafficFlowRecord = FlowCount & {
  environmentId: string;
  server: string;
  direction: string;
  proto: string;
  remote: string;
  truncated: boolean;
  names: string[];
  port?: number;
  process?: string;
  container?: string;
  geo?: string;
  asn?: number;
  asOrg?: string;
  first: string;
  last: string;
};

/** trafficStateText words a Server's traffic sampler, never by colour
 * alone. */
export function trafficStateText(h: TrafficHost): { tone: Tone; text: string } {
  switch (h.state) {
    case "off":
      return { tone: "neutral", text: "Not collected" };
    case "ok":
      return { tone: "good", text: "Sampling" };
    case "unavailable":
      return { tone: "warn", text: "Cannot be sampled" };
    case "error":
      return { tone: "bad", text: "Sample failed" };
    case "unknown":
      return { tone: "unknown", text: "Not sampled yet" };
  }
  return { tone: "neutral", text: h.state };
}

/** directionLabel words a flow's direction as seen from the Server. */
export function directionLabel(d: string): string {
  return (
    {
      out: "Outgoing",
      in: "Incoming",
      local: "Local",
      forward: "Forwarded",
    }[d] ?? d
  );
}

/** trafficSources words what a sampler read. */
export function trafficSources(h: TrafficHost): string {
  const parts: string[] = [];
  if (h.conntrack === "procfs") parts.push("Connection tracking");
  else if (h.conntrack === "conntrack") parts.push("conntrack tool");
  if (h.sockets) parts.push("sockets");
  if (h.dns === "on") parts.push("DNS answers");
  return parts.join(", ") || "-";
}

/** remoteLabel is an address with the names DNS answers gave it. */
export function remoteLabel(r: {
  address?: string;
  remote?: string;
  names: string[];
}): string {
  const a = r.address ?? r.remote ?? "";
  return r.names.length ? `${r.names[0]} (${a})` : a;
}

/** scrubEnd is the end of a Traffic window moved back by `back` windows
 * of `hours` from now. */
export function scrubEnd(now: number, hours: number, back: number): string {
  return new Date(now - back * hours * 3600_000).toISOString();
}

/** maxScrub is how many windows back the time scrubber reaches: two days
 * of hours, 30 days, or four weeks (Core reads at most 31 days back). */
export const maxScrub = (hours: number) =>
  hours >= 168 ? 3 : hours >= 24 ? 29 : 47;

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
      new_destination: "New destination",
    }[action] ?? action
  );
}

// ---- Exposure (FW4) ----

export type OwnedAddress = {
  address: string;
  proofs: string[];
  interface?: string;
  seen: string;
  conflict?: string;
};

export type ExposurePort = {
  proto: string;
  port: number;
  binds: string[];
  process: string;
  container: string;
  published: boolean;
  observed: string[];
  declared: string[];
  status: "both" | "observed" | "declared";
  scan: string;
  scanAt: string | null;
  exposed: boolean;
};

export type ExpectedPort = { proto: string; port: number; note: string };

export type ExposureServer = {
  environmentId: string;
  name: string;
  state: string;
  message: string;
  checkedAt: string | null;
  proxy: boolean;
  addresses: OwnedAddress[];
  ports: ExposurePort[];
  routers: { name: string; container: string; hosts: string[]; tls: boolean }[];
  routes: {
    container: string;
    level: string;
    detail: string;
    source: string;
  }[];
  expected: ExpectedPort[];
  lastScanAt: string | null;
  mayReview: boolean;
};

export type DNSRow = {
  name: string;
  type: string;
  content: string;
  proxied: boolean;
  zone: string;
  environmentId: string;
  server: string;
};

export type ExposureView = {
  servers: ExposureServer[];
  records: DNSRow[];
  dnsProblems: string[];
  open: number;
  high: number;
  scans: {
    enabled: boolean;
    vantage: string;
    vantageName: string;
    vantageScanner: boolean;
    mayScan: boolean;
    approval: string;
    rate: number;
    concurrency: number;
    busy: boolean;
  };
  mayReview: boolean;
  checkedAt: string;
};

export type Finding = {
  id: string;
  environmentId: string;
  server: string;
  kind: string;
  key: string;
  severity: "low" | "medium" | "high";
  title: string;
  detail: string;
  status: "open" | "acknowledged" | "suppressed" | "resolved";
  ownerId: string;
  ownerName: string;
  until: string | null;
  note: string;
  firstSeen: string;
  lastSeen: string;
  resolvedAt: string | null;
  updatedBy: string;
  version: number;
  mayChange: boolean;
};

export type ScanTargetPlan = {
  environmentId: string;
  server: string;
  address: string;
  proofs: string[];
  ports: number[];
  names: string[];
};

export type ScanPlan = {
  vantage: string;
  vantageName: string;
  targets: ScanTargetPlan[];
  refused: {
    environmentId: string;
    server: string;
    address?: string;
    reason: string;
  }[];
  portCount: number;
  broad: boolean;
  needsApproval: boolean;
  notes: string[];
  rate: number;
  concurrency: number;
  seconds: number;
  digest: string;
};

export type ScanRun = {
  id: string;
  state: string;
  vantage: string;
  vantageName: string;
  targets: ScanTargetPlan[];
  profile: string;
  portCount: number;
  approvalId: string;
  message: string;
  source: string;
  notes: string[];
  attempted: number;
  open: number;
  skipped: number;
  requestedByName: string;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  mayStop: boolean;
  results?: {
    environmentId: string;
    address: string;
    port: number;
    state: string;
    banner: string;
    tls: {
      name: string;
      subject: string;
      issuer: string;
      notAfter: string;
      trusted: boolean;
      problem: string;
      error: string;
    } | null;
    checkedAt: string;
  }[];
};

/** portStatusText words a port's declared-against-observed status. */
export function portStatusText(s: string): string {
  return (
    {
      both: "Declared and Observed",
      observed: "Observed Only",
      declared: "Declared Only",
    }[s] ?? s
  );
}

/** portStatusTone is the tone that repeats the status; never alone. */
export function portStatusTone(s: string): "good" | "warn" | "neutral" {
  return s === "both" ? "good" : s === "observed" ? "warn" : "neutral";
}

export const findingKinds: Record<string, string> = {
  unexpected_port: "Unexpected Port",
  outside_proxy: "Outside the Proxy",
  cert_expiring: "Certificate Expiring",
  dns_origin: "DNS Reveals the Origin",
};

export function findingStatusText(s: string): string {
  return (
    {
      open: "Open",
      acknowledged: "Acknowledged",
      suppressed: "Suppressed",
      resolved: "Resolved",
    }[s] ?? s
  );
}

export function scanStateText(s: string): string {
  return (
    {
      approval: "Waiting for Approval",
      queued: "Queued",
      running: "Running",
      done: "Done",
      failed: "Failed",
      stopped: "Stopped",
      rejected: "Rejected",
    }[s] ?? s
  );
}

export function proofText(p: string): string {
  return p === "connection"
    ? "Agent connected from it"
    : p === "interface"
      ? "On a network interface"
      : p;
}

/** holdChoices are the end dates offered when acknowledging or
 * suppressing a finding, at most a year ahead. */
export function holdUntil(days: number, now = Date.now()): string {
  const d = Math.min(Math.max(days, 1), 365);
  return new Date(now + d * 86400_000).toISOString();
}

/** confirmMatches reports whether typed addresses are exactly the plan's
 * targets (order, spaces and commas do not matter). */
export function confirmMatches(typed: string, plan: ScanPlan): boolean {
  const got = new Set(
    typed
      .split(/[\s,]+/)
      .map((s) => s.trim())
      .filter(Boolean),
  );
  const want = new Set(plan.targets.map((t) => t.address));
  if (got.size !== want.size) return false;
  for (const a of want) if (!got.has(a)) return false;
  return true;
}

/** parsePorts reads "22, 80, 8000-8010" into sorted unique ports, or an
 * error. */
export function parsePorts(s: string): { ports: number[]; error: string } {
  const out = new Set<number>();
  for (const part of s.split(/[\s,]+/).filter(Boolean)) {
    const m = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(part);
    if (!m) return { ports: [], error: `“${part}” is not a port or range.` };
    const a = Number(m[1]),
      b = m[2] ? Number(m[2]) : a;
    if (a < 1 || b > 65535 || b < a)
      return { ports: [], error: "Ports are 1 to 65535." };
    for (let p = a; p <= b; p++) {
      out.add(p);
      if (out.size > 1024) return { ports: [], error: "At most 1,024 ports." };
    }
  }
  return { ports: [...out].sort((x, y) => x - y), error: "" };
}

export type GraphNode = {
  id: string;
  label: string;
  kind: string;
  badge?: string;
  outlined?: boolean;
};
export type GraphEdge = {
  id: string;
  from: string;
  to: string;
  label?: string;
  dashed?: boolean;
  faint?: boolean;
};

/** exposureGraph lays out the internet, DNS names, Servers' verified
 * addresses, their ports and what is behind them. Each port carries its
 * status in words (the badge); declared-only ports are outlined and
 * reached by dashed edges. */
export function exposureGraph(
  view: ExposureView,
  server = "",
): { nodes: GraphNode[]; edges: GraphEdge[] } {
  const nodes: GraphNode[] = [
    { id: "internet", label: "Internet", kind: "Outside" },
  ];
  const edges: GraphEdge[] = [];
  const seen = new Set(["internet"]);
  const node = (n: GraphNode) => {
    if (!seen.has(n.id)) {
      seen.add(n.id);
      nodes.push(n);
    }
  };
  const edge = (e: GraphEdge) => {
    if (!edges.some((x) => x.id === e.id)) edges.push(e);
  };
  const servers = view.servers.filter(
    (s) => !server || s.environmentId === server,
  );
  for (const s of servers) {
    const sid = "server:" + s.environmentId;
    node({ id: sid, label: s.name, kind: "Server" });
    const addrIds: string[] = [];
    for (const a of s.addresses) {
      const id = "addr:" + a.address;
      addrIds.push(id);
      node({
        id,
        label: a.address,
        kind: "Verified Address",
        badge: a.conflict ? "Claimed twice" : undefined,
      });
      edge({ id: sid + ">" + id, from: id, to: sid });
    }
    if (!addrIds.length)
      edge({
        id: "internet>" + sid,
        from: "internet",
        to: sid,
        dashed: true,
        label: "No verified address",
      });
    for (const r of view.records.filter(
      (r) => r.environmentId === s.environmentId,
    )) {
      const id = "dns:" + r.name;
      node({
        id,
        label: r.name,
        kind: r.proxied ? "DNS, Proxied" : "DNS Only",
      });
      edge({ id: "internet>" + id, from: "internet", to: id });
      edge({
        id: id + ">addr:" + r.content,
        from: id,
        to: "addr:" + r.content,
      });
    }
    for (const id of addrIds)
      if (!edges.some((e) => e.to === id))
        edge({ id: "internet>" + id, from: "internet", to: id });
    for (const p of s.ports) {
      if (!p.exposed && p.status !== "declared") continue;
      const pid = `port:${s.environmentId}:${p.proto}/${p.port}`;
      node({
        id: pid,
        label: `${p.port}/${p.proto}`,
        kind: p.container || p.process || "Port",
        // A short word fits the node; the table carries the full status.
        badge:
          p.status === "both"
            ? "Expected"
            : p.status === "declared"
              ? "Not Seen"
              : "Unexpected",
        outlined: p.status === "declared",
      });
      edge({
        id: sid + ">" + pid,
        from: sid,
        to: pid,
        dashed: p.status === "declared",
      });
      if (p.container) {
        const cid = `ct:${s.environmentId}:${p.container}`;
        node({ id: cid, label: p.container, kind: "Container" });
        edge({ id: pid + ">" + cid, from: pid, to: cid });
      }
    }
    for (const r of s.routes) {
      const cid = `ct:${s.environmentId}:${r.container}`;
      node({ id: cid, label: r.container, kind: "Container" });
      edge({
        id: sid + ">route>" + cid,
        from: sid,
        to: cid,
        label: "Proxy route",
        faint: true,
      });
    }
  }
  return { nodes, edges };
}
