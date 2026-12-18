// Behaviour detectors (docs/SECURITY-BEHAVIOUR.md), Security analytics
// phase SA1b: the shapes the API returns and the small helpers the
// Behaviour tab and Hunt's Flow Replay use.

export type BehaviourSeverity = "low" | "medium" | "high";

export interface Evidence {
  at: string;
  kind: string;
  fields: Record<string, string> | null;
}

export interface Finding {
  schema_version: number;
  key: string;
  detector: string;
  title: string;
  technique: string;
  kind: string;
  severity: BehaviourSeverity;
  capped: boolean;
  corroborated: string[] | null;
  score: number;
  host: string;
  subject: string;
  peer?: string;
  summary: string;
  explanation: string;
  hints: string[] | null;
  cannotSee: string;
  from: string;
  to: string;
  count: number;
  evidence: Evidence[] | null;
}

export interface BehaviourFinding {
  id: string;
  environmentId?: string;
  server?: string;
  finding: Finding;
  detectedAt: string;
  updatedAt: string;
  seen: number;
  open: boolean;
  falsePositive: boolean;
  note: string;
  closedBy: string;
  ipTruncated: boolean;
}

export interface DetectorSetting {
  on: boolean;
  groups: string[];
}

export interface BehaviourSettings {
  enabled: boolean;
  windowHours: number;
  baselineDays: number;
  alertSeverity: BehaviourSeverity | "none";
  detectors: Record<string, DetectorSetting>;
  excludeNetworks: string[];
  excludeDomains: string[];
  excludeServers: string[];
  excludeUsers: string[];
  falsePositiveDays: number;
  confirmBroad?: boolean;
  version: number;
}

export interface DetectorView {
  name: string;
  title: string;
  technique: string;
  kind: string;
  severity: BehaviourSeverity;
  volume: boolean;
  optIn: boolean;
  baseline: boolean;
  noise: "low" | "medium" | "high";
  explain: string;
  hints: string[] | null;
  cannotSee: string;
  setting: DetectorSetting;
  state: "unknown" | "off" | "warming" | "no_data" | "on";
  events: number;
  source: string;
}

export interface BehaviourStatus {
  at: string;
  durationSeconds: number;
  error?: string;
  baselineDays: number;
  truncated: boolean;
  running?: boolean;
  runningSince?: string;
  leftOut?: number;
}

export interface BehaviourView {
  findings: BehaviourFinding[];
  detectors: DetectorView[];
  lastRun: BehaviourStatus | null;
  settings: BehaviourSettings;
  warmupDays: number;
  canManage: boolean;
  canAdmin: boolean;
}

export interface ReplayPeer {
  peer: string;
  port: number;
  direction: string;
  process?: string;
  connections: number;
  bytesIn: number;
  bytesOut: number;
}

export interface FlowReplay {
  server: string;
  from: string;
  to: string;
  slotMinutes: number;
  slots: { at: string; peers: ReplayPeer[] }[];
  truncated: boolean;
}

export const behaviourStatuses = [
  { id: "open", label: "Open" },
  { id: "closed", label: "Closed" },
  { id: "false_positive", label: "False Positives" },
  { id: "all", label: "All" },
] as const;

/** stateLabel says what a detector did in the last pass. */
export function stateLabel(state: DetectorView["state"]): string {
  switch (state) {
    case "on":
      return "Ran";
    case "off":
      return "Off";
    case "warming":
      return "Learning";
    case "no_data":
      return "No Data";
    default:
      return "Not Run Yet";
  }
}

/** noiseLabel names a detector's expected noise. */
export function noiseLabel(n: DetectorView["noise"]): string {
  return n === "high" ? "Noisy" : n === "medium" ? "Some Noise" : "Quiet";
}

/** behaviourTone gives a severity a tone; the label always goes with it. */
export function behaviourTone(
  s: BehaviourSeverity,
): "bad" | "warn" | "neutral" {
  return s === "high" ? "bad" : s === "medium" ? "warn" : "neutral";
}

/** bytesText writes a byte count for people. */
export function bytesText(n: number): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = n,
    i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`;
}

/** settingsProblems lists what the API would refuse, before saving. */
export function settingsProblems(s: BehaviourSettings): string[] {
  const out: string[] = [];
  if (!(s.windowHours >= 1 && s.windowHours <= 168))
    out.push("Look back 1 to 168 hours.");
  if (!(s.baselineDays >= 7 && s.baselineDays <= 90))
    out.push("Learn baselines over 7 to 90 days.");
  if (!(s.falsePositiveDays >= 1 && s.falsePositiveDays <= 365))
    out.push("A false-positive verdict holds 1 to 365 days.");
  for (const n of s.excludeNetworks)
    if (!/^[0-9a-fA-F.:]+(\/\d{1,3})?$/.test(n))
      out.push(`${n} is not an address or a range.`);
  const total =
    s.excludeNetworks.length +
    s.excludeDomains.length +
    s.excludeServers.length +
    s.excludeUsers.length;
  if (total > 1000) out.push("Exclude at most 1,000 values.");
  return out;
}

/** warmupText says how long a baseline detector still learns. */
export function warmupText(view: BehaviourView): string {
  const have = view.lastRun?.baselineDays ?? 0;
  if (have >= view.warmupDays)
    return `Baselines have ${have} of ${view.settings.baselineDays} days.`;
  return `Learning: baselines have ${have} of the ${view.warmupDays} days they need before baseline detectors report.`;
}

/** replayRange gives a flow replay window ending now. */
export function replayRange(
  hours: number,
  now = new Date(),
): {
  from: string;
  to: string;
} {
  const to = new Date(Math.floor(now.getTime() / 60000) * 60000);
  const from = new Date(to.getTime() - hours * 3600 * 1000);
  return { from: from.toISOString(), to: to.toISOString() };
}
