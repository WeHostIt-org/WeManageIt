// What the Start page's API answers (internal/modules/startpage,
// docs/START-PAGE.md), and the rules both the page and its editor share.
import type { Tone } from "../../components/workspace";
import { wikiHash } from "../../lib/wiki";
import { openable } from "../appcatalog/types";
import type { CalendarEvent } from "./month";

export type Tile = {
  id: string;
  title: string;
  url: string;
  note: string;
  icon: string;
  monitorId: string;
};
export type Group = { name: string; tiles: Tile[] };
export type WidgetKind =
  | "announcement"
  | "services"
  | "alerts"
  | "changes"
  | "calendar"
  | "gauges"
  | "backups"
  | "news";
export type Widget = { kind: WidgetKind; title: string; text: string };
export type Definition = {
  density: "comfortable" | "compact";
  auto: boolean;
  groups: Group[];
  widgets: Widget[];
};
export type Summary = {
  id: string;
  name: string;
  shared: boolean;
  canEdit: boolean;
  tiles: number;
  version: number;
};
export type Overview = { pages: Summary[]; ownPages: boolean };
export type StartPage = {
  id: string;
  name: string;
  shared: boolean;
  everyone: boolean;
  users: string[];
  groups: string[];
  position: number;
  version: number;
  canEdit: boolean;
  updatedBy: string;
  updatedAt: string;
  definition: Definition;
};
export type TileStatus = {
  state: string;
  latencyMs: number | null;
  since: string | null;
};
export type WidgetView = {
  kind: WidgetKind;
  title: string;
  state: string;
  tone: Tone;
  summary: string;
  items: { label: string; detail: string; tone: Tone; at: string | null }[];
  /** servers is filled for gauges, events for the calendar. */
  servers: ServerMeters[];
  events: CalendarEvent[];
};
export type ServerMeters = {
  name: string;
  meters: {
    label: string;
    value: number;
    warning: number;
    critical: number;
  }[];
};
export type Live = {
  version: number;
  statuses: Record<string, TileStatus>;
  auto: Tile[];
  widgets: WidgetView[];
  at: string;
};
export type Found = {
  title: string;
  url: string;
  icon: string;
  kind: "app" | "container" | "webview" | "monitor";
  where: string;
  monitorId: string;
};
export type WallLink = {
  id: string;
  name: string;
  url?: string;
  addresses: boolean;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
  seenAt: string | null;
};
export type LinkCheck = {
  tileId: string;
  title: string;
  url: string;
  state: "ok" | "failed" | "skipped";
  detail: string;
};

export const emptyDefinition = (): Definition => ({
  density: "comfortable",
  auto: false,
  groups: [{ name: "", tiles: [] }],
  widgets: [],
});

const words: Record<string, [Tone, string]> = {
  up: ["good", "Up"],
  degraded: ["warn", "Checking Again"],
  down: ["bad", "Down"],
  maintenance: ["neutral", "Maintenance"],
};
/** statusWords is a tile's state in words, never by colour alone. */
export const statusWords = (state: string): [Tone, string] =>
  words[state] ?? ["unknown", "Not Known"];

export const widgetTitles: Record<WidgetKind, string> = {
  announcement: "Announcement",
  services: "Services",
  alerts: "Open Alerts",
  changes: "Upcoming Changes",
  calendar: "Calendar",
  gauges: "Server Load",
  backups: "Backups",
  news: "What's New",
};
/** widgetPages are the pages the widgets lead to. */
export const widgetPages: Partial<Record<WidgetKind, string>> = {
  services: "#Monitors",
  alerts: "#Alerts",
  changes: "#Change%20calendar",
  calendar: "#Change%20calendar",
  gauges: "#Monitoring",
  backups: "#Backup%20policies",
  news: wikiHash("changelog"),
};

/** target is where a tile leads: a web address opens in a new tab, a page
 * of WeManageIt in this one, and anything else not at all. */
export function target(
  url: string,
): { href: string; outside: boolean } | undefined {
  if (/^#\/?[A-Za-z0-9][A-Za-z0-9 _/?=&%.,:+-]*$/.test(url))
    return { href: url, outside: false };
  const href = openable(url);
  return href ? { href, outside: true } : undefined;
}

/** matches says whether a tile answers a search. */
export const matches = (t: Tile, text: string) =>
  `${t.title} ${t.note}`.toLowerCase().includes(text.trim().toLowerCase());

/** move puts the item at from where the item at to is. */
export function move<T>(list: T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= list.length) return list;
  const out = [...list];
  const [x] = out.splice(from, 1);
  out.splice(Math.min(to, out.length), 0, x);
  return out;
}

/** moveTile takes a tile to a place in a group, which may be another. */
export function moveTile(
  groups: Group[],
  id: string,
  group: number,
  at: number,
): Group[] {
  const tile = groups.flatMap((g) => g.tiles).find((t) => t.id === id);
  if (!tile || !groups[group]) return groups;
  return groups.map((g, i) => {
    const tiles = g.tiles.filter((t) => t.id !== id);
    if (i === group)
      tiles.splice(Math.max(0, Math.min(at, tiles.length)), 0, tile);
    return { ...g, tiles };
  });
}

/** hostOf is what a tile's address shows as. */
export function hostOf(url: string) {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}
