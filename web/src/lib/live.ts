// Live updates: open pages and dialogs refetch when what they show changes,
// so nobody closes and reopens a window to see it (docs/LIVE-UPDATES.md).
// Core streams small change events from GET /api/events — a kind and an id,
// never data — and views subscribe with keys:
//   api:/vulnerabilities/plans/<id>   an API path and everything below it
//   job:<id>                          an execution's state changes
//   job@<resource>                    executions working on a resource
// A key ending in * matches by prefix. When the stream is down, views poll.
import { useEffect, useRef, useState } from "react";
import { inBackground } from "./loading";
import { poll as pollVisible } from "./poll";

export type Change = { kind: string; id: string; resource?: string };

/** changeKeys are the keys a change is published under. */
export function changeKeys(c: Change): string[] {
  if (c.kind === "job")
    return c.resource ? ["job:" + c.id, "job@" + c.resource] : ["job:" + c.id];
  // A Server's state changed (docs/CACHE.md): views follow it with the same
  // api: key they follow its writes with.
  if (c.kind === "state") return ["api:" + c.id, "state:" + c.id];
  return [c.kind + ":" + c.id];
}

/** matches reports whether a subscription key covers a change's key. */
export function matches(key: string, changed: string) {
  if (key.endsWith("*")) return changed.startsWith(key.slice(0, -1));
  return changed === key || changed.startsWith(key + "/");
}

type Source = {
  addEventListener(type: string, fn: (e: { data?: string }) => void): void;
  close(): void;
  readyState: number;
  onerror: ((e: unknown) => void) | null;
};

export type FeedStatus = "off" | "connecting" | "live" | "down";

type Options = {
  open: (url: string) => Source;
  hidden?: () => boolean;
  onVisibility?: (fn: () => void) => void;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (t: unknown) => void;
};

// A stream hidden this long closes; it reopens, and views refetch, when the
// tab is shown again.
const hiddenGrace = 60_000;

/** LiveFeed shares one event stream among a tab's views. */
export class LiveFeed {
  status: FeedStatus = "off";
  private listeners = new Set<{
    keys: string[];
    fire: () => void;
    raw?: (batch: Change[]) => void;
  }>();
  private watchers = new Set<(s: FeedStatus) => void>();
  private source: Source | null = null;
  private opened = false;
  private backoff = 1000;
  private retry: unknown = null;
  private hide: unknown = null;
  private o: Required<Options>;

  constructor(o: Options) {
    this.o = {
      hidden: () => false,
      onVisibility: () => {},
      setTimer: (fn, ms) => setTimeout(fn, ms),
      clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
      ...o,
    };
    this.o.onVisibility(() => this.visibility());
  }

  /** subscribe calls fire when a change matches keys, and after the stream
   * missed changes; it returns the function that unsubscribes. */
  subscribe(keys: string[], fire: () => void, raw?: (batch: Change[]) => void) {
    const l = { keys, fire, raw };
    this.listeners.add(l);
    if (!this.source && !this.o.hidden()) this.connect();
    return () => {
      this.listeners.delete(l);
      if (this.listeners.size) return;
      this.disconnect("off");
      // Nobody was listening while it was closed, so the next opening has
      // nothing to catch up on: the views that subscribe then load afresh.
      this.opened = false;
    };
  }

  /** subscribeAll hands fn every batch of changes, and null when changes
   * may have been missed (a resync or a reopened stream). The page cache
   * (lib/pagecache.ts) follows the stream this way. */
  subscribeAll(fn: (batch: Change[] | null) => void) {
    return this.subscribe([], () => fn(null), fn);
  }

  /** watch calls fn with the stream's status now and when it changes. */
  watch(fn: (s: FeedStatus) => void) {
    this.watchers.add(fn);
    fn(this.status);
    return () => void this.watchers.delete(fn);
  }

  private set(s: FeedStatus) {
    if (s === this.status) return;
    this.status = s;
    this.watchers.forEach((fn) => fn(s));
  }

  private all() {
    this.listeners.forEach((l) => l.fire());
  }

  private changed(batch: Change[]) {
    const keys = batch.flatMap(changeKeys);
    this.listeners.forEach((l) => {
      if (l.raw) return l.raw(batch);
      if (l.keys.some((k) => keys.some((c) => matches(k, c)))) l.fire();
    });
  }

