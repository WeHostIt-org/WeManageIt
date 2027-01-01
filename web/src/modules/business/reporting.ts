// What the Reports page says: its numbers in words, and the days it covers.
import { formatDate } from "../../lib/datetime";
import { cents, money } from "./model";
import { localDay } from "./sales";

export type Period = { since: string; until: string };
export type ReportName = "sales" | "customers" | "support" | "people";
export type Metric = { metric: string; value: string; of: string };
export type Report = {
  report: ReportName;
  values: string[];
  metrics: Metric[];
};
export type Reports = Period & {
  step: "day" | "week" | "month";
  periods: Period[];
  currency: string;
  reports: Report[];
};
export type ReportMail = {
  active: boolean;
  every: "week" | "month";
  at: string;
  zone: string;
  everyone: boolean;
  nextAt: string | null;
  canMail: boolean;
};

export const reportTitles: Record<ReportName, string> = {
  sales: "Sales",
  customers: "Customers",
  support: "Support",
  people: "People",
};
/** measured says what a report's bars are. */
export const measured = (r: ReportName, step: Reports["step"]) =>
  ({
    sales: "New monthly income from agreed deals",
    customers: `Customers at the end of each ${step}`,
    support: "Requests raised",
    people: `People at the end of each ${step}`,
  })[r];

/** barText is one bar's number as people read it. */
export const barText = (r: ReportName, value: string, currency: string) =>
  r === "sales"
    ? money(cents(value), currency)
    : new Intl.NumberFormat().format(Number(value));

const metricNames: Record<string, string> = {
  agreed: "Agreed",
  won: "Won",
  days: "Days to Agree",
  once: "One-Time Sales",
  joined: "Joined",
  left: "Left",
  health: "Average Health",
  reply: "First Reply in Time",
  solve: "Solved in Time",
  rating: "Rating",
  stay: "Average Stay",
};

/** metricText is a number about the whole time: what it is, and what it
 * says. */
export function metricText(m: Metric, currency: string): [string, string] {
  const name = metricNames[m.metric] ?? m.metric;
  if (!m.value) return [name, "—"];
  switch (m.metric) {
    case "agreed":
      return [name, `${m.value} of ${m.of} ${m.of === "1" ? "deal" : "deals"}`];
    case "won":
    case "reply":
    case "solve":
      return [name, m.value + "%"];
    case "once":
      return [name, money(cents(m.value), currency)];
    case "rating":
      return [name, `${m.value} of ${m.of}`];
    case "stay":
      return [name, `${m.value} ${m.value === "1" ? "year" : "years"}`];
  }
  return [name, m.value];
}

/** periodText names a period: a month, or its days. */
export function periodText(p: Period, step: Reports["step"], long = false) {
  const at = (d: string, options: Intl.DateTimeFormatOptions) =>
    formatDate(d + "T00:00:00Z", { ...options, timeZone: "UTC" });
  if (step === "month")
    return at(p.since, {
      month: long ? "long" : "short",
      year: long ? "numeric" : undefined,
    });
  const day: Intl.DateTimeFormatOptions = {
    month: "short",
    day: "numeric",
    year: long ? "numeric" : undefined,
  };
  return long && p.since !== p.until
    ? `${at(p.since, day)} to ${at(p.until, day)}`
    : at(p.since, day);
}

export type Span = "" | "quarter" | "year" | "days";
export const spans: readonly (readonly [Span, string])[] = [
  ["", "Last 12 Months"],
  ["quarter", "This Quarter"],
  ["year", "This Year"],
  ["days", "Choose Days"],
];

/** daysOf are the first and the last day of a choice. The last 12 months
 * are what the server gives when asked for none. */
export function daysOf(span: Span, now: Date): Partial<Period> {
  if (span !== "quarter" && span !== "year") return {};
  const month = span === "year" ? 0 : now.getMonth() - (now.getMonth() % 3);
  return {
    since: localDay(new Date(now.getFullYear(), month, 1)),
    until: localDay(now),
  };
}
