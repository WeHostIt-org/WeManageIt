// Artificial Intelligence (docs/AI.md): the shapes the AI API answers with
// and the small rules the pages share. Keys are never part of any shape:
// the API never returns one.

export type Redaction = {
  secrets: boolean;
  tokens: boolean;
  ips: boolean;
  hostnames: boolean;
  emails: boolean;
  patterns: string[];
};

export type ProviderPolicy = {
  provider: string;
  cloudMode: "none" | "all" | "groups";
  groups: string[];
  keyMode: KeyMode;
  endpoint: string;
  endpointLocal: boolean;
  redaction: Redaction | null;
  models: string[];
  defaultModel: string;
  // Tenants' work may use the provider (off by default).
  allowTenants: boolean;
  version: number;
};

export type KeyMode = "per_user" | "global" | "group" | "disabled";

export type KeyInfo = {
  id: string;
  scope: "user" | "group" | "global";
  provider: string;
  owner?: string;
  ownerName?: string;
  createdAt: string;
  rotatedAt: string | null;
  testedAt: string | null;
  testOk: boolean | null;
  testMessage: string;
  stale: boolean;
};

export type Provider = {
  name: string;
  title: string;
  adapter: string;
  chat: boolean;
  embeddings: boolean;
  locality: "local" | "cloud";
  localCapable: boolean;
  endpoint: string;
  suggestedModels: string[];
  enabledForMe: boolean;
  why?: string;
  policy?: ProviderPolicy;
  keys?: KeyInfo[];
  userKeys: number;
  myKey?: KeyInfo;
};

export type Totals = { calls: number; tokens: number; costUsd: number };

export type Overview = {
  killSwitch: boolean;
  killReason: string;
  killBy: string;
  killAt: string | null;
  canUse: boolean;
  admin: boolean;
  manager: boolean;
  providers: Provider[];
  me: Totals;
  instance?: Totals;
  cloudEnabled: number;
  localReady: number;
  flowsMode: "policy" | "credentials";
  noticeDue: boolean;
  actEnabled: boolean;
  rules: number;
  month: string;
};

export type Policy = {
  killSwitch: boolean;
  killReason: string;
  killBy: string;
  killAt: string | null;
  flowsMode: "policy" | "credentials";
  flowsNotice: "pending" | "answered";
  redaction: Redaction;
  actEnabled: boolean;
  retentionDays: number;
  /** Error Help and logs for AI (AI4): off until turned on. */
  errorHelp: boolean;
  containerLogs: boolean;
  logLines: number;
  logMinutes: number;
  logReadsPerHour: number;
  helpers: Record<string, boolean>;
  digests: boolean;
  knowledge: boolean;
  knowledgeEmbedder: string;
  knowledgeModel: string;
  version: number;
  updatedBy: string;
  updatedAt: string | null;
  providers: Provider[];
  flowCredentials: number;
  noticeDue: boolean;
  notice?: FlowsNoticeInfo;
  canEdit: boolean;
};

// What the pending Flows choice affects.
export type FlowsNoticeInfo = {
  flows: { id: string; name: string; savedBy: string; httpRequest: boolean }[];
  people: { id: string; username: string }[];
};

export type UsageRow = {
  userId: string;
  username?: string;
  provider: string;
  model: string;
  feature: string;
  calls: number;
  unpricedCalls: number;
  inputTokens: number;
  outputTokens: number;
  costUsd: number;
};

export type UserLimit = {
  userId: string;
  username?: string;
  provider: string;
  capUsd: number | null;
  tokens: number | null;
};

export type Me = {
  canUse: boolean;
  providers: Provider[];
  defaultModels: Record<string, string>;
  usage: UsageRow[];
  totals: Totals;
  limits: UserLimit[];
  month: string;
};

export type TestResult = {
  ok: boolean;
  message: string;
  models: { id: string; title?: string }[];
  locality: string;
  adapter: string;
};

export type TreeNode = { key: string; title: string };
export type Tree = {
  categories: (TreeNode & { pages: (TreeNode & { tabs: TreeNode[] })[] })[];
  capabilities: { id: string; title: string }[];
  presets: { id: string; title: string; capabilities: string[] }[];
  groups: { id: string; name: string }[];
  canInstance: boolean;
  canGroups: boolean;
  layers: Layer[];
};
export type Layer = "instance" | "group" | "user";
export type Effect = "allow" | "deny" | "inherit";
export type Rule = {
  id: string;
  layer: Layer;
  subject: string;
  node: string;
  capability: string;
  itemKind?: string;
  itemId?: string;
  effect: Effect;
  reason?: string;
  updatedBy?: string;
};
// One layer's rules and the version every change must name.
export type RuleList = { rules: Rule[]; version: number };
export type Decision = {
  allowed: boolean;
  layer: string;
  reason: string;
  rule?: Rule;
};
export type Effective = {
  userId: string;
  username: string;
  node: string;
  decisions: Record<string, Decision>;
  summary: string;
};
export type RuleDiff = {
  node: string;
  capability: string;
  itemKind?: string;
  itemId?: string;
  effect: Effect;
  before: Effect;
  overridden: string[];
};

/** ruleKey names a rule's place: node, capability and item. */
export const ruleKey = (r: {
  node: string;
  capability: string;
  itemKind?: string;
  itemId?: string;
}) => [r.node, r.capability, r.itemKind ?? "", r.itemId ?? ""].join("|");

/** effectsFor lists the effects a layer may set: a person's own layer
 * only narrows, so it takes no allow. */
