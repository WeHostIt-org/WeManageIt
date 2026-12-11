// Intrusion detection (FW7, docs/FIREWALL.md#intrusion-detection): the
// models of the Intrusion Detection tab and the words for its states, so
// nothing is told by colour alone.
import type { Collect } from "./model";
import type { DiffLine, RuleSetServer } from "./rulesets";

type Tone = "good" | "warn" | "bad" | "neutral" | "unknown";

export type IDSEngine = {
  engine: "suricata" | "zeek" | string;
  state: string;
  mode?: string;
  container?: string;
  image?: string;
  interface?: string;
  rulesLoaded?: number;
  rulesFailed?: number;
  lastLog?: string;
  message?: string;
};

export type IDSManaged = {
  writable: boolean;
  message?: string;
  digest: string;
  pending?: { changeId: string; until: string };
  confirmed?: string;
  lastRollback?: { changeId: string; at: string; reason: string; ok: boolean };
};

export type IDSHost = {
  environmentId: string;
  name: string;
  state: string;
  message: string;
  engines: IDSEngine[];
  collect: Collect;
  checkedAt: string | null;
  lastAlertAt: string | null;
  alerting: boolean;
  dropped: number;
  // cappedAt: the Server reached today's storage cap; more is counted, not kept.
  cappedAt: string | null;
  staleReason: string;
  ruleSetId: string;
  ruleSetName: string;
  ruleSetVersion: number;
  appliedVersion: number;
  drift: string;
  managed: IDSManaged | null;
  open: IDSChange | null;
  mayCollect: boolean;
  mayChange: boolean;
};

export type IDSPoint = {
  at: string;
  high: number;
  medium: number;
  low: number;
};

export type IDSSignature = {
  sid: number;
  signature: string;
  category: string;
  severity: number;
  alerts: number;
  servers: number;
  sources: number;
  lastAt: string;
};

export type IDSFingerprint = {
  environmentId: string;
  server: string;
  kind: string;
  fingerprint: string;
  firstSeen: string;
  lastSeen: string;
  seen: number;
  sampleName: string;
  new: boolean;
};

export type DNSAnomaly = {
  id: string;
  environmentId: string;
  server: string;
  at: string;
  kind: "long_name" | "high_entropy" | "nxdomain_burst" | string;
  client: string;
  name: string;
  score: number;
  seen: number;
  truncated: boolean;
};

export type IDSView = {
  hours: number;
  start: string;
  end: string;
  servers: IDSHost[];
  totals: {
    alerts: number;
    high: number;
    medium: number;
    low: number;
    servers: number;
    sources: number;
  };
  points: IDSPoint[];
  signatures: IDSSignature[];
  fingerprints: IDSFingerprint[];
  anomalies: DNSAnomaly[];
  changes: boolean;
  mayRules: boolean;
  mayEvidence: boolean;
  coverage: string;
};

export type IDSAlert = {
  id: string;
  environmentId: string;
  server: string;
  at: string;
  engine: string;
  gid: number;
  sid: number;
  rev: number;
  signature: string;
  category: string;
  severity: number;
  action: string;
  srcIp: string;
  srcPort: number;
  dstIp: string;
  dstPort: number;
  proto: string;
  appProto: string;
  communityId: string;
  name: string;
  ja3: string;
  ja4: string;
  truncated: boolean;
  hasPacket: boolean;
  geo: string;
  asn: number;
  asOrg: string;
};

export type IDSRecord = {
  environmentId: string;
  server: string;
  at: string;
  engine: string;
  kind: "dns" | "tls" | "http" | string;
  client: string;
  serverAddress: string;
  port: number;
  name: string;
  rcode: string;
  qtype: string;
  ja3: string;
  ja3s: string;
  ja4: string;
  method: string;
  status: number;
  userAgent: string;
};

export type IDSAlertDetail = IDSAlert & {
  packetLength: number;
  records: IDSRecord[];
  mayEvidence: boolean;
};

