// Quick Access (docs/QUICK-ACCESS.md): each person's favourite pages, kept
// on their account by Core (internal/quickaccess) and sent with /me. An
// entry names its page by its section key (lib/sections.ts pageSection,
// such as observe/alert-rules), so the page registry (lib/workspaces.ts)
// stays the one list of pages: a renamed page keeps its entries, and an
// entry whose key no page has any more shows as unavailable.
//
// A star is a shortcut, never a permission. Sections decide what shows: a
// person's own hiding never hides a page they starred; an administrator's
// Always Hidden always does (entryShown).
import { useEffect, useState } from "react";
import { api } from "./api";
import { adminHidden, pageSection, type SectionView } from "./sections";
import {
  areaIds,
  areaTitle,
  detailHash,
  detailParents,
  pageAreas,
  pageHash,
  pageTitle,
  workspaceAreas,
  type Detail,
  type Page,
  type WorkspaceArea,
} from "./workspaces";

export type QuickAccessEntry = {
  id: string;
  kind: "page" | "view";
  pageKey: string;
  href?: string;
  label?: string;
  position: number;
  hiddenByAdmin?: boolean;
  createdAt: string;
};
export type QuickAccessList = {
  items: QuickAccessEntry[];
  limit: number;
  recent: number;
};

export const emptyQuickAccess: QuickAccessList = {
  items: [],
  limit: 100,
  recent: 5,
};

/** The page a section key names, from the page registry. Settings and
 * plugin pages have no key of their own. */
export function pageOfKey(key: string): Page | undefined {
  return (Object.keys(pageAreas) as Page[]).find(
    (p) => p !== "Plugin" && pageSection(p) === key,
  );
}

/** Whether a page can be starred: a workspace page with its own key. */
export const starrable = (p: Page) =>
  p !== "Settings" && p !== "Plugin" && !!pageSection(p);

/** safeHref says whether a view's link stays inside the app: a fragment
 * (#…) or a path (/…, never //host), with no spaces, backslashes or
 * scheme. Core checks the same before it stores one. */
export function safeHref(h: string | undefined): h is string {
  if (!h || h.length > 2000 || /[\s\\\u0000-\u001f\u007f]/.test(h))
    return false;
  if (h.startsWith("#")) return true;
  return h.startsWith("/") && !h.startsWith("//");
}

/** The link an entry opens: its page's link, or a view's own. */
export function entryHref(e: QuickAccessEntry): string | undefined {
  if (e.kind === "view") return safeHref(e.href) ? e.href : undefined;
  const page = pageOfKey(e.pageKey);
  return page ? pageHash(page) : undefined;
}

/** The entry's name: the person's label, or its page's title. */
export function entryTitle(e: QuickAccessEntry): string {
  if (e.label) return e.label;
  const page = pageOfKey(e.pageKey);
  return page ? pageTitle(page) : e.pageKey;
}

/** The workspace an entry belongs to, when this web has it. */
export function entryArea(e: QuickAccessEntry): WorkspaceArea | undefined {
  const ws = e.pageKey.split("/")[0];
  return workspaceAreas.find((a) => areaIds[a] === ws);
}

/** entryShown is the Sections rule: an administrator's Always Hidden hides
 * a favourite (Core marks it too), the person's own hiding does not. */
export const entryShown = (view: SectionView, e: QuickAccessEntry) =>
  !e.hiddenByAdmin && !adminHidden(view, e.pageKey);

/** An entry is unavailable when no page has its key any more, its page is
 * not offered to the person (their role or the edition), or its link is
 * not one the app opens. It stays until they remove it. */
export function entryAvailable(
  e: QuickAccessEntry,
  offered: readonly Page[],
): boolean {
  const page = pageOfKey(e.pageKey);
  if (!page || !offered.includes(page)) return false;
  return e.kind === "page" || safeHref(e.href);
}

export type QuickAccessGroup = {
  area: WorkspaceArea | undefined;
  title: string;
  entries: { entry: QuickAccessEntry; available: boolean }[];
};

/** The entries to show, grouped by workspace in the app's workspace order
 * and in the person's order within each; workspaces with none are left
 * out. query filters by name, page and workspace. */
