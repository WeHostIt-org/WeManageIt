// What the bot posts by itself (docs/CHATOPS.md, internal/modules/chatops
// postings.go): status boards, reports and incident rooms, and the private messages a person
// chooses for themselves.
export type PostSpec = {
  kind: "board" | "report" | "room";
  name: string;
  /** channel is the ID of a connection's listed channel. */
  channel: string;
  enabled: boolean;
  every: number;
  pin: boolean;
  when: "" | "daily" | "weekdays" | "weekly" | "shift";
  day: number;
  /** time is HH:MM in the time zone of messages. */
  time: string;
  parts: string[];
  /** For incident rooms: own gives each incident a channel in place of a
   * thread, severity is the least serious that gets a room (1 to 4), and
   * summary and close say what happens when it is resolved. */
  own: boolean;
  severity: number;
  summary: boolean;
  close: boolean;
  chosen: boolean;
  servers: string[];
  monitors: string[];
};

export type Post = PostSpec & {
  id: string;
  connection: string;
  provider: string;
  channelName: string;
  /** runsAs is whose view it shows; empty when that person is gone. */
  runsAs: string;
  lastAt: string | null;
  nextAt: string | null;
  problem: string;
  version: number;
};

export type PostPreview = {
  title: string;
  lines: string[];
  fields: { name: string; value: string }[];
  color: string;
};

export type PostKind = PostSpec["kind"];

export const kindTitles: Record<PostKind, string> = {
  board: "Status Board",
  report: "Report",
  room: "Incident Room",
};

/** partNames are what each kind can show, in the order it shows them. */
export const partNames: Record<PostKind, [string, string][]> = {
  board: [
    ["servers", "Servers"],
    ["monitors", "Monitors"],
    ["alerts", "Open Alerts"],
    ["incidents", "Open Incidents"],
    ["oncall", "Who Is on Call"],
  ],
  report: [
    ["servers", "Servers"],
    ["monitors", "Monitors"],
    ["alerts", "Alerts Since the Last Report"],
    ["incidents", "Open Incidents"],
    ["runs", "Failed Executions"],
    ["backups", "Backups"],
    ["certificates", "Certificates About to Expire"],
    ["oncall", "Who Is on Call"],
  ],
  room: [
    ["status", "Status and Severity Changes"],
    ["notes", "Notes on the Timeline"],
    ["alerts", "Alerts That Join"],
    ["people", "Who Is Paged"],
  ],
};

/** partsIn are the parts a bot can show: a tenant's sees servers only. */
export const partsIn = (kind: PostKind, tenant: boolean) =>
  tenant ? partNames[kind].filter(([id]) => id === "servers") : partNames[kind];

/** severityNames are the incidents that get a room, by the least serious. */
export const severityNames: [number, string][] = [
  [4, "Every Incident"],
  [3, "Critical, Major and Minor Incidents"],
  [2, "Critical and Major Incidents"],
  [1, "Critical Incidents Only"],
];

export const whenNames: [Exclude<PostSpec["when"], "">, string][] = [
  ["daily", "Every Day"],
  ["weekdays", "Weekdays"],
  ["weekly", "Once a Week"],
  ["shift", "When the On-Call Shift Changes"],
];

export const dayNames = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
];

export const newPost = (
  kind: PostKind,
  channel = "",
  tenant = false,
): PostSpec => ({
  kind,
  name: { board: "Status", report: "Morning Summary", room: "Incident Rooms" }[
    kind
  ],
  channel,
  enabled: true,
  every: kind === "board" ? 1 : 0,
  pin: kind === "board",
  when: kind === "report" ? "weekdays" : "",
  day: 1,
  time: kind === "report" ? "08:00" : "",
  parts: partsIn(kind, tenant)
    .map(([id]) => id)
    // Everyone in the channel would read who is woken up.
    .filter((id) => id !== "people"),
  own: false,
  severity: kind === "room" ? 2 : 0,
  summary: kind === "room",
  close: kind === "room",
  chosen: false,
  servers: [],
  monitors: [],
});

export const specOf = (p: PostSpec): PostSpec => ({
  kind: p.kind,
  name: p.name,
  channel: p.channel,
  enabled: p.enabled,
  every: p.every,
  pin: p.pin,
  when: p.when,
  day: p.day,
  time: p.time,
  parts: p.parts,
  own: p.own,
  severity: p.severity,
  summary: p.summary,
  close: p.close,
  chosen: p.chosen,
  servers: p.servers,
  monitors: p.monitors,
});

/** whenWords say when a post goes out. */
export function whenWords(p: PostSpec): string {
  if (p.kind === "board")
    return p.every === 1
      ? "Updates every minute"
      : `Updates every ${p.every} minutes`;
  if (p.kind === "room")
    return (
      severityNames.find(([n]) => n === p.severity)?.[1] ?? "Every Incident"
    );
  if (p.when === "shift") return "When the on-call shift changes";
  const day =
    p.when === "daily"
      ? "Every day"
      : p.when === "weekdays"
        ? "Weekdays"
        : `Every ${dayNames[p.day]}`;
  return `${day} at ${p.time}`;
}

/** postProblem is what still has to be filled in, or "". */
export function postProblem(p: PostSpec): string {
  if (!p.name.trim()) return "Give it a name.";
  if (!p.channel) return "Choose a channel.";
  if (p.kind === "report" && p.when !== "shift" && !p.time)
    return "Set a time.";
  if (p.parts.length === 0)
    return p.kind === "room"
      ? "Choose at least one thing to post."
      : "Choose at least one thing to show.";
  if (p.chosen && p.servers.length + p.monitors.length === 0)
    return "Choose at least one server or monitor.";
  return "";
}

export const noticeNames: [string, string][] = [
  ["approvals", "Approvals That Wait for You"],
  ["oncall", "Your On-Call Shift Starts or Ends"],
  ["runs", "Your Executions That Fail"],
  ["work", "Work Notices to You"],
];
