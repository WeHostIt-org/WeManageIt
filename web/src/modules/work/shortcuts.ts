// Single-key shortcuts in Work. They do nothing while the person types, a
// dialog or menu is open, or the person turned them off (WCAG 2.1.4).
import { useEffect, useRef } from "react";
import { usePreferences } from "./store";

export type Keys = Record<string, (() => void) | undefined>;

/** shortcutList is every shortcut, for the list the "?" key shows. */
export const shortcutList: [string, string][] = [
  ["C", "Create an issue"],
  ["/", "Go to the search box"],
  ["J", "Next issue"],
  ["K", "Previous issue"],
  ["A", "Assign the open issue"],
  ["I", "Assign the open issue to me"],
  ["L", "Change the open issue's labels"],
  ["W", "Watch the open issue, or stop"],
  ["M", "Write a comment"],
  ["E", "Edit the open issue"],
  [".", "Open the issue's actions"],
  ["Z", "Show the board full screen, or leave it"],
  ["?", "Show these shortcuts"],
];

/** shortcutsEvent asks Work's sidebar to show the list. */
export const shortcutsEvent = "wmi-work-shortcuts";
export const showShortcuts = () =>
  window.dispatchEvent(new Event(shortcutsEvent));

type Press = Pick<
  KeyboardEvent,
  "key" | "ctrlKey" | "metaKey" | "altKey" | "defaultPrevented" | "isComposing"
>;

/** shortcutOf is what a key press runs: nothing with a modifier, nor while
 * busy says that the key belongs to a field, a menu or a dialog. */
export function shortcutOf(e: Press, keys: Keys, busy: boolean) {
  if (
    busy ||
    e.defaultPrevented ||
    e.isComposing ||
    e.ctrlKey ||
    e.metaKey ||
    e.altKey ||
    e.key.length !== 1
  )
    return undefined;
  return keys[e.key.toLowerCase()];
}

const owns =
  'input:not([type="checkbox"]):not([type="radio"]),textarea,select,[contenteditable="true"],[role="menu"],[role="listbox"],dialog';

export function useShortcuts(keys: Keys) {
  const { shortcuts } = usePreferences();
  const now = useRef(keys);
  now.current = keys;
  useEffect(() => {
    if (!shortcuts) return;
    const down = (e: KeyboardEvent) => {
      const run = shortcutOf(
        e,
        now.current,
        !!(e.target as Element | null)?.closest?.(owns) ||
          !!document.querySelector("dialog[open]"),
      );
      if (!run) return;
      e.preventDefault();
      run();
    };
    document.addEventListener("keydown", down);
    return () => document.removeEventListener("keydown", down);
  }, [shortcuts]);
}

/** stepIssue moves the focus to the next or previous issue of the list or
 * board shown; from anywhere else it goes to the first. */
export function stepIssue(by: 1 | -1) {
  const all = [
    ...document.querySelectorAll<HTMLElement>(
      "[data-issue] a.work-key, li.work-board-card",
    ),
  ].filter((x) => x.offsetParent !== null);
  const at = all.findIndex(
    (x) =>
      x.contains(document.activeElement) ||
      x.closest("[data-issue]")?.contains(document.activeElement),
  );
  all[at < 0 ? 0 : Math.min(all.length - 1, Math.max(0, at + by))]?.focus();
}

/** toSearch moves the focus to the page's search box. */
export function toSearch() {
  const box = [
    ...document.querySelectorAll<HTMLElement>(
      'main input[type="search"], main .work-query',
    ),
  ].find((x) => x.offsetParent !== null);
  box?.focus();
}
