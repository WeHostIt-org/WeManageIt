// Recovery (docs/RECOVERY.md): the API's shapes and the pure helpers the
// Recovery pages use.
import type { Tone } from "../../components/workspace";

export type Finding = {
  code: string;
  severity: "critical" | "warning" | "info";
  message: string;
  points: number;
};

export type Objective = {
  id: string;
  serviceKey: string;
  rtoMinutes: number;
  rpoMinutes: number;
  site: string;
  notes: string;
  excluded: boolean;
  version: number;
  updatedBy: string;
  updatedAt: string;
};

export type Protector = {
  source: string;
  id?: string;
  name?: string;
  hidden?: boolean;
};

export type Protection =
  "protected" | "partial" | "none" | "unknown" | "stateless" | "excluded";

export type Service = {
  key: string;
  kind: string;
  name: string;
  serverId?: string;
  criticality?: number;
  objective: Objective | null;
  protection: Protection;
  why?: string;
  lastCopy: string | null;
  dataAgeMinutes: number | null;
  rpoStatus: "met" | "breached" | "not-set" | "unknown" | "not-needed";
  rtoStatus: "not-set" | "not-measured";
  lastTested: string | null;
  testStatus: "tested" | "stale" | "never" | "unknown" | "not-needed";
  copies: number;
  sites: string[];
  siteStatus: "offsite" | "same-site" | "unknown" | "not-needed";
  site: string;
  protectors: Protector[];
  findings: Finding[];
  score: number;
};

export type Loss = {
  code: string;
  label: string;
  points: number;
  services: number;
};

export type Readiness = {
  score: number | null;
  services: number;
  losses: Loss[];
};

export type Counts = {
  services: number;
  protected: number;
  partial: number;
  none: number;
  unknown: number;
  stateless: number;
  excluded: number;
  rpoBreached: number;
  rpoNotSet: number;
  untested: number;
  singleCopy: number;
  sameSite: number;
};

export type Overview = {
  readiness: Readiness;
  counts: Counts;
  collectedAt: string | null;
  stale: boolean;
  problems: string[];
  worst: Service[];
  canManage: boolean;
  canConfigure: boolean;
};

export type ServiceList = {
  services: Service[];
  collectedAt: string | null;
  stale: boolean;
  canManage: boolean;
};

export type Location = { id: string; name: string; kind: string };

export type Settings = {
  kinds: string[];
  intervalMinutes: number;
  testDays: number;
  alertRpo: boolean;
  alertUntested: boolean;
  locationSites: Record<string, string>;
  publishApproval: boolean;
  approvalGroups: string[];
  selfApproval: boolean;
  maxPlans: number;
  runApproval: boolean;
  maxActiveRuns: number;
  notifyRuns: boolean;
  drillTag: string;
  maxDrillMinutes: number;
  notifyDrills: boolean;
  cutoverResolvers: string[];
  version: number;
  updatedBy: string;
  updatedAt: string;
};

export type SettingsView = {
  settings: Settings;
  locations: Location[];
  kinds: string[];
  approvals?: boolean;
};

export const kindLabels: Record<string, string> = {
  server: "Server",
  stack: "Stack",
  database: "Database",
  "proxmox-guest": "Proxmox guest",
  "k8s-namespace": "Kubernetes namespace",
};

export const kindLabel = (k: string) => kindLabels[k] ?? k;

const protections: Record<Protection, [string, Tone]> = {
  protected: ["Backed up", "good"],
  partial: ["Partly backed up", "warn"],
  none: ["No backup", "bad"],
  unknown: ["Unknown", "unknown"],
  stateless: ["No data", "neutral"],
  excluded: ["Out of scope", "neutral"],
};

export const protectionLabel = (p: Protection) => protections[p]?.[0] ?? p;
export const protectionTone = (p: Protection): Tone =>
  protections[p]?.[1] ?? "unknown";

/** scoreTone colours a score; the number is always shown beside it. */
export function scoreTone(score: number | null): Tone {
  if (score === null) return "unknown";
  if (score >= 90) return "good";
  if (score >= 60) return "warn";
  return "bad";
}

/** minutesText is a duration in minutes in words. */
export function minutesText(m: number): string {
  if (m < 120) return `${m} min`;
  if (m < 48 * 60) return `${Math.floor(m / 60)} h`;
  return `${Math.floor(m / (24 * 60))} days`;
}

export type Unit = "minutes" | "hours" | "days";
const unitMinutes: Record<Unit, number> = {
  minutes: 1,
  hours: 60,
  days: 24 * 60,
};

/** splitMinutes picks the largest unit that shows minutes exactly, for a
 * duration field; 0 (not set) is an empty value in hours. */
export function splitMinutes(m: number): { value: string; unit: Unit } {
  if (!m) return { value: "", unit: "hours" };
  if (m % unitMinutes.days === 0)
    return { value: String(m / unitMinutes.days), unit: "days" };
  if (m % unitMinutes.hours === 0)
    return { value: String(m / unitMinutes.hours), unit: "hours" };
  return { value: String(m), unit: "minutes" };
}

/** joinMinutes reads a duration field back: empty is 0 (not set), and
 * anything that is not a whole positive number of minutes is null. */
export function joinMinutes(value: string, unit: Unit): number | null {
  const v = value.trim();
  if (v === "") return 0;
  const n = Number(v);
  if (!Number.isFinite(n) || n <= 0) return null;
  const m = Math.round(n * unitMinutes[unit]);
  return m >= 1 && m <= 525600 ? m : null;
}

export function rpoText(s: Service): string {
  const target = s.objective?.rpoMinutes
    ? minutesText(s.objective.rpoMinutes)
    : "Not set";
  return target;
}

