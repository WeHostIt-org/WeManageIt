// Page cache: what pages read stays in memory while you move around the
// app, so going back to a page shows it at once, without a loading state.
// A cached read is read again only when something says it changed:
//
// - a change on the live stream (lib/live.ts) that covers its path: an API
//   write, or a Server's state changing (`state` events, docs/CACHE.md);
// - the stream missing changes (a resync, or a reopened stream);
// - its maximum age passing, for data no signal covers, and as a slow
//   fallback for data a signal covers;
// - while the stream is down, the window gaining focus.
//
// A page on screen reads again at once, in the background (no top bar, no
// placeholder): it keeps its scroll position, selection, filters and input,
// and only its rows change. A page not on screen, or in a hidden tab, is
// only marked stale and reads again when shown. Identical reads in flight
// are shared. Entries are keyed by the signed-in person, the Automation
// workspace and the GET path, bounded in number and size, held in memory
// only, and dropped at sign-out, when another person signs in, and when
// permissions change. See docs/LIVE-UPDATES.md#page-cache.
import { useCallback, useRef, useSyncExternalStore } from "react";
import { apiRead } from "./api";
import { feed, type Change } from "./live";
import { inBackground } from "./loading";
import { poll } from "./poll";
import { forgetRemembered } from "./remember";

/** StateInfo is what Core said about a Server's cached state
 * (X-WMI-State-* headers, docs/CACHE.md). */
export type StateInfo = {
  /** cache, live or direct. */
  source: string;
  /** When the state was read from the Server, in this browser's clock. */
  at: number;
  /** Why the last refresh failed, when it did: the data is last known. */
  error: string;
};

export type Snapshot<T> = {
  data: T | undefined;
  /** The last read's error; data, when there is any, is the last known. */
  error: unknown;
  /** The Server has not answered yet (503 with Retry-After); the read is
   * retried by itself. */
  waiting: boolean;
  /** A read is in flight and there is nothing to show yet. */
  loading: boolean;
  /** When the data was read, in this browser's clock; 0 when never. */
  fetchedAt: number;
  state: StateInfo | null;
  /** The data answers another question (the previous filter or page), shown
   * until this one's arrives. */
  kept?: boolean;
};

type Headers = { get(name: string): string | null };

export type CacheEnv = {
  fetch: (
    path: string,
    signal?: AbortSignal,
  ) => Promise<{ data: unknown; headers: Headers }>;
  now: () => number;
  hidden: () => boolean;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (t: unknown) => void;
  /** background runs a read that must not show the top bar. */
  background?: <T>(fn: () => T) => T;
  maxEntries?: number;
  maxBytes?: number;
};

type Entry = {
  path: string;
  snap: Snapshot<unknown>;
  size: number;
  stale: boolean;
  gen: number;
  inflight: Promise<void> | null;
  watchers: Set<() => void>;
  maxAge: number;
  retry: unknown;
  // tried is when the last read ended, good or not.
  tried: number;
};

const empty: Snapshot<never> = {
  data: undefined,
  error: null,
  waiting: false,
  loading: false,
  fetchedAt: 0,
  state: null,
};

/** DEFAULT_MAX_AGE is how long data no signal covers stays fresh. */
export const DEFAULT_MAX_AGE = 30_000;
/** SIGNALLED_MAX_AGE is the fallback for data a signal covers. It also
 * keeps Core refreshing the state of a page left open, which it does for
 * five minutes after the last read (docs/CACHE.md). */
export const SIGNALLED_MAX_AGE = 120_000;
/** DOWN_MAX_AGE replaces it while the live stream is down. */
export const DOWN_MAX_AGE = 60_000;

const stateKinds = [
  "containers",
  "images",
  "volumes",
  "networks",
  "host",
  "health",
];
// Endpoints that also show another kind: the Images and Volumes pages count
// containers, and a Server's health counts them too.
const related: Record<string, string[]> = {
  containers: ["images", "volumes", "health"],
  host: ["health"],
};
// Writes that can change what the reader may see.
const permissionPaths = [
  "/iam",
  "/users",
  "/me/elevations",
  "/authentication/users",
  "/authentication/elevations",
];

