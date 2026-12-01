// Polling that rests while the tab is hidden. A page that reads something
// again on a timer stops while nobody can see it; when the tab is shown
// again it reads once at once (if a read fell due meanwhile) and carries on
// from there. Use poll inside an effect, in place of setInterval, or
// usePoll in a component.
import { useEffect, useRef } from "react";

export type PollEnv = {
  hidden: () => boolean;
  /** onVisibility calls fn when the tab is shown or hidden; it returns the
   * function that stops listening. */
  onVisibility: (fn: () => void) => () => void;
  now: () => number;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (t: unknown) => void;
};

const browser: PollEnv = {
  hidden: () =>
    typeof document !== "undefined" && document.visibilityState === "hidden",
  onVisibility: (fn) => {
    if (typeof document === "undefined") return () => {};
    document.addEventListener("visibilitychange", fn);
    return () => document.removeEventListener("visibilitychange", fn);
  },
  now: () => Date.now(),
  setTimer: (fn, ms) => setTimeout(fn, ms),
  clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
};

/** poll calls fn every ms milliseconds while the tab is visible, starting
 * ms from now (call fn yourself first for an immediate read). While the tab
 * is hidden nothing runs; when it is shown again, fn runs at once if a call
 * fell due meanwhile, then every ms again. It returns the function that
 * stops it, for an effect's cleanup. */
export function poll(
  fn: () => unknown,
  ms: number,
  env: PollEnv = browser,
): () => void {
  let timer: unknown,
    last = env.now(),
    stopped = false;
  const clear = () => {
    if (timer !== undefined) env.clearTimer(timer);
    timer = undefined;
  };
  const schedule = (delay: number) => {
    clear();
    timer = env.setTimer(run, Math.max(0, delay));
  };
  function run() {
    timer = undefined;
    if (stopped || env.hidden()) return;
    last = env.now();
    try {
      const r = fn();
      // A rejected read is the view's to show; it must not stop polling.
      if (r instanceof Promise) r.catch(() => {});
    } finally {
      if (!stopped) schedule(ms);
    }
  }
  const visibility = () => {
    if (stopped) return;
    if (env.hidden()) return clear();
    if (timer !== undefined) return;
    const due = last + ms - env.now();
    if (due <= 0) run();
    else schedule(due);
  };
  const unlisten = env.onVisibility(visibility);
  if (!env.hidden()) schedule(ms);
  return () => {
    stopped = true;
    clear();
    unlisten();
  };
}

/** usePoll calls fn (its latest version) every ms while the tab is visible,
 * as poll does. A falsy ms pauses it. */
export function usePoll(
  fn: () => unknown,
  ms: number | null | undefined | false,
) {
  const latest = useRef(fn);
  latest.current = fn;
  useEffect(() => {
    if (!ms || ms <= 0) return;
    return poll(() => latest.current(), ms);
  }, [ms]);
}
