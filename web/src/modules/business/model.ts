// The Business workspace's records (docs/BUSINESS.md): companies, their
// contacts, and the people who work here.
import { formatDate } from "../../lib/datetime";
import type { Tone } from "../../components/workspace";
import type { HealthState } from "../inventory/types";

export type Level = "" | "read" | "manage";
export type Ref = { id: string; name: string };
export type Overview = {
  customers: Level;
  people: Level;
  /** contracts are the catalogue, contracts and quotes; purchasing is
   * purchases, bills, stock and expenses. */
  contracts: Level;
  purchasing: Level;
  /** money is invoices, margin and budgets. */
  money: Level;
  /** work says companies can be organisations in Work. */
  work: boolean;
  /** owners are the people who can look after a company. */
  owners: Owner[];
  /** build says the person may turn playbooks on, which are Flows. */
  build: boolean;
  /** hr says they may open private details, pay and documents. */
  hr: boolean;
  /** self is the reader in the directory, or empty; leads says that others
   * report to them, or that they stand in for someone. */
  self: string;
  leads: boolean;
};
/** Owner has an account when they can sign in. */
export type Owner = Ref & { account: string };

export type Kind = "customer" | "prospect" | "supplier" | "partner";
export const kinds: readonly (readonly [Kind, string])[] = [
  ["customer", "Customer"],
  ["prospect", "Prospect"],
  ["supplier", "Supplier"],
  ["partner", "Partner"],
];
export const kindName = (kind: Kind) =>
  kinds.find(([k]) => k === kind)?.[1] ?? kind;

/** Values are what a record says in the workspace's own fields, by the
 * field's ID (see ownfields.ts). */
export type Values = Record<string, string>;
export type TaxNumber = {
  scheme: string;
  number: string;
  checkedAt: string | null;
  registered: boolean;
};
export type Billing = {
  legalName: string;
  taxNumbers: TaxNumber[];
  exempt: boolean;
  exemptReason: string;
  exemptUntil: string;
  /** terms are the days to pay an invoice; 0 is at once. */
  terms: number;
  orderNumber: boolean;
  email: string;
  /** tax names the tax on their invoices; empty is the usual one. */
  tax: string;
  noReminders: boolean;
};

export type CompanyInput = {
  name: string;
  kind: Kind;
  website: string;
  email: string;
  phone: string;
  address: string;
  city: string;
  country: string;
  ownerId: string;
  since: string;
  notes: string;
  fields: Values;
  billing: Billing;
  revision: number;
};
export type Company = CompanyInput & {
  id: string;
  owner: string;
  orgId: string;
  archived: boolean;
  contacts: number;
  updatedBy: string;
  updatedAt: string;
};
export type CompanyList = { companies: Company[]; total: number };

export type ContactInput = {
  name: string;
  title: string;
  email: string;
  phone: string;
  main: boolean;
  notes: string;
  fields: Values;
  revision: number;
};
export type Contact = ContactInput & {
  id: string;
  companyId: string;
  company: string;
  /** account is the username of their customer account. */
  account: string;
  /** newsAt is when they agreed to news by email. */
  newsAt: string | null;
  member: boolean;
};
export type CompanyPage = Company & { people: Contact[] };

export type PersonState = "starting" | "working" | "leaving" | "left";
export type PersonInput = {
  name: string;
  title: string;
  team: string;
  managerId: string;
  location: string;
  email: string;
  phone: string;
  startedOn: string;
  leftOn: string;
  userId: string;
  fields: Values;
  revision: number;
};
export type Person = PersonInput & {
  id: string;
  manager: string;
  account: string;
  state: PersonState;
};
export type Account = {
  id: string;
  username: string;
  name: string;
  email: string;
};

export type ImportKind = "companies" | "contacts" | "people";
export type ImportResult = {
  applied: boolean;
  columns: { header: string; field: string }[];
  rows: {
    line: number;
    name: string;
    action: "create" | "update" | "same" | "error";
    message: string;
  }[];
  create: number;
  update: number;
  same: number;
  errors: number;
};

