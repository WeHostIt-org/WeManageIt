// What a destructive question is about, in the same words everywhere: the
// title names the one thing, or counts several, and a line under it says
// where they are (the folder, the server or environment).

export type Target = {
  /** kind is what it is, Title Case: "Container", "Git Repository". */
  kind: string;
  /** plural is needed only where adding an s is wrong. */
  plural?: string;
  names: string[];
  /** on is the server, environment, cluster or site it is on. */
  on?: string;
  /** within is the folder, repository or page it is in. */
  within?: string;
};

const plural = (t: Target) => t.plural ?? t.kind + "s";

/** targetTitle is a question's title: Remove Container “web”? or
 * Remove 3 Containers? */
export const targetTitle = (verb: string, t: Target) =>
  t.names.length === 1
    ? `${verb} ${t.kind} “${t.names[0]}”?`
    : `${verb} ${t.names.length} ${plural(t)}?`;

/** targetScope says how many things are affected and where, or "" when the
 * title already says everything. */
export function targetScope(t: Target) {
  const where =
    (t.within ? ` in ${t.within}` : "") + (t.on ? ` on ${t.on}` : "");
  if (!where) return "";
  const n = t.names.length;
  const what = (n === 1 ? t.kind : plural(t)).toLowerCase();
  return `Affects ${n} ${what}${where}.`;
}