export function groupEntries(
  list: QuickAccessList,
  view: SectionView,
  offered: readonly Page[],
  query = "",
): QuickAccessGroup[] {
  const q = query.trim().toLowerCase();
  const order = (a: WorkspaceArea | undefined) =>
    a ? workspaceAreas.indexOf(a) : workspaceAreas.length;
  const groups = new Map<string, QuickAccessGroup>();
  for (const entry of [...list.items].sort(
    (a, b) =>
      order(entryArea(a)) - order(entryArea(b)) ||
      a.pageKey.split("/")[0].localeCompare(b.pageKey.split("/")[0]) ||
      a.position - b.position,
  )) {
    if (!entryShown(view, entry)) continue;
    const area = entryArea(entry);
    const title = area ? areaTitle(area) : "Other";
    const page = pageOfKey(entry.pageKey);
    if (
      q &&
      ![entryTitle(entry), page ? pageTitle(page) : "", title].some((s) =>
        s.toLowerCase().includes(q),
      )
    )
      continue;
    const key = entry.pageKey.split("/")[0];
    if (!groups.has(key)) groups.set(key, { area, title, entries: [] });
    groups
      .get(key)!
      .entries.push({ entry, available: entryAvailable(entry, offered) });
  }
  return [...groups.values()];
}

/** areaFavourites is one workspace's Favourites block in the sidebar: the
 * entries groupEntries shows (so the same Sections rule, entryShown,
 * decides), in the person's order; none when the workspace has none. */
export function areaFavourites(
  list: QuickAccessList,
  view: SectionView,
  offered: readonly Page[],
  area: WorkspaceArea,
): QuickAccessGroup["entries"] {
  return (
    groupEntries(list, view, offered).find((g) => g.area === area)?.entries ??
    []
  );
}

/** paletteFavourites are the favourites the Ctrl+K palette lists ahead of
 * every other result: shown by the same rule, ones that open, matching
 * term (all of them when term is empty), in workspace order. */
export function paletteFavourites(
  list: QuickAccessList,
  view: SectionView,
  offered: readonly Page[],
  term = "",
): QuickAccessEntry[] {
  return groupEntries(list, view, offered, term).flatMap((g) =>
    g.entries.filter((x) => x.available).map((x) => x.entry),
  );
}

/** One thing a list shows (a Stack, a container, a Server) that can be
 * starred: the page it is listed on, and its own page's link. It is kept as
 * a view with that link, so starring it and pinning its page are one entry. */
export type StarItem = { page: Page; href: string };

/** detailItem is the item of a resource page, whichever tab is open; none
 * for a pod, which is replaced rather than kept. */
export function detailItem(d: Detail): StarItem | null {
  if (d.kind === "pod") return null;
  const tab = d.kind === "ssh" ? "files" : "overview";
  return { page: detailParents[d.kind], href: detailHash({ ...d, tab }) };
}
const item = (d: Detail) => detailItem(d)!;
export const stackItem = (stack: string) =>
  item({ kind: "stack", stack, tab: "" });
export const serverItem = (environment: string) =>
  item({ kind: "server", environment, tab: "" });
export const sshItem = (server: string) =>
  item({ kind: "ssh", server, tab: "" });
export const containerItem = (environment: string, container: string) =>
  item({ kind: "container", environment, container, tab: "" });
/** A website opens on its content, chosen by the link. */
export const siteItem = (id: string): StarItem => ({
  page: "Sites",
  href: "#Content?site=" + encodeURIComponent(id),
});

const itemLinks =
  /^#(?:(?:stack|server)\/[^/?]+\/overview|ssh\/[^/?]+\/files|container(?:\/[^/?]+){2}\/overview|workload(?:\/[^/?]+){4}\/overview|Content\?site=[^&]+)$/;

/** isView says whether an entry is a pinned view, such as a query or a
 * filtered list, rather than a page or a starred item. */
export const isView = (e: Pick<QuickAccessEntry, "kind" | "href">) =>
  e.kind === "view" && !itemLinks.test(e.href ?? "");

/** What an entry is, for its accessible name: a pinned view says so in
 * words, not only with its pin icon. */
export const entryKind = (e: QuickAccessEntry) =>
  isView(e) ? "Pinned View" : "Favourite";

/** openHref follows an in-app link: a fragment changes the route, a path
 * loads that page of the app. Anything else is ignored. */
export function openHref(href: string | undefined) {
  if (!safeHref(href)) return;
  if (href.startsWith("#")) location.hash = href;
  else location.assign(href);
}

/** reorder moves the entry one place up (-1) or down (+1) among its
 * workspace's entries, and returns the new list in the order a full save
 * (PUT /me/quick-access) takes, or null when it cannot move that way. */
export function reorder(
  list: QuickAccessList,
  id: string,
  by: -1 | 1,
): QuickAccessEntry[] | null {
  const entry = list.items.find((e) => e.id === id);
  if (!entry) return null;
  const ws = entry.pageKey.split("/")[0];
  const same = list.items
    .filter((e) => e.pageKey.split("/")[0] === ws)
    .sort((a, b) => a.position - b.position);
  const at = same.findIndex((e) => e.id === id);
  const to = at + by;
  if (to < 0 || to >= same.length) return null;
  return placeAt(list, id, to);
}

/** placeAt puts the entry at index among its workspace's entries (a drop),
 * renumbering that workspace, and returns the whole list. */
