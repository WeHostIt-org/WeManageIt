// What the issue forms offer: the types that may be a parent, the sprints
// an issue may join, and labels out of typed text.
import type { IssueType, Project, Sprint } from "./model";

/** parentTypes are the types one level above an issue at a level, among
 * those its project uses: a sub-task's parent is a standard issue. What is
 * above an epic may be of another project, so any type will do. */
export function parentTypes(
  types: IssueType[],
  level: number,
  projectTypeIds: string[],
) {
  const above = level < 0 ? 0 : level + 1;
  return types.filter(
    (t) =>
      t.level === above &&
      !t.archived &&
      (above > 1 || projectTypeIds.includes(t.id)),
  );
}

const quote = (s: string) => `"${s.replace(/["\\]/g, " ")}"`;

/** parentQuery is the WQL that finds parents to offer, by key, by the number
 * in the project's keys, or by words. project is its key; initiatives are
 * offered from every project. */
export function parentQuery(project: string, types: IssueType[], text = "") {
  const words = text.trim();
  const key = isKey(words)
    ? words
    : /^\d+$/.test(words) && isKey(`${project}-${words}`)
      ? `${project}-${words}`
      : "";
  const summary = `summary ~ ${quote(words)}`;
  return (
    (types.every((t) => t.level > 1)
      ? ""
      : `project = ${quote(project)} AND `) +
    `type IN (${types.map((t) => quote(t.name)).join(", ")})` +
    (!words
      ? ""
      : key
        ? ` AND (key = ${quote(key.toUpperCase())} OR ${summary})`
        : ` AND ${summary}`) +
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

/** rowId names a detail: a custom field by its ID, another by its label. */
export const rowId = (r: { id?: string; label: string }) => r.id ?? r.label;

/** pinnedFirst is the details in the order shown: the pinned ones, then the
 * rest that hold something or always show, or all of them; more is how many
 * stay out of sight until asked for. */
export function pinnedFirst<
  T extends { id?: string; label: string; empty: boolean; always?: boolean },
>(rows: T[], pins: string[], all: boolean) {
  const pinned = pins.flatMap((p) => rows.find((r) => rowId(r) === p) ?? []);
  const rest = rows.filter((r) => !pinned.includes(r));
  const hidden = rest.filter((r) => r.empty && !r.always);
  return {
    shown: [...pinned, ...rest.filter((r) => all || !hidden.includes(r))],
    more: hidden.length,
  };
}

/** typeChoices are the types an issue may change to: those of its project at
 * its own level or, when the project moves freely, at any. */
export function typeChoices(
  types: IssueType[],
  now: string,
  project: Pick<Project, "issueTypeIds" | "freeMoves"> | null,
) {
  const level = types.find((t) => t.id === now)?.level;
  return types.filter(
    (t) =>
      t.id === now ||
      ((project?.freeMoves || t.level === level) &&
        !t.archived &&
        !!project?.issueTypeIds.includes(t.id)),
  );
}
