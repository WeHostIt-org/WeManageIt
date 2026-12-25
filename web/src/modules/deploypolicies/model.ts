// Deploy Policies: what Core answers (docs/DEPLOY-POLICIES.md), the page's
// address and the words for modes, scopes and outcomes.
import type { Tone } from "../../components/workspace";

export type Mode = "off" | "warn" | "approve" | "block";
export type Rule = {
  rule: string;
  mode: Mode;
  values?: string[];
  max?: number;
};
export type RuleInfo = {
  id: string;
  name: string;
  description: string;
  fix: string;
  severity: string;
  values?: string;
  defaults?: string[];
  required?: boolean;
  max?: string;
  defaultMax?: number;
  running: boolean;
};
export type Pack = {
  id: string;
  name: string;
  description?: string;
  rules: Rule[];
};
export type Catalog = {
  rules: RuleInfo[];
  packs: Pack[];
  manage: boolean;
  override: boolean;
};
export type Scope = {
  environments?: string[];
  tags?: string[];
  projects?: string[];
  assets?: string[];
  groups?: string[];
  labels?: string[];
  tenants?: "" | "all" | "chosen";
  tenantIds?: number[];
};
export type Policy = {
  id: string;
  name: string;
  description: string;
  rules: Rule[];
  scope: Scope;
  enabled: boolean;
  pack?: string;
  version: number;
  updatedAt: string;
  updatedBy: string;
  openViolations: number;
};
export type Breach = {
  policyId: string;
  name: string;
  mode: string;
  severity: string;
  message: string;
  rule?: string;
  item?: string;
  fix?: string;
};
export type CheckResult = {
  outcome: "pass" | "warn" | "approve" | "block";
  policies: string[];
  violations: Breach[];
  notChecked: string[];
};
export type Violation = {
  id: string;
  policyId: string;
  policy: string;
  rule: string;
  ruleName: string;
  mode: Mode;
  severity: string;
  message: string;
  fix: string;
  state: string;
  kind: "container" | "swarm-service" | "workload";
  container: string;
  workloadKind?: string;
  swarmId?: string;
  environmentId: string;
  environmentName: string;
  stack?: string;
  stackId?: string;
  firstSeen: string;
  lastSeen: string;
};
export type Decision = {
  id: string;
  at: string;
  environmentId?: string;
  subject: string;
  actor: string;
  outcome: string;
  breaches: Breach[];
  approvedUntil?: string;
  reason?: string;
};
export type Exception = {
  id: string;
  policyId: string;
  policy: string;
  rule?: string;
  ruleName?: string;
  environmentIds: string[];
  subjects: string[];
  reason: string;
  ownerId: string;
  ownerName: string;
  expiresAt: string;
  status: string;
  createdBy: string;
  createdAt: string;
};

export const views = [
  "policies",
  "violations",
  "decisions",
  "exceptions",
  "check",
] as const;
export type View = (typeof views)[number];

export const isDeployPolicies = (hash: string) =>
  /^#deploy-policies([/?]|$)/i.test(hash);
export function viewFrom(hash: string): View {
  const part = hash.replace(/^#/, "").split(/[?/]/)[1] as View;
  return views.includes(part) ? part : "policies";
}
export const viewHref = (v: View) =>
  "#deploy-policies" + (v === "policies" ? "" : "/" + v);

export const modes: [Mode, string][] = [
  ["off", "Off"],
  ["warn", "Warn"],
  ["approve", "Require Approval"],
  ["block", "Block"],
];
/** modeName also reads the compliance log's word for block. */
export const modeName = (m: string) =>
  m === "enforce" ? "Block" : (modes.find(([id]) => id === m)?.[1] ?? m);
export const modeTone = (m: string): Tone =>
  m === "block" || m === "enforce" ? "bad" : m === "off" ? "neutral" : "warn";

export const outcomeWords: Record<string, [string, Tone]> = {
  pass: ["Passes", "good"],
  warn: ["Deploys With a Warning", "warn"],
  approve: ["Needs Approval", "warn"],
  block: ["Blocked", "bad"],
};
export const decisionWords: Record<string, [string, Tone]> = {
  warned: ["Warned", "warn"],
  approval: ["Waiting for Approval", "warn"],
  approved: ["Approved", "good"],
  rejected: ["Rejected", "bad"],
  blocked: ["Blocked", "bad"],
  overridden: ["Overridden", "warn"],
};
export const severityName = (s: string) =>
  s ? s[0].toUpperCase() + s.slice(1) : "";
export const severityTone = (s: string): Tone =>
  s === "critical" || s === "high"
    ? "bad"
    : s === "medium"
      ? "warn"
      : "neutral";

/** Only a deployment held in the last day can be let through. */
export const canOverride = (d: Decision, now = Date.now()) =>
  (d.outcome === "blocked" || d.outcome === "approval") &&
  now - Date.parse(d.at) < 24 * 3600_000;

/** listOf reads one value per line or comma. */
export const listOf = (text: string) =>
  text
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);

const some = (n: number, one: string, many = one + "s") =>
  `${n} ${n === 1 ? one : many}`;

