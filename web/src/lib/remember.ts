// Page state kept while you move around the app: a list page's filters,
// sort and page, and its scroll position, are where you left them when you
// come back (docs/LIVE-UPDATES.md#page-cache). Memory only, cleared with
// the page cache when someone signs out or another person signs in.
import {
  useEffect,
  useLayoutEffect,
  useState,
  type Dispatch,
  type SetStateAction,
} from "react";

const kept = new Map<string, unknown>();
// A long session visits many pages; keep the latest few hundred.
const limit = 300;

function keep(key: string, value: unknown) {
  kept.delete(key);
  kept.set(key, value);
  if (kept.size > limit) kept.delete(kept.keys().next().value as string);
}

/** forgetRemembered drops everything kept. */
export function forgetRemembered() {
  kept.clear();
}

/** forgetScroll drops where the lists were scrolled: the page on screen
 * starts again from its top. */
export function forgetScroll() {
  for (const key of [...kept.keys()])
    if (key.startsWith("scroll:")) kept.delete(key);
}

/** remembered reads a kept value, for tests and non-React callers. */
export function remembered<T>(key: string): T | undefined {
  return kept.get(key) as T | undefined;
}

/** useRemembered is useState whose value outlives the component: the next
 * time a component with the same key mounts, it starts from the last value.
 * Keys name the page and what the value is, such as
 * "containers:<server>:sort". */
export function useRemembered<T>(
  key: string,
  initial: T,
): [T, Dispatch<SetStateAction<T>>] {
  const [value, setValue] = useState<T>(() =>
    kept.has(key) ? (kept.get(key) as T) : initial,
  );
  // A new key (another Server) starts from what was kept for it.
  const [shownKey, setShownKey] = useState(key);
  if (shownKey !== key) {
    setShownKey(key);
    setValue(kept.has(key) ? (kept.get(key) as T) : initial);
  }
  useEffect(() => keep(key, value), [key, value]);
  return [value, setValue];
}

/** useScrollMemory puts the window back where it was the last time this
 * page (key) was left, once ready is true (its rows are on screen), and
 * keeps the position when the page is left. */
export function useScrollMemory(key: string, ready: boolean) {
  const [restored, setRestored] = useState(false);
  useLayoutEffect(() => {
    if (restored || !ready) return;
    setRestored(true);
    const y = kept.get("scroll:" + key);
    if (typeof y === "number" && y > 0)
      requestAnimationFrame(() => window.scrollTo(0, y));
  }, [key, ready, restored]);
  useEffect(() => {
    // Navigation scrolls the window to the top before this page unmounts,
    // so the position is the last one a scroll event reported.
    let y = window.scrollY;
    const track = () => (y = window.scrollY);
    window.addEventListener("scroll", track, { passive: true });
    return () => {
      window.removeEventListener("scroll", track);
      keep("scroll:" + key, y);
    };
  }, [key]);
}
