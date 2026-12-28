// The words and links of the setup checklist and the quick start cards.
// Which items a person has, and whether each is done, comes from Core
// (internal/onboarding/checklist.go); this file only says what they are
// called and where they lead. onboarding.test.tsx keeps the two in step.
import { settingsHash } from "../../lib/settings-catalog";
import { helpLink } from "../../lib/help-docs";
import { pageAreas, pageHash, type Page } from "../../lib/workspaces";
import type { ChecklistItem, NewsEntry } from "./model";

export type ItemText = {
  title: string;
  /** The page it opens: an item whose page a person cannot see is left out. */
  page: Page;
  /** Its link when it is more than the page. */
  hash?: string;
  goals: readonly string[];
};

export const itemTexts: Record<string, ItemText> = {
  server: {
    title: "Add an Environment",
    page: "Environments",
    goals: ["monitor", "containers", "secure"],
  },
  monitor: { title: "Add a Monitor", page: "Monitors", goals: ["monitor"] },
  channel: {
    title: "Set Up a Notification Channel",
    page: "Channels",
    goals: ["monitor", "automate"],
  },
  notifications: {
    title: "Choose How You Get Notifications",
    page: "My notifications",
    goals: ["monitor"],
  },
  "two-factor": {
    title: "Turn On Two-Factor Sign-In",
    page: "Security",
    hash: settingsHash("account", "sign-in"),
    goals: ["secure"],
  },
  backup: { title: "Turn On Backups", page: "Backups", goals: ["backup"] },
  invite: {
    title: "Invite Teammates",
    page: "Identity & access",
    hash: pageHash("Identity & access") + "?tab=invitations",
    goals: [],
  },
  git: {
    title: "Connect Git",
    page: "Git repositories",
    goals: ["containers", "automate"],
  },
  sections: {
    title: "Choose the Sections You Use",
    page: "Settings",
    hash: settingsHash("account", "sections"),
    goals: ["explore"],
  },
};

export type Step = {
  key: string;
  title: string;
  state: ChecklistItem["state"];
  detected: boolean;
  hash: string;
};

/** The steps to show: Core's items with their words, without those whose
 * page the person cannot open, their goals first. */
export function stepsOf(
  items: readonly ChecklistItem[],
  chosen: readonly string[],
  shown: (page: Page) => boolean,
): Step[] {
  const known = items.flatMap((i) => {
    const text = itemTexts[i.key];
    return text && shown(text.page) ? [{ i, text }] : [];
  });
  const wanted = (x: (typeof known)[number]) =>
    x.text.goals.some((g) => chosen.includes(g));
  return [...known.filter(wanted), ...known.filter((x) => !wanted(x))].map(
    ({ i, text }) => ({
      key: i.key,
      title: text.title,
      state: i.state,
      detected: i.detected,
      hash: text.hash ?? pageHash(text.page),
    }),
  );
}

/** How far a list is, from what it shows. */
export function progressOf(steps: readonly { state: string }[]) {
  return {
    finished: steps.filter((s) => s.state !== "open").length,
    total: steps.length,
  };
}

export type QuickCard = {
  id: string;
  title: string;
  text: string;
  page: Page;
  hash?: string;
  /** The lowest role the page lets do it. */
  role: "operator" | "admin";
  goals: readonly string[];
};

export const quickCards: QuickCard[] = [
  {
    id: "server",
    title: "Add Your First Server",
    text: "Get a command that installs the agent. The agent connects out to this server.",
    page: "Environments",
    role: "admin",
    goals: ["monitor", "containers", "secure"],
  },
  {
    id: "monitor",
    title: "Add a Monitor",
    text: "Check a website, port or service, and hear when it goes down.",
    page: "Monitors",
    role: "operator",
    goals: ["monitor"],
  },
  {
    id: "channel",
    title: "Set Up Notifications",
    text: "Send alerts to chat, email or a webhook.",
    page: "Channels",
    role: "admin",
    goals: ["monitor", "automate"],
  },
  {
    id: "invite",
    title: "Invite Teammates",
    text: "Give each person their own account and role.",
    page: "Identity & access",
    hash: pageHash("Identity & access") + "?tab=invitations",
    role: "admin",
    goals: [],
  },
  {
    id: "git",
    title: "Connect Git",
    text: "Deploy stacks and scripts from your repositories.",
    page: "Git repositories",
    role: "admin",
    goals: ["containers", "automate"],
  },
  {
    id: "app",
    title: "Install an App",
    text: "Start one from the ready-made templates.",
    page: "App templates",
    role: "admin",
    goals: ["containers", "explore"],
  },
];

export type RoleCard = {
  title: string;
  text: string;
  page?: Page;
  link: string;
  href?: string;
};

/** What the role can do, by the first page of each kind it is offered. */
export function roleCards(
  role: string,
  shown: (page: Page) => boolean,
): RoleCard[] {
  const operator = role === "operator";
  const cards: RoleCard[] = [
    {
      title: "See What Is Running",
      text: "Your environments and their containers, how busy they are and what changed.",
      page: "Environments",
      link: "Open Environments",
    },
    {
      title: "Act on Alerts",
      text: operator
        ? "See what needs attention, acknowledge it and follow it up."
        : "See what needs attention and since when.",
      page: "Alerts",
      link: "Open Alerts",
    },
    {
      title: "Follow Services",
      text: operator
        ? "Add monitors and see which services are up."
        : "See which services are up and their history.",
      page: "Monitors",
      link: "Open Monitors",
    },
  ];
  return [
    ...cards.filter((c) => shown(c.page!)),
    {
      title: "Ask for More Access",
      text: "Some actions need an approval, or a right your administrator gives.",
      link: "How Approvals Work",
      href: helpLink("approvals"),
    },
  ];
}

export const isPage = (p: string): p is Page =>
  p === "Settings" || Object.hasOwn(pageAreas, p);

/** The entries this person can use: one about a page they are not offered
 * is left out. */
export const newsFor = (
  entries: readonly NewsEntry[],
  shown: (page: Page) => boolean,
) => entries.filter((e) => !e.page || (isPage(e.page) && shown(e.page)));
