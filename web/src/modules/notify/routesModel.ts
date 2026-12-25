// Routes and Events model (docs/NOTIFICATIONS.md#routes): the shapes the
// API returns and the words the Routes and Events screens show for them.

import type { Tone } from "../../components/workspace";
import { formatDate, formatTime } from "../../lib/datetime";

export type Level = "info" | "warning" | "critical";
export type StepKind =
  | "filter"
  | "delay"
  | "throttle"
  | "quiet_hours"
  | "digest"
  | "send"
  | "escalate"
  | "run_flow";
export type Ref = { kind: string; id: string };
export type Match = {
  types: string[];
  sources: string[];
  minLevel: Level | "";
  actions: string[];
  allow: Ref[];
  block: Ref[];
  filter: string;
};
export type Step = {
  id: string;
  kind: StepKind;
  expression?: string;
  seconds?: number;
  cancelIfResolved?: boolean;
  limit?: number;
  windowSeconds?: number;
  groupBy?: string;
  timezone?: string;
  days?: number[];
  start?: string;
  end?: string;
  criticalOverrides?: boolean;
  channels?: string[];
  audiences?: string[];
  required?: boolean;
  subject?: string;
  body?: string;
  perSubscriber?: boolean;
  policyId?: string;
  severity?: number;
  title?: string;
  joinMinutes?: number;
  resolveWithEvent?: boolean;
  waitForAck?: boolean;
  flowId?: string;
};
/** Policy is an Incidents escalation policy, for the Escalate step. */
export type Policy = {
  id: string;
  name: string;
  now?: { delayMinutes: number; people: { name: string }[] }[];
};
export type ChannelRef = { name: string; kind: string };
export type AudienceKind = "list" | "group" | "oncall" | "resource";
export type AudienceRef = { name: string; kind: string; trashed: boolean };
/** Audience is an audience as the Add Audience menu lists it. */
export type Audience = {
  id: string;
  name: string;
  kind: AudienceKind;
  reaches?: number;
  deletedAt: string | null;
};
export type Route = {
  id: string;
  name: string;
  description: string;
  enabled: boolean;
  priority: number;
  stop: boolean;
  match: Match;
  steps: Step[];
  version: number;
  createdAt: string;
  updatedAt: string;
  deletedAt: string | null;
  sent7d: number;
  channels: Record<string, ChannelRef>;
  audiences?: Record<string, AudienceRef>;
};
/** RouteDraft is what the Route Editor changes and Save Route sends. */
export type RouteDraft = {
  name: string;
  description: string;
  stop: boolean;
  match: Match;
  steps: Step[];
};
export type TraceEntry = {
  at: string;
  stepId?: string;
  kind: string;
  decision: string;
  detail: string;
  group?: string;
};
export type Run = {
  id: number;
  eventId: number;
  routeId: string;
  route: string;
  routeVersion: number;
  state: "waiting" | "done" | "cancelled" | "failed";
  step: number;
  resumeAt: string | null;
  trace: TraceEntry[];
  createdAt: string;
  digestId?: number;
  incidentId?: string;
  incidentOpen?: boolean;
  acknowledgedAt?: string;
  acknowledgedBy?: string;
};
export type RouteTrace = {
  routeId: string;
  route: string;
  matched: boolean;
  reason?: string;
  state?: string;
  trace: TraceEntry[];
  stopped?: boolean;
};
export type ChannelDelivery = {
  id: number;
  runId: number;
  stepId: string;
  channelId: string;
  channel: string;
  kind: string;
  state: "pending" | "failed" | "exhausted" | "sent";
  attempts: number;
  lastError: string;
  nextAttempt: string | null;
  sentAt: string | null;
  maxAttempts: number;
};
export type EventCount = {
  routes: number;
  sent: number;
  state?: "digest" | "waiting-ack" | "acknowledged";
  until?: string;
};

