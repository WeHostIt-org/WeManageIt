// What the Secrets page (docs/SECRETS.md) reads and how it words it. No type
// here holds a value except Revealed, which the reveal dialog keeps only
// while the value is on screen.
import type { Tone } from "../../components/workspace";

export type Finding = {
  kind:
    | "expired"
    | "expiring"
    | "weak"
    | "reused"
    | "shared"
    | "stale"
    | "unused"
    | "broad";
  level: "info" | "warning" | "critical";
  text: string;
};

export type Sensitivity = "low" | "normal" | "high" | "critical";

export type Secret = {
  id: string;
  source: string;
  sourceLabel: string;
  ref: string;
  name: string;
  workspaceId: string;
  backend: string;
  detail: string;
  reference: boolean;
  /** Core may change and delete the value in the backend. */
  managed: boolean;
  owner: string;
  ownerKind: OwnerKind;
  ownerRef: string;
  production: boolean;
  purpose: string;
  sensitivity: Sensitivity;
  expiresAt: string | null;
  expiresOn: string | null;
  createdAt: string | null;
  changedAt: string | null;
  lastUsedAt: string | null;
  firstSeen: string;
  seenAt: string;
  gone: boolean;
  version: number;
  uses: number;
  servers: number;
  tracked: boolean;
  canReveal: boolean;
  canRotate: boolean;
  canDelete: boolean;
  findings: Finding[];
};

export type Inventory = {
  items: Secret[];
  scannedAt: string | null;
  sources: Record<string, string>;
};

export type Usage = {
  kind: string;
  ref: string;
  name: string;
  serverId: string;
  server: string;
  detail: string;
  redeploy: boolean;
};

export type Edge = {
  secretId: string;
  secretName: string;
  source: string;
  usage: Usage;
};

export type Impact = {
  usages: Usage[];
  redeploy: number;
  live: number;
  fresh: boolean;
  scannedAt: string;
};

export type SecretRequest = {
  id: string;
  kind: "reveal" | "delete" | "production" | "store";
  username: string;
  reason: string;
  state: "waiting" | "approved" | "done" | "rejected" | "expired";
  approver: string;
  createdAt: string;
  openUntil: string | null;
  doneAt: string | null;
  canOpen: boolean;
  breakGlass: boolean;
};

export type Detail = {
  secret: Secret;
  usages: Usage[];
  requests: SecretRequest[];
  secondApprover: boolean;
  hideSeconds: number;
  /** breakGlass: an administrator may skip the second one in an emergency. */
  breakGlass: boolean;
};

export type Revealed = {
  state: "revealed" | "waiting";
  requestId: string;
  value?: string;
  hideSeconds: number;
};

export type Settings = {
  scanMinutes: number;
  searchHours: number;
  logSeenDays: number;
  commitScan: boolean;
  commitMinutes: number;
  commitLimit: number;
  commitEntropy: boolean;
  commitExclude: string;
  filesApprover: boolean;
  filesMinutes: number;
  filesKeepHours: number;
  filesDropOnStop: boolean;
  filesDropSensitive: boolean;
  unusedDays: number;
  staleDays: number;
  expiringDays: number;
  maxConsumers: number;
  alerts: boolean;
  secondApprover: boolean;
  approveRotations: boolean;
  productionApprover: boolean;
  breakGlass: boolean;
  grantedReveals: boolean;
  bindNeedsGrant: boolean;
  hostGroupTags: string;
  backendApprover: boolean;
  aiFiles: boolean;
  leaseHours: number;
  notifyOwner: boolean;
  accessHours: number;
  revealMinutes: number;
  hideSeconds: number;
  stuckDays: number;
  healthMinutes: number;
  tokenDays: number;
  version: number;
};

/** StoreChoice is a backend where a secret can be kept. backend names it in
 * requests: empty is the default OpenBao or Vault one. */
export type StoreChoice = {
  backend: string;
  name: string;
  kind: string;
  address: string;
  available: boolean;
  message: string;
  prefix: string;
};

/** Store is where a secret can be kept instead of in Core: the default
 * OpenBao or Vault backend, and every choice. */
export type Store = {
  available: boolean;
  message: string;
  name: string;
  kind: string;
  address: string;
  choices: StoreChoice[];
};