const under = (a: string, b: string) => a === b || a.startsWith(b + "/");
const pathOf = (p: string) => p.split("?")[0];
const serverOf = (p: string) => /^\/environments\/([^/]+)\//.exec(p + "/")?.[1];

/** signalled reports whether a `state` signal covers a path. */
export function signalled(path: string) {
  const m = /^\/environments\/[^/]+\/([^/]+)(\/page)?$/.exec(pathOf(path));
  // A Server's state, but not a volume's measured sizes.
  return (
    !!m &&
    stateKinds.includes(m[1]) &&
    (!m[2] || m[1] === "containers") &&
    !/[?&]sizes=true/.test(path)
  );
}

/** affects reports whether a change on the live stream covers a cached
 * read of path (a GET path with its query). */
export function affects(c: Change, path: string): boolean {
  const p = pathOf(path);
  if (c.kind === "api") {
    // Core forgets a Server's whole state after a write to it.
    // Measured volume sizes only after a write to volumes.
    const server = serverOf(c.id);
    if (
      server &&
      c.id !== "/environments/" + server &&
      serverOf(p) === server &&
      !/[?&]sizes=true/.test(path)
    )
      return true;
    return under(p, c.id) || under(c.id, p);
  }
  if (c.kind === "state") {
    // Measuring volume sizes is slow and asked for: only writes redo it.
    if (/[?&]sizes=true/.test(path)) return false;
    if (under(p, c.id)) return true;
    const server = serverOf(c.id);
    return (
      !!server &&
      (related[c.resource ?? ""] ?? []).some((kind) =>
        under(p, `/environments/${server}/${kind}`),
      )
    );
  }
  return false;
}

/** permissionChange reports a change after which cached reads may show
 * what the reader may no longer see. */
export function permissionChange(c: Change) {
  return c.kind === "api" && permissionPaths.some((p) => under(c.id, p));
}

/** stateInfo reads the X-WMI-State-* headers of a response read at now. */
export function stateInfo(headers: Headers, now: number): StateInfo | null {
  const source = headers.get("X-WMI-State-Source");
  if (!source) return null;
  // The age is relative, so a browser clock that is off does not matter.
  const age = Number(headers.get("X-WMI-State-Age"));
  const at = Date.parse(headers.get("X-WMI-State-At") ?? "");
  return {
    source,
    at: Number.isFinite(age) && age >= 0 ? now - age * 1000 : at || now,
    error: headers.get("X-WMI-State-Error") ?? "",
  };
}

const status = (e: unknown) => (e as { status?: number } | null)?.status;

/** PageCache holds reads for pages; see the top of this file. */
export class PageCache {
  private entries = new Map<string, Entry>();
  private who = "";
  private workspace = "";
  private bytes = 0;
  private down = false;
  private o: CacheEnv & { maxEntries: number; maxBytes: number };

  constructor(env: CacheEnv) {
    this.o = {
      ...env,
      maxEntries: env.maxEntries ?? 200,
      maxBytes: env.maxBytes ?? 8 << 20,
    };
  }

  /** setScope names who is signed in (with their role, so a changed role
   * starts afresh) and the Automation workspace. A different person, or
   * nobody, drops everything. */
  setScope(who: string, workspace = "") {
    const changed = who !== this.who;
    this.who = who;
    this.workspace = workspace;
    if (changed) {
      this.clear();
      forgetRemembered();
    }
  }

  /** scope names whose reads the cache holds now. */
  get scope() {
    return this.who + "|" + this.workspace;
  }

  /** clear drops every entry; pages on screen read again. */
  clear() {
    const watched = [...this.entries.values()].filter((e) => e.watchers.size);
    this.entries.forEach((e) => this.o.clearTimer(e.retry));
    this.entries.clear();
    this.bytes = 0;
    // Watchers keep their entry, now empty, and read it again.
    for (const old of watched) {
      const e = this.entry(old.path);
      old.watchers.forEach((w) => e.watchers.add(w));
      e.maxAge = old.maxAge;
      this.notify(e);
      if (this.who) void this.revalidate(e);
    }
  }

