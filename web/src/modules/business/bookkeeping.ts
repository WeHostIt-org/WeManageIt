// Invoices, margin and budgets of the Business workspace: what they send and
// show (docs/BUSINESS.md). An amount is exact text such as "-20.50".
import type { Tone } from "../../components/workspace";
import { money, type Ref } from "./model";
import { cash, exact } from "./money";
import { monthName } from "./sales";

/** signed reads an amount that can be below nothing. */
export const signed = (s: string) =>
  s.trim().startsWith("-") ? -cash(s.trim().slice(1)) : cash(s);
export const amount = (s: string, currency: string) =>
  money(signed(s), currency);
export const exactly = (n: bigint) => (n < 0n ? "-" + exact(-n) : exact(n));

export type LineKind =
  | "month"
  | "year"
  | "once"
  | "hours"
  | "project"
  | "expense"
  | "discount"
  | "other";
export type InvoiceLine = {
  kind: LineKind;
  name: string;
  quantity: string;
  price: string;
  amount: string;
};
export type Invoice = {
  id: string;
  companyId: string;
  company: string;
  month: string;
  lines: InvoiceLine[];
  services: string;
  extra: string;
  total: string;
  taxName: string;
  tax: string;
  withTax: string;
  included: number;
  used: number;
  check: "" | "hours" | "order" | "month";
  orderNumber: string;
  state: "draft" | "skipped" | "sending" | "failed" | "sent" | "void";
  message: string;
  provider: string;
  number: string;
  url: string;
  billedOn: string;
  payBy: string;
  amount: string;
  open: string;
  paidOn: string;
  late: number;
  reminders: number;
  remindedOn: string;
  sentBy: string;
  sentAt: string | null;
  digest: string;
  revision: number;
};
export type Provider = "quickbooks" | "xero" | "file";
export type BooksState = "off" | "connected" | "signin";
export type InvoiceList = {
  month: string;
  invoices: Invoice[];
  currency: string;
  provider: Provider;
  state: BooksState;
  message: string;
  readAt: string | null;
  mail: boolean;
};
export type TaxRate = { name: string; percent: string; code: string };
export type ReminderStep = { days: number; subject: string; body: string };
export type MoneySettings = {
  provider: Provider;
  ahead: boolean;
  taxes: TaxRate[];
  noTax: string;
  services: string;
  hours: string;
  other: string;
  bills: string;
  sendBills: boolean;
  billsFrom: string;
  remind: boolean;
  reminders: ReminderStep[];
  revision: number;
};
export type Books = {
  settings: MoneySettings;
  provider: "" | "quickbooks" | "xero";
  clientId: string;
  redirectUrl: string;
  state: BooksState;
  org: string;
  message: string;
  readAt: string | null;
  mail: boolean;
  currency: string;
  revision: number;
};
export type BooksChoices = Record<"income" | "expenses" | "taxes", Ref[]>;
export type Reminder = { to: string; subject: string; body: string };

export const providerName = (p: string) =>
  p === "quickbooks" ? "QuickBooks" : p === "xero" ? "Xero" : "A CSV File";

export type CompanyMargins = {
  month: string;
  companies: {
    companyId: string;
    company: string;
    income: string;
    servers: string;
    services: string;
    other: string;
    staff: string;
    minutes: number;
    left: string;
    percent: number | null;
  }[];
  income: string;
  cost: string;
  left: string;
  unlinked: string;
  missing: string[];
  currency: string;
  rates: boolean;
  costs: boolean;
};
export type BillingWay = "none" | "hours" | "fixed";
export type ProjectInput = {
  companyId: string;
  billing: BillingWay;
  price: string;
  billOn: string;
  done: boolean;
  revision: number;
};
export type Project = ProjectInput &
  Ref & {
    company: string;
    minutes: number;
    bills: string;
    time: string;
    purchases: string;
    left: string;
    percent: number | null;
  };
export type ProjectList = {
  projects: Project[];
  others: Ref[];
  currency: string;
  rates: boolean;
};
export type CentreShare = {
  team: string;
  personId: string;
  person: string;
  percent: number;
};
export type Centre = Ref & {
  number: string;
  personId: string;
  shares: CentreShare[];
  revision: number;
  person: string;
  people: number;
  staff: string;
  other: string;
  total: string;
};
export type CentreList = {
  month: string;
  centres: Centre[];
  teams: string[];
  people: Ref[];
  currency: string;
  rates: boolean;
  missing: string[];
};
export type Rate = {
  team: string;
  personId: string;
  cost: string;
  price: string;
  from: string;
};
export type Rates = {
  rates: Rate[];
  teams: string[];
  people: Ref[];
  currency: string;
};
export type BudgetKind =
  "purchases" | "expenses" | "servers" | "project" | "centre";
export type BudgetPer = "month" | "quarter" | "year" | "once";
export type BudgetInput = {
  name: string;
  kind: BudgetKind;
  of: string;
  category: string;
  per: BudgetPer;
  amount: string;
  warn: number;
  ahead: boolean;
  personId: string;
  revision: number;
};
export type Budget = BudgetInput & {
  id: string;
  person: string;
  ofName: string;
  from: string;
  until: string;
  spent: string;
  expected: string;
  percent: number;
  state: "within" | "warn" | "ahead" | "over";
};
export type BudgetList = {
  budgets: Budget[];
  currency: string;
  teams: string[];
  people: Ref[];
  projects: Ref[];
  centres: Ref[];
  categories: string[];
  missing: string[];
  costs: boolean;
};

