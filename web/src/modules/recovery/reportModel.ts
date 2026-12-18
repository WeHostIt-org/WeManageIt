// Recovery reports (docs/RECOVERY.md#quarterly-report): the API's shapes
// and the pure helpers the Reports page uses.
import type { Tone } from "../../components/workspace";
import { duration } from "./runModel";

export type ReportSummary = {
  drills: number;
  drillsSucceeded: number;
  drillsFailed: number;
  liveRuns: number;
  results: number;
  withinRto: number;
  overRto: number;
  withinRpo: number;
  overRpo: number;
  servicesDrilled: number;
  servicesWithObjectives: number;
  recordProblems: number;
};

export type ReportService = {
  service: string;
  name: string;
  rtoMinutes: number;
  rpoMinutes: number;
  drills: number;
  medianRtoSeconds: number | null;
  worstRtoSeconds: number | null;
  medianRpoSeconds: number | null;
  worstRpoSeconds: number | null;
  withinRto: boolean | null;
  withinRpo: boolean | null;
  lastDrilledAt: string | null;
  notCountedWhy?: string;
};

export type ReportGap = {
  kind: string;
  subject: string;
  text: string;
  runId?: string;
};

export type ReportTrend = {
  quarter: string;
  drills: number;
  results: number;
  withinRto: number;
  withinRpo: number;
  judgedRto: number;
  judgedRpo: number;
  medianRtoSeconds: number | null;
  medianRpoSeconds: number | null;
};

export type ReportRun = {
  id: string;
  planName: string;
  kind: string;
  state: string;
  startedAt: string | null;
  finishedAt: string | null;
  startedBy: string;
  recordProblem?: string;
};

export type ReportReference = { kind: string; title: string; link: string };

export type QuarterReport = {
  quarter: string;
  from: string;
  to: string;
  generatedAt: string;
  generatedBy: string;
  summary: ReportSummary;
  services: ReportService[];
  gaps: ReportGap[];
  trend: ReportTrend[];
  runs: ReportRun[];
  links: ReportReference[];
  // More runs or drill results than one report reads: the newest count.
  truncated: boolean;
  // The reader holds only the drill right: live runs are left out.
  drillsOnly: boolean;
};

// quarterOf names the quarter a date falls in, in UTC: 2026-Q4.
export function quarterOf(d: Date) {
  return `${d.getUTCFullYear()}-Q${Math.floor(d.getUTCMonth() / 3) + 1}`;
}

// recentQuarters lists the quarter of now and the n-1 before it, newest
// first.
export function recentQuarters(now: Date, n = 8) {
  const out: string[] = [];
  let y = now.getUTCFullYear(),
    q = Math.floor(now.getUTCMonth() / 3) + 1;
  for (let i = 0; i < n; i++) {
    out.push(`${y}-Q${q}`);
    q--;
    if (q === 0) {
      q = 4;
      y--;
    }
  }
  return out;
}

export const quarterPattern = /^\d{4}-Q[1-4]$/;

export function reportsLink(quarter = "") {
  return (
    "#Recovery%20reports" +
    (quarter ? "?quarter=" + encodeURIComponent(quarter) : "")
  );
}

export function reportFile(quarter: string, format: "pdf" | "csv") {
  return `/api/recovery/reports/quarter?quarter=${encodeURIComponent(quarter)}&format=${format}`;
}

export const gapLabels: Record<string, string> = {
  "record-changed": "Record Changed",
  "over-rto": "Over RTO",
  "over-rpo": "Over RPO",
  "drill-failed": "Drill Failed",
  "not-drilled": "Not Drilled",
  "not-counted": "Result Not Counted",
  "no-objective": "No Objective",
};

export function gapTone(kind: string): Tone {
  switch (kind) {
    case "record-changed":
    case "over-rto":
    case "over-rpo":
    case "drill-failed":
      return "bad";
    case "not-drilled":
    case "not-counted":
      return "warn";
  }
  return "neutral";
}

export function share(n: number, of: number) {
  return of === 0 ? "None judged" : `${n} of ${of}`;
}

export function percent(n: number, of: number) {
  return of === 0 ? "-" : `${Math.round((n * 100) / of)}%`;
}

export function timeText(seconds: number | null) {
  return seconds === null ? "-" : duration(seconds);
}

export function objectiveText(minutes: number) {
  return minutes > 0 ? duration(minutes * 60) : "Not set";
}

export function metTone(v: boolean | null): Tone {
  return v === null ? "unknown" : v ? "good" : "bad";
}

export function metText(v: boolean | null) {
  return v === null ? "Not Judged" : v ? "Met" : "Missed";
}