/** eventState is an event's route state for the Events list: in a digest
 * until a time, waiting for an incident to be acknowledged, or
 * acknowledged. */
export function eventState(
  c: EventCount | undefined,
  time: (at: string) => string,
): { text: string; tone: Tone } | null {
  switch (c?.state) {
    case "digest":
      return {
        text: c.until ? `In Digest Until ${time(c.until)}` : "In Digest",
        tone: "neutral",
      };
    case "waiting-ack":
      return { text: "Waiting For Acknowledgement", tone: "warn" };
    case "acknowledged":
      return { text: "Acknowledged", tone: "good" };
  }
  return null;
}

/** incidentNumber finds the incident an Escalate step opened or joined in
 * a run's trace, for a link to it. */
export function incidentNumber(trace: TraceEntry[]) {
  for (const t of trace)
    if (t.kind === "escalate" && t.decision === "escalated") {
      const m = /incident #(\d+)/.exec(t.detail);
      if (m) return Number(m[1]);
    }
  return 0;
}

export const levels: [Level, string][] = [
  ["info", "Info"],
  ["warning", "Warning"],
  ["critical", "Critical"],
];
export const actions: [string, string][] = [
  ["open", "Open"],
  ["update", "Update"],
  ["resolve", "Resolve"],
  ["event", "Event"],
];
export const weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/** stepKinds are the steps Add Step offers: those Core runs today. */
export const stepKinds: { kind: StepKind; label: string; about: string }[] = [
  {
    kind: "filter",
    label: "Filter",
    about: "Go on only if an expression is true.",
  },
  {
    kind: "delay",
    label: "Delay",
    about: "Wait, and stop if the event resolves.",
  },
  {
    kind: "throttle",
    label: "Throttle",
    about: "Let only so many through per window.",
  },
  {
    kind: "quiet_hours",
    label: "Quiet Hours",
    about: "Hold events during a schedule.",
  },
  {
    kind: "digest",
    label: "Digest",
    about: "Collect events and send one message listing them.",
  },
  {
    kind: "send",
    label: "Send",
    about: "Queue the event for Channels and audiences.",
  },
  {
    kind: "escalate",
    label: "Escalate",
    about: "Open an incident and page on-call.",
  },
  {
    kind: "run_flow",
    label: "Run Flow",
    about: "Start a Flow with the event as its input.",
  },
];

/** FlowChoice is a Flow as the Run Flow step's picker lists it. */
export type FlowChoice = { id: string; name: string; updatedBy: string };

/** flowExecution finds the execution a Run Flow step started in its trace
 * detail ("Started X (execution ID)"). */
export function flowExecution(
  t: Pick<TraceEntry, "kind" | "decision" | "detail">,
) {
  if (t.kind !== "run_flow" || t.decision !== "ran-flow") return "";
  return /\(execution ([0-9a-f-]{36})\)$/.exec(t.detail)?.[1] ?? "";
}

/** digestWindows are the Digest step's windows, in seconds. */
export const digestWindows: [number, string][] = [
  [300, "5 Minutes"],
  [900, "15 Minutes"],
  [1800, "30 Minutes"],
  [3600, "1 Hour"],
  [14400, "4 Hours"],
  [43200, "12 Hours"],
  [86400, "24 Hours"],
];
/** joinChoices are how recently an open incident is joined, in minutes. */
export const joinChoices: [number, string][] = [
  [0, "Never"],
  [15, "15 Minutes"],
  [30, "30 Minutes"],
  [60, "60 Minutes"],
  [240, "4 Hours"],
  [1440, "24 Hours"],
];
/** severityChoices are the Escalate step's severities; 0 follows the
 * event's level. */
export const severityChoices: [number, string][] = [
  [0, "From The Event's Level"],
  [1, "SEV1 · Critical"],
  [2, "SEV2 · Major"],
  [3, "SEV3 · Minor"],
  [4, "SEV4 · Low"],
];

/** stepAllowed says why a step cannot be added, or "" when it can: a
 * route has one Digest step. */
