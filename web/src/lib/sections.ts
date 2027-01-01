// Sections are the workspaces and their pages a person can hide (Your
// Account, Sections) and an administrator can lock (Identity & Access,
// Sections): Always Shown, Always Hidden or User's Choice. The catalogue
// comes from pageAreas (lib/workspaces.ts), the one list of workspaces and
// their pages, so a new page is covered without a change here. Core keeps
// the choices and locks (internal/sections) and sends them with /me, and
// keeps notifications from hidden sections away, except critical ones.
// Hiding is a preference, not a permission.
import { useEffect, useState } from "react";
import { api } from "./api";
import {
  areaCopies,
  areaIds,
  copiedIn,
  optionalCopy,
  pageAreas,
  workspaceAreas,
  type Page,
  type WorkspaceArea,
} from "./workspaces";
import {
  applySidebarCollapsed,
  sidebarEvent,
  storedSidebarCollapsed,
} from "./sidebar";

export type SectionMode = "shown" | "hidden" | "choice";
export type SectionLock = {
  mode: "shown" | "hidden";
  // user, group, instance, workspace (its workspace is Always Hidden) or
  // page (a page in it is Always Shown).
  source: string;
  name?: string;
  conflict?: boolean;
};
export type SectionView = {
  hidden: string[];
  // The optional tabs of other workspaces' pages they turned on.
  added?: string[];
  sidebarCollapsed: boolean;
  // Whether lists group their repeats, for each they chose for
  // (lib/grouping.ts).
  grouped?: Record<string, boolean>;
  // The size they dragged each pane to, in percent (lib/panes.ts).
  panes?: Record<string, number>;
  // How they change workspaces, and the instance's choice for people who
  // did not choose (lib/switcher.ts).
  switcher?: string;
  switcherDefault?: string;
  // The workspaces pinned in the switcher, by id.
  pinnedAreas?: string[];
  locks: Record<string, SectionLock>;
};
export type SectionPolicy = {
  scope: "instance" | "group" | "user";
  scopeId: string;
  scopeName?: string;
  section: string;
  mode: SectionMode;
};

/** A page's part of its section name: "Alert rules" is alert-rules. */
export const pageSlug = (p: string) =>
  p
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

/** The section a workspace is: its id, such as observe. */
export const areaSection = (a: WorkspaceArea) => areaIds[a];

/** The section a page is: workspace/page, such as observe/alert-rules.
 * Settings is in no section and can never be hidden. */
export function pageSection(p: Page): string {
  if (p === "Settings") return "";
  return areaIds[pageAreas[p]] + "/" + pageSlug(p);
}

/** The section an area's own tab of a page is, such as
 * infrastructure/alerts: it hides on its own. */
export const copySection = (a: WorkspaceArea, p: Page) =>
  areaIds[a] + "/" + pageSlug(p);

// The section of the page each copy is of, by the copy's own section.
const originals = new Map(
  workspaceAreas.flatMap((a) =>
    (areaCopies[a] ?? []).map((p) => [copySection(a, p), pageSection(p)]),
  ),
);

// The copies that are off until someone turns them on.
const optional = new Set(
  workspaceAreas.flatMap((a) =>
    (areaCopies[a] ?? []).filter(optionalCopy).map((p) => copySection(a, p)),
  ),
);
/** Whether a section is a tab that shows only when the person, or an
 * administrator, turns it on. */
export const isOptional = (key: string) => optional.has(key);

export type SectionEntry = {
  area: WorkspaceArea;
  key: string;
  /** copy: the area's own tab of a page that lives in another. */
  pages: { page: Page; key: string; copy?: boolean }[];
};

/** Every workspace with its pages, in the order the app lists them. */
export function sectionCatalogue(
  pages: readonly Page[] = Object.keys(pageAreas) as Page[],
): SectionEntry[] {
  return workspaceAreas
    .map((area) => ({
      area,
      key: areaSection(area),
      pages: [
        ...pages
          .filter((p) => p !== "Settings" && pageAreas[p] === area)
          .map((page) => ({ page, key: pageSection(page) })),
        ...pages
          .filter((p) => copiedIn(area, p))
          .map((page) => ({ page, key: copySection(area, page), copy: true })),
      ],
    }))
    .filter((e) => e.pages.length > 0);
}

