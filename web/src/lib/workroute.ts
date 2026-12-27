// The links of a Work project (docs/WORK.md): #work-project/<KEY>/<tab>,
// with the tab's own state after "?". Each tab is a page, so Sections, page
// widths and help name it; the sidebar lists only the project itself.
import type { Page } from "./workspaces";

/** The app says with this event that it changed the address itself, which
 * the browser fires nothing for. */
export const routeEvent = "wmi-route";

export type WorkTab =
  | "summary"
  | "timeline"
  | "backlog"
  | "board"
  | "list"
  | "calendar"
  | "forms"
  | "development"
  | "reports"
  | "queues"
  | "settings";

/** The tabs of a project, in order. */
export const workTabs: readonly {
  id: WorkTab;
  label: string;
  page: Page;
}[] = [
  { id: "summary", label: "Summary", page: "Work summary" },
  { id: "timeline", label: "Timeline", page: "Work timeline" },
  { id: "backlog", label: "Backlog", page: "Backlog" },
  { id: "board", label: "Board", page: "Work boards" },
  { id: "list", label: "List", page: "Issues" },
  { id: "calendar", label: "Calendar", page: "Work calendar" },
  { id: "forms", label: "Forms", page: "Work forms" },
  { id: "development", label: "Development", page: "Work development" },
  { id: "reports", label: "Reports", page: "Work reports" },
  { id: "queues", label: "Queues", page: "Work queues" },
  { id: "settings", label: "Project Settings", page: "Work project settings" },
];

export const workTabOf = (page: Page) => workTabs.find((t) => t.page === page);

/** isProjectPage says whether a page is a tab of a Work project. */
export const isProjectPage = (page: Page) => !!workTabOf(page);

/** The Work pages the sidebar leaves out: a project's tabs, and the
 * automation rules, which are a section of Work Settings. */
export const inWorkSidebar = (page: Page) =>
  !isProjectPage(page) && page !== "Work automation";

export type WorkRoute = {
  key: string;
  tab: WorkTab;
  /** The section of Project Settings, if the link names one. */
  section: string;
  params: URLSearchParams;
};

/** workRoute reads a project's link, or null for any other address. */
export function workRoute(hash: string): WorkRoute | null {
  const [path, query = ""] = hash.replace(/^#/, "").split("?");
  const parts = path.split("/");
  if (parts[0] !== "work-project" || !parts[1]) return null;
  let key: string;
  try {
    key = decodeURIComponent(parts[1]).toUpperCase();
  } catch {
    return null;
  }
  if (!/^[A-Z][A-Z0-9]{1,9}$/.test(key)) return null;
  const params = new URLSearchParams(query);
  // The Change Calendar links a release to its project's versions.
  if (parts[2] === "versions")
    return { key, tab: "settings", section: "versions", params };
  const tab = workTabs.find((t) => t.id === parts[2])?.id ?? "summary";
  return { key, tab, section: parts[3] ?? "", params };
}

/** projectOf is the project an address is in: a project's own page, or one
 * of its issues; empty elsewhere. */
export const projectOf = (hash: string) =>
  workRoute(hash)?.key ??
  /^#work\/([A-Z][A-Z0-9]{1,9})-\d+/.exec(hash)?.[1] ??
  "";

const queryText = (q?: Record<string, string>) => {
  const s = new URLSearchParams(
    Object.entries(q ?? {}).filter(([, v]) => v !== ""),
  ).toString();
  return s ? "?" + s : "";
};

/** workHash is the link of a project's tab. */
export const workHash = (
  key: string,
  tab: WorkTab = "summary",
  query?: Record<string, string>,
) => `#work-project/${encodeURIComponent(key)}/${tab}${queryText(query)}`;

/** projectSettingsHash is the link of a section of Project Settings. */
export const projectSettingsHash = (key: string, section: string) =>
  workHash(key, "settings") + "/" + section;

/** allIssuesHash is the built-in All Issues filter, narrowed by query. */
export const allIssuesHash = (query?: Record<string, string>) =>
  "#Work filters" + queryText({ filter: "all", ...query });

/** wqlHash is a WQL search in Filters. */
export const wqlHash = (wql: string) =>
  "#Work filters?wql=" + encodeURIComponent(wql);

type Visited = {
  key: string;
  desk?: boolean;
  viewedAt?: string | null;
  archivedAt?: string | null;
};

/** lastProject is the project the person opened last, if any. */
export function lastProject<P extends Visited>(
  projects: readonly P[],
): P | null {
  let last: P | null = null;
  for (const p of projects)
    if (
      p.viewedAt &&
      !p.archivedAt &&
      (!last?.viewedAt || Date.parse(p.viewedAt) > Date.parse(last.viewedAt))
    )
      last = p;
  return last;
}

/** flatTarget is where a link from before projects had tabs goes now
 * (#Work boards?board=…, #Issues?project=…): the project it names, else
 * the one opened last, else the list of projects. A filtered list of every
 * project's issues becomes the All Issues filter. */
export function flatTarget(
  page: Page,
  hash: string,
  projects: readonly Visited[],
  boards: readonly { id: string; projectKey: string }[] = [],
): string {
  const tab = workTabOf(page)?.id ?? "summary";
  const query = Object.fromEntries(
    new URLSearchParams(hash.split("?")[1] ?? ""),
  );
  const { project = "", ...rest } = query;
  const named =
    project.toUpperCase() ||
    boards.find((b) => b.id === query.board)?.projectKey ||
    "";
  if (named) return workHash(named, tab, rest);
  if (tab === "list" && Object.keys(rest).length > 0)
    return allIssuesHash({ category: "open", ...rest });
  // Queues belong to service projects only.
  const to = lastProject(
    tab === "queues" ? projects.filter((p) => p.desk) : projects,
  );
  return to ? workHash(to.key, tab, rest) : "#Work projects";
}