export function stepAllowed(kind: StepKind, steps: Pick<Step, "kind">[]) {
  if (kind === "digest" && steps.some((s) => s.kind === "digest"))
    return "A route has one Digest step";
  return "";
}

/** onCallText says who a policy's first step pages now. */
export function onCallText(p: Policy | undefined) {
  if (!p?.now?.length) return "";
  const [first, ...rest] = p.now;
  const names = first.people.map((x) => x.name);
  if (!names.length) return "Nobody can be paged by its first step now.";
  const next = rest[0]?.people.map((x) => x.name) ?? [];
  return (
    `On call now: ${names.join(", ")}` +
    (next.length
      ? `, then ${next.join(", ")} after ${first.delayMinutes} minutes`
      : "") +
    "."
  );
}
export const stepLabel = (k: string) =>
  stepKinds.find((s) => s.kind === k)?.label ?? k;

const kindLabels: Record<string, string> = {
  webhook: "Webhook",
  email: "Email",
  sms: "SMS",
  slack: "Slack",
  discord: "Discord",
  telegram: "Telegram",
  ntfy: "ntfy",
  gotify: "Gotify",
  apprise: "Apprise",
  teams: "Microsoft Teams",
  googlechat: "Google Chat",
  matrix: "Matrix",
  pushover: "Pushover",
  pagerduty: "PagerDuty",
  opsgenie: "Opsgenie",
  template: "Template",
};
/** kindLabel names a Channel kind, for its tag. */
export function kindLabel(kind: string) {
  return (
    kindLabels[kind] ?? (kind ? kind[0].toUpperCase() + kind.slice(1) : "")
  );
}

/** duration says a number of seconds in the largest whole units. */
export function duration(seconds: number) {
  if (seconds < 60) return `${seconds} s`;
  const h = Math.floor(seconds / 3600),
    m = Math.floor((seconds % 3600) / 60),
    s = seconds % 60;
  const parts: string[] = [];
  if (h) parts.push(`${h} h`);
  if (m) parts.push(`${m} min`);
  if (s) parts.push(`${s} s`);
  return parts.join(" ");
}

/** per says a throttle window as "per hour", "per 30 min" and so on. */
export function per(seconds: number) {
  if (seconds === 3600) return "per hour";
  if (seconds === 86400) return "per day";
  if (seconds === 60) return "per minute";
  return "per " + duration(seconds);
}

/** stepChip is a step in a few words, for the Routes list and card titles. */
export function stepChip(s: Step) {
  switch (s.kind) {
    case "delay":
      return `Delay ${duration(s.seconds ?? 0)}`;
    case "throttle":
      return `Throttle ${s.limit ?? 0} ${per(s.windowSeconds ?? 0)}`;
    case "digest":
      return `Digest ${duration(s.windowSeconds ?? 0)}`;
    default:
      return stepLabel(s.kind);
  }
}

/** stepTag is the setting a card's title shows beside the step's name. */
export function stepTag(
  s: Step,
  policies: Record<string, string> = {},
  flows: Record<string, string> = {},
) {
  if (s.kind === "run_flow")
    return s.flowId ? (flows[s.flowId] ?? "Missing Flow") : "No Flow";
  if (s.kind === "digest") return duration(s.windowSeconds ?? 0);
  if (s.kind === "escalate")
    return s.policyId
      ? (policies[s.policyId] ?? "Missing Policy")
      : "No Policy";
  if (s.kind === "delay") return duration(s.seconds ?? 0);
  if (s.kind === "throttle")
    return `${s.limit ?? 0} ${per(s.windowSeconds ?? 0)}`;
  if (s.kind === "quiet_hours" && s.start && s.end)
    return `${s.start}–${s.end}`;
  if (s.kind === "send" && s.required) return "Required";
  return "";
}

