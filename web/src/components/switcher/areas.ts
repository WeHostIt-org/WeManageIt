// The workspaces as the switcher shows them: in groups by what a person
// comes to do, each with one line about it, and which switcher a person uses.
import {
  areaIds,
  areaTitle,
  workspaceAreas,
  type WorkspaceArea,
} from "../../lib/workspaces";
import type { LucideIcon } from "lucide-react";
import type { SectionView } from "../../lib/sections";

/** A plugin's page that is a workspace area of its own (plugin API 25), for
 * the switcher and its classic menu. It cannot be pinned. */
export type PluginArea = {
  id: string;
  title: string;
  line: string;
  Icon: LucideIcon;
  here: boolean;
  open: () => void;
};

export type AreaGroup = {
  title: string;
  about: string;
  areas: WorkspaceArea[];
};

export const areaGroups: AreaGroup[] = [
  {
    title: "Start Here",
    about: "Your home base",
    areas: ["Dashboard", "Overview"],
  },
  {
    title: "Run",
    about: "Build it and keep it running",
    areas: [
      "Infrastructure",
      "Automation",
      "Infrastructure as code",
      "Remote access",
    ],
  },
  {
    title: "Protect",
    about: "Keep it safe and recoverable",
    areas: ["Backup & recovery", "Security & access"],
  },
  {
    title: "Watch",
    about: "Know what is happening",
    areas: ["Observe", "Status", "Incidents", "Notifications"],
  },
  {
    title: "Publish",
    about: "Share things with people",
    areas: ["Websites", "Web views", "File sharing", "Advertising"],
  },
  {
    title: "Team",
    about: "Plan, write and ask",
    areas: ["Work", "Business", "Docs", "Artificial intelligence"],
  },
  {
    title: "Connect",
    about: "Plug in other tools",
    areas: ["Integrations"],
  },
];

// Keyed by area, so a new area fails the type check until it has a line.
export const areaLines: Record<WorkspaceArea, string> = {
  Dashboard: "Your own widgets and shortcuts",
  Overview: "The health of everything at a glance",
  Infrastructure: "Servers, stacks, containers and clusters",
  Automation: "Actions, Flows, Schedules and scripts",
  "Infrastructure as code": "Plans and applies from your repositories",
  "Remote access": "Terminals, desktops and tunnels",
  "Backup & recovery": "Backups, restores and recovery plans",
  "Security & access": "Posture, people, secrets and firewalls",
  Observe: "Metrics, logs, traces and SLOs",
  Status: "Uptime monitors and status pages",
  Incidents: "Open incidents, on-call and timelines",
  Notifications: "Channels, routes and delivery history",
  Websites: "Edit and publish your sites",
  "Web views": "Other tools, embedded in one place",
  "File sharing": "Shared folders and transfer links",
  Work: "Projects, boards, sprints and requests",
  Business: "Customers, contacts and your own people",
  Advertising: "Ads, campaigns and spend at every network",
  Docs: "Your team's pages, runbooks and how-tos",
  "Artificial intelligence": "Assistants, providers and the AI policy",
  Integrations: "Plugins, add-ons and the Marketplace",
};

/** shownGroups are the groups with the workspaces this person can open,
 * their pinned ones first. A pinned workspace stays in its own group too. */
export function shownGroups(
  available: readonly WorkspaceArea[],
  pinned: readonly string[] = [],
): AreaGroup[] {
  const pins = pinned.flatMap((id) => {
    const a = available.find((x) => areaIds[x] === id);
    return a ? [a] : [];
  });
  return [
    { title: "Pinned", about: "Yours, kept at the top", areas: pins },
    ...areaGroups.map((g) => ({
      ...g,
      areas: g.areas.filter((a) => available.includes(a)),
    })),
  ].filter((g) => g.areas.length > 0);
}

/** columnsFor is how many tiles of a group go in a row where `room` fit:
 * as many as possible without leaving one alone on the last row. Where that
 * cannot be, the last one takes the whole row. */
export function columnsFor(tiles: number, room: number) {
  for (let c = Math.min(tiles, room); c > 1; c--) if (tiles % c !== 1) return c;
  return Math.max(1, Math.min(tiles, room));
}

/** togglePin pins or unpins a workspace. Pins of workspaces the person
 * cannot see at the moment are kept. */
export function togglePin(pinned: readonly string[], area: WorkspaceArea) {
  const id = areaIds[area];
  return pinned.includes(id) ? pinned.filter((p) => p !== id) : [...pinned, id];
}

/** matchAreas are the workspaces a search finds, by name first, then by
 * group or description. */
export function matchAreas(
  term: string,
  available: readonly WorkspaceArea[],
): WorkspaceArea[] {
  const words = term.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return [];
  const all = (text: string) =>
    words.every((w) => text.toLowerCase().includes(w));
  const listed = workspaceAreas.filter((a) => available.includes(a));
  const byName = listed.filter((a) => all(areaTitle(a)));
  const groupOf = (a: WorkspaceArea) =>
    areaGroups.find((g) => g.areas.includes(a))?.title ?? "";
  return [
    ...byName,
    ...listed.filter(
      (a) =>
        !byName.includes(a) &&
        all([areaTitle(a), groupOf(a), areaLines[a]].join(" ")),
    ),
  ];
}

/** new: the new header and switcher. menu: the new header with the classic
 * workspace menu. classic: the header and menu from before. */
export const switcherChoices = ["new", "menu", "classic"] as const;
export type SwitcherChoice = (typeof switcherChoices)[number];
export const switcherNames: Record<SwitcherChoice, string> = {
  new: "New",
  menu: "New Header, Classic Menu",
  classic: "Classic",
};
/** switcherOf is the switcher a person uses: their own choice, else the
 * instance's, else the new one. */
export function switcherOf(
  view: Pick<SectionView, "switcher" | "switcherDefault">,
): SwitcherChoice {
  const known = (v?: string) => switcherChoices.find((c) => c === v);
  return known(view.switcher) ?? known(view.switcherDefault) ?? "new";
}

export type Box = { left: number; top: number; width: number; height: number };
/** nextStop is where an arrow key goes from one tile to another: left and
 * right follow the reading order, up and down go to the nearest tile in the
 * next row. -1 is the search box, above the first row. */
export function nextStop(boxes: Box[], from: number, key: string): number {
  const last = boxes.length - 1;
  if (key === "Home") return 0;
  if (key === "End") return last;
  if (from < 0) return key === "ArrowUp" ? last : 0;
  if (key === "ArrowRight") return Math.min(from + 1, last);
  if (key === "ArrowLeft") return from - 1;
  const at = boxes[from],
    middle = (b: Box) => b.left + b.width / 2,
    down = key === "ArrowDown";
  // The rows on that side; the nearest row's top decides which tiles count.
  const beyond = boxes
    .map((b, i) => ({ b, i }))
    .filter(({ b }) =>
      down ? b.top >= at.top + at.height - 1 : b.top + b.height <= at.top + 1,
    );
  if (!beyond.length) return down ? from : -1;
  const row = down
    ? Math.min(...beyond.map(({ b }) => b.top))
    : Math.max(...beyond.map(({ b }) => b.top));
  return beyond
    .filter(({ b }) => Math.abs(b.top - row) < 2)
    .reduce((best, x) =>
      Math.abs(middle(x.b) - middle(at)) < Math.abs(middle(best.b) - middle(at))
        ? x
        : best,
    ).i;
}