  get size() {
    return { entries: this.entries.size, bytes: this.bytes };
  }

  private key(path: string) {
    return `${this.who}\n${this.workspace}\nGET ${path}`;
  }

  private entry(path: string) {
    const k = this.key(path);
    let e = this.entries.get(k);
    if (e) {
      // Most recently used last, for trim().
      this.entries.delete(k);
      this.entries.set(k, e);
      return e;
    }
    e = {
      path,
      snap: empty,
      size: 0,
      stale: false,
      gen: 0,
      inflight: null,
      watchers: new Set(),
      maxAge: DEFAULT_MAX_AGE,
      retry: null,
      tried: 0,
    };
    this.entries.set(k, e);
    return e;
  }

  private update(e: Entry, patch: Partial<Snapshot<unknown>>) {
    e.snap = { ...e.snap, ...patch };
    this.notify(e);
  }

  private notify(e: Entry) {
    e.watchers.forEach((w) => w());
  }

  /** snapshot is what is cached for path now. */
  snapshot<T>(path: string): Snapshot<T> {
    return (this.entries.get(this.key(path))?.snap ?? empty) as Snapshot<T>;
  }

  private maxAge(e: Entry) {
    if (!signalled(e.path)) return e.maxAge;
    return this.down ? DOWN_MAX_AGE : SIGNALLED_MAX_AGE;
  }

  private due(e: Entry) {
    return (
      e.stale ||
      // Nothing yet, unless a retry after "not answered yet" is set.
      (e.snap.data === undefined && !e.retry) ||
      this.o.now() - e.tried >= this.maxAge(e)
    );
  }

  /** watch follows path for a page on screen: fn runs when its snapshot
   * changes. It reads path when nothing is cached, or what is cached is
   * stale or too old. It returns the function that stops watching. */
  watch(path: string, fn: () => void, maxAge = DEFAULT_MAX_AGE) {
    const e = this.entry(path);
    e.watchers.add(fn);
    e.maxAge = maxAge;
    if (!e.inflight && this.due(e)) {
      // Nothing to show: this read is the page's own (top bar). Otherwise
      // the page shows what is cached and reads quietly.
      if (e.snap.data === undefined || !this.o.hidden())
        void this.revalidate(e);
    }
    return () => {
      // clear() may have moved the watcher to a new entry.
      for (const x of this.entries.values()) x.watchers.delete(fn);
      e.watchers.delete(fn);
      if (!e.watchers.size) {
        this.o.clearTimer(e.retry);
        e.retry = null;
        this.trim();
      }
    };
  }

  /** get resolves with path's data: the cached data while it is fresh,
   * else a new read (shared with any in flight), which signal ends early. */
  async get<T>(
    path: string,
    maxAge = DEFAULT_MAX_AGE,
    signal?: AbortSignal,
  ): Promise<T> {
    const e = this.entry(path);
    if (!e.watchers.size) e.maxAge = maxAge;
    if (this.due(e) || e.inflight) await this.revalidate(e, false, signal);
    if (e.snap.error || e.snap.data === undefined)
      throw e.snap.error ?? new Error("No data");
    return e.snap.data as T;
  }

  /** reload reads path again now, as the person asked (the top bar shows
   * while there is nothing on screen yet). */
  reload(path: string) {
    const e = this.entry(path);
    e.stale = true;
    e.gen++;
    return this.revalidate(e, true);
  }

  /** set changes path's cached data at once, after the person's own
   * action, and marks it stale so the next read confirms it. */
  set<T>(path: string, fn: (old: T | undefined) => T | undefined) {
    const e = this.entry(path);
    e.stale = true;
    e.gen++;
    this.update(e, { data: fn(e.snap.data as T | undefined) });
  }

