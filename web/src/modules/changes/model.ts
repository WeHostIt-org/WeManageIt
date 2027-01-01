import type { Schedule } from "../../components/ScheduleEditor";
import type { Tone } from "../../components/workspace";
import { firstDayOfWeek, formatDateTime, formatTime } from "../../lib/datetime";

// The change calendar and freeze windows, as Core's /api/changes serves
// them (docs/CHANGE-CALENDAR.md).

export type Scope = {
  everything: boolean;
  servers: string[];
  stacks: string[];
  tags: string[];
  environments: string[];
};
export type Occurrence = { from: string; to: string };
export type Freeze = {
  id: string;
  title: string;
  description: string;
  schedule: Schedule;
  scope: Scope;
  classes: string[];
  appliesTo: "all" | "automatic";
  mode: "block" | "approval" | "warn";
  deferred: "wait" | "skip";
  approval: {
    workspace: string;
    groups: string[];
    roles: string[];
    allowSelf: boolean;
    expiresHours: number;
    passMinutes: number;
  };
  override: { allowed: boolean; maxMinutes: number; requireIncident: boolean };
  enabled: boolean;
  archivedAt?: string;
  archivedBy?: string;
  createdBy: string;
  updatedBy: string;
  version: number;
  createdAt: string;
  updatedAt: string;
  // quiet names the plugin that asked for it (its quiet times).
  quiet?: { plugin: string; connection: string };
  on: boolean;
  current?: Occurrence;
  next?: Occurrence;
};
// QuietRule is what an administrator decided about a plugin connection's
// quiet times, and QuietState what came of it (quiet.go).
export type QuietRule = {
  plugin: string;
  connection: string;
  enabled: boolean;
  servers: string[];
  leadMinutes: number;
  holdHours: number;
  appliesTo: "all" | "automatic";
  allowOverride: boolean;
  version: number;
};
export type QuietState = {
  rule: QuietRule;
  readAt?: string;
  problem?: string;
  times: Freeze[];
  waiting: Planned[];
  canChange: boolean;
};

/** quietBars places quiet times in a number of days from a day on, as
 * percentages of its width; those outside are left out. */
export function quietBars(
  times: Freeze[],
  server: string,
  from: Date,
  days: number,
) {
  const start = from.getTime(),
    span = days * 86400000;
  return times
    .filter((t) => t.scope.servers.includes(server))
    .map((t) => {
      const a = Math.max(0, new Date(t.schedule.starts ?? 0).getTime() - start),
        b = Math.min(span, new Date(t.schedule.ends ?? 0).getTime() - start);
      return { time: t, left: (a / span) * 100, width: ((b - a) / span) * 100 };
    })
    .filter((x) => x.width > 0);
}

export type FreezeRef = {
  id: string;
  title: string;
  mode: string;
  until?: string;
};
export type ChangeInput = {
  kind: string;
  resource: string;
  label: string;
  class: string;
  servers: string[];
  stacks: string[];
  origin?: string;
  reason: string;
};
export type Decision = {
  outcome: "allow" | "warn" | "block" | "approval" | "defer";
  class: string;
  freezes: FreezeRef[];
  until?: string;
  reason: string;
  deferred?: string;
  canOverride: boolean;
  requireIncident?: boolean;
  override?: string;
  request?: string;
  change?: ChangeInput;
};
export type Override = {
  id: string;
  number: number;
  freezeIds: string[];
  freezes: string[];
  scope: Scope;
  classes: string[];
  reason: string;
  incidentId?: string;
  actor: string;
  startsAt: string;
  endsAt: string;
  revokedAt?: string;
  revokedBy?: string;
  active: boolean;
  changes: number;
};
export type ChangeRequest = {
  id: string;
  number: number;
  freezeIds: string[];
  freezes: string[];
  approvalId?: string;
  kind: string;
  resource: string;
  label: string;
  class: string;
  servers: string[];
  stacks: string[];
  origin: string;
  requestedBy: string;
  reason: string;
  state: string;
  responder?: string;
  passUntil?: string;
  jobId?: string;
  createdAt: string;
  resolvedAt?: string;
};
export type ChangeEvent = {
  id: string;
  at: string;
  kind: string;
  class: string;
  label: string;
  servers: string[];
  stacks: string[];
  actor: string;
  origin: string;
  decision: string;
  freezeIds: string[];
  overrideId?: string;
  requestId?: string;
  jobId?: string;
  runbookRunId?: string;
  state: string;
  finishedAt?: string;
};
export type Planned = {
  id: string;
  source: string;
  class: string;
  kind: string;
  label: string;
  at: string;
  until?: string;
  servers: string[];
  stacks: string[];
  automatic: boolean;
  link: string;
  conflict?: string;
  freezes?: FreezeRef[];
};
export type Band = {
  id: string;
  source: string;
  title: string;
  from: string;
  to: string;
  link: string;
};
export type FreezeBand = {
  freezeId: string;
  title: string;
  mode: string;
  from: string;
  to: string;
};
export type Calendar = {
  from: string;
  to: string;
  events: ChangeEvent[];
  planned: Planned[];
  freezes: FreezeBand[];
  bands: Band[];
  requests: ChangeRequest[];
  overrides: Override[];
  truncated: boolean;
};

