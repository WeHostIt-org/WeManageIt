// Types and pure helpers for the Cost view. Amounts arrive as decimal
// strings with their currency; they are only turned into numbers to chart
// and compare them, never to add them up (Core does the sums exactly).
import type { Bars } from "../../components/BarChart";
import type { Tone } from "../../components/workspace";
import { formatDate } from "../../lib/datetime";

export type Money = { amount: string; currency: string };

export type CostRow = {
  key: string;
  label: string;
  serverId?: string;
  stackId?: string;
  server?: string;
  spend: Money;
  forecast: Money;
  lastMonth: Money;
  change: number | null;
  trend: string[];
  account?: boolean;
  source?: string;
};

export type CostSource = {
  id: string;
  kind: string;
  label: string;
  state: string;
  lastRun: string | null;
  lastOk: string | null;
  error: string;
  invalid: number;
  lines: number;
  provider: string;
};

export type BudgetCounts = { total: number; warning: number; exceeded: number };

export type CostSummary = {
  month: string;
  current: boolean;
  currency: string;
  spend: Money;
  forecast: Money;
  lastMonth: Money;
  rates: string;
  missing: string[];
  unattached: Money;
  sources: CostSource[];
  budgets: BudgetCounts;
  topServers: CostRow[];
  topStacks: CostRow[];
  changes: CostRow[];
  restricted: boolean;
  canManage: boolean;
};

export type Breakdown = {
  by: string;
  month: string;
  currency: string;
  rows: CostRow[];
  restricted: boolean;
};

export type TrendMonth = {
  month: string;
  spend: Money;
  forecast: Money;
  parts: Record<string, Money>;
};

export type CostItem = {
  source: string;
  provider: string;
  service: string;
  label: string;
  ref: string;
  manual?: string;
  spend: Money;
  forecast: Money;
};

export type CostPart = {
  key: string;
  label: string;
  stackId?: string;
  share: number;
  spend: Money;
  forecast: Money;
};

export type Budget = {
  id: string;
  name: string;
  scopeKind: string;
  scope: string;
  amount: Money;
  warnAt: number;
  alertAt: number;
  onForecast: boolean;
  enabled: boolean;
  archivedAt: string | null;
  version: number;
};

export type BudgetState = {
  budget: Budget;
  scopeLabel: string;
  month: string;
  spent: Money;
  forecast: Money;
  limit: Money;
  percent: number | null;
  forecastPercent: number | null;
  level: string;
  history: { month: string; level: string; percent: number | null }[];
};

export type BudgetList = {
  budgets: BudgetState[];
  archived: Budget[];
  canManage: boolean;
};

export type ServerCost = {
  serverId: string;
  name: string;
  month: string;
  current: boolean;
  currency: string;
  spend: Money;
  forecast: Money;
  lastMonth: Money;
  rates: string;
  basis: string;
  idle: string;
  estimatedDays: number;
  days: number;
  items: CostItem[];
  stacks: CostPart[];
  trend: TrendMonth[];
  budgets: BudgetState[];
  canManage: boolean;
};

export type StackCost = {
  stackId: string;
  name: string;
  serverId: string;
  server: string;
  month: string;
  current: boolean;
  currency: string;
  spend: Money;
  forecast: Money;
  lastMonth: Money;
  rates: string;
  share: number;
  basis: string;
  estimatedDays: number;
  days: number;
  containers: CostPart[];
  items: CostItem[];
  trend: TrendMonth[];
  budgets: BudgetState[];
};

export type ManualCost = {
  id: string;
  name: string;
  category: string;
  targetKind: string;
  target: string;
  targetName: string;
  amount: Money;
  cadence: string;
  starts: string;
  ends: string | null;
  split: string;
  notes: string;
  version: number;
  updatedAt: string | null;
};

export type Option = { kind: string; value: string; label: string };
export type CostOptions = {
  currency: string;
  currencies: string[];
  options: Option[];
};

