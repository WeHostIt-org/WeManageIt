// What the SLO pages know about an SLO: its shape in the API, the words for
// its state and the numbers shown beside it (docs/OBSERVABILITY.md#slos).
import type { Tone } from "../../../components/workspace";

const formatNumber = (n: number) => n.toLocaleString();

export type Source =
  "ratio" | "threshold" | "uptime" | "latency" | "flow" | "action" | "backup";

export type SLI = {
  type: Source;
  /** ref is the monitor, Flow, Action or backup policy. */
  ref?: string;
  name?: string;
  good?: string;
  total?: string;
  query?: string;
  op?: string;
  threshold?: number;
};

export type Burn = {
  long: string;
  short: string;
  factor: number;
  forMinutes: number;
  severity: string;
};

export type SLOInput = {
  name: string;
  description: string;
  folderId: string;
  sli: SLI;
  target: number;
  windowDays: number;
  window: "rolling" | "calendar-month";
  timeZone?: string;
  serviceId?: string;
  serviceName?: string;
  owner?: string;
  tier?: number;
  runbookUrl?: string;
  exclusions: { maintenance: string[] };
  public?: boolean;
  alerting: {
    fastBurn: boolean;
    slowBurn: boolean;
    fast?: Burn;
    slow?: Burn;
    labels: Record<string, string>;
    annotations: Record<string, string>;
  };
  labels: Record<string, string>;
  version?: number;
};

export type State = "unknown" | "healthy" | "low" | "exhausted";

export type Standing = {
  at: string;
  from: string;
  end: string | null;
  state: State;
  good: number;
  total: number;
  unit: "events" | "minutes";
  achieved: number | null;
  budgetRemaining: number | null;
  budgetMinutes: number;
  remainingMinutes: number | null;
  remainingEvents: number | null;
  burnRates: Record<string, number | null>;
  exhaustsAt: string | null;
  excluded: number;
  history: { at: string; remaining: number }[];
};

export type SLO = SLOInput & {
  id: string;
  createdBy: string;
  updatedAt: string;
  rules: string[];
  standing: Standing | null;
  hidden?: boolean;
  collectError?: string;
};

export type Exclusion = {
  id: string;
  incidentId?: string;
  title: string;
  reason: string;
  startsAt: string;
  endsAt: string | null;
  createdBy: string;
  createdAt: string;
};

export type Breach = {
  sloId: string;
  slo: string;
  serviceName?: string;
  startedAt: string;
  endedAt: string | null;
  worst: number;
};

/** sources are the kinds of SLI: what to choose, the list the choice comes
 * from, and what counts as good. */
export const sources: {
  id: Source;
  label: string;
  good: string;
  what?: string;
  path?: string;
  edition?: string;
}[] = [
  {
    id: "uptime",
    label: "Uptime of a Monitor",
    what: "Monitor",
    path: "/uptime/monitors",
    good: "A check is good when it passes. Checks during the monitor's own maintenance do not count.",
    edition: "uptime",
  },
  {
    id: "latency",
    label: "Response Time of a Monitor",
    what: "Monitor",
    path: "/uptime/monitors",
    good: "A check is good when it passes within the time below.",
    edition: "uptime",
  },
  {
    id: "flow",
    label: "Runs of a Flow",
    what: "Flow",
    path: "/flows",
    good: "A run is good when it succeeds. Cancelled runs do not count.",
    edition: "flows",
  },
  {
    id: "action",
    label: "Runs of an Action",
    what: "Action",
    path: "/actions",
    good: "A run is good when it succeeds. Cancelled runs do not count.",
    edition: "actions",
  },
  {
    id: "backup",
    label: "Runs of a Backup Policy",
    what: "Backup Policy",
    path: "/backup-policies",
    good: "A run is good when it succeeds completely. A partial backup is not good.",
    edition: "backuppolicies",
  },
  {
    id: "ratio",
    label: "Metrics: Good and Total Events",
    good: "Counters (wrapped in rate() for you) or PromQL that may use $__window.",
  },
  {
    id: "threshold",
    label: "Metrics: Threshold on a Measurement",
    good: "A minute is good while the measurement is on the right side of the threshold.",
  },
];

export const states: Record<State, [Tone, string]> = {
  healthy: ["good", "Healthy"],
  low: ["warn", "Running Low"],
  exhausted: ["bad", "Exhausted"],
  unknown: ["unknown", "Unknown"],
};

export const stateOf = (s: Pick<SLO, "standing">): State =>
  s.standing?.state ?? "unknown";

export const burnWindows = ["5m", "15m", "30m", "1h", "2h", "6h", "1d", "3d"];
export const defaultBurn: Record<"fast" | "slow", Burn> = {
  fast: {
    long: "1h",
    short: "5m",
    factor: 14.4,
    forMinutes: 2,
    severity: "critical",
  },
  slow: {
    long: "6h",
    short: "30m",
    factor: 6,
    forMinutes: 15,
    severity: "warning",
  },
};