/** dayList says which weekdays a schedule covers. */
export function dayList(days: number[] = []) {
  if (days.length === 0 || days.length === 7) return "every day";
  const set = [...new Set(days)].sort();
  if (set.join() === "1,2,3,4,5") return "weekdays";
  if (set.join() === "0,6") return "weekends";
  return set.map((d) => weekdays[d]).join(", ");
}

const audienceKinds: Record<string, string> = {
  list: "List",
  group: "Group",
  oncall: "On Call",
  resource: "Resource",
};
const audienceGroups: Record<string, string> = {
  list: "Lists",
  group: "Groups",
  oncall: "On Call",
  resource: "Resources",
};
/** audienceKindOrder is the order of the Add Audience menu's groups. */
export const audienceKindOrder: AudienceKind[] = [
  "oncall",
  "group",
  "resource",
  "list",
];
/** audienceKindLabel names an audience kind; audienceGroup its menu group. */
export function audienceKindLabel(kind: string) {
  return audienceKinds[kind] ?? kind;
}
export function audienceGroup(kind: string) {
  return audienceGroups[kind] ?? kind;
}
/** audienceLabel is an audience's chip: its kind, then its name. */
export function audienceLabel(a: { name: string; kind: string }) {
  return `${audienceKindLabel(a.kind)} · ${a.name}`;
}
/** reachText says how many an audience reaches now, for its menu row. */
export function reachText(a: Pick<Audience, "kind" | "reaches">) {
  const n = a.reaches;
  if (n === undefined) return "";
  if (a.kind === "oncall") return `${n} now`;
  if (a.kind === "list") return `${n} subscriber${n === 1 ? "" : "s"}`;
  return `${n} ${n === 1 ? "person" : "people"}`;
}

/** stepSummary is a closed card's description of its settings. */
export function stepSummary(
  s: Step,
  channels: Record<string, ChannelRef>,
  audiences: Record<string, AudienceRef> = {},
  runsAs = "",
) {
  switch (s.kind) {
    case "run_flow":
      if (!s.flowId) return "No Flow chosen yet.";
      return runsAs
        ? `Start the Flow with the event as its input, as ${runsAs}.`
        : "Start the Flow with the event as its input.";
    case "filter":
      return s.expression ? s.expression : "No expression yet.";
    case "delay":
      return s.cancelIfResolved
        ? "Cancel if resolved: a resolution meanwhile stops the run."
        : "Waits, then goes on.";
    case "throttle":
      return s.groupBy
        ? `Grouped by ${s.groupBy}.`
        : "Per event type and subject.";
    case "quiet_hours":
      return `${s.timezone || "UTC"}, ${dayList(s.days)}. ${
        s.criticalOverrides === false
          ? "Critical events are held too."
          : "Critical events pass."
      }`;
    case "digest": {
      const parts = [
        s.groupBy
          ? `Grouped by ${s.groupBy}`
          : "Grouped by event type and subject",
      ];
      if (s.criticalOverrides !== false) parts.push("critical events skip it");
      if (s.cancelIfResolved) parts.push("resolved events left out");
      if (s.perSubscriber) parts.push("each person gets their own");
      return parts.join(" · ");
    }
    case "escalate": {
      const level = s.severity
        ? `SEV${s.severity}`
        : "severity from the event's level";
      const parts = [
        s.joinMinutes === 0
          ? `Open an incident, ${level}`
          : `Open or join an incident, ${level}`,
      ];
      if (s.resolveWithEvent) parts.push("resolves with the event");
      if (s.waitForAck) parts.push("later steps wait for acknowledgement");
      return parts.join(" · ") + ". Acknowledging it acknowledges this run.";
    }
    case "send": {
      const names = (s.channels ?? []).map((id) => {
        const c = channels[id];
        return c
          ? `${c.name} (${kindLabel(c.kind)})`
          : "a Channel that no longer exists";
      });
      const groups = (s.audiences ?? []).map((id) => {
        const a = audiences[id];
        if (!a) return "an audience that no longer exists";
        return audienceLabel(a) + (a.trashed ? " (in Trash)" : "");
      });
      const text =
        s.subject || s.body
          ? "This step's own message"
          : "Each Channel's template";
      const parts: string[] = [];
      if (names.length) parts.push(names.join(", "));
      if (groups.length)
        parts.push(
          `${groups.join(", ")} through their preferred contact methods`,
        );
      return parts.length
        ? `${parts.join(" · ")} · ${text}`
        : "No Channels or audiences yet.";
    }
  }
  return "";
}

