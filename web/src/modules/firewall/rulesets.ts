// Rule sets and changes to WeManageIt's own nftables table (FW5,
// docs/FIREWALL.md#rule-sets-and-changes): types and pure helpers.
import type { Tone } from "../../components/workspace";

export type PortRange = { from: number; to: number };

export type Rule = {
  id: string;
  direction: "in" | "out";
  action: "accept" | "drop" | "reject";
  proto?: string;
  ports?: PortRange[] | null;
  remote?: string[] | null;
  interface?: string;
  comment?: string;
};

export type Ruleset = {
  inputPolicy: "accept" | "drop";
  rules: Rule[];
};

export type RuleSetServer = {
  environmentId: string;
  name: string;
  drift: string;
  appliedVersion: number;
};

export type RuleSet = {
  id: string;
  name: string;
  description: string;
  ruleset: Ruleset;
  digest: string;
  template: string;
  version: number;
  servers: RuleSetServer[];
  rules: { id: string; text: string }[];
  createdBy: string;
  updatedBy: string;
  updatedAt: string;
  archived: boolean;
};

export type TemplateView = {
  id: string;
  name: string;
  description: string;
  needsSources: boolean;
  needsPorts: boolean;
  ruleset: Ruleset | null;
  problem?: string;
};

export type ManagedState = {
  writable: boolean;
  message?: string;
  present: boolean;
  readable: boolean;
  ruleset?: Ruleset | null;
  digest: string;
  pending?: { changeId: string; until: string } | null;
  confirmed?: string;
  lastRollback?: {
    changeId: string;
    at: string;
    reason: string;
    ok: boolean;
  } | null;
};

export type DiffLine = { op: "=" | "+" | "-"; text: string };

export type ProbeCheck = { name: string; ok: boolean; rule?: string };

export type Change = {
  id: string;
  environmentId: string;
  server: string;
  ruleSetId: string;
  ruleSetName: string;
  ruleSetVersion: number;
  kind: "apply" | "remove";
  state: string;
  previousDigest: string;
  nextDigest: string;
  diff: DiffLine[];
  checks: ProbeCheck[];
  windowSeconds: number;
  confirmMode: "auto" | "manual";
  broad: boolean;
  approvalId: string;
  message: string;
  requestedBy: string;
  requestedByName: string;
  answeredBy: string;
  createdAt: string;
  appliedAt: string | null;
  until: string | null;
  finishedAt: string | null;
};

export type ManagedView = {
  environmentId: string;
  server: string;
  enabled: boolean;
  agentKnown: boolean;
  writable: boolean;
  message: string;
  controlling: string;
  ruleSetId: string;
  ruleSetName: string;
  version: number;
  declared: Ruleset | null;
  observed: ManagedState | null;
  observedRules: { id: string; text: string }[];
  drift: string;
  checkedAt: string | null;
  open: Change | null;
  history: Change[];
  mayChange: boolean;
};

export type ChangePreview = {
  environmentId: string;
  server: string;
  kind: "apply" | "remove";
  ruleSetId: string;
  ruleSetName: string;
  ruleSetVersion: number;
  previousDigest: string;
  nextDigest: string;
  scriptDigest: string;
  script: string;
  diff: DiffLine[];
  added: number;
  removed: number;
  checks: ProbeCheck[];
  blocked: boolean;
  warnings: string[];
  broad: boolean;
  needsApproval: boolean;
  windowSeconds: number;
  confirmMode: "auto" | "manual";
  unchanged: boolean;
  digest: string;
  confirmServer: string;
  confirmRuleSet: string;
};

// driftText says a Server's drift in words; the tone is never the only
// signal.
export function driftText(drift: string): { tone: Tone; text: string } {
  switch (drift) {
    case "in_sync":
      return { tone: "good", text: "In Sync" };
    case "not_applied":
      return { tone: "warn", text: "Not Applied" };
    case "drifted":
      return { tone: "bad", text: "Drifted" };
    case "missing":
      return { tone: "bad", text: "Missing" };
    case "unmanaged":
      return { tone: "warn", text: "Table Without Rule Set" };
    case "none":
      return { tone: "neutral", text: "No Rule Set" };
    case "changing":
      return { tone: "warn", text: "Changing" };
  }
  return { tone: "unknown", text: "Unknown" };
}

export function changeStateText(state: string): { tone: Tone; text: string } {
  switch (state) {
    case "approval":
      return { tone: "warn", text: "Waiting for Approval" };
    case "queued":
      return { tone: "neutral", text: "Queued" };
    case "applying":
      return { tone: "warn", text: "Applying" };
    case "confirming":
      return { tone: "warn", text: "Waiting for Confirmation" };
    case "confirmed":
      return { tone: "good", text: "Confirmed" };
    case "unchanged":
      return { tone: "good", text: "Unchanged" };
    case "rolled_back":
      return { tone: "warn", text: "Rolled Back" };
    case "failed":
      return { tone: "bad", text: "Failed" };
    case "rejected":
      return { tone: "bad", text: "Rejected" };
    case "cancelled":
      return { tone: "neutral", text: "Cancelled" };
  }
  return { tone: "unknown", text: state };
}

export const openStates = ["approval", "queued", "applying", "confirming"];

// parsePortList reads "22, 8000-8010" into ranges.
export function parsePortList(s: string): {
  ports: PortRange[];
  error: string;
} {
  const ports: PortRange[] = [];
  for (const part of s
    .split(/[\s,]+/)
    .map((p) => p.trim())
    .filter(Boolean)) {
    const m = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(part);
    if (!m) return { ports, error: `${part} is not a port or range` };
    const from = Number(m[1]),
      to = Number(m[2] ?? m[1]);
    if (from < 1 || to > 65535 || to < from)
      return { ports, error: `${part} is outside 1 to 65535` };
    ports.push({ from, to });
  }
  if (ports.length > 32) return { ports, error: "At most 32 port ranges" };
  return { ports, error: "" };
}

export function portsText(ports?: PortRange[] | null): string {
  return (ports ?? [])
    .map((p) => (p.from === p.to ? `${p.from}` : `${p.from}-${p.to}`))
    .join(", ");
}

export function listText(list?: string[] | null): string {
  return (list ?? []).join(", ");
}

export function parseList(s: string): string[] {
  return s
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean);
}

// secondsLeft is how long a change in its window has before the agent
// restores the previous rules.
export function secondsLeft(until: string | null, now: number): number {
  if (!until) return 0;
  return Math.max(0, Math.round((Date.parse(until) - now) / 1000));
}

// confirmReady says whether the typed names match the preview's.
export function confirmReady(
  p: ChangePreview,
  server: string,
  ruleSet: string,
): boolean {
  return (
    !p.blocked &&
    server.trim() === p.confirmServer &&
    ruleSet.trim() === p.confirmRuleSet
  );
}

// nextRuleId suggests an ID not taken yet.
export function nextRuleId(rules: Rule[]): string {
  const taken = new Set(rules.map((r) => r.id));
  for (let i = rules.length + 1; ; i++) {
    const id = `rule-${i}`;
    if (!taken.has(id)) return id;
  }
}

export function emptyRuleset(): Ruleset {
  return { inputPolicy: "accept", rules: [] };
}