export type IDSSuppress = { sid: number; track: string; network: string };
export type IDSThreshold = {
  sid: number;
  type: string;
  track: string;
  count: number;
  seconds: number;
};
export type IDSCustom = {
  sid: number;
  rev: number;
  message: string;
  proto: string;
  source: string;
  sourcePort: string;
  dest: string;
  destPort: string;
  content?: string;
  noCase?: boolean;
  priority: number;
};

export type IDSRuleset = {
  disabledGroups: string[];
  disabled: number[];
  suppress: IDSSuppress[];
  thresholds: IDSThreshold[];
  custom: IDSCustom[];
};

export type IDSRuleSet = {
  id: string;
  name: string;
  description: string;
  ruleset: IDSRuleset;
  digest: string;
  version: number;
  summary: string[];
  servers: RuleSetServer[];
  updatedBy: string;
  updatedAt: string;
  archived: boolean;
};

export type IDSChangePreview = {
  environmentId: string;
  server: string;
  ruleSetId: string;
  ruleSetName: string;
  ruleSetVersion: number;
  diff: DiffLine[];
  added: number;
  removed: number;
  summary: string[];
  broad: boolean;
  broadReasons: string[];
  needsApproval: boolean;
  windowSeconds: number;
  confirmMode: "auto" | "manual";
  updateSources: boolean;
  unchanged: boolean;
  warnings: string[];
  digest: string;
  confirmServer: string;
  confirmRuleSet: string;
};

export type IDSChange = {
  id: string;
  environmentId: string;
  server: string;
  ruleSetId: string;
  ruleSetName: string;
  ruleSetVersion: number;
  state: string;
  updateSources: boolean;
  diff: DiffLine[];
  windowSeconds: number;
  confirmMode: "auto" | "manual";
  broad: boolean;
  broadReasons: string[];
  message: string;
  rulesLoaded: number;
  rulesFailed: number;
  requestedBy: string;
  requestedByName: string;
  answeredBy: string;
  createdAt: string;
  appliedAt: string | null;
  until: string | null;
  finishedAt: string | null;
};

/** The ET Open groups a rule set may turn off; Core refuses others. */
export const idsGroups = [
  "emerging-adware_pup",
  "emerging-chat",
  "emerging-dns",
  "emerging-games",
  "emerging-hunting",
  "emerging-icmp_info",
  "emerging-inappropriate",
  "emerging-info",
  "emerging-p2p",
  "emerging-policy",
  "emerging-scan",
  "emerging-tor",
  "emerging-user_agents",
  "emerging-voip",
] as const;

export const idsProtocols = [
  "tcp",
  "udp",
  "icmp",
  "ip",
  "http",
  "tls",
  "dns",
  "ssh",
] as const;

/** The first SID a custom signature may use. */
export const customSIDMin = 1_000_000;

export function emptyIDSRuleset(): IDSRuleset {
  return {
    disabledGroups: [],
    disabled: [],
    suppress: [],
    thresholds: [],
    custom: [],
  };
}

/** groupLabel turns emerging-user_agents into "User Agents". */
export function groupLabel(g: string): string {
  return g
    .replace(/^emerging-/, "")
    .split(/[_-]/)
    .map((w) =>
      w === "p2p" || w === "pup"
        ? w.toUpperCase()
        : w[0].toUpperCase() + w.slice(1),
    )
    .join(" ");
}

/** severityText names a Suricata severity: 1 is high. */
export function severityText(sev: number): { tone: Tone; text: string } {
  switch (sev) {
    case 1:
      return { tone: "bad", text: "High" };
    case 2:
      return { tone: "warn", text: "Medium" };
    case 3:
    case 4:
      return { tone: "neutral", text: "Low" };
  }
  return { tone: "unknown", text: "Unknown" };
}

