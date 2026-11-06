// Flow insights: the numbers GET /api/flows/insights returns, and how the
// Flows list words them.

export type InsightTotals = {
  runs: number;
  succeeded: number;
  failed: number;
  cancelled: number;
  averageSeconds: number;
  savedSeconds: number;
};
export type FlowInsight = InsightTotals & { flowId: string };
export type Insights = {
  period: Period;
  since: string;
  current: InsightTotals;
  previous: InsightTotals;
  flows: FlowInsight[] | null;
  savedSet: boolean;
};

export type Period = "24h" | "7d" | "30d";
export const periods: { id: Period; label: string; span: string }[] = [
  { id: "24h", label: "Last 24 Hours", span: "24 hours" },
  { id: "7d", label: "Last 7 Days", span: "7 days" },
  { id: "30d", label: "Last 30 Days", span: "30 days" },
];
export const spanOf = (p: Period) =>
  periods.find((x) => x.id === p)?.span ?? "7 days";

export const count = (n: number) => Math.round(n).toLocaleString("en");

export const failureRate = (t: InsightTotals) =>
  t.runs ? t.failed / t.runs : 0;

export function percent(rate: number) {
  const p = rate * 100;
  if (p === 0) return "0%";
  if (p < 10) return p.toFixed(1).replace(/\.0$/, "") + "%";
  return Math.round(p) + "%";
}

// runTime words a running time: 0.4 s, 4.2 s, 42 s, 2 min 10 s, 1 h 5 min.
export function runTime(seconds: number) {
  if (seconds < 10) return seconds.toFixed(1).replace(/\.0$/, "") + " s";
  if (seconds < 60) return Math.round(seconds) + " s";
  const s = Math.round(seconds);
  if (s < 3600) {
    const m = Math.floor(s / 60),
      r = s % 60;
    return r ? `${m} min ${r} s` : `${m} min`;
  }
  const h = Math.floor(s / 3600),
    m = Math.round((s % 3600) / 60);
  return m ? `${h} h ${m} min` : `${h} h`;
}

// saved words time saved: 45 min, 3.5 h, 61 h.
export function saved(seconds: number) {
  const minutes = seconds / 60;
  if (minutes < 60) return Math.round(minutes) + " min";
  const hours = minutes / 60;
  if (hours < 100) return hours.toFixed(1).replace(/\.0$/, "") + " h";
  return count(hours) + " h";
}

// Change is how a number moved against the period before: its words, and
// whether that is better, worse or neither.
export type Change = { text: string; tone: "good" | "bad" | "flat" };

const arrow = (d: number) => (d > 0 ? "▲" : "▼");

export function changeOf(
  kind: "runs" | "failed" | "time" | "saved",
  current: InsightTotals,
  previous: InsightTotals,
  span: string,
): Change | null {
  if (!previous.runs) return null;
  switch (kind) {
    case "runs":
    case "saved": {
      const a = kind === "runs" ? current.runs : current.savedSeconds,
        b = kind === "runs" ? previous.runs : previous.savedSeconds;
      if (!b) return null;
      const pct = Math.round(((a - b) / b) * 100);
      if (!pct) return { text: `No change vs previous ${span}`, tone: "flat" };
      return {
        text: `${arrow(pct)} ${Math.abs(pct)}% vs previous ${span}`,
        tone: pct > 0 ? "good" : "bad",
      };
    }
    case "failed": {
      const pts =
        Math.round((failureRate(current) - failureRate(previous)) * 1000) / 10;
      if (!pts) return { text: `No change vs previous ${span}`, tone: "flat" };
      return {
        text: `${arrow(pts)} ${Math.abs(pts)} ${Math.abs(pts) === 1 ? "point" : "points"}`,
        tone: pts > 0 ? "bad" : "good",
      };
    }
    case "time": {
      if (!current.averageSeconds || !previous.averageSeconds) return null;
      const d = current.averageSeconds - previous.averageSeconds;
      if (Math.abs(d) < 0.05)
        return { text: `No change vs previous ${span}`, tone: "flat" };
      return {
        text: `${arrow(d)} ${runTime(Math.abs(d))}`,
        tone: d > 0 ? "bad" : "good",
      };
    }
  }
}

// cardLine is a Flow card's line for the period.
export function cardLine(
  insight: FlowInsight | undefined,
  savedMinutes: number | null | undefined,
  span: string,
): { runs: string; failed?: string; rest: string } | string {
  if (!insight || !insight.runs) return `No runs in the last ${span}`;
  const parts = [];
  if (insight.averageSeconds) parts.push(runTime(insight.averageSeconds));
  parts.push(
    savedMinutes == null
      ? "no time saved set"
      : saved(insight.savedSeconds) + " saved",
  );
  return {
    runs: `${count(insight.runs)} ${insight.runs === 1 ? "run" : "runs"}`,
    failed: `${count(insight.failed)} failed`,
    rest: parts.join(" · "),
  };
}

// minutesInput checks the time saved field: empty clears it; otherwise 0
// to a week, in tenths of a minute.
export function minutesInput(text: string): number | null | "invalid" {
  const t = text.trim();
  if (!t) return null;
  const v = Number(t);
  if (!Number.isFinite(v) || v < 0 || v > 10080) return "invalid";
  if (Math.abs(v * 10 - Math.round(v * 10)) > 1e-6) return "invalid";
  return Math.round(v * 10) / 10;
}
