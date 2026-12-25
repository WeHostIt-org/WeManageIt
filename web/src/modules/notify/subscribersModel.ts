// The Subscribers page's model (docs/NOTIFICATIONS.md#subscribers): the
// shapes the API returns and the words the People and Audiences tabs show,
// apart from the screens so they can be tested.

import type { Tone } from "../../components/workspace";
import { kindLabel } from "./routesModel";

export type Subscriber = {
  id: string;
  kind: "user" | "external";
  userId?: string;
  name: string;
  reference: string;
  locale: string;
  timezone: string;
  version: number;
  createdAt: string;
  updatedAt: string;
  deletedAt: string | null;
};
export type SubscriberSummary = {
  contacts: string[];
  unsubscribed: number;
  quietHours: string;
  mutedUntil: string | null;
  audiences: string[];
  reachable: boolean;
};
export type AudienceKind = "list" | "group" | "oncall" | "resource";
export type AudienceRef = {
  groupId?: string;
  scheduleId?: string;
  resourceKind?: string;
  resourceId?: string;
};
export type FullAudience = {
  id: string;
  name: string;
  description: string;
  kind: AudienceKind;
  ref: AudienceRef;
  members: string[];
  reaches?: number;
  follows?: string;
  version: number;
  deletedAt: string | null;
};
export type Unsubscribe = { contactMethodId: string; at: string };
export type SubscriberDelivery = {
  id: number;
  eventId: number;
  title: string;
  target: string;
  targetKind: string;
  state: string;
  attempts: number;
  lastError: string;
  createdAt: string;
  sentAt: string | null;
};
/** RouteUse is the part of a route Used By reads. */
export type RouteUse = {
  id: string;
  name: string;
  deletedAt: string | null;
  steps: { kind: string; audiences?: string[] }[];
};

export const audienceKinds: { id: AudienceKind; label: string }[] = [
  { id: "list", label: "List" },
  { id: "group", label: "Group" },
  { id: "oncall", label: "On Call" },
  { id: "resource", label: "Resource" },
];
export const audienceKindName = (k: string) =>
  audienceKinds.find((x) => x.id === k)?.label ?? k;

/** subscriberKind is the Kind tag: Person or External. */
export const subscriberKind = (s: Pick<Subscriber, "kind">) =>
  s.kind === "user" ? "Person" : "External";

/** subscriberState is a subscriber's State column. */
export function subscriberState(
  s: Pick<Subscriber, "deletedAt">,
  sum: SubscriberSummary | undefined,
  time: (at: string) => string,
  now = new Date(),
): { text: string; tone: Tone } {
  if (s.deletedAt) return { text: "In Trash", tone: "unknown" };
  if (sum?.mutedUntil && new Date(sum.mutedUntil) > now)
    return { text: `Muted Until ${time(sum.mutedUntil)}`, tone: "neutral" };
  if (sum && !sum.reachable) return { text: "Unreachable", tone: "warn" };
  return { text: "Receiving", tone: "good" };
}

/** contactsText names a subscriber's verified contact method kinds. */
export function contactsText(
  s: Pick<Subscriber, "kind">,
  sum: SubscriberSummary | undefined,
) {
  if (!sum) return "";
  const kinds = [...new Set(sum.contacts)].map(kindLabel);
  let text = kinds.length
    ? kinds.join(" · ")
    : s.kind === "user"
      ? "Inbox only"
      : "None verified";
  if (sum.unsubscribed) text += ` (${sum.unsubscribed} unsubscribed)`;
  return text;
}

/** matches says whether a subscriber passes the People tab's filters. */
export function matches(
  s: Subscriber,
  text: string,
  kind: "" | "user" | "external",
) {
  if (kind && s.kind !== kind) return false;
  const q = text.trim().toLowerCase();
  return !q || (s.name + " " + s.reference).toLowerCase().includes(q);
}

/** usedBy lists the routes (not in Trash) whose Send steps name an
 * audience. */
export function usedBy(audienceId: string, routes: RouteUse[]) {
  return routes.filter(
    (r) =>
      !r.deletedAt &&
      r.steps.some((s) => (s.audiences ?? []).includes(audienceId)),
  );
}

/** followsText says what an audience follows, as the Follows column. */
export function followsText(a: Pick<FullAudience, "kind" | "follows">) {
  switch (a.kind) {
    case "list":
      return "Hand-made";
    case "group":
      return `Group ${a.follows ?? ""}`.trim();
    case "oncall":
      return `Schedule ${a.follows ?? ""}`.trim();
    default:
      return a.follows ?? "";
  }
}