/** pathHelp words a path for a kind of backend. */
export const pathHelp = (kind: string) =>
  kind === "azure"
    ? {
        label: "Secret Name",
        hint: "Letters, digits and dashes, such as shop-api-token.",
        example: "shop-api-token",
      }
    : kind === "aws"
      ? {
          label: "Secret Name",
          hint: "Such as shop/api. Add #field to keep it as one field of a JSON secret: shop/api#token.",
          example: "shop/api#token",
        }
      : {
          label: "Path in the Backend",
          hint: "mount/path#key, such as secret/shop/api#token.",
          example: "secret/shop/api#token",
        };

/** SettingsView is the settings in force, with a request to stop requiring
 * a second administrator that waits for another one. */
export type SettingsView = Settings & {
  pending: {
    username: string;
    reason: string;
    createdAt: string;
    secondApprover: boolean;
    approveRotations: boolean;
    productionOnly: boolean;
    breakGlass: boolean;
    bindings: boolean;
    backends: boolean;
    files: boolean;
    granted: boolean;
    aiFiles: boolean;
  } | null;
};

/** PendingTarget is a Server or Stack that waits for an approval. */
export type PendingTarget = { target: string; name: string };

export const findingLabels: Record<Finding["kind"], string> = {
  expired: "Expired",
  expiring: "Expires Soon",
  weak: "Weak",
  reused: "Reused",
  shared: "Shared Too Widely",
  stale: "Not Rotated",
  unused: "Unused",
  broad: "Broader Than Needed",
};

export const findingTone = (f: Finding): Tone =>
  f.level === "critical" ? "bad" : f.level === "warning" ? "warn" : "neutral";

const usageKinds: Record<string, string> = {
  action: "Action",
  app: "App",
  backup_repository: "Backup Repository",
  config_file: "Config Files",
  container: "Container",
  credential: "Credential",
  flow: "Flow",
  git_file: "File in Git",
  git_repository: "Git Repository",
  infrastructure: "Infrastructure Code",
  plugin: "Plugin",
  procedure: "Procedure",
  remote_connection: "Remote Connection",
  schedule: "Schedule",
  shared: "Shared Configuration",
  ssh_server: "SSH Server",
  stack: "Stack",
  trigger: "Event Trigger",
};

export const usageKind = (kind: string) => usageKinds[kind] ?? kind;

export const sensitivities: { value: Sensitivity; label: string }[] = [
  { value: "low", label: "Low" },
  { value: "normal", label: "Normal" },
  { value: "high", label: "High" },
  { value: "critical", label: "Critical" },
];

/** usesText says how many things use a secret, and never claims "none" for
 * a kind of secret the usage map does not follow. */
export function usesText(s: Pick<Secret, "uses" | "servers" | "tracked">) {
  if (s.uses === 0) return s.tracked ? "Nothing" : "Not tracked";
  const what = s.uses === 1 ? "1 use" : `${s.uses.toLocaleString()} uses`;
  return s.servers > 0
    ? `${what} on ${s.servers} ${s.servers === 1 ? "Server" : "Servers"}`
    : what;
}

export type Filter = {
  text: string;
  source: string;
  finding: "" | "any" | Finding["kind"];
};

/** matches is the list's filter; it searches metadata only. */
export function matches(s: Secret, f: Filter) {
  if (f.source && s.source !== f.source) return false;
  if (f.finding === "any" && s.findings.length === 0) return false;
  if (
    f.finding &&
    f.finding !== "any" &&
    !s.findings.some((x) => x.kind === f.finding)
  )
    return false;
  const q = f.text.trim().toLowerCase();
  return (
    !q ||
    [s.name, s.owner, s.purpose, s.detail, s.sourceLabel].some((v) =>
      v.toLowerCase().includes(q),
    )
  );
}

export function counts(items: Secret[]) {
  const live = items.filter((s) => !s.gone);
  const having = (...kinds: Finding["kind"][]) =>
    live.filter((s) => s.findings.some((f) => kinds.includes(f.kind))).length;
  return {
    secrets: live.length,
    attention: live.filter((s) => s.findings.some((f) => f.level !== "info"))
      .length,
    expiring: having("expired", "expiring"),
    unused: having("unused"),
  };
}

