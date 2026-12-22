// Whether a list groups its repeats, as each person chose. The choice is
// saved to their account with their sections, so it follows them to other
// browsers. A copy in this browser, per person and per list, stands in
// when the account has none, such as after a save that failed.
import { setGrouped, useSectionView, type SectionView } from "./sections";

export type GroupedList = "alerts" | "events" | "executions";

const key = (list: GroupedList, user: string) => `wmi.grouped.${list}.${user}`;

/** readGrouping is a person's choice for a list: the account's, else this
 * browser's, else usual. */
export function readGrouping(
  view: SectionView,
  list: GroupedList,
  user: string,
  usual: boolean,
) {
  const saved = view.grouped?.[list];
  if (saved !== undefined) return saved;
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
    /* Storage can be unavailable; the account still has the choice. */
  }
  setGrouped(list, on);
}

/** useGrouping is the choice with its setter, which remembers it. */
export function useGrouping(list: GroupedList, user: string, usual = true) {
  const view = useSectionView();
  return [
    readGrouping(view, list, user, usual),
    (next: boolean) => saveGrouping(list, user, next),
  ] as const;
}
