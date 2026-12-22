// What the Secrets page (docs/SECRETS.md) reads and how it words it. No type
// here holds a value except Revealed, which the reveal dialog keeps only
// while the value is on screen.
import type { Tone } from "../../components/workspace";

export type Finding = {
  kind:
    "expired" | "expiring" | "weak" | "reused" | "shared" | "stale" | "unused";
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
  owner: string;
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
  kind: "reveal" | "delete";
  username: string;
  reason: string;
  state: "waiting" | "approved" | "done" | "rejected" | "expired";
  approver: string;
  createdAt: string;
  openUntil: string | null;
  doneAt: string | null;
  canOpen: boolean;
};

export type Detail = {
  secret: Secret;
  usages: Usage[];
  requests: SecretRequest[];
  secondApprover: boolean;
  hideSeconds: number;
};

export type Revealed = {
  state: "revealed" | "waiting";
  requestId: string;
  value?: string;
  hideSeconds: number;
};

export type Settings = {
  scanMinutes: number;
  unusedDays: number;
  staleDays: number;
  expiringDays: number;
  maxConsumers: number;
  alerts: boolean;
  secondApprover: boolean;
  approveRotations: boolean;
  revealMinutes: number;
  hideSeconds: number;
  stuckDays: number;
  version: number;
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
  } | null;
};

export const findingLabels: Record<Finding["kind"], string> = {
  expired: "Expired",
  expiring: "Expires Soon",
  weak: "Weak",
  reused: "Reused",
  shared: "Shared Too Widely",
  stale: "Not Rotated",
  unused: "Unused",
};

export const findingTone = (f: Finding): Tone =>
  f.level === "critical" ? "bad" : f.level === "warning" ? "warn" : "neutral";

const usageKinds: Record<string, string> = {
  action: "Action",
  app: "App",
  backup_repository: "Backup Repository",
  container: "Container",
  credential: "Credential",
  flow: "Flow",
  git_repository: "Git Repository",
  infrastructure: "Infrastructure Code",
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
    | "expiringDays"
    | "staleDays"
    | "unusedDays"
    | "maxConsumers"
    | "revealMinutes"
    | "hideSeconds"
    | "stuckDays";
  label: string;
  min: number;
  max: number;
  group: "inventory" | "reveal" | "rotation";
}[] = [
  {
    key: "scanMinutes",
    label: "Scan Every (Minutes)",
    min: 5,
    max: 1440,
    group: "inventory",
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
    key: "stuckDays",
    label: "Keep a Stuck Rotation's Values For (Days)",
    min: 1,
    max: 90,
    group: "rotation",
  },
];

export function settingsProblems(s: Settings) {
  return numberFields
    .filter(
      (f) =>
        !Number.isInteger(s[f.key]) || s[f.key] < f.min || s[f.key] > f.max,
    )
    .map(
      (f) =>
        `${f.label}: ${f.min.toLocaleString()} to ${f.max.toLocaleString()}.`,
    );
}

/** turnsOff says whether saving takes a second administrator away. That
 * needs a reason, and another administrator to approve it. */
export const turnsOff = (a: Settings, b: Settings) =>
  (a.secondApprover && !b.secondApprover) ||
  (a.approveRotations && !b.approveRotations);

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
  if (a.secondApprover !== b.secondApprover)
    out.push(
      b.secondApprover
        ? "Every reveal and rotation waits for a second administrator"
        : "A reveal no longer needs a second administrator",
    );
  if (a.approveRotations !== b.approveRotations)
    out.push(
      b.approveRotations
        ? "Rotations someone starts wait for a second administrator"
        : "Rotations someone starts no longer need a second administrator",
    );
  return out;
}

/** dateInput and fromDateInput move an expiry between Core's time and a date
 * control. */
export const dateInput = (at: string | null) => (at ? at.slice(0, 10) : "");
export const fromDateInput = (d: string) => (d ? d + "T00:00:00Z" : null);