/** matchTypes are the Routes list's Matches chips; every type when none. */
export function matchTypes(m: Match) {
  return m.types.length ? m.types : ["Every type"];
}

/** matchExtras says the rest of a match in words, after its types. */
export function matchExtras(m: Match, sources: Record<string, string> = {}) {
  const out: string[] = [];
  if (m.sources.length)
    out.push(m.sources.map((id) => sources[id] ?? id).join(", "));
  if (m.minLevel && m.minLevel !== "info") out.push(`${m.minLevel}+`);
  if (m.actions.length && m.actions.length < 4) out.push(m.actions.join(", "));
  if (m.filter) out.push("filter");
  if (m.allow.length) out.push(`only ${m.allow.length} subjects`);
  if (m.block.length) out.push(`except ${m.block.length} subjects`);
  return out.join(" · ");
}

/** recipients names who a route sends to: its Channels, then its
 * audiences, once each. */
export function recipients(r: Pick<Route, "steps" | "channels" | "audiences">) {
  const seen = new Set<string>(),
    channels: string[] = [],
    audiences: string[] = [];
  for (const s of r.steps) {
    for (const id of s.channels ?? [])
      if (!seen.has(id)) {
        seen.add(id);
        channels.push(r.channels?.[id]?.name ?? "Missing Channel");
      }
    for (const id of s.audiences ?? [])
      if (!seen.has(id)) {
        seen.add(id);
        const a = r.audiences?.[id];
        audiences.push(a ? audienceLabel(a) : "Missing Audience");
      }
  }
  return { channels, audiences };
}

/** recipientCount is the Routes list's Recipients: how many Channels and
 * audiences, such as "1 Channel · 3 audiences". */
export function recipientCount(to: {
  channels: string[];
  audiences: string[];
}) {
  const parts: string[] = [];
  const c = to.channels.length,
    a = to.audiences.length;
  if (c) parts.push(`${c} Channel${c === 1 ? "" : "s"}`);
  if (a) parts.push(`${a} audience${a === 1 ? "" : "s"}`);
  return parts.join(" · ");
}

export type RouteState = "On" | "Off" | "In Trash";
export function routeState(r: Route): RouteState {
  return r.deletedAt ? "In Trash" : r.enabled ? "On" : "Off";
}
export const routeTones: Record<RouteState, Tone> = {
  On: "good",
  Off: "neutral",
  "In Trash": "unknown",
};

/** newStepId makes a step ID, unique within the route. */
export function newStepId(taken: string[]) {
  for (;;) {
    const id = Math.random().toString(36).slice(2, 10);
    if (id.length === 8 && !taken.includes(id)) return id;
  }
}

/** newStep is a step of the kind with the settings it starts with; a
 * Digest step's window comes from Notification Settings. */
export function newStep(
  kind: StepKind,
  id: string,
  zone = "UTC",
  digestSeconds = 3600,
): Step {
  switch (kind) {
    case "filter":
      return { id, kind, expression: "" };
    case "delay":
      return { id, kind, seconds: 300, cancelIfResolved: true };
    case "throttle":
      return { id, kind, limit: 5, windowSeconds: 3600 };
    case "quiet_hours":
      return {
        id,
        kind,
        timezone: zone,
        days: [0, 1, 2, 3, 4, 5, 6],
        start: "22:00",
        end: "07:00",
        criticalOverrides: true,
      };
    case "digest":
      return {
        id,
        kind,
        windowSeconds: digestSeconds,
        criticalOverrides: true,
        cancelIfResolved: true,
      };
    case "send":
      return { id, kind, channels: [] };
    case "escalate":
      return {
        id,
        kind,
        policyId: "",
        severity: 0,
        joinMinutes: 60,
        resolveWithEvent: true,
      };
    case "run_flow":
      return { id, kind, flowId: "" };
  }
}