  private connect() {
    this.o.clearTimer(this.retry);
    this.retry = null;
    this.set("connecting");
    const s = this.o.open("/api/events");
    this.source = s;
    // A proxy that buffers the stream never lets it open: poll meanwhile.
    this.o.setTimer(() => {
      if (this.source === s && this.status === "connecting") this.set("down");
    }, 10_000);
    s.addEventListener("open", () => {
      if (this.source !== s) return;
      this.backoff = 1000;
      this.set("live");
      // Changes made while it was away are unknown: refetch everything.
      if (this.opened) this.all();
      this.opened = true;
    });
    s.addEventListener("resync", () => this.source === s && this.all());
    s.addEventListener("change", (e) => {
      if (this.source !== s) return;
      try {
        this.changed(JSON.parse(e.data || "[]") as Change[]);
      } catch {
        this.all();
      }
    });
    s.onerror = () => {
      if (this.source !== s) return;
      // EventSource retries network errors itself; a refused stream (signed
      // out, too many open) is closed, so retry it with backoff meanwhile.
      this.set("down");
      if (s.readyState === 2) {
        this.source = null;
        this.retry = this.o.setTimer(() => {
          if (this.listeners.size && !this.o.hidden()) this.connect();
        }, this.backoff);
        this.backoff = Math.min(this.backoff * 2, 30_000);
      }
    };
  }

  private disconnect(status: FeedStatus) {
    this.o.clearTimer(this.retry);
    this.retry = null;
    this.source?.close();
    this.source = null;
    this.set(status);
  }

  private visibility() {
    if (this.o.hidden()) {
      if (!this.hide)
        this.hide = this.o.setTimer(() => {
          this.hide = null;
          if (this.o.hidden()) this.disconnect("off");
        }, hiddenGrace);
      return;
    }
    this.o.clearTimer(this.hide);
    this.hide = null;
    if (this.listeners.size && !this.source) this.connect();
  }
}

let shared: LiveFeed | null = null;
/** feed is the tab's one shared stream. */
export function feed() {
  if (!shared)
    shared = new LiveFeed({
      open: (url) =>
        new EventSource(url, { withCredentials: true }) as unknown as Source,
      hidden: () => document.visibilityState === "hidden",
      onVisibility: (fn) => document.addEventListener("visibilitychange", fn),
    });
  return shared;
}

type LiveOptions = {
  /** dirty reports unsaved input a refetch would overwrite; while it is
   * true a change only marks the view stale. */
  dirty?: () => boolean;
  /** poll is how often to refetch, in ms, while the stream is down; 0
   * never polls. The default is 15 seconds. */
  poll?: number;
  /** enabled false pauses the subscription. */
  enabled?: boolean;
};

/** useLive calls reload when something keys cover changes: debounced, one
 * at a time, and polling while the stream is down. When dirty() is true it
 * reports stale instead, for the view to offer "Updated. Reload?". */
export function useLive(
  keys: string[],
  reload: () => unknown,
  { dirty, poll = 15_000, enabled = true }: LiveOptions = {},
) {
  const [stale, setStale] = useState(false);
  const latest = useRef({ reload, dirty });
  latest.current = { reload, dirty };
  const signature = keys.join("\n");
  useEffect(() => {
    if (!enabled || !keys.length) return;
    let timer: ReturnType<typeof setTimeout> | undefined,
      running = false,
      again = false,
      live = true;
    async function run() {
      if (running) {
        again = true;
        return;
      }
      running = true;
      try {
        // A refresh from a live change is background work: no top bar.
        await inBackground(() => latest.current.reload());
      } catch {
        /* The view shows its own load errors. */
      } finally {
        running = false;
        if (again && live) {
          again = false;
          void run();
        }
      }
    }
    const fire = () => {
      if (latest.current.dirty?.()) {
        setStale(true);
        return;
      }
      clearTimeout(timer);
      timer = setTimeout(() => void run(), 300);
    };
    const f = feed();
    const unsubscribe = f.subscribe(keys, fire);
    // While the stream is down, poll; it rests while the tab is hidden and
    // reads once when the tab is shown again (lib/poll.ts).
    let stopPoll: (() => void) | undefined;
    const unwatch = f.watch((s) => {
      stopPoll?.();
      stopPoll = undefined;
      if (s === "down" && poll > 0) stopPoll = pollVisible(fire, poll);
    });
    return () => {
      live = false;
      clearTimeout(timer);
      stopPoll?.();
      unwatch();
      unsubscribe();
    };
    // keys are compared by value.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature, poll, enabled]);
  return {
    stale,
    /** reload refetches now and clears stale. */
    reload: async () => {
      setStale(false);
      await latest.current.reload();
    },
  };
}
