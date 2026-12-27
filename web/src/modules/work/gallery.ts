// Finding project templates (docs/WORK.md): by kind of work, and by words.
import type { ProjectTemplate } from "./model";

/** groupsOf are the kinds of work templates are for, in the order they
 * came. */
export const groupsOf = (list: ProjectTemplate[]) => [
  ...new Set(list.map((t) => t.group)),
];

/** findTemplates are those of a group ("" for all) whose name, description,
 * group or issue types hold every word. */
export function findTemplates(
  list: ProjectTemplate[],
  group: string,
  words: string,
) {
  const want = words.toLowerCase().split(/\s+/).filter(Boolean);
  return list.filter((t) => {
    if (group && t.group !== group) return false;
    const text = [
      t.name,
      t.description,
      t.group,
      ...t.issueTypes.map((x) => x.name),
    ]
      .join(" ")
      .toLowerCase();
    return want.every((w) => text.includes(w));
  });
}

/** keyFor suggests a project's key from its name: the first letters of up to
 * four words, or the start of a single one. */
export function keyFor(name: string) {
  const words = name
    .normalize("NFD")
    .replace(/[^A-Za-z0-9\s]/g, "")
    .toUpperCase()
    .split(/\s+/)
    .filter(Boolean);
  const key =
    words.length > 1
      ? words
          .slice(0, 4)
          .map((w) => w[0])
          .join("")
      : (words[0] ?? "").slice(0, 6);
  return key.replace(/^[0-9]+/, "");
}
