// Contracts, quotes, purchasing, stock and expenses of the Business
// workspace: what they send and show (docs/BUSINESS.md). An amount is exact
// text such as "1250.50", before tax, in the workspace's currency.
import type { Tone } from "../../components/workspace";
import { day, money, type Level, type Ref } from "./model";

export type StoredFile = {
  id: string;
  name: string;
  type: string;
  size: number;
  digest: string;
  by: string;
  at: string;
};
export type FileInput = { name: string; file: string };
export type Series = { prefix: string; next: number };

export type Billed = "month" | "year" | "hour" | "once";
export const billedTexts: readonly (readonly [Billed, string, string])[] = [
  ["month", "Every Month", "a month"],
  ["year", "Every Year", "a year"],
  ["hour", "By the Hour", "an hour"],
  ["once", "Once", "once"],
];
export const billedName = (b: Billed) =>
  billedTexts.find(([k]) => k === b)?.[1] ?? b;
export const billedPer = (b: Billed) =>
  billedTexts.find(([k]) => k === b)?.[2] ?? b;

export type ServiceInput = {
  name: string;
  description: string;
  billed: Billed;
  price: string;
  cost: string;
  /** servers says that each one covers a server. */
  servers: boolean;
  revision: number;
};
export type Service = ServiceInput & {
  id: string;
  sold: string;
  archived: boolean;
};
export type ServiceList = {
  services: Service[];
  currency: string;
  costs: boolean;
};
export type SoldLine = {
  serviceId: string;
  name: string;
  billed: Billed;
  quantity: string;
  price: string;
  cost: string;
  servers: boolean;
};
export type Sums = {
  month: string;
  year: string;
  once: string;
  monthCost: string;
  yearCost: string;
  onceCost: string;
  margin: string;
};
export type SalesSettings = {
  sender: string;
  senderAddress: string;
  series: Series;
  termsId: string;
  validDays: number;
  mostDiscount: string;
  leastMargin: number;
  approverId: string;
  currency: string;
  terms: Ref[];
  revision: number;
};

export type ContractInput = {
  companyId: string;
  name: string;
  startsOn: string;
  endsOn: string;
  lines: SoldLine[];
  discount: string;
  hours: number;
  uptime: string;
  replyUrgent: string;
  replyNormal: string;
  covered: string[];
  notes: string;
  revision: number;
};
export type Contract = ContractInput & {
  id: string;
  company: string;
  sums: Sums;
  monthly: string;
  state: "starting" | "active" | "renewal" | "ended";
  usedMinutes: number | null;
  quoteId: string;
  quote: string;
  renewsId: string;
  paid: string;
};
export type ContractPage = Contract & {
  currency: string;
  files: StoredFile[];
  measured: string;
  met: number;
  missed: number;
  next: string;
};

export type QuoteInput = {
  companyId: string;
  contactId: string;
  dealId: string;
  renewsId: string;
  name: string;
  intro: string;
  lines: SoldLine[];
  discount: string;
  startsOn: string;
  months: number;
  hours: number;
  validUntil: string;
  revision: number;
};
export type QuoteState =
  | "draft"
  | "asked"
  | "approved"
  | "sent"
  | "accepted"
  | "declined"
  | "expired"
  | "withdrawn"
  | "replaced";
export type Quote = QuoteInput & {
  id: string;
  number: string;
  company: string;
  contact: string;
  email: string;
  sums: Sums;
  state: QuoteState;
  correctsId: string;
  corrects: string;
  over: boolean;
  approver: string;
  approvedBy: string;
  approvedAt: string | null;
  approvalNote: string;
  digest: string;
  sentAt: string | null;
  sentBy: string;
  sentTo: string;
  openedAt: string | null;
  closedAt: string | null;
  answeredBy: string;
  answeredFrom: string;
  orderNumber: string;
  answerNote: string;
  contractId: string;
  asking: boolean;
  createdBy: string;
  createdAt: string;
};
export type PaperLine = {
  name: string;
  billed: Billed;
  quantity: string;
  price: string;
  total: string;
};
/** QuotePaper is what the customer sees. */
export type QuotePaper = {
  number: string;
  name: string;
  sender: string;
  senderAddress: string;
  company: string;
  legalName: string;
  address: string;
  contact: string;
  date: string;
  validUntil: string;
  intro: string;
  startsOn: string;
  months: number;
  hours: number;
  lines: PaperLine[];
  discount: string;
  month: string;
  year: string;
  once: string;
  currency: string;
  terms: string;
  termsBody: string;
  replaces: string;
};
export type QuotePage = Quote & {
  paper: QuotePaper;
  talk: { ours: boolean; name: string; body: string; at: string }[];
  canAnswer: boolean;
  canMail: boolean;
  costs: boolean;
  leastMargin: number;
  mostDiscount: string;
};

export type OrderLine = {
  partId: string;
  name: string;
  quantity: number;
  price: string;
  received: number;
};
export type OrderInput = {
  supplierId: string;
  why: string;
  lines: OrderLine[];
  projectId: string;
  centreId: string;
  revision: number;
};
export type OrderState =
  "asked" | "approved" | "declined" | "ordered" | "received" | "cancelled";
