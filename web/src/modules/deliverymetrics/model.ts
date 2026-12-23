// Delivery Metrics' shapes (internal/modules/deliverymetrics) and wording.

export type Metric = {
  value: number | null;
  previous: number | null;
  count: number;
  band: "" | "top" | "high" | "medium" | "low";
};
export type Summary = {
  frequency: Metric;
  lead: Metric;
  failure: Metric;
  restore: Metric;
  deployments: number;
  failed: number;
  incidents: number;
};
export type Distribution = {
  count: number;
  p50: number | null;
  p75: number | null;
  p90: number | null;
  max: number | null;
  buckets: { label: string; seconds: number; count: number }[];
};
export type TrendPoint = {
  start: string;
  end: string;
  deployments: number;
  failed: number;
  changes: number;
  leadP50: number | null;
  restoreP50: number | null;
  incidents: number;
};
export type Overview = {
  from: string;
  to: string;
  timezone: string;
  summary: Summary;
  unit: "day" | "week" | "month";
  trend: TrendPoint[];
  lead: Distribution;
  restore: Distribution;
  services: {
    id: string;
    name: string;
    team: string;
    environment: string;
    summary: Summary;
  }[];
  teams: string[];
  environments: string[];
  manage: boolean;
};
export type Deployment = {
  id: string;
  serviceId: string;
  service: string;
  team: string;
  environment: string;
  source: string;
  kind: string;
  label: string;
  at: string;
  state: "succeeded" | "failed";
  commit: string;
  committedAt: string | null;
  url: string;
  jobId: string;
  rollback: boolean;
  hotfix: boolean;
  repeat: boolean;
  leadSeconds: number | null;
  failures: string[];
};
export type Incident = {
  id: string;
  number: number;
  title: string;
  severity: number;
  service: string;
  openedAt: string;
  restoredAt: string | null;
  restoreSeconds: number | null;
  deploymentId: string;
};
export type Service = {
  id: string;
  name: string;
  team: string;
  environment: string;
  mergedInto: string;
  origin: string;
  stackId: string;
  deployments: number;
  lastAt: string | null;
  revision: number;
};
export type Source = {
  id: string;
  name: string;
  kind: "gitlab" | "github" | "generic";
  enabled: boolean;
  path: string;
  lastAt: string | null;
  lastResult: string;
  deployments: number;
  revision: number;
};
export type SourceSecret = { id: string; path: string; secret: string };
export type Definitions = {
  kinds: string[];
  production: string[];
  untagged: string;
  failedDeploys: boolean;
  rollbacks: boolean;
  hotfixes: boolean;
  incidentHours: number;
  unhealthyMinutes: number;
  rollbackWords: string[];
  hotfixWords: string[];
  severity: number;
  restored: "resolved" | "mitigated";
  onlyAfterDeploy: boolean;
  timezone: string;
};
export type Settings = {
  definitions: Definitions;
  keepDays: number;
  report: { weekly: boolean; day: number; hour: number };
  revision: number;
  kinds: string[];
};

export const periods: [number, string][] = [
  [7, "Last 7 Days"],
  [30, "Last 30 Days"],
  [90, "Last 90 Days"],
  [180, "Last 180 Days"],
  [365, "Last 12 Months"],
];

const plural = (n: number, unit: string) => `${n} ${unit}${n === 1 ? "" : "s"}`;

/** span writes seconds in the unit people would use. */
export function span(s: number | null | undefined) {
  if (s === null || s === undefined) return "No data";
  const tidy = (n: number) => (n >= 10 ? Math.round(n) : Number(n.toFixed(1)));
  if (s < 60) return plural(Math.round(s), "second");
  if (s < 3600) return plural(Math.round(s / 60), "minute");
  if (s < 2 * 86400) return plural(tidy(s / 3600), "hour");
  return plural(tidy(s / 86400), "day");
}

