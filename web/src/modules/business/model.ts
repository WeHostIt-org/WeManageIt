// The Business workspace's records (docs/BUSINESS.md): companies, their
// contacts, and the people who work here.
import { formatDate } from "../../lib/datetime";
import type { Tone } from "../../components/workspace";

export type Level = "" | "read" | "manage";
export type Ref = { id: string; name: string };
export type Overview = {
  customers: Level;
  people: Level;
  /** work says companies can be organisations in Work. */
  work: boolean;
  /** owners are the people who can look after a company. */
  owners: Ref[];
};

export type Kind = "customer" | "prospect" | "supplier" | "partner";
export const kinds: readonly (readonly [Kind, string])[] = [
  ["customer", "Customer"],
  ["prospect", "Prospect"],
  ["supplier", "Supplier"],
  ["partner", "Partner"],
];
export const kindName = (kind: Kind) =>
  kinds.find(([k]) => k === kind)?.[1] ?? kind;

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
  revision: number;
};
export type Contact = ContactInput & {
  id: string;
  companyId: string;
  company: string;
  /** account is the username of their customer account. */
  account: string;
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

export type Page = "companies" | "directory";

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