export type ActivityKind = "call" | "meeting" | "email" | "note";
export const activityKinds: readonly (readonly [ActivityKind, string])[] = [
  ["call", "Call"],
  ["meeting", "Meeting"],
  ["email", "Email"],
  ["note", "Note"],
];
export type ActivityInput = {
  kind: ActivityKind;
  contactId: string;
  body: string;
  at: string | null;
  revision: number;
};
export type Activity = Omit<ActivityInput, "at"> & {
  id: string;
  contact: string;
  at: string;
  by: string;
};
export type ActivityList = { activities: Activity[]; total: number };

export type Asset = {
  id: string;
  key: string;
  kind: string;
  name: string;
  health: HealthState;
  location: string;
};
/** Links are a company's servers and monitors; companies says whose each
 * one is, on the list of every company's. */
export type Links = {
  assets: Asset[];
  hidden: number;
  companies?: Record<string, Ref[]>;
};

export type Stage = "new" | "talking" | "quote" | "agreed" | "lost";
export const stages: readonly (readonly [Stage, string])[] = [
  ["new", "New"],
  ["talking", "Talking"],
  ["quote", "Quote Sent"],
  ["agreed", "Agreed"],
  ["lost", "Lost"],
];
export type Per = "month" | "year" | "once";
export type DealInput = {
  companyId: string;
  name: string;
  stage: Stage;
  /** value is an exact amount, as text. */
  value: string;
  per: Per;
  nextStep: string;
  ownerId: string;
  /** expectedOn is the day it may be agreed, or empty. */
  expectedOn: string;
  notes: string;
  fields: Values;
  revision: number;
};
export type Deal = DealInput & {
  id: string;
  company: string;
  owner: string;
  closedAt: string | null;
  updatedAt: string;
};
export type Chances = Record<Exclude<Stage, "lost">, number>;
export type DealList = {
  deals: Deal[];
  currency: string;
  chances: Chances;
  /** suggested is what your own closed deals say, once there are enough. */
  suggested: Chances | null;
};

export type PartName = "uptime" | "slas" | "ratings" | "requests";
export type Part = {
  part: PartName;
  measured: boolean;
  points: number;
  most: number;
  value: number;
  count: number;
};
export type Health = {
  companyId: string;
  score: number | null;
  before: number | null;
  parts: Part[];
};
export type Weights = Record<PartName, number>;
export type HealthList = { health: Health[]; weights: Weights };
export type Settings = {
  currency: string;
  weights: Weights;
  chances: Chances;
  taskProject: string;
};

export type Lead = {
  id: string;
  name: string;
  person: string;
  email: string;
  phone: string;
  message: string;
  ownerId: string;
  owner: string;
  source: "form" | "added";
  newsAt: string | null;
  spam: boolean;
  state: "new" | "deal" | "unfit";
  createdAt: string;
  closedAt: string | null;
};
export type LeadList = { leads: Lead[]; waiting: number };
export type LeadRule = { words: string; personId: string };
export type LeadForm = {
  open: boolean;
  title: string;
  thanks: string;
  share: "turns" | "rules" | "nobody";
  people: string[];
  rules: LeadRule[];
  keepDays: number;
  url: string;
};

export type FollowUpKind = "call" | "meeting" | "task";
export type FollowUp = {
  issue: string;
  key: string;
  kind: FollowUpKind;
  companyId: string;
  company: string;
  about: string;
  account: string;
  assignee: string;
  at: string;
  remindAt: string | null;
  day: string;
};
export type FollowUpList = { followUps: FollowUp[]; project: string };

export type Playbook = {
  id: string;
  name: string;
  description: string;
  events: string[];
  disabled: boolean;
  byHand: boolean;
};

