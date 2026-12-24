// Small choices about how something is shown (a table compact, a list as a
// table or cards), kept per person in this browser. Storage can be
// unavailable; then a choice lasts until the page is closed.
import { useSyncExternalStore } from "react";

let viewer = "";
let choices: Record<string, string> = {};
const listeners = new Set<() => void>();
const storageKey = () => "wmi.view." + (viewer || "anyone");

function read(): Record<string, string> {
  try {
    const v = JSON.parse(localStorage.getItem(storageKey()) || "{}");
    return v && typeof v === "object" && !Array.isArray(v) ? v : {};
  } catch {
    return {};
  }
}

/** setViewer says who is signed in; their choices replace the ones shown. */
export function setViewer(user: string) {
  if (user === viewer) return;
  viewer = user;
  choices = read();
  listeners.forEach((l) => l());
}

export const viewChoice = (key: string) => choices[key] ?? "";

/** chooseView keeps a choice; an empty one goes back to the usual view. */
export function chooseView(key: string, value: string) {
  // Another tab may have saved since: only this key changes.
  const next = { ...choices, ...read() };
  if (value) next[key] = value;
  else delete next[key];
  choices = next;
  try {
    localStorage.setItem(storageKey(), JSON.stringify(next));
  } catch {
    /* The choice still holds until the page is closed. */
  }
  listeners.forEach((l) => l());
}

export function onViewChoice(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** useViewChoice is a choice with its setter. */
export function useViewChoice(key: string) {
  const value = useSyncExternalStore(
    onViewChoice,
    () => viewChoice(key),
    () => "",
  );
  return [value, (next: string) => chooseView(key, next)] as const;
}
