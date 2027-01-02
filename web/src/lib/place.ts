// Which workspace a page shows in (docs/WORKSPACE-SWITCHER.md). A page lives
// in one workspace, but a link to it from another opens it where the person
// is; only the switcher, the sidebar and Open in <Workspace> move them. The
// history entry keeps the place, so Back, Forward and Reload find it again,
// while a link opened elsewhere starts in the page's own workspace.
import { workspaceAreas, type WorkspaceArea } from "./workspaces";

/** Where the person came from: a crumb back to it. */
export type From = { hash: string; title: string };
export type Place = { area?: WorkspaceArea; from?: From | null };

type Entries = Pick<History, "state" | "pushState" | "replaceState">;

/** The place a history entry keeps, if it is one this web knows. */
export function placeOf(state: unknown): Place {
  const s = (state ?? {}) as Place;
  return {
    ...(s.area && workspaceAreas.includes(s.area) ? { area: s.area } : {}),
    ...(s.from && typeof s.from.hash === "string" && s.from.title
      ? { from: s.from }
      : {}),
  };
}

/** Whether a history entry holds more than its place: what a page has open
 * without an address of its own, such as a plugin in the Marketplace. */
export const holdsOpen = (state: unknown) =>
  Object.keys(state ?? {}).some((k) => k !== "area" && k !== "from");

/** The workspace a page of home opens in for someone in current: where they
 * are, unless they do not see that workspace. */
export const opensIn = (
  home: WorkspaceArea,
  current: WorkspaceArea,
  available: readonly WorkspaceArea[],
): WorkspaceArea => (available.includes(current) ? current : home);

/** What an address opens, without its tab and filters: two addresses with
 * the same subject are one page. */
export function subject(address: string): string {
  const parts = (address.split("#")[1] ?? "").split("?")[0].split("/");
  return parts.slice(0, parts[0] === "container" ? 3 : 2).join("/");
}

// What is on screen, as the app last drew it.
let here: From = { hash: "", title: "" };

/** The app says what it shows: the address, and its title once drawn. */
export function setHere(hash: string, title = here.title) {
  here = { hash, title };
}

/** The way back for a move to another address, or the one kept when the
 * address is the same page's. A Work issue goes by its key. */
export function cameFrom(to: string, kept?: From | null): From | undefined {
  if (!here.title || subject(to) === subject(here.hash))
    return kept ?? undefined;
  const issue = /^#work\/([A-Z][A-Z0-9]*-\d+)/.exec(here.hash)?.[1];
  return { hash: here.hash, title: issue ?? here.title };
}

/** keepPlace makes every history entry the app writes keep the place of the
 * one it was written from. Pages write their own filters and tabs to the
 * address with an empty state, which would forget it. */
export function keepPlace(h: Entries) {
  const push = h.pushState.bind(h),
    replace = h.replaceState.bind(h);
  h.pushState = (state, unused, url) => {
    const kept = placeOf(h.state);
    if (url == null) return push({ ...kept, ...state }, unused, url);
    const from = cameFrom(String(url), kept.from);
    push({ ...kept, ...(from ? { from } : {}), ...state }, unused, url);
  };
  h.replaceState = (state, unused, url) => {
    replace({ ...placeOf(h.state), ...state }, unused, url);
    // The way back leads to the filters as they are now.
    const hash = /#.*/.exec(String(url ?? ""))?.[0];
    if (hash && subject(hash) === subject(here.hash)) here = { ...here, hash };
  };
}
