// Recently opened pages and resources, per user and per browser, for the
// Overview's "Continue working" list. Storage may be unavailable; then the
// list is simply empty.
import { areaTitle, pageAreas, pageTitle, type Page } from "./workspaces";
import { pageVisible, sectionView } from "./sections";
import {
  isSettingsHash,
  parseSettingsHash,
  settingsCategories,
} from "./settings-catalog";

export type Visit = {
  // hash is the location to return to, without the leading "#".
  hash: string;
  title: string;
  kind: string;
  context?: string;
  at: number;
};

const key = (user: string) => "wmi.recent." + user;

export function recentVisits(user: string): Visit[] {
  try {
    const list = JSON.parse(localStorage.getItem(key(user)) || "[]");
    return Array.isArray(list)
      ? list.filter((v) => v && v.hash && v.title).map(retitle)
      : [];
  } catch {
    return [];
  }
}

// A page visit takes its title and area from the page id, so visits stored
// before a page's display name changed (sentence case, a rename) show the
// current one.
function retitle(v: Visit): Visit {
  if (v.hash === "Settings")
    return { ...v, title: pageTitle("Settings"), kind: "Settings" };
  // A Settings category: settings/<category>.
  if (isSettingsHash("#" + v.hash)) {
    const slug = parseSettingsHash("#" + v.hash).category;
    const c = settingsCategories.find((x) => x.slug === slug);
    return c ? { ...v, title: c.title, kind: "Settings" } : v;
  }
  if (!Object.hasOwn(pageAreas, v.hash)) return v;
  const page = v.hash as Exclude<Page, "Settings">;
  return { ...v, title: pageTitle(page), kind: areaTitle(pageAreas[page]) };
}

export function recordVisit(user: string, visit: Omit<Visit, "at">) {
  if (!user || !visit.hash || visit.hash === "Overview") return;
  try {
    const list = recentVisits(user).filter((v) => v.hash !== visit.hash);
    list.unshift({ ...visit, at: Date.now() });
    localStorage.setItem(key(user), JSON.stringify(list.slice(0, 8)));
  } catch {
    /* Remembering visits is a convenience. */
  }
}

/** The recent visits to show: none to a page the person hid
 * (lib/sections.ts). recentVisits keeps them, so showing the page again
 * brings them back. */
export function shownVisits(user: string): Visit[] {
  const view = sectionView();
  return recentVisits(user).filter(
    (v) =>
      !Object.hasOwn(pageAreas, v.hash) || pageVisible(view, v.hash as Page),
  );
}
