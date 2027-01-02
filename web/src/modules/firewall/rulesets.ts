// Rule sets and changes to WeManageIt's own nftables table (FW5,
// docs/FIREWALL.md#rule-sets-and-changes): types and pure helpers.
import type { Tone } from "../../components/workspace";

export type PortRange = { from: number; to: number };

export type Rule = {
  id: string;
  /** container is traffic to a port Docker publishes. */
  direction: "in" | "out" | "container";
  action: "accept" | "drop" | "reject";
  proto?: string;
  ports?: PortRange[] | null;
  remote?: string[] | null;
  /** This side's addresses; appliances only. */
  local?: string[] | null;
  interface?: string;
  log?: boolean;
  comment?: string;
};

export type Ruleset = {
  /** Where it is written: empty is WeManageIt's own nftables table. */
  engine?: string;
  forwardPolicy?: "drop";
  inputPolicy: "accept" | "drop";
  rules: Rule[];
};

export type RuleSetServer = {
  environmentId: string;
  name: string;
  drift: string;
  appliedVersion: number;
  /** The group the Server has it through; none when bound by hand. */
  groupId?: string;
};

export type RuleSetGroup = {
  id: string;
  name: string;
  servers: number;
  /** Servers of the group that have another rule set of their own. */
  elsewhere: number;
};

export type HostGroup = { id: string; name: string; servers: string[] };

export type RuleSet = {
  id: string;
  name: string;
  description: string;
  ruleset: Ruleset;
  digest: string;
  template: string;
  version: number;
  servers: RuleSetServer[];
  groups: RuleSetGroup[];
  /** Firewall devices it is for; empty for all but administrators. */
  devices: { id: string; name: string; drift: string }[];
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
  /** The same template for Windows Firewall. */
  windows: Ruleset | null;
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

export type ChangeKind = "apply" | "remove" | "isolate" | "release";

export type Change = {
  id: string;
  environmentId: string;
  server: string;
  ruleSetId: string;
  ruleSetName: string;
  ruleSetVersion: number;
  kind: ChangeKind;
  state: string;
  batch?: string;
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
  isolation: { changeId: string; by: string; since: string | null } | null;
  mayChange: boolean;
};

export type ChangePreview = {
  environmentId: string;
  server: string;
  kind: ChangeKind;
  engine: string;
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

export type BatchPreview = {
  ruleSetId: string;
  confirmRuleSet: string;
  items: {
    environmentId: string;
    server: string;
    problem: string;
    preview: ChangePreview | null;
  }[];
  ready: number;
  needsApproval: boolean;
  digest: string;
};

/** What a rule can say where the rule set is written. */
export type RuleAbility = {
  actions: string[];
  directions: string[];
  interfaces: boolean;
  local: boolean;
  log: boolean;
};

export type DeviceKind = RuleAbility & {
  id: string;
  name: string;
  cloud: boolean;
  takesBack: boolean;
  needsUser: boolean;
  needsExtra: boolean;
  lists: boolean;
};

/** The firewalls of a Server a rule set can be written for. */
export const hostEngines: Record<string, string> = {
  "": "WeManageIt's Own nftables Table",
  ufw: "UFW",
  firewalld: "firewalld",
  iptables: "iptables",
  csf: "CSF",
  apf: "APF",
  windows: "Windows Firewall",
};

export function engineName(id: string, kinds: DeviceKind[] = []): string {
  return hostEngines[id] ?? kinds.find((k) => k.id === id)?.name ?? id;
}

/** engineAbility is what the editor offers for a rule, so it never offers
 * what Core would refuse. */
export function engineAbility(
  engine: string,
  kinds: DeviceKind[] = [],
): RuleAbility {
  const kind = kinds.find((k) => k.id === engine);
  if (kind) return kind;
  if (engine === "windows")
    return {
      actions: ["accept", "drop"],
      directions: ["in", "out"],
      interfaces: false,
      local: false,
      log: false,
    };
  return {
    actions: ["accept", "drop", "reject"],
    directions:
      engine === "ufw" || engine === "firewalld"
        ? ["in", "out"]
        : ["in", "out", "container"],
    interfaces: engine !== "firewalld",
    local: false,
    log: true,
  };
}

/** changeName says what a change does. */
export function changeName(
  c: Pick<Change, "kind" | "ruleSetName" | "ruleSetVersion">,
): string {
  switch (c.kind) {
    case "remove":
      return "Remove WeManageIt's rules";
    case "isolate":
      return "Isolate the Server";
    case "release":
      return "End the isolation";
  }
  return `${c.ruleSetName} (version ${c.ruleSetVersion})`;
}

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
    case "isolated":
      return { tone: "warn", text: "Isolated" };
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
    case "restoring":
      return { tone: "warn", text: "Putting the Previous Rules Back" };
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

/** comparedColumns says whether compared Servers fit as columns of their
 * own; with more, a row names where the rule is missing. */
export const comparedColumns = (servers: number) => servers <= 6;