/** reasonProblem mirrors Core's rule for a written reason. */
export const reasonProblem = (reason: string) => {
  const n = reason.trim().length;
  return n < 5
    ? "Write a reason of at least 5 characters."
    : n > 500
      ? "Keep the reason to 500 characters."
      : "";
};

// ---- the reveal ------------------------------------------------------------

/** RevealState is what the reveal dialog shows. The value exists in "shown"
 * and nowhere else: hiding, closing and the timer all drop it. */
export type RevealState =
  | { step: "ask"; error: string }
  | { step: "sending" }
  | { step: "waiting" }
  | { step: "shown"; value: string; left: number }
  | { step: "hidden" };

export type RevealEvent =
  | { type: "send" }
  | { type: "answer"; answer: Revealed }
  | { type: "fail"; error: string }
  | { type: "tick" }
  | { type: "hide" };

/** clearCopied takes a revealed value off the clipboard, unless something
 * else was copied since. A browser that does not say what is there has it
 * cleared too. False means the browser did not allow it. */
export async function clearCopied(
  clipboard: Pick<Clipboard, "writeText"> &
    Partial<Pick<Clipboard, "readText">>,
  value: string,
): Promise<boolean> {
  try {
    const now = await clipboard.readText?.();
    if (now !== undefined && now !== value) return true;
  } catch {
    // Reading is not allowed; writing may be.
  }
  try {
    await clipboard.writeText("");
    return true;
  } catch {
    return false;
  }
}

export function revealStep(s: RevealState, e: RevealEvent): RevealState {
  switch (e.type) {
    case "send":
      return { step: "sending" };
    case "fail":
      return { step: "ask", error: e.error };
    case "answer":
      // An answer to a dialog that moved on is dropped with its value.
      if (s.step !== "sending") return s;
      return e.answer.state === "revealed"
        ? {
            step: "shown",
            value: e.answer.value ?? "",
            left: e.answer.hideSeconds,
          }
        : { step: "waiting" };
    case "tick":
      if (s.step !== "shown") return s;
      return s.left <= 1 ? { step: "hidden" } : { ...s, left: s.left - 1 };
    case "hide":
      return s.step === "shown" ? { step: "hidden" } : s;
  }
}

const requestStates: Record<
  SecretRequest["state"],
  { text: string; tone: Tone }
> = {
  waiting: { text: "Waiting for approval", tone: "warn" },
  approved: { text: "Approved", tone: "good" },
  done: { text: "Done", tone: "good" },
  rejected: { text: "Rejected", tone: "bad" },
  expired: { text: "Expired", tone: "neutral" },
};

export const requestState = (r: Pick<SecretRequest, "state">) =>
  requestStates[r.state];

// ---- settings ---------------------------------------------------------------

