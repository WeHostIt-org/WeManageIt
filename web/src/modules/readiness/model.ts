// Readiness: what Core answers (docs/READINESS.md), the page's address and
// the words for states, levels and tiers.
import type { Tone } from "../../components/workspace";
import { criticalityLabels } from "../inventory/types";

export type State =
  "pass" | "fail" | "unknown" | "not-applicable" | "exempt" | "hidden";
export type Level = {
  id: string;
  name: string;
  score: number;
  required: string[];
};
export type Exemption = {
  id: string;
  serviceId: string;
  service?: string;
  check: string;
  checkName?: string;
  reason: string;
  expiresAt: string;
  createdBy: string;
  createdAt: string;
  endedAt: string | null;
  endedBy: string;
  state: "active" | "expired" | "ended";
};
export type Result = {
  key: string;
  name: string;
  group: string;
  state: State;
  detail: string;
  weight: number;
  fix?: string;
  link?: string;
  exemption?: Exemption;
};
export type Shortfall = {
  ruleId: string;
  rule: string;
  level: string;
  blocks: boolean;
};
export type Card = {
  id: string;
  name: string;
  ownerId: string;
  ownerName: string;
  tier: number;
  stage: string;
  project: string;
  score: number;
  level: { id: string; name: string } | null;
  next: { id: string; name: string; score: number; checks: string[] } | null;
  rank: number;
  met: number;
  missing: number;
  exempt: number;
  checks: Result[];
  shortfalls: Shortfall[];
  collectedAt: string | null;
  change: number | null;
};
export type Point = {
  day: string;
  score: number;
  level?: string;
  services?: number;
};
export type ServiceView = Card & {
  trend: Point[];
  exemptions: Exemption[];
  manage: boolean;
};
export type Cell = {
  ownerId: string;
  ownerName: string;
  tier: number;
  services: number;
  score: number;
  below: number;
};
export type Gap = {
  check: string;
  name: string;
  services: number;
  applies: number;
};
export type Slip = {
  id: string;
  name: string;
  tier: number;
  from: number;
  to: number;
  fromLevel: string;
  toLevel: string;
  lost: string[];
};
export type Overview = {
  services: number;
  score: number;
  below: number;
  levels: (Level & { services: number })[];
  heatmap: Cell[];
  teams: Cell[];
  tiers: Cell[];
  gaps: Gap[];
  slipped: Slip[];
  trend: Point[];
  collectedAt: string | null;
  manage: boolean;
};
export type CheckInfo = {
  key: string;
  name: string;
  group: string;
  description: string;
  weight: number;
  defaultWeight: number;
  custom: boolean;
};
export type Condition = { field: string; op: string; value: string };
export type Query = {
  of: "service" | "parts";
  partKind: string;
  need: "every" | "any" | "none" | "";
  conditions: Condition[];
};
export type CustomCheck = {
  id: string;
  name: string;
  description: string;
  fix: string;
  link: string;
  kind: "inventory" | "flow";
  weight: number;
  enabled: boolean;
  query?: Query;
  flowId?: string;
  flowName?: string;
  everyHours?: number;
  version: number;
  updatedBy: string;
  updatedAt: string;
  answeredAt: string | null;
  error: string;
};
export type Catalog = {
  checks: CheckInfo[];
  levels: Level[];
  manage: boolean;
  custom: CustomCheck[];
  fields: string[];
  comparisons: string[];
  flows: boolean;
};
export type Rule = {
  id: string;
  name: string;
  tiers: number[];
  levelId: string;
  alert: boolean;
  block: boolean;
  enabled: boolean;
  version: number;
  updatedBy: string;
  updatedAt: string;
};
export type Settings = {
  weights: Record<string, number>;
  levels: Level[];
  backupHours: number;
  restoreTestDays: number;
  tlsDays: number;
  intervalMinutes: number;
  historyDays: number;
  alertSlipped: boolean;
  version: number;
  updatedBy: string;
  updatedAt: string;
};
export type Preview = {
  id: string;
  name: string;
  state: State;
  detail: string;
};

