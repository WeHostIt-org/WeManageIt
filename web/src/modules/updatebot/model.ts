// What Update Proposals shows, and the words for it. Core decides
// (internal/modules/updatebot); this only reads its answers.

export type SourceKind = "repository" | "stack" | "server";
export type Change = "digest" | "patch" | "minor" | "major";
export type Counts = {
  critical: number;
  high: number;
  medium: number;
  low: number;
};
export type Window = {
  days: number[];
  start: string;
  end: string;
  timezone: string;
};
export type Policy = {
  reach: "none" | "patch" | "minor" | "major";
  pin: "keep" | "digest";
  grouping: "image" | "file" | "source";
  separateMajor: boolean;
  proposeWindow: Window;
  maxOpen: number;
  maxPerDay: number;
  branchPrefix: string;
  title: string;
  message: string;
  labels: string[];
  reviewers: string[];
  /** Asked too when their team owns something the update restarts. */
  ownerReviewers: { groupId: string; reviewers: string[] }[];
  autoRebase: boolean;
  auto: boolean;
  autoReach: Change;
  applyWindow: Window;
  autoWithoutChecks: boolean;
  requireBackup: boolean;
  watchMinutes: number;
  revertOnFailure: boolean;
};
export type Source = {
  id: string;
  name: string;
  kind: SourceKind;
  targetId: string;
  targetName: string;
  environmentId: string;
  branch: string;
  include: string[];
  exclude: string[];
  enabled: boolean;
  intervalMinutes: number;
  policy: Policy;
  version: number;
  owner: string;
  nextScan: string;
  lastScan: string | null;
  error: string;
  waiting: number;
};
export type Settings = {
  enabled: boolean;
  publicHosts: string[];
  notify: boolean;
  refreshMinutes: number;
  /** Release notes are read from the public code hosts. */
  releaseNotes: boolean;
  version: number;
};
export type Overview = {
  settings: Settings;
  kinds: SourceKind[];
  sources: number;
  images: number;
  outdated: Record<
    | "total"
    | "digest"
    | "patch"
    | "minor"
    | "major"
    | "week"
    | "month"
    | "older"
    | "severe",
    number
  >;
  skipped: number;
  ignored: number;
  open: number;
  waiting: number;
  failed: number;
  hoursToUpdate: number | null;
  applied: number;
};
export type Image = {
  sourceId: string;
  source: string;
  path: string;
  where: string;
  kind: string;
  line: number;
  reference: string;
  state: "current" | "outdated" | "ignored" | "held" | "skipped" | "error";
  change: Change | "";
  target: string;
  message: string;
  scanned: boolean;
  vulnerabilities: Counts;
  proposalId: string;
  since: string | null;
  checkedAt: string;
};
export type Rule = {
  id: string;
  sourceId: string;
  image: string;
  reach: "" | Policy["reach"];
  pin: "" | Policy["pin"];
  allow: string;
  group: string;
  enabled: boolean;
};
export type Ignore = {
  id: string;
  image: string;
  tag: string;
  reason: string;
  expiresAt: string | null;
  createdAt: string;
  createdBy: string;
  expired: boolean;
};
export type ProposalState =
  | "open"
  | "applying"
  | "watching"
  | "applied"
  | "failed"
  | "rolled-back"
  | "closed"
  | "superseded";
export type Update = {
  path: string;
  where: string;
  kind: string;
  from: string;
  to: string;
  change: Change;
  line: number;
  digest: string;
};
export type Proposal = {
  id: string;
  sourceId: string;
  source: string;
  kind: SourceKind;
  title: string;
  state: ProposalState;
  change: Change;
  updates: Update[];
  evidence: {
    findings: {
      from: string;
      to: string;
      before: Counts | null;
      after: Counts | null;
      source: string;
      policy: string;
      notes?: { version: string; url: string; text: string; cut: boolean };
    }[];
    affected: {
      kind: string;
      id: string;
      name: string;
      environmentId: string;
      alerts: number;
      owner?: string;
      /** What deploy policies find, strictest first. */
      rules?: { mode: "block" | "approve" | "warn"; message: string }[];
      readiness?: { service: string; level: string; score: number }[];
    }[];
    monitors: { kind: string; id: string; name: string }[];
    downtimeSeconds: number;
    rollback: string;
  };
  revert: boolean;
  branch: string;
  commit: string;
  number: number;
  url: string;
  checks: "" | "none" | "pending" | "passed" | "failed";
  edited: boolean;
  conflict: boolean;
  tampered: string;
  message: string;
  jobId: string;
  actor: string;
  automatic: boolean;
  since: string | null;
  createdAt: string;
  updatedAt: string;
  appliedAt: string | null;
};
export type BotEvent = {
  at: string;
  sourceId: string;
  source: string;
  proposalId: string;
  outcome: string;
  message: string;
};

export const kindLabels: Record<SourceKind, string> = {
  repository: "Git Repository",
  stack: "Compose Stack",
  server: "Server",
};
export const changeLabels: Record<Change, string> = {
  digest: "New Build",
  patch: "Patch",
  minor: "Minor",
  major: "Major",
};
export const changeTones: Record<Change, string> = {
  digest: "neutral",
  patch: "good",
  minor: "neutral",
  major: "warn",
};
export const stateLabels: Record<ProposalState, string> = {
  open: "Waiting for Review",
  applying: "Applying",
  watching: "Watching Health",
  applied: "Applied",
  failed: "Failed",
  "rolled-back": "Rolled Back",
  closed: "Closed",
  superseded: "Not Needed",
};
export const stateTones: Record<ProposalState, string> = {
  open: "warn",
  applying: "neutral",
  watching: "neutral",
  applied: "good",
  failed: "bad",
  "rolled-back": "bad",
  closed: "neutral",
  superseded: "neutral",
};
export const imageLabels: Record<Image["state"], string> = {
  current: "Current",
  outdated: "Update Available",
  ignored: "Ignored",
  held: "Held",
  skipped: "Not Followed",
  error: "Check Failed",
};
export const imageTones: Record<Image["state"], string> = {
  current: "good",
  outdated: "warn",
  ignored: "neutral",
  held: "neutral",
  skipped: "neutral",
  error: "bad",
};
export const checkLabels: Record<Proposal["checks"], string> = {
  "": "Checks not read yet",
  none: "No checks",
  pending: "Checks running",
  passed: "Checks passed",
  failed: "Checks failed",
};

