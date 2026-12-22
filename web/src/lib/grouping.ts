// Whether a list groups its repeats, as each person chose. The choice is
// kept in this browser, per person and per list, so people who share a
// browser do not change each other's lists.
import { useState } from "react";

export type GroupedList = "alerts" | "events" | "executions";

const key = (list: GroupedList, user: string) => `wmi.grouped.${list}.${user}`;

/** readGrouping is a person's choice for a list, or usual before they made
 * one. */
export function readGrouping(list: GroupedList, user: string, usual: boolean) {
  try {
    const v = localStorage.getItem(key(list, user));
    return v === null ? usual : v === "true";
  } catch {
    return usual;
  }
}

export function saveGrouping(list: GroupedList, user: string, on: boolean) {
  try {
    localStorage.setItem(key(list, user), String(on));
  } catch {
    /* Storage can be unavailable; the choice then lasts for this visit. */
  }
}

/** useGrouping is the choice with its setter, which remembers it. */
export function useGrouping(list: GroupedList, user: string, usual = true) {
  const [on, setOn] = useState(() => readGrouping(list, user, usual));
  return [
    on,
    (next: boolean) => {
      setOn(next);
      saveGrouping(list, user, next);
    },
  ] as const;
}
