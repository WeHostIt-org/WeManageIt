// The People area of the Business workspace: what it sends and shows
// (docs/BUSINESS.md).
import { formatDate } from "../../lib/datetime";
import type { Tone } from "../../components/workspace";
import { day, type Person, type Ref } from "./model";
import { localDay } from "./sales";

/** A day is written as 2027-01-31, and "" is none. */
export type LeaveKind = {
  id: string;
  name: string;
  days: number;
  carry: number;
  /** limited kinds cannot go below zero. */
  limited: boolean;
  /** asks says someone has to approve it. */
  asks: boolean;
  /** quiet kinds show only as away. */
  quiet: boolean;
};
export type LeavePlace = {
  /** The first place has no location: it is for everyone else. */
  location: string;
  holidays: string;
  extra: string[];
  /** weekdays are the working days, 1 is Monday. */
  weekdays: number[];
  days: Record<string, number>;
};
export type Phase = "before" | "day" | "after";
export type Auto = "" | "accountOn" | "accountOff";
export type StepInput = {
  title: string;
  phase: Phase;
  /** who is manager, hr, self or a person's ID. */
  who: string;
  auto: Auto;
};
export type Keep = {
  hours: number;
  leave: number;
  documents: number;
  private: number;
};
export type PeopleSettings = {
  kinds: LeaveKind[];
  places: LeavePlace[];
  remind: number[];
  managers: { leaveKind: boolean; documents: boolean; pay: boolean };
  joining: StepInput[];
  leaving: StepInput[];
  zone: string;
  joinAt: string;
  leaveAt: string;
  hours: number;
  company: string;
  keep: Keep;
  calendars: Ref[];
  revision: number;
};

export type Pay = {
  amount: string;
  currency: string;
  per: "year" | "month" | "hour";
};
export type JobKind = "change" | "back" | "second";
export type JobInput = {
  kind: JobKind;
  from: string;
  until: string;
  title: string;
  team: string;
  managerId: string;
  location: string;
  probation: string;
  note: string;
  /** pay is left out (null) to keep what it was. */
  pay: Pay | null;
};
export type Job = JobInput & {
  id: string;
  manager: string;
  state: "before" | "now" | "planned";
  hasPay: boolean;
  by: string;
};
export type Bank = { holder: string; name: string; number: string };
export type PrivateInput = {
  address: string;
  email: string;
  phone: string;
  birthday: string;
  emergencyName: string;
  emergencyRelation: string;
  emergencyPhone: string;
  bank: Bank;
  idNumber: string;
  notes: string;
  revision: number;
};
export type Private = PrivateInput & {
  newBank: Bank | null;
  bankBy: string;
  pay: Record<string, Pay>;
};
export type View = { by: string; reason: string; at: string };
export type StaffDocument = {
  id: string;
  personId: string;
  person: string;
  name: string;
  fileName: string;
  size: number;
  endsOn: string;
  visible: boolean;
  signing: boolean;
  signedAt: string | null;
  signedName: string;
  digest: string;
  addedBy: string;
  addedAt: string;
};
export type StandIn = {
  personId: string;
  person: string;
  from: string;
  until: string;
};
export type Policy = {
  id: string;
  title: string;
  pageId: string;
  version: number;
  team: string;
  location: string;
  dueOn: string;
  askedAt: string;
  body: string;
  for: number;
  accepted: number;
  missing: string[] | null;
  acceptedAt: string | null;
};
export type News = {
  id: string;
  title: string;
  body: string;
  team: string;
  location: string;
  untilOn: string;
  by: string;
  at: string;
};
export type MyPage = {
  person: Person;
  jobs: Job[];
  documents: StaffDocument[];
  views: View[];
  team: Person[];
  standIn: StandIn;
  for: string[];
  policies: Policy[];
  news: News[];
};
export type Managed = {
  person: Person;
  jobs: Job[];
  documents: StaffDocument[];
  pay: Record<string, Pay>;
  seesDocuments: boolean;
  seesPay: boolean;
};