export const emptyView: SectionView = {
  hidden: [],
  sidebarCollapsed: false,
  locks: {},
};

/** Whether a section shows: a page hides with its workspace, and a lock
 * beats the person's own choice (internal/sections Effective.Visible). A
 * page an administrator hid is hidden in every workspace with a tab of it;
 * one the person hid keeps those tabs. */
export function visible(view: SectionView, key: string): boolean {
  if (!key) return true;
  if (adminHidden(view, originals.get(key) ?? "")) return false;
  const [ws, page] = key.split("/");
  if (page !== undefined && !visible(view, ws)) return false;
  const lock = view.locks[key];
  if (lock) return lock.mode === "shown";
  if (page !== undefined && view.locks[ws]?.mode === "hidden") return false;
  if (optional.has(key) && !view.added?.includes(key)) return false;
  return !view.hidden.includes(key);
}

/** Whether an area has a tab of a page that lives in another, for this
 * person: an optional one they did not turn on is no tab, so the page opens
 * there as a guest. */
export const tabIn = (view: SectionView, a: WorkspaceArea, p: Page) =>
  copiedIn(a, p) && (!optionalCopy(p) || visible(view, copySection(a, p)));

/** The person's choices with a section shown or hidden. */
export function withSection(
  view: SectionView,
  key: string,
  show: boolean,
): { hidden: string[]; added: string[] } {
  const without = (l: string[] = []) => l.filter((k) => k !== key),
    hidden = without(view.hidden),
    added = without(view.added);
  return optional.has(key)
    ? { hidden, added: show ? [...added, key] : added }
    : { hidden: show ? hidden : [...hidden, key], added };
}

/** The lock that decides a section, its own or its workspace's. */
export function lockOf(
  view: SectionView,
  key: string,
): SectionLock | undefined {
  const ws = key.split("/")[0],
    original = originals.get(key);
  if (original && adminHidden(view, original)) return lockOf(view, original);
  return (
    view.locks[key] ??
    (view.locks[ws]?.mode === "hidden" ? view.locks[ws] : undefined)
  );
}

/** Whether an administrator hid the page (or its workspace). */
export const adminHidden = (view: SectionView, key: string) =>
  !!key && lockOf(view, key)?.mode === "hidden";

/** Whether a page shows in navigation, search and widgets. */
export const pageVisible = (view: SectionView, p: Page) =>
  visible(view, pageSection(p));

/** Words for a lock, as Your Account shows it. */
export function lockReason(lock: SectionLock): string {
  const what =
    lock.mode === "shown" ? "Always shown" : "Hidden by your administrator";
  switch (lock.source) {
    case "user":
      return what + " for you";
    case "group":
      return (
        what +
        " for " +
        (lock.name?.includes(",") ? "your groups " : "your group ") +
        lock.name +
        (lock.conflict ? " (your groups disagree; shown wins)" : "")
      );
    case "instance":
      return what + " for everyone";
    case "workspace":
      return "Hidden by your administrator with its workspace";
    case "page":
      return "Always shown, since a page in it is always shown";
    default:
      return what;
  }
}

// The view in effect, shared by the app. It starts from what /me sent.
let current: SectionView = {
  ...emptyView,
  sidebarCollapsed: storedSidebarCollapsed(),
};
const sectionsEvent = "wmi-sections";

export const sectionView = () => current;

export function setSectionView(v: SectionView) {
  current = {
    hidden: v.hidden ?? [],
    added: v.added ?? [],
    sidebarCollapsed: !!v.sidebarCollapsed,
    grouped: v.grouped ?? {},
    panes: v.panes ?? {},
    switcher: v.switcher,
    switcherDefault: v.switcherDefault,
    pinnedAreas: v.pinnedAreas ?? [],
    locks: v.locks ?? {},
  };
  // The account's choice wins over this browser's copy.
  if (current.sidebarCollapsed !== storedSidebarCollapsed())
    applySidebarCollapsed(current.sidebarCollapsed);
  window.dispatchEvent(new Event(sectionsEvent));
}

