// The sizes a person dragged the panes of a full page to. A size is a
// percentage of the box the panes share, so it keeps its proportion on
// another screen. It is saved to their account with their sections
// (lib/sections.ts), so it follows them to other browsers; a copy in this
// browser, per person, stands in when the account has none.
import { useEffect, useRef, useState } from "react";
import { setPanes, useSectionView, type SectionView } from "./sections";
import { pageCache } from "./pagecache";

/** Each pane that can be resized, named page/pane. Core accepts the same
 * list (internal/sections Panes; panes.test.ts compares them). */
export const paneNames = [
  "scripts/list",
  "scripts/inputs",
  "scripts/results",
  "flows/executions",
  "stacks/list",
  "terminals/sessions",
  "website-code/files",
  "work/issue",
] as const;
export type PaneName = (typeof paneNames)[number];

/** Which way a splitter moves: vertical splits columns, horizontal rows. */
export type SplitOrientation = "vertical" | "horizontal";
/** The pane's bounds, in percent, and the least it may be in pixels. */
export type SplitBounds = { min: number; max: number; floor: number };

const round = (n: number) => Math.round(n * 10) / 10;

/** clampSize keeps a size inside its bounds in a box of total pixels. The
 * floor may pass max in a small box: a pane people can read comes first. */
export function clampSize(size: number, total: number, b: SplitBounds) {
  const floor = total > 0 ? (b.floor / total) * 100 : 0;
  return round(Math.max(Math.min(b.max, Math.max(b.min, size)), floor));
}

/** dragSize is the pane's size after the pointer moved by pixels. grow is 1
 * when moving right or down makes the pane larger, else -1. */
export const dragSize = (
  from: number,
  moved: number,
  grow: 1 | -1,
  total: number,
  b: SplitBounds,
) => clampSize(from + (total > 0 ? (moved / total) * 100 : 0) * grow, total, b);

/** keySize is the pane's size after a key, or null for a key that does not
 * resize. Arrows move the splitter, by more with Shift. */
export function keySize(
  key: string,
  shift: boolean,
  size: number,
  orientation: SplitOrientation,
  grow: 1 | -1,
  total: number,
  b: SplitBounds,
): number | null {
  const [less, more] =
    orientation === "vertical"
      ? ["ArrowLeft", "ArrowRight"]
      : ["ArrowUp", "ArrowDown"];
  const step = (shift ? 5 : 1) * grow;
  // Start from what shows, not from a size below the floor.
  const from = clampSize(size, total, b);
  switch (key) {
    case less:
      return clampSize(from - step, total, b);
    case more:
      return clampSize(from + step, total, b);
    case "Home":
      return clampSize(b.min, total, b);
    case "End":
      return clampSize(b.max, total, b);
    default:
      return null;
  }
}

const key = (name: PaneName, user: string) => `wmi.pane.${name}.${user}`;
const valid = (n: unknown): n is number =>
  typeof n === "number" && n > 0 && n < 100;

/** readPane is a person's size for a pane: the account's, else this
 * browser's, else usual. */
export function readPane(
  view: SectionView,
  name: PaneName,
  user: string,
  usual: number,
) {
  const saved = view.panes?.[name];
  if (valid(saved)) return saved;
  try {
    const kept = Number(localStorage.getItem(key(name, user)));
    return valid(kept) ? kept : usual;
  } catch {
    return usual;
  }
}

export function savePane(name: PaneName, user: string, size: number) {
  try {
    localStorage.setItem(key(name, user), String(size));
  } catch {
    /* Storage can be unavailable; the account still has the size. */
  }
  setPanes({ [name]: size });
}

/** usePane is a pane's size with its setter. The pane follows the pointer
 * at once; the size is saved when it has rested for a moment. */
export function usePane(name: PaneName, usual: number) {
  const view = useSectionView(),
    user = pageCache().scope.split(/[:|]/)[0];
  const saved = readPane(view, name, user, usual);
  const [size, setSize] = useState(saved);
  const pending = useRef<{ timer: number; save: () => void } | null>(null);
  useEffect(() => {
    if (!pending.current) setSize(saved);
  }, [saved]);
  // Leaving the page saves what the timer had not.
  useEffect(
    () => () => {
      if (!pending.current) return;
      clearTimeout(pending.current.timer);
      pending.current.save();
    },
    [],
  );
  return [
    size,
    (next: number) => {
      setSize(next);
      if (pending.current) clearTimeout(pending.current.timer);
      const save = () => {
        pending.current = null;
        savePane(name, user, next);
      };
      pending.current = { save, timer: window.setTimeout(save, 500) };
    },
  ] as const;
}