export const numberFields: {
  key:
    | "scanMinutes"
    | "searchHours"
    | "logSeenDays"
    | "commitMinutes"
    | "commitLimit"
    | "filesMinutes"
    | "filesKeepHours"
    | "expiringDays"
    | "staleDays"
    | "unusedDays"
    | "maxConsumers"
    | "revealMinutes"
    | "hideSeconds"
    | "accessHours"
    | "stuckDays"
    | "healthMinutes"
    | "tokenDays"
    | "leaseHours";
  label: string;
  min: number;
  max: number;
  group:
    | "inventory"
    | "commits"
    | "reveal"
    | "access"
    | "rotation"
    | "backends"
    | "files";
}[] = [
  {
    key: "scanMinutes",
    label: "Scan Every (Minutes)",
    min: 5,
    max: 1440,
    group: "inventory",
  },
  {
    key: "searchHours",
    label: "Look for Exposed Values Every (Hours, 0 Is Never)",
    min: 0,
    max: 720,
    group: "inventory",
  },
  {
    key: "logSeenDays",
    label: "List Values Seen in Logs For (Days)",
    min: 1,
    max: 365,
    group: "inventory",
  },
  {
    key: "commitMinutes",
    label: "Ask Repositories for New Commits Every (Minutes)",
    min: 1,
    max: 1440,
    group: "commits",
  },
  {
    key: "commitLimit",
    label: "Read at Most (Commits at a Time)",
    min: 1,
    max: 1000,
    group: "commits",
  },
  {
    key: "filesMinutes",
    label: "Check Servers Every (Minutes)",
    min: 1,
    max: 1440,
    group: "files",
  },
  {
    key: "filesKeepHours",
    label: "Keep Files Without Core For (Hours, 0 Is Always)",
    min: 0,
    max: 8760,
    group: "files",
  },
  {
    key: "expiringDays",
    label: "Expires Soon Within (Days)",
    min: 1,
    max: 365,
    group: "inventory",
  },
  {
    key: "staleDays",
    label: "Not Rotated After (Days)",
    min: 1,
    max: 3650,
    group: "inventory",
  },
  {
    key: "unusedDays",
    label: "Unused After (Days)",
    min: 1,
    max: 3650,
    group: "inventory",
  },
  {
    key: "maxConsumers",
    label: "Shared Too Widely Above (Uses)",
    min: 1,
    max: 1000,
    group: "inventory",
  },
  {
    key: "revealMinutes",
    label: "Approved Reveal Stays Open (Minutes)",
    min: 1,
    max: 60,
    group: "reveal",
  },
  {
    key: "hideSeconds",
    label: "Hide the Value After (Seconds)",
    min: 5,
    max: 300,
    group: "reveal",
  },
  {
    key: "accessHours",
    label: "Longest Access Someone May Ask For (Hours)",
    min: 1,
    max: 8760,
    group: "access",
  },
  {
    key: "stuckDays",
    label: "Keep a Stuck Rotation's Values For (Days)",
    min: 1,
    max: 90,
    group: "rotation",
  },
  {
    key: "healthMinutes",
    label: "Check Backends Every (Minutes)",
    min: 1,
    max: 1440,
    group: "backends",
  },
  {
    key: "tokenDays",
    label: "Alert Before a Backend Token Ends (Days)",
    min: 1,
    max: 90,
    group: "backends",
  },
  {
    key: "leaseHours",
    label: "Renew a Lent Database Account For (Hours)",
    min: 1,
    max: 720,
    group: "backends",
  },
];

export function settingsProblems(s: Settings) {
  const out = numberFields
    .filter(
      (f) =>
        !Number.isInteger(s[f.key]) || s[f.key] < f.min || s[f.key] > f.max,
    )
    .map(
      (f) =>
        `${f.label}: ${f.min.toLocaleString()} to ${f.max.toLocaleString()}.`,
    );
  if (s.hostGroupTags.length > 40 || /[\s,]/.test(s.hostGroupTags))
    out.push(
      "Host Groups Are Tags That Begin With: at most 40 characters, without spaces or commas.",
    );
  const without = s.commitExclude.split("\n").filter((l) => l.trim());
  if (without.length > 100 || without.some((l) => l.trim().length > 200))
    out.push("Paths to Leave Out: at most 100 lines of 200 characters each.");
  return out;
}

/** strictness is how many reveals need a second administrator: 0 none, 1
 * those of production secrets, 2 every one. */
export const strictness = (s: Settings) =>
  s.secondApprover ? 2 : s.productionApprover ? 1 : 0;

/** turnsOff says whether saving loosens a rule that makes two
 * administrators agree. That needs a reason, and another administrator to
 * approve it. */
export const turnsOff = (a: Settings, b: Settings) =>
  strictness(b) < strictness(a) ||
  (a.approveRotations && !b.approveRotations) ||
  (a.bindNeedsGrant && !b.bindNeedsGrant) ||
  (a.backendApprover && !b.backendApprover) ||
  (a.filesApprover && !b.filesApprover) ||
  (!a.grantedReveals && b.grantedReveals) ||
  (!a.aiFiles && b.aiFiles) ||
  (strictness(a) > 0 && b.breakGlass && !a.breakGlass);

/** pendingText words what a waiting request would allow. */
export function pendingText(p: NonNullable<SettingsView["pending"]>) {
  return [
    p.secondApprover &&
      (p.productionOnly
        ? "reveal secrets that are not production without a second administrator"
        : "reveal secrets without a second administrator"),
    p.approveRotations && "rotate secrets without a second administrator",
    p.breakGlass && "reveal secrets at once with break-glass",
    p.bindings && "let operators bind any secret without a grant",
    p.backends && "set values in a backend without a second administrator",
    p.files && "release config files without a second administrator",
    p.granted && "let people who are no administrators ask to see values",
    p.aiFiles && "let AI clients read the text and values of config files",
  ]
    .filter(Boolean)
    .join(", ");
}

