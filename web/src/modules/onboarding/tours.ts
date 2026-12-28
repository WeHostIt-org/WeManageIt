// The tours (docs/ONBOARDING.md, "How to Write a Tour"). A tour is data: an
// id, a version and steps. A step points at a data-tour attribute, never at
// a class or an id, so restyling a page cannot break a tour; onboarding.test.tsx
// fails when a target no longer exists in the source.
//
// A step is left out when the person cannot see what it is about: its page
// is hidden by Sections or their role, its role is higher than theirs, or
// its target is not on the screen. Nothing in a tour grants or reveals.
import {
  observeSlugs,
  pageAreas,
  pageHash,
  type Page,
} from "../../lib/workspaces";

export type TourStep = {
  id: string;
  /** The data-tour value it points at, or several in order of preference
   * (the search box, else the menu it moves into on a phone). Without one
   * the step's card stands in the middle. */
  target?: string | readonly string[];
  /** The page to open for this step. It is also what the person must be
   * allowed to see. */
  page?: Page;
  title: string;
  /** Plain words with **bold**, `code` and [links](#page) to pages here. */
  text: string;
  placement?: "top" | "bottom" | "left" | "right";
  /** The lowest role it is for. */
  role?: "operator" | "admin";
  /** The module it needs (docs/EDITIONS.md). */
  module?: string;
};
export type Tour = {
  /** Lowercase, as Core stores it: core, pages, or page:<page>. */
  id: string;
  /** Raise it when the steps change enough to offer the tour again. */
  version: number;
  title: string;
  /** What the banner on the page says the tour shows. */
  about: string;
  minutes: number;
  /** The page a page tour belongs to. */
  page?: Page;
  /** The name of what it is offered on, when that is not a page of Core. */
  place?: string;
  /** Who a tour that is not Core's own is from, said on every card. */
  from?: string;
  /** Which links its text may have; without it, any in the app. */
  links?: (hash: string) => boolean;
  steps: TourStep[];
  /** The same words in other languages, by language and then step id. A
   * language or step that is missing shows in English. */
  translations?: Record<string, TourWords>;
};
export type TourWords = {
  title?: string;
  about?: string;
  steps?: Record<string, { title: string; text: string }>;
};

export const minutesText = (t: Tour) => `${t.minutes} min`;

// The main tour's example page follows what the person said they want to do
// first; the first one they may open is used.
const examples: Record<string, { page: Page; text: string }> = {
  monitor: {
    page: "Monitors",
    text: "Monitors check a website, port or service on a schedule. Each row shows its state and recent history.",
  },
  containers: {
    page: "Containers",
    text: "Every container on every server, in one list. Open one for its logs, usage and settings.",
  },
  backup: {
    page: "Backups",
    text: "Policies say what to back up and when. Each one shows its last run, and lets you test a restore.",
  },
  automate: {
    page: "Flows",
    text: "A Flow runs steps in order, on a schedule or when something happens. Every run keeps its output.",
  },
  secure: {
    page: "Vulnerabilities",
    text: "Known problems in your images and servers, the worst first, with the version that fixes each.",
  },
};
const fallbackExamples: { page: Page; text: string }[] = [
  {
    page: "Overview",
    text: "Overview sums up what needs you: problems first, then your servers and what changed.",
  },
  examples.monitor,
  examples.backup,
  examples.secure,
];