export type RateOverride = { currency: string; perEur: string; from: string };
export type CostSettings = {
  currency: string;
  allocation: string;
  serverAllocation: Record<string, string>;
  idle: string;
  environmentTag: string;
  ecb: boolean;
  overrides: RateOverride[];
  includeTax: boolean;
  alertAmounts: boolean;
  version: number;
};

export const categories = [
  "Licence",
  "Colocation",
  "Hardware",
  "Support",
  "Hosting",
  "Other",
];

export const allocations: [string, string][] = [
  ["cpu-memory", "Half CPU, half memory"],
  ["cpu", "CPU"],
  ["memory", "Memory"],
  ["even", "Even split"],
];

export const budgetScopes: [string, string][] = [
  ["all", "All Costs"],
  ["provider", "Provider"],
  ["source", "Source"],
  ["server", "Server"],
  ["stack", "Stack"],
  ["tag", "Tag"],
  ["environment", "Environment"],
];

export const manualTargets: [string, string][] = [
  ["server", "Server"],
  ["stack", "Stack"],
  ["tag", "Servers With a Tag"],
  ["proxmox-node", "Proxmox Node"],
  ["none", "Nothing (Shared Cost)"],
];

/** amount is a Money's value as a number, for charts and comparisons. */
export const amount = (m: Money | string | undefined | null) => {
  const n = Number(typeof m === "string" ? m : m?.amount);
  return Number.isFinite(n) ? n : 0;
};

/** formatMoney shows an amount in its currency with two decimals. */
export function formatMoney(m: Money | null | undefined, locale?: string) {
  if (!m) return "Unknown";
  const n = amount(m);
  try {
    return new Intl.NumberFormat(locale, {
      style: "currency",
      currency: m.currency || "EUR",
      minimumFractionDigits: 2,
      maximumFractionDigits: 2,
    }).format(n);
  } catch {
    return `${n.toFixed(2)} ${m.currency}`;
  }
}

/** changeText describes the change from last month to this one's forecast. */
export function changeText(change: number | null, lastMonth?: Money) {
  if (change === null || !Number.isFinite(change))
    return lastMonth && amount(lastMonth) === 0 ? "New" : "—";
  const pct = Math.round(change * 100);
  if (pct === 0) return "No change";
  return (pct > 0 ? "+" : "−") + Math.abs(pct) + "%";
}

/** levelTone maps a budget's level to a status tone. */
export function levelTone(level: string): Tone {
  return level === "exceeded"
    ? "bad"
    : level === "warning"
      ? "warn"
      : level === "ok"
        ? "good"
        : "unknown";
}

export function levelText(level: string) {
  return level === "exceeded"
    ? "Over Budget"
    : level === "warning"
      ? "Warning"
      : level === "ok"
        ? "Within Budget"
        : "Unknown";
}

/** sourceTone says how a cost source is doing. */
export function sourceState(s: CostSource): [Tone, string] {
  if (s.state === "removed") return ["neutral", "Removed"];
  if (s.error) return ["bad", "Failing"];
  if (s.kind === "manual") return ["good", "Manual"];
  if (!s.lastOk) return ["unknown", "Not read yet"];
  return ["good", "Reading"];
}

/** trendBars charts months of spend; the current month adds its forecast. */
export function trendBars(months: TrendMonth[]): {
  categories: string[];
  series: Bars[];
} {
  const categories = months.map((m) => monthName(m.month, true));
  const spend = months.map((m) => amount(m.spend));
  const series: Bars[] = [{ label: "Spend", values: spend }];
  const last = months[months.length - 1];
  if (last && amount(last.forecast) > amount(last.spend))
    series.push({
      label: "Forecast",
      values: months.map((m, i) =>
        i === months.length - 1 ? amount(m.forecast) : null,
      ),
    });
  return { categories, series };
}