  /** invalidate marks the cached reads test picks stale. Those on screen
   * read again now; the rest when next shown. */
  invalidate(test: (path: string) => boolean) {
    for (const e of [...this.entries.values()])
      if (test(e.path)) {
        e.stale = true;
        e.gen++;
        if (e.watchers.size && !this.o.hidden()) void this.revalidate(e);
      }
  }

  /** changes applies a batch from the live stream; null means changes may
   * have been missed, so everything is stale. */
  changes(batch: Change[] | null) {
    if (!batch) return this.invalidate(() => true);
    if (batch.some(permissionChange)) return this.clear();
    this.invalidate((path) => batch.some((c) => affects(c, path)));
  }

  /** setDown says whether the live stream is down: signalled reads then
   * age sooner and the window's focus reads them again. */
  setDown(down: boolean) {
    this.down = down;
  }

  /** shown reads what went stale on screen while the tab was hidden. */
  shown() {
    if (this.o.hidden()) return;
    for (const e of this.entries.values())
      if (e.watchers.size && !e.inflight && this.due(e))
        void this.revalidate(e);
  }

  /** focus reads everything on screen again while the stream is down. */
  focus() {
    if (!this.down) return;
    this.invalidate(() => true);
  }

  /** sweep reads what is on screen and has grown too old. */
  sweep() {
    this.shown();
  }

  private revalidate(
    e: Entry,
    foreground = false,
    signal?: AbortSignal,
  ): Promise<void> {
    if (e.inflight) return e.inflight;
    const gen = e.gen;
    const quiet = e.snap.data !== undefined && !foreground;
    if (e.snap.data === undefined && !e.snap.loading)
      this.update(e, { loading: true });
    const read = () => this.o.fetch(e.path, signal);
    const pending =
      quiet && this.o.background ? this.o.background(read) : read();
    const done = pending.then(
      ({ data, headers }) => {
        const now = this.o.now();
        e.tried = now;
        this.bytes -= e.size;
        e.size = estimate(data);
        this.bytes += e.size;
        e.stale = e.gen !== gen;
        this.update(e, {
          data,
          error: null,
          waiting: false,
          loading: false,
          fetchedAt: now,
          state: stateInfo(headers, now),
        });
      },
      (error: unknown) => {
        // A failed read waits its maximum age before the next try; the
        // data keeps the time it was read.
        e.tried = this.o.now();
        const retryAfter = (error as { retryAfter?: number }).retryAfter;
        e.stale = e.gen !== gen;
        if (retryAfter) {
          // The Server has not answered yet; Core goes on reading it.
          this.update(e, { waiting: true, loading: false, error: null });
          this.o.clearTimer(e.retry);
          e.retry = this.o.setTimer(() => {
            e.retry = null;
            if (e.watchers.size) void this.revalidate(e);
          }, retryAfter * 1000);
          return;
        }
        // Refused or gone: show nothing of what was there.
        const refused = [401, 403, 404].includes(status(error) ?? 0);
        if (refused) {
          this.bytes -= e.size;
          e.size = 0;
        }
        this.update(e, {
          ...(refused ? { data: undefined, state: null } : {}),
          error,
          waiting: false,
          loading: false,
        });
      },
    );
    e.inflight = done.finally(() => {
      e.inflight = null;
      // Changed again while it was read: read once more.
      if (e.stale && e.watchers.size && !this.o.hidden())
        void this.revalidate(e);
      this.trim();
    });
    return e.inflight;
  }

  /** trim drops the least recently used entries nobody watches until the
   * cache is within its bounds. */
  private trim() {
    if (this.entries.size <= this.o.maxEntries && this.bytes <= this.o.maxBytes)
      return;
    for (const [k, e] of this.entries) {
      if (
        this.entries.size <= this.o.maxEntries &&
        this.bytes <= this.o.maxBytes
      )
        break;
      if (e.watchers.size || e.inflight) continue;
      this.entries.delete(k);
      this.bytes -= e.size;
    }
  }
}