/** The main tour, for what the person wants to do and the pages they have. */
export function coreTour(
  chosen: readonly string[],
  shown: (page: Page) => boolean,
): Tour {
  const example = [
    ...chosen.flatMap((g) => (examples[g] ? [examples[g]] : [])),
    ...fallbackExamples,
  ].find((e) => shown(e.page));
  return {
    id: "core",
    version: 1,
    title: "Tour of the App",
    about: "The menus, search, alerts and help.",
    minutes: 2,
    steps: [
      {
        id: "workspaces",
        target: ["workspaces", "menu"],
        title: "Everything has a workspace",
        text: "Choose a workspace here, such as Infrastructure or Notifications. The sidebar then lists its pages.",
        placement: "bottom",
      },
      {
        id: "search",
        target: "search",
        title: "Find anything from here",
        text: "Search covers servers, stacks, pages and commands you are allowed to see. Press `Ctrl K` from any page to open it.",
        placement: "bottom",
      },
      {
        id: "quick-access",
        // A narrow bar keeps it in More, or in the account menu.
        target: ["quick-access", "more", "account"],
        title: "Keep your pages close",
        text: "Select the star beside a page's title and the page is listed in Quick Access.",
        placement: "bottom",
      },
      {
        id: "notifications",
        target: "notifications",
        title: "Notifications and open incidents",
        text: "Needs You lists approvals and open incidents that wait for you. Notifications has your alerts and messages. Choose which ones you get, and where else they go, in [My Notifications](#My%20notifications).",
        placement: "bottom",
      },
      {
        id: "help",
        target: ["help", "more", "account"],
        title: "Help is on every page",
        text: "Tours, the welcome page and the documentation are here. Turn on **Help Hints** to see explanations beside what they explain.",
        placement: "bottom",
      },
      {
        id: "account",
        target: "account",
        title: "Your account",
        text: "Your password, two-factor sign-in, theme and spacing. Your choices are yours alone.",
        placement: "bottom",
      },
      ...(example
        ? [
            {
              id: "example",
              target: "page-title",
              page: example.page,
              title: "A page at work",
              text: example.text,
              placement: "bottom" as const,
            },
          ]
        : []),
      {
        id: "deeper",
        title: "Going deeper",
        text: "The larger pages have short tours of their own, under Help. Play this one again any time from there.",
      },
    ],
  };
}

/** The main pages one after the other, with a sentence about each. The banner
 * of the demo and of the sample data starts it, as do search, Settings and
 * /tour/pages (docs/ONBOARDING.md, "The Main Pages"). */
export const pagesTour: Tour = {
  id: "pages",
  version: 1,
  title: "Tour of the Main Pages",
  about: "what each of the main pages is for.",
  minutes: 2,
  steps: (
    [
      [
        "overview",
        "Overview",
        "Start Here",
        "The Overview shows what needs you first: open alerts, approvals and servers with a problem.",
      ],
      [
        "servers",
        "Servers",
        "Your Servers",
        "Each server runs an agent that connects out to WeManageIt. Open one for its usage, containers, logs and updates.",
      ],
      [
        "stacks",
        "Compose stacks",
        "Stacks",
        "A Stack is a Compose file with its containers. Edit it here or keep it in Git, and deploy it with a review first.",
      ],
      [
        "monitors",
        "Monitors",
        "Monitors",
        "Monitors check your sites and services from here and from your servers. Status pages show the results to others.",
      ],
      [
        "explore",
        "Explore",
        "Metrics and Logs",
        "Search logs, draw metrics and set alert rules. The agents send the data without extra software.",
      ],
      [
        "backups",
        "Backups",
        "Backups",
        "Policies say what to back up, when, and where to. A restore test shows that a backup really works.",
      ],
      [
        "automation",
        "Actions",
        "Automation",
        "Actions run your scripts, and Flows join them into steps with approvals. Both can run on a schedule.",
      ],
      [
        "alerts",
        "Alerts",
        "Alerts",
        "Everything that goes wrong arrives here. Choose who hears about it, and how, in the notification routes.",
      ],
    ] satisfies [string, Page, string, string][]
  ).map(([id, page, title, text]) => ({
    id,
    page,
    target: "page-title",
    title,
    text,
    placement: "bottom",
  })),
};