/** partsOf lists the largest parts of a trend, the rest summed as Other. */
export function partsOf(months: TrendMonth[], limit = 5) {
  const totals = new Map<string, number>();
  for (const m of months)
    for (const [k, v] of Object.entries(m.parts))
      totals.set(k, (totals.get(k) ?? 0) + amount(v));
  const sorted = [...totals.entries()].sort((a, b) => b[1] - a[1]);
  return sorted.slice(0, limit).map(([k]) => k);
}

/** monthName shows YYYY-MM as a month, short or long. */
export function monthName(month: string, short = false) {
  const [y, m] = month.split("-").map(Number);
  if (!y || !m) return month;
  return formatDate(Date.UTC(y, m - 1, 1), {
    month: short ? "short" : "long",
    year: short ? "2-digit" : "numeric",
    timeZone: "UTC",
  });
}

/** ratesNote shows the dates in Core's rates note ("ECB rates of
 * 2026-12-07") in the reader's own date format. */
export function ratesNote(note: string) {
  return note.replace(/\b(\d{4})-(\d{2})-(\d{2})\b/g, (whole, y, m, d) => {
    const at = new Date(Date.UTC(Number(y), Number(m) - 1, Number(d)));
    if (Number.isNaN(at.getTime())) return whole;
    return formatDate(at, {
      dateStyle: "medium",
      timeZone: "UTC",
    });
  });
}

/** shiftMonth moves YYYY-MM by n months. */
export function shiftMonth(month: string, n: number) {
  const [y, m] = month.split("-").map(Number);
  const d = new Date(Date.UTC(y, m - 1 + n, 1));
  return `${d.getUTCFullYear()}-${String(d.getUTCMonth() + 1).padStart(2, "0")}`;
}

/** breakdownTitle names a breakdown tab's rows: Costs by Server, or
 * Unattached Costs. */
export const breakdownTitle = (by: string, noun: string) =>
  by === "unattached" ? "Unattached Costs" : `Costs by ${noun}`;

/** unattachedRef is the resource an unattached cost row is for, as the
 * Assign To Server request names it, or "" when it has none. */
export function unattachedRef(key: string) {
  const ref = key.split("|")[1] ?? "";
  return /^[^/]+:[^/]+\/.+/.test(ref) ? ref : "";
}

/** isAmount accepts a decimal amount with up to six decimals. */
export const isAmount = (s: string, positive = false) =>
  /^\d{1,12}(\.\d{1,6})?$/.test(s.trim()) && (!positive || Number(s) > 0);

export const isMonth = (s: string) => /^\d{4}-(0[1-9]|1[0-2])$/.test(s.trim());

/** basisText says how a Server's cost was split over its Stacks. */
export function basisText(basis: string, estimatedDays: number, days: number) {
  if (basis === "even") return "Split evenly.";
  const name = allocations.find(([k]) => k === basis)?.[1] ?? basis;
  const base = `Split by ${name.toLowerCase()}`;
  if (!days) return base + ".";
  if (estimatedDays >= days)
    return `${base}; no usage was recorded this month, so it is split evenly.`;
  if (estimatedDays > 0)
    return `${base}; ${estimatedDays} of ${days} days had no usage and are split evenly.`;
  return base + ", from Observe metrics.";
}

export function cadenceText(c: ManualCost) {
  const per =
    c.cadence === "monthly"
      ? " a month"
      : c.cadence === "yearly"
        ? " a year"
        : " once";
  return formatMoney(c.amount) + per;
}

/** optionsOf lists the options of one kind, sorted by label. */
export const optionsOf = (o: CostOptions | null, kind: string) =>
  (o?.options ?? [])
    .filter((x) => x.kind === kind)
    .sort((a, b) => a.label.localeCompare(b.label));

/** forbidden reports an error that means the person may not see costs. */
export const forbidden = (error: string) =>
  /permission for this operation|Manage Costs right/i.test(error);