/** estimate is a read's size in bytes, roughly (UTF-16 of its JSON). */
function estimate(data: unknown) {
  try {
    return (JSON.stringify(data)?.length ?? 0) * 2;
  } catch {
    return 0;
  }
}

// ---- the app's cache -----------------------------------------------------

let shared: PageCache | null = null;
let stop: (() => void) | null = null;

/** pageCache is the app's one cache. */
export function pageCache() {
  if (!shared)
    shared = new PageCache({
      fetch: apiRead,
      now: () => Date.now(),
      hidden: () =>
        typeof document !== "undefined" &&
        document.visibilityState === "hidden",
      setTimer: (fn, ms) => setTimeout(fn, ms),
      clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
      background: inBackground,
    });
  return shared;
}

/** setCacheScope is called by the app with who is signed in ("" for
 * nobody) and the Automation workspace. While someone is signed in the
 * cache follows the live stream. */
export function setCacheScope(who: string, workspace = "") {
  const c = pageCache();
  const was = stop !== null;
  c.setScope(who, workspace);
  if (who && !was) {
    const f = feed();
    const unsubscribe = f.subscribeAll((batch) => c.changes(batch));
    const unwatch = f.watch((s) => c.setDown(s === "down"));
    // Reads on screen that grew too old; rests while the tab is hidden.
    const stopSweep = poll(() => c.sweep(), 15_000);
    const shown = () => c.shown();
    const focus = () => c.focus();
    document.addEventListener("visibilitychange", shown);
    window.addEventListener("focus", focus);
    stop = () => {
      unsubscribe();
      unwatch();
      stopSweep();
      document.removeEventListener("visibilitychange", shown);
      window.removeEventListener("focus", focus);
    };
  } else if (!who && was) {
    stop?.();
    stop = null;
  }
}

/** invalidateCached marks cached reads under path stale (pages on screen
 * read again), after the person's own action. */
export function invalidateCached(path: string) {
  pageCache().invalidate((p) => under(pathOf(p), path));
}

export type Cached<T> = Snapshot<T> & {
  /** reload reads again now (the Refresh button). */
  reload: () => Promise<void>;
  /** set changes the cached data at once, after the person's own action. */
  set: (fn: (old: T | undefined) => T | undefined) => void;
};

/** useCached reads path (a GET under /api) through the page cache: cached
 * data shows at once, and the page updates in place when it changes. null
 * reads nothing. maxAge is for data no signal covers. While keep stays the
 * same (such as the Server), moving to a path not read yet (another page of
 * a list, a new filter) keeps showing the previous data until it arrives,
 * instead of placeholders. */
export function useCached<T>(
  path: string | null,
  { maxAge = DEFAULT_MAX_AGE, keep }: { maxAge?: number; keep?: string } = {},
): Cached<T> {
  const c = pageCache();
  const subscribe = useCallback(
    (fn: () => void) => (path ? c.watch(path, fn, maxAge) : () => {}),
    // A new scope (another workspace) is a new entry to follow.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [c, path, maxAge, c.scope],
  );
  const current = () => (path ? c.snapshot<T>(path) : (empty as Snapshot<T>));
  let snap = useSyncExternalStore(subscribe, current, current);
  const last = useRef<{ keep?: string; snap: Snapshot<T> } | null>(null);
  if (snap.data !== undefined) last.current = { keep, snap };
  else if (
    keep !== undefined &&
    last.current?.keep === keep &&
    !snap.error &&
    !snap.waiting
  )
    snap = { ...last.current.snap, loading: true, kept: true };
  return {
    ...snap,
    reload: () => (path ? c.reload(path) : Promise.resolve()),
    set: (fn) => path && c.set(path, fn),
  };
}

/** cachedRead resolves with path's data through the page cache, for code
 * outside a component (such as the app's Server health). */
export function cachedRead<T>(
  path: string,
  maxAge?: number,
  signal?: AbortSignal,
) {
  return pageCache().get<T>(path, maxAge, signal);
}
