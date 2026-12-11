// Security Reports (docs/SECURITY-REPORTS.md): the types the API returns
// and the pure helpers the page uses, kept apart so they can be tested.
import type { Severity } from "../detections/model";

export type VulnBurnDown = {
  days: { day: string; open: number }[];
  opened: number;
  fixed: number;
  openAtStart: number;
  openNow: number;
};

export type SecurityDigest = {
  title: string;
  from: string;
  to: string;
  days: number;
  scope: string;
  generatedAt: string;
  hits: {
    total: number;
    previous: number;
    bySeverity: { severity: Severity; hits: number }[];
    falsePositives: number;
    openNow: number;
  };
  topRules: {
    id: string;
    name: string;
    severity: Severity;
    hits: number;
    falsePositives: number;
  }[];
  cases: {
    opened: number;
    closed: number;
    openNow: number;
    overdue: number;
    acknowledged: number;
    meanAcknowledgeMinutes: number | null;
    meanResolveHours: number | null;
  };
  exposure: {
    opened: number;
    resolved: number;
    openAtStart: number;
    openNow: number;
    delta: number;
  };
  vulnerabilities: VulnBurnDown | null;
  other: {
    secretsNew: number;
    secretsOpen: number;
    fileChanges: number;
    fileChangesOutsideUpdates: number;
    assessedServers: number;
    scoreNow: number | null;
    scoreAtStart: number | null;
  };
};

export type ReportSettings = {
  weekly: boolean;
  day: number;
  hour: number;
  timezone: string;
  version: number;
};

export type ReportDelivery = {
  id: string;
  kind: string;
  days: number;
  actor: string;
  at: string;
  summary: string;
};

export const weekdays = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

/** change says how a count moved against the period before, in words. */
export function change(now: number, before: number): string {
  if (now === before) return "the same as the period before";
  if (before === 0) return `up from none the period before`;
  const pct = Math.round(((now - before) / before) * 100);
  return `${pct > 0 ? "up" : "down"} ${Math.abs(pct)}% on the period before`;
}

/** delta writes a signed difference, such as +3 or -2. */
export function delta(n: number): string {
  return n > 0 ? `+${n}` : String(n);
}

/** duration writes a mean in minutes as minutes, hours or days. */
export function duration(minutes: number | null): string {
  if (minutes === null) return "No data";
  if (minutes < 90) return `${Math.round(minutes)} min`;
  const h = minutes / 60;
  if (h < 48) return `${Math.round(h * 10) / 10} h`;
  return `${Math.round((h / 24) * 10) / 10} days`;
}

/** burnSummary says how vulnerability findings went, in words, for the
 * chart's text alternative. */
export function burnSummary(b: VulnBurnDown): string {
  const dir =
    b.openNow < b.openAtStart
      ? "down"
      : b.openNow > b.openAtStart
        ? "up"
        : "unchanged";
  return `Open findings went from ${b.openAtStart} to ${b.openNow} (${dir}): ${b.opened} new, ${b.fixed} fixed.`;
}

/** scheduleText says when the weekly digest goes out. */
export function scheduleText(s: ReportSettings): string {
  if (!s.weekly) return "Not sent on a schedule";
  return `Every ${weekdays[s.day] ?? "?"} at ${String(s.hour).padStart(2, "0")}:00 ${s.timezone}`;
}

/** settingsProblems lists what keeps the schedule from saving. */
export function settingsProblems(s: ReportSettings): string[] {
  const p: string[] = [];
  if (!(s.day >= 0 && s.day <= 6)) p.push("Choose a day of the week.");
  if (!(Number.isInteger(s.hour) && s.hour >= 0 && s.hour <= 23))
    p.push("The hour is 0 to 23.");
  if (!s.timezone.trim()) p.push("Give a time zone, such as UTC.");
  return p;
}
