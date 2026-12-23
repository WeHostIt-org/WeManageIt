// Right-sizing's data and words (docs/RIGHT-SIZING.md,
// internal/modules/rightsizing).
import type { Tone } from "../../components/workspace";
import type { Money } from "../costs/model";

export type Usage = { p50: number; p95: number; p99: number; peak: number };

export type Limit = {
  usage: Usage;
  /** limit is 0 for none and null when it is not known. */
  limit: number | null;
  recommended: number;
  change: "lower" | "raise" | "set" | "keep" | "unknown";
};

export type Evidence = {
  from: string;
  to: string;
  coverage: number;
  confidence: "high" | "medium" | "low";
};

export type SizedContainer = {
  serverId: string;
  server: string;
  name: string;
  stack: string;
  stackId: string;
  service: string;
  cpu: Limit;
  memory: Limit;
  throttledPercent: number | null;
  outOfMemory: number | null;
  restarts: number | null;
  evidence: Evidence;
  verdict: "raise" | "lower" | "set" | "keep" | "unknown" | "wait";
  reasons: string[];
  canApply: boolean;
  request: string;
};

export type SizedStack = {
  serverId: string;
  server: string;
  name: string;
  stackId: string;
  containers: number;
  changes: number;
  unlimited: number;
  cpu: number;
  memory: number;
  recommendedCpu: number;
  recommendedMemory: number;
  confidence: Evidence["confidence"];
};

export type SizedServer = {
  serverId: string;
  server: string;
  machine: string;
  cores: number;
  memory: number;
  cpuUsage: Usage;
  memoryUsage: Usage;
  recommendedCores: number;
  recommendedMemory: number;
  evidence: Evidence;
  verdict: "smaller" | "larger" | "keep" | "wait";
  combine: {
    serverId: string;
    server: string;
    cpuPercent: number;
    memoryPercent: number;
  } | null;
  cost: Money | null;
  saving: Money | null;
  combineSaving: Money | null;
};

export type SizingOverview = {
  windowDays: number;
  computedAt: string | null;
  working: boolean;
  manage: boolean;
  applies: boolean;
  approval: boolean;
  containers: SizedContainer[];
  stacks: SizedStack[];
  servers: SizedServer[];
  saving: Money | null;
};

export type SizingRequest = {
  id: string;
  serverId: string;
  server: string;
  container: string;
  cpuBefore: number | null;
  memoryBefore: number | null;
  cpuAfter: number;
  memoryAfter: number;
  evidence: Evidence;
  state: "approval" | "applying" | "applied" | "rejected" | "failed";
  approvalId: string;
  executionId: string;
  message: string;
  requestedBy: string;
  createdAt: string;
  finishedAt: string | null;
};

export type SizingReport = {
  applied: number;
  cpuFreed: number;
  memoryFreed: number;
  cpuAdded: number;
  memoryAdded: number;
  firstLimits: number;
  requests: SizingRequest[];
};

export type SizingSettings = {
  windowDays: number;
  refreshHours: number;
  cpuHeadroom: number;
  memoryHeadroom: number;
  minCpu: number;
  minMemoryMiB: number;
  serverCpu: number;
  serverMemory: number;
  minCoverage: number;
  approval: {
    required: boolean;
    noSelfApproval: boolean;
    groups: string[];
    expiresHours: number;
  };
  version: number;
};

const MiB = 2 ** 20;
const number = (n: number, digits: number) =>
  n.toLocaleString(undefined, { maximumFractionDigits: digits });

export const cores = (n: number) =>
  `${number(n, 2)} ${n === 1 ? "CPU" : "CPUs"}`;
export const size = (n: number) =>
  n >= 1024 * MiB
    ? number(n / (1024 * MiB), 1) + " GiB"
    : number(n / MiB, 0) + " MiB";

/** limitText is a limit in words: none and not known are not zero. */
export const limitText = (n: number | null, show: (n: number) => string) =>
  n === null ? "Not reported" : n === 0 ? "No limit" : show(n);

/** target is what applying sets: a limit that is about right stays. */
export const target = (l: Limit) =>
  l.change === "keep" && l.limit !== null ? l.limit : l.recommended;

export const verdicts: Record<SizedContainer["verdict"], [Tone, string]> = {
  raise: ["warn", "Raise"],
  lower: ["neutral", "Lower"],
  set: ["warn", "Set Limits"],
  keep: ["good", "About Right"],
  unknown: ["unknown", "Limits Not Reported"],
  wait: ["unknown", "Not Enough Readings"],
};

export const serverVerdicts: Record<SizedServer["verdict"], [Tone, string]> = {
  smaller: ["neutral", "Oversized"],
  larger: ["warn", "Too Small"],
  keep: ["good", "About Right"],
  wait: ["unknown", "Not Enough Readings"],
};

export const states: Record<SizingRequest["state"], [Tone, string]> = {
  approval: ["neutral", "Waiting for Approval"],
  applying: ["neutral", "Applying"],
  applied: ["good", "Applied"],
  rejected: ["neutral", "Not Approved"],
  failed: ["bad", "Failed"],
};

export const confidences: Record<Evidence["confidence"], string> = {
  high: "High",
  medium: "Medium",
  low: "Low",
};

export const actionable = (c: SizedContainer) =>
  ["raise", "lower", "set"].includes(c.verdict);

export type Show = "changes" | "all";

/** filterContainers keeps what matches the search, and with changes only
 * what has something to change. */
export function filterContainers(
  list: SizedContainer[],
  query: string,
  show: Show,
) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  return list.filter(
    (c) =>
      (show === "all" || actionable(c)) &&
      words.every((w) =>
        `${c.name} ${c.stack} ${c.server}`.toLowerCase().includes(w),
      ),
  );
}

/** composeLimits is what to put in a Stack's Compose file. */
export const composeLimits = (c: SizedContainer) =>
  [
    "services:",
    `  ${c.service || c.name}:`,
    `    cpus: ${target(c.cpu)}`,
    `    mem_limit: ${Math.round(target(c.memory) / MiB)}m`,
  ].join("\n");