export function placeAt(
  list: QuickAccessList,
  id: string,
  index: number,
): QuickAccessEntry[] {
  const entry = list.items.find((e) => e.id === id);
  if (!entry) return list.items;
  const ws = entry.pageKey.split("/")[0];
  const same = list.items
    .filter((e) => e.pageKey.split("/")[0] === ws && e.id !== id)
    .sort((a, b) => a.position - b.position);
  same.splice(Math.max(0, Math.min(index, same.length)), 0, entry);
  const renumbered = new Map(same.map((e, n) => [e.id, n]));
  return list.items.map((e) =>
    renumbered.has(e.id) ? { ...e, position: renumbered.get(e.id)! } : e,
  );
}

// The list in effect, shared by the stars and the header menu. It starts
// from what /me sent.
let current: QuickAccessList = emptyQuickAccess;
const quickAccessEvent = "wmi-quick-access";

export const quickAccess = () => current;

export function setQuickAccess(l: QuickAccessList) {
  current = {
    items: l.items ?? [],
    limit: l.limit || emptyQuickAccess.limit,
    recent: l.recent ?? emptyQuickAccess.recent,
  };
  window.dispatchEvent(new Event(quickAccessEvent));
}

/** The list in effect, drawn again when it changes. */
export function useQuickAccess() {
  const [l, setL] = useState(quickAccess);
  useEffect(() => {
    const update = () => setL(quickAccess());
    window.addEventListener(quickAccessEvent, update);
    return () => window.removeEventListener(quickAccessEvent, update);
  }, []);
  return l;
}

/** Reads the list again from Core. */
export const loadQuickAccess = () =>
  api<QuickAccessList>("/me/quick-access").then(setQuickAccess);

/** The page's entry, when the person starred it. */
export const starredEntry = (l: QuickAccessList, page: Page) => {
  const key = pageSection(page);
  return l.items.find((e) => e.kind === "page" && e.pageKey === key);
};

export const addPage = (page: Page) =>
  api<QuickAccessList>("/me/quick-access/items", "POST", {
    kind: "page",
    pageKey: pageSection(page),
  }).then(setQuickAccess);

/** The pinned view with this link, when the person pinned it. */
export const pinnedEntry = (l: QuickAccessList, href: string) =>
  l.items.find((e) => e.kind === "view" && e.href === href);

/** Pins a view: an in-app link with the page it belongs to and a label. */
export const addView = (pageKey: string, href: string, label: string) =>
  api<QuickAccessList>("/me/quick-access/items", "POST", {
    kind: "view",
    pageKey,
    href,
    label,
  }).then(setQuickAccess);

export const removeEntry = (id: string) =>
  api<QuickAccessList>(
    "/me/quick-access/items/" + encodeURIComponent(id),
    "DELETE",
  ).then(setQuickAccess);

export const renameEntry = (id: string, label: string) =>
  api<QuickAccessList>(
    "/me/quick-access/items/" + encodeURIComponent(id),
    "PUT",
    { label },
  ).then(setQuickAccess);

/** Saves the whole list in the order given (a reorder). The new order shows
 * at once; a failed save puts the old one back. */
export async function saveOrder(items: QuickAccessEntry[]) {
  const before = current;
  setQuickAccess({ ...current, items });
  try {
    const ordered = [...items].sort(
      (a, b) =>
        a.pageKey.split("/")[0].localeCompare(b.pageKey.split("/")[0]) ||
        a.position - b.position,
    );
    setQuickAccess(
      await api<QuickAccessList>("/me/quick-access", "PUT", {
        items: ordered.map((e) => ({
          id: e.id,
          kind: e.kind,
          pageKey: e.pageKey,
          ...(e.href ? { href: e.href } : {}),
          ...(e.label ? { label: e.label } : {}),
        })),
      }),
    );
  } catch (err) {
    setQuickAccess(before);
    throw err;
  }
}

/** The words announced when a page is starred or unstarred. */
export const starMessage = (page: Page, starred: boolean) =>
  starred
    ? `Added ${pageTitle(page)} to Quick Access`
    : `Removed ${pageTitle(page)} from Quick Access`;

/** The star's accessible name: the action it takes. */
export const starLabel = (page: Page, starred: boolean) =>
  itemStarLabel(pageTitle(page), starred);

export const itemStarLabel = (name: string, starred: boolean) =>
  starred ? `Remove ${name} from Quick Access` : `Add ${name} to Quick Access`;

/** Stars an item under its own name, shortened to what Core keeps. */
export const addItem = (i: StarItem, name: string) =>
  addView(
    pageSection(i.page),
    i.href,
    name.length > 80 ? name.slice(0, 79).trimEnd() + "…" : name,
  );
