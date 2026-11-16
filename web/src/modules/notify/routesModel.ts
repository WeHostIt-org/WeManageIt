// Routes and Events model (docs/NOTIFICATIONS.md#routes): the shapes the
// API returns and the words the Routes and Events screens show for them.

import type { Tone } from "../../components/workspace";

export type Level = "info" | "warning" | "critical";
export type StepKind = "filter" | "delay" | "throttle" | "quiet_hours" | "send";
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
export type EventCount = { routes: number; sent: number };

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
  { kind: "send", label: "Send", about: "Queue the event for Channels." },
];
export const stepLabel = (k: string) =>
  stepKinds.find((s) => s.kind === k)?.label ?? k;

const kindLabels: Record<string, string> = {
  webhook: "Webhook",
  email: "Email",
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
    default:
      return stepLabel(s.kind);
  }
}

/** stepTag is the setting a card's title shows beside the step's name. */
export function stepTag(s: Step) {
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
) {
  switch (s.kind) {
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

/** newStep is a step of the kind with the settings it starts with. */
export function newStep(kind: StepKind, id: string, zone = "UTC"): Step {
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
    case "send":
      return { id, kind, channels: [] };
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
    case "waiting":
    case "held":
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
  const time = d.toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
  if (d.toDateString() === now.toDateString()) return time;
  const day = d.toLocaleDateString(undefined, {
    day: "numeric",
    month: "short",
  });
  return `${day}, ${time}`;
}