export type PastImport = {
  id: string;
  kind: "company" | "contact" | "person";
  name: string;
  created: number;
  updated: number;
  by: string;
  at: string;
  undoneAt: string | null;
  undoable: boolean;
};
export type UndoResult = PastImport & {
  removed: number;
  restored: number;
  kept: Ref[];
};
export const partName: Record<PartName, string> = {
  uptime: "Uptime",
  slas: "SLAs Met",
  ratings: "Ratings",
  requests: "Open Requests",
};

export type Page =
  | "companies"
  | "requests"
  | "servers"
  | "incidents"
  | "deals"
  | "follow-ups"
  | "playbooks"
  | "reports"
  | "directory"
  | "my page"
  | "leave"
  | "joining and leaving"
  | "time sheets"
  | "equipment"
  | "policies and news"
  | "personal data"
  | "contracts"
  | "quotes"
  | "service catalogue"
  | "purchasing"
  | "stock"
  | "expenses"
  | "invoices"
  | "margin"
  | "budgets";

/** pageHash is a page's address, with what it opens. */
export function pageHash(page: Page, query: Record<string, string> = {}) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) if (v) q.set(k, v);
  const text = q.toString();
  return "#" + encodeURIComponent("Business " + page) + (text && "?" + text);
}

/** queryIn is what an address asks a page to open. */
export function queryIn(hash: string, page: Page) {
  const at = hash.indexOf("?");
  return new URLSearchParams(
    at > 0 && hash.slice(0, at) === pageHash(page) ? hash.slice(at + 1) : "",
  );
}

/** day writes a calendar day, which has no time zone. */
export const day = (s: string) =>
  s ? formatDate(s + "T00:00:00Z", { timeZone: "UTC" }) : "";

/** personState is what a person's state says, and how. */
export function personState(
  p: Pick<Person, "state" | "startedOn" | "leftOn">,
): [Tone, string] {
  switch (p.state) {
    case "starting":
      return ["neutral", "Starts " + day(p.startedOn)];
    case "leaving":
      return ["warn", "Last Day " + day(p.leftOn)];
    case "left":
      return ["neutral", "Left " + day(p.leftOn)];
    default:
      return ["good", "Working"];
  }
}

/** matches finds people by name, role, team, place or address. */
export function matches(p: Person, search: string) {
  const text = [p.name, p.title, p.team, p.location, p.email, p.account]
    .join("\n")
    .toLowerCase();
  return search
    .toLowerCase()
    .split(/\s+/)
    .every((w) => text.includes(w));
}

export type Branch = { person: Person; reports: Branch[] };

/** orgTree is who reports to whom, without people who left. Whoever
 * reported to one of them stands on their own until someone changes it. */
export function orgTree(people: Person[]): Branch[] {
  const here = people.filter((p) => p.state !== "left"),
    ids = new Set(here.map((p) => p.id)),
    under = new Map<string, Person[]>();
  for (const p of here) {
    const boss = ids.has(p.managerId) ? p.managerId : "";
    under.set(boss, [...(under.get(boss) ?? []), p]);
  }
  const grow = (id: string): Branch[] =>
    (under.get(id) ?? []).map((person) => ({
      person,
      reports: grow(person.id),
    }));
  // Those with a team below them come first.
  return grow("").sort(
    (a, b) => Number(!a.reports.length) - Number(!b.reports.length),
  );
}

/** below is everyone who reports to a person, directly or through others:
 * none of them can be the person's manager. */
export function below(people: Person[], id: string): Set<string> {
  const out = new Set<string>([id]);
  for (let grew = true; grew;) {
    grew = false;
    for (const p of people)
      if (out.has(p.managerId) && !out.has(p.id)) {
        out.add(p.id);
        grew = true;
      }
  }
  return out;
}

/** telHref is a phone number as a link understands it. */
export const telHref = (phone: string) => "tel:" + phone.replace(/[^\d+]/g, "");

/** mood is what a score means. */
export const mood = (score: number | null): [Tone, string] =>
  score === null
    ? ["unknown", "Not Scored Yet"]
    : score >= 80
      ? ["good", "Healthy"]
      : score >= 60
        ? ["warn", "Watch"]
        : ["bad", "At Risk"];