/** states are the tone and words of each answer. */
export const states: Record<State, [Tone, string]> = {
  pass: ["good", "Met"],
  fail: ["bad", "Not Met"],
  unknown: ["unknown", "Unknown"],
  "not-applicable": ["neutral", "Does Not Apply"],
  exempt: ["neutral", "Exempt"],
  hidden: ["unknown", "Not Visible to You"],
};

export const tierWords = (tier: number) => (tier ? `Tier ${tier}` : "No Tier");
/** tierLabel adds what the inventory calls the tier. */
export const tierLabel = (tier: number) =>
  tier && criticalityLabels[tier]
    ? `Tier ${tier} (${criticalityLabels[tier]})`
    : tierWords(tier);
export const teamWords = (c: { ownerId: string; ownerName: string }) =>
  c.ownerId ? c.ownerName || "Unnamed Team" : "No Team";

/** toneOf is how good a level is: the highest is good, none is bad. */
export function toneOf(rank: number, levels: number): Tone {
  if (rank <= 0) return "bad";
  return rank >= levels ? "good" : "warn";
}

/** rankAt is the highest level whose score is reached; a level can also
 * require checks, so this only colours averages. */
export const rankAt = (score: number, levels: { score: number }[]) =>
  levels.filter((l) => score >= l.score).length;

export type Filters = {
  owner: string;
  tier: string;
  level: string;
  check: string;
  below: boolean;
  q: string;
};
export const noFilters: Filters = {
  owner: "",
  tier: "",
  level: "",
  check: "",
  below: false,
  q: "",
};
export const views = [
  "overview",
  "services",
  "exemptions",
  "rules",
  "checks",
  "settings",
] as const;
export type View = (typeof views)[number];
export type Route = { service: string; view: View; filters: Filters };

/** isReadiness says whether an address is this page's. */
export const isReadiness = (hash: string) => /^#readiness([/?]|$)/i.test(hash);