export type Order = OrderInput & {
  id: string;
  number: string;
  supplier: string;
  total: string;
  state: OrderState;
  by: string;
  approver: string;
  decidedBy: string;
  answer: string;
  askedOn: string;
  orderedOn: string;
  expectedOn: string;
  receivedOn: string;
  mine: boolean;
  canAnswer: boolean;
  bill: "none" | "new" | "approved";
  /** overBudget names the budgets it goes over, for who answers it. */
  overBudget: string[] | null;
};
export type OrderList = {
  projects: Ref[] | null;
  centres: Ref[] | null;
  orders: Order[];
  suppliers: Ref[];
  parts: Ref[];
  currency: string;
  over: string;
  approver: string;
};
export type ExpenseLimit = { category: string; most: string; person: boolean };
export type SpendingSettings = {
  orders: Series;
  prices: Series;
  over: string;
  approverId: string;
  limits: ExpenseLimit[];
  receiptFrom: string;
  currency: string;
  revision: number;
};
export type Supplier = Ref & {
  terms: number;
  days: number;
  orders: number;
  ordered: string;
  notes: string;
};
export type BillInput = {
  supplierId: string;
  orderId: string;
  number: string;
  amount: string;
  tax: string;
  billedOn: string;
  payBy: string;
  revision: number;
  file: FileInput | null;
};
export type Bill = BillInput & {
  id: string;
  supplier: string;
  order: string;
  state: "new" | "approved" | "rejected" | "aside";
  check: "match" | "more" | "early" | "copy" | "none";
  ordered: string;
  before: string;
  more: string;
  copyOf: string;
  reason: string;
  decidedBy: string;
  files: StoredFile[];
  addedOn: string;
  addedBy: string;
};
export type PriceLine = { partId: string; name: string; quantity: number };
export type PriceAnswer = {
  supplierId: string;
  supplier: string;
  email: string;
  prices: string[];
  total: string;
  days: number | null;
  validUntil: string;
  note: string;
  answeredAt: string | null;
  answeredBy: string;
  lowest: boolean;
};
export type PriceRequest = {
  id: string;
  number: string;
  lines: PriceLine[];
  note: string;
  answerBy: string;
  state: string;
  orderId: string;
  by: string;
  askedOn: string;
  answers: PriceAnswer[];
};
export type PriceRequests = {
  requests: PriceRequest[];
  currency: string;
  canMail: boolean;
};
export type PriceLink = {
  supplierId: string;
  supplier: string;
  url: string;
  mailed: boolean;
};

export type PartInput = {
  name: string;
  place: string;
  keep: number;
  price: string;
  supplierId: string;
  count: number;
  revision: number;
};
export type StockPart = PartInput & {
  id: string;
  supplier: string;
  low: boolean;
  orderId: string;
  order: string;
  onOrder: number;
};
export type StockParts = {
  parts: StockPart[];
  value: string;
  low: number;
  currency: string;
};
export type PartLog = {
  what: "added" | "received" | "used" | "counted";
  change: number;
  asset: string;
  company: string;
  order: string;
  note: string;
  by: string;
  at: string;
};

export type ExpenseInput = {
  category: string;
  about: string;
  amount: string;
  spentOn: string;
  people: number;
  companyId: string;
  projectId: string;
  centreId: string;
  revision: number;
  receipt: FileInput | null;
};
export type Expense = ExpenseInput & {
  id: string;
  personId: string;
  person: string;
  company: string;
  over: string;
  state: "asked" | "approved" | "declined" | "paid";
  decidedBy: string;
  decidedFor: string;
  answer: string;
  paidOn: string;
  files: StoredFile[];
  mine: boolean;
  canAnswer: boolean;
};
export type ExpenseList = {
  projects: Ref[] | null;
  centres: Ref[] | null;
  expenses: Expense[];
  currency: string;
  limits: ExpenseLimit[];
  receiptFrom: string;
  approver: string;
  claims: boolean;
  toPay: string;
};

/** cash reads an amount as whole cents, and what is no amount as nothing. */
export function cash(s: string): bigint {
  const m = /^\s*(\d{1,12})(?:\.(\d{0,2}))?\s*$/.exec(s);
  return m ? BigInt(m[1]) * 100n + BigInt((m[2] ?? "").padEnd(2, "0")) : 0n;
}
export const cost = (s: string, currency: string) => money(cash(s), currency);

/** exact writes cents as an amount is sent. */
export const exact = (n: bigint) =>
  `${n / 100n}.${String(n % 100n).padStart(2, "0")}`;

/** plain writes a number without the decimals it does not need. */
export const plain = (s: string) =>
  s.includes(".") ? s.replace(/\.?0+$/, "") : s;

/** lineTotal is what a line comes to; quantities have two decimals. */
export const lineTotal = (l: Pick<SoldLine, "price" | "quantity">) =>
  (cash(l.price) * cash(l.quantity) + 50n) / 100n;

const off = (n: bigint, percent: bigint) => (n * percent + 5000n) / 10000n;