export const reaches: [Policy["reach"], string][] = [
  ["patch", "Patch Only"],
  ["minor", "Patch and Minor"],
  ["major", "Patch, Minor and Major"],
  ["none", "None"],
];

/** splitRef is a reference as its name, tag and digest. */
export function splitRef(ref: string) {
  const [rest, digest = ""] = ref.split("@", 2) as [string, string?];
  const colon = rest.lastIndexOf(":");
  return colon > rest.lastIndexOf("/")
    ? { name: rest.slice(0, colon), tag: rest.slice(colon + 1), digest }
    : { name: rest, tag: "", digest };
}

/** versionOf is what tells two references of one image apart: the tag, with
 * the start of the digest when one is pinned. */
export function versionOf(ref: string) {
  const { tag, digest } = splitRef(ref);
  const short = digest.replace(/^sha256:/, "").slice(0, 12);
  return [tag, short && "@" + short].filter(Boolean).join(" ") || "latest";
}

/** findings words an image's known vulnerabilities; never "none" for an
 * image nobody scanned. */
export function findings(c: Counts | null) {
  if (!c) return "Not scanned";
  const parts = (["critical", "high", "medium", "low"] as const)
    .filter((k) => c[k] > 0)
    .map((k) => `${c[k]} ${k}`);
  return parts.length ? parts.join(", ") : "None known";
}

export function findingTone(c: Counts | null) {
  if (!c) return "neutral";
  return c.critical > 0 ? "bad" : c.high > 0 ? "warn" : "good";
}

/** duration words hours in the unit people read. */
export function duration(hours: number) {
  if (hours < 1) return "Under 1 hour";
  if (hours < 48)
    return `${Math.round(hours)} ${Math.round(hours) === 1 ? "hour" : "hours"}`;
  return `${Math.round(hours / 24)} days`;
}

const dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
export const weekdays = [1, 2, 3, 4, 5, 6, 0].map(
  (d) => [d, dayNames[d]] as [number, string],
);

/** windowText words a window: "Any time", "Sat 02:00 to 04:00 (UTC)". */
export function windowText(w: Window) {
  const days = w.days.length % 7 === 0 ? "" : daysText(w.days);
  const times = w.start === w.end ? "" : `${w.start} to ${w.end}`;
  if (!days && !times) return "Any time";
  return `${[days || "Every day", times].filter(Boolean).join(" ")} (${w.timezone})`;
}

const daysText = (days: number[]) =>
  weekdays
    .filter(([d]) => days.includes(d))
    .map(([, n]) => n)
    .join(", ");

/** policyText is a source's policy in one line. */
export function policyText(s: Source) {
  const p = s.policy;
  const reach = {
    none: "Proposes nothing",
    patch: "Proposes patch updates",
    minor: "Proposes up to minor updates",
    major: "Proposes every update",
  }[p.reach];
  return p.auto
    ? `${reach}. Applies up to ${changeLabels[p.autoReach].toLowerCase()} by itself: ${windowText(p.applyWindow)}`
    : `${reach}. A person applies them`;
}

export const commas = (s: string) =>
  s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

/** canApply says whether the Apply button does anything, and why not. */
export function canApply(p: Proposal): { ok: boolean; why?: string } {
  if (p.state !== "open") return { ok: false, why: stateLabels[p.state] };
  if (p.evidence.findings.some((f) => f.policy))
    return { ok: false, why: "A policy refuses an image" };
  if (p.evidence.affected.some((a) => a.rules?.some((r) => r.mode === "block")))
    return { ok: false, why: "A deploy policy refuses it" };
  if (p.kind !== "repository") return { ok: true };
  if (!p.number) return { ok: false, why: "Its request is not open" };
  if (p.tampered)
    return { ok: false, why: "Its request was changed at the provider" };
  if (p.edited)
    return { ok: false, why: "Someone else committed to its branch" };
  if (p.conflict) return { ok: false, why: "It conflicts with its branch" };
  if (p.checks === "failed" || p.checks === "pending")
    return { ok: false, why: checkLabels[p.checks] };
  return { ok: true };
}

/** canGoBack says whether an update can be undone from here. */
export function canGoBack(p: Proposal) {
  return p.kind === "repository"
    ? !p.revert &&
        !!p.appliedAt &&
        ["applied", "failed", "watching"].includes(p.state)
    : p.state === "applied";
}

export const defaultPolicy = (): Policy => ({
  reach: "minor",
  pin: "keep",
  grouping: "image",
  separateMajor: true,
  proposeWindow: { days: [], start: "00:00", end: "00:00", timezone: "UTC" },
  maxOpen: 5,
  maxPerDay: 5,
  branchPrefix: "wmi/updates/",
  title: "Update {summary}",
  message: "{title}",
  labels: [],
  reviewers: [],
  ownerReviewers: [],
  autoRebase: true,
  auto: false,
  autoReach: "patch",
  applyWindow: { days: [], start: "00:00", end: "00:00", timezone: "UTC" },
  autoWithoutChecks: false,
  requireBackup: false,
  watchMinutes: 15,
  revertOnFailure: true,
});
