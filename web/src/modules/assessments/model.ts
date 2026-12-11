// Assessments (docs/ASSESSMENTS.md), Security analytics phase SA4: the
// shapes Core answers with and the pure rules the page shows them by.
import type { Tone } from "../../components/workspace";

export type Tally = {
  score: number | null;
  passed: number;
  failed: number;
  waived: number;
  errors: number;
  notApplicable: number;
  failedCritical: number;
  failedHigh: number;
};

export type AssessServer = Tally & {
  environmentId: string;
  name: string;
  eligible: boolean;
  enabled: boolean;
  packs: string[];
  everyHours: number;
  state: "" | "ok" | "partial" | "failed";
  message: string;
  checkedAt: string | null;
  tookMs: number;
  running: boolean;
};

export type PackInfo = { id: string; name: string; checks: number };

export type AssessOverview = {
  servers: AssessServer[];
  packs: PackInfo[];
  stopped: boolean;
  available: boolean;
  canRun: boolean;
  canException: boolean;
  canSettings: boolean;
};

export type AssessConfig = {
  environmentId: string;
  enabled: boolean;
  packs: string[];
  everyHours: number;
  version: number;
  updatedAt?: string;
  updatedBy?: string;
};

export type AssessSettings = {
  stopped: boolean;
  concurrency: number;
  version: number;
};

export type PackCheck = {
  checkId: string;
  title: string;
  severity: Severity;
  status: CheckStatus;
  rationale?: string;
  fix?: string;
  evidence?: unknown;
  findingId?: string;
  findingState?: string;
  waiverId?: string;
  waiverStatus?: string;
  waiverExpires?: string;
};

export type PackResult = {
  pack: string;
  name: string;
  status: "never" | "done" | "partial" | "failed" | "running" | string;
  error?: string;
  scannedAt: string | null;
  checks: PackCheck[];
};

export type AssessDay = {
  day: string;
  score: number | null;
  passed: number;
  failed: number;
  waived: number;
};

export type AssessResults = { packs: PackResult[]; history: AssessDay[] };

export type VulnCounts = {
  open: number;
  p1: number;
  p2: number;
  kev: number;
  overdue: number;
  fixAvailable: number;
  scannedAt: string | null;
};

export type ExposureCounts = {
  open: number;
  high: number;
  checkedAt: string | null;
};

export type RiskLevel = "act-now" | "soon" | "watch" | "unknown";

export type ServerRisk = {
  environmentId: string;
  name: string;
  rank: number;
  level: RiskLevel;
  reasons: string[];
  config: Tally | null;
  vulns: VulnCounts | null;
  exposure: ExposureCounts;
};

export type Severity = "critical" | "high" | "medium" | "low" | "info";
export type CheckStatus = "pass" | "fail" | "warn" | "na" | "error";

export type ExceptionKind = "accept" | "compensating" | "false-positive";

export type ExceptionInput = {
  environmentId: string;
  checks: string[];
  reason: string;
  kind: ExceptionKind;
  expiresAt: string;
};

export const exceptionKinds: [ExceptionKind, string][] = [
  ["accept", "Accepted Risk"],
  ["compensating", "Compensating Control"],
  ["false-positive", "False Positive"],
];

/** A Server's assessment state, as a tone with words (never colour alone). */
export function serverState(s: AssessServer): { tone: Tone; text: string } {
  if (!s.eligible) return { tone: "unknown", text: "Needs host management" };
  if (!s.enabled) return { tone: "neutral", text: "Off" };
  if (s.running) return { tone: "neutral", text: "Assessing" };
  switch (s.state) {
    case "":
      return { tone: "neutral", text: "Waiting for the first run" };
    case "ok":
      return s.failed > 0
        ? { tone: "warn", text: `${plural(s.failed, "check")} failing` }
        : { tone: "good", text: "All checks pass" };
    case "partial":
      return {
        tone: "warn",
        text: `${plural(s.failed, "check")} failing, ${s.errors} not checked`,
      };
  }
  return { tone: "bad", text: "Assessment failed" };
}

export function plural(n: number, one: string, many = one + "s"): string {
  return `${n.toLocaleString()} ${n === 1 ? one : many}`;
}

/** A score as text: one decimal at most, or a dash when nothing counted. */
export function scoreText(score: number | null | undefined): string {
  if (score === null || score === undefined) return "-";
  return (Math.round(score * 10) / 10).toString();
}

export function checkState(c: PackCheck): { tone: Tone; text: string } {
  if (
    (c.status === "fail" || c.status === "warn") &&
    c.findingState === "waived"
  )
    return { tone: "neutral", text: "Excepted" };
  switch (c.status) {
    case "pass":
      return { tone: "good", text: "Pass" };
    case "fail":
      return { tone: "bad", text: "Fail" };
    case "warn":
      return { tone: "warn", text: "Warning" };
    case "na":
      return { tone: "neutral", text: "Not applicable" };
  }
  return { tone: "unknown", text: "Not checked" };
}

export const severityLabel: Record<Severity, string> = {
  critical: "Critical",
  high: "High",
  medium: "Medium",
  low: "Low",
  info: "Info",
};

