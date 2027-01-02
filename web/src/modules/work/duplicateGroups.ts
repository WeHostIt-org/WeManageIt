// What the Find Duplicates page works out from the groups it shows.
import type { DuplicateGroup } from "./model";

/** groupId names a group while its issues are the same ones. */
export const groupId = (g: DuplicateGroup) =>
  g.issues
    .map((x) => x.id)
    .sort()
    .join(" ");

/** copies counts issues in words: "1 extra copy", "6 extra copies". */
export const copies = (n: number) =>
  n === 1 ? "1 extra copy" : `${n} extra copies`;

/** ticked says whether a group is chosen for cleaning up: copies of the same
 * source are from the start, the others once somebody ticks them. */
export const ticked = (g: DuplicateGroup, turned: readonly string[]) =>
  (g.kind === "source") !== turned.includes(groupId(g));

/** extrasOf are the copies of a group that are not kept. */
export const extrasOf = (g: DuplicateGroup, keep: string) =>
  g.issues.filter((x) => x.id !== keep);