/** settingsInput is what is saved: the settings without what Core adds. */
export function settingsInput(s: Settings, reason: string) {
  const { pending: _, ...settings } = s as SettingsView;
  return { ...settings, reason };
}

/** settingsChanges lists what saving would change, in words. */
export function settingsChanges(a: Settings, b: Settings) {
  const out = numberFields
    .filter((f) => a[f.key] !== b[f.key])
    .map((f) => `${f.label} from ${a[f.key]} to ${b[f.key]}`);
  if (a.alerts !== b.alerts)
    out.push(b.alerts ? "Turn alerts on" : "Turn alerts off");
  if (a.commitScan !== b.commitScan)
    out.push(
      b.commitScan
        ? "Scan new commits for secrets"
        : "Stop scanning new commits for secrets",
    );
  if (a.commitEntropy !== b.commitEntropy)
    out.push(
      b.commitEntropy
        ? "Report random-looking strings in commits"
        : "Report only known kinds of secrets in commits",
    );
  if (a.commitExclude !== b.commitExclude)
    out.push("Change the paths the scan of commits leaves out");
  if (strictness(a) !== strictness(b))
    out.push(
      [
        "A reveal no longer needs a second administrator",
        "Reveals and rotations of production secrets wait for a second administrator, others do not",
        "Every reveal and rotation waits for a second administrator",
      ][strictness(b)],
    );
  if (a.breakGlass !== b.breakGlass)
    out.push(
      b.breakGlass
        ? "One administrator may reveal at once with break-glass"
        : "Turn break-glass off",
    );
  if (a.grantedReveals !== b.grantedReveals)
    out.push(
      b.grantedReveals
        ? "People with the reveal right may ask for a value"
        : "Only administrators may ask for a value",
    );
  if (a.bindNeedsGrant !== b.bindNeedsGrant)
    out.push(
      b.bindNeedsGrant
        ? "Operators need a grant to bind a secret"
        : "Operators may bind any secret",
    );
  if (a.hostGroupTags !== b.hostGroupTags)
    out.push(
      b.hostGroupTags
        ? `Server tags that begin with ${b.hostGroupTags} are host groups`
        : "Every server tag is a host group",
    );
  if (a.backendApprover !== b.backendApprover)
    out.push(
      b.backendApprover
        ? "New values in a backend wait for a second administrator"
        : "New values in a backend need no second administrator",
    );
  if (a.filesApprover !== b.filesApprover)
    out.push(
      b.filesApprover
        ? "Releases of production config files wait for a second administrator"
        : "Releases of production config files need no second administrator",
    );
  if (a.filesDropOnStop !== b.filesDropOnStop)
    out.push(
      b.filesDropOnStop
        ? "Agents remove config files when they stop"
        : "Config files stay when an agent stops",
    );
  if (a.filesDropSensitive !== b.filesDropSensitive)
    out.push(
      b.filesDropSensitive
        ? "Agents remove sensitive config files when they stop"
        : "Sensitive config files stay when an agent stops",
    );
  if (a.aiFiles !== b.aiFiles)
    out.push(
      b.aiFiles
        ? "AI clients may read the text and values of config files"
        : "AI clients see only the names of config files",
    );
  if (a.notifyOwner !== b.notifyOwner)
    out.push(
      b.notifyOwner
        ? "Tell the owner about each reveal"
        : "Do not tell the owner about a reveal",
    );
  if (a.approveRotations !== b.approveRotations)
    out.push(
      b.approveRotations
        ? "Rotations someone starts wait for a second administrator"
        : "Rotations someone starts no longer need a second administrator",
    );
  return out;
}

// ---- access ------------------------------------------------------------------

export type OwnerKind =
  "" | "user" | "group" | "project" | "host_group" | "tenant";
export type Right = "use" | "bind" | "reveal" | "manage";
export type AppliesKind =
  "any" | "workspace" | "server" | "host_group" | "stack" | "project";