/** routeFrom reads #readiness/<service> and #readiness?view=…&check=…. */
export function routeFrom(hash: string): Route {
  const [path, query = ""] = hash.replace(/^#/, "").split("?");
  const q = new URLSearchParams(query);
  const view = q.get("view") as View;
  let service = "";
  try {
    service = decodeURIComponent(path.split("/")[1] ?? "");
  } catch {
    // A broken address opens the overview.
  }
  return {
    service,
    view: views.includes(view) ? view : "overview",
    filters: {
      owner: q.get("owner") ?? "",
      tier: q.get("tier") ?? "",
      level: q.get("level") ?? "",
      check: q.get("check") ?? "",
      below: q.get("below") === "1",
      q: q.get("q") ?? "",
    },
  };
}

/** queryOf is the query Core and the address share. */
export function queryOf(f: Partial<Filters>): URLSearchParams {
  const q = new URLSearchParams();
  for (const k of ["owner", "tier", "level", "check", "q"] as const) {
    const v = f[k];
    if (v) q.set(k, v);
  }
  if (f.below) q.set("below", "1");
  return q;
}
export const withQuery = (path: string, q: URLSearchParams) => {
  const s = q.toString();
  return path + (s ? "?" + s : "");
};

export const serviceHref = (id: string) =>
  "#readiness/" + encodeURIComponent(id);
export function viewHref(view: View, f: Partial<Filters> = {}) {
  if (view === "overview") return "#readiness";
  const q = queryOf(f).toString();
  return `#readiness?view=${view}${q ? "&" + q : ""}`;
}

/** missing are the checks to act on: the heaviest first. */
export const missing = (c: { checks: Result[] }) =>
  c.checks
    .filter((x) => x.state === "fail" || x.state === "unknown")
    .sort((a, b) => b.weight - a.weight);

/** groups keeps the checks in the order of their groups. */
export function groups<T extends { group: string }>(
  checks: T[],
): [string, T[]][] {
  const out = new Map<string, T[]>();
  for (const c of checks) out.set(c.group, [...(out.get(c.group) ?? []), c]);
  return [...out];
}

export const changeWords = (n: number | null | undefined) =>
  n === null || n === undefined
    ? "No earlier score"
    : n === 0
      ? "Same as a week ago"
      : `${n > 0 ? "+" : "−"}${Math.abs(n)} in a week`;

/** nextWords says what the next level still takes. */
export function nextWords(
  c: Pick<Card, "next" | "score">,
  name: (key: string) => string,
) {
  if (!c.next) return "The highest level";
  const parts: string[] = [];
  if (c.score < c.next.score) parts.push(`a score of ${c.next.score}`);
  if (c.next.checks.length) parts.push(c.next.checks.map(name).join(", "));
  return parts.length
    ? `${c.next.name} takes ${parts.join(" and ")}`
    : `${c.next.name} is next`;
}

export const fieldLabels: Record<string, string> = {
  kind: "Kind",
  name: "Name",
  key: "Key",
  stage: "Stage",
  tier: "Tier",
  owner: "Owner",
  project: "Project",
  source: "Source",
  description: "Description",
  tags: "Tags",
};
export const opLabels: Record<string, string> = {
  is: "is",
  "is-not": "is not",
  contains: "contains",
  "not-contains": "does not contain",
  matches: "matches the pattern",
  set: "is set",
  "not-set": "is not set",
  "at-least": "is at least",
  "at-most": "is at most",
};
export const takesValue = (op: string) => op !== "set" && op !== "not-set";

export const blankQuery = (): Query => ({
  of: "service",
  partKind: "",
  need: "every",
  conditions: [{ field: "description", op: "set", value: "" }],
});
export const blankCheck = (): CustomCheck => ({
  id: "",
  name: "",
  description: "",
  fix: "",
  link: "",
  kind: "inventory",
  weight: 10,
  enabled: true,
  query: blankQuery(),
  flowId: "",
  everyHours: 24,
  version: 0,
  updatedBy: "",
  updatedAt: "",
  answeredAt: null,
  error: "",
});

export const cleanQuery = (q: Query): Query => ({
  of: q.of,
  partKind: q.of === "parts" ? q.partKind.trim() : "",
  need: q.of === "parts" ? q.need || "every" : "every",
  conditions: q.conditions.map((c) => ({
    ...c,
    value: takesValue(c.op) ? c.value : "",
  })),
});

/** checkInput is what saving a custom check sends. */
export function checkInput(c: CustomCheck) {
  const { name, description, fix, link, kind, weight, enabled, version } = c;
  const base = {
    name,
    description,
    fix,
    link,
    kind,
    weight,
    enabled,
    version,
  };
  return kind === "inventory"
    ? { ...base, query: cleanQuery(c.query ?? blankQuery()) }
    : { ...base, flowId: c.flowId, everyHours: c.everyHours };
}

/** newLevel adds a step above the last with an ID nothing uses yet. */
export function newLevel(levels: Level[]): Level {
  let n = levels.length + 1;
  while (levels.some((l) => l.id === `level-${n}`)) n++;
  return {
    id: `level-${n}`,
    name: "",
    score: Math.min(100, (levels[levels.length - 1]?.score ?? 0) + 5),
    required: [],
  };
}

/** ruleWords says what a rule asks and does. */
export function ruleWords(
  r: Pick<Rule, "tiers" | "levelId" | "alert" | "block">,
  levels: Level[],
) {
  const level = levels.find((l) => l.id === r.levelId)?.name ?? "a level";
  const does = [
    r.alert && "raises an alert",
    r.block && "blocks deployments",
  ].filter(Boolean);
  return `${r.tiers.map(tierWords).join(", ")} must reach ${level}: ${does.join(" and ") || "shown only"}.`;
}