export const classes: [string, string][] = [
  ["deploys", "Deploys"],
  ["updates", "Updates"],
  ["remediation", "Remediation"],
  ["restores", "Restores"],
  ["automation", "Automation"],
  ["runbooks", "Runbooks"],
  ["other", "Other"],
];
export const classLabel = (c: string) =>
  classes.find(([v]) => v === c)?.[1] ?? c;

export const modes: [Freeze["mode"], string, string][] = [
  ["block", "Block", "Changes are refused until the freeze ends."],
  ["approval", "Require Approval", "Changes need an approved change request."],
  ["warn", "Warn", "Changes go ahead with a warning and are recorded."],
];
export const modeLabel = (m: string) => modes.find(([v]) => v === m)?.[1] ?? m;
export const modeTone = (m: string): Tone =>
  m === "block" ? "bad" : m === "approval" ? "warn" : "neutral";

export const decisionWords: Record<string, string> = {
  allowed: "Allowed",
  warned: "Warned",
  approved: "Approved",
  overridden: "Overridden",
  blocked: "Blocked",
  deferred: "Deferred",
  skipped: "Skipped",
};
export const decisionTone = (d: string): Tone =>
  d === "blocked"
    ? "bad"
    : d === "deferred" || d === "skipped" || d === "warned"
      ? "warn"
      : d === "overridden"
        ? "warn"
        : "good";

export const originWords: Record<string, string> = {
  manual: "By hand",
  schedule: "Schedule",
  automation: "Automation",
  remediation: "Remediation",
  runbook: "Runbook",
};

export const requestStateTone = (s: string): Tone =>
  s === "approved" || s === "used"
    ? "good"
    : s === "rejected" || s === "expired"
      ? "bad"
      : s === "waiting"
        ? "warn"
        : "neutral";

// describeScope says what a freeze or override covers, naming Servers and
// Stacks with names when known.
export function describeScope(
  s: Scope,
  names: Record<string, string> = {},
): string {
  if (s.everything) return "Everything";
  const parts: string[] = [];
  const named = (ids: string[], one: string, many: string) => {
    if (!ids.length) return;
    const list = ids.map((id) => names[id] ?? id.slice(0, 8));
    parts.push(
      (ids.length === 1 ? one : many) +
        " " +
        (list.length > 3
          ? list.slice(0, 3).join(", ") + ` and ${list.length - 3} more`
          : list.join(", ")),
    );
  };
  named(s.servers, "Server", "Servers");
  named(s.stacks, "Stack", "Stacks");
  if (s.tags.length) parts.push("tagged " + s.tags.join(", "));
  if (s.environments.length)
    parts.push(
      (s.environments.length === 1 ? "environment " : "environments ") +
        s.environments.join(", "),
    );
  return parts.join("; ") || "Nothing";
}

export const emptyScope = (): Scope => ({
  everything: false,
  servers: [],
  stacks: [],
  tags: [],
  environments: [],
});

// Calendar views.
export type View = "month" | "week" | "day" | "agenda";

export const startOfDay = (d: Date) =>
  new Date(d.getFullYear(), d.getMonth(), d.getDate());
export const addDays = (d: Date, n: number) =>
  new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);

// range is the span a view shows around a day: a month grid starts on the
// first day of the week (the person's choice, lib/datetime.ts; 0 is
// Sunday) on or before the 1st and runs six weeks; a week starts on that
// day; the agenda shows two weeks from the day.
export function range(
  view: View,
  day: Date,
  first = firstDayOfWeek(),
): { from: Date; to: Date } {
  const d = startOfDay(day);
  const monday = (x: Date) => addDays(x, -((x.getDay() - first + 7) % 7));
  switch (view) {
    case "month": {
      const from = monday(new Date(d.getFullYear(), d.getMonth(), 1));
      return { from, to: addDays(from, 42) };
    }
    case "week": {
      const from = monday(d);
      return { from, to: addDays(from, 7) };
    }
    case "day":
      return { from: d, to: addDays(d, 1) };
    case "agenda":
      return { from: d, to: addDays(d, 14) };
  }
}

// step moves a view's day back or forward by one view.
export function step(view: View, day: Date, n: number): Date {
  switch (view) {
    case "month":
      return new Date(day.getFullYear(), day.getMonth() + n, 1);
    case "week":
      return addDays(day, 7 * n);
    case "day":
      return addDays(day, n);
    case "agenda":
      return addDays(day, 14 * n);
  }
}