export function rpoTone(s: Service): Tone {
  switch (s.rpoStatus) {
    case "met":
      return "good";
    case "breached":
      return "bad";
    case "not-set":
      return "warn";
    case "not-needed":
      return "neutral";
  }
  return "unknown";
}

export function rpoStatusText(s: Service): string {
  switch (s.rpoStatus) {
    case "met":
      return "Met";
    case "breached":
      return "Missed";
    case "not-set":
      return "No RPO";
    case "not-needed":
      return "Not needed";
  }
  return "Unknown";
}

export function testText(s: Service): [string, Tone] {
  switch (s.testStatus) {
    case "tested":
      return ["Tested", "good"];
    case "stale":
      return ["Test too old", "warn"];
    case "never":
      return ["Never tested", "bad"];
    case "not-needed":
      return ["Not needed", "neutral"];
  }
  return ["Unknown", "unknown"];
}

export function siteText(s: Service): [string, Tone] {
  switch (s.siteStatus) {
    case "offsite":
      return ["Off site", "good"];
    case "same-site":
      return ["Same site", "bad"];
    case "not-needed":
      return ["Not needed", "neutral"];
  }
  return ["Site unknown", "unknown"];
}

export type Filter =
  | "all"
  | "attention"
  | "none"
  | "unknown"
  | "rpo"
  | "untested"
  | "no-rpo"
  | "copies";

export const filters: [Filter, string][] = [
  ["all", "All Services"],
  ["attention", "Needs Attention"],
  ["none", "No or Partial Backup"],
  ["unknown", "Unknown"],
  ["rpo", "RPO Missed"],
  ["untested", "Not Restore-Tested"],
  ["no-rpo", "No RPO Set"],
  ["copies", "One Copy or Same Site"],
];

const has = (s: Service, ...codes: string[]) =>
  s.findings.some((f) => codes.includes(f.code));

/** matches applies the list's filters: a state, a kind and a search over
 * the name. */
export function matches(
  s: Service,
  filter: Filter,
  kind: string,
  query: string,
): boolean {
  if (kind && s.kind !== kind) return false;
  const q = query.trim().toLowerCase();
  if (q && !s.name.toLowerCase().includes(q)) return false;
  switch (filter) {
    case "attention":
      return s.score < 100;
    case "none":
      return s.protection === "none" || s.protection === "partial";
    case "unknown":
      return s.protection === "unknown";
    case "rpo":
      return s.rpoStatus === "breached";
    case "untested":
      return has(s, "untested", "test_stale");
    case "no-rpo":
      return s.rpoStatus === "not-set";
    case "copies":
      return has(s, "single_copy", "same_site");
  }
  return true;
}

/** scoreText shows a readiness score with one decimal, or why there is
 * none. */
export function scoreText(r: Readiness): string {
  return r.score === null ? "No score" : r.score.toFixed(1);
}

/** lossesTotal adds up the points lost, to one decimal. */
export function lossesTotal(r: Readiness): number {
  return Math.round(r.losses.reduce((a, l) => a + l.points, 0) * 10) / 10;
}

/** settingsProblems lists what keeps the settings from being saved. */
export function settingsProblems(s: Settings): string[] {
  const out: string[] = [];
  if (
    !Number.isInteger(s.intervalMinutes) ||
    s.intervalMinutes < 5 ||
    s.intervalMinutes > 1440
  )
    out.push("The interval is 5 to 1440 minutes.");
  if (!Number.isInteger(s.testDays) || s.testDays < 1 || s.testDays > 3650)
    out.push("Restore tests count as recent for 1 to 3650 days.");
  if (s.kinds.length === 0) out.push("Choose at least one kind of service.");
  if (!Number.isInteger(s.maxPlans) || s.maxPlans < 1 || s.maxPlans > 10000)
    out.push("Keep 1 to 10000 plans.");
  if (
    !Number.isInteger(s.maxActiveRuns) ||
    s.maxActiveRuns < 1 ||
    s.maxActiveRuns > 200
  )
    out.push("Allow 1 to 200 active runs.");
  const resolvers = s.cutoverResolvers ?? [];
  if (
    resolvers.length < 1 ||
    resolvers.length > 5 ||
    resolvers.some((r) => !/^[0-9a-fA-F:.]{2,45}$/.test(r))
  )
    out.push("List 1 to 5 DNS servers by IP address.");
  if (!/^[A-Za-z0-9._-]{1,100}$/.test(s.drillTag ?? ""))
    out.push(
      "The drill tag is 1 to 100 letters, digits, dots, dashes or underscores.",
    );
  if (
    !Number.isInteger(s.maxDrillMinutes) ||
    s.maxDrillMinutes < 10 ||
    s.maxDrillMinutes > 2880
  )
    out.push("A drill may run 10 to 2880 minutes.");
  return out;
}

/** protectorText names what copies a service's data; ones the person may
 * not open are counted, not named. */
export function protectorText(list: Protector[]): string {
  const named = list.filter((p) => !p.hidden && p.name).map((p) => p.name!);
  const hidden = list.filter((p) => p.hidden).length;
  if (hidden)
    named.push(
      hidden === 1 ? "1 you cannot open" : `${hidden} you cannot open`,
    );
  return named.length ? named.join(", ") : "None";
}

/** objectivesLink opens Recovery objectives, optionally filtered or on
 * one service. */
export function objectivesLink(params: Record<string, string> = {}) {
  const q = new URLSearchParams(params).toString();
  return "#" + encodeURIComponent("Recovery objectives") + (q ? "?" + q : "");
}