const severityRank: Record<string, number> = {
  critical: 0,
  high: 1,
  medium: 2,
  low: 3,
  info: 4,
};
const statusRank: Record<string, number> = {
  fail: 0,
  warn: 1,
  error: 2,
  pass: 3,
  na: 4,
};

/** Checks in the order that needs someone first: failing ones by
 * severity, then the ones that could not be checked, then the rest. */
export function sortChecks(list: PackCheck[]): PackCheck[] {
  const waived = (c: PackCheck) => (c.findingState === "waived" ? 1 : 0);
  return [...list].sort(
    (a, b) =>
      waived(a) - waived(b) ||
      (statusRank[a.status] ?? 5) - (statusRank[b.status] ?? 5) ||
      (severityRank[a.severity] ?? 5) - (severityRank[b.severity] ?? 5) ||
      a.title.localeCompare(b.title),
  );
}

/** Whether an exception may be asked for this check: it fails and is not
 * already excepted or waiting for an approval. */
export function canExcept(c: PackCheck): boolean {
  return (
    (c.status === "fail" || c.status === "warn") &&
    c.findingState !== "waived" &&
    c.waiverStatus !== "pending"
  );
}

export const levelInfo: Record<RiskLevel, { tone: Tone; text: string }> = {
  "act-now": { tone: "bad", text: "Act Now" },
  soon: { tone: "warn", text: "Soon" },
  watch: { tone: "good", text: "Watch" },
  unknown: { tone: "unknown", text: "Not Assessed" },
};

export function configProblems(c: AssessConfig, packs: PackInfo[]): string[] {
  const out: string[] = [];
  if (!Number.isInteger(c.everyHours) || c.everyHours < 1 || c.everyHours > 168)
    out.push("Assess every 1 to 168 hours.");
  for (const p of c.packs)
    if (!packs.some((k) => k.id === p)) out.push(`Unknown pack ${p}.`);
  return out;
}

/** What saving would change, in words, for the review before saving. */
export function configChanges(
  before: AssessConfig,
  next: AssessConfig,
  packs: PackInfo[],
): string[] {
  const out: string[] = [];
  const name = (id: string) => packs.find((p) => p.id === id)?.name ?? id;
  if (before.enabled !== next.enabled)
    out.push(next.enabled ? "Turns assessment on" : "Turns assessment off");
  const was = [...before.packs].sort().join(","),
    now = [...next.packs].sort().join(",");
  if (was !== now)
    out.push(
      next.packs.length === 0
        ? "Runs every pack"
        : "Runs " + next.packs.map(name).join(", "),
    );
  if (before.everyHours !== next.everyHours)
    out.push(`Runs every ${plural(next.everyHours, "hour")}`);
  return out;
}

/** The trend in words, for people who do not read the chart. */
export function trendSummary(history: AssessDay[]): string {
  const scored = history.filter((d) => d.score !== null);
  if (scored.length === 0) return "No scores yet.";
  const last = scored[scored.length - 1];
  if (scored.length === 1)
    return `Score ${scoreText(last.score)} on ${last.day}.`;
  const first = scored[0];
  const delta = Math.round(((last.score ?? 0) - (first.score ?? 0)) * 10) / 10;
  const way =
    delta === 0
      ? "unchanged"
      : delta > 0
        ? `up ${delta}`
        : `down ${Math.abs(delta)}`;
  return `Score ${scoreText(last.score)} on ${last.day}, ${way} since ${first.day}.`;
}

export function exceptionProblems(
  e: ExceptionInput,
  severities: Severity[],
  now = new Date(),
): string[] {
  const out: string[] = [];
  if (e.checks.length === 0) out.push("Choose at least one check.");
  if (e.checks.length > 50) out.push("Choose at most 50 checks.");
  if (!e.reason.trim()) out.push("Give a reason.");
  if (e.reason.length > 4000) out.push("Keep the reason to 4,000 characters.");
  const end = new Date(e.expiresAt);
  if (Number.isNaN(end.getTime()) || end <= now)
    out.push("Choose an end date in the future.");
  else {
    const days = (end.getTime() - now.getTime()) / 86400000;
    const most = severities.includes("critical") ? 90 : 365;
    if (days > most + 1)
      out.push(
        `End it within ${most} days${most === 90 ? " for critical checks" : ""}.`,
      );
  }
  return out;
}

/** Whether an exception needs an approval before it counts. */
export function needsApproval(severities: Severity[]): boolean {
  return severities.some((s) => s === "critical" || s === "high");
}

/** A date input's value n days from now. */
export function dayInput(days: number, now = new Date()): string {
  const d = new Date(now.getTime() + days * 86400000);
  return d.toISOString().slice(0, 10);
}

/** Evidence as short lines of text; error messages first. */
export function evidenceText(e: unknown): string {
  if (e === null || e === undefined) return "";
  if (typeof e === "string") return e;
  if (typeof e === "object" && !Array.isArray(e)) {
    const o = e as Record<string, unknown>;
    if (typeof o.error === "string") return o.error;
  }
  const s = JSON.stringify(e, null, 1) ?? "";
  return s.length > 600 ? s.slice(0, 600) + "…" : s;
}
