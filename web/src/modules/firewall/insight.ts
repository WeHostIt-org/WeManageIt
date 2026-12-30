// Pure helpers of the posture score, the investigation timeline, the
// standing of networks and countries, the Cloudflare audit and saved
// traffic views (docs/FIREWALL.md).
import type { Tone } from "../../components/workspace";
import { titleCase } from "../../lib/workspaces";
import { eventAction, sourceLabel } from "./model";

// ---- Posture ----

export type PostureReason = { kind: string; text: string; points: number };
export type ServerPosture = {
  environmentId: string;
  server: string;
  score: number;
  reasons: PostureReason[];
};
export type Posture = {
  score: number | null;
  unscored: number;
  servers: ServerPosture[];
};

export const scoreTone = (score: number): Tone =>
  score >= 85 ? "good" : score >= 60 ? "warn" : "bad";

/** worstReasons are the reasons that cost the most, over all Servers. */
export function worstReasons(p: Posture, limit = 5) {
  return p.servers
    .flatMap((s) =>
      s.reasons.map((r) => ({
        ...r,
        environmentId: s.environmentId,
        server: s.server,
      })),
    )
    .sort((a, b) => b.points - a.points || a.server.localeCompare(b.server))
    .slice(0, limit);
}

// ---- Timeline ----

export type LinkedCase = {
  number: number;
  title: string;
  severity: string;
  status: string;
  createdAt: string;
  updatedAt: string;
};
export type LinkedDetection = {
  id: number;
  rule: string;
  severity: string;
  environmentId?: string;
  server: string;
  count: number;
  open: boolean;
  falsePositive: boolean;
  lastAt: string;
};
export type LinkedFileChange = {
  id: number;
  environmentId: string;
  server: string;
  path: string;
  change: string;
  category: string;
  duringUpdate: boolean;
  detectedAt: string;
};

export type TimelineKind =
  "event" | "alert" | "detection" | "file" | "ban" | "change" | "case" | "note";

export type TimelineEntry = {
  at: string;
  kind: TimelineKind;
  title: string;
  detail?: string;
  environmentId?: string;
  server?: string;
  severity?: string;
  count: number;
  ref?: string;
  source?: string;
  action?: string;
};

export type TimelineView = {
  query: string;
  hours: number;
  entries: TimelineEntry[];
  more: boolean;
  before?: string;
};

/** timelineFilters are the filter buttons. Rule changes belong to Servers
 * and notes to addresses. */
export const timelineFilters: {
  id: string;
  label: string;
  kinds: TimelineKind[];
  only?: "address" | "server";
}[] = [
  { id: "", label: "Everything", kinds: [] },
  { id: "event", label: "Firewall", kinds: ["event"] },
  { id: "alert", label: "Intrusion Detection", kinds: ["alert"] },
  { id: "ban", label: "Bans", kinds: ["ban"] },
  { id: "detection", label: "Detections", kinds: ["detection"] },
  { id: "file", label: "Files", kinds: ["file"], only: "server" },
  { id: "change", label: "Rule Changes", kinds: ["change"], only: "server" },
  { id: "case", label: "Cases", kinds: ["case"] },
  { id: "note", label: "Notes", kinds: ["note"], only: "address" },
];

const refusals = ["block", "denied", "rate_limited", "challenge"];

/** timelineBadge is the entry's kind in a word or two. */
export function timelineBadge(e: TimelineEntry): { text: string; tone: Tone } {
  switch (e.kind) {
    case "event":
      return {
        text: titleCase(eventAction(e.action ?? "")),
        tone: refusals.includes(e.action ?? "")
          ? "bad"
          : e.action === "ban" || e.action === "auth_failed"
            ? "warn"
            : "neutral",
      };
    case "alert":
      return { text: "Alert", tone: severityTone(e.severity) };
    case "detection":
      return { text: "Detection", tone: severityTone(e.severity) };
    case "file":
      return { text: "File", tone: "warn" };
    case "ban":
      return {
        text: "Response",
        tone: e.action === "active" ? "bad" : "neutral",
      };
    case "change":
      return {
        text: "Rule Change",
        tone: e.action === "failed" ? "bad" : "neutral",
      };
    case "case":
      return { text: "Case", tone: "neutral" };
    case "note":
      return { text: "Note", tone: "neutral" };
  }
}

const severityTone = (s = ""): Tone =>
  s === "critical" || s === "high"
    ? "bad"
    : s === "medium"
      ? "warn"
      : "neutral";

const words = (s = "") => s.replace(/_/g, " ");

/** timelineText is what happened, and the line below it. */
export function timelineText(
  e: TimelineEntry,
  about: "address" | "server",
): { title: string; detail: string } {
  const n = e.count.toLocaleString();
  const where = about === "address" ? e.server : "";
  const join = (...parts: (string | undefined | false)[]) =>
    parts.filter(Boolean).join(", ");
  switch (e.kind) {
    case "event":
      return {
        title: join(
          `${n} ${e.count === 1 ? "event" : "events"} from ${sourceLabel(e.source ?? "")}`,
          about === "address"
            ? e.detail && `port ${e.detail}`
            : !!e.detail &&
                e.detail !== "0" &&
                `${e.detail} ${e.detail === "1" ? "address" : "addresses"}`,
        ),
        detail: join(e.title, where),
      };
    case "alert":
      return { title: e.title, detail: join(e.detail, where) };
    case "detection":
      return {
        title: e.title,
        detail: join(`${n} ${e.count === 1 ? "match" : "matches"}`, where),
      };
    case "file":
      return { title: e.title, detail: join(words(e.action), where) };
    case "ban":
      return {
        title: `${e.title}: ${e.detail ?? ""}`,
        detail: join(words(e.action), where),
      };
    case "change":
      return {
        title: `${e.source === "ids" ? "Intrusion detection" : "Firewall"}: ${e.title || "rules"}`,
        detail: join(words(e.action), e.detail && `by ${e.detail}`),
      };
    case "case":
      return { title: `${e.ref}: ${e.title}`, detail: join(words(e.action)) };
    case "note":
      return { title: e.title, detail: e.detail ?? "" };
  }
}