/** scopeWords says what a policy covers. */
export function scopeWords(
  s: Scope,
  names: (id: string) => string = () => "",
): string {
  const parts: string[] = [];
  const env = s.environments ?? [];
  if (env.length)
    parts.push(
      env.length === 1
        ? names(env[0]) || "1 server"
        : some(env.length, "server"),
    );
  if (s.groups?.length) parts.push(some(s.groups.length, "server group"));
  if (s.tags?.length) parts.push("tag " + s.tags.join(", "));
  if (s.projects?.length) parts.push("project " + s.projects.join(", "));
  if (s.assets?.length) parts.push(some(s.assets.length, "asset"));
  if (s.labels?.length) parts.push("label " + s.labels.join(", "));
  const where = parts.length ? parts.join("; ") : "Every server";
  if (s.tenants === "all") return where + "; every tenant";
  if (s.tenants === "chosen")
    return `${where}; ${some(s.tenantIds?.length ?? 0, "tenant")}`;
  return where;
}

/** counted is how many rules a policy has on, by mode. */
export function counted(rules: Rule[]) {
  const words = modes
    .slice(1)
    .reverse()
    .map(([id, name]) => [rules.filter((r) => r.mode === id).length, name])
    .filter(([n]) => n)
    .map(([n, name]) => `${n} ${name}`);
  return words.join(", ") || "No rules on";
}

/** withRule sets one rule, starting with its usual values. */
export function withRule(rules: Rule[], info: RuleInfo, mode: Mode): Rule[] {
  if (mode === "off") return rules.filter((r) => r.rule !== info.id);
  if (rules.some((r) => r.rule === info.id))
    return rules.map((r) => (r.rule === info.id ? { ...r, mode } : r));
  const rule: Rule = { rule: info.id, mode };
  if (info.values) rule.values = [...(info.defaults ?? [])];
  if (info.max) rule.max = info.defaultMax;
  return [...rules, rule];
}

export const blankPolicy = (pack?: Pack): Policy => ({
  id: "",
  name: pack?.name ?? "",
  description: pack?.description ?? "",
  rules: pack?.rules.map((r) => ({ ...r })) ?? [],
  scope: {},
  enabled: true,
  pack: pack?.id ?? "",
  version: 0,
  updatedAt: "",
  updatedBy: "",
  openViolations: 0,
});

/** policyInput is what Core takes; rules that are off are left out. */
export const policyInput = (p: Policy) => ({
  name: p.name.trim(),
  description: p.description.trim(),
  rules: p.rules.filter((r) => r.mode !== "off"),
  scope: p.scope,
  enabled: p.enabled,
  pack: p.pack ?? "",
  version: p.version,
});

/** The kinds with a page of their own, besides Pods; the others are on the
 * cluster's. */
const workloadPages = ["Deployment", "StatefulSet", "DaemonSet"];

/** fixHref is where a violation is fixed: its stack, the container, the
 * workload, or the page of Swarms or clusters. */
export function fixHref(v: Violation): string {
  const link = (...parts: string[]) =>
    "#" + parts.map(encodeURIComponent).join("/");
  if (v.kind === "swarm-service") return link("Docker Swarm");
  if (v.kind === "workload") {
    const [namespace, name = ""] = v.container.split("/");
    if (v.workloadKind === "Pod")
      return link("pod", v.environmentId, namespace, name, "overview");
    if (v.workloadKind && workloadPages.includes(v.workloadKind))
      return link(
        "workload",
        v.environmentId,
        namespace,
        v.workloadKind,
        name,
        "overview",
      );
    return link("Kubernetes");
  }
  return v.stackId
    ? link("stack", v.stackId, "configuration")
    : link("container", v.environmentId, v.container, "overview");
}

/** subjectOf is what an exception for a violation names. */
export function subjectOf(v: Violation): string {
  if (v.kind === "workload") return "workload " + v.container;
  if (v.kind === "swarm-service")
    return v.stack ? "swarm-stack " + v.stack : "swarm-service " + v.container;
  return v.stack ? "stack " + v.stack : "container " + v.container;
}

/** titleOf names what breaks a rule, and placeOf says what and where it
 * is. */
export const titleOf = (v: Violation) =>
  v.kind === "container" ? v.stack || v.container : v.container;
export function placeOf(v: Violation): string {
  const what =
    v.kind === "workload"
      ? (v.workloadKind ?? "Workload")
      : v.kind === "swarm-service"
        ? "Swarm service"
        : v.stack && v.stack !== v.container
          ? v.container
          : "";
  return [what, v.environmentName].filter(Boolean).join(", ");
}

export type FileType = "compose" | "swarm" | "kubernetes";
/** What Check Policy reads, with the words for its form. */
export const fileTypes: Record<
  FileType,
  { name: string; file: string; where: string; any: string }
> = {
  compose: {
    name: "Compose File",
    file: "Compose File",
    where: "Server",
    any: "Any Server",
  },
  swarm: {
    name: "Swarm Stack File",
    file: "Stack File",
    where: "Swarm Manager",
    any: "Any Swarm",
  },
  kubernetes: {
    name: "Kubernetes Manifest",
    file: "Manifest",
    where: "Cluster",
    any: "Any Cluster",
  },
};

/** checkInput is what Core takes; what a type does not read is left out. */
export const checkInput = (i: {
  type: FileType;
  file: string;
  name: string;
  namespace: string;
  envFile: string;
  environmentId: string;
  policyId: string;
}) => ({
  type: i.type,
  files: [i.file],
  name: i.type === "kubernetes" ? "" : i.name.trim(),
  namespace: i.type === "kubernetes" ? i.namespace.trim() : "",
  envFile: i.type === "kubernetes" ? "" : i.envFile,
  environmentId: i.environmentId,
  policyId: i.policyId,
});