/** The tours of single pages, offered on the page and under Help. */
export const pageTours: Tour[] = [
  {
    id: "page:flows",
    version: 1,
    page: "Flows",
    title: "Tour of Flows",
    about: "the list, the editor and what starts a Flow.",
    minutes: 1,
    steps: [
      {
        id: "list",
        target: "flows-list",
        title: "Your Flows",
        text: "Each card shows how the last run ended. Open one to see its steps, runs and earlier versions.",
        placement: "right",
      },
      {
        id: "new",
        target: "flows-new",
        title: "Make one, or start from a template",
        text: "A **Builder Flow** is drawn on a canvas. The arrow beside the button has templates, a simpler outline and import.",
        placement: "bottom",
      },
      {
        id: "triggers",
        title: "What starts a Flow",
        text: "You can run one by hand, on a schedule, from a webhook, or when something happens here. A trigger is part of the Flow, so it is saved and versioned with it.",
      },
    ],
  },
  {
    id: "page:firewall",
    version: 1,
    page: "Firewall",
    title: "Tour of Firewall",
    about: "the servers' firewalls, blocks and rule sets.",
    minutes: 1,
    steps: [
      {
        id: "title",
        target: "page-title",
        title: "Every server's firewall in one place",
        text: "Overview reads each server's own firewall. A server that cannot be read says why, in its row.",
        placement: "bottom",
      },
      {
        id: "tabs",
        target: "page-tabs",
        title: "Blocks, Rules and Exposure",
        text: "**Blocks** lists refused addresses. **Rules** shows what a server allows. **Exposure** shows what can be reached from outside.",
        placement: "bottom",
      },
      {
        id: "rulesets",
        target: "page-tabs",
        role: "admin",
        title: "Changing rules safely",
        text: "**Rule Sets** writes to this app's own firewall table only. You see the difference before it is applied.",
        placement: "bottom",
      },
    ],
  },
  {
    id: "page:explore",
    version: 1,
    page: "Explore",
    title: "Tour of Explore",
    about: "how to ask for metrics, logs and traces.",
    minutes: 1,
    steps: [
      {
        id: "queries",
        target: "explore-queries",
        title: "Ask a question",
        text: "Choose a data source, write a query and run it. The result is drawn to suit it: a graph, log lines, traces or a table.",
        placement: "top",
      },
      {
        id: "live",
        target: "explore-live",
        title: "Keep it up to date",
        text: "Choose how often the queries run again. The time range beside it applies to every query on the page.",
        placement: "bottom",
      },
      {
        id: "history",
        target: "explore-history",
        title: "Find a query again",
        text: "Query History keeps what you ran. The page's address holds the queries too, so you can pass on a link.",
        placement: "bottom",
      },
    ],
  },
  {
    id: "page:backups",
    version: 1,
    page: "Backups",
    title: "Tour of Backups",
    about: "policies, snapshots and restoring.",
    minutes: 1,
    steps: [
      {
        id: "title",
        target: "page-title",
        title: "Is everything protected?",
        text: "Overview puts failed and late backups first, then how fresh each copy is.",
        placement: "bottom",
      },
      {
        id: "policies",
        target: "page-tabs",
        module: "backuppolicies",
        title: "Where, what and when",
        text: "Add a place to save to under **Repositories**. A policy under **Policies** then says what is saved, and how often.",
        placement: "bottom",
      },
      {
        id: "restore",
        target: "page-tabs",
        module: "backuppolicies",
        title: "Getting things back",
        text: "**Snapshots** restores files, and **Recovery** brings back whole containers and machines. **Coverage** lists what no policy saves.",
        placement: "bottom",
      },
    ],
  },
  {
    id: "page:vulnerabilities",
    version: 1,
    page: "Vulnerabilities",
    title: "Tour of Vulnerabilities",
    about: "what to fix first, and how to track it.",
    minutes: 1,
    steps: [
      {
        id: "scan",
        target: "vulnerabilities-scan",
        role: "admin",
        title: "Start with a scan",
        text: "A scan lists the packages in a server's images and matches them against known problems.",
        placement: "bottom",
      },
      {
        id: "summary",
        target: "vulnerabilities-summary",
        title: "The most urgent first",
        text: "Findings are grouped by how soon to act. That depends on whether a problem is being used in attacks and how exposed the server is, not only on its severity.",
        placement: "bottom",
      },
      {
        id: "tabs",
        target: "vulnerabilities-tabs",
        title: "From finding to fixed",
        text: "**Remediation** plans the updates. **Exceptions** records what you accept, and until when. **Coverage** shows what was never scanned.",
        placement: "bottom",
      },
    ],
  },
];

/** The main tour inside a tenant, for the tabs this member has. */
export function tenantTour(tabs: readonly string[]): Tour {
  return {
    id: "core",
    version: 1,
    title: "Tour of the Tenant",
    about: "the tabs, your account and where to ask for help.",
    minutes: 1,
    steps: [
      {
        id: "tabs",
        target: "page-tabs",
        title: "Everything is in these tabs",
        text: "Each tab is one part of the tenant. You see the ones your role and your tenant's settings give you.",
        placement: "bottom",
      },
      ...(tabs.includes("notifications")
        ? [
            {
              id: "notifications",
              target: "page-tabs",
              title: "Notifications about this tenant",
              text: "**Notifications** says where alerts about this tenant go.",
              placement: "bottom" as const,
            },
          ]
        : []),
      ...(tabs.includes("account")
        ? [
            {
              id: "account",
              target: "page-tabs",
              title: "Keep your account safe",
              text: "**Your Account** has your password and two-factor sign-in.",
              placement: "bottom" as const,
            },
          ]
        : []),
      {
        id: "again",
        title: "That's all",
        text: "Play this again any time from the **Welcome** tab.",
      },
    ],
  };
}