/** timelineLink opens the record behind an entry; "" when it has no page of
 * its own. */
export function timelineLink(e: TimelineEntry): string {
  switch (e.kind) {
    case "case":
      return `#Cases?case=${e.ref}`;
    case "detection":
      return "#Detections?tab=hits";
    case "file":
      return "#File Integrity";
    default:
      return "";
  }
}

/** mergeTimeline adds an older page. Entries that share the page's edge are
 * read twice and shown once. */
export function mergeTimeline(
  have: TimelineEntry[],
  older: TimelineEntry[],
): TimelineEntry[] {
  const key = (e: TimelineEntry) => JSON.stringify(e);
  const seen = new Set(have.map(key));
  return [...have, ...older.filter((e) => !seen.has(key(e)))];
}

/** byDay groups entries, newest first, under the day they fall on. */
export function byDay(
  list: TimelineEntry[],
  day: (at: number) => string,
): { day: string; entries: TimelineEntry[] }[] {
  const out: { day: string; entries: TimelineEntry[] }[] = [];
  for (const e of list) {
    const d = day(Date.parse(e.at));
    const last = out[out.length - 1];
    if (last?.day === d) last.entries.push(e);
    else out.push({ day: d, entries: [e] });
  }
  return out;
}

// ---- Networks and countries ----

export type GroupReputation = {
  name: string;
  label: string;
  addresses: number;
  bad: number;
  refused: number;
  bytes: number;
  feeds: string[];
  standing: string;
};
export type GroupsView = {
  hours: number;
  geoip: boolean;
  networks: GroupReputation[];
  countries: GroupReputation[];
  partial: boolean;
  generatedAt: string;
};

export function standingText(s: string): { text: string; tone: Tone } {
  switch (s) {
    case "listed":
      return { text: "Listed by a Feed", tone: "bad" };
    case "poor":
      return { text: "Poor", tone: "bad" };
    case "mixed":
      return { text: "Mixed", tone: "warn" };
    default:
      return { text: "Nothing Known", tone: "neutral" };
  }
}

/** groupName is "AS64500" or a country's name for "country:NL". */
export function groupName(name: string): string {
  if (!name.startsWith("country:")) return name;
  const code = name.slice(8);
  try {
    return new Intl.DisplayNames(["en"], { type: "region" }).of(code) ?? code;
  } catch {
    return code;
  }
}

// ---- Cloudflare audit ----

export type CloudflareBots = {
  message: string;
  automated: number;
  likelyAutomated: number;
  likelyHuman: number;
  verified: number;
  notScored: number;
  sources: { key: string; count: number }[];
};
export type CloudflareDNSAudit = {
  message: string;
  records: number;
  proxied: number;
  dnssec: string;
  more: boolean;
  findings: { kind: string; severity: string; name: string; text: string }[];
};

/** botRows are a zone's bot scores with their share in percent. */
export function botRows(b: CloudflareBots) {
  const rows = [
    { label: "Automated", value: b.automated },
    { label: "Likely Automated", value: b.likelyAutomated },
    { label: "Likely Human", value: b.likelyHuman },
    { label: "Known Good Bots", value: b.verified },
    { label: "Not Scored", value: b.notScored },
  ];
  const all = rows.reduce((n, r) => n + r.value, 0);
  return rows.map((r) => ({
    ...r,
    share: all ? Math.round((r.value / all) * 100) : 0,
  }));
}

// ---- Saved traffic views ----

export type TrafficQuery = {
  hours: number;
  server?: string;
  direction?: string;
  address?: string;
  port?: number;
  process?: string;
};
export type SavedTrafficView = {
  id: string;
  name: string;
  query: TrafficQuery;
  shared: boolean;
  owner: string;
  mine: boolean;
  createdAt: string;
};

/** sameQuery compares a view with what is on screen. */
export function sameQuery(a: TrafficQuery, b: TrafficQuery): boolean {
  const norm = (q: TrafficQuery) =>
    JSON.stringify([
      q.hours,
      q.server || "",
      q.direction || "",
      (q.address || "").trim(),
      q.port || 0,
      (q.process || "").trim(),
    ]);
  return norm(a) === norm(b);
}

// ---- Engine catalog ----

export type EngineInfo = {
  id: string;
  label: string;
  tier: number;
  available: boolean;
  capabilities: string[];
  freshness: string;
  reached: string;
};

/** capabilityText words what WeManageIt can do with an engine. */
export function capabilityText(caps: readonly string[]): string {
  const has = (c: string) => caps.includes(c);
  const out = [
    has("read_state") && "read rules",
    has("read_logs") && "read logs",
    has("stream") && "follow changes live",
    has("apply") &&
      (has("rollback") ? "change rules and put them back" : "change rules"),
    has("read_bans") && "read bans",
    has("ban") && has("unban") ? "ban and unban" : has("ban") && "ban",
  ].filter((x): x is string => !!x);
  if (!out.length) return has("detect") ? "Detect only" : "Nothing yet";
  const text = out.join(", ");
  return text[0].toUpperCase() + text.slice(1);
}

export function reachedText(reached: string): string {
  return (
    {
      server: "On a Server, by its agent",
      device: "As a device, over its API",
      logs: "By its log lines",
      module: "Through its own integration",
    }[reached] ?? "-"
  );
}
