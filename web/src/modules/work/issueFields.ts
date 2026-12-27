// What the issue forms offer: the types that may be a parent, the sprints
// an issue may join, and labels out of typed text.
import type { IssueType, Sprint } from "./model";

/** parentTypes are the types one level above an issue at a level, among
 * those its project uses: a sub-task's parent is a standard issue. */
export function parentTypes(
  types: IssueType[],
  level: number,
  projectTypeIds: string[],
) {
  const above = level < 0 ? 0 : level + 1;
  return types.filter(
    (t) => t.level === above && !t.archived && projectTypeIds.includes(t.id),
  );
}

const quote = (s: string) => `"${s.replace(/["\\]/g, " ")}"`;

/** parentQuery is the WQL that finds parents to offer, by key or words. */
export function parentQuery(project: string, types: IssueType[], text = "") {
  const words = text.trim();
  return (
    `project = ${quote(project)} AND type IN (${types.map((t) => quote(t.name)).join(", ")})` +
    (words ? ` AND summary ~ ${quote(words)}` : "") +
    " ORDER BY updated DESC"
  );
}

/** isKey says whether text is an issue key, such as OPS-12. */
export const isKey = (text: string) =>
  /^[A-Z][A-Z0-9]{1,9}-\d+$/i.test(text.trim());

/** splitLabels reads labels out of typed text, each once. */
export const splitLabels = (text: string) => [
  ...new Set(text.split(/[\s,]+/).filter(Boolean)),
];

/** joinable are the sprints an issue may be put in: those not closed, and
 * a started one only for people who manage sprints. */
export const joinable = (sprints: Sprint[], mayManage: boolean) =>
  sprints.filter(
    (s) => s.state === "future" || (s.state === "active" && mayManage),
  );

/** named are the names of ids, for people: one that is gone says so. */
export const named = (ids: string[], list: { id: string; name: string }[]) =>
  ids.map((id) => list.find((x) => x.id === id)?.name ?? "Unknown").join(", ");

/** timeOf is an issue's time in minutes: whole is the bar's length, left
 * what remains, and over what was logged past the estimate. */
export function timeOf(i: {
  originalEstimate: number | null;
  remainingEstimate: number | null;
  timeSpent: number;
}) {
  const planned = i.originalEstimate ?? 0;
  const left = i.remainingEstimate ?? Math.max(0, planned - i.timeSpent);
  return {
    whole: Math.max(planned, i.timeSpent + left),
    left,
    over: planned > 0 ? Math.max(0, i.timeSpent - planned) : 0,
  };
}