export type LeaveState = "asked" | "approved" | "declined" | "cancelled";
export type LeaveInput = {
  personId: string;
  kind: string;
  from: string;
  until: string;
  half: boolean;
  note: string;
};
export type Leave = LeaveInput & {
  id: string;
  person: string;
  days: number;
  state: LeaveState;
  decidedBy: string;
  decidedFor: string;
  decidedAt: string | null;
  answer: string;
  askedBy: string;
  askedAt: string;
};
export type WaitingLeave = Leave & {
  left: number;
  limited: boolean;
  away: string[];
  /** for is the manager the reader stands in for. */
  for: string;
};
export type Balance = {
  kind: string;
  name: string;
  days: number;
  carried: number;
  changed: number;
  taken: number;
  booked: number;
  asked: number;
  left: number;
  limited: boolean;
};
export type PersonLeave = {
  person: Ref;
  year: number;
  balances: Balance[];
  leave: Leave[];
  changes: {
    id: string;
    kind: string;
    days: number;
    note: string;
    by: string;
    at: string;
  }[];
  kinds: LeaveKind[];
  holidays: string[];
  weekdays: number[];
  manage: boolean;
};
export type LeaveCheck = {
  days: number;
  skipped: number;
  left: { year: number; left: number }[];
  away: string[];
  to: string;
  problem: string;
};
export type LeaveCalendar = {
  from: string;
  until: string;
  people: Ref[];
  leave: Leave[];
  holidays: string[];
};

export type EquipmentInput = {
  tag: string;
  kind: string;
  name: string;
  serial: string;
  warrantyOn: string;
  notes: string;
  assetId: string;
  retiredOn: string;
  revision: number;
};
export type Equipment = EquipmentInput & {
  id: string;
  personId: string;
  person: string;
  handedAt: string | null;
  dueOn: string;
  confirming: boolean;
  confirmedAt: string | null;
};
export type EquipmentLog = {
  what: "handed" | "confirmed" | "returned";
  person: string;
  note: string;
  by: string;
  at: string;
};

export type Step = StepInput & {
  id: string;
  name: string;
  doneBy: string;
  doneAt: string | null;
  letBy: string;
  problem: string;
  mine: boolean;
};
export type Checklist = {
  id: string;
  personId: string;
  person: string;
  title: string;
  kind: "joining" | "leaving";
  day: string;
  heirId: string;
  heir: string;
  steps: Step[];
  equipment: Equipment[] | null;
  account: boolean;
  revision: number;
};
export type Checklists = {
  checklists: Checklist[];
  accounts: boolean;
  joinAt: string;
  leaveAt: string;
  zone: string;
};

export type HoursLine = {
  /** id is that of hours added by hand, empty for work logs. */
  id: string;
  about: string;
  company: string;
  minutes: number[];
  total: number;
};
export type Sheet = {
  personId: string;
  person: string;
  week: string;
  lines: HoursLine[];
  total: number;
  leave: number;
  expected: number;
  state: "" | "sent" | "approved" | "returned";
  note: string;
  decidedBy: string;
  decidedFor: string;
  approved: number;
};

export type Letter = { id: string; name: string; body: string; used: number };
export type DataRequest = {
  id: string;
  personId: string;
  name: string;
  kind: "copy" | "delete";
  askedOn: string;
  dueOn: string;
  note: string;
  doneAt: string | null;
  doneBy: string;
};
export type Hold = {
  personId: string;
  person: string;
  reason: string;
  by: string;
  at: string;
};
export type PersonalData = {
  requests: DataRequest[];
  holds: Hold[];
  ending: StaffDocument[];
};
export type Erased = {
  removed: string[];
  kept: { what: string; until: string }[];
};

/** addDays is the day some days later. */
export function addDays(from: string, days: number) {
  const d = new Date(from + "T00:00:00Z");
  d.setUTCDate(d.getUTCDate() + days);
  return d.toISOString().slice(0, 10);
}
export const today = () => localDay(new Date());
/** weekday is 1 for Monday to 7 for Sunday. */
export const weekday = (d: string) =>
  new Date(d + "T00:00:00Z").getUTCDay() || 7;
/** mondayOf is the Monday of a day's week. */
export const mondayOf = (d: string) => addDays(d, 1 - weekday(d));
export const daysFrom = (from: string, n: number) =>
  Array.from({ length: n }, (_, i) => addDays(from, i));
/** dayName is a day as a column says it, such as Mon 4. */
export const dayName = (d: string) =>
  formatDate(d + "T00:00:00Z", {
    timeZone: "UTC",
    weekday: "short",
    day: "numeric",
  });
/** between is the days from one day to another, less than 0 before it. */
export const between = (from: string, to: string) =>
  Math.round((Date.parse(to) - Date.parse(from)) / 86_400_000);