export const blankSLO = (): SLOInput => ({
  name: "",
  description: "",
  folderId: "",
  sli: { type: "uptime", ref: "" },
  target: 0.995,
  windowDays: 28,
  window: "rolling",
  exclusions: { maintenance: [] },
  alerting: { fastBurn: true, slowBurn: true, labels: {}, annotations: {} },
  labels: {},
});

/** withSource changes what is measured and drops what only the old source
 * used. */
export function withSource(sli: SLI, type: Source): SLI {
  if (type === "ratio")
    return { type, good: sli.good ?? "", total: sli.total ?? "" };
  if (type === "threshold")
    return { type, query: sli.query ?? "", op: sli.op ?? "lt", threshold: 0.5 };
  const list = sources.find((x) => x.id === type)?.path;
  const same = sources.find((x) => x.id === sli.type)?.path === list;
  return {
    type,
    ref: same ? (sli.ref ?? "") : "",
    ...(type === "latency" ? { threshold: 500 } : {}),
  };
}

/** duration writes minutes in the two largest units that say enough. */
export function duration(minutes: number): string {
  const sign = minutes < 0 ? "-" : "";
  const m = Math.abs(minutes);
  if (m < 1) return `${sign}${Math.round(m * 60)} s`;
  if (m < 60) return `${sign}${+m.toFixed(1)} min`;
  const h = Math.floor(m / 60);
  if (h < 48) {
    const rest = Math.floor(m % 60);
    return `${sign}${h} h${rest ? ` ${rest} min` : ""}`;
  }
  const d = Math.floor(h / 24);
  return `${sign}${d} d${h % 24 ? ` ${h % 24} h` : ""}`;
}

/** share writes a ratio as a percentage, cut and never rounded up: 99.996%
 * is not 100%. */
export function share(v: number | null | undefined, digits = 3): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return "Unknown";
  const f = 10 ** (digits + 2);
  return `${+((Math.floor(v * f + 1e-6) / f) * 100).toFixed(digits)}%`;
}

export const windowWords = (s: Pick<SLOInput, "window" | "windowDays">) =>
  s.window === "calendar-month" ? "Calendar month" : `${s.windowDays} days`;

export const sourceWords = (s: Pick<SLOInput, "sli">) => {
  const src = sources.find((x) => x.id === s.sli.type);
  if (s.sli.type === "latency")
    return `${s.sli.name || "Monitor"} within ${formatNumber(s.sli.threshold ?? 0)} ms`;
  if (s.sli.type === "uptime") return `${s.sli.name || "Monitor"} is up`;
  if (src?.what) return `${s.sli.name || src.what} runs`;
  return s.sli.type === "ratio"
    ? "Good ÷ total events"
    : "Threshold on metrics";
};

/** leftWords says what is left of the budget in the SLO's own terms. */
export function leftWords(st: Standing): string {
  if (st.remainingMinutes === null) return "Nothing measured yet";
  const over = st.remainingMinutes < 0;
  const time = duration(Math.abs(st.remainingMinutes));
  const events =
    st.unit === "events" && st.remainingEvents !== null
      ? ` or ${formatNumber(Math.abs(Math.floor(st.remainingEvents)))} failures`
      : "";
  return over ? `${time}${events} over` : `${time}${events} left`;
}

/** byBudget puts what needs attention first: overspent, then the least
 * budget left, then what is not measured. */
export const byBudget = (a: SLO, b: SLO) =>
  (a.standing?.budgetRemaining ?? Infinity) -
    (b.standing?.budgetRemaining ?? Infinity) || a.name.localeCompare(b.name);

export type Filters = { q: string; state: string; service: string };
export const noFilters: Filters = { q: "", state: "", service: "" };

export function matching(list: SLO[], f: Filters): SLO[] {
  const q = f.q.trim().toLowerCase();
  return list
    .filter(
      (s) =>
        (!f.state || stateOf(s) === f.state) &&
        (!f.service || (s.serviceId ?? "") === f.service) &&
        (!q ||
          [s.name, s.description, s.serviceName, s.owner, s.sli.name]
            .join("\n")
            .toLowerCase()
            .includes(q)),
    )
    .sort(byBudget);
}

/** services groups SLOs by service, the one in most trouble first; those
 * without a service come last. */
export function services(list: SLO[]) {
  const groups = new Map<string, { id: string; name: string; slos: SLO[] }>();
  for (const s of [...list].sort(byBudget)) {
    const id = s.serviceId ?? "";
    const g = groups.get(id) ?? {
      id,
      name: id ? s.serviceName || "Service you may not see" : "No service",
      slos: [],
    };
    g.slos.push(s);
    groups.set(id, g);
  }
  return [...groups.values()].sort((a, b) => Number(!a.id) - Number(!b.id));
}

export const sloHref = (id = "") =>
  id ? "#observe/slos?slo=" + encodeURIComponent(id) : "#observe/slos";

export const sloFrom = (hash: string) =>
  new URLSearchParams(hash.split("?")[1] ?? "").get("slo") ?? "";

export const reportPath = (o: {
  month: string;
  service: string;
  format: string;
}) =>
  "/api/observe/slo-reports?" +
  new URLSearchParams({
    ...(o.month ? { month: o.month } : {}),
    ...(o.service ? { serviceId: o.service } : {}),
    format: o.format,
  });
