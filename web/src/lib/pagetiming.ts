// How long each page takes until its data is usable, measured in this
// browser (Settings, Performance). A visit starts when the person opens the
// page and ends when the page shows no loading placeholder and has no
// foreground request in flight (lib/loading.ts), for QUIET ms. A page that
// shows cached data at once therefore counts as usable at once, while its
// quiet refresh still runs.
//
// The times stay in this browser's storage: page names and milliseconds
// only, never addresses, names of resources, or anything sent to Core.
import { useEffect } from "react";
import { lastUserAction, pendingCount } from "./loading";

/** first is a page's first visit since the app was opened or reloaded, so
 * its code and data are loaded; repeat is any later one. */
export type Visit = "first" | "repeat";
export type PageTimes = Record<string, Record<Visit, number[]>>;

/** How long a page must stay settled before its visit counts as usable. */
export const QUIET = 100;
/** A visit that takes longer is given up, not recorded. */
export const GIVE_UP = 60_000;
/** The most recent visits kept per page and kind of visit. */
export const KEEP = 100;
/** The most pages kept. */
export const MAX_PAGES = 200;
const EVERY = 25;
const storageKey = "wmi.pagetimes";

/** percentile is the nearest-rank percentile (0 to 100) of the times, or
 * null when there are none. */
export function percentile(times: number[], p: number): number | null {
  if (!times.length) return null;
  const sorted = [...times].sort((a, b) => a - b);
  const rank = Math.ceil((p / 100) * sorted.length);
  return sorted[Math.min(sorted.length, Math.max(1, rank)) - 1];
}

/** addTime returns the times with one more visit, the oldest dropped. */
export function addTime(
  all: PageTimes,
  page: string,
  visit: Visit,
  ms: number,
): PageTimes {
  const was = Object.hasOwn(all, page) ? all[page] : { first: [], repeat: [] };
  const next = {
    ...was,
    [visit]: [...was[visit], Math.round(ms)].slice(-KEEP),
  };
  // The page last visited is last, so the ones dropped are the oldest.
  const others = Object.entries(all).filter(([name]) => name !== page);
  return Object.fromEntries([...others.slice(-(MAX_PAGES - 1)), [page, next]]);
}

/** visitStart is when a visit began: the click or key press that opened the
 * page when there was one just before, the page load itself for the page the
 * app opens on, otherwise now. */
export function visitStart(
  now: number,
  action: { at: number; byPerson: boolean },
  opening: boolean,
) {
  if (opening && !action.byPerson) return 0;
  return action.byPerson && now - action.at < 1000 ? action.at : now;
}

/** settling decides, from what the page shows now, whether a visit is
 * usable: since is when it last became settled (null while it is not). */
export function settling(settled: boolean, now: number, since: number | null) {
  if (!settled) return { since: null, usable: false };
  const from = since ?? now;
  return { since: from, usable: now - from >= QUIET };
}

export type Summary = { count: number; p50: number | null; p95: number | null };
export type PageRow = { page: string; first: Summary; repeat: Summary };

/** pageRows are the table's rows, the slowest page on top. */
export function pageRows(all: PageTimes): PageRow[] {
  const sum = (t: number[]): Summary => ({
    count: t.length,
    p50: percentile(t, 50),
    p95: percentile(t, 95),
  });
  const worst = (r: PageRow) => Math.max(r.first.p95 ?? 0, r.repeat.p95 ?? 0);
  return Object.entries(all)
    .map(([page, t]) => ({ page, first: sum(t.first), repeat: sum(t.repeat) }))
    .sort((a, b) => worst(b) - worst(a) || a.page.localeCompare(b.page));
}

/** formatMs is a time as "240 ms" or "1.4 s". */
export const formatMs = (ms: number | null) =>
  ms === null
    ? "None yet"
    : ms < 1000
      ? `${ms} ms`
      : `${(ms / 1000).toFixed(1)} s`;

const times = (v: unknown) =>
  Array.isArray(v)
    ? v.filter((n): n is number => Number.isFinite(n) && n >= 0).slice(-KEEP)
    : [];

/** parseTimes reads what was stored; anything else is dropped. */
export function parseTimes(raw: string | null): PageTimes {
  try {
    const v = JSON.parse(raw ?? "{}");
    if (!v || typeof v !== "object" || Array.isArray(v)) return {};
    return Object.fromEntries(
      Object.entries(v as Record<string, { first?: unknown; repeat?: unknown }>)
        .filter(([, t]) => t && typeof t === "object")
        .map(([page, t]) => [
          page,
          { first: times(t.first), repeat: times(t.repeat) },
        ]),
    );
  } catch {
    return {};
  }
}

/** readTimes are the times this browser recorded. */
export function readTimes(): PageTimes {
  try {
    return parseTimes(localStorage.getItem(storageKey));
  } catch {
    return {};
  }
}

/** clearTimes forgets them. */
export function clearTimes() {
  try {
    localStorage.removeItem(storageKey);
  } catch {
    /* Nothing was stored. */
  }
}

function record(page: string, visit: Visit, ms: number) {
  try {
    localStorage.setItem(
      storageKey,
      JSON.stringify(addTime(readTimes(), page, visit, ms)),
    );
  } catch {
    /* Storage is full or refused; the page works without it. */
  }
}

const seen = new Set<string>();
let opened = false;

/** pageSettled reports whether the page shows its data: nothing in the main
 * area stands in for content that is still loading. */
function pageSettled() {
  return (
    pendingCount() === 0 &&
    !document.querySelector("#main-content .loading-placeholder")
  );
}

/** usePageTiming measures each visit to page (its name; null for none). A
 * visit is dropped when another page opens or the tab is hidden first. */
export function usePageTiming(page: string | null) {
  useEffect(() => {
    if (!page) return;
    const start = visitStart(performance.now(), lastUserAction(), !opened);
    const visit: Visit = seen.has(page) ? "repeat" : "first";
    let since: number | null = null;
    const stop = () => clearInterval(timer);
    const timer = setInterval(() => {
      opened = true;
      const now = performance.now();
      if (document.visibilityState === "hidden" || now - start > GIVE_UP)
        return stop();
      const next = settling(pageSettled(), now, since);
      since = next.since;
      if (!next.usable || since === null) return;
      stop();
      seen.add(page);
      record(page, visit, since - start);
    }, EVERY);
    return stop;
  }, [page]);
}