/** moveItem moves the item at i by delta places, within bounds. */
export function moveItem<T>(list: T[], i: number, delta: number) {
  const j = i + delta;
  if (i < 0 || i >= list.length || j < 0 || j >= list.length) return list;
  const out = list.slice();
  const [x] = out.splice(i, 1);
  out.splice(j, 0, x);
  return out;
}

export function emptyMatch(): Match {
  return {
    types: [],
    sources: [],
    minLevel: "",
    actions: [],
    allow: [],
    block: [],
    filter: "",
  };
}
export function draftOf(r: Route | null): RouteDraft {
  if (!r)
    return {
      name: "",
      description: "",
      stop: false,
      match: emptyMatch(),
      steps: [],
    };
  return {
    name: r.name,
    description: r.description,
    stop: r.stop,
    match: { ...emptyMatch(), ...r.match, minLevel: r.match.minLevel || "" },
    steps: r.steps,
  };
}

/** splitTypes reads event types typed with commas or spaces. */
export function splitTypes(text: string) {
  return text
    .split(/[\s,]+/)
    .map((t) => t.trim())
    .filter(Boolean);
}

/** clockOf reads "HH:MM" from a time input, or "" when it is not one. */
export const clockOf = (v: string) => (/^\d\d:\d\d$/.test(v) ? v : "");

/** deliveryState says where a delivery stands, as on the Deliveries page. */
export function deliveryState(
  d: Pick<ChannelDelivery, "state" | "nextAttempt">,
  time: (at: string) => string,
): { tone: Tone; text: string } {
  switch (d.state) {
    case "sent":
      return { tone: "good", text: "Sent" };
    case "failed":
      return {
        tone: "bad",
        text: d.nextAttempt
          ? `Retrying, next at ${time(d.nextAttempt)}`
          : "Retrying",
      };
    case "exhausted":
      return { tone: "bad", text: "Given Up" };
    default:
      return { tone: "neutral", text: "Waiting" };
  }
}

/** attempts says how many tries a delivery took, of how many it gets. */
export function attempts(
  d: Pick<ChannelDelivery, "state" | "attempts" | "maxAttempts">,
) {
  if (d.state === "sent") return String(Math.max(d.attempts, 1));
  return `${d.attempts} of ${d.maxAttempts}`;
}

/** decisionTone colours a trace decision. */
export function decisionTone(decision: string): Tone {
  switch (decision) {
    case "matched":
    case "passed":
    case "sent":
    case "would-send":
      return "good";
    case "failed":
      return "bad";
    case "template-failed":
      return "warn";
    case "escalated":
    case "acknowledged":
    case "would-escalate":
    case "ran-flow":
    case "would-run-flow":
      return "good";
    case "waiting":
    case "held":
    case "digested":
    case "would-hold":
    case "waiting-ack":
    case "templated":
      return "neutral";
    default:
      return "unknown";
  }
}

/** runState says where a run stands in words. */
export function runState(
  r: Pick<Run, "state" | "resumeAt">,
  time: (at: string) => string,
) {
  switch (r.state) {
    case "waiting":
      return r.resumeAt ? `Waiting until ${time(r.resumeAt)}` : "Waiting";
    case "done":
      return "Done";
    case "cancelled":
      return "Cancelled";
    case "failed":
      return "Failed";
  }
  return r.state;
}