export type Access = {
  id: string;
  secretId: string;
  secretName: string;
  principalKind: "user" | "group";
  principalId: string;
  principalName: string;
  rights: Right[];
  appliesKind: AppliesKind;
  appliesRef: string;
  appliesName: string;
  state: "waiting" | "active" | "rejected" | "expired" | "revoked";
  reason: string;
  createdBy: string;
  approver: string;
  createdAt: string;
  expiresAt: string | null;
  endedAt: string | null;
  endedBy: string;
  /** pending joined the host group or project later: it does not count yet. */
  pending: PendingTarget[];
};

export type Choice = { id: string; name: string };
export type Choices = {
  users: Choice[];
  groups: Choice[];
  workspaces: Choice[];
  servers: Choice[];
  hostGroups: Choice[];
  stacks: Choice[];
  projects: Choice[];
  tenants: Choice[];
};

/** Handover is a use of a secret that a second administrator agreed to. */
export type Handover = {
  id: string;
  secret: string;
  consumer: string;
  username: string;
  approver: string;
  agreedAt: string;
  usedAt: string | null;
};

export type MyAccess = {
  access: Access[];
  reveals: { secretId: string; secretName: string; request: SecretRequest }[];
  reveal: boolean;
  maxHours: number;
};

export const rights: { value: Right; label: string; help: string }[] = [
  {
    value: "use",
    label: "Use",
    help: "Name it as the input of a run. The value is not shown.",
  },
  {
    value: "bind",
    label: "Bind",
    help: "Name it in a Stack, a container or automation, and use it. The value is not shown.",
  },
  {
    value: "reveal",
    label: "Reveal",
    help: "Ask to see the value, where the settings allow it. An administrator approves each time.",
  },
  {
    value: "manage",
    label: "Manage",
    help: "Change its purpose, sensitivity and expiry.",
  },
];

/** itself: these rights are about the secret, not about a place. */
export const itself = (list: Right[]) =>
  list.includes("reveal") || list.includes("manage");

export const placeKinds: { value: AppliesKind; label: string }[] = [
  { value: "any", label: "Anywhere" },
  { value: "workspace", label: "One Workspace" },
  { value: "server", label: "One Server" },
  { value: "host_group", label: "One Host Group" },
  { value: "stack", label: "One Stack" },
  { value: "project", label: "One Project" },
];

export const ownerKinds: { value: OwnerKind; label: string }[] = [
  { value: "", label: "Text Only" },
  { value: "user", label: "A Person" },
  { value: "group", label: "A Group" },
  { value: "project", label: "A Project" },
  { value: "host_group", label: "A Host Group" },
  { value: "tenant", label: "A Tenant" },
];

export const choicesOf = (
  c: Choices | null | undefined,
  kind: OwnerKind | AppliesKind,
): Choice[] =>
  !c || kind === "" || kind === "any"
    ? []
    : {
        user: c.users,
        group: c.groups,
        project: c.projects,
        host_group: c.hostGroups,
        tenant: c.tenants,
        workspace: c.workspaces,
        server: c.servers,
        stack: c.stacks,
      }[kind];

export const rightsText = (a: Pick<Access, "rights">) =>
  a.rights.map((r) => rights.find((x) => x.value === r)?.label ?? r).join(", ");

export function placeText(a: Pick<Access, "appliesKind" | "appliesName">) {
  const kind = {
    any: "Anywhere",
    workspace: "Workspace",
    server: "Server",
    host_group: "Host group",
    stack: "Stack",
    project: "Project",
  }[a.appliesKind];
  return a.appliesKind === "any" ? kind : kind + " " + a.appliesName;
}

const accessStates: Record<Access["state"], { text: string; tone: Tone }> = {
  waiting: { text: "Waiting for approval", tone: "warn" },
  active: { text: "Active", tone: "good" },
  rejected: { text: "Rejected", tone: "bad" },
  expired: { text: "Expired", tone: "neutral" },
  revoked: { text: "Ended", tone: "neutral" },
};
export const accessState = (a: Pick<Access, "state">) => accessStates[a.state];

/** dateInput and fromDateInput move an expiry between Core's time and a date
 * control. */
export const dateInput = (at: string | null) => (at ? at.slice(0, 10) : "");
export const fromDateInput = (d: string) => (d ? d + "T00:00:00Z" : null);