/** Whether a plugin's tour may link to a place: the plugin's own page and
 * its tabs, or a page of the app by its bare link. Nothing after the page's
 * name, so following it only opens the page. */
export function pluginLink(id: string, hash: string): boolean {
  const own = "#plugin/" + id;
  if (hash === own) return true;
  if (hash.startsWith(own + "/"))
    return /^[a-z0-9][a-z0-9-]{0,39}$/.test(hash.slice(own.length + 1));
  if (hash === pageHash("Settings")) return true;
  if (hash.startsWith("#observe/"))
    return Object.hasOwn(observeSlugs, hash.slice("#observe/".length));
  try {
    return Object.hasOwn(pageAreas, decodeURIComponent(hash.slice(1)));
  } catch {
    return false;
  }
}

const pluginPrefix = "plugin:";
export const fromPlugin = (tourId: string) => tourId.startsWith(pluginPrefix);

/** The tour a link names, #Welcome?tour=<id>, or null. */
export function linkedTour(hash: string): string | null {
  const [page, query] = hash.split("?");
  return page === pageHash("Welcome")
    ? new URLSearchParams(query ?? "").get("tour") || null
    : null;
}

/** The tour a plugin's manifest has for its page (plugin API 21). Core
 * checked it when the plugin was installed; its text is drawn by the same
 * parser as every tour's, so it cannot carry markup, and every card says
 * which plugin it is from: name is the installed plugin's, as Core lists
 * it. It has no page to open: it is offered only while the plugin's page
 * is, and no link starts it. */
export function pluginTour(
  id: string,
  name: string,
  page:
    | {
        title: string;
        tour?: {
          version: number;
          steps: { target?: string; title: string; text: string }[];
        } | null;
      }
    | null
    | undefined,
): Tour | undefined {
  if (!page?.tour?.steps.length) return undefined;
  return {
    id: pluginPrefix + id.toLowerCase(),
    from: "From Plugin " + name,
    links: (hash) => pluginLink(id, hash),
    version: page.tour.version,
    title: "Tour Of " + page.title,
    about: "what is on this page.",
    minutes: 1,
    place: page.title,
    steps: page.tour.steps.map((s, i) => ({
      id: String(i + 1),
      ...(s.target === "page-title" || s.target === "page-tabs"
        ? { target: s.target }
        : {}),
      title: s.title,
      text: s.text,
      placement: "bottom" as const,
    })),
  };
}

export type TourContext = {
  role: string;
  shown: (page: Page) => boolean;
  serves: (module: string) => boolean;
};
const ranks: Record<string, number> = { viewer: 1, operator: 2, admin: 3 };

/** The steps this person gets, before looking at the screen. */
export function stepsFor(tour: Tour, c: TourContext): TourStep[] {
  if (tour.page && !c.shown(tour.page)) return [];
  return tour.steps.filter(
    (s) =>
      (!s.role || (ranks[c.role] ?? 0) >= ranks[s.role]) &&
      (!s.page || c.shown(s.page)) &&
      (!s.module || c.serves(s.module)),
  );
}

export const targetsOf = (s: TourStep): readonly string[] =>
  s.target === undefined
    ? []
    : typeof s.target === "string"
      ? [s.target]
      : s.target;

/** The tour's words in the first language asked for that it has. */
export function translated(tour: Tour, languages: readonly string[]): Tour {
  const words = languages
    .flatMap((l) => [l, l.split("-")[0]])
    .map((l) => (l === "en" ? {} : tour.translations?.[l]))
    .find((w) => w !== undefined);
  if (!words) return tour;
  return {
    ...tour,
    title: words.title ?? tour.title,
    about: words.about ?? tour.about,
    steps: tour.steps.map((s) => ({ ...s, ...words.steps?.[s.id] })),
  };
}

/** The tour a link or button names: core, pages, page:flows, or just flows. */
export function findTour(
  id: string,
  core: () => Tour,
  extra: readonly Tour[] = [],
): Tour | undefined {
  if (id === "core") return core();
  return [pagesTour, ...pageTours, ...extra].find(
    (t) => t.id === id || t.id === "page:" + id,
  );
}

/** Whether a page's tour is still to be offered: not finished, skipped or
 * put away in this version. */
export const offered = (
  tour: Tour,
  records: Record<string, { version: number }>,
) => (records[tour.id]?.version ?? 0) < tour.version;
