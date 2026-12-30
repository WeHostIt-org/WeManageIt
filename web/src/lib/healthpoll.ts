// Background health of every environment. Each one is read on its own: an
// answer is shown as it arrives, and a slow or unreachable environment never
// holds up another one, the page or the refresh indicator.
//
// An environment that answers is read at every check (the app's refresh
// interval) through the page cache, so Core is asked only once a change
// signal or the answer's age calls for it (docs/LIVE-UPDATES.md#page-cache).
// One that does not answer is left alone for a while, longer after each
// failure up to a limit, and keeps showing its last known health and when
// that was read. A read is given up after a time limit, so a request that
// hangs cannot stop later ones.
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { message, type Health, type Settings } from "./api";
import { inBackground } from "./loading";
import { cachedRead, invalidateCached, pageCache } from "./pagecache";

/** HealthAnswer is GET /environments/{id}/health?wait=: 200 also for an
 * environment that cannot be reached (docs/API.md#environment-health). */
export type HealthAnswer = Health & {
  state?: "connected" | "unreachable";
  /** The facts are from before the environment stopped answering. */
  stale?: boolean;
  error?: string;
};

export type EnvironmentHealth = {
  /** The last known health; with failure set it is from before that. */
  health?: Health;
  /** When health was read from the environment, in this browser's clock. */
  healthAt?: number;
  /** Why the environment could not be read, when the last check failed. */
  failure?: string;
  /** When the last check ended. */
  checkedAt?: number;
};

export type HealthOptions = {
  /** How long Core may wait for one environment. */
  timeoutMs: number;
  /** The first wait before an unreachable one is tried again; it doubles. */
  retryMs: number;
  /** The longest wait. */
  retryMaxMs: number;
};

/** What the browser allows on top of Core's own limit before it gives up. */
export const TRANSFER_MS = 5000;

/** healthOptions are the general settings' limits, with their defaults. */
export function healthOptions(
  s: Pick<
    Settings,
    "healthTimeoutSeconds" | "healthRetrySeconds" | "healthRetryMaxSeconds"
  >,
): HealthOptions {
  const retryMs = (s.healthRetrySeconds || 30) * 1000;
  return {
    timeoutMs: (s.healthTimeoutSeconds || 5) * 1000,
    retryMs,
    retryMaxMs: Math.max(retryMs, (s.healthRetryMaxSeconds || 300) * 1000),
  };
}

/** retryDelay is the wait after a number of failures in a row. */
export function retryDelay(failures: number, o: HealthOptions) {
  // 2 ** 20 is past any limit; a larger power would only overflow.
  const doubled = o.retryMs * 2 ** Math.min(Math.max(failures, 1) - 1, 20);
  return Math.min(doubled, o.retryMaxMs);
}

export type HealthEnv = {
  /** read asks for one environment's health; signal ends it early. fresh
   * asks Core even when the browser still holds a recent answer. */
  read: (
    id: string,
    fresh: boolean,
    waitMs: number,
    signal: AbortSignal,
  ) => Promise<{ answer: HealthAnswer; at: number }>;
  now: () => number;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (t: unknown) => void;
  onChange: (all: Record<string, EnvironmentHealth>) => void;
};

type Target = {
  id: string;
  shown: EnvironmentHealth;
  failures: number;
  /** When the last check failed. */
  failedAt: number;
  /** Stops the read in flight. */
  cancel: (() => void) | null;
  /** Asked for afresh while a read was in flight: read once more. */
  again: boolean;
  /** The read in flight was asked for before the wait was over. */
  early: boolean;
};

export class HealthMonitor {
  private targets = new Map<string, Target>();

  constructor(
    private env: HealthEnv,
    private options: HealthOptions,
  ) {}

  /** configure changes the limits, also of waits already under way. */
  configure(options: HealthOptions) {
    this.options = options;
  }

  private due(t: Target) {
    return (
      !t.failures ||
      this.env.now() >= t.failedAt + retryDelay(t.failures, this.options)
    );
  }

  /** check reads the health of ids: those that answered last time, and
   * unreachable ones whose wait is over. fresh (the Refresh button) reads
   * them all now. It returns at once. Environments not in ids are dropped. */
  check(ids: string[], fresh = false) {
    const wanted = new Set(ids);
    let dropped = false;
    for (const [id, t] of this.targets)
      if (!wanted.has(id)) {
        this.targets.delete(id);
        t.cancel?.();
        dropped = true;
      }
    if (dropped) this.publish();
    for (const id of wanted) {
      let t = this.targets.get(id);
      if (!t) {
        t = {
          id,
          shown: {},
          failures: 0,
          failedAt: 0,
          cancel: null,
          again: false,
          early: false,
        };
        this.targets.set(id, t);
      }
      if (t.cancel) t.again ||= fresh;
      else if (fresh || this.due(t)) this.start(t, fresh);
    }
  }