/** trend says how a score moved in about 30 days. */
export const trend = (h: Health) => {
  if (h.score === null || h.before === null) return "";
  const by = h.score - h.before;
  return by === 0
    ? "Same as 30 days ago"
    : `${by > 0 ? "Up" : "Down"} ${Math.abs(by)} in 30 days`;
};

/** why says what a part of a score was made from. */
export function why(p: Part): string {
  if (!p.measured) return "Nothing measured yet";
  switch (p.part) {
    case "uptime":
      return `${p.value}% in 30 days`;
    case "slas":
      return `${p.value}% of ${p.count} ${p.count === 1 ? "goal" : "goals"} in 30 days`;
    case "ratings":
      return `${p.value} of 5, from ${p.count} ${p.count === 1 ? "rating" : "ratings"}`;
    default:
      return p.value
        ? `${p.count} open, ${p.value} for over 7 days`
        : `${p.count} open`;
  }
}

/** partOf finds a part of a company's score. */
export const partOf = (h: Health | undefined, part: PartName) =>
  h?.parts.find((p) => p.part === part && p.measured);

/** cents reads an exact amount as whole cents. */
export function cents(amount: string): bigint {
  const [whole, part = ""] = amount.split(".");
  return BigInt(whole || "0") * 100n + BigInt((part + "00").slice(0, 2));
}

/** money writes cents in a currency, without cents when there are none. */
export function money(amount: bigint, currency: string) {
  const digits = amount % 100n ? 2 : 0;
  return new Intl.NumberFormat(undefined, {
    style: "currency",
    currency,
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  }).format(Number(amount) / 100);
}

export const perText: Record<Per, string> = {
  month: "a month",
  year: "a year",
  once: "once",
};

/** worth adds deals up: what they bring each month, and what they bring
 * once. A yearly amount counts for a twelfth. */
export function worth(deals: Pick<Deal, "value" | "per">[]) {
  let monthly = 0n,
    once = 0n;
  for (const d of deals) {
    if (d.per === "once") once += cents(d.value);
    else monthly += d.per === "year" ? cents(d.value) : cents(d.value) * 12n;
  }
  return { monthly: (monthly + 6n) / 12n, once };
}

/** wqlText is text as a value in a Work search. */
export const wqlText = (s: string) =>
  '"' + s.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';

export type Request = {
  key: string;
  summary: string;
  statusName: string;
  statusCategory: string;
  assigneeName: string;
  createdAt: string;
  updatedAt: string;
};
export type IncidentRow = {
  number: number;
  title: string;
  severity: number;
  state: string;
  triggeredAt: string;
  resolvedAt: string | null;
};
export type Entry = {
  id: string;
  kind: ActivityKind | "request" | "incident";
  at: string;
  title: string;
  text: string;
  by: string;
  href?: string;
  activity?: Activity;
};

/** timeline puts what people logged, requests and incidents together,
 * newest first. */
export function timeline(
  activities: Activity[],
  requests: Request[],
  incidents: IncidentRow[],
): Entry[] {
  const named = Object.fromEntries(activityKinds);
  return [
    ...activities.map((a): Entry => ({
      id: a.id,
      kind: a.kind,
      at: a.at,
      title: named[a.kind] + (a.contact ? " with " + a.contact : ""),
      text: a.body,
      by: a.by,
      activity: a,
    })),
    ...requests.map((r): Entry => ({
      id: r.key,
      kind: "request",
      at: r.createdAt,
      title: "Request " + r.key,
      text: r.summary,
      by: r.statusName,
      href: "#work/" + encodeURIComponent(r.key),
    })),
    ...incidents.map((i): Entry => ({
      id: "incident-" + i.number,
      kind: "incident",
      at: i.triggeredAt,
      title: "Incident",
      text: i.title,
      by: i.resolvedAt ? "Resolved" : "Open",
      href: "#incident/" + i.number,
    })),
  ].sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
}