/** Saves the person's own choices and applies them. Core keeps the tabs
 * they added when added is left out. */
export async function saveSections(prefs: {
  hidden: string[];
  added?: string[];
  sidebarCollapsed: boolean;
}) {
  const v = await api<SectionView>("/me/sections", "PUT", prefs);
  setSectionView(v);
  return v;
}

/** Collapses or expands the sidebar now, and saves it to the account. A
 * failed save keeps it for this browser. */
export function setSidebarCollapsed(collapsed: boolean) {
  applySidebarCollapsed(collapsed);
  current = { ...current, sidebarCollapsed: collapsed };
  window.dispatchEvent(new Event(sectionsEvent));
  void api<SectionView>("/me/sections", "PUT", {
    hidden: current.hidden,
    sidebarCollapsed: collapsed,
  }).catch(() => {});
}

/** Sets whether a list groups its repeats now, and saves it to the
 * account. Core keeps the choice of every list this leaves out. */
export function setGrouped(list: string, on: boolean) {
  current = { ...current, grouped: { ...current.grouped, [list]: on } };
  window.dispatchEvent(new Event(sectionsEvent));
  void api<SectionView>("/me/sections", "PUT", {
    hidden: current.hidden,
    sidebarCollapsed: current.sidebarCollapsed,
    grouped: { [list]: on },
  }).catch(() => {});
}

/** Sets the size of panes, in percent, and saves it to the account. Core
 * keeps the size of every pane this leaves out. */
export function setPanes(panes: Record<string, number>) {
  current = { ...current, panes: { ...current.panes, ...panes } };
  window.dispatchEvent(new Event(sectionsEvent));
  void api<SectionView>("/me/sections", "PUT", {
    hidden: current.hidden,
    sidebarCollapsed: current.sidebarCollapsed,
    panes,
  }).catch(() => {});
}

/** Saves how the person changes workspaces: new, menu, classic or default (the
 * instance's choice). */
export async function saveSwitcher(switcher: string) {
  setSectionView(
    await api<SectionView>("/me/sections", "PUT", {
      hidden: current.hidden,
      sidebarCollapsed: current.sidebarCollapsed,
      switcher,
    }),
  );
}

/** The instance's switcher changed (an administrator saved it here). */
export function setSwitcherDefault(switcherDefault: string) {
  current = { ...current, switcherDefault };
  window.dispatchEvent(new Event(sectionsEvent));
}

/** Sets the workspaces pinned in the switcher now, and saves them to the
 * account. */
export function setPinnedAreas(pinnedAreas: string[]) {
  current = { ...current, pinnedAreas };
  window.dispatchEvent(new Event(sectionsEvent));
  void api<SectionView>("/me/sections", "PUT", {
    hidden: current.hidden,
    sidebarCollapsed: current.sidebarCollapsed,
    pinnedAreas,
  }).catch(() => {});
}

/** The view in effect, drawn again when it changes. */
export function useSectionView() {
  const [v, setV] = useState(sectionView);
  useEffect(() => {
    const update = () => setV(sectionView());
    window.addEventListener(sectionsEvent, update);
    window.addEventListener(sidebarEvent, update);
    return () => {
      window.removeEventListener(sectionsEvent, update);
      window.removeEventListener(sidebarEvent, update);
    };
  }, []);
  return v;
}

// The pages this person's navigation offers (their role and the edition),
// set by App, so the Sections settings list only what they could see.
let offered: Page[] = [];
export const setOfferedPages = (pages: Page[]) => {
  offered = pages;
};
export const offeredPages = () => offered;

/** The page a name refers to (a search command's page), when one has that
 * name. Search results are filtered by type in Core, not by name. */
export function pageOfLabel(label: string): Page | undefined {
  const l = label.trim().toLowerCase();
  return (Object.keys(pageAreas) as Page[]).find(
    (p) => p !== "Settings" && p.toLowerCase() === l,
  );
}