export const budgetKinds: readonly (readonly [BudgetKind, string])[] = [
  ["purchases", "Purchases"],
  ["expenses", "Expenses"],
  ["servers", "Server Costs"],
  ["project", "A Project"],
  ["centre", "A Cost Centre"],
];
export const budgetPers: readonly (readonly [BudgetPer, string])[] = [
  ["month", "Month"],
  ["quarter", "Quarter"],
  ["year", "Year"],
  ["once", "Once"],
];

/** budgetFor says what counts for a budget. */
export function budgetFor(b: Pick<Budget, "kind" | "category" | "ofName">) {
  if (b.kind === "servers") return "Server costs";
  if (b.kind === "project") return "Project " + b.ofName;
  if (b.kind === "centre") return "Cost centre " + b.ofName;
  return `${b.kind === "purchases" ? "Purchases" : "Expenses"}, ${[
    b.category,
    b.ofName || "all teams",
  ]
    .filter(Boolean)
    .join(", ")}`;
}

/** periodText names a budget's period now. */
export function periodText(b: Pick<Budget, "per" | "from">) {
  if (b.per === "once") return "Once";
  const year = b.from.slice(0, 4),
    month = Number(b.from.slice(5, 7));
  return b.per === "year"
    ? year
    : b.per === "quarter"
      ? `Quarter ${Math.ceil(month / 3)}, ${year}`
      : monthName(b.from.slice(0, 7));
}

export function monthAfter(month: string, n: number) {
  const [y, m] = month.split("-").map(Number);
  return new Date(Date.UTC(y, m - 1 + n, 1)).toISOString().slice(0, 7);
}

/** ages are how late money can be, with the days each begins and ends. */
export const ages = [
  ["Not Due", 0, 0],
  ["1 to 30 Days", 1, 30],
  ["31 to 60 Days", 31, 60],
  ["61 to 90 Days", 61, 90],
  ["Over 90 Days", 91, Infinity],
] as const;
export const ageOf = (late: number) =>
  ages.findIndex(([, from, until]) => late >= from && late <= until);

export type Debt = {
  companyId: string;
  company: string;
  by: bigint[];
  sum: bigint;
  /** worst is the invoice that is late the longest. */
  worst: Invoice;
  invoices: Invoice[];
};

/** debts are customers with something open, the longest late first. */
export function debts(invoices: Invoice[]): Debt[] {
  const of = new Map<string, Debt>();
  for (const x of invoices) {
    const open = signed(x.open);
    if (x.state !== "sent" || open <= 0n) continue;
    let d = of.get(x.companyId);
    if (!d) {
      d = {
        companyId: x.companyId,
        company: x.company,
        by: ages.map(() => 0n),
        sum: 0n,
        worst: x,
        invoices: [],
      };
      of.set(x.companyId, d);
    }
    d.by[ageOf(x.late)] += open;
    d.sum += open;
    d.invoices.push(x);
    if (x.late > d.worst.late) d.worst = x;
  }
  return [...of.values()].sort(
    (a, b) =>
      b.worst.late - a.worst.late ||
      (a.sum < b.sum ? 1 : a.sum > b.sum ? -1 : 0),
  );
}

export function paidState(x: Invoice): [Tone, string] {
  if (x.state === "void") return ["neutral", "Voided"];
  if (signed(x.open) === 0n) return ["good", "Paid"];
  if (x.late)
    return ["bad", x.late + (x.late === 1 ? " Day" : " Days") + " Late"];
  if (signed(x.open) < signed(x.amount)) return ["warn", "Partly Paid"];
  return ["neutral", "Not Due"];
}

export function draftState(x: Invoice): [Tone, string] {
  if (x.state === "sent") return ["good", "Sent"];
  if (x.state === "sending") return ["warn", "Being Sent"];
  if (x.state === "failed") return ["bad", "Not Sent"];
  if (x.state === "skipped") return ["neutral", "Skipped"];
  if (x.check === "order") return ["warn", "Needs an Order Number"];
  if (x.check === "hours") return ["warn", "Check the Hours"];
  if (x.check === "month") return ["neutral", "Month Not Over"];
  return ["good", x.id ? "Ready, Changed" : "Ready"];
}

/** sendable is a draft that can go out as it is. */
export const sendable = (x: Invoice) =>
  (x.state === "draft" && x.check !== "order" && signed(x.total) >= 0n) ||
  x.state === "failed";

/** linesTotal adds up a draft while it is changed. */
export const linesTotal = (lines: InvoiceLine[]) =>
  lines.reduce((n, l) => {
    const price = signed(l.price),
      whole = (price < 0n ? -price : price) * cash(l.quantity) + 50n;
    return n + (price < 0n ? -(whole / 100n) : whole / 100n);
  }, 0n);

/** latestRates is the newest rate of everyone, a team and a person: what
 * counts from its first day on. */
export function latestRates(rates: Rate[]): Rate[] {
  const of = new Map<string, Rate>();
  for (const r of rates) {
    const key = r.team + "/" + r.personId,
      had = of.get(key);
    if (!had || r.from >= had.from) of.set(key, r);
  }
  return [...of.values()];
}