/** reachesText says how many an audience reaches now. */
export function reachesText(a: Pick<FullAudience, "kind" | "reaches">) {
  const n = a.reaches;
  if (n === undefined) return "";
  if (a.kind === "oncall") return `${n} now`;
  if (a.kind === "list") return `${n} subscriber${n === 1 ? "" : "s"}`;
  return `${n} ${n === 1 ? "person" : "people"}`;
}

/** audienceProblem says what an audience form is missing, or "". */
export function audienceProblem(a: {
  name: string;
  kind: AudienceKind;
  ref: AudienceRef;
}) {
  if (!a.name.trim()) return "Give the audience a name.";
  if (a.kind === "group" && !a.ref.groupId) return "Choose a group.";
  if (a.kind === "oncall" && !a.ref.scheduleId) return "Choose a schedule.";
  if (
    a.kind === "resource" &&
    (!a.ref.resourceKind || !a.ref.resourceId?.trim())
  )
    return "Choose a resource kind and name the resource.";
  return "";
}

/** refFor keeps only what the kind uses of an audience's ref. */
export function refFor(kind: AudienceKind, ref: AudienceRef): AudienceRef {
  switch (kind) {
    case "group":
      return { groupId: ref.groupId };
    case "oncall":
      return { scheduleId: ref.scheduleId };
    case "resource":
      return {
        resourceKind: ref.resourceKind,
        resourceId: ref.resourceId?.trim(),
      };
    default:
      return {};
  }
}

/** deliveryTone colours a delivery's state. */
export function deliveryTone(state: string): Tone {
  switch (state) {
    case "sent":
      return "good";
    case "failed":
    case "exhausted":
      return "bad";
    case "suppressed":
    case "cancelled":
      return "unknown";
    default:
      return "neutral";
  }
}
export const deliveryStateLabel: Record<string, string> = {
  pending: "Waiting",
  failed: "Retrying",
  exhausted: "Given Up",
  sent: "Sent",
  suppressed: "Suppressed",
  cancelled: "Cancelled",
};

export type NotifySettings = {
  eventDays: number;
  messageDays: number;
  deliveryDays: number;
  digestSeconds: number;
  dailyDigestAt: string;
  sourceRatePerMin: number;
  senderName: string;
  version: number;
  updatedAt?: string;
  updatedBy?: string;
};

/** settingsProblem says what is wrong with Notification Settings, or "".
 * The server checks the same ranges. */
export function settingsProblem(s: NotifySettings) {
  const within = (n: number, lo: number, hi: number) =>
    Number.isInteger(n) && n >= lo && n <= hi;
  if (!within(s.eventDays, 7, 90)) return "Keep events for 7 to 90 days.";
  if (!within(s.messageDays, 1, 30))
    return "Keep sent messages for 1 to 30 days.";
  if (!within(s.deliveryDays, 30, 365))
    return "Keep delivery records for 30 to 365 days.";
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(s.dailyDigestAt))
    return "Give the daily digest time as HH:MM.";
  if (!within(s.sourceRatePerMin, 1, 6000))
    return "New sources accept 1 to 6000 requests a minute.";
  if (/[\r\n<>"@]/.test(s.senderName))
    return 'The sender name cannot hold line breaks, < > " or @.';
  return "";
}

/** Recipient is someone an audience reaches now, and how. */
export type Recipient = {
  subscriberId: string;
  kind: "user" | "external";
  name: string;
  minLevel: "info" | "warning" | "critical";
  inbox: boolean;
  contacts: {
    kind: string;
    label: string;
    off: "" | "preference" | "unsubscribed";
  }[];
  quietHours: {
    timezone: string;
    days: number[];
    start: string;
    end: string;
  } | null;
  quietUntil: string | null;
  mutedUntil: string | null;
  exceptions: number;
};

/** recipientNow says what happens to a message for a recipient now. */
export function recipientNow(
  r: Recipient,
  time: (at: string) => string,
): { text: string; tone: Tone } {
  if (r.mutedUntil)
    return { text: `Muted Until ${time(r.mutedUntil)}`, tone: "neutral" };
  if (!r.inbox && !r.contacts.some((c) => !c.off))
    return { text: "Unreachable", tone: "warn" };
  if (r.quietUntil)
    return { text: `Quiet Until ${time(r.quietUntil)}`, tone: "neutral" };
  return { text: "Receiving", tone: "good" };
}
