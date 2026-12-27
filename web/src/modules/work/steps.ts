// Where an issue stands on its way to done, and the step that comes next.
import type { AvailableTransition, Link } from "./model";

export type Step = { name: string; statusIds: string[] };

/** stepsOf is the way an issue goes: its board's columns, or without a
 * board only where it is. at is -1 when no column has its status. */
export function stepsOf(columns: Step[], statusId: string) {
  return {
    steps: columns,
    at: columns.findIndex((c) => c.statusIds.includes(statusId)),
  };
}

/** nextOf is the transition to the nearest column after the issue's own.
 * Without a board it is the only one there is. An issue at the end, or one
 * that no transition takes further, has none. */
export function nextOf(
  transitions: AvailableTransition[],
  columns: Step[],
  statusId: string,
): AvailableTransition | null {
  const { at } = stepsOf(columns, statusId);
  if (at < 0) return transitions.length === 1 ? transitions[0] : null;
  for (const c of columns.slice(at + 1)) {
    const t = transitions.find((x) => c.statusIds.includes(x.toId));
    if (t) return t;
  }
  return null;
}

/** blockersOf are the open issues that a link says block this one. */
export const blockersOf = (links: Link[]) =>
  links.filter(
    (l) => /\bblocked by\b/i.test(l.label) && l.issue.statusCategory !== "done",
  );