/** sumUp adds a quote up the way the server does, while it is written. */
export function sumUp(lines: SoldLine[], discount: string) {
  const price = { month: 0n, year: 0n, once: 0n, hour: 0n },
    spent = { month: 0n, year: 0n, once: 0n, hour: 0n },
    d = cash(discount);
  for (const l of lines) {
    price[l.billed] += lineTotal(l);
    spent[l.billed] += lineTotal({ price: l.cost, quantity: l.quantity });
  }
  const left = (k: Billed) => price[k] - off(price[k], d),
    month = left("month"),
    year = left("year"),
    once = left("once");
  let income = month * 12n + year,
    out = spent.month * 12n + spent.year;
  if (!income) [income, out] = [once, spent.once];
  return {
    month,
    year,
    once,
    monthCost: spent.month,
    yearCost: spent.year,
    onceCost: spent.once,
    /** margin is in percent, or null while nothing is sold. */
    margin: income ? (Number(income - out) / Number(income)) * 100 : null,
  };
}

export const linesIn = (lines: SoldLine[], covering = false) =>
  lines.filter((l) => !covering || l.servers).length;

const days = (from: string, to: string) =>
  Math.round((Date.parse(to) - Date.parse(from)) / 86_400_000);

/** untilText says how far a day is. */
export function untilText(to: string, today: string) {
  const n = days(today, to);
  return n < 0
    ? `${-n} ${n === -1 ? "day" : "days"} ago`
    : n === 0
      ? "Today"
      : n === 1
        ? "Tomorrow"
        : `In ${n} days`;
}

export function contractState(
  c: Pick<Contract, "state" | "startsOn" | "endsOn">,
): [Tone, string] {
  switch (c.state) {
    case "starting":
      return ["neutral", "Starts " + day(c.startsOn)];
    case "renewal":
      return ["warn", "Renewal Due"];
    case "ended":
      return ["neutral", "Ended " + day(c.endsOn)];
    default:
      return ["good", "Active"];
  }
}

export const quoteStates: Record<QuoteState, [Tone, string]> = {
  draft: ["neutral", "Draft"],
  asked: ["warn", "Waits for Approval"],
  approved: ["good", "Approved, Not Sent"],
  sent: ["warn", "Waits for the Customer"],
  accepted: ["good", "Accepted"],
  declined: ["bad", "Declined"],
  expired: ["neutral", "Expired"],
  withdrawn: ["neutral", "Withdrawn"],
  replaced: ["neutral", "Replaced"],
};
export const isDraft = (s: QuoteState) =>
  s === "draft" || s === "asked" || s === "approved";

/** orderSteps are the steps of a purchase, and where it is. */
export const orderSteps = ["Asked", "Approved", "Ordered", "Received"] as const;
export const orderStep = (s: OrderState) =>
  ({
    asked: 0,
    approved: 1,
    ordered: 2,
    received: 3,
    declined: -1,
    cancelled: -1,
  })[s];
export function orderState(o: Order): [Tone, string] {
  switch (o.state) {
    case "asked":
      return ["warn", "Waits for " + (o.approver || "Approval")];
    case "approved":
      return ["good", "Approved"];
    case "declined":
      return ["bad", "Declined"];
    case "cancelled":
      return ["neutral", "Cancelled"];
    case "received":
      return ["good", "Received"];
    default:
      return o.lines.some((l) => l.received)
        ? ["warn", "Partly Received"]
        : ["neutral", "Ordered"];
  }
}

/** billState says what a bill's check found, or how it was answered. */
export function billState(b: Bill, currency: string): [Tone, string] {
  if (b.state === "approved") return ["good", "Approved"];
  if (b.state === "rejected") return ["bad", "Rejected"];
  if (b.state === "aside") return ["neutral", "Set Aside"];
  switch (b.check) {
    case "match":
      return ["good", "Matches the Order"];
    case "more":
      return ["warn", cost(b.more, currency) + " More Than Ordered"];
    case "early":
      return ["warn", "Not Everything Arrived"];
    case "copy":
      return ["bad", "Second Copy"];
    default:
      return ["neutral", "No Order"];
  }
}

export const expenseStates: Record<Expense["state"], [Tone, string]> = {
  asked: ["warn", "Waits for an Answer"],
  approved: ["good", "Approved"],
  declined: ["bad", "Declined"],
  paid: ["good", "Paid"],
};

/** overLimit is how much a claim is above the limit of its category. */
export function overLimit(
  limits: ExpenseLimit[],
  e: Pick<ExpenseInput, "category" | "amount" | "people">,
) {
  const l = limits.find((x) => x.category === e.category),
    most = l ? cash(l.most) * BigInt(l.person ? Math.max(1, e.people) : 1) : 0n,
    over = cash(e.amount) - most;
  return most > 0n && over > 0n ? over : 0n;
}

/** listOf reads "6 Disk" on each line as things with a quantity. */
export function listOf(text: string): PriceLine[] {
  return text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const m = /^(\d{1,6})\s*(?:x|×)?\s+(.+)$/i.exec(l);
      return {
        partId: "",
        name: m ? m[2] : l,
        quantity: m ? Number(m[1]) : 1,
      };
    });
}

export const manages = (l: Level | undefined) => l === "manage";