/** engineText says what an engine is doing, in words. */
export function engineText(e: IDSEngine): { tone: Tone; text: string } {
  const name =
    e.engine === "suricata"
      ? "Suricata"
      : e.engine === "zeek"
        ? "Zeek"
        : e.engine;
  switch (e.state) {
    case "running":
      if (e.mode === "inline") return { tone: "warn", text: `${name} Inline` };
      return { tone: "good", text: `${name} Running` };
    case "stopped":
      return { tone: "bad", text: `${name} Stopped` };
    case "absent":
      return { tone: "neutral", text: `No ${name}` };
  }
  return { tone: "unknown", text: `${name} Unknown` };
}

/** hostText is a Server's state on the tab. */
export function hostText(h: IDSHost): { tone: Tone; text: string } {
  switch (h.state) {
    case "ok":
      return h.alerting
        ? { tone: "bad", text: "Alerting" }
        : { tone: "good", text: "Watching" };
    case "off":
      return { tone: "neutral", text: "Not Collected" };
    case "not_found":
      return { tone: "neutral", text: "No Sensor" };
    case "unavailable":
      return { tone: "warn", text: "Unavailable" };
    case "error":
      return { tone: "bad", text: "Error" };
  }
  return { tone: "unknown", text: "Not Read Yet" };
}

export function anomalyText(kind: string): string {
  switch (kind) {
    case "long_name":
      return "Long Name";
    case "high_entropy":
      return "Random-Looking Name";
    case "nxdomain_burst":
      return "Burst of Names That Do Not Exist";
  }
  return kind;
}

/** parseSIDs reads "2010935, 2013028" into numbers, refusing what is not a
 * signature ID. */
export function parseSIDs(text: string): { sids: number[]; bad: string[] } {
  const sids: number[] = [],
    bad: string[] = [];
  for (const part of text.split(/[\s,]+/)) {
    if (!part) continue;
    const n = Number(part);
    if (Number.isInteger(n) && n >= 1 && n <= 2_147_483_647) {
      if (!sids.includes(n)) sids.push(n);
    } else bad.push(part);
  }
  return { sids, bad };
}

/** nextCustomSID suggests a custom signature ID not taken yet. */
export function nextCustomSID(custom: IDSCustom[]): number {
  let n = customSIDMin + 1;
  const taken = new Set(custom.map((c) => c.sid));
  while (taken.has(n)) n++;
  return n;
}

export function emptyCustom(sid: number): IDSCustom {
  return {
    sid,
    rev: 1,
    message: "",
    proto: "tcp",
    source: "any",
    sourcePort: "any",
    dest: "$HOME_NET",
    destPort: "any",
    content: "",
    noCase: false,
    priority: 3,
  };
}

/** idsConfirmReady says whether the typed names match the preview's. */
export function idsConfirmReady(
  p: IDSChangePreview,
  server: string,
  ruleSet: string,
): boolean {
  return (
    !p.unchanged &&
    server.trim() === p.confirmServer &&
    ruleSet.trim() === p.confirmRuleSet
  );
}

/** addressText shows an address with its port, marking truncated ones. */
export function addressText(ip: string, port: number): string {
  if (!ip) return "-";
  const host = ip.includes(":") ? `[${ip}]` : ip;
  return port ? `${host}:${port}` : ip;
}

// Long tables show their first rows and open the rest on request, so the
// tab stays usable on a phone, where every row is a card: 5 rows there,
// 25 on wider screens.
export const FIRST_ROWS_NARROW = 5;
export const FIRST_ROWS_WIDE = 25;

/** firstRows is how many rows a long table shows before Show All. */
export function firstRows(narrow: boolean): number {
  return narrow ? FIRST_ROWS_NARROW : FIRST_ROWS_WIDE;
}

/** cappedText says a Server reached today's storage cap, or nothing. */
export function cappedText(h: Pick<IDSHost, "cappedAt">): string {
  return h.cappedAt
    ? "Storage cap reached today: what arrives is counted, not kept"
    : "";
}
