// The logic of My Notifications and the inbox (docs/NOTIFICATIONS.md#the-inbox-and-my-notifications),
// apart from the screens so it can be tested.

import { formatDate, formatTime } from "../../lib/datetime";
export type Level = "info" | "warning" | "critical";
export type Format = "inbox" | "email" | "chat" | "push" | "sms";
export type Digest = "off" | "15m" | "1h" | "daily";

export type PreferenceRow = {
  eventType: string;
  minLevel: Level | "";
  formats: Format[];
  digest: Digest | "";
};
export type QuietHours = {
  timezone: string;
  days: number[];
  start: string;
  end: string;
};
export type Preferences = {
  default: PreferenceRow;
  types: PreferenceRow[];
  quietHours: QuietHours | null;
  mutedUntil: string | null;
};
export type MyPreferences = Preferences & {
  subscriberId: string;
  reachable: Format[];
  requiredRoutes: string[];
};

/** The preference table's columns, in order. */
export const formats: { id: Format; label: string; about: string }[] = [
  { id: "inbox", label: "Inbox", about: "The bell" },
  { id: "email", label: "Email", about: "Email" },
  {
    id: "chat",
    label: "Chat",
    about: "Slack, Discord, Teams, Telegram, Matrix, Apprise and webhooks",
  },
  { id: "push", label: "Push", about: "ntfy, Gotify and Pushover" },
  { id: "sms", label: "SMS", about: "Text messages" },
];
export const levelLabels: Record<Level, string> = {
  info: "Info",
  warning: "Warning",
  critical: "Critical",
};
export const digestLabels: Record<Digest, string> = {
  off: "Off",
  "15m": "15 Minutes",
  "1h": "1 Hour",
  daily: "Daily",
};
export const dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/** formatsOf is a row's formats, or the default's when the row has none. */
export function formatsOf(row: PreferenceRow, def: PreferenceRow) {
  return row.formats.length ? row.formats : def.formats;
}

/** toggleFormat ticks or unticks a format in a row; a row's formats start
 * from the default's, since an empty list means "as the default". */
export function toggleFormat(
  row: PreferenceRow,
  def: PreferenceRow,
  f: Format,
): PreferenceRow {
  const now = formatsOf(row, def);
  const next = now.includes(f) ? now.filter((x) => x !== f) : [...now, f];
  return { ...row, formats: order(next) };
}

function order(list: Format[]) {
  return formats.map((f) => f.id).filter((f) => list.includes(f));
}

/** newRow is a row for an event type, a copy of the default so nothing
 * changes until a box is changed. */
export function newRow(eventType: string, def: PreferenceRow): PreferenceRow {
  return { eventType, minLevel: "", formats: [...def.formats], digest: "" };
}

/** validType checks an event type or glob for a new row. */
export function validType(t: string, taken: string[]) {
  const v = t.trim().toLowerCase();
  if (!v) return "Name an event type or a glob such as gitlab.*.";
  if (v === "*") return "Every type is the Default row.";
  if (/[\s/]/.test(v) || v.length > 200)
    return "Event types have no spaces or slashes.";
  if (taken.includes(v)) return "This event type already has a row.";
  return "";
}

/** dayList says a set of days briefly. */
export function dayList(days: number[]) {
  const set = [...new Set(days)].sort();
  if (set.length === 0 || set.length === 7) return "every day";
  if (set.join() === "1,2,3,4,5") return "weekdays";
  if (set.join() === "0,6") return "weekends";
  return set.map((d) => dayNames[d]).join(", ");
}

/** quietText is the Quiet Hours line, such as "22:00 – 07:00, every day ·
 * Europe/London". */
export function quietText(q: QuietHours | null) {
  if (!q) return "Off";
  return `${q.start} – ${q.end}, ${dayList(q.days)} · ${q.timezone}`;
}

export type MuteChoice = "1h" | "8h" | "tomorrow" | "week";
export const muteChoices: { id: MuteChoice; label: string }[] = [
  { id: "1h", label: "For 1 Hour" },
  { id: "8h", label: "For 8 Hours" },
  { id: "tomorrow", label: "Until Tomorrow 08:00" },
  { id: "week", label: "For 1 Week" },
];

/** muteUntil is when a mute choice ends, from now in local time. */
export function muteUntil(c: MuteChoice, now: Date) {
  const t = new Date(now);
  switch (c) {
    case "1h":
      return new Date(t.getTime() + 3600_000);
    case "8h":
      return new Date(t.getTime() + 8 * 3600_000);
    case "week":
      return new Date(t.getTime() + 7 * 24 * 3600_000);
    case "tomorrow":
      t.setDate(t.getDate() + 1);
      t.setHours(8, 0, 0, 0);
      return t;
  }
}

/** mutedNow says whether a mute is in force. */
export function mutedNow(
  p: Pick<Preferences, "mutedUntil"> | null,
  now = new Date(),
) {
  return !!p?.mutedUntil && new Date(p.mutedUntil) > now;
}

/** editable is what Save sends: preferences without the mute, which is
 * set apart. */
export function editable(p: Preferences): Preferences {
  return {
    default: p.default,
    types: p.types,
    quietHours: p.quietHours,
    mutedUntil: null,
  };
}

/** samePreferences says whether two sets of preferences save the same. */
export function samePreferences(a: Preferences, b: Preferences) {
  return JSON.stringify(editable(a)) === JSON.stringify(editable(b));
}

// ---- inbox ---------------------------------------------------------------

export type InboxTab = "all" | "unread" | "archived";
export type InboxItem = {
  id: number;
  alertId: number | null;
  eventId: number | null;
  event: "open" | "resolve" | "event";
  type: string;
  level: Level;
  title: string;
  message: string;
  link: string;
  context: string;
  environment: string;
  createdAt: string;
  readAt: string | null;
  archivedAt: string | null;
};

/** itemTitle is an item's title, with "Resolved: " for a resolved alert. */
export function itemTitle(i: Pick<InboxItem, "event" | "title">) {
  return (i.event === "resolve" ? "Resolved: " : "") + i.title;
}

/** itemTone is an item's icon tone: resolved is good, then by level. */
export function itemTone(i: Pick<InboxItem, "event" | "level">) {
  if (i.event === "resolve") return "good";
  return i.level === "critical"
    ? "bad"
    : i.level === "warning"
      ? "warn"
      : "info";
}

/** itemLevel names what itemTone's colour shows: Critical or Warning. A
 * resolved item's title already says so, and information is the plain dot,
 * so both are "". */
export function itemLevel(i: Pick<InboxItem, "event" | "level">) {
  if (i.event === "resolve") return "";
  return i.level === "critical" || i.level === "warning"
    ? levelLabels[i.level]
    : "";
}

/** itemWhen is an item's time: the time today, else the date. */
export function itemWhen(at: string, now = new Date()) {
  const d = new Date(at);
  return d.toDateString() === now.toDateString()
    ? formatTime(d, { hour: "2-digit", minute: "2-digit" })
    : formatDate(d, { day: "numeric", month: "short" });
}

/** emptyText is what a tab says with nothing in it. */
export const emptyText: Record<InboxTab, string> = {
  all: "Nothing yet.",
  unread: "You're all caught up.",
  archived: "Nothing archived.",
};