export const days = (from: Date, to: Date) => {
  const out: Date[] = [];
  for (let d = startOfDay(from); d < to; d = addDays(d, 1)) out.push(d);
  return out;
};

// overlaps reports whether [from, to) touches the day.
export function overlaps(day: Date, from: string, to: string) {
  const start = startOfDay(day).getTime();
  const end = addDays(day, 1).getTime();
  return new Date(from).getTime() < end && new Date(to).getTime() > start;
}

export const sameDay = (day: Date, at: string) =>
  startOfDay(new Date(at)).getTime() === startOfDay(day).getTime();

// Item is one thing on the calendar, past or planned.
export type Item = {
  id: string;
  at: string;
  label: string;
  class: string;
  tone: Tone;
  note: string;
  link: string;
  past: boolean;
};

// items puts a calendar's past and planned changes in time order.
export function items(c: Calendar): Item[] {
  const out: Item[] = [
    ...c.events.map((e) => ({
      id: "e:" + e.id,
      at: e.at,
      label: e.label || e.kind,
      class: e.class,
      tone: decisionTone(e.decision),
      note:
        (decisionWords[e.decision] ?? e.decision) +
        (e.actor ? " · " + e.actor : "") +
        (e.origin && e.origin !== "manual"
          ? " · " + (originWords[e.origin] ?? e.origin)
          : ""),
      link: e.runbookRunId
        ? "#runbook-run/" + e.runbookRunId
        : e.jobId
          ? "#Executions?job=" + e.jobId
          : "",
      past: true,
    })),
    ...c.planned.map((p) => ({
      id: "p:" + p.id,
      at: p.at,
      label: p.label,
      class: p.class,
      tone: (p.conflict
        ? p.conflict === "warn"
          ? "warn"
          : "bad"
        : "unknown") as Tone,
      note:
        "Planned · " +
        p.source +
        (p.conflict ? " · " + conflictWords(p.conflict) : ""),
      link: p.link,
      past: false,
    })),
  ];
  return out.sort((a, b) => a.at.localeCompare(b.at));
}

export function conflictWords(c: string) {
  switch (c) {
    case "block":
      return "a freeze will block it";
    case "approval":
      return "a freeze will need an approval";
    case "warn":
      return "a freeze will warn";
    case "wait":
      return "it will wait for the freeze to end";
    case "skip":
      return "it will be skipped";
  }
  return c;
}

// isChangeRefusal tells a freeze refusal from other errors in an API
// answer: 423 frozen, or 409 approval-required, with the decision.
export function isChangeRefusal(
  status: number,
  data: { code?: string; decision?: unknown },
): boolean {
  return (
    !!data.decision &&
    ((status === 423 && data.code === "frozen") ||
      (status === 409 && data.code === "approval-required"))
  );
}

// The iCal feed: a secret address per person that calendar apps subscribe
// to (GET /api/changes/calendar.ics?token=…).
export type ICalToken = {
  id: string;
  userId: string;
  username: string;
  hint: string;
  createdAt: string;
  createdBy: string;
  lastUsedAt?: string;
};
export type ICalTokenStatus = {
  active: boolean;
  token?: ICalToken;
  kinds: string[];
  classes: string[];
};
export type ICalTokenCreated = ICalToken & { token: string; url: string };

export const feedKinds: [string, string][] = [
  ["freezes", "Freeze Windows"],
  ["planned", "Planned Changes"],
  ["windows", "Maintenance Windows"],
  ["requests", "Change Requests"],
  ["overrides", "Emergency Overrides"],
];

export type FeedFilter = {
  kinds: string[];
  classes: string[];
  servers: string[];
  stacks: string[];
};

// feedAddress adds a feed's filters to its address. Every kind, or none,
// means all of them; no classes, Servers or Stacks means all.
export function feedAddress(url: string, f: FeedFilter): string {
  const q: [string, string[]][] = [
    ["kinds", f.kinds.length === feedKinds.length ? [] : f.kinds],
    ["classes", f.classes.length === classes.length ? [] : f.classes],
    ["servers", f.servers],
    ["stacks", f.stacks],
  ];
  let out = url;
  for (const [name, values] of q) {
    if (values.length)
      out += `&${name}=${encodeURIComponent(values.join(","))}`;
  }
  return out;
}

// untilWords says when a freeze ends.
export function untilWords(until?: string) {
  if (!until) return "";
  const d = new Date(until);
  const same = startOfDay(d).getTime() === startOfDay(new Date()).getTime();
  return (
    "until " +
    (same
      ? formatTime(d, { hour: "2-digit", minute: "2-digit" })
      : formatDateTime(d, {
          weekday: "short",
          day: "numeric",
          month: "short",
          hour: "2-digit",
          minute: "2-digit",
        }))
  );
}