/** when says a moment briefly: the time today, else the day and time. */
export function when(at: string, now = new Date()) {
  const d = new Date(at);
  const time = formatTime(d, {
    hour: "2-digit",
    minute: "2-digit",
  });
  if (d.toDateString() === now.toDateString()) return time;
  const day = formatDate(d, {
    day: "numeric",
    month: "short",
  });
  return `${day}, ${time}`;
}

/** typeMatches says whether a route's event type (a type or a glob such as
 * gitlab.*) takes a type, as Core decides it: * and ? never cross a slash,
 * and [abc] is a class. A glob that cannot be read takes only itself. */
export function typeMatches(glob: string, type: string) {
  if (glob === type) return true;
  let re = "";
  for (let i = 0; i < glob.length; i++) {
    const c = glob[i];
    if (c === "*") re += "[^/]*";
    else if (c === "?") re += "[^/]";
    else if (c === "[") {
      const end = glob.indexOf("]", i + 2);
      if (end < 0) return false;
      re += "[" + glob.slice(i + 1, end).replace(/[\\[]/g, "\\$&") + "]";
      i = end;
    } else re += c.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  }
  try {
    return new RegExp("^" + re + "$").test(type);
  } catch {
    return false;
  }
}

export type EventType = {
  key: string;
  label: string;
  description: string;
  origin: "core" | "plugin" | "source" | "learned";
  sourceId?: string;
  defaultSeverity: Level;
  confirmed: boolean;
};
export const originLabels: Record<EventType["origin"], string> = {
  core: "WeManageIt",
  plugin: "Plugin",
  source: "Source",
  learned: "Learned",
};

/** routesTaking lists the routes (not in Trash) that select an event type.
 * A route's sources rule out only WeManageIt's own types: several sources
 * may send the same type of anyone else's. */
export function routesTaking(
  t: Pick<EventType, "key" | "origin" | "sourceId">,
  routes: Route[],
) {
  return routes.filter(
    (r) =>
      !r.deletedAt &&
      (r.match.types.length === 0 ||
        r.match.types.some((g) => typeMatches(g, t.key))) &&
      (t.origin !== "core" ||
        !t.sourceId ||
        r.match.sources.length === 0 ||
        r.match.sources.includes(t.sourceId)),
  );
}

/** TraceSend is one Send step of a run, read from the trace and the
 * deliveries it queued: what wrote the text, who was reached and who not. */
export type TraceSend = {
  stepId: string;
  /** What wrote the text, or "" for the standard text. */
  templates: string[];
  deliveries: ChannelDelivery[];
  /** Decisions without a delivery: inbox entries, held, suppressed and
   * skipped recipients. */
  others: TraceEntry[];
};
export type TracePart =
  { kind: "step"; entry: TraceEntry } | { kind: "send"; send: TraceSend };

/** traceParts is a run's trace in order, each Send step gathered into one
 * part. Deliveries no entry accounts for (from digests) come last. */
export function traceParts(
  run: Pick<Run, "trace">,
  deliveries: ChannelDelivery[],
): TracePart[] {
  const parts: TracePart[] = [],
    sends = new Map<string, TraceSend>();
  const send = (stepId: string) => {
    let s = sends.get(stepId);
    if (!s) {
      s = {
        stepId,
        templates: [],
        deliveries: deliveries.filter((d) => d.stepId === stepId),
        others: [],
      };
      sends.set(stepId, s);
      parts.push({ kind: "send", send: s });
    }
    return s;
  };
  for (const t of run.trace) {
    if (t.kind === "match") continue;
    if (t.kind !== "send" || !t.stepId) {
      parts.push({ kind: "step", entry: t });
      continue;
    }
    const s = send(t.stepId);
    if (t.decision === "templated" || t.decision === "template-failed")
      s.templates.push(t.detail);
    else if (
      t.decision !== "sent" ||
      !s.deliveries.some((d) => t.detail === "Queued for " + d.channel)
    )
      s.others.push(t);
  }
  for (const d of deliveries) if (!sends.has(d.stepId)) send(d.stepId);
  return parts;
}
