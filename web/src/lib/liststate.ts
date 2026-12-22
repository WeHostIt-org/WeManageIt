// List state: one model of what a list or summary shows while it is read.
//
//   loading         nothing has been read yet: placeholders, never a zero
//   waiting         the Server has not answered yet; the read retries itself
//   not-configured  the page needs something set up before it can read
//   empty           a successful answer said there is nothing
//   loaded          data, which may be refreshing or stale
//   error           the read failed and there is nothing to show
//
// Two reads feed it. useList goes through the page cache (lib/pagecache.ts),
// for a GET other pages share and changes keep current. useRead is for a
// read of one view that must not follow every change, that grows (Show
// More) or that has a time limit. In both, an answer belongs to the page,
// tab and filters that asked for it: a late one is dropped.
//
// components/ListState.tsx draws the states. See docs/LIVE-UPDATES.md#list-states.
import { useEffect, useReducer, useRef } from "react";
import { useCached, type Snapshot } from "./pagecache";

export type Phase =
  "loading" | "waiting" | "not-configured" | "empty" | "loaded" | "error";

export type ListState = {
  phase: Phase;
  /** The data on screen is the last good read; a newer read failed. */
  stale: boolean;
  /** Data is on screen while other data (a new filter or page, or a reload)
   * is read. */
  refreshing: boolean;
};

/** Read is a read with its state and how to try it again. */
export type Read<T> = Snapshot<T> &
  ListState & {
    /** retry reads again now: the Retry button. */
    retry: () => Promise<void>;
  };

/** isNothing says whether data is an empty list, or a page ({ items }) of
 * one. */
export function isNothing(data: unknown): boolean {
  if (Array.isArray(data)) return data.length === 0;
  const items = (data as { items?: unknown } | null | undefined)?.items;
  return Array.isArray(items) && items.length === 0;
}

/** listState decides what a list shows for a read. */
export function listState<T>(
  snap: Snapshot<T>,
  {
    isEmpty = isNothing,
    configured = true,
  }: { isEmpty?: (data: T) => boolean; configured?: boolean } = {},
): ListState {
  const at = (phase: Phase, stale = false, refreshing = false) => ({
    phase,
    stale,
    refreshing,
  });
  if (!configured) return at("not-configured");
  if (snap.data === undefined)
    return at(snap.error ? "error" : snap.waiting ? "waiting" : "loading");
  const nothing = isEmpty(snap.data);
  // The previous filter had no rows, which says nothing about this one.
  if (nothing && snap.kept) return at("loading");
  return at(nothing ? "empty" : "loaded", !!snap.error, snap.loading);
}

/** useList reads path (a GET under /api; null reads nothing) through the
 * page cache with its list state. keep and maxAge are useCached's. */
export function useList<T>(
  path: string | null,
  {
    keep,
    maxAge,
    ...rules
  }: {
    keep?: string;
    maxAge?: number;
    isEmpty?: (data: T) => boolean;
    configured?: boolean;
  } = {},
) {
  const read = useCached<T>(path, { keep, maxAge });
  return { ...read, ...listState(read, rules), retry: read.reload };
}

/** useKnownList is the state of a list the app's frame reads and hands to
 * its pages (the environments). A list with rows is loaded. An empty one may
 * only mean the frame has not read it yet, so path is asked, and the list is
 * empty only when that answer says so. mine picks the page's own kind. */
export function useKnownList<T>(
  known: T[],
  path: string,
  mine: (item: T) => boolean = () => true,
): Read<T[]> {
  const asked = useCached<T[]>(known.length ? null : path);
  const snap = knownSnapshot(known, asked, mine);
  return { ...snap, ...listState(snap), retry: asked.reload };
}

/** isEngine picks the environments pages about one engine list: all but
 * Kubernetes clusters. */
export const isEngine = (e: { kind: string }) => e.kind !== "kubernetes";

/** knownSnapshot joins the frame's list with the page's own answer. */
export function knownSnapshot<T>(
  known: T[],
  asked: Snapshot<T[]>,
  mine: (item: T) => boolean = () => true,
): Snapshot<T[]> {
  if (known.length)
    return {
      data: known,
      error: null,
      waiting: false,
      loading: false,
      fetchedAt: 0,
      state: null,
    };
  // There are some, which the frame is about to hand over: still loading.
  if (asked.data?.some(mine))
    return { ...asked, data: undefined, error: null, loading: true };
  return { ...asked, data: asked.data && [] };
}

// ---- reads of one view ----------------------------------------------------

export type Loader<T> = (
  signal: AbortSignal,
  previous: T | undefined,
) => Promise<T>;

const nothingRead: Snapshot<never> = {
  data: undefined,
  error: null,
  waiting: false,
  loading: false,
  fetchedAt: 0,
  state: null,
};