/** frequency writes deployments a day the way it reads best. */
export function frequency(perDay: number | null | undefined) {
  if (perDay === null || perDay === undefined) return "No data";
  if (perDay === 0) return "None";
  const tidy = (n: number) =>
    String(n >= 10 ? Math.round(n) : Number(n.toFixed(1)));
  if (perDay >= 1) return `${tidy(perDay)} a day`;
  if (perDay * 7 >= 1) return `${tidy(perDay * 7)} a week`;
  return `${tidy(perDay * 30)} a month`;
}

export const share = (v: number | null | undefined) =>
  v === null || v === undefined ? "No data" : `${Math.round(v * 100)}%`;

export const bandLabels: Record<string, string> = {
  top: "Top range",
  high: "High range",
  medium: "Medium range",
  low: "Low range",
};

/** detail is the line under a metric: the period before, and the reference
 * range it falls in when there is enough to say so. */
export function detail(m: Metric, show: (v: number | null) => string) {
  const parts = [];
  if (m.previous !== null) parts.push(`Was ${show(m.previous)}`);
  if (m.band) parts.push(bandLabels[m.band]);
  return parts.join(", ") || undefined;
}

export const failureLabels: Record<string, string> = {
  failed: "Deployment failed",
  rollback: "Rolled back",
  hotfix: "Needed a hotfix",
  incident: "Caused an incident",
  unhealthy: "Stack became unhealthy",
};

export type Route = {
  tab: string;
  days: string;
  service: string;
  team: string;
  environment: string;
  metric: string;
};
const base = "#Delivery%20metrics";
export const isRoute = (hash: string) =>
  hash === base || hash.startsWith(base + "?");
export function routeFrom(hash: string): Route {
  const q = new URLSearchParams(
    isRoute(hash) ? hash.slice(base.length + 1) : "",
  );
  const get = (k: string, d = "") => q.get(k) ?? d;
  return {
    tab: get("tab", "overview"),
    days: get("days", "30"),
    service: get("service"),
    team: get("team"),
    environment: get("environment"),
    metric: get("metric"),
  };
}
const defaults: Partial<Route> = { tab: "overview", days: "30" };
export function routeHash(r: Route) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(r))
    if (v && defaults[k as keyof Route] !== v) q.set(k, v);
  const s = q.toString();
  return base + (s ? "?" + s : "");
}

/** query is the filters as Core's API takes them. */
export function query(r: Route, extra: Record<string, string> = {}) {
  const q = new URLSearchParams({ days: r.days });
  for (const k of ["service", "team", "environment"] as const)
    if (r[k]) q.set(k, r[k]);
  for (const [k, v] of Object.entries(extra)) if (v) q.set(k, v);
  return "?" + q.toString();
}

/** listOf and textOf turn a list setting into a field and back. */
export const textOf = (list: string[]) => list.join(", ");
export const listOf = (text: string) => [
  ...new Set(
    text
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean),
  ),
];

/** scale picks the unit a chart of durations is drawn in. */
export function scale(values: (number | null)[]): [string, number] {
  const most = Math.max(0, ...values.map((v) => v ?? 0));
  return most >= 2 * 86400
    ? ["days", 86400]
    : most >= 2 * 3600
      ? ["hours", 3600]
      : ["minutes", 60];
}

/** deliveryItems are the four numbers as a metric strip shows them. */
export const deliveryItems = (s: Summary) => [
  {
    label: "Deployment Frequency",
    value: frequency(s.frequency.value),
    detail: detail(s.frequency, frequency),
  },
  {
    label: "Lead Time For Changes",
    value: span(s.lead.value),
    detail: detail(s.lead, span),
  },
  {
    label: "Change Failure Rate",
    value: share(s.failure.value),
    detail: detail(s.failure, share),
  },
  {
    label: "Time To Restore",
    value: span(s.restore.value),
    detail: detail(s.restore, span),
  },
];