export const number = (n: number) =>
  n.toLocaleString(undefined, { maximumFractionDigits: 2 });
export const daysText = (n: number) => number(n) + (n === 1 ? " day" : " days");
/** hoursText writes minutes as hours. */
export const hoursText = (minutes: number) => number(minutes / 60);
/** minutesOf reads hours as typed: 1.5, 1,5 or 1:30. */
export function minutesOf(text: string): number {
  const clock = /^(\d{1,2}):([0-5]\d)$/.exec(text.trim());
  if (clock) return +clock[1] * 60 + +clock[2];
  const n = Number(text.trim().replace(",", "."));
  return text.trim() && Number.isFinite(n) && n > 0 ? Math.round(n * 60) : 0;
}

/** spanText is a leave's days in words. */
export const spanText = (l: Pick<Leave, "from" | "until" | "half">) =>
  day(l.from) +
  (l.until !== l.from ? " to " + day(l.until) : l.half ? ", half a day" : "");

export const leaveState: Record<LeaveState, [Tone, string]> = {
  asked: ["warn", "Asked"],
  approved: ["good", "Approved"],
  declined: ["bad", "Declined"],
  cancelled: ["neutral", "Withdrawn"],
};
/** kindOf names a kind of leave; one the reader may not know is Away. */
export const kindOf = (kinds: Pick<LeaveKind, "id" | "name">[], id: string) =>
  kinds.find((k) => k.id === id)?.name ?? "Away";

/** onDay is someone's leave on a day: approved before asked. */
export const onDay = (leave: Leave[], person: string, d: string) =>
  leave
    .filter((l) => l.personId === person && l.from <= d && d <= l.until)
    .sort(
      (a, b) => Number(a.state === "asked") - Number(b.state === "asked"),
    )[0] as Leave | undefined;

/** documentState is what a document says about itself today. */
export function documentState(
  d: Pick<StaffDocument, "endsOn" | "signing" | "signedAt">,
  now = today(),
): [Tone, string] {
  if (d.signing && !d.signedAt) return ["warn", "Waiting for a Signature"];
  if (d.endsOn && d.endsOn < now) return ["bad", "Ended " + day(d.endsOn)];
  if (d.endsOn)
    return [
      between(now, d.endsOn) <= 90 ? "warn" : "good",
      "Ends " + day(d.endsOn),
    ];
  return d.signedAt ? ["good", "Signed"] : ["neutral", "No End"];
}

export const payText = (p: Pay) =>
  `${new Intl.NumberFormat(undefined, { style: "currency", currency: p.currency }).format(Number(p.amount))} ${{ year: "a year", month: "a month", hour: "an hour" }[p.per]}`;

/** forText says whom a policy or news is for. */
export const forText = (x: { team: string; location: string }) =>
  [x.team || (x.location ? "" : "Everyone"), x.location]
    .filter(Boolean)
    .join(", ");

export const sheetState: Record<Sheet["state"], [Tone, string]> = {
  "": ["neutral", "Not Sent"],
  sent: ["warn", "Waiting for Approval"],
  approved: ["good", "Approved"],
  returned: ["bad", "To Change"],
};

/** phases are the parts of a checklist. */
export const phases = (kind: Checklist["kind"]): [Phase, string][] => {
  const which = kind === "joining" ? "First" : "Last";
  return [
    ["before", `Before the ${which} Day`],
    ["day", `On the ${which} Day`],
    ["after", `After the ${which} Day`],
  ];
};

export const noPrivate: PrivateInput = {
  address: "",
  email: "",
  phone: "",
  birthday: "",
  emergencyName: "",
  emergencyRelation: "",
  emergencyPhone: "",
  bank: { holder: "", name: "", number: "" },
  idNumber: "",
  notes: "",
  revision: 0,
};
/** privateInput is what a form sends of private details. Only the person's
 * own form goes on with a new account that is being checked: from anyone
 * else, saving it would count as the check. */
export const privateInput = (p: Private, mine: boolean): PrivateInput => ({
  address: p.address,
  email: p.email,
  phone: p.phone,
  birthday: p.birthday,
  emergencyName: p.emergencyName,
  emergencyRelation: p.emergencyRelation,
  emergencyPhone: p.emergencyPhone,
  bank: (mine && p.newBank) || p.bank,
  idNumber: p.idNumber,
  notes: p.notes,
  revision: p.revision,
});