  /** stop drops everything, such as at sign-out. */
  stop() {
    this.check([]);
  }

  private publish() {
    const all: Record<string, EnvironmentHealth> = {};
    for (const t of this.targets.values()) all[t.id] = t.shown;
    this.env.onChange(all);
  }

  private start(t: Target, fresh: boolean) {
    const abort = new AbortController();
    const { timeoutMs } = this.options;
    // Refresh pressed before the wait is over: failing again does not make
    // the next wait longer.
    t.early = !this.due(t);
    let done = false;
    // Ends the read once, however it ends: an answer after the limit, or
    // after the environment was dropped, changes nothing.
    const end = (apply?: () => void) => {
      if (done) return;
      done = true;
      this.env.clearTimer(limit);
      t.cancel = null;
      if (!apply) return;
      apply();
      this.publish();
      if (t.again) {
        t.again = false;
        this.start(t, true);
      }
    };
    const limit = this.env.setTimer(() => {
      abort.abort();
      end(() => this.failed(t, "No answer in time (timeout)"));
    }, timeoutMs + TRANSFER_MS);
    t.cancel = () => {
      end();
      abort.abort();
    };
    // The browser may hold the failed answer: trying again asks Core.
    this.env.read(t.id, fresh || t.failures > 0, timeoutMs, abort.signal).then(
      ({ answer, at }) => end(() => this.answered(t, answer, at)),
      (e) => end(() => this.failed(t, message(e))),
    );
  }

  private answered(t: Target, answer: HealthAnswer, at: number) {
    if (answer.state !== "unreachable") {
      t.failures = 0;
      t.shown = { health: answer, healthAt: at, checkedAt: this.env.now() };
      return;
    }
    // Core's last known facts; without them, this browser's.
    if (answer.stale) t.shown = { health: answer, healthAt: at };
    this.failed(t, answer.error || "Connection failed");
  }

  private failed(t: Target, failure: string) {
    if (!t.early) t.failures++;
    t.failedAt = this.env.now();
    t.shown = { ...t.shown, failure, checkedAt: t.failedAt };
  }
}

/** readHealth reads one environment's health in the background: it never
 * shows the top bar or marks a button busy. */
async function readHealth(
  id: string,
  fresh: boolean,
  waitMs: number,
  signal: AbortSignal,
) {
  const path = `/environments/${id}/health?wait=${Math.round(waitMs / 1000)}`;
  if (fresh) invalidateCached(`/environments/${id}/health`);
  const answer = await inBackground(() =>
    cachedRead<HealthAnswer>(path, undefined, signal),
  );
  // Core says how old the facts are, whatever this browser's clock says.
  const { state, fetchedAt } = pageCache().snapshot(path);
  return { answer, at: state?.at ?? fetchedAt };
}

// The last health read, for parts of the page the app does not hand it to
// (a dashboard's Estate Health widget).
let shared: Record<string, EnvironmentHealth> = {};
const watchers = new Set<() => void>();

/** useSharedHealth is what useEnvironmentHealth last read. */
export const useSharedHealth = () =>
  useSyncExternalStore(
    (changed) => {
      watchers.add(changed);
      return () => watchers.delete(changed);
    },
    () => shared,
  );

/** useEnvironmentHealth holds the health of the environments its monitor
 * was last told to check. */
export function useEnvironmentHealth(settings: Settings) {
  const [all, setAll] = useState<Record<string, EnvironmentHealth>>({});
  const options = healthOptions(settings);
  const [monitor] = useState(
    () =>
      new HealthMonitor(
        {
          read: readHealth,
          now: () => Date.now(),
          setTimer: (fn, ms) => setTimeout(fn, ms),
          clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
          onChange: (next) => {
            setAll(next);
            shared = next;
            watchers.forEach((w) => w());
          },
        },
        options,
      ),
  );
  useEffect(
    () => monitor.configure(options),
    [monitor, options.timeoutMs, options.retryMs, options.retryMaxMs],
  );
  const { health, failures } = useMemo(() => {
    const health: Record<string, Health> = {},
      failures: Record<string, string> = {};
    for (const [id, e] of Object.entries(all)) {
      if (e.health) health[id] = e.health;
      if (e.failure) failures[id] = e.failure;
    }
    return { health, failures };
  }, [all]);
  return { checks: all, health, failures, monitor };
}