/** LatestRead holds the newest of one view's reads. A new read aborts the
 * one before it, and an answer that still arrives for it is dropped. The
 * data stays on screen while the next read runs. When that fails, it stays
 * (stale) if it answers the same question, and goes if it answers another:
 * rows of another filter are not this one's last known rows. */
export class LatestRead<T> {
  private snap: Snapshot<T> = nothingRead;
  private key: string | null = null;
  // The key data answers.
  private dataKey: string | null = null;
  private turn = 0;
  private running: AbortController | null = null;
  private last: { load: Loader<T>; timeout?: number } | null = null;
  /** When the read in flight started; 0 when none is. */
  startedAt = 0;

  constructor(
    private notify: () => void = () => {},
    private now: () => number = () => Date.now(),
  ) {}

  /** snapshot is what to show for key, which may not have been asked yet. */
  snapshot(key: string): Snapshot<T> {
    if (key === this.key)
      return {
        ...this.snap,
        kept: this.dataKey !== null && this.dataKey !== key,
      };
    return {
      ...this.snap,
      error: null,
      loading: true,
      kept: this.dataKey !== null,
    };
  }

  /** run asks key's question with load. A read over timeout ms is given up
   * as failed. */
  async run(key: string, load: Loader<T>, timeout?: number) {
    this.running?.abort();
    const turn = ++this.turn,
      control = new AbortController();
    this.running = control;
    this.key = key;
    this.last = { load, timeout };
    this.startedAt = this.now();
    this.update({ loading: true, error: null, waiting: false });
    let timer: ReturnType<typeof setTimeout> | undefined;
    const previous = this.dataKey === key ? this.snap.data : undefined;
    try {
      const reading = load(control.signal, previous);
      const data = await (timeout
        ? Promise.race([
            reading,
            new Promise<never>((_, reject) => {
              timer = setTimeout(
                () => reject(new Error(timeoutText(timeout))),
                timeout,
              );
            }),
          ])
        : reading);
      if (turn !== this.turn) return;
      this.dataKey = key;
      this.done({ data, error: null, fetchedAt: this.now() });
    } catch (error) {
      if (turn !== this.turn) return;
      // Stop a read that was given up; its own abort is not reported.
      control.abort();
      const same = this.dataKey === key;
      if (!same) this.dataKey = null;
      this.done({
        error,
        ...(same ? {} : { data: undefined, fetchedAt: 0 }),
      });
    } finally {
      clearTimeout(timer);
    }
  }

  /** retry runs the last read again. */
  retry() {
    return this.key !== null && this.last
      ? this.run(this.key, this.last.load, this.last.timeout)
      : Promise.resolve();
  }

  /** stop drops the read in flight: its view is gone. */
  stop() {
    this.turn++;
    this.running?.abort();
    this.running = null;
    this.startedAt = 0;
  }

  private done(patch: Partial<Snapshot<T>>) {
    this.running = null;
    this.startedAt = 0;
    this.update({ ...patch, loading: false });
  }

  private update(patch: Partial<Snapshot<T>>) {
    this.snap = { ...this.snap, ...patch };
    this.notify();
  }
}

/** timeoutText is the error of a read that took too long. */
export const timeoutText = (ms: number) =>
  `No answer after ${Math.round(ms / 1000)} seconds, so this stopped waiting. Try again.`;

/** useRead reads with load, for one view and nobody else. key names the
 * question (the path with its filters): a new one reads again, and answers
 * to the old one are dropped. version reads the same question again when it
 * changes; delay waits for typing to stop; timeout (ms) gives up. */
export function useRead<T>(
  key: string,
  load: Loader<T>,
  {
    version = 0,
    delay = 0,
    timeout,
    isEmpty,
  }: {
    version?: unknown;
    delay?: number;
    timeout?: number;
    isEmpty?: (data: T) => boolean;
  } = {},
) {
  const [, draw] = useReducer((n: number) => n + 1, 0);
  const held = useRef<LatestRead<T> | null>(null);
  const read = (held.current ??= new LatestRead<T>(draw));
  const latest = useRef(load);
  latest.current = load;
  const reload = () => read.run(key, latest.current, timeout);
  useEffect(() => {
    if (!delay) {
      void reload();
      return;
    }
    const t = setTimeout(() => void reload(), delay);
    return () => clearTimeout(t);
    // load is read through latest, so a new closure is not a new question.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, version]);
  useEffect(() => () => read.stop(), [read]);
  const snap = read.snapshot(key);
  return {
    ...snap,
    ...listState(snap, { isEmpty }),
    startedAt: read.startedAt,
    /** retry runs the read that failed again. */
    retry: () => read.retry(),
    /** reload reads the question again from the start. */
    reload,
    /** more reads on for the same question, such as the next page; load
     * gets the data so far. */
    more: (next: Loader<T>) => read.run(key, next, timeout),
  };
}