export const effectsFor = (layer: Layer): Effect[] =>
  layer === "user" ? ["inherit", "deny"] : ["inherit", "allow", "deny"];

export const effectLabels: Record<Effect, string> = {
  inherit: "Inherit",
  allow: "Allow",
  deny: "Deny",
};

/** nextEffect is the effect a cell moves to when pressed. */
export function nextEffect(layer: Layer, e: Effect): Effect {
  const list = effectsFor(layer);
  return list[(list.indexOf(e) + 1) % list.length];
}

/** pageEffect is what one set of rules does on a page: its own rule and its
 * workspace's, combined as the server does (engine.go): a deny on either
 * wins, and a page without a rule takes its workspace's. overruled says the
 * page's own Allow has no effect. */
export function pageEffect(own: Effect, workspace: Effect) {
  const effect: Effect =
    own === "deny" || workspace === "deny"
      ? "deny"
      : own === "allow" || workspace === "allow"
        ? "allow"
        : "inherit";
  return {
    effect,
    inherited: effect !== "inherit" && own !== effect,
    overruled: own === "allow" && effect === "deny",
  };
}

export type Tally = { allow: number; deny: number; unset: number };

/** tallyOf counts what a set of rules does on every page of a workspace,
 * for every capability. */
export function tallyOf(
  category: { key: string; pages: { key: string }[] },
  capabilities: { id: string }[],
  effectAt: (node: string, capability: string) => Effect,
): Tally {
  const out: Tally = { allow: 0, deny: 0, unset: 0 };
  for (const c of capabilities) {
    const workspace = effectAt(category.key, c.id);
    const effects = category.pages.length
      ? category.pages.map(
          (p) => pageEffect(effectAt(p.key, c.id), workspace).effect,
        )
      : [workspace];
    for (const e of effects) out[e === "inherit" ? "unset" : e]++;
  }
  return out;
}

/** tallyText is a workspace's state in words. */
export function tallyText({ allow, deny, unset }: Tally) {
  if (!allow && !deny) return "Not Set";
  if (!deny && !unset) return "All Allowed";
  if (!allow && !unset) return "All Denied";
  return [
    allow && `${allow} Allowed`,
    deny && `${deny} Denied`,
    unset && `${unset} Not Set`,
  ]
    .filter(Boolean)
    .join(" | ");
}

export const keyModeLabels: Record<KeyMode, string> = {
  per_user: "Per User",
  group: "Group",
  global: "Global",
  disabled: "Disabled",
};

export const keyModeHelp: Record<KeyMode, string> = {
  per_user:
    "Each person brings their own key on My AI; a group or global key is used when they have none.",
  group: "A key per group; a global key is used for people without one.",
  global: "One key for everyone.",
  disabled: "Nobody may use this provider.",
};

export const cloudModeLabels: Record<ProviderPolicy["cloudMode"], string> = {
  none: "Off (Local Only)",
  all: "Everyone with Use AI",
  groups: "Chosen Groups",
};

/** providerState says, in words, whether a person may use a provider now. */
export function providerState(p: Provider): {
  tone: "good" | "warn" | "bad" | "neutral";
  text: string;
} {
  if (p.enabledForMe)
    return {
      tone: "good",
      text: p.locality === "local" ? "Ready, Local" : "Ready, Cloud",
    };
  if (p.policy?.keyMode === "disabled")
    return { tone: "neutral", text: "Disabled" };
  if (p.locality === "cloud" && p.policy && p.policy.cloudMode === "none")
    return { tone: "neutral", text: "Cloud Use Off" };
  return { tone: "warn", text: "Not Available to You" };
}

/** keyState describes a stored key without its value. */
export function keyState(k: KeyInfo): {
  tone: "good" | "warn" | "bad" | "neutral";
  text: string;
} {
  if (k.stale) return { tone: "warn", text: "Enter Again: Address Changed" };
  if (k.testOk === true) return { tone: "good", text: "Works" };
  if (k.testOk === false) return { tone: "bad", text: "Test Failed" };
  return { tone: "neutral", text: "Not Tested" };
}

export const usd = (v: number) =>
  "$" +
  v.toLocaleString("en-US", {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  });

/** compact shows a token count briefly. */
export function compact(n: number) {
  if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 0 : 1) + "M";
  if (n >= 1e3) return (n / 1e3).toFixed(n >= 1e4 ? 0 : 1) + "K";
  return String(n);
}

/** parsePatterns reads custom redaction patterns, one per line. */
export const parsePatterns = (text: string) =>
  text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

/** badPattern names the first pattern that is not a valid regular
 * expression, or "". */
export function badPattern(patterns: string[]) {
  for (const p of patterns) {
    try {
      new RegExp(p);
    } catch {
      return p;
    }
  }
  return "";
}

/** itemKindOf turns a search result's type into an override's item kind:
 * lower case letters, digits and hyphens, as the engine accepts. */
export const itemKindOf = (type: string) =>
  type
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, 40);

/** isOverride says a rule is finer than a page: one item, or a page's tab. */
export const isOverride = (r: { node: string; itemKind?: string }) =>
  !!r.itemKind || r.node.split("/").length > 2;

/** nodeTitle names a node of the tree in words ("Infrastructure, Cloud,
 * Servers"), or returns its key when the tree does not know it. */
export function nodeTitle(tree: Tree, key: string) {
  for (const c of tree.categories) {
    if (c.key === key) return c.title;
    for (const p of c.pages) {
      if (p.key === key) return c.title + ", " + p.title;
      for (const t of p.tabs ?? [])
        if (t.key === key) return c.title + ", " + p.title + ", " + t.title;
    }
  }
  return key;
}
